package wsagent

import (
	"fmt"

	"github.com/kang-sw/devenv/internal/wscompact"
)

// Native auto-compaction retained the harness thread. Move recovery to a fresh
// session rather than stacking another restore bundle in that retained history.
func (c *conv) reconcileNativeAutoCompaction() {
	req := c.compactPending
	first := req == nil || !req.nativeReconcile
	if req == nil {
		req = &compactRequest{
			selfQueued: c.turn, resume: c.turn || c.compactResume,
			internal: c.compactInternalTurn, auto: true, rotate: true,
			triggerPath: "native_auto_reconcile",
		}
		c.compactPending = req
	} else {
		req.selfQueued = req.selfQueued || c.turn
		req.resume = req.resume || c.turn
	}
	req.nativeReconcile = true
	if c.compactStage1Active {
		req.resume = c.compactStage1Resume
		req.internal = c.compactStage1Internal
	}
	c.armCompactBoundary(req.selfQueued)
	c.publishCompaction(false)
	if !c.rec.Lead && !c.r.durableProcess(c.rec.Backend) && req.resume {
		c.persistWorkerPendingCompaction(compactStageQueued, c.seq)
	}
	if first && c.turn && !c.allowsCompactCut() && c.allowsCompactionSteer() {
		key := wscompact.EscapeFramingCloseTags(c.rec.WSKey)
		text := fmt.Sprintf("Your ws session key is `%s`. The harness compacted this session's context; ws will refresh the session when this turn ends. Keep using the same key.", key)
		c.deliverCompactionSteer(controlsFor(c.proc).steer, text)
	}
}

// Only an accepted tool-boundary cut owns a continuation. Natural completion,
// unrelated interruption, or failure settles the work before rotating idle.
func (c *conv) settleNativeReconcile(cut, quiet bool) {
	req := c.compactPending
	if quiet || c.replaying || req == nil || !req.nativeReconcile || cut {
		return
	}
	req.resume = false
	c.compactCutResume = false
	c.compactResume, c.compactResumeInternal = false, false
	c.clearPendingCompactionResume()
}
