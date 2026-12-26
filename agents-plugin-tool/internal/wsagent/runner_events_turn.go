package wsagent

import (
	"fmt"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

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
	c.beginTurnWith(quiet, false)
}

func (c *conv) beginTurnWith(quiet, internalStart bool) {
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
	// A lead turn some other input started supersedes a pending continuation.
	if wl := c.rec.WSToolLoss; !quiet && c.rec.Lead && !internalStart && !c.isInternalTurn() && wl != nil && (wl.Stage == wsToolLossStageHeld || wl.Stage == wsToolLossStageAttempted) {
		c.update(func(rec *Record) { noteWSToolLossTurnStart(rec) })
	}
	c.prepareTurnGen()
	c.resetWSToolLossTurn()
	c.acpRecoveryRetried = false
	c.onIdleCompactionTurnBegin()
	c.stopIdle()
	c.disarmSupersededRecycle()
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
					rec.setTurnStartSeq(c.seq)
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
				if internalStart || c.isInternalTurn() {
					noteWSToolLossInternalTurnStart(rec)
				} else {
					noteWSToolLossTurnStart(rec)
				}
				c.pendingDuringTurn = false
			})
			c.deliverSupersededWSToolLoss()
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
	// Read before the reason is dropped and the error rewritten below.
	c.wsToolLoss.qualified = c.wsToolLossQualifies(turnErr, reason, wasCompactInternal || wasAlarmCheckOnly || compactCommand || wasCompacting)
	clean := turnErr == "" && reason != wslive.TurnAborted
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
		c.settleLeadWSToolLoss(c.wsToolLoss.flag, c.wsToolLoss.qualified, clean)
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
		c.restartSupersededRecycle(supersededTurnGrace)
	}
}
