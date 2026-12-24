package wsagent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type boardDrainResult struct {
	release func()
	err     error
}

func startBoardDrain(f *boardReplacementFixture, ctx context.Context, force <-chan struct{}, waitOnly bool, request string) (chan boardDrainResult, chan struct{}) {
	results := make(chan boardDrainResult, 1)
	done := make(chan struct{})
	go func() {
		release, err := f.r.DrainBoardSidecarReplacement(ctx, force, waitOnly, f.caller(), f.childKey, "dispatch "+request, replacementTurn(request, nil))
		results <- boardDrainResult{release: release, err: err}
		close(done)
	}()
	return results, done
}

func TestBoardSidecarDrainIdleGuardAndReuse(t *testing.T) {
	f := newBoardReplacementFixture(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	force := make(chan struct{})
	release, err := f.r.DrainBoardSidecarReplacement(ctx, force, false, f.caller(), f.childKey, "dispatch req-1", replacementTurn("req-1", nil))
	if err != nil || release == nil {
		t.Fatalf("idle drain: release=%v err=%v", release != nil, err)
	}
	var guarded bool
	f.child.do(func() { guarded = f.child.boardReplace.Load() != nil })
	if !guarded {
		t.Fatal("idle drain did not publish the replacement guard")
	}
	if again, err := f.reserve(t, "req-2", nil); again != nil || err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatalf("second reserve while drain-guarded: release=%v err=%v", again != nil, err)
	}
	release()
	f.settleChild()
	f.child.do(func() { guarded = f.child.boardReplace.Load() != nil })
	if guarded {
		t.Fatal("drain release left the guard published")
	}
	release, err = f.reserve(t, "req-3", nil)
	if err != nil || release == nil {
		t.Fatalf("reserve after drain release: err=%v", err)
	}
	release()
	f.settleChild()
}

func newDrainFakeProc() *fakeProc {
	return &fakeProc{events: make(chan Event, 64), sent: make(chan string, 16)}
}

func stageDrainBusyTurn(f *boardReplacementFixture, proc *fakeProc, request string) {
	f.child.do(func() {
		f.child.setStatus(func() {
			f.child.proc = proc
			f.child.turn = true
			f.child.rec.TurnOpen = true
		})
		f.child.events = proc.events
		_ = f.child.update(func(rec *Record) { rec.BoardSidecarRequest = request })
	})
}

func unstageDrainBusyTurn(f *boardReplacementFixture) {
	f.child.do(func() {
		f.child.setStatus(func() {
			f.child.proc = nil
			f.child.turn = false
			f.child.rec.TurnOpen = false
			f.child.owned = nil
		})
		f.child.events = nil
		_ = f.child.update(func(rec *Record) { rec.BoardSidecarRequest = "" })
	})
}

// waitBoardDrainForce delivers one force value to the drain. The
// unbuffered send succeeds only once the drain is waiting in its
// retry select, so the drain has causally accepted the force edge.
func waitBoardDrainForce(t *testing.T, force chan struct{}) {
	t.Helper()
	wstestutil.Wait(t, "drain accepted force", func() (bool, string) {
		select {
		case force <- struct{}{}:
			return true, ""
		default:
			return false, "drain not yet waiting on force"
		}
	})
}

// waitBoardDrainRetry proves the drain reached a retry wait. In
// this fixture the drain is the only settleC waiter, so an
// accepted send means its preceding loop attempt (including any
// force escalation) has completed.
func waitBoardDrainRetry(t *testing.T, f *boardReplacementFixture) {
	t.Helper()
	wstestutil.Wait(t, "drain waiting on settlement", func() (bool, string) {
		f.child.mu.Lock()
		defer f.child.mu.Unlock()
		select {
		case f.child.settleC <- struct{}{}:
			return true, ""
		default:
			return false, "drain not yet in its retry wait"
		}
	})
}

func TestBoardSidecarDrainBusyRetryAfterClearInterruptsOnce(t *testing.T) {
	f := newBoardReplacementFixture(t, nil)
	proc := newDrainFakeProc()
	stageDrainBusyTurn(f, proc, "pred-req")
	defer unstageDrainBusyTurn(f)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	force := make(chan struct{})
	results, done := startBoardDrain(f, ctx, force, false, "succ-1")
	// Positive barrier: the drain's first busy inspection soft-interrupts
	// the pinned predecessor exactly once; it cannot settle on its own
	// because the fake process sends no turn-end event.
	wstestutil.Wait(t, "predecessor soft interrupt accepted", func() (bool, string) {
		return procInterrupts(proc) == 1, "interrupt count is not 1"
	})
	// Reservation/busy state clears (as at settlement release); a busy
	// guard result is not final, so the same drain retries and acquires.
	f.child.do(func() {
		f.child.setStatus(func() {
			f.child.turn = false
			f.child.rec.TurnOpen = false
		})
		_ = f.child.update(func(rec *Record) { rec.BoardSidecarRequest = "" })
	})
	wstestutil.WaitSignal(t, "drain acquires guard after busy clears", done)
	got := <-results
	if got.err != nil || got.release == nil {
		t.Fatalf("drain after clear: release=%v err=%v", got.release != nil, got.err)
	}
	if n := procInterrupts(proc); n != 1 {
		t.Fatalf("predecessor interrupts = %d, want exactly one", n)
	}
	var guarded bool
	f.child.do(func() { guarded = f.child.boardReplace.Load() != nil })
	if !guarded {
		t.Fatal("retry did not publish the replacement guard")
	}
	got.release()
	f.settleChild()
}

func TestBoardSidecarDrainForceStopsAcceptedInterrupt(t *testing.T) {
	f := newBoardReplacementFixture(t, nil)
	proc := newDrainFakeProc()
	gate := proc.gateClose(t)
	stageDrainBusyTurn(f, proc, "pred-req")
	defer unstageDrainBusyTurn(f)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	force := make(chan struct{})
	results, done := startBoardDrain(f, ctx, force, false, "succ-1")
	wstestutil.Wait(t, "predecessor soft interrupt accepted", func() (bool, string) {
		return procInterrupts(proc) == 1, "interrupt count is not 1"
	})
	close(force)
	// The force escalation reaches process Close on the loop; the gate
	// holds it there so settlement cannot complete before the budget
	// expiry below (the 15s edge at this layer is context expiry).
	gate.awaitEntered(t)
	cancel()
	wstestutil.WaitSignal(t, "drain returns on budget expiry", done)
	got := <-results
	if got.release != nil || !errors.Is(got.err, context.Canceled) {
		t.Fatalf("expired drain: release=%v err=%v, want ctx cancellation", got.release != nil, got.err)
	}
	gate.release()
	wstestutil.Wait(t, "predecessor process stopped", func() (bool, string) {
		return proc.isClosed(), "process still open"
	})
	f.settleChild()
	var guarded bool
	f.child.do(func() { guarded = f.child.boardReplace.Load() != nil })
	if guarded {
		t.Fatal("expired drain published a replacement guard")
	}
}

func TestBoardSidecarDrainStalePredecessorForceSafety(t *testing.T) {
	f := newBoardReplacementFixture(t, nil)
	proc1 := newDrainFakeProc()
	stageDrainBusyTurn(f, proc1, "pred-req")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	force := make(chan struct{})
	results, done := startBoardDrain(f, ctx, force, false, "succ-1")
	wstestutil.Wait(t, "pinned predecessor soft interrupt accepted", func() (bool, string) {
		return procInterrupts(proc1) == 1, "interrupt count is not 1"
	})
	// The pinned predecessor finishes and a different, newer turn owns
	// the loop+process now. A delayed force must never stop it.
	proc2 := newDrainFakeProc()
	stageDrainBusyTurn(f, proc2, "newer-req")
	defer unstageDrainBusyTurn(f)
	// Deliver force and prove the drain processed it: the retry
	// wait reached after the force send follows the force-only loop
	// attempt, so the negative checks below are causally ordered
	// after that attempt rather than racing it.
	waitBoardDrainForce(t, force)
	waitBoardDrainRetry(t, f)
	if n := procInterrupts(proc2); n != 0 || proc2.isClosed() {
		t.Fatalf("stale force hit the newer predecessor: interrupts=%d closed=%v", n, proc2.isClosed())
	}
	if n := procInterrupts(proc1); n != 1 {
		t.Fatalf("original predecessor interrupts = %d, want 1", n)
	}
	cancel()
	wstestutil.WaitSignal(t, "drain returns on cancel", done)
	got := <-results
	if got.release != nil || !errors.Is(got.err, context.Canceled) {
		t.Fatalf("cancelled drain: release=%v err=%v", got.release != nil, got.err)
	}
}

func TestBoardSidecarDrainWaitOnlyNewerTurnBeforeFirstAttempt(t *testing.T) {
	f := newBoardReplacementFixture(t, nil)
	defer unstageDrainBusyTurn(f)
	// Unrelated newer work is already active before the drain's
	// first guard attempt, as when an ordinary turn starts on the
	// still-bound sidecar between the public predecessor's
	// reservation release and runner drain admission.
	proc := newDrainFakeProc()
	stageDrainBusyTurn(f, proc, "newer-req")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	force := make(chan struct{})
	results, done := startBoardDrain(f, ctx, force, true, "succ-1")
	// The retry wait follows the first busy inspection: soft
	// suppression is causally proven before the negative check.
	waitBoardDrainRetry(t, f)
	if n := procInterrupts(proc); n != 0 || proc.isClosed() {
		t.Fatalf("wait-only soft interrupt hit the newer turn: interrupts=%d closed=%v", n, proc.isClosed())
	}
	waitBoardDrainForce(t, force)
	waitBoardDrainRetry(t, f)
	if n := procInterrupts(proc); n != 0 || proc.isClosed() {
		t.Fatalf("wait-only force hit the newer turn: interrupts=%d closed=%v", n, proc.isClosed())
	}
	// The newer turn finishes on its own; the same wait-only drain
	// retries the guard and acquires it without ever targeting it.
	unstageDrainBusyTurn(f)
	wstestutil.WaitSignal(t, "wait-only drain acquires guard after newer turn clears", done)
	got := <-results
	if got.err != nil || got.release == nil {
		t.Fatalf("wait-only drain after clear: release=%v err=%v", got.release != nil, got.err)
	}
	if n := procInterrupts(proc); n != 0 || proc.isClosed() {
		t.Fatalf("wait-only drain targeted the newer turn: interrupts=%d closed=%v", n, proc.isClosed())
	}
	got.release()
	f.settleChild()

	// Expiry instead of idle: a still-busy newer turn is waited on
	// until ctx expiry, still without soft or force action.
	stageDrainBusyTurn(f, proc, "newer-req-2")
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	force2 := make(chan struct{})
	results2, done2 := startBoardDrain(f, ctx2, force2, true, "succ-2")
	waitBoardDrainRetry(t, f)
	waitBoardDrainForce(t, force2)
	waitBoardDrainRetry(t, f)
	cancel2()
	wstestutil.WaitSignal(t, "wait-only drain returns on expiry", done2)
	got2 := <-results2
	if got2.release != nil || !errors.Is(got2.err, context.Canceled) {
		t.Fatalf("expired wait-only drain: release=%v err=%v", got2.release != nil, got2.err)
	}
	if n := procInterrupts(proc); n != 0 || proc.isClosed() {
		t.Fatalf("expired wait-only drain targeted the newer turn: interrupts=%d closed=%v", n, proc.isClosed())
	}
}

func TestBoardSidecarDrainAlreadyInterruptedPinsWithoutSecondInterrupt(t *testing.T) {
	f := newBoardReplacementFixture(t, nil)
	proc := newDrainFakeProc()
	gate := proc.gateClose(t)
	owner := replacementTurn("pred-req", nil)
	// The MCP reservation path already soft-interrupted this exact turn
	// (sticky level, unbound): the drain must pin without interrupting.
	owner.InterruptBoardSidecar(false)
	f.child.do(func() {
		f.child.setStatus(func() {
			f.child.proc = proc
			f.child.turn = true
			f.child.rec.TurnOpen = true
			f.child.owned = owner
		})
		f.child.events = proc.events
		_ = f.child.update(func(rec *Record) { rec.BoardSidecarRequest = "pred-req" })
	})
	defer unstageDrainBusyTurn(f)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	force := make(chan struct{})
	results, done := startBoardDrain(f, ctx, force, false, "succ-1")
	close(force)
	// Gate entry is the positive barrier that the drain pinned this
	// owner and the force escalation reached its process Close.
	gate.awaitEntered(t)
	if n := procInterrupts(proc); n != 0 {
		t.Fatalf("already-interrupted owner got a second interrupt: %d", n)
	}
	cancel()
	wstestutil.WaitSignal(t, "drain returns on cancel", done)
	got := <-results
	if got.release != nil || !errors.Is(got.err, context.Canceled) {
		t.Fatalf("cancelled drain: release=%v err=%v", got.release != nil, got.err)
	}
	gate.release()
	wstestutil.Wait(t, "pinned predecessor process stopped", func() (bool, string) {
		return proc.isClosed(), "process still open"
	})
	f.settleChild()
}

func TestBoardSidecarDrainContextCancelWhileBusy(t *testing.T) {
	f := newBoardReplacementFixture(t, nil)
	f.child.do(func() {
		_ = f.child.update(func(rec *Record) { rec.BoardSidecarRequest = "in-flight" })
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	force := make(chan struct{})
	results, done := startBoardDrain(f, ctx, force, false, "succ-1")
	f.settleChild()
	cancel()
	wstestutil.WaitSignal(t, "drain returns on cancel", done)
	got := <-results
	if got.release != nil || !errors.Is(got.err, context.Canceled) {
		t.Fatalf("cancelled drain: release=%v err=%v", got.release != nil, got.err)
	}
	var guarded bool
	f.child.do(func() { guarded = f.child.boardReplace.Load() != nil })
	if guarded {
		t.Fatal("cancelled drain published a replacement guard")
	}
	f.child.do(func() {
		_ = f.child.update(func(rec *Record) { rec.BoardSidecarRequest = "" })
	})
	release, err := f.reserve(t, "after-cancel", nil)
	if err != nil || release == nil {
		t.Fatalf("reserve after cancelled drain: err=%v", err)
	}
	release()
	f.settleChild()
}
