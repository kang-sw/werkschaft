package wsagent

import (
	"fmt"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

// finishClose is the rest of a close, once the conversation is marked
// closed. It runs in the loop.
func (c *conv) finishClose() {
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
	c.hold(nil)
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
