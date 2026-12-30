package wsagent

import (
	"errors"
	"fmt"
	"strings"
)

func (c *conv) recoverACPAfterReplay() bool {
	// Live failures must reach handle in channel order: the mapper may already
	// have observed one beyond ReplayDone and buffered reply/tool events.
	if dead := deadACPFailure(c.proc); dead != nil && dead.replayed {
		c.handle(Event{Fatal: dead})
		// A restored continuation holds the replay tail until its turn ends.
		// Retirement alone must fall through so replayDone drains queued work.
		return c.turn
	}
	return false
}

// A synchronous control caller may stop the process before draining its Fatal
// event (applySettings does this on rejected controls). Retain invalidation on
// that teardown too, so a subsequent launch cannot resume the dead sid.
func (c *conv) rememberDeadACP(proc Process) {
	if dead := deadACPFailure(proc); dead != nil {
		c.update(func(rec *Record) { rec.SessionID, rec.SessionFile = "", "" })
		if c.closedMirror.Load() {
			return
		}
		if c.sessionRecoveryWired() {
			resume := (c.quitting || c.r.stopping.Load()) && c.turn && !c.interruptAsked
			if err := c.stageSessionRecovery(acpRecoveryTriggerPath, dead.acceptedInput(), resume); err != nil {
				c.setStatus(func() { c.lastErr = "stage ACP recovery: " + err.Error() })
			}
		} else {
			// Close must not wait for evidence barriers or fallback rendering.
			// Preserve the synchronous mechanical fold at the next actual start.
			c.acpRecoveryDeferred = true
		}
	}
}

func (c *conv) queueACPRecoveryRestore() {
	if c.sessionRecoveryWired() {
		if err := c.stageSessionRecovery(acpRecoveryTriggerPath, nil, false); err != nil {
			c.setStatus(func() { c.lastErr = "stage ACP recovery: " + err.Error() })
		}
		return
	}
	c.queueNativeRecoveryRestore()
}

// handleACPDeadSession retires the invalid binding before any input can drain.
// The logical turn stays open, so partial output/tool effects are recovered as
// a continuation and a worker publishes only its eventual terminal result.
func (c *conv) handleACPDeadSession(err error) bool {
	var dead *acpDeadSessionError
	if !errors.As(err, &dead) {
		return false
	}
	c.update(func(rec *Record) { rec.SessionID, rec.SessionFile = "", "" })
	// Native compaction owns its own bounded recovery and report hold.
	if c.compacting || c.compactCommand {
		return false
	}
	if c.compactInternalTurn {
		// Internal compaction instructions belong to the lost process, not to
		// the user's unfinished task.
		return false
	}
	if c.replaying {
		// This is an unconsumed live error after rejoin ownership admission.
		// It cannot wait for EOF: streamProcess has already killed the wrapper.
		// Only workers have a persisted native turn boundary. A lead's ring
		// can contain older completed turns ahead of this unanswered prompt.
		completed := c.rec.Parent != nil && !c.turn && c.replayBoundary
		if c.rec.Parent != nil && c.rec.TurnOpen && completed {
			c.settleReplayedTurn()
		}
		c.clearReplayTurn()
		pending := !completed && (dead.promptOpen || (c.rec.Parent != nil && c.rec.TurnOpen && !c.replayBoundary))
		c.clearReplay()
		c.finishAgyNativeReplay(false)
		c.queryRecoveryUsage()
		c.reconcileCompactionReplay()
		if pending && !c.turn {
			c.beginTurn(true)
		}
	}
	if dead.replayed && !c.turn {
		// A pre-fix daemon already committed this error. Retire its zombie
		// binding without publishing the old failure or starting work again.
		c.stopProcess("")
		c.queueACPRecoveryRestore()
		return true
	}
	fmt.Fprintf(c.r.opts.Log, "agent %s: dead ACP session: %v\n", c.rec.ReplyID, dead)
	if c.closedMirror.Load() || c.quitting || !c.turn || c.interruptAsked || c.acpRecoveryRetried {
		if c.sessionRecoveryWired() && c.quitting && c.turn && !c.closedMirror.Load() && !c.interruptAsked {
			if err := c.stageSessionRecovery(acpRecoveryTriggerPath, dead.acceptedInput(), true); err != nil {
				c.setStatus(func() { c.lastErr = "stage ACP recovery: " + err.Error() })
			}
		} else if !c.closedMirror.Load() {
			c.queueACPRecoveryRestore()
		}
		diagnostic := dead.Error()
		if c.acpRecoveryRetried {
			diagnostic += "; automatic ACP session recovery exhausted (one retry per turn)"
		}
		c.setStatus(func() { c.lastErr = diagnostic })
		c.stopProcess("")
		c.notifyProcessCrash()
		return true
	}
	c.acpRecoveryRetried = true
	boundary := c.record()
	c.disarmModelWait()
	c.clearApprovals()
	c.stopBgGrace()
	c.setStatus(func() { c.bgTasks = 0; c.background, c.monitors = nil, nil })
	c.live.endAgents()
	c.companionLiveReset()
	// Forced batch closure precedes Fatal and no logical TurnEnd follows. Lead
	// completions already persist as their events apply; drain anything still
	// pending so that evidence is committed before building the dialog.
	c.live.flushTools()
	if c.sessionRecoveryWired() {
		err := c.stageSessionRecovery(acpRecoveryTriggerPath, dead.acceptedInput(), true)
		if err == nil {
			err = c.startProcess()
		}
		afterRotation(err, c.finishSessionRecovery)
		return true
	}
	c.queueACPRecoveryRestore()
	recoveryErr := c.retireCompactionProcess()
	if recoveryErr == nil {
		c.eventSeq, c.lineOpen = 0, 0
		// startProcess performs the usual admission/profile/account-slot checks
		// and preserves the permanent hosted identity and all pending input.
		recoveryErr = c.startProcess()
	}
	afterRotation(recoveryErr, func(recoveryErr error) error {
		if recoveryErr == nil {
			prompt := "[system] The process serving your previous ACP session died. Continue the interrupted task from the restored state. Check completed actions and tool results before acting; do not repeat completed actions."
			if accepted := dead.acceptedInput(); len(accepted) > 0 {
				prompt += " The accepted input below belongs to this same unfinished turn:\n\n" + strings.Join(accepted, "\n\n")
			}
			recoveryErr = c.sendRestoredSlotContinuation(prompt, c.compactInternalTurn || c.idleNudge.nudgeTurn, c.idleNudge.continuationTurn)
		}
		// A held worker's standalone prompt rewrites its boundary. Keep the
		// original reportable turn and mark through both success and failure. The
		// sequence belongs to the new holder, so its prompt boundary stays fresh.
		c.update(func(rec *Record) {
			rec.TurnOpen, rec.TurnStartedAt, rec.LastTurnStartedAt = boundary.TurnOpen, boundary.TurnStartedAt, boundary.LastTurnStartedAt
			rec.ActivityStartedAt = boundary.ActivityStartedAt
			if rec.TurnOpen {
				openActivitySegment(rec, rec.TurnStartedAt)
			}
		})
		if recoveryErr != nil {
			c.setStatus(func() { c.lastErr = "recover dead ACP session: " + recoveryErr.Error() })
			c.stopProcess("")
			// Retirement may already have removed proc; still settle the open turn.
			if c.turn {
				c.processEnded()
			}
			var refused *admissionRefusal
			if errors.As(recoveryErr, &refused) {
				c.refuseStart(refused)
				c.closeDeadAfterRefusal(refused)
			}
			c.notifyProcessCrash()
			return recoveryErr
		}
		// The replacement accepted the steers carried in dead.prompt. Cover their
		// sends now so they cannot later be requeued as duplicate turns.
		for _, text := range dead.acceptedInput() {
			c.steerTaken(text, false)
		}
		c.requeueSteered()
		c.reply = ""
		c.startModelWait(c.r.opts.Now())
		fmt.Fprintf(c.r.opts.Log, "agent %s: continued interrupted turn in a fresh ACP session\n", c.rec.ReplyID)
		return nil
	})
	return true
}
