package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func stableRecordFile(t *testing.T, path string, now time.Time, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	old := now.Add(-time.Minute)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
}

func TestSessionRecordCacheMetadataRevalidation(t *testing.T) {
	caches, _, d, now := sharedRecordFixture(t)
	c := caches.cache(d)
	var paths []string
	for _, part := range recordParts {
		paths = append(paths, d.partPath("metadata", part))
	}
	paths = append(paths, d.legacyPath("metadata"))
	reads, stats := 0, 0
	c.stat = func(p string) (os.FileInfo, error) { stats++; return os.Stat(p) }
	c.readFile = func(p string) ([]byte, error) { reads++; return os.ReadFile(p) }
	newValue := func() any { return new(sessionKeyRecord) }
	values := map[string]any{}
	for _, p := range paths {
		stableRecordFile(t, p, *now, `{"root":"old"}`)
		_, v, err := c.readShared(p, newValue)
		if err != nil {
			t.Fatal(err)
		}
		values[p] = v
	}
	if reads != 5 || stats != 10 {
		t.Fatalf("cold read/stat=%d/%d", reads, stats)
	}
	reads, stats = 0, 0
	for _, p := range paths {
		recordCacheRead(t, c, p)
	}
	if stats != 0 || reads != 0 {
		t.Fatalf("TTL hit read/stat=%d/%d", reads, stats)
	}
	misses := c.misses.Load()
	*now = now.Add(c.ttl)
	for _, p := range paths {
		_, v, err := c.readShared(p, newValue)
		if err != nil || v != values[p] {
			t.Fatalf("shared decode changed: %v", err)
		}
	}
	if stats != 5 || reads != 0 || c.misses.Load() != misses || c.stats().revalidated != 5 || c.hits.Load() != 10 {
		t.Fatalf("revalidation read/stat=%d/%d hits=%d misses=%d stats=%+v", reads, stats, c.hits.Load(), c.misses.Load(), c.stats())
	}
	// Expiry still honors a caller with a different decode type.
	*now = now.Add(c.ttl)
	type identity struct{ Root string }
	_, v, err := c.readShared(paths[0], func() any { return new(identity) })
	if err != nil || v.(*identity).Root != "old" || reads != 0 || stats != 6 {
		t.Fatalf("type mismatch: %v %v, read/stat=%d/%d", v, err, reads, stats)
	}
}

func TestSessionRecordCacheReplaceAndRacyWindow(t *testing.T) {
	for _, future := range []bool{false, true} {
		t.Run(fmt.Sprintf("future=%v", future), func(t *testing.T) {
			caches, store, d, now := sharedRecordFixture(t)
			c := caches.cache(d)
			p := d.partPath("replacement", partKey)
			stableRecordFile(t, p, *now, `{"root":"old"}`)
			recordCacheRead(t, c, p)
			*now = now.Add(c.ttl)
			if err := store.writeFileAtomic(p, []byte(`{"root":"new"}`)); err != nil {
				t.Fatal(err)
			}
			stamp := now.Add(wsdashboard.FileCacheRacyWindow / 2)
			if future {
				stamp = stamp.Add(time.Hour)
			}
			if err := os.Chtimes(p, stamp, stamp); err != nil {
				t.Fatal(err)
			}
			reads := 0
			c.readFile = func(p string) ([]byte, error) { reads++; return os.ReadFile(p) }
			if got := recordCacheRead(t, c, p).Root; got != "new" || reads != 1 {
				t.Fatalf("replace=%q reads=%d", got, reads)
			}
			c.mu.Lock()
			racy := c.entries[p].racy
			c.mu.Unlock()
			if !racy {
				t.Fatal("recent/future timestamp must be racy")
			}
			// Preserve same size, identity and timestamp on an in-place edit. The
			// cached racy bit must force the next expired lookup to read anyway.
			if err := os.WriteFile(p, []byte(`{"root":"end"}`), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(p, stamp, stamp); err != nil {
				t.Fatal(err)
			}
			*now = now.Add(c.ttl)
			if got := recordCacheRead(t, c, p).Root; got != "end" || reads != 2 {
				t.Fatalf("racy=%q reads=%d", got, reads)
			}
		})
	}
}

func TestSessionRecordCacheReadMetadataRace(t *testing.T) {
	for _, phase := range []string{"before-read", "after-read", "post-stat-fails", "pre-stat-fails"} {
		t.Run(phase, func(t *testing.T) {
			caches, store, d, now := sharedRecordFixture(t)
			c := caches.cache(d)
			p := d.partPath("metadata-race", partKey)
			stableRecordFile(t, p, *now, `{"root":"old"}`)
			stats, reads := 0, 0
			c.stat = func(path string) (os.FileInfo, error) {
				stats++
				if phase == "pre-stat-fails" && stats == 1 || phase == "post-stat-fails" && stats == 2 {
					return nil, fs.ErrPermission
				}
				return os.Stat(path)
			}
			replace := func() {
				if err := store.writeFileAtomic(p, []byte(`{"root":"new"}`)); err != nil {
					t.Fatal(err)
				}
				// Windows replacements in the same clock tick can share CreationTime;
				// distinguish equal-size files by mtime, outside the 2-second racy window.
				old := now.Add(-2 * time.Minute)
				if err := os.Chtimes(p, old, old); err != nil {
					t.Fatal(err)
				}
			}
			c.readFile = func(path string) ([]byte, error) {
				reads++
				if reads == 1 && phase == "before-read" {
					replace()
				}
				data, err := os.ReadFile(path)
				if reads == 1 && phase == "after-read" {
					replace()
				}
				return data, err
			}
			got := recordCacheRead(t, c, p).Root
			if phase == "before-read" && got != "new" || phase != "before-read" && got != "old" {
				t.Fatal(got)
			}
			c.mu.Lock()
			info := c.entries[p].info
			c.mu.Unlock()
			if info != nil {
				t.Fatal("unverified load pinned metadata")
			}
			*now = now.Add(c.ttl)
			got = recordCacheRead(t, c, p).Root
			want := "old"
			if phase == "before-read" || phase == "after-read" {
				want = "new"
			}
			if got != want || reads != 2 {
				t.Fatalf("next lookup=%q reads=%d want=%q/2", got, reads, want)
			}
			*now = now.Add(c.ttl)
			recordCacheRead(t, c, p)
			if reads != 2 {
				t.Fatal("stable reread did not capture metadata")
			}
		})
	}
}

func TestSessionRecordCacheNegativeStatRenewal(t *testing.T) {
	caches, _, d, now := sharedRecordFixture(t)
	c := caches.cache(d)
	p := d.partPath("negative", partKey)
	reads, stats := 0, 0
	c.stat = func(p string) (os.FileInfo, error) { stats++; return os.Stat(p) }
	c.readFile = func(p string) ([]byte, error) { reads++; return os.ReadFile(p) }
	read := func() {
		t.Helper()
		if _, _, err := c.readShared(p, func() any { return new(sessionKeyRecord) }); !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
	}
	read()
	if reads != 1 || stats != 1 {
		t.Fatalf("negative load read/stat=%d/%d", reads, stats)
	}
	*now = now.Add(c.ttl)
	read()
	if reads != 1 || stats != 2 || c.stats().revalidated != 1 || c.misses.Load() != 1 || c.hits.Load() != 1 {
		t.Fatalf("negative renewal read/stat=%d/%d stats=%+v", reads, stats, c.stats())
	}
	stableRecordFile(t, p, *now, `{"root":"new"}`)
	*now = now.Add(c.ttl)
	if got := recordCacheRead(t, c, p).Root; got != "new" || reads != 2 || stats != 4 {
		t.Fatalf("creation=%q read/stat=%d/%d", got, reads, stats)
	}
}

func TestSessionRecordCacheNegativeColdLoadUsesStatOnly(t *testing.T) {
	caches, _, d, now := sharedRecordFixture(t)
	c := caches.cache(d)
	p := d.partPath("negative-production", partKey)
	stats := 0
	c.stat = func(path string) (os.FileInfo, error) {
		stats++
		return os.Stat(path)
	}
	before := wsstate.FileIOCounters()
	if _, _, err := c.readShared(p, func() any { return new(sessionKeyRecord) }); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	if stats != 1 {
		t.Fatalf("cold missing stats=%d, want 1", stats)
	}
	if got := recordIODelta(before, "read_file"); got != 0 {
		t.Fatalf("cold missing read_file=%d, want 0", got)
	}

	*now = now.Add(c.ttl)
	before = wsstate.FileIOCounters()
	if _, _, err := c.readShared(p, func() any { return new(sessionKeyRecord) }); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	if stats != 2 || recordIODelta(before, "read_file") != 0 {
		t.Fatalf("negative revalidation stats=%d read_file=%d, want 2/0", stats, recordIODelta(before, "read_file"))
	}

	stableRecordFile(t, p, *now, `{"root":"created"}`)
	*now = now.Add(c.ttl)
	if got := recordCacheRead(t, c, p).Root; got != "created" {
		t.Fatalf("created record=%q", got)
	}
	if stats != 4 {
		t.Fatalf("created record stats=%d, want 4", stats)
	}
}

func TestSessionRecordCacheRenewDoesNotClearExpiryMark(t *testing.T) {
	for _, mode := range []string{"key", "reply"} {
		t.Run(mode, func(t *testing.T) {
			caches, _, d, now := sharedRecordFixture(t)
			c := caches.cache(d)
			p := d.partPath("renew-expired", partKey)
			stableRecordFile(t, p, *now, `{"root":"stable"}`)
			stats := 0
			c.stat = func(path string) (os.FileInfo, error) {
				stats++
				return os.Stat(path)
			}
			if got := recordCacheRead(t, c, p).Root; got != "stable" {
				t.Fatal(got)
			}
			seq := c.seqOf(p)
			if mode == "key" {
				c.expireKey("renew-expired")
			} else {
				c.expireReply(wsmailbox.ReplyID("renew-expired"))
			}
			c.renewIfUnchanged(p, seq)
			stats = 0
			before := wsstate.FileIOCounters()
			if got := recordCacheRead(t, c, p).Root; got != "stable" {
				t.Fatal(got)
			}
			if stats != 1 || recordIODelta(before, "read_file") != 0 {
				t.Fatalf("expired renew stats=%d read_file=%d, want 1/0", stats, recordIODelta(before, "read_file"))
			}
		})
	}
}

func TestSessionRecordCacheWriteThroughCapturesMetadataOnce(t *testing.T) {
	for _, mode := range []string{"put", "install", "installIfUnchanged"} {
		t.Run(mode, func(t *testing.T) {
			caches, _, d, now := sharedRecordFixture(t)
			c := caches.cache(d)
			p := d.partPath("write-through", partKey)
			data := []byte(`{"root":"old"}`)
			stableRecordFile(t, p, *now, string(data))
			switch mode {
			case "put":
				c.put(p, data)
			case "install":
				c.install(p, data, false)
			default:
				c.installIfUnchanged(p, data, false, c.seqOf(p))
			}
			data[0] = ' '
			c.mu.Lock()
			info := c.entries[p].info
			c.mu.Unlock()
			if info != nil {
				t.Fatal("write-through stamped metadata")
			}
			reads, stats := 0, 0
			c.stat = func(p string) (os.FileInfo, error) { stats++; return os.Stat(p) }
			c.readFile = func(p string) ([]byte, error) { reads++; return os.ReadFile(p) }
			recordCacheRead(t, c, p)
			if reads != 0 || stats != 0 {
				t.Fatal("write-through did not copy/cache bytes")
			}
			*now = now.Add(c.ttl)
			recordCacheRead(t, c, p)
			if reads != 1 || stats != 2 {
				t.Fatalf("first expiry read/stat=%d/%d", reads, stats)
			}
			*now = now.Add(c.ttl)
			recordCacheRead(t, c, p)
			if reads != 1 || stats != 3 || c.stats().revalidated != 1 {
				t.Fatalf("second expiry read/stat=%d/%d", reads, stats)
			}
		})
	}
}

func TestSessionRecordCacheLRUBounds(t *testing.T) {
	for _, mode := range []string{"entries", "bytes"} {
		t.Run(mode, func(t *testing.T) {
			caches, _, d, _ := sharedRecordFixture(t)
			payload := []byte(`{"root":"old"}`)
			if mode == "entries" {
				caches.maxEntries = 2
			} else {
				caches.maxBytes = int64(2 * len(payload))
			}
			c := caches.cache(d)
			a, b, z := d.partPath("a", partKey), d.partPath("b", partKey), d.partPath("z", partKey)
			c.put(a, payload)
			c.put(b, payload)
			recordCacheRead(t, c, a) // b becomes cold.
			c.put(z, payload)
			if c.entries[a] == nil || c.entries[b] != nil || c.entries[z] == nil {
				t.Fatal("LRU did not retain recently hit path")
			}
			if len(c.keysForReply(wsmailbox.ReplyID("b"))) != 0 {
				t.Fatal("evicted key retained byReply membership")
			}
			want := sessionRecordCacheStats{entries: 2, bytes: int64(2 * len(payload)), evictions: 1}
			if got := c.stats(); got != want {
				t.Fatalf("stats=%+v want=%+v", got, want)
			}
			// A single oversized entry remains, but all older payloads are evicted.
			if mode == "bytes" {
				huge := make([]byte, 3*len(payload))
				c.put(d.partPath("huge", partKey), huge)
				if got := c.stats(); got.entries != 1 || got.bytes != int64(len(huge)) || got.evictions != 3 {
					t.Fatalf("oversized: %+v", got)
				}
			}
		})
	}
}

func TestSessionRecordCacheEvictionPreservesInflightLoad(t *testing.T) {
	caches, _, d, _ := sharedRecordFixture(t)
	caches.maxEntries = 2
	c := caches.cache(d)
	payload := []byte(`{"root":"old"}`)
	a := d.partPath("cold", partKey)
	slow := d.partPath("slow", partKey)
	c.put(a, payload)
	floor := c.seqFloor
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	var reads atomic.Int64
	c.readFile = func(string) ([]byte, error) {
		if reads.Add(1) == 1 {
			close(entered)
			<-release
		}
		return payload, nil
	}
	var readErr error
	go func() { _, _, readErr = c.readShared(slow, func() any { return new(sessionKeyRecord) }); close(done) }()
	t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "capacity load cleanup", done) })
	wstestutil.WaitSignal(t, "capacity load entered", entered)
	c.put(d.partPath("b", partKey), payload)
	c.put(d.partPath("z", partKey), payload)
	if c.seqFloor != floor {
		t.Fatal("capacity eviction moved sequence floor")
	}
	if len(c.keysForReply(wsmailbox.ReplyID("cold"))) != 0 || len(c.keysForReply(wsmailbox.ReplyID("slow"))) != 1 {
		t.Fatal("resident/loading reverse index")
	}
	unblock()
	wstestutil.WaitSignal(t, "capacity load completed", done)
	if readErr != nil || reads.Load() != 1 || c.seqFloor != floor || c.entries[slow] == nil {
		t.Fatalf("load err=%v reads=%d floor=%d->%d", readErr, reads.Load(), floor, c.seqFloor)
	}
}

func TestSessionRecordCacheEvictionTombstoneFence(t *testing.T) {
	for _, resident := range []bool{false, true} {
		t.Run(fmt.Sprintf("resident=%v", resident), func(t *testing.T) {
			caches, _, d, _ := sharedRecordFixture(t)
			caches.maxEntries = 1
			caches.maxSeqEntries = 2
			c := caches.cache(d)
			p := d.partPath("p", partKey)
			if resident {
				c.put(p, []byte(`{"root":"old"}`))
			}
			stale := c.seqOf(p)
			c.put(p, []byte(`{"root":"new"}`))
			c.put(d.partPath("q", partKey), []byte("{}"))
			floor := c.seqFloor
			if _, ok := c.seq[p]; !ok {
				t.Fatal("missing eviction tombstone")
			}
			c.installIfUnchanged(p, []byte(`{"root":"stale"}`), false, stale)
			if c.entries[p] != nil || c.seqFloor != floor {
				t.Fatal("stale discovery resurrected tombstoned path")
			}
			gen := c.seqGen
			c.put(d.partPath("r", partKey), []byte("{}"))
			if _, ok := c.seq[p]; ok {
				t.Fatal("trim retained tombstone")
			}
			if c.seqFloor != gen+2 {
				t.Fatalf("trim did not advance floor exactly once: gen=%d floor=%d", gen, c.seqFloor)
			}
			c.installIfUnchanged(p, []byte(`{"root":"stale"}`), false, stale)
			if c.entries[p] != nil || len(c.seq) > c.maxSeqEntries {
				t.Fatal("trim admitted stale discovery or exceeded seq bound")
			}
		})
	}
}

func TestSessionRecordCacheCounters(t *testing.T) {
	caches, _, d, now := sharedRecordFixture(t)
	caches.maxEntries = 2
	c := caches.cache(d)
	payload := []byte(`{"root":"old"}`)
	p, q, r := d.partPath("p", partKey), d.partPath("q", partKey), d.partPath("r", partKey)
	stableRecordFile(t, p, *now, string(payload))
	c.put(p, payload)
	c.put(q, payload)
	recordCacheRead(t, c, p)
	c.put(r, payload)
	c.expireKey("p")
	recordCacheRead(t, c, p)
	*now = now.Add(c.ttl)
	recordCacheRead(t, c, p)
	src := NewDashboardSessionSource()
	src.ShareSessionRecords(caches)
	live := src.Counters()
	if live["record_cache_entries"] != 2 || live["record_cache_bytes"] != int64(2*len(payload)) || live["record_cache_evictions"] != 1 || live["record_cache_revalidated"] != 1 {
		t.Fatalf("resident telemetry: %v", live)
	}
	c.forgetIfUnchanged(p, c.seqOf(p))
	c.put(d.partPath("r", partAgenda), payload)
	c.expireReply(wsmailbox.ReplyID("r"))
	if c.stats().invalidations != 1 {
		t.Fatal("expiry counted as invalidation")
	}
	c.forgetReply(wsmailbox.ReplyID("r"))
	got := src.Counters()
	want := map[string]int64{"record_cache_entries": 0, "record_cache_bytes": 0, "record_cache_evictions": 1, "record_cache_revalidated": 1, "record_cache_invalidations": 3, "record_cache_hits": 2, "record_cache_misses": 1}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("%s=%d want=%d (%v)", k, got[k], v, got)
		}
	}
	// Negative entries count as residents; failure drops do not count as
	// explicit invalidations, and must prune reverse-index membership.
	c.putMissing(d.partPath("negative", partKey))
	c.putMissing(d.legacyPath("negative"))
	c.forgetKey("negative")
	if s := c.stats(); s.invalidations != 5 || s.entries != 0 || s.bytes != 0 {
		t.Fatalf("negative invalidation: %+v", s)
	}
	bad := d.partPath("bad", partKey)
	c.put(bad, []byte("{"))
	if _, _, err := c.readShared(bad, func() any { return new(sessionKeyRecord) }); err == nil {
		t.Fatal("invalid JSON accepted")
	}
	if s := c.stats(); s.invalidations != 5 || s.entries != 0 || s.bytes != 0 || len(c.keysForReply(wsmailbox.ReplyID("bad"))) != 0 {
		t.Fatalf("failure drop: %+v", s)
	}
	plain := NewDashboardSessionSource().Counters()
	for _, k := range []string{"record_cache_entries", "record_cache_bytes", "record_cache_evictions", "record_cache_revalidated", "record_cache_invalidations"} {
		v, ok := plain[k]
		if !ok || v != 0 {
			t.Fatalf("unshared %s=%d present=%v", k, v, ok)
		}
	}
}

func TestSessionRecordCacheExpireFencesInflight(t *testing.T) {
	for _, mode := range []string{"key", "reply"} {
		for _, resident := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/resident=%v", mode, resident), func(t *testing.T) {
				caches, store, d, now := sharedRecordFixture(t)
				c := caches.cache(d)
				key := "expire-inflight"
				p := d.partPath(key, partKey)
				stableRecordFile(t, p, *now, `{"root":"old"}`)
				if resident {
					c.put(p, []byte(`{"root":"old"}`))
					c.expireKey(key)
				}
				floor := c.seqFloor
				entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
				var once sync.Once
				unblock := func() { once.Do(func() { close(release) }) }
				var reads atomic.Int64
				c.readFile = func(p string) ([]byte, error) {
					data, err := os.ReadFile(p)
					if reads.Add(1) == 1 {
						close(entered)
						<-release
					}
					return data, err
				}
				var got any
				var readErr error
				go func() { _, got, readErr = c.readShared(p, func() any { return new(sessionKeyRecord) }); close(done) }()
				t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "expire load cleanup", done) })
				wstestutil.WaitSignal(t, "expire old bytes captured", entered)
				if err := store.writeFileAtomic(p, []byte(`{"root":"new"}`)); err != nil {
					t.Fatal(err)
				}
				if mode == "key" {
					c.expireKey(key)
				} else {
					c.expireReply(wsmailbox.ReplyID(key))
				}
				if c.seqFloor != floor || len(c.keysForReply(wsmailbox.ReplyID(key))) != 1 {
					t.Fatal("expiry changed floor or reverse index")
				}
				unblock()
				wstestutil.WaitSignal(t, "expire load retried", done)
				if readErr != nil || got.(*sessionKeyRecord).Root != "new" || reads.Load() != 2 || c.stats().invalidations != 0 {
					encoded, _ := json.Marshal(got)
					t.Fatalf("expired load=%s err=%v reads=%d stats=%+v", encoded, readErr, reads.Load(), c.stats())
				}
			})
		}
	}
}

func TestSessionRecordCacheEvictionKeepsSiblingReplyIndex(t *testing.T) {
	caches, _, d, _ := sharedRecordFixture(t)
	caches.maxEntries = 2
	c := caches.cache(d)
	key := "sibling"
	c.putMissing(d.partPath(key, partKey))
	c.putMissing(d.partPath(key, partAgenda))
	c.putMissing(d.partPath("other", partKey))
	if len(c.keysForReply(wsmailbox.ReplyID(key))) != 1 {
		t.Fatal("eviction pruned key with another resident part")
	}
	c.putMissing(d.partPath("another", partKey))
	if len(c.keysForReply(wsmailbox.ReplyID(key))) != 0 {
		t.Fatal("eviction retained key without resident/loading paths")
	}
	if got := c.stats(); got.entries != 2 || got.bytes != 0 || got.evictions != 2 {
		t.Fatalf("negative entry caps: %+v", got)
	}
}
