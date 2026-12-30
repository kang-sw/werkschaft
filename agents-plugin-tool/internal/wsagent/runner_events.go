package wsagent

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wslive"
)

// accumulateFinalReply appends one final reply block to the running turn
// reply. A harness emits a turn's final text as several blocks — a report
// before a tool call, then a sign-off — and a last-wins write would deliver
// only the last one. Pure whitespace blocks are ignored so an empty final
// event never erases what the turn already accumulated; distinct blocks join
// with a blank line. The turn's own start and settlement own the resets.
func (c *conv) accumulateFinalReply(text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	if c.reply == "" {
		c.reply = text
		return
	}
	c.reply += "\n\n" + text
}

func (c *conv) resetCodexTurn() {
	c.codexTurn, c.codexReplayTurn, c.codexTurnLoss = codexWorkerTurn{}, nil, codexWorkerTurn{}
}

// noteCodexTurn tracks the running Codex turn and, during a replay, the start
// that identifies the open worker turn. It must run before handle clears the
// prompt marker and records the replay's first boundary.
func (c *conv) noteCodexTurn(ev Event, beforeTask bool) {
	if !identifiesWorkerTurns(c.rec.Backend) {
		return
	}
	lost := codexWorkerTurn{HolderID: c.rec.HolderID, StartSeq: c.rec.TurnStartSeq}
	switch {
	case ev.ReplayGap:
		c.codexTurn = codexWorkerTurn{}
		if !ev.lossBeforeTurn {
			c.codexTurnLoss = lost
		}
	case ev.TurnEnd:
		c.codexTurn = codexWorkerTurn{}
	case ev.TurnStart && ev.codexTurnID != "":
		c.codexTurn = codexWorkerTurn{ID: ev.codexTurnID, HolderID: c.rec.HolderID}
		// Only a prompt still awaiting its start, or a holder's first turn,
		// proves that no turn ran at the boundary. After any other boundary
		// this start may belong to a later turn.
		first := c.rec.TurnStartSeq == 0 && !c.replayStartKept && !c.replayStartLost
		if c.replaying && !beforeTask && c.codexReplayTurn == nil && c.codexTurnLoss != lost {
			if rec := c.record(); first || rec.codexStartPending() {
				c.codexReplayTurn = rec.bindCodexTurn(ev.codexTurnID)
				if ev.Replay && c.codexReplayTurn != nil {
					// An earlier daemon passed this start without storing it,
					// so it stored no message ids either.
					c.codexReplayTurn = c.codexReplayTurn.withEchoes(codexEchoes{Settled: codexSettledUnknown})
				}
			}
		}
	case ev.ReplayDone:
		turn := c.codexReplayTurn
		c.codexReplayTurn = nil
		if ev.ReplayLost && !ev.lossBeforeTurn {
			c.codexTurnLoss = lost
			return
		}
		if turn == nil {
			return
		}
		if rec := c.record(); rec.codexWorkerTurnID() == "" && rec.ownsCodexTurn(turn) {
			if e := turn.echoes(); e.Settled != codexSettledUnknown && e.Settled != rec.settledSteers() {
				// Only this daemon settled steers since it saw the start.
				e.Settled = rec.settledSteers()
				turn = turn.withEchoes(e)
			}
			c.update(func(rec *Record) { rec.WorkerTurn = turn })
		}
	}
}

// adoptCodexTurn names the open worker turn after a live start. Compaction and
// advisory turns run beside that turn and never name it; a steer that promotes
// an advisory turn does (noteGenuineSteer).
func (c *conv) adoptCodexTurn(ev Event) {
	if ev.Replay || c.replaying || c.wrapHold || c.compactCommand || c.compacting || c.compactInternalTurn ||
		c.codexTurnLoss == (codexWorkerTurn{HolderID: c.rec.HolderID, StartSeq: c.rec.TurnStartSeq}) {
		return
	}
	c.stampCodexTurn(ev.codexTurnID)
}

// stampCodexTurn binds id to the open worker turn. The next cursor write
// stores it, so the cursor never passes a start whose id was not saved.
func (c *conv) stampCodexTurn(id string) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	if turn := c.rec.bindCodexTurn(id); turn != nil && c.rec.codexWorkerTurnID() != id {
		c.rec.WorkerTurn = turn
		c.recordDirty = true
	}
}

func (c *conv) handle(ev Event) {
	if ev.boundaryGate != nil {
		defer close(ev.boundaryGate.done)
	}
	if c.r.durableProcess(c.rec.Backend) && (ev.TurnID != "" || ev.TurnStart || ev.TurnEnd) {
		if c.rec.DurableTurn == nil || c.rec.DurableTurn.ID != ev.TurnID {
			return
		}
	}
	if !ev.Replay && c.handleMissingNativeSession(ev) {
		return
	}
	if !ev.Replay && (ev.SessionID != "" || ev.TurnStart || (ev.Live != nil && ev.Live.Kind == wslive.KindReply)) {
		c.confirmNativeSession()
	}
	quiet := ev.Replay
	// A continuation can be accepted while the command's last holder
	// line is still open. On rejoin that line is buffered as live output.
	// Keep its other effects, but it cannot start, answer or end this task.
	beforeTask := c.rec.Parent != nil && (quiet || c.replaying && ev.Seq != 0) && ev.Seq <= c.taskReplayFloor()
	if !quiet && ev.compactCommandDone && c.summaryPending == nil {
		c.compactCommand = false
		c.stopCompactWatchdog()
		// A lifecycle end may precede this acknowledgement. Retry only after
		// applying this event, so combined end/ack events cannot start early.
		defer func() {
			c.kick()
			if c.refreshHolding() {
				c.watched()
			}
		}()
	}
	c.noteWSToolLoss(ev, beforeTask)
	c.noteCodexTurn(ev, beforeTask)
	// The first turn boundary replayed after a loss tells whether the open
	// turn's start survived: a start, or anything from before the task, means
	// it did. An end of this task with no start before it means it is gone,
	// and a later turn's start must not stand in for it.
	if c.replaying && !c.replayStartKept && !c.replayStartLost && (ev.TurnStart || ev.TurnEnd) {
		c.replayStartKept = ev.TurnStart || beforeTask
		c.replayStartLost = !c.replayStartKept
	}
	// Mark the record dirty so the next cursor write stores the whole record;
	// a cursor-only write would leave the marker stored.
	if (ev.TurnStart || ev.TurnEnd) && !beforeTask && c.rec.TurnPromptSeq != 0 {
		c.wmu.Lock()
		c.mu.Lock()
		c.rec.TurnPromptSeq = 0
		c.mu.Unlock()
		c.recordDirty = true
		c.wmu.Unlock()
	}
	c.eventSeq = ev.Seq
	c.noteCodexSteerGap(ev)
	if ev.Seq > 0 && !ev.Replay {
		c.lineOpen = ev.Seq
		if ev.LineEnd {
			c.lineOpen = 0
		}
	}
	if !quiet && !c.replaying && (ev.TurnStart || ev.Live != nil || ev.ToolBoundary) {
		c.notifyCompanionActivity()
	}
	if !quiet && !c.replaying && c.rec.CompanionRole == companionRoleRigStudio && rigStudioWriteCompleted(ev) && c.r.opts.OnCompanionFilesWritten != nil {
		c.r.opts.OnCompanionFilesWritten(c.rec.CompanionRole, c.rec.ReplyID, c.rec.WSKey)
	}
	if !quiet && len(ev.TokenUsages) > 0 {
		c.emitTokenUsages(ev.Seq, ev.TokenUsages)
	}
	if d := c.degeneration; d != nil && !quiet {
		if ev.toolStarted || c.degenerationToolLatchedNow() {
			d.toolLatched = true
		}
		if d.aborting() || d.phase == degenerationPhaseRestore {
			if ev.TurnStart {
				d.cancelled = true
			}
			// Usage and the holder line cursor were handled above. Suppress
			// failed output and watchdog/compaction effects only.
			if ev.Live != nil || ev.Fatal != nil || ev.ModelActivity != nil {
				return
			}
		}
	}
	if st := c.piEffort; st != nil && !quiet {
		if ev.toolStarted {
			st.sawSideEffects = true
		}
		if st.phase == piEffortPhaseSend && ev.TurnStart {
			// Latch the re-sent SDK turn's start for the cancellation
			// fence: an abort acknowledged around this start must not
			// complete settlement before this turn's TurnEnd.
			st.sdkStarted = true
		}
		if st.phase == piEffortPhaseRestore || st.phase == piEffortPhaseEffort {
			if ev.TurnStart {
				// A replacement turn started while the attempt was between
				// stages: drop the attempt (its async stages fail their
				// identity/gen checks) and let the replacement's events
				// flow normally instead of suppressing its output.
				c.resetPiEffortForNewTurn()
			} else if ev.Live != nil || ev.ModelActivity != nil {
				// Nothing was re-sent yet, so streamed output here belongs
				// to a turn this attempt does not own. A Fatal is never
				// suppressed: the crash path below owns it.
				return
			}
		}
	}
	if ev.Alert == nil && !ev.LineEnd && !ev.ReplayDone && ev.Fatal == nil && (ev.GenuineActivity || ev.ToolBoundary) {
		c.clearLoginFailureOnActivity(quiet)
	}
	switch {
	case ev.codexRead != nil && !ev.TurnEnd:
		if !quiet {
			c.handleCodexRead(ev.codexRead)
		}
	case ev.LineEnd:
		c.lineEnd(ev.Seq)
	case ev.ReplayDone:
		// Wait for ownership validation and holder replay before asking
		// for the current model. A wrapped ring may have lost get_state.
		if pi, ok := c.proc.(*pirpcProcess); ok {
			pi.probeCompactionPolicy("reattachState")
		}
		if ev.ReplayLost && ev.lossBeforeTurn {
			c.replayGap = true
		}
		// Steers held during the replay need the same recovery as a loss.
		c.replayDone(ev.ReplayLost && !ev.lossBeforeTurn || c.codexSteersUnread())
	case ev.piPolicyReply != nil:
		if !quiet {
			c.handlePiPolicyReply(ev.piPolicyReply)
		}
	case ev.piSelectionChanged:
		if pi, ok := c.proc.(*pirpcProcess); ok {
			var window int64
			if selected := pi.m.selection.Load(); selected != nil {
				window = selected.window
			}
			c.setStatus(func() {
				if c.contextWindow != window {
					c.contextWindow, c.contextCompaction = window, nil
				}
			})
		}
		c.changed(quiet)
		if !quiet {
			c.watched()
		}
	case ev.acpReplay != nil:
		if c.replaying {
			c.modelWaitPending = ev.acpReplay.pendingTools
			if ev.acpReplay.promptOpen {
				// The prompt can still be waiting for its first content.
				c.beginTurn(true)
			}
		}
	case ev.ReplayGap:
		c.summaryGap = true
		if c.replaying {
			c.replayGap, c.replayBoundary = true, false
			c.replayStartKept, c.replayStartLost = false, false
			c.replayTurnGap = c.replayTurnGap || !ev.lossBeforeTurn
		}
	case ev.SessionID != "":
		if ev.SessionID != c.rec.SessionID || c.rec.NativeDiscardedAt != "" {
			c.update(func(rec *Record) {
				// Validate and fold against the pre-event identity
				// first: a session id the backend only reports now
				// (or assigns on resume) must fold into a binding
				// that already validated, never launder an
				// untrusted one into trust. Only then does the
				// record name the reported session.
				rec.noteWorkflowSessionID(ev.SessionID)
				rec.SessionID = ev.SessionID
				rec.NativeDiscardedAt = ""
			})
		}
	case ev.ReasoningSummary != nil:
		c.summaryProjection(ev, quiet)
	case ev.Harness != nil:
		c.harnessReported(*ev.Harness, quiet)
	case ev.degeneration != nil && ev.Live == nil:
		if !quiet {
			c.handleDegenerationTrip(ev.degeneration)
		}
	case ev.Live != nil:
		if ev.Live.Kind == wslive.KindCommands {
			// The list is offered without the commands of unsupported items
			// and with the lead's playbook commands; the dashboard runs only
			// a command the list holds.
			live := *ev.Live
			c.commands = slices.Clone(live.Commands)
			live.Commands = c.r.withPlaybookCommands(c.record(), allowedCommands(live.Commands, c.caps))
			ev.Live = &live
		}
		if !quiet && ev.Live.Kind == wslive.KindCompact && ev.Live.Phase == wslive.CompactStart {
			if c.summaryPending != nil {
				c.cancelSummaryRotation(errSummarySuperseded)
				if c.summaryPending == nil {
					c.compactCommand, c.compactResume, c.compactResumeInternal = false, false, false
				}
			}
			// The requested compaction started: its own turn holds kick
			// until it ends.
			c.holdForLever(false)
		}
		if ev.Live.Kind == wslive.KindReply && ev.Live.Final && !c.openCutCommand() &&
			!beforeTask {
			if !quiet && !c.replaying && len(ev.answeredSteers) != 0 {
				c.answerDurableSteers(ev.TurnID, ev.answeredSteers)
			}
			// The degeneration truncation marker stays in the ring and live
			// history but is never the turn's reply or retry success message.
			if ev.degeneration == nil {
				c.accumulateFinalReply(ev.Live.Text)
			}
		}
		if quiet && c.replaying && ev.Live.Kind == wslive.KindCompact {
			c.replayCompactionSeq(*ev.Live, ev.Seq)
		} else if !quiet {
			c.compactEvent(*ev.Live)
		}
		if ev.LiveCoalescesTurnEnd {
			c.applyCoalesced(*ev.Live, quiet)
		} else {
			c.apply(*ev.Live, quiet)
		}
		if !quiet && ev.Live.Kind == wslive.KindStatus {
			c.checkUsageDropCompaction(*ev.Live)
			if !ev.FinalUsage && !ev.LiveCoalescesTurnEnd {
				c.escalateZeroToolOverflow()
				c.steerCompaction(false)
			}
			// Pi can report usage after settlement. A released binding gets
			// no compaction turn or nudge.
			if c.canKick() && c.released() == "" && !c.compactIdle() && c.compactionNudgeReady() {
				c.kickInput()
			}
		}
		if !quiet && ev.ToolBoundary && !c.cutAtToolBoundary(ev) {
			c.escalateHardOverflow()
			c.steerCompaction(true)
		}
		if !quiet && ev.Live.Kind == wslive.KindCompact && ev.Live.Phase != wslive.CompactStart {
			if !c.compactCommand {
				c.stopCompactWatchdog()
			}
			c.finishAlarmCompactionBoundary()
			c.kick()
			if c.refreshHolding() {
				c.watched()
			}
			if !c.turn && !c.compacting && !c.compactCommand {
				c.armCompactionSettledIdle()
				c.notifyLeadIdle(c.leadTurnSnapshot(false, true, ""))
			}
		}
	case ev.PermissionDenial != nil:
		if !quiet {
			c.emitPermissionDenial(ev.PermissionDenial)
			if !c.replaying && !c.rec.Lead && c.isLaunchedNativeAuto() && c.r.escalations != nil {
				rec := c.record()
				if rootID, ok := c.r.rootConversationID(rec); ok {
					notice := *ev.PermissionDenial
					notice.ChildID, notice.ChildLabel = rec.ReplyID, childEscalationLabel(rec)
					adapter, err := c.childEscalationAdapter()
					if err == nil {
						_ = adapter.Submit(EscalationSubmission{Kind: EscalationNoticeOnly, RootConvID: rootID, Notice: &notice})
					}
				}
			}
		}
	case ev.Card != nil:
		if !quiet {
			c.live.card(*ev.Card)
		}
	case ev.UI != nil:
		if !quiet {
			c.live.ui(*ev.UI)
		}
	case ev.TrackerWrite:
		if f := c.r.opts.TrackerChanged; f != nil && !quiet {
			f()
		}
	case ev.Fatal != nil:
		if quiet {
			return
		}
		if c.degenerationTeardownActive() {
			return
		}
		if c.handleACPDeadSession(ev.Fatal) {
			return
		}
		if c.replaying && c.rec.Parent != nil {
			c.processExited()
			return
		}
		c.setStatus(func() { c.lastErr = ev.Fatal.Error() })
		fmt.Fprintf(c.r.opts.Log, "agent %s: %v\n", c.rec.ReplyID, ev.Fatal)
		c.stopFailedProcess()
		c.notifyProcessCrash()
	case ev.TurnStart:
		c.summaryStart(ev)
		if beforeTask {
			return
		}
		c.replayBoundary = c.replayBoundary || c.replaying
		if c.wrapHold && !quiet {
			c.wrapTurnSeen = true
			c.clearReplayTurn()
		}
		c.beginTurnWith(quiet, ev.TurnStartCompact)
		c.adoptCodexTurn(ev)
	case ev.TurnEnd:
		if !c.replaying {
			c.cancelFoldedTurn()
		}
		if beforeTask {
			return
		}
		if !quiet && !c.settlesCodexTurn(ev) {
			return
		}
		if !quiet && c.degenerationConsumeTurnEnd(ev) {
			c.piEffortFenceSDKTurnEnded()
			return
		}
		c.replayBoundary = c.replayBoundary || c.replaying
		// Lifted after the effort interceptor below (see its definition).
		clearInterruptAsked := func() {
			if !c.wrapHold || c.compactCutAttributor() == nil || c.rec.Parent == nil {
				c.interruptAsked = false
			}
		}
		if !quiet {
			if c.interceptModelWaitTurnEnd(ev) {
				return
			}
			if override := c.modelWaitTurnError(ev); override != "" {
				ev.TurnError = override
			}
			c.disarmModelWait()
			// Every turn end lifts an earlier hold; a lever turn arms anew.
			c.holdForLever(ev.CompactRequested && !c.interruptAsked && c.compactPending == nil)
			// A wrapped worker may settle from saved messages. Keep explicit
			// cancellation evidence until the idle probe consumes it. The
			// lift itself is deferred until after the effort interceptor
			// has judged this turn end: clearing it here would hide a
			// previous cancellation from the retry gate (lifted above).
		}
		if ev.ModelFailure != "" {
			ev.TurnError = agyTerminalFailureError(ev.ModelFailure, ev.TurnError)
			ev.TurnReason = "error"
		}
		// Effort fallback intercepts before endTurn/account recovery can
		// publish this failure or admit queued input onto the rejected
		// level. Distinct terminal errors carry no piEffortFailure and
		// keep their own routing below.
		if !quiet && !c.replaying && c.interceptPiEffortFailure(ev) {
			if !quiet {
				clearInterruptAsked()
			}
			return
		}
		if !quiet {
			clearInterruptAsked()
		}
		// Recover before endTurn can publish a worker failure or drain queued
		// input onto the rejected process. A Path 2a started by endTurn below
		// belongs to the next turn and keeps its verification armed.
		if !quiet && !c.replaying && c.slot2aVerifyPending {
			c.slot2aVerifyPending = false
			turnErrVal := ev.TurnErrorVal
			if turnErrVal == nil && ev.TurnError != "" {
				turnErrVal = errors.New(ev.TurnError)
			}
			if turnErrVal != nil && !c.slot2aFallbackRetried && c.isSlot2aTurnRejection(turnErrVal) {
				c.slot2aFallbackRetried = true
				err := c.recoverSlot2aTurn(turnErrVal)
				if pending := rotationPending(err); pending != nil {
					afterRotation(pending, func(err error) error {
						if err != nil {
							fmt.Fprintf(c.r.opts.Log, "agent %s: slot 2b fallback after turn rejection failed: %v\n", c.rec.ReplyID, err)
							c.endTurn(err.Error(), false)
						}
						return err
					})
					return
				}
				if err == nil {
					return
				}
				ev.TurnError = err.Error()
				fmt.Fprintf(c.r.opts.Log, "agent %s: slot 2b fallback after turn rejection failed: %v\n", c.rec.ReplyID, err)
			} else {
				c.slot2aFallbackRetried = false
			}
		}
		// Clear the completed retry before endTurn can admit its successor.
		// A pending send acknowledgement belongs only to the old channel.
		c.resetDegenerationForNewTurn()
		c.resetPiEffortForNewTurn()
		c.summaryReason = ev.TurnReason
		c.live.summaryNaturalEnd = true
		c.endTurn(ev.TurnError, quiet)
		c.live.summaryNaturalEnd = false
		c.live.summarySource, c.summaryReason, c.summaryGap = "", "", false
	case ev.ModelActivity != nil:
		if !quiet {
			c.onModelActivity(*ev.ModelActivity, ev.ModelContent)
		}
	case ev.ModelFailureUpdate != nil:
		if !quiet {
			c.onModelFailure(*ev.ModelFailureUpdate)
		}
	case ev.Approval != nil:
		c.addApproval(*ev.Approval, quiet)
	case ev.ApprovalDone != "":
		c.cancelFoldedApproval(ev.ApprovalDone)
		c.dropApproval(ev.ApprovalDone, quiet)
		c.forgetAnswered(ev.ApprovalDone)
	case ev.ReportedModel != "":
		if ev.ReportedModel != c.reportedModel {
			c.reportedModel = ev.ReportedModel
			c.syncHost(quiet)
		}
	case ev.PermissionMode != "":
		if c.replaying && !c.rec.Lead && c.proc != nil && ev.PermissionMode == "auto" && c.r.supportsNativeClassification(c.rec.Backend) {
			c.markReattachedNativeAuto()
		}
		if c.record().CompanionRole == companionRoleRigStudio {
			mode, err := c.r.RigStudioPermissionMode(c.record().Backend)
			if err != nil || ev.PermissionMode != mode {
				c.setStatus(func() { c.lastErr = "rig-studio refused an unsafe native permission mode" })
				c.stopProcess("")
				c.notifyProcessCrash()
				return
			} else {
				c.setStatus(func() { c.activeMode = mode })
			}
			return
		}
		if ev.PermissionMode != c.activeMode {
			c.setStatus(func() { c.activeMode = ev.PermissionMode })
			rec := c.record()
			if rec.Lead && !quiet {
				if level, _, err := c.r.leadPermission(rec, c.dir); err == nil {
					c.permissionNudge(level, false, ev.PermissionMode)
				}
			}
			c.changed(quiet)
		}
		// The mode the harness runs in is the session's own: its next
		// launch resumes in it. A change of the user's that waits to be
		// applied stands until it is. Under agy bypass the launch mode is
		// native default whatever agy reports, and bypass holds only with
		// that mode on record (agyBypass), so a report leaves it. A flag
		// left stale by an older writer goes, so that a report of
		// native default does not revive it without the user.
		rec := c.record()
		// Codex reports its effective defaults even when the launch omitted a
		// permission choice. Keep that report in activeMode for projection, but
		// do not turn an observation into a persisted next-launch override.
		omittedMode := c.r.permissionPolicy(rec.Backend).LiveModeProjection && rec.PermissionMode == ""
		if !rec.Lead && c.cutoverSupport() != nil {
			if !quiet && !c.replaying {
				c.holdWorkerCutoverMode(ev.PermissionMode)
			}
			break
		}
		if mode := c.cutoverLaunchMode(); mode != "" {
			// Under the cutover the process runs in its launch mode only:
			// a reported move is undone, and the saved preference stays.
			if !quiet && ev.PermissionMode != mode && !c.dirtyMode {
				c.dirtyMode, c.reconcileMode = true, true
				if !c.turn {
					c.applySettings()
				}
			}
			break
		}
		if rec.Lead && !quiet && !c.dirtyMode && !rec.agyBypass() && !omittedMode && ev.PermissionMode != rec.PermissionMode && slices.Contains(permissionModes(rec.Backend, []map[string]BackendRegistration{c.r.opts.Backends}), ev.PermissionMode) {
			c.update(func(rec *Record) { rec.PermissionMode, rec.AgyBypass = ev.PermissionMode, false })
			c.changed(quiet)
		}
	case ev.HarnessState != "":
		prev := c.harnessState
		c.harnessState = ev.HarnessState
		c.checkAction(quiet)
		if !quiet && !c.replaying && c.turn && prev == HarnessWaiting && c.harnessState != HarnessWaiting && len(c.approvals) == 0 && c.actionNeeded == "" {
			c.signalInbox()
		}
	case ev.SteerAnswer != nil:
		if ev.Seq > 0 && ev.Seq <= c.rec.SteerAnswerSeq || c.skipsCodexSteerAnswer(ev.SteerAnswer) {
			return
		}
		c.steerAnswered(*ev.SteerAnswer)
		c.update(func(rec *Record) { rec.SteerAnswers, rec.SteerAnswerSeq = c.steerAnswers, ev.Seq })
	case ev.compactSteerReply != nil:
		if !quiet {
			c.compactSteerAnswered(*ev.compactSteerReply)
		}
	case ev.durableSteerID != "":
		c.acceptDurableSteer(ev.durableSteerID)
	case ev.UserTaken != "":
		if c.takesCodexEcho(ev, quiet) {
			c.steerTakenIdentity(ev.UserTaken, ev.userTakenID, quiet)
		}
	case ev.CommandError != "":
		if quiet {
			if c.settleQuietReplayedCompaction(false) {
				c.publishCompaction(false)
			}
			break
		}
		settledCompact := false
		if c.compactCommand && c.summaryPending == nil {
			c.compactCommand = false
			c.stopCompactWatchdog()
			settledCompact = true
		}
		if settledCompact {
			c.publishCompaction(false)
		}
		if c.compacting {
			c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed})
			c.apply(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed, Text: ev.CommandError})
			c.stopCompactWatchdog()
			settledCompact = true
		}
		// Replay rebuilds lifecycle state, not transient command diagnostics.
		c.setStatus(func() { c.lastErr = ev.CommandError })
		c.changed(false)
		if settledCompact {
			// stageHardCompaction reissues nothing before the next
			// TurnStart or genuine input (no CommandError retry loop).
			c.holdFailedCompaction()
			c.kick()
			if c.refreshHolding() {
				c.watched()
			}
			if !c.turn && !c.compacting && !c.compactCommand {
				c.armCompactionSettledIdle()
			}
		}
	case ev.Notice != "":
		if !quiet {
			fmt.Fprintf(c.r.opts.Log, "agent %s: %s\n", c.rec.ReplyID, ev.Notice)
		}
	case ev.UnrequestedCommand != "":
		c.unrequestedCommand(ev.UnrequestedCommand, quiet)
	case ev.UnrequestedSubagent != "":
		c.unrequestedSubagent(ev.UnrequestedSubagent, quiet)
	case ev.BackgroundTasks != nil:
		if n := *ev.BackgroundTasks; n != c.bgTasks || !sameCount(c.background, ev.Background) || !sameCount(c.monitors, ev.Monitors) {
			prev := c.bgTasks
			c.setStatus(func() {
				c.bgTasks = n
				c.background, c.monitors = copyCount(ev.Background), copyCount(ev.Monitors)
			})
			c.syncHost(quiet)
			c.changed(quiet)
			if !quiet {
				if n > 0 {
					c.stopIdleCompactionNudgeTimer()
					c.stopBgGrace()
				} else if n == 0 && !c.turn {
					if prev > 0 && !c.turn && !c.rec.Lead {
						c.armBgGrace()
					}
					if c.bgGraceTimer == nil {
						c.armIdle()
						c.restartIfDue()
						c.kickCompactionNudge()
						c.maybeArmIdleCompactionNudge()
						c.armSupersededRecycle(supersededTurnGrace)
					}
				}
				c.refreshHolding()
				c.watched()
			}
		}
	case ev.Alert != nil:
		c.alert(*ev.Alert, ev.AlertManualOnly, quiet)
	case ev.Retry != nil || ev.RetryEnd:
		c.retry = ev.Retry
		c.syncHost(quiet)
	case ev.MCPServers != nil:
		c.mcpReported(ev.MCPServers, quiet)
	case ev.MCPToolsAvailable != "":
		// Historical successes cannot prove this process has its tools.
		if quiet {
			break
		}
		name := ev.MCPToolsAvailable
		delete(c.mcpToolBroken, name)
		delete(c.mcpToolRestarted, name)
		delete(c.mcpInitToolsMissing, name)
		if c.mcpChecking {
			if c.mcpLiveOK == nil {
				c.mcpLiveOK = map[string]bool{}
			}
			c.mcpLiveOK[name] = true
			c.mcpAgainRefresh = slices.DeleteFunc(c.mcpAgainRefresh, func(s string) bool { return s == name })
			c.mcpAgainNames = slices.DeleteFunc(c.mcpAgainNames, func(s string) bool { return s == name })
		}
		c.mcpConnected(name)
		c.syncHost(quiet)
	case ev.MCPInitToolsPresent != "":
		// A listed tool table is not a working one: only a successful call
		// (MCPToolsAvailable) releases the tool-broken and restart bounds.
		if quiet {
			break
		}
		delete(c.mcpInitToolsMissing, ev.MCPInitToolsPresent)
	case ev.MCPCheck:
		if !quiet {
			if ev.MCPToolsMissing != "" {
				if c.mcpInitToolsMissing == nil {
					c.mcpInitToolsMissing = map[string]bool{}
				}
				c.mcpInitToolsMissing[ev.MCPToolsMissing] = true
			}
			c.checkMCP(nil, ev.MCPRefresh)
		}
	}
}
