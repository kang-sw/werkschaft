package wsagent

import (
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wslive"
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
			triggerPath: "native_auto_reconcile", reconcileOwnsResume: true,
		}
		c.compactPending = req
	} else {
		req.selfQueued = req.selfQueued || c.turn
		if !req.resume && c.turn {
			req.reconcileOwnsResume = true
		}
		req.resume = req.resume || c.turn
	}
	req.nativeReconcile = true
	if c.compactStage1Active {
		req.resume = c.compactStage1Resume
		req.internal = c.compactStage1Internal
		if c.compactStage1Resume {
			req.reconcileOwnsResume = false
		}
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

// Native recovery continues an owned tool-boundary cut or an empty result.
// Preserve continuation intent already supplied by a caller or Stage 1.
func (c *conv) settleNativeReconcile(cut, quiet bool, turnErr string) {
	req := c.compactPending
	if quiet || c.replaying || req == nil || !req.nativeReconcile || !req.reconcileOwnsResume || cut {
		return
	}
	// No final answer means this automatic recovery still owns unfinished
	// work. A real error or an unrelated abort retains normal settlement.
	if turnErr == "" && c.summaryReason != wslive.TurnAborted && strings.TrimSpace(c.reply) == "" {
		return
	}
	req.resume = false
	c.compactCutResume = false
	c.compactResume, c.compactResumeInternal = false, false
	c.clearPendingCompactionResume()
}
