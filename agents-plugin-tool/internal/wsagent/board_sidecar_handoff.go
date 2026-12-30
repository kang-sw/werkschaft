package wsagent

import (
	"context"
	"errors"
)

// handoffBoardSidecar reserves the input boundary before inference. The guard
// bars ordinary writers, but unlike a replacement reservation still observes
// the old holder's EOF and epoch changes. No prompt enters the inbox yet.
func (c *conv) handoffBoardSidecar(caller AgentCaller, rec Record, target *harnessTarget, prompt string, owner *OwnedTurn, pageBefore uint64) error {
	t := owner.persistent
	if t.request == "" || t.interruption == nil || t.validate == nil {
		return badRequest("invalid whiteboard executor request")
	}
	report := t.interruption()
	if report == "" || len(report) > maxBoardSidecarReportBytes {
		return badRequest("invalid whiteboard interruption report")
	}
	if !c.wmu.TryLock() {
		return conflict("whiteboard executor is busy")
	}
	c.mu.Lock()
	if c.boardReplaceWriterBusyLocked(pageBefore) {
		c.mu.Unlock()
		c.wmu.Unlock()
		return conflict("whiteboard executor is busy")
	}
	g := &boardReplacement{childKey: rec.WSKey, done: make(chan struct{}), handoff: true}
	if !c.boardReplace.CompareAndSwap(nil, g) {
		c.mu.Unlock()
		c.wmu.Unlock()
		return conflict("whiteboard executor is busy")
	}
	t.inputMark = c.sends
	t.admissionPageInputs = &pageBefore
	c.mu.Unlock()
	release := c.boardReplacementRelease(g)
	next := c.record()
	next.BoardSidecarRequest, next.BoardSidecarMark, next.BoardSidecarJSON = t.request, t.inputMark, t.asJSON
	next.BoardSidecarInterruption = report
	if err := c.writeRecord(next); err != nil {
		release()
		c.wmu.Unlock()
		return errors.New("could not persist whiteboard executor dispatch")
	}
	c.mu.Lock()
	c.rec.BoardSidecarRequest, c.rec.BoardSidecarMark, c.rec.BoardSidecarJSON = t.request, t.inputMark, t.asJSON
	c.rec.BoardSidecarInterruption = report
	c.recordDirty = false
	c.mu.Unlock()
	c.wmu.Unlock()

	validate := func() error {
		if t.context.Err() != nil || owner.state.Load() == ownedCancelled || t.boardInterruptLevel.Load() != 0 {
			return errSummaryInterrupted
		}
		if c.boardReplace.Load() != g || c.record().BoardSidecarRequest != t.request {
			return conflict("whiteboard executor binding changed")
		}
		return t.validate(rec.WSKey)
	}
	// Retirement can wait on a holder; recheck cancellation and the live
	// binding again immediately before starting its replacement.
	target.beforeLaunch = validate
	err := c.rotateBoardSidecar(rec, target)
	pending := rotationPending(err)
	if pending == nil {
		// Unwired/zero-delta rotations keep synchronous admission. If the
		// rotation fails, no successful admission has escaped to the caller.
		release()
		if err == nil {
			err = c.sendPersistent(prompt, caller.Parent.ReplyID, owner)
		}
		if err != nil {
			return errors.Join(err, c.retireBoardSidecarDelivery())
		}
		return nil
	}
	t.pending = pending
	stopCancel := context.AfterFunc(t.context, func() { pending.cancel(errSummaryInterrupted) })
	finished := false // actor-owned, shared by after and abort
	settle := func(status string, err error) {
		if finished {
			return
		}
		finished = true
		stopCancel()
		t.pending = nil
		release()
		c.compactCommand, c.compactResume, c.compactResumeInternal = false, false, false
		c.compactOrigin = ""
		c.failStartedRotation(c.compacting, err)
		c.finishAlarmCompactionBoundary()
		c.publishCompaction(false)
		if c.refreshHolding() {
			c.watched()
		}
		// Reuse ordinary checkpoint retries, result preparation, inline/mail
		// routing and reservation release even though no input was submitted.
		c.owned = owner
		c.settleOrRetry(status, err.Error(), t.inputMark)
	}
	pending.before = func() error {
		if err := validate(); err != nil {
			return err
		}
		// The guard excludes new input. A holder-initiated turn belongs to
		// the predecessor and is retired with it, not a competing dispatch.
		if c.bgTasks > 0 || c.ownsLiveExec() || c.pendingSettlement != nil || c.owned != nil {
			return conflict("whiteboard executor is busy")
		}
		_, _, err := c.r.deliveryAdmission(c)
		return err
	}
	pending.abort = append(pending.abort, func() { settle(TurnInterrupted, errSummaryInterrupted) })
	afterRotation(pending, func(err error) error {
		if finished {
			return err
		}
		if err == nil {
			err = pending.before()
		}
		if err == nil {
			// The actor cannot drain between guard release and send. A writer
			// racing that boundary is still refused by sendPersistent's locks.
			release()
			err = c.sendPersistent(prompt, caller.Parent.ReplyID, owner)
		}
		if err != nil {
			status := TurnFailed
			if errors.Is(err, context.Canceled) {
				status = TurnInterrupted
			}
			settle(status, err)
		} else {
			finished = true
			stopCancel()
			t.pending = nil
		}
		return err
	})
	t.warning.Admit()
	owner.bind(func() {
		c.r.grantWorkLater(func() { c.do(func() { c.cancelPersistent(owner) }) })
	})
	t.bindBoardInterrupt(func(uint32) {
		c.r.grantWorkLater(func() { c.do(func() { c.cancelPersistent(owner) }) })
	})
	// All callbacks and the durable interruption record are installed before
	// c.do releases admission; the public API does not await this rotation.
	return nil
}
