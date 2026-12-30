package wsagent

import (
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

func (c *conv) checkModelSetting(model *string) error {
	if model != nil && c.rec.Lead {
		if provider, ok := c.r.opts.Backends[c.rec.Backend].Backend.(leadProviderAdmitter); ok {
			if err := provider.admitLeadProvider(c.rec.Provider, *model); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *conv) setDashboardControlAccess(enabled bool) error {
	if !c.rec.Lead {
		return badRequest("dashboard_control_access applies to a lead session only")
	}
	if c.r.isChildRecord(c.record()) {
		return &requestError{status: http.StatusForbidden, msg: "child session settings are fixed at spawn"}
	}
	if c.record().DashboardControlAccess == enabled {
		return nil
	}
	if err := c.update(func(rec *Record) {
		rec.DashboardControlAccess = enabled
	}); err != nil {
		return err
	}
	if !enabled && c.r.opts.OnRevokeDaemonGrants != nil {
		c.r.opts.OnRevokeDaemonGrants(c.rec.ReplyID)
	}
	c.changed(false)
	return nil
}

type piPreviousSettings struct {
	model, effort, bundle, tier string
}

func (c *conv) setSettings(model, effort *string) error {
	pi, isPi := c.proc.(*pirpcProcess)
	retry := isPi && model != nil && pi.needsModelRefresh()
	// An idle rejection can be returned synchronously without publishing
	// or persisting any part of the requested model/effort pair.
	selected, restart := false, false
	if isPi && model != nil && !c.turn && !c.replaying && !c.dirtyPermission {
		rec := c.record()
		if *model != rec.Model || retry {
			err := pi.SetModel(piModelTarget(rec.Provider, *model))
			if errors.Is(err, errPiModelRejected) {
				return err
			}
			selected, restart = err == nil, err != nil
		}
	}
	c.update(func(rec *Record) {
		if isPi && !selected && !restart && model != nil && (*model != rec.Model || retry) && pi.beforeSwitch == nil {
			pi.beforeSwitch = &piPreviousSettings{rec.Model, rec.Effort, rec.TierBundle, rec.TierBundleTier}
			c.dirtyModel = true
		}
		if model != nil && *model != rec.Model {
			rec.TierBundle = ""
			rec.TierBundleTier = ""
			rec.Model = *model
			c.dirtyModel = !selected
		}
		if effort != nil && *effort != rec.Effort {
			rec.TierBundle = ""
			rec.TierBundleTier = ""
			rec.Effort = *effort
			c.dirtyEffort = true
		}
	})
	if restart {
		c.stopProcess("")
	}
	if !c.turn {
		c.applySettings()
	}
	return nil
}

// setConvHistoryAccess persists the lead's conv_history_access flag without
// stopping or restarting a running process (decision 1640).
func (c *conv) setConvHistoryAccess(enabled bool) error {
	if !c.record().Lead {
		return &requestError{status: http.StatusForbidden, msg: "conv_history_access applies to lead sessions only"}
	}
	changed := false
	if err := c.update(func(rec *Record) {
		if rec.ConvHistoryAccess != enabled {
			rec.ConvHistoryAccess = enabled
			changed = true
		}
	}); err != nil {
		return err
	}
	if changed {
		c.r.notify(c.rec.ReplyID, c.rec.Root)
	}
	return nil
}

// applySettings carries changed settings to the process at a turn
// boundary: in-stream when the backend can, and only otherwise by stopping
// the process so the next turn restarts it with the new values on the same
// backend session. A restart ends the session's background work with the
// process, so it is the last resort.
func (c *conv) applySettings() {
	model, effort, mode, permission, reconcile := c.dirtyModel, c.dirtyEffort, c.dirtyMode, c.dirtyPermission, c.reconcileMode
	if c.replaying {
		return
	}
	// Missing proof is provisional until the host-ready check. Preserve real
	// permission edits, but do not turn the pending check into an idle restart.
	permissionPending := permission && c.leadNativeAutoRejoinPending()
	if permissionPending {
		permission = false
	}
	c.dirtyModel, c.dirtyEffort, c.dirtyMode, c.dirtyPermission, c.reconcileMode = false, false, false, false, false
	c.dirtyPermission = permissionPending
	if c.proc == nil || (!model && !effort && !mode && !permission) {
		return
	}
	rec := c.record()
	restart := false
	controls := controlsFor(c.proc)
	if permission && (!rec.Lead || c.r.durableProcess(rec.Backend) || c.r.lifecycle(rec.Backend).RestartLeadOnPermissionChange ||
		c.launchedNativeAuto != (c.r.configuredLeadApprovalStrategy(rec, c.dir) == ApprovalStrategyNativeAuto)) {
		restart = true
	}
	if model && !restart {
		target := rec.Model
		pi, isPi := c.proc.(*pirpcProcess)
		if isPi {
			target = piModelTarget(rec.Provider, target)
		}
		err := controls.SetModel(target)
		if isPi && pi.beforeSwitch != nil && errors.Is(err, errPiModelRejected) {
			// An explicit refusal leaves the host on its previous selection.
			// Undo the queued settings as a unit, including a paired effort.
			prev := pi.beforeSwitch
			c.update(func(r *Record) {
				r.Model, r.Effort = prev.model, prev.effort
				r.TierBundle, r.TierBundleTier = prev.bundle, prev.tier
			})
			effort = false
			c.changed(false)
		} else if err != nil {
			restart = true
		}
		if isPi {
			pi.beforeSwitch = nil
		}
	}
	if effort && !restart && controls.SetEffort(rec.Effort) != nil {
		restart = true
	}
	if mode && !restart {
		level, _, err := c.r.leadPermission(rec, c.dir)
		if err != nil {
			c.setStatus(func() { c.lastErr = err.Error() })
			return
		}
		// The accepted native target is already in Record. Common selection
		// writes its mapping there; a permitted native control keeps its literal
		// mode. Only an actual new launch remaps explicit common intent.
		target := rec.launchPermissionMode()
		if mode := c.cutoverLaunchMode(); mode != "" {
			// A live settings change keeps the saved preference only.
			target = mode
		}
		if err := controls.setPermissionMode(target); err != nil {
			if reconcile {
				fmt.Fprintf(c.r.opts.Log, "agent %s: permission reconciliation: %v\n", rec.ReplyID, err)
				c.permissionNudge(level, false, c.activeMode)
			} else {
				restart = true
			}
		} else if sizer, ok := c.proc.(injectedPromptSizer); ok {
			if n := sizer.injectedPromptBytes(); n >= 0 && n != rec.InjectedPromptBytes {
				c.update(func(r *Record) { r.InjectedPromptBytes = n })
			}
		}
	}
	if restart {
		c.stopProcess("")
	}
}

func (c *conv) armIdle() {
	c.stopIdle()
	if c.proc != nil && c.idleAfter > 0 {
		c.idle = time.NewTimer(c.idleAfter)
	}
}

func (c *conv) stopIdle() {
	if c.idle != nil {
		c.idle.Stop()
		c.idle = nil
	}
}

// close ends the conversation's current lifetime. It marks it closed
// first, under mu, so a Send either wrote before (and its message is
// dropped below with the other held ones) or is refused. A retiring holder
// whose stop fails again refuses it first (closeRetired): nothing is marked
// closed, and the conversation keeps its heartbeat retry.
func (c *conv) close() error {
	if err := c.closeRetired(); err != nil {
		return err
	}
	if c.closedMirror.Load() {
		return nil
	}
	if c.r.durableProcess(c.rec.Backend) {
		return c.closeDurable()
	}
	c.closeIf(nil)
	return nil
}

// closeIfPermitted is close guarded by done under wmu+mu; it reports whether
// the conversation closed.
func (c *conv) closeIfPermitted(done func() bool) (bool, error) {
	if err := c.closeRetired(); err != nil {
		return false, err
	}
	if c.closedMirror.Load() {
		return false, nil
	}
	if c.r.durableProcess(c.rec.Backend) {
		return c.closeDurableIf(done)
	}
	return c.closeIf(done), nil
}

// closeIf is close when done (nil for always) holds in the same mu hold
// that marks the conversation closed, and reports whether it closed. It
// runs in the loop.
func (c *conv) closeIf(done func() bool) bool {
	selection := c.r.permissionSlot(c.rec.ReplyID, c.dir)
	if wl := c.rec.WSToolLoss; wl != nil && wl.Mail != nil {
		// A refused close must leave the recovery untouched.
		if done != nil {
			selection.admission.Lock()
			c.wmu.Lock()
			c.mu.Lock()
			permitted := done()
			c.mu.Unlock()
			c.wmu.Unlock()
			selection.admission.Unlock()
			if !permitted {
				return false
			}
		}
		// Before the new open generation, which would refuse the held report.
		if !c.deliverHeldWSToolLossMail() && done != nil {
			return false
		}
	}
	selection.admission.Lock()
	c.wmu.Lock()
	c.mu.Lock()
	if done != nil && !done() {
		c.mu.Unlock()
		c.wmu.Unlock()
		selection.admission.Unlock()
		return false
	}
	if done != nil {
		clearTransientQueues(&c.rec)
	}
	c.rec.ClosedAt = c.r.opts.Now().UTC().Format(time.RFC3339)
	// The completion fence (AdmitCompletion): a notice admitted under an
	// earlier generation never reaches the conversation again, revived or not.
	_, reported := c.reportedMarkLocked()
	c.rec.OpenGen++
	c.rec.QuotaContinuation = nil
	c.rec.PendingCompaction = nil
	c.rec.PendingRestoreID = ""
	c.rec.UnansweredInputs = nil
	c.closed, c.reported.closed = true, reported
	c.syncStateLocked()
	rec := c.rec
	c.mu.Unlock()
	if err := c.r.persistAgentRecord(c.dir, rec); err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: record write: %v\n", rec.ReplyID, err)
	}
	c.wmu.Unlock()
	selection.admission.Unlock()
	c.finishClose()
	return true
}

func (c *conv) notifyCompanionActivity() {
	fn := c.r.opts.OnCompanionActivity
	if fn == nil {
		return
	}
	if c.rec.CompanionRole != "" {
		fn(c.rec.CompanionRole, c.rec.ReplyID, c.rec.WSKey)
		return
	}
	parent := c.rec.Parent
	for depth := 0; parent != nil && depth < 8; depth++ {
		prec, ok := c.r.memoryRecordOf(parent.ReplyID)
		if !ok {
			break
		}
		if prec.CompanionRole != "" {
			fn(prec.CompanionRole, prec.ReplyID, prec.WSKey)
			return
		}
		parent = prec.Parent
	}
}

// harnessReported resolves the backend's catalog profile at the version
// the process reported, demotes the items its init shape does not support,
// and offers the command list again under the result. A backend with no
// profile stays handle-only: no grades, no demotion, no warning.
func (c *conv) harnessReported(report HarnessReport, quiet bool) {
	c.r.noteHarnessVersion(c.rec.Backend, report.Version, c.launchBinary)
	profile := c.r.opts.Backends[c.rec.Backend].Catalog
	if profile == nil {
		return
	}
	role := RoleWorker
	if c.rec.Lead {
		role = RoleLead
	}
	caps := profile.Resolve(role, report.Version)
	caps.demote(report.Demoted)
	if c.rec.CompanionRole == companionRoleRigStudio && caps.Grade(ItemApproval) != GradeNative {
		c.setStatus(func() { c.lastErr = "rig-studio harness lacks native approval; choose claude, agy, codex, or werk" })
		c.stopProcess("")
		c.notifyProcessCrash()
		return
	}
	if c.caps != nil && reflect.DeepEqual(*c.caps, caps) {
		return
	}
	if !quiet && (caps.Unverified || len(caps.Demoted) > 0) {
		fmt.Fprintf(c.r.opts.Log, "agent %s: harness version %q (verified %s..%s) runs on %s's capabilities; demoted by its init: %v\n",
			c.rec.ReplyID, report.Version, caps.Oldest, caps.Newest, caps.ProfileVersion, caps.Demoted)
	}
	// A whole-record copy takes mu (record): Send stamps rec under it.
	rec := c.record()
	before := c.r.withPlaybookCommands(rec, allowedCommands(c.commands, c.caps))
	c.setStatus(func() { c.caps = &caps })
	if c.commands != nil {
		if after := c.r.withPlaybookCommands(rec, allowedCommands(c.commands, c.caps)); !slices.Equal(after, before) {
			c.apply(wslive.Event{Kind: wslive.KindCommands, Commands: after}, quiet)
		}
	}
	c.changed(quiet)
}

// setExtChatAccess changes desired access without restarting the process.
// The loop serializes settings; avoid update entirely for an unchanged grant.
func (c *conv) setExtChatAccess(plugins []string) error {
	plugins, err := normalizeExtChatAccess(plugins)
	if err != nil {
		return err
	}
	rec := c.record()
	if !rec.Lead || rec.Parent != nil {
		return &requestError{status: http.StatusForbidden, msg: "ext_chat_access applies to lead sessions only"}
	}
	if slices.Equal(rec.ExtChatAccess, plugins) {
		return nil
	}
	if err := c.update(func(rec *Record) { rec.ExtChatAccess = slices.Clone(plugins) }); err != nil {
		return err
	}
	c.r.notify(rec.ReplyID, rec.Root)
	return nil
}

// emitPermissionDenial projects a completed refusal without opening an approval.
func (c *conv) emitPermissionDenial(d *wslive.PermissionDenial) {
	c.apply(wslive.Event{Kind: wslive.KindPermissionDenied, PermissionDenial: d})
}
