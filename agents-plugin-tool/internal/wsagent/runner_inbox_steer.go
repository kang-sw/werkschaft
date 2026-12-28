package wsagent

import (
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

// steer writes steered messages to the process while a turn runs:
// the user marked them to reach the harness now, not at the turn's end.
// They join the running turn, so no turn starts. Messages not marked stay
// held, with no turn running a marked one is an ordinary send (kick), and
// a backend that takes no message mid-turn, or a rejoin that cannot tell
// whether the turn runs (wrapHold), keeps it held.
func (c *conv) steer() {
	c.retrySteerClaims()
	if !c.turn || c.proc == nil || c.replaying || c.wrapHold || c.closedMirror.Load() || c.hiddenMirror.Load() || c.compactPending != nil || c.compacting || c.compactCommand || c.frozenCut() || c.unansweredSavePending || c.turnAlarmCheckOnly {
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
	if !ctl.confirmSteer {
		c.beginInboxDrain()
		defer c.endInboxDrain()
	}
	recs, _, _ := c.claimSteerInputs(take)
	c.prepareStaged(recs)
	c.inboxMutated(len(recs))
	c.cutoverInstructionLeft(recs)
	if len(recs) == 0 {
		return
	}
	parts := recordParts(recs)
	names := steerClaimNames(recs)
	if len(parts) == 0 {
		c.finishSteerClaims(names, true)
		return
	}
	queued := queuedFromRecords(recs, c.drained, true, true)
	clean := partsText(parts)
	text, reservation := c.passiveSteer(c.steerWithDirective(clean), recs)
	s := steeredReport{Text: text, Queued: queued, InboxClaims: names, passive: reservation, AmbientID: newReportID()}
	if text != clean {
		s.Clean = clean
	}
	if ctl.confirmSteer {
		c.steerSeq++
		s.Seq = c.steerSeq
		c.compactionAmbientSteerQueued(s.AmbientID)
		c.steered = append(c.steered, s)
		if c.steerLive == nil {
			c.steerLive = map[int][]wslive.Event{}
		}
		c.steerLive[s.Seq] = liveEvents(parts)
	}
	genuine := steeredGenuine(recs)
	var err error
	if ctl.confirmSteer || genuine {
		err = c.update(func(rec *Record) {
			if ctl.confirmSteer {
				c.applySteeredRecord(rec)
			}
			if genuine {
				rec.stageUnanswered([]unansweredInput{inboxCandidate(s.AmbientID, s.Seq, queued)})
			}
		})
	}
	if err == nil {
		err = c.submitNativeSteer(st, text)
	}
	if err != nil {
		if ctl.confirmSteer {
			// The process will stop. Recover earlier in-flight steers
			// before this one, preserving their original FIFO.
			c.requeueSteered()
		} else {
			c.compactionAmbientSettled(false)
			c.update(func(rec *Record) {
				if genuine {
					rec.settleUnanswered(len(rec.UnansweredInputs.Entries)-1, 1, 0)
				}
				rec.Queued = append(rec.Queued, queued...)
			})
		}
		c.setStatus(func() { c.lastErr = "send the steered message: " + err.Error() })
		c.stopProcess("")
		if !c.closedMirror.Load() && !c.quitting {
			c.signalInbox()
		}
		return
	}
	if genuine {
		c.noteGenuineSteer()
	}
	if !ctl.confirmSteer {
		c.acceptStaged(stagedRecordIDs(recs))
		ids := c.boardSteerIDs(recs)
		err := c.update(func(rec *Record) {
			if genuine {
				rec.settleUnanswered(len(rec.UnansweredInputs.Entries)-1, 1, 1)
			}
			if delivered := c.stageBoardSteer(rec, ids); len(delivered) > 0 {
				c.setBoardDeliveriesLocked(delivered)
			}
		})
		c.passive.acceptSteer(reservation)
		c.finishSteerReceipt(names, liveEvents(parts), err == nil, false)
		c.compactionAmbientSettled(true)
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
