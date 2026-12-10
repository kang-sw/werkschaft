package wsagent

import "github.com/kang-sw/devenv/internal/wsdashboard"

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
	rec, active, process, launched, def, reattached := c.rec, c.activeMode, c.proc != nil && !c.closed, c.launchedNativeAuto, c.workerApprovalProfile, c.reattachedNativeAuto
	c.mu.Unlock()
	if !process || !launched || (active != "" && active != "auto") {
		return ApprovalStrategyManual
	}
	if rec.Lead {
		return c.r.configuredLeadApprovalStrategy(rec, c.dir)
	}
	// The held classifier still runs even when current selections require a
	// manual relaunch. Never reopen indirect exec admission in that window.
	if reattached {
		return ApprovalStrategyNativeAuto
	}
	if def != nil {
		level, explicit, err := c.r.cachedPermissionSelection(rec.ReplyID, c.dir)
		level, _, err = resolveWorkerPermission(*def, level, explicit, err)
		if err == nil {
			return c.r.derivedChildApprovalStrategyWithProfiles(rec, *def, level, false, map[string]bool{})
		}
	}
	return ApprovalStrategyManual
}

func (c *conv) isLaunchedNativeAuto() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.launchedNativeAuto
}

// Launches resolve current profiles. Live MCP checks reuse the running
// processes' profile ceilings and cached selections, with zero profile I/O.
func (r *Runner) derivedChildApprovalStrategy(rec Record, def Profile, level PermissionLevel) ApprovalStrategy {
	return r.derivedChildApprovalStrategyWithProfiles(rec, def, level, true, map[string]bool{})
}

func (r *Runner) derivedChildApprovalStrategyWithProfiles(rec Record, def Profile, level PermissionLevel, refresh bool, seen map[string]bool) ApprovalStrategy {
	if rec.Lead || rec.Parent == nil || rec.CompanionRole != "" || rec.WebResearchOnly || !r.supportsNativeClassification(rec.Backend) || level != PermissionWorkdirWrite || !claudeProfileToolsAllUnscoped(def.Tools) || seen[rec.ReplyID] {
		return ApprovalStrategyManual
	}
	seen[rec.ReplyID] = true
	parent := r.resident(rec.Parent.ReplyID)
	var parentRec Record
	var parentDef *Profile
	var dir string
	cold := parent == nil
	if cold {
		// Startup may restart a child before its parent has been hydrated.
		// Read only that parent's durable body; never install a conversation.
		var ok bool
		parentRec, ok = r.readClosedRecordFromStore(rec.Parent.ReplyID, closedSummary{state: State{Backend: rec.Backend}})
		if !ok {
			return ApprovalStrategyManual
		}
		dir = wsdashboard.SessionDir(r.opts.Dir, parentRec.ReplyID)
	} else {
		parent.mu.Lock()
		parentRec, parentDef, dir = parent.rec, parent.workerApprovalProfile, parent.dir
		closed := parent.closed
		parent.mu.Unlock()
		if closed {
			return ApprovalStrategyManual
		}
	}
	if parentRec.ClosedAt != "" || parentRec.HandedOffAt != "" || seen[parentRec.ReplyID] {
		return ApprovalStrategyManual
	}
	if parentRec.Parent == nil {
		if !parentRec.Lead {
			return ApprovalStrategyManual
		}
		return r.configuredLeadApprovalStrategy(parentRec, dir)
	}
	if refresh || cold {
		rp, err := r.resolve(parentRec.Profile, parentRec.Root)
		if err != nil || rp.Definition.Backend != parentRec.Backend {
			return ApprovalStrategyManual
		}
		parentDef = &rp.Definition
	}
	if parentDef == nil {
		return ApprovalStrategyManual
	}
	var parentLevel PermissionLevel
	var err error
	if refresh {
		parentLevel, _, err = r.workerPermission(parentRec, *parentDef, dir)
	} else {
		var explicit bool
		parentLevel, explicit, err = r.cachedPermissionSelection(parentRec.ReplyID, dir)
		parentLevel, _, err = resolveWorkerPermission(*parentDef, parentLevel, explicit, err)
	}
	if err != nil {
		return ApprovalStrategyManual
	}
	return r.derivedChildApprovalStrategyWithProfiles(parentRec, *parentDef, parentLevel, refresh, seen)
}

// heldNativeAutoNeedsRelaunch separates protection of the existing process
// from eligibility to answer new approvals under the current selections.
func (c *conv) heldNativeAutoNeedsRelaunch() bool {
	c.mu.Lock()
	rec, def, held := c.rec, c.workerApprovalProfile, c.reattachedNativeAuto
	c.mu.Unlock()
	if !held {
		return false
	}
	if def == nil {
		return true
	}
	level, explicit, err := c.r.cachedPermissionSelection(rec.ReplyID, c.dir)
	level, _, err = resolveWorkerPermission(*def, level, explicit, err)
	return err != nil || c.r.derivedChildApprovalStrategyWithProfiles(rec, *def, level, false, map[string]bool{}) != ApprovalStrategyNativeAuto
}
