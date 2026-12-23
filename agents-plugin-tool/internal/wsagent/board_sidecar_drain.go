package wsagent

import (
	"context"
	"time"
)

// Fallback recheck cadence while draining; settlement wakes the
// wait immediately through settleC.
const boardSidecarDrainRetryInterval = 20 * time.Millisecond

// boardDrainPin is the exact predecessor identity pinned on the
// loop; force revalidates it in full. Loop-owned.
type boardDrainPin struct {
	owner *OwnedTurn // nil only for an active turn with no public owner
	gen   uint64     // turnGen snapshot taken before loop admission
	proc  Process
	set   bool
}

// boardDrainOutcome is one on-loop attempt result: zero is a busy
// retry, a release guards a live predecessor (err may be
// ErrBoardSidecarUnavailable), a bare err is terminal.
type boardDrainOutcome struct {
	release  func()
	err      error
	settleCh chan struct{}
}

// doBoardDrain admits fn to the loop with ctx fencing on both
// admission and completion, unlike c.do. The outcome crosses an
// unbuffered channel: if ctx expires or the loop ends after fn ran
// but before handoff, the wrapper releases any guard fn published
// instead of leaking it unowned. ok=false means loop gone or ctx
// expired; distinguish via ctx.Err().
func (c *conv) doBoardDrain(ctx context.Context, fn func() boardDrainOutcome) (boardDrainOutcome, bool) {
	if c.silent != nil {
		return boardDrainOutcome{}, false
	}
	out := make(chan boardDrainOutcome)
	wrapper := func() {
		o := fn()
		c.syncLoopBusy()
		select {
		case out <- o:
		case <-ctx.Done():
			if o.release != nil {
				o.release()
			}
		case <-c.done:
			if o.release != nil {
				o.release()
			}
		}
	}
	select {
	case c.reqs <- wrapper:
	case <-ctx.Done():
		return boardDrainOutcome{}, false
	case <-c.done:
		return boardDrainOutcome{}, false
	}
	select {
	case o := <-out:
		return o, true
	case <-ctx.Done():
		return boardDrainOutcome{}, false
	case <-c.done:
		return boardDrainOutcome{}, false
	}
}

// DrainBoardSidecarReplacement is ReserveBoardSidecarReplacement
// with a bounded drain for a busy predecessor. The caller holds
// the request reservation; this owns only the sidecar guard, with
// Reserve's semantics ((release, nil) idle, (release,
// ErrBoardSidecarUnavailable) recovery-failed-closed, (nil, Err...)
// missing/closed). Hold a non-nil release across render, spawn,
// binding CAS and retirement exactly as with Reserve.
//
// Busy pins the exact predecessor identity (owner, generation,
// process) at the first busy inspection with an interruptible
// target and interrupts once, delivery-preserving; an owner MCP
// already interrupted is pinned without a second interrupt. Force
// stops only that same still-active target, never a new one. Ctx
// expiry returns ctx.Err() (with a just-published release, which
// the caller must still release) and initiates no late action.
//
// waitOnly asserts the caller's public predecessor already
// released its MCP reservation (and was interrupted through that
// handoff), so any busy work observed here belongs to a newer,
// unrelated turn: never pin, soft-interrupt or force-stop it,
// only retry the guard until it goes idle or ctx expires.
func (r *Runner) DrainBoardSidecarReplacement(ctx context.Context, force <-chan struct{}, waitOnly bool, caller AgentCaller, childKey, prompt string, turn *OwnedTurn) (func(), error) {
	if ctx == nil {
		ctx = context.Background()
	}
	c, check, err := r.boardSidecarOpen(caller, childKey, prompt, turn)
	if err != nil {
		return nil, err
	}
	lineage := func(rec Record) bool {
		return rec.BoardSidecarFor(caller.PolicyKey, childKey) &&
			rec.Parent != nil && *rec.Parent == caller.Parent
	}

	// pin and interrupted are loop-owned: only onLoop touches them.
	var pin boardDrainPin
	interrupted := false
	procOf := func() Process {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.proc
	}
	// pinMatches: an owner pointer is per-call identity (its turn
	// may start after the pin); without one, generation (0
	// included) and process must match exactly.
	pinMatches := func() bool {
		if !pin.set {
			return false
		}
		if pin.owner != nil {
			return c.owned == pin.owner
		}
		if c.owned != nil || c.turnGen.Load() != pin.gen {
			return false
		}
		return pin.proc == nil || procOf() == pin.proc
	}
	interruptOnce := func(preGen uint64) {
		if interrupted {
			return
		}
		owner := c.owned
		if !owner.isPersistent() && !c.turn {
			return
		}
		if !pin.set {
			if c.turnGen.Load() != preGen {
				return // turn changed while blocked; never target another turn
			}
			pin = boardDrainPin{owner: owner, gen: preGen, proc: procOf(), set: true}
		} else if !pinMatches() {
			return
		}
		interrupted = true
		if owner.isPersistent() {
			// Already interrupted via MCP: pin only.
			if owner.persistent.boardInterruptLevel.Load() == 0 {
				c.cancelPersistent(owner)
			}
			return
		}
		if _, err := c.cancelTurn(); err != nil {
			c.r.logf("whiteboard executor interrupt: %v", err)
			c.stopProcess("")
		}
	}

	// onLoop is the single loop-side function: attempt (shared
	// guard, lineage, pin, soft interrupt) and force escalation.
	onLoop := func(forceOnly bool, preGen uint64) boardDrainOutcome {
		if ctx.Err() != nil {
			return boardDrainOutcome{}
		}
		if forceOnly {
			if waitOnly || !pinMatches() || c.pendingSettlement != nil {
				return boardDrainOutcome{}
			}
			// Recheck lineage and closed state before force, as on
			// the soft path (guard closed probe plus memory-only
			// lineage), so a delayed force never acts on a conv
			// that closed or stopped matching this lead.
			rec := c.record()
			if c.closedMirror.Load() || rec.ClosedAt != "" || rec.RetiredNonRecoverable || !lineage(rec) {
				return boardDrainOutcome{}
			}
			if pin.owner.isPersistent() {
				c.forceInterruptPersistent(pin.owner)
			} else if c.turn {
				c.stopProcess("")
			}
			return boardDrainOutcome{}
		}
		guard := c.tryBoardReplacementGuard(check, childKey)
		if !guard.busy {
			return boardDrainOutcome{release: guard.release, err: guard.err}
		}
		if ctx.Err() != nil {
			return boardDrainOutcome{}
		}
		// Memory-only lineage recheck before any interrupt.
		if !lineage(c.record()) {
			return boardDrainOutcome{err: badRequest("whiteboard executor does not match this lead")}
		}
		if !waitOnly {
			interruptOnce(preGen)
		}
		c.mu.Lock()
		settle := c.settleC
		c.mu.Unlock()
		return boardDrainOutcome{settleCh: settle}
	}

	// Snapshot the generation once before the retry loop and reuse
	// it on every attempt: resampling after a blocked admission
	// could pin and interrupt a different turn that started while
	// the first attempt waited. If the generation changed, soft
	// attempts never pin or interrupt the new turn, but still try
	// the guard each round so it can be acquired once idle.
	preGen := c.turnGen.Load()
	forceCh := force
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		out, ok := c.doBoardDrain(ctx, func() boardDrainOutcome { return onLoop(false, preGen) })
		if !ok {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return nil, conflict("whiteboard executor is transitioning")
		}
		if err := ctx.Err(); err != nil {
			if out.release != nil {
				return out.release, err
			}
			return nil, err
		}
		if out.release != nil || out.err != nil {
			return out.release, out.err
		}
		timer := time.NewTimer(boardSidecarDrainRetryInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-c.done:
			timer.Stop()
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return nil, conflict("whiteboard executor is transitioning")
		case <-forceCh:
			forceCh = nil // a closed channel must not spin
			timer.Stop()
			if _, ok := c.doBoardDrain(ctx, func() boardDrainOutcome { return onLoop(true, preGen) }); !ok {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				return nil, conflict("whiteboard executor is transitioning")
			}
		case <-out.settleCh:
			timer.Stop()
		case <-timer.C:
		}
	}
}
