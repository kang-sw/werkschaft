package wsagent

// ApprovalStrategy selects who classifies operations within the authority ceiling.
type ApprovalStrategy string

const (
	ApprovalStrategyManual      ApprovalStrategy = "manual"
	ApprovalStrategyNativeAuto  ApprovalStrategy = "native_auto"
	ApprovalStrategySidecarAuto ApprovalStrategy = "sidecar_auto"
)

type ApprovalCapabilities struct {
	NativeClassification bool `json:"native_classification,omitempty"`
	PendingApproval      bool `json:"pending_approval,omitempty"`
	RetryAfterDenial     bool `json:"retry_after_denial,omitempty"`
}

var NativeAutoExcludedExecTools = []string{"exec.shell", "exec.run", "exec.locked", "exec.write"}

func IsNativeAutoExcludedExec(canonical string) bool {
	switch canonical {
	case "exec.shell", "exec.run", "exec.locked", "exec.write":
		return true
	}
	return false
}

func IsNativeAutoIndirectBlockedExec(canonical string) bool {
	return IsNativeAutoExcludedExec(canonical) || canonical == "exec.spawn"
}

func isTopLevelPlainHostedLead(rec Record) bool {
	return rec.Lead && rec.Parent == nil && rec.CompanionRole == ""
}

func (r *Runner) supportsNativeClassification(backend string) bool {
	return r != nil && r.opts.Backends[backend].ApprovalCapabilities.NativeClassification
}

func resolveLeadApprovalStrategy(rec Record, level PermissionLevel, supportsNative bool, stored ApprovalStrategy, storedSet bool) ApprovalStrategy {
	if !rec.Lead || rec.CompanionRole != "" || !supportsNative || level != PermissionWorkdirWrite || rec.selectedPermissionMode() != "auto" {
		return ApprovalStrategyManual
	}
	if storedSet {
		if stored == ApprovalStrategyNativeAuto {
			return ApprovalStrategyNativeAuto
		}
		return ApprovalStrategyManual
	}
	if isTopLevelPlainHostedLead(rec) {
		return ApprovalStrategyNativeAuto
	}
	return ApprovalStrategyManual
}

func (r *Runner) configuredLeadApprovalStrategy(rec Record, dir string) ApprovalStrategy {
	selected, explicit, stored, storedSet, readErr := r.cachedPermissionSelectionStrategy(rec.ReplyID, dir)
	level, _, err := r.resolveLeadPermission(rec, selected, explicit, readErr)
	if err != nil {
		return ApprovalStrategyManual
	}
	return resolveLeadApprovalStrategy(rec, level, r.supportsNativeClassification(rec.Backend), stored, storedSet)
}

func (c *conv) effectiveApprovalStrategy() ApprovalStrategy {
	c.mu.Lock()
	rec, active, process, launched := c.rec, c.activeMode, c.proc != nil, c.launchedNativeAuto
	c.mu.Unlock()
	if !process || !launched || (active != "" && active != "auto") {
		return ApprovalStrategyManual
	}
	if rec.Lead {
		return c.r.configuredLeadApprovalStrategy(rec, c.dir)
	}
	return ApprovalStrategyManual
}
