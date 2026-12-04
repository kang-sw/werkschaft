package wsagent

import (
	"fmt"
	"time"
)

const (
	compactZeroToolSteerCooldown = 30 * time.Second
	compactZeroToolSteerCap      = 2
)

// Generating batches are assistant prose/thinking, not running tools.
func (c *conv) hasActiveToolOrExec() bool {
	if c.modelWaitPending > 0 || len(c.approvals) > 0 || c.ownsLiveExec() {
		return true
	}
	for _, b := range c.batches {
		if b.Running != nil {
			return true
		}
	}
	return false
}

// Status updates supply an escape hatch when a runaway turn never calls a
// tool. It shares Stage 2's interrupt ownership and continuation machinery.
func (c *conv) escalateZeroToolOverflow() {
	if !c.turn || c.proc == nil || c.quitting || c.replaying || c.wrapHold || c.closed || c.hidden ||
		c.compacting || c.compactCommand || (c.compactPending != nil && !c.compactQueuedForIdle()) || c.compactInternalTurn ||
		c.compactInterruptOwned() || c.compactHardHandled || c.compactNoShrink >= compactNoShrinkCap ||
		c.caps != nil && !c.caps.Allows(ItemInterrupt) || c.released() != "" || c.hasActiveToolOrExec() {
		return
	}
	c.refreshCompaction()
	if c.aboveNativeFallback() {
		c.executeHardOverflowEscalation(false)
	}
}

func (c *conv) canResendZeroToolHardSteer() bool {
	return !c.aboveNativeFallback() && !c.hasActiveToolOrExec() &&
		c.compactHardSteerID == "" && !c.compactInterruptOwned() &&
		c.compactZeroToolStepPending && c.compactZeroToolSteers < compactZeroToolSteerCap &&
		c.r.opts.Now().Sub(c.compactHardSteerAt) >= compactZeroToolSteerCooldown
}

func (c *conv) resetZeroToolHardSteer() {
	c.compactHardSteerAt = time.Time{}
	c.compactZeroToolStepPending, c.compactZeroToolSteers = false, 0
}

func (c *conv) executeHardOverflowEscalation(pendingFallbackRotate bool) {
	if !pendingFallbackRotate && c.compactTurnRotations >= compactTurnRotationCap {
		c.compactHardHandled = true
		c.compactHardBoundaries = 0
		c.compactHardStepPending = false
		if c.rec.Lead {
			c.setStatus(func() {
				c.lastErr = fmt.Sprintf("auto-compaction paused after %d automatic compactions in one turn; run /compact or split the task", compactTurnRotationCap)
			})
			c.changed(false)
			return
		}
		c.compactHardAbort = true
		c.disarmModelWait()
		if err := c.proc.Interrupt(); err != nil {
			c.compactHardAbort = false
			fmt.Fprintf(c.r.opts.Log, "agent %s: hard-cap abort interrupt: %v\n", c.rec.ReplyID, err)
		}
		return
	}
	c.compactHardInterrupt, c.compactHardBoundaries, c.compactHardStepPending = true, 0, false
	c.disarmModelWait()
	if err := c.proc.Interrupt(); err != nil {
		c.compactHardInterrupt = false
		fmt.Fprintf(c.r.opts.Log, "agent %s: hard-cap interrupt: %v\n", c.rec.ReplyID, err)
	}
}
