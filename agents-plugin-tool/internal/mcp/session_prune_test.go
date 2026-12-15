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

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsdostate"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// pruneMarkerName is the legacy prune bookkeeping filename used by import fixtures.
const pruneMarkerName = ".prune-marker"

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

// TestSessionPruneFerruleProtectsLegacyAndSkipsMarker verifies completed ferrule calls preserve rollback artifacts and stale SQL rows.
func TestSessionPruneFerruleProtectsLegacyAndSkipsMarker(t *testing.T) {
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
	staleAt := time.Now().Add(-(wsdashboard.RegistryRetention + time.Hour)).Truncate(time.Second)

	// Genuine legacy import/rollback fixtures seeded on disk before opening sessions.db.
	staleSplit := writeSplitFixtureFile(t, d, "stale-split-00", partKey.fileName(), []byte(`{"schema_version":2,"root":"/stale","scope":"lead"}`), staleAt)
	staleLegacy := writeSingleLegacyFixtureFile(t, d, "stale-legacy-00", []byte(`{"schema_version":1,"root":"/stale","scope":"lead"}`), staleAt)
	malformedLegacy := writeSingleLegacyFixtureFile(t, d, "not-valid-json", []byte("{not valid json"), staleAt)

	staleHistory := filepath.Join(cache, wsmailbox.HistoryDirName, "stale-history")
	if err := os.MkdirAll(staleHistory, 0o755); err != nil {
		t.Fatalf("mkdir history: %v", err)
	}
	backdateMtime(t, staleHistory, wsdashboard.RegistryRetention+time.Hour)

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

	markerPath := filepath.Join(d.sessions, pruneMarkerName)
	if _, err := os.Stat(markerPath); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf(".prune-marker must not be written: stat err = %v", err)
	}
	for _, keep := range []string{staleSplit, staleLegacy, malformedLegacy, staleHistory} {
		if _, err := os.Stat(keep); err != nil {
			t.Fatalf("legacy artifact %q was deleted by ferrule: %v", keep, err)
		}
	}
	if got := sessionTestTouched(t, server.sessions, staleDBKey); !got.Equal(staleAt) {
		t.Fatalf("stale DB row altered by ferrule: got %v, want %v", got, staleAt)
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

	staleTime := now.Add(-wsdashboard.RegistryRetention - time.Hour)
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

func cascadeRecords(t *testing.T, cache string) *SessionRecordCaches {
	t.Helper()
	r := NewSessionRecordCaches()
	if err := r.BindSessions(cache); err != nil {
		t.Fatal(err)
	}
	wstestutil.CloseBeforeTempDir(t, r.Close)
	return r
}

func cascadeAllow(_ context.Context, candidates []wsdashboard.SessionGCCandidate) (map[string]bool, error) {
	allowed := make(map[string]bool)
	for _, c := range candidates {
		allowed[c.ReplyID] = true
	}
	return allowed, nil
}

func TestSessionPruneDoStates(t *testing.T) {
	for _, open := range []bool{false, true} {
		t.Run(strconv.FormatBool(open), func(t *testing.T) {
			cache := wstestutil.CanonicalTempDir(t)
			now := time.Now()
			r := cascadeRecords(t, cache)
			s := newSessionStore()
			s.cacheHome, s.records = cache, r
			active, err := s.mint("/active", roleLead, "")
			if err != nil {
				t.Fatal(err)
			}
			deleted, err := s.mint("/deleted", roleLead, "")
			if err != nil {
				t.Fatal(err)
			}
			sessionTestSetTouched(t, s, deleted, now.Add(-wsdashboard.RegistryRetention-time.Hour))
			locals := map[string]bool{active: true, deleted: false, "orphan-stale": false, "orphan-protected": true, "orphan-recent": true, "orphan-45days": true, "../invalid": true}
			registry, store, project, empty := seedDoStatePruneFixture(t, cache, now, locals, []string{deleted, "orphan-recent"})
			middle, err := wsdostate.Open(project, wsdostate.Options{Now: func() time.Time { return now.Add(-45 * 24 * time.Hour) }})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := middle.Set(context.Background(), "local", "orphan-45days", "k", "1", nil); err != nil {
				t.Fatal(err)
			}
			if err := middle.Close(); err != nil {
				t.Fatal(err)
			}
			var stores *wsdostate.DoStateStores
			if open {
				stores = registry
			} else if err := registry.Close(); err != nil {
				t.Fatal(err)
			}
			missingDeleted := false
			check := func(_ context.Context, cs []wsdashboard.SessionGCCandidate) (map[string]bool, error) {
				out := make(map[string]bool)
				for _, c := range cs {
					if c.ReplyID == wsmailbox.ReplyID(active) || c.ReplyID == wsmailbox.ReplyID("../invalid") {
						t.Fatalf("ineligible side identity reached protection check: %+v", c)
					}
					if c.ReplyID == wsmailbox.ReplyID(deleted) && c.Missing {
						missingDeleted = true
					}
					out[c.ReplyID] = c.ReplyID != wsmailbox.ReplyID("orphan-protected")
				}
				return out, nil
			}
			if err := r.PruneSessions(context.Background(), now, wsdashboard.RegistryRetention, check, stores); err != nil {
				t.Fatal(err)
			}
			if !missingDeleted {
				t.Fatal("deleted row side data was not rechecked with Missing")
			}
			if _, err := os.Stat(filepath.Join(empty, wsdostate.DBName)); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("cold DB created: %v", err)
			}
			if !open {
				store, err = wsdostate.Open(project, wsdostate.Options{})
				if err != nil {
					t.Fatal(err)
				}
				wstestutil.CloseBeforeTempDir(t, store.Close)
			} else if registry.Existing(project) != store {
				t.Fatal("open handle replaced")
			}
			assertDoStateKeys(t, store, locals)
		})
	}
}

func TestSessionPruneDoStatesFailClosed(t *testing.T) {
	for _, mode := range []string{"unbound", "unbound-empty", "closed", "incomplete", "check-error", "side-check-error", "sql-error"} {
		t.Run(mode, func(t *testing.T) {
			cache := wstestutil.CanonicalTempDir(t)
			now := time.Now()
			candidates := map[string]bool{"unimported-key": true, "orphan-stale": true}
			registry, store, _, _ := seedDoStatePruneFixture(t, cache, now, candidates, nil)
			if mode == "incomplete" {
				d := sessionDirs{sessions: filepath.Join(cache, sessionsDirName), legacy: filepath.Join(cache, legacyKeysDirName)}
				writeSingleLegacyFixtureFile(t, d, "unimported-key", []byte(`{"schema_version":1,"root":"/w","scope":"lead"}`), now.Add(-wsdashboard.RegistryRetention-time.Hour))
			}
			history := filepath.Join(cache, wsmailbox.HistoryDirName, "orphan-stale")
			if err := os.MkdirAll(history, 0o755); err != nil {
				t.Fatal(err)
			}
			backdateMtime(t, history, wsdashboard.RegistryRetention+time.Hour)
			s := newSessionStore()
			s.cacheHome = cache
			var staleKey string
			stale := now.Add(-wsdashboard.RegistryRetention - time.Hour)
			if mode != "unbound-empty" {
				var err error
				staleKey, err = s.mint("/stale", roleLead, "")
				if err != nil {
					t.Fatal(err)
				}
				sessionTestSetTouched(t, s, staleKey, stale)
			}
			r := NewSessionRecordCaches()
			wstestutil.CloseBeforeTempDir(t, r.Close)
			if mode != "unbound" && mode != "unbound-empty" {
				if err := r.BindSessions(cache); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "closed" {
				if err := r.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "sql-error" {
				if err := r.sessionDB.db.Close(); err != nil {
					t.Fatal(err)
				}
			}
			called := false
			check := func(ctx context.Context, cs []wsdashboard.SessionGCCandidate) (map[string]bool, error) {
				called = true
				if mode == "check-error" {
					return nil, errors.New("protection unavailable")
				}
				if mode == "side-check-error" {
					for _, c := range cs {
						if c.Missing {
							return nil, errors.New("side protection unavailable")
						}
					}
					return nil, nil
				}
				return cascadeAllow(ctx, cs)
			}
			err := r.PruneSessions(context.Background(), now, wsdashboard.RegistryRetention, check, registry)
			if (mode == "check-error" || mode == "side-check-error" || mode == "sql-error") != (err != nil) {
				t.Fatalf("GC error=%v mode=%s", err, mode)
			}
			if mode != "check-error" && mode != "side-check-error" && called {
				t.Fatal("unsafe handle reached protection check")
			}
			assertDoStateKeys(t, store, candidates)
			if _, err := os.Stat(history); err != nil {
				t.Fatalf("fail-closed history removed: %v", err)
			}
			if staleKey != "" {
				if mode == "incomplete" || mode == "check-error" || mode == "side-check-error" {
					s.records = r
				}
				if got := sessionTestTouched(t, s, staleKey); !got.Equal(stale) {
					t.Fatalf("stale row touched: %v want %v", got, stale)
				}
			}
			if mode == "incomplete" {
				legacy := filepath.Join(cache, legacyKeysDirName, "unimported-key.json")
				if _, err := os.Stat(legacy); err != nil {
					t.Fatalf("legacy fixture removed: %v", err)
				}
			}
			if mode == "unbound-empty" {
				if _, err := os.Stat(filepath.Join(cache, sessionDBName)); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("unbound GC created sessions DB: %v", err)
				}
			}
		})
	}
}

func TestSessionPruneRejectsUnreadableDatabase(t *testing.T) {
	for _, mode := range []string{"corrupt", "newer-schema"} {
		t.Run(mode, func(t *testing.T) {
			cache := wstestutil.CanonicalTempDir(t)
			now := time.Now()
			candidates := map[string]bool{"orphan-stale": true}
			registry, store, _, _ := seedDoStatePruneFixture(t, cache, now, candidates, nil)
			dbPath := filepath.Join(cache, sessionDBName)
			if mode == "corrupt" {
				if err := os.WriteFile(dbPath, []byte("not-a-sqlite-db"), 0o600); err != nil {
					t.Fatal(err)
				}
			} else {
				d := sessionDirs{sessions: filepath.Join(cache, sessionsDirName), legacy: filepath.Join(cache, legacyKeysDirName)}
				db, err := openSessionDB(d, false)
				if err != nil {
					t.Fatal(err)
				}
				_, err = db.db.Exec("UPDATE session_meta SET value = ? WHERE key = ?", strconv.Itoa(sessionDBSchemaVersion+1), sessionMetaSchemaVersion)
				if err != nil {
					t.Fatal(err)
				}
				if err := db.close(); err != nil {
					t.Fatal(err)
				}
			}
			before, err := os.ReadFile(dbPath)
			if err != nil {
				t.Fatal(err)
			}
			r := NewSessionRecordCaches()
			wstestutil.CloseBeforeTempDir(t, r.Close)
			if err := r.BindSessions(cache); err == nil {
				t.Fatal("unsafe DB accepted")
			}
			called := false
			check := func(ctx context.Context, cs []wsdashboard.SessionGCCandidate) (map[string]bool, error) {
				called = true
				return cascadeAllow(ctx, cs)
			}
			if err := r.PruneSessions(context.Background(), now, wsdashboard.RegistryRetention, check, registry); err != nil {
				t.Fatal(err)
			}
			if called {
				t.Fatal("failed binding reached GC checks")
			}
			assertDoStateKeys(t, store, candidates)
			after, err := os.ReadFile(dbPath)
			if err != nil || string(after) != string(before) {
				t.Fatalf("unsafe DB modified: %v", err)
			}
		})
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
	r := cascadeRecords(t, d.cacheRoot())
	if err := r.PruneSessions(context.Background(), time.Now(), wsdashboard.RegistryRetention, cascadeAllow, nil); err != nil {
		t.Fatal(err)
	}
	assertNoDoStateDB(t, s)
}
