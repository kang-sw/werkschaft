package wsagent

import (
	"errors"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// boardReplacement guards one predecessor executor against new work while
// its replacement spawns. It is published on the predecessor's loop under
// wmu+mu after the complete busy checks pass, so no writer admitted
// before the guard can hide behind coverage stamps either. While it is
// held the loop keeps inbox, mail and harness events queued (the guard's
// done channel wakes the select when it clears), Send/Deliver/PageInput
// refuse at their write locks, and compaction, harness switches, parking
// and expiry decline. Requests (act, hence CloseConversation and
// shutdown) stay live, mirroring boardRoute without blocking act.
// Release is idempotent, never waits on the loop, and re-signals inbox
// and mail so queued work resumes on a predecessor that stays bound.
type boardReplacement struct {
	childKey string
	done     chan struct{}
	once     sync.Once
}

func (c *conv) boardReplacementRelease(g *boardReplacement) func() {
	return func() {
		g.once.Do(func() {
			c.boardReplace.CompareAndSwap(g, nil)
			close(g.done)
			c.signalInbox()
			c.signalMail()
		})
	}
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

// boardReplaceWriterBusyLocked is sendPersistent's busy predicate widened
// for reservation: it runs under wmu+mu on the loop, so admissions queued
// behind those locks either landed before it (visible here) or run after
// the guard is published and refuse there. pageBefore is the PageInput
// counter at loop entry; PageInput stamps it without held/sends coverage,
// so any advance means a writer raced the reservation. Unprocessed
// inbox/mail signals and unread inbox entries are busy by the same token:
// their handlers have not run yet, so coverage stamps cannot prove them
// settled. Caller holds wmu and mu.
func (c *conv) boardReplaceWriterBusyLocked(pageBefore uint64) bool {
	if c.boardReplace.Load() != nil || c.closed || c.owned != nil || c.recoveringBoardSidecar ||
		c.expiring || c.turn || c.bgTasks > 0 || c.holding || c.ownsLiveExec() ||
		c.rec.TurnOpen || c.rec.BoardSidecarRequest != "" || c.held != 0 ||
		c.sends > max(c.settled.mark, c.voided) || len(c.rec.Mail)+len(c.rec.Reports)+len(c.rec.Queued) != 0 ||
		c.spawnPending || c.pageInputs != pageBefore || len(c.approvals) != 0 ||
		len(c.inboxC) != 0 || len(c.mailC) != 0 {
		return true
	}
	return c.hasFreshDiskHeldLocked()
}

// ReserveBoardSidecarReplacement guards an idle predecessor for the
// prompt-mismatch fresh-spawn path instead of ContinueBoardSidecar. The
// caller must hold the returned release (when non-nil) across the whole
// render, spawn, binding CAS and predecessor retirement, and defer it on
// every path; the predecessor stays reusable when a failure releases it.
//
// Results: (release, nil) guards a live idle predecessor (an exhausted
// one included: the exhausted record rides the owned turn into creation's
// quota gate, so no quota check is bypassed). (release,
// ErrBoardSidecarUnavailable) guards a live predecessor whose credential
// recovery already failed closed (a pruned proof); it still takes the
// ordinary missing/closed fall-through to a fresh spawn, but the guard
// keeps the live loop from taking new work meanwhile. (nil, Err...) with
// no live conversation is the existing missing/closed path. Busy and
// transitioning predecessors keep Continue's conflicts; lineage and
// proof failures keep Continue's errors. The prompt is validated for
// parity with continuation; the dispatch prompt itself belongs to the
// fresh spawn. No in-place route rotation ever happens here.
func (r *Runner) ReserveBoardSidecarReplacement(caller AgentCaller, childKey, prompt string, turn *OwnedTurn) (func(), error) {
	if caller.Parent.Kind != ParentLead || caller.Parent.ReplyID == "" || strings.TrimSpace(childKey) == "" ||
		strings.TrimSpace(prompt) == "" || !turn.isPersistent() {
		return nil, badRequest("whiteboard executor requires a lead, child key, prompt and persistent turn")
	}
	p := turn.persistent
	if p.resolve == nil || p.validate == nil || p.recoverKey == nil || caller.Parent.ReplyID != wsmailbox.ReplyID(caller.PolicyKey) {
		return nil, badRequest("invalid whiteboard executor request")
	}
	if err := p.validate(childKey); err != nil {
		return nil, err
	}
	check := r.boardSidecarCheck(caller, childKey, turn)
	id := wsmailbox.ReplyID(childKey)
	c, err := r.open(id)
	if err != nil {
		if (err == errUnknown || err == errClosed || err == errPiRetired) && !r.isParked(id) && !r.stopping.Load() {
			old, exists := r.recordOf(id)
			if !exists && err != errUnknown {
				return nil, err // transient read of a known, cold record
			}
			if checkErr := check(old, exists); checkErr != nil {
				return nil, checkErr
			}
			// A concurrent reopen published a live record. Don't replace it.
			return nil, conflict("whiteboard executor is transitioning")
		}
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
		c.wmu.Lock()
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
