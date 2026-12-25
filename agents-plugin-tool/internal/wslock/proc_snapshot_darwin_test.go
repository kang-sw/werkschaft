//go:build darwin

package wslock

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/unix"
)

// darwinFakeClock is a manually advanced clock for darwinSnapshotCache tests.
type darwinFakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newDarwinFakeClock() *darwinFakeClock {
	return &darwinFakeClock{now: time.Unix(1_000, 0)}
}

func (c *darwinFakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *darwinFakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func fakeTreeProc(pid, ppid int, start int32) unix.KinfoProc {
	kp := fakeDarwinProc(pid, start)
	kp.Eproc.Ppid = int32(ppid)
	return kp
}

func fakeTreeStart(start int32) uint64 {
	return darwinStartTime(fakeDarwinProc(1, start).Proc.P_starttime)
}

func (c *darwinSnapshotCache) waitingCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.waiting
}

// newFakeWatchedDomain builds a live peer-shaped domain whose watcher reads
// only from cache and is driven by the returned tick channel.
func newFakeWatchedDomain(t *testing.T, cache *darwinSnapshotCache, pid int) (*darwinDomain, chan time.Time) {
	t.Helper()
	d := &darwinDomain{
		identity:  Identity{PID: pid, Start: fakeTreeStart(1)},
		kq:        -1,
		tracked:   make(map[int]uint64),
		snapshots: cache,
		created:   cache.now(),
	}
	ticks := make(chan time.Time)
	d.startDescendantWatcherWith(ticks, nil)
	t.Cleanup(func() { _ = d.Close() })
	return d, ticks
}

// tickWatcher delivers one tick and then a second one. The second send is
// accepted only after the first tick's snapshot pass returned to the select
// loop, so a watcher that exited on the first tick fails deterministically.
func tickWatcher(t *testing.T, d *darwinDomain, ticks chan time.Time) {
	t.Helper()
	for i := 0; i < 2; i++ {
		select {
		case ticks <- time.Time{}:
		case <-d.watchDone:
			t.Fatalf("descendant watcher for pid %d exited (tick %d)", d.identity.PID, i)
		}
	}
}

func waitTracked(t *testing.T, d *darwinDomain, want map[int]uint64) {
	t.Helper()
	wstestutil.Wait(t, fmt.Sprintf("pid %d watcher tracks its subtree", d.identity.PID), func() (bool, string) {
		got := d.trackedCopy()
		if len(got) != len(want) {
			return false, fmt.Sprintf("tracked=%v want=%v", got, want)
		}
		for pid, start := range want {
			if got[pid] != start {
				return false, fmt.Sprintf("tracked=%v want=%v", got, want)
			}
		}
		return true, ""
	})
}

func TestDarwinSnapshotCacheCoalescesConcurrentWatchers(t *testing.T) {
	const k = 8
	clock := newDarwinFakeClock()
	var table []unix.KinfoProc
	for i := 0; i < k; i++ {
		table = append(table,
			fakeTreeProc(100+i, 1, 1),
			fakeTreeProc(200+i, 100+i, 2),
			fakeTreeProc(300+i, 200+i, 3))
	}
	table = append(table, fakeTreeProc(400, 1, 4))
	var calls atomic.Int32
	entered := make(chan struct{})
	gate := make(chan struct{})
	var release sync.Once
	cache := newDarwinSnapshotCache(func() ([]unix.KinfoProc, error) {
		if calls.Add(1) == 1 {
			close(entered)
			<-gate
		}
		return table, nil
	}, clock.Now, darwinSnapshotInterval)

	domains := make([]*darwinDomain, k)
	tickChans := make([]chan time.Time, k)
	for i := range domains {
		domains[i], tickChans[i] = newFakeWatchedDomain(t, cache, 100+i)
	}
	// Registered after the domains so it runs before their Close cleanups
	// (LIFO): Close joins watchers that may be parked on the gated refresh.
	t.Cleanup(func() { release.Do(func() { close(gate) }) })
	var sent sync.WaitGroup
	for i := range domains {
		sent.Add(1)
		go func(i int) {
			defer sent.Done()
			select {
			case tickChans[i] <- time.Time{}:
			case <-domains[i].watchDone:
			}
		}(i)
	}
	wstestutil.WaitSignal(t, "first refresh entered the provider", entered)
	wstestutil.Wait(t, "remaining watchers join the in-flight refresh", func() (bool, string) {
		n := cache.waitingCount()
		return n == k-1, fmt.Sprintf("waiting=%d want=%d", n, k-1)
	})
	release.Do(func() { close(gate) })
	sent.Wait()
	for i, d := range domains {
		waitTracked(t, d, map[int]uint64{200 + i: fakeTreeStart(2), 300 + i: fakeTreeStart(3)})
		tickWatcher(t, d, tickChans[i])
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("snapshot provider calls = %d, want 1 for %d watchers inside one TTL window", got, k)
	}
}

func TestDarwinSnapshotCacheTTLExpiryRefreshesOnce(t *testing.T) {
	clock := newDarwinFakeClock()
	calls := 0
	cache := newDarwinSnapshotCache(func() ([]unix.KinfoProc, error) {
		calls++
		return []unix.KinfoProc{fakeTreeProc(10, 1, 1)}, nil
	}, clock.Now, darwinSnapshotInterval)

	first, err := cache.get(time.Time{})
	if err != nil || calls != 1 {
		t.Fatalf("first get: err=%v calls=%d", err, calls)
	}
	clock.Advance(darwinSnapshotInterval - time.Nanosecond)
	if again, err := cache.get(time.Time{}); err != nil || again != first || calls != 1 {
		t.Fatalf("get inside TTL: err=%v reused=%v calls=%d", err, again == first, calls)
	}
	clock.Advance(time.Nanosecond)
	second, err := cache.get(time.Time{})
	if err != nil || second == first || calls != 2 {
		t.Fatalf("get at TTL expiry: err=%v refreshed=%v calls=%d", err, second != first, calls)
	}
	if again, err := cache.get(time.Time{}); err != nil || again != second || calls != 2 {
		t.Fatalf("get after refresh: err=%v reused=%v calls=%d", err, again == second, calls)
	}
}

func TestDarwinSnapshotCacheErrorsAreNotCached(t *testing.T) {
	clock := newDarwinFakeClock()
	errSysctl := errors.New("sysctl failed")
	calls := 0
	cache := newDarwinSnapshotCache(func() ([]unix.KinfoProc, error) {
		calls++
		if calls == 1 {
			return nil, errSysctl
		}
		return []unix.KinfoProc{fakeTreeProc(10, 1, 1), fakeTreeProc(20, 10, 2)}, nil
	}, clock.Now, darwinSnapshotInterval)
	d := &darwinDomain{
		identity:  Identity{PID: 10, Start: fakeTreeStart(1)},
		kq:        -1,
		tracked:   make(map[int]uint64),
		snapshots: cache,
		created:   clock.Now(),
	}

	if _, err := cache.get(time.Time{}); !errors.Is(err, errSysctl) || calls != 1 {
		t.Fatalf("failing get: err=%v calls=%d", err, calls)
	}
	// Same clock instant: a cached error would suppress this retry.
	if !d.snapshotDescendants() || calls != 2 {
		t.Fatalf("watcher pass after error: calls=%d, want retry", calls)
	}
	if got := d.trackedCopy(); got[20] != fakeTreeStart(2) {
		t.Fatalf("tracked=%v, want pid 20 after retry", got)
	}
}

func TestDarwinSnapshotCacheErrorKeepsWatcherAlive(t *testing.T) {
	clock := newDarwinFakeClock()
	var calls atomic.Int32
	cache := newDarwinSnapshotCache(func() ([]unix.KinfoProc, error) {
		if calls.Add(1) == 1 {
			return nil, unix.ENOMEM
		}
		return []unix.KinfoProc{fakeTreeProc(10, 1, 1), fakeTreeProc(20, 10, 2)}, nil
	}, clock.Now, darwinSnapshotInterval)
	d, ticks := newFakeWatchedDomain(t, cache, 10)
	tickWatcher(t, d, ticks)
	waitTracked(t, d, map[int]uint64{20: fakeTreeStart(2)})
	if got := calls.Load(); got != 2 {
		t.Fatalf("provider calls = %d, want 2 (error then retry)", got)
	}
}

// A domain created inside a live TTL window must not consume the capture
// that predates it: that capture lacks the new supervisor and would end the
// watcher on its first tick, leaving tracked empty for Fence/Empty.
func TestDarwinWatcherCreatedInsideTTLWindowRefreshes(t *testing.T) {
	clock := newDarwinFakeClock()
	var supervisorExists atomic.Bool
	var calls atomic.Int32
	cache := newDarwinSnapshotCache(func() ([]unix.KinfoProc, error) {
		calls.Add(1)
		if !supervisorExists.Load() {
			return []unix.KinfoProc{fakeTreeProc(5, 1, 1)}, nil
		}
		return []unix.KinfoProc{fakeTreeProc(5, 1, 1), fakeTreeProc(10, 1, 1), fakeTreeProc(20, 10, 2)}, nil
	}, clock.Now, darwinSnapshotInterval)

	if _, err := cache.get(time.Time{}); err != nil {
		t.Fatal(err)
	}
	supervisorExists.Store(true)
	clock.Advance(10 * time.Millisecond)
	d, ticks := newFakeWatchedDomain(t, cache, 10)
	tickWatcher(t, d, ticks)
	waitTracked(t, d, map[int]uint64{20: fakeTreeStart(2)})
	if got := calls.Load(); got != 2 {
		t.Fatalf("provider calls = %d, want 2 (one creation-forced refresh, then cached)", got)
	}
}

// A refresh that began before the domain was created may still be in
// flight; the watcher must wait it out and take a newer capture.
func TestDarwinWatcherCreatedDuringInflightRefreshRefreshes(t *testing.T) {
	clock := newDarwinFakeClock()
	var calls atomic.Int32
	entered := make(chan struct{})
	gate := make(chan struct{})
	var release sync.Once
	cache := newDarwinSnapshotCache(func() ([]unix.KinfoProc, error) {
		if calls.Add(1) == 1 {
			close(entered)
			<-gate
			return []unix.KinfoProc{fakeTreeProc(5, 1, 1)}, nil
		}
		return []unix.KinfoProc{fakeTreeProc(5, 1, 1), fakeTreeProc(10, 1, 1), fakeTreeProc(20, 10, 2)}, nil
	}, clock.Now, darwinSnapshotInterval)

	var older *darwinProcIndex
	var olderErr error
	olderDone := make(chan struct{})
	go func() {
		defer close(olderDone)
		older, olderErr = cache.get(time.Time{})
	}()
	wstestutil.WaitSignal(t, "older refresh entered the provider", entered)
	clock.Advance(time.Millisecond)
	d, ticks := newFakeWatchedDomain(t, cache, 10)
	// Registered after the domain so it runs before d.Close (LIFO); the
	// older getter goroutine is unblocked by the same release.
	t.Cleanup(func() { release.Do(func() { close(gate) }) })
	sent := make(chan struct{})
	go func() {
		defer close(sent)
		select {
		case ticks <- time.Time{}:
		case <-d.watchDone:
		}
	}()
	wstestutil.Wait(t, "new watcher waits on the older in-flight refresh", func() (bool, string) {
		n := cache.waitingCount()
		return n == 1, fmt.Sprintf("waiting=%d", n)
	})
	release.Do(func() { close(gate) })
	wstestutil.WaitSignal(t, "older caller receives its capture", olderDone)
	if olderErr != nil {
		t.Fatal(olderErr)
	}
	if _, _, ok := older.lookup(10); ok {
		t.Fatal("older capture unexpectedly contains the new supervisor")
	}
	wstestutil.WaitSignal(t, "first tick delivered", sent)
	waitTracked(t, d, map[int]uint64{20: fakeTreeStart(2)})
	tickWatcher(t, d, ticks)
	if got := calls.Load(); got != 2 {
		t.Fatalf("provider calls = %d, want 2", got)
	}
}

// A provider panic must hand joined waiters errDarwinSnapshotAborted (never
// a nil snapshot with a nil error), leave the last good index and no
// in-flight call behind, and let the next get retry.
func TestDarwinSnapshotCacheProviderPanicAbortsWaiters(t *testing.T) {
	clock := newDarwinFakeClock()
	var calls atomic.Int32
	entered := make(chan struct{})
	gate := make(chan struct{})
	var release sync.Once
	t.Cleanup(func() { release.Do(func() { close(gate) }) })
	cache := newDarwinSnapshotCache(func() ([]unix.KinfoProc, error) {
		switch calls.Add(1) {
		case 2:
			close(entered)
			<-gate
			panic("provider exploded")
		default:
			return []unix.KinfoProc{fakeTreeProc(10, 1, 1)}, nil
		}
	}, clock.Now, darwinSnapshotInterval)

	good, err := cache.get(time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	clock.Advance(darwinSnapshotInterval)

	var recovered any
	refresherDone := make(chan struct{})
	go func() {
		defer close(refresherDone)
		defer func() { recovered = recover() }()
		_, _ = cache.get(time.Time{})
	}()
	wstestutil.WaitSignal(t, "panicking refresh entered the provider", entered)

	var waiterIdx *darwinProcIndex
	var waiterErr error
	waiterDone := make(chan struct{})
	go func() {
		defer close(waiterDone)
		waiterIdx, waiterErr = cache.get(time.Time{})
	}()
	wstestutil.Wait(t, "waiter joins the in-flight refresh", func() (bool, string) {
		n := cache.waitingCount()
		return n == 1, fmt.Sprintf("waiting=%d", n)
	})
	release.Do(func() { close(gate) })
	wstestutil.WaitSignal(t, "refresher goroutine unwound", refresherDone)
	wstestutil.WaitSignal(t, "waiter returned", waiterDone)

	if recovered == nil {
		t.Fatal("provider panic was swallowed; want it to propagate to the refreshing caller")
	}
	if waiterIdx != nil || !errors.Is(waiterErr, errDarwinSnapshotAborted) {
		t.Fatalf("waiter got idx=%v err=%v, want nil, errDarwinSnapshotAborted", waiterIdx, waiterErr)
	}
	cache.mu.Lock()
	inflight, current := cache.inflight, cache.current
	cache.mu.Unlock()
	if inflight != nil {
		t.Fatal("aborted refresh left an in-flight call behind")
	}
	if current != good {
		t.Fatal("aborted refresh replaced the last good index")
	}
	next, err := cache.get(time.Time{})
	if err != nil || next == nil || next == good || calls.Load() != 3 {
		t.Fatalf("get after abort: idx=%v err=%v calls=%d, want a fresh retry", next, err, calls.Load())
	}
}

// Production constructors must wire the shared cache and stamp created from
// its clock only after the supervisor exists; hand-built test domains cannot
// catch a dropped stamp (zero created accepts any cached capture).
func TestDarwinDomainConstructorsWireSharedSnapshotCache(t *testing.T) {
	if darwinWatchSnapshots.ttl >= darwinSnapshotInterval {
		t.Fatalf("production TTL %v must stay below the tick interval %v", darwinWatchSnapshots.ttl, darwinSnapshotInterval)
	}
	before := darwinWatchSnapshots.now()
	owned, _, _ := startDarwinProbeSupervisor(t)
	od, ok := owned.(*darwinDomain)
	if !ok {
		t.Fatalf("owned domain type %T, want *darwinDomain", owned)
	}
	if od.snapshots != darwinWatchSnapshots {
		t.Fatal("startDomain did not wire darwinWatchSnapshots")
	}
	if od.created.Before(before) {
		t.Fatalf("startDomain created=%v predates the call (%v)", od.created, before)
	}
	beforePeer := darwinWatchSnapshots.now()
	peer, err := openDomain(owned.Identity())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = peer.Close() })
	pd, ok := peer.(*darwinDomain)
	if !ok {
		t.Fatalf("peer domain type %T, want *darwinDomain", peer)
	}
	if pd.snapshots != darwinWatchSnapshots {
		t.Fatal("openDomain did not wire darwinWatchSnapshots")
	}
	if pd.created.Before(beforePeer) {
		t.Fatalf("openDomain created=%v predates the call (%v)", pd.created, beforePeer)
	}
}

// Fence and Empty prove emptiness from fresh kern.proc.all reads; the
// watcher cache (here stale and missing the supervisor) must not feed them.
func TestDarwinScanWindowBypassesWatcherCache(t *testing.T) {
	owned, _, _ := startDarwinProbeSupervisor(t)
	clock := newDarwinFakeClock()
	calls := 0
	cache := newDarwinSnapshotCache(func() ([]unix.KinfoProc, error) {
		calls++
		return nil, nil
	}, clock.Now, darwinSnapshotInterval)
	if _, err := cache.get(time.Time{}); err != nil {
		t.Fatal(err)
	}
	peer := &darwinDomain{identity: owned.Identity(), kq: -1, snapshots: cache, created: clock.Now()}
	members, err := peer.scanWindow(testContext(t), &unixProofWindow{})
	if err != nil {
		t.Fatalf("scanWindow: %v", err)
	}
	found := false
	for _, m := range members {
		if m.pid == owned.Identity().PID {
			found = true
		}
	}
	if !found {
		t.Fatalf("scanWindow members=%v, want live supervisor pid %d from a fresh snapshot", members, owned.Identity().PID)
	}
	if calls != 1 {
		t.Fatalf("watcher cache provider calls = %d after scanWindow, want 1 (bypassed)", calls)
	}
}
