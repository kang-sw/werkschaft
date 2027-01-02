package wsagent

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// recordFileName is the conversation record's file in its session
// directory, beside the wslive snapshot and ring.
const recordFileName = wsdashboard.AgentRecordFileName

const recordSchemaVersion = 1

// CompanionRoleMiniAssistant identifies a private per-lead lookup assistant.
const CompanionRoleMiniAssistant = "mini-assistant"

// Record is one conversation's persisted state: everything a process start
// needs after a daemon restart. Field names are an on-disk format. The file
// is private to the user (it holds the ws session key).
type Record struct {
	silent *silentReport // live only, never written or restored
	// historicalAssociation is memory-only: an open record whose durable
	// holder association settled before this daemon started. Startup marks
	// it so the old holder, bearer, and exit registration stay untouched
	// until real fresh work wakes the conversation. Its full body is
	// evictable; the closed summary retains the marker.
	historicalAssociation bool
	// retiredHistory is memory-only: a settled retired Pi association kept
	// as closed history. Unlike historicalAssociation it never wakes or
	// rejoins; it only lets the bounded closed cache evict its full body
	// while the lightweight summary keeps its presentation.
	retiredHistory bool
	// RootLeadHarness preserves the session tree's root harness even after
	// an intermediate parent expires. Additive top-level recovery state (T0).
	RootLeadHarness string `json:"root_lead_harness,omitempty"`
	// RootLeadTierBundle is the detached-ancestry copy of the root lead's
	// TierBundle, stamped at spawn. It is never read while the root lead's
	// record is reachable in memory: that record's current TierBundle wins,
	// so a cleared root binding reaches every descendant at once
	// (Runner.RootLeadTierBundle). Additive top-level recovery state (T0).
	RootLeadTierBundle string `json:"root_lead_tier_bundle,omitempty"`

	// ParentWorkflowMode is the deny-only workflow restriction captured
	// from the spawning MCP caller (its connection's workflow mode): a
	// hiding mode (vanilla) subtracts software-workflow tools at every
	// launch, rejoin, and nested token spawn of this record. It must ride
	// the record because SpawnSpec exists only at creation, while a
	// restart or rejoin re-resolves the profile and a token descendant
	// derives its caller from this record alone (holderCaller);
	// Record.MCPEnv is absent on launches that never reported a holder.
	// Additive top-level member (T0): an older daemon keeps it as an
	// unknown member across its read-modify-write, and a reader that
	// finds it unknown simply launches the legacy unfiltered profile.
	ParentWorkflowMode wsflowmode.ModeID `json:"parent_workflow_mode,omitempty"`

	SchemaVersion int    `json:"schema_version"`
	ReplyID       string `json:"reply_id"`
	Profile       string `json:"profile"`
	// ResolvedDefinition is the Pi worker's last launched profile, not a
	// re-resolution of its name. It is the capability ceiling for children
	// and the definition used when reattaching its still-running process.
	// Older records snapshot on their next launch.
	ResolvedDefinition *Profile `json:"resolved_definition,omitempty"`
	Backend            string   `json:"backend"`
	Root               string   `json:"root"`
	// SessionID is the backend session the next process resumes; empty
	// until the first process reported one.
	SessionID string `json:"backend_session_id,omitempty"`
	Model     string `json:"model,omitempty"`
	Provider  string `json:"provider,omitempty"`
	Effort    string `json:"effort,omitempty"`
	// WSKey stays in private records, instructions, and child processes.
	WSKey              string              `json:"ws_session_key"`
	PlaybookCredential *PlaybookCredential `json:"playbook_credential,omitempty"`
	// Listed is the launch profile's list_in_index.
	Listed    bool   `json:"listed,omitempty"`
	CreatedAt string `json:"created_at"`
	// CreatedUnixNano is the creation instant at nanosecond precision, which
	// orders a binding against a worktree release in the same second
	// (wsgit.BoundBeforeRelease). Additive: a record from before it has 0,
	// and an older writer keeps it as an unknown member.
	CreatedUnixNano int64 `json:"created_unix_nano,omitempty"`
	// NativeDiscardedAt is a T0 additive marker: older daemons preserve unknown
	// top-level JSON members. It permits O(1) sweep skips and reopen recovery.
	NativeDiscardedAt string `json:"native_discarded_at,omitempty"`
	ClosedAt          string `json:"closed_at,omitempty"`
	// DeadBindingClosure records the permanent refusal only when the runner
	// automatically closes this binding. Legacy closes have no such evidence.
	DeadBindingClosure *deadBindingClosure `json:"dead_binding_closure,omitempty"`

	// HandedOffAt is when a lead session was handed to a terminal harness
	// (conv.release): the daemon serves it no more, as it serves no closed
	// one, until a takeover clears it. A non-lead with HolderID uses this
	// field as an old-daemon fence; heldWorker keeps it live in this daemon.
	HandedOffAt string `json:"handed_off_at,omitempty"`

	// Lead marks a hosted lead session (Profile.Lead when it was opened):
	// WSKey is a lead key, Root its canonical setup root (a git root or a
	// plain folder), and the fields
	// below apply.
	Lead bool `json:"lead,omitempty"`
	// WhiteboardOnly is the lead's whiteboard-only mode: changed only by the
	// explicit toggle (SetWhiteboardOnly) and lead creation; no message input
	// or other wake (mail, child reports, exec notices, restores) changes it.
	// While set, every turn carries the whiteboard-first directive. Additive
	// top-level member (T0): an older daemon keeps it as an unknown member and
	// does not change its mode from this field.
	WhiteboardOnly bool `json:"whiteboard_only,omitempty"`
	// UserMessagePreRouter opts this lead into classification independently of whiteboard mode.
	UserMessagePreRouter bool `json:"user_message_pre_router,omitempty"`
	// BoardSidecarKey is a private child credential. Only the live, opted-in
	// lead's binding and the child's immutable marker together grant access.
	BoardSidecarEnabled bool   `json:"board_sidecar_enabled,omitempty"`
	BoardSidecarKey     string `json:"board_sidecar_key,omitempty"`
	// BoardSidecarPromptDigest binds the base prompts to this exact child.
	// Older writers retain it even when they replace BoardSidecarKey (T0).
	BoardSidecarPromptDigest string `json:"board_sidecar_prompt_digest,omitempty"`
	// Worker-only dispatch boundary. Keep these additive members top-level
	// so older record writers retain them. The interruption report contains
	// only keyed commit evidence, never instructions or authored content.
	BoardSidecarRequest      string `json:"board_sidecar_request,omitempty"`
	BoardSidecarMark         uint64 `json:"board_sidecar_mark,omitempty"`
	BoardSidecarJSON         bool   `json:"board_sidecar_json,omitempty"`
	BoardSidecarInterruption string `json:"board_sidecar_interruption,omitempty"`
	// The waiting checkpoint consumes the turn identity before the waiter
	// decides delivery. Keep the original child mail key until retirement.
	BoardSidecarAdmissionKey string `json:"board_sidecar_admission_key,omitempty"`
	// Exhaustion belongs to this record's backend/provider/model. A known
	// reset allows the same child to recover without changing accounts.
	BoardSidecarQuota   bool  `json:"board_sidecar_quota,omitempty"`
	BoardSidecarResetAt int64 `json:"board_sidecar_reset_at,omitempty"`
	// ConvHistoryAccess opts this lead session into the conv.* conversation
	// history MCP tools. Additive top-level member (T0).
	ConvHistoryAccess bool `json:"conv_history_access,omitempty"`
	// ComputerUseAccess is the live top-level lead local desktop-control opt-in.
	ComputerUseAccess bool `json:"computer_use_access,omitempty"`
	// ComputerUseRemoteAccess is the live top-level lead remote desktop-control
	// opt-in, bound to the exec.lock_profiles entry ComputerUseRemoteProfile
	// names (never set without it). Additive members (T0).
	ComputerUseRemoteAccess  bool   `json:"computer_use_remote_access,omitempty"`
	ComputerUseRemoteProfile string `json:"computer_use_remote_profile,omitempty"`
	// ExtChatAccess is the lead's desired external-chat plugin allowlist (T0).
	ExtChatAccess []string `json:"ext_chat_access,omitempty"`
	// CurlSlotGrants are the immutable HTTP auth slot IDs this top-level lead
	// may use through ws/curl beyond default-shared slots: sorted, unique, and
	// omitted when empty. Slot deletion purges its ID (T0 additive).
	CurlSlotGrants []string `json:"curl_slot_grants,omitempty"`
	// CompanionRole marks a daemon-managed companion hosted session
	// ("companion-body" or "companion-work"). Companion sessions stay unlisted
	// from the session rail, roster, idle-lead sleep list, and mail
	// correspondents. Additive top-level member on Record (T0).
	CompanionRole string `json:"companion_role,omitempty"`
	// CompanionHandoffHeld keeps a retired companion's input durable until
	// its replacement is published. The source and target links fence staged
	// recipients across restart. Older record writers retain these fields.
	CompanionHandoffHeld     bool                      `json:"companion_handoff_held,omitempty"`
	CompanionHandoffSource   string                    `json:"companion_handoff_source,omitempty"`
	CompanionHandoffTarget   string                    `json:"companion_handoff_target,omitempty"`
	CompanionHandoffAccepted *companionHandoffAccepted `json:"companion_handoff_accepted,omitempty"`
	// MiniOwnerReplyID is the daemon-owned binding, independent of Parent (T0).
	MiniOwnerReplyID string `json:"mini_owner_reply_id,omitempty"`
	// CompanionSystemPrompt is the system instruction text composed for a
	// companion hosted session in place of the standard lead workflow manual.
	// Additive top-level member on Record (T0).
	CompanionSystemPrompt string `json:"companion_system_prompt,omitempty"`
	// QuotaContinuation is a hosted lead's persisted post-usage-limit resume
	// state. Additive top-level member on Record; preserved as unknown by
	// older daemons (T0).
	QuotaContinuation *QuotaContinuation `json:"quota_continuation,omitempty"`
	// PendingCompaction holds a rotated lead's carry-forward compaction
	// handoff until the replacement session delivers its first prompt.
	// Additive top-level member on Record; preserved as unknown by older
	// daemons (T0).
	PendingCompaction *PendingCompaction `json:"pending_compaction,omitempty"`
	// PendingSessionRecovery is the wire carrier for PendingCompaction.Recovery.
	// Older writers preserve this top-level metadata (T0); its fence rejects
	// input whose compaction or logical turn they cleared or replaced.
	PendingSessionRecovery *sessionRecoveryReceipt `json:"pending_session_recovery,omitempty"`
	// PendingRestoreID identifies the active compaction restore handoff across
	// send retries and daemon restarts so downstream consumers (such as
	// ws/prepare ledger reset) deduplicate per compaction event. Additive
	// top-level member on Record; preserved as unknown by older daemons (T0).
	PendingRestoreID string `json:"pending_restore_id,omitempty"`
	// The initial compaction window is 1. Zero fired means no advisory
	// has been admitted. Keep these top-level so older writers retain them.
	CompactionEpoch     int64 `json:"compaction_epoch,omitempty"`
	IdleNudgeFiredEpoch int64 `json:"idle_nudge_fired_epoch,omitempty"`
	// CompactionResetSeq is the last source-assigned live reset committed
	// with CompactionEpoch. Older or repeated deliveries cannot reopen it.
	CompactionResetSeq uint64 `json:"compaction_reset_seq,omitempty"`
	// CompactionResetPendingSeq is a source-assigned live reset minted at a
	// successful /clear whose epoch commit has not landed yet. It survives
	// restart so the same boundary (never a freshly minted id) can be
	// retried; committing CompactionResetSeq clears it atomically.
	CompactionResetPendingSeq uint64 `json:"compaction_reset_pending_seq,omitempty"`
	// AccountSlotID is the account slot bound to this conversation's process
	// launches (empty normalizes to the harness's implicit default slot).
	// Additive top-level member on Record; preserved as unknown by older
	// daemons (T0).
	AccountSlotID string `json:"account_slot_id,omitempty"`
	// PendingAccountSlotID queues a deferred account slot switch applied at
	// the next compaction or /clear boundary via forced cold-restart (D6).
	// Additive top-level member on Record; preserved as unknown by older
	// daemons (T0).
	PendingAccountSlotID string `json:"pending_account_slot,omitempty"`
	// AccountSlotRev is the durable per-harness AccountSlotRegistry active
	// revision this conversation's slot binding has observed or was explicitly
	// chosen at, ordering cold wakes against global harness switches across
	// daemon restarts. Additive top-level member on Record; preserved as
	// unknown by older daemons (T0).
	AccountSlotRev uint64 `json:"account_slot_rev,omitempty"`
	// AccountSlotStamp records the authoritative harness and slot binding at
	// the time AccountSlotRev was stamped so a re-upgraded daemon can detect
	// when an older daemon (which preserves unknown JSON members verbatim)
	// mutated Backend, AccountSlotID, or PendingAccountSlotID without updating
	// AccountSlotRev. Additive top-level member on Record (T0).
	AccountSlotStamp *AccountSlotStamp `json:"account_slot_stamp,omitempty"`
	// PermissionMode is the permission mode the next process launches in.
	PermissionMode string `json:"permission_mode,omitempty"`
	// AgyBypass is ws-side approval intent; PermissionMode stays native.
	// Keep it top-level so older Record writers retain it as unknown data.
	// Retained name check: the persisted Record member older daemons wrote
	// (TestAgyBypassScopeAndLegacyRecordRewrite).
	AgyBypass bool `json:"agy_bypass,omitempty"`
	// DashboardControlAccess opts a hosted lead session into the shared
	// ws/daemon.* dashboard-control MCP surface (default false). Additive
	// top-level member on Record; preserved as unknown by older daemons (T0).
	// Stored only in Record, never in wsdashboard.Registration.
	DashboardControlAccess bool `json:"dashboard_control_access,omitempty"`
	// PluginIsolation selects the lead's plugin loadout across restarts.
	PluginIsolation string `json:"plugin_isolation,omitempty"`
	// PluginWarning records a bundled-plugin fallback warning, if any.
	PluginWarning string `json:"plugin_warning,omitempty"`
	// Cwd is the directory the session's process runs in when that is not
	// Root: a session taken over from a terminal harness keeps the
	// directory that harness ran in, since the harness resolves its
	// sessions by it, and a spawned conversation (Runner.Spawn) the one its
	// spawner chose. SessionFile is the session file of a taken-over
	// session's harness when it keeps its conversations in files of its
	// own (pi), used in place of the conversation's own file. Both are
	// empty for any other session the daemon started.
	Cwd         string `json:"cwd,omitempty"`
	SessionFile string `json:"session_file,omitempty"`
	// HolderID is the session holder the conversation's process runs under,
	// empty when it has none; HostPID is that process. No new process
	// starts while this holder's child still runs.
	HolderID string `json:"holder_id,omitempty"`
	HostPID  int    `json:"host_pid,omitempty"`
	// HolderSeq is the last record sequence of HolderID the runner applied
	// whole: after a daemon restart the holder replays its ring, and
	// records up to this one rebuild state without being written again.
	HolderSeq uint64 `json:"holder_seq,omitempty"`
	// HolderIdleSeq is the last settled turn boundary in this holder's
	// ring. An older writer preserves these top-level members but cannot
	// clear them on submission, so any change in Sends invalidates them.
	HolderIdleSeq   uint64 `json:"holder_idle_seq,omitempty"`
	HolderIdleSends uint64 `json:"holder_idle_sends,omitempty"`
	// Answered are the request ids of the tool permission prompts answered
	// and not yet seen settled. The answer went to the process's input,
	// which the holder's ring does not hold, so a replay shows such a
	// prompt as still waiting; this list keeps it answered exactly once.
	Answered []string `json:"answered,omitempty"`
	// Mail holds the mailbox messages claimed for the session and not yet
	// delivered as a turn, each as the text the model reads.
	Mail []string `json:"mail,omitempty"`
	// Queued holds what a drain took from the inbox and no turn has sent
	// yet, in drain order: a slash command runs as a turn of its own, so the
	// messages and commands drained after it wait here across turn ends,
	// although the inbox already shows them received.
	Queued []QueuedInput `json:"queued,omitempty"`
	// BoardSidecarQueue is derived on write and consumed on read. Older
	// writers preserve unknown top-level members but rebuild each QueuedInput.
	BoardSidecarQueue json.RawMessage `json:"board_sidecar_queue,omitempty"`
	// StagedInputs links the undelivered texts of this record to the inbox
	// entries whose staged board actions wait for them (staged_inputs.go).
	// Derived on write and consumed on read, as BoardSidecarQueue (T0).
	StagedInputs json.RawMessage `json:"staged_inputs,omitempty"`
	// Separate from the queue stamp so older queue writers preserve it.
	BoardSidecarActive *boardActiveStamp `json:"board_sidecar_active,omitempty"`

	// Parent is the session that spawned the conversation (Runner.Spawn),
	// to which each of its settled turns is mailed; nil
	// for one opened from the dashboard or the REST routes. Label is the
	// one-line name its spawner gave it.
	Parent *ParentRef `json:"parent,omitempty"`
	Label  string     `json:"label,omitempty"`
	// InitialPrompt is a spawned worker's bounded original prompt, persisted
	// once at creation so ws-managed compaction preserves the task brief
	// across any number of rotations. Additive top-level member (T0).
	InitialPrompt string `json:"initial_prompt,omitempty"`
	// LatestInstruction is the bounded text of the latest non-empty parent or
	// user instruction sent to a worker after InitialPrompt (when different),
	// riding existing turn/steer record writes. Additive top-level member (T0).
	LatestInstruction string `json:"latest_instruction,omitempty"`
	// SpawnerBackend is the verified backend of the session that spawned
	// the conversation (AgentCaller.VerifiedBackend), stamped once at
	// spawn: empty when the spawner had no verified binding, or for a
	// record made before the stamp, whose startup load derives it from its
	// parent's record (resolveSpawnerBackends). A backend registered with a
	// cross-harness refusal admits the record from it (admitWorkerRecord).
	// It stays out of Parent, whose whole value keys the child index and
	// parent ownership, and top-level so an older writer keeps it as
	// unknown data.
	SpawnerBackend string `json:"spawner_backend,omitempty"`
	// TurnOpen is set on a conversation with a Parent while one of its
	// turns runs: a successor rejoins a held process, or reports interruption
	// when that process is gone.
	TurnOpen bool `json:"turn_open,omitempty"`
	// Active durable state belongs to the private runner store.
	DurableSteers []durableSteer    `json:"durable_steers,omitempty"`
	DurableTurn   *durableTurnInput `json:"durable_turn,omitempty"`
	// DurableClosedTurnID is the journal turn abandoned by explicit close.
	// Only the private scheduler record carries this recovery disposition.
	DurableClosedTurnID string   `json:"durable_closed_turn_id,omitempty"`
	DurableInboxClaims  []string `json:"durable_inbox_claims,omitempty"`
	// Tier is the capability tier its spawner chose (small, medium, large,
	// or xlarge); a conversation it spawns may ask for no higher one.
	// Empty for a conversation spawned without one, which spawns none.
	Tier       string `json:"tier,omitempty"`
	TierBundle string `json:"tier_bundle,omitempty"`
	// TierBundleTier identifies the display slot and never grants spawn authority.
	TierBundleTier string `json:"tier_bundle_tier,omitempty"`
	// Playbook is the bare stem of the playbook that spawned this
	// conversation, and Role its frontmatter delegation role: display-only
	// metadata for the dashboard HUD that never grants a credential or
	// authority. agent.spawn_playbook records them from its playbook ref;
	// agent.spawn reads them from a rendered prompt's PlaybookMetaMarker.
	// Both are empty for a legacy or non-playbook conversation. Additive
	// top-level members on Record; older daemons keep them as unknown (T0).
	// No authority is stored here: effective authority lives only in the
	// permission selection store.
	Playbook string `json:"playbook,omitempty"`
	Role     string `json:"role,omitempty"`
	// PlaybookVerified records that Playbook was established by server-side
	// inline playbook rendering (agent.spawn_playbook), never by display-only
	// ParsePlaybookMeta on caller-supplied agent.spawn prompts. Additive
	// top-level member on Record (T0): older daemons ignore it and preserve it
	// as an unknown field on rewrite; legacy records decode as false (fail closed).
	PlaybookVerified bool `json:"playbook_verified,omitempty"`
	// SystemPrompt marks a conversation agent.spawn gave a system prompt:
	// its text is in the session directory's system_prompt.md, written
	// once at spawn and appended to the harness's system prompt at every
	// process start (agent_tools.go).
	SystemPrompt bool `json:"system_prompt,omitempty"`
	// InjectedPromptBytes records the exact byte length of the Werkschaft-composed
	// system prompt text injected at the latest launch, resume, or rotation.
	// Additive top-level member on Record (T0).
	InjectedPromptBytes int  `json:"injected_prompt_bytes,omitempty"`
	WebResearchOnly     bool `json:"web_research_only,omitempty"`
	// WorkflowModeApplied describes the instructions installed by a successful
	// hosted lead launch. Trust it only with its matching launch identity.
	// ParentWorkflowMode remains a separate, deny-only worker restriction.
	WorkflowModeApplied string               `json:"workflow_mode_applied,omitempty"`
	WorkflowModeBinding *workflowModeBinding `json:"workflow_mode_binding,omitempty"`
	// WorkflowModeDurableFreshSessionID is the additive top-level marker
	// (T0) runner_process persists beside a durable session id it mints
	// for a first launch attempt. It distinguishes a failed-first-start
	// retry after a daemon restart (the minted id is recorded but no
	// process ever ran under it) from a true legacy resume, and is
	// cleared by the first successful start that carries that id.
	WorkflowModeDurableFreshSessionID string `json:"workflow_mode_durable_fresh_session_id,omitempty"`
	// Keep the apply intent at the top level. Older writers preserve unknown
	// Record members, but rewrite the fields inside PendingCompaction.
	PendingWorkflowMode *workflowModeIntent `json:"pending_workflow_mode,omitempty"`

	// HarnessInstructionsApplied is the holder-bound stamp of the harness and
	// harness-plus-model instruction text the current process received at its
	// latest actual setup (harness_instructions.go). Additive optional
	// top-level member: an older writer keeps it as unknown data, and an
	// untrusted or absent stamp reads as unknown (T0).
	HarnessInstructionsApplied *HarnessInstructionsApplied `json:"harness_instructions_applied,omitempty"`
	// LastActiveAt (RFC 3339) is a spawned conversation's last send or
	// settled turn: the start of its child-agent-waiting expiry
	// (agent_tools.go). Empty is CreatedAt.
	LastActiveAt string `json:"last_active_at,omitempty"`
	// Reports holds unconsumed local steers and parked quota notices.
	Reports []string `json:"reports,omitempty"`
	// Links of Reports elements to staged entries. Use appendReports and
	// takeReports to change both together.
	stagedReports []stagedReport
	// LastTurn keeps the send coverage and status read by older daemons
	// when parking, expiring and rejoining workers.
	LastTurn *lastTurn `json:"last_turn,omitempty"`
	// CloseAfterReport retains an owned spawn's ephemeral lifecycle across
	// restart, when the in-process waiter no longer exists. Additive (T0).
	CloseAfterReport bool `json:"close_after_report,omitempty"`
	// Capability associates a held worker with its holder, whose metadata
	// carries this value's hash (workerHolderMatches). It is a random nonce,
	// never the live capability token, which stays in memory; a record an
	// older daemon wrote holds that daemon's token, read the same way. Keep
	// it private: a daemon up to v0.56.2 accepts it as a live token.
	Capability string `json:"capability_secret,omitempty"`
	Sends      uint64 `json:"sends,omitempty"`
	// OpenGen counts the explicit closes of this conversation (closeIf): a
	// revival keeps the count, so an exec job admitted before a close can
	// tell its owner was closed since and drop its completion notice.
	OpenGen uint64 `json:"open_gen,omitempty"`
	// AcceptedEvents are the newest system notice event ids the runner
	// admitted (AdmitCompletion), at most acceptedEventsCap: they keep a
	// replayed notice out once its inbox entry has been drained and trimmed.
	AcceptedEvents []string `json:"accepted_events,omitempty"`
	// ExecCutoverHolder is the holder of a process started under the exec
	// cutover (exec_cutover.go). A rejoin restores the cutover only when the
	// holder it attaches is this one, so a process an older daemon started
	// since keeps its native tools.
	ExecCutoverHolder string `json:"exec_cutover_holder_id,omitempty"`
	// NativeReadsRemovedHolder is the holder launched without native file
	// reads. Holder matching prevents a later older-daemon launch from
	// inheriting this discovery fact. Older writers preserve it as unknown.
	NativeReadsRemovedHolder string `json:"native_reads_removed_holder_id,omitempty"`
	// HolderNativeAutoID is the holder of a process this daemon
	// launched under the native auto permission mode (--permission-mode
	// auto). Only a nonempty match with HolderID counts, even if an
	// older writer retained an unknown field across a replacement.
	HolderNativeAutoID string `json:"holder_native_auto_id,omitempty"`
	// HolderNativeAutoAttestation binds a lead's launch rules and exclusion
	// policy to its holder. A matching HolderNativeAutoID alone proves
	// neither ownership nor that those static rules are still current.
	HolderNativeAutoAttestation string `json:"holder_native_auto_attestation,omitempty"`
	Drained                     uint64 `json:"drained,omitempty"`
	TurnMark                    uint64 `json:"turn_mark,omitempty"`
	// An agy worker can also have a prompt outstanding with TurnOpen false:
	// an internal compaction prompt has no result to report to its parent.
	TurnStartedAt int64 `json:"turn_started_at,omitempty"`
	// LastTurnStartedAt records the epoch-ms start of the most recent genuine
	// turn wakeup. Unlike TurnStartedAt, it is never cleared on settlement or
	// failure so idle/failed HUD cards retain recency across restarts (T0).
	LastTurnStartedAt int64 `json:"last_turn_started_at,omitempty"`

	// MCPToken is a held process's ws-mcp session token
	// (mcp_session.go), kept so a later daemon rejoining the process
	// accepts the token it still sends. MCPURL is the route the process
	// sends it to, which that daemon may no longer serve; MCPEnv the ws-mcp
	// entry's environment its hello was built from (the bundle the process
	// loaded, whatever is selected now), with Capability in place of the
	// capability token; MCPHolder the holder the token was
	// drawn for, so a token a later start (by a daemon that keeps the
	// members without knowing them) left behind is told from a live one.
	MCPToken  string            `json:"mcp_token_secret,omitempty"`
	MCPURL    string            `json:"mcp_url,omitempty"`
	MCPEnv    map[string]string `json:"mcp_env,omitempty"`
	MCPHolder string            `json:"mcp_holder_id,omitempty"`
	// MCPExtChatAccess retains the process-start discovery snapshot on rejoin (T0).
	MCPExtChatAccess     []string `json:"mcp_ext_chat_access,omitempty"`
	MCPComputerUseAccess bool     `json:"mcp_computer_use_access,omitempty"`
	// MCPComputerUseRemoteAccess snapshots the remote desktop-control bit at
	// the launch that drew MCPToken (discovery on rejoin). Additive (T0).
	MCPComputerUseRemoteAccess bool `json:"mcp_computer_use_remote_access,omitempty"`
	MCPConvHistoryAccess       bool `json:"mcp_conv_history_access,omitempty"`
	// MCPDashboardControl snapshots DashboardControlAccess at the launch that
	// drew MCPToken so a daemon restart rejoining the running process keeps
	// the exact attach-time effective state. Cleared by forgetMCP. Additive (T0).
	MCPDashboardControl bool `json:"mcp_dashboard_control,omitempty"`
	// MCPToolset is the companion tool list the token was drawn with; a
	// Rig Studio process holding an older list restarts at idle. T0.
	MCPToolset string `json:"mcp_toolset,omitempty"`

	// ActiveMs counts settled child activity once, including overlapping waits.
	// ActivityStartedAt is the open segment's epoch millisecond start. Only
	// TurnStartedAt identifies the child's own turn.
	ActivityStartedAt int64  `json:"activity_started_at,omitempty"`
	ActiveMs          int64  `json:"active_ms,omitempty"`
	TurnStartSeq      uint64 `json:"turn_start_seq,omitempty"`
	// TurnStartSeq also identifies the task across holder changes. Only
	// its original holder can use that sequence as a replay boundary.
	TurnStartHolderID string `json:"turn_start_holder_id,omitempty"`
	// TurnPromptSeq equals TurnStartSeq while an ordinary Codex prompt
	// sent at that boundary has shown no turn start, so records lost
	// through it cannot include one (codexStartPending).
	TurnPromptSeq uint64 `json:"turn_prompt_seq,omitempty"`
	// WorkerTurn names the open worker turn in Codex's own history.
	// Read it through codexWorkerTurnID: an older writer keeps it unread, so
	// it can outlive its holder or boundary. Replace it, never mutate it.
	WorkerTurn *codexWorkerTurn `json:"worker_turn,omitempty"`
	Voided     uint64           `json:"voided,omitempty"`
	Steered    []steeredReport  `json:"steered_reports,omitempty"`
	// UnansweredInputs and its referenced bodies are top-level members
	// so older writers preserve both when rebuilding their steer queues.
	UnansweredInputs *unansweredJournal `json:"unanswered_inputs,omitempty"`
	// SteerMarks holds Send coverage by steer sequence. Keep this optional
	// metadata top-level so an older Record writer preserves it as unknown.
	SteerMarks     map[int]uint64 `json:"steer_marks,omitempty"`
	SteerSeq       int            `json:"steer_seq,omitempty"`
	SteerAnswers   int            `json:"steer_answers,omitempty"`
	SteerAnswerSeq uint64         `json:"steer_answer_seq,omitempty"`

	// RetiredNonRecoverable marks a hosted lead a session Move retired for
	// good: every revival path (Reopen, ReopenHidden, TakeOver, the rail's
	// revive entry) refuses it. RedirectTo is the destination reply-id its
	// mailbox redirects to. The authoritative post-purge tombstone is the
	// wsmeta session_redirects row; these members are the record-local copy.
	// Additive top-level members: an older writer keeps them as unknown (T0).
	RetiredNonRecoverable bool   `json:"retired_non_recoverable,omitempty"`
	RedirectTo            string `json:"redirect_to,omitempty"`
	// CloneIncomplete identifies a historical destination an older runner
	// may have used. Preserve its stores and exclude it from admission.
	CloneIncomplete bool `json:"clone_incomplete,omitempty"`
	// New clones use a memory-only fence until their first record write.
	cloneStaged bool
	// MigrationNotice is the one-time clone/move identity notice a migrated
	// destination lead renders in its next <ws-ambient> block; it is cleared
	// once a turn carrying it is accepted (compactionAmbientSettled(true)),
	// so it survives a daemon restart before that first turn. Additive (T0).
	MigrationNotice *MigrationNotice `json:"migration_notice,omitempty"`
	// WSToolLoss tracks an active ws-tool-loss recovery outage (held worker
	// mail, continuation attempt, or pending fallback delivery). Additive
	// optional top-level member: an older writer preserves it as unknown (T0).
	// Never mutate the pointed struct in place; always replace with a copy.
	WSToolLoss *WSToolLossRecovery `json:"ws_tool_loss,omitempty"`

	// unknown holds newer writers' top-level members across read-modify-write.
	// It is immutable after decoding, so value copies of Record can share it.
	unknown map[string]json.RawMessage
}

// writeFileAtomic replaces path with data through a temporary file in the
// same directory.
func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := wsstate.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	fail := func(err error) error {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		return fail(err)
	}
	if _, err := tmp.Write(data); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := replaceFile(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

// endAgents marks every running subagent failed: the process that ran them
// is gone, so no end will come for them.
//
// Retained name check: a row of agent kind pi belongs to the daemon's agent
// runner, which outlives the process and ends it itself; the kind is the
// persisted marker of that row in the snapshot (TestLiveWriterEndAgentsLeavesPiChildRows).
func (w *liveWriter) endAgents() {
	for _, a := range w.st.Snapshot(w.now().UnixMilli()).Agents {
		if a.Status == wslive.StatusRunning && a.AgentKind != wslive.AgentKindPi {
			w.apply(wslive.Event{Kind: wslive.KindAgent, AgentID: a.ID, Status: wslive.StatusFailed})
		}
	}
}

// topLevelInteractiveLead is the outside-write identity gate from decision (2674)=a.
func (rec Record) topLevelInteractiveLead() bool {
	return rec.Lead && rec.Parent == nil && rec.CompanionRole == ""
}
