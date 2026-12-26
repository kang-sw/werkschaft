package wsagent

import (
	"errors"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"strings"
)

// compactIdle precedes inbox reads. Crossing and request-only flags stay in
// memory; queued/retired/completed handoffs mirror PendingCompaction until dispatched or dropped.
func (c *conv) compactIdle() bool {
	if c.pendingSettlement != nil || c.unansweredSavePending || !c.syncPiCompactionPolicy() {
		return true
	}
	// Ordinary kick probes do not change pending work. Retain refreshes on
	// compaction failures and completions that never start a turn.
	refresh := c.summaryPending != nil || c.compacting || c.compactCommand || c.accountSlotBoundaryPending || c.compactPending != nil || c.compactResume || c.compactUsageFresh
	defer func() {
		c.publishCompaction(false)
		if refresh && c.refreshHolding() {
			c.watched()
		}
		if c.turnDaemonInternal && !c.turn && !c.compacting && !c.compactCommand {
			c.finishAlarmCompactionBoundary()
			c.armCompactionSettledIdle()
			c.notifyLeadIdle(c.leadTurnSnapshot(false, true, ""))
		}
	}()
	if c.summaryPending != nil || c.compacting || c.compactCommand {
		return true
	}
	if c.frozenCut() && !c.retireCutQueue() {
		return true
	}
	if (strings.HasPrefix(c.compactNote, restartRestoreMarker) || strings.HasPrefix(c.compactNote, compactionRestoreMarker)) && !c.r.startupReady() {
		return true
	}
	if c.accountSlotBoundaryPending || c.compactPending != nil {
		c.reconcileAdoptedAccountSlot()
	}
	if c.accountSlotBoundaryPending {
		c.accountSlotBoundaryPending = false
		if (c.compactPending == nil || !c.compactPending.nativeReconcile) && !c.r.durableProcess(c.rec.Backend) && c.authenticatedPendingAccountSlot("compact_boundary") != "" {
			if !c.rec.Lead && !c.compactResume {
				if err := c.retireAndCommitPendingSlot(); err != nil {
					c.setStatus(func() { c.lastErr = "account slot switch: " + err.Error() })
				}
				return false
			}
			if err := c.coldRestartPendingAccountSlot("compact_boundary"); err != nil {
				c.setStatus(func() { c.lastErr = "account slot switch: " + err.Error() })
				c.compactResume, c.compactResumeInternal = false, false
				return false
			}
			goto postCompact
		}
	}
	if c.compactNote == "" && c.compactUsageFresh {
		c.refreshCompaction()
		if c.aboveCompactHard() {
			c.stageHardCompaction(c.compactContinueAtIdle, c.compactIdleInternal)
		} else if c.compactPending == nil {
			c.stageCompactionNudge(c.compactHard.Point(c.compactWindow))
		}
	}
	if req := c.compactPending; req != nil {
		if c.proc == nil && c.compactCutResume && c.r.durableProcess(c.rec.Backend) {
			if err := c.startProcess(); err != nil {
				c.durableTurnError("start for compaction", err)
				return true
			}
		}
		if req.promptRefresh && c.proc == nil {
			// The process already stopped before the queued persona refresh ran;
			// Record.CompanionSystemPrompt is already updated for the next start.
			c.compactPending = nil
			c.clearQueuedPendingCompaction()
			return false
		}
		if req.promptRefresh && c.r.durableProcess(c.rec.Backend) {
			// Durable backend (Werk): restart the in-process loop on the same
			// SessionID before acquiring admitDurableTransition (restartProcess
			// calls startProcess which acquires it), so startLead() rewrites
			// instructions.md and loads the refreshed persona into
			// werk.Config.Instructions with zero LLM calls and full transcript
			// continuity.
			if !req.crossing && !req.resume && req.lead == nil && req.hint == "" {
				c.compactPending = nil
				if err := c.restartProcess(); err != nil {
					req.err = err
				}
				return false
			}
			// A real compaction was coalesced with the persona refresh: refresh
			// the durable loop's instructions first, then continue into the
			// pending compaction on the restarted loop.
			c.compactPending = nil
			if err := c.restartProcess(); err != nil {
				req.err = err
				return false
			}
			if c.proc == nil {
				return false
			}
			c.compactPending = req
		}
		if req.workflowModeTarget != "" && c.r.durableProcess(c.rec.Backend) {
			// A durable apply checkpoints first, then restarts the
			// process on its existing session so the fresh instructions
			// install without discarding the backend session. Both
			// arms below run before the transition admission this
			// dispatch would otherwise take, because the restart's own
			// start acquires that admission itself.
			if body, reusable := c.workflowModeReusableNote(c.record()); reusable {
				// The completed note is the checkpoint: reuse it without
				// invoking a summarizer again. Install it as a fresh lazy
				// compaction restore (marker when a bundle provider
				// exists, bare stripped prose otherwise) and repair the
				// mirror to match, so a restart before the first send
				// restores the same form instead of the stale manual.
				stripped := c.workflowModeReusableNoteBody(c.record(), body)
				c.compactNoteStatic = ""
				c.pendingCompactionBytes, c.deliveredCompactionBytes = 0, 0
				c.compactNote = c.compactionRestoreNote(stripped)
				hasBundle := c.r != nil && c.r.opts.RestoreBundle != nil
				_ = c.update(func(rec *Record) {
					if rec.PendingCompaction != nil {
						rec.PendingCompaction.Note = stripped
						rec.PendingCompaction.RestoreBundle = hasBundle
					}
				})
				c.compactResume, c.compactResumeInternal = false, false
				c.compactPending = nil
				if err := c.restartForWorkflowMode(req); err != nil {
					req.err = err
					c.setStatus(func() { c.lastErr = "workflow mode apply: " + err.Error() })
				}
				return false
			}
			if req.workflowDurableRestart {
				c.compactPending = nil
				if err := c.restartForWorkflowMode(req); err != nil {
					req.err = err
					c.setStatus(func() { c.lastErr = "workflow mode apply: " + err.Error() })
				}
				return false
			}
			if c.proc == nil {
				// A recovered queued apply has no process yet: start one on
				// the recorded session (under the still-applied mode) so the
				// checkpoint runs on that session before the restart that
				// installs the accepted mode. Restarting straight from here
				// would skip the checkpoint the mirror promises.
				if err := c.startProcess(); err != nil {
					c.setStatus(func() { c.lastErr = "workflow mode apply: " + err.Error() })
					return true
				}
				if req.retiredSummary {
					// The start replaced the holderless state the retired
					// route keyed on; load the summary routes explicitly.
					c.loadCompactionSummary(compactionConfigGen.Load())
				}
			}
			// Otherwise fall through: the dispatch below runs the
			// ordinary durable compaction, and its completion queues
			// the restart arm above.
		}
		if c.r.durableProcess(c.rec.Backend) {
			release, err := c.r.admitDurableTransition()
			if err != nil {
				return true
			}
			defer release()
		}
		pinnedAccountSwitch := req.targetSlotID != "" || req.slotOverrideRev != 0
		pendingAccountSwitch := !c.r.durableProcess(c.rec.Backend) && c.authenticatedPendingAccountSlot("compact") != ""
		if c.proc == nil && !pendingAccountSwitch && !pinnedAccountSwitch && !req.forceRotate {
			c.compactPending = nil
			c.clearDroppedPendingCompaction()
			c.holdFailedCompaction()
			c.setStatus(func() { c.lastErr = "compaction requires a running harness" })
			return false
		}
		if c.proc == nil && (req.triggerPath == retiredSummaryTriggerPath || req.retiredSummary) {
			// A restart-restored retired handoff rotates processless: no start
			// loaded the summary routes, so resolve them before folding.
			c.loadCompactionSummary(compactionConfigGen.Load())
		}
		hasDelta := true
		if req.lead == nil {
			_, _, hasDelta = c.ringPostCutState()
		}
		// A cut still owns unfinished work even when replay rebuilt no
		// post-cut dialog delta.
		if req.lead == nil && req.auto && !c.compactCutResume && !req.nativeReconcile && !req.crossing && !c.aboveCompactHard() && !c.compactHardForce &&
			!req.forceRotate && !req.promptRefresh && req.target == nil && !pendingAccountSwitch && !pinnedAccountSwitch && !hasDelta && req.hint == "" {
			c.compactPending = nil
			c.clearQueuedPendingCompaction()
			c.compactCommand = false
			c.publishCompaction(false)
			return false
		}
		c.compactPending = nil
		c.notifyLeadBusy()
		c.turnDaemonInternal = true
		if pendingAccountSwitch || pinnedAccountSwitch {
			if !c.rec.Lead && !req.resume && !pinnedAccountSwitch {
				// Worker finished natural turn-end compaction with resume=false:
				// retire the process and commit the pending account slot before
				// going idle so the next wake spawns with the new slot's env (D6).
				if err := c.retireAndCommitPendingSlot(); err != nil {
					req.err = err
					c.setStatus(func() { c.lastErr = "account slot switch: " + err.Error() })
				}
				c.clearQueuedPendingCompaction()
				return false
			}
			// Block c.proc reuse even in native compaction mode by routing
			// through rotateExternalSession (retire -> commit slot -> respawn).
			req.rotate = true
		}
		c.compactResume, c.compactCommand = req.resume, true
		c.compactResumeInternal = req.resume && req.internal
		trigger := wslive.TriggerManual
		if req.auto {
			trigger = wslive.TriggerAuto
		}
		c.compactOrigin = trigger
		_, acceptsSummary := c.proc.(leadSummaryCompactor)
		if !acceptsSummary && req.target == nil && req.lead == nil && c.wsManagedCompaction() {
			// A fresh session installs static instructions once and keeps prior
			// recovery messages out of the harness's retained native history.
			req.rotate = true
		}
		if (req.lead != nil || req.rotate) && (!acceptsSummary || pendingAccountSwitch || pinnedAccountSwitch) {
			rotated, err := c.rotateExternalSession(req, trigger)
			if c.deferCompactRotation(req, err) {
				return true
			}
			if checkout, ok := releasedInput(err); ok {
				req.err = err
				c.failWorkflowModeApply(req)
				c.compactOrigin = ""
				c.compactCommand, c.compactResume, c.compactResumeInternal = false, false, false
				c.holdFailedCompaction()
				c.clearQueuedPendingCompaction()
				c.dropReleasedInput("compaction", checkout)
				return false
			}
			if err != nil {
				req.err = err
				c.failWorkflowModeApply(req)
				c.compactCommand = false
				c.stopCompactWatchdog()
				if c.compacting {
					c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed})
					c.apply(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed, Text: err.Error()})
				} else {
					if !errors.Is(err, errRunnerStopping) || !c.quitKeepsRetiredHandoff() {
						c.abandonStandaloneCut(err.Error())
					}
					c.compactResume, c.compactResumeInternal, c.compactOrigin = false, false, ""
					c.holdFailedCompaction()
					c.publishCompaction(false)
					c.clearQueuedPendingCompaction()
				}
				if !errors.Is(err, errRunnerStopping) || !c.quitKeepsRetiredHandoff() {
					c.setStatus(func() { c.lastErr = "compaction: " + err.Error() })
				}
				return false
			}
			if rotated {
				// CompactEnd already ran synchronously inside rotateExternalSession;
				// fall through so compactResume opens the continuation turn now.
				goto postCompact
			}
		}
		cmd := wsinbox.Command{Name: "compact"}
		// The compaction starts with its command, behind the last release
		// check: a refused one leaves no started compaction to unwind.
		err := c.sendStandalonePrompt(false, func() error {
			c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart})
			c.apply(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart, Trigger: trigger})
			// A hint reaches only an in-process compactor (Werk); a native
			// harness /compact command carries none.
			hc, hinted := c.proc.(hintCompactor)
			hinted = hinted && req.hint != ""
			if req.lead == nil && !hinted {
				return c.runCommand(cmd)
			}
			var err error
			if hinted {
				err = hc.compactWithHint(req.lead, req.hint)
			} else if p, ok := c.proc.(leadSummaryCompactor); ok {
				err = p.compactWithSummary(req.lead)
			} else {
				return errors.New("lead summary requires a running builtin lead")
			}
			if err == nil {
				c.armCompactWatchdog()
			}
			return err
		})
		if checkout, ok := releasedInput(err); ok {
			req.err = err
			c.failWorkflowModeApply(req)
			c.compactOrigin = ""
			c.compactCommand, c.compactResume, c.compactResumeInternal = false, false, false
			c.holdFailedCompaction()
			c.clearDroppedPendingCompaction()
			c.dropReleasedInput("compaction", checkout)
			return false
		}
		if err != nil {
			c.compactCommand = false
			c.stopCompactWatchdog()
			c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed})
			c.apply(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed, Text: err.Error()})
			req.err = err
			c.failWorkflowModeApply(req)
			c.clearDroppedPendingCompaction()
			c.setStatus(func() { c.lastErr = "compaction: " + err.Error() })
			return false
		}
		if c.tracksNativeHandoff() && !c.r.durableProcess(c.rec.Backend) && c.compactResume {
			if c.compacting || c.compactCommand {
				// Dispatch can run inside the cut's TurnEnd, before LineEnd
				// advances seq. That line cannot answer the new command.
				c.persistWorkerPendingCompaction(compactStageRunning, max(c.seq, c.lineOpen))
			} else {
				c.persistWorkerPendingCompaction(compactStageCompleted, 0)
			}
		} else if rec := c.record(); !rec.matchesUnanswered() {
			c.clearQueuedPendingCompaction()
		}
		return true
	}
postCompact:
	if c.compactResume && c.compactNote != "" {
		if c.proc == nil && c.rec.PendingCompaction != nil {
			if intent := workflowModeIntentOf(c.record()); intent != nil {
				// The checkpoint already landed; this continuation
				// start may stamp directly on success.
				c.beginWorkflowModeStart(intent.Target, false)
				defer c.endWorkflowModeStart()
			}
			if err := c.startProcess(); err != nil {
				if c.deferCompactRotation(&compactRequest{resume: c.compactResume}, err) {
					return true
				}
				if errors.Is(err, errDurableStopping) || errors.Is(err, errExecNotBound) || errors.Is(err, errRunnerStopping) {
					// Held with the resume intact: BindExecJobs signals the inbox,
					// and a daemon shutdown leaves it for the next daemon.
					return true
				}
				c.abandonStandaloneCut("resume after compaction: " + err.Error())
				c.compactResume, c.compactResumeInternal = false, false
				c.clearPendingCompactionResume()
				var refused *admissionRefusal
				if errors.As(err, &refused) {
					c.refuseStart(refused)
					if dead := c.r.deadBindingRefusal(c.record(), refused.checkout); dead != nil {
						c.closeDeadAfterRefusal(dead)
					}
					return true
				}
				c.setStatus(func() { c.lastErr, c.wakeRefused = "resume after compaction: "+err.Error(), false })
				return false
			}
			c.setStatus(func() { c.wakeRefused = false })
		}
	}
	if c.compactResume && c.compactNote != "" && c.proc != nil {
		if c.r.durableProcess(c.rec.Backend) {
			return c.compactDurableContinue()
		}
		return c.compactNativeContinue()
	}
	// A restart marker restores context on the next real input (compactInput).
	// It alone is no work to resume, even when mailbox mail has not yet
	// been claimed. Explicit compaction continuations run above.
	return false
}
