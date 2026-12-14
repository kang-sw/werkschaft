package wsagent

import (
	"fmt"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

const abnormalExitMarkCap = 1024

type abnormalExitMark struct {
	mark   uint64
	closed bool
}

var (
	abnormalExitMu    sync.Mutex
	abnormalExitMarks = map[*conv]abnormalExitMark{}
	abnormalExitOrder []*conv
)

func isDuplicateAbnormalExit(c *conv, mark uint64, closing bool) bool {
	abnormalExitMu.Lock()
	defer abnormalExitMu.Unlock()
	prev, ok := abnormalExitMarks[c]
	if !ok {
		return false
	}
	if prev.closed {
		return true
	}
	return !closing && mark <= prev.mark
}

func claimAbnormalExit(c *conv, mark uint64, closing bool) bool {
	abnormalExitMu.Lock()
	defer abnormalExitMu.Unlock()
	if prev, ok := abnormalExitMarks[c]; ok {
		if prev.closed || (!closing && mark <= prev.mark) {
			return false
		}
		if prev.mark > mark {
			mark = prev.mark
		}
		abnormalExitMarks[c] = abnormalExitMark{mark: mark, closed: closing}
		return true
	}
	if len(abnormalExitMarks) >= abnormalExitMarkCap {
		pruneAbnormalExitMarksLocked()
	}
	abnormalExitMarks[c] = abnormalExitMark{mark: mark, closed: closing}
	abnormalExitOrder = append(abnormalExitOrder, c)
	return true
}

func pruneAbnormalExitMarksLocked() {
	kept := abnormalExitOrder[:0]
	for _, k := range abnormalExitOrder {
		if k.done != nil {
			select {
			case <-k.done:
				delete(abnormalExitMarks, k)
				continue
			default:
			}
		}
		kept = append(kept, k)
	}
	abnormalExitOrder = kept
	for len(abnormalExitMarks) >= abnormalExitMarkCap && len(abnormalExitOrder) > 0 {
		oldest := abnormalExitOrder[0]
		abnormalExitOrder[0] = nil
		abnormalExitOrder = abnormalExitOrder[1:]
		delete(abnormalExitMarks, oldest)
	}
}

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
// TurnOpen, queued/mail/report state, or holding, returning a send closure
// that commits duplicate protection and delivers the notice once the close
// succeeds.
func (c *conv) prepareAbnormalExit(reason string) func() {
	if c == nil || c.r == nil {
		return nil
	}
	c.mu.Lock()
	rec := c.rec
	parent := rec.Parent
	if rec.Lead || parent == nil || parent.Kind != ParentConversation || parent.ReplyID == "" {
		c.mu.Unlock()
		return nil
	}
	if c.expiring {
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
	mark := max(c.sends, c.voided)
	var eligible bool
	if cancelled {
		// voidCancelled already advanced c.voided = c.sends before calling us.
		eligible = c.voided > c.settled.mark
	} else {
		eligible = rec.TurnOpen ||
			c.sends > max(c.settled.mark, c.voided) ||
			len(rec.Queued) > 0 ||
			len(rec.Mail) > 0 ||
			len(rec.Reports) > 0 ||
			c.holding
	}
	closing := c.closed || !cancelled
	c.mu.Unlock()

	if !eligible || isDuplicateAbnormalExit(c, mark, closing) {
		return nil
	}
	parentRef := *parent
	if c.parentQuotaOrClosed(parentRef, c.r.now().UnixMilli()) {
		return nil
	}
	text := abnormalExitNoticeText(rec, reason)
	return func() {
		if !claimAbnormalExit(c, mark, closing) {
			return
		}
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
		})
	}
	c.signalSettled()
	c.lifecycle("closed")
	if c.rec.CompanionRole != "" && c.r.opts.OnCompanionClose != nil {
		c.r.opts.OnCompanionClose(c.rec.CompanionRole, c.rec.ReplyID, c.rec.WSKey, "close")
	}
}
