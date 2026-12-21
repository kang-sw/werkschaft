package holderhub

import (
	"context"
	"errors"
	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

var lrClosedTick = func() chan time.Time { ch := make(chan time.Time); close(ch); return ch }()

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
func lrGates(h *Hub, maxWaits int) *lrGate {
	s := &lrGate{tick: lrClosedTick, maxWaits: maxWaits, cancel: h.cancel}
	h.launchSelected, h.launchRetryAfter = s.add, s.after
	return s
}
func lrParkGate() (*lrGate, func()) {
	s := &lrGate{tick: make(chan time.Time), entered: make(chan struct{})}
	return s, sync.OnceFunc(func() { close(s.tick) })
}

type lrOut struct {
	id  string
	err error
}

func lrRun(fn func() (string, error)) (chan struct{}, *lrOut) {
	done, out := make(chan struct{}), &lrOut{}
	go func() { defer close(done); out.id, out.err = fn() }()
	return done, out
}
func lrCleanup(t *testing.T, h *Hub, release func(), dones ...chan struct{}) {
	t.Cleanup(func() {
		release()
		h.cancel()
		for _, d := range dones {
			wstestutil.WaitSignal(t, "launch joined", d)
		}
	})
}
func lrRetiring(h *Hub, g *generation, v bool) { h.mu.Lock(); g.retiring = v; h.mu.Unlock() }
func lrEntryGen(t *testing.T, h *Hub, id string) *generation {
	t.Helper()
	if e := entryOf(h, id); e != nil {
		return e.generation
	}
	t.Fatalf("no entry for %s", id)
	return nil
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
			return h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{RingBytes: 1024}, wsholder.ShardKey{Harness: "agy", Slot: "cached"})
		}
	}
	return func() (string, error) { return h.LaunchWith(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker"}`)}) }
}
func TestLaunchRetirementLaunchShardHandsOffToExpectedGeneration(t *testing.T) {
	f := newCoreShardFixture(t)
	compat := startCompatCore(t, f, strings.Repeat("b", 32), strings.Repeat("4", 64))
	root, now := t.TempDir(), time.Now().UTC()
	oldRec := writeCompatRecord(t, root, compat, now)
	hm := coreRequiredManager(t, root, f.s.Endpoint().BinaryHash)
	h := New(Options{Core: hm, Legacy: wsholder.New(wsholder.Options{Dir: t.TempDir()}), RequireCoreShards: true})
	t.Cleanup(h.Close)
	ctx, cancel := wstestutil.WaitContext(t)
	oldGen, err := h.ensureCoreShardGeneration(ctx)
	cancel()
	if err != nil || oldGen == nil || oldGen.record.ID != oldRec.ID || oldGen.record.BinaryHash == f.s.Endpoint().BinaryHash {
		t.Fatalf("prime g=%+v err=%v want old compatible %s", oldGen, err, oldRec.ID)
	}
	entered, relCh := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(relCh) })
	gate := &lrGate{selHook: func(n int, _ *generation) {
		if n <= 2 {
			entered <- struct{}{}
			<-relCh
		}
	}}
	h.launchSelected = gate.add // no launchRetryAfter: real production backoff paces the retry
	doneA, outA := lrRun(func() (string, error) {
		return h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{RingBytes: 1024}, wsholder.ShardKey{Harness: "agy", Slot: "a"})
	})
	doneB, outB := lrRun(func() (string, error) {
		return h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{RingBytes: 1024}, wsholder.ShardKey{Harness: "agy", Slot: "b"})
	})
	lrCleanup(t, h, release, doneA, doneB)
	wstestutil.WaitSignal(t, "first parked", entered)
	wstestutil.WaitSignal(t, "second parked", entered)
	if got := gate.selections(); len(got) != 2 || got[0] != oldGen || got[1] != oldGen {
		t.Fatalf("parked selections=%p want two on old %p", got, oldGen)
	}
	lrRetiring(h, oldGen, true)
	writeCompatRecord(t, root, f.s, now.Add(time.Second))
	release()
	wstestutil.WaitSignal(t, "first joined", doneA)
	wstestutil.WaitSignal(t, "second joined", doneB)
	h.mu.Lock()
	var exp *generation
	expN, gens, oldIn := 0, len(h.generations), oldGen.inflight
	for _, c := range h.generations {
		if c.record.BinaryHash == f.s.Endpoint().BinaryHash {
			exp, expN = c, expN+1
		}
	}
	h.mu.Unlock()
	launches, _ := f.wire.snapshot()
	if outA.err != nil || outB.err != nil || outA.id == "" || outB.id == "" || outA.id == outB.id || expN != 1 || exp == nil || exp == oldGen || gens != 2 || oldIn != 0 || lrEntryGen(t, h, outA.id) != exp || lrEntryGen(t, h, outB.id) != exp || len(launches) != 2 || launches[0].CandidateInstanceID == "" || launches[0].CandidateInstanceID == launches[1].CandidateInstanceID || f.launchProcess.Load() != 0 || f.native.Load() != 0 {
		t.Fatalf("expN=%d gens=%d oldIn=%d launches=%+v speculative=%d/%d want single expected gen, 2 distinct, none speculative", expN, gens, oldIn, launches, f.launchProcess.Load(), f.native.Load())
	}
	ctx, cancel = wstestutil.WaitContext(t)
	h.mu.Lock()
	oc := oldGen.clients[harnessRole]
	h.mu.Unlock()
	inv, ierr := oc.ShardInventory(ctx, core.ShardInventoryOptions{})
	cancel()
	if ierr != nil || len(inv.Tenants) != 0 {
		t.Fatalf("old tenants=%+v inv=%v want none", inv.Tenants, ierr)
	}
}
func TestLaunchRetirementLaunchWithRetriesAfterFenceClears(t *testing.T) {
	f := newCoreShardFixture(t)
	h := f.h
	g := lrPrime(t, h)
	selEntered, selRelCh := make(chan struct{}), make(chan struct{})
	releaseSel := sync.OnceFunc(func() { close(selRelCh) })
	gate, releaseTick := lrParkGate()
	gate.selHook = func(n int, _ *generation) {
		if n == 1 {
			selEntered <- struct{}{}
			<-selRelCh
		}
	}
	h.launchSelected, h.launchRetryAfter = gate.add, gate.after
	done, out := lrRun(func() (string, error) { return h.LaunchWith(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker"}`)}) })
	lrCleanup(t, h, func() { releaseSel(); releaseTick() }, done)
	wstestutil.WaitSignal(t, "parked at selection", selEntered)
	lrRetiring(h, g, true)
	releaseSel()
	wstestutil.WaitSignal(t, "retry parked", gate.entered)
	if n := f.wire.count("reserve"); n != 0 {
		t.Fatalf("reserve while retiring=%d want 0", n)
	}
	lrRetiring(h, g, false)
	releaseTick()
	wstestutil.WaitSignal(t, "joined", done)
	if out.err != nil || lrEntryGen(t, h, out.id) != g || f.wire.count("reserve") != 1 || len(gate.selections()) != 2 || !slices.Equal(gate.waits(), []time.Duration{5 * time.Millisecond}) {
		t.Fatalf("id=%q err=%v reserve=%d selections=%d delays=%v want healed entry, 1 reserve, 2 selections, [5ms]", out.id, out.err, f.wire.count("reserve"), len(gate.selections()), gate.waits())
	}
}
func TestLaunchRetirementLaunchWithRejectsStaleMapIdentity(t *testing.T) {
	f := newCoreShardFixture(t)
	h := f.h
	g := lrPrime(t, h)
	replacement := &generation{record: g.record}
	gate := lrGates(h, 1)
	gate.selHook = func(n int, _ *generation) {
		if n == 1 {
			h.mu.Lock()
			h.generations[g.record.ID] = replacement
			h.mu.Unlock()
		}
	}
	id, err := h.LaunchWith(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker"}`)})
	h.mu.Lock()
	staleIn := g.inflight
	h.mu.Unlock()
	got := gate.selections()
	if err != nil || lrEntryGen(t, h, id) != replacement || staleIn != 0 || len(got) != 2 || got[0] != g || got[1] != replacement || !slices.Equal(gate.waits(), []time.Duration{5 * time.Millisecond}) || f.wire.count("reserve") != 1 {
		t.Fatalf("id=%q err=%v staleIn=%d selections=%p delays=%v reserve=%d", id, err, staleIn, got, gate.waits(), f.wire.count("reserve"))
	}
}
func TestLaunchRetirementCachedRetiringClientPacesBothPaths(t *testing.T) {
	for _, tc := range []struct {
		name    string
		shard   bool
		wantSel int
	}{{"LaunchShard", true, 0}, {"LaunchWith", false, 3}} {
		t.Run(tc.name, func(t *testing.T) {
			h, g, wire := lrCached(t, tc.shard)
			h.mu.Lock()
			verified := h.coreGenerationVerifiedLocked(g)
			h.mu.Unlock()
			if tc.shard && !verified {
				t.Fatal("census verification lost on retirement claim")
			}
			gate := lrGates(h, 2) // third wait cancels the hub context
			id, err := lrLaunchFn(h, tc.shard)()
			var ce *core.Error
			launches, _ := wire.snapshot()
			if id != "" || !errors.Is(err, context.Canceled) || errors.Is(err, wsholder.ErrStopping) || (errors.As(err, &ce) && ce.Code == "unsupported_feature") || !slices.Equal(gate.waits(), []time.Duration{5 * time.Millisecond, 10 * time.Millisecond, 20 * time.Millisecond}) || len(gate.selections()) != tc.wantSel || wire.count("reserve") != 0 || len(launches) != 0 {
				t.Fatalf("err=%v delays=%v selections=%d reserve=%d launches=%d want Canceled only, [5 10 20]ms/%d/0/0", err, gate.waits(), len(gate.selections()), wire.count("reserve"), len(launches), tc.wantSel)
			}
		})
	}
}
func TestLaunchRetirementStopAndCloseWhileParked(t *testing.T) {
	for _, tc := range []struct {
		name            string
		shard, closeHub bool
	}{
		{"LaunchWithClose", false, true},
		{"LaunchWithStop", false, false},
		{"LaunchShardClose", true, true},
		{"LaunchShardStop", true, false},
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
			t.Cleanup(func() {
				releaseTick()
				h.cancel()
				wstestutil.WaitSignal(t, "launch joined", done)
				if stopDone != nil {
					wstestutil.WaitSignal(t, "stop joined", stopDone)
					releaseStop()
				}
			})
			wstestutil.WaitSignal(t, "retry parked", gate.entered)
			if tc.closeHub {
				h.Close()
				wstestutil.WaitSignal(t, "closed joined", done)
			} else {
				waiting := make(chan struct{})
				var wOnce sync.Once
				h.admissionWait = func() { wOnce.Do(func() { close(waiting) }) }
				stopDone = make(chan struct{})
				go func() { defer close(stopDone); stopRes, stopRelease = h.StopAllFenced() }()
				wstestutil.WaitSignal(t, "fence waiting", waiting)
				releaseTick()
				wstestutil.WaitSignal(t, "stopped joined", done)
				wstestutil.WaitSignal(t, "stop joined", stopDone)
				releaseStop()
				if len(stopRes.Remaining) != 0 {
					t.Fatalf("survivors=%+v want none", stopRes.Remaining)
				}
			}
			launches, _ := wire.snapshot()
			if out.id != "" || !errors.Is(out.err, wsholder.ErrStopping) || errors.Is(out.err, context.Canceled) || wire.count("reserve") != 0 || len(launches) != 0 || !slices.Equal(gate.waits(), []time.Duration{5 * time.Millisecond}) {
				t.Fatalf("id=%q err=%v reserve=%d launches=%d delays=%v want ErrStopping unmasked, no RPCs, [5ms]", out.id, out.err, wire.count("reserve"), len(launches), gate.waits())
			}
		})
	}
}
func TestLaunchRetirementPinnedShardRejectsWithoutRetry(t *testing.T) {
	for _, tc := range []struct {
		name     string
		mutate   func(h *Hub, g *generation, s *shardInstance) *generation
		draining bool
	}{
		{"Draining", func(_ *Hub, _ *generation, s *shardInstance) *generation { s.draining = true; return nil }, true},
		{"Dead", func(_ *Hub, _ *generation, s *shardInstance) *generation { s.dead = true; return nil }, true},
		{"MapMismatch", func(h *Hub, g *generation, _ *shardInstance) *generation {
			r := &generation{record: g.record}
			h.generations[g.record.ID] = r
			return r
		}, true},
		{"RetiringOnly", func(_ *Hub, g *generation, _ *shardInstance) *generation { g.retiring = true; return nil }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCoreShardFixture(t)
			h := f.h
			g := lrPrime(t, h)
			mgr := h.opts.Core
			shard := &shardInstance{key: wsholder.ShardKey{Harness: "agy"}, instanceID: g.record.ID, manager: mgr}
			gate := lrGates(h, 0)
			gate.selHook = func(n int, _ *generation) {
				if n == 1 {
					h.mu.Lock()
					tc.mutate(h, g, shard)
					h.mu.Unlock()
				}
			}
			id, err := h.launchManaged(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker"}`)}, mgr, "core", shard)
			var de *core.ErrHolderDraining
			errOK := (tc.draining && errors.As(err, &de) && de.HolderID == shard.instanceID) || (!tc.draining && errors.Is(err, wsholder.ErrStopping))
			if id != "" || !errOK || len(gate.selections()) != 1 || len(gate.waits()) != 0 || f.wire.count("reserve") != 0 {
				t.Fatalf("id=%q err=%#v selections=%d waits=%v reserve=%d", id, err, len(gate.selections()), gate.waits(), f.wire.count("reserve"))
			}
			h.mu.Lock()
			h.generations[g.record.ID] = g
			h.mu.Unlock()
		})
	}
}
func TestLaunchRetirementPreLaunchErrorRecheckRetries(t *testing.T) {
	sentinel := errors.New("exec dial fault")
	spec := wsholder.LaunchSpec{RingBytes: 1024, Session: []byte(`{"kind":"exec"}`)}
	key := wsholder.ShardKey{Harness: "agy", Slot: "slot"}
	for _, tc := range []struct {
		name                               string
		transient                          bool
		maxWaits, attempts, launches, sels int
		waits                              []time.Duration
	}{
		{"TransientRetirementRetries", true, 1, 2, 1, 2, []time.Duration{5 * time.Millisecond}},
		{"FaultWithoutRetirementFailsClosed", false, 0, 1, 0, 1, nil},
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
			launches, _ := f.wire.snapshot()
			errOK := (tc.transient && err == nil && lrEntryGen(t, h, id) == g) || (!tc.transient && id == "" && errors.Is(err, sentinel))
			if !errOK || attempts != tc.attempts || len(launches) != tc.launches || len(gate.selections()) != tc.sels || !slices.Equal(gate.waits(), tc.waits) {
				t.Fatalf("id=%q err=%v attempts=%d launches=%d selections=%d waits=%v", id, err, attempts, len(launches), len(gate.selections()), gate.waits())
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
	launches, _ := f.wire.snapshot()
	h.mu.Lock()
	entries := len(h.entries)
	g.retiring = false
	h.mu.Unlock()
	if id != "" || !errors.Is(err, wsholder.ErrStopping) || len(launches) != 1 || len(gate.selections()) != 1 || len(gate.waits()) != 0 || entries != 0 {
		t.Fatalf("id=%q err=%v launches=%d selections=%d waits=%v entries=%d want one launch then reject", id, err, len(launches), len(gate.selections()), gate.waits(), entries)
	}
}
func TestLaunchRetirementUnrelatedAlternateDoesNotSuppressPacing(t *testing.T) {
	f := newCoreShardFixture(t)
	h := f.h
	g1 := lrPrime(t, h)
	compat := startCompatCore(t, f, strings.Repeat("b", 32), strings.Repeat("4", 64))
	rec2 := writeCompatRecord(t, t.TempDir(), compat, time.Now().UTC()) // throwaway root: build record without publishing it
	ctx, cancel := wstestutil.WaitContext(t)
	c2, err := core.Dial(ctx, compat.Endpoint())
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	g2 := h.adopt(rec2, c2)
	lrRetiring(h, g1, true)
	gate := lrGates(h, 1)
	var atSel []*generation
	var atEntryG2 bool
	atLaunches := 0
	gate.waitHook = func(n int) {
		if n != 1 {
			return
		}
		atSel = gate.selections()
		ls, _ := f.wire.snapshot()
		atLaunches = len(ls)
		h.mu.Lock()
		for _, e := range h.entries {
			atEntryG2 = atEntryG2 || e.generation == g2
		}
		g1.retiring = false
		h.mu.Unlock()
	}
	id, err := h.CoreShardHost().LaunchShard(wsholder.LaunchSpec{RingBytes: 1024}, wsholder.ShardKey{Harness: "agy", Slot: "alt"})
	launches, _ := f.wire.snapshot()
	if err != nil || lrEntryGen(t, h, id) != g1 || g2 == g1 || len(atSel) != 1 || atSel[0] != g1 || atEntryG2 || atLaunches != 0 || !slices.Equal(gate.waits(), []time.Duration{5 * time.Millisecond}) || len(launches) != 1 {
		t.Fatalf("id=%q err=%v selections=%p entryG2=%v atLaunches=%d delays=%v launches=%d", id, err, atSel, atEntryG2, atLaunches, gate.waits(), len(launches))
	}
}
