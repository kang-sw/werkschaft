package wsagent

import (
	"fmt"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

// Hard-cap enforcement: Stage 1 staging at turn boundaries, the rotation
// budget, latch resets, and Stage 2 escalation at tool boundaries.

func (c *conv) aboveCompactHard() bool {
	return c.compactUsageFresh && c.compactTokens >= c.compactHard.Point(c.compactWindow)
}

// stageHardCompaction runs before settlement so a worker's report can wait
// through a compaction and its continuation. Dispatch still waits for idle.
func (c *conv) stageHardCompaction(resume, internal bool) {
	c.refreshCompaction()
	if c.quitting || c.replaying || c.compacting || c.compactCommand || c.leverC != nil ||
		!c.aboveCompactHard() || c.compactHardHandled {
		return
	}
	if c.compactPending != nil {
		c.compactPending.crossing = true
		if c.compactPending.promptRefresh && c.compactHardForce {
			c.compactPending.resume = true
		}
		return
	}
	// A compaction attempt that failed or aborted is held until the next
	// TurnStart or genuine external input (one attempt per turn boundary).
	if c.compactFailHold {
		return
	}
	if c.compactHardIssued {
		return
	}
	if why := c.compactionBudgetError(); why != "" {
		c.compactHardHandled = true
		c.compactContinueAtIdle, c.compactResume, c.compactResumeInternal = false, false, false
		c.setStatus(func() { c.lastErr = why })
		c.changed(false)
		return
	}
	c.compactHardIssued, c.compactAdvised, c.compactM1Issued, c.compactM2Issued = true, true, true, true
	c.compactNudge = compactionNudge{}
	if why := c.compactUnsupported(); why != "" {
		c.setStatus(func() { c.lastErr = why })
		if c.compactAdvisoryEnabled && c.compactNote == "" {
			usage := fmt.Sprintf("Context usage is %.0f tokens", c.compactTokens)
			if c.compactWindow > 0 {
				usage += fmt.Sprintf(" (%.0f%%)", c.compactTokens/c.compactWindow*100)
			}
			c.compactNote = fmt.Sprintf("%s. Native compaction is unavailable. %s\n", usage, c.compactionStateInstruction())
		}
		return
	}
	// Only leads auto-resume after a natural-end crossing: workers report
	// their finished turn to their parent and compact without reopening it.
	// A Stage 2 forced interrupt aborted the worker mid-work, so it must
	// resume (interim completion is held via holding) instead of settling.
	// Explicit ws/compact calls already returned above via c.compactPending != nil.
	resume = (resume && c.rec.Lead) || c.compactHardForce
	triggerPath := "auto_hard_cap"
	if c.compactHardForce {
		triggerPath = "stage2_hard_cap"
	}
	// ws-managed leads and workers rotate from the ring dialog through a
	// separate summarizer; native mode dispatches the harness's own command.
	req := &compactRequest{resume: resume, internal: internal, auto: true, crossing: true, triggerPath: triggerPath}
	if c.wsManagedCompaction() {
		req.rotate = true
	}
	c.compactPending = req
	c.publishCompaction(false)
}

// compactNoShrinkCap bounds consecutive hard-crossing compactions that left
// usage at or above hard, so a compaction that frees nothing cannot loop.
const compactNoShrinkCap = 2

// compactTurnRotationCap bounds consecutive model and automatic compactions within one
// logical turn even when each compaction shrinks context, preventing a task
// that repeatedly re-inflates to hard from looping indefinitely.
const compactTurnRotationCap = 3

// compactionBudgetError admits every self/model request against the same budget.
// Only external input or explicit parent recovery starts another budget.
func (c *conv) compactionBudgetError() string {
	if c.compactTurnRotations < compactTurnRotationCap {
		return ""
	}
	if !c.rec.Lead {
		return fmt.Sprintf("compaction rotation cap reached (%d consecutive compactions); stop exploring and immediately report retained findings and gaps to your parent", compactTurnRotationCap)
	}
	return fmt.Sprintf("auto-compaction paused after %d consecutive compactions; request external recovery or split the task", compactTurnRotationCap)
}

// holdFailedCompaction clears compactHardIssued and holds automatic restaging until TurnStart or genuine external input.
func (c *conv) holdFailedCompaction() {
	c.compactHardIssued = false
	c.compactFailHold = true
}

// resetHardOverflow clears every hard-cap latch and Stage 2 counter: usage
// fell below hard, or a fresh session replaced the overflowed one. It never
// resets compactTurnRotations, which spans rotations within a logical turn.
func (c *conv) resetHardOverflow() {
	c.resetZeroToolHardSteer()
	c.compactHardIssued, c.compactHardSteered, c.compactHardHandled, c.compactHardAtStart = false, false, false, false
	c.compactHardBoundaries, c.compactNoShrink = 0, 0
	c.compactHardStepPending = false
	c.compactHardInterrupt, c.compactHardAbort, c.compactHardForce = false, false, false
	c.compactPostRotationCheck, c.compactPostRotationNoShrink = false, 0
	c.compactFloorCheck = compactionFloorOff
}

// resetHardOverflowKeepFloor clears the hard-cap enforcement latches (Stage 1
// issue/steer/handled, Stage 2 counters and interrupt intents, zero-tool
// resend state, and the compaction failure hold) without touching
// compactFloorCheck, compactNativeFallbackPercent, compactNoShrink, or
// compactTurnRotations. Genuine external input calls it (through
// noteGenuineExternalInput) so a session latched off at or above hard can
// compact again; floor progression survives reload and restore delivery.
func (c *conv) resetHardOverflowKeepFloor() {
	c.resetZeroToolHardSteer()
	c.compactHardIssued, c.compactHardSteered, c.compactHardHandled, c.compactHardAtStart = false, false, false, false
	c.compactHardSteerID = ""
	c.compactHardBoundaries = 0
	c.compactHardStepPending = false
	c.compactHardInterrupt, c.compactHardAbort, c.compactHardForce = false, false, false
	c.compactFailHold = false
}

// noteGenuineExternalInput starts a fresh hard-cap budget for genuine
// external input (owner/parent text, mail, or a non-notice mid-turn steer):
// it clears the hard-cap latches and the consecutive rotation / no-shrink
// budgets, keeping compactFloorCheck. Only external input or explicit parent
// recovery starts another budget (compactionBudgetError).
func (c *conv) noteGenuineExternalInput() {
	c.resetHardOverflowKeepFloor()
	c.compactTurnRotations, c.compactNoShrink = 0, 0
	c.compactPostRotationCheck, c.compactPostRotationNoShrink = false, 0
}

// genuineExternalInput reports whether an ordinary turn's inputs carry
// genuine external input: at least one input that is neither an exec
// completion notice nor a daemon system notice, or claimed mail. Child
// reports alone are deliverables, not new instructions.
func genuineExternalInput(inputs []QueuedInput, mail []string) bool {
	if len(mail) > 0 {
		return true
	}
	for _, input := range inputs {
		if !input.Exec && !input.SystemNotice {
			return true
		}
	}
	return false
}

// preTurnHardCompaction runs in kickInput after nextTurn and before anything
// is sent. Genuine external input restarts the hard-cap budget; when the
// session is already at or above hard it stages a compaction first and
// re-queues the drained input so it lands on the compacted session. The
// re-queue is one-shot per batch (compactPreTurnStaged): staging that yields
// no compactPending (rotation budget, unsupported compaction) delivers the
// input on the current session instead. Reports true when kickInput returns.
func (c *conv) preTurnHardCompaction(cmd *wsinbox.Command, durable bool, queue, inputs []QueuedInput, mail []string, orphanClaims map[string]bool) bool {
	if cmd != nil || !genuineExternalInput(inputs, mail) {
		return false
	}
	skip := c.compactPreTurnStaged
	c.compactPreTurnStaged = false
	c.noteGenuineExternalInput()
	if skip || c.proc == nil || c.compactNote != "" || !c.compactUsageFresh || !c.aboveCompactHard() {
		return false
	}
	c.stageHardCompaction(false, false)
	if c.compactPending == nil {
		return false
	}
	// A durable drain already persisted queue (commitInboxClaims); mail and
	// reports stay on the record until a turn takes them.
	if !durable {
		c.update(func(rec *Record) {
			rec.Queued = queue
			rec.Drained, rec.Voided = c.drained, c.voided
		})
		if len(orphanClaims) > 0 {
			c.checkedOrphanClaims = true
		}
	}
	c.compactPreTurnStaged = true
	if !c.compactIdle() {
		c.signalInbox()
	}
	return true
}

// steeredGenuine reports whether steered inbox records carry genuine
// external text: not a system notice, exec notice (EventID), or scheduled
// prompt.
func steeredGenuine(recs []wsinbox.Record) bool {
	for _, rec := range recs {
		if e := rec.Entry; e.EventID == "" && e.Cron == nil && !e.SystemNotice && e.Command == nil {
			return true
		}
	}
	return false
}

// noteGenuineSteer promotes an active internal advisory turn when genuine
// external input is accepted mid-turn (clearing compactInternalTurn and
// atomically opening TurnOpen/TurnStartedAt/TurnStartSeq for child turns),
// and restarts the hard-cap budget unless a daemon hard-cap interrupt is in
// flight (compactInterruptOwned covers compactHardInterrupt and
// compactHardAbort).
func (c *conv) noteGenuineSteer() {
	if c.compactInternalTurn {
		c.compactInternalTurn, c.idleNudge.nudgeTurn = false, false
		if c.rec.Parent != nil && (!c.rec.TurnOpen || c.rec.TurnStartedAt == 0) {
			startedAt := time.Now().UnixMilli()
			if c.r != nil && c.r.opts.Now != nil {
				startedAt = c.r.opts.Now().UnixMilli()
			}
			c.update(func(rec *Record) {
				if rec.Parent == nil {
					return
				}
				if rec.TurnStartedAt == 0 {
					rec.TurnStartedAt = startedAt
					rec.setTurnStartSeq(max(c.seq, c.lineOpen))
				} else if rec.TurnStartSeq == 0 {
					rec.setTurnStartSeq(max(c.seq, c.lineOpen))
				}
				if rec.TurnStartedAt > 0 {
					rec.LastTurnStartedAt = rec.TurnStartedAt
				}
				rec.TurnOpen = true
				// The turn already runs, so its start came before this
				// boundary and will not be seen again.
				if active := c.codexTurn; active.ID != "" && active.HolderID == rec.HolderID {
					rec.WorkerTurn = rec.bindCodexTurn(active.ID)
				}
				openActivitySegment(rec, startedAt)
				noteWSToolLossTurnStart(rec)
			})
			c.deliverSupersededWSToolLoss()
		} else if c.codexTurn.HolderID == c.rec.HolderID {
			c.stampCodexTurn(c.codexTurn.ID)
		}
	}
	if c.compactInterruptOwned() {
		return
	}
	c.noteGenuineExternalInput()
}

// escalateHardOverflow is Stage 2 of hard-cap enforcement. At a tool boundary
// (never mid-tool, never during compaction) a turn that ignored the hard-cap
// steer, or that reached 120% of hard, is interrupted so endTurn can compact
// and resume it. A worker whose harness takes no compaction steer escalates
// on the 120% ceiling alone, leaving the harness's own auto-compaction room.
func (c *conv) escalateHardOverflow() {
	if !c.turn || c.proc == nil || c.quitting || c.replaying || c.wrapHold || c.closedMirror.Load() || c.hiddenMirror.Load() ||
		c.compacting || c.compactCommand || (c.compactPending != nil && !c.compactQueuedForIdle()) || c.compactInternalTurn ||
		c.compactInterruptOwned() || c.compactNoShrink >= compactNoShrinkCap ||
		c.caps != nil && !c.caps.Allows(ItemInterrupt) {
		return
	}
	c.refreshCompaction()
	pendingFallbackRotate := c.compactPending != nil && c.compactPending.forceRotate && !c.compactPending.promptRefresh && c.compactPending.workflowModeTarget == ""
	// Turn-end compaction latched off (budget, no-shrink, cancel) must not
	// interrupt repeatedly; a queued fallback rotation still escalates.
	if c.compactHardHandled && !pendingFallbackRotate {
		return
	}
	if !pendingFallbackRotate && !c.aboveCompactHard() {
		return
	}
	over := c.compactUsageFresh && c.compactTokens >= c.compactHard.Point(c.compactWindow)*120/100
	trigger := false
	switch {
	case pendingFallbackRotate:
		trigger = true
	case c.compactHardSteered:
		if c.compactHardStepPending {
			c.compactHardStepPending = false
			c.compactHardBoundaries++
		}
		trigger = over || c.compactHardBoundaries >= 2
	case !c.rec.Lead && c.r.lifecycle(c.rec.Backend).NoWorkerCompactionSteer:
		trigger = over
	}
	if !trigger {
		return
	}
	c.executeHardOverflowEscalation(pendingFallbackRotate)
}
