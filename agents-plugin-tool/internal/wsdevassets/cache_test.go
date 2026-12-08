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
