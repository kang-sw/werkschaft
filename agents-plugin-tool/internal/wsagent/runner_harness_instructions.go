package wsagent

import "fmt"

func harnessInstructionsEligible(rec Record) bool {
	return !rec.WebResearchOnly && (rec.CompanionRole == "" || rec.CompanionRole == companionRoleWork)
}

func (r *Runner) resolveHarnessInstructions(rec Record) HarnessInstructionParts {
	parts, err := r.opts.HarnessInstructions(rec.Backend, rec.Model)
	if err != nil {
		fmt.Fprintf(r.opts.Log, "agent %s: harness instructions degraded: %v\n", rec.ReplyID, err)
	}
	return parts
}

// applyHarnessInstructionsStamp runs only after start succeeds. old is the
// pre-launch snapshot: Spawned callbacks may already have replaced HolderID.
func (r *Runner) applyHarnessInstructionsStamp(rec *Record, parts HarnessInstructionParts, setup, resumed, reapplies bool, old Record) {
	if !setup {
		return
	}
	if !resumed || reapplies {
		// Durable adapters preassign SessionID even on their first launch;
		// their ResumeReappliesInstructions policy makes that count as setup.
		rec.HarnessInstructionsApplied = &HarnessInstructionsApplied{
			Harness: old.Backend, Model: old.Model,
			HarnessFingerprint: harnessInstructionFingerprint(parts.Harness),
			ModelFingerprint:   harnessInstructionFingerprint(parts.Model),
			HolderID:           rec.HolderID, DaemonInstance: r.instance,
		}
		return
	}
	if stamp := old.HarnessInstructionsApplied; stamp != nil && stamp.DaemonInstance == r.instance && stamp.Harness == old.Backend {
		copy := *stamp
		copy.HolderID = rec.HolderID
		rec.HarnessInstructionsApplied = &copy
	}
}

func (r *Runner) harnessInstructionsStatus(rec Record) *HarnessInstructionsStatus {
	if r.opts.HarnessInstructions == nil || !harnessInstructionsEligible(rec) {
		return nil
	}
	stamp := rec.HarnessInstructionsApplied
	status := &HarnessInstructionsStatus{State: HarnessInstructionsUnknown}
	if stamp == nil || stamp.Harness != rec.Backend || !((stamp.HolderID != "" && stamp.HolderID == rec.HolderID) || (stamp.HolderID == "" && rec.HolderID == "" && stamp.DaemonInstance == r.instance)) {
		return status
	}
	parts := r.resolveHarnessInstructions(rec)
	if stamp.HarnessFingerprint != harnessInstructionFingerprint(parts.Harness) {
		status.Stale = append(status.Stale, HarnessInstructionsLevelHarness)
	}
	if stamp.ModelFingerprint != harnessInstructionFingerprint(parts.Model) {
		status.Stale = append(status.Stale, HarnessInstructionsLevelModel)
	}
	if stamp.Model != rec.Model {
		status.AppliedModel = stamp.Model
	}
	status.State = HarnessInstructionsCurrent
	if len(status.Stale) != 0 {
		status.State = HarnessInstructionsPending
	}
	return status
}

// HarnessInstructionsChanged republishes live session state after global
// settings change. It neither restarts processes nor changes applied stamps.
func (r *Runner) HarnessInstructionsChanged() {
	type target struct{ id, root string }
	r.mu.Lock()
	convs := make([]*conv, 0, len(r.convs))
	for _, c := range r.convs {
		convs = append(convs, c)
	}
	r.mu.Unlock()
	var targets []target
	for _, c := range convs {
		c.mu.Lock()
		if c.proc != nil && !c.closed {
			targets = append(targets, target{c.rec.ReplyID, c.rec.Root})
		}
		c.mu.Unlock()
	}
	for _, t := range targets {
		r.notify(t.id, t.root)
	}
}
