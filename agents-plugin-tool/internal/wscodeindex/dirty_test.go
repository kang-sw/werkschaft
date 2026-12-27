package wscodeindex

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdirwatch"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The dirty tests pin the manager wiring of write hints, background
// prefetch, and the injected subtree watcher. Ordering comes from the
// gitSpawn and prefetched hooks and from synchronous HintWrite and
// callback delivery, never from timing.

// spawnLog records git subcommands and watcher arms in order.
type spawnLog struct {
	mu  sync.Mutex
	got []string
	// onStatus, when set, runs once just before the next git status.
	onStatus func()
}

func (l *spawnLog) add(s string) {
	l.mu.Lock()
	l.got = append(l.got, s)
	hook := l.onStatus
	if s == "status" {
		l.onStatus = nil
	} else {
		hook = nil
	}
	l.mu.Unlock()
	if hook != nil {
		hook()
	}
}

func (l *spawnLog) take() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.got
	l.got = nil
	return out
}

func (l *spawnLog) setOnStatus(f func()) {
	l.mu.Lock()
	l.onStatus = f
	l.mu.Unlock()
}

func generation(t *testing.T, m *Manager, root, shared string) (uint64, bool) {
	t.Helper()
	return m.WatchGeneration(root, shared)
}

// A write hint for a root the manager refreshed is recorded synchronously;
// the next search re-reads just that tracked path with no git process and
// within the TTL. Sibling and unknown roots are never marked, and a hint
// landing while git status runs stays pending for the next search.
func TestDirtyHintWriteTargetedRefresh(t *testing.T) {
	clock := useFakeClock(t)
	log := &spawnLog{}
	h := newManagerHarness(t, managerConfig{hooks: managerHooks{gitSpawn: log.add}}, "go")
	repo := newGitRepo(t, map[string]string{"a.go": goFunc("AlphaOld"), "b.go": goFunc("BetaOld")})
	opener := &countingOpener{}
	opts := h.opts(repo)
	opts.OpenDirty = opener.open
	assertStrings(t, "cold", rowNames(h.search(opts, "Alpha")), "a.go:AlphaOld")
	log.take()
	opener.take(repo.root)

	gen0, healthy := generation(t, h.m, repo.root, h.shared)
	if healthy {
		t.Fatal("a manager without a watcher reports a healthy watcher")
	}
	h.m.HintWrite(repo.root+"-sibling"+string(filepath.Separator)+"a.go", nil)
	h.m.HintWrite(filepath.Join(t.TempDir(), "a.go"), nil)
	h.m.HintWrite("relative/a.go", nil)
	if gen, _ := generation(t, h.m, repo.root, h.shared); gen != gen0 {
		t.Fatalf("sibling or unknown hints moved the generation %d -> %d", gen0, gen)
	}

	// Same size, same TTL window: only the hint makes the edit visible.
	repo.write("a.go", goFunc("AlphaNew"))
	h.m.HintWrite(filepath.Join(repo.root, "a.go"), nil)
	if gen, _ := generation(t, h.m, repo.root, h.shared); gen <= gen0 {
		t.Fatalf("hint did not move the generation past %d", gen0)
	}
	assertStrings(t, "hinted", rowNames(h.search(opts, "Alpha")), "a.go:AlphaNew")
	if got := log.take(); len(got) != 0 {
		t.Fatalf("targeted search started git %q", got)
	}
	assertStrings(t, "hinted opens", opener.take(repo.root), "a.go")

	// A hint recorded while git status runs survives that refresh.
	clock.advance(snapshotTTL)
	log.setOnStatus(func() { h.m.HintWrite(filepath.Join(repo.root, "b.go"), nil) })
	assertStrings(t, "status", rowNames(h.search(opts, "Alpha")), "a.go:AlphaNew")
	if got := log.take(); countSub(got, "status") != 1 {
		t.Fatalf("search after TTL started git %q, want one status", got)
	}
	opener.take(repo.root)
	assertStrings(t, "racing hint", rowNames(h.search(opts, "Beta")), "b.go:BetaOld")
	if got := log.take(); len(got) != 0 {
		t.Fatalf("search of the racing hint started git %q", got)
	}
	assertStrings(t, "racing hint opens", opener.take(repo.root), "b.go")
}

// A hint on a warm root starts one guarded background refresh, after which
// the next search answers warm. Unguarded or mismatched Options never
// start one.
func TestDirtyHintWritePrefetch(t *testing.T) {
	useFakeClock(t)
	log := &spawnLog{}
	done := make(chan error, 4)
	h := newManagerHarness(t, managerConfig{hooks: managerHooks{
		gitSpawn:   log.add,
		prefetched: func(_ string, err error) { done <- err },
	}}, "go")
	repo := newGitRepo(t, map[string]string{"a.go": goFunc("AlphaOld")})
	opener := &countingOpener{}
	opts := h.opts(repo)
	opts.OpenDirty = opener.open
	h.search(opts, "Alpha")
	log.take()
	opener.take(repo.root)
	abs := filepath.Join(repo.root, "a.go")

	c := h.clone(h.shared)
	// prepare runs synchronously; unguarded or foreign Options start nothing.
	var calls []string
	for _, bad := range []func(Options) Options{
		func(o Options) Options { o.OpenDirty = nil; return o },
		func(o Options) Options { o.Root = t.TempDir(); return o },
		func(o Options) Options { o.Disabled = true; return o },
	} {
		h.m.HintWrite(abs, func(root, shared string) (Options, bool) {
			calls = append(calls, fmt.Sprintf("%v %v", root == repo.root, shared == h.shared))
			return bad(opts), true
		})
		h.m.mu.Lock()
		running := c.prefetching
		h.m.mu.Unlock()
		if running {
			t.Fatal("unguarded Options started a prefetch")
		}
	}
	if !reflect.DeepEqual(calls, []string{"true true", "true true", "true true"}) {
		t.Fatalf("prepare calls %q", calls)
	}

	repo.write("a.go", goFunc("AlphaNew"))
	h.m.HintWrite(abs, func(string, string) (Options, bool) { return opts, true })
	if err, ok := wstestutil.WaitSignalOr[error](t, "prefetch finished", nil, done); !ok || err != nil {
		t.Fatalf("prefetch = %v (result %v)", err, ok)
	}
	assertStrings(t, "prefetch opens", opener.take(repo.root), "a.go")
	assertStrings(t, "after prefetch", rowNames(h.search(opts, "Alpha")), "a.go:AlphaNew")
	if got := log.take(); len(got) != 0 {
		t.Fatalf("search after prefetch started git %q", got)
	}
	if got := opener.take(repo.root); len(got) != 0 {
		t.Fatalf("search after prefetch re-read %q", got)
	}
}

// fakeSubtree is an injected watcher whose callbacks the test calls, either
// directly or through queue, which holds a batch until the next Drain
// delivers it like a completed but undispatched OS notification.
type fakeSubtree struct {
	mu      sync.Mutex
	changed func([]string)
	failed  func(error)
	queued  [][]string
	drains  int
	closed  bool
}

func (f *fakeSubtree) queue(names ...string) {
	f.mu.Lock()
	f.queued = append(f.queued, names)
	f.mu.Unlock()
}

func (f *fakeSubtree) Drain() {
	f.mu.Lock()
	f.drains++
	batches := f.queued
	f.queued = nil
	closed := f.closed
	f.mu.Unlock()
	if closed {
		return
	}
	for _, names := range batches {
		f.changed(names)
	}
}

func (f *fakeSubtree) Close() {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
}

func (f *fakeSubtree) isClosed() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closed
}

// The injected watcher is armed before the first git status; delivered
// events become hints (.git internals dropped), a healthy watcher vouches
// past the TTL, and an overflow counts watch.overflow, closes the dead
// watcher, re-arms before the next status, and Close closes the last one.
func TestDirtyFakeWatcherVouchesAndRearms(t *testing.T) {
	clock := useFakeClock(t)
	log := &spawnLog{}
	var mu sync.Mutex
	var armed []*fakeSubtree
	watch := func(root string, changed func([]string), failed func(error)) (wsdirwatch.Subtree, error) {
		log.add("arm")
		f := &fakeSubtree{changed: changed, failed: failed}
		mu.Lock()
		armed = append(armed, f)
		mu.Unlock()
		return f, nil
	}
	last := func() *fakeSubtree {
		mu.Lock()
		defer mu.Unlock()
		return armed[len(armed)-1]
	}
	h := newManagerHarness(t, managerConfig{watch: watch, hooks: managerHooks{gitSpawn: log.add}}, "go")
	repo := newGitRepo(t, map[string]string{"a.go": goFunc("AlphaOld")})
	opts := h.opts(repo)
	h.search(opts, "Alpha")
	cold := log.take()
	if len(cold) == 0 || cold[0] != "arm" || countSub(cold, "status") != 1 {
		t.Fatalf("cold search order %q, want arm before one status", cold)
	}
	first := last()

	gen0, healthy := generation(t, h.m, repo.root, h.shared)
	if !healthy {
		t.Fatal("armed watcher is not healthy")
	}
	first.changed([]string{".git/index", ".GIT/objects/ab/cd"})
	if gen, _ := generation(t, h.m, repo.root, h.shared); gen != gen0 {
		t.Fatalf(".git internals moved the generation %d -> %d", gen0, gen)
	}
	repo.write("a.go", goFunc("AlphaNew"))
	first.changed([]string{"a.go"})
	if gen, _ := generation(t, h.m, repo.root, h.shared); gen <= gen0 {
		t.Fatal("delivered event did not move the generation")
	}
	clock.advance(2 * snapshotTTL)
	assertStrings(t, "watched edit", rowNames(h.search(opts, "Alpha")), "a.go:AlphaNew")
	if got := log.take(); len(got) != 0 {
		t.Fatalf("watched search past the TTL started git %q", got)
	}
	clock.advance(2 * snapshotTTL)
	h.search(opts, "Alpha")
	if got := log.take(); len(got) != 0 {
		t.Fatalf("idle watched search past the TTL started git %q", got)
	}

	first.failed(fmt.Errorf("lost: %w", wsdirwatch.ErrSubtreeOverflow))
	if _, healthy := generation(t, h.m, repo.root, h.shared); healthy {
		t.Fatal("overflowed watcher still healthy")
	}
	if got := h.m.FallbackCounts(); !reflect.DeepEqual(got, map[string]uint64{fallbackWatchOverflow: 1}) {
		t.Fatalf("fallback counts %v", got)
	}
	h.search(opts, "Alpha")
	if got := log.take(); len(got) == 0 || got[0] != "arm" || countSub(got, "status") != 1 {
		t.Fatalf("search after overflow %q, want re-arm before one status", got)
	}
	if !first.isClosed() {
		t.Fatal("dead watcher was not closed")
	}
	second := last()
	if second == first {
		t.Fatal("no new watcher armed")
	}
	if err := h.m.Close(); err != nil {
		t.Fatal(err)
	}
	if !second.isClosed() {
		t.Fatal("Close left a watcher open")
	}
}

func TestDirtyWatchHintAndRelUnder(t *testing.T) {
	for _, c := range []struct {
		name       string
		rel        string
		full, keep bool
	}{
		{"a.go", "a.go", false, true},
		{"build/out.o", "build/out.o", false, true},
		{".git", "", false, false},
		{".git/index", "", false, false},
		{"sub/.Git/HEAD", "", false, false},
		{".git/info/exclude", ".git/info/exclude", true, true},
		{".GIT/config", ".GIT/config", true, true},
		{"sub/.git/config", "", false, false},
		{"dir/.gitignore", "dir/.gitignore", true, true},
		{".ws-write-123", ".ws-write-123", false, true},
	} {
		rel, full, keep := watchHint(c.name)
		if rel != c.rel || full != c.full || keep != c.keep {
			t.Errorf("watchHint(%q) = %q %v %v, want %q %v %v", c.name, rel, full, keep, c.rel, c.full, c.keep)
		}
	}
	base := filepath.Join(t.TempDir(), "root")
	sep := string(filepath.Separator)
	for _, c := range []struct {
		abs string
		rel string
		ok  bool
	}{
		{base, "", true},
		{base + sep + "a" + sep + "b.go", "a/b.go", true},
		{base + "x" + sep + "b.go", "", false},
		{filepath.Dir(base), "", false},
	} {
		rel, ok := relUnder(base, c.abs)
		if rel != c.rel || ok != c.ok {
			t.Errorf("relUnder(%q) = %q %v, want %q %v", c.abs, rel, ok, c.rel, c.ok)
		}
	}
}

// A hint landing while the first (cold) git status runs is kept, since the
// root is registered before git starts, but a root without a warm snapshot
// never prepares a prefetch. The next search re-reads the hinted path
// within the TTL and without git.
func TestDirtyHintDuringFirstStatusIsKept(t *testing.T) {
	useFakeClock(t)
	log := &spawnLog{}
	h := newManagerHarness(t, managerConfig{hooks: managerHooks{gitSpawn: log.add}}, "go")
	repo := newGitRepo(t, map[string]string{"a.go": goFunc("AlphaOld"), "b.go": goFunc("BetaOld")})
	opener := &countingOpener{}
	opts := h.opts(repo)
	opts.OpenDirty = opener.open
	abs := filepath.Join(repo.root, "b.go")
	prepares := 0
	prepare := func(string, string) (Options, bool) {
		prepares++
		return opts, true
	}

	// Before any search the root is unknown: neither marked nor prepared.
	h.m.HintWrite(abs, prepare)
	if gen, _ := generation(t, h.m, repo.root, h.shared); gen != 0 || prepares != 0 {
		t.Fatalf("hint for an unknown root: generation %d, prepares %d", gen, prepares)
	}

	// The hook runs on the searching goroutine, so prepares needs no lock.
	log.setOnStatus(func() { h.m.HintWrite(abs, prepare) })
	assertStrings(t, "cold", rowNames(h.search(opts, "Beta")), "b.go:BetaOld")
	if got := log.take(); countSub(got, "status") != 1 {
		t.Fatalf("cold search started git %q, want one status", got)
	}
	if prepares != 0 {
		t.Fatalf("a hint during the cold status prepared %d prefetches", prepares)
	}
	if gen, _ := generation(t, h.m, repo.root, h.shared); gen == 0 {
		t.Fatal("a hint during the cold status was lost")
	}
	opener.take(repo.root)

	assertStrings(t, "kept hint", rowNames(h.search(opts, "Beta")), "b.go:BetaOld")
	if got := log.take(); len(got) != 0 {
		t.Fatalf("search of the kept hint started git %q", got)
	}
	assertStrings(t, "kept hint opens", opener.take(repo.root), "b.go")
}

// More pending hints than maxDirtyPaths mark the root full: the next search
// runs git status even within the TTL.
func TestDirtyHintOverflowForcesStatus(t *testing.T) {
	useFakeClock(t)
	log := &spawnLog{}
	h := newManagerHarness(t, managerConfig{hooks: managerHooks{gitSpawn: log.add}}, "go")
	repo := newGitRepo(t, map[string]string{"a.go": goFunc("AlphaOld")})
	opts := h.opts(repo)
	h.search(opts, "Alpha")
	log.take()

	for i := 0; i < maxDirtyPaths; i++ {
		h.m.HintWrite(filepath.Join(repo.root, "gen", fmt.Sprintf("f%05d.go", i)), nil)
	}
	c := h.clone(h.shared)
	h.m.mu.Lock()
	full := c.dirty[repo.root].full
	h.m.mu.Unlock()
	if full {
		t.Fatalf("%d hints already marked the root full", maxDirtyPaths)
	}
	repo.write("a.go", goFunc("AlphaNew")) // unhinted: only git status sees it
	h.m.HintWrite(filepath.Join(repo.root, "gen", "overflow.go"), nil)
	assertStrings(t, "overflowed", rowNames(h.search(opts, "Alpha")), "a.go:AlphaNew")
	if got := log.take(); countSub(got, "status") != 1 {
		t.Fatalf("search after hint overflow started git %q, want one status", got)
	}
}

// Past maxDirtyPaths the pending set collapses to lost: the path list is
// dropped while every later hint still moves the generation, and the next
// search runs git status distrusting every previous dirty-file fingerprint,
// so an unhinted same-size edit with a preserved mtime is still read.
func TestDirtyHintOverflowDistrustsAllFingerprints(t *testing.T) {
	useFakeClock(t)
	log := &spawnLog{}
	h := newManagerHarness(t, managerConfig{hooks: managerHooks{gitSpawn: log.add}}, "go")
	repo := newGitRepo(t, map[string]string{"a.go": goFunc("AlphaOld")})
	opts := h.opts(repo)
	agedWrite(t, repo, "a.go", goFunc("AlphaOne"))
	assertStrings(t, "dirty", rowNames(h.search(opts, "Alpha")), "a.go:AlphaOne")
	// Same size, same mtime: only a distrusted fingerprint reads it again.
	agedWrite(t, repo, "a.go", goFunc("AlphaTwo"))

	c := h.clone(h.shared)
	state := func() (lost, full bool, paths int) {
		h.m.mu.Lock()
		defer h.m.mu.Unlock()
		e := c.dirty[repo.root]
		return e.lost, e.full, len(e.paths)
	}
	gen0, _ := generation(t, h.m, repo.root, h.shared)
	for i := 0; i <= maxDirtyPaths; i++ {
		h.m.HintWrite(filepath.Join(repo.root, "gen", fmt.Sprintf("f%05d.go", i)), nil)
	}
	if lost, full, n := state(); !lost || !full || n != 0 {
		t.Fatalf("overflowed root lost %v, full %v, %d paths kept", lost, full, n)
	}
	gen1, _ := generation(t, h.m, repo.root, h.shared)
	h.m.HintWrite(filepath.Join(repo.root, "gen", "late.go"), nil)
	gen2, _ := generation(t, h.m, repo.root, h.shared)
	if gen1 <= gen0 || gen2 <= gen1 {
		t.Fatalf("generations %d, %d, %d do not grow across the collapse", gen0, gen1, gen2)
	}
	if _, _, n := state(); n != 0 {
		t.Fatalf("a lost root kept %d paths", n)
	}
	log.take()
	assertStrings(t, "lost hints", rowNames(h.search(opts, "Alpha")), "a.go:AlphaTwo")
	if got := log.take(); countSub(got, "status") != 1 {
		t.Fatalf("search after a lost hint set started git %q, want one status", got)
	}
	if lost, full, n := state(); lost || full || n != 0 {
		t.Fatalf("after the search lost %v, full %v, %d paths", lost, full, n)
	}
}

// A failed or deferred refresh restores a lost set as lost, and a merge
// past maxDirtyPaths collapses; neither moves the generation, and taking a
// lost set asks the refresh to distrust every fingerprint.
func TestDirtyRestoreKeepsLostCollapsed(t *testing.T) {
	m := &Manager{}
	e := &dirtyRoot{root: "/r", paths: map[string]struct{}{}}
	m.markLocked(e, "a.go", false)
	gen := e.gen
	m.restoreLocked(e, takenHints{full: true, lost: true})
	if !e.lost || !e.full || len(e.paths) != 0 || e.gen != gen {
		t.Fatalf("restored lost set: lost %v, full %v, %d paths, gen %d (was %d)", e.lost, e.full, len(e.paths), e.gen, gen)
	}
	t1 := m.takeHints(e)
	if !t1.lost || !t1.hints.full || !t1.hints.distrustAll || len(t1.hints.paths) != 0 || e.lost || e.full {
		t.Fatalf("took lost set %+v, root left lost %v full %v", t1.hints, e.lost, e.full)
	}
	m.restoreLocked(e, t1)
	if !e.lost || !e.full {
		t.Fatal("a failed lost refresh did not restore lost")
	}

	full := &dirtyRoot{root: "/s", paths: map[string]struct{}{}}
	for i := 0; i < maxDirtyPaths; i++ {
		m.markLocked(full, fmt.Sprintf("f%05d.go", i), false)
	}
	gen = full.gen
	if full.lost || full.full {
		t.Fatal("maxDirtyPaths hints collapsed the set")
	}
	m.restoreLocked(full, takenHints{paths: map[string]struct{}{"x.go": {}}})
	if !full.lost || !full.full || len(full.paths) != 0 || full.gen != gen {
		t.Fatalf("overflowing restore: lost %v, full %v, %d paths, gen moved %v", full.lost, full.full, len(full.paths), full.gen != gen)
	}
}

// prefetchGate blocks the OpenDirty of a prefetch's Options until released,
// so a test holds a background refresh mid-read.
type prefetchGate struct {
	entered, release chan struct{}
	enterOnce        sync.Once
	releaseOnce      sync.Once
	opener           countingOpener
}

func newPrefetchGate(t *testing.T) *prefetchGate {
	g := &prefetchGate{entered: make(chan struct{}), release: make(chan struct{})}
	t.Cleanup(g.open) // before the harness's Close, which joins the prefetch
	return g
}

func (g *prefetchGate) open() { g.releaseOnce.Do(func() { close(g.release) }) }

func (g *prefetchGate) openDirty(p string) (*os.File, error) {
	g.enterOnce.Do(func() { close(g.entered) })
	<-g.release
	return g.opener.open(p)
}

// One background refresh runs per clone: a hint arriving while it runs is
// only marked, never prepared, and the prefetch reads just its own hinted
// path. The manager keeps nothing of the prefetch's Options: the next
// search reads the later hint through its own guard alone.
func TestPrefetchSingleflightAndNoRetention(t *testing.T) {
	useFakeClock(t)
	log := &spawnLog{}
	done := make(chan error, 4)
	h := newManagerHarness(t, managerConfig{hooks: managerHooks{
		gitSpawn:   log.add,
		prefetched: func(_ string, err error) { done <- err },
	}}, "go")
	repo := newGitRepo(t, map[string]string{"a.go": goFunc("AlphaOld"), "b.go": goFunc("BetaOld")})
	opener := &countingOpener{}
	opts := h.opts(repo)
	opts.OpenDirty = opener.open
	h.search(opts, "Alpha")
	log.take()
	opener.take(repo.root)

	gate := newPrefetchGate(t)
	gated := opts
	gated.OpenDirty = gate.openDirty
	var prepares atomic.Int32
	prepare := func(string, string) (Options, bool) {
		prepares.Add(1)
		return gated, true
	}
	repo.write("a.go", goFunc("AlphaNew"))
	repo.write("b.go", goFunc("BetaNew"))
	h.m.HintWrite(filepath.Join(repo.root, "a.go"), prepare)
	wstestutil.WaitSignal(t, "prefetch reading a.go", gate.entered)
	h.m.HintWrite(filepath.Join(repo.root, "b.go"), prepare)
	if n := prepares.Load(); n != 1 {
		t.Fatalf("prepare ran %d times while a prefetch ran, want 1", n)
	}
	gate.open()
	if err, ok := wstestutil.WaitSignalOr[error](t, "prefetch finished", nil, done); !ok || err != nil {
		t.Fatalf("prefetch = %v (result %v)", err, ok)
	}
	assertStrings(t, "prefetch opens", gate.opener.take(repo.root), "a.go")
	c := h.clone(h.shared)
	h.m.mu.Lock()
	running := c.prefetching
	h.m.mu.Unlock()
	if running || prepares.Load() != 1 {
		t.Fatalf("after the prefetch: running %v, prepares %d", running, prepares.Load())
	}

	assertStrings(t, "pending hint", rowNames(h.search(opts, "Beta")), "b.go:BetaNew")
	assertStrings(t, "pending hint opens", opener.take(repo.root), "b.go")
	assertStrings(t, "prefetch guard after it ended", gate.opener.take(repo.root))
	assertStrings(t, "prefetched", rowNames(h.search(opts, "Alpha")), "a.go:AlphaNew")
	if got := log.take(); len(got) != 0 {
		t.Fatalf("searches after the prefetch started git %q", got)
	}
}

// A prefetch reads only through the OpenDirty guard its prepare returned:
// a file the guard hides never enters the shared index.
func TestPrefetchHonorsOpenDirtyGuard(t *testing.T) {
	useFakeClock(t)
	done := make(chan error, 2)
	h := newManagerHarness(t, managerConfig{hooks: managerHooks{
		prefetched: func(_ string, err error) { done <- err },
	}}, "go")
	repo := newGitRepo(t, map[string]string{"a.go": goFunc("Alpha"), "secret.go": goFunc("SecretOld")})
	var mu sync.Mutex
	var refused []string
	guard := func(p string) (*os.File, error) {
		if filepath.Base(p) == "secret.go" {
			mu.Lock()
			refused = append(refused, filepath.Base(p))
			mu.Unlock()
			return nil, fs.ErrNotExist
		}
		return os.Open(p)
	}
	opts := h.opts(repo)
	opts.OpenDirty = guard
	h.search(opts, "Secret")

	repo.write("secret.go", goFunc("SecretNew"))
	h.m.HintWrite(filepath.Join(repo.root, "secret.go"), func(string, string) (Options, bool) { return opts, true })
	if err, ok := wstestutil.WaitSignalOr[error](t, "prefetch finished", nil, done); !ok || err != nil {
		t.Fatalf("prefetch = %v (result %v)", err, ok)
	}
	mu.Lock()
	got := append([]string(nil), refused...)
	mu.Unlock()
	assertStrings(t, "guard refusals", got, "secret.go")
	assertStrings(t, "guarded", rowNames(h.search(opts, "Secret")))
}

// Close cancels a running prefetch and returns only after it ended; a hint
// after Close prepares nothing.
func TestPrefetchCloseCancelsAndJoins(t *testing.T) {
	useFakeClock(t)
	var mu sync.Mutex
	var order []string
	record := func(s string) {
		mu.Lock()
		order = append(order, s)
		mu.Unlock()
	}
	done := make(chan error, 2)
	h := newManagerHarness(t, managerConfig{hooks: managerHooks{
		prefetched: func(_ string, err error) {
			record("prefetched")
			done <- err
		},
	}}, "go")
	repo := newGitRepo(t, map[string]string{"a.go": goFunc("AlphaOld")})
	opts := h.opts(repo)
	h.search(opts, "Alpha")

	gate := newPrefetchGate(t)
	gated := opts
	gated.OpenDirty = gate.openDirty
	repo.write("a.go", goFunc("AlphaNew"))
	abs := filepath.Join(repo.root, "a.go")
	h.m.HintWrite(abs, func(string, string) (Options, bool) { return gated, true })
	wstestutil.WaitSignal(t, "prefetch reading a.go", gate.entered)

	var closeErr error
	closeDone := make(chan struct{})
	go func() {
		defer close(closeDone)
		closeErr = h.m.Close()
		record("closed")
	}()
	wstestutil.Wait(t, "close canceled the manager", func() (bool, string) {
		return h.m.stop.Err() != nil, "stop context live"
	})
	gate.open()
	wstestutil.WaitSignal(t, "close returned", closeDone)
	if closeErr != nil {
		t.Fatal(closeErr)
	}
	mu.Lock()
	got := append([]string(nil), order...)
	mu.Unlock()
	if !reflect.DeepEqual(got, []string{"prefetched", "closed"}) {
		t.Fatalf("order %q, want the prefetch to end before Close returns", got)
	}
	if err := <-done; !errors.Is(err, ErrClosed) && !errors.Is(err, context.Canceled) {
		t.Fatalf("prefetch during Close = %v, want ErrClosed", err)
	}
	h.m.HintWrite(abs, func(string, string) (Options, bool) {
		t.Error("HintWrite after Close called prepare")
		return opts, true
	})
	if gen, _ := generation(t, h.m, repo.root, h.shared); gen != 0 {
		t.Fatalf("generation after Close = %d, want the record gone", gen)
	}
}

// A dirty file one request's OpenDirty denied stays out of the shared
// snapshot only for callers that would not see it anyway. With a healthy
// watcher vouching past the TTL, a denial from a background prefetch is
// carried by targeted refreshes and costs a caller whose Include rejects the
// path no git; the first search whose Include admits it (nil admits all)
// runs one git status and reads it again through its own OpenDirty, with no
// new file event, and a guard that still denies keeps it hidden.
func TestDirtyDeniedPathRecheckedForAdmittingSearch(t *testing.T) {
	clock := useFakeClock(t)
	log := &spawnLog{}
	done := make(chan error, 4)
	h, fw := watchedHarness(t, log, managerHooks{prefetched: func(_ string, err error) { done <- err }})
	repo := newGitRepo(t, map[string]string{"a.go": goFunc("AlphaOld"), "sec/secret.go": goFunc("SecretOld")})
	repo.write("sec/secret.go", goFunc("SecretDirty"))

	var mu sync.Mutex
	refused := 0
	deny := func(p string) (*os.File, error) {
		if filepath.Base(filepath.Dir(p)) == "sec" {
			mu.Lock()
			refused++
			mu.Unlock()
			return nil, fs.ErrNotExist
		}
		return os.Open(p)
	}
	refusals := func() int {
		mu.Lock()
		defer mu.Unlock()
		return refused
	}
	var includeCalls []string // foreground only: Search calls run on this goroutine
	hidesSec := func(rel string) bool {
		includeCalls = append(includeCalls, rel)
		return !strings.HasPrefix(rel, "sec/")
	}
	opener := &countingOpener{}
	permitted := h.opts(repo)
	permitted.OpenDirty = opener.open
	denying := h.opts(repo)
	denying.OpenDirty = deny
	find := func(what string, opts Options, include func(string) bool, pattern string) []string {
		t.Helper()
		res, err := h.m.Search(context.Background(), opts, Query{Pattern: pattern, Limit: 100, Include: include})
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		return rowNames(res)
	}
	denied := func(what string, want ...string) {
		t.Helper()
		var got []string
		if s := h.clone(h.shared).snapshot(repo.root); s != nil {
			got = s.denied
		}
		assertStrings(t, what+" denied marker", got, want...)
	}

	assertStrings(t, "cold", find("cold", permitted, nil, "Secret"), "sec/secret.go:SecretDirty")
	assertGit(t, "cold", log, 1, 1)
	denied("cold")
	opener.take(repo.root)

	// A background prefetch under the denying guard drops the dirty row; it
	// never runs any Include.
	repo.write("sec/secret.go", goFunc("SecretNew"))
	h.m.HintWrite(filepath.Join(repo.root, "sec", "secret.go"), func(string, string) (Options, bool) { return denying, true })
	if err, ok := wstestutil.WaitSignalOr[error](t, "prefetch finished", nil, done); !ok || err != nil {
		t.Fatalf("prefetch = %v (result %v)", err, ok)
	}
	assertGit(t, "denied prefetch", log, 0, 0)
	if got := refusals(); got != 1 {
		t.Fatalf("prefetch refusals %d, want 1", got)
	}
	denied("prefetch", "sec/secret.go")

	// Past the TTL the watcher vouches: a caller whose Include rejects the
	// denied path is answered warm, then targeted, with no git and no read
	// of the denied path, which the targeted refresh carries.
	clock.advance(2 * snapshotTTL)
	assertStrings(t, "rejecting warm", find("rejecting warm", denying, hidesSec, "Secret"))
	assertGit(t, "rejecting warm", log, 0, 0)
	assertStrings(t, "include asked", includeCalls, "sec/secret.go")
	repo.write("a.go", goFunc("AlphaNew"))
	fw.last().changed([]string{"a.go"})
	assertStrings(t, "rejecting targeted", find("rejecting targeted", denying, hidesSec, "Alpha"), "a.go:AlphaNew")
	assertGit(t, "rejecting targeted", log, 0, 0)
	if got := refusals(); got != 1 {
		t.Fatalf("targeted refresh re-read the carried path (%d refusals)", got)
	}
	denied("targeted", "sec/secret.go")

	// The first admitting search, past the TTL and with no new event, runs
	// one git status and reads the file through its own guard.
	clock.advance(2 * snapshotTTL)
	assertStrings(t, "admitting", find("admitting", permitted, nil, "Secret"), "sec/secret.go:SecretNew")
	assertGit(t, "admitting", log, 0, 1)
	if got := opener.take(repo.root); !slices.Contains(got, "sec/secret.go") {
		t.Fatalf("admitting search opened %q, want sec/secret.go", got)
	}
	denied("admitting")
	clock.advance(2 * snapshotTTL)
	assertStrings(t, "admitting warm", find("admitting warm", permitted, nil, "Secret"), "sec/secret.go:SecretNew")
	assertGit(t, "admitting warm", log, 0, 0)

	// A foreground denial by name, then an Include that admits the path
	// while the guard still denies it: the status refresh asks that guard
	// again and the path stays hidden. A rejecting caller still runs no git.
	fw.last().changed([]string{"sec/secret.go"})
	assertStrings(t, "rejecting denial", find("rejecting denial", denying, hidesSec, "Secret"))
	assertGit(t, "rejecting denial", log, 0, 0)
	denied("rejecting denial", "sec/secret.go")
	before := refusals()
	assertStrings(t, "admitting denied", find("admitting denied", denying, func(string) bool { return true }, "Secret"))
	assertGit(t, "admitting denied", log, 0, 1)
	if got := refusals(); got != before+1 {
		t.Fatalf("status refresh refusals %d, want %d", got, before+1)
	}
	denied("admitting denied", "sec/secret.go")
	clock.advance(2 * snapshotTTL)
	includeCalls = nil
	assertStrings(t, "rejecting again", find("rejecting again", denying, hidesSec, "Secret"))
	assertGit(t, "rejecting again", log, 0, 0)
	assertStrings(t, "include asked again", includeCalls, "sec/secret.go")
	if got := refusals(); got != before+1 {
		t.Fatalf("rejecting caller re-read the denied path (%d refusals)", got)
	}
}

// An unguarded caller keeps a guard-denied snapshot within the TTL instead of
// reopening the path with os.Open; past the TTL it falls back to git status,
// where the default opener can repair the omission.
func TestDirtyDeniedUnguardedCallerKeepsTTLFallback(t *testing.T) {
	clock := useFakeClock(t)
	log := &spawnLog{}
	h, _ := watchedHarness(t, log, managerHooks{})
	repo := newGitRepo(t, map[string]string{"secret.go": goFunc("Secret")})
	repo.write("secret.go", goFunc("SecretDirty"))
	guarded := h.opts(repo)
	guarded.OpenDirty = func(p string) (*os.File, error) {
		if filepath.Base(p) == "secret.go" {
			return nil, fs.ErrNotExist
		}
		return os.Open(p)
	}

	assertStrings(t, "guarded", rowNames(h.search(guarded, "Secret")))
	assertGit(t, "guarded", log, 1, 1)

	unguarded := h.opts(repo)
	assertStrings(t, "unguarded warm", rowNames(h.search(unguarded, "Secret")))
	assertGit(t, "unguarded warm", log, 0, 0)

	clock.advance(2 * snapshotTTL)
	assertStrings(t, "unguarded TTL", rowNames(h.search(unguarded, "Secret")), "secret.go:SecretDirty")
	assertGit(t, "unguarded TTL", log, 0, 1)
}

// The denied marker stays bounded by the overlay: a denied entry the bound
// dropped makes the snapshot retry through the TTL instead of being vouched
// for indefinitely, and the Include recheck stops on cancellation.
func TestDirtyDeniedMarkerBoundAndCancel(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	build := func(seen int) *snapshot {
		r := &refresher{
			langs:        map[string]*langState{},
			dirtyPending: map[string]int{},
			deniedSeen:   seen,
			overlay: map[string]overlayEntry{
				"b.go": {action: overlayRead, denied: true},
				"a.go": {action: overlayRead, denied: true},
				"c.go": {action: overlayRead, mapped: true},
			},
		}
		return r.snapshot(worktreeState{}, fileStamp{}, now, snapshotConfig{})
	}
	past := now.Add(2 * snapshotTTL)
	kept := build(2)
	assertStrings(t, "kept", kept.denied, "a.go", "b.go")
	if kept.retry || !kept.vouched(snapshotConfig{}, gitWorktreeInfo{}, fileStamp{}, past, true) {
		t.Fatal("a fully kept denial stopped the watcher vouching")
	}
	dropped := build(3)
	if !dropped.retry || dropped.vouched(snapshotConfig{}, gitWorktreeInfo{}, fileStamp{}, past, true) {
		t.Fatal("a denial the overlay bound dropped is vouched for past the TTL")
	}
	none := (&refresher{langs: map[string]*langState{}, dirtyPending: map[string]int{},
		overlay: map[string]overlayEntry{"a.go": {action: overlayRead}}}).snapshot(worktreeState{}, fileStamp{}, now, snapshotConfig{})
	if none.denied != nil {
		t.Fatalf("no denial left marker %q", none.denied)
	}

	var calls []string
	include := func(p string) bool { calls = append(calls, p); return p == "b.go" }
	ctx := context.Background()
	for _, c := range []struct {
		name    string
		s       *snapshot
		include func(string) bool
		want    bool
	}{
		{"nil snapshot", nil, nil, false},
		{"no denial", none, nil, false},
		{"nil include", kept, nil, true},
		{"admits b.go", kept, include, true},
		{"invalidated", kept.invalidated(), nil, false},
	} {
		got, err := c.s.deniedAdmitted(ctx, c.include)
		if err != nil || got != c.want {
			t.Fatalf("%s: deniedAdmitted = %v, %v, want %v", c.name, got, err, c.want)
		}
	}
	assertStrings(t, "include order", calls, "a.go", "b.go")
	canceled, cancel := context.WithCancelCause(ctx)
	cause := errors.New("search canceled")
	cancel(cause)
	calls = nil
	if got, err := kept.deniedAdmitted(canceled, include); got || !errors.Is(err, cause) {
		t.Fatalf("canceled deniedAdmitted = %v, %v, want the cause", got, err)
	}
	if len(calls) != 0 {
		t.Fatalf("canceled recheck called include %q", calls)
	}
}
