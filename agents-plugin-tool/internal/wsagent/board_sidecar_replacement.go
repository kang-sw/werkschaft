package wsagent

import (
	"errors"
	"sync"
)

// boardReplacement guards one predecessor against new work while its
// replacement spawns. Published on the predecessor loop under wmu+mu;
// while held the loop keeps inbox, mail and harness events queued and
// writers refuse at their write locks, but act-based requests stay live
// so retirement and close remain usable. Handlers that consume a wake
// while guarded simply requeue it (signalInbox/signalMail): the loop
// masks those channels while the guard is held, so the requeued token
// stays queued without spinning, and release re-enables the channels
// for it. No suppressed flags: a handler racing release can only add
// a coalesced token, never lose one.
type boardReplacement struct {
	childKey string
	done     chan struct{}
}

// boardReplacementRelease clears the guard exactly once: only the
// caller whose CAS wins requeues both signals and closes done, in
// that order, so the loop's next select iteration observes the guard
// gone with the wakes already queued.
func (c *conv) boardReplacementRelease(g *boardReplacement) func() {
	return sync.OnceFunc(func() {
		if c.boardReplace.CompareAndSwap(g, nil) {
			c.signalInbox()
			c.signalMail()
			close(g.done)
		}
	})
}

// boardSidecarCheck is the lineage, recovery and exhaustion check shared
// by continuation and replacement reservation. It records an exhausted
// predecessor on the owned turn so a fresh spawn still passes the
// ordinary quota gate in creation; it never rotates or dispatches.
func (r *Runner) boardSidecarCheck(caller AgentCaller, childKey string, turn *OwnedTurn) func(rec Record, exists bool) error {
	p := turn.persistent
	return func(rec Record, exists bool) error {
		if exists && (!rec.BoardSidecarFor(caller.PolicyKey, childKey) || *rec.Parent != caller.Parent) {
			return badRequest("whiteboard executor does not match this lead")
		}
		if exists && r.sidecarExhausted(rec) {
			p.exhausted = &rec
		}
		if err := p.recoverKey(rec); err != nil {
			return err
		}
		if !exists || rec.ClosedAt != "" || rec.RetiredNonRecoverable {
			return ErrBoardSidecarUnavailable
		}
		return nil
	}
}

// boardSidecarBusy is the serialized-loop busy predicate continuation
// admits under. A held replacement guard counts as busy for every other
// admission, competing continuation included. Runs on the loop.
func boardSidecarBusy(c *conv, rec Record) bool {
	return c.boardReplace.Load() != nil || c.owned != nil || c.recoveringBoardSidecar ||
		rec.BoardSidecarRequest != "" || !c.canKick() || c.hasPendingKick() ||
		c.compacting || c.compactCommand || c.compactPending != nil || c.compactResume ||
		c.summaryPending != nil || c.wrapHold || c.modelWaitBackoffC != nil ||
		c.hasQuotaContinuation() || len(c.approvals) != 0
}

// boardReplaceWriterBusyLocked rechecks sendPersistent's busy predicate
// under wmu+mu on the loop: writers queued behind those locks either
// landed before it (visible here) or run after publication and refuse.
// pageBefore is the PageInput counter at loop entry; PageInput stamps it
// without held/sends coverage, so any advance means a writer raced the
// reservation. The boardModeBusy fields are shared via
// boardModeBusyLocked; the rest is sendPersistent's writer set plus the
// queued signal channels. Memory only: no inbox disk scan. Caller holds
// wmu and mu.
func (c *conv) boardReplaceWriterBusyLocked(pageBefore uint64) bool {
	return c.boardModeBusyLocked() ||
		c.closed || c.parkedOut || c.owned != nil || c.recoveringBoardSidecar ||
		c.spawning || c.replaying || c.pendingSettlement != nil || c.heldExec != 0 ||
		c.sends > max(c.settled.mark, c.voided) || len(c.rec.Reports) != 0 ||
		c.spawnPending || c.pageInputs != pageBefore ||
		len(c.inboxC) != 0 || len(c.mailC) != 0 || len(c.events) != 0 ||
		c.mailDebounce.armed.Load()
}

// ReserveBoardSidecarReplacement guards an idle predecessor for the
// fresh-spawn path instead of ContinueBoardSidecar. Hold the returned
// release (when non-nil) across render, spawn, binding CAS and
// retirement, deferring it on every path; failure leaves the
// predecessor reusable. (release, nil) guards a live idle predecessor,
// exhausted included (its record still rides the turn into creation's
// quota gate). (release, ErrBoardSidecarUnavailable) guards a live
// predecessor whose credential recovery failed closed. No live
// conversation yields (nil, Err...) on the ordinary missing/closed
// path. Busy/transitioning keep Continue's conflicts; no rotation here.
func (r *Runner) ReserveBoardSidecarReplacement(caller AgentCaller, childKey, prompt string, turn *OwnedTurn) (func(), error) {
	c, check, err := r.boardSidecarOpen(caller, childKey, prompt, turn)
	if err != nil {
		return nil, err
	}
	var release func()
	var guardErr error
	if !c.do(func() {
		rec := c.record()
		if c.closed || rec.ClosedAt != "" || rec.RetiredNonRecoverable {
			guardErr = check(rec, true)
			return
		}
		// Busy first, exactly as continuation: an unprocessed mail
		// debounce or a mail signal already queued means the
		// predecessor is about to claim work.
		if boardSidecarBusy(c, rec) || c.mailDebounce.armed.Load() || len(c.mailC) != 0 {
			guardErr = conflict("whiteboard executor is busy")
			return
		}
		checkErr := check(rec, true)
		if checkErr != nil && !errors.Is(checkErr, ErrBoardSidecarUnavailable) {
			guardErr = checkErr
			return
		}
		c.mu.Lock()
		pageBefore := c.pageInputs
		c.mu.Unlock()
		// Never block the loop on wmu: a concurrent writer holding it
		// is itself admission work in flight, so it counts as busy.
		// A writer that lands before publication is visible under the
		// locks below; one queued behind them refuses after it.
		if !c.wmu.TryLock() {
			guardErr = conflict("whiteboard executor is busy")
			return
		}
		c.mu.Lock()
		if c.boardReplaceWriterBusyLocked(pageBefore) {
			c.mu.Unlock()
			c.wmu.Unlock()
			guardErr = conflict("whiteboard executor is busy")
			return
		}
		g := &boardReplacement{childKey: childKey, done: make(chan struct{})}
		if !c.boardReplace.CompareAndSwap(nil, g) {
			c.mu.Unlock()
			c.wmu.Unlock()
			guardErr = conflict("whiteboard executor is busy")
			return
		}
		c.mu.Unlock()
		c.wmu.Unlock()
		release = c.boardReplacementRelease(g)
		// nil, or ErrBoardSidecarUnavailable for a live predecessor
		// whose credential recovery failed closed (pruned proof).
		guardErr = checkErr
	}) {
		return nil, conflict("whiteboard executor is transitioning")
	}
	if release == nil {
		return nil, awaitRotation(guardErr)
	}
	return release, guardErr
}
