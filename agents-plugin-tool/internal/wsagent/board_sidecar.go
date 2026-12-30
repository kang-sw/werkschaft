package wsagent

import (
	"errors"
	"io/fs"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// PlaybookBoardSidecarMarker narrows the worker loadout. It cannot authorize
// board access. MCP checks the daemon-issued marker and current binding.
const PlaybookBoardSidecarMarker = "<!-- ws:playbook board-sidecar=true -->"

// boardSidecarPrivateWSTools is the exact launch surface of the private
// silent.board single-shot workers. They are always busy and must never
// gain "compact" (see routerTool in internal/mcp).
var boardSidecarPrivateWSTools = []string{"whiteboard.update", "whiteboard.query", "whiteboard.explore", "playbook.read", "transcript.search", "transcript.read"}

// BoardSidecarWSTools is the public persistent executor’s complete ws tool
// surface: the private six plus self-compaction.
var BoardSidecarWSTools = append(slices.Clone(boardSidecarPrivateWSTools), "compact")

// boardSidecarDispatchNotice is the inert inbox entry for an owned dispatch.
// The literal prompt stays in persistentTurn until this entry's owned ID is
// delivered; no intent body or replayable frame enters the normal inbox.
const boardSidecarDispatchNotice = "Whiteboard executor dispatch notice."

// ErrBoardSidecarUnavailable allows replacement of an unrecoverable or exhausted child.
// Busy, mismatched and temporarily inaccessible children retain their binding.
var ErrBoardSidecarUnavailable = errors.New("whiteboard executor is closed or missing")

// boardSidecarOpen validates a continuation/replacement request and
// opens the predecessor. A nil error returns the live conversation and
// its lineage check; every cold path is a terminal error here.
func (r *Runner) boardSidecarOpen(caller AgentCaller, childKey, prompt string, turn *OwnedTurn) (*conv, func(Record, bool) error, error) {
	if caller.Parent.Kind != ParentLead || caller.Parent.ReplyID == "" || strings.TrimSpace(childKey) == "" ||
		strings.TrimSpace(prompt) == "" || !turn.isPersistent() {
		return nil, nil, badRequest("whiteboard executor requires a lead, child key, prompt and persistent turn")
	}
	p := turn.persistent
	if p.resolve == nil || p.validate == nil || p.recoverKey == nil || caller.Parent.ReplyID != wsmailbox.ReplyID(caller.PolicyKey) {
		return nil, nil, badRequest("invalid whiteboard executor request")
	}
	if err := p.validate(childKey); err != nil {
		return nil, nil, err
	}
	check := r.boardSidecarCheck(caller, childKey, turn)
	id := wsmailbox.ReplyID(childKey)
	c, err := r.open(id)
	if err != nil {
		if (err == errUnknown || err == errClosed || err == errPiRetired) && !r.isParked(id) && !r.stopping.Load() {
			old, exists := r.recordOf(id)
			if !exists && err != errUnknown {
				return nil, nil, err // transient read of a known, cold record
			}
			if checkErr := check(old, exists); checkErr != nil {
				return nil, nil, checkErr
			}
			return nil, nil, conflict("whiteboard executor is transitioning")
		}
		return nil, nil, err
	}
	return c, check, nil
}

// ContinueBoardSidecar admits one follow-up using ordinary delivery. The
// caller has already checked the board binding. Verify the actual child key
// too, since a mailbox reply ID is only a routing handle.
func (r *Runner) ContinueBoardSidecar(caller AgentCaller, childKey, prompt string, turn *OwnedTurn) error {
	c, check, err := r.boardSidecarOpen(caller, childKey, prompt, turn)
	if err != nil {
		return err
	}
	if !c.do(func() {
		rec := c.record()
		if rec.ClosedAt != "" || rec.RetiredNonRecoverable {
			err = check(rec, true)
			return
		}
		if boardSidecarBusy(c, rec) {
			err = conflict("whiteboard executor is busy")
			return
		}
		if err = check(rec, true); err != nil {
			return
		}
		// Before routing rotation, admission, enqueue or any record write.
		if err = c.refuseBoardMCPNamespace(rec); err == nil {
			err = c.continueBoardSidecar(caller, rec, prompt, turn)
		}
	}) {
		return conflict("whiteboard executor is transitioning")
	}
	return awaitRotation(err)
}

func (c *conv) continueBoardSidecar(caller AgentCaller, rec Record, prompt string, turn *OwnedTurn) error {
	p := turn.persistent
	c.mu.Lock()
	pageBefore := c.pageInputs
	c.mu.Unlock()
	target, err := c.r.boardSidecarTarget(caller, rec, p.resolve)
	if err != nil {
		return err
	}
	if p.exhausted != nil {
		return c.r.boardSidecarExhaustedAction(rec, target)
	}
	if target != nil && c.pooledSummaryEnabled(&compactRequest{target: target}) {
		return c.handoffBoardSidecar(caller, rec, target, prompt, turn, pageBefore)
	}
	if target != nil {
		err = c.rotateBoardSidecar(rec, target)
	}
	return afterRotation(err, func(err error) error {
		if err != nil {
			return err
		}
		if _, _, err := c.r.deliveryAdmission(c); err != nil {
			return err
		}
		return c.sendPersistent(prompt, caller.Parent.ReplyID, turn)
	})
}

// sendPersistent runs on the loop. Check for a competing Send under its
// write locks, then attach ownership before the inbox can observe the send.
func (c *conv) sendPersistent(prompt, sender string, owner *OwnedTurn) error {
	p := owner.persistent
	if p.validate == nil || p.request == "" || p.interruption == nil {
		return badRequest("invalid whiteboard executor request")
	}
	if err := p.validate(c.rec.WSKey); err != nil {
		return err
	}
	// The request lock precedes wmu on the update path.
	report := p.interruption()
	if report == "" || len(report) > maxBoardSidecarReportBytes {
		return badRequest("invalid whiteboard interruption report")
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.mu.Lock()
	// Codex and Pi report -1 when the task count is unknown. As in
	// idleNow, only a positive count represents known background work.
	if c.boardReplace.Load() != nil || c.owned != nil || c.expiring || c.turn || c.bgTasks > 0 || c.holding || c.ownsLiveExec() ||
		c.rec.TurnOpen || c.rec.BoardSidecarRequest != "" && c.rec.BoardSidecarRequest != p.request || c.held != 0 ||
		c.sends > max(c.settled.mark, c.voided) || len(c.rec.Mail)+len(c.rec.Reports)+len(c.rec.Queued) != 0 ||
		(sender != "" && c.spawnPending) || p.admissionPageInputs != nil && c.pageInputs != *p.admissionPageInputs ||
		!owner.persistent.bound.CompareAndSwap(false, true) {
		c.mu.Unlock()
		return conflict("whiteboard executor is busy")
	}
	c.owned = owner
	owner.persistent.prompt = prompt
	owner.persistent.inputMark = c.sends + 1
	name, err := c.enqueueInputLocked(boardSidecarDispatchNotice, false, false, sender, false)
	if err != nil {
		c.owned = nil
		owner.persistent.prompt = ""
		return err
	}
	p.inputName = name
	// The loop cannot drain the notice before this write. The caller never
	// receives an in-flight acknowledgement for an uncheckpointed request.
	next := c.record()
	next.BoardSidecarRequest, next.BoardSidecarMark, next.BoardSidecarJSON = p.request, p.inputMark, p.asJSON
	next.BoardSidecarInterruption = report
	next.BoardSidecarQuota, next.BoardSidecarResetAt = false, 0
	if err := c.writeRecord(next); err != nil {
		if _, err := wsinbox.Cancel(c.inbox, name); err == nil {
			c.inboxMutated(1)
		}
		c.mu.Lock()
		delete(c.deliverySenders, p.inputMark)
		c.voided, c.rec.Voided = p.inputMark, p.inputMark
		c.mu.Unlock()
		c.owned = nil
		p.prompt = ""
		c.refreshHeld()
		return errors.New("could not persist whiteboard executor dispatch")
	}
	c.mu.Lock()
	c.rec.BoardSidecarRequest, c.rec.BoardSidecarMark, c.rec.BoardSidecarJSON = next.BoardSidecarRequest, next.BoardSidecarMark, next.BoardSidecarJSON
	c.rec.BoardSidecarInterruption = report
	c.rec.BoardSidecarQuota, c.rec.BoardSidecarResetAt = false, 0
	c.recordDirty = false
	c.mu.Unlock()
	// The child loop owns the checkpoint and cannot settle before this
	// atomic admission. A failed enqueue or checkpoint never gets here.
	p.warning.Admit()
	p.warning = nil
	p.interruption = nil
	p.exhausted, p.validate, p.resolve, p.recoverKey = nil, nil, nil, nil
	p.admissionPageInputs = nil
	owner.bind(func() {
		c.r.grantWorkLater(func() {
			c.do(func() { c.cancelPersistent(owner) })
		})
	})
	owner.persistent.bindBoardInterrupt(func(level uint32) {
		c.r.grantWorkLater(func() {
			c.do(func() { c.interruptPersistent(owner, level) })
		})
	})
	return nil
}

// Recheck ownership on the loop. A delayed cancellation must never interrupt
// another call or withdraw unrelated messages from the inbox.
func (c *conv) cancelPersistent(owner *OwnedTurn) {
	if p := owner.persistent.pending; p != nil && c.summaryPending == p {
		c.cancelSummaryRotation(errSummaryInterrupted)
		return
	}
	if c.owned != owner || c.closedMirror.Load() || c.pendingSettlement != nil {
		return
	}
	if !c.turn {
		if !c.rec.TurnOpen && c.withdrawPersistentInput() {
			c.settleOrRetry(TurnInterrupted, "cancelled", owner.persistent.inputMark)
		}
		return
	}
	if _, err := c.cancelTurn(); err != nil {
		c.r.logf("whiteboard executor interrupt: %v", err)
		c.stopProcess("")
	}
}

// interruptPersistent is the loop action behind
// OwnedTurn.InterruptBoardSidecar. Level is the claimed dispatch
// level: a queued soft action stays soft, a force action stops a
// still-unsettled active predecessor.
func (c *conv) interruptPersistent(owner *OwnedTurn, level uint32) {
	if level >= boardInterruptLevelForce {
		c.forceInterruptPersistent(owner)
		return
	}
	c.cancelPersistent(owner)
}

// forceInterruptPersistent stops a still-unsettled active predecessor
// process. The same owner, closed-mirror and pending-settlement fences
// as cancelPersistent apply on the loop, so a delayed action after
// settlement (or against a later owner) is a no-op and an in-flight
// settlement always runs to its own result. A predecessor that has not
// started its turn yet takes the ordinary withdraw path.
func (c *conv) forceInterruptPersistent(owner *OwnedTurn) {
	if owner.persistent.pending != nil {
		c.cancelPersistent(owner)
		return
	}
	if c.owned != owner || c.closedMirror.Load() || c.pendingSettlement != nil {
		return
	}
	if !c.turn {
		c.cancelPersistent(owner)
		return
	}
	c.stopProcess("")
}

func (p *persistentTurn) ownsInput(q QueuedInput) bool {
	return len(q.inboxIDs) == 1 && q.inboxIDs[0] == (wsinbox.Record{Name: p.inputName}).ID()
}

// Steering promotes a held entry under a new name while preserving its old ID.
func (p *persistentTurn) trackSteeredInput(rec wsinbox.Record) {
	if p.inputName != "" && rec.Entry.SteeredFrom == (wsinbox.Record{Name: p.inputName}).ID() {
		p.inputName = rec.Name
	}
}

// A dashboard withdrawal can leave unrelated input in the same drain.
// Settle before submitting that input so it cannot inherit this owner.
func (c *conv) persistentInputGone(queue []QueuedInput, covered uint64) bool {
	if !c.owned.isPersistent() || c.rec.TurnOpen {
		return false
	}
	p := c.owned.persistent
	if p.inputName == "" || p.inputMark > covered || slices.ContainsFunc(queue, p.ownsInput) {
		return false
	}
	_, err := wsinbox.ReadHeld(c.inbox, p.inputName)
	return errors.Is(err, fs.ErrNotExist)
}

// Ordinary failed launches retain their input for a later send. Once an
// owned call fails, leaving its prompt there could repeat an old board edit.
func (c *conv) withdrawPersistentInput() bool {
	p := c.owned.persistent
	if p.inputName == "" {
		p.prompt = ""
		return false
	}
	id := (wsinbox.Record{Name: p.inputName}).ID()
	if slices.ContainsFunc(c.rec.Queued, p.ownsInput) {
		if err := c.update(func(rec *Record) {
			rec.Queued = slices.DeleteFunc(slices.Clone(rec.Queued), p.ownsInput)
		}); err != nil {
			c.r.logf("withdraw whiteboard executor input: %v", err)
			return false
		}
	} else {
		original := p.inputName
		_, err := wsinbox.Cancel(c.inbox, p.inputName)
		if errors.Is(err, wsinbox.ErrGone) {
			// Only a missing original needs a lookup; normal cancellation has
			// no additional scan. Never withdraw unrelated held input.
			held, readErr := wsinbox.Held(c.inbox)
			if readErr != nil {
				return false
			}
			for _, rec := range held {
				p.trackSteeredInput(rec)
			}
			if p.inputName != original {
				_, err = wsinbox.Cancel(c.inbox, p.inputName)
			}
		}
		if err == nil {
			c.inboxMutated(1)
		} else if !errors.Is(err, wsinbox.ErrGone) {
			return false
		}
		c.refreshHeld()
	}
	c.mu.Lock()
	delete(c.queuedInboxIDs, id)
	delete(c.deliverySenders, p.inputMark)
	c.mu.Unlock()
	p.inputName = ""
	p.prompt = ""
	return true
}
