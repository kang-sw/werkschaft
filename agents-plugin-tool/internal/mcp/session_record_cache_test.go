package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func sharedRecordFixture(t *testing.T) (*SessionRecordCaches, *sessionStore, sessionDirs, *time.Time) {
	t.Helper()
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	now := time.Now().Truncate(time.Second)
	caches := NewSessionRecordCaches()
	caches.now = func() time.Time { return now }
	store := newSessionStore()
	store.records, store.now = caches, caches.now
	d, err := store.dirs()
	if err != nil {
		t.Fatal(err)
	}
	return caches, store, d, &now
}

func recordIOCount(counts map[string]int64, op string) int64 {
	var total int64
	for site, n := range counts {
		if strings.HasPrefix(site, "file_io_site:") && (op == "" || strings.HasSuffix(site, ":"+op)) {
			total += n
		}
	}
	return total
}

func recordIODelta(before map[string]int64, op string) int64 {
	return recordIOCount(wsstate.FileIOCounters(), op) - recordIOCount(before, op)
}

func recordCacheRead(t *testing.T, c *sessionRecordCache, path string) *sessionKeyRecord {
	t.Helper()
	_, v, err := c.read(path, func() any { return new(sessionKeyRecord) })
	if err != nil {
		t.Fatal(err)
	}
	return v.(*sessionKeyRecord)
}

func TestSessionRecordCacheServersAndWriteThrough(t *testing.T) {
	caches, external, d, now := sharedRecordFixture(t)
	external.records = nil // The independent stdio writer never joins daemon RAM.
	var keys []string
	for range 3 {
		key, err := external.mint("/work", roleLead, "")
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, key)
	}
	// Mirror the option shapes of proxy, CLI, mini, hosted render and lead mail.
	options := []ServerOptions{
		{BoardOwner: true, OwnerPID: os.Getpid()},
		{BoardOwner: true, Harness: "codex"},
		{RecordReader: emptyRecordReader{}},
		{Harness: "claude", RecordReader: emptyRecordReader{}},
		{},
	}
	var servers []*Server
	for _, opts := range options {
		opts.SessionRecords = caches
		opts.Env = []string{"WS_CACHE_HOME=" + os.Getenv("WS_CACHE_HOME"), "WS_CONFIG_HOME=" + os.Getenv("WS_CONFIG_HOME"), "WS_MCP_NO_DASHBOARD=1"}
		server := NewServerWithOptions(opts)
		t.Cleanup(server.Close)
		server.sessions.now = caches.now
		if _, err := server.sessions.dirs(); err != nil {
			t.Fatal(err)
		}
		servers = append(servers, server)
	}
	c := caches.cache(d)
	pathReads := map[string]int{}
	c.readFile = func(path string) ([]byte, error) {
		pathReads[path]++
		return wsstate.ReadFile(path)
	}
	for window := range 2 {
		before := wsstate.FileIOCounters()
		for _, server := range servers {
			for _, key := range keys {
				got, err := server.resolveSession(sessionAccess{mode: sessionAccessLookup, key: key})
				if err != nil || !got.found || got.root != "/work" {
					t.Fatalf("resolve = %+v, %v", got, err)
				}
			}
		}
		if got := recordIODelta(before, "read_file"); got != int64(len(keys)) {
			t.Fatalf("window %d all-site reads = %d, want %d", window, got, len(keys))
		}
		for _, key := range keys {
			if got := pathReads[d.partPath(key, partKey)]; got != window+1 {
				t.Fatalf("key reads = %d", got)
			}
		}
		if window == 0 {
			*now = now.Add(3 * time.Second)
		}
	}
	key := keys[0]
	if err := servers[0].sessions.setAgenda(key, "shared", json.RawMessage(`{"answer":42}`)); err != nil {
		t.Fatal(err)
	}
	before := wsstate.FileIOCounters()
	for _, server := range servers {
		rec, err := server.sessions.readStateWithError(key, partAgenda)
		if err != nil || string(rec.Agenda["shared"]) != `{"answer":42}` {
			t.Fatalf("agenda = %+v, %v", rec.Agenda, err)
		}
		// Mutating a store read must not mutate another caller's snapshot.
		rec.Agenda["shared"][0] = ' '
	}
	if got := recordIODelta(before, ""); got != 0 {
		t.Fatalf("write-through reads touched files: %d", got)
	}
}

func TestSessionRecordCacheSingleFlightAndWriteOrdering(t *testing.T) {
	caches, _, d, _ := sharedRecordFixture(t)
	c := caches.cache(d)
	path := d.partPath("ordered-key", partKey)
	entered, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	var calls atomic.Int64
	c.readFile = func(string) ([]byte, error) {
		calls.Add(1)
		close(entered)
		<-release
		return []byte(`{"root":"old"}`), nil
	}
	const readers = 12
	done := make(chan struct{})
	var wg sync.WaitGroup
	results := make(chan string, readers)
	wg.Add(readers)
	for range readers {
		go func() {
			defer wg.Done()
			_, v, err := c.read(path, func() any { return new(sessionKeyRecord) })
			if err != nil {
				results <- err.Error()
				return
			}
			results <- v.(*sessionKeyRecord).Root
		}()
	}
	go func() { wg.Wait(); close(done) }()
	t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "record readers complete", done) })
	wstestutil.WaitSignal(t, "load entered", entered)
	c.put(path, []byte(`{"root":"new"}`))
	unblock()
	wstestutil.WaitSignal(t, "ordered read completion", done)
	for range readers {
		if got := <-results; got != "new" {
			t.Fatalf("slow load returned %q", got)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("loads = %d", calls.Load())
	}
	if got := recordCacheRead(t, c, path).Root; got != "new" {
		t.Fatalf("installed root %q", got)
	}
}

func TestSessionRecordCacheFailuresAndNegatives(t *testing.T) {
	caches, _, d, now := sharedRecordFixture(t)
	c := caches.cache(d)
	path := d.partPath("retry-key", partKey)
	calls := 0
	c.readFile = func(string) ([]byte, error) {
		calls++
		switch calls {
		case 1:
			return nil, fs.ErrPermission
		case 2:
			return []byte("{"), nil
		case 3:
			return nil, fs.ErrNotExist
		default:
			return []byte(`{"root":"ok"}`), nil
		}
	}
	newValue := func() any { return new(sessionKeyRecord) }
	for _, want := range []error{fs.ErrPermission, nil, fs.ErrNotExist, fs.ErrNotExist} {
		_, _, err := c.read(path, newValue)
		if want == nil {
			if err == nil {
				t.Fatal("malformed JSON accepted")
			}
		} else if !errors.Is(err, want) {
			t.Fatalf("error = %v, want %v", err, want)
		}
	}
	if calls != 3 {
		t.Fatalf("failure retries/negative load count = %d", calls)
	}
	*now = now.Add(3 * time.Second)
	// The synthetic reader now exposes a created record. Supply its metadata
	// too: a still-missing negative is renewed by stat without calling read.
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"root":"ok"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := recordCacheRead(t, c, path).Root; got != "ok" {
		t.Fatalf("after TTL = %q", got)
	}
	if calls != 4 {
		t.Fatalf("calls = %d", calls)
	}
}

func TestSessionRecordCacheExternalConvergence(t *testing.T) {
	caches, store, d, now := sharedRecordFixture(t)
	key, err := store.mint("/old", roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	c := caches.cache(d)
	path := d.partPath(key, partKey)
	beforeBytes, _, err := c.read(path, func() any { return new(sessionKeyRecord) })
	if err != nil {
		t.Fatal(err)
	}
	external := newSessionStore()
	// The unshared writer does a fresh locked read, retaining unrelated fields.
	if err := external.mutateRecordParts(key, partKey, partKey, func(r *sessionRecord) error { r.Root = "/new"; return nil }); err != nil {
		t.Fatal(err)
	}
	before := wsstate.FileIOCounters()
	if got := recordCacheRead(t, c, path).Root; got != "/old" {
		t.Fatalf("before TTL = %q", got)
	}
	if got := recordIODelta(before, ""); got != 0 {
		t.Fatalf("fresh cache I/O = %d", got)
	}
	*now = now.Add(3 * time.Second)
	afterBytes, _, err := c.read(path, func() any { return new(sessionKeyRecord) })
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(beforeBytes, afterBytes) || recordCacheRead(t, c, path).Root != "/new" {
		t.Fatal("external replace did not converge")
	}
	if !json.Valid(beforeBytes) || !json.Valid(afterBytes) {
		t.Fatal("torn record")
	}
}

func TestSessionRecordCacheDashboardWakeAndNewKey(t *testing.T) {
	dir := dashboardSessionEnv(t)
	root := dashboardGitRoot(t)
	server, key, root := dashboardSessionServer(t, root, true)
	caches := NewSessionRecordCaches()
	now := time.Now()
	caches.now = func() time.Time { return now }
	server.sessions.records = caches
	src := NewDashboardSessionSource()
	src.ShareSessionRecords(caches)
	reg := wsdashboard.Registration{ReplyID: wsmailbox.ReplyID(key), Project: root}
	src.stateDir = func() (string, error) { return dir, nil }
	beforePrint := readFingerprint(t, src, reg)
	d, err := src.store.dirs()
	if err != nil {
		t.Fatal(err)
	}
	c := caches.cache(d)
	path := d.partPath(key, partKey)
	rewrite := func(path, root string) {
		t.Helper()
		rec := *recordCacheRead(t, c, path)
		rec.Note = root
		payload, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		if err := server.sessions.writeFileAtomic(path, payload); err != nil {
			t.Fatal(err)
		}
	}
	rewrite(path, root+"-changed")
	src.invalidateSession(reg)
	before := wsstate.FileIOCounters()
	afterPrint := readFingerprint(t, src, reg)
	if afterPrint == beforePrint || recordIODelta(before, "read_file") == 0 {
		t.Fatal("wake failed to reload/fingerprint")
	}
	rewrite(path, root+"-forgotten")
	src.ForgetSession(reg.ReplyID)
	if got := recordCacheRead(t, c, path).Note; got != root+"-forgotten" {
		t.Fatalf("forget root %q", got)
	}

	newKey, err := server.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	reply := wsmailbox.ReplyID(newKey)
	if len(src.byReply[reply]) != 0 {
		t.Fatal("new key unexpectedly scanned")
	}
	if _, ok := server.sessions.lookup(newKey); !ok {
		t.Fatal("new key not cached")
	}
	newPath := d.partPath(newKey, partKey)
	rewrite(newPath, root+"-new-key")
	if len(c.keysForReply(reply)) != 1 {
		t.Fatal("reverse index missing key")
	}
	src.invalidateSession(wsdashboard.Registration{ReplyID: reply, Project: root})
	before = wsstate.FileIOCounters()
	if got := recordCacheRead(t, c, newPath).Note; got != root+"-new-key" {
		t.Fatalf("new-key wake root %q", got)
	}
	if got := recordIODelta(before, "read_file"); got != 1 {
		t.Fatalf("new-key wake reads = %d", got)
	}
}

func TestSessionRecordCacheSharedTouchGuard(t *testing.T) {
	caches, store, d, now := sharedRecordFixture(t)
	key, err := store.mint("/work", roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	var servers []*Server
	for range 2 {
		s := NewServerWithOptions(ServerOptions{SessionRecords: caches, Env: []string{"WS_CACHE_HOME=" + os.Getenv("WS_CACHE_HOME"), "WS_CONFIG_HOME=" + os.Getenv("WS_CONFIG_HOME")}})
		t.Cleanup(s.Close)
		s.sessions.now = caches.now
		if _, err := s.sessions.dirs(); err != nil {
			t.Fatal(err)
		}
		servers = append(servers, s)
	}
	// Seed the cache so only the activity-mark operation remains.
	_ = recordCacheRead(t, caches.cache(d), d.partPath(key, partKey))
	for window := range 2 {
		before := wsstate.FileIOCounters()
		for _, s := range servers {
			s.sessions.touch(d, key)
		}
		if got := recordIODelta(before, "stat"); got != 1 {
			t.Fatalf("window %d activity stats = %d", window, got)
		}
		*now = now.Add(touchGuardWindow)
	}
}

func TestSessionRecordCacheBoundsAndRoots(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ ttl, want time.Duration }{{0, 3 * time.Second}, {time.Second, 2 * time.Second}, {10 * time.Second, 5 * time.Second}} {
		caches := NewSessionRecordCaches()
		caches.ttl = tc.ttl
		a := sessionDirs{sessions: filepath.Join(t.TempDir(), "sessions")}
		first := caches.cache(a)
		if first.ttl != tc.want || caches.cache(a) != first {
			t.Fatal("TTL/root sharing")
		}
		b := sessionDirs{sessions: filepath.Join(t.TempDir(), "sessions")}
		if caches.cache(b) == first {
			t.Fatal("distinct roots share cache")
		}
	}
}

// A read-only nudge probe can use a smaller decoding shape than the dashboard.
// Shared presentation values must still have the dashboard caller's type.
func TestSessionRecordCacheDecoderIsolation(t *testing.T) {
	caches, _, d, _ := sharedRecordFixture(t)
	c := caches.cache(d)
	path := d.partPath("decoder-key", partKey)
	c.put(path, []byte(`{"root":"/work","overrides":{"key":"value"}}`))
	type identity struct{ Root string }
	_, value, err := c.read(path, func() any { return new(identity) })
	if err != nil || value.(*identity).Root != "/work" {
		t.Fatalf("identity = %v, %v", value, err)
	}
	before := wsstate.FileIOCounters()
	_, first, err := c.readShared(path, func() any { return new(sessionKeyRecord) })
	if err != nil {
		t.Fatal(err)
	}
	_, second, err := c.readShared(path, func() any { return new(sessionKeyRecord) })
	if err != nil || first != second {
		t.Fatal("presentation decode was not shared")
	}
	fresh := recordCacheRead(t, c, path)
	fresh.Overrides["key"] = "changed"
	if first.(*sessionKeyRecord).Overrides["key"] != "value" {
		t.Fatal("mutable read changed shared value")
	}
	if got := recordIODelta(before, ""); got != 0 {
		t.Fatalf("decode touched files: %d", got)
	}
}

func TestSessionRecordCacheLockedMutationReadsFresh(t *testing.T) {
	caches, store, d, _ := sharedRecordFixture(t)
	key, err := store.mint("/work", roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	_ = recordCacheRead(t, caches.cache(d), d.partPath(key, partKey))
	external := newSessionStore()
	if err := external.mutateRecordParts(key, partKey, partKey, func(r *sessionRecord) error { r.Note = "external"; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := store.mutateRecordParts(key, partKey, partKey, func(r *sessionRecord) error { r.Note += "+daemon"; return nil }); err != nil {
		t.Fatal(err)
	}
	if got := recordCacheRead(t, caches.cache(d), d.partPath(key, partKey)).Note; got != "external+daemon" {
		t.Fatalf("locked mutation used stale input: %q", got)
	}
}

func TestSessionRecordCacheHostedRenderAndMailbox(t *testing.T) {
	caches, store, _, _ := sharedRecordFixture(t)
	key, err := store.mint("/work", roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	env := []string{"WS_CACHE_HOME=" + os.Getenv("WS_CACHE_HOME"), "WS_CONFIG_HOME=" + os.Getenv("WS_CONFIG_HOME")}
	t.Cleanup(func() { drainMCPBackground(t) })
	server, release, err := hostedRenderServer(env, "/work", HostedRender{SessionRecords: caches}, key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	if server.sessions.records != caches {
		t.Fatal("hosted render lost shared registry")
	}
	mail := NewLeadMailbox(t.TempDir())
	t.Cleanup(mail.server.Close)
	mail.ShareSessionRecords(caches)
	if mail.server.sessions.records != caches {
		t.Fatal("lead mail lost shared registry")
	}
	keys := NewAgentKeyStore()
	keys.ShareSessionRecords(caches)
	src := NewDashboardSessionSource()
	src.ShareSessionRecords(caches)
	for _, s := range []*sessionStore{store, server.sessions, mail.server.sessions, keys.store, src.store} {
		d, err := s.dirs()
		if err != nil {
			t.Fatal(err)
		}
		if s.recordCache(d) != store.recordCache(d) {
			t.Fatal("same root did not share one cache")
		}
	}
}

func TestSessionRecordCachePruneForgetsEveryPart(t *testing.T) {
	caches, store, d, now := sharedRecordFixture(t)
	key, err := store.mint("/work", roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	c := caches.cache(d)
	for _, part := range recordParts {
		c.putMissing(d.partPath(key, part))
	}
	c.putMissing(d.legacyPath(key))
	old := now.Add(-keyRetentionAge - time.Hour)
	if err := os.Chtimes(d.partPath(key, partKey), old, old); err != nil {
		t.Fatal(err)
	}
	store.maybePrune()
	if keys := c.keysForReply(wsmailbox.ReplyID(key)); len(keys) != 0 {
		t.Fatalf("prune left reverse index: %v", keys)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, part := range recordParts {
		if c.entries[d.partPath(key, part)] != nil {
			t.Fatalf("prune retained %s", part.fileName())
		}
	}
	if c.entries[d.legacyPath(key)] != nil {
		t.Fatal("prune retained legacy record")
	}
}

// A wake must fence reads even before the source has discovered the key.
func TestSessionRecordCacheDashboardWakeDuringFirstLoad(t *testing.T) {
	caches, external, d, _ := sharedRecordFixture(t)
	external.records = nil
	key, err := external.mint("/old", roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	c := caches.cache(d)
	path := d.partPath(key, partKey)
	src := NewDashboardSessionSource()
	src.ShareSessionRecords(caches)
	stateDir := t.TempDir()
	src.stateDir = func() (string, error) { return stateDir, nil }
	reply := wsmailbox.ReplyID(key)
	for _, phase := range []string{"first", "after-forget"} {
		t.Run(phase, func(t *testing.T) {
			c.forgetKey(key)
			entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			var calls atomic.Int64
			c.readFile = func(path string) ([]byte, error) {
				data, err := os.ReadFile(path)
				if calls.Add(1) == 1 {
					close(entered)
					<-release
				}
				return data, err
			}
			var got string
			var readErr error
			go func() {
				_, value, err := src.readRecordFile(path, func() any { return new(sessionKeyRecord) })
				readErr = err
				if err == nil {
					got = value.(*sessionKeyRecord).Root
				}
				close(done)
			}()
			t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "first load exited", done) })
			wstestutil.WaitSignal(t, "old bytes captured", entered)
			if len(src.byReply[reply]) != 0 {
				t.Fatal("source already discovered key")
			}
			want := "/" + phase
			if err := external.mutateRecordParts(key, partKey, partKey, func(r *sessionRecord) error {
				r.Root = want
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			src.invalidateSession(wsdashboard.Registration{ReplyID: reply})
			unblock()
			wstestutil.WaitSignal(t, "invalidated load retried", done)
			if readErr != nil || got != want {
				t.Fatalf("load identity = %q, %v; want %q", got, readErr, want)
			}
			if next := recordCacheRead(t, c, path).Root; next != want || calls.Load() != 2 {
				t.Fatalf("next identity = %q, reads = %d", next, calls.Load())
			}
		})
	}
}

func TestSessionRecordCacheWakeEvictsMissingAndFailedLoads(t *testing.T) {
	for _, readErr := range []error{fs.ErrNotExist, fs.ErrPermission} {
		t.Run(readErr.Error(), func(t *testing.T) {
			caches, _, d, _ := sharedRecordFixture(t)
			c := caches.cache(d)
			key := "missing-or-failed"
			path := d.partPath(key, partKey)
			c.readFile = func(string) ([]byte, error) { return nil, readErr }
			if _, _, err := c.read(path, func() any { return new(sessionKeyRecord) }); !errors.Is(err, readErr) {
				t.Fatal(err)
			}
			c.forgetReply(wsmailbox.ReplyID(key))
			if len(c.keysForReply(wsmailbox.ReplyID(key))) != 0 {
				t.Fatal("eviction hint survived forget")
			}
			c.readFile = func(string) ([]byte, error) { return []byte(`{"root":"new"}`), nil }
			if got := recordCacheRead(t, c, path).Root; got != "new" {
				t.Fatal(got)
			}
		})
	}
}

func TestSessionRecordCacheReclaimsHistoricalKeys(t *testing.T) {
	for _, mode := range []string{"forgetKey", "forgetReply", "prune", "transient-fail", "forgetIfUnchanged"} {
		t.Run(mode, func(t *testing.T) {
			caches, store, d, now := sharedRecordFixture(t)
			c := caches.cache(d)
			base := *now
			for i := range 24 {
				// Step the shared clock well past keyRetentionAge+pruneScanCadence per cycle
				// so maybePrune triggers every iteration without OS file timestamp races.
				*now = base.Add(time.Duration(i) * (pruneScanCadence + time.Second))
				key, err := store.mint(fmt.Sprintf("/cycle-%03d", i), roleLead, "")
				if err != nil {
					t.Fatal(err)
				}
				path := d.partPath(key, partKey)
				_ = recordCacheRead(t, c, path)
				switch mode {
				case "forgetKey":
					c.forgetKey(key)
				case "forgetReply":
					c.forgetReply(wsmailbox.ReplyID(key))
				case "prune":
					// Write-through set mtime near real time; advance clock past keyRetentionAge.
					*now = time.Now().Add(keyRetentionAge + pruneScanCadence + time.Duration(i+1)*(pruneScanCadence+time.Second))
					store.maybePrune()
				case "transient-fail":
					*now = now.Add(c.ttl)
					c.readFile = func(string) ([]byte, error) { return nil, fs.ErrPermission }
					if _, _, err := c.read(path, func() any { return new(sessionKeyRecord) }); !errors.Is(err, fs.ErrPermission) {
						t.Fatalf("cycle %d: %v", i, err)
					}
					c.readFile = nil
					c.mu.Lock()
					seqLen, entryLen := len(c.seq), len(c.entries)
					c.mu.Unlock()
					if seqLen != 0 || entryLen != 0 {
						t.Fatalf("cycle %d transient failure kept seq=%d entries=%d", i, seqLen, entryLen)
					}
					c.forgetReply(wsmailbox.ReplyID(key))
				case "forgetIfUnchanged":
					seq := c.seqOf(path)
					c.forgetIfUnchanged(path, seq)
					c.forgetReply(wsmailbox.ReplyID(key))
				}
				c.mu.Lock()
				seqLen, entryLen, replyLen := len(c.seq), len(c.entries), len(c.byReply)
				c.mu.Unlock()
				if seqLen != 0 || entryLen != 0 || replyLen != 0 {
					t.Fatalf("cycle %d retained seq=%d entries=%d byReply=%d", i, seqLen, entryLen, replyLen)
				}
			}
			// A new live key remains readable after floor advancement and stays bounded.
			*now = now.Add(pruneScanCadence + time.Second)
			liveKey, err := store.mint("/live", roleLead, "")
			if err != nil {
				t.Fatal(err)
			}
			livePath := d.partPath(liveKey, partKey)
			before := wsstate.FileIOCounters()
			if got := recordCacheRead(t, c, livePath).Root; got != "/live" {
				t.Fatalf("live root=%q, want /live", got)
			}
			if got := recordIODelta(before, ""); got != 0 {
				t.Fatalf("live key read did %d FileIO ops", got)
			}
			c.mu.Lock()
			seqLen, entryLen := len(c.seq), len(c.entries)
			c.mu.Unlock()
			if seqLen > 1 || entryLen > 1 {
				t.Fatalf("live maps exceeded bound: seq=%d entries=%d", seqLen, entryLen)
			}
		})
	}
}

func TestSessionRecordCacheReclaimFencesABA(t *testing.T) {
	for _, cached := range []bool{false, true} {
		t.Run(fmt.Sprintf("cached=%v", cached), func(t *testing.T) {
			caches, store, d, now := sharedRecordFixture(t)
			external := newSessionStore()
			external.now = store.now
			key, err := external.mint("/old", roleLead, "")
			if err != nil {
				t.Fatal(err)
			}
			c := caches.cache(d)
			path := d.partPath(key, partKey)
			if cached {
				if got := recordCacheRead(t, c, path).Root; got != "/old" {
					t.Fatalf("prime=%q", got)
				}
				*now = now.Add(c.ttl)
			}
			staleSeq := c.seqOf(path)
			entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			var calls atomic.Int64
			c.readFile = func(p string) ([]byte, error) {
				data, err := os.ReadFile(p)
				if calls.Add(1) == 1 {
					close(entered)
					<-release
				}
				return data, err
			}
			var got string
			var readErr error
			go func() {
				_, v, err := c.read(path, func() any { return new(sessionKeyRecord) })
				readErr = err
				if err == nil {
					got = v.(*sessionKeyRecord).Root
				}
				close(done)
			}()
			t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "stale load exited", done) })
			wstestutil.WaitSignal(t, "stale load captured old bytes", entered)
			c.forgetKey(key)
			c.mu.Lock()
			_, retainedSeq := c.seq[path]
			_, retainedEntry := c.entries[path]
			c.mu.Unlock()
			if retainedSeq || retainedEntry || c.seqOf(path) == staleSeq {
				t.Fatalf("forgetKey failed to reclaim or advance floor (retainedSeq=%v retainedEntry=%v)", retainedSeq, retainedEntry)
			}
			staleBytes, err := json.Marshal(sessionKeyRecord{SchemaVersion: 2, Scope: string(roleLead), Root: "/stale"})
			if err != nil {
				t.Fatal(err)
			}
			// Stale discovery cannot resurrect after reclamation.
			c.installIfUnchanged(path, staleBytes, false, staleSeq)
			c.mu.Lock()
			resurrected := c.entries[path] != nil
			c.mu.Unlock()
			if resurrected {
				t.Fatal("stale installIfUnchanged resurrected reclaimed path")
			}
			// Write and cache a newer record for the same key.
			if err := external.mutateRecordParts(key, partKey, partKey, func(r *sessionRecord) error {
				r.Root = "/new"
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			newBytes, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			c.put(path, newBytes)
			// Stale discovery cannot renew, forget, or overwrite the newer generation.
			*now = now.Add(c.ttl / 2)
			c.mu.Lock()
			priorLoadedAt := c.entries[path].loadedAt
			c.mu.Unlock()
			c.renewIfUnchanged(path, staleSeq)
			c.mu.Lock()
			afterRenew := c.entries[path].loadedAt
			c.mu.Unlock()
			if !afterRenew.Equal(priorLoadedAt) {
				t.Fatal("stale renewIfUnchanged touched newer generation")
			}
			c.forgetIfUnchanged(path, staleSeq)
			c.installIfUnchanged(path, staleBytes, false, staleSeq)
			c.mu.Lock()
			keptNew := c.entries[path] != nil
			c.mu.Unlock()
			if !keptNew {
				t.Fatal("stale forgetIfUnchanged dropped newer generation")
			}
			unblock()
			wstestutil.WaitSignal(t, "stale load retried", done)
			if readErr != nil || got != "/new" {
				t.Fatalf("in-flight load=%q err=%v, want /new", got, readErr)
			}
			if cur := recordCacheRead(t, c, path).Root; cur != "/new" {
				t.Fatalf("cache root=%q, want /new", cur)
			}
		})
	}
}
