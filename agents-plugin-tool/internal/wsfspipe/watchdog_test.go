package wsfspipe

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestPipeWatchdogSamplingAndConfirmation(t *testing.T) {
	now := time.Unix(100, 0)
	var heap uint64 = 100
	var reads int
	w := newHeapWatchdog(heapWatchOptions{readHeap: func() uint64 { reads++; return heap }, collect: func() {}}, now)
	heap += MaxHeapGrowth
	if over, confirm := w.sample(now.Add(heapSamplePeriod), false); over || confirm {
		t.Fatal("exact heap limit refused")
	}
	heap++
	if over, confirm := w.sample(now.Add(heapSamplePeriod), false); over || confirm || reads != 2 {
		t.Fatalf("unbounded sampling: %v %v reads=%d", over, confirm, reads)
	}
	now = now.Add(2 * heapSamplePeriod)
	if over, confirm := w.sample(now, false); over || !confirm {
		t.Fatal("spike was not scheduled for confirmation")
	}
	// Collection reclaims the spike. It must not cancel the invocation.
	heap = 50
	w.lastGC = now
	if over, _ := w.sample(now, true); over || w.baseline != 50 {
		t.Fatalf("reclaimed spike or stale baseline: %v %d", over, w.baseline)
	}
	heap = 50 + MaxHeapGrowth + 1
	if over, confirm := w.sample(now.Add(heapSamplePeriod), false); over || confirm {
		t.Fatal("GC cooldown bypassed")
	}
	now = now.Add(heapGCCooldown)
	if over, confirm := w.sample(now, false); over || !confirm {
		t.Fatal("cooldown never rearmed")
	}
	w.lastGC = now
	if over, _ := w.sample(now, true); !over {
		t.Fatal("confirmed live growth allowed")
	}
}

func TestPipeWatchdogConfirmedCancellation(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	stamp := time.Unix(100, 0)
	var heap atomic.Uint64
	heap.Store(100)
	ticks := make(chan time.Time)
	collected := make(chan struct{})
	var once sync.Once
	var code string
	i, err := newInvocationWithWatchdog(context.Background(), Options{
		Dir: dir, Guard: &pipeTestGuard{}, Report: func(reason string) { code = reason },
	}, heapWatchOptions{
		readHeap: heap.Load,
		collect:  func() { once.Do(func() { close(collected) }) },
		now:      func() time.Time { return stamp.Add(heapSamplePeriod) },
		ticks:    ticks,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { i.finish(0) })
	// Baseline is captured synchronously before admission returns.
	heap.Store(100 + MaxHeapGrowth + 1)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case ticks <- stamp.Add(2 * heapSamplePeriod):
	case <-ctx.Done():
		t.Fatal("watchdog did not accept deterministic sample")
	}
	wstestutil.WaitSignal(t, "heap collection confirmed", collected)
	wstestutil.WaitSignal(t, "heap failure cancellation", i.ctx.Done())
	result := i.finish(0)
	if result.ExitCode == 0 || code != reasonHeapLimit {
		t.Fatalf("heap cancellation: %+v %q", result, code)
	}
}

func TestPipeWatchdogReclaimedSpike(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	stamp := time.Unix(100, 0)
	var heap atomic.Uint64
	heap.Store(100)
	ticks := make(chan time.Time)
	collected := make(chan struct{})
	i, err := newInvocationWithWatchdog(context.Background(), Options{Dir: dir, Guard: &pipeTestGuard{}}, heapWatchOptions{
		readHeap: heap.Load,
		collect:  func() { heap.Store(90); close(collected) },
		now:      func() time.Time { return stamp.Add(heapSamplePeriod) },
		ticks:    ticks,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { i.finish(0) })
	heap.Store(100 + MaxHeapGrowth + 1)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case ticks <- stamp.Add(2 * heapSamplePeriod):
	case <-ctx.Done():
		t.Fatal("watchdog did not accept sample")
	}
	wstestutil.WaitSignal(t, "spike collected", collected)
	if result := i.finish(0); result.ExitCode != 0 {
		t.Fatalf("reclaimed spike cancelled: %+v", result)
	}
}

func TestPipeWatchdogFinishJoinsCollection(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	stamp := time.Unix(100, 0)
	var heap atomic.Uint64
	heap.Store(100)
	ticks := make(chan time.Time)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	i, err := newInvocationWithWatchdog(context.Background(), Options{Dir: dir, Guard: &pipeTestGuard{}}, heapWatchOptions{
		readHeap: heap.Load,
		collect:  func() { close(entered); <-release },
		now:      func() time.Time { return stamp.Add(heapSamplePeriod) },
		ticks:    ticks,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Release must precede cleanup if an assertion fails while GC is blocked.
	t.Cleanup(func() { unblock(); i.finish(0) })
	heap.Store(100 + MaxHeapGrowth + 1)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case ticks <- stamp.Add(2 * heapSamplePeriod):
	case <-ctx.Done():
		t.Fatal("watchdog did not accept sample")
	}
	wstestutil.WaitSignal(t, "collection entered", entered)
	done := make(chan struct{})
	go func() { defer close(done); i.finish(0) }()
	// The stop channel is a causal barrier: finish has asked the watchdog to
	// stop while the collection still owns the joined goroutine.
	wstestutil.WaitSignal(t, "finish requested watchdog stop", i.stop)
	select {
	case <-done:
		t.Fatal("finish did not join collection")
	default:
	}
	unblock()
	wstestutil.WaitSignal(t, "finish joined collection", done)
}
