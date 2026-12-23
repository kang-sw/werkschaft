package wsdevassets

import (
	"io/fs"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func drainRetirements(t *testing.T) {
	t.Helper()
	publication.Lock()
	drained := publication.drained
	publication.Unlock()
	if drained != nil {
		wstestutil.WaitSignal(t, "retired watchers drained", drained)
	}
}

func TestRevertPublishesBeforeStalledRetirement(t *testing.T) {
	for _, viaSwap := range []bool{false, true} {
		t.Run(map[bool]string{false: "Revert", true: "SwapNil"}[viaSwap], func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			var callbacks []func()
			replaceWatcher(t, func(_ *Root, changed func()) (watcherStop, error) {
				callbacks = append(callbacks, changed)
				if len(callbacks) == 1 {
					done := make(chan struct{})
					go func() { <-release; close(done) }()
					return func() <-chan struct{} { close(entered); return done }, nil
				}
				return closedStop(), nil
			})
			t.Cleanup(func() { once.Do(func() { close(release) }); Revert(); drainRetirements(t) })
			root := openTree(t)
			active := Swap(root)
			returned := make(chan struct{})
			go func() {
				if viaSwap {
					Swap(nil)
				} else {
					Revert()
				}
				close(returned)
			}()
			wstestutil.WaitSignal(t, "revert returns while stop is blocked", returned)
			wstestutil.WaitSignal(t, "old watcher entered stop", entered)
			wstestutil.WaitSignal(t, "publication wakes old snapshot", active.Changed())
			inactive := Current()
			if inactive.Active() {
				t.Fatal("revert still active")
			}
			callbacks[0]()
			if Current() != inactive {
				t.Fatal("late callback changed embedded snapshot")
			}
			// Reuse the same root: epoch, rather than pointer identity, fences this.
			successor := Swap(root)
			callbacks[0]()
			if Current() != successor {
				t.Fatal("old callback disturbed successor")
			}
			callbacks[1]()
			if Current().Revision != successor.Revision+1 {
				t.Fatal("successor callback lost")
			}
			once.Do(func() { close(release) })
			Revert()
			drainRetirements(t)
		})
	}
}

func TestWatchOwnerCloseBudgetDoesNotWaitForStalledStop(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	replaceWatcher(t, func(*Root, func()) (watcherStop, error) {
		done := make(chan struct{})
		go func() { <-release; close(done) }()
		return func() <-chan struct{} { close(entered); return done }, nil
	})
	t.Cleanup(func() { once.Do(func() { close(release) }); Revert(); drainRetirements(t) })
	Swap(openTree(t))
	owner := OwnWatcher()
	expired := make(chan time.Time)
	close(expired) // Inject the shutdown budget event without measuring wall time.
	done := make(chan struct{})
	go func() { owner.closeUntil(expired); close(done) }()
	wstestutil.WaitSignal(t, "bounded owner close", done)
	wstestutil.WaitSignal(t, "retirement started", entered)
	if Current().Active() {
		t.Fatal("close did not publish embedded")
	}
	once.Do(func() { close(release) })
	drainRetirements(t)
}

func TestSourceStateCancellationBetweenEntries(t *testing.T) {
	root := openTree(t)
	stop := make(chan struct{})
	visits := 0
	walk := func(start string, visit fs.WalkDirFunc) error {
		return filepath.WalkDir(start, func(path string, entry fs.DirEntry, err error) error {
			visits++
			if visits == 1 {
				close(stop)
			}
			return visit(path, entry, err)
		})
	}
	sourceStateWalk(root, assetPaths(root), stop, walk)
	if visits != 1 {
		t.Fatalf("scan continued after stop: %d entries", visits)
	}
}

func TestSameRootRefreshRecoversAfterRetirementCap(t *testing.T) {
	Revert()
	drainRetirements(t)
	entered := make(chan struct{}, maxRetiringWatchers)
	release := make(chan struct{})
	var once sync.Once
	starts := 0
	var callback func()
	replaceWatcher(t, func(_ *Root, changed func()) (watcherStop, error) {
		starts++
		if starts <= maxRetiringWatchers {
			done := make(chan struct{})
			go func() { <-release; close(done) }()
			return func() <-chan struct{} { entered <- struct{}{}; return done }, nil
		}
		callback = changed
		return closedStop(), nil
	})
	t.Cleanup(func() { once.Do(func() { close(release) }); Revert(); drainRetirements(t) })
	for i := 0; i < maxRetiringWatchers; i++ {
		Swap(new(Root)) // The fixture watcher does no filesystem I/O.
		Revert()
		wstestutil.WaitSignal(t, "retired watcher blocked at barrier", entered)
	}
	root := new(Root)
	for i := 0; i < 2; i++ {
		snap := Swap(root)
		if snap.Root != root || snap.BuildError() == nil {
			t.Fatalf("capped refresh %d: root=%p error=%v", i, snap.Root, snap.BuildError())
		}
		if starts != maxRetiringWatchers {
			t.Fatalf("started watcher while retirement cap was full: %d", starts)
		}
	}
	once.Do(func() { close(release) })
	drainRetirements(t)
	recovered := Swap(root) // Exact pointer used by both capped publications.
	if recovered.BuildError() != nil || starts != maxRetiringWatchers+1 || callback == nil {
		t.Fatalf("same-root recovery: starts=%d error=%v", starts, recovered.BuildError())
	}
	callback()
	wstestutil.WaitSignal(t, "recovered watcher publishes edits", recovered.Changed())
	if got := Current(); got.Root != root || got.Revision != recovered.Revision+1 {
		t.Fatalf("recovered callback: root=%p revision=%d", got.Root, got.Revision)
	}
}
