package wscodeindex

import (
	"fmt"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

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

// fakeSubtree is an injected watcher whose callbacks the test calls.
type fakeSubtree struct {
	mu      sync.Mutex
	changed func([]string)
	failed  func(error)
	drains  int
	closed  bool
}

func (f *fakeSubtree) Drain() {
	f.mu.Lock()
	f.drains++
	f.mu.Unlock()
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
