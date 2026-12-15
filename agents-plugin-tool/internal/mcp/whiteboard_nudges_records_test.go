package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func sharedNudgeFixture(t *testing.T) (*WhiteboardNudges, *sessionRecordCache, nudgeTarget, string, *time.Time) {
	t.Helper()
	n, target, path := nudgeCacheFixture(t)
	now := time.Now()
	caches := NewSessionRecordCaches()
	caches.now = func() time.Time { return now }
	t.Cleanup(func() { _ = caches.Close() })
	n.ShareSessionRecords(caches)
	t.Cleanup(n.Close)
	return n, caches.cache(n.dirs()), target, path, &now
}

func TestWhiteboardNudgeSharedPokesAndRecoveryUseRAM(t *testing.T) {
	n, c, target, _, now := sharedNudgeFixture(t)
	targets := []nudgeTarget{target}
	for i := range 12 {
		next := nudgeTarget{fmt.Sprintf("shared-nudge-%02d", i), target.root}
		nudgeWriteJSON(t, n.dirs().partPath(next.key, partKey), sessionKeyRecord{SchemaVersion: 2, Scope: string(roleLead), Root: next.root})
		targets = append(targets, next)
	}
	for _, target := range targets {
		ageNudgeKeyDir(t, n, target.key)
		recordCacheRead(t, c, n.dirs().partPath(target.key, partKey))
	}
	ageNudgeRoots(t, n)
	poke := func() {
		t.Helper()
		before := wsstate.FileIOCounters()
		for _, target := range targets {
			if !n.discoverTarget(target) {
				t.Fatalf("warm poke rejected %v", target)
			}
		}
		if got := recordIODelta(before, ""); got != 0 {
			t.Fatalf("pokes over %d cached keys: all-site I/O=%d", len(targets), got)
		}
	}
	poke()
	if got := n.discover(); len(got) != len(targets) {
		t.Fatalf("cold recovery found %d targets", len(got))
	}
	if len(n.known) != len(targets) {
		t.Fatalf("cold recovery known=%d, want %d eligible leads", len(n.known), len(targets))
	}
	if st := c.stats(); st.evictions != 0 {
		t.Fatalf("cold discovery evicted %d shared cache entries", st.evictions)
	}
	before := wsstate.FileIOCounters()
	if got := n.discover(); len(got) != len(targets) {
		t.Fatalf("warm recovery found %d targets", len(got))
	}
	after := wsstate.FileIOCounters()
	if stats, reads, dirs := wsstateOpDelta(before, after, "stat"), wsstateOpDelta(before, after, "read_file"), wsstateOpDelta(before, after, "read_dir"); stats != 2 || reads != 0 || dirs != 0 {
		t.Fatalf("warm recovery: stat=%d read_file=%d read_dir=%d, want 2, 0, 0", stats, reads, dirs)
	}
	poke()
	// Discovery never renews sessionRecordCache TTL; after expiry, warm recovery
	// still runs 2 root stats, and pokes revalidate by stat without reading files.
	*now = now.Add(c.ttl + time.Second)
	before = wsstate.FileIOCounters()
	if got := n.discover(); len(got) != len(targets) {
		t.Fatalf("warm recovery after TTL found %d targets", len(got))
	}
	after = wsstate.FileIOCounters()
	if stats, reads, dirs := wsstateOpDelta(before, after, "stat"), wsstateOpDelta(before, after, "read_file"), wsstateOpDelta(before, after, "read_dir"); stats != 2 || reads != 0 || dirs != 0 {
		t.Fatalf("warm recovery after TTL: stat=%d read_file=%d read_dir=%d, want 2, 0, 0", stats, reads, dirs)
	}
	before = wsstate.FileIOCounters()
	for _, target := range targets {
		if !n.discoverTarget(target) {
			t.Fatalf("revalidated poke rejected %v", target)
		}
	}
	if stats, reads, dirs := recordIODelta(before, "stat"), recordIODelta(before, "read_file"), recordIODelta(before, "read_dir"); stats != int64(len(targets)) || reads != 0 || dirs != 0 {
		t.Fatalf("revalidated pokes: stat=%d read_file=%d read_dir=%d, want %d, 0, 0", stats, reads, dirs, len(targets))
	}
	poke()
}

func TestWhiteboardNudgeSharedWarmRecoveryLeavesCacheAndBothLayoutsValid(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprint("legacy=", legacy), func(t *testing.T) {
			n, c, target, path, now := sharedNudgeFixture(t)
			if legacy {
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.RemoveAll(n.dirs().keyDir(target.key)); err != nil {
					t.Fatal(err)
				}
				path = n.dirs().legacyPath(target.key)
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, data, 0o600); err != nil {
					t.Fatal(err)
				}
				backdateMtime(t, path, time.Hour)
			} else {
				ageNudgeKeyDir(t, n, target.key)
			}
			ageNudgeRoots(t, n)

			var lineageReads int
			n.read = func(p string, newValue func() any) ([]byte, any, error) {
				lineageReads++
				return readRecordFile(p, newValue)
			}
			want := map[nudgeTarget]time.Time{target: {}}
			if got := n.discover(); !reflect.DeepEqual(got, want) {
				t.Fatalf("cold: got=%v want=%v", got, want)
			}
			wantColdReads := 1
			if legacy {
				wantColdReads = 2
			}
			if lineageReads != wantColdReads || len(n.known) != 1 || c.stats().entries != 0 {
				t.Fatalf("cold: lineageReads=%d known=%d cacheEntries=%d, want %d, 1, 0", lineageReads, len(n.known), c.stats().entries, wantColdReads)
			}

			*now = now.Add(c.ttl + time.Second)
			before := wsstate.FileIOCounters()
			if got := n.discover(); !reflect.DeepEqual(got, want) {
				t.Fatalf("warm: got=%v want=%v", got, want)
			}
			after := wsstate.FileIOCounters()
			if lineageReads != wantColdReads || wsstateOpDelta(before, after, "stat") != 2 || wsstateOpDelta(before, after, "read_file") != 0 || wsstateOpDelta(before, after, "read_dir") != 0 {
				t.Fatalf("warm: lineageReads=%d stat=%d read_file=%d read_dir=%d", lineageReads, wsstateOpDelta(before, after, "stat"), wsstateOpDelta(before, after, "read_file"), wsstateOpDelta(before, after, "read_dir"))
			}

			// Pokes resolve through shared cache without invoking bulk lineage n.read.
			if !n.discoverTarget(target) || lineageReads != wantColdReads {
				t.Fatalf("first poke: lineageReads=%d", lineageReads)
			}
			before = wsstate.FileIOCounters()
			if !n.discoverTarget(target) || recordIODelta(before, "") != 0 {
				t.Fatal("warm poke failed to use shared cache")
			}
		})
	}
}

func TestWhiteboardNudgeSharedDiscoveryIsolatesCache(t *testing.T) {
	for _, action := range []string{"empty", "write-through", "forget"} {
		t.Run(action, func(t *testing.T) {
			n, c, target, path, _ := sharedNudgeFixture(t)
			newer, err := json.Marshal(sessionKeyRecord{SchemaVersion: 2, Scope: string(roleDelegate), Root: target.root, Note: "newer"})
			if err != nil {
				t.Fatal(err)
			}
			n.read = func(p string, newValue func() any) ([]byte, any, error) {
				data, v, err := readRecordFile(p, newValue)
				if err == nil {
					switch action {
					case "write-through":
						c.put(p, newer)
					case "forget":
						c.put(p, newer)
						c.forgetKey(target.key)
					}
				}
				return data, v, err
			}
			got := n.discover()
			if !reflect.DeepEqual(got, map[nudgeTarget]time.Time{target: {}}) || len(n.known) != 1 {
				t.Fatalf("discover=%v known=%v", got, n.known)
			}
			c.mu.Lock()
			entry := c.entries[path]
			c.mu.Unlock()
			if action == "empty" || action == "forget" {
				if entry != nil {
					t.Fatalf("%s: discovery polluted shared cache with %+v", action, entry)
				}
				return
			}
			if entry == nil || entry.missing || !bytes.Equal(entry.data, newer) {
				t.Fatalf("discovery overwrote newer write-through: entry=%+v", entry)
			}
			reads := 0
			c.readFile = func(p string) ([]byte, error) { reads++; return wsstate.ReadFile(p) }
			if got := recordCacheRead(t, c, path); reads != 0 || got.Note != "newer" {
				t.Fatalf("shared cache lost write-through: reads=%d got=%+v", reads, got)
			}
		})
	}
}

func TestWhiteboardNudgeSharedNegativePokeRechecksOnce(t *testing.T) {
	for _, created := range []bool{true, false} {
		t.Run(fmt.Sprint("created=", created), func(t *testing.T) {
			n, c, target, path, _ := sharedNudgeFixture(t)
			n.discover()
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			c.forgetKey(target.key)
			if _, _, err := loadRecordWith(n.dirs(), target.key, partKey, nil, c.read); err != errSessionNotFound {
				t.Fatalf("prime negative: %v", err)
			}
			if created {
				// External creation after both cached negatives, without advancing TTL.
				nudgeWriteJSON(t, path, sessionKeyRecord{SchemaVersion: 2, Scope: string(roleLead), Root: target.root})
			}
			before := wsstate.FileIOCounters()
			if got := n.discoverTarget(target); got != created {
				t.Fatalf("poke=%v, want %v", got, created)
			}
			// Production missing loads cost one stat each; a created split key adds
			// its read and post-stat after the pre-stat.
			wantIO := int64(2)
			if created {
				wantIO = 3
			}
			wantReads := int64(0)
			if created {
				wantReads = 1
			}
			if recordIODelta(before, "") != wantIO || recordIODelta(before, "read_file") != wantReads {
				t.Fatalf("negative recheck: all-site I/O=%d read_file=%d, want %d and %d", recordIODelta(before, ""), recordIODelta(before, "read_file"), wantIO, wantReads)
			}
			if _, known := n.known[target.key]; known != created {
				t.Fatalf("known after recheck=%v, want %v", known, created)
			}
			if !created {
				if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("deleted key resurrected: %v", err)
				}
			}
		})
	}
}

func TestWhiteboardNudgeSharedExpiredDeletionAndUnreadable(t *testing.T) {
	t.Parallel()

	for _, failure := range []string{"deleted", "transient", "malformed"} {
		t.Run(failure, func(t *testing.T) {
			n, c, target, path, now := sharedNudgeFixture(t)
			n.discover()
			// Prewarm the shared poke cache explicitly since discovery is cache-isolated.
			recordCacheRead(t, c, path)
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			*now = now.Add(c.ttl)
			reads := 0
			c.readFile = func(p string) ([]byte, error) {
				reads++
				switch failure {
				case "transient":
					return nil, fs.ErrPermission
				case "malformed":
					return []byte("{"), nil
				default:
					return wsstate.ReadFile(p)
				}
			}
			if n.discoverTarget(target) {
				t.Fatal("failed identity scheduled")
			}
			want := 1
			if failure == "deleted" {
				want = 4 // initial split/legacy miss, then exactly one split/legacy recheck
			}
			if reads != want || len(n.known) != 0 {
				t.Fatalf("reads=%d known=%v", reads, n.known)
			}
		})
	}
}

func TestWhiteboardNudgeSharedDeliveryInitialCachedFinalFresh(t *testing.T) {
	f := newNudgeFixture(t)
	caches := NewSessionRecordCaches()
	t.Cleanup(func() { _ = caches.Close() })
	caches.now = func() time.Time { return nudgeNow }
	f.n.ShareSessionRecords(caches)
	c := caches.cache(f.n.dirs())
	path := f.n.dirs().partPath(f.target.key, partKey)
	recordCacheRead(t, c, path)
	if _, err := wsdashboard.ReadRegistration(f.n.dir, f.row.ReplyID); err != nil {
		t.Fatal(err)
	}
	before := wsstate.FileIOCounters()
	gate := f.n.deliveryGate(f.target)
	if got := recordIODelta(before, ""); got != 0 {
		t.Fatalf("warm initial gate: all-site I/O=%d, want zero", got)
	}
	if !gate() {
		t.Fatal("fresh unchanged identity rejected")
	}
	f.record.HarnessSession = "external-replacement"
	nudgeWriteJSON(t, path, f.record)
	before = wsstate.FileIOCounters()
	if gate() {
		t.Fatal("cached initial identity hid external harness replacement")
	}
	if got := recordIODelta(before, "read_file"); got != 1 {
		t.Fatalf("final identity read %d files, want one fresh key read", got)
	}
	if recordCacheRead(t, c, path).HarnessSession == f.record.HarnessSession {
		t.Fatal("fixture did not retain the old cached identity")
	}
}

func TestWhiteboardNudgeSharedDiscoveryReplacementQuietAndPrecedence(t *testing.T) {
	n, c, target, path, _ := sharedNudgeFixture(t)
	ageNudgeKeyDir(t, n, target.key)
	ageNudgeRoots(t, n)
	want := map[nudgeTarget]time.Time{target: {}}
	if got := n.discover(); !reflect.DeepEqual(got, want) || len(n.known) != 1 {
		t.Fatalf("cold: got=%v known=%v", got, n.known)
	}

	// Equal-size, equal-mtime rename inside sessions/<key>/ leaves sessions/ root
	// stamp untouched: warm discovery skips re-reading, while poke and final
	// authority read key.json afresh and reject the mutated role.
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	replaced := strings.Replace(string(raw), `"lead"`, `"xxxx"`, 1)
	if len(replaced) != len(raw) {
		t.Fatal("fixture replacement changed size")
	}
	tmp := path + ".new"
	if err := os.WriteFile(tmp, []byte(replaced), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(tmp, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
	var lineageReads int
	n.read = func(p string, newValue func() any) ([]byte, any, error) {
		lineageReads++
		return readRecordFile(p, newValue)
	}
	if got := n.discover(); !reflect.DeepEqual(got, want) || lineageReads != 0 {
		t.Fatalf("warm rename inside key dir: got=%v lineageReads=%d", got, lineageReads)
	}
	if n.discoverTarget(target) {
		t.Fatal("shared poke accepted same-size same-mtime replacement")
	}
	if lineageReads != 0 {
		t.Fatalf("shared poke invoked bulk lineage n.read: %d", lineageReads)
	}
	if _, ok := n.identity(target); ok {
		t.Fatal("final authority accepted same-size same-mtime replacement")
	}

	// Restore lead and verify FileCacheRacyWindow on the root stamp keeps the
	// next pass re-listing until roots age outside the racy window.
	nudgeWriteJSON(t, path, sessionKeyRecord{SchemaVersion: 2, Scope: string(roleLead), Root: target.root})
	c.forgetKey(target.key)
	now := time.Now()
	if err := os.Chtimes(n.dirs().sessions, now, now); err != nil {
		t.Fatal(err)
	}
	if got := n.discover(); !reflect.DeepEqual(got, want) {
		t.Fatalf("racy-root discover: got=%v want=%v", got, want)
	}
	ioBefore := wsstate.FileIOCounters()
	if got := n.discover(); !reflect.DeepEqual(got, want) {
		t.Fatalf("racy-root re-list: got=%v want=%v", got, want)
	}
	if dirs := wsstateOpDelta(ioBefore, wsstate.FileIOCounters(), "read_dir"); dirs == 0 {
		t.Fatal("racy root stamp skipped re-listing on next pass")
	}
	ageNudgeRoots(t, n)
	if got := n.discover(); !reflect.DeepEqual(got, want) {
		t.Fatalf("aged settle: got=%v want=%v", got, want)
	}
	ioBefore = wsstate.FileIOCounters()
	if got := n.discover(); !reflect.DeepEqual(got, want) {
		t.Fatalf("warm after age: got=%v want=%v", got, want)
	}
	ioAfter := wsstate.FileIOCounters()
	if wsstateOpDelta(ioBefore, ioAfter, "read_dir") != 0 || wsstateOpDelta(ioBefore, ioAfter, "read_file") != 0 || wsstateOpDelta(ioBefore, ioAfter, "stat") != 2 {
		t.Fatalf("warm after age I/O: stat=%d read_dir=%d read_file=%d", wsstateOpDelta(ioBefore, ioAfter, "stat"), wsstateOpDelta(ioBefore, ioAfter, "read_dir"), wsstateOpDelta(ioBefore, ioAfter, "read_file"))
	}

	// Split-over-legacy precedence: an unsupported split file shadows a valid
	// legacy record without falling back; removing the split dir restores legacy.
	shadow := nudgeTarget{"shadow-precedence-lead", target.root}
	nudgeWriteJSON(t, n.dirs().legacyPath(shadow.key), sessionKeyRecord{SchemaVersion: 2, Scope: string(roleLead), Root: target.root})
	wantBoth := map[nudgeTarget]time.Time{target: {}, shadow: {}}
	if got := n.discover(); !reflect.DeepEqual(got, wantBoth) || len(n.known) != 2 {
		t.Fatalf("legacy shadow base: got=%v known=%v", got, n.known)
	}
	nudgeWriteJSON(t, n.dirs().partPath(shadow.key, partKey), sessionKeyRecord{SchemaVersion: 999, Scope: string(roleLead), Root: target.root})
	if got := n.discover(); !reflect.DeepEqual(got, want) || len(n.known) != 1 || n.discoverTarget(shadow) {
		t.Fatalf("unsupported split fell back to legacy: got=%v known=%v", got, n.known)
	}
	if err := os.RemoveAll(n.dirs().keyDir(shadow.key)); err != nil {
		t.Fatal(err)
	}
	c.forgetKey(shadow.key)
	if got := n.discover(); !reflect.DeepEqual(got, wantBoth) || len(n.known) != 2 || !n.discoverTarget(shadow) {
		t.Fatalf("split removal did not restore valid legacy record: got=%v known=%v", got, n.known)
	}
}

func TestWhiteboardNudgeSharedColdDiscoveryPreservesHotCacheAndReopensV2(t *testing.T) {
	n, c, target, path, _ := sharedNudgeFixture(t)
	d := n.dirs()

	// Prewarm real hot entries in sessionRecordCache before cold discovery.
	const hotDelegates = 8
	hotPaths := []string{path}
	for i := range hotDelegates {
		key := fmt.Sprintf("hot-delegate-%02d", i)
		p := d.partPath(key, partKey)
		nudgeWriteJSON(t, p, sessionKeyRecord{SchemaVersion: 2, Scope: string(roleDelegate), Root: target.root})
		ageNudgeKeyDir(t, n, key)
		hotPaths = append(hotPaths, p)
	}
	ageNudgeKeyDir(t, n, target.key)
	for _, p := range hotPaths {
		recordCacheRead(t, c, p)
	}

	// Populate >4096 synthetic cold delegates across both legacy and split layouts
	// so cold reads would exceed maxEntries (2048) and maxSeqEntries (4096) if
	// discovery touched sessionRecordCache.
	const coldLegacyDelegates = 4050
	const coldSplitDelegates = 50
	if err := os.MkdirAll(d.legacy, 0o700); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	for i := range coldLegacyDelegates {
		key := fmt.Sprintf("cold-legacy-delegate-%04d", i)
		p := d.legacyPath(key)
		data := fmt.Appendf(nil, `{"schema_version":2,"scope":%q,"root":%q}`, string(roleDelegate), target.root)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	for i := range coldSplitDelegates {
		key := fmt.Sprintf("cold-split-delegate-%03d", i)
		p := d.partPath(key, partKey)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		data := fmt.Appendf(nil, `{"schema_version":2,"scope":%q,"root":%q}`, string(roleDelegate), target.root)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		ageNudgeKeyDir(t, n, key)
	}
	ageNudgeRoots(t, n)

	const totalKeys = 1 + hotDelegates + coldLegacyDelegates + coldSplitDelegates
	if totalKeys <= 4096 {
		t.Fatalf("fixture totalKeys=%d, want >4096", totalKeys)
	}

	c.mu.Lock()
	beforeEntries := len(c.entries)
	beforeEvictions := c.evictions
	beforeSeqLen := len(c.seq)
	beforeSeqGen := c.seqGen
	beforeSeqFloor := c.seqFloor
	beforeSeqs := make(map[string]uint64, len(hotPaths))
	for _, p := range hotPaths {
		if c.entries[p] == nil {
			c.mu.Unlock()
			t.Fatalf("hot entry %s missing before discovery", p)
		}
		beforeSeqs[p] = c.seq[p]
	}
	c.mu.Unlock()

	var lineageReads int
	n.read = func(p string, newValue func() any) ([]byte, any, error) {
		lineageReads++
		return readRecordFile(p, newValue)
	}

	want := map[nudgeTarget]time.Time{target: {}}
	if got := n.discover(); !reflect.DeepEqual(got, want) {
		t.Fatalf("cold discovery: got=%v want=%v", got, want)
	}
	if len(n.known) != 1 {
		t.Fatalf("cold discovery known=%d, want 1 eligible lead only", len(n.known))
	}
	if _, ok := n.known[target.key]; !ok {
		t.Fatalf("eligible lead %q missing from n.known", target.key)
	}
	const wantColdReads = totalKeys + coldLegacyDelegates
	if lineageReads != wantColdReads {
		t.Fatalf("cold discovery lineageReads=%d, want %d", lineageReads, wantColdReads)
	}

	c.mu.Lock()
	afterEntries := len(c.entries)
	afterEvictions := c.evictions
	afterSeqLen := len(c.seq)
	afterSeqGen := c.seqGen
	afterSeqFloor := c.seqFloor
	missingHot := ""
	seqChanged := ""
	for _, p := range hotPaths {
		if c.entries[p] == nil {
			missingHot = p
			break
		}
		if c.seq[p] != beforeSeqs[p] {
			seqChanged = p
			break
		}
	}
	c.mu.Unlock()
	if missingHot != "" || seqChanged != "" {
		t.Fatalf("cold discovery disturbed hot entry: missing=%q seqChanged=%q", missingHot, seqChanged)
	}
	if afterEntries != beforeEntries || afterEvictions != beforeEvictions || afterSeqLen != beforeSeqLen || afterSeqGen != beforeSeqGen || afterSeqFloor != beforeSeqFloor {
		t.Fatalf("cold discovery polluted sessionRecordCache: entries=%d->%d evictions=%d->%d seqLen=%d->%d seqGen=%d->%d seqFloor=%d->%d",
			beforeEntries, afterEntries, beforeEvictions, afterEvictions, beforeSeqLen, afterSeqLen, beforeSeqGen, afterSeqGen, beforeSeqFloor, afterSeqFloor)
	}

	// Hot entry stays immediately servable by poke with zero I/O.
	before := wsstate.FileIOCounters()
	if !n.discoverTarget(target) || recordIODelta(before, "") != 0 {
		t.Fatal("hot lead evicted or unreadable after cold discovery")
	}

	// Warm pass: zero ReadDir, zero read_file, only two root stats.
	lineageReads = 0
	before = wsstate.FileIOCounters()
	if got := n.discover(); !reflect.DeepEqual(got, want) || len(n.known) != 1 {
		t.Fatalf("warm discovery: got=%v known=%v", got, n.known)
	}
	after := wsstate.FileIOCounters()
	if lineageReads != 0 || wsstateOpDelta(before, after, "read_dir") != 0 || wsstateOpDelta(before, after, "read_file") != 0 || wsstateOpDelta(before, after, "stat") != 2 {
		t.Fatalf("warm discovery I/O: lineageReads=%d stat=%d read_dir=%d read_file=%d",
			lineageReads, wsstateOpDelta(before, after, "stat"), wsstateOpDelta(before, after, "read_dir"), wsstateOpDelta(before, after, "read_file"))
	}

	// Reopen a fresh SessionRecordCaches + WhiteboardNudges with 1 delta key added:
	// persisted session-lineage.db v2 serves the >4096 unchanged keys with O(delta) reads.
	n.Close()
	if err := n.records.Close(); err != nil {
		t.Fatal(err)
	}
	delta := nudgeTarget{"delta-reopen-lead", target.root}
	nudgeWriteJSON(t, d.partPath(delta.key, partKey), sessionKeyRecord{SchemaVersion: 2, Scope: string(roleLead), Root: delta.root})
	ageNudgeKeyDir(t, n, delta.key)
	ageNudgeRoots(t, n)

	caches2 := NewSessionRecordCaches()
	t.Cleanup(func() { _ = caches2.Close() })
	n2 := NewWhiteboardNudges(n.dir, nil, io.Discard)
	t.Cleanup(n2.Close)
	n2.ShareSessionRecords(caches2)

	var reopenedReads int
	n2.read = func(p string, newValue func() any) ([]byte, any, error) {
		reopenedReads++
		return readRecordFile(p, newValue)
	}
	wantReopened := map[nudgeTarget]time.Time{target: {}, delta: {}}
	before = wsstate.FileIOCounters()
	if got := n2.discover(); !reflect.DeepEqual(got, wantReopened) {
		t.Fatalf("reopened discovery: got=%v want=%v", got, wantReopened)
	}
	after = wsstate.FileIOCounters()
	if len(n2.known) != 2 {
		t.Fatalf("reopened known=%d, want 2 eligible leads", len(n2.known))
	}
	if reopenedReads != 1 || wsstateOpDelta(before, after, "read_file") != 1 {
		t.Fatalf("reopened discovery did not use v2 O(delta) reads: reopenedReads=%d read_file=%d", reopenedReads, wsstateOpDelta(before, after, "read_file"))
	}

	reopenedReads = 0
	before = wsstate.FileIOCounters()
	if got := n2.discover(); !reflect.DeepEqual(got, wantReopened) || len(n2.known) != 2 {
		t.Fatalf("reopened warm discovery: got=%v known=%v", got, n2.known)
	}
	after = wsstate.FileIOCounters()
	if reopenedReads != 0 || wsstateOpDelta(before, after, "read_dir") != 0 || wsstateOpDelta(before, after, "read_file") != 0 || wsstateOpDelta(before, after, "stat") != 2 {
		t.Fatalf("reopened warm discovery I/O: reopenedReads=%d stat=%d read_dir=%d read_file=%d",
			reopenedReads, wsstateOpDelta(before, after, "stat"), wsstateOpDelta(before, after, "read_dir"), wsstateOpDelta(before, after, "read_file"))
	}
}
