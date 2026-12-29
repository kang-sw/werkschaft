package wsconfig

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestConfigWatchNameEqual(t *testing.T) {
	equal := configWatchNameEqual("CONFIG.JSON", "config.json")
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		if !equal {
			t.Fatal("case-folded watch names should compare equal")
		}
		return
	}
	if equal {
		t.Fatal("case-sensitive watch names should remain distinct")
	}
}

func TestRAMSnapshotCaseInsensitiveInPlaceEdit(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		t.Skip("case-insensitive filesystem behavior is platform-specific")
	}
	CloseWatchers()
	t.Cleanup(CloseWatchers)
	root := wstestutil.CanonicalTempDir(t)
	probe := filepath.Join(root, "WsCaseProbe")
	if err := os.WriteFile(probe, []byte("probe"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "wscaseprobe")); err != nil {
		t.Skipf("temporary volume is case-sensitive: %v", err)
	}

	actualPath := filepath.Join(root, "CONFIG.JSON")
	lookupPath := filepath.Join(root, "config.json")
	write := func(value string) {
		t.Helper()
		if err := os.WriteFile(actualPath, []byte(`{"overrides":{"x":"`+value+`"}}`), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("one")
	if cfg, err := loadConfigView(lookupPath, "test"); err != nil || cfg.Overrides["x"] != "one" {
		t.Fatalf("initial lookup = %+v, %v", cfg, err)
	}
	write("two")
	wstestutil.Wait(t, "case-insensitive native config edit", func() (bool, string) {
		cfg, err := loadConfigView(lookupPath, "test")
		return err == nil && cfg.Overrides["x"] == "two", fmt.Sprintf("%+v %v", cfg, err)
	})
}

func TestRAMSnapshotSteadyReads(t *testing.T) {
	CloseWatchers()
	t.Cleanup(CloseWatchers)
	opts := Options{ConfigHome: wstestutil.CanonicalTempDir(t), CacheHome: wstestutil.CanonicalTempDir(t), RepoRoot: wstestutil.CanonicalTempDir(t)}
	// Seed all file scopes before admission so the steady counter includes
	// project identity/migration hits and committed repo overlays as well.
	projectPath, err := Path(opts)
	if err != nil {
		t.Fatal(err)
	}
	repoPath, _ := RepoPath(opts)
	for _, fixture := range []struct{ path, body string }{
		{projectPath, `{"overrides":{"project.key":"project"}}`},
		{repoPath, `{"overrides":{"repo.key":"repo"}}`},
	} {
		if err := os.MkdirAll(filepath.Dir(fixture.path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(fixture.path, []byte(fixture.body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	path, _ := GlobalPath(opts)
	if err := os.WriteFile(path, []byte(`{"agents":{"model_aliases":{"small":{"codex":{"model":"ram"}}}},"overrides":{"x":"one"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	first, err := LoadAgentTierConfig(opts)
	if err != nil {
		t.Fatal(err)
	}
	r := NewResolver(opts, nil, nil, nil)
	if _, err := r.Get("", "x"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Get("", "repo.key"); err != nil {
		t.Fatal(err)
	}
	snapshots.Lock()
	// Expire every old lease without relying on scheduler speed or sleeping.
	for _, snap := range snapshots.files {
		snap.checked = time.Time{}
	}
	snapshots.Unlock()
	beforeSites := wsstate.FileIOCounters()
	// Ancestor watches also observe unrelated directory activity on Windows.
	// Count every disk operation except asynchronous native watch re-arms.
	// Watcher health and external-edit delivery are checked independently.
	before := beforeSites["file_io_total"] - beforeSites["file_io_watch"]
	for range 1000 {
		for key, want := range map[string]string{"project.key": "project", "repo.key": "repo"} {
			if rv, err := r.Get("", key); err != nil || rv.Value != want {
				t.Fatalf("%s=%+v %v", key, rv, err)
			}
		}
		got, err := LoadAgentTierConfig(opts)
		if err != nil {
			t.Fatal(err)
		}
		if reflect.ValueOf(first.Agents.ModelAliases).Pointer() != reflect.ValueOf(got.Agents.ModelAliases).Pointer() {
			t.Fatal("effective config cloned/rebuilt on hot read")
		}
		if rv, err := r.Get("", "x"); err != nil || rv.Value != "one" {
			t.Fatalf("get=%+v %v", rv, err)
		}
	}
	afterSites := wsstate.FileIOCounters()
	if delta := afterSites["file_io_total"] - afterSites["file_io_watch"] - before; delta != 0 {
		for site, count := range afterSites {
			if diff := count - beforeSites[site]; diff != 0 {
				t.Logf("steady delta %s=%d", site, diff)
			}
		}
		t.Fatalf("steady reads: %d file operations", delta)
	}
	snapshots.Lock()
	defer snapshots.Unlock()
	for dir, watcher := range snapshots.dirs {
		if !watcher.healthy.Load() {
			t.Errorf("steady reads lost native watcher for %s", dir)
		}
	}
	t.Logf("steady reads: 0 disk operations; background watch re-arms: %d", afterSites["file_io_watch"]-beforeSites["file_io_watch"])
}

func TestRAMSnapshotExternalEditAndWriteThrough(t *testing.T) {
	CloseWatchers()
	t.Cleanup(CloseWatchers)
	opts := Options{ConfigHome: wstestutil.CanonicalTempDir(t)}
	path, _ := GlobalPath(opts)
	r := NewResolver(opts, nil, nil, nil)
	if err := r.Set("x", "one", SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	old, err := loadGlobalConfig(opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Set("x", "two", SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	if got, err := r.Get("", "x"); err != nil || got.Value != "two" {
		t.Fatalf("write-through=%+v %v", got, err)
	}
	if old.Overrides["x"] != "one" {
		t.Fatal("published snapshot mutated")
	}
	if err := os.WriteFile(path, []byte(`{"overrides":{"x":"external"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "native config edit", func() (bool, string) {
		got, err := r.Get("", "x")
		return err == nil && got.Value == "external", fmt.Sprintf("%+v %v", got, err)
	})
	// Atomic rename (Git and editors) must retain the directory subscription.
	tmp := filepath.Join(opts.ConfigHome, "replacement")
	if err := os.WriteFile(tmp, []byte(`{"overrides":{"x":"renamed"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := replaceConfigFile(tmp, path); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "atomic config replacement", func() (bool, string) {
		got, err := r.Get("", "x")
		return err == nil && got.Value == "renamed", fmt.Sprintf("%+v %v", got, err)
	})
}

func TestRAMSnapshotWatcherFailureAndRecovery(t *testing.T) {
	CloseWatchers()
	original := startConfigWatch
	t.Cleanup(func() { CloseWatchers(); startConfigWatch = original })
	var failed func()
	starts, stops := 0, 0
	path := filepath.Join(wstestutil.CanonicalTempDir(t), "config.json")
	startConfigWatch = func(target string, _ func(), failure func()) (func(), error) {
		if target != path {
			t.Errorf("watch target = %q, want %q", target, path)
		}
		starts++
		if starts == 1 || starts == 3 {
			return nil, errors.New("native setup failure")
		}
		failed = failure
		return func() { stops++ }, nil
	}
	write := func(value string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(`{"overrides":{"x":"`+value+`"}}`), 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(want string) {
		t.Helper()
		got, err := loadConfigView(path, "test")
		if err != nil || got.Overrides["x"] != want {
			t.Fatalf("got=%+v %v want=%s", got, err, want)
		}
	}
	expire := func() {
		snapshots.Lock()
		snapshots.files[path].checked = time.Time{}
		snapshots.dirs[filepath.Dir(path)].attempted = time.Time{}
		snapshots.Unlock()
	}
	write("one")
	read("one")
	write("two")
	expire()
	read("two")
	if starts != 2 || failed == nil {
		t.Fatal("watcher did not recover")
	}
	failed() // Models an overflow, dropped event, or asynchronous read failure.
	write("three")
	read("three")
	write("four")
	expire()
	read("four")
	CloseWatchers()
	if stops != 2 {
		t.Fatalf("stopped %d native watches, want 2", stops)
	}
}

func TestRAMSnapshotConcurrentRevisions(t *testing.T) {
	CloseWatchers()
	t.Cleanup(CloseWatchers)
	opts := Options{ConfigHome: wstestutil.CanonicalTempDir(t)}
	r := NewResolver(opts, nil, nil, nil)
	if err := r.Set("x", "0", SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				if _, err := LoadAgentTierConfig(opts); err != nil {
					t.Error(err)
				}
				if _, err := r.Get("", "x"); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	for i := range 20 {
		if err := r.Set("x", fmt.Sprint(i), SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
	}
	wg.Wait()
}

func TestRAMSnapshotCASReadsFreshLockedBytes(t *testing.T) {
	CloseWatchers()
	t.Cleanup(CloseWatchers)
	opts := Options{ConfigHome: wstestutil.CanonicalTempDir(t)}
	r := NewResolver(opts, nil, nil, nil)
	one := []byte(`{"nodes":{"review":{"*":"codex.small"}}}`)
	two := []byte(`{"nodes":{"review":{"*":"codex.large"}}}`)
	if err := r.SetStructured(ItemAgentTierRouting, one, ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	_, opened, err := LoadTierRoutingRevision(opts)
	if err != nil {
		t.Fatal(err)
	}
	path, _ := GlobalPath(opts)
	// Suppress notification to model a concurrent external edit whose native
	// event has not arrived before the CAS precondition enters the write lock.
	if err := os.WriteFile(path, append(append([]byte(`{"structured_overrides":{"agent.tier_routing":`), two...), '}', '}'), 0600); err != nil {
		t.Fatal(err)
	}
	stale := errors.New("stale graph")
	err = r.SetStructuredIf(ItemAgentTierRouting, one, ScopeGlobal, func(current Config) error {
		if TierRoutingRevision(current) != opened {
			return stale
		}
		return nil
	})
	if !errors.Is(err, stale) {
		t.Fatalf("CAS overwrote external edit: %v", err)
	}
	fresh, err := readConfigFresh(path)
	if err != nil || TierRoutingRevision(fresh) == opened {
		t.Fatalf("external graph lost: %+v %v", fresh, err)
	}
}

func TestRAMSnapshotAbsentDirectoryAndCreation(t *testing.T) {
	CloseWatchers()
	t.Cleanup(CloseWatchers)
	root := wstestutil.CanonicalTempDir(t)
	dir := filepath.Join(root, "new", "nested")
	path := filepath.Join(dir, "config.json")
	if _, err := loadConfigView(path, "test"); err != nil {
		t.Fatal(err)
	}
	snapshots.Lock()
	snapshots.files[path].checked = time.Time{}
	snapshots.Unlock()
	before := wsstate.FileIOCounters()["file_io_total"]
	for range 100 {
		if _, err := loadConfigView(path, "test"); err != nil {
			t.Fatal(err)
		}
	}
	if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
		t.Fatalf("absent optional config: %d operations", delta)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"overrides":{"x":"created"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "new nested config directory", func() (bool, string) {
		cfg, err := loadConfigView(path, "test")
		return err == nil && cfg.Overrides["x"] == "created", fmt.Sprintf("%+v %v", cfg, err)
	})
	if err := os.WriteFile(path, []byte(`{"overrides":{"x":"edited"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "rearmed nested config directory", func() (bool, string) {
		cfg, err := loadConfigView(path, "test")
		return err == nil && cfg.Overrides["x"] == "edited", fmt.Sprintf("%+v %v", cfg, err)
	})
}

func TestRAMSnapshotBoundedWatchersAndClose(t *testing.T) {
	CloseWatchers()
	original := startConfigWatch
	t.Cleanup(func() { CloseWatchers(); startConfigWatch = original })
	starts, stops := 0, 0
	wantTarget := ""
	startConfigWatch = func(target string, _ func(), _ func()) (func(), error) {
		if target != wantTarget {
			t.Errorf("watch target = %q, want %q", target, wantTarget)
		}
		starts++
		return func() { stops++ }, nil
	}
	root := wstestutil.CanonicalTempDir(t)
	for i := range snapshotLimit + 10 {
		path := filepath.Join(root, fmt.Sprint(i), "config.json")
		wantTarget = filepath.Dir(path) // The first missing component.
		if _, err := loadConfigView(path, "test"); err != nil {
			t.Fatal(err)
		}
	}
	snapshots.Lock()
	files, dirs := len(snapshots.files), len(snapshots.dirs)
	snapshots.Unlock()
	if files > snapshotLimit || dirs > snapshotLimit || starts-stops > snapshotLimit {
		t.Fatalf("unbounded cache: files=%d dirs=%d live=%d", files, dirs, starts-stops)
	}
	CloseWatchers()
	if starts != stops {
		t.Fatalf("Close leaked %d watchers", starts-stops)
	}
}

func TestRAMSnapshotPublicationCannotSwallowExternalEvent(t *testing.T) {
	CloseWatchers()
	original := startConfigWatch
	t.Cleanup(func() { CloseWatchers(); startConfigWatch = original })
	var event func()
	path := filepath.Join(wstestutil.CanonicalTempDir(t), "config.json")
	startConfigWatch = func(target string, changed func(), _ func()) (func(), error) {
		if target != path {
			t.Errorf("watch target = %q, want %q", target, path)
		}
		event = changed
		return func() {}, nil
	}
	if _, err := loadConfigView(path, "test"); err != nil {
		t.Fatal(err)
	}
	publication := captureConfigPublication(path)
	// The writer's rename has completed; an external writer overtakes it before
	// it can publish RAM. Deliver that external event at this exact boundary.
	external := []byte(`{"overrides":{"x":"external"}}`)
	if err := os.WriteFile(path, external, 0600); err != nil {
		t.Fatal(err)
	}
	event()
	publishConfigPath(path, []byte(`{"overrides":{"x":"writer"}}`), publication)
	got, err := loadConfigView(path, "test")
	if err != nil || got.Overrides["x"] != "external" {
		t.Fatalf("publication swallowed external revision: %+v %v", got, err)
	}
}

func TestRAMSnapshotAncestorReplacementRearms(t *testing.T) {
	if runtime.GOOS == "windows" {
		// NTFS forbids renaming ancestors while a descendant watch handle is open.
		t.Skip("Windows cannot rename an ancestor of an open watched directory")
	}
	for _, depth := range []int{1, 2, 3} {
		t.Run(fmt.Sprint(depth), func(t *testing.T) {
			CloseWatchers()
			t.Cleanup(CloseWatchers)
			root := wstestutil.CanonicalTempDir(t)
			dir := filepath.Join(root, "a", "b", "c", "cfg")
			path := filepath.Join(dir, "config.json")
			write := func(value string) {
				t.Helper()
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(`{"overrides":{"x":"`+value+`"}}`), 0600); err != nil {
					t.Fatal(err)
				}
			}
			wait := func(value string) {
				t.Helper()
				wstestutil.Wait(t, "ancestor replacement config "+value, func() (bool, string) {
					cfg, err := loadConfigView(path, "test")
					return err == nil && cfg.Overrides["x"] == value, fmt.Sprintf("%+v %v", cfg, err)
				})
			}
			write("old")
			wait("old")
			ancestor := dir
			for range depth {
				ancestor = filepath.Dir(ancestor)
			}
			if err := os.Rename(ancestor, filepath.Join(root, "retired")); err != nil {
				t.Fatal(err)
			}
			write("new")
			wait("new")
			// A fresh subscription must cover subsequent edits to the replacement.
			write("edited")
			wait("edited")
			snapshots.Lock()
			healthy := snapshots.dirs[dir].healthy.Load()
			snapshots.Unlock()
			if !healthy {
				t.Fatal("namespace replacement never recovered native trust")
			}
		})
	}
}

func TestRAMSnapshotRepeatedNativeFailuresKeepRetryBounded(t *testing.T) {
	CloseWatchers()
	original := startConfigWatch
	t.Cleanup(func() { CloseWatchers(); startConfigWatch = original })
	starts, stops := 0, 0
	var fail func()
	path := filepath.Join(wstestutil.CanonicalTempDir(t), "config.json")
	startConfigWatch = func(target string, _ func(), failed func()) (func(), error) {
		if target != path {
			t.Errorf("watch target = %q, want %q", target, path)
		}
		starts++
		fail = failed
		return func() { stops++ }, nil
	}
	read := func(value string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(`{"overrides":{"x":"`+value+`"}}`), 0600); err != nil {
			t.Fatal(err)
		}
		cfg, err := loadConfigView(path, "test")
		if err != nil || cfg.Overrides["x"] != value {
			t.Fatalf("%+v %v", cfg, err)
		}
	}
	read("one")
	fail()
	read("two") // First failure recovers immediately.
	fail()
	read("three") // Repeated failure reloads but does not churn native setup.
	if starts != 2 {
		t.Fatalf("repeated failure made %d native admissions, want2", starts)
	}
	CloseWatchers()
	if stops != starts {
		t.Fatalf("stopped %d/%d watchers", stops, starts)
	}
}

func TestRAMSnapshotLinuxNativeWatchBudget(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux instance budget")
	}
	CloseWatchers()
	original := startConfigWatch
	starts, stops := 0, 0
	var last string
	startConfigWatch = func(target string, _ func(), _ func()) (func(), error) {
		if target != last {
			t.Errorf("watch target = %q, want %q", target, last)
		}
		starts++
		return func() { stops++ }, nil
	}
	t.Cleanup(func() { CloseWatchers(); startConfigWatch = original })
	root := wstestutil.CanonicalTempDir(t)
	for i := range snapshotLimit + 3 {
		last = filepath.Join(root, fmt.Sprint(i), "config.json")
		if err := os.MkdirAll(filepath.Dir(last), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(last, []byte(`{"overrides":{"x":"one"}}`), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := configSnapshot(last); err != nil {
			t.Fatal(err)
		}
	}
	if starts != snapshotLimit+3 {
		t.Fatalf("starts = %d, want %d", starts, snapshotLimit+3)
	}
	// Native subscriptions stop at the watched-directory bound; eviction releases
	// the old subscription instead of degrading the next directory to polling.
	snapshots.Lock()
	if len(snapshots.dirs) != watchedDirLimit || !snapshots.dirs[filepath.Dir(last)].healthy.Load() {
		t.Error("watched directory bound or native admission lost")
	}
	snapshots.Unlock()
	if starts-stops != watchedDirLimit {
		t.Fatalf("live watches = %d, want %d", starts-stops, watchedDirLimit)
	}
	CloseWatchers()
	if stops != starts {
		t.Fatalf("stops = %d, starts = %d", stops, starts)
	}
}
