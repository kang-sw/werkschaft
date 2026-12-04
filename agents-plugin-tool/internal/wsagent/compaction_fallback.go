package wsagent

import (
	"fmt"
	"math"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// These latches belong to the conversation loop and never survive a restart.
func (c *conv) nativeFallbackPercent() int {
	if c.compactNativeFallbackPercent >= 100 {
		return c.compactNativeFallbackPercent
	}
	return wsconfig.DefaultCompactionNativeFallbackPercent
}

func (c *conv) nativeFallbackPoint(window float64) float64 {
	hard := c.compactHard.Point(window)
	if math.IsInf(hard, 0) || hard <= 0 {
		return math.Inf(1)
	}
	return hard * float64(c.nativeFallbackPercent()) / 100
}

func (c *conv) aboveNativeFallback() bool {
	return c.compactUsageFresh && c.compactTokens >= c.nativeFallbackPoint(c.compactWindow)
}

func (c *conv) loadNativeFallbackPercent(r *wsconfig.Resolver) {
	v, _, err := r.Compaction(c.rec.WSKey, wsconfig.ItemCompactionNativeFallbackPercent, c.rec.Backend, "")
	if err == nil {
		c.compactNativeFallbackPercent, err = wsconfig.ParseNativeFallbackPercent(v.Value)
	}
	if err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: %s: %v\n", c.rec.ReplyID, wsconfig.ItemCompactionNativeFallbackPercent, err)
		c.compactNativeFallbackPercent = wsconfig.DefaultCompactionNativeFallbackPercent
	}
}

func (c *conv) gatesAutoNativeFallback() bool {
	return c.wsManagedLeadCompaction() && c.rec.CompanionRole != companionRoleBody && !c.pooledSummaryEnabled(nil)
}

func (c *conv) suppressAutoStage1Fallback(auto bool) bool {
	return auto && c.gatesAutoNativeFallback() && !c.aboveNativeFallback()
}

func (c *conv) markAutoNativeFallbackDeferred() {
	c.compactNativeFallbackDeferred = true
}

func (c *conv) shouldDispatchDeferredNativeFallback() bool {
	return c.compactNativeFallbackDeferred && c.gatesAutoNativeFallback() && c.aboveNativeFallback()
}

func (c *conv) clearNativeFallbackState() {
	c.compactStage1Reinduced, c.compactNativeFallbackDeferred = false, false
}

func (c *conv) suppressAutoNativeDispatchOnStage1SendError(req *compactRequest, pendingAccountSwitch, pinnedAccountSwitch bool) bool {
	if !req.auto || pendingAccountSwitch || pinnedAccountSwitch || req.forceRotate || req.target != nil ||
		!c.gatesAutoNativeFallback() || c.aboveNativeFallback() {
		return false
	}
	c.markAutoNativeFallbackDeferred()
	return true
}

func (c *conv) stageLeadAutoHardCompaction(resume, internal, deferredFallback bool, triggerPath string) *compactRequest {
	if deferredFallback {
		c.compactNativeFallbackDeferred = false
		if !c.compactHardForce {
			triggerPath = "native_fallback_deferred"
		}
		return &compactRequest{resume: resume, internal: internal, auto: true, crossing: true, triggerPath: triggerPath, lead: emptyWorkerSummary()}
	}
	if c.compactHardForce {
		if c.aboveNativeFallback() {
			c.compactNativeFallbackDeferred = false
			return &compactRequest{resume: resume, internal: internal, auto: true, crossing: true, triggerPath: triggerPath, lead: emptyWorkerSummary()}
		}
		// One forced summary opportunity per crossing, even if later tool
		// boundaries still exceed the historical 120% interrupt ceiling.
		if c.compactStage1Reinduced {
			c.markAutoNativeFallbackDeferred()
			return nil
		}
		c.compactStage1Reinduced = true
	}
	return &compactRequest{resume: resume, internal: internal, auto: true, crossing: true, stage1: true, triggerPath: triggerPath}
}

func (c *conv) escalateLeadOverflowHard(over bool) bool {
	if c.compactHardSteered {
		if c.compactHardStepPending {
			c.compactHardStepPending = false
			c.compactHardBoundaries++
		}
		if c.aboveNativeFallback() {
			return true
		}
		if c.compactStage1Reinduced || c.compactNativeFallbackDeferred {
			return false
		}
		return over || c.compactHardBoundaries >= 3
	}
	// compactHardIssued prevents another steer after a missed Stage 1.
	// Deferred fallback must still interrupt at the configured ceiling.
	return c.compactNativeFallbackDeferred && c.aboveNativeFallback()
}
