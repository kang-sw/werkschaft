package wsagent

import (
	"fmt"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wslive"
	"math"
	"os"
	"path/filepath"
	"strings"
)

func (c *conv) compactionStateInstruction() string {
	if c.rec.CompanionRole == companionRoleBody {
		// No ws/compact or agenda tool: the daemon carries companion-body state.
		return ""
	}
	if !c.rec.Lead && c.workerPermissionLevel == PermissionReadOnly {
		return "Put the state needed to resume in your report."
	}
	if c.r != nil && c.compactUnsupported() == "" {
		return "Call ws/compact now."
	}
	return "Save the state needed to resume in your agenda."
}

// stageCompactionNudge prepares the note and the levels its delivery covers.
// A jump from below soft still uses the first advisory's wording.
func (c *conv) stageCompactionNudge(hard float64) {
	if c.turnAlarmCheckOnly || c.alarmCheckPending || c.alarmNudgeSuppressed {
		c.compactNudge = compactionNudge{}
		return
	}
	if !c.rec.Lead && c.compactWorkerBand > 0 {
		// A worker that already received a mid-turn milestone steer in this
		// segment needs no settle-time repeat. One that crossed the advisory
		// without any mid-turn steer (held by an in-flight MCP call, or no
		// tool boundary after the crossing) still gets the fallback below:
		// external workers as a standalone internal turn once idle, which
		// leaves the parent-visible report as the last reportable result;
		// durable workers (Werk) as a prepend to the next real input.
		c.compactNudge = compactionNudge{}
		return
	}
	soft := c.compactAdvisory.Point(c.compactWindow)
	level := 0
	var point float64
	if c.compactAdvisoryEnabled && c.compactTokens >= soft {
		level, point = 1, soft
		if m1, m2, ok := c.compactMilestones(c.compactWindow); ok {
			switch {
			case c.compactTokens >= m2:
				level, point = 3, m2
			case c.compactTokens >= m1:
				level, point = 2, m1
			}
		}
	}
	if level == 0 || c.compactAdvised && (level == 1 || level == 2 && c.compactM1Issued || level == 3 && c.compactM2Issued) {
		c.compactNudge = compactionNudge{}
		return
	}
	if c.rec.CompanionRole == companionRoleBody {
		// A companion-body session has no ws/compact tool to act on the advisory;
		// its rotation is daemon-managed (hard cap or runtime rotation).
		c.compactNudge = compactionNudge{}
		return
	}
	supported := c.compactUnsupported() == ""
	standalone := supported && !c.r.durableProcess(c.rec.Backend)
	denom := hard
	if !(denom > 0) || math.IsInf(denom, 0) || math.IsNaN(denom) {
		denom = c.compactWindow
	}
	usage := fmt.Sprintf("Context usage is %.0f tokens", c.compactTokens)
	if denom > 0 {
		usage += fmt.Sprintf(" (%.0f%%)", c.compactTokens/denom*100)
	}
	usage += "; "
	if c.compactAdvised {
		usage += fmt.Sprintf("compaction reminder %d/3 (%.0f tokens, hard point %.0f tokens). ", level-1, point, hard)
	} else {
		usage += fmt.Sprintf("advisory point %.0f tokens", soft)
		if denom > 0 {
			usage += fmt.Sprintf(" (%.0f%%)", soft/denom*100)
		}
		usage += ". "
	}
	action := "Write durable state to your agenda before compacting. No summary prose is requested."
	switch {
	case supported && (c.leadLikeCompaction() && (c.r.durableProcess(c.rec.Backend) || c.wsManagedLeadCompaction()) || c.workerAcceptsCompactionSummary()):
		action = "Call ws/compact at a safe boundary."
	case supported:
		action = "Call ws/compact at a safe boundary. No summary prose is requested."
	}
	c.compactNudge = compactionNudge{usage + action, level, standalone}
}

func (c *conv) consumeCompactionNudge() {
	if level := c.compactNudge.level; level > 0 {
		c.compactAdvised = true
		c.compactM1Issued = c.compactM1Issued || level >= 2
		c.compactM2Issued = c.compactM2Issued || level >= 3
		c.compactNudge = compactionNudge{}
	}
}

func (c *conv) compactionNudgeReady() bool {
	// A worker may still be waiting for the harness to resume its held turn.
	return !c.turnAlarmCheckOnly && !c.alarmCheckPending && !c.alarmNudgeSuppressed && c.compactNudge.standalone && c.compactUsageFresh && c.proc != nil &&
		!c.compacting && !c.compactCommand && c.compactPending == nil && c.compactNote == "" &&
		(c.rec.Lead || c.bgTasks == 0 && c.bgGraceTimer == nil)
}

func (c *conv) sendCompactionNudge() bool {
	if !c.compactionNudgeReady() {
		return false
	}
	if c.refreshHolding() {
		c.watched()
	}
	if err := c.sendStandalonePrompt(false, func() error { return c.proc.Send(c.compactNudge.text) }); err != nil {
		if checkout, ok := releasedInput(err); ok {
			// A release refused the nudge: nothing was sent, and the
			// process keeps running; the input that waits meets the same
			// refusal in kickInput.
			c.dropReleasedInput("compaction advisory", checkout)
			return false
		}
		// Leave the crossing unconsumed for the next fresh usage sample.
		// Ordinary input, if any, can restart the harness.
		c.setStatus(func() { c.lastErr = "send compaction advisory: " + err.Error() })
		c.stopProcess("")
		return false
	}
	c.noteRegularSoftAdvisoryDelivered()
	c.consumeCompactionNudge()
	c.compactInternalTurn = true
	c.beginTurn(false)
	return true
}

func (c *conv) armCompactWatchdog() {
	c.stopCompactWatchdog()
	if c.r != nil && c.r.opts.Timer != nil {
		c.compactC, c.compactStop = c.r.opts.Timer(c.compactWatchdogTimeout())
	}
}

func (c *conv) stopCompactWatchdog() {
	if c.compactStop != nil {
		c.compactStop()
	}
	c.compactC, c.compactStop = nil, nil
}

// openCutCommand distinguishes an open task awaiting its continuation
// from an ordinary internal command or an already checkpointed cut.
func (c *conv) openCutCommand() bool {
	return c.compactCutResume && c.compactCommand && c.rec.Parent != nil && c.rec.TurnOpen &&
		!c.compactResumeInternal && !c.r.durableProcess(c.rec.Backend)
}

// abandonStandaloneCut settles the work held for a self-cut continuation.
// Durable handoffs retain their separate retry owner.
func (c *conv) abandonStandaloneCut(reason string) {
	if !c.compactCutResume || c.rec.Lead || c.r.durableProcess(c.rec.Backend) || c.quitKeepsRetiredHandoff() {
		return
	}
	c.compactCutResume = false
	if !c.compactResumeInternal && !c.compactInternalTurn && !c.replaying {
		if reason == "" {
			reason = "compaction failed"
		}
		c.settleOrRetry(TurnFailed, reason, c.turnMark)
	}
}

func (c *conv) compactTimedOut() {
	c.compactC, c.compactStop = nil, nil
	if !c.compacting && !c.compactCommand {
		return
	}
	teardown := func() {
		failed := wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed, Text: "compaction timed out"}
		c.compactEvent(failed)
		c.apply(failed)
		c.setStatus(func() { c.lastErr = "compaction timed out" })
		c.stopProcess("compaction_timeout")
	}
	teardown()
	c.changed(false)
	c.kick()
	if c.refreshHolding() {
		c.watched()
	}
}

func (c *conv) compactEvent(ev wslive.Event) {
	if ev.Kind != wslive.KindCompact {
		return
	}
	if c.summaryPending != nil {
		c.cancelSummaryRotation(errSummarySuperseded)
		if c.summaryPending == nil {
			c.compactCommand, c.compactResume, c.compactResumeInternal = false, false, false
			c.compactOrigin = ""
		}
	}
	completed := false
	defer func() { c.publishCompaction(completed) }()
	switch ev.Phase {
	case wslive.CompactStart:
		if !c.compacting {
			c.notifyLeadBusy()
		}
		// Native auto-compaction may happen inside an ordinary model turn.
		// That turn still owns real input; only a separate compaction turn
		// carries daemon provenance through its eventual settlement.
		if !c.turn || c.compactCommand || c.compactInternalTurn {
			c.turnDaemonInternal = true
		}
		c.onIdleCompactionStart()
		c.stopIdle()
		if !c.compacting {
			c.compactHardAtStart = c.aboveCompactHard() || c.compactHardSteered
		}
		c.compacting = true
		c.clearCompactionSteerReplies()
		c.compactUsageFresh = false
		c.compactNudge = compactionNudge{}
		c.compactAdvised, c.compactM1Issued, c.compactM2Issued, c.compactHardIssued = true, true, true, true
		c.compactFailHold = false
	case wslive.CompactFailed:
		cut := c.compactCutResume || c.frozenCut()
		if intent := workflowModeIntentOf(c.record()); intent != nil && c.turnDaemonInternal {
			// A daemon-dispatched compaction failed: a queued apply
			// whose checkpoint dispatch this was terminates here
			// instead of lingering as an orphan intent. Native
			// auto-compaction inside an ordinary turn never carries
			// daemon-internal provenance, so it cannot clear an intent
			// that is merely queued behind the turn.
			c.failWorkflowModeApply(&compactRequest{workflowModeTarget: intent.Target})
		}
		c.abandonStandaloneCut(ev.Text)
		c.compacting, c.compactResume = false, false
		c.compactResumeInternal = false
		// A failed compaction holds restaging until the next turn boundary or genuine input.
		c.compactHardAtStart = false
		c.holdFailedCompaction()
		c.compactOrigin = ""
		if pc := c.rec.PendingCompaction; pc != nil {
			c.compactCutResume = false
			nonDurableQueued := pc.Stage == compactStageQueued && !c.r.durableProcess(c.rec.Backend)
			clearNonCut := !c.replaying && ((nonDurableQueued && c.compactPending == nil) || (!nonDurableQueued && !c.rec.Lead))
			if (cut || clearNonCut) && pc.Recovery == nil && !c.quitKeepsRetiredHandoff() {
				c.update((*Record).cancelPendingCompaction)
			}
		}
	case wslive.CompactEnd:
		// Duplicate ends carry neither a second note nor another continue turn.
		if !c.compacting {
			return
		}
		c.advanceCompactionEpochForCompactEnd()
		c.onIdleCompactionEnd()
		c.compacting = false
		c.passive.clearAdvisory()
		completed = true
		origin := c.compactOrigin
		if origin == "" {
			origin = wslive.CompactOriginNative
		}
		c.setStatus(func() { c.cmpCount++; c.cmpLast = origin })
		reconcile := !c.compactRotated && !c.replaying && c.wsManagedCompaction()
		if reconcile {
			c.reconcileNativeAutoCompaction()
		} else if c.compactPending != nil && c.compactPending.crossing && !c.compactPending.promptRefresh {
			// Native compaction already handled the queued request's crossing.
			c.compactPending = nil
			c.clearQueuedPendingCompaction()
		}
		// A compaction that began at or above hard counts as no-shrink until a
		// later sample drops below hard (disarmCompactionLatches resets it).
		// Only a bounded run of them disarms overflow protection.
		c.compactNoShrink++
		c.compactHardHandled = c.compactNoShrink >= compactNoShrinkCap
		if !c.compactRotated && !reconcile {
			c.compactTurnRotations++
		}
		c.compactHardAtStart = false
		// A stats answer queued before compaction may still carry old tokens.
		// Only the next model turn can produce a fresh post-compaction sample.
		c.compactTokens = 0
		c.compactAwaitTurn = true
		c.compactPrevTokens = 0
		c.compactAdvised, c.compactM1Issued, c.compactM2Issued, c.compactHardIssued, c.compactUsageFresh = false, false, false, false, false
		c.compactWorkerBand, c.compactWorkerSteerID, c.compactWorkerSteerBand = 0, "", 0
		c.compactMilestoneDeferred = false
		if !c.compactRotated && !reconcile {
			c.queueRestore(RestoreCompaction)
			c.appendRestoreInstructions()
		}
		// Send stamps c.rec.Sends/LastActiveAt from outside the loop under
		// mu, so the actor copies the record only through c.record().
		rec := c.record()
		if intent := workflowModeIntentOf(rec); intent != nil && !c.compactRotated && !c.replaying && c.r.durableProcess(rec.Backend) {
			// The durable checkpoint landed; queue the same-session
			// restart that installs the accepted mode. The restore
			// note above stays pending for the next genuine input.
			c.compactResume, c.compactResumeInternal = false, false
			c.queueWorkflowModeDurableRestart(intent)
		}
		c.recordDurableCutCheckpoint()
		if !c.compactRotated && !c.replaying && !c.r.durableProcess(c.rec.Backend) && c.authenticatedPendingAccountSlot("compact_end") != "" {
			// Never tear down mid-turn during native auto-compaction; defer the
			// cold-restart commit until endTurn -> compactIdle() (D6).
			c.accountSlotBoundaryPending = true
		}
		if !c.compactRotated && !reconcile && c.tracksNativeHandoff() && !c.r.durableProcess(c.rec.Backend) && c.compactResume && !c.replaying && c.rec.PendingCompaction != nil {
			c.persistWorkerPendingCompaction(compactStageCompleted, 0)
		}
	}
}

func (c *conv) appendRestoreInstructions() {
	if workflowModeIntentOf(c.record()) != nil {
		// An accepted apply installs fresh instructions at its
		// rotation start; appending the currently applied manual here
		// would deliver the stale mode (and its tool catalog) inside
		// the restore note. The fresh catalog verifies against the
		// installed hash at render time instead.
		return
	}
	if static := c.restoreInstructionsText(); static != "" {
		c.compactNoteStatic = static
		c.compactNote += static
	}
}

func (c *conv) restoreInstructionsText() string {
	if c.r.opts.Backends[c.rec.Backend].CompactionProtocol().PromptPersists {
		return ""
	}
	if c.rec.Lead {
		// startLead embeds static instructions; the restore bundle carries context.
		if !c.compactRotated || !c.r.lifecycle(c.rec.Backend).ComposedLeadInstructions {
			return c.leadManual(c.record())
		}
		return ""
	}
	// startWorker re-installs static instructions on every fresh launch.
	if c.compactRotated {
		return ""
	}
	if c.systemPrompt == "" && c.rec.SystemPrompt && c.dir != "" {
		if raw, err := os.ReadFile(filepath.Join(c.dir, systemPromptFile)); err == nil {
			c.systemPrompt = string(raw)
		}
	}
	if c.systemPrompt != "" {
		return c.systemPrompt + "\n"
	}
	return ""
}

// publishCompaction mirrors the compaction state State shows and tells the
// watchers when it changed: a compaction queued, running or ended (active), or
// one completed (completed).
func (c *conv) publishCompaction(completed bool) {
	active := c.compactPending != nil || c.compacting || c.compactCommand
	flipped := false
	c.setStatus(func() {
		c.cmpWillResume = c.compactionWillResume()
		if c.cmpActive != active {
			c.cmpActive, flipped = active, true
			c.cmpGeneration++
		}
	})
	if flipped || completed {
		c.watched()
	}
	if flipped {
		// Dashboard rows read Compacting from RAM (SessionMeta), which no
		// file write announces: wake them on the transition itself.
		c.changed(false)
	}
}

// seedCompactions raises the count a restarted runner begins from zero at to
// the one an earlier run's row still holds (a lower one is stale), taking the
// row's latest origin only while this run has completed none itself.
func (c *conv) seedCompactions(n int, origin string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if n > c.cmpCount {
		c.cmpCount = n
		if c.cmpLast == "" {
			c.cmpLast = origin
		}
	}
}

// seedCompactionWarnings restores held live telemetry without re-emitting
// milestones already reached by the previous runner.
func (c *conv) seedCompactionWarnings(n int) {
	c.setStatus(func() { c.cmpWarn = max(c.cmpWarn, n) })
}

func (c *conv) compactionCount() (int, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cmpCount, c.cmpLast
}

func (c *conv) compactInput(text string) string {
	if !c.compactNudge.standalone && c.compactNudge.text != "" {
		text = c.compactNudge.text + "\n\n" + text
	}
	if c.compactNote != "" {
		text = strings.TrimSpace(c.renderPendingNote(c.compactNote)) + "\n\n" + text
		// Resolve identities once over the entire delivered recovery payload, after
		// every section's byte budget. Unread delivery/acknowledgement is untouched.
		text = new(wscompact.MailProjection).Project(text)
	}
	return text
}

func (c *conv) compactionFallbackRestoreNote() string {
	state := "Fresh session state is available through the lead-only ws workflow_state tool."
	if !c.rec.Lead {
		state = c.workerStateRecoveryHint()
	}
	return fmt.Sprintf("<ws-restore cause=\"compaction\">\nYour ws session key is `%s`. Context was compacted. %s Keep using this same key.\n</ws-restore>\n", wscompact.EscapeFramingCloseTags(c.rec.WSKey), state)
}

// queueRestore installs the restore note for a new event. A compaction gets a
// fresh restore identity, replacing any undelivered earlier one, because its
// context no longer holds what the earlier restore or later tool calls added.
func (c *conv) queueRestore(cause RestoreCause) {
	if cause == RestoreCompaction && c.r != nil && c.r.opts.RestoreBundle != nil {
		c.armRestoreID()
	}
	c.installRestoreNote(cause)
}

// installRestoreNote replaces the pending note without starting a new handoff.
func (c *conv) installRestoreNote(cause RestoreCause) {
	c.compactNoteStatic = ""
	c.pendingCompactionBytes, c.deliveredCompactionBytes = 0, 0
	marker := compactionRestoreMarker
	if cause == RestoreRestart {
		marker = restartRestoreMarker
	}
	if c.r == nil || c.r.opts.RestoreBundle == nil {
		if cause == RestoreCompaction {
			c.compactNote = c.compactionFallbackRestoreNote()
		}
		return
	}
	c.compactNote = marker
}
