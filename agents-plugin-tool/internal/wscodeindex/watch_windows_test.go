package wscodeindex

import (
	"slices"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdirwatch"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The production Windows watcher vouches for a local root: an external
// edit (not through HintWrite) is delivered by ReadDirectoryChangesW, and
// once the root's generation shows it, the first search past snapshotTTL
// returns the edit with no git process; an idle search after that stays
// warm. The wait is causal on the delivered-event generation (68).
func TestWatchWindowsNativeExternalEdit(t *testing.T) {
	clock := useFakeClock(t)
	prod := defaultWatch()
	if prod == nil {
		t.Fatal("no production watcher on windows")
	}
	var mu sync.Mutex
	var seen []string
	delivered := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), seen...)
	}
	// Names are recorded after the manager's callback returned, so a seen
	// name is already a hint.
	watch := func(root string, changed func([]string), failed func(error)) (wsdirwatch.Subtree, error) {
		return prod(root, func(names []string) {
			changed(names)
			mu.Lock()
			seen = append(seen, names...)
			mu.Unlock()
		}, failed)
	}
	log := &spawnLog{}
	h := newManagerHarness(t, managerConfig{watch: watch, hooks: managerHooks{gitSpawn: log.add}}, "go")
	repo := newGitRepo(t, map[string]string{"a.go": goFunc("AlphaOld"), "b.go": goFunc("Beta")})
	opts := h.opts(repo)
	assertStrings(t, "cold", rowNames(h.search(opts, "Alpha")), "a.go:AlphaOld")
	if _, healthy := generation(t, h.m, repo.root, h.shared); !healthy {
		t.Fatalf("watcher not healthy; fallbacks %v", h.m.FallbackCounts())
	}
	log.take()

	gen0, _ := generation(t, h.m, repo.root, h.shared)
	repo.write("a.go", goFunc("AlphaNew"))
	wstestutil.Wait(t, "watcher delivered the a.go edit", func() (bool, string) {
		gen, healthy := generation(t, h.m, repo.root, h.shared)
		names := delivered()
		return gen > gen0 && healthy && slices.Contains(names, "a.go"),
			"generation and delivered names not yet past the edit"
	})
	clock.advance(2 * snapshotTTL)
	assertStrings(t, "external edit", rowNames(h.search(opts, "Alpha")), "a.go:AlphaNew")
	if got := log.take(); len(got) != 0 {
		t.Fatalf("watched search past the TTL started git %q (delivered %q)", got, delivered())
	}
	clock.advance(2 * snapshotTTL)
	assertStrings(t, "idle", rowNames(h.search(opts, "Beta")), "b.go:Beta")
	if got := log.take(); len(got) != 0 {
		t.Fatalf("idle watched search past the TTL started git %q (delivered %q)", got, delivered())
	}
	assertFallbacks(t, h.m, map[string]uint64{})
}
