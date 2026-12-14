package mcp

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdostate"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// --- Touch: mtime refresh on successful keyed resolution -------------------

// backdateMtime rewrites path's mtime to age in the past, simulating a
// session record that has gone idle without needing an injectable clock on
// sessionStore.
func backdateMtime(t *testing.T, path string, age time.Duration) {
	t.Helper()
	then := time.Now().Add(-age)
	if err := os.Chtimes(path, then, then); err != nil {
		t.Fatalf("backdate mtime for %q: %v", path, err)
	}
}

func mtimeOf(t *testing.T, path string) time.Time {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %q: %v", path, err)
	}
	return info.ModTime()
}

// TestLookupTouchesStaleRecordAndGuardsRepeat covers the touch-guard
// requirement: lookup() on a stale record (last_touched_at older than
// touchGuardWindow) refreshes SQLite last_touched_at, while a repeat lookup
// within touchGuardWindow is throttled and does not advance it again.
func TestLookupTouchesStaleRecordAndGuardsRepeat(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	now := time.Now().Truncate(time.Second)
	s := newSessionStore()
	s.now = func() time.Time { return now }
	key, err := s.mint("/some/root", roleLead, "")
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	stale := now.Add(-(touchGuardWindow + time.Minute))
	sessionTestSetTouched(t, s, key, stale)

	if _, ok := s.lookup(key); !ok {
		t.Fatalf("lookup(%q) failed", key)
	}
	refreshed := sessionTestTouched(t, s, key)
	if !refreshed.Equal(now) {
		t.Fatalf("lookup on stale record did not refresh last_touched_at: got=%v want=%v (stale=%v)", refreshed, now, stale)
	}

	// Subsequent lookup within touchGuardWindow: throttled, so last_touched_at
	// must not advance to the newer clock value.
	now = now.Add(time.Minute)
	if _, ok := s.lookup(key); !ok {
		t.Fatalf("second lookup(%q) failed", key)
	}
	again := sessionTestTouched(t, s, key)
	if !again.Equal(refreshed) {
		t.Fatalf("lookup within touch guard window advanced last_touched_at again: first=%v second=%v", refreshed, again)
	}
}

// TestReadStateTouchesRecord covers the read-only session-state seam
// (readState, used by ws.todo.list/ws.agenda.list) which bypasses lookup and
// must get its own touch call.
func TestReadStateTouchesRecord(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	now := time.Now().Truncate(time.Second)
	s := newSessionStore()
	s.now = func() time.Time { return now }
	key, err := s.mint("/some/root", roleLead, "")
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	stale := now.Add(-(touchGuardWindow + time.Minute))
	sessionTestSetTouched(t, s, key, stale)

	if _, ok := s.readState(key, partAll); !ok {
		t.Fatalf("readState(%q) failed", key)
	}
	if refreshed := sessionTestTouched(t, s, key); !refreshed.Equal(now) {
		t.Fatalf("readState did not refresh last_touched_at: got=%v want=%v (stale=%v)", refreshed, now, stale)
	}
}

// Note: an MCP-surface variant of the readState touch test (driving it via
// ws.todo.list) was deliberately not added here. server.go's pre-dispatch
// keyed-capability gate calls s.sessions.lookup(keyStr) for every keyed call,
// and lookup() itself touches — so last_touched_at is already refreshed by the
// gate before readState's own touch call in the dispatched tool handler runs.
// TestReadStateTouchesRecord above calls readState directly, independent of the
// gate, and is the correct place to pin this seam's behavior.

// TestGetOverrideAndListOverrideKeysTouchRecord covers the two override-read
// seams (session_config_adapter's wsconfig.SessionReader path).
func TestGetOverrideAndListOverrideKeysTouchRecord(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	now := time.Now().Truncate(time.Second)
	s := newSessionStore()
	s.now = func() time.Time { return now }
	key, err := s.mint("/some/root", roleLead, "")
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	if err := s.setOverride(key, "some.item", "value"); err != nil {
		t.Fatalf("setOverride: %v", err)
	}

	// getOverride
	stale := now.Add(-(touchGuardWindow + time.Minute))
	sessionTestSetTouched(t, s, key, stale)
	if _, ok := s.getOverride(key, "some.item"); !ok {
		t.Fatalf("getOverride did not find the item")
	}
	if refreshed := sessionTestTouched(t, s, key); !refreshed.Equal(now) {
		t.Fatalf("getOverride did not refresh last_touched_at: got=%v want=%v (stale=%v)", refreshed, now, stale)
	}

	// listOverrideKeys (after touchGuardWindow elapses)
	now = now.Add(touchGuardWindow + time.Minute)
	if keys := s.listOverrideKeys(key); len(keys) != 1 {
		t.Fatalf("listOverrideKeys = %v, want 1 entry", keys)
	}
	if refreshed := sessionTestTouched(t, s, key); !refreshed.Equal(now) {
		t.Fatalf("listOverrideKeys did not refresh last_touched_at: got=%v want=%v", refreshed, now)
	}
}

// TestChildrenTouchesOnlyParentKey confirms children() touches parentKey's own
// record in sessions.db but does not touch descendant records visited during
// the walk.
func TestChildrenTouchesOnlyParentKey(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	now := time.Now().Truncate(time.Second)
	s := newSessionStore()
	s.now = func() time.Time { return now }
	parentKey, err := s.mint("/parent/root", roleLead, "")
	if err != nil {
		t.Fatalf("mint parent: %v", err)
	}
	childKey, err := s.mint("/child/root", roleLead, parentKey)
	if err != nil {
		t.Fatalf("mint child: %v", err)
	}
	stale := now.Add(-(touchGuardWindow + time.Minute))
	sessionTestSetTouched(t, s, parentKey, stale)
	sessionTestSetTouched(t, s, childKey, stale)

	children, err := s.children(parentKey, 0)
	if err != nil {
		t.Fatalf("children: %v", err)
	}
	if len(children) != 1 || children[0].key != childKey {
		t.Fatalf("children = %#v, want [%s]", children, childKey)
	}

	// Causal barrier: parentKey's touch committed before asserting childKey stayed untouched.
	if refreshed := sessionTestTouched(t, s, parentKey); !refreshed.Equal(now) {
		t.Fatalf("children did not touch parentKey's own record: got=%v want=%v (stale=%v)", refreshed, now, stale)
	}
	if still := sessionTestTouched(t, s, childKey); !still.Equal(stale) {
		t.Fatalf("children must not touch scanned child records: got=%v want=%v", still, stale)
	}
}

// --- Prune: retired legacy prune, DB liveCheck, fail-closed, cascade -------

// TestSessionPruneMaybePruneNoOpProtectsLegacyAndSkipsMarker verifies that
// synchronous maybePrune (and ws.ferrule calling it) writes no .prune-marker
// and preserves stale split, legacy, malformed, mailbox-history, and DB rows
// for rollback safety.
func TestSessionPruneMaybePruneNoOpProtectsLegacyAndSkipsMarker(t *testing.T) {
	useLeadProfile(t)
	cache := wstestutil.CanonicalTempDir(t)
	t.Setenv("WS_CACHE_HOME", cache)
	root := t.TempDir()
	initGit(t, root)
	server := NewServer(root, "test")

	d, err := server.sessions.dirs()
	if err != nil {
		t.Fatalf("dirs: %v", err)
	}
	staleAt := time.Now().Add(-(keyRetentionAge + time.Hour)).Truncate(time.Second)

	// Genuine legacy import/rollback fixtures seeded on disk before opening sessions.db.
	staleSplit := writeSplitFixtureFile(t, d, "stale-split-00", partKey.fileName(), []byte(`{"schema_version":2,"root":"/stale","scope":"lead"}`), staleAt)
	staleLegacy := writeSingleLegacyFixtureFile(t, d, "stale-legacy-00", []byte(`{"schema_version":1,"root":"/stale","scope":"lead"}`), staleAt)
	malformedLegacy := writeSingleLegacyFixtureFile(t, d, "not-valid-json", []byte("{not valid json"), staleAt)

	staleHistory := filepath.Join(cache, wsmailbox.HistoryDirName, "stale-history")
	if err := os.MkdirAll(staleHistory, 0o755); err != nil {
		t.Fatalf("mkdir history: %v", err)
	}
	backdateMtime(t, staleHistory, keyRetentionAge+time.Hour)

	staleDBKey, err := server.sessions.mint("/stale/db", roleLead, "")
	if err != nil {
		t.Fatalf("mint stale: %v", err)
	}
	sessionTestSetTouched(t, server.sessions, staleDBKey, staleAt)

	for i := 1; i <= 2; i++ {
		resp := callLogin(t, server, i, root, nil)
		if toolIsError(t, resp) {
			t.Fatalf("ws.ferrule(%d) returned isError: %s", i, resp)
		}
	}
	server.sessions.maybePrune()

	markerPath := filepath.Join(d.sessions, pruneMarkerName)
	if _, err := os.Stat(markerPath); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf(".prune-marker must not be written: stat err = %v", err)
	}
	for _, keep := range []string{staleSplit, staleLegacy, malformedLegacy, staleHistory} {
		if _, err := os.Stat(keep); err != nil {
			t.Fatalf("legacy artifact %q was deleted by no-op maybePrune: %v", keep, err)
		}
	}
	if got := sessionTestTouched(t, server.sessions, staleDBKey); !got.Equal(staleAt) {
		t.Fatalf("stale DB row altered by no-op maybePrune: got %v, want %v", got, staleAt)
	}
}

func seedDoStatePruneFixture(t *testing.T, cache string, now time.Time, keys map[string]bool, recent []string) (*wsdostate.DoStateStores, *wsdostate.Store, string, string) {
	t.Helper()
	cacheRoot, err := wsstate.CacheRoot(wsstate.Options{CacheHome: cache})
	if err != nil {
		t.Fatal(err)
	}
	projectDir := filepath.Join(cacheRoot, "proj", "with-state")
	emptyDir := filepath.Join(cacheRoot, "proj", "without-state")
	if err := os.MkdirAll(emptyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheRoot, "proj", "ignore-file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	staleTime := now.Add(-keyRetentionAge - time.Hour)
	registry := wsdostate.NewDoStateStores(wsdostate.Options{Now: func() time.Time { return staleTime }})
	wstestutil.CloseBeforeTempDir(t, registry.Close)
	store, err := registry.GetOrOpen(projectDir)
	if err != nil {
		t.Fatal(err)
	}
	for key := range keys {
		if _, err := store.Set(context.Background(), "local", key, "k", "1", nil); err != nil {
			t.Fatal(err)
		}
	}
	if len(recent) > 0 {
		freshHandle, err := wsdostate.Open(projectDir, wsdostate.Options{Now: func() time.Time { return now }})
		if err != nil {
			t.Fatal(err)
		}
		for _, key := range recent {
			if _, err := freshHandle.Set(context.Background(), "local", key, "k", "2", nil); err != nil {
				t.Fatal(err)
			}
		}
		if err := freshHandle.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.Set(context.Background(), "global", "global", "k", "3", nil); err != nil {
		t.Fatal(err)
	}
	return registry, store, projectDir, emptyDir
}

func assertDoStateKeys(t *testing.T, store *wsdostate.Store, want map[string]bool) {
	t.Helper()
	for key, expected := range want {
		_, _, found, err := store.Get(context.Background(), "local", key, "k")
		if err != nil || found != expected {
			t.Errorf("local %s: found=%t want=%t err=%v", key, found, expected, err)
		}
	}
	if value, _, found, err := store.Get(context.Background(), "global", "global", "k"); err != nil || !found || value != "3" {
		t.Fatalf("global pruned: %s %t %v", value, found, err)
	}
}

func TestSessionPruneDoStates(t *testing.T) {
	for _, tc := range []struct {
		name         string
		openRegistry bool
		boundDB      bool
	}{
		{name: "unbound_closed_registry", openRegistry: false, boundDB: false},
		{name: "unbound_open_registry", openRegistry: true, boundDB: false},
		{name: "bound_exclusive_db", openRegistry: true, boundDB: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cache := wstestutil.CanonicalTempDir(t)
			now := time.Now()
			s := newSessionStore()
			s.cacheHome = cache
			s.now = func() time.Time { return now }
			d := sessionDirs{
				sessions: filepath.Join(cache, sessionsDirName),
				legacy:   filepath.Join(cache, legacyKeysDirName),
			}

			// Create sessions.db with no legacy dirs so import_complete=1.
			activeKey := "active-db-key"
			deletedKey := "deleted-db-key"
			if tc.boundDB {
				records := NewSessionRecordCaches()
				if err := records.BindSessions(cache); err != nil {
					t.Fatalf("BindSessions: %v", err)
				}
				wstestutil.CloseBeforeTempDir(t, records.Close)
				s.records = records
			}
			if err := s.withSessionDB(d, func(db *sessionDB) error {
				if !db.complete.Load() {
					return errors.New("expected import_complete=1 without legacy dirs")
				}
				mustClaimSessionDBKey(t, db, activeKey, sessionKeyRecord{Root: "/active", Scope: string(roleLead)}, "", now)
				return nil
			}); err != nil {
				t.Fatalf("seed sessions.db: %v", err)
			}

			locals := map[string]bool{
				activeKey:       true,
				deletedKey:      false,
				"orphan-stale":  false,
				"orphan-recent": true,
				"../invalid":    true,
			}
			registry, store, projectDir, emptyDir := seedDoStatePruneFixture(
				t, cache, now, locals, []string{deletedKey, "orphan-recent"},
			)

			if tc.openRegistry {
				s.doStates = func() *wsdostate.DoStateStores { return registry }
			} else {
				if err := registry.Close(); err != nil {
					t.Fatal(err)
				}
				// A configured provider may return nil; pruning must not allocate it.
				s.doStates = func() *wsdostate.DoStateStores { return nil }
			}

			stats := 0
			s.statFile = func(path string) (os.FileInfo, error) {
				if !s.mu.TryLock() {
					t.Fatal("SQLite pruning holds sessionStore.mu")
				}
				s.mu.Unlock()
				stats++
				return os.Stat(path)
			}

			s.pruneDoStateStores(d, []string{deletedKey}, now)
			if stats == 0 {
				t.Fatal("pruning did not stat proj do-state.db")
			}
			if _, err := os.Stat(filepath.Join(emptyDir, wsdostate.DBName)); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("missing DB created: %v", err)
			}

			if !tc.openRegistry {
				var err error
				store, err = wsdostate.Open(projectDir, wsdostate.Options{})
				if err != nil {
					t.Fatal(err)
				}
				wstestutil.CloseBeforeTempDir(t, store.Close)
			} else if registry.Existing(projectDir) != store {
				t.Fatal("open handle replaced or closed")
			}
			assertDoStateKeys(t, store, locals)
		})
	}
}

func TestSessionPruneDoStatesFailClosed(t *testing.T) {
	now := time.Now()
	candidateKeys := map[string]bool{
		"unimported-key": true,
		"orphan-stale":   true,
	}

	t.Run("incomplete_legacy_import", func(t *testing.T) {
		cache := wstestutil.CanonicalTempDir(t)
		s := newSessionStore()
		s.cacheHome = cache
		s.now = func() time.Time { return now }
		d := sessionDirs{
			sessions: filepath.Join(cache, sessionsDirName),
			legacy:   filepath.Join(cache, legacyKeysDirName),
		}
		legacyFile := writeSingleLegacyFixtureFile(t, d, "unimported-key", []byte(`{"schema_version":1,"root":"/w","scope":"lead"}`), now.Add(-keyRetentionAge-time.Hour))
		if err := s.withSessionDB(d, func(db *sessionDB) error {
			if db.complete.Load() {
				return errors.New("expected import_complete=0 while legacy dir exists")
			}
			return nil
		}); err != nil {
			t.Fatalf("open incomplete sessions.db: %v", err)
		}

		registry, store, _, _ := seedDoStatePruneFixture(t, cache, now, candidateKeys, nil)
		s.doStates = func() *wsdostate.DoStateStores { return registry }

		s.pruneDoStateStores(d, nil, now)
		assertDoStateKeys(t, store, candidateKeys)
		if _, err := os.Stat(legacyFile); err != nil {
			t.Fatalf("legacy file touched during incomplete prune: %v", err)
		}
	})

	t.Run("corrupt_sessions_db", func(t *testing.T) {
		cache := wstestutil.CanonicalTempDir(t)
		s := newSessionStore()
		s.cacheHome = cache
		s.now = func() time.Time { return now }
		d := sessionDirs{
			sessions: filepath.Join(cache, sessionsDirName),
			legacy:   filepath.Join(cache, legacyKeysDirName),
		}
		dbPath := filepath.Join(cache, sessionDBName)
		if err := os.WriteFile(dbPath, []byte("not-a-sqlite-db"), 0o600); err != nil {
			t.Fatal(err)
		}

		registry, store, _, _ := seedDoStatePruneFixture(t, cache, now, candidateKeys, nil)
		s.doStates = func() *wsdostate.DoStateStores { return registry }

		s.pruneDoStateStores(d, nil, now)
		assertDoStateKeys(t, store, candidateKeys)
		got, err := os.ReadFile(dbPath)
		if err != nil || string(got) != "not-a-sqlite-db" {
			t.Fatalf("corrupt sessions.db altered: data=%q err=%v", got, err)
		}
	})

	t.Run("newer_schema_sessions_db", func(t *testing.T) {
		cache := wstestutil.CanonicalTempDir(t)
		s := newSessionStore()
		s.cacheHome = cache
		s.now = func() time.Time { return now }
		d := sessionDirs{
			sessions: filepath.Join(cache, sessionsDirName),
			legacy:   filepath.Join(cache, legacyKeysDirName),
		}
		db, err := openSessionDB(d, false)
		if err != nil {
			t.Fatalf("openSessionDB: %v", err)
		}
		newerVersion := strconv.Itoa(sessionDBSchemaVersion + 1)
		if _, err := db.db.Exec(`UPDATE session_meta SET value = ? WHERE key = ?`, newerVersion, sessionMetaSchemaVersion); err != nil {
			_ = db.close()
			t.Fatal(err)
		}
		if err := db.close(); err != nil {
			t.Fatal(err)
		}

		registry, store, _, _ := seedDoStatePruneFixture(t, cache, now, candidateKeys, nil)
		s.doStates = func() *wsdostate.DoStateStores { return registry }

		s.pruneDoStateStores(d, nil, now)
		assertDoStateKeys(t, store, candidateKeys)
	})

	t.Run("closed_or_mismatched_bound_store", func(t *testing.T) {
		cache := wstestutil.CanonicalTempDir(t)
		other := wstestutil.CanonicalTempDir(t)
		d := sessionDirs{
			sessions: filepath.Join(cache, sessionsDirName),
			legacy:   filepath.Join(cache, legacyKeysDirName),
		}
		registry, store, _, _ := seedDoStatePruneFixture(t, cache, now, candidateKeys, nil)

		// Mismatched bound root fails closed.
		recordsMismatch := NewSessionRecordCaches()
		if err := recordsMismatch.BindSessions(other); err != nil {
			t.Fatalf("BindSessions(other): %v", err)
		}
		wstestutil.CloseBeforeTempDir(t, recordsMismatch.Close)
		sMismatch := newSessionStore()
		sMismatch.cacheHome = cache
		sMismatch.now = func() time.Time { return now }
		sMismatch.records = recordsMismatch
		sMismatch.doStates = func() *wsdostate.DoStateStores { return registry }
		sMismatch.pruneDoStateStores(d, nil, now)
		assertDoStateKeys(t, store, candidateKeys)

		// Closed bound registry fails closed.
		recordsClosed := NewSessionRecordCaches()
		if err := recordsClosed.BindSessions(cache); err != nil {
			t.Fatalf("BindSessions(cache): %v", err)
		}
		if err := recordsClosed.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		sClosed := newSessionStore()
		sClosed.cacheHome = cache
		sClosed.now = func() time.Time { return now }
		sClosed.records = recordsClosed
		sClosed.doStates = func() *wsdostate.DoStateStores { return registry }
		sClosed.pruneDoStateStores(d, nil, now)
		assertDoStateKeys(t, store, candidateKeys)
	})
}

func TestSessionPruneMailboxHistoryCascade(t *testing.T) {
	cache := wstestutil.CanonicalTempDir(t)
	now := time.Now()
	staleDir := filepath.Join(cache, wsmailbox.HistoryDirName, "stale-history")
	freshDir := filepath.Join(cache, wsmailbox.HistoryDirName, "fresh-history")
	for _, dir := range []string{staleDir, freshDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "entry.json"), []byte(`{}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	backdateMtime(t, staleDir, keyRetentionAge+time.Hour)

	pruneMailboxHistory(cache, now)

	if _, err := os.Stat(staleDir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("stale history dir was not pruned: stat err = %v", err)
	}
	if _, err := os.Stat(freshDir); err != nil {
		t.Fatalf("fresh history dir was pruned: %v", err)
	}
}

func TestSessionPruneDoesNotAllocateDoStateRegistry(t *testing.T) {
	s, _ := doTestServer(t)
	dir := doStateProjectDir(t, s, s.root)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	d, err := s.sessions.dirs()
	if err != nil {
		t.Fatal(err)
	}
	s.sessions.maybePrune()
	s.sessions.pruneDoStateStores(d, nil, time.Now())
	assertNoDoStateDB(t, s)
}
