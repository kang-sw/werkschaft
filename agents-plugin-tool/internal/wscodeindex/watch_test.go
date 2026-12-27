package wscodeindex

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdirwatch"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The watch tests drive the manager's subtree watcher contract through an
// injected fake: arming before git status, vouching past snapshotTTL, the
// Drain delivery barrier, ignore-source events, fallbacks by reason, the
// per-manager handle cap, and closing on eviction. The fake's callbacks run
// synchronously on the test goroutine (or inside Drain), so every ordering
// is causal. watch_windows_test.go repeats the external-edit path with the
// real Windows watcher.

// errNilSubtree makes fakeWatch return (nil, nil), a watcher that failed
// without an error.
var errNilSubtree = errors.New("fake: nil subtree")

// fakeWatch arms fakeSubtrees in order. Each arm attempt logs "arm" (when
// log is set) and consumes the next queued error, if any.
type fakeWatch struct {
	log  *spawnLog
	mu   sync.Mutex
	arms []*fakeSubtree
	errs []error
}

func (w *fakeWatch) watch(_ string, changed func([]string), failed func(error)) (wsdirwatch.Subtree, error) {
	if w.log != nil {
		w.log.add("arm")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.errs) > 0 {
		err := w.errs[0]
		w.errs = w.errs[1:]
		if errors.Is(err, errNilSubtree) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
	}
	f := &fakeSubtree{changed: changed, failed: failed}
	w.arms = append(w.arms, f)
	return f, nil
}

func (w *fakeWatch) failNext(errs ...error) {
	w.mu.Lock()
	w.errs = append(w.errs, errs...)
	w.mu.Unlock()
}

func (w *fakeWatch) armed() []*fakeSubtree {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]*fakeSubtree(nil), w.arms...)
}

func (w *fakeWatch) last() *fakeSubtree {
	arms := w.armed()
	if len(arms) == 0 {
		return nil
	}
	return arms[len(arms)-1]
}

func (w *fakeWatch) open() int {
	n := 0
	for _, f := range w.armed() {
		if !f.isClosed() {
			n++
		}
	}
	return n
}

func reservedWatchers(m *Manager) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.watchers
}

func watchedHarness(t *testing.T, log *spawnLog, hooks managerHooks) (*managerHarness, *fakeWatch) {
	t.Helper()
	fw := &fakeWatch{log: log}
	if log != nil {
		hooks.gitSpawn = log.add
	}
	return newManagerHarness(t, managerConfig{watch: fw.watch, hooks: hooks}, "go"), fw
}

func assertGit(t *testing.T, what string, log *spawnLog, arms, statuses int) {
	t.Helper()
	got := log.take()
	if countSub(got, "arm") != arms || countSub(got, "status") != statuses {
		t.Fatalf("%s started %q, want %d arm and %d status", what, got, arms, statuses)
	}
	if arms > 0 && got[0] != "arm" {
		t.Fatalf("%s started %q, want the arm before any git", what, got)
	}
}

func assertFallbacks(t *testing.T, m *Manager, want map[string]uint64) {
	t.Helper()
	if got := m.FallbackCounts(); !reflect.DeepEqual(got, want) {
		t.Fatalf("fallback counts %v, want %v", got, want)
	}
}

// Only Windows arms a watcher in production. Every test fixture that does
// not inject one (newManagerHarness, peerManager, the snapshot harness)
// keeps git status and the TTL on every OS, which the clock.advance
// (snapshotTTL) tests elsewhere rely on.
func TestWatchFixturesKeepTTLWithoutInjection(t *testing.T) {
	windows := runtime.GOOS == "windows"
	if got := defaultWatch() != nil; got != windows {
		t.Fatalf("defaultWatch set %v on %s", got, runtime.GOOS)
	}
	m := NewManager()
	got := m.cfg.watch != nil
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	if got != windows {
		t.Fatalf("NewManager watch set %v on %s", got, runtime.GOOS)
	}
	if h := newManagerHarness(t, managerConfig{}, "go"); h.m.cfg.watch != nil {
		t.Fatal("newManagerHarness armed a watcher without injection")
	}
	if peerManager(t).cfg.watch != nil {
		t.Fatal("peerManager armed a watcher without injection")
	}
}

// A refresh drains completed notifications before it takes the root's
// hints, so an external change the OS already reported is seen by the next
// search past the TTL: a tracked edit or deletion without git, an
// untracked new file through git status.
func TestWatchDrainDeliversCompletedEvents(t *testing.T) {
	clock := useFakeClock(t)
	log := &spawnLog{}
	h, fw := watchedHarness(t, log, managerHooks{})
	repo := newGitRepo(t, map[string]string{"a.go": goFunc("AlphaOld"), "b.go": goFunc("BetaOld")})
	opts := h.opts(repo)
	h.search(opts, "Alpha")
	assertGit(t, "cold search", log, 1, 1)
	f := fw.last()

	gen0, _ := generation(t, h.m, repo.root, h.shared)
	repo.write("a.go", goFunc("AlphaNew"))
	f.queue("a.go")
	if gen, _ := generation(t, h.m, repo.root, h.shared); gen != gen0 {
		t.Fatal("an undrained notification moved the generation")
	}
	clock.advance(2 * snapshotTTL)
	assertStrings(t, "drained edit", rowNames(h.search(opts, "Alpha")), "a.go:AlphaNew")
	assertGit(t, "drained edit", log, 0, 0)
	if gen, _ := generation(t, h.m, repo.root, h.shared); gen <= gen0 {
		t.Fatal("the drained notification did not move the generation")
	}

	repo.remove("b.go")
	f.queue("b.go")
	clock.advance(2 * snapshotTTL)
	assertStrings(t, "drained deletion", rowNames(h.search(opts, "Beta")))
	assertGit(t, "drained deletion", log, 0, 0)

	repo.write("n.go", goFunc("Fresh"))
	f.queue("n.go")
	clock.advance(2 * snapshotTTL)
	assertStrings(t, "drained new file", rowNames(h.search(opts, "Fresh")), "n.go:Fresh")
	assertGit(t, "drained new file", log, 0, 1)
	assertFallbacks(t, h.m, map[string]uint64{})
}

// With a healthy watcher, a tracked file matching an ignore pattern is
// never dropped (re-read without git), while .gitignore, .git/info/exclude,
// and .git/config events force git status, which applies the new rules.
// Events for git's own state under .git move nothing.
func TestWatchIgnoreSourceEvents(t *testing.T) {
	clock := useFakeClock(t)
	log := &spawnLog{}
	h, fw := watchedHarness(t, log, managerHooks{})
	repo := newGitRepo(t, map[string]string{"a.go": goFunc("Alpha"), ".gitignore": "*.gen.go\n"})
	repo.write("x.gen.go", goFunc("TrackedOld"))
	repo.git("add", "-f", "x.gen.go")
	repo.git("commit", "-q", "-m", "tracked ignored")
	opts := h.opts(repo)
	h.search(opts, "Alpha")
	assertGit(t, "cold search", log, 1, 1)
	f := fw.last()
	step := func(what, pattern string, names []string, statuses int, want ...string) {
		t.Helper()
		f.changed(names)
		clock.advance(2 * snapshotTTL)
		assertStrings(t, what, rowNames(h.search(opts, pattern)), want...)
		assertGit(t, what, log, 0, statuses)
	}

	repo.write("x.gen.go", goFunc("TrackedNew"))
	step("tracked ignored edit", "Tracked", []string{"x.gen.go"}, 0, "x.gen.go:TrackedNew")
	repo.write("skip.gen.go", goFunc("Skipped"))
	step("new ignored file", "Skipped", []string{"skip.gen.go"}, 1)
	repo.write(".gitignore", "")
	step(".gitignore change", "Skipped", []string{".gitignore"}, 1, "skip.gen.go:Skipped")
	repo.write(".git/info/exclude", "skip.gen.go\n")
	step("info/exclude change", "Skipped", []string{".git/info/exclude"}, 1)
	step("config change", "Tracked", []string{".git/config"}, 1, "x.gen.go:TrackedNew")

	gen0, _ := generation(t, h.m, repo.root, h.shared)
	step("git internals", "Alpha", []string{".git/index", ".git/logs/HEAD", ".git/refs/heads/main"}, 0, "a.go:Alpha")
	if gen, _ := generation(t, h.m, repo.root, h.shared); gen != gen0 {
		t.Fatalf("git internals moved the generation %d -> %d", gen0, gen)
	}
	assertFallbacks(t, h.m, map[string]uint64{})
}

// A root whose watcher cannot be armed falls back for good: one fallback
// counted by reason, no healthy watcher, no retained WatchPrefetch, no
// retry on later searches, and the TTL decides when git status runs.
func TestWatchArmFailuresKeepTTL(t *testing.T) {
	for _, c := range []struct {
		name   string
		err    error
		inside bool
		arms   int
		reason string
	}{
		{"unsupported", fmt.Errorf("arm: %w", wsdirwatch.ErrSubtreeUnsupported), false, 1, fallbackWatchUnsupported},
		{"errors.ErrUnsupported", fmt.Errorf("arm: %w", errors.ErrUnsupported), false, 1, fallbackWatchUnsupported},
		{"failure", errors.New("arm: access denied"), false, 1, fallbackWatchFailure},
		{"nil watcher", errNilSubtree, false, 1, fallbackWatchFailure},
		{"store inside root", nil, true, 0, fallbackWatchUnsupported},
	} {
		t.Run(c.name, func(t *testing.T) {
			clock := useFakeClock(t)
			log := &spawnLog{}
			h, fw := watchedHarness(t, log, managerHooks{})
			if c.err != nil {
				fw.failNext(c.err)
			}
			repo := newGitRepo(t, map[string]string{"a.go": goFunc("AlphaOld")})
			opts := h.opts(repo)
			if c.inside {
				opts.SharedDir = filepath.Join(repo.root, "shared")
			}
			opts.WatchPrefetch = func() (Options, bool) { return opts, true }
			h.search(opts, "Alpha")
			assertGit(t, "cold search", log, c.arms, 1)
			assertFallbacks(t, h.m, map[string]uint64{c.reason: 1})
			if _, healthy := generation(t, h.m, repo.root, opts.SharedDir); healthy {
				t.Fatal("a failed arm reports a healthy watcher")
			}
			if n := len(fw.armed()); n != 0 || reservedWatchers(h.m) != 0 {
				t.Fatalf("failed arm left %d watchers, %d reserved", n, reservedWatchers(h.m))
			}
			cl := h.clone(opts.SharedDir)
			h.m.mu.Lock()
			retained := cl.dirty[repo.root].factory != nil
			h.m.mu.Unlock()
			if retained {
				t.Fatal("WatchPrefetch retained without a watcher")
			}

			repo.write("a.go", goFunc("AlphaNew"))
			assertStrings(t, "within the TTL", rowNames(h.search(opts, "Alpha")), "a.go:AlphaOld")
			assertGit(t, "within the TTL", log, 0, 0)
			clock.advance(snapshotTTL)
			assertStrings(t, "past the TTL", rowNames(h.search(opts, "Alpha")), "a.go:AlphaNew")
			assertGit(t, "past the TTL", log, 0, 1)
			assertFallbacks(t, h.m, map[string]uint64{c.reason: 1})
		})
	}
}

// A watcher read failure marks the root full and unhealthy: the next
// search, even within the TTL, closes the dead watcher, tries one re-arm,
// and runs git status. A re-arm that fails leaves the root on the TTL for
// good and drops WatchPrefetch, and the dead watcher's late events are
// ignored.
func TestWatchFailureForcesStatusThenPermanentTTL(t *testing.T) {
	clock := useFakeClock(t)
	log := &spawnLog{}
	h, fw := watchedHarness(t, log, managerHooks{})
	repo := newGitRepo(t, map[string]string{"a.go": goFunc("AlphaOld")})
	opts := h.opts(repo)
	opts.WatchPrefetch = func() (Options, bool) { return Options{}, false }
	h.search(opts, "Alpha")
	assertGit(t, "cold search", log, 1, 1)
	first := fw.last()

	first.failed(errors.New("read: network name deleted"))
	assertFallbacks(t, h.m, map[string]uint64{fallbackWatchFailure: 1})
	if _, healthy := generation(t, h.m, repo.root, h.shared); healthy {
		t.Fatal("failed watcher still healthy")
	}
	fw.failNext(fmt.Errorf("re-arm: %w", wsdirwatch.ErrSubtreeUnsupported))
	repo.write("a.go", goFunc("AlphaNew")) // unhinted: only git status sees it
	assertStrings(t, "forced full", rowNames(h.search(opts, "Alpha")), "a.go:AlphaNew")
	assertGit(t, "search after failure", log, 1, 1)
	if !first.isClosed() || reservedWatchers(h.m) != 0 {
		t.Fatalf("dead watcher closed %v, %d reserved", first.isClosed(), reservedWatchers(h.m))
	}
	assertFallbacks(t, h.m, map[string]uint64{fallbackWatchFailure: 1, fallbackWatchUnsupported: 1})
	c := h.clone(h.shared)
	h.m.mu.Lock()
	retained := c.dirty[repo.root].factory != nil
	h.m.mu.Unlock()
	if retained {
		t.Fatal("WatchPrefetch retained after the watcher was dropped")
	}

	gen0, _ := generation(t, h.m, repo.root, h.shared)
	first.changed([]string{"a.go"})
	if gen, healthy := generation(t, h.m, repo.root, h.shared); gen != gen0 || healthy {
		t.Fatalf("late event of a dead watcher: generation %d -> %d, healthy %v", gen0, gen, healthy)
	}
	h.search(opts, "Alpha")
	assertGit(t, "within the TTL", log, 0, 0)
	clock.advance(snapshotTTL)
	h.search(opts, "Alpha")
	assertGit(t, "past the TTL", log, 0, 1)
	assertFallbacks(t, h.m, map[string]uint64{fallbackWatchFailure: 1, fallbackWatchUnsupported: 1})
}

// A retained WatchPrefetch factory drives the background refresh of a
// watched root only once the root is warm: an event during the cold status
// stays pending, an event on the warm root prefetches every pending path
// through the factory's own guard, and an unguarded factory refreshes
// nothing, leaving the root dirty for the next search. A manager without a
// watcher never retains the factory.
func TestWatchPrefetchFactory(t *testing.T) {
	clock := useFakeClock(t)
	log := &spawnLog{}
	done := make(chan error, 4)
	h, fw := watchedHarness(t, log, managerHooks{prefetched: func(_ string, err error) { done <- err }})
	repo := newGitRepo(t, map[string]string{"a.go": goFunc("AlphaOld"), "b.go": goFunc("BetaOld")})
	searchOpener, factoryOpener := &countingOpener{}, &countingOpener{}
	opts := h.opts(repo)
	opts.OpenDirty = searchOpener.open
	var mu sync.Mutex
	factoryCalls := 0
	guarded := func() (Options, bool) {
		mu.Lock()
		factoryCalls++
		mu.Unlock()
		o := opts
		o.OpenDirty = factoryOpener.open
		return o, true
	}
	calls := func() int {
		mu.Lock()
		defer mu.Unlock()
		return factoryCalls
	}
	opts.WatchPrefetch = guarded

	log.setOnStatus(func() { fw.last().changed([]string{"b.go"}) })
	h.search(opts, "Alpha")
	assertGit(t, "cold search", log, 1, 1)
	if n := calls(); n != 0 {
		t.Fatalf("an event on a cold root called the factory %d times", n)
	}
	searchOpener.take(repo.root)

	repo.write("a.go", goFunc("AlphaNew"))
	fw.last().changed([]string{"a.go"})
	if err, ok := wstestutil.WaitSignalOr[error](t, "watcher prefetch finished", nil, done); !ok || err != nil {
		t.Fatalf("prefetch = %v (result %v)", err, ok)
	}
	if n := calls(); n != 1 {
		t.Fatalf("factory called %d times, want 1", n)
	}
	assertStrings(t, "prefetch opens", factoryOpener.take(repo.root), "a.go", "b.go")
	clock.advance(2 * snapshotTTL)
	assertStrings(t, "prefetched", rowNames(h.search(opts, "Alpha")), "a.go:AlphaNew")
	assertGit(t, "search after prefetch", log, 0, 0)
	assertStrings(t, "search after prefetch opens", searchOpener.take(repo.root))

	// Each search replaces the factory; an unguarded one refreshes nothing.
	unguarded := opts
	unguarded.WatchPrefetch = func() (Options, bool) {
		o := opts
		o.OpenDirty = nil
		return o, true
	}
	h.search(unguarded, "Alpha")
	repo.write("a.go", goFunc("AlphaNewer"))
	fw.last().changed([]string{"a.go"})
	if err, ok := wstestutil.WaitSignalOr[error](t, "unguarded prefetch skipped", nil, done); !ok || err != nil {
		t.Fatalf("prefetch = %v (result %v)", err, ok)
	}
	assertStrings(t, "unguarded prefetch opens", factoryOpener.take(repo.root))
	assertStrings(t, "still dirty", rowNames(h.search(opts, "Alpha")), "a.go:AlphaNewer")
	assertStrings(t, "still dirty opens", searchOpener.take(repo.root), "a.go")
	assertGit(t, "still dirty", log, 0, 0)

	plain := newManagerHarness(t, managerConfig{}, "go")
	popts := plain.opts(repo)
	popts.WatchPrefetch = guarded
	plain.search(popts, "Alpha")
	c := plain.clone(plain.shared)
	plain.m.mu.Lock()
	retained := c.dirty[repo.root].factory != nil
	plain.m.mu.Unlock()
	if retained {
		t.Fatal("a manager without a watcher retained WatchPrefetch")
	}
}

// At most maxManagerWatchers handles are reserved per manager, across
// clones: the next root is counted once per capped episode and keeps the
// TTL. Evicting the least recently used clone closes its watchers and
// frees their slots, so a capped root arms on its next search; Close
// closes the rest.
func TestWatchHandleCapAcrossClones(t *testing.T) {
	clock := useFakeClock(t)
	h, fw := watchedHarness(t, nil, managerHooks{})
	repo := newGitRepo(t, map[string]string{"a.go": goFunc("Alpha")})
	roots := []*gitRepo{repo}
	for i := 1; i <= 4; i++ {
		wt := &gitRepo{t: t, root: filepath.Join(filepath.Dir(repo.root), fmt.Sprintf("wt%d", i)), env: repo.env}
		repo.git("worktree", "add", "-q", "-b", fmt.Sprintf("wt%d", i), wt.root)
		roots = append(roots, wt)
	}
	base := t.TempDir()
	in := func(r *gitRepo, clone int) Options {
		o := h.opts(r)
		o.SharedDir = filepath.Join(base, fmt.Sprintf("clone%d", clone))
		return o
	}
	search := func(r *gitRepo, clone int) {
		t.Helper()
		assertStrings(t, "search", rowNames(h.search(in(r, clone), "Alpha")), "a.go:Alpha")
	}
	if maxManagerClones*4 != maxManagerWatchers {
		t.Fatalf("fixture assumes %d clones x 4 roots = %d handles", maxManagerClones, maxManagerWatchers)
	}
	for clone := 0; clone < maxManagerClones; clone++ {
		for _, r := range roots[:4] {
			search(r, clone)
		}
	}
	if fw.open() != maxManagerWatchers || reservedWatchers(h.m) != maxManagerWatchers {
		t.Fatalf("%d open, %d reserved, want %d", fw.open(), reservedWatchers(h.m), maxManagerWatchers)
	}
	assertFallbacks(t, h.m, map[string]uint64{})

	last := maxManagerClones - 1
	capped := in(roots[4], last)
	search(roots[4], last)
	assertFallbacks(t, h.m, map[string]uint64{fallbackWatchCap: 1})
	if _, healthy := generation(t, h.m, capped.Root, capped.SharedDir); healthy || len(fw.armed()) != maxManagerWatchers {
		t.Fatalf("capped root: healthy %v, %d arms", healthy, len(fw.armed()))
	}
	clock.advance(snapshotTTL)
	search(roots[4], last)
	assertFallbacks(t, h.m, map[string]uint64{fallbackWatchCap: 1})

	// A ninth clone evicts clone 0, the least recently used, after its own
	// search (itself capped, a new episode) released it.
	search(roots[0], maxManagerClones)
	assertFallbacks(t, h.m, map[string]uint64{fallbackWatchCap: 2})
	if cloneCount(h.m) != maxManagerClones {
		t.Fatalf("%d clones, want %d", cloneCount(h.m), maxManagerClones)
	}
	for i, f := range fw.armed()[:4] {
		if !f.isClosed() {
			t.Fatalf("watcher %d of the evicted clone is open", i)
		}
	}
	if gen, healthy := generation(t, h.m, roots[0].root, in(roots[0], 0).SharedDir); gen != 0 || healthy {
		t.Fatalf("evicted clone still reports generation %d, healthy %v", gen, healthy)
	}
	if n := reservedWatchers(h.m); n != maxManagerWatchers-4 || fw.open() != n {
		t.Fatalf("after eviction %d reserved, %d open", n, fw.open())
	}
	search(roots[4], last)
	if _, healthy := generation(t, h.m, capped.Root, capped.SharedDir); !healthy {
		t.Fatal("capped root did not arm once slots were free")
	}
	assertFallbacks(t, h.m, map[string]uint64{fallbackWatchCap: 2})

	if err := h.m.Close(); err != nil {
		t.Fatal(err)
	}
	if fw.open() != 0 || reservedWatchers(h.m) != 0 {
		t.Fatalf("after Close %d open, %d reserved", fw.open(), reservedWatchers(h.m))
	}
}

// Evicting a root's snapshot under the per-clone bound closes its watcher
// and forgets its record; the next search re-registers it and re-arms
// before git status.
func TestWatchSnapshotEvictionClosesWatcher(t *testing.T) {
	useFakeClock(t)
	log := &spawnLog{}
	h, fw := watchedHarness(t, log, managerHooks{})
	repo := newGitRepo(t, map[string]string{"a.go": goFunc("Alpha")})
	opts := h.opts(repo)
	h.search(opts, "Alpha")
	assertGit(t, "cold search", log, 1, 1)
	first := fw.last()

	c := h.clone(h.shared)
	if err := h.m.lock(context.Background(), c, searchOp); err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	for i := 0; i < maxCloneSnapshots; i++ {
		r := filepath.Join(base, fmt.Sprint(i))
		h.m.putSnapshot(c, r, &snapshot{root: r}, takenHints{})
	}
	h.m.unlock(c, searchOp)
	if !first.isClosed() || reservedWatchers(h.m) != 0 {
		t.Fatalf("evicted snapshot's watcher closed %v, %d reserved", first.isClosed(), reservedWatchers(h.m))
	}
	if gen, healthy := generation(t, h.m, repo.root, h.shared); gen != 0 || healthy {
		t.Fatalf("evicted root still reports generation %d, healthy %v", gen, healthy)
	}

	assertStrings(t, "re-registered", rowNames(h.search(opts, "Alpha")), "a.go:Alpha")
	assertGit(t, "search after eviction", log, 1, 1)
	if _, healthy := generation(t, h.m, repo.root, h.shared); !healthy || fw.open() != 1 {
		t.Fatalf("re-armed watcher healthy %v, %d open", healthy, fw.open())
	}
}

// watchRig is a watched manager whose search Options retain a guarded
// WatchPrefetch factory. Each factory call blocks until batch grants it a
// permit (or Close stops the manager), so whether a batch started a
// background refresh is read causally from c.prefetching right after the
// synchronous callback returns.
type watchRig struct {
	h      *managerHarness
	fw     *fakeWatch
	log    *spawnLog
	repo   *gitRepo
	opts   Options
	c      *cloneState
	opener *countingOpener
	done   chan error
	permit chan struct{}
	calls  atomic.Int32
}

func newWatchRig(t *testing.T, files map[string]string) *watchRig {
	t.Helper()
	r := &watchRig{log: &spawnLog{}, opener: &countingOpener{}, done: make(chan error, 8), permit: make(chan struct{}, 1)}
	r.h, r.fw = watchedHarness(t, r.log, managerHooks{prefetched: func(_ string, err error) { r.done <- err }})
	r.repo = newGitRepo(t, files)
	base := r.h.opts(r.repo)
	base.OpenDirty = (&countingOpener{}).open
	r.opts = base
	r.opts.WatchPrefetch = func() (Options, bool) {
		r.calls.Add(1)
		select {
		case <-r.permit:
		case <-r.h.m.stop.Done():
			return Options{}, false
		}
		o := base
		o.OpenDirty = r.opener.open
		return o, true
	}
	r.h.search(r.opts, "Alpha")
	assertGit(t, "cold search", r.log, 1, 1)
	r.c = r.h.clone(r.h.shared)
	return r
}

// batch delivers names through the watcher, checks that the generation
// moved, and reports whether a background refresh started; a started one
// is let through and joined.
func (r *watchRig) batch(t *testing.T, names ...string) bool {
	t.Helper()
	gen0, _ := generation(t, r.h.m, r.repo.root, r.h.shared)
	r.fw.last().changed(names)
	if gen, _ := generation(t, r.h.m, r.repo.root, r.h.shared); gen <= gen0 {
		t.Fatalf("batch %q left the generation at %d", names, gen)
	}
	r.h.m.mu.Lock()
	started := r.c.prefetching
	r.h.m.mu.Unlock()
	if !started {
		return false
	}
	r.permit <- struct{}{}
	if err, ok := wstestutil.WaitSignalOr[error](t, "watcher prefetch finished", nil, r.done); !ok || err != nil {
		t.Fatalf("prefetch = %v (result %v)", err, ok)
	}
	return true
}

// statuses returns how many git status runs started since the last call.
func (r *watchRig) statuses() int { return countSub(r.log.take(), "status") }

// pending reads the root's pending paths and deferral; no refresh may run.
func (r *watchRig) pending() ([]string, bool) {
	r.h.m.mu.Lock()
	defer r.h.m.mu.Unlock()
	e := r.c.dirty[r.repo.root]
	return sortedKeys(e.paths), e.deferred
}

// After the first watcher-started git status, further watcher batches that
// need git status start none until the next foreground search: the next
// one defers before git status, keeping the snapshot and every hint, and
// later batches start no refresh at all while still moving the generation.
// A tracked edit landing while deferred is visible on the first search,
// which runs the one git status; that search renews the allowance.
func TestWatchBackgroundStatusOncePerForeground(t *testing.T) {
	for _, kind := range []struct {
		name string
		file func(int) string
		body func(int) string
	}{
		{"untracked indexable", func(i int) string { return fmt.Sprintf("n%d.go", i) }, func(i int) string { return goFunc(fmt.Sprintf("Fresh%d", i)) }},
		{"non-indexable", func(i int) string { return fmt.Sprintf("build/out%d.txt", i) }, func(i int) string { return fmt.Sprintf("out %d\n", i) }},
	} {
		t.Run(kind.name, func(t *testing.T) {
			useFakeClock(t)
			r := newWatchRig(t, map[string]string{"a.go": goFunc("AlphaOld")})
			churn := func(i int) bool {
				p := kind.file(i)
				r.repo.write(p, kind.body(i))
				return r.batch(t, p)
			}
			if !churn(1) {
				t.Fatal("the first churn batch started no background refresh")
			}
			if n := r.statuses(); n != 1 {
				t.Fatalf("first background refresh ran %d git status, want 1", n)
			}

			prev := r.c.snapshot(r.repo.root)
			if !churn(2) {
				t.Fatal("the second churn batch started no background refresh")
			}
			if n := r.statuses(); n != 0 {
				t.Fatalf("second background refresh ran %d git status, want it deferred", n)
			}
			if r.c.snapshot(r.repo.root) != prev {
				t.Fatal("a deferred refresh replaced the snapshot")
			}
			if paths, deferred := r.pending(); !deferred || !reflect.DeepEqual(paths, []string{kind.file(2)}) {
				t.Fatalf("after deferral pending %q, deferred %v", paths, deferred)
			}
			calls := r.calls.Load()
			for i := 3; i <= 4; i++ {
				if churn(i) {
					t.Fatalf("churn batch %d started a background refresh while deferred", i)
				}
			}
			r.repo.write("a.go", goFunc("AlphaNew"))
			if r.batch(t, "a.go") {
				t.Fatal("a tracked edit started a background refresh while deferred")
			}
			if n := r.calls.Load(); n != calls || r.statuses() != 0 {
				t.Fatalf("deferred root called the factory %d more times", n-calls)
			}
			want := []string{"a.go", kind.file(2), kind.file(3), kind.file(4)}
			sort.Strings(want)
			if paths, _ := r.pending(); !reflect.DeepEqual(paths, want) {
				t.Fatalf("coalesced pending %q, want %q", paths, want)
			}

			assertStrings(t, "coalesced edit", rowNames(r.h.search(r.opts, "Alpha")), "a.go:AlphaNew")
			if n := r.statuses(); n != 1 {
				t.Fatalf("first search after coalescing ran %d git status, want 1", n)
			}
			if kind.name == "untracked indexable" {
				assertStrings(t, "coalesced new files", rowNames(r.h.search(r.opts, "Fresh")),
					"n1.go:Fresh1", "n2.go:Fresh2", "n3.go:Fresh3", "n4.go:Fresh4")
			}
			if paths, deferred := r.pending(); len(paths) != 0 || deferred {
				t.Fatalf("after the search pending %q, deferred %v", paths, deferred)
			}

			if !churn(5) {
				t.Fatal("the search did not renew the background allowance")
			}
			if n := r.statuses(); n != 1 {
				t.Fatalf("renewed background refresh ran %d git status, want 1", n)
			}
			if !churn(6) || r.statuses() != 0 {
				t.Fatal("the renewed allowance did not defer the next churn batch")
			}
		})
	}
}

// Spending the background allowance never stops path-targeted watcher
// refreshes of tracked files, which run no git status. A batch that needs
// git status outright (an ignore source) after the allowance is spent
// defers the root without starting a refresh; the next search applies it.
func TestWatchTargetedPrefetchAfterBackgroundStatus(t *testing.T) {
	useFakeClock(t)
	r := newWatchRig(t, map[string]string{"a.go": goFunc("AlphaOld"), "b.go": goFunc("BetaOld")})
	r.repo.write("n1.go", goFunc("Fresh1"))
	if !r.batch(t, "n1.go") || r.statuses() != 1 {
		t.Fatal("the untracked batch did not spend the background allowance")
	}
	r.opener.take(r.repo.root)

	r.repo.write("a.go", goFunc("AlphaNew"))
	if !r.batch(t, "a.go") {
		t.Fatal("a tracked edit started no background refresh after the status")
	}
	r.repo.write("b.go", goFunc("BetaNew"))
	if !r.batch(t, "b.go") {
		t.Fatal("a second tracked edit started no background refresh")
	}
	if n := r.statuses(); n != 0 {
		t.Fatalf("targeted background refreshes ran %d git status", n)
	}
	assertStrings(t, "targeted opens", r.opener.take(r.repo.root), "a.go", "b.go")
	if paths, deferred := r.pending(); len(paths) != 0 || deferred {
		t.Fatalf("after targeted refreshes pending %q, deferred %v", paths, deferred)
	}

	r.repo.write(".gitignore", "*.gen.go\n")
	if r.batch(t, ".gitignore") {
		t.Fatal("an ignore source started a background refresh after the allowance was spent")
	}
	if _, deferred := r.pending(); !deferred {
		t.Fatal("the ignore source did not defer the root")
	}
	if n := r.statuses(); n != 0 {
		t.Fatalf("deferred ignore source ran %d git status", n)
	}
	assertStrings(t, "targeted edits", rowNames(r.h.search(r.opts, "Alpha")), "a.go:AlphaNew")
	if n := r.statuses(); n != 1 {
		t.Fatalf("search after the ignore source ran %d git status, want 1", n)
	}
	assertStrings(t, "targeted b.go", rowNames(r.h.search(r.opts, "Beta")), "b.go:BetaNew")
}

// Close with a deferred root closes its watcher and releases the handle;
// a late batch on the closed watcher's callback marks nothing and starts no
// refresh.
func TestWatchDeferredPrefetchClose(t *testing.T) {
	useFakeClock(t)
	r := newWatchRig(t, map[string]string{"a.go": goFunc("AlphaOld")})
	for i := 1; i <= 2; i++ {
		r.repo.write(fmt.Sprintf("n%d.go", i), goFunc(fmt.Sprintf("Fresh%d", i)))
		if !r.batch(t, fmt.Sprintf("n%d.go", i)) {
			t.Fatalf("churn batch %d started no background refresh", i)
		}
	}
	if _, deferred := r.pending(); !deferred || r.statuses() != 1 {
		t.Fatal("the second churn batch was not deferred")
	}
	f := r.fw.last()
	calls := r.calls.Load()
	if err := r.h.m.Close(); err != nil {
		t.Fatal(err)
	}
	if !f.isClosed() || reservedWatchers(r.h.m) != 0 {
		t.Fatalf("after Close watcher closed %v, %d reserved", f.isClosed(), reservedWatchers(r.h.m))
	}
	f.changed([]string{"n3.go"})
	r.h.m.mu.Lock()
	running := r.c.prefetching
	r.h.m.mu.Unlock()
	if running || r.calls.Load() != calls {
		t.Fatalf("a batch after Close started a refresh (running %v, factory calls %d)", running, r.calls.Load()-calls)
	}
	if gen, _ := generation(t, r.h.m, r.repo.root, r.h.shared); gen != 0 {
		t.Fatalf("generation after Close = %d, want the record gone", gen)
	}
	if n := r.statuses(); n != 0 {
		t.Fatalf("Close ran %d git status", n)
	}
}
