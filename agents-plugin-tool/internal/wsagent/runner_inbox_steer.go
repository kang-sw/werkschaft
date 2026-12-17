package wsagent

import "github.com/kang-sw/devenv/internal/wsinbox"

// steer writes steered messages to the process while a turn runs:
// the user marked them to reach the harness now, not at the turn's end.
// They join the running turn, so no turn starts. Messages not marked stay
// held, with no turn running a marked one is an ordinary send (kick), and
// a backend that takes no message mid-turn, or a rejoin that cannot tell
// whether the turn runs (wrapHold), keeps it held.
func (c *conv) steer() {
	if !c.turn || c.proc == nil || c.replaying || c.wrapHold || c.closed || c.hidden || c.compactPending != nil || c.compacting || c.compactCommand || c.turnAlarmCheckOnly {
		return
	}
	if c.released() != "" {
		// A turn that outlived its checkout's release takes no steer; the
		// sender heard the refusal from Deliver or the mail claim.
		return
	}
	if c.compactInternalTurn && !c.hasGenuineSteerOrMail() {
		return
	}
	if !c.rec.Lead {
		c.steerWorker()
		return
	}
	if p, ok := c.proc.(durableSteerProcess); ok && c.rec.DurableTurn != nil {
		c.steerDurableInbox(p)
		return
	}
	ctl := controlsFor(c.proc)
	st := ctl.steer
	if st == nil || c.holdsSteer(ctl) {
		return
	}
	// A system notice (exec, daemon SystemNotice) or scheduled prompt waits
	// out the ws MCP calls in flight on a harness whose steer replaces the
	// running turn (holdsNotices), and non-genuine notices never enter or
	// promote an internal compaction advisory turn; the user's own steered
	// messages still go.
	var take func(wsinbox.Entry) bool
	if c.holdsNotices(ctl) || c.compactInternalTurn {
		take = func(e wsinbox.Entry) bool { return e.EventID == "" && e.Cron == nil && !e.SystemNotice }
	}
	if ctl.confirmSteer {
		c.steerConfirmedLead(st, take)
		return
	}
	c.beginInboxDrain()
	defer c.endInboxDrain()
	recs, _ := c.drainUnconfirmedInbox(true, take)
	c.mu.Lock()
	from := c.drained
	c.mu.Unlock()
	c.inboxMutated(len(recs))
	c.cutoverInstructionLeft(recs)
	parts := recordParts(recs)
	if len(parts) == 0 {
		return
	}
	c.noteSteerWhiteboard(recs)
	text, reservation := c.passiveSteer(c.steerWithDirective(partsText(parts), recs), recs)
	if err := st.Steer(text); err != nil {
		c.compactionAmbientSettled(false)
		if queued := queuedFromRecords(recs, from, true, false); len(queued) > 0 {
			c.update(func(rec *Record) { rec.Queued = append(rec.Queued, queued...) })
		}
		c.setStatus(func() { c.lastErr = "send the steered message: " + err.Error() })
		c.stopProcess("")
		if !c.closed && !c.quitting {
			c.signalInbox()
		}
		return
	}
	c.passive.acceptSteer(reservation)
	c.acceptBoardSteer(c.boardSteerIDs(recs))
	c.applyLive(liveEvents(parts))
	c.compactionAmbientSettled(true)
	if steeredGenuine(recs) {
		c.noteGenuineSteer()
	}
	c.modelWaitSteered()
}

func (c *conv) hasGenuineSteerOrMail() bool {
	c.mu.Lock()
	uninitialized := c.heldKinds == nil
	c.mu.Unlock()
	if uninitialized {
		c.refreshHeld()
	}
	c.mu.Lock()
	genuine := !c.rec.Lead && len(c.rec.Mail) > 0
	for _, kind := range c.heldKinds {
		genuine = genuine || kind.genuineSteer
	}
	claims := c.rec.DurableInboxClaims
	c.mu.Unlock()
	if genuine {
		return true
	}
	if len(claims) > 0 && c.r.durableProcess(c.rec.Backend) {
		if pending, claimErr := wsinbox.PendingClaims(c.inbox, claims); claimErr == nil {
			for _, rec := range pending {
				if rec.Entry.Steer && rec.Entry.Command == nil && rec.Entry.EventID == "" && rec.Entry.Cron == nil && !rec.Entry.SystemNotice {
					return true
				}
			}
		}
	}
	return false
}
