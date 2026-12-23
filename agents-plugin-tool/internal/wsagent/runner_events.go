package wsagent

import (
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"time"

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
	beforeTask := c.rec.Parent != nil && (quiet || c.replaying && ev.Seq != 0) && ev.Seq <= c.rec.TurnStartSeq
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
	c.eventSeq = ev.Seq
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
	case ev.LineEnd:
		c.lineEnd(ev.Seq)
	case ev.ReplayDone:
		// Wait for ownership validation and holder replay before asking
		// for the current model. A wrapped ring may have lost get_state.
		if pi, ok := c.proc.(*pirpcProcess); ok {
			pi.probeCompactionPolicy("reattachState")
		}
		c.replayDone(ev.ReplayLost)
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
				c.compactCommand, c.compactResume, c.compactResumeInternal = false, false, false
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
				c.armIdle()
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
		c.stopProcess("")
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
		c.beginTurn(quiet)
	case ev.TurnEnd:
		if !c.replaying {
			c.cancelFoldedTurn()
		}
		if beforeTask {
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
			c.setStatus(func() { c.launchedNativeAuto = true; c.reattachedNativeAuto = true })
			if c.r.escalations != nil {
				c.r.escalations.SetChildGeneration(c.rec.ReplyID, c.procGen)
			}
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
		if ev.Seq > 0 && ev.Seq <= c.rec.SteerAnswerSeq {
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
		c.steerTakenIdentity(ev.UserTaken, ev.userTakenID, quiet)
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
				c.armIdle()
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

var tokenUsageDeliveryCounter atomic.Uint64

func (c *conv) emitTokenUsages(seq uint64, deltas []TokenUsageDelta) {
	fn := c.r.opts.OnTokenUsage
	if fn == nil {
		return
	}
	now := time.Now
	if c.r.opts.Now != nil {
		now = c.r.opts.Now
	}
	for i, d := range deltas {
		d.ProjectRoot = c.rec.Root
		if d.Harness == "" {
			d.Harness = c.rec.Backend
		}
		if d.AccountKey == "" {
			d.AccountKey = c.rec.AccountSlotID
		}
		if d.Model == "" {
			d.Model = c.rec.Model
		}
		if d.At.IsZero() {
			d.At = now()
		}
		norm, ok := normalizeTokenUsageDelta(d)
		if !ok || norm.Harness == "" || norm.Model == "" {
			continue
		}
		norm.ReplyID = c.rec.ReplyID
		norm.AgentID = c.rec.ReplyID
		norm.ParentID = ""
		if c.rec.Parent != nil {
			norm.ParentID = c.rec.Parent.ReplyID
		}
		norm.RootReplyID = c.tokenUsageRootReplyID()
		sourceEventUsage := c.r.lifecycleOrDefault(norm.Harness).SourceEventTokenUsage
		norm.SourceEventTokenUsage = sourceEventUsage
		if sourceEventUsage {
			// Source-event identity prefers the mapper's provider+responseId
			// or SDK wsUsageID. Fall back to holder sequence; an unstamped
			// seq-0 legacy delivery must not mint a process-local counter.
			if norm.EventID == "" && seq > 0 {
				norm.EventID = fmt.Sprintf("%s:%s:%d:%d", c.rec.ReplyID, c.rec.HolderID, seq, i)
			}
		} else if seq > 0 {
			norm.EventID = fmt.Sprintf("%s:%s:%d:%d", c.rec.ReplyID, c.rec.HolderID, seq, i)
		} else {
			norm.EventID = fmt.Sprintf("%s:d:%d:%d", c.rec.ReplyID, norm.At.UnixMilli(), tokenUsageDeliveryCounter.Add(1))
		}
		fn(norm)
	}
}

// tokenUsageRootReplyID never locks another conversation during emission.
// Resident parent edges are immutable; cold edges are already indexed under r.mu.
func (c *conv) tokenUsageRootReplyID() string {
	root := c.rec.ReplyID
	if c.rec.Parent == nil {
		return root
	}
	id := c.rec.Parent.ReplyID
	seen := map[string]bool{root: true}
	c.r.mu.Lock()
	defer c.r.mu.Unlock()
	for id != "" && !seen[id] {
		seen[id] = true
		root = id
		if ancestor := c.r.convs[id]; ancestor != nil {
			id = ancestor.tokenUsageParentID
			continue
		}
		var parent *ParentRef
		if rec, ok := c.r.closed[id]; ok {
			parent = rec.Parent
		} else if summary, ok := c.r.closedIndex[id]; ok {
			parent = summary.state.Parent
		}
		if parent == nil {
			break
		}
		id = parent.ReplyID
	}
	return root
}

// changed tells the daemon a lead's state outside its live snapshot moved
// (pending approvals, the reported mode, the background task count).
func (c *conv) changed(quiet bool) {
	if !quiet {
		c.r.notify(c.rec.ReplyID, c.rec.Root)
	}
}

// bgResumeGrace is how long an idle non-lead worker preserves derived holding
// after its last background task finishes, waiting for the harness's
// self-resumed wakeup turn before arming idle stop and restart checks.
var bgResumeGrace = 6 * time.Second

func (c *conv) armBgGrace() {
	c.stopBgGrace()
	c.bgGraceTimer = time.NewTimer(bgResumeGrace)
}

func (c *conv) stopBgGrace() {
	if c.bgGraceTimer != nil {
		c.bgGraceTimer.Stop()
		c.bgGraceTimer = nil
	}
}

// beginTurn projects a harness-initiated turn or a standalone prompt after
// its send succeeds. Ordinary input turns publish their start in kickInput.
func (c *conv) beginTurn(quiet bool) {
	if !quiet {
		// Unsolicited starts have no prompt checkpoint to revoke idle.
		c.holderIdleLine = 0
		if c.rec.HolderIdleSeq != 0 {
			c.update((*Record).clearHolderIdle)
		}
	}
	if c.turn || c.pendingSettlement != nil {
		return
	}
	c.prepareTurnGen()
	c.acpRecoveryRetried = false
	c.onIdleCompactionTurnBegin()
	c.stopIdle()
	c.stopBgGrace()
	// A harness start is visible before apply and the task checkpoint.
	// Bridge that interval only for a turn that will open a parent result.
	opensTask := !quiet && !c.compactCommand && !c.compactInternalTurn &&
		c.rec.Parent != nil && (!c.rec.TurnOpen || c.rec.TurnStartedAt == 0)
	c.setStatus(func() {
		c.turn = true
		c.pendingDuringTurn = opensTask || c.holding
		c.holding, c.holdingShell = false, false
		if !quiet {
			c.lastErr = ""
		}
	})
	if !opensTask {
		c.refreshHolding()
	}
	c.apply(wslive.Event{Kind: wslive.KindTurnStart}, quiet)
	c.replayAbort = nil
	if c.replaying && c.replayTurnReason == wslive.TurnAborted {
		c.replayAbort = &replayedAbort{reply: c.reply, err: c.replayTurnError}
	}
	// A native command turn borrows the open task's lifetime. Its
	// cancellation still owes the parent the pre-cut reply.
	if !c.openCutCommand() {
		c.reply = ""
	}
	c.replayTurnError, c.replayTurnReason = "", ""
	if !quiet && !c.replaying && !c.wrapHold {
		c.snapshotBoardRevision()
	} else {
		c.wbRev, c.wbRevOK = 0, false
	}
	if !quiet {
		c.turnDaemonInternal = c.turnDaemonInternal || c.compactInternalTurn || c.compactCommand || c.compacting
		c.notifyLeadBusy()
		// There is no newly drained input, so the turn keeps the last mark.
		if opensTask {
			nowMs := c.r.now().UnixMilli()
			c.update(func(rec *Record) {
				if !rec.TurnOpen || rec.TurnStartedAt == 0 {
					rec.TurnStartSeq = c.seq
				}
				if !rec.TurnOpen {
					if rec.TurnStartedAt > 0 {
						rec.LastTurnStartedAt = rec.TurnStartedAt
					} else if nowMs > 0 {
						rec.LastTurnStartedAt = nowMs
					}
				}
				rec.TurnOpen = true
				openActivitySegment(rec, nowMs)
				c.pendingDuringTurn = false
			})
		}
		c.started()
	}
}

// endTurn closes the running turn, applies settings changed during it, and
// submits the messages held meanwhile.
func (c *conv) endTurn(turnErr string, quiet bool) {
	// The cutover's instruction goes once the turn is over: a steer into the
	// running turn would replace it.
	defer c.sendCutoverInstruction()
	defer c.publishCompaction(false)
	// A milestone deferred behind an MCP call belongs to this turn only.
	c.compactMilestoneDeferred = false
	compactCommand, wasCompacting := c.compactCommand, c.compacting
	if quiet {
		// A command-response backend can confirm /compact without a
		// CompactStart. The preceding cut and dispatch frontier distinguish
		// that response from the task's own TurnEnd.
		if pc := c.rec.PendingCompaction; (c.replayAbort != nil || c.frozenCut()) && compactCommand && pc != nil &&
			pc.Stage == compactStageRunning && c.eventSeq > pc.AfterSeq &&
			c.r.opts.Backends[c.rec.Backend].CompactionProtocol().CommandEndConfirms {
			c.replayOpenedCompaction = true
		}
		if c.replayOpenedCompaction {
			c.settleQuietReplayedCompaction(c.compactCommandConfirmed(turnErr, compactCommand))
		}
	} else {
		if c.summaryPending == nil {
			c.compactCommand = false
			c.stopCompactWatchdog()
		}
		if c.compacting {
			if c.compactCommandConfirmed(turnErr, compactCommand) {
				origin := c.compactOrigin
				if origin == "" {
					origin = wslive.CompactOriginNative
				}
				c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd})
				c.recordInferredCompaction(origin, "command_end", 0, 0)
				c.apply(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd, Trigger: origin})
			} else {
				c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed})
				c.apply(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed, Text: turnErr})
			}
		}
	}
	if !quiet {
		// The runner accepted the logical turn's end (a watchdog continue
		// returned before reaching here), so agy native rows stop being
		// observed; settling them before the turn end's forced snapshot
		// puts them on disk in that write. A replayed (quiet) end never
		// settles them, and a live end during a replay only notes them:
		// replayDone settles them, once.
		c.endAgyNativeObservation(c.r.opts.Now().UnixMilli())
	}
	if c.wrapHold && !c.rec.Lead && c.rec.Parent != nil && !quiet {
		// A gap while streaming is reconciled at agent_settled, not left
		// dependent on acknowledgements that may have left the ring.
		// Either this probe or the original replay probe may return first.
		if c.compactCutAttributor() != nil {
			c.replayTurnError = turnErr
		}
		if owner, ok := c.proc.(recoveryStreamSettlementOwner); !ok || !owner.recoveryStreamOwnsSettlement() {
			c.probeWorkerRecovery()
			return
		}
	}
	if !c.turn && !c.rec.Lead && !compactCommand && !wasCompacting {
		return
	}
	ran := c.turn
	if c.turn {
		c.setStatus(func() { c.turn = false })
		c.apply(wslive.Event{Kind: wslive.KindTurnEnd, Reason: c.summaryReason}, quiet)
	}
	if c.replaying && c.rec.BoardSidecarActive != nil && (c.eventSeq == 0 || c.eventSeq > c.rec.TurnStartSeq) {
		// A replayed lead end skips normal settlement. Ignore historical
		// ends before the prompt that owns the checkpoint.
		c.update(func(rec *Record) { rec.BoardSidecarActive = nil })
	}
	reason := c.summaryReason
	recovered := c.compactCut.recovered != nil && c.compactCut.recovered == c.compactPending
	attributedWorker := c.compactCutAttributor() != nil && c.rec.Parent != nil
	attributedSelfCut := attributedWorker && c.compactPending != nil && c.compactPending.selfQueued
	if recovered && attributedWorker && c.restoredCompactCut() != c.compactPending {
		// A later agent_start invalidates even a native aborted flag.
		c.compactCut.recovered = nil
	}
	cut := c.consumeCompactCut(turnErr, quiet)
	if cut {
		// Cancellation diagnostics acknowledge our own cut, not a failed task.
		turnErr = ""
	}
	c.settleNativeReconcile(cut, quiet, turnErr)
	c.turnSettled(turnErr, quiet, compactCommand)
	internalPrompt := c.clearAgyInternalPrompt()
	if c.replaying && c.rec.Parent != nil {
		c.recordReplayTurn(turnErr, reason, ran)
	} else if c.replaying && c.rec.Lead && c.rec.UnansweredInputs != nil {
		// A replayed historical end cannot acknowledge a later interrupt.
		if pc := c.rec.PendingCompaction; pc != nil && c.eventSeq > max(c.rec.TurnStartSeq, pc.AfterSeq) {
			c.replayTurnError, c.replayTurnReason = turnErr, reason
		}
	}
	if quiet {
		if internalPrompt {
			c.compactInternalTurn = false
		}
		return
	}
	if ran && !compactCommand && !c.replaying {
		c.clearCompactionSteerReplies()
		// A daemon hard-cap interrupt aborts the turn yet still resumes it,
		// unless the per-turn auto-rotation cap fired (hardAbort).
		hardInt := c.compactHardInterrupt
		hardAbort := c.compactHardAbort
		c.compactHardInterrupt = false
		c.compactHardAbort = false
		if hardAbort {
			if turnErr == "" {
				turnErr = fmt.Sprintf("compaction rotation cap reached (%d automatic compactions in one turn); stopped to prevent compaction loop", compactTurnRotationCap)
			}
			c.compactContinueAtIdle = false
			c.compactIdleInternal = false
			c.recordCapAbortFence()
		} else {
			c.compactContinueAtIdle = turnErr == "" && (c.summaryReason != wslive.TurnAborted || hardInt || cut)
			c.compactIdleInternal = c.compactInternalTurn
			c.compactHardForce = hardInt
			c.stageHardCompaction(c.compactContinueAtIdle, c.compactIdleInternal)
			c.compactHardForce = false
			// The native abort acknowledges the cut. Only an unrelated
			// child abort should interrupt the parent task.
			if cut || hardInt && c.compactContinueAtIdle {
				reason = ""
			}
			if !c.rec.Lead && c.compactHardHandled && c.compactionBudgetError() != "" {
				turnErr = c.compactionBudgetError()
				c.compactInternalTurn = false
				c.recordCapAbortFence()
			}
		}

		resumeCut := turnErr == "" && c.compactPending != nil && c.compactPending.resume &&
			(cut || hardInt && !hardAbort && c.compactContinueAtIdle)
		if resumeCut && hardInt && c.rec.DurableTurn != nil {
			c.compactCutResume = true
		}
		// A reportable child's ordinary checkpoint clears the journal
		// together with its result, including on a settlement retry.
		if resumeCut || c.rec.Parent == nil || !c.rec.TurnOpen || c.compactInternalTurn {
			c.settleNativeUnanswered(resumeCut)
		}
	}
	// Even an interim checkpoint closes TurnOpen. Keep the original task
	// through an attributed self-queued cut, just as for a replayed acknowledgement.
	keepOpen := cut && c.compactCutResume && turnErr == "" && (recovered || attributedSelfCut)
	// A provider failure need not carry an abort flag. Drop this task's
	// continuation while leaving independent account-slot rotations alone.
	failedCut := turnErr != "" && (recovered || attributedSelfCut || attributedWorker && c.hasQueuedTaskResume())
	if !c.replaying && c.rec.Parent != nil && c.rec.TurnOpen && !compactCommand &&
		(reason == wslive.TurnAborted || failedCut) &&
		c.compactPending != nil && c.compactPending.resume && !c.r.durableProcess(c.rec.Backend) {
		c.dropTaskContinuation()
	}
	c.finishEndedTurn(turnErr, reason, ran, compactCommand, wasCompacting, keepOpen)
}

func classifyTurnEnd(turnErr, reason string) (string, string) {
	if turnErr != "" {
		return TurnFailed, turnErr
	}
	if reason == wslive.TurnAborted {
		return TurnInterrupted, "turn aborted"
	}
	return TurnDone, ""
}

func (c *conv) finishEndedTurn(turnErr, reason string, ran, compactCommand, wasCompacting, keepOpen bool) {
	wasCompactInternal := c.compactInternalTurn
	wasAlarmCheckOnly := c.turnAlarmCheckOnly
	wasDaemonInternal := !wasAlarmCheckOnly && (wasCompactInternal || compactCommand || wasCompacting || c.turnDaemonInternal)
	c.turnAlarmCheckOnly, c.turnDaemonInternal = false, false
	// Late usage samples belong to the completed alarm check too. Keep its
	// advisory suppression until another real turn is admitted.
	c.alarmNudgeSuppressed = wasAlarmCheckOnly
	c.resumeFallbackRetried = false
	c.resumeInputs = nil
	reportable := ran && !keepOpen && !c.replaying && !compactCommand && !wasCompactInternal && (c.rec.Parent == nil || c.rec.TurnOpen)
	if !reportable || c.rec.Parent == nil {
		reason = ""
	}
	// An executor's usage-limit alert can end with a clean abort. Classify
	// the quota failure before generating a generic abort diagnostic.
	if reportable && c.owned.isPersistent() && c.usageLimitSettled && turnErr == "" {
		turnErr = "whiteboard executor usage limit reached"
	}
	status, turnErr := classifyTurnEnd(turnErr, reason)
	// Observers must see the terminal diagnostic in the same emission as
	// the settled lifecycle, including mapped Pi agent_settled failures.
	if turnErr != "" {
		c.setStatus(func() { c.lastErr = turnErr })
	}
	// completeTurn clears the reply; the whiteboard nudge judges it afterwards.
	turnReply := c.reply
	if wasCompactInternal {
		c.compactInternalTurn = false
		c.reply = ""
		c.watched()
	} else if reportable {
		// A clean abort has a diagnostic for observers, but the executor
		// formats its own interruption report from the status alone.
		if status == TurnInterrupted && c.owned.isPersistent() {
			turnErr = ""
		}
		if !c.settleOrRetry(status, turnErr, c.turnMark) && c.pendingSettlement == nil {
			// The durable loop replays this same admitted turn's end after
			// a failed checkpoint. Keep its original cut acknowledgement
			// eligible for consumeCompactCut until that transaction commits.
			if status == TurnDone && c.compactCutResume && c.rec.DurableTurn != nil {
				c.compactCut.issued = c.compactPending
			}
			return // durable journal recovery owns the next step
		}
		// A non-durable failure still needs the turn's cleanup below.
		// Its kick stays queued behind the outstanding checkpoint.
		if !wasCompacting && !wasAlarmCheckOnly {
			c.stageWhiteboardNudge(turnErr, turnReply)
		}
		if c.r.lifecycle(c.rec.Backend).TurnActivity && c.r.opts.AgyActivity != nil {
			c.r.opts.AgyActivity()
		}
	}
	if !keepOpen && c.pendingSettlement == nil && c.rec.HolderID != "" {
		// The ordinary lead settlement can publish in memory only. Persist
		// its proof together with the whole-line cursor, unless a successor
		// starts before that line finishes. A probe has no pending line.
		if c.lineOpen != 0 {
			c.holderIdleLine = c.lineOpen
		} else {
			c.persistHolderIdle()
		}
	}
	if c.replaying {
		return
	}
	alarmSnap := c.leadTurnSnapshot(wasAlarmCheckOnly, wasDaemonInternal, turnReply)
	if ran || wasDaemonInternal {
		c.notifyLeadTurnSettled(alarmSnap)
	}
	if c.rec.Lead {
		// Track hosted lead activity in memory only; persists when agent.json
		// is already written (never adds a per-turn disk write).
		c.setStatus(func() { c.rec.LastActiveAt = c.r.opts.Now().UTC().Format(time.RFC3339) })
	}
	c.disarmWrapHoldCancelGrace()
	if c.wrapHold {
		c.interruptAsked = false
	}
	c.wrapHold = false
	// Steers written to the turn that the turn did not take go as the next one.
	c.unsteer(false)
	if err := c.applyGrantLaunch(); err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: %v\n", c.rec.ReplyID, err)
	}
	hadProc := c.proc != nil
	c.applySettings()
	settingsStopped := hadProc && c.proc == nil
	c.onIdleCompactionTurnEnd(ran, wasCompactInternal, compactCommand, wasCompacting)
	compactionFirst := c.compactPending != nil || c.compactResume
	c.restartIfDue()
	c.authRefreshAfterSettingsStop(settingsStopped)
	c.kick()
	if compactionFirst {
		c.restartIfDue()
	}
	// A newly admitted turn already cleared holding in beginTurn.
	if !c.turn && c.refreshHolding() {
		c.watched()
	}
	c.flushRecord()
	if !c.turn && !c.compacting && !c.compactCommand {
		c.armIdle()
		c.notifyLeadIdle(alarmSnap)
		c.maybeArmIdleCompactionNudge()
	}
}

func (c *conv) checkModelSetting(model *string) error {
	if model != nil && c.rec.Lead {
		if provider, ok := c.r.opts.Backends[c.rec.Backend].Backend.(leadProviderAdmitter); ok {
			if err := provider.admitLeadProvider(c.rec.Provider, *model); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *conv) setDashboardControlAccess(enabled bool) error {
	if !c.rec.Lead {
		return badRequest("dashboard_control_access applies to a lead session only")
	}
	if c.r.isChildRecord(c.record()) {
		return &requestError{status: http.StatusForbidden, msg: "child session settings are fixed at spawn"}
	}
	if c.record().DashboardControlAccess == enabled {
		return nil
	}
	if err := c.update(func(rec *Record) {
		rec.DashboardControlAccess = enabled
	}); err != nil {
		return err
	}
	if !enabled && c.r.opts.OnRevokeDaemonGrants != nil {
		c.r.opts.OnRevokeDaemonGrants(c.rec.ReplyID)
	}
	c.changed(false)
	return nil
}

type piPreviousSettings struct {
	model, effort, bundle, tier string
}

func (c *conv) setSettings(model, effort *string) error {
	pi, isPi := c.proc.(*pirpcProcess)
	retry := isPi && model != nil && pi.needsModelRefresh()
	// An idle rejection can be returned synchronously without publishing
	// or persisting any part of the requested model/effort pair.
	selected, restart := false, false
	if isPi && model != nil && !c.turn && !c.replaying && !c.dirtyPermission {
		rec := c.record()
		if *model != rec.Model || retry {
			err := pi.SetModel(piModelTarget(rec.Provider, *model))
			if errors.Is(err, errPiModelRejected) {
				return err
			}
			selected, restart = err == nil, err != nil
		}
	}
	c.update(func(rec *Record) {
		if isPi && !selected && !restart && model != nil && (*model != rec.Model || retry) && pi.beforeSwitch == nil {
			pi.beforeSwitch = &piPreviousSettings{rec.Model, rec.Effort, rec.TierBundle, rec.TierBundleTier}
			c.dirtyModel = true
		}
		if model != nil && *model != rec.Model {
			rec.TierBundle = ""
			rec.TierBundleTier = ""
			rec.Model = *model
			c.dirtyModel = !selected
		}
		if effort != nil && *effort != rec.Effort {
			rec.TierBundle = ""
			rec.TierBundleTier = ""
			rec.Effort = *effort
			c.dirtyEffort = true
		}
	})
	if restart {
		c.stopProcess("")
	}
	if !c.turn {
		c.applySettings()
	}
	return nil
}

// setConvHistoryAccess persists the lead's conv_history_access flag without
// stopping or restarting a running process (decision 1640).
func (c *conv) setConvHistoryAccess(enabled bool) error {
	if !c.record().Lead {
		return &requestError{status: http.StatusForbidden, msg: "conv_history_access applies to lead sessions only"}
	}
	changed := false
	if err := c.update(func(rec *Record) {
		if rec.ConvHistoryAccess != enabled {
			rec.ConvHistoryAccess = enabled
			changed = true
		}
	}); err != nil {
		return err
	}
	if changed {
		c.r.notify(c.rec.ReplyID, c.rec.Root)
	}
	return nil
}

// applySettings carries changed settings to the process at a turn
// boundary: in-stream when the backend can, and only otherwise by stopping
// the process so the next turn restarts it with the new values on the same
// backend session. A restart ends the session's background work with the
// process, so it is the last resort.
func (c *conv) applySettings() {
	model, effort, mode, permission, reconcile := c.dirtyModel, c.dirtyEffort, c.dirtyMode, c.dirtyPermission, c.reconcileMode
	if c.replaying {
		return
	}
	c.dirtyModel, c.dirtyEffort, c.dirtyMode, c.dirtyPermission, c.reconcileMode = false, false, false, false, false
	if c.proc == nil || (!model && !effort && !mode && !permission) {
		return
	}
	rec := c.record()
	restart := false
	controls := controlsFor(c.proc)
	if permission && (!rec.Lead || c.r.durableProcess(rec.Backend) || c.r.lifecycle(rec.Backend).RestartLeadOnPermissionChange ||
		c.launchedNativeAuto != (c.r.configuredLeadApprovalStrategy(rec, c.dir) == ApprovalStrategyNativeAuto)) {
		restart = true
	}
	if model && !restart {
		target := rec.Model
		pi, isPi := c.proc.(*pirpcProcess)
		if isPi {
			target = piModelTarget(rec.Provider, target)
		}
		err := controls.SetModel(target)
		if isPi && pi.beforeSwitch != nil && errors.Is(err, errPiModelRejected) {
			// An explicit refusal leaves the host on its previous selection.
			// Undo the queued settings as a unit, including a paired effort.
			prev := pi.beforeSwitch
			c.update(func(r *Record) {
				r.Model, r.Effort = prev.model, prev.effort
				r.TierBundle, r.TierBundleTier = prev.bundle, prev.tier
			})
			effort = false
			c.changed(false)
		} else if err != nil {
			restart = true
		}
		if isPi {
			pi.beforeSwitch = nil
		}
	}
	if effort && !restart && controls.SetEffort(rec.Effort) != nil {
		restart = true
	}
	if mode && !restart {
		level, _, err := c.r.leadPermission(rec, c.dir)
		if err != nil {
			c.setStatus(func() { c.lastErr = err.Error() })
			return
		}
		// The accepted native target is already in Record. Common selection
		// writes its mapping there; a permitted native control keeps its literal
		// mode. Only an actual new launch remaps explicit common intent.
		target := rec.launchPermissionMode()
		if mode := c.cutoverLaunchMode(); mode != "" {
			// A live settings change keeps the saved preference only.
			target = mode
		}
		if err := controls.setPermissionMode(target); err != nil {
			if reconcile {
				fmt.Fprintf(c.r.opts.Log, "agent %s: permission reconciliation: %v\n", rec.ReplyID, err)
				c.permissionNudge(level, false, c.activeMode)
			} else {
				restart = true
			}
		} else if sizer, ok := c.proc.(injectedPromptSizer); ok {
			if n := sizer.injectedPromptBytes(); n >= 0 && n != rec.InjectedPromptBytes {
				c.update(func(r *Record) { r.InjectedPromptBytes = n })
			}
		}
	}
	if restart {
		c.stopProcess("")
	}
}

func (c *conv) armIdle() {
	c.stopIdle()
	if c.proc != nil && c.idleAfter > 0 {
		c.idle = time.NewTimer(c.idleAfter)
	}
}

func (c *conv) stopIdle() {
	if c.idle != nil {
		c.idle.Stop()
		c.idle = nil
	}
}

// close ends the conversation's current lifetime. It marks it closed
// first, under mu, so a Send either wrote before (and its message is
// dropped below with the other held ones) or is refused. A retiring holder
// whose stop fails again refuses it first (closeRetired): nothing is marked
// closed, and the conversation keeps its heartbeat retry.
func (c *conv) close() error {
	if err := c.closeRetired(); err != nil {
		return err
	}
	if c.closedMirror.Load() {
		return nil
	}
	if c.r.durableProcess(c.rec.Backend) {
		return c.closeDurable()
	}
	c.closeIf(nil)
	return nil
}

// closeIfPermitted is close guarded by done under wmu+mu; it reports whether
// the conversation closed.
func (c *conv) closeIfPermitted(done func() bool) (bool, error) {
	if err := c.closeRetired(); err != nil {
		return false, err
	}
	if c.closedMirror.Load() {
		return false, nil
	}
	if c.r.durableProcess(c.rec.Backend) {
		return c.closeDurableIf(done)
	}
	return c.closeIf(done), nil
}

// closeIf is close when done (nil for always) holds in the same mu hold
// that marks the conversation closed, and reports whether it closed. It
// runs in the loop.
func (c *conv) closeIf(done func() bool) bool {
	selection := c.r.permissionSlot(c.rec.ReplyID, c.dir)
	selection.admission.Lock()
	c.wmu.Lock()
	c.mu.Lock()
	if done != nil && !done() {
		c.mu.Unlock()
		c.wmu.Unlock()
		selection.admission.Unlock()
		return false
	}
	if done != nil {
		clearTransientQueues(&c.rec)
	}
	c.rec.ClosedAt = c.r.opts.Now().UTC().Format(time.RFC3339)
	// The completion fence (AdmitCompletion): a notice admitted under an
	// earlier generation never reaches the conversation again, revived or not.
	c.rec.OpenGen++
	c.rec.QuotaContinuation = nil
	c.rec.PendingCompaction = nil
	c.rec.UnansweredInputs = nil
	c.closed = true
	c.syncStateLocked()
	rec := c.rec
	c.mu.Unlock()
	if err := c.r.persistAgentRecord(c.dir, rec); err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: record write: %v\n", rec.ReplyID, err)
	}
	c.wmu.Unlock()
	selection.admission.Unlock()
	c.finishClose()
	return true
}

func (c *conv) notifyCompanionActivity() {
	fn := c.r.opts.OnCompanionActivity
	if fn == nil {
		return
	}
	if c.rec.CompanionRole != "" {
		fn(c.rec.CompanionRole, c.rec.ReplyID, c.rec.WSKey)
		return
	}
	parent := c.rec.Parent
	for depth := 0; parent != nil && depth < 8; depth++ {
		prec, ok := c.r.memoryRecordOf(parent.ReplyID)
		if !ok {
			break
		}
		if prec.CompanionRole != "" {
			fn(prec.CompanionRole, prec.ReplyID, prec.WSKey)
			return
		}
		parent = prec.Parent
	}
}

// harnessReported resolves the backend's catalog profile at the version
// the process reported, demotes the items its init shape does not support,
// and offers the command list again under the result. A backend with no
// profile stays handle-only: no grades, no demotion, no warning.
func (c *conv) harnessReported(report HarnessReport, quiet bool) {
	c.r.noteHarnessVersion(c.rec.Backend, report.Version, c.launchBinary)
	profile := c.r.opts.Backends[c.rec.Backend].Catalog
	if profile == nil {
		return
	}
	role := RoleWorker
	if c.rec.Lead {
		role = RoleLead
	}
	caps := profile.Resolve(role, report.Version)
	caps.demote(report.Demoted)
	if c.rec.CompanionRole == companionRoleRigStudio && caps.Grade(ItemApproval) != GradeNative {
		c.setStatus(func() { c.lastErr = "rig-studio harness lacks native approval; choose claude, agy, codex, or werk" })
		c.stopProcess("")
		c.notifyProcessCrash()
		return
	}
	if c.caps != nil && reflect.DeepEqual(*c.caps, caps) {
		return
	}
	if !quiet && (caps.Unverified || len(caps.Demoted) > 0) {
		fmt.Fprintf(c.r.opts.Log, "agent %s: harness version %q (verified %s..%s) runs on %s's capabilities; demoted by its init: %v\n",
			c.rec.ReplyID, report.Version, caps.Oldest, caps.Newest, caps.ProfileVersion, caps.Demoted)
	}
	// A whole-record copy takes mu (record): Send stamps rec under it.
	rec := c.record()
	before := c.r.withPlaybookCommands(rec, allowedCommands(c.commands, c.caps))
	c.setStatus(func() { c.caps = &caps })
	if c.commands != nil {
		if after := c.r.withPlaybookCommands(rec, allowedCommands(c.commands, c.caps)); !slices.Equal(after, before) {
			c.apply(wslive.Event{Kind: wslive.KindCommands, Commands: after}, quiet)
		}
	}
	c.changed(quiet)
}

// setExtChatAccess changes desired access without restarting the process.
// The loop serializes settings; avoid update entirely for an unchanged grant.
func (c *conv) setExtChatAccess(plugins []string) error {
	plugins, err := normalizeExtChatAccess(plugins)
	if err != nil {
		return err
	}
	rec := c.record()
	if !rec.Lead || rec.Parent != nil {
		return &requestError{status: http.StatusForbidden, msg: "ext_chat_access applies to lead sessions only"}
	}
	if slices.Equal(rec.ExtChatAccess, plugins) {
		return nil
	}
	if err := c.update(func(rec *Record) { rec.ExtChatAccess = slices.Clone(plugins) }); err != nil {
		return err
	}
	c.r.notify(rec.ReplyID, rec.Root)
	return nil
}

// emitPermissionDenial projects a completed refusal without opening an approval.
func (c *conv) emitPermissionDenial(d *wslive.PermissionDenial) {
	c.apply(wslive.Event{Kind: wslive.KindPermissionDenied, PermissionDenial: d})
}
