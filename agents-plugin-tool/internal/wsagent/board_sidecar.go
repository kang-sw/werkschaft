package wsagent

import (
	"errors"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// PlaybookBoardSidecarMarker narrows the worker loadout. It cannot authorize
// board access. MCP checks the daemon-issued marker and current binding.
const PlaybookBoardSidecarMarker = "<!-- ws:playbook board-sidecar=true -->"

// BoardSidecarWSTools is the executor’s complete ws tool surface.
var BoardSidecarWSTools = []string{"whiteboard.update", "whiteboard.query", "whiteboard.explore", "playbook.read"}

// ErrBoardSidecarUnavailable identifies a missing or closed conversation.
// Busy, mismatched and temporarily inaccessible children retain their binding.
var ErrBoardSidecarUnavailable = errors.New("whiteboard executor is closed or missing")

// ContinueBoardSidecar admits one follow-up using ordinary delivery. The
// caller has already checked the board binding. Verify the actual child key
// too, since a mailbox reply ID is only a routing handle.
func (r *Runner) ContinueBoardSidecar(caller AgentCaller, childKey, prompt string, turn *OwnedTurn) error {
	if caller.Parent.Kind != ParentLead || caller.Parent.ReplyID == "" || strings.TrimSpace(childKey) == "" ||
		strings.TrimSpace(prompt) == "" || !turn.isPersistent() {
		return badRequest("whiteboard executor requires a lead, child key, prompt and persistent turn")
	}
	id := wsmailbox.ReplyID(childKey)
	c, err := r.open(id)
	if err != nil {
		if (err == errUnknown || err == errClosed) && !r.isParked(id) && !r.stopping.Load() {
			return ErrBoardSidecarUnavailable
		}
		return err
	}
	if !c.do(func() {
		rec := c.record()
		switch {
		case rec.WSKey != childKey || rec.Parent == nil || *rec.Parent != caller.Parent || rec.Lead ||
			rec.Playbook != "whiteboard-executor" || rec.CloseAfterReport:
			err = badRequest("whiteboard executor does not match this lead")
		case rec.ClosedAt != "":
			err = ErrBoardSidecarUnavailable
		case c.owned != nil || !c.canKick() || c.hasPendingKick() || c.compacting || c.compactCommand ||
			c.compactPending != nil || c.compactResume || c.summaryPending != nil || c.wrapHold ||
			c.modelWaitBackoffC != nil || c.hasQuotaContinuation() || len(c.approvals) != 0:
			err = conflict("whiteboard executor is busy")
		default:
			if _, _, err = r.deliveryAdmission(c); err == nil {
				err = c.sendPersistent(prompt, caller.Parent.ReplyID, turn)
			}
		}
	}) {
		if c.record().ClosedAt != "" {
			return ErrBoardSidecarUnavailable
		}
		return conflict("whiteboard executor is transitioning")
	}
	return err
}

// sendPersistent runs on the loop. Check for a competing Send under its
// write locks, then attach ownership before the inbox can observe the send.
func (c *conv) sendPersistent(prompt, sender string, owner *OwnedTurn) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.mu.Lock()
	if c.owned != nil || c.expiring || c.workingLocked() || c.rec.TurnOpen || c.held != 0 ||
		c.sends > max(c.settled.mark, c.voided) || len(c.rec.Mail)+len(c.rec.Reports)+len(c.rec.Queued) != 0 ||
		(sender != "" && c.spawnPending) || !owner.persistent.bound.CompareAndSwap(false, true) {
		c.mu.Unlock()
		return conflict("whiteboard executor is busy")
	}
	c.owned = owner
	owner.persistent.inputMark = c.sends + 1
	name, err := c.enqueueInputLocked(prompt, false, false, sender, false)
	if err != nil {
		c.owned = nil
		return err
	}
	owner.persistent.inputName = name
	owner.bind(func() {
		c.r.grantWorkLater(func() {
			c.do(func() { c.cancelPersistent(owner) })
		})
	})
	return nil
}

// Recheck ownership on the loop. A delayed cancellation must never interrupt
// another call or withdraw unrelated messages from the inbox.
func (c *conv) cancelPersistent(owner *OwnedTurn) {
	if c.owned != owner || c.closed || c.pendingSettlement != nil {
		return
	}
	if !c.turn {
		if c.withdrawPersistentInput() {
			c.settleOrRetry(TurnInterrupted, "cancelled", owner.persistent.inputMark)
		}
		return
	}
	if _, err := c.cancelTurn(); err != nil {
		c.r.logf("whiteboard executor interrupt: %v", err)
		c.stopProcess("")
	}
}

// Ordinary failed launches retain their input for a later send. Once an
// owned call fails, leaving its prompt there could repeat an old board edit.
func (c *conv) withdrawPersistentInput() bool {
	p := c.owned.persistent
	if p.inputName == "" {
		return false
	}
	id := (wsinbox.Record{Name: p.inputName}).ID()
	queued := func(q QueuedInput) bool { return len(q.inboxIDs) == 1 && q.inboxIDs[0] == id }
	if slices.ContainsFunc(c.rec.Queued, queued) {
		if err := c.update(func(rec *Record) {
			rec.Queued = slices.DeleteFunc(slices.Clone(rec.Queued), queued)
		}); err != nil {
			c.r.logf("withdraw whiteboard executor input: %v", err)
			return false
		}
	} else {
		if _, err := wsinbox.Cancel(c.inbox, p.inputName); err != nil {
			return false
		}
		c.inboxMutated(1)
		c.refreshHeld()
	}
	c.mu.Lock()
	delete(c.queuedInboxIDs, id)
	delete(c.deliverySenders, p.inputMark)
	c.mu.Unlock()
	p.inputName = ""
	return true
}
