package mcp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsdostate"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

func sideHistory(t *testing.T, db *sessionDB, key string, at time.Time) string {
	t.Helper()
	path := filepath.Join(db.dirs.cacheRoot(), wsmailbox.HistoryDirName, key)
	if err := os.MkdirAll(path, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
	return path
}

func sideExists(t *testing.T, path string, want bool) {
	t.Helper()
	_, err := os.Lstat(path)
	if want && err != nil || !want && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("path %s: err=%v, want exists=%v", path, err, want)
	}
}

func TestSessionGCHistoryBudgetWrapAndBackoff(t *testing.T) {
	db, now := sessionGCFixture(t)
	for i := 0; i < 1030; i++ {
		sideHistory(t, db, fmt.Sprintf("history-%04d", i), now.Add(-2*time.Hour))
	}
	seen := map[string]bool{}
	approve := func(keys []string) error {
		if len(keys) > 64 {
			t.Fatalf("unbounded history batch: %d", len(keys))
		}
		for _, key := range keys {
			seen[key] = true
		}
		return nil
	}
	run := func(at time.Time, allow bool) {
		t.Helper()
		if err := db.gcHistorySide(context.Background(), at, now.Add(-time.Hour), false, approve, func(string) bool { return allow }); err != nil {
			t.Fatal(err)
		}
	}
	run(now, false)
	if len(seen) != 512 || db.gcHistory.dir == nil {
		t.Fatalf("first pass: seen=%d cursor=%+v", len(seen), db.gcHistory)
	}
	run(now, false)
	if len(seen) != 1024 {
		t.Fatalf("second history budget: %d", len(seen))
	}
	run(now, false)
	if len(seen) != 1030 || !db.gcHistory.retryAt.Equal(now.Add(12*time.Hour)) || db.gcHistory.dir != nil {
		t.Fatalf("cycle did not finish/back off: seen=%d cursor=%+v", len(seen), db.gcHistory)
	}
	seen = map[string]bool{}
	run(now.Add(11*time.Hour), true)
	if len(seen) != 0 {
		t.Fatal("backoff ignored fake now")
	}
	for i := 0; i < 3; i++ {
		run(now.Add(12*time.Hour), true)
	}
	if !db.gcHistory.retryAt.IsZero() {
		t.Fatal("progress cycle backed off")
	}
	if len(seen) != 1030 {
		t.Fatalf("wrap skipped retained prefix: %d", len(seen))
	}
	for key := range seen {
		sideExists(t, filepath.Join(db.dirs.cacheRoot(), wsmailbox.HistoryDirName, key), false)
	}
}

func TestSessionGCLocalIDBudgetRetainedPrefix(t *testing.T) {
	db, now := sessionGCFixture(t)
	keys := map[string]bool{}
	for i := 0; i < 1030; i++ {
		keys[fmt.Sprintf("local-%04d", i)] = true
	}
	stores, store, project, _ := seedDoStatePruneFixture(t, db.dirs.cacheRoot(), now, keys, nil)
	seen := map[string]bool{}
	allow := false
	approve := func(keys []string) error {
		if len(keys) > 64 {
			t.Fatalf("unbounded policy batch: %d", len(keys))
		}
		for _, key := range keys {
			seen[key] = true
		}
		return nil
	}
	run := func(at time.Time) {
		t.Helper()
		if err := db.gcLocalSide(context.Background(), at, now.Add(-time.Hour), nil, stores, approve, func(key string) bool { return allow || key >= "local-0512" }); err != nil {
			t.Fatal(err)
		}
	}
	run(now)
	if len(seen) != 512 || db.gcProjects.after != "local-0511" {
		t.Fatalf("ID budget: seen=%d after=%q", len(seen), db.gcProjects.after)
	}
	run(now)
	run(now)
	if len(seen) != 1030 {
		t.Fatalf("retained prefix starved suffix: %d", len(seen))
	}
	for _, key := range []string{"local-0000", "local-0511", "local-0512", "local-1029"} {
		_, _, found, err := store.Get(context.Background(), "local", key, "k")
		if err != nil || found != (key < "local-0512") {
			t.Fatalf("%s: found=%v err=%v", key, found, err)
		}
	}
	// A zero-progress cycle backs off, then wraps to previously retained IDs.
	seen = map[string]bool{}
	for i := 0; i < 3; i++ {
		run(now)
	}
	if !db.gcProjects.retryAt.Equal(now.Add(12 * time.Hour)) {
		t.Fatalf("no local backoff: %+v", db.gcProjects)
	}
	allow = true
	seen = map[string]bool{}
	run(now.Add(11 * time.Hour))
	if len(seen) != 0 {
		t.Fatal("local backoff ignored")
	}
	run(now.Add(12 * time.Hour))
	run(now.Add(12 * time.Hour))
	page, err := stores.LocalSessionPage(context.Background(), project, "", 64)
	if err != nil || len(page) != 0 {
		t.Fatalf("wrap left local rows: %v %v", page, err)
	}
}

func TestSessionGCProjectBudgetAndBrokenDatabase(t *testing.T) {
	db, now := sessionGCFixture(t)
	root := filepath.Join(db.dirs.cacheRoot(), "proj")
	// Every project is broken: consuming the project still must advance the cursor.
	for i := 0; i < 40; i++ {
		dir := filepath.Join(root, fmt.Sprintf("project-%02d", i))
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "do-state.db"), []byte("not sqlite"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	stores := wsdostate.NewDoStateStores(wsdostate.Options{})
	t.Cleanup(func() {
		if err := stores.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := db.gcLocalSide(context.Background(), now, now.Add(-time.Hour), nil, stores, func([]string) error { return nil }, func(string) bool { return true }); err == nil {
		t.Fatal("expected broken project errors")
	}
	if db.gcProjects.dir == nil {
		t.Fatal("project budget did not retain cursor")
	}
	// The next bounded pass reaches EOF despite every preceding project failing.
	if err := db.gcLocalSide(context.Background(), now, now.Add(-time.Hour), nil, stores, func([]string) error { return nil }, func(string) bool { return true }); err == nil {
		t.Fatal("expected remaining broken project errors")
	}
	if db.gcProjects.dir != nil || !db.gcProjects.retryAt.Equal(now.Add(12*time.Hour)) {
		t.Fatalf("broken prefix prevented cycle completion: %+v", db.gcProjects)
	}
}

func TestSessionGCSideMissingVetoAncestorsAndRevalidation(t *testing.T) {
	for _, kind := range []string{"veto", "parent", "policy", "revalidate"} {
		t.Run(kind, func(t *testing.T) {
			db, now := sessionGCFixture(t)
			key := "missing-side"
			history := sideHistory(t, db, key, now.Add(-2*time.Hour))
			stores, store, _, _ := seedDoStatePruneFixture(t, db.dirs.cacheRoot(), now, map[string]bool{key: true}, []string{key})
			if kind == "parent" {
				sessionGCSeed(t, db, "child-side", key, "", now)
			}
			if kind == "policy" {
				sessionGCSeed(t, db, "child-side", "", key, now)
			}
			calls := 0
			check := func(_ context.Context, cs []wsdashboard.SessionGCCandidate) (map[string]bool, error) {
				calls++
				for _, c := range cs {
					if !c.Missing {
						t.Fatal("side policy candidate not Missing")
					}
				}
				if kind == "revalidate" {
					sessionGCSeed(t, db, key, "", "", now)
				}
				if kind == "veto" {
					return map[string]bool{}, nil
				}
				return sessionGCApprove(context.Background(), cs)
			}
			db.gcProjects.retryAt = now.Add(12 * time.Hour)
			// Explicit deletion is not permission to override a subsequent Missing veto.
			if err := db.gcSideData(context.Background(), []string{key}, now, now.Add(-time.Hour), check, stores); err != nil {
				t.Fatal(err)
			}
			sideExists(t, history, true)
			_, _, found, err := store.Get(context.Background(), "local", key, "k")
			if err != nil || !found {
				t.Fatalf("protected local lost: %v %v", found, err)
			}
			if (kind == "parent" || kind == "policy") && calls != 0 {
				t.Fatal("missing ancestor sent to policy")
			}
			if kind == "veto" && calls != 2 {
				t.Fatalf("local and history policy calls=%d", calls)
			}
			if kind == "revalidate" && calls != 1 {
				t.Fatalf("policy calls=%d", calls)
			}
		})
	}
}

func TestSessionGCHistoryCallbackReplacementAndInvalidNames(t *testing.T) {
	for _, replacement := range []bool{false, true} {
		t.Run(fmt.Sprint(replacement), func(t *testing.T) {
			if replacement && runtime.GOOS == "windows" {
				t.Skip("Windows open directory handles prevent callback rename")
			}
			db, now := sessionGCFixture(t)
			stale := now.Add(-2 * time.Hour)
			original := sideHistory(t, db, "valid-side", stale)
			invalid := sideHistory(t, db, "bad.name", stale)
			root := filepath.Dir(original)
			approve := func(keys []string) error {
				if len(keys) != 1 || keys[0] != "valid-side" {
					t.Fatalf("invalid name approved: %v", keys)
				}
				if replacement {
					if err := os.Rename(root, root+"-old"); err != nil {
						t.Fatal(err)
					}
					sideHistory(t, db, "valid-side", stale)
				}
				return nil
			}
			if err := db.gcHistorySide(context.Background(), now, now.Add(-time.Hour), false, approve, func(string) bool { return true }); err != nil {
				t.Fatal(err)
			}
			if replacement && db.gcHistory.dir != nil {
				t.Fatal("replaced history cursor survived")
			}
			sideExists(t, original, replacement)
			if replacement {
				sideExists(t, filepath.Join(root+"-old", "valid-side"), true)
				invalid = filepath.Join(root+"-old", "bad.name")
			}
			sideExists(t, invalid, true)
		})
	}
}

func TestSessionGCSideCancellationAndShutdown(t *testing.T) {
	for _, shutdown := range []bool{false, true} {
		t.Run(fmt.Sprint(shutdown), func(t *testing.T) {
			db, now := sessionGCFixture(t)
			history := sideHistory(t, db, "cancel-side", now.Add(-2*time.Hour))
			root := filepath.Join(db.dirs.cacheRoot(), "proj")
			if err := os.MkdirAll(root, 0755); err != nil {
				t.Fatal(err)
			}
			for _, pair := range []struct {
				c    *sessionSideCursor
				root string
			}{{&db.gcProjects, root}, {&db.gcHistory, filepath.Dir(history)}} {
				if ok, err := pair.c.startSidePass(pair.root, now, false); err != nil || !ok {
					t.Fatalf("open cursor: %v %v", ok, err)
				}
			}
			projects, hist := db.gcProjects.dir, db.gcHistory.dir
			if shutdown {
				if err := db.close(); err != nil {
					t.Fatal(err)
				}
			} else {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				if err := db.gcSideData(ctx, nil, now, now.Add(-time.Hour), sessionGCApprove, nil); !errors.Is(err, context.Canceled) {
					t.Fatalf("cancel: %v", err)
				}
			}
			for _, f := range []*os.File{projects, hist} {
				if _, err := f.Stat(); !errors.Is(err, os.ErrClosed) {
					t.Fatalf("cursor not closed: %v", err)
				}
			}
			if db.gcProjects.dir != nil || db.gcHistory.dir != nil {
				t.Fatal("cursor survived")
			}
			sideExists(t, history, true)
		})
	}
}

func TestSessionGCSideSymlinkRoots(t *testing.T) {
	db, now := sessionGCFixture(t)
	outside := t.TempDir()
	key := filepath.Join(outside, "valid-side")
	if err := os.Mkdir(key, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(key, now.Add(-2*time.Hour), now.Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"proj", wsmailbox.HistoryDirName} {
		if err := os.Symlink(outside, filepath.Join(db.dirs.cacheRoot(), name)); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
	}
	stores := wsdostate.NewDoStateStores(wsdostate.Options{Now: func() time.Time { return now.Add(-2 * time.Hour) }})
	t.Cleanup(func() {
		if err := stores.Close(); err != nil {
			t.Error(err)
		}
	})
	store, err := stores.GetOrOpen(key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Set(context.Background(), "local", "symlink-side", "k", "1", nil); err != nil {
		t.Fatal(err)
	}
	calls := 0
	if err := db.gcSideData(context.Background(), nil, now, now.Add(-time.Hour), func(context.Context, []wsdashboard.SessionGCCandidate) (map[string]bool, error) {
		calls++
		return nil, nil
	}, stores); err != nil {
		t.Fatal(err)
	}
	if !db.gcProjects.retryAt.IsZero() {
		t.Fatal("traversed symlink project root")
	}
	if calls != 0 {
		t.Fatal("followed symlink root")
	}
	sideExists(t, key, true)
}

func TestSessionGCProjectFailureDoesNotBlockHealthyProject(t *testing.T) {
	db, now := sessionGCFixture(t)
	stores, store, _, _ := seedDoStatePruneFixture(t, db.dirs.cacheRoot(), now, map[string]bool{"healthy-side": true}, nil)
	bad := filepath.Join(db.dirs.cacheRoot(), "proj", "broken")
	if err := os.MkdirAll(bad, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bad, "do-state.db"), []byte("not sqlite"), 0600); err != nil {
		t.Fatal(err)
	}
	if ok, err := db.gcProjects.startSidePass(filepath.Dir(bad), now, false); err != nil || !ok {
		t.Fatalf("start: %v %v", ok, err)
	}
	db.gcProjects.project = "broken" // Queue the bad project first regardless of filesystem iteration order.
	if err := db.gcSideData(context.Background(), nil, now, now.Add(-time.Hour), sessionGCApprove, stores); err == nil {
		t.Fatal("expected broken database error")
	}
	_, _, found, err := store.Get(context.Background(), "local", "healthy-side", "k")
	if err != nil || found {
		t.Fatalf("healthy project blocked: found=%v err=%v", found, err)
	}
}

func TestSessionGCHealthyProjectBudgetRetainedPrefix(t *testing.T) {
	db, now := sessionGCFixture(t)
	root := filepath.Join(db.dirs.cacheRoot(), "proj")
	stores := wsdostate.NewDoStateStores(wsdostate.Options{Now: func() time.Time { return now.Add(-2 * time.Hour) }})
	t.Cleanup(func() {
		if err := stores.Close(); err != nil {
			t.Error(err)
		}
	})
	for i := 0; i < 40; i++ {
		store, err := stores.GetOrOpen(filepath.Join(root, fmt.Sprintf("healthy-%02d", i)))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.Set(context.Background(), "local", fmt.Sprintf("key-%02d", i), "k", "1", nil); err != nil {
			t.Fatal(err)
		}
	}
	// Sample the filesystem's own stream order; never assume lexicographic ReadDir order.
	f, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := f.ReadDir(-1)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	retained := map[string]bool{}
	for _, entry := range entries[:33] {
		var i int
		if _, err := fmt.Sscanf(entry.Name(), "healthy-%02d", &i); err != nil {
			t.Fatal(err)
		}
		retained[fmt.Sprintf("key-%02d", i)] = true
	}
	seen := map[string]bool{}
	approve := func(keys []string) error {
		for _, key := range keys {
			seen[key] = true
		}
		return nil
	}
	run := func() {
		t.Helper()
		if err := db.gcLocalSide(context.Background(), now, now.Add(-time.Hour), nil, stores, approve, func(key string) bool { return !retained[key] }); err != nil {
			t.Fatal(err)
		}
	}
	run()
	if len(seen) != 32 {
		t.Fatalf("project cap = %d, want 32", len(seen))
	}
	run()
	if len(seen) != 40 || !db.gcProjects.retryAt.IsZero() {
		t.Fatalf("suffix starved or progress backed off: seen=%d cursor=%+v", len(seen), db.gcProjects)
	}
	for i := 0; i < 40; i++ {
		key := fmt.Sprintf("key-%02d", i)
		store, err := stores.GetOrOpen(filepath.Join(root, fmt.Sprintf("healthy-%02d", i)))
		if err != nil {
			t.Fatal(err)
		}
		_, _, found, err := store.Get(context.Background(), "local", key, "k")
		if err != nil || found != retained[key] {
			t.Fatalf("%s: found=%v err=%v", key, found, err)
		}
	}
}

func TestSessionGCLocalCallbackReplacement(t *testing.T) {
	for _, replaceRoot := range []bool{false, true} {
		t.Run(fmt.Sprint(replaceRoot), func(t *testing.T) {
			if replaceRoot && runtime.GOOS == "windows" {
				t.Skip("Windows open directory handles prevent callback rename")
			}
			db, now := sessionGCFixture(t)
			stores, _, project, _ := seedDoStatePruneFixture(t, db.dirs.cacheRoot(), now, map[string]bool{"replace-side": true}, nil)
			// Release SQLite handles before renaming the project, including on Windows.
			if err := stores.Close(); err != nil {
				t.Fatal(err)
			}
			maintenance := wsdostate.NewDoStateStores(wsdostate.Options{})
			t.Cleanup(func() {
				if err := maintenance.Close(); err != nil {
					t.Error(err)
				}
			})
			target := project
			if replaceRoot {
				target = filepath.Dir(project)
			}
			approve := func([]string) error {
				// Cold maintenance handles close before policy callbacks. Keep the
				// registry usable and move the old tree outside the scanned root.
				if err := os.Rename(target, filepath.Join(t.TempDir(), "old")); err != nil {
					t.Fatal(err)
				}
				replacement, err := wsdostate.Open(project, wsdostate.Options{Now: func() time.Time { return now.Add(-wsdashboard.RegistryRetention - time.Hour) }})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := replacement.Set(context.Background(), "local", "replace-side", "k", "2", nil); err != nil {
					t.Fatal(err)
				}
				if err := replacement.Close(); err != nil {
					t.Fatal(err)
				}
				return nil
			}
			if err := db.gcLocalSide(context.Background(), now, now.Add(-time.Hour), nil, maintenance, approve, func(string) bool { return true }); err != nil {
				t.Fatal(err)
			}
			if replaceRoot && db.gcProjects.dir != nil {
				t.Fatal("replaced project root cursor survived")
			}
			replacement, err := wsdostate.Open(project, wsdostate.Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer replacement.Close()
			value, _, found, err := replacement.Get(context.Background(), "local", "replace-side", "k")
			if err != nil || !found || value != "2" {
				t.Fatalf("replacement pruned: %q %v %v", value, found, err)
			}
		})
	}
}

func TestSessionGCSidePermissionsExpireBetweenBatches(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprint(fail), func(t *testing.T) {
			db, now := sessionGCFixture(t)
			ctx := context.Background()
			key := "batch-000"
			keys := map[string]bool{}
			for i := 0; i < 65; i++ {
				keys[fmt.Sprintf("batch-%03d", i)] = true
			}
			stores, store, project, _ := seedDoStatePruneFixture(t, db.dirs.cacheRoot(), now, keys, nil)
			history := sideHistory(t, db, key, now.Add(-2*time.Hour))
			repeated, err := stores.GetOrOpen(filepath.Join(filepath.Dir(project), "repeated"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := repeated.Set(ctx, "local", key, "k", "1", nil); err != nil {
				t.Fatal(err)
			}
			if ok, err := db.gcProjects.startSidePass(filepath.Dir(project), now, false); err != nil || !ok {
				t.Fatalf("start: %v %v", ok, err)
			}
			db.gcProjects.project = filepath.Base(project)
			policyErr := errors.New("policy uncertain")
			calls, keyCalls := 0, 0
			check := func(_ context.Context, cs []wsdashboard.SessionGCCandidate) (map[string]bool, error) {
				calls++
				for _, c := range cs {
					if !c.Missing {
						t.Fatal("side candidate not Missing")
					}
					if c.ReplyID == wsmailbox.ReplyID(key) {
						keyCalls++
					}
				}
				if calls == 1 {
					if len(cs) != 64 || keyCalls != 1 {
						t.Fatalf("first local page: candidates=%d keyCalls=%d", len(cs), keyCalls)
					}
					return sessionGCApprove(ctx, cs)
				}
				if fail && calls == 2 {
					return nil, policyErr
				}
				return map[string]bool{}, nil
			}
			err = db.gcSideData(ctx, nil, now, now.Add(-time.Hour), check, stores)
			if fail && !errors.Is(err, policyErr) || !fail && err != nil {
				t.Fatalf("cascade error: %v", err)
			}
			sideExists(t, history, true)
			for _, pair := range []struct {
				store *wsdostate.Store
				key   string
				want  bool
			}{{store, key, false}, {store, "batch-064", true}, {repeated, key, true}} {
				_, _, found, err := pair.store.Get(ctx, "local", pair.key, "k")
				if err != nil || found != pair.want {
					t.Fatalf("%s: found=%v want=%v err=%v", pair.key, found, pair.want, err)
				}
			}
			if keyCalls < 2 {
				t.Fatalf("history reused local permission: keyCalls=%d", keyCalls)
			}
			// Revisit the same project and key on another pass after policy changed.
			if _, err := store.Set(ctx, "local", key, "k", "1", nil); err != nil {
				t.Fatal(err)
			}
			before := keyCalls
			if err := db.gcSideData(ctx, []string{key}, now, now.Add(-time.Hour), check, stores); err != nil {
				t.Fatal(err)
			}
			_, _, found, err := store.Get(ctx, "local", key, "k")
			if err != nil || !found || keyCalls <= before {
				t.Fatalf("repeat project: found=%v keyCalls=%d before=%d err=%v", found, keyCalls, before, err)
			}
			sideExists(t, history, true)
		})
	}
}

func TestSessionGCHistoryRemovalFailureKeepsStream(t *testing.T) {
	db, now := sessionGCFixture(t)
	for i := 0; i < 1030; i++ {
		sideHistory(t, db, fmt.Sprintf("failure-%04d", i), now.Add(-2*time.Hour))
	}
	failure := errors.New("persistent removal failure")
	first := ""
	blocked := true
	attempts := 0
	remove := func(path string) error {
		if first == "" {
			first = path
		}
		if path == first {
			attempts++
			if blocked {
				return failure
			}
		}
		return os.RemoveAll(path)
	}
	approve := func(keys []string) error { return nil }
	run := func(wantError bool) {
		t.Helper()
		err := db.gcHistorySideRemove(context.Background(), now, now.Add(-time.Hour), false, approve, func(string) bool { return true }, remove)
		if errors.Is(err, failure) != wantError || err != nil && !errors.Is(err, failure) {
			t.Fatalf("removal: %v", err)
		}
	}
	run(true)
	if db.gcHistory.dir == nil || attempts != 1 {
		t.Fatal("failure reset stream")
	}
	run(false)
	run(false)
	entries, err := os.ReadDir(filepath.Dir(first))
	if err != nil || len(entries) != 1 {
		t.Fatalf("healthy suffix retained: %d %v", len(entries), err)
	}
	run(true)
	if attempts != 2 {
		t.Fatalf("retry attempts: %d", attempts)
	}
	blocked = false
	if err := db.gcHistorySideRemove(context.Background(), now, now.Add(-time.Hour), true, approve, func(string) bool { return true }, remove); err != nil {
		t.Fatal(err)
	}
	sideExists(t, first, false)
}

func TestSessionGCHistoryLaterPolicyUncertainty(t *testing.T) {
	db, now := sessionGCFixture(t)
	paths := map[string]string{}
	for i := 0; i < 130; i++ {
		key := fmt.Sprintf("uncertain-%03d", i)
		paths[key] = sideHistory(t, db, key, now.Add(-2*time.Hour))
	}
	failure := errors.New("later policy uncertain")
	calls := 0
	permitted := map[string]bool{}
	removed := map[string]bool{}
	approve := func(keys []string) error {
		calls++
		if len(keys) > 64 {
			t.Fatalf("policy group: %d", len(keys))
		}
		permitted = map[string]bool{}
		if calls == 2 {
			return failure
		}
		for _, key := range keys {
			permitted[key] = true
			removed[key] = true
		}
		return nil
	}
	err := db.gcHistorySide(context.Background(), now, now.Add(-time.Hour), false, approve, func(key string) bool { return permitted[key] })
	if !errors.Is(err, failure) || calls != 2 || len(removed) != 64 {
		t.Fatalf("policy calls=%d removed=%d err=%v", calls, len(removed), err)
	}
	for key, path := range paths {
		sideExists(t, path, !removed[key])
	}
	if db.gcHistory.dir != nil {
		t.Fatal("uncertain policy retained cursor")
	}
}
