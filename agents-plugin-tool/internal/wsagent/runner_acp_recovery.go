package wsagent

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wslive"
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
	if deadACPFailure(proc) != nil {
		c.update(func(rec *Record) { rec.SessionID, rec.SessionFile = "", "" })
		c.queueACPRecoveryRestore()
	}
}

func (c *conv) queueACPRecoveryRestore() {
	c.queueRestore(RestoreRestart)
	if c.r.opts.RestoreBundle == nil {
		c.compactNote = fmt.Sprintf("<ws-restore cause=\"restart\">Your ws session key is `%s`. The ACP session process exited. Keep using this key and recover hosted state through workflow_state.</ws-restore>", wscompact.EscapeFramingCloseTags(c.rec.WSKey))
	}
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
	stageContinuation, resumeInternal := false, false
	if c.compactStage1Active || c.compactInternalTurn {
		// Internal compaction instructions belong to the lost process, not to
		// the user's unfinished task. Only a requested continuation is resumed.
		if !c.compactStage1Active || !c.compactStage1Resume {
			return false
		}
		stageContinuation, resumeInternal = true, c.compactStage1Internal
		c.compactStage1Active, c.compactStage1Resume, c.compactStage1Internal, c.compactStage1Auto, c.compactStage1UsageLimited = false, false, false, false, false
		c.compactPending, c.compactNativeFallback = nil, nil
		c.compactResume, c.compactContinueAtIdle = false, false
		c.compactInternalTurn = resumeInternal
		c.publishCompaction(false)
		dead = &acpDeadSessionError{message: dead.message, promptOpen: true}
	}
	if c.replaying {
		// This is an unconsumed live error after rejoin ownership admission.
		// It cannot wait for EOF: streamProcess has already killed the wrapper.
		// Only workers have a persisted native turn boundary. A lead's ring
		// can contain older completed turns ahead of this unanswered prompt.
		completed := c.rec.Parent != nil && !c.turn && c.replayBoundary
		if c.rec.Parent != nil && c.rec.TurnOpen && completed {
			status := TurnDone
			if c.replayTurnError != "" {
				status = TurnFailed
			}
			c.settleTurn(status, c.replayTurnError, c.turnMark)
		}
		pending := !completed && (dead.promptOpen || (c.rec.Parent != nil && c.rec.TurnOpen && !c.replayBoundary))
		c.replaying, c.replayAsked, c.replayGap, c.replayBoundary = false, false, false, false
		c.finishAgyNativeReplay(false)
		c.queryRecoveryUsage()
		if !c.rec.Lead {
			c.reconcileWorkerCompactionReplay()
		}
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
	c.queueACPRecoveryRestore()
	if c.closed || c.quitting || !c.turn || c.interruptAsked || c.acpRecoveryRetried {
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
	// Forced batch closure precedes Fatal but no logical TurnEnd follows to
	// flush the live tool gap. Commit that evidence before building the dialog.
	c.live.write(wslive.Result{Ring: c.live.st.FlushTools()}, nil, wslive.RingTools, false)
	// A fresh native session has none of the context retained by native
	// compaction. Project the bounded pinned history across those cuts, and
	// carry worker task metadata even when its original ring rows are gone.
	var dialog string
	var history []wslive.RingRecord
	if page, ringErr := wslive.ReadRingPage(filepath.Join(c.dir, "ring"), "", wslive.RingHistoryCap); ringErr == nil {
		history = make([]wslive.RingRecord, 0, len(page.Records))
		for _, rec := range page.Records {
			if rec.Kind != wslive.RingCompact {
				history = append(history, rec)
			}
		}
		dialog = wscompact.BuildRingDialog(history, "ring").Dialog
	}
	if !boundary.Lead {
		initial, latest := boundary.InitialPrompt, boundary.LatestInstruction
		if initial == "" {
			initial, latest = workerTaskFromRing(history)
			if boundary.LatestInstruction != "" {
				latest = boundary.LatestInstruction
			}
		}
		dialog = wscompact.BuildCheckpoint(wscompact.CheckpointInput{
			InitialPrompt: initial, LatestInstruction: latest, Dialog: dialog,
		})
	}
	recoveryErr := c.retireCompactionProcess()
	if recoveryErr == nil {
		c.eventSeq, c.lineOpen = 0, 0
		// startProcess performs the usual admission/profile/account-slot checks
		// and preserves the permanent hosted identity and all pending input.
		recoveryErr = c.startProcess()
	}
	afterRotation(recoveryErr, func(recoveryErr error) error {
		if recoveryErr == nil {
			c.compactNote += "\n\n" + dialog
			prompt := "[system] The process serving your previous ACP session died. Continue the interrupted task from the restored state. Check completed actions and tool results before acting; do not repeat completed actions."
			if accepted := dead.acceptedInput(); len(accepted) > 0 {
				prompt += " The accepted input below belongs to this same unfinished turn:\n\n" + strings.Join(accepted, "\n\n")
			}
			recoveryErr = c.sendRestoredSlotContinuation(prompt)
		}
		// A held worker's standalone prompt rewrites its boundary. Keep the
		// original reportable turn and mark through both success and failure. The
		// sequence belongs to the new holder, so its prompt boundary stays fresh.
		c.update(func(rec *Record) {
			if stageContinuation {
				if c.r.heldInternalWorker(*rec) {
					rec.TurnOpen = !resumeInternal
				}
			} else {
				rec.TurnOpen, rec.TurnStartedAt = boundary.TurnOpen, boundary.TurnStartedAt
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
