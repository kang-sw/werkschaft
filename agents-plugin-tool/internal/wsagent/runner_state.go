// runner_state.go holds conversation state and closed-state projection.
package wsagent

import (
	"slices"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
)

const (
	StatusIdle    = "idle"
	StatusRunning = "running"
	StatusClosed  = "closed"
	// StatusHandedOff is a lead session handed to a terminal harness.
	StatusHandedOff = "handed_off"
)

// ModelMetadataWarning describes only the current runtime's fallback limits.
type ModelMetadataWarning struct {
	Model         string `json:"model"`
	Source        string `json:"source"`
	ContextWindow int64  `json:"contextWindow"`
	MaxTokens     int64  `json:"maxTokens"`
	PricingKnown  bool   `json:"pricingKnown"`
}

// State is one conversation as the REST routes report it. It never carries
// the ws session key.
type State struct {
	CompanionRole             string           `json:"companion_role,omitempty"`
	ApprovalStrategy          ApprovalStrategy `json:"approval_strategy,omitempty"`
	ApprovalStrategyEffective ApprovalStrategy `json:"approval_strategy_effective,omitempty"`
	// Transition is captured at an observed lifecycle edge, never reconstructed on replay.
	Transition *LifecycleTransition `json:"-"`
	// ID is the conversation's reply-id: its session directory's name and
	// its dashboard page (/s/<id>).
	ID      string `json:"id"`
	Profile string `json:"profile"`
	Backend string `json:"backend"`
	Root    string `json:"root"`
	// Status is idle (no turn runs), running (a turn runs), closed, or
	// handed_off (a lead session a terminal harness holds: no process runs
	// here, mail no longer resumes it, and its row is the terminal's).
	Status string `json:"status"`
	// WakeBlocked reports a binding that permanently prevents a wake.
	WakeBlocked bool `json:"-"`
	// Process reports a live backend process.
	Process bool `json:"process"`
	// Transient credential state for the dashboard's process refresh controls.
	CredentialStale   bool `json:"credential_stale,omitempty"`
	AuthRefreshQueued bool `json:"auth_refresh_queued,omitempty"`
	// LiveExec reports that the open conversation owns observed live hosted
	// exec jobs (never the pre-bind sentinel). It is an in-process liveness
	// projection kept separate from Process, which stays c.proc != nil for
	// the stop, PID, interrupt and approval paths.
	LiveExec bool `json:"-"`
	// SafeStop covers the process itself, including native subagents.
	SafeStop bool `json:"safe_stop,omitempty"`
	// HasLiveTree covers descendant processes, pending spawns and agent
	// jobs owned by this conversation or its ParentRef descendants.
	HasLiveTree bool `json:"has_live_tree,omitempty"`
	// Holding reports whether a finished turn is held pending other work.
	Holding bool `json:"holding,omitempty"`
	// HoldingShell is the live projection hint when only shell work holds it.
	HoldingShell bool `json:"-"`
	// Hidden is dashboard sidecar state, never part of the runner record.
	Hidden    bool                         `json:"hidden,omitempty"`
	Lifecycle wsdashboard.SessionLifecycle `json:"lifecycle,omitempty"`
	Model     string                       `json:"model,omitempty"`
	Provider  string                       `json:"provider,omitempty"`
	Effort    string                       `json:"effort,omitempty"`
	// AccountSlotID and PendingAccountSlotID expose the conversation's active
	// and queued harness account slots (additive T0 fields).
	AccountSlotID        string `json:"account_slot_id,omitempty"`
	PendingAccountSlotID string `json:"pending_account_slot,omitempty"`
	// Observed is this conversation's own response evidence, not its settings
	// or a descendant's output. It remains available when the turn ends.
	Observed *wslive.ModelObservation `json:"observed,omitempty"`
	// Observations is an internal reconciliation window, not a REST payload.
	// Parent refresh notifications coalesce; latest-only state would lose changes.
	Observations []wslive.ModelObservation `json:"-"`
	// ContextTokens and OutputTps are the child's own latest usage; the
	// approximate streaming rate is absent when no turn runs.
	ContextTokens *float64           `json:"contextTokens,omitempty"`
	OutputTps     *float64           `json:"outputTps,omitempty"`
	Batches       []wslive.BatchView `json:"batches,omitempty"`
	// ContextWindow is the model's native context window and ContextCompaction
	// the resolved ws compaction thresholds, as the child's last status carried
	// them; they scale its context bar in a view of its parent.
	ContextWindow     int64                   `json:"contextWindow,omitempty"`
	ContextCompaction *wslive.UsageCompaction `json:"contextCompaction,omitempty"`
	// Compacting is set while a compaction is queued or running, Compactions
	// counts those completed since the runner loaded the conversation, and
	// CompactOrigin names the latest's origin (wslive.CompactOriginAuto,
	// Manual or Native).
	Compacting         bool   `json:"compacting,omitempty"`
	Compactions        int    `json:"compactions,omitempty"`
	CompactionWarnings int    `json:"compactionWarnings,omitempty"`
	CompactOrigin      string `json:"compactOrigin,omitempty"`
	// Held counts the messages waiting for the next turn.
	Held int `json:"held"`
	// Page is the conversation's dashboard page path.
	Page string `json:"page"`
	// Error combines the last launch, turn, or command error (cleared when a
	// turn starts) with current lead advisories, which clear on recovery.
	Error     string `json:"error,omitempty"`
	CreatedAt string `json:"created_at"`
	ClosedAt  string `json:"closed_at,omitempty"`
	// HandedOffAt is when the session was handed to a terminal harness;
	// set with the handed_off status alone.
	HandedOffAt string `json:"handed_off_at,omitempty"`

	// Lead marks a hosted lead session; the fields below are its own.
	Lead bool `json:"lead,omitempty"`
	// WhiteboardOnly reports the lead's sticky whiteboard-only mode.
	WhiteboardOnly bool `json:"whiteboard_only,omitempty"`
	// WhiteboardOnlyRev is the live monotonic revision synchronized with
	// WhiteboardOnly; additive T0, absent when zero.
	WhiteboardOnlyRev       int64 `json:"whiteboard_only_rev,omitempty"`
	UserMessagePreRouter    bool  `json:"user_message_pre_router,omitempty"`
	UserMessagePreRouterRev int64 `json:"user_message_pre_router_rev,omitempty"`
	WhiteboardSidecar       bool  `json:"whiteboard_sidecar,omitempty"`
	// WhiteboardSidecarBusy reports active board work or rotation that would
	// reject a sidecar change; projected only by the individual GET.
	WhiteboardSidecarBusy bool `json:"whiteboard_sidecar_busy,omitempty"`
	// ConvHistoryAccess is the persisted opt-in flag for conv.* MCP tools.
	ConvHistoryAccess bool `json:"conv_history_access,omitempty"`
	ComputerUseAccess bool `json:"computer_use_access,omitempty"`
	// CurlAccess is the live top-level lead HTTP access opt-in.
	CurlAccess bool `json:"curl_access,omitempty"`
	// CurlSlotGrants are the lead's explicit-grant HTTP auth slot IDs.
	CurlSlotGrants []string `json:"curl_slot_grants,omitempty"`
	// ComputerUseAccessEffective is the immutable process-start discovery snapshot.
	ComputerUseAccessEffective bool `json:"computer_use_access_effective,omitempty"`
	// ComputerUseRemoteAccess and ComputerUseRemoteProfile mirror the live
	// remote desktop-control opt-in and its bound exec.lock_profiles name;
	// ComputerUseRemoteAccessEffective is the process-start discovery
	// snapshot of the remote bit. Additive (T0).
	ComputerUseRemoteAccess          bool   `json:"computer_use_remote_access,omitempty"`
	ComputerUseRemoteProfile         string `json:"computer_use_remote_profile,omitempty"`
	ComputerUseRemoteAccessEffective bool   `json:"computer_use_remote_access_effective,omitempty"`
	// ConvHistoryAccessEffective is the conv_history_access value bound when
	// the running process attached its MCP token (matches ConvHistoryAccess
	// when no process is running).
	ConvHistoryAccessEffective bool     `json:"conv_history_access_effective,omitempty"`
	ExtChatAccess              []string `json:"ext_chat_access,omitempty"`
	ExtChatAccessEffective     []string `json:"ext_chat_access_effective,omitempty"`
	// IsChild marks a spawned worker or card-bound subordinate session whose
	// model and effort are fixed at spawn (read-only on HTTP settings writes).
	IsChild bool `json:"is_child,omitempty"`
	// PermissionMode is the mode the next process launches in, and
	// ActiveMode the one the running harness last reported (it may fall
	// back from the one asked for).
	PermissionMode string `json:"permission_mode,omitempty"`
	ActiveMode     string `json:"active_mode,omitempty"`
	// Common projections are computed for both leads and workers; workers keep
	// their fixed capability loadout while permission admission remains separate.
	PermissionLevel       PermissionLevel `json:"permission_level,omitempty"`
	PermissionSource      string          `json:"permission_source,omitempty"`
	PermissionEnforcement string          `json:"permission_enforcement,omitempty"`
	// CapabilityGrants are the conversation's active parent-granted
	// capability exceptions (agent.grant), for status consumers.
	CapabilityGrants []AgentGrantView `json:"capability_grants,omitempty"`
	// DashboardControlAccess is the persisted opt-in for ws/daemon.* tools,
	// and DashboardControlAccessEffective is the live process's attach-time
	// snapshot (equals DashboardControlAccess when no process is running).
	DashboardControlAccess          bool                  `json:"dashboard_control_access,omitempty"`
	DashboardControlAccessEffective bool                  `json:"dashboard_control_access_effective,omitempty"`
	PluginIsolation                 string                `json:"plugin_isolation,omitempty"`
	PluginWarning                   string                `json:"plugin_warning,omitempty"`
	ModelMetadataWarning            *ModelMetadataWarning `json:"model_metadata_warning,omitempty"`
	// Approvals are the tool permission prompts waiting for an answer,
	// oldest first.
	Approvals []ApprovalRequest `json:"approvals,omitempty"`
	// BackgroundTasks counts the harness's running background tasks, as its
	// stream last reported them.
	BackgroundTasks int `json:"background_tasks,omitempty"`
	// Background and Monitors are known shell/monitor counts, absent when
	// the harness only exposes an aggregate.
	Background *int `json:"background,omitempty"`
	Monitors   *int `json:"monitors,omitempty"`
	// ActionNeeded is set while the harness reports that it waits on the
	// user with no prompt in Approvals to answer; it says what to do.
	ActionNeeded string `json:"action_needed,omitempty"`
	// Failure is the typed failure (a login needed, a model unavailable, a
	// usage limit) the harness last reported, until a turn succeeds.
	Failure *wslive.Notice `json:"failure,omitempty"`
	// QuotaContinuation is the hosted lead's post-usage-limit resume state,
	// when scheduled, in flight, or exhausted.
	QuotaContinuation *QuotaContinuation `json:"quota_continuation,omitempty"`
	// MCPBroken names the harness's MCP servers whose connection broke and
	// did not come back in-stream; a restart (Restart) is the way back.
	MCPBroken []string `json:"mcp_broken,omitempty"`
	// Capabilities is the catalog profile the process's harness version
	// resolved to, demoted by its init shape; Unverified in it is the
	// dashboard's "unverified version" warning. Absent for a backend
	// without a profile and before a process reported. Never persisted.
	Capabilities *Capabilities `json:"capabilities,omitempty"`
	// CanControl reports whether the asking viewer may use the lead control
	// routes (a browser on this machine); the routes set it per request.
	CanControl bool `json:"can_control,omitempty"`
	// ResumeCommand is the shell command that resumes a handed-off lead
	// session's conversation in a terminal. It names paths of this
	// machine, so the routes answer it to a viewer with CanControl alone.
	//
	// Deprecated: Explicit terminal handoff is deprecated and scheduled for
	// removal in 261124-refactor-remove-terminal-handoff. Retained in Phase 1
	// for T0 compatibility and passive display of historical handed-off records.
	ResumeCommand string `json:"resume_command,omitempty"`

	// Parent, Label, and Cwd are a spawned conversation's (Runner.Spawn):
	// the session its turns are reported to, its one-line name, and the
	// directory its process runs in when that is not Root.
	Parent *ParentRef `json:"parent,omitempty"`
	Label  string     `json:"label,omitempty"`
	Cwd    string     `json:"cwd,omitempty"`
	// Tier is a spawned conversation's capability tier, when its spawner
	// chose the model by one.
	Tier           string `json:"tier,omitempty"`
	TierBundle     string `json:"tier_bundle,omitempty"`
	TierBundleTier string `json:"tier_bundle_tier,omitempty"`
	// InjectedPromptBytes is the byte length of the Werkschaft-composed system
	// prompt injected at the conversation's latest process launch, resume, or
	// rotation. Additive T0 field so cold closedSummary preserves it.
	InjectedPromptBytes int `json:"injected_prompt_bytes,omitempty"`
	// HarnessInstructions is a running session's harness and model
	// instruction state (current, pending with its stale levels, or unknown);
	// nil when no process runs or the session composes none. Additive.
	HarnessInstructions *HarnessInstructionsStatus `json:"harness_instructions,omitempty"`
	// WorkflowModeApplied is the validated launch-pin mode this lead's
	// instructions were installed with (the logical wsflow baseline for
	// a legacy unstamped record); WorkflowModeEffective is the scoped
	// config's live resolved mode at the last cold-boundary refresh;
	// WorkflowModeStale is their mismatch; WorkflowModeFallback mirrors
	// the resolution's plain-folder fallback exactly and never triggers
	// stale by itself. Hosted leads with a workflow manual only; never
	// resolved on a hot path. Additive snake_case, T0.
	WorkflowModeApplied   string `json:"workflow_mode_applied,omitempty"`
	WorkflowModeEffective string `json:"workflow_mode_effective,omitempty"`
	WorkflowModeStale     bool   `json:"workflow_mode_stale,omitempty"`
	WorkflowModeFallback  bool   `json:"workflow_mode_fallback,omitempty"`
	// The live Session Controls inputs, settled with the fields above on a
	// resident hosted lead and absent elsewhere. WorkflowPreferSubagent is the
	// session's effective on|off posture; the Workspace values skip the
	// session layer; WorkflowModePlainFolder reports a non-Git workspace; each
	// SessionOverride flag reports this session's own entry, never one
	// inherited from a parent session.
	WorkflowModeWorkspace                 string `json:"workflow_mode_workspace,omitempty"`
	WorkflowModePlainFolder               bool   `json:"workflow_mode_plain_folder,omitempty"`
	WorkflowModeSessionOverride           bool   `json:"workflow_mode_session_override,omitempty"`
	WorkflowPreferSubagent                string `json:"workflow_prefer_subagent,omitempty"`
	WorkflowPreferSubagentWorkspace       string `json:"workflow_prefer_subagent_workspace,omitempty"`
	WorkflowPreferSubagentSessionOverride bool   `json:"workflow_prefer_subagent_session_override,omitempty"`
	// ActiveMs excludes the open segment. Only TurnStartedAt identifies a turn.
	// LastTurnStartedAt persists the most recent genuine wakeup across settlement.
	ActivityStartedAt int64 `json:"activity_started_at,omitempty"`
	ActiveMs          int64 `json:"active_ms,omitempty"`
	TurnStartedAt     int64 `json:"turn_started_at,omitempty"`
	LastTurnStartedAt int64 `json:"last_turn_started_at,omitempty"`
}

// memoryClosedState is a presentation-only read under r.mu. Explicit Get can
// still refresh a handed-off terminal's evidence through closedState.
func (r *Runner) memoryClosedState(rec Record) State {
	if st, ok := r.closedRows[rec.ReplyID]; ok {
		isChild := r.isChildRecord(rec)
		if !rec.topLevelInteractiveLead() || isChild {
			st.UserMessagePreRouter = false
			st.UserMessagePreRouterRev = 0
		}
		st.IsChild = isChild
		st.ExtChatAccess = slices.Clone(st.ExtChatAccess)
		st.ExtChatAccessEffective = slices.Clone(st.ExtChatAccessEffective)
		st.CurlSlotGrants = slices.Clone(st.CurlSlotGrants)
		return st
	}
	if summary, ok := r.closedIndex[rec.ReplyID]; ok {
		st := cloneClosedState(summary.state)
		if !r.userMessagePreRouterCapable(rec) {
			st.UserMessagePreRouter = false
			st.UserMessagePreRouterRev = 0
		}
		return st
	}
	return r.closedRecordState(rec)
}

// closedState reads the presentation of a record no loop serves.
func (r *Runner) closedState(rec Record) State {
	st, _ := r.closedStateWithCommands(rec)
	return st
}

func (r *Runner) closedStateWithCommands(rec Record) (State, []wslive.SlashCommand) {
	var commands []wslive.SlashCommand
	st := r.closedRecordState(rec)
	if r.opts.closedSnapshotRead != nil {
		r.opts.closedSnapshotRead(rec.ReplyID)
	}
	dir := wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID)
	if snap, err := wslive.ReadSnapshot(wslive.SnapshotPath(dir)); err == nil {
		commands = slices.Clone(snap.Commands)
		if records, err := wslive.ReadObserved(dir); err == nil {
			wslive.OverlayObserved(&snap, records)
			for _, rec := range records {
				if rec.AgentID == "" {
					st.Observations = append(st.Observations, rec.ModelObservation)
				}
			}
		}
		if snap.Lead.Observed != nil {
			observed := snap.Lead.Observed.Current
			st.Observed = &observed
		}
		if snap.Usage != nil && snap.Usage.Context != nil && snap.Usage.Context.Tokens != nil {
			tokens := float64(*snap.Usage.Context.Tokens)
			st.ContextTokens = &tokens
		}
		if snap.Usage != nil && snap.Usage.Context != nil && snap.Usage.Context.Window > 0 {
			st.ContextWindow = snap.Usage.Context.Window
			st.ContextCompaction = cloneUsageCompaction(snap.Usage.Context.Compaction)
		}
	}
	if st.Status == StatusHandedOff {
		st.ResumeCommand = r.resumeCommand(rec, dir)
	}
	return r.permissionState(st, rec, dir), commands
}

func (r *Runner) closedRecordState(rec Record) State {
	st := closedState(rec)
	isChild := r.isChildRecord(rec)
	if !rec.topLevelInteractiveLead() || isChild {
		st.UserMessagePreRouter = false
		st.UserMessagePreRouterRev = 0
	}
	st.IsChild = isChild
	if st.Status == StatusClosed {
		if refusal := r.admitWorkerRecord(rec); refusal != nil {
			st.Error = refusal.Error()
		}
	}
	return st
}

func (rec Record) bundleTier() string {
	if rec.TierBundle == "" {
		return ""
	}
	return rec.TierBundleTier
}

// Retained name check: ended state of retained Pi records uses this compatibility predicate.
func closedRecordHandedOff(rec Record) bool {
	return rec.Backend != BackendPi && rec.ClosedAt == "" && rec.handedOff()
}

// Retained name check: ended state of retained Pi records (TestRetiredPiHoldersKeepRunning).
func closedState(rec Record) State {
	st := State{CompanionRole: rec.CompanionRole, ID: rec.ReplyID, Profile: rec.Profile, Backend: rec.Backend, Root: rec.Root, Status: StatusClosed, Model: rec.Model, Provider: rec.Provider, Effort: rec.Effort, AccountSlotID: rec.AccountSlotID, PendingAccountSlotID: rec.PendingAccountSlotID, Page: "/s/" + rec.ReplyID, CreatedAt: rec.CreatedAt, ClosedAt: rec.ClosedAt, Lead: rec.Lead, WhiteboardOnly: rec.Lead && rec.CompanionRole == "" && rec.WhiteboardOnly, UserMessagePreRouter: rec.topLevelInteractiveLead() && rec.UserMessagePreRouter, ConvHistoryAccess: rec.ConvHistoryAccess, ConvHistoryAccessEffective: rec.ConvHistoryAccess, PermissionMode: rec.selectedPermissionMode(), Label: rec.Label, Tier: rec.Tier, TierBundle: rec.TierBundle, TierBundleTier: rec.bundleTier(), InjectedPromptBytes: rec.InjectedPromptBytes, ActiveMs: rec.ActiveMs, LastTurnStartedAt: rec.LastTurnStartedAt}
	// A true-terminal record carries no open segment: its union settled
	// (or was force-closed) at close, so a retained start must never tick
	// from a closed presentation. Open records keep the start alongside
	// ActiveMs; a resident conv re-derives it under its Parent/!closed
	// guard in runner_conv_state.go, and TurnStartedAt stays unset here
	// because a closed presentation has no real turn.
	if rec.ClosedAt == "" {
		st.ActivityStartedAt = rec.ActivityStartedAt
	}
	if rec.Lead {
		if rec.ClosedAt != "" {
			st.Lifecycle = wsdashboard.SessionPendingDeletion
		}
		st.WhiteboardSidecar = rec.topLevelInteractiveLead() && rec.BoardSidecarEnabled
		st.PluginIsolation = leadPluginIsolation(rec.PluginIsolation)
		st.DashboardControlAccess = rec.DashboardControlAccess
		st.DashboardControlAccessEffective = rec.DashboardControlAccess
	}
	st.PluginWarning = rec.PluginWarning
	if rec.Lead && rec.Parent == nil {
		st.CurlAccess = rec.topLevelInteractiveLead() && rec.CurlAccess
		// Project the durable list as-is: purge scans closed summaries.
		st.CurlSlotGrants = slices.Clone(rec.CurlSlotGrants)
		st.ComputerUseAccess = rec.ComputerUseAccess
		st.ComputerUseAccessEffective = rec.ComputerUseAccess
		st.ComputerUseRemoteAccess, st.ComputerUseRemoteProfile = rec.computerUseRemote()
		st.ComputerUseRemoteAccessEffective = st.ComputerUseRemoteAccess
		st.ExtChatAccess = slices.Clone(rec.ExtChatAccess)
		st.ExtChatAccessEffective = slices.Clone(rec.ExtChatAccess)
	}
	if workflowModeProjected(rec) {
		// A non-resident presentation never resolves config (hot path):
		// the logical applied mode stands as effective until a resident
		// refresh at launch/rejoin/settlement replaces it.
		st.WorkflowModeApplied = string(appliedWorkflowMode(rec))
		st.WorkflowModeEffective = st.WorkflowModeApplied
	}
	if rec.Parent != nil {
		parent := *rec.Parent
		st.Parent = &parent
	}
	if !rec.Lead {
		// A lead's Cwd is a taken-over terminal's, not a spawn choice.
		st.Cwd = rec.Cwd
	}
	if closedRecordHandedOff(rec) {
		st.Status, st.HandedOffAt = StatusHandedOff, rec.HandedOffAt
		if rec.Lead {
			st.Lifecycle = wsdashboard.SessionStopped
		}
	}
	if rec.historicalAssociation {
		st.Status = StatusIdle
	}
	return st
}

// CompactionCount reads only resident state; unlike Get it never restores a
// parked conversation or performs a key/store lookup.
func (r *Runner) CompactionCount(replyID string) (int, bool) {
	c := r.resident(replyID)
	if c == nil {
		return 0, false
	}
	count, _ := c.compactionCount()
	return count, true
}
