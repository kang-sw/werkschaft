package wsconfig

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdirwatch"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type watchCounter struct {
	mu            sync.Mutex
	starts, stops map[string]int
}

func newWatchCounter() *watchCounter {
	return &watchCounter{starts: map[string]int{}, stops: map[string]int{}}
}

// Counts are keyed by the exact watch target, so a wrong target reads as zero.
func (w *watchCounter) start(path string, _ func(), _ func()) (func(), error) {
	w.mu.Lock()
	w.starts[path]++
	w.mu.Unlock()
	return func() { w.mu.Lock(); w.stops[path]++; w.mu.Unlock() }, nil
}

// counts reports the direct config.json watch of dir.
func (w *watchCounter) counts(dir string) (int, int) {
	path := filepath.Join(dir, "config.json")
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.starts[path], w.stops[path]
}

func (w *watchCounter) totals() (starts, stops int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, n := range w.starts {
		starts += n
	}
	for _, n := range w.stops {
		stops += n
	}
	return
}

// isolateWatchers resets the cache and restores package hooks afterwards.
func isolateWatchers(t *testing.T) {
	t.Helper()
	CloseWatchers()
	origWatch, origLimit := startConfigWatch, watchedDirLimit
	t.Cleanup(func() {
		startConfigWatch, watchedDirLimit = origWatch, origLimit
		CloseWatchers()
	})
}

func writeForgetRepoConfig(t *testing.T, root, body string) string {
	t.Helper()
	dir := filepath.Join(root, ".ws-workflow")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func cachedUnder(root string) (files, dirs int) {
	snapshots.Lock()
	defer snapshots.Unlock()
	p := nativeConfigPathProbe()
	for k := range snapshots.files {
		if p.withinRoot(k, root) {
			files++
		}
	}
	for k := range snapshots.dirs {
		if p.withinRoot(k, root) {
			dirs++
		}
	}
	return
}

func TestRAMSnapshotForgetRootStopsOnlyThatRoot(t *testing.T) {
	isolateWatchers(t)
	wc := newWatchCounter()
	startConfigWatch = wc.start
	base := wstestutil.CanonicalTempDir(t)
	a, b := filepath.Join(base, "A"), filepath.Join(base, "B")
	pa := writeForgetRepoConfig(t, a, `{"overrides":{"x":"one"}}`)
	pb := writeForgetRepoConfig(t, b, `{"overrides":{"x":"b"}}`)
	for _, p := range []string{pa, pb} {
		if _, err := loadConfigView(p, "test"); err != nil {
			t.Fatal(err)
		}
	}
	dirA, dirB := filepath.Dir(pa), filepath.Dir(pb)
	if s, _ := wc.counts(dirA); s != 1 {
		t.Fatalf("A starts = %d", s)
	}
	ForgetRoot(a)
	if s, st := wc.counts(dirA); s != 1 || st != 1 {
		t.Fatalf("A starts/stops = %d/%d", s, st)
	}
	if s, st := wc.counts(dirB); s != 1 || st != 0 {
		t.Fatalf("B starts/stops = %d/%d", s, st)
	}
	if f, d := cachedUnder(a); f != 0 || d != 0 {
		t.Fatalf("A entries remain: files=%d dirs=%d", f, d)
	}
	if f, d := cachedUnder(b); f != 1 || d != 1 {
		t.Fatalf("B entries = files=%d dirs=%d", f, d)
	}
	ForgetRoot(a)
	if _, st := wc.counts(dirA); st != 1 {
		t.Fatalf("second forget stopped again: %d", st)
	}
	if err := os.WriteFile(pa, []byte(`{"overrides":{"x":"two"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfigView(pa, "test")
	if err != nil || cfg.Overrides["x"] != "two" {
		t.Fatalf("re-read = %+v, %v", cfg, err)
	}
	if s, _ := wc.counts(dirA); s != 2 {
		t.Fatalf("A not re-armed once: starts=%d", s)
	}
	ForgetRoot("  ")
}

func TestRAMSnapshotForgetRootPathBoundary(t *testing.T) {
	isolateWatchers(t)
	wc := newWatchCounter()
	startConfigWatch = wc.start
	base := wstestutil.CanonicalTempDir(t)
	wt, wt2 := filepath.Join(base, "wt"), filepath.Join(base, "wt2")
	p1 := writeForgetRepoConfig(t, wt, `{}`)
	p2 := writeForgetRepoConfig(t, wt2, `{}`)
	for _, p := range []string{p1, p2} {
		if _, err := loadConfigView(p, "test"); err != nil {
			t.Fatal(err)
		}
	}
	ForgetRoot(wt)
	if f, d := cachedUnder(wt); f != 0 || d != 0 {
		t.Fatalf("wt remains: %d %d", f, d)
	}
	if f, d := cachedUnder(wt2); f != 1 || d != 1 {
		t.Fatalf("wt2 evicted: %d %d", f, d)
	}
	if _, st := wc.counts(filepath.Dir(p2)); st != 0 {
		t.Fatalf("wt2 watcher stopped")
	}
}

func TestRAMSnapshotForgetRootWithinRootCaseFold(t *testing.T) {
	for _, tc := range []struct {
		goos, path, root string
		want             bool
	}{
		{"darwin", "/X/WT/.ws-workflow", "/x/wt", true},
		{"windows", "/X/WT/.ws-workflow", "/x/wt", true},
		{"linux", "/X/WT/.ws-workflow", "/x/wt", false},
		{"linux", "/x/wt/a/b", "/x/wt", true},
		{"linux", "/x/wt", "/x/wt", true},
		{"darwin", "/x/wt2/a", "/x/wt", false},
		{"windows", "/x/wt2", "/x/wt", false},
		{"linux", "/x", "/x/wt", false},
	} {
		p := configPathProbe{goos: tc.goos}
		if got := p.withinRoot(tc.path, tc.root); got != tc.want {
			t.Errorf("%s withinRoot(%q,%q) = %v, want %v", tc.goos, tc.path, tc.root, got, tc.want)
		}
	}
}

func TestRAMSnapshotForgetRootKeepsSharedParent(t *testing.T) {
	isolateWatchers(t)
	wc := newWatchCounter()
	startConfigWatch = wc.start
	parent := wstestutil.CanonicalTempDir(t)
	parentCfg := filepath.Join(parent, "config.json")
	if err := os.WriteFile(parentCfg, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(parent, "wt")
	child := writeForgetRepoConfig(t, wt, `{}`)
	for _, p := range []string{parentCfg, child} {
		if _, err := loadConfigView(p, "test"); err != nil {
			t.Fatal(err)
		}
	}
	ForgetRoot(wt)
	if s, st := wc.counts(parent); s != 1 || st != 0 {
		t.Fatalf("parent watcher starts/stops = %d/%d", s, st)
	}
	snapshots.Lock()
	_, ok := snapshots.dirs[parent]
	_, fok := snapshots.files[parentCfg]
	snapshots.Unlock()
	if !ok || !fok {
		t.Fatalf("parent entries dropped: dir=%v file=%v", ok, fok)
	}
}

func TestRAMSnapshotForgetRootSymlinkSpelling(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs privileges on Windows")
	}
	isolateWatchers(t)
	wc := newWatchCounter()
	startConfigWatch = wc.start
	base := wstestutil.CanonicalTempDir(t)
	real := filepath.Join(base, "real")
	link := filepath.Join(base, "link")
	if err := os.MkdirAll(real, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	canonicalRoot := filepath.Join(real, "wt")
	linkRoot := filepath.Join(link, "wt")
	// Cache via canonical spelling, forget via the symlinked spelling.
	pc := writeForgetRepoConfig(t, canonicalRoot, `{}`)
	if _, err := loadConfigView(pc, "test"); err != nil {
		t.Fatal(err)
	}
	ForgetRoot(linkRoot)
	if f, d := cachedUnder(canonicalRoot); f != 0 || d != 0 {
		t.Fatalf("canonical entries remain after link forget: %d %d", f, d)
	}
	if s, st := wc.counts(filepath.Dir(pc)); s != 1 || st != 1 {
		t.Fatalf("canonical starts/stops = %d/%d", s, st)
	}
	// Cache via the symlinked spelling, forget via the same spelling.
	pl := filepath.Join(linkRoot, ".ws-workflow", "config.json")
	if _, err := loadConfigView(pl, "test"); err != nil {
		t.Fatal(err)
	}
	snapshots.Lock()
	n := len(snapshots.files)
	snapshots.Unlock()
	if n == 0 {
		t.Fatal("link spelling not cached")
	}
	if s, _ := wc.totals(); s != 1 {
		t.Fatalf("symlinked spelling armed a watch: starts=%d", s)
	}
	ForgetRoot(linkRoot)
	snapshots.Lock()
	defer snapshots.Unlock()
	for k := range snapshots.files {
		if strings.HasPrefix(k, linkRoot) || strings.HasPrefix(k, canonicalRoot) {
			t.Fatalf("file entry %q remains", k)
		}
	}
	for k := range snapshots.dirs {
		if strings.HasPrefix(k, linkRoot) || strings.HasPrefix(k, canonicalRoot) {
			t.Fatalf("dir entry %q remains", k)
		}
	}
}

func TestRAMSnapshotWatchedDirLimitEvictsLRU(t *testing.T) {
	isolateWatchers(t)
	wc := newWatchCounter()
	startConfigWatch = wc.start
	watchedDirLimit = 3
	base := wstestutil.CanonicalTempDir(t)
	var dirs, paths []string
	for _, n := range []string{"d0", "d1", "d2", "d3"} {
		dir := filepath.Join(base, n)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		dirs = append(dirs, dir)
		paths = append(paths, filepath.Join(dir, "config.json"))
	}
	count := func() int {
		snapshots.Lock()
		defer snapshots.Unlock()
		return len(snapshots.dirs)
	}
	for _, p := range paths[:3] {
		if _, err := loadConfigView(p, "test"); err != nil {
			t.Fatal(err)
		}
	}
	// Touch d0 so d1 becomes the least recently used directory.
	if _, err := loadConfigView(paths[0], "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := loadConfigView(paths[3], "test"); err != nil {
		t.Fatal(err)
	}
	if n := count(); n > 3 {
		t.Fatalf("dirs = %d exceeds limit", n)
	}
	if s, st := wc.counts(dirs[1]); s != 1 || st != 1 {
		t.Fatalf("d1 starts/stops = %d/%d", s, st)
	}
	for _, i := range []int{0, 2, 3} {
		if _, st := wc.counts(dirs[i]); st != 0 {
			t.Fatalf("d%d unexpectedly stopped", i)
		}
	}
	snapshots.Lock()
	defer snapshots.Unlock()
	if snapshots.files[paths[1]] != nil || snapshots.dirs[dirs[1]] != nil {
		t.Fatal("d1 entries remain")
	}
	if snapshots.files[paths[0]] == nil || snapshots.dirs[dirs[0]] == nil {
		t.Fatal("recently used d0 was evicted")
	}
}

func TestRAMSnapshotForgetRootRealWatchers(t *testing.T) {
	isolateWatchers(t)
	var mu sync.Mutex
	starts, stops := 0, 0
	targets := map[string]int{}
	startConfigWatch = func(path string, changed func(), failed func()) (func(), error) {
		stop, err := wsdirwatch.StartFile(path, changed, failed)
		if err != nil || stop == nil {
			return stop, err
		}
		mu.Lock()
		targets[path]++
		starts++
		mu.Unlock()
		return func() { stop(); mu.Lock(); stops++; mu.Unlock() }, nil
	}
	base := wstestutil.CanonicalTempDir(t)
	snapshots.Lock()
	before := len(snapshots.dirs)
	snapshots.Unlock()
	var roots, paths []string
	for _, n := range []string{"w0", "w1", "w2", "w3"} {
		root := filepath.Join(base, n)
		roots = append(roots, root)
		path := writeForgetRepoConfig(t, root, `{}`)
		paths = append(paths, path)
		if _, err := loadConfigView(path, "test"); err != nil {
			t.Fatal(err)
		}
	}
	snapshots.Lock()
	during := len(snapshots.dirs)
	snapshots.Unlock()
	if during != before+len(roots) {
		t.Fatalf("dirs during = %d, before = %d", during, before)
	}
	for _, r := range roots {
		ForgetRoot(r)
	}
	snapshots.Lock()
	after := len(snapshots.dirs)
	snapshots.Unlock()
	mu.Lock()
	defer mu.Unlock()
	if after != before {
		t.Fatalf("dirs after = %d, want %d", after, before)
	}
	if starts == 0 || starts != stops {
		t.Fatalf("starts=%d stops=%d", starts, stops)
	}
	for _, path := range paths {
		if targets[path] == 0 {
			t.Errorf("no watch on %q: %v", path, targets)
		}
	}
}
