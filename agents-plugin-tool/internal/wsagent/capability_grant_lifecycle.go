package wsagent

import (
	"errors"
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
	// The Owner origin decides before any granter lookup: its sentinel is
	// never hosted, and a lead holds no other grant.
	if reason, decided := ownerGrantReason(rec, g); decided {
		return reason
	}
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
			if reason, decided := ownerGrantReason(by, own); decided && reason != "" {
				continue
			}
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
	if !c.dirtyGrantLaunch || !c.grantLaunchIdle() {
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
	launch := c.r.settlePendingAuthority(rec, &grants, current)
	if launch.changed {
		err = c.r.writePermissionGrants(rec.ReplyID, c.dir, launch.level, grants)
	}
	release()
	if err != nil {
		return err
	}
	c.finishGrantLaunch(rec, current, launch)
	return nil
}

// grantLaunchIdle reports whether a pending elevation may apply now: the
// loop is not replaying or closing and no own work is live. Loop-owned.
func (c *conv) grantLaunchIdle() bool {
	return !c.replaying && !c.closedMirror.Load() && !c.workingLocked()
}

// grantLaunch is one settlement of every pending authority grant: the level
// to persist and the grants dropped on the way.
type grantLaunch struct {
	level   PermissionLevel
	changed bool
	dropped []capabilityGrant
	reasons []string
}

// settlePendingAuthority marks every unapplied authority grant in grants
// applied, or drops it with its revalidation reason, in memory only. The
// caller holds the target write lock and all ancestor read locks and
// persists grants at the returned level when changed.
func (r *Runner) settlePendingAuthority(rec Record, grants *capabilityGrants, current PermissionLevel) grantLaunch {
	var launch grantLaunch
	keep := grants.Active[:0]
	for _, g := range grants.Active {
		if g.Authority != "" && !g.Applied {
			launch.changed = true
			if reason := r.grantReason(rec, g); reason != "" {
				launch.dropped, launch.reasons = append(launch.dropped, g), append(launch.reasons, reason)
				grants.remember(capabilityGrantEvent{ID: g.ID, Op: "revoke", By: g.By, At: r.opts.Now().UTC().Format(time.RFC3339Nano), Reason: reason, Summary: grantSummary(g)})
				continue
			}
			g.Applied = true
		}
		keep = append(keep, g)
	}
	grants.Active = keep
	launch.level = grants.appliedLevel()
	if launch.level.rank() == 0 {
		launch.level = current
	}
	return launch
}

// finishGrantLaunch is the infallible tail of a settled launch, after its
// write committed and admission unlocked. Loop-owned.
func (c *conv) finishGrantLaunch(rec Record, current PermissionLevel, launch grantLaunch) {
	changed, level, dropped, reasons := launch.changed, launch.level, launch.dropped, launch.reasons
	c.dirtyGrantLaunch = false
	if changed && level != current {
		c.setStatus(func() { c.workerPermissionLevel, c.workerPermissionSource = level, "explicit" })
		// Unlike dirtyPermission, reaching here proves all own work ended.
		c.stopProcess("")
	}
	// workingLocked guarantees no turn runs here, so drops stage passively
	// and ride the turn this launch precedes.
	c.r.reportGrantRemovals(c, rec, removalReports(dropped, reasons), c.r.removalNativeState(rec, level, c, false))
	if len(dropped) > 0 {
		c.r.cascadeGrantsLater(rec.ReplyID)
	}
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

// cascadeGrantsLater is called after a narrowing commits and admission unlocks.
// Each target revalidates on its resident loop, or under admission while
// parked without unparking, so overlapping cascades cannot resurrect grants
// or overwrite a concurrent revoke/level control, and a parked grantee is
// never woken by its granter's close.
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
			err := r.runGrantRemoval(node.ID, AgentCaller{}, func(c *conv) error { return c.revalidateGrants() }, func(rec Record) error { return r.revalidateGrantsParked(rec) })
			if err != nil && !errors.Is(err, errGrantTargetGone) {
				fmt.Fprintf(r.opts.Log, "agent %s: capability cascade: %v\n", node.ID, err)
			}
		}
	})
}

// revalidateGrants runs on the target loop (cascade resident branch and
// reattach). The removal classifies synchronously here: a running turn is
// steered, any other state stages the notice passively.
func (c *conv) revalidateGrants() error {
	rec := c.record()
	if rec.ClosedAt != "" {
		return nil
	}
	release := c.r.holdGrantAdmission(rec, AgentCaller{})
	removed, reasons, level, current, err := c.r.computeCascadeGrantRemoval(rec, c.dir)
	release()
	if err != nil || len(removed) == 0 {
		return err
	}
	narrowed := level != current || c.nativeGrantPathsRemoved(removed)
	if narrowed {
		c.grantLevelChanged(level)
	}
	c.r.reportGrantRemovals(c, rec, removalReports(removed, reasons), c.r.removalNativeState(rec, level, c, narrowed))
	c.r.cascadeGrantsLater(rec.ReplyID)
	return nil
}

// revalidateGrantsParked is the cascade branch for a parked target: the
// caller (runGrantRemoval) holds target admission then ancestor locks and
// has rechecked the parked generation. It narrows and stages without
// unparking, waking or starting the grantee.
func (r *Runner) revalidateGrantsParked(rec Record) error {
	dir := wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID)
	removed, reasons, level, current, err := r.computeCascadeGrantRemoval(rec, dir)
	if err != nil || len(removed) == 0 {
		return err
	}
	r.notePassiveGrantNarrowed(rec.ReplyID, dir, level, current)
	r.reportGrantRemovals(nil, rec, removalReports(removed, reasons), r.removalNativeState(rec, level, nil, level.rank() < current.rank()))
	r.cascadeGrantsLater(rec.ReplyID)
	return nil
}
