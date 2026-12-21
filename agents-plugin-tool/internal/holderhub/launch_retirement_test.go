package holderhub

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

var lrWorker = wsholder.LaunchSpec{Session: []byte(`{"kind":"worker"}`)}

func lrClosedTick() chan time.Time {
	ch := make(chan time.Time)
	close(ch)
	return ch
}

// lrGate records launch selections and paced retry waits. Hooks run after
// recording, with no gate lock held, so they may lock Hub.mu or park on a
// channel. Synchronous gates return a pre-closed tick. Park gates return a
// tick released by the returned OnceFunc and close entered on the first
// wait. A wait beyond maxWaits invokes cancel, which tests use as a hang
// guard instead of leaving a parked goroutine behind.
type lrGate struct {
	mu       sync.Mutex
	gens     []*generation
	delays   []time.Duration
	tick     chan time.Time
	entered  chan struct{}
	once     sync.Once
	selHook  func(n int, g *generation)
	waitHook func(n int)
	maxWaits int
	cancel   func()
}

func (s *lrGate) add(g *generation) {
	s.mu.Lock()
	s.gens = append(s.gens, g)
	n := len(s.gens)
	s.mu.Unlock()
	if s.selHook != nil {
		s.selHook(n, g)
	}
}

func (s *lrGate) after(d time.Duration) <-chan time.Time {
	s.mu.Lock()
	s.delays = append(s.delays, d)
	n := len(s.delays)
	s.mu.Unlock()
	if s.entered != nil {
		s.once.Do(func() { close(s.entered) })
	}
	if s.waitHook != nil {
		s.waitHook(n)
	}
	if s.cancel != nil && n > s.maxWaits {
		s.cancel()
	}
	return s.tick
}

func (s *lrGate) selections() []*generation {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*generation(nil), s.gens...)
}

func (s *lrGate) waits() []time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]time.Duration(nil), s.delays...)
}

// lrGates installs synchronous selection and retry seams on h.
func lrGates(h *Hub, maxWaits int) *lrGate {
	s := &lrGate{tick: lrClosedTick(), maxWaits: maxWaits, cancel: h.cancel}
	h.launchSelected = s.add
	h.launchRetryAfter = s.after
	return s
}

// lrParkGate returns a gate whose ticks stay parked until the returned
// release func is called.
func lrParkGate() (*lrGate, func()) {
	s := &lrGate{tick: make(chan time.Time), entered: make(chan struct{})}
	return s, sync.OnceFunc(func() { close(s.tick) })
}

type lrOut struct {
	id  string
	err error
}

func lrRun(fn func() (string, error)) (chan struct{}, *lrOut) {
	done := make(chan struct{})
	out := &lrOut{}
	go func() {
		defer close(done)
		out.id, out.err = fn()
	}()
	return done, out
}

// lrCleanup releases the parked work, cancels the hub context, and joins
// every launched goroutine. Register it right after launching, before any
// wait or assertion, so a failing check cannot strand a goroutine.
func lrCleanup(t *testing.T, h *Hub, release func(), dones ...chan struct{}) {
	t.Cleanup(func() {
		if release != nil {
			release()
		}
		if h.cancel != nil {
			h.cancel()
		}
		for _, done := range dones {
			wstestutil.WaitSignal(t, "launch joined", done)
		}
	})
}

func lrRetiring(h *Hub, g *generation, v bool) {
	h.mu.Lock()
	g.retiring = v
	h.mu.Unlock()
}

func lrEntryGen(t *testing.T, h *Hub, id string) *generation {
	t.Helper()
	e := entryOf(h, id)
	if e == nil {
		t.Fatalf("no entry for %s", id)
	}
	return e.generation
}

func lrPrime(t *testing.T, h *Hub) *generation {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	g, err := h.ensure(ctx)
	if err != nil || g == nil {
		t.Fatalf("prime ensure g=%+v err=%v", g, err)
	}
	return g
}

func lrRequireHub(t *testing.T, f *coreShardFixture) (*Hub, *generation) {
	t.Helper()
	h := coreRequiredHub(t, f)
	h.Scan()
	h.mu.Lock()
	g := h.generations[f.s.Endpoint().ID]
	h.mu.Unlock()
	if g == nil {
		t.Fatal("scan adopted no generation")
	}
	return h, g
}

// lrCached primes a manager-cached generation and claims its retirement.
func lrCached(t *testing.T, shardPath bool) (*Hub, *generation, *coreShardWire) {
	t.Helper()
	f := newCoreShardFixture(t)
	h := f.h
	if shardPath {
		h = coreRequiredHub(t, f)
	}
	g := lrPrime(t, h)
	lrRetiring(h, g, true)
	return h, g, f.wire
}

func lrLaunchFn(h *Hub, shardPath bool) func() (string, error) {
	if shardPath {
		return func() (string, error) {
			return h.CoreShardHost().LaunchShard(
				wsholder.LaunchSpec{RingBytes: 1024},
				wsholder.ShardKey{Harness: "agy", Slot: "cached"},
			)
		}
	}
	return func() (string, error) {
		return h.LaunchWith(lrWorker)
	}
}

func TestLaunchRetirementLaunchShardHandsOffToExpectedGeneration(t *testing.T) {
	f := newCoreShardFixture(t)
	compat := startCompatCore(t, f, strings.Repeat("b", 32), strings.Repeat("4", 64))
	root := t.TempDir()
	now := time.Now().UTC()
	oldRec := writeCompatRecord(t, root, compat, now)
	hm := coreRequiredManager(t, root, f.s.Endpoint().BinaryHash)
	h := New(Options{
		Core:              hm,
		Legacy:            wsholder.New(wsholder.Options{Dir: t.TempDir()}),
		RequireCoreShards: true,
	})
	t.Cleanup(h.Close)

	ctx, cancel := wstestutil.WaitContext(t)
	oldGen, err := h.ensureCoreShardGeneration(ctx)
	cancel()
	if err != nil || oldGen == nil || oldGen.record.ID != oldRec.ID {
		t.Fatalf("prime selection g=%+v err=%v want old %s", oldGen, err, oldRec.ID)
	}
	if oldGen.record.BinaryHash == f.s.Endpoint().BinaryHash {
		t.Fatal("prime unexpectedly selected the expected hash")
	}

	// Park the first two selections. The entered channel is buffered so a
	// parked hook can always report even if the test failed before reading.
	// No launchRetryAfter is installed: the retry paces on the real
	// production backoff timer.
	entered := make(chan struct{}, 2)
	relCh := make(chan struct{})
	release := sync.OnceFunc(func() { close(relCh) })
	gate := &lrGate{selHook: func(n int, _ *generation) {
		if n <= 2 {
			entered <- struct{}{}
			<-relCh
		}
	}}
	h.launchSelected = gate.add

	doneA, outA := lrRun(func() (string, error) {
		return h.CoreShardHost().LaunchShard(
			wsholder.LaunchSpec{RingBytes: 1024},
			wsholder.ShardKey{Harness: "agy", Slot: "a"},
		)
	})
	doneB, outB := lrRun(func() (string, error) {
		return h.CoreShardHost().LaunchShard(
			wsholder.LaunchSpec{RingBytes: 1024},
			wsholder.ShardKey{Harness: "agy", Slot: "b"},
		)
	})
	lrCleanup(t, h, release, doneA, doneB)

	wstestutil.WaitSignal(t, "first launch parked at selection", entered)
	wstestutil.WaitSignal(t, "second launch parked at selection", entered)
	if got := gate.selections(); len(got) != 2 || got[0] != oldGen || got[1] != oldGen {
		t.Fatalf("parked selections=%p want two on old compatible generation %p", got, oldGen)
	}

	lrRetiring(h, oldGen, true)
	writeCompatRecord(t, root, f.s, now.Add(time.Second))
	release()

	wstestutil.WaitSignal(t, "first handed-off launch joined", doneA)
	wstestutil.WaitSignal(t, "second handed-off launch joined", doneB)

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
			expected = cand
			expectedCount++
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
	if got := lrEntryGen(t, h, outA.id); got != expected {
		t.Fatalf("first entry generation=%p want expected %p", got, expected)
	}
	if got := lrEntryGen(t, h, outB.id); got != expected {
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

	// The old generation's own inventory must show no tenant: neither
	// handed-off call was admitted onto the retiring generation.
	ctx, cancel = wstestutil.WaitContext(t)
	h.mu.Lock()
	oldClient := oldGen.clients[harnessRole]
	h.mu.Unlock()
	if oldClient == nil {
		t.Fatal("old generation harness client missing")
	}
	inv, invErr := oldClient.ShardInventory(ctx, core.ShardInventoryOptions{})
	cancel()
	if invErr != nil {
		t.Fatalf("old generation inventory err=%v", invErr)
	}
	if len(inv.Tenants) != 0 {
		t.Fatalf("old generation tenants=%+v want none", inv.Tenants)
	}
}

func TestLaunchRetirementLaunchWithRetriesAfterFenceClears(t *testing.T) {
	f := newCoreShardFixture(t)
	h := f.h
	g := lrPrime(t, h)
	if g != f.g {
		t.Fatalf("primed generation=%p want fixture generation %p", g, f.g)
	}

	// Park the first selection so retirement can be claimed after selection
	// but before admission. Buffered so the hook never blocks on the send.
	selEntered := make(chan struct{}, 1)
	selRelCh := make(chan struct{})
	releaseSel := sync.OnceFunc(func() { close(selRelCh) })
	gate, releaseTick := lrParkGate()
	gate.selHook = func(n int, _ *generation) {
		if n == 1 {
			selEntered <- struct{}{}
			<-selRelCh
		}
	}
	h.launchSelected = gate.add
	h.launchRetryAfter = gate.after

	done, out := lrRun(func() (string, error) { return h.LaunchWith(lrWorker) })
	lrCleanup(t, h, func() {
		releaseSel()
		releaseTick()
	}, done)

	wstestutil.WaitSignal(t, "launch parked at selection", selEntered)
	if got := gate.selections(); len(got) != 1 || got[0] != g {
		t.Fatalf("parked selections=%p want [%p]", got, g)
	}

	lrRetiring(h, g, true)
	releaseSel()

	wstestutil.WaitSignal(t, "retry wait parked", gate.entered)
	if got := gate.waits(); !slices.Equal(got, []time.Duration{5 * time.Millisecond}) {
		t.Fatalf("first paced delay=%v want [5ms]", got)
	}
	if n := f.wire.count("reserve"); n != 0 {
		t.Fatalf("reserve calls while retiring=%d want 0", n)
	}

	lrRetiring(h, g, false)
	releaseTick()

	wstestutil.WaitSignal(t, "retried launch joined", done)
	if out.err != nil {
		t.Fatalf("retried launch err=%v", out.err)
	}
	if got := lrEntryGen(t, h, out.id); got != g {
		t.Fatalf("entry generation=%p want %p", got, g)
	}
	if n := f.wire.count("reserve"); n != 1 {
		t.Fatalf("reserve calls=%d want exactly 1 after fence cleared", n)
	}
	if got := gate.selections(); len(got) != 2 || got[0] != g || got[1] != g {
		t.Fatalf("selections=%p want two selections of the healed generation", got)
	}
}

func TestLaunchRetirementLaunchWithRejectsStaleMapIdentity(t *testing.T) {
	f := newCoreShardFixture(t)
	h := f.h
	g := lrPrime(t, h)
	replacement := &generation{record: g.record}

	// Swap the map identity synchronously at selection, before admission.
	gate := lrGates(h, 1)
	gate.selHook = func(n int, _ *generation) {
		if n == 1 {
			h.mu.Lock()
			h.generations[g.record.ID] = replacement
			h.mu.Unlock()
		}
	}

	id, err := h.LaunchWith(lrWorker)
	if err != nil {
		t.Fatalf("reselected launch err=%v", err)
	}
	if got := lrEntryGen(t, h, id); got != replacement {
		t.Fatalf("entry generation=%p want replacement %p (stale %p)", got, replacement, g)
	}
	if got := gate.selections(); len(got) != 2 || got[0] != g || got[1] != replacement {
		t.Fatalf("selections=%p want [stale replacement] %p/%p", got, g, replacement)
	}
	if got := gate.waits(); !slices.Equal(got, []time.Duration{5 * time.Millisecond}) {
		t.Fatalf("first paced delay=%v want [5ms]", got)
	}
	if n := f.wire.count("reserve"); n != 1 {
		t.Fatalf("reserve calls=%d want exactly 1", n)
	}

	h.mu.Lock()
	staleInflight := g.inflight
	h.mu.Unlock()
	if staleInflight != 0 {
		t.Fatalf("stale generation admitted inflight=%d", staleInflight)
	}
}

func TestLaunchRetirementCachedRetiringClientPacesBothPaths(t *testing.T) {
	for _, tc := range []struct {
		name    string
		shard   bool
		wantSel int
	}{
		// LaunchWith selects the cached generation every iteration (3
		// iterations reach the third wait); LaunchShard's ensure signals
		// retirement before selection, so it never reaches the seam.
		{name: "LaunchShard", shard: true, wantSel: 0},
		{name: "LaunchWith", shard: false, wantSel: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, g, wire := lrCached(t, tc.shard)

			if tc.shard {
				// Claiming retirement must not clear the census proof;
				// selection still excludes the generation via the fence.
				h.mu.Lock()
				verified := h.coreGenerationVerifiedLocked(g)
				h.mu.Unlock()
				if !verified {
					t.Fatal("census verification lost when retirement was claimed on the cached generation")
				}
			}

			// The third wait cancels the hub context: the launch is then
			// parked in waitLaunchRetry and must exit with ctx.Err().
			gate := lrGates(h, 2)
			id, err := lrLaunchFn(h, tc.shard)()

			if id != "" {
				t.Fatalf("canceled launch published %q", id)
			}
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled launch err=%v want context.Canceled", err)
			}
			if errors.Is(err, wsholder.ErrStopping) {
				t.Fatalf("canceled launch falsely reported ErrStopping: %v", err)
			}
			var coreErr *core.Error
			if errors.As(err, &coreErr) && coreErr.Code == "unsupported_feature" {
				t.Fatalf("cached retiring generation misreported as unsupported_feature: %v", err)
			}
			if got := gate.waits(); !slices.Equal(got, []time.Duration{5 * time.Millisecond, 10 * time.Millisecond, 20 * time.Millisecond}) {
				t.Fatalf("paced delays=%v want [5ms 10ms 20ms]", got)
			}
			if n := len(gate.selections()); n != tc.wantSel {
				t.Fatalf("selections=%d want %d (paced, not spinning)", n, tc.wantSel)
			}
			if n := wire.count("reserve"); n != 0 {
				t.Fatalf("reserve calls during paced waits=%d want 0", n)
			}
			if launches, _ := wire.snapshot(); len(launches) != 0 {
				t.Fatalf("shard launches during paced waits=%+v want none", launches)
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

func TestLaunchRetirementStopAndCloseWhileParked(t *testing.T) {
	for _, tc := range []struct {
		name            string
		shard, closeHub bool
	}{
		{name: "LaunchWithClose", shard: false, closeHub: true},
		{name: "LaunchWithStop", shard: false, closeHub: false},
		{name: "LaunchShardClose", shard: true, closeHub: true},
		{name: "LaunchShardStop", shard: true, closeHub: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _, wire := lrCached(t, tc.shard)
			gate, releaseTick := lrParkGate()
			h.launchRetryAfter = gate.after

			done, out := lrRun(lrLaunchFn(h, tc.shard))

			var stopDone chan struct{}
			var stopRes wsholder.StopAllResult
			var stopRelease func() = func() {}
			releaseStop := sync.OnceFunc(func() { stopRelease() })

			// Registered before any wait: releasing the tick and cancelling
			// lets the parked launch finish, which in turn lets a fence in
			// flight drain and return.
			t.Cleanup(func() {
				releaseTick()
				if h.cancel != nil {
					h.cancel()
				}
				wstestutil.WaitSignal(t, "launch joined", done)
				if stopDone != nil {
					wstestutil.WaitSignal(t, "stop joined", stopDone)
					releaseStop()
				}
			})

			wstestutil.WaitSignal(t, "retry wait parked", gate.entered)
			if got := gate.waits(); !slices.Equal(got, []time.Duration{5 * time.Millisecond}) {
				t.Fatalf("first paced delay=%v want [5ms]", got)
			}

			if tc.closeHub {
				// Close cancels the call context, waking the parked wait;
				// the closed check must win over ctx.Err().
				h.Close()
				wstestutil.WaitSignal(t, "closed launch joined", done)
			} else {
				waiting := make(chan struct{})
				var waitOnce sync.Once
				h.admissionWait = func() { waitOnce.Do(func() { close(waiting) }) }

				stopDone = make(chan struct{})
				go func() {
					defer close(stopDone)
					stopRes, stopRelease = h.StopAllFenced()
				}()

				// The fence parks in waitAdmissionsLocked only after
				// setting stopping; releasing the tick then lets the
				// launch surface ErrStopping and the fence complete.
				wstestutil.WaitSignal(t, "stop fence waiting on parked launch", waiting)
				releaseTick()
				wstestutil.WaitSignal(t, "stopped launch joined", done)
				wstestutil.WaitSignal(t, "stop fence joined", stopDone)
				releaseStop()
				if len(stopRes.Remaining) != 0 {
					t.Fatalf("stop survivors=%+v want none", stopRes.Remaining)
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

func TestLaunchRetirementPinnedShardRejectsWithoutRetry(t *testing.T) {
	for _, tc := range []struct {
		name     string
		mutate   func(h *Hub, g *generation, s *shardInstance)
		draining bool
	}{
		{name: "Draining", mutate: func(_ *Hub, _ *generation, s *shardInstance) { s.draining = true }, draining: true},
		{name: "Dead", mutate: func(_ *Hub, _ *generation, s *shardInstance) { s.dead = true }, draining: true},
		{name: "MapMismatch", mutate: func(h *Hub, g *generation, _ *shardInstance) {
			h.generations[g.record.ID] = &generation{record: g.record}
		}, draining: true},
		{name: "RetiringOnly", mutate: func(_ *Hub, g *generation, _ *shardInstance) { g.retiring = true }, draining: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCoreShardFixture(t)
			h := f.h
			g := lrPrime(t, h)
			mgr := h.opts.Core
			shard := &shardInstance{
				key:        wsholder.ShardKey{Harness: "agy"},
				instanceID: g.record.ID,
				manager:    mgr,
			}

			// Apply the mutation synchronously at selection, exactly in
			// the gap between selection and admission.
			gate := lrGates(h, 0)
			gate.selHook = func(n int, _ *generation) {
				if n == 1 {
					h.mu.Lock()
					tc.mutate(h, g, shard)
					h.mu.Unlock()
				}
			}

			id, err := h.launchManaged(lrWorker, mgr, "core", shard)
			if id != "" {
				t.Fatalf("pinned launch migrated/published %q", id)
			}
			if tc.draining {
				var draining *core.ErrHolderDraining
				if !errors.As(err, &draining) || draining.HolderID != shard.instanceID {
					t.Fatalf("err=%#v want *core.ErrHolderDraining{%s}", err, shard.instanceID)
				}
			} else if !errors.Is(err, wsholder.ErrStopping) {
				t.Fatalf("pinned retiring err=%v want ErrStopping", err)
			}
			if n := len(gate.selections()); n != 1 {
				t.Fatalf("selections=%d want exactly 1 (no retry/migration)", n)
			}
			if got := gate.waits(); len(got) != 0 {
				t.Fatalf("paced waits=%v want none", got)
			}
			if n := f.wire.count("reserve"); n != 0 {
				t.Fatalf("reserve calls=%d want 0", n)
			}

			// Restore the original map identity after any map-swap case.
			h.mu.Lock()
			h.generations[g.record.ID] = g
			h.mu.Unlock()
		})
	}
}

func TestLaunchRetirementPreLaunchErrorRecheckRetries(t *testing.T) {
	sentinel := errors.New("launch retirement exec dial fault")
	spec := wsholder.LaunchSpec{RingBytes: 1024, Session: []byte(`{"kind":"exec"}`)}
	key := wsholder.ShardKey{Harness: "agy", Slot: "slot"}

	for _, tc := range []struct {
		name                               string
		transient                          bool
		maxWaits, attempts, launches, sels int
		waits                              []time.Duration
	}{
		{name: "TransientRetirementRetries", transient: true, maxWaits: 1, attempts: 2, launches: 1, sels: 2, waits: []time.Duration{5 * time.Millisecond}},
		{name: "FaultWithoutRetirementFailsClosed", transient: false, maxWaits: 0, attempts: 1, launches: 0, sels: 1, waits: nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCoreShardFixture(t)
			h, g := lrRequireHub(t, f)

			attempts := 0
			h.dialRole = func(ctx context.Context, ep core.Endpoint) (*core.Client, error) {
				attempts++
				if tc.transient && attempts > 1 {
					return core.Dial(ctx, ep)
				}
				if tc.transient {
					lrRetiring(h, g, true)
				}
				return nil, sentinel
			}

			gate := lrGates(h, tc.maxWaits)
			gate.waitHook = func(n int) {
				if tc.transient && n == 1 {
					lrRetiring(h, g, false)
				}
			}

			id, err := h.CoreShardHost().LaunchShard(spec, key)

			if tc.transient {
				if err != nil {
					t.Fatalf("exec launch err=%v want success after transient retirement cleared", err)
				}
				if got := lrEntryGen(t, h, id); got != g {
					t.Fatalf("entry generation=%p want %p", got, g)
				}
			} else if id != "" || !errors.Is(err, sentinel) {
				t.Fatalf("id=%q err=%v want the dial fault propagated fail-closed", id, err)
			}

			if attempts != tc.attempts {
				t.Fatalf("dial attempts=%d want %d", attempts, tc.attempts)
			}
			if launches, _ := f.wire.snapshot(); len(launches) != tc.launches {
				t.Fatalf("shard launches=%d want %d", len(launches), tc.launches)
			}
			if n := len(gate.selections()); n != tc.sels {
				t.Fatalf("selections=%d want %d", n, tc.sels)
			}
			if got := gate.waits(); !slices.Equal(got, tc.waits) {
				t.Fatalf("paced waits=%v want %v", got, tc.waits)
			}
		})
	}
}

func TestLaunchRetirementPostRPCRejectionDoesNotRetryShardLaunch(t *testing.T) {
	f := newCoreShardFixture(t)
	h, g := lrRequireHub(t, f)

	var once sync.Once
	f.wire.setReply(func(op string, b []byte) ([]byte, error) {
		if op == "shard_launch" {
			once.Do(func() { lrRetiring(h, g, true) })
		}
		return b, nil
	})
	defer f.wire.setReply(nil)

	gate := lrGates(h, 0)
	id, err := h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{RingBytes: 1024}, wsholder.ShardKey{Harness: "agy", Slot: "postrpc"})

	if id != "" {
		t.Fatalf("post-RPC rejected launch published %q", id)
	}
	if !errors.Is(err, wsholder.ErrStopping) {
		t.Fatalf("post-RPC err=%v want ErrStopping", err)
	}
	if launches, _ := f.wire.snapshot(); len(launches) != 1 {
		t.Fatalf("shard launches=%d want exactly 1 (no post-RPC retry)", len(launches))
	}
	if n := len(gate.selections()); n != 1 {
		t.Fatalf("selections=%d want exactly 1", n)
	}
	if got := gate.waits(); len(got) != 0 {
		t.Fatalf("paced waits=%v want none", got)
	}

	h.mu.Lock()
	entries := len(h.entries)
	g.retiring = false
	h.mu.Unlock()
	if entries != 0 {
		t.Fatalf("entries=%d want none published for the rejected reservation", entries)
	}
}

func TestLaunchRetirementUnrelatedAlternateDoesNotSuppressPacing(t *testing.T) {
	f := newCoreShardFixture(t)
	h := f.h
	g1 := lrPrime(t, h)

	compat := startCompatCore(t, f, strings.Repeat("b", 32), strings.Repeat("4", 64))
	// A throwaway root builds the record without publishing it to the
	// fixture manager root, so discovery cannot select the alternate.
	rec2 := writeCompatRecord(t, t.TempDir(), compat, time.Now().UTC())

	ctx, cancel := wstestutil.WaitContext(t)
	c2, err := core.Dial(ctx, compat.Endpoint())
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

	// Capture the causal facts at the first paced wait, then clear the
	// fence from inside the wait (synchronous launch).
	gate := lrGates(h, 1)
	var atSel []*generation
	atEntryOnG2 := false
	atLaunches := -1
	gate.waitHook = func(n int) {
		if n != 1 {
			return
		}
		atSel = gate.selections()
		ls, _ := f.wire.snapshot()
		atLaunches = len(ls)
		h.mu.Lock()
		for _, e := range h.entries {
			if e.generation == g2 {
				atEntryOnG2 = true
			}
		}
		g1.retiring = false
		h.mu.Unlock()
	}

	id, err := h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{RingBytes: 1024}, wsholder.ShardKey{Harness: "agy", Slot: "alt"})
	if err != nil {
		t.Fatalf("launch err=%v", err)
	}
	if got := lrEntryGen(t, h, id); got != g1 {
		t.Fatalf("entry generation=%p want manager-cached %p, not alternate %p", got, g1, g2)
	}
	if len(atSel) != 1 || atSel[0] != g1 {
		t.Fatalf("selections at first wait=%p want the manager-cached retiring generation %p", atSel, g1)
	}
	if atEntryOnG2 || atLaunches != 0 {
		t.Fatalf("alternate admitted before fence cleared: entryOnG2=%v launches=%d want false/0", atEntryOnG2, atLaunches)
	}
	if got := gate.waits(); !slices.Equal(got, []time.Duration{5 * time.Millisecond}) {
		t.Fatalf("paced delay=%v want [5ms] (alternate must not suppress pacing)", got)
	}
	if launches, _ := f.wire.snapshot(); len(launches) != 1 {
		t.Fatalf("shard launches=%d want exactly 1 on the cached generation", len(launches))
	}
}
