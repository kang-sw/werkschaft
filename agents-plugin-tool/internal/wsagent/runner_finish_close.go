package wsagent

import (
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

func abnormalExitNoticeText(rec Record, reason string) string {
	norm := strings.Join(strings.Fields(reason), " ")
	if norm == "" {
		norm = "exited abnormally"
	}
	label := strings.Join(strings.Fields(rec.Label), " ")
	addr := AgentAddress(rec.ReplyID)
	if label != "" {
		return fmt.Sprintf("child %s (%s) exited before normal settlement (%s)", label, addr, norm)
	}
	return fmt.Sprintf("child %s exited before normal settlement (%s)", addr, norm)
}

func (c *conv) parentQuotaOrClosed(parent ParentRef, nowMs int64) bool {
	if c.r == nil || parent.ReplyID == "" || parent.ReplyID == c.id {
		return true
	}
	if p := c.r.resident(parent.ReplyID); p != nil {
		v := p.quotaView()
		return v.closed || c.r.quotaExhausted(v, nowMs)
	}
	c.r.mu.Lock()
	parked := c.r.parked[parent.ReplyID]
	rec, hasClosed := c.r.closedRecordLocked(parent.ReplyID)
	c.r.mu.Unlock()
	if !hasClosed {
		return false
	}
	if !parked && rec.ClosedAt != "" {
		return true
	}
	v := quotaView{
		lead:          rec.Lead,
		qc:            cloneQuotaContinuation(rec.QuotaContinuation),
		backend:       rec.Backend,
		model:         rec.Model,
		accountSlotID: rec.AccountSlotID,
		rec:           rec,
	}
	return c.r.quotaExhausted(v, nowMs)
}

// notifyAbnormalExit posts a one-line system mailbox notice to a
// ParentConversation parent when a child exits abnormally or has unsettled
// sends voided before normal settlement.
func (c *conv) notifyAbnormalExit(reason string) {
	if send := c.prepareAbnormalExit(reason); send != nil {
		send()
	}
}

// prepareAbnormalExit snapshots abnormal-exit eligibility before close clears
// TurnOpen, returning a send closure that marks close notification under c.mu
// and delivers the notice once the close succeeds.
func (c *conv) prepareAbnormalExit(reason string) func() {
	if c == nil || c.r == nil || c.silent != nil {
		return nil
	}
	c.mu.Lock()
	rec := c.rec
	parent := rec.Parent
	if rec.Lead || parent == nil || parent.Kind != ParentConversation || parent.ReplyID == "" {
		c.mu.Unlock()
		return nil
	}
	if c.expiring || c.abnormalCloseNotified {
		c.mu.Unlock()
		return nil
	}
	if c.owned != nil {
		switch c.owned.state.Load() {
		case ownedInline, ownedCancelled:
			c.mu.Unlock()
			return nil
		}
	}
	cancelled := reason == "cancelled"
	var eligible bool
	var cancelledMark uint64
	if cancelled {
		// voidCancelled already advanced c.voided = c.sends before calling us.
		cancelledMark = c.voided
		eligible = cancelledMark > c.settled.mark
	} else {
		eligible = rec.TurnOpen || c.sends > max(c.settled.mark, c.voided)
	}
	c.mu.Unlock()

	if !eligible {
		return nil
	}
	parentRef := *parent
	if c.parentQuotaOrClosed(parentRef, c.r.now().UnixMilli()) {
		return nil
	}
	text := abnormalExitNoticeText(rec, reason)
	return func() {
		c.mu.Lock()
		if c.abnormalCloseNotified {
			c.mu.Unlock()
			return
		}
		if cancelled {
			if cancelledMark <= c.cancelledNoticeMark {
				c.mu.Unlock()
				return
			}
			c.cancelledNoticeMark = cancelledMark
		} else {
			c.abnormalCloseNotified = true
		}
		c.mu.Unlock()
		if c.parentQuotaOrClosed(parentRef, c.r.now().UnixMilli()) {
			return
		}
		_ = c.r.postParentNotice(parentRef, text)
	}
}

// finishClose is the rest of a close, once the conversation is marked
// closed. It runs in the loop.
func (c *conv) finishClose() {
	c.notifyAbnormalExit("closed")
	c.mu.Lock()
	if c.holding || c.holdingShell {
		c.holding, c.holdingShell = false, false
		c.syncStateLocked()
	}
	c.mu.Unlock()
	if c.rec.Lead && c.rec.Parent == nil {
		if err := c.r.computerUse.CloseConversation(c.rec.ReplyID, c.r.opts.Dir); err != nil {
			fmt.Fprintf(c.r.opts.Log, "agent %s: computer use cleanup: %v\n", c.rec.ReplyID, err)
		}
	}
	c.r.cascadeGrantsLater(c.rec.ReplyID)
	if c.rec.Lead && c.rec.Parent == nil && !c.replaying && c.r.opts.OnLeadClosed != nil {
		c.r.opts.OnLeadClosed(c.rec.ReplyID)
	}
	c.stopQuotaTimer()
	c.stopIdleCompactionNudgeTimer()
	c.stopMailDebounce()
	c.syncHost(false)
	c.stopProcess("")
	if c.r.escalations != nil {
		c.r.escalations.forgetRoot(c.rec.ReplyID)
	}
	if !c.rec.Lead && c.proc == nil && c.rec.HolderID == "" {
		rec := c.record()
		if c.r.discardChildNativeSession(&rec, c.r.opts.Now()) {
			c.update(func(r *Record) { r.NativeDiscardedAt = rec.NativeDiscardedAt })
		}
	}
	if len(c.rec.Mail) > 0 || len(c.rec.Reports) > 0 {
		c.parkedReports = 0
		c.update(func(rec *Record) { rec.Mail, rec.Reports = nil, nil })
	}
	c.heldSenders = nil
	c.r.revokeToken(c.rec.ReplyID)
	if c.r.opts.OnRevokeDaemonGrants != nil {
		c.r.opts.OnRevokeDaemonGrants(c.rec.ReplyID)
	}
	c.collectionClosed()
	c.dropHeld()
	_ = wsinbox.DiscardClaims(c.inbox)
	c.live.setAdapter("")
	c.writeRegistration()
	if c.rec.TurnOpen {
		c.update(func(rec *Record) {
			finishActiveTurn(rec, c.r.opts.Now().UnixMilli())
			rec.TurnOpen = false
			// Terminal close: TurnOpen=false alone would leak the open union
			// segment (finishActiveTurn preserves it for wait reconciliation),
			// so settle it into ActiveMs in this same write. Rows closed by
			// durable_close already settled and have no segment left.
			settleActivitySegment(rec, c.r.opts.Now().UnixMilli())
		})
	} else if c.rec.ActivityStartedAt != 0 {
		// The turn already closed but a wait segment survived it; this
		// terminal close is its settlement point.
		c.update(func(rec *Record) {
			settleActivitySegment(rec, c.r.opts.Now().UnixMilli())
		})
	}
	c.signalSettled()
	c.lifecycle("closed")
	if c.rec.CompanionRole != "" && c.r.opts.OnCompanionClose != nil {
		c.r.opts.OnCompanionClose(c.rec.CompanionRole, c.rec.ReplyID, c.rec.WSKey, "close")
	}
}
