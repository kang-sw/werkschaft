package wsagent

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wslive"
)

// HarnessSwitchSpec selects the replacement harness and optional model settings
// for an in-place cross-harness session switch (clear + checkpoint handoff).
// Omitted Model, Effort, or Provider resolve to the target lead profile's
// default; source-harness values are never carried over.
type HarnessSwitchSpec struct {
	Backend  string `json:"harness"`
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
	Provider string `json:"provider,omitempty"`
}

// Typed errors returned by SwitchHarness and SwitchCompanionHarness.
var (
	ErrHarnessUnsupported = &requestError{status: http.StatusBadRequest, msg: "harness_unsupported"}
	ErrHarnessUnchanged   = &requestError{status: http.StatusBadRequest, msg: "harness_unchanged"}
	ErrConversationBusy   = &requestError{status: http.StatusConflict, msg: "conversation_busy"}
)

type harnessTarget struct {
	commitChoice func() error
	profile      string
	backend      string
	model        string
	effort       string
	provider     string
	resolved     ResolvedProfile
}

// SwitchHarness switches hosted lead conversation id to spec's target harness
// in place, preserving durable ws identity (WSKey, ReplyID, mailbox, agenda,
// todos, children, and conversation ring) and handing off a ring checkpoint.
// It represents the trusted dashboard user control path.
func (r *Runner) SwitchHarness(ctx context.Context, id string, spec HarnessSwitchSpec) error {
	_, err := r.switchHarness(ctx, id, spec, true)
	return err
}

func (r *Runner) switchHarness(ctx context.Context, id string, spec HarnessSwitchSpec, user bool) (State, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return State{}, err
		}
	}
	return r.companionChoiceAct(ctx, id, true, func(c *conv, save func(string, *wsconfig.CompanionModelChoice) error) error {
		if save == nil {
			return c.switchHarness(ctx, spec, user)
		}
		target, err := c.prepareHarnessTarget(ctx, spec, user, false)
		if err != nil {
			return err
		}
		choice := wsconfig.CompanionModelChoice{Harness: target.backend, Model: target.model, Effort: target.effort, Provider: target.provider}
		if spec.Effort == "" {
			if known, supported := r.companionEffortSupported(choice); known && !supported {
				choice.Effort = ""
			}
		}
		commit, err := c.prepareCompanionChoiceTarget(ctx, "", choice, save, user, target)
		if err != nil {
			return err
		}
		return commit()
	})
}

func (c *conv) switchHarness(ctx context.Context, spec HarnessSwitchSpec, user bool) error {
	return c.switchHarnessWithCommit(ctx, spec, user, nil)
}

func (c *conv) switchHarnessWithCommit(ctx context.Context, spec HarnessSwitchSpec, user bool, commitChoice func() error) error {
	target, err := c.prepareHarnessTarget(ctx, spec, user, commitChoice != nil)
	if err != nil {
		return err
	}
	target.commitChoice = commitChoice
	return c.switchHarnessTarget(target)
}

// prepareHarnessTarget retains legacy preflight ordering and resolves once,
// before a canonical request may leave the conversation for capability discovery.
func (c *conv) prepareHarnessTarget(ctx context.Context, spec HarnessSwitchSpec, user, exact bool) (*harnessTarget, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	rec := c.record()
	if c.closed || rec.ClosedAt != "" || rec.handedOff() {
		return nil, endedError(rec)
	}
	if c.isForeign() {
		return nil, errHandedOff
	}
	if !rec.Lead {
		return nil, ErrHarnessUnsupported
	}
	if c.switchBusy(rec) {
		return nil, ErrConversationBusy
	}

	targetBackend := strings.TrimSpace(spec.Backend)
	if targetBackend == rec.Backend {
		return nil, ErrHarnessUnchanged
	}
	if targetBackend == "" {
		return nil, ErrHarnessUnsupported
	}
	if c.r.durableProcess(rec.Backend) || c.r.durableProcess(targetBackend) {
		if c.r.meta == nil {
			return nil, ErrHarnessUnsupported
		}
		if c.r.durableStopping.Load() {
			return nil, errDurableStopping
		}
	}
	targetProfile := LeadProfileFor(targetBackend, c.r.opts.Backends)
	if targetProfile == "" {
		return nil, ErrHarnessUnsupported
	}
	rp, err := c.r.resolve(targetProfile, rec.Root)
	if err != nil {
		if errors.Is(err, errPiRetired) || errors.Is(err, ErrBackendUnavailable) {
			return nil, ErrHarnessUnsupported
		}
		return nil, err
	}
	if rp.Definition.Backend != targetBackend || !rp.Definition.Lead {
		return nil, ErrHarnessUnsupported
	}
	if rec.CompanionRole != "" {
		if why := c.r.companionHarnessGap(targetBackend); why != "" {
			return nil, ErrHarnessUnsupported
		}
	}

	// Pre-flight model/effort/provider validation against the target backend
	// before retiring the running process.
	if spec.Model != "" && !modelPattern.MatchString(spec.Model) {
		return nil, badRequest("model %q must match %s", spec.Model, modelPattern.String())
	}
	if spec.Effort != "" && !effortPattern.MatchString(spec.Effort) {
		return nil, badRequest("effort %q must be a lowercase word", spec.Effort)
	}
	effectiveModel := rp.Definition.Model
	if spec.Model != "" {
		effectiveModel = spec.Model
	}
	effectiveEffort := rp.Definition.Effort
	if spec.Effort != "" {
		effectiveEffort = spec.Effort
	}
	effectiveProvider := rp.Definition.Provider
	if spec.Provider != "" {
		effectiveProvider = spec.Provider
	}
	if exact {
		effectiveModel, effectiveEffort, effectiveProvider = spec.Model, spec.Effort, spec.Provider
	}
	if admitter, ok := c.r.opts.Backends[targetBackend].Backend.(leadProviderAdmitter); ok {
		if err := admitter.admitLeadProvider(effectiveProvider, effectiveModel); err != nil {
			var re *requestError
			if !errors.As(err, &re) {
				err = badRequest("%v", err)
			}
			return nil, categorized(ErrInvalidProfile, err)
		}
	} else if effectiveProvider != "" {
		return nil, badRequest("this harness does not take a provider selection")
	}

	// Pre-flight permission check before retiring the running process:
	// - Explicit selection carries over unchanged and must be supported on target.
	// - No explicit selection: compare source effective level with target's
	//   legacy-derived level (rank-only; raises require user authority).
	selection := c.r.permissionSlot(rec.ReplyID, c.dir)
	selection.admission.Lock()
	explicitLevel, explicit, permErr := c.r.refreshPermissionSelection(rec.ReplyID, c.dir)
	selection.admission.Unlock()
	if permErr != nil {
		return nil, permErr
	}
	if explicit {
		if !c.r.supportsLeadPermission(targetBackend, explicitLevel) {
			return nil, badRequest("permission_level %q is not supported on %s", explicitLevel, targetBackend)
		}
	} else {
		sourceLevel := c.r.projectLiveMode(c.r.legacyLeadPermission(rec), rec, "legacy-derived", c.activeMode, c.proc != nil)
		targetLevel := c.r.legacyLeadPermission(Record{Lead: true, Backend: targetBackend})
		if !user && mayRaisePermission(sourceLevel, targetLevel) {
			return nil, &requestError{status: http.StatusForbidden, msg: "only the user may raise permission_level"}
		}
	}

	return &harnessTarget{
		profile: rp.Name, backend: targetBackend, model: effectiveModel,
		effort: effectiveEffort, provider: effectiveProvider, resolved: rp,
	}, nil
}

func (c *conv) switchHarnessTarget(target *harnessTarget) error {
	queuedCompact := c.compactPending
	var queuedDraft *wscompact.LeadDraft
	if queuedCompact != nil && queuedCompact.lead != nil {
		queuedDraft = queuedCompact.lead
	}
	req := &compactRequest{
		resume:      false,
		rotate:      true,
		triggerPath: "harness_switch",
		lead:        queuedDraft,
		target:      target,
	}

	rotated, err := c.rotateExternalSession(req, wslive.TriggerManual)
	return afterSessionRotation(rotated, err, func(rotated bool, err error) error {
		if err != nil {
			if c.compacting {
				c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed})
				c.apply(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed, Text: err.Error()})
			}
			c.publishCompaction(false)
			return err
		}
		if !rotated {
			c.publishCompaction(false)
			return errors.New("harness switch rotation did not complete")
		}
		if c.compactPending == queuedCompact {
			c.compactPending = nil
		}
		c.publishCompaction(false)
		return nil
	})
}

// mayRaisePermission reports whether switching from sourceLevel to targetLevel
// without user authority could raise the session's permission level.
// An unresolved ("") level cannot be proven equal-or-lower unless the source is
// already at PermissionFull or the target is PermissionReadOnly.
func mayRaisePermission(sourceLevel, targetLevel PermissionLevel) bool {
	if sourceLevel == PermissionFull || targetLevel == PermissionReadOnly {
		return false
	}
	if sourceLevel == "" || targetLevel == "" {
		return true
	}
	return targetLevel.rank() > sourceLevel.rank()
}

func (c *conv) switchBusy(rec Record) bool {
	if c.turn || c.compacting || c.compactCommand {
		return true
	}
	if c.quotaCancelFence.Load() == quotaFenceFiring {
		return true
	}
	if rec.QuotaContinuation != nil && rec.QuotaContinuation.Status == QuotaContinuationInFlight {
		return true
	}
	if rec.DurableTurn != nil {
		return true
	}
	return false
}

type harnessSwitchState struct {
	prevRec                 Record
	hadQuotaContinuation    bool
	hadRetiredHostState     bool
	hadHostAlert            bool
	prevCheckedOrphanClaims bool
	prevRecordDirty         bool
	prevFailure             *wslive.Notice
	prevMCPBroken           []string
	prevHeldRes             *TurnResult
	prevHolding             bool
	prevCaps                *Capabilities
	prevCommands            []wslive.SlashCommand
	prevActiveMode          string
	prevReportedModel       string
	prevDashboardControl    bool
	prevUsageLimitSettled   bool
	prevExhausted           map[string]wslive.Notice
	prevExhaustReport       string
	prevExhaustNotice       wslive.Notice
	prevParkedReports       int
	prevQuotaAlerted        bool
	prevQuotaHandled        bool
	prevAccountSlotBoundary bool
	prevSlot2aVerify        bool
	prevSlot2aVerifyGen     uint64
	prevSlot2aFallback      bool
	prevSlotExhaustedUntil  map[string]int64
	prevQuotaFailoverSlot   string
	prevQuotaFailoverNotice *wslive.Notice
	prevQuotaFailoverManual bool
	prevDirtyModel          bool
	prevDirtyEffort         bool
	prevDirtyMode           bool
	prevDirtyPermission     bool
	prevReconcileMode       bool
	prevAgyLogNoted         bool
	prevLastErr             string
	prevUnrequestedCmdWarn  string
	prevActionNeeded        string
	prevSlotCursor          slotCursor
	targetSlotID            string
	targetSlotCursor        slotCursor
}

// beginHarnessSwitch snapshots prior record and loop state, resets harness-bound
// loop state in memory, defers record persistence until the single atomic commit,
// and applies target fields to c.rec in memory before startLead launches.
func (c *conv) beginHarnessSwitch(target *harnessTarget) *harnessSwitchState {
	prevRec := c.record()
	c.mu.Lock()
	prevSlotCursor := c.harnessSlotCursor
	c.mu.Unlock()
	var targetSlotID string
	targetSlotCursor := c.r.currentHarnessSlotCursor(target.backend)
	if c.r.opts.AccountSlots != nil && wscred.SupportedSlotHarness(target.backend) {
		dstSlot, dstCur := c.r.effectiveHarnessSlotTarget(target.backend)
		if dstSlot == "" {
			dstSlot = c.r.opts.AccountSlots.ActiveSlot(target.backend).ID
		}
		targetSlotID = storedAccountSlotID(dstSlot)
		targetSlotCursor = dstCur
	}
	var prevFailure *wslive.Notice
	if c.failure != nil {
		f := *c.failure
		prevFailure = &f
	}
	var prevFailoverNotice *wslive.Notice
	if c.quotaFailoverNotice != nil {
		n := *c.quotaFailoverNotice
		prevFailoverNotice = &n
	}
	// A reported model is host state too: the target harness must not inherit
	// the source's ACP model on its Host.
	hadRetiredHostState := c.bgTasks != 0 || c.background != nil || c.monitors != nil || c.retry != nil || c.alerted || c.reportedModel != ""
	s := &harnessSwitchState{
		prevRec:                 prevRec,
		prevCheckedOrphanClaims: c.checkedOrphanClaims,
		hadQuotaContinuation:    prevRec.QuotaContinuation != nil,
		hadRetiredHostState:     hadRetiredHostState,
		hadHostAlert:            prevRec.QuotaContinuation != nil || c.failure != nil || len(c.mcpBroken) > 0 || hadRetiredHostState,
		prevRecordDirty:         c.recordDirty,
		prevFailure:             prevFailure,
		prevMCPBroken:           slices.Clone(c.mcpBroken),
		prevHeldRes:             c.heldRes,
		prevHolding:             c.holding,
		prevCaps:                c.caps,
		prevCommands:            c.commands,
		prevActiveMode:          c.activeMode,
		prevReportedModel:       c.reportedModel,
		prevDashboardControl:    c.dashboardControlEffective,
		prevUsageLimitSettled:   c.usageLimitSettled,
		prevExhausted:           c.exhausted,
		prevExhaustReport:       c.exhaustReport,
		prevExhaustNotice:       c.exhaustNotice,
		prevParkedReports:       c.parkedReports,
		prevQuotaAlerted:        c.quotaUsageLimitAlerted,
		prevQuotaHandled:        c.quotaUsageLimitHandled,
		prevAccountSlotBoundary: c.accountSlotBoundaryPending,
		prevSlot2aVerify:        c.slot2aVerifyPending,
		prevSlot2aVerifyGen:     c.slot2aVerifyGen,
		prevSlot2aFallback:      c.slot2aFallbackRetried,
		prevSlotExhaustedUntil:  maps.Clone(c.slotExhaustedUntil),
		prevQuotaFailoverSlot:   c.quotaFailoverSlot,
		prevQuotaFailoverNotice: prevFailoverNotice,
		prevQuotaFailoverManual: c.quotaFailoverManualOnly,
		prevDirtyModel:          c.dirtyModel,
		prevDirtyEffort:         c.dirtyEffort,
		prevDirtyMode:           c.dirtyMode,
		prevDirtyPermission:     c.dirtyPermission,
		prevReconcileMode:       c.reconcileMode,
		prevAgyLogNoted:         c.agyLogNoted,
		prevLastErr:             c.lastErr,
		prevUnrequestedCmdWarn:  c.unrequestedCmdWarn,
		prevActionNeeded:        c.actionNeeded,
		prevSlotCursor:          prevSlotCursor,
		targetSlotID:            targetSlotID,
		targetSlotCursor:        targetSlotCursor,
	}

	// Stop quota timer in memory only; persisted QuotaContinuation stays intact
	// until the single atomic commit so rollback can re-arm from it.
	c.stopQuotaTimer()
	c.disarmModelWait()
	c.agyLog = nil
	c.agyLogNoted = false
	c.agyFrameTrace = ""

	c.compactModeMu.Lock()
	c.compactLeadMode = ""
	c.compactModeGen = 0
	c.compactWorkerMode = ""
	c.compactWorkerModeGen = 0
	c.compactModeMu.Unlock()

	c.setStatus(func() {
		c.heldRes, c.holding = nil, false
		c.caps = nil
		c.commands = nil
		c.failure = nil
		c.mcpBroken = nil
		c.activeMode = ""
		c.reportedModel = ""
		c.bgTasks = 0
		c.background = nil
		c.monitors = nil
		c.dashboardControlEffective = false
		c.lastErr = ""
		c.unrequestedCmdWarn = ""
		c.actionNeeded = ""
	})
	c.retry = nil
	c.alerted = false
	c.usageLimitSettled = false
	c.exhausted = nil
	c.exhaustReport = ""
	c.exhaustNotice = wslive.Notice{}
	c.parkedReports = 0
	c.quotaUsageLimitAlerted = false
	c.quotaUsageLimitHandled = false
	c.accountSlotBoundaryPending = false
	c.slot2aVerifyPending = false
	c.slot2aVerifyGen = 0
	c.slot2aFallbackRetried = false
	c.slotExhaustedUntil = nil
	c.quotaFailoverSlot = ""
	c.quotaFailoverNotice = nil
	c.quotaFailoverManualOnly = false
	c.dirtyModel, c.dirtyEffort, c.dirtyMode, c.dirtyPermission, c.reconcileMode = false, false, false, false, false

	c.wmu.Lock()
	c.deferRecordPersist = true
	c.mu.Lock()
	if target.commitChoice != nil && c.rec.CompanionRole == companionRoleWork {
		c.pendingCompanionChoice = &companionChoiceReadback{
			profile: c.rec.Profile, backend: c.rec.Backend,
			model: c.rec.Model, provider: c.rec.Provider, effort: c.rec.Effort,
			tier: c.rec.Tier, tierBundle: c.rec.TierBundle, tierBundleTier: c.rec.bundleTier(),
		}
	}
	c.rec.Profile = target.profile
	c.rec.Backend = target.backend
	c.rec.Model = target.model
	c.rec.Effort = target.effort
	c.rec.Provider = target.provider
	c.rec.SessionID = ""
	if c.r.durableProcess(target.backend) {
		// The durable loop opens its journal during startLoop, before init events
		// can publish an ID. Stage it here without writing target authority.
		c.rec.SessionID = newReportID()
		c.rec.NativeDiscardedAt = ""
	}
	c.rec.SessionFile = ""
	resetHarnessDurableFields(&c.rec)
	c.checkedOrphanClaims = false
	c.rec.PermissionMode = ""
	if c.rec.CompanionRole == companionRoleRigStudio {
		c.rec.PermissionMode = c.r.permissionPolicy(target.backend).RigStudioMode
	}
	c.rec.AccountSlotID = s.targetSlotID
	c.rec.PendingAccountSlotID = ""
	c.rec.stampAccountSlot(s.targetSlotCursor.rev)
	c.rec.AgyBypass = false
	if mode := c.r.companionLaunchMode(c.rec); mode != "" {
		c.rec.selectPermissionMode(mode)
	}
	c.rec.Tier = ""
	c.rec.TierBundle = ""
	c.rec.TierBundleTier = ""
	c.rec.PluginIsolation = ""
	c.rec.PluginWarning = ""
	c.syncStateLocked()
	c.mu.Unlock()
	c.wmu.Unlock()

	c.live.setAdapterQuiet(target.backend)
	return s
}

// Context-bound durable state never crosses native journal generations.
// OpenGen fences explicit closes, so switching deliberately preserves it.
func resetHarnessDurableFields(rec *Record) {
	rec.DurableClosedTurnID = ""
	rec.DurableTurn = nil
	rec.DurableSteers = nil
	rec.DurableInboxClaims = nil
	rec.DurableHeldReportID = ""
	rec.HeldTurn = nil
}

func (c *conv) restoreSwitchRecordLocked(prev Record) {
	c.rec.Profile = prev.Profile
	c.rec.Backend = prev.Backend
	c.rec.Model = prev.Model
	c.rec.Effort = prev.Effort
	c.rec.Provider = prev.Provider
	c.rec.SessionID = prev.SessionID
	c.rec.SessionFile = prev.SessionFile
	c.rec.NativeDiscardedAt = prev.NativeDiscardedAt
	c.rec.DurableClosedTurnID = prev.DurableClosedTurnID
	c.rec.DurableTurn = prev.DurableTurn
	c.rec.DurableSteers = prev.DurableSteers
	c.rec.DurableInboxClaims = prev.DurableInboxClaims
	c.rec.DurableHeldReportID = prev.DurableHeldReportID
	c.rec.HeldTurn = prev.HeldTurn
	c.rec.PermissionMode = prev.PermissionMode
	c.rec.AccountSlotID = prev.AccountSlotID
	c.rec.PendingAccountSlotID = prev.PendingAccountSlotID
	c.rec.AccountSlotRev = prev.AccountSlotRev
	c.rec.AccountSlotStamp = cloneAccountSlotStamp(prev.AccountSlotStamp)
	c.rec.AgyBypass = prev.AgyBypass
	c.rec.QuotaContinuation = cloneQuotaContinuation(prev.QuotaContinuation)
	c.rec.Tier = prev.Tier
	c.rec.TierBundle = prev.TierBundle
	c.rec.TierBundleTier = prev.TierBundleTier
	c.rec.PluginIsolation = prev.PluginIsolation
	c.rec.PluginWarning = prev.PluginWarning
	c.rec.InjectedPromptBytes = prev.InjectedPromptBytes
	c.rec.PendingCompaction = clonePendingCompaction(prev.PendingCompaction)
}

// rollbackHarnessSwitch restores c.rec and loop state after a failed target
// start or audit commit without persisting target fields to disk.
func (c *conv) rollbackHarnessSwitch(s *harnessSwitchState, noteBefore string) {
	if s == nil {
		return
	}
	c.compactNote = noteBefore
	c.checkedOrphanClaims = s.prevCheckedOrphanClaims

	c.wmu.Lock()
	c.mu.Lock()
	c.restoreSwitchRecordLocked(s.prevRec)
	c.pendingCompanionChoice = nil
	c.harnessSlotCursor = s.prevSlotCursor
	c.rec.HolderID = ""
	c.rec.HostPID = 0
	c.rec.HolderSeq = 0
	c.rec.ExecCutoverHolder = ""
	c.rec.NativeReadsRemovedHolder = ""
	c.rec.forgetMCP()
	c.syncStateLocked()
	c.mu.Unlock()
	c.deferRecordPersist = false
	// Retiring the source holder can also leave recordDirty set before the
	// target launch. Flush that source-side state together with any record
	// update deferred while the switch window was open; otherwise a rollback
	// can restore memory while losing the source authority's latest fields.
	if c.recordDirty {
		_ = c.persistRecord()
	}
	c.wmu.Unlock()

	c.live.setAdapterQuiet(s.prevRec.Backend)

	c.compactModeMu.Lock()
	c.compactLeadMode = ""
	c.compactModeGen = 0
	c.compactWorkerMode = ""
	c.compactWorkerModeGen = 0
	c.compactModeMu.Unlock()

	c.disarmModelWait()
	c.agyLog = nil
	c.agyLogNoted = s.prevAgyLogNoted
	c.agyFrameTrace = ""

	c.setStatus(func() {
		c.heldRes, c.holding = s.prevHeldRes, s.prevHolding
		c.caps = s.prevCaps
		c.commands = s.prevCommands
		c.failure = s.prevFailure
		c.mcpBroken = s.prevMCPBroken
		c.activeMode = s.prevActiveMode
		c.reportedModel = s.prevReportedModel
		c.dashboardControlEffective = s.prevDashboardControl
		c.lastErr = s.prevLastErr
		c.unrequestedCmdWarn = s.prevUnrequestedCmdWarn
		c.actionNeeded = s.prevActionNeeded
	})
	c.usageLimitSettled = s.prevUsageLimitSettled
	c.exhausted = s.prevExhausted
	c.exhaustReport = s.prevExhaustReport
	c.exhaustNotice = s.prevExhaustNotice
	c.parkedReports = s.prevParkedReports
	c.quotaUsageLimitAlerted = s.prevQuotaAlerted
	c.quotaUsageLimitHandled = s.prevQuotaHandled
	c.accountSlotBoundaryPending = s.prevAccountSlotBoundary
	c.slot2aVerifyPending = s.prevSlot2aVerify
	c.slot2aVerifyGen = s.prevSlot2aVerifyGen
	c.slot2aFallbackRetried = s.prevSlot2aFallback
	c.slotExhaustedUntil = s.prevSlotExhaustedUntil
	c.quotaFailoverSlot = s.prevQuotaFailoverSlot
	c.quotaFailoverNotice = s.prevQuotaFailoverNotice
	c.quotaFailoverManualOnly = s.prevQuotaFailoverManual
	c.dirtyModel = s.prevDirtyModel
	c.dirtyEffort = s.prevDirtyEffort
	c.dirtyMode = s.prevDirtyMode
	c.dirtyPermission = s.prevDirtyPermission
	c.reconcileMode = s.prevReconcileMode

	c.loadCompaction()
	c.loadModelWait()
	c.restoreQuotaContinuation()
	if s.hadRetiredHostState {
		c.syncHost(false)
	}
	c.writeRegistration()
	// Reconcile any source-harness slot broadcast skipped while c.rec.Backend
	// provisionally held target.backend during the aborted switch.
	c.reconcileAdoptedAccountSlot()
}

// commitHarnessSwitch persists all switched harness fields and PendingCompaction
// in one atomic WAL commit, rewrites registration.json, and notifies watchers.
func (c *conv) commitHarnessSwitch(s *harnessSwitchState, target *harnessTarget, pending *PendingCompaction) error {
	c.wmu.Lock()
	c.deferRecordPersist = false
	c.mu.Lock()
	sends := c.rec.Sends
	saved := clonePendingCompaction(pending)
	saved.RotatedAfterSends = &sends
	c.rec.Profile = target.profile
	c.rec.Backend = target.backend
	c.rec.Model = target.model
	c.rec.Effort = target.effort
	c.rec.Provider = target.provider
	if !c.r.durableProcess(target.backend) {
		c.rec.SessionID = ""
	} else {
		c.rec.NativeDiscardedAt = ""
	}
	c.rec.SessionFile = ""
	resetHarnessDurableFields(&c.rec)
	c.rec.PermissionMode = ""
	if c.rec.CompanionRole == companionRoleRigStudio {
		c.rec.PermissionMode = c.r.permissionPolicy(target.backend).RigStudioMode
	}
	c.rec.AccountSlotID = s.targetSlotID
	c.rec.PendingAccountSlotID = ""
	c.rec.stampAccountSlot(s.targetSlotCursor.rev)
	c.harnessSlotCursor = s.targetSlotCursor
	c.rec.AgyBypass = false
	if mode := c.r.companionLaunchMode(c.rec); mode != "" {
		c.rec.selectPermissionMode(mode)
	}
	c.rec.QuotaContinuation = nil
	c.rec.Tier = ""
	c.rec.TierBundle = ""
	c.rec.TierBundleTier = ""
	c.rec.PluginIsolation = ""
	c.rec.PendingCompaction = saved
	c.syncStateLocked()
	c.mu.Unlock()
	err := c.persistHarnessSwitch(s.prevRec.Backend)
	if err == nil && target.commitChoice != nil {
		if saveErr := target.commitChoice(); saveErr != nil {
			// The target record is durable but not published yet. Restore the
			// source table too when the switch crossed durable process kinds.
			c.mu.Lock()
			c.restoreSwitchRecordLocked(s.prevRec)
			c.harnessSlotCursor = s.prevSlotCursor
			c.syncStateLocked()
			c.mu.Unlock()
			err = errors.Join(saveErr, c.persistHarnessSwitch(target.backend))
		}
	}
	if err != nil {
		// Restore deferred persistence and source harness fields under wmu before
		// returning so retireCompactionProcess() -> releaseHolder() cannot persist
		// or register the aborted target harness before rollbackHarnessSwitch() runs.
		c.deferRecordPersist = true
		c.mu.Lock()
		c.restoreSwitchRecordLocked(s.prevRec)
		c.pendingCompanionChoice = nil
		c.harnessSlotCursor = s.prevSlotCursor
		c.syncStateLocked()
		c.mu.Unlock()
		c.wmu.Unlock()
		return err
	}
	c.mu.Lock()
	c.pendingCompanionChoice = nil
	c.mu.Unlock()
	c.wmu.Unlock()

	c.setStatus(func() {
		c.contextTokens = nil
		c.contextWindow = 0
		c.contextCompaction = nil
		c.observed = nil
		c.observations = nil
	})
	c.compactTokens = 0
	c.compactWindow = 0
	c.compactPostRotationCheck = false
	c.compactFloorCheck = compactionFloorOff
	c.compactPostRotationNoShrink = 0
	c.compactTurnRotations = 0

	c.writeRegistration()
	if s.hadHostAlert {
		c.syncHost(false)
	}
	// Adopt any destination-harness slot switch that landed while the
	// replacement process was starting (between beginHarnessSwitch and commit).
	c.reconcileAdoptedAccountSlot()
	c.changed(false)
	c.watched()
	return nil
}

// residentByWSKey returns the open resident conversation carrying wsKey without
// rehydrating parked conversations.
func (r *Runner) residentByWSKey(wsKey string) *conv {
	if wsKey == "" {
		return nil
	}
	r.mu.Lock()
	convs := make([]*conv, 0, len(r.convs))
	for _, c := range r.convs {
		convs = append(convs, c)
	}
	r.mu.Unlock()
	for _, c := range convs {
		if c.record().WSKey == wsKey {
			return r.resident(c.id)
		}
	}
	return nil
}

// replyIDByWSKey locates a conversation's ReplyID by WSKey, rehydrating a
// parked conversation when needed (matching CompactWithSummary lookup).
func (r *Runner) replyIDByWSKey(wsKey string) (string, bool) {
	wsKey = strings.TrimSpace(wsKey)
	if wsKey == "" {
		return "", false
	}
	for _, rec := range r.parkedRecords() {
		if rec.WSKey == wsKey {
			r.unpark(rec.ReplyID)
			return rec.ReplyID, true
		}
	}
	r.mu.Lock()
	convs := make([]*conv, 0, len(r.convs))
	for _, c := range r.convs {
		convs = append(convs, c)
	}
	var closedID string
	for id, summary := range r.closedIndex {
		rec := summary.record()
		if rec.WSKey == wsKey {
			closedID = id
			break
		}
	}
	r.mu.Unlock()
	for _, c := range convs {
		if c.record().WSKey == wsKey {
			return c.id, true
		}
	}
	if closedID != "" {
		return closedID, true
	}
	return "", false
}

// persistHarnessSwitch runs under wmu with persistence enabled. A change of
// process kind transfers both tables atomically; ordinary switches retain the
// normal delta writer and its recordDirty contract.
func (c *conv) persistHarnessSwitch(sourceBackend string) error {
	if c.r.durableProcess(sourceBackend) == c.r.durableProcess(c.record().Backend) {
		return c.persistRecord()
	}
	rec := c.record()
	if c.onPersistRecord != nil {
		if err := c.onPersistRecord(rec); err != nil {
			if c.r != nil && c.r.opts.Log != nil {
				fmt.Fprintf(c.r.opts.Log, "agent %s: record write: %v\n", rec.ReplyID, err)
			}
			c.recordDirty = true
			return err
		}
	}
	err := c.r.transferAgentRecord(c.dir, rec)
	c.recordDirty = err != nil
	return err
}
