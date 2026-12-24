package wsdevassets

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestLiveAssetCacheSharesBuildAndFailure(t *testing.T) {
	var cache Cache[*int]
	snap := &Snapshot{Root: &Root{}, Gen: 1}
	var builds atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	var wg sync.WaitGroup
	t.Cleanup(func() { once.Do(func() { close(release) }); wg.Wait() })
	value := 7
	build := func() (*int, error) { builds.Add(1); close(entered); <-release; return &value, nil }
	answers := make(chan *int, 32)
	for i := 0; i < cap(answers); i++ {
		wg.Add(1)
		go func() { defer wg.Done(); got, _ := cache.Load(snap, build, nil); answers <- got }()
	}
	wstestutil.WaitSignal(t, "shared asset build entered", entered)
	once.Do(func() { close(release) })
	wg.Wait()
	for i := 0; i < cap(answers); i++ {
		if got := <-answers; got != &value {
			t.Fatalf("output = %v", got)
		}
	}
	if builds.Load() != 1 {
		t.Fatalf("builds = %d, want one", builds.Load())
	}
	broken := &Snapshot{Root: snap.Root, Gen: 2, Revision: 1}
	var failures int
	for i := 0; i < 3; i++ {
		got, err := cache.Load(broken, func() (*int, error) { failures++; return nil, errors.New("broken edit") }, broken.RecordError)
		if got != &value || err != nil {
			t.Fatalf("last good = %v, %v", got, err)
		}
	}
	if failures != 1 || broken.BuildError() == nil {
		t.Fatalf("failure builds=%d error=%v", failures, broken.BuildError())
	}
	other := &Snapshot{Root: &Root{}, Gen: 3}
	if _, err := cache.Load(other, func() (*int, error) { return nil, errors.New("different root") }, nil); err == nil {
		t.Fatal("last-good output leaked across roots")
	}
}

func TestLiveAssetCacheNewRevisionDoesNotWaitForOldBuild(t *testing.T) {
	var cache Cache[*int]
	root := &Root{}
	old := &Snapshot{Root: root, Gen: 1}
	fresh := &Snapshot{Root: root, Gen: 2, Revision: 1}
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }); <-done })
	oldValue, newValue := 1, 2
	go func() {
		defer close(done)
		cache.Load(old, func() (*int, error) { close(entered); <-release; return &oldValue, nil }, nil)
	}()
	wstestutil.WaitSignal(t, "old revision build entered", entered)
	newDone := make(chan struct{})
	var got *int
	go func() {
		defer close(newDone)
		got, _ = cache.Load(fresh, func() (*int, error) { return &newValue, nil }, nil)
	}()
	wstestutil.WaitSignal(t, "new revision compiled independently", newDone)
	if got != &newValue {
		t.Fatalf("new revision=%v", got)
	}
	once.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "old revision completed", done)
	broken := &Snapshot{Root: root, Gen: 3}
	got, err := cache.Load(broken, func() (*int, error) { return nil, errors.New("bad edit") }, nil)
	if err != nil || got != &newValue {
		t.Fatal("obsolete build replaced last-good output")
	}
}

type asyncLoad struct {
	done  chan struct{}
	value *int
	err   error
}

func goLoad(cache *Cache[*int], snap *Snapshot, build func() (*int, error), report func(error)) *asyncLoad {
	r := &asyncLoad{done: make(chan struct{})}
	go func() {
		defer close(r.done)
		r.value, r.err = cache.Load(snap, build, report)
	}()
	return r
}

func (r *asyncLoad) wait(t *testing.T, what string) {
	t.Helper()
	wstestutil.WaitSignal(t, what, r.done)
}

func blockedBuild(entered, release chan struct{}, value *int, err error) func() (*int, error) {
	var once sync.Once
	return func() (*int, error) {
		once.Do(func() { close(entered) })
		<-release
		return value, err
	}
}

// registerCacheForTest registers a throwaway cache and restores the global
// revert list afterwards so other tests' publications stay unaffected.
func registerCacheForTest(t *testing.T, cache *Cache[*int]) {
	t.Helper()
	publication.Lock()
	prev := revertClears
	publication.Unlock()
	cache.RegisterRevertClear()
	t.Cleanup(func() {
		publication.Lock()
		// Clear the appended slot(s) before restoring prev: append may
		// have written into prev's shared backing array beyond its
		// length, and restoring the slice header alone would retain
		// the closure there.
		if len(revertClears) > len(prev) {
			clear(revertClears[len(prev):])
		}
		revertClears = prev
		publication.Unlock()
	})
}

func TestCacheClearFencesInFlightBuilderAndWaiters(t *testing.T) {
	var cache Cache[*int]
	registerCacheForTest(t, &cache)
	root := &Root{}
	snap := &Snapshot{Root: root, Gen: 1}
	value := 7
	entered, release := make(chan struct{}), make(chan struct{})
	var reports atomic.Int32
	builder := goLoad(&cache, snap, blockedBuild(entered, release, &value, nil), func(error) { reports.Add(1) })
	wstestutil.WaitSignal(t, "in-flight build entered", entered)
	cache.clearEpoch(snap.Gen, true) // revert fence at this generation
	var extraBuilds atomic.Int32
	waiter := goLoad(&cache, snap, func() (*int, error) { extraBuilds.Add(1); return nil, nil }, nil)
	close(release)
	builder.wait(t, "fenced builder resolved")
	waiter.wait(t, "fenced waiter resolved")
	if builder.value != &value || builder.err != nil || waiter.value != &value || waiter.err != nil {
		t.Fatalf("builder=%v/%v waiter=%v/%v", builder.value, builder.err, waiter.value, waiter.err)
	}
	if reports.Load() != 1 || extraBuilds.Load() != 0 {
		t.Fatalf("reports=%d extraBuilds=%d", reports.Load(), extraBuilds.Load())
	}
	if cache.good.valid {
		t.Fatal("fenced completion resurrected last-good output")
	}
	broken := &Snapshot{Root: root, Gen: 2}
	if _, err := cache.Load(broken, func() (*int, error) { return nil, errors.New("broken") }, nil); err == nil {
		t.Fatal("fenced completion leaked a fallback to a fresh snapshot")
	}
}

func TestCacheClearLateCaptureAndNestedStaleBuilds(t *testing.T) {
	var outer, inner Cache[*int]
	registerCacheForTest(t, &outer)
	registerCacheForTest(t, &inner)
	root := &Root{}
	snap := &Snapshot{Root: root, Gen: 1}
	innerValue, lateValue := 8, 9
	entered, release := make(chan struct{}), make(chan struct{})
	outerBuild := func() (*int, error) {
		close(entered)
		<-release
		// Nested generated-asset style build, first loaded only after
		// the revert fence below.
		return inner.Load(snap, func() (*int, error) { return &innerValue, nil }, nil)
	}
	pending := goLoad(&outer, snap, outerBuild, nil)
	wstestutil.WaitSignal(t, "outer builder entered", entered)
	outer.clearEpoch(snap.Gen, true)
	inner.clearEpoch(snap.Gen, true)
	close(release)
	pending.wait(t, "nested stale build resolved")
	if pending.value != &innerValue || pending.err != nil {
		t.Fatalf("nested stale result = %v, %v", pending.value, pending.err)
	}
	if outer.good.valid || inner.good.valid {
		t.Fatal("stale nested completion resurrected last-good output")
	}
	late := &Snapshot{Root: root, Gen: 1}
	if got, err := inner.Load(late, func() (*int, error) { return &lateValue, nil }, nil); err != nil || got != &lateValue {
		t.Fatalf("late capture = %v, %v", got, err)
	}
	if inner.good.valid {
		t.Fatal("late capture resurrected last-good output")
	}
	broken := &Snapshot{Root: root, Gen: 2}
	if _, err := inner.Load(broken, func() (*int, error) { return nil, errors.New("broken") }, nil); err == nil {
		t.Fatal("late capture leaked a fallback")
	}
}

func TestCacheFreshInstanceImmuneToLateCompletion(t *testing.T) {
	var stale, fresh Cache[*int]
	registerCacheForTest(t, &stale)
	registerCacheForTest(t, &fresh)
	root := &Root{}
	snap := &Snapshot{Root: root, Gen: 1}
	staleValue, freshValue := 1, 2
	entered, release := make(chan struct{}), make(chan struct{})
	pending := goLoad(&stale, snap, blockedBuild(entered, release, &staleValue, nil), nil)
	wstestutil.WaitSignal(t, "stale build entered", entered)
	var freshBuilds atomic.Int32
	got, err := fresh.Load(snap, func() (*int, error) { freshBuilds.Add(1); return &freshValue, nil }, nil)
	if err != nil || got != &freshValue || freshBuilds.Load() != 1 {
		t.Fatalf("fresh cache joined the stale build: %v, %v, builds=%d", got, err, freshBuilds.Load())
	}
	close(release)
	pending.wait(t, "stale build completed")
	if pending.value != &staleValue {
		t.Fatalf("stale caller = %v", pending.value)
	}
	broken := &Snapshot{Root: root, Gen: 2}
	got, err = fresh.Load(broken, func() (*int, error) { return nil, errors.New("broken") }, nil)
	if err != nil || got != &freshValue {
		t.Fatalf("fresh fallback = %v, %v; want the fresh build", got, err)
	}
}

func TestCacheCapOneRetainsNewestCompleted(t *testing.T) {
	var cache Cache[*int]
	root := &Root{}
	first, second := &Snapshot{Root: root, Gen: 1}, &Snapshot{Root: root, Gen: 2}
	v1, v2 := 1, 2
	var builds1, builds2 atomic.Int32
	load := func(snap *Snapshot, v *int, builds *atomic.Int32) *int {
		got, err := cache.Load(snap, func() (*int, error) { builds.Add(1); return v, nil }, nil)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if load(first, &v1, &builds1) != &v1 || load(second, &v2, &builds2) != &v2 {
		t.Fatal("cap-one loads returned wrong values")
	}
	if cache.curSnap != second {
		t.Fatal("cap-one retention kept an older completed build")
	}
	load(second, &v2, &builds2)
	if builds2.Load() != 1 {
		t.Fatalf("retained build rebuilt: %d", builds2.Load())
	}
	// The evicted older snapshot rebuilds on an ordinary cache, and its
	// late completion neither replaces the retained entry nor last-good.
	if load(first, &v1, &builds1) != &v1 || builds1.Load() != 2 {
		t.Fatalf("evicted build did not rebuild exactly once: %d", builds1.Load())
	}
	if cache.curSnap != second {
		t.Fatal("older completion replaced the retained newest entry")
	}
	broken := &Snapshot{Root: root, Gen: 3}
	got, err := cache.Load(broken, func() (*int, error) { return nil, errors.New("broken") }, nil)
	if err != nil || got != &v2 {
		t.Fatalf("same-root fallback = %v, %v; want newest good", got, err)
	}
}

func TestCacheLateOlderFailureFallsBackToNewerGood(t *testing.T) {
	var cache Cache[*int]
	root := &Root{}
	older := &Snapshot{Root: root, Gen: 2}
	newer := &Snapshot{Root: root, Gen: 3}
	newValue := 3
	entered, release := make(chan struct{}), make(chan struct{})
	pending := goLoad(&cache, older, blockedBuild(entered, release, nil, errors.New("old broken edit")), nil)
	wstestutil.WaitSignal(t, "older failing build entered", entered)
	if got, err := cache.Load(newer, func() (*int, error) { return &newValue, nil }, nil); err != nil || got != &newValue {
		t.Fatalf("newer build = %v, %v", got, err)
	}
	close(release)
	pending.wait(t, "older failure completed")
	// Pre-existing same-root fallback: a late older failure still gets
	// the newer last-good output (only stale successes are barred from
	// overwriting it).
	if pending.err != nil || pending.value != &newValue {
		t.Fatalf("late older failure = %v, %v; want newer same-root fallback", pending.value, pending.err)
	}
	broken := &Snapshot{Root: root, Gen: 4}
	if got, err := cache.Load(broken, func() (*int, error) { return nil, errors.New("broken") }, nil); err != nil || got != &newValue {
		t.Fatalf("fresh failure fallback = %v, %v", got, err)
	}
}

// TestCacheDirectClearRebuildsSameSnapshot covers the exported Clear on
// both cache kinds: a blocked pre-Clear builder still resolves its caller,
// but a post-Clear Load of the same snapshot builds fresh (with its
// waiters joining the replacement), and the old completion resurrects
// neither last-good nor the retained entry.
func TestCacheDirectClearRebuildsSameSnapshot(t *testing.T) {
	for _, tc := range []struct {
		name       string
		registered bool
	}{
		{"zero-value", false},
		{"registered", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var cache Cache[*int]
			if tc.registered {
				registerCacheForTest(t, &cache)
			}
			root := &Root{}
			snap := &Snapshot{Root: root, Gen: 1}
			oldValue, newValue, wrongValue := 1, 2, 3
			enteredOld, releaseOld := make(chan struct{}), make(chan struct{})
			enteredNew, releaseNew := make(chan struct{}), make(chan struct{})
			var releaseOldOnce, releaseNewOnce sync.Once
			var pending, replacement, waiter *asyncLoad
			t.Cleanup(func() {
				releaseOldOnce.Do(func() { close(releaseOld) })
				releaseNewOnce.Do(func() { close(releaseNew) })
				for _, r := range []*asyncLoad{pending, replacement, waiter} {
					if r != nil {
						<-r.done
					}
				}
			})
			pending = goLoad(&cache, snap, blockedBuild(enteredOld, releaseOld, &oldValue, nil), nil)
			wstestutil.WaitSignal(t, "pre-Clear build entered", enteredOld)
			cache.Clear()
			replacement = goLoad(&cache, snap, blockedBuild(enteredNew, releaseNew, &newValue, nil), nil)
			wstestutil.WaitSignal(t, "replacement build entered after Clear", enteredNew)
			var waiterBuilds atomic.Int32
			waiter = goLoad(&cache, snap, func() (*int, error) { waiterBuilds.Add(1); return &wrongValue, nil }, nil)
			releaseOldOnce.Do(func() { close(releaseOld) })
			pending.wait(t, "pre-Clear builder resolved")
			if pending.err != nil || pending.value != &oldValue {
				t.Fatalf("pre-Clear builder = %v, %v", pending.value, pending.err)
			}
			if cache.good.valid {
				t.Fatal("pre-Clear completion resurrected last-good after Clear")
			}
			releaseNewOnce.Do(func() { close(releaseNew) })
			replacement.wait(t, "replacement builder resolved")
			waiter.wait(t, "replacement waiter resolved")
			if replacement.err != nil || replacement.value != &newValue || waiter.err != nil || waiter.value != &newValue || waiterBuilds.Load() != 0 {
				t.Fatalf("replacement=%v/%v waiter=%v/%v waiterBuilds=%d", replacement.value, replacement.err, waiter.value, waiter.err, waiterBuilds.Load())
			}
			if !cache.good.valid || cache.good.value != &newValue {
				t.Fatal("replacement did not become last-good")
			}
			var rebuilds atomic.Int32
			got, err := cache.Load(snap, func() (*int, error) { rebuilds.Add(1); return &wrongValue, nil }, nil)
			if err != nil || got != &newValue || rebuilds.Load() != 0 {
				t.Fatalf("retained replacement = %v, %v, rebuilds=%d", got, err, rebuilds.Load())
			}
			broken := &Snapshot{Root: root, Gen: 2}
			got, err = cache.Load(broken, func() (*int, error) { return nil, errors.New("broken") }, nil)
			if err != nil || got != &newValue {
				t.Fatalf("same-root fallback = %v, %v; want replacement good", got, err)
			}
		})
	}
}

func TestCacheRegisteredRevertSwapNilAndOwnerClose(t *testing.T) {
	replaceWatcher(t, func(*Root, func()) (watcherStop, error) { return closedStop(), nil })
	var cache Cache[*int]
	registerCacheForTest(t, &cache)
	mustLoad := func(snap *Snapshot, v *int, builds *atomic.Int32) {
		t.Helper()
		got, err := cache.Load(snap, func() (*int, error) { builds.Add(1); return v, nil }, nil)
		if err != nil || got != v {
			t.Fatalf("load gen=%d = %v, %v", snap.Gen, got, err)
		}
	}
	mustFail := func(snap *Snapshot) {
		t.Helper()
		if _, err := cache.Load(snap, func() (*int, error) { return nil, errors.New("broken") }, nil); err == nil {
			t.Fatalf("gen=%d unexpectedly succeeded", snap.Gen)
		}
	}
	// Inactive Swap(nil) is a no-op: no publication, no cache clear.
	cacheEpoch := cache.epoch
	inactive := Current()
	if got := Swap(nil); got != inactive || Current() != inactive || cache.epoch != cacheEpoch {
		t.Fatal("inactive Swap(nil) was not a no-op")
	}
	root := &Root{}
	vA, vC, vD, vE, vG := 1, 3, 4, 5, 7
	va, vc, vd, ve, vg := new(atomic.Int32), new(atomic.Int32), new(atomic.Int32), new(atomic.Int32), new(atomic.Int32)
	snapA := Swap(root)
	mustLoad(snapA, &vA, va)
	if !cache.good.valid {
		t.Fatal("registered build did not populate last-good")
	}
	reverted := Swap(nil)
	if reverted.Root != nil || cache.good.valid || !cache.fenced || cache.fencedGen != reverted.Gen {
		t.Fatal("Swap(nil) did not clear the registered cache")
	}
	// A caller-held pre-revert snapshot still serves its memoized build
	// without resurrecting global state.
	mustLoad(snapA, &vA, va)
	if va.Load() != 1 || cache.good.valid {
		t.Fatal("caller-held snapshot rebuilt or resurrected last-good after revert")
	}
	mustFail(Swap(root)) // same-root remount: no resurrected fallback
	snapC := Swap(root)
	mustLoad(snapC, &vC, vc)
	if !cache.good.valid || cache.good.value != &vC || cache.curEntry != nil || len(cache.inflight) != 0 {
		t.Fatal("registered cache retained a global entry beyond last-good")
	}
	// Captured before a revert, first loaded only after remount: the
	// caller gets its build, but it cannot become last-good.
	snapD := Swap(root)
	Swap(nil)
	mustLoad(Swap(root), &vE, ve)
	mustLoad(snapD, &vD, vd)
	{
		got, err := cache.Load(Swap(root), func() (*int, error) { return nil, errors.New("broken") }, nil)
		if err != nil || got != &vE {
			t.Fatalf("stale late capture displaced last-good: %v, %v", got, err)
		}
	}
	owner := OwnWatcher()
	mustLoad(Swap(root), &vG, vg)
	owner.Close()
	if Current().Root != nil || cache.good.valid {
		t.Fatal("owner Close did not revert and clear the registered cache")
	}
	closed := Current()
	owner.Close()
	if Current() != closed {
		t.Fatal("second owner Close was not a no-op")
	}
}
