package holderhub

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// launchRetirementSelectedGate parks launch goroutines at the production
// launchSelected seam (after ensure locks release, before admission) until
// the test releases them. Every call is recorded; once released, later calls
// pass through the closed release channel immediately.
type launchRetirementSelectedGate struct {
	park        bool
	entered     chan struct{}
	release     chan struct{}
	releaseOnce sync.Once
	mu          sync.Mutex
	gens        []*generation
}

func (s *launchRetirementSelectedGate) hook(g *generation) {
	s.mu.Lock()
	s.gens = append(s.gens, g)
	s.mu.Unlock()
	s.entered <- struct{}{}
	if s.park {
		<-s.release
	}
}
func (s *launchRetirementSelectedGate) releasePark() {
	s.releaseOnce.Do(func() { close(s.release) })
}
func (s *launchRetirementSelectedGate) snapshot() []*generation {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*generation(nil), s.gens...)
}

// launchRetirementRetryGate is a deterministic fake clock for the paced
// pre-RPC retry waits. Each wait is queued with its delay; the test consumes
// waits one at a time via entered signals and releases them explicitly, so a
// parked launch cannot proceed (and therefore cannot spin) without a release.
type launchRetirementRetryWait struct {
	delay    time.Duration
	ch       chan time.Time
	released bool
}
type launchRetirementRetryGate struct {
	entered chan struct{}
	mu      sync.Mutex
	pending []*launchRetirementRetryWait
	delays  []time.Duration
}

func (r *launchRetirementRetryGate) after(d time.Duration) <-chan time.Time {
	w := &launchRetirementRetryWait{delay: d, ch: make(chan time.Time)}
	r.mu.Lock()
	r.pending = append(r.pending, w)
	r.delays = append(r.delays, d)
	r.mu.Unlock()
	r.entered <- struct{}{}
	return w.ch
}
func (r *launchRetirementRetryGate) releaseWait(w *launchRetirementRetryWait) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !w.released {
		w.released = true
		close(w.ch)
	}
}
func (r *launchRetirementRetryGate) releaseAll() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, w := range r.pending {
		if !w.released {
			w.released = true
			close(w.ch)
		}
	}
	r.pending = nil
}
func (r *launchRetirementRetryGate) nextWait(t *testing.T) (time.Duration, func()) {
	t.Helper()
	wstestutil.WaitSignal(t, "launch retry wait entered", r.entered)
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.pending) == 0 {
		t.Fatal("launch retry wait signaled without a pending wait")
	}
	w := r.pending[0]
	r.pending = r.pending[1:]
	var once sync.Once
	return w.delay, func() { once.Do(func() { r.releaseWait(w) }) }
}
func (r *launchRetirementRetryGate) releaseNextWait() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.pending) == 0 {
		return
	}
	w := r.pending[0]
	r.pending = r.pending[1:]
	if !w.released {
		w.released = true
		close(w.ch)
	}
}
func (r *launchRetirementRetryGate) delaysSnapshot() []time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]time.Duration(nil), r.delays...)
}

func installLaunchRetirementGates(h *Hub, park bool) (*launchRetirementSelectedGate, *launchRetirementRetryGate) {
	sel := &launchRetirementSelectedGate{park: park, entered: make(chan struct{}, 128), release: make(chan struct{})}
	retry := &launchRetirementRetryGate{entered: make(chan struct{}, 128)}
	h.launchSelected = sel.hook
	h.launchRetryAfter = retry.after
	return sel, retry
}

type launchRetirementOutcome struct {
	id  string
	err error
}

func runLaunchRetirementLaunch(fn func() (string, error)) (chan struct{}, *launchRetirementOutcome) {
	done := make(chan struct{})
	out := &launchRetirementOutcome{}
	go func() {
		defer close(done)
		out.id, out.err = fn()
	}()
	return done, out
}

// joinLaunchRetirementOnCleanup releases every gate and cancels the hub call
// context before joining, so a failing assertion cannot leave a parked launch
// goroutine behind to stall fixture teardown (Close itself cancels too).
func joinLaunchRetirementOnCleanup(t *testing.T, h *Hub, sel *launchRetirementSelectedGate, retry *launchRetirementRetryGate, dones ...chan struct{}) {
	t.Helper()
	t.Cleanup(func() {
		sel.releasePark()
		if h.cancel != nil {
			h.cancel()
		}
		retry.releaseAll()
		for _, done := range dones {
			wstestutil.WaitSignal(t, "launch joined", done)
		}
	})
}

func launchRetirementWireTotal(w *coreShardWire) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	total := 0
	for _, n := range w.requests {
		total += n
	}
	return total
}

func launchRetirementEntryGeneration(t *testing.T, h *Hub, id string) *generation {
	t.Helper()
	e := entryOf(h, id)
	if e == nil {
		t.Fatalf("no entry for %s", id)
	}
	return e.generation
}

// TestLaunchRetirementLaunchShardHandsOffToExpectedGeneration parks two
// concurrent LaunchShard calls on a compatible old-hash generation, claims
// its retirement, publishes the expected-hash generation, then resumes both.
// Both must land on the single expected generation with no admission on the
// retiring one and no speculative process starts.
func TestLaunchRetirementLaunchShardHandsOffToExpectedGeneration(t *testing.T) {
	f := newCoreShardFixture(t)
	compat := startCompatCore(t, f, strings.Repeat("b", 32), strings.Repeat("4", 64))
	root := t.TempDir()
	now := time.Now().UTC()
	oldRecord := writeCompatRecord(t, root, compat, now)
	hm := coreRequiredManager(t, root, f.s.Endpoint().BinaryHash)
	h := New(Options{Core: hm, Legacy: wsholder.New(wsholder.Options{Dir: t.TempDir()}), RequireCoreShards: true})
	t.Cleanup(h.Close)
	ctx, cancel := wstestutil.WaitContext(t)
	oldGen, err := h.ensureCoreShardGeneration(ctx)
	cancel()
	if err != nil || oldGen == nil || oldGen.record.ID != oldRecord.ID {
		t.Fatalf("prime selection g=%+v err=%v want old %s", oldGen, err, oldRecord.ID)
	}
	if oldGen.record.BinaryHash == f.s.Endpoint().BinaryHash {
		t.Fatal("prime unexpectedly selected the expected hash")
	}

	sel, retry := installLaunchRetirementGates(h, true)
	doneA, outA := runLaunchRetirementLaunch(func() (string, error) {
		return h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{RingBytes: 1024}, wsholder.ShardKey{Harness: "agy", Slot: "a"})
	})
	doneB, outB := runLaunchRetirementLaunch(func() (string, error) {
		return h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{RingBytes: 1024}, wsholder.ShardKey{Harness: "agy", Slot: "b"})
	})
	joinLaunchRetirementOnCleanup(t, h, sel, retry, doneA, doneB)
	wstestutil.WaitSignal(t, "first launch parked at selection", sel.entered)
	wstestutil.WaitSignal(t, "second launch parked at selection", sel.entered)
	for _, g := range sel.snapshot() {
		if g != oldGen {
			t.Fatalf("parked selection = %p want old compatible generation %p", g, oldGen)
		}
	}

	h.mu.Lock()
	oldGen.retiring = true
	h.mu.Unlock()
	// Publish the expected-hash generation into the same manager root; the
	// captured manager pointer is never swapped while launches are in flight.
	writeCompatRecord(t, root, f.s, now.Add(time.Second))
	sel.releasePark()
	// Both launches now pace on the fake clock; service every wait until
	// they finish so neither can stall on an unreleased tick.
	stopReleaser := make(chan struct{})
	releaserDone := make(chan struct{})
	go func() {
		defer close(releaserDone)
		for {
			select {
			case <-retry.entered:
				retry.releaseNextWait()
			case <-stopReleaser:
				return
			}
		}
	}()

	wstestutil.WaitSignal(t, "first handed-off launch joined", doneA)
	wstestutil.WaitSignal(t, "second handed-off launch joined", doneB)
	close(stopReleaser)
	wstestutil.WaitSignal(t, "retry releaser joined", releaserDone)
	if outA.err != nil || outB.err != nil {
		t.Fatalf("handed-off launches err=%v/%v", outA.err, outB.err)
	}
	if outA.id == "" || outB.id == "" || outA.id == outB.id {
		t.Fatalf("handed-off launches published %q/%q", outA.id, outB.id)
	}

	h.mu.Lock()
	var expected *generation
	expectedCount := 0
	for _, cand := range h.generations {
		if cand.record.BinaryHash == f.s.Endpoint().BinaryHash {
			expected, expectedCount = cand, expectedCount+1
		}
	}
	generations := len(h.generations)
	oldInflight := oldGen.inflight
	h.mu.Unlock()
	if expectedCount != 1 || expected == nil || expected == oldGen {
		t.Fatalf("expected generations=%d gen=%p old=%p", expectedCount, expected, oldGen)
	}
	if generations != 2 {
		t.Fatalf("generations=%d want old plus the single expected generation", generations)
	}
	if got := launchRetirementEntryGeneration(t, h, outA.id); got != expected {
		t.Fatalf("first entry generation=%p want expected %p", got, expected)
	}
	if got := launchRetirementEntryGeneration(t, h, outB.id); got != expected {
		t.Fatalf("second entry generation=%p want expected %p", got, expected)
	}
	if oldInflight != 0 {
		t.Fatalf("retiring generation admitted inflight=%d", oldInflight)
	}
	launches, _ := f.wire.snapshot()
	if len(launches) != 2 {
		t.Fatalf("expected-service shard launches=%d want 2 (one per handed-off call)", len(launches))
	}
	if launches[0].CandidateInstanceID == "" || launches[0].CandidateInstanceID == launches[1].CandidateInstanceID {
		t.Fatalf("candidate identities not distinct: %+v", launches)
	}
	if f.launchProcess.Load() != 0 || f.native.Load() != 0 {
		t.Fatalf("speculative starts launchProcess=%d native=%d", f.launchProcess.Load(), f.native.Load())
	}
}

// primeLaunchRetirementManaged primes the fixture hub's manager cache via
// h.ensure (the path !RequireCoreShards selection always uses) and returns
// its sole generation.
func primeLaunchRetirementManaged(t *testing.T, h *Hub) *generation {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	g, err := h.ensure(ctx)
	if err != nil || g == nil {
		t.Fatalf("prime ensure g=%+v err=%v", g, err)
	}
	return g
}

// TestLaunchRetirementLaunchWithRetriesAfterFenceClears parks an unpinned
// LaunchWith at selection, claims retirement, and proves the retry paces on
// the fake clock (no Reserve while retiring) and succeeds only after the
// fence clears, on a fresh selection of the now-eligible generation.
func TestLaunchRetirementLaunchWithRetriesAfterFenceClears(t *testing.T) {
	f := newCoreShardFixture(t)
	h := f.h
	g := primeLaunchRetirementManaged(t, h)
	if g != f.g {
		t.Fatalf("primed generation=%p want fixture generation %p", g, f.g)
	}
	sel, retry := installLaunchRetirementGates(h, true)
	done, out := runLaunchRetirementLaunch(func() (string, error) {
		return h.LaunchWith(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker"}`)})
	})
	joinLaunchRetirementOnCleanup(t, h, sel, retry, done)
	wstestutil.WaitSignal(t, "launch parked at selection", sel.entered)
	if gens := sel.snapshot(); len(gens) != 1 || gens[0] != g {
		t.Fatalf("parked selections=%p want [%p]", gens, g)
	}

	h.mu.Lock()
	g.retiring = true
	h.mu.Unlock()
	sel.releasePark()

	delay, release := retry.nextWait(t)
	if delay != 5*time.Millisecond {
		t.Fatalf("first paced delay=%v want 5ms", delay)
	}
	if n := f.wire.count("reserve"); n != 0 {
		t.Fatalf("reserve calls while retiring=%d want 0", n)
	}
	if launches, _ := f.wire.snapshot(); len(launches) != 0 {
		t.Fatalf("shard launches while retiring=%+v", launches)
	}
	h.mu.Lock()
	g.retiring = false
	h.mu.Unlock()
	release()

	wstestutil.WaitSignal(t, "retried launch joined", done)
	if out.err != nil {
		t.Fatalf("retried launch err=%v", out.err)
	}
	if got := launchRetirementEntryGeneration(t, h, out.id); got != g {
		t.Fatalf("entry generation=%p want %p", got, g)
	}
	if n := f.wire.count("reserve"); n != 1 {
		t.Fatalf("reserve calls=%d want exactly 1 after fence cleared", n)
	}
	if gens := sel.snapshot(); len(gens) != 2 || gens[0] != g || gens[1] != g {
		t.Fatalf("selections=%p want two selections of the healed generation", gens)
	}
}

// TestLaunchRetirementLaunchWithRejectsStaleMapIdentity parks an unpinned
// LaunchWith, replaces the generation map identity under the same record ID,
// and proves the stale object is never admitted: the retry reselects the
// replacement identity and reserves exactly once through it.
func TestLaunchRetirementLaunchWithRejectsStaleMapIdentity(t *testing.T) {
	f := newCoreShardFixture(t)
	h := f.h
	g := primeLaunchRetirementManaged(t, h)
	sel, retry := installLaunchRetirementGates(h, true)
	done, out := runLaunchRetirementLaunch(func() (string, error) {
		return h.LaunchWith(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker"}`)})
	})
	joinLaunchRetirementOnCleanup(t, h, sel, retry, done)
	wstestutil.WaitSignal(t, "launch parked at selection", sel.entered)

	replacement := &generation{record: g.record}
	h.mu.Lock()
	h.generations[g.record.ID] = replacement
	h.mu.Unlock()
	sel.releasePark()

	delay, release := retry.nextWait(t)
	if delay != 5*time.Millisecond {
		t.Fatalf("first paced delay=%v want 5ms", delay)
	}
	if n := f.wire.count("reserve"); n != 0 {
		t.Fatalf("reserve calls for stale identity=%d want 0", n)
	}
	release()

	wstestutil.WaitSignal(t, "reselected launch joined", done)
	if out.err != nil {
		t.Fatalf("reselected launch err=%v", out.err)
	}
	if got := launchRetirementEntryGeneration(t, h, out.id); got != replacement {
		t.Fatalf("entry generation=%p want replacement %p (stale %p)", got, replacement, g)
	}
	if n := f.wire.count("reserve"); n != 1 {
		t.Fatalf("reserve calls=%d want exactly 1", n)
	}
	if gens := sel.snapshot(); len(gens) != 2 || gens[0] != g || gens[1] != replacement {
		t.Fatalf("selections=%p want [stale replacement]=%p/%p", gens, g, replacement)
	}
	h.mu.Lock()
	staleInflight := g.inflight
	h.mu.Unlock()
	if staleInflight != 0 {
		t.Fatalf("stale generation admitted inflight=%d", staleInflight)
	}
}

// launchRetirementCachedSetup primes a manager whose cache returns one
// accepting generation, then claims its retirement. shardPath selects the
// RequireCoreShards LaunchShard path; otherwise the unpinned LaunchWith path
// over the !RequireCoreShards fixture hub.
func launchRetirementCachedSetup(t *testing.T, shardPath bool) (h *Hub, g *generation, wire *coreShardWire) {
	t.Helper()
	f := newCoreShardFixture(t)
	if shardPath {
		h = coreRequiredHub(t, f)
		g = primeLaunchRetirementManaged(t, h)
	} else {
		h = f.h
		g = primeLaunchRetirementManaged(t, h)
	}
	h.mu.Lock()
	g.retiring = true
	h.mu.Unlock()
	return h, g, f.wire
}

func launchRetirementCachedLaunch(h *Hub, shardPath bool) func() (string, error) {
	if shardPath {
		return func() (string, error) {
			return h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{RingBytes: 1024}, wsholder.ShardKey{Harness: "agy", Slot: "cached"})
		}
	}
	return func() (string, error) {
		return h.LaunchWith(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker"}`)})
	}
}

// TestLaunchRetirementCachedRetiringClientPacesBothPaths repeatedly observes
// the same cached retiring client on both launch paths with no alternative
// generation. Each retry must pace on the fake clock (5ms doubling), make no
// Reserve/ShardLaunch, never spin, and exit with ctx.Err() — not
// ErrStopping or unsupported_feature — when the hub context cancels while
// the hub remains open.
func TestLaunchRetirementCachedRetiringClientPacesBothPaths(t *testing.T) {
	for _, tc := range []struct {
		name      string
		shardPath bool
	}{
		{name: "LaunchShard", shardPath: true},
		{name: "LaunchWith", shardPath: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, g, wire := launchRetirementCachedSetup(t, tc.shardPath)
			if tc.shardPath {
				// Census verified this generation before retirement was
				// claimed; claiming retiring must not clear that proof.
				// Selection still excludes it via the retiring fence.
				h.mu.Lock()
				verified := h.coreGenerationVerifiedLocked(g)
				h.mu.Unlock()
				if !verified {
					t.Fatal("census verification lost when retirement was claimed on the cached generation")
				}
			}
			sel, retry := installLaunchRetirementGates(h, false)
			done, out := runLaunchRetirementLaunch(launchRetirementCachedLaunch(h, tc.shardPath))
			joinLaunchRetirementOnCleanup(t, h, sel, retry, done)

			wantDelays := []time.Duration{5 * time.Millisecond, 10 * time.Millisecond}
			for i, want := range wantDelays {
				delay, release := retry.nextWait(t)
				if delay != want {
					t.Fatalf("wait %d delay=%v want %v", i, delay, want)
				}
				release()
			}
			// Parked in the third paced wait: the goroutine cannot proceed
			// until this tick is released or the context cancels, so wire
			// counters sampled twice at this barrier must be identical.
			delay, releaseThird := retry.nextWait(t)
			if delay != 20*time.Millisecond {
				t.Fatalf("third paced delay=%v want 20ms", delay)
			}
			if got := retry.delaysSnapshot(); len(got) != 3 || got[0] != 5*time.Millisecond || got[1] != 10*time.Millisecond || got[2] != 20*time.Millisecond {
				t.Fatalf("paced delays=%v want [5ms 10ms 20ms]", got)
			}
			wantSelections := 0
			if !tc.shardPath {
				// LaunchWith selects the cached generation every iteration
				// (3 iterations to reach the third wait); LaunchShard's
				// ensure returns the retirement-only signal before selection.
				wantSelections = 3
			}
			if n := len(sel.snapshot()); n != wantSelections {
				t.Fatalf("selections at third wait=%d want %d (paced, not spinning)", n, wantSelections)
			}
			if n := wire.count("reserve"); n != 0 {
				t.Fatalf("reserve calls during paced waits=%d want 0", n)
			}
			if launches, _ := wire.snapshot(); len(launches) != 0 {
				t.Fatalf("shard launches during paced waits=%+v want none", launches)
			}
			before := launchRetirementWireTotal(wire)
			again := launchRetirementWireTotal(wire)
			if before != again {
				t.Fatalf("wire traffic while parked in paced wait changed %d -> %d (busy spin?)", before, again)
			}

			h.cancel()
			wstestutil.WaitSignal(t, "canceled launch joined", done)
			releaseThird()
			if out.id != "" {
				t.Fatalf("canceled launch published %q", out.id)
			}
			if !errors.Is(out.err, context.Canceled) {
				t.Fatalf("canceled launch err=%v want context.Canceled", out.err)
			}
			if errors.Is(out.err, wsholder.ErrStopping) {
				t.Fatalf("canceled launch falsely reported ErrStopping: %v", out.err)
			}
			var coreErr *core.Error
			if errors.As(out.err, &coreErr) && coreErr.Code == "unsupported_feature" {
				t.Fatalf("cached retiring generation misreported as unsupported_feature: %v", out.err)
			}
			h.mu.Lock()
			stopping, closed := h.stopping, h.closed
			h.mu.Unlock()
			if stopping || closed {
				t.Fatalf("hub must remain open after ctx cancel: stopping=%v closed=%v", stopping, closed)
			}
		})
	}
}

// TestLaunchRetirementStopAndCloseWhileParked exercises both launch paths
// parked in the paced retry wait: a real StopAllFenced fence and a real
// Close. Both must surface wsholder.ErrStopping (Close cancellation must not
// mask it as context.Canceled) with no Reserve/ShardLaunch issued.
func TestLaunchRetirementStopAndCloseWhileParked(t *testing.T) {
	for _, tc := range []struct {
		name      string
		shardPath bool
		closeHub  bool
	}{
		{name: "LaunchWithClose", shardPath: false, closeHub: true},
		{name: "LaunchWithStop", shardPath: false, closeHub: false},
		{name: "LaunchShardClose", shardPath: true, closeHub: true},
		{name: "LaunchShardStop", shardPath: true, closeHub: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _, wire := launchRetirementCachedSetup(t, tc.shardPath)
			sel, retry := installLaunchRetirementGates(h, false)
			done, out := runLaunchRetirementLaunch(launchRetirementCachedLaunch(h, tc.shardPath))
			joinLaunchRetirementOnCleanup(t, h, sel, retry, done)

			delay, release := retry.nextWait(t)
			if delay != 5*time.Millisecond {
				t.Fatalf("first paced delay=%v want 5ms", delay)
			}
			if tc.closeHub {
				// Synchronous Close cancels the call context, which wakes
				// the paced wait; the closed check must win over ctx.Err().
				h.Close()
				wstestutil.WaitSignal(t, "closed launch joined", done)
				release()
			} else {
				waiting := make(chan struct{})
				var waitOnce sync.Once
				h.admissionWait = func() { waitOnce.Do(func() { close(waiting) }) }
				stopDone := make(chan struct{})
				var stopRelease func()
				var stopResult wsholder.StopAllResult
				var stopReleaseOnce sync.Once
				releaseStop := func() {
					stopReleaseOnce.Do(func() {
						if stopRelease != nil {
							stopRelease()
						}
					})
				}
				// Registered after the generic join cleanup, so it runs
				// first on failure: free the parked launch so the fence
				// can complete, then join and release it.
				t.Cleanup(func() {
					sel.releasePark()
					retry.releaseAll()
					wstestutil.WaitSignal(t, "stop fence joined on cleanup", stopDone)
					releaseStop()
				})
				go func() {
					defer close(stopDone)
					stopResult, stopRelease = h.StopAllFenced()
				}()
				wstestutil.WaitSignal(t, "stop fence waiting on parked launch", waiting)
				release()
				wstestutil.WaitSignal(t, "stopped launch joined", done)
				wstestutil.WaitSignal(t, "stop fence joined", stopDone)
				releaseStop()
				if len(stopResult.Remaining) != 0 {
					t.Fatalf("stop survivors=%+v want none", stopResult.Remaining)
				}
			}
			if out.id != "" {
				t.Fatalf("parked launch published %q despite stop/close", out.id)
			}
			if !errors.Is(out.err, wsholder.ErrStopping) {
				t.Fatalf("stop/close launch err=%v want ErrStopping", out.err)
			}
			if errors.Is(out.err, context.Canceled) {
				t.Fatalf("stop/close launch masked ErrStopping as context.Canceled: %v", out.err)
			}
			if n := wire.count("reserve"); n != 0 {
				t.Fatalf("reserve calls=%d want 0", n)
			}
			if launches, _ := wire.snapshot(); len(launches) != 0 {
				t.Fatalf("shard launches=%+v want none", launches)
			}
		})
	}
}

// TestLaunchRetirementPinnedShardRejectsWithoutRetry preserves the pinned
// standalone-shard contract: draining, dead, and map-mismatched pinned
// instances return *core.ErrHolderDraining with no migration and no retry,
// while a retiring-only pinned generation keeps its ErrStopping rejection.
func TestLaunchRetirementPinnedShardRejectsWithoutRetry(t *testing.T) {
	for _, tc := range []struct {
		name    string
		mutate  func(h *Hub, g *generation, shard *shardInstance) *generation // returns map replacement to restore, if any
		wantErr func(t *testing.T, err error, shard *shardInstance)
	}{
		{
			name: "Draining",
			mutate: func(_ *Hub, _ *generation, shard *shardInstance) *generation {
				shard.draining = true
				return nil
			},
			wantErr: func(t *testing.T, err error, shard *shardInstance) {
				launchRetirementWantDraining(t, err, shard)
			},
		},
		{
			name: "Dead",
			mutate: func(_ *Hub, _ *generation, shard *shardInstance) *generation {
				shard.dead = true
				return nil
			},
			wantErr: func(t *testing.T, err error, shard *shardInstance) {
				launchRetirementWantDraining(t, err, shard)
			},
		},
		{
			name: "MapMismatch",
			mutate: func(h *Hub, g *generation, _ *shardInstance) *generation {
				replacement := &generation{record: g.record}
				h.generations[g.record.ID] = replacement
				return replacement
			},
			wantErr: func(t *testing.T, err error, shard *shardInstance) {
				launchRetirementWantDraining(t, err, shard)
			},
		},
		{
			name: "RetiringOnly",
			mutate: func(_ *Hub, g *generation, _ *shardInstance) *generation {
				g.retiring = true
				return nil
			},
			wantErr: func(t *testing.T, err error, _ *shardInstance) {
				if !errors.Is(err, wsholder.ErrStopping) {
					t.Fatalf("pinned retiring err=%v want ErrStopping", err)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCoreShardFixture(t)
			h := f.h
			g := primeLaunchRetirementManaged(t, h)
			mgr := h.opts.Core
			shard := &shardInstance{key: wsholder.ShardKey{Harness: "agy"}, instanceID: g.record.ID, manager: mgr}
			sel, retry := installLaunchRetirementGates(h, true)
			done, out := runLaunchRetirementLaunch(func() (string, error) {
				return h.launchManaged(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker"}`)}, mgr, "core", shard)
			})
			joinLaunchRetirementOnCleanup(t, h, sel, retry, done)
			wstestutil.WaitSignal(t, "pinned launch parked at selection", sel.entered)

			h.mu.Lock()
			replacement := tc.mutate(h, g, shard)
			h.mu.Unlock()
			sel.releasePark()

			wstestutil.WaitSignal(t, "pinned launch joined", done)
			if out.id != "" {
				t.Fatalf("pinned launch migrated/published %q", out.id)
			}
			tc.wantErr(t, out.err, shard)
			if n := len(sel.snapshot()); n != 1 {
				t.Fatalf("selections=%d want exactly 1 (no retry/migration)", n)
			}
			if n := f.wire.count("reserve"); n != 0 {
				t.Fatalf("reserve calls=%d want 0", n)
			}
			if replacement != nil {
				h.mu.Lock()
				h.generations[g.record.ID] = g
				h.mu.Unlock()
			}
		})
	}
}

func launchRetirementWantDraining(t *testing.T, err error, shard *shardInstance) {
	t.Helper()
	var draining *core.ErrHolderDraining
	if !errors.As(err, &draining) || draining.HolderID != shard.instanceID {
		t.Fatalf("err=%#v want *core.ErrHolderDraining{%s}", err, shard.instanceID)
	}
}

// launchRetirementRequireHub scans a core-required hub over a fresh fixture
// and returns it with its single adopted Core generation.
func launchRetirementRequireHub(t *testing.T, f *coreShardFixture) (*Hub, *generation) {
	t.Helper()
	h := coreRequiredHub(t, f)
	h.Scan()
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, g := range h.generations {
		return h, g
	}
	t.Fatal("scan did not adopt the real Core generation")
	return h, nil
}

// TestLaunchRetirementPreLaunchErrorRecheckRetries drives the distinct
// retryable pre-ShardLaunch error-recheck branch: an exec-role dial fault
// that coincides with induced retirement must retry (paced) instead of
// propagating the fault, while the same fault without retirement fails
// closed after exactly one attempt.
func TestLaunchRetirementPreLaunchErrorRecheckRetries(t *testing.T) {
	sentinel := errors.New("launch retirement exec dial fault")
	spec := wsholder.LaunchSpec{RingBytes: 1024, Session: json.RawMessage(`{"kind":"exec"}`)}
	key := wsholder.ShardKey{Harness: "agy", Slot: "slot"}

	t.Run("TransientRetirementRetries", func(t *testing.T) {
		f := newCoreShardFixture(t)
		h, g := launchRetirementRequireHub(t, f)
		var attempts atomic.Int32
		h.dialRole = func(ctx context.Context, ep core.Endpoint) (*core.Client, error) {
			if attempts.Add(1) == 1 {
				h.mu.Lock()
				g.retiring = true
				h.mu.Unlock()
				return nil, sentinel
			}
			return core.Dial(ctx, ep)
		}
		sel, retry := installLaunchRetirementGates(h, false)
		done, out := runLaunchRetirementLaunch(func() (string, error) {
			return h.CoreShardHost().LaunchShard(spec, key)
		})
		joinLaunchRetirementOnCleanup(t, h, sel, retry, done)

		delay, release := retry.nextWait(t)
		if delay != 5*time.Millisecond {
			t.Fatalf("paced delay after pre-launch fault=%v want 5ms", delay)
		}
		if n := attempts.Load(); n != 1 {
			t.Fatalf("dial attempts at paced wait=%d want 1", n)
		}
		if launches, _ := f.wire.snapshot(); len(launches) != 0 {
			t.Fatalf("shard launches before retry=%+v want none", launches)
		}
		h.mu.Lock()
		g.retiring = false
		h.mu.Unlock()
		release()

		wstestutil.WaitSignal(t, "retried exec launch joined", done)
		if out.err != nil {
			t.Fatalf("exec launch err=%v want success after transient retirement cleared", out.err)
		}
		if n := attempts.Load(); n != 2 {
			t.Fatalf("dial attempts=%d want 2 (one fault, one success)", n)
		}
		if launches, _ := f.wire.snapshot(); len(launches) != 1 {
			t.Fatalf("shard launches=%d want exactly 1", len(launches))
		}
		if got := launchRetirementEntryGeneration(t, h, out.id); got != g {
			t.Fatalf("entry generation=%p want %p", got, g)
		}
		if n := len(sel.snapshot()); n != 2 {
			t.Fatalf("selections=%d want 2", n)
		}
	})

	t.Run("FaultWithoutRetirementFailsClosed", func(t *testing.T) {
		f := newCoreShardFixture(t)
		h, _ := launchRetirementRequireHub(t, f)
		var attempts atomic.Int32
		h.dialRole = func(context.Context, core.Endpoint) (*core.Client, error) {
			attempts.Add(1)
			return nil, sentinel
		}
		sel, retry := installLaunchRetirementGates(h, false)
		done, out := runLaunchRetirementLaunch(func() (string, error) {
			return h.CoreShardHost().LaunchShard(spec, key)
		})
		joinLaunchRetirementOnCleanup(t, h, sel, retry, done)

		wstestutil.WaitSignal(t, "faulted exec launch joined", done)
		if !errors.Is(out.err, sentinel) {
			t.Fatalf("err=%v want the dial fault propagated fail-closed", out.err)
		}
		if n := attempts.Load(); n != 1 {
			t.Fatalf("dial attempts=%d want exactly 1 (no retry)", n)
		}
		if launches, _ := f.wire.snapshot(); len(launches) != 0 {
			t.Fatalf("shard launches=%+v want none", launches)
		}
		if n := len(sel.snapshot()); n != 1 {
			t.Fatalf("selections=%d want exactly 1", n)
		}
	})
}

// TestLaunchRetirementPostRPCRejectionDoesNotRetryShardLaunch flips the
// generation to retiring in the wire hook as the actual ShardLaunch reply is
// written. The post-RPC check must reject without any second ShardLaunch.
func TestLaunchRetirementPostRPCRejectionDoesNotRetryShardLaunch(t *testing.T) {
	f := newCoreShardFixture(t)
	h, g := launchRetirementRequireHub(t, f)
	var once sync.Once
	f.wire.setReply(func(op string, b []byte) ([]byte, error) {
		if op == "shard_launch" {
			once.Do(func() {
				h.mu.Lock()
				g.retiring = true
				h.mu.Unlock()
			})
		}
		return b, nil
	})
	defer f.wire.setReply(nil)

	sel, retry := installLaunchRetirementGates(h, false)
	done, out := runLaunchRetirementLaunch(func() (string, error) {
		return h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{RingBytes: 1024}, wsholder.ShardKey{Harness: "agy", Slot: "postrpc"})
	})
	joinLaunchRetirementOnCleanup(t, h, sel, retry, done)

	wstestutil.WaitSignal(t, "post-RPC launch joined", done)
	if out.id != "" {
		t.Fatalf("post-RPC rejected launch published %q", out.id)
	}
	if !errors.Is(out.err, wsholder.ErrStopping) {
		t.Fatalf("post-RPC err=%v want ErrStopping", out.err)
	}
	if launches, _ := f.wire.snapshot(); len(launches) != 1 {
		t.Fatalf("shard launches=%d want exactly 1 (no post-RPC retry)", len(launches))
	}
	if n := len(sel.snapshot()); n != 1 {
		t.Fatalf("selections=%d want exactly 1", n)
	}
	h.mu.Lock()
	entries := len(h.entries)
	g.retiring = false
	h.mu.Unlock()
	if entries != 0 {
		t.Fatalf("entries=%d want none published for the rejected reservation", entries)
	}
}

// TestLaunchRetirementUnrelatedAlternateDoesNotSuppressPacing is the
// !RequireCoreShards trap case: manager.Ensure keeps returning the cached
// retiring generation while a different live Core sits in h.generations.
// The unrelated alternate must not suppress the paced wait, and selection
// must stay on the manager path (the healed cached generation), not migrate
// to the alternate.
func TestLaunchRetirementUnrelatedAlternateDoesNotSuppressPacing(t *testing.T) {
	f := newCoreShardFixture(t)
	h := f.h
	g1 := primeLaunchRetirementManaged(t, h)

	compat := startCompatCore(t, f, strings.Repeat("b", 32), strings.Repeat("4", 64))
	ep := compat.Endpoint()
	_, portText, err := net.SplitHostPort(ep.Address)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	unsafe := false
	rec2 := core.Record{Schema: 1, ID: ep.ID, PID: os.Getpid(), Port: port, Token: ep.Token, Kind: "core",
		ProtocolVersion: 1, BinaryHash: ep.BinaryHash, StartedAt: time.Now().UTC().Format(time.RFC3339Nano), StartTicks: 1, RestartSafe: &unsafe}
	ctx, cancel := wstestutil.WaitContext(t)
	c2, err := core.Dial(ctx, ep)
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	g2 := h.adopt(rec2, c2)
	if g2 == g1 {
		t.Fatal("alternate adopted as the cached generation")
	}
	h.mu.Lock()
	generations := len(h.generations)
	g1.retiring = true
	h.mu.Unlock()
	if generations != 2 {
		t.Fatalf("generations=%d want cached retiring plus unrelated alternate", generations)
	}

	sel, retry := installLaunchRetirementGates(h, false)
	done, out := runLaunchRetirementLaunch(func() (string, error) {
		return h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{RingBytes: 1024}, wsholder.ShardKey{Harness: "agy", Slot: "alt"})
	})
	joinLaunchRetirementOnCleanup(t, h, sel, retry, done)

	delay, release := retry.nextWait(t)
	if delay != 5*time.Millisecond {
		t.Fatalf("paced delay=%v want 5ms (alternate must not suppress pacing)", delay)
	}
	if gens := sel.snapshot(); len(gens) != 1 || gens[0] != g1 {
		t.Fatalf("selections=%p want the manager-cached retiring generation %p", gens, g1)
	}
	if launches, _ := f.wire.snapshot(); len(launches) != 0 {
		t.Fatalf("shard launches while parked=%+v want none", launches)
	}
	h.mu.Lock()
	entries := len(h.entries)
	for _, e := range h.entries {
		if e.generation == g2 {
			t.Fatal("alternate generation admitted before the fence cleared")
		}
	}
	g1.retiring = false
	h.mu.Unlock()
	if entries != 0 {
		t.Fatalf("entries while parked=%d want 0", entries)
	}
	release()

	wstestutil.WaitSignal(t, "healed launch joined", done)
	if out.err != nil {
		t.Fatalf("launch err=%v", out.err)
	}
	if got := launchRetirementEntryGeneration(t, h, out.id); got != g1 {
		t.Fatalf("entry generation=%p want manager-cached %p, not alternate %p", got, g1, g2)
	}
	if launches, _ := f.wire.snapshot(); len(launches) != 1 {
		t.Fatalf("shard launches=%d want exactly 1 on the cached generation", len(launches))
	}
}
