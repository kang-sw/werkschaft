package wsdevassets

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// delayedNativeStop returns a watcherStop whose initiation is immediate but
// whose terminal channel closes only after release is closed.
func delayedNativeStop(release <-chan struct{}, initiated chan<- struct{}, calls *atomic.Int32) watcherStop {
	done := make(chan struct{})
	go func() { <-release; close(done) }()
	return func() <-chan struct{} {
		if calls.Add(1) == 1 && initiated != nil {
			initiated <- struct{}{}
		}
		return done
	}
}

func TestWatcherStopInitiationReturnsBeforeDelayedNativeCleanup(t *testing.T) {
	release := make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
	initiated := make(chan struct{}, 1)
	var nativeCalls atomic.Int32
	stop, err := watchRootWith(openTree(t), func() {}, func(*Root, func()) (watcherStop, error) {
		return delayedNativeStop(release, initiated, &nativeCalls), nil
	})
	if err != nil {
		t.Fatal(err)
	}

	const callers = 2
	terminals := make([]<-chan struct{}, callers)
	initiationDone := make(chan struct{})
	go func() {
		var wg sync.WaitGroup
		wg.Add(callers)
		for i := range terminals {
			go func(i int) { defer wg.Done(); terminals[i] = stop() }(i)
		}
		wg.Wait()
		close(initiationDone)
	}()
	// Initiation returned while native cleanup is still delayed.
	wstestutil.WaitSignal(t, "concurrent stop initiation returned", initiationDone)
	wstestutil.WaitSignal(t, "native stop initiated", initiated)
	for _, terminal := range terminals {
		if terminal == nil || terminal != terminals[0] {
			t.Fatal("concurrent stops returned different terminal channels")
		}
	}
	if got := nativeCalls.Load(); got != 1 {
		t.Fatalf("native stop initiated %d times, want 1", got)
	}
	// Causal barrier: release is still open, so the terminal channel gated
	// on native completion (and the debounce loop) cannot be closed yet.
	select {
	case <-terminals[0]:
		t.Fatal("terminal cleanup closed before delayed native cleanup completed")
	default:
	}

	releaseOnce.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "terminal cleanup after delayed native completion", terminals[0])
}

func TestWatcherStopSetupFailurePropagatesDelayedCleanup(t *testing.T) {
	fault := errors.New("injected partial native setup failure")
	release := make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
	var nativeCalls atomic.Int32
	stop, err := watchRootWith(openTree(t), func() {}, func(*Root, func()) (watcherStop, error) {
		return delayedNativeStop(release, nil, &nativeCalls), fault
	})
	if !errors.Is(err, fault) {
		t.Fatalf("setup error = %v", err)
	}
	if stop == nil {
		t.Fatal("partial setup failure lost the cleanup owner")
	}
	terminal := stop()
	if terminal == nil {
		t.Fatal("stop returned nil terminal channel")
	}
	// Causal barrier: release is still open, so terminal cannot be closed.
	select {
	case <-terminal:
		t.Fatal("terminal cleanup closed before delayed native cleanup completed")
	default:
	}
	releaseOnce.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "setup-failure terminal cleanup", terminal)
	if got := nativeCalls.Load(); got != 1 {
		t.Fatalf("native stop initiated %d times, want 1", got)
	}
}

func TestRetirementSlotHeldUntilTerminalCleanup(t *testing.T) {
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var releaseOnce sync.Once
	replaceWatcher(t, func(*Root, func()) (watcherStop, error) {
		return delayedNativeStop(release, entered, new(atomic.Int32)), nil
	})
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }); Revert(); drainRetirements(t) })
	// Earlier tests may still be draining async watcher cleanup; wait for
	// those slots to free so this test's retiring count starts from zero.
	drainRetirements(t)

	Swap(openTree(t))
	Revert()
	// Initiation happens after retiring++ in the retirement worker, so the
	// slot is causally held while terminal cleanup is delayed.
	wstestutil.WaitSignal(t, "retirement initiated stop", entered)
	if got := CurrentStatus().Retiring; got != 1 {
		t.Fatalf("retiring = %d while terminal cleanup delayed, want 1", got)
	}
	publication.Lock()
	drained := publication.drained
	publication.Unlock()
	select {
	case <-drained:
		t.Fatal("drained closed before terminal cleanup completed")
	default:
	}

	releaseOnce.Do(func() { close(release) })
	drainRetirements(t)
	if got := CurrentStatus().Retiring; got != 0 {
		t.Fatalf("retiring = %d after terminal cleanup, want 0", got)
	}
}
