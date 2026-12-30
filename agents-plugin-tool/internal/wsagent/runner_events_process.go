package wsagent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

// processExited handles a process whose output ended without the runner
// stopping it.
func (c *conv) processExited() {
	c.processExitedWithoutRecovery()
}

func (c *conv) processExitedWithoutRecovery() {
	if c.retiredSummaryPending() {
		return
	}
	if c.degenerationProcessExit() {
		return
	}
	// A dead process owns no retry: veto and drop any in-flight effort
	// attempt, then let the normal exit settlement below run.
	c.resetPiEffortForNewTurn()
	c.escalationProcessEnded()
	c.cancelSummaryRotation(errSummarySuperseded)
	if c.turn && c.compactCommand {
		// EOF can truncate a replay in the middle of the command turn.
		if c.replayAbort != nil {
			c.recordReplayTurn("", "", true)
		}
		c.setStatus(func() { c.turn = false })
		c.apply(wslive.Event{Kind: wslive.KindTurnEnd})
	}
	// CompactEnd can precede the command's TurnEnd. A clean EOF in
	// between loses the command even though compacting is already false.
	const lostCommand = "agent process exited during compaction"
	if !c.replaying && !c.closedMirror.Load() && !c.quitting && c.openCutCommand() {
		c.clearDroppedPendingCompaction()
		c.abandonStandaloneCut(lostCommand)
	}
	if c.compacting {
		c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed})
		c.apply(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed, Text: lostCommand})
	}
	if c.replaying {
		c.dropFailedRejoinLeadQueuedCompaction(false)
	}
	c.compactPending, c.compactCommand, c.compactResume = nil, false, false
	c.compactOrigin = ""
	c.compactHardAbort, c.compactHardStepPending = false, false
	c.compactPostRotationCheck, c.compactPostRotationNoShrink = false, 0
	c.compactFloorCheck = compactionFloorOff
	c.publishCompaction(false)
	c.compactResumeInternal = false
	if !c.quitting {
		c.clearPendingCompactionResume()
	}
	c.compactUsageFresh = false
	c.stopCompactWatchdog()
	rejoining, proc, holder := c.replaying, c.proc, c.rec.HolderID
	c.events = nil
	// No compaction follows from a process that is gone.
	c.holdForLever(false)
	c.interruptAsked = false
	c.compactCut, c.compactCutResume = compactTurnCut{}, false
	failed := c.endedCodexTurnUnconfirmed()
	if c.replaying && c.rec.Parent != nil && !failed {
		// Apply any completed replayed turn before handling an exited child.
		if c.rec.TurnOpen && !c.turn && c.replayBoundary {
			c.settleReplayedTurn()
		} else {
			c.interrupted()
		}
	}
	if proc != nil {
		_ = proc.Close()
		c.releaseHolder(proc)
	}
	c.setStatus(func() {
		c.proc = nil
		c.launchedNativeAuto, c.reattachedNativeAuto = false, false
		if c.lastErr == "" {
			if c.modelWaitFailErr != "" {
				c.lastErr = c.modelWaitFailErr
			} else {
				c.lastErr = "the backend process exited"
			}
		}
	})
	// The ended transport has already been closed and released. Failure owns
	// end cleanup, using the evidence captured before releaseHolder cleared it.
	if failed {
		c.failCodexTurnOn(proc, holder, codexReadExited)
		c.notifyProcessCrash()
		return
	}
	c.processEnded()
	c.notifyProcessCrash()
	if !c.closedMirror.Load() && !c.quitting && c.refreshHolding() {
		c.watched()
	}
	if rejoining {
		// The process ended while no daemon ran: what waited goes to a new
		// one.
		c.replaying, c.replayAsked = false, false
		c.kick()
	}
	c.retryDurableTurn()
	if rejoining {
		c.r.signalMigrationReplaySettled(c)
	}
}

func (c *conv) notifyProcessCrash() {
	if !c.closedMirror.Load() && !c.quitting && c.rec.CompanionRole != "" && c.r.opts.OnCompanionClose != nil {
		c.r.opts.OnCompanionClose(c.rec.CompanionRole, c.rec.ReplyID, c.rec.WSKey, "crash")
	}
}

// processGone handles a rejoin whose holder no longer exists: the process
// ended with it while no daemon ran.
func (c *conv) processGone() {
	c.escalationProcessEnded()
	proc := c.proc
	c.events = nil
	if hp, ok := proc.(holderProcess); ok {
		hp.Detach()
	}
	c.setStatus(func() {
		c.proc = nil
		c.launchedNativeAuto, c.reattachedNativeAuto = false, false
	})
	c.clearWorkerRejoin()
	resumeCut := c.canRecoverFrozenCut()
	resumeRecovery := c.hasSessionRecoveryResume()
	dropQueued := !resumeCut && c.dropFailedRejoinLeadQueuedCompaction(false)
	// Before the record forgets the holder, which the failure names.
	failed := !resumeCut && !resumeRecovery && c.failGoneCodexTurn(proc, c.rec.HolderID)
	c.update(func(rec *Record) {
		rec.resetHolder("", 0)
		if !rec.Lead {
			rec.HandedOffAt = ""
		}
		if resumeCut {
			rec.retireMissingCutHolder()
		} else if dropQueued {
			rec.cancelPendingCompaction()
		}
	})
	c.writeRegistration()
	c.replaying, c.replayAsked = false, false
	if resumeRecovery {
		c.setStatus(func() { c.turn = false })
		c.kick()
		return
	}
	if failed {
		return // recovery failure already ran end cleanup and queued known input
	}
	if resumeCut {
		c.setStatus(func() { c.turn = false })
		c.stopCompactWatchdog()
		c.compacting, c.compactCommand, c.compactResume = false, false, false
		c.restorePendingCompaction(c.rec.PendingCompaction)
	} else {
		c.interrupted()
	}
	c.processEnded()
	if !c.crossHarnessRejoin {
		c.kick()
	}
	c.r.signalMigrationReplaySettled(c)
}

// dropFailedRejoinLeadQueuedCompaction drops a non-durable lead's restored
// Stage=queued compaction when holder rejoin fails and reinstates the normal
// restart restore note unless a richer recovery note is already queued. Callers
// that perform their own record update pass persistClear=false and clear
// rec.PendingCompaction in the same write to avoid extra I/O.
func (c *conv) dropFailedRejoinLeadQueuedCompaction(persistClear bool) bool {
	if c.closedMirror.Load() || c.quitting || !c.rec.Lead || c.r == nil || c.r.durableProcess(c.rec.Backend) || c.quitKeepsRetiredHandoff() {
		return false
	}
	pc := c.rec.PendingCompaction
	if pc == nil || pc.Recovery != nil || pc.Stage != compactStageQueued {
		return false
	}
	c.compactPending = nil
	if !c.compacting && !c.compactCommand {
		c.compactOrigin = ""
	}
	if persistClear {
		c.update((*Record).cancelPendingCompaction)
	}
	c.publishCompaction(false)
	if c.compactNote == "" {
		c.queueRestore(RestoreRestart)
	}
	return true
}

// processEnded settles what ends with a process: its turn, its waiting
// prompts, and what it last reported. Ordinary process ends never retain
// a worker MCP entry; only processEndedEvidence with a proven clean
// idle-stop entry may.
func (c *conv) processEnded() {
	c.processEndedEvidence(nil)
}

// processEndedEvidence is processEnded with retention evidence: parked
// is non-nil only when the caller proved a clean idle stop (parked by
// tryWorkerMCPPark, then successful Close, holder StopError and holder
// release). It is still revalidated at cleanup; every negative voids.
func (c *conv) processEndedEvidence(parked *mcpToken) {
	if c.failEndedCodexTurn() {
		return // the failure ran this cleanup
	}
	c.disarmWrapHoldCancelGrace()
	c.disarmSupersededRecycle()
	degenerationEnded := false
	if d := c.degeneration; d != nil {
		diagnostic := piDegenerationDiagnostic(d.trip)
		c.resetDegenerationForNewTurn()
		c.degenerationMailDiagnostic = diagnostic
		degenerationEnded = true
	}
	c.clearReplayTurn()
	failure := c.modelWaitBackoffFailure
	if degenerationEnded {
		failure = degenerationAbortedError
	}
	if c.modelWaitCancelling || c.modelWaitFailErr != "" {
		failure = c.modelWaitFailure
	}
	// A process loss after retry exhaustion must publish the same visible
	// diagnostic as TurnEnd before disarming the watchdog. Earlier losses still
	// restore the failed attempt's saved reply when no final reply followed.
	if c.pendingSettlement == nil {
		if c.modelWaitFailErr != "" && c.modelWaitRetries >= c.modelWaitMaxRetries {
			c.publishModelWaitExhaustedDiagnostic()
		} else {
			c.restoreModelWaitDiagnostic()
		}
	}
	c.disarmModelWait()
	c.stopIdle()
	hadBgGrace := c.bgGraceTimer != nil
	c.stopBgGrace()
	if c.wrapHold {
		c.interruptAsked = false
	}
	c.holderIdleLine = 0
	c.wrapHold = false
	hadTurn := c.turn
	internal := c.compactInternalTurn
	c.compactInternalTurn = false
	c.clearAgyInternalPrompt()
	// A protected cutover candidate keeps its UnansweredInputs journal
	// verbatim (settleNativeUnanswered's own gate enforces the same
	// retention for every caller); ordinary process loss clears it here
	// exactly as before the cutover path existed.
	if !c.quitting && !c.cutoverProtected() {
		c.settleNativeUnanswered(false)
	}
	if c.turn {
		var reason string
		c.setStatus(func() {
			c.turn = false
			if failure != "" {
				c.lastErr = agyTerminalFailureError(failure, c.lastErr)
				reason = "error"
			}
		})
		c.apply(wslive.Event{Kind: wslive.KindTurnEnd, Reason: reason})
		// A turn the process took with it. A close settles none (its
		// parent ended it), and the daemon's exit leaves it to the next
		// daemon (interrupted).
		if !c.closedMirror.Load() && !c.quitting && !internal && c.rec.DurableTurn == nil && (c.rec.Parent == nil || c.rec.TurnOpen) {
			turnErr := c.lastError()
			if degenerationEnded {
				turnErr = degenerationAbortedError
			}
			c.settleOrRetry(TurnFailed, turnErr, c.turnMark)
		}
		if internal && c.pendingSettlement == nil {
			c.reply = ""
			c.watched()
		}
	}
	// Retention is evidence-scoped: a proven clean idle stop keeps the
	// parked entry resolvable and the record's MCP fields, revoking only
	// the capability - and only when no failure, close or quit raced in
	// since the park. Every other exit voids the entry and forgets them.
	retained := false
	if parked != nil {
		c.mu.Lock()
		failed := c.closed || c.quitting || c.lastErr != "" || c.rec.TurnOpen
		c.mu.Unlock()
		retained = !failed && c.r.revokeCapabilityForParked(c.rec.ReplyID, parked)
	}
	if !retained {
		c.r.revokeToken(c.rec.ReplyID)
	}
	if c.r.opts.OnRevokeDaemonGrants != nil {
		c.r.opts.OnRevokeDaemonGrants(c.rec.ReplyID)
	}
	if retained {
		if c.rec.Capability != "" {
			c.update(func(rec *Record) { rec.Capability = "" })
		}
	} else if c.rec.Capability != "" || c.rec.MCPToken != "" {
		c.update(func(rec *Record) { rec.Capability = ""; rec.forgetMCP() })
	}
	if !c.hasSessionRecoveryResume() && c.requeueSteered() && !c.closedMirror.Load() && !c.quitting {
		// The steered reports the process took with it go as the next
		// turn; nothing else would send them.
		c.signalInbox()
	}
	c.clearApprovals()
	c.harnessState = ""
	c.checkAction(false)
	hadBackgroundTasks := c.bgTasks != 0
	c.setStatus(func() {
		c.activeMode, c.bgTasks, c.dashboardControlEffective = "", 0, false
		c.background, c.monitors = nil, nil
	})
	c.clearProcessMCP()
	c.clearWorkerRejoin()
	holdingChanged := c.refreshHolding()
	if hadBackgroundTasks || hadBgGrace || (!c.closedMirror.Load() && !c.quitting && holdingChanged) {
		// A child's held background state clears and its parent's idle
		// timer re-arms once the process exits and clears background work
		// (including when the process exits during bgResumeGrace).
		c.watched()
	}
	c.retry, c.alerted, c.quotaUsageLimitAlerted, c.quotaUsageLimitHandled = nil, false, false, false
	c.syncHost(true)
	// A replay the process's end cut short still resolves what it staged of
	// agy native rows and what the restored recovery file held (dropping
	// the rows retention had evicted, settling the rows a live turn end
	// accepted during it), before endAgents fails the rest; a path that
	// cleared replaying first still holds the file (diskHold). The fold's
	// single write carries this end's other changes too.
	if len(c.agyNativeReplay.staged) > 0 || c.replaying || c.live.diskHold {
		if !c.finishAgyNativeReplay(true) {
			c.live.writeSnapshot()
		}
	} else {
		c.live.endAgents()
		c.live.writeSnapshot()
	}
	if !c.closedMirror.Load() && !c.quitting && !hadTurn && !hadBackgroundTasks && !hadBgGrace && !holdingChanged {
		c.watched()
	}
	c.r.notify(c.rec.ReplyID, c.rec.Root)
}

func (c *conv) clearAgyInternalPrompt() bool {
	if !c.r.internalPrompt(c.record()) {
		return false
	}
	c.update(func(rec *Record) {
		rec.TurnStartedAt = 0
		rec.checkpointUnanswered()
	})
	return true
}

// releaseHolder forgets the holder of an ended lead process, unless it
// could not be ended: then the record keeps it, and the next start ends it
// before anything runs (retireHolder). A child that exited with its exit
// acknowledgement pending keeps the holder too, without a session error.
func (c *conv) releaseHolder(proc Process) {
	c.holderIdleLine = 0
	hp, ok := proc.(holderProcess)
	if !ok || c.rec.HolderID == "" {
		return
	}
	if c.replaying && !c.r.scanDone() {
		// ErrUnknownHolder is not proof of absence before the first scan.
		// Retain the resume/start fence even if another control stops this
		// restored transport while the archived holder is still unscanned.
		return
	}
	// Close uses stopHolder, which already rejects unknown shard IDs
	// without complete evidence. A successful stop of this exact child
	// remains conclusive after it disappears from a partial inventory.
	if shardStartup.covers(c.rec.HolderID) {
		if id, _, held := hp.HolderInfo(); !held || id != c.rec.HolderID {
			return
		}
	}
	if err := hp.StopError(); exitAckPending(err) {
		fmt.Fprintf(c.r.opts.Log, "agent %s: holder %s kept until the next start: %v\n", c.rec.ReplyID, c.rec.HolderID, err)
		return
	} else if err != nil {
		c.setStatus(func() { c.lastErr = "end the session's process: " + err.Error() })
		fmt.Fprintf(c.r.opts.Log, "agent %s: stop holder %s: %v\n", c.rec.ReplyID, c.rec.HolderID, err)
		return
	}
	c.seqDirty, c.live.ringDirty = false, false
	c.update(func(rec *Record) {
		rec.resetHolder("", 0)
		if !rec.Lead {
			rec.HandedOffAt = ""
		}
	})
	c.writeRegistration()
}

// retiredSummaryPending reports a compaction summary running after its holder
// retired. No process is left to stop, and the retired holder's exit must not
// abort the summary; close and quit still cancel it through their own paths.
func (c *conv) retiredSummaryPending() bool {
	p := c.summaryPending
	return p != nil && p.retired && c.proc == nil && !c.closedMirror.Load() && !c.quitting
}

// interruptRetiredSummary stops the summary passes of a retired-holder
// rotation without abandoning it: the rotation lands on the deterministic
// fallback and respawns with no continuation, never on the retired session.
func (c *conv) interruptRetiredSummary() {
	interruptCut := c.compactCutAttributor() != nil && c.openCutCommand()
	c.summaryPending.cancel(errSummaryInterrupted)
	if c.summaryPending.recovery {
		if c.hasSessionRecoveryResume() {
			interruptCut = false // withdrawal settles this original task
		}
		c.withdrawSessionRecovery()
	}
	c.compactResume, c.compactResumeInternal = false, false
	if pc := c.rec.PendingCompaction; pc != nil && pc.Stage == compactStageRetired && (pc.Resume || pc.ResumeInternal) {
		c.update(func(rec *Record) {
			cp := clonePendingCompaction(rec.PendingCompaction)
			cp.Resume, cp.ResumeInternal = false, false
			rec.PendingCompaction = cp
			rec.rebindUnanswered()
		})
	}
	if interruptCut {
		// The fallback still replaces the retired process, but no
		// continuation remains to settle this open worker task.
		c.compactCutResume = false
		c.settleInterruptedCut()
	}
}

func (c *conv) settleInterruptedCut() {
	status, diagnostic := classifyTurnEnd("", wslive.TurnAborted)
	c.setStatus(func() { c.lastErr = diagnostic })
	c.settleOrRetry(status, diagnostic, c.turnMark)
}

// requestStop is stopProcess for an explicit user or lead stop request (page
// stop, restart, hide, terminal handoff or takeover). During a retired-holder
// summary there is no process left to end: the request cuts the summary short
// instead, which lands on the deterministic fallback and respawns with no
// continuation (interruptRetiredSummary).
func (c *conv) requestStop(reason string) {
	c.cancelCompanionHandoff()
	if c.retiredSummaryPending() {
		c.cancelPendingWSToolLoss()
		c.interruptRetiredSummary()
		return
	}
	c.stopProcess(reason)
}

func compactStopProcessText(reason string) string {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return "agent process stopped during compaction"
	}
	return "agent process stopped during compaction (" + reason + ")"
}

// stopProcess ends the process, if any, ignoring whether the end could
// be evidenced; tree stop uses stopProcessEvidence instead. A running
// turn ends with it. During a retired-holder summary there is no process
// to end, and an incidental stop (an error path or cleanup dropping a
// process that does not exist now) leaves the summary, its result and
// its resume ownership intact; only requestStop and checkInterrupt cut
// it short.
func (c *conv) stopProcess(reason string) {
	_ = c.stopProcessEvidence(reason)
}

// stopProcessEvidence is stopProcess with honest retirement evidence
// for tree stop: a retained retired-holder summary, a still-retiring
// holder, a failed process Close or a failed holder StopError returns
// an error instead of claiming the process ended. A child that exited
// with only its exit acknowledgement pending did end. stopProcess above
// preserves every existing consumer's behavior by ignoring it.
func (c *conv) stopProcessEvidence(reason string) error {
	return c.stopProcessLabelled(reason, "")
}

// stopProcessLabelled is stopProcessEvidence whose daemon-log stop line
// names label (a trigger such as superseded_core) after the reason. The
// label is never persisted: the registration records reason alone.
func (c *conv) stopProcessLabelled(reason, label string) error {
	return c.stopProcessCaused(reason, label, context.Canceled)
}

// stopFailedProcess drops a process that failed on its own. Nobody asked to
// stop, so a pending executor handoff is superseded rather than aborted and
// keeps its mechanical continuation. An unretired holder still blocks the
// replacement launch.
func (c *conv) stopFailedProcess() {
	_ = c.stopProcessCaused("", "", errSummarySuperseded)
}

// stopProcessCaused is stopProcessLabelled with the cause that ends a pending
// compaction summary.
func (c *conv) stopProcessCaused(reason, label string, summaryCause error) error {
	if c.leadRejoinDenied() && c.rec.HolderID != "" {
		return wsholder.ErrUnknownHolderIncomplete
	}
	// Superseded Core recycling also records idle_timeout, but must
	// revoke the old bearer and resume on a fresh host. Only the idle
	// timer may park or defer a stop for an admitted tools/call.
	var parked *mcpToken
	if label == "" {
		var busy bool
		parked, busy = c.tryWorkerMCPPark(reason)
		if busy {
			c.armIdle()
			return nil
		}
	}
	c.disarmWrapHoldCancelGrace()
	if c.retiredSummaryPending() {
		return errTreeRetainedSummary
	}
	c.escalationProcessEnded()
	c.cancelSummaryRotation(summaryCause)
	if c.openCutCommand() && !c.closedMirror.Load() && !c.quitting {
		c.abandonStandaloneCut(compactStopProcessText(reason))
	}
	c.compactCut, c.compactCutResume = compactTurnCut{}, false
	if c.turn && c.compactCommand {
		c.setStatus(func() { c.turn = false })
		c.apply(wslive.Event{Kind: wslive.KindTurnEnd})
	}
	if c.compacting {
		c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed})
		c.apply(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed, Text: compactStopProcessText(reason)})
	}
	if c.replaying {
		c.dropFailedRejoinLeadQueuedCompaction(false)
	}
	c.compactPending, c.compactCommand, c.compactResume = nil, false, false
	c.compactOrigin = ""
	c.compactHardAbort, c.compactHardStepPending = false, false
	c.compactPostRotationCheck, c.compactPostRotationNoShrink = false, 0
	c.compactFloorCheck = compactionFloorOff
	c.publishCompaction(false)
	c.compactResumeInternal = false
	if !c.quitting {
		c.clearPendingCompactionResume()
	}
	c.compactUsageFresh = false
	c.stopCompactWatchdog()
	c.stopIdle()
	if c.retiringHolder() {
		// The retained process is a stream a retirement already detached:
		// closing it would end nothing, and releaseHolder would then forget
		// a holder that still runs. Only the holder's own stop ends it; a
		// failure keeps the holder, the error, and the heartbeat retry.
		// Retained input stays held for the next send.
		hp, ok := c.proc.(holderProcess)
		if !ok {
			return errors.New("retiring process is not holder-backed")
		}
		c.retryRetirement(hp, false)
		if c.retiringHolder() {
			return fmt.Errorf("retiring holder of %s still retained: %s", c.rec.ReplyID, c.lastErr)
		}
		return nil
	}
	if c.proc == nil {
		// No process to stop, but a parked-retained entry may still be
		// live: a stop reaching here with none (explicit stop, letGo,
		// finishClose, harness switch or dead-binding cleanup) is
		// terminal for it, so void it, revoke the capability and wipe
		// the persisted MCP fields instead of leaving a resolvable
		// token behind. Rejoin paths never reach this branch and keep
		// an active entry untouched.
		if c.r.voidParkedMCP(c.rec.ReplyID) {
			c.r.revokeCapabilityToken(c.rec.ReplyID)
			c.update(func(rec *Record) {
				rec.Capability = ""
				rec.forgetMCP()
			})
		}
		if !c.closedMirror.Load() && !c.quitting && c.refreshHolding() {
			c.watched()
		}
		return nil
	}
	proc, holder := c.proc, c.rec.HolderID
	c.events = nil
	c.rememberDeadACP(proc)
	closeErr := proc.Close()
	c.setStatus(func() {
		c.proc = nil
		c.launchedNativeAuto, c.reattachedNativeAuto = false, false
	})
	c.releaseHolder(proc)
	// Close waits for the holder manager's exit write. Record the runner's
	// intent afterwards: EOF may otherwise look like a plain child exit.
	if reason != "" && c.rec.Lead && c.rec.HostPID == 0 {
		if unlock, ok := c.lockRow(); ok {
			reg, err := wsdashboard.ReadRegistration(c.r.opts.Dir, c.rec.ReplyID)
			if err == nil {
				reg.HostExitReason = reason
				reg.HostStoppedAt = c.r.opts.Now().UTC().Format(time.RFC3339)
				err = wsdashboard.WriteRegistration(c.r.opts.Dir, reg)
			}
			unlock()
			if err != nil {
				fmt.Fprintf(c.r.opts.Log, "agent %s: record stop reason: %v\n", c.rec.ReplyID, err)
			}
		}
	}
	if reason != "" && label != "" {
		fmt.Fprintf(c.r.opts.Log, "agent %s: process stopped: %s (%s)\n", c.rec.ReplyID, reason, label)
	} else if reason != "" {
		fmt.Fprintf(c.r.opts.Log, "agent %s: process stopped: %s\n", c.rec.ReplyID, reason)
	}
	// Check before clearing replay state, but after dropping the transport so
	// recovery failure cannot recursively close or release the same process.
	failed := c.failEndedCodexTurnOn(proc, holder)
	c.replaying, c.replayAsked = false, false
	// Retention evidence is gathered before the process-end settlement:
	// the parked entry is passed only when Close succeeded, the holder
	// reported no stop error and releaseHolder conclusively forgot the
	// holder. Any negative settles through ordinary processEnded, which
	// voids the entry exactly once - there is no separate rollback.
	var stopErr error
	if hp, ok := proc.(holderProcess); ok {
		stopErr = hp.StopError()
	}
	evidence := parked
	if closeErr != nil || stopErr != nil || c.rec.HolderID != "" {
		evidence = nil
	}
	if !failed {
		c.processEndedEvidence(evidence)
		if !c.closedMirror.Load() && !c.quitting && c.refreshHolding() {
			c.watched()
		}
		c.r.signalMigrationReplaySettled(c)
	}
	if exitAckPending(stopErr) {
		if id, _, held := proc.(holderProcess).HolderInfo(); held && id == c.rec.HolderID {
			// The child ended. Its holder stays fenced for retireHolder.
			return closeErr
		}
	}
	if stopErr != nil {
		return fmt.Errorf("end holder of %s: %w", c.rec.ReplyID, stopErr)
	}
	if c.rec.HolderID != "" {
		// releaseHolder kept the holder's identity (an unscanned replay,
		// a holder that vanished from a shard inventory): the process
		// object ended, but its holder was not conclusively ended.
		return fmt.Errorf("holder %s of %s still retained after its process ended", c.rec.HolderID, c.rec.ReplyID)
	}
	return closeErr
}

// letGo is the daemon's shutdown: a held process (a lead's, or a spawned
// worker's still at work) runs on under its holder, with the sequence
// applied so far in the record for the next daemon's rejoin; any other
// process ends. A finished-idle spawned child (finishedIdleChild) is put to
// sleep instead: its holder and child end, so no idle worker outlives the
// daemon holding its working directory, and the next daemon neither
// restarts it nor sends it a standalone restore turn. A later wake gets the
// restore bundle with its input. The check runs here, after finishLine and
// persistSeq, where the turn state is the loop's own.
func (c *conv) letGo() {
	c.cancelCompanionHandoff()
	c.disarmWrapHoldCancelGrace()
	// Removal publishes its obligation under this same lock before notifying
	// the loop. Shutdown must consume it even if that notification is delayed.
	c.mu.Lock()
	c.quitting = true
	deleted := c.deletionReleased.Load()
	target := c.releasedCheckout
	c.mu.Unlock()
	if deleted {
		c.closeDeletedWorktree(target)
		// A successful close is already durable; an exhausted batch must stay
		// fenced without retrying or flushing the still-open in-memory record.
		return
	}
	// Accepted Full Quit keeps the durable-start fence through shutdown;
	// partial rejection removes it. Only that explicit quit withdraws B2's
	// unfinished task here. Ordinary shutdown retains its restart receipt.
	if c.r.stopping.Load() && c.r.durableStopping.Load() {
		c.withdrawSessionRecovery()
	}
	if d := c.degeneration; d != nil {
		d.cancelled = true
		d.stopTimer()
		if d.cancel != nil {
			d.cancel()
		}
	}
	// Held child mail stays in the mailbox for the next daemon.
	c.stopMailDebounce()
	if c.pendingSettlement == nil {
		c.drainCompaction()
		c.finishLine()
		c.persistSeq()
	}
	if hp, ok := c.proc.(holderProcess); ok {
		if _, _, held := hp.HolderInfo(); held && !c.r.opts.detachFinishedAtShutdown && c.finishedIdleChild() && c.sleepAtShutdown(hp) {
			c.flushRecord()
			return
		}
		if hp.Detach() {
			c.flushRecord()
			return // loop's closeSlot flushes the snapshot before dropping RAM
		}
	}
	c.stopProcess("")
	c.flushRecord()
}

// finishedIdleChild reports a spawned non-lead conversation whose held
// process merely waits for its idle stop: no turn or wrap hold, replay,
// background task, compaction or its continuation, quota continuation,
// model-wait backoff, approval, live exec job, awake child, held retirement,
// and no input, mail, report, or inbox message waiting for it. Such
// a process is put to sleep across a daemon restart rather than kept alive
// or restarted. It runs in the loop.
func (c *conv) finishedIdleChild() bool {
	if c.rec.Lead || c.rec.Parent == nil || c.closedMirror.Load() || c.proc == nil {
		return false
	}
	if c.wrapHold || c.retiringHolder() || c.crossHarnessRejoin || len(c.approvals) != 0 || !c.idleNow() {
		return false
	}
	if c.compactPending != nil || c.compactResume || c.hasQuotaContinuation() || c.modelWaitBackoffC != nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	rec := c.rec
	if rec.TurnOpen || rec.WSToolLoss != nil || len(rec.Queued) != 0 || len(rec.Mail) != 0 || len(rec.Reports) != 0 {
		return false
	}
	// keepsAwakeLocked without its background count: idleNow above already
	// refused a known running task (bgTasks > 0). Codex reports its count as
	// unknown (-1) for its process's whole life; workingLocked counts that as
	// work, so a parent stays awake, but the idle stop (idleNow) ignores it,
	// and so does this sleep, or no Codex worker would ever sleep here.
	return c.held == 0 && !c.holding && !c.spawnPending &&
		(c.wakeRefused || c.sends <= max(c.settled.mark, c.voided))
}

// sleepFinishedChild stops a finishedIdleChild's process the way its idle
// timer would: stopProcess ends the holder and its child and forgets the
// holder in the record, leaving a wakeable sleeping conversation. A
// restore marker it holds stays in memory, so a wake prepends the bundle
// to its input (compactInput) instead of a standalone restore turn.
func (c *conv) sleepFinishedChild(why string) {
	fmt.Fprintf(c.r.opts.Log, "agent %s: finished child sleeps (%s)\n", c.rec.ReplyID, why)
	c.stopProcess("")
	c.live.writeSnapshot()
	c.r.notify(c.rec.ReplyID, c.rec.Root)
}

// sleepAtShutdown is sleepFinishedChild for the daemon's shutdown (letGo),
// where waiting out each child's exit would spend the successor's lock
// budget (and the holder manager serializes its waiting stops): the stream
// is detached, the holder is asked to stop (it ends its child itself, by
// TERM and then KILL), and the record forgets the holder, its credentials
// and its handed-off fence, leaving a sleeping conversation for the next
// daemon. A refused stop request keeps the plain detach: the record still
// names the holder, so the next daemon rejoins it and puts it to sleep
// after replay (replayDone). It reports whether the process was let go.
func (c *conv) sleepAtShutdown(hp holderProcess) bool {
	id := c.rec.HolderID
	if id == "" || !hp.Detach() {
		return false
	}
	c.events = nil
	if err := c.r.requestHolderStop(id); err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: finished child left to its holder %s: %v\n", c.rec.ReplyID, id, err)
		return true
	}
	fmt.Fprintf(c.r.opts.Log, "agent %s: finished child sleeps (daemon shutdown)\n", c.rec.ReplyID)
	c.setStatus(func() {
		c.proc = nil
		c.launchedNativeAuto, c.reattachedNativeAuto = false, false
	})
	c.seqDirty, c.live.ringDirty = false, false
	c.update(func(rec *Record) {
		rec.resetHolder("", 0)
		rec.HandedOffAt = ""
	})
	c.processEnded()
	c.writeRegistration()
	return true
}

// finishLine applies the rest of a holder line the loop stands in the
// middle of, so the sequence the record keeps covers every entry the line
// wrote and the next daemon's replay writes none of them again. The line's
// events are already on their way; a stream that stalls is not waited for.
func (c *conv) finishLine() {
	timeout := c.finishLineTimeout
	if timeout <= 0 {
		timeout = time.Second
	}
	wait := time.After(timeout)
	for c.lineOpen != 0 && c.events != nil && c.pendingSettlement == nil {
		select {
		case ev, ok := <-c.events:
			if !ok {
				return
			}
			c.handle(ev)
		case <-wait:
			return
		}
	}
}

// idleNow reports whether the idle timer may stop the process. Read child
// state here too: a spawn notification may still be queued when the timer fires.
func (c *conv) idleNow() bool {
	if c.boardRoute.Load() != nil || c.boardReplace.Load() != nil || c.pendingSettlement != nil || c.turn || c.replaying || c.bgTasks > 0 || c.bgGraceTimer != nil || c.compacting || c.compactCommand || c.ownsLiveExec() || c.degenerationFenced || c.degenerationTeardownActive() {
		return false
	}
	kind := ParentConversation
	if c.rec.Lead {
		kind = ParentLead
	}
	parent := ParentRef{Kind: kind, ReplyID: c.rec.ReplyID}
	c.r.mu.Lock()
	children := make([]*conv, 0, len(c.r.convs))
	for _, child := range c.r.convs {
		if child != c {
			children = append(children, child)
		}
	}
	c.r.mu.Unlock()
	for _, child := range children {
		child.mu.Lock()
		// Send coverage protects initial queuing, but not input retained
		// for retry after a settled launch failure. A held result still
		// waits for the child's own descendants.
		// The one sleep predicate (keepsAwakeLocked): an awake child keeps
		// its parent awake, a sleeping one (a refused wake included) does not.
		active := child.rec.Parent != nil && *child.rec.Parent == parent && child.keepsAwakeLocked()
		child.mu.Unlock()
		if active {
			return false
		}
	}
	return true
}

const wrapHoldCancelGrace = 8 * time.Second

func (c *conv) armWrapHoldCancelGrace() {
	if c.wrapGraceC == nil {
		c.wrapGraceC, c.wrapGraceStop = c.r.opts.Timer(wrapHoldCancelGrace)
	}
}

func (c *conv) disarmWrapHoldCancelGrace() {
	if c.wrapGraceStop != nil {
		c.wrapGraceStop()
	}
	c.wrapGraceC, c.wrapGraceStop = nil, nil
}

func (c *conv) wrapHoldCancelTimedOut() {
	c.wrapGraceC, c.wrapGraceStop = nil, nil
	if c.wrapHold {
		c.stopProcess("")
		c.kick()
	}
}

// checkInterrupt takes the inbox's interrupt requests and interrupts the
// running turn or standalone compaction when there is one.
func (c *conv) checkInterrupt() {
	recs, err := wsinbox.DrainInterrupt(c.inbox)
	if err != nil || len(recs) == 0 {
		return
	}
	c.cancelPendingWSToolLoss()
	if p := c.summaryPending; p != nil && p.retired {
		c.interruptRetiredSummary()
		if !c.wrapHold {
			return
		}
	} else if p != nil && p.executor {
		c.cancelSummaryRotation(errSummaryInterrupted)
		c.publishCompaction(false)
	} else if p != nil {
		c.summaryPending = nil
		p.cancel(errSummaryInterrupted)
		// Slot-switch rollback is the only abort hook and also runs in its
		// failure callback. Callbacks alone settle workers and roll back once.
		p.finish(errSummaryInterrupted, true)
		c.compactCommand, c.compactResume, c.compactResumeInternal = false, false, false
		c.compactOrigin = ""
		c.finishAlarmCompactionBoundary()
		if c.refreshHolding() {
			c.watched()
		}
		c.publishCompaction(false)
		if !c.turn && !c.compacting {
			c.armCompactionSettledIdle()
			c.notifyLeadIdle(c.leadTurnSnapshot(false, true, ""))
		}
	}
	held := c.wrapHold
	if _, err := c.cancelTurn(); err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: interrupt: %v\n", c.rec.ReplyID, err)
		c.stopProcess("")
	} else if len(recs) > 1 && c.wrapHold && c.interruptAsked {
		// Two clicks can share one inbox wake.
		c.cancelTurn()
	}
	if held && !c.wrapHold && c.hasPendingKick() {
		// Runner.Interrupt also calls us directly, outside inboxChanged.
		c.signalInbox()
	}
}

// cancelTurn is the turn-cancellation step: it ends a model-wait backoff, or
// asks the backend to interrupt the running turn. It reports whether a turn
// or backoff was there to cancel, and the backend's interrupt error. What a
// failure leads to is the caller's: the page's interrupt stops the process,
// a forced worktree release only reports it. It runs in the loop.
func (c *conv) cancelTurn() (bool, error) {
	if p := c.summaryPending; p != nil && p.executor {
		c.cancelSummaryRotation(errSummaryInterrupted)
		return true, nil
	}
	if c.summaryPending == nil && c.hasSessionRecoveryResume() {
		// The checkpoint may have completed just before this interrupt was
		// drained. Its replacement has accepted no input to interrupt yet.
		c.withdrawSessionRecovery()
		c.compactPending, c.compactCommand = nil, false
		c.publishCompaction(false)
		return true, nil
	}
	// A second interrupt explicitly retires even a probed holder.
	if c.wrapHold && c.interruptAsked {
		c.disarmWrapHoldCancelGrace()
		c.stopProcess("")
		return true, nil
	}
	if c.hasQuotaContinuation() {
		c.cancelQuotaContinuation(false)
	}
	hadWSToolLoss := c.cancelPendingWSToolLoss()
	// Cancel queued intent before interrupting an ordinary turn: its eventual
	// settlement must not dispatch a self-queued compact or continuation.
	// Pooled summary rollback belongs to checkInterrupt, not forced release.
	// Remember the reportable task before revoking the command's resume.
	interruptCut := c.summaryPending == nil && c.openCutCommand()
	// An attributed cut can be waiting for admission between acknowledgement
	// and rotation. There is no running turn left to acknowledge cancel.
	waitingCut := c.compactCutAttributor() != nil && c.rec.Parent != nil && c.rec.TurnOpen &&
		c.compactCutResume && !c.turn && c.summaryPending == nil && !c.compactCommand && !c.compacting
	issued := c.compactCut.issued != nil
	c.compactCut.issued, c.compactCut.recovered = nil, nil
	hadCompactIntent := false
	if c.summaryPending == nil {
		hadCompactIntent = c.compactPending != nil || c.compactResume || c.compactCutResume || c.compacting || c.compactCommand || c.compactHardInterrupt || c.compactHardAbort || c.compactHardForce
		if hadCompactIntent {
			c.compactPending = nil
			c.compactResume, c.compactResumeInternal, c.compactCutResume = false, false, false
			c.compactHardInterrupt, c.compactHardAbort, c.compactHardForce = false, false, false
			c.compactHardBoundaries, c.compactHardStepPending = 0, false
			c.compactIdleInternal = false
			c.compactUsageFresh, c.compactContinueAtIdle = false, false
			// Handled stays latched until genuine input; the issue/steer state
			// clears so that input's boundary can restage.
			c.compactHardHandled = true
			c.compactHardIssued, c.compactHardSteered, c.compactHardSteerID = false, false, ""
			c.resetZeroToolHardSteer()
			c.clearPendingCompactionResume()
			c.publishCompaction(false)
		}
	}
	if d := c.degeneration; d != nil {
		d.cancelled = true
		c.interruptAsked = true
		if d.phase != degenerationPhaseIdle {
			c.disarmModelWait()
			if d.cancel != nil {
				d.cancel()
			}
			if d.phase == degenerationPhaseSend {
				c.startDegenerationL2(d)
			}
			return true, nil // L1/L2 already own abort; restore cannot replay
		}
	}
	if st := c.piEffort; st != nil && st.phase != piEffortPhaseIdle {
		// An effort-fallback attempt owns the logical turn between
		// stages: veto it synchronously so no write queued behind the
		// stream lock can still dispatch, and cancel its stage context
		// so an in-flight Restore/effort RPC fails into its result
		// handler, which settles the original error. The actor never
		// blocks on a synchronous abort/restore RPC behind the write
		// lock; a claimed send that may already be dispatched gets its
		// abort asynchronously instead.
		//
		// A claimed send is fenced, not just vetoed: abortPending
		// latches the one async abort (repeated cancellation re-enters
		// here and must not dispatch another), and the attempt stays
		// in piEffortPhaseSend — keeping teardown admission closed —
		// until the abort result, the prompt Send result, and any
		// started SDK turn's TurnEnd have all landed (see
		// settlePiEffortCancelledSend). The cancelled Send result
		// returns as soon as the stream waiter sees ctx cancel, well
		// before that abort lands, so settling on it alone would drop
		// the abort failure and let a delayed abort hit a successor.
		st.cancelled = true
		st.vetoed.Store(true)
		c.interruptAsked = true
		c.disarmModelWait()
		if st.cancel != nil {
			st.cancel()
		}
		if st.phase == piEffortPhaseSend && st.proc != nil && !st.abortPending {
			st.abortPending = true
			pi := st.proc
			c.piEffortAsync(st, piEffortResultAbort, pi.Interrupt)
		}
		return true, nil
	}
	if st := c.piEffort; st != nil {
		// A re-send is running under this attempt: veto any later retry
		// now, then fall through so the running turn is interrupted by
		// the normal abort below.
		st.cancelled = true
		st.vetoed.Store(true)
		if st.cancel != nil {
			st.cancel()
		}
	}
	if c.modelWaitBackoffC != nil {
		c.cancelModelWaitBackoff()
		return true, nil
	}
	// Standalone native compaction has no model turn. End its process so
	// neither a late completion nor a queued continuation can resume work.
	// Pooled summaries retain their separate cancellation/rollback owner.
	if interruptCut || !c.turn && c.summaryPending == nil && (c.compacting || c.compactCommand) {
		c.stopProcess("")
		if interruptCut {
			c.settleInterruptedCut()
		}
		return true, nil
	}
	if waitingCut {
		c.settleInterruptedCut()
		return true, nil
	}
	if !c.turn || c.proc == nil {
		return hadCompactIntent || hadWSToolLoss, nil
	}
	c.interruptAsked = true
	if issued {
		return true, nil
	}
	c.disarmModelWait()
	err := c.proc.Interrupt()
	if err == nil && c.wrapHold && controlsFor(c.proc).turns == nil {
		// An already idle harness may never acknowledge the interrupt.
		c.armWrapHoldCancelGrace()
	}
	return true, err
}
