package wsagent

import (
	"context"
	"sync"
	"testing"
	"time"
)

// gateRig is a Runner shell with hand-driven conversations: the gate's
// behavior with no loop, so every interleaving is spelled out.
type gateRig struct {
	t *testing.T
	r *Runner
	g *turnGate
}

func newGateRig(t *testing.T) *gateRig {
	t.Helper()
	r := &Runner{convs: map[string]*conv{}}
	return &gateRig{t: t, r: r, g: r.turnGate()}
}

func (rig *gateRig) conv(id, harness string, lead bool) *conv {
	c := &conv{r: rig.r, slotC: make(chan struct{}, 1), inboxC: make(chan struct{}, 1)}
	c.rec.ReplyID, c.rec.Backend, c.rec.Lead = id, harness, lead
	c.slot.harness, c.slot.lead = harness, lead
	rig.r.mu.Lock()
	rig.r.convs[id] = c
	rig.r.mu.Unlock()
	return c
}

// run is a turn that starts: the loop syncs it live, counted.
func (rig *gateRig) run(c *conv, capHint int) { rig.g.sync(c, true, capHint, 0) }

// end is the turn's end as the loop syncs it.
func (rig *gateRig) end(c *conv) { rig.g.sync(c, false, -1, 0) }

func (rig *gateRig) active(h string) int { return rig.g.active(h) }

// granted reports a grant to c's queued admission; the loop was nudged for
// it, as for any move of the queue.
func (rig *gateRig) granted(c *conv) bool {
	rig.t.Helper()
	select {
	case <-c.slotC:
	default:
	}
	rig.g.mu.Lock()
	defer rig.g.mu.Unlock()
	w := c.slot.pending
	return w != nil && w.state == waiterGranted
}

func shortReacquire(t *testing.T, d time.Duration) {
	t.Helper()
	old := turnReacquireWait
	turnReacquireWait = d
	t.Cleanup(func() { turnReacquireWait = old })
}

func TestTurnGateCountsPerHarnessAndAdmitsWorkersInFIFOOrder(t *testing.T) {
	rig := newGateRig(t)
	a, b, c := rig.conv("a", "agy", false), rig.conv("b", "agy", false), rig.conv("c", "agy", false)
	other := rig.conv("o", "claude", false)
	if !rig.g.admit(a, 1) {
		t.Fatal("first worker under the cap must be admitted")
	}
	rig.run(a, 1)
	if rig.g.admit(b, 1) || rig.g.admit(c, 1) {
		t.Fatal("workers over the cap must queue")
	}
	if got := rig.g.position(b); got != 1 {
		t.Fatalf("b position = %d, want 1", got)
	}
	if got := rig.g.position(c); got != 2 {
		t.Fatalf("c position = %d, want 2", got)
	}
	// Another harness counts apart.
	if !rig.g.admit(other, 1) {
		t.Fatal("another harness must not share the count")
	}
	rig.end(a)
	if !rig.granted(b) {
		t.Fatal("the head must be woken once a slot frees")
	}
	if rig.g.position(c) != 1 {
		t.Fatalf("c position after head grant = %d, want 1", rig.g.position(c))
	}
	// A later arrival cannot pass the queue even while the grant is untaken.
	d := rig.conv("d", "agy", false)
	if rig.g.admit(d, 1) {
		t.Fatal("a new worker passed the queue")
	}
	if !rig.g.admit(b, 1) {
		t.Fatal("the granted head must take its grant")
	}
	rig.run(b, 1)
	rig.end(b)
	if !rig.granted(c) || !rig.g.admit(c, 1) {
		t.Fatal("c is next")
	}
	if rig.active("agy") != 1 {
		t.Fatalf("active = %d, want 1 (c's reservation)", rig.active("agy"))
	}
}

func TestTurnGateHeadCapGovernsTailAndTailUsesItsOwnCapAfterwards(t *testing.T) {
	rig := newGateRig(t)
	a1, a2 := rig.conv("a1", "agy", false), rig.conv("a2", "agy", false)
	low, high := rig.conv("low", "agy", false), rig.conv("high", "agy", false)
	for _, c := range []*conv{a1, a2} {
		if !rig.g.admit(c, 3) {
			t.Fatal("running workers admit")
		}
		rig.run(c, 3)
	}
	// Count is 2. The lower-cap worker (2) heads the queue; the higher-cap
	// one (3) would pass its own cap but not the head.
	if rig.g.admit(low, 2) || rig.g.admit(high, 3) {
		t.Fatal("both must queue")
	}
	if rig.g.position(high) != 2 {
		t.Fatalf("tail position = %d", rig.g.position(high))
	}
	rig.end(a1)
	// Count is 1: the head (cap 2) is admitted (2), then the tail is checked
	// against its own cap 3 with the updated count and admitted too.
	if !rig.granted(low) || !rig.granted(high) {
		t.Fatal("both must be granted in order")
	}
	if rig.active("agy") != 3 {
		t.Fatalf("active = %d, want 3", rig.active("agy"))
	}
	// A head whose cap is exhausted holds the tail even though the tail's
	// cap has room.
	rig2 := newGateRig(t)
	x1, x2, head, tail := rig2.conv("x1", "agy", false), rig2.conv("x2", "agy", false), rig2.conv("h", "agy", false), rig2.conv("t", "agy", false)
	for _, c := range []*conv{x1, x2} {
		rig2.g.admit(c, 5)
		rig2.run(c, 5)
	}
	if rig2.g.admit(head, 2) || rig2.g.admit(tail, 5) {
		t.Fatal("both queue")
	}
	if rig2.granted(tail) || rig2.g.position(tail) != 2 {
		t.Fatal("the tail bypassed the head")
	}
}

func TestTurnGateCapZeroAdmitsWhileFiniteCapWaits(t *testing.T) {
	rig := newGateRig(t)
	a, b, free := rig.conv("a", "agy", false), rig.conv("b", "agy", false), rig.conv("free", "agy", false)
	rig.g.admit(a, 1)
	rig.run(a, 1)
	if rig.g.admit(b, 1) {
		t.Fatal("b must wait")
	}
	if !rig.g.admit(free, 0) {
		t.Fatal("a cap-0 request must enter while a finite-cap worker waits")
	}
	rig.run(free, 0)
	// Its turn still counts toward the finite caps.
	if rig.active("agy") != 2 {
		t.Fatalf("active = %d, want 2", rig.active("agy"))
	}
	rig.end(a)
	if rig.granted(b) {
		t.Fatal("b must keep waiting: the unlimited turn still counts")
	}
	rig.end(free)
	if !rig.granted(b) {
		t.Fatal("b is granted once the count drops")
	}
}

func TestTurnGateLeadTurnsCountButNeverWait(t *testing.T) {
	rig := newGateRig(t)
	lead, w := rig.conv("lead", "agy", true), rig.conv("w", "agy", false)
	rig.g.admit(w, 1)
	rig.run(w, 1)
	if !rig.g.admit(lead, 1) {
		t.Fatal("a hosted lead is never held back")
	}
	rig.run(lead, 1)
	if rig.active("agy") != 2 {
		t.Fatalf("active = %d, want 2 (the lead counts over the cap)", rig.active("agy"))
	}
	w2 := rig.conv("w2", "agy", false)
	if rig.g.admit(w2, 1) {
		t.Fatal("the lead's count must hold workers back")
	}
}

func TestTurnGateLeadFreesItsSlotWhenItsTurnEndsSoChildrenProgress(t *testing.T) {
	rig := newGateRig(t)
	lead := rig.conv("lead", "agy", true)
	child := rig.conv("child", "agy", false)
	rig.run(lead, 1)
	if rig.g.admit(child, 1) {
		t.Fatal("child over the cap behind the lead's turn")
	}
	// The lead ends its turn to wait for its child's report.
	rig.end(lead)
	if !rig.granted(child) || !rig.g.admit(child, 1) {
		t.Fatal("the child must run once the lead's turn ended")
	}
	rig.run(child, 1)
	rig.end(child)
	if rig.active("agy") != 0 {
		t.Fatalf("active = %d after both ended", rig.active("agy"))
	}
}

func TestTurnGateCancelledWaitLeavesQueueAndUnblocksNext(t *testing.T) {
	rig := newGateRig(t)
	a, b, c := rig.conv("a", "agy", false), rig.conv("b", "agy", false), rig.conv("c", "agy", false)
	rig.g.admit(a, 1)
	rig.run(a, 1)
	rig.g.admit(b, 1)
	rig.g.admit(c, 1)
	rig.g.cancelWait(b)
	if rig.g.position(b) != 0 || rig.g.position(c) != 1 {
		t.Fatalf("positions after cancel: b %d c %d", rig.g.position(b), rig.g.position(c))
	}
	// A grant already made returns to the pool when its wait is cancelled.
	rig.end(a)
	if !rig.granted(c) {
		t.Fatal("c granted")
	}
	rig.g.cancelWait(c)
	if rig.active("agy") != 0 {
		t.Fatalf("active = %d: a cancelled grant leaked its slot", rig.active("agy"))
	}
}

func TestTurnGateReleasesExactlyOnceAndStaleReservationGoesBack(t *testing.T) {
	rig := newGateRig(t)
	a := rig.conv("a", "agy", false)
	rig.g.admit(a, 1)
	if rig.active("agy") != 1 {
		t.Fatal("admission reserves a slot")
	}
	// A send that never started a turn: the loop's sync returns it.
	rig.g.sync(a, false, -1, 0)
	if rig.active("agy") != 0 {
		t.Fatalf("stale reservation kept: %d", rig.active("agy"))
	}
	rig.run(a, 1)
	rig.end(a)
	rig.end(a)
	rig.g.sync(a, false, -1, 0)
	if rig.active("agy") != 0 {
		t.Fatalf("repeated ends over-released: %d", rig.active("agy"))
	}
}

func TestMCPCallReleasesOnceForOverlapAndReacquiresBeforeTheFirstReply(t *testing.T) {
	rig := newGateRig(t)
	a := rig.conv("a", "agy", false)
	rig.g.admit(a, 1)
	rig.run(a, 1)
	c1 := rig.r.BeginMCPCall("a", 0)
	if rig.active("agy") != 0 {
		t.Fatalf("a call in flight must release the slot, active = %d", rig.active("agy"))
	}
	c2 := rig.r.BeginMCPCall("a", 0)
	if rig.active("agy") != 0 {
		t.Fatal("an overlapping call released again")
	}
	c1.Ready(context.Background())
	if rig.active("agy") != 1 {
		t.Fatalf("the first ready reply must take the slot, active = %d", rig.active("agy"))
	}
	c2.Ready(context.Background())
	if rig.active("agy") != 1 {
		t.Fatal("the group took the slot twice")
	}
	// The group still counts the turn until it drains: a call joining it
	// releases nothing.
	c3 := rig.r.BeginMCPCall("a", 0)
	if rig.active("agy") != 1 {
		t.Fatal("a call joining a running group released the slot")
	}
	c1.End()
	c1.End()
	c2.End()
	c3.End()
	if rig.active("agy") != 1 {
		t.Fatalf("a drained group must leave the turn counted once, active = %d", rig.active("agy"))
	}
	// The next call, after the group drained, releases again.
	c4 := rig.r.BeginMCPCall("a", 0)
	if rig.active("agy") != 0 {
		t.Fatal("a call after the group drained must release")
	}
	c4.Ready(context.Background())
	c4.End()
	rig.end(a)
	if rig.active("agy") != 0 {
		t.Fatalf("active = %d after the turn", rig.active("agy"))
	}
}

func TestMCPCallReacquireWaitsInFIFOForASlotAndReturnsAfterTheBound(t *testing.T) {
	rig := newGateRig(t)
	shortReacquire(t, 80*time.Millisecond)
	a, b := rig.conv("a", "agy", false), rig.conv("b", "agy", false)
	rig.g.admit(a, 1)
	rig.run(a, 1)
	call := rig.r.BeginMCPCall("a", 0)
	// While a's call is in flight b takes the freed slot.
	if !rig.g.admit(b, 1) {
		t.Fatal("b must be admitted into the slot a released")
	}
	rig.run(b, 1)
	started := time.Now()
	done := make(chan struct{})
	go func() { call.Ready(context.Background()); close(done) }()
	select {
	case <-done:
		t.Fatal("the result returned with no slot free before the bound")
	case <-time.After(20 * time.Millisecond):
	}
	<-done
	if elapsed := time.Since(started); elapsed < 60*time.Millisecond {
		t.Fatalf("returned after %v, before the bound", elapsed)
	}
	if rig.active("agy") != 2 {
		t.Fatalf("after the bound the cap is exceeded, not blocked: active = %d, want 2", rig.active("agy"))
	}
	call.End()
	rig.end(b)
	rig.end(a)
	if rig.active("agy") != 0 {
		t.Fatalf("active = %d", rig.active("agy"))
	}
}

func TestMCPCallReacquireIsGrantedByARelease(t *testing.T) {
	rig := newGateRig(t)
	shortReacquire(t, 5*time.Second)
	a, b := rig.conv("a", "agy", false), rig.conv("b", "agy", false)
	rig.g.admit(a, 1)
	rig.run(a, 1)
	call := rig.r.BeginMCPCall("a", 0)
	rig.g.admit(b, 1)
	rig.run(b, 1)
	done := make(chan struct{})
	go func() { call.Ready(context.Background()); close(done) }()
	eventually(t, "re-acquire queued", func() bool {
		rig.g.mu.Lock()
		defer rig.g.mu.Unlock()
		return len(rig.g.fifo["agy"]) == 1
	})
	select {
	case <-done:
		t.Fatal("returned without a slot")
	default:
	}
	// An unrelated reply is not held up by the wait.
	rig.end(b)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the release did not grant the waiting result")
	}
	if rig.active("agy") != 1 {
		t.Fatalf("active = %d, want 1", rig.active("agy"))
	}
	call.End()
}

func TestMCPCallLeadReacquiresWithoutWaiting(t *testing.T) {
	rig := newGateRig(t)
	shortReacquire(t, 5*time.Second)
	lead, w := rig.conv("lead", "agy", true), rig.conv("w", "agy", false)
	rig.run(lead, 1)
	call := rig.r.BeginMCPCall("lead", 0)
	rig.g.admit(w, 1)
	rig.run(w, 1)
	started := time.Now()
	call.Ready(context.Background())
	if time.Since(started) > time.Second {
		t.Fatal("a lead waited for a slot")
	}
	if rig.active("agy") != 2 {
		t.Fatalf("active = %d, want 2", rig.active("agy"))
	}
	call.End()
}

func TestMCPCallCancelCountsALiveTurnWithoutWaitingAndLateResultAddsNothing(t *testing.T) {
	rig := newGateRig(t)
	shortReacquire(t, 5*time.Second)
	a, b := rig.conv("a", "agy", false), rig.conv("b", "agy", false)
	rig.g.admit(a, 1)
	rig.run(a, 1)
	call := rig.r.BeginMCPCall("a", 0)
	rig.g.admit(b, 1)
	rig.run(b, 1)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { call.Ready(ctx); close(done) }()
	eventually(t, "re-acquire queued", func() bool {
		rig.g.mu.Lock()
		defer rig.g.mu.Unlock()
		return len(rig.g.fifo["agy"]) == 1
	})
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("cancel did not stop the wait")
	}
	if rig.active("agy") != 2 {
		t.Fatalf("a cancelled call must count the live turn: active = %d, want 2", rig.active("agy"))
	}
	// The result arrives after the cancel: nothing more is counted.
	call.Ready(context.Background())
	call.End()
	if rig.active("agy") != 2 {
		t.Fatalf("late result changed the count: %d", rig.active("agy"))
	}
	// The queue holds no ghost of the cancelled wait.
	rig.g.mu.Lock()
	queued := len(rig.g.fifo["agy"])
	rig.g.mu.Unlock()
	if queued != 0 {
		t.Fatalf("queue = %d after cancel", queued)
	}
}

func TestMCPCallOfAnEndedOrReplacedTurnCannotMoveTheSuccessorsCount(t *testing.T) {
	rig := newGateRig(t)
	a := rig.conv("a", "agy", false)
	rig.g.admit(a, 1)
	rig.run(a, 1)
	old := rig.r.BeginMCPCall("a", 0)
	rig.end(a)
	if rig.active("agy") != 0 {
		t.Fatalf("turn end with a call in flight: active = %d", rig.active("agy"))
	}
	// The successor turn starts (a replaced process, a new prompt).
	rig.g.admit(a, 1)
	rig.run(a, 1)
	if rig.active("agy") != 1 {
		t.Fatal("successor must count")
	}
	old.Ready(context.Background())
	old.End()
	if rig.active("agy") != 1 {
		t.Fatalf("a late callback of the ended turn moved the successor's count: %d", rig.active("agy"))
	}
	// A call begun while no turn runs is inert.
	rig.end(a)
	idle := rig.r.BeginMCPCall("a", 0)
	idle.Ready(context.Background())
	idle.End()
	if rig.active("agy") != 0 {
		t.Fatalf("an idle conversation's call counted: %d", rig.active("agy"))
	}
	// So is a call for a conversation the runner does not know.
	rig.r.BeginMCPCall("nobody", 0).End()
}

func TestMCPCallTurnEndWhileWaitingReleasesTheWaiter(t *testing.T) {
	rig := newGateRig(t)
	shortReacquire(t, 5*time.Second)
	a, b := rig.conv("a", "agy", false), rig.conv("b", "agy", false)
	rig.g.admit(a, 1)
	rig.run(a, 1)
	call := rig.r.BeginMCPCall("a", 0)
	rig.g.admit(b, 1)
	rig.run(b, 1)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); call.Ready(context.Background()) }()
	eventually(t, "queued", func() bool {
		rig.g.mu.Lock()
		defer rig.g.mu.Unlock()
		return len(rig.g.fifo["agy"]) == 1
	})
	rig.end(a) // the turn ends (failure, EOF) while its result waits
	wg.Wait()
	if rig.active("agy") != 1 {
		t.Fatalf("active = %d, want only b's", rig.active("agy"))
	}
	call.End()
}

func TestTurnGateUnsolicitedWakeWhileQueuedCountsOnceAndReleasesOnce(t *testing.T) {
	rig := newGateRig(t)
	a, b, c := rig.conv("a", "agy", false), rig.conv("b", "agy", false), rig.conv("c", "agy", false)
	rig.g.admit(a, 1)
	rig.run(a, 1)
	if rig.g.admit(b, 1) || rig.g.admit(c, 1) {
		t.Fatal("b and c must queue")
	}
	// b's harness starts a turn on its own while b waits.
	rig.run(b, 1)
	if rig.active("agy") != 2 {
		t.Fatalf("active = %d, want 2 (the wake counts over the cap)", rig.active("agy"))
	}
	if rig.g.position(b) != 0 || rig.g.position(c) != 1 {
		t.Fatalf("b's queued claim must go with its wake: b %d c %d", rig.g.position(b), rig.g.position(c))
	}
	rig.end(a)
	rig.end(b)
	if rig.active("agy") != 1 {
		t.Fatalf("active = %d, want only c's reservation: the wake's turn was counted twice", rig.active("agy"))
	}
	if !rig.g.admit(c, 1) {
		t.Fatal("c is next")
	}
	rig.run(c, 1)
	rig.end(c)
	if rig.active("agy") != 0 {
		t.Fatalf("active = %d after every turn ended", rig.active("agy"))
	}
}

func TestTurnGateCapChangedToZeroWhileWaitingAdmitsTheWaiter(t *testing.T) {
	rig := newGateRig(t)
	a, b := rig.conv("a", "agy", false), rig.conv("b", "agy", false)
	rig.g.admit(a, 1)
	rig.run(a, 1)
	if rig.g.admit(b, 1) {
		t.Fatal("b must queue")
	}
	if rig.g.admit(b, 0) {
		// The answer is false (a grant is taken by the next admit), but the
		// grant itself must already be made.
		t.Fatal("a waiting admission answers with its grant on the next call")
	}
	if !rig.granted(b) {
		t.Fatal("cap 0 must admit the waiter at once")
	}
}

// An abandoned request counts the turn again when it is abandoned, before
// its handler (still running) reaches Ready or End.
func TestMCPCallCancelBeforeReadyCountsTheTurnAtOnceWithoutWaiting(t *testing.T) {
	rig := newGateRig(t)
	a, b := rig.conv("a", "agy", false), rig.conv("b", "agy", false)
	rig.g.admit(a, 1)
	rig.run(a, 1)
	call := rig.r.BeginMCPCall("a", 0)
	if !rig.g.admit(b, 1) {
		t.Fatal("b must take the slot a's call released")
	}
	rig.run(b, 1)
	if rig.active("agy") != 1 {
		t.Fatalf("active = %d while a's call is in flight, want b's turn", rig.active("agy"))
	}
	call.Cancel()
	if rig.active("agy") != 2 {
		t.Fatalf("the cancelled call must count a's turn at once (over the cap, as a bound does): active = %d", rig.active("agy"))
	}
	if rig.g.groupReleased(a) {
		t.Fatal("a's group still reads as released after the cancel: a completion steer would stay held")
	}
	// The handler that is still running reaches Ready and End later.
	call.Ready(context.Background())
	call.End()
	call.Cancel()
	if rig.active("agy") != 2 {
		t.Fatalf("a late Ready/End/Cancel changed the count: active = %d", rig.active("agy"))
	}
	rig.end(a)
	rig.end(b)
	if rig.active("agy") != 0 {
		t.Fatalf("active = %d after both turns", rig.active("agy"))
	}
}

// A request resolved against an earlier process of the conversation cannot
// release the slot of the successor's turn.
func TestMCPCallOfAnotherProcessGenerationIsNotCounted(t *testing.T) {
	rig := newGateRig(t)
	a := rig.conv("a", "agy", false)
	rig.g.admit(a, 1)
	rig.g.sync(a, true, 1, 7)
	stale := rig.r.BeginMCPCall("a", 6)
	if rig.active("agy") != 1 || rig.g.groupReleased(a) {
		t.Fatalf("a call of an older process released the successor's slot: active = %d", rig.active("agy"))
	}
	stale.Ready(context.Background())
	stale.Cancel()
	stale.End()
	if rig.active("agy") != 1 {
		t.Fatalf("a stale call changed the count: active = %d", rig.active("agy"))
	}
	unbound := rig.r.BeginMCPCall("a", 0)
	unbound.End()
	if rig.active("agy") != 1 {
		t.Fatalf("an unbound call changed the count: active = %d", rig.active("agy"))
	}
	current := rig.r.BeginMCPCall("a", 7)
	if rig.active("agy") != 0 {
		t.Fatalf("a call of the running process must release: active = %d", rig.active("agy"))
	}
	current.Ready(context.Background())
	current.End()
	rig.end(a)
}

// A queued tail whose cap becomes 0 does not wait behind a finite head that
// is still blocked.
func TestQueuedTailWhoseCapBecomesZeroBypassesABlockedHead(t *testing.T) {
	rig := newGateRig(t)
	a, head, tail := rig.conv("a", "agy", false), rig.conv("head", "agy", false), rig.conv("tail", "agy", false)
	rig.g.admit(a, 1)
	rig.run(a, 1)
	if rig.g.admit(head, 1) || rig.g.admit(tail, 1) {
		t.Fatal("head and tail must queue behind a")
	}
	if rig.g.position(head) != 1 || rig.g.position(tail) != 2 {
		t.Fatalf("positions = %d, %d", rig.g.position(head), rig.g.position(tail))
	}
	// The tail's cap is now 0 (unlimited): it needs no slot.
	if rig.g.admit(tail, 0) {
		t.Fatal("the grant is taken by the next admit, not this one")
	}
	if !rig.granted(tail) {
		t.Fatal("a cap-0 waiter stayed behind a blocked finite head")
	}
	if rig.g.position(head) != 1 {
		t.Fatalf("the head lost its place: %d", rig.g.position(head))
	}
	if !rig.g.admit(tail, 0) {
		t.Fatal("the tail did not take its grant")
	}
	rig.run(tail, 0)
	rig.end(a)
	// The tail's turn counts (without a wait), so the head's cap still holds.
	if rig.granted(head) {
		t.Fatal("the head was granted while the tail's turn holds the only slot")
	}
	rig.end(tail)
	if !rig.granted(head) {
		t.Fatal("the head must be granted once the count falls under its cap")
	}
}

// Call A of an overlapping group waits for a slot; call B's cancellation
// counts the turn at once, and A stops waiting with it (S14).
func TestMCPCallCancelOfAnOverlappingCallCountsTheTurnWhileAnotherWaits(t *testing.T) {
	rig := newGateRig(t)
	a, b := rig.conv("a", "agy", false), rig.conv("b", "agy", false)
	rig.g.admit(a, 1)
	rig.run(a, 1)
	callA := rig.r.BeginMCPCall("a", 0)
	callB := rig.r.BeginMCPCall("a", 0)
	if !rig.g.admit(b, 1) {
		t.Fatal("b must take the slot the group released")
	}
	rig.run(b, 1)
	done := make(chan struct{})
	go func() { callA.Ready(context.Background()); close(done) }()
	eventually(t, "a's result queued for a slot", func() bool {
		rig.g.mu.Lock()
		defer rig.g.mu.Unlock()
		return a.slot.group != nil && a.slot.group.w != nil
	})
	callB.Cancel()
	if rig.active("agy") != 2 {
		t.Fatalf("the cancel did not count a's turn while another call waited: active = %d, want 2", rig.active("agy"))
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the waiting call kept waiting after its group was counted")
	}
	callA.End()
	callB.End()
	if rig.active("agy") != 2 {
		t.Fatalf("a late End changed the count: %d", rig.active("agy"))
	}
	rig.end(a)
	rig.end(b)
	if rig.active("agy") != 0 {
		t.Fatalf("active = %d after both turns", rig.active("agy"))
	}
}

// A turn synced live before its process's token existed (a rejoined worker)
// still releases its slot for a call of the process that runs now, and only
// for that process.
func TestMCPCallAdoptsTheProcessGenerationOfATurnSyncedBeforeItsToken(t *testing.T) {
	rig := newGateRig(t)
	a := rig.conv("a", "agy", false)
	rig.g.admit(a, 1)
	rig.run(a, 1) // procGen 0: no token yet
	rig.r.mu.Lock()
	rig.r.mcpTokens = map[string]*mcpToken{"tok": {id: "a", gen: 5}}
	rig.r.mcpTokenOf = map[string]string{"a": "tok"}
	rig.r.mu.Unlock()
	stale := rig.r.BeginMCPCall("a", 4)
	if rig.active("agy") != 1 {
		t.Fatalf("a call of another generation released the slot: %d", rig.active("agy"))
	}
	stale.End()
	call := rig.r.BeginMCPCall("a", 5)
	if rig.active("agy") != 0 {
		t.Fatalf("a call of the running process was ignored: active = %d, want 0", rig.active("agy"))
	}
	call.Ready(context.Background())
	call.End()
	if rig.active("agy") != 1 {
		t.Fatalf("the reply must count the turn again: %d", rig.active("agy"))
	}
	rig.end(a)
}

// A grant taken under the cap an earlier process read is not used once the
// restarted process reads a smaller one: the claim goes back to the queue.
func TestGrantedWaiterUnderAStaleCapQueuesAgainWhenTheFreshCapIsSmaller(t *testing.T) {
	rig := newGateRig(t)
	x, y, b := rig.conv("x", "agy", false), rig.conv("y", "agy", false), rig.conv("b", "agy", false)
	for _, c := range []*conv{x, y} {
		rig.g.admit(c, 3)
		rig.run(c, 3)
	}
	z := rig.conv("z", "agy", false)
	rig.g.admit(z, 3)
	rig.run(z, 3)
	if rig.g.admit(b, 3) {
		t.Fatal("b must queue at cap 3 with three turns running")
	}
	rig.end(z)
	if !rig.granted(b) {
		t.Fatal("b must be granted the slot z freed")
	}
	// b's process restarted and read cap 1; x and y still run.
	if rig.g.admit(b, 1) {
		t.Fatal("b started beside two running turns under a cap of 1")
	}
	if rig.active("agy") != 2 {
		t.Fatalf("the stale grant's unit was kept: active = %d, want 2", rig.active("agy"))
	}
	if rig.g.position(b) != 1 {
		t.Fatalf("b's claim is not queued again: position %d", rig.g.position(b))
	}
	rig.end(x)
	if rig.granted(b) {
		t.Fatal("b granted with one turn still running at cap 1")
	}
	rig.end(y)
	if !rig.granted(b) {
		t.Fatal("b must be granted once nothing runs")
	}
}

// A worker queued behind a tool result's wait for its turn's slot is behind
// it in the position it reports.
func TestQueuePositionCountsAToolResultWaitingAhead(t *testing.T) {
	rig := newGateRig(t)
	a, b, c := rig.conv("a", "agy", false), rig.conv("b", "agy", false), rig.conv("c", "agy", false)
	rig.g.admit(a, 1)
	rig.run(a, 1)
	call := rig.r.BeginMCPCall("a", 0)
	if !rig.g.admit(b, 1) {
		t.Fatal("b must take the released slot")
	}
	rig.run(b, 1)
	go call.Ready(context.Background())
	eventually(t, "a's result queued", func() bool {
		rig.g.mu.Lock()
		defer rig.g.mu.Unlock()
		return a.slot.group != nil && a.slot.group.w != nil
	})
	if rig.g.admit(c, 1) {
		t.Fatal("c must queue")
	}
	if got := rig.g.position(c); got != 2 {
		t.Fatalf("c's position = %d, want 2 behind a's waiting tool result", got)
	}
	rig.end(b)
	call.End()
	rig.end(a)
}

// A conversation counted as running while its replay was unresolved gives
// the unit back when the replay ends with no turn, and keeps it while the
// replay runs.
func TestAssumedRunningConversationReleasesWhenItsReplayEndsWithoutATurn(t *testing.T) {
	rig := newGateRig(t)
	a := rig.conv("a", "agy", false)
	a.replaying, a.proc = true, &fakeProc{}
	rig.g.assumeRunning(a)
	if rig.active("agy") != 1 {
		t.Fatalf("an unresolved replay was not counted: %d", rig.active("agy"))
	}
	a.syncSlot()
	if rig.active("agy") != 1 {
		t.Fatalf("the unit went back while the replay still runs: %d", rig.active("agy"))
	}
	a.replaying = false
	a.syncSlot()
	if rig.active("agy") != 0 {
		t.Fatalf("the unit stayed after the replay ended with no turn: %d", rig.active("agy"))
	}
	// A replay that shows a turn keeps the one unit.
	a.replaying = true
	rig.g.assumeRunning(a)
	a.replaying, a.turn = false, true
	a.syncSlot()
	if rig.active("agy") != 1 {
		t.Fatalf("the replayed turn must hold exactly one unit: %d", rig.active("agy"))
	}
	a.turn = false
	a.syncSlot()
	if rig.active("agy") != 0 {
		t.Fatalf("active = %d after the turn", rig.active("agy"))
	}
}

// Two claims granted in order, the head under cap 1 and the tail under cap
// 2, each keep their grant: the head's own cap has not changed, whatever the
// total is.
func TestGrantsInOrderUnderTheirOwnCapsAreNotDemotedByTheTotal(t *testing.T) {
	rig := newGateRig(t)
	a, head, tail := rig.conv("a", "agy", false), rig.conv("head", "agy", false), rig.conv("tail", "agy", false)
	rig.g.admit(a, 1)
	rig.run(a, 1)
	if rig.g.admit(head, 1) || rig.g.admit(tail, 2) {
		t.Fatal("head and tail must queue behind a")
	}
	rig.end(a)
	if !rig.granted(head) || !rig.granted(tail) {
		t.Fatal("the head and then the tail must be granted in order")
	}
	if rig.active("agy") != 2 {
		t.Fatalf("active = %d, want both grants counted", rig.active("agy"))
	}
	if !rig.g.admit(head, 1) {
		t.Fatal("the head's grant under its own cap was revoked by the total")
	}
	if !rig.g.admit(tail, 2) {
		t.Fatal("the tail's grant was revoked")
	}
	if rig.active("agy") != 2 {
		t.Fatalf("active = %d after both took their grants", rig.active("agy"))
	}
}

// A conversation whose loop has ended counts nothing, even for an assumption
// that arrives late; what it counted when it ended goes back.
func TestAssumeRunningAfterTheLoopEndedCountsNothing(t *testing.T) {
	rig := newGateRig(t)
	a, b := rig.conv("a", "agy", false), rig.conv("b", "agy", false)
	rig.g.assumeRunning(b)
	if rig.active("agy") != 1 {
		t.Fatalf("assumption not counted: %d", rig.active("agy"))
	}
	rig.g.closeSlot(b)
	if rig.active("agy") != 0 {
		t.Fatalf("the closed conversation kept its unit: %d", rig.active("agy"))
	}
	rig.g.closeSlot(a)
	rig.g.assumeRunning(a)
	if rig.active("agy") != 0 {
		t.Fatalf("a late assumption counted for an ended loop: %d", rig.active("agy"))
	}
}
