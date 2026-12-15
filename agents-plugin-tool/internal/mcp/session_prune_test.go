package mcp

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdostate"
	"github.com/kang-sw/devenv/internal/wsstate"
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
// requirement: lookup() on a stale record (mtime older than touchGuardWindow)
// refreshes the mtime, but an immediate second lookup does not advance it
// again (throttled within the guard window).
func TestLookupTouchesStaleRecordAndGuardsRepeat(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	s := newSessionStore()
	key, err := s.mint("/some/root", roleLead, "")
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	path := splitKeyPath(t, s, key)
	backdateMtime(t, path, touchGuardWindow+time.Minute)
	staleMtime := mtimeOf(t, path)

	if _, ok := s.lookup(key); !ok {
		t.Fatalf("lookup(%q) failed", key)
	}
	refreshed := mtimeOf(t, path)
	if !refreshed.After(staleMtime) {
		t.Fatalf("lookup on stale record did not refresh mtime: before=%v after=%v", staleMtime, refreshed)
	}

	// Immediate second lookup: within touchGuardWindow of the first touch, so
	// the mtime must not advance again.
	if _, ok := s.lookup(key); !ok {
		t.Fatalf("second lookup(%q) failed", key)
	}
	again := mtimeOf(t, path)
	if !again.Equal(refreshed) {
		t.Fatalf("lookup within touch guard window advanced mtime again: first=%v second=%v", refreshed, again)
	}
}

// TestReadStateTouchesRecord covers the read-only session-state seam
// (readState, used by ws.todo.list/ws.agenda.list) which bypasses lookup and
// must get its own touch call.
func TestReadStateTouchesRecord(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	s := newSessionStore()
	key, err := s.mint("/some/root", roleLead, "")
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	path := splitKeyPath(t, s, key)
	backdateMtime(t, path, touchGuardWindow+time.Minute)
	staleMtime := mtimeOf(t, path)

	if _, ok := s.readState(key, partAll); !ok {
		t.Fatalf("readState(%q) failed", key)
	}
	refreshed := mtimeOf(t, path)
	if !refreshed.After(staleMtime) {
		t.Fatalf("readState did not refresh mtime: before=%v after=%v", staleMtime, refreshed)
	}
}

// Note: an MCP-surface variant of the readState touch test (driving it via
// ws.todo.list) was deliberately not added here. server.go's pre-dispatch
// keyed-capability gate (server.go:512-518) calls s.sessions.lookup(keyStr)
// for every keyed call, and lookup() itself touches — so a record's mtime is
// already refreshed by the gate before readState's own touch call in the
// dispatched tool handler runs. That would make such a test pass even if
// readState's own s.touch line were deleted, i.e. false confidence in
// exactly the line it claims to cover. TestReadStateTouchesRecord above
// calls readState directly, independent of the gate, and is the correct
// place to pin this seam's behavior.

// TestGetOverrideAndListOverrideKeysTouchRecord covers the two override-read
// seams (session_config_adapter's wsconfig.SessionReader path) named
// explicitly by the ticket as bypass seams.
func TestGetOverrideAndListOverrideKeysTouchRecord(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	now := time.Now()
	s := newSessionStore()
	s.now = func() time.Time { return now }
	key, err := s.mint("/some/root", roleLead, "")
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	if err := s.setOverride(key, "some.item", "value"); err != nil {
		t.Fatalf("setOverride: %v", err)
	}
	path := splitKeyPath(t, s, key)

	// getOverride
	backdateMtime(t, path, touchGuardWindow+time.Minute)
	staleMtime := mtimeOf(t, path)
	if _, ok := s.getOverride(key, "some.item"); !ok {
		t.Fatalf("getOverride did not find the item")
	}
	refreshed := mtimeOf(t, path)
	if !refreshed.After(staleMtime) {
		t.Fatalf("getOverride did not refresh mtime: before=%v after=%v", staleMtime, refreshed)
	}

	// listOverrideKeys (after touchGuardWindow elapses)
	now = now.Add(touchGuardWindow + time.Minute)
	backdateMtime(t, path, touchGuardWindow+time.Minute)
	staleMtime = mtimeOf(t, path)
	if keys := s.listOverrideKeys(key); len(keys) != 1 {
		t.Fatalf("listOverrideKeys = %v, want 1 entry", keys)
	}
	refreshed = mtimeOf(t, path)
	if !refreshed.After(staleMtime) {
		t.Fatalf("listOverrideKeys did not refresh mtime: before=%v after=%v", staleMtime, refreshed)
	}
}

// TestChildrenTouchesOnlyParentKey confirms children() touches parentKey's own
// record but does not touch every record visited while walking the directory
// to build the adjacency map.
func TestChildrenTouchesOnlyParentKey(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	s := newSessionStore()
	parentKey, err := s.mint("/parent/root", roleLead, "")
	if err != nil {
		t.Fatalf("mint parent: %v", err)
	}
	childKey, err := s.mint("/child/root", roleLead, parentKey)
	if err != nil {
		t.Fatalf("mint child: %v", err)
	}
	parentPath := splitKeyPath(t, s, parentKey)
	childPath := splitKeyPath(t, s, childKey)

	backdateMtime(t, parentPath, touchGuardWindow+time.Minute)
	backdateMtime(t, childPath, touchGuardWindow+time.Minute)
	staleParent := mtimeOf(t, parentPath)
	staleChild := mtimeOf(t, childPath)

	if _, err := s.children(parentKey, 0); err != nil {
		t.Fatalf("children: %v", err)
	}

	if refreshed := mtimeOf(t, parentPath); !refreshed.After(staleParent) {
		t.Fatalf("children did not touch parentKey's own record: before=%v after=%v", staleParent, refreshed)
	}
	if still := mtimeOf(t, childPath); !still.Equal(staleChild) {
		t.Fatalf("children must not touch scanned child records: before=%v after=%v", staleChild, still)
	}
}

// --- Prune: cadence, stale deletion, retention, malformed resilience -------

// TestFerruleDoesNotDoubleScanWithinCadence calls ws.ferrule twice in quick
// succession and asserts the prune marker's mtime only advances once (the
// second call is inside pruneScanCadence and must skip the scan).
func TestFerruleDoesNotDoubleScanWithinCadence(t *testing.T) {
	useLeadProfile(t)
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	root := t.TempDir()
	initGit(t, root)
	server := NewServer(root, "test")

	resp1 := callLogin(t, server, 1, root, nil)
	if toolIsError(t, resp1) {
		t.Fatalf("first ws.ferrule returned isError: %s", resp1)
	}
	d, _ := server.sessions.dirs()
	markerPath := filepath.Join(d.sessions, pruneMarkerName)
	firstMarker := mtimeOf(t, markerPath)

	resp2 := callLogin(t, server, 2, root, nil)
	if toolIsError(t, resp2) {
		t.Fatalf("second ws.ferrule returned isError: %s", resp2)
	}
	secondMarker := mtimeOf(t, markerPath)
	if !secondMarker.Equal(firstMarker) {
		t.Fatalf("second ferrule within cadence re-scanned: first=%v second=%v", firstMarker, secondMarker)
	}

	// Backdate the marker beyond cadence and confirm the next ferrule call
	// scans again (marker mtime advances).
	backdateMtime(t, markerPath, pruneScanCadence+time.Minute)
	staleMarker := mtimeOf(t, markerPath)
	resp3 := callLogin(t, server, 3, root, nil)
	if toolIsError(t, resp3) {
		t.Fatalf("third ws.ferrule returned isError: %s", resp3)
	}
	thirdMarker := mtimeOf(t, markerPath)
	if !thirdMarker.After(staleMarker) {
		t.Fatalf("ferrule did not re-scan after marker aged past cadence: before=%v after=%v", staleMarker, thirdMarker)
	}
}

// TestMaybePruneDeletesStaleKeyRecords covers stale-key deletion: a record
// whose mtime exceeds keyRetentionAge is removed by a forced prune scan.
func TestMaybePruneDeletesStaleKeyRecords(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	s := newSessionStore()
	staleKey, err := s.mint("/stale/root", roleLead, "")
	if err != nil {
		t.Fatalf("mint stale: %v", err)
	}
	stalePath := splitKeyPath(t, s, staleKey)
	backdateMtime(t, stalePath, keyRetentionAge+time.Hour)

	s.maybePrune()

	if _, err := os.Stat(stalePath); !os.IsNotExist(err) {
		t.Fatalf("stale key record was not pruned: stat err = %v", err)
	}
}

// TestMaybePruneRetainsRecentlyTouchedRecords covers retention of recently
// touched records: a record freshly touched must survive a forced prune scan
// purely because mtime governs, even if it would otherwise look old by some
// other measure.
func TestMaybePruneRetainsRecentlyTouchedRecords(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	s := newSessionStore()
	freshKey, err := s.mint("/fresh/root", roleLead, "")
	if err != nil {
		t.Fatalf("mint fresh: %v", err)
	}
	freshPath := splitKeyPath(t, s, freshKey)
	// Freshly minted: mtime is "now", well within retention.

	s.maybePrune()

	if _, err := os.Stat(freshPath); err != nil {
		t.Fatalf("freshly touched key record was pruned: %v", err)
	}
}

// TestMaybePruneToleratesMalformedFiles drops a non-JSON-parseable .json file
// into the legacy keys/ and confirms a forced prune scan neither crashes nor
// special-cases it: it is pruned/kept purely by mtime like any other file,
// since the scan never parses record contents.
func TestMaybePruneToleratesMalformedFiles(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	s := newSessionStore()
	malformedPath := writeRawLegacyRecordForTest(t, s, "not-valid-json", "{not valid json")
	backdateMtime(t, malformedPath, keyRetentionAge+time.Hour)

	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("maybePrune panicked on malformed file: %v", r)
			}
		}()
		s.maybePrune()
	}()

	if _, err := os.Stat(malformedPath); !os.IsNotExist(err) {
		t.Fatalf("stale malformed file was not pruned: stat err = %v", err)
	}
}

// TestMaybePruneSkipsWithinCadence directly exercises maybePrune's cadence
// guard: a fresh marker (created by a prior call) prevents a second call from
// deleting a record it would otherwise remove.
func TestMaybePruneSkipsWithinCadence(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	s := newSessionStore()
	staleKey, err := s.mint("/stale/root", roleLead, "")
	if err != nil {
		t.Fatalf("mint stale: %v", err)
	}
	stalePath := splitKeyPath(t, s, staleKey)

	// First call claims the marker without anything to prune yet.
	s.maybePrune()

	// Now backdate the key record past retention, but the marker is fresh, so
	// a second call within cadence must skip the scan and leave it in place.
	backdateMtime(t, stalePath, keyRetentionAge+time.Hour)
	s.maybePrune()

	if _, err := os.Stat(stalePath); err != nil {
		t.Fatalf("record pruned despite being inside scan cadence: %v", err)
	}
}

func TestMaybePruneDoStates(t *testing.T) {
	t.Parallel()

	for _, openRegistry := range []bool{false, true} {
		t.Run(fmt.Sprint(openRegistry), func(t *testing.T) {
			cache := t.TempDir()
			s := newSessionStore()
			s.cacheHome = cache
			now := time.Now()
			s.now = func() time.Time { return now }
			d, err := s.dirs()
			if err != nil {
				t.Fatal(err)
			}
			cacheRoot, err := wsstate.CacheRoot(wsstate.Options{CacheHome: cache})
			if err != nil {
				t.Fatal(err)
			}
			oldKey, err := s.mint("/old", roleLead, "")
			if err != nil {
				t.Fatal(err)
			}
			activeKey, err := s.mint("/active", roleLead, "")
			if err != nil {
				t.Fatal(err)
			}
			backdateMtime(t, d.partPath(oldKey, partKey), keyRetentionAge+time.Hour)
			// Cover legacy deletion as well as a legacy key that is still live.
			if err := os.MkdirAll(d.legacy, 0755); err != nil {
				t.Fatal(err)
			}
			for _, key := range []string{"legacy-expired", "legacy-active"} {
				if err := os.WriteFile(d.legacyPath(key), []byte("{}"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			backdateMtime(t, d.legacyPath("legacy-expired"), keyRetentionAge+time.Hour)
			// A split claim directory without key.json is live until it ages out.
			if err := os.MkdirAll(d.keyDir("split-claim"), 0755); err != nil {
				t.Fatal(err)
			}
			projectDir := filepath.Join(cacheRoot, "proj", "with-state")
			emptyDir := filepath.Join(cacheRoot, "proj", "without-state")
			if err := os.MkdirAll(emptyDir, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(cacheRoot, "proj", "ignore-file"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			staleTime := now.Add(-keyRetentionAge - time.Hour)
			registry := wsdostate.NewDoStateStores(wsdostate.Options{Now: func() time.Time { return staleTime }})
			defer registry.Close()
			store, err := registry.GetOrOpen(projectDir)
			if err != nil {
				t.Fatal(err)
			}
			locals := map[string]bool{
				oldKey: false, activeKey: true,
				"legacy-expired": false, "legacy-active": true,
				"orphan-stale": false, "split-claim": true,
				"permission-split": true, "permission-dir": true, "permission-legacy": true,
				"../invalid": true,
			}
			for key := range locals {
				if _, err := store.Set(context.Background(), "local", key, "k", "1", nil); err != nil {
					t.Fatal(err)
				}
			}
			// Explicitly deleted keys are removed even if their rows are recent.
			freshHandle, err := wsdostate.Open(projectDir, wsdostate.Options{Now: func() time.Time { return now }})
			if err != nil {
				t.Fatal(err)
			}
			for _, key := range []string{oldKey, "legacy-expired", "orphan-recent"} {
				if _, err := freshHandle.Set(context.Background(), "local", key, "k", "2", nil); err != nil {
					t.Fatal(err)
				}
			}
			locals["orphan-recent"] = true
			if err := freshHandle.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := store.Set(context.Background(), "global", "global", "k", "3", nil); err != nil {
				t.Fatal(err)
			}
			if openRegistry {
				s.doStates = func() *wsdostate.DoStateStores { return registry }
			} else {
				if err := registry.Close(); err != nil {
					t.Fatal(err)
				}
				// A configured provider may return nil; pruning must not allocate it.
				s.doStates = func() *wsdostate.DoStateStores { return nil }
			}
			stats, liveChecks := 0, 0
			s.statFile = func(path string) (os.FileInfo, error) {
				if !s.mu.TryLock() {
					t.Fatal("SQLite pruning holds sessionStore.mu")
				}
				s.mu.Unlock()
				stats++
				if !strings.HasSuffix(path, wsdostate.DBName) {
					liveChecks++
				}
				switch path {
				case d.partPath("permission-split", partKey), d.keyDir("permission-dir"), d.legacyPath("permission-legacy"):
					return nil, fs.ErrPermission
				}
				return os.Stat(path)
			}
			s.maybePrune()
			if stats == 0 || liveChecks == 0 {
				t.Fatalf("pruning not exercised: stats=%d live=%d", stats, liveChecks)
			}
			for _, path := range []string{d.keyDir(oldKey), d.legacyPath("legacy-expired")} {
				if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("session not deleted: %s %v", path, err)
				}
			}
			if _, err := os.Stat(filepath.Join(emptyDir, wsdostate.DBName)); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("missing DB created: %v", err)
			}
			if !openRegistry {
				store, err = wsdostate.Open(projectDir, wsdostate.Options{})
				if err != nil {
					t.Fatal(err)
				}
				defer store.Close()
			} else if registry.Existing(projectDir) != store {
				t.Fatal("open handle replaced or closed")
			}
			for key, want := range locals {
				_, _, found, err := store.Get(context.Background(), "local", key, "k")
				if err != nil || found != want {
					t.Errorf("local %s: found=%t want=%t err=%v", key, found, want, err)
				}
			}
			if value, _, found, err := store.Get(context.Background(), "global", "global", "k"); err != nil || !found || value != "3" {
				t.Fatalf("global pruned: %s %t %v", value, found, err)
			}
			firstStats := stats
			s.maybePrune()
			if stats != firstStats {
				t.Fatal("state pruning ignored cadence")
			}
		})
	}
}

func TestMaybePruneDoesNotAllocateDoStateRegistry(t *testing.T) {
	t.Parallel()
	s, _ := newParallelDoTestServer(t)
	dir := doStateProjectDir(t, s, s.root)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	s.sessions.maybePrune()
	assertNoDoStateDB(t, s)
}
