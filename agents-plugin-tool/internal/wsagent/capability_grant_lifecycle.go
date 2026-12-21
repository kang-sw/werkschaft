package wsagent

import (
	"fmt"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// rebase keeps independent path/command dimensions, but retires every authority
// dimension. A later revoke must neither undo a user raise nor reverse a lowering.
func (g *capabilityGrants) rebase(level PermissionLevel, at string) {
	g.BaseLevel = level
	keep := g.Active[:0]
	for _, grant := range g.Active {
		hadAuthority := grant.Authority != ""
		if hadAuthority {
			authority := grant
			authority.Paths, authority.Commands = nil, nil
			g.remember(capabilityGrantEvent{ID: grant.ID, Op: "revoke", By: grant.By, At: at, Reason: GrantReasonSuperseded, Summary: grantSummary(authority)})
			grant.Authority, grant.Applied = "", false
		}
		if !hadAuthority || len(grant.Paths)+len(grant.Commands) > 0 {
			keep = append(keep, grant)
		}
	}
	g.Active = keep
}

// reconcileStoredLevel runs only on recovery. The stored selection is authority,
// including after an older writer preserved a now-stale grants member. Reconcile
// in RAM without an extra recovery write; the next mutation persists it together.
func (slot *permissionSelection) reconcileStoredLevel() {
	if slot.err == nil && slot.grants.NextID != 0 && slot.grants.appliedLevel() != slot.level {
		slot.grants.rebase(slot.level, time.Now().UTC().Format(time.RFC3339Nano))
	}
}

func (c *conv) rearmGrantLaunch() {
	slot := c.r.permissionSlot(c.rec.ReplyID, c.dir)
	slot.mu.Lock()
	narrowed := slot.grantRecoveryNarrowed
	slot.grantRecoveryNarrowed = false
	slot.mu.Unlock()
	if narrowed {
		c.dirtyPermission = true
	}

	for _, g := range c.r.grantsOf(c.rec.ReplyID, c.dir).Active {
		if g.Authority != "" && !g.Applied {
			c.dirtyGrantLaunch = true
			return
		}
	}
}

// grantReason checks resident state under the target write lock and all ancestor
// read locks, in descendant-first order. No profile, filesystem or store reads.
func (r *Runner) grantReason(rec Record, g capabilityGrant) string {
	return r.grantReasonWith(rec, g, r.grantRecordOf)
}

func (r *Runner) grantReasonWith(rec Record, g capabilityGrant, lookup func(string) (Record, bool)) string {
	by, hosted := lookup(g.By)
	if !hosted {
		// Only an actual lead ancestor may use the detached-lead fallback.
		// A missing worker record is not a detached lead.
		validLead := false
		seen := map[string]bool{rec.ReplyID: true}
		for parent := rec.Parent; parent != nil && !seen[parent.ReplyID]; {
			seen[parent.ReplyID] = true
			if parent.Kind == ParentLead && parent.ReplyID == g.By {
				validLead = true
				break
			}
			ancestor, ok := lookup(parent.ReplyID)
			if !ok {
				break
			}
			parent = ancestor.Parent
		}
		if !validLead {
			return GrantReasonGranterClosed
		}
	}
	if hosted && by.ClosedAt != "" {
		return GrantReasonGranterClosed
	}
	parent := ParentRef{Kind: ParentLead, ReplyID: g.By}
	root := ""
	if hosted {
		root = by.Root
		if !by.Lead {
			parent.Kind = ParentConversation
		}
	}
	level, err := r.grantCeilingWith(parent, lookup)
	if err != nil || level.rank() < PermissionWorkdirWrite.rank() || g.Authority.rank() > level.rank() {
		return GrantReasonGranterNarrowed
	}
	if g.Authority != "" && rec.Parent != nil {
		ceiling, err := r.grantCeilingWith(*rec.Parent, lookup)
		if err != nil || g.Authority.rank() > ceiling.rank() {
			return GrantReasonParentNarrowed
		}
	}
	for _, p := range g.Paths {
		if p.Access != GrantAccessWrite || level == PermissionFull || !hosted {
			continue
		}
		if c := r.resident(g.By); c != nil && c.canonRoot != "" {
			root = c.canonRoot
		}
		fits := root != "" && pathWithin(root, p.Path)
		for _, own := range r.grantsOf(g.By, wsdashboard.SessionDir(r.opts.Dir, g.By)).Active {
			if issuer, ok := lookup(own.By); ok && issuer.ClosedAt != "" {
				continue
			}
			for _, extra := range own.Paths {
				fits = fits || extra.Access == GrantAccessWrite && pathWithin(extra.Path, p.Path)
			}
		}
		if !fits {
			return GrantReasonGranterNarrowed
		}
	}
	return ""
}

// A running turn may already have captured a removed write root. Narrow at
// the permission boundary even when the common authority level is unchanged.
func (c *conv) nativeGrantPathsRemoved(grants []capabilityGrant) bool {
	if !c.r.lifecycle(c.rec.Backend).PerTurnWriteGrants || c.proc == nil || c.workerPermissionLevel.rank() < PermissionWorkdirWrite.rank() {
		return false
	}
	for _, g := range grants {
		for _, p := range g.Paths {
			if p.Access == GrantAccessWrite {
				return true
			}
		}
	}
	return false
}

func (c *conv) grantLevelChanged(level PermissionLevel) {
	c.dirtyPermission = true
	c.setStatus(func() { c.workerPermissionLevel, c.workerPermissionSource = level, "explicit" })
	if !c.turn {
		c.applySettings()
	}
	c.rejectCutoverPending()
	c.allowAgyBypassPending()
	c.recheckExecApprovals()
}

// applyGrantLaunch runs before any idle input can start another turn. A widening
// cannot stop a harness while its background work, held report or exec is live.
func (c *conv) applyGrantLaunch() error {
	if !c.dirtyGrantLaunch || c.replaying || c.closedMirror.Load() || c.workingLocked() {
		return nil
	}
	rec := c.record()
	release := c.r.holdGrantAdmission(rec, AgentCaller{})
	current, explicit, err := c.r.residentPermissionSelection(rec.ReplyID, c.dir)
	if err != nil || !explicit {
		release()
		return fmt.Errorf("capability apply: target has no valid explicit permission selection")
	}
	grants := c.r.grantsOf(rec.ReplyID, c.dir)
	var dropped []capabilityGrant
	var reasons []string
	keep := grants.Active[:0]
	changed := false
	for _, g := range grants.Active {
		if g.Authority != "" && !g.Applied {
			changed = true
			if reason := c.r.grantReason(rec, g); reason != "" {
				dropped, reasons = append(dropped, g), append(reasons, reason)
				grants.remember(capabilityGrantEvent{ID: g.ID, Op: "revoke", By: g.By, At: c.r.opts.Now().UTC().Format(time.RFC3339Nano), Reason: reason, Summary: grantSummary(g)})
				continue
			}
			g.Applied = true
		}
		keep = append(keep, g)
	}
	grants.Active = keep
	level := grants.appliedLevel()
	if level.rank() == 0 {
		level = current
	}
	if changed {
		err = c.r.writePermissionGrants(rec.ReplyID, c.dir, level, grants)
	}
	release()
	if err != nil {
		return err
	}
	c.dirtyGrantLaunch = false
	if changed && level != current {
		c.setStatus(func() { c.workerPermissionLevel, c.workerPermissionSource = level, "explicit" })
		// Unlike dirtyPermission, reaching here proves all own work ended.
		c.stopProcess("")
	}
	c.grantDropNotices(dropped, reasons)
	if len(dropped) > 0 {
		c.r.cascadeGrantsLater(rec.ReplyID)
	}
	return nil
}

// grantWorkLater follows releaseLater's tracked off-loop pattern. Neither
// delivery nor cascade may synchronously enter a second loop from this one.
func (r *Runner) grantWorkLater(fn func()) {
	r.mu.Lock()
	if r.closing {
		r.mu.Unlock()
		return
	}
	r.wg.Add(1)
	r.mu.Unlock()
	go func() { defer r.wg.Done(); fn() }()
}

func (c *conv) grantDropNotices(grants []capabilityGrant, reasons []string) {
	if len(grants) == 0 {
		return
	}
	id := c.rec.ReplyID
	rec := c.record()
	level, _, _ := c.r.residentPermissionSelection(id, c.dir)
	native := grantNativeState(rec, capabilityGrant{}, level, "", c.r.lifecycle(rec.Backend))
	if c.dirtyPermission && c.r.lifecycle(rec.Backend).PerTurnWriteGrants {
		native = GrantNativePending
	}
	c.r.grantWorkLater(func() {
		for i, g := range grants {
			c.r.capabilityGrantNotice(id, g.By, g, "removed ("+reasons[i]+")", native)
		}
	})
}

// cascadeGrantsLater is called after a narrowing commits and admission unlocks.
// Each target's own loop rechecks current bounds, so overlapping cascades cannot
// resurrect grants or overwrite a concurrent revoke/level control.
func (r *Runner) cascadeGrantsLater(id string) {
	r.grantWorkLater(func() {
		for _, node := range r.Subtree(id) {
			if node.Depth == 0 {
				continue
			}
			rec, ok := r.memoryRecordOf(node.ID)
			if !ok || rec.ClosedAt != "" {
				continue
			}
			_, err := r.act(node.ID, func(c *conv) error { return c.revalidateGrants() })
			if err != nil {
				fmt.Fprintf(r.opts.Log, "agent %s: capability cascade: %v\n", node.ID, err)
			}
		}
	})
}

func (c *conv) revalidateGrants() error {
	rec := c.record()
	release := c.r.holdGrantAdmission(rec, AgentCaller{})
	grants := c.r.grantsOf(rec.ReplyID, c.dir)
	current, _, err := c.r.residentPermissionSelection(rec.ReplyID, c.dir)
	var removed []capabilityGrant
	var reasons []string
	keep := grants.Active[:0]
	for _, g := range grants.Active {
		if reason := c.r.grantReason(rec, g); reason != "" {
			removed, reasons = append(removed, g), append(reasons, reason)
			grants.remember(capabilityGrantEvent{ID: g.ID, Op: "revoke", By: g.By, At: c.r.opts.Now().UTC().Format(time.RFC3339Nano), Reason: reason, Summary: grantSummary(g)})
		} else {
			keep = append(keep, g)
		}
	}
	grants.Active = keep
	level := grants.appliedLevel()
	if level.rank() == 0 || level.rank() > current.rank() {
		level = current
	}
	if err == nil && len(removed) > 0 {
		err = c.r.writePermissionGrants(rec.ReplyID, c.dir, level, grants)
	}
	release()
	if err != nil || len(removed) == 0 {
		return err
	}
	if level != current || c.nativeGrantPathsRemoved(removed) {
		c.grantLevelChanged(level)
	}
	c.grantDropNotices(removed, reasons)
	c.r.cascadeGrantsLater(rec.ReplyID)
	return nil
}
