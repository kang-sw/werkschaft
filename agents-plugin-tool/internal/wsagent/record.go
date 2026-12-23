package wsagent

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"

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
	// WhiteboardOnly is the lead's sticky whiteboard-only state: set by a user
	// message sent with the composer's whiteboard toggle, cleared by a user
	// message sent without it, and left alone by every other wake (mail, child
	// reports, exec notices, restores). While set, every turn carries the
	// whiteboard-first directive. Additive top-level member (T0): an older
	// daemon keeps it as an unknown member and its next whiteboard message
	// sets it again.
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
	// ComputerUseAccess is the live top-level lead desktop-control opt-in.
	ComputerUseAccess bool `json:"computer_use_access,omitempty"`
	// ExtChatAccess is the lead's desired external-chat plugin allowlist (T0).
	ExtChatAccess []string `json:"ext_chat_access,omitempty"`
	// CompanionRole marks a daemon-managed companion hosted session
	// ("companion-body" or "companion-work"). Companion sessions stay unlisted
	// from the session rail, roster, idle-lead sleep list, and mail
	// correspondents. Additive top-level member on Record (T0).
	CompanionRole string `json:"companion_role,omitempty"`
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
	// LastTurn keeps the send coverage and status read by older daemons
	// when parking, expiring and rejoining workers.
	LastTurn *lastTurn `json:"last_turn,omitempty"`
	// CloseAfterReport retains an owned spawn's ephemeral lifecycle across
	// restart, when the in-process waiter no longer exists. Additive (T0).
	CloseAfterReport bool   `json:"close_after_report,omitempty"`
	Capability       string `json:"capability_secret,omitempty"`
	Sends            uint64 `json:"sends,omitempty"`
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
	Drained                  uint64 `json:"drained,omitempty"`
	TurnMark                 uint64 `json:"turn_mark,omitempty"`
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
	// loaded, whatever is selected now); MCPHolder the holder the token was
	// drawn for, so a token a later start (by a daemon that keeps the
	// members without knowing them) left behind is told from a live one.
	MCPToken  string            `json:"mcp_token_secret,omitempty"`
	MCPURL    string            `json:"mcp_url,omitempty"`
	MCPEnv    map[string]string `json:"mcp_env,omitempty"`
	MCPHolder string            `json:"mcp_holder_id,omitempty"`
	// MCPExtChatAccess retains the process-start discovery snapshot on rejoin (T0).
	MCPExtChatAccess     []string `json:"mcp_ext_chat_access,omitempty"`
	MCPComputerUseAccess bool     `json:"mcp_computer_use_access,omitempty"`
	MCPConvHistoryAccess bool     `json:"mcp_conv_history_access,omitempty"`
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
	ActivityStartedAt int64           `json:"activity_started_at,omitempty"`
	ActiveMs          int64           `json:"active_ms,omitempty"`
	TurnStartSeq      uint64          `json:"turn_start_seq,omitempty"`
	Voided            uint64          `json:"voided,omitempty"`
	Steered           []steeredReport `json:"steered_reports,omitempty"`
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

	// unknown holds newer writers' top-level members across read-modify-write.
	// It is immutable after decoding, so value copies of Record can share it.
	unknown map[string]json.RawMessage
}

func (rec *Record) clearHolderIdle() {
	rec.HolderIdleSeq, rec.HolderIdleSends = 0, 0
}

func (rec *Record) resetHolder(id string, pid int) {
	rec.HolderID, rec.HostPID, rec.HolderSeq = id, pid, 0
	rec.clearHolderIdle()
}

// UnmarshalJSON keeps fields this daemon does not know without treating known
// optional fields as unknown when their next value is omitted.
func (rec *Record) UnmarshalJSON(data []byte) error {
	type plain Record
	var decoded plain
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(data, &members); err != nil {
		return err
	}
	if decoded.UnansweredInputs != nil {
		if err := decoded.UnansweredInputs.restoreBodies(members); err != nil {
			return err
		}
	}
	// Older ParentLead writers persisted the result before invoking the callback.
	// Keep that body only until the outstanding report is migrated.
	var legacyLast json.RawMessage
	var reportID, reportedID string
	json.Unmarshal(members[legacyKeyReportID], &reportID)
	json.Unmarshal(members[legacyKeyLastReportedTurn], &reportedID)
	if decoded.Parent != nil && decoded.Parent.Kind == ParentLead && reportID != "" && reportID != reportedID {
		legacyLast = append(json.RawMessage(nil), members["last_turn"]...)
	}
	fields := reflect.TypeOf(decoded)
	for i := 0; i < fields.NumField(); i++ {
		field := fields.Field(i)
		if !field.IsExported() {
			continue
		}
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if name == "-" {
			continue
		}
		if name == "" {
			name = field.Name
		}
		// encoding/json accepts case-insensitive spellings of known names.
		for key := range members {
			if strings.EqualFold(key, name) {
				delete(members, key)
			}
		}
	}
	// The entire body namespace is reserved. An older writer can leave
	// orphaned bodies even when the journal is gone. Drop them on rewrite.
	for key := range members {
		if strings.HasPrefix(key, unansweredBodyPrefix) {
			delete(members, key)
		}
	}
	if len(legacyLast) > 0 {
		members["last_turn"] = legacyLast
	}
	*rec = Record(decoded)
	rec.unknown = members
	rec.restoreBoardSidecarQueue()
	rec.validateBoardActive()
	return nil
}

// MarshalJSON overlays the current known fields without changing the retained
// unknown members (other copies of this Record may still use them).
func (rec Record) MarshalJSON() ([]byte, error) {
	type plain Record
	rec.BoardSidecarQueue = rec.boardSidecarQueue()
	rec.validateBoardActive()
	journal := rec.UnansweredInputs
	rec.UnansweredInputs = nil
	raw, err := json.Marshal(plain(rec))
	if err != nil || journal == nil && len(rec.unknown) == 0 {
		return raw, err
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(raw, &members); err != nil {
		return nil, err
	}
	for key, value := range rec.unknown {
		// A failed startup migration must not replace the retained body with
		// the current status-only stamp on the next write.
		if _, known := members[key]; !known || key == "last_turn" {
			members[key] = value
		}
	}
	if journal != nil {
		return journal.marshalRecord(members)
	}
	return json.Marshal(members)
}

// Workflow mode bindings and intents are immutable after publication so
// snapshots can safely share them across Record copies.
type workflowModeBinding struct {
	ReplyID     string `json:"reply_id"`
	Backend     string `json:"backend"`
	HolderID    string `json:"holder_id,omitempty"`
	SessionID   string `json:"session_id,omitempty"`
	SessionFile string `json:"session_file,omitempty"`
}

type workflowModeIntent struct {
	Target      wsflowmode.ModeID `json:"target"`
	ForceRotate bool              `json:"force_rotate"`
	TriggerPath string            `json:"trigger_path"`
}

// AccountSlotStamp records the harness and slot binding captured when
// Record.AccountSlotRev was written. It is immutable once created.
type AccountSlotStamp struct {
	Harness string `json:"harness,omitempty"`
	SlotID  string `json:"slot_id,omitempty"`
	Pending string `json:"pending,omitempty"`
}

type lastTurn struct {
	Mark   uint64     `json:"mark"`
	Result turnStatus `json:"result"`
}

type turnStatus struct {
	Status string `json:"status"`
}

func turnStamp(mark uint64, status string) *lastTurn {
	return &lastTurn{Mark: mark, Result: turnStatus{Status: status}}
}

// Parent kinds a ParentRef names.
const (
	// ParentLead is a lead session, reached through its mailbox reply-id:
	// its child's turn reports arrive as mail.
	ParentLead = "lead"
	// ParentConversation is a spawned worker reached through its mailbox.
	ParentConversation = "conversation"
)

// ParentRef names the session that spawned a conversation. It holds the
// parent's reply-id, never its ws session key, so no credential of the
// parent's lands in the child's record; Kind says how the parent is
// reached (ParentLead, ParentConversation).
type ParentRef struct {
	Kind    string `json:"kind"`
	ReplyID string `json:"reply_id"`
}

// workDir is the directory the conversation's process runs in.
func (rec Record) workDir() string {
	if rec.Cwd != "" {
		return rec.Cwd
	}
	return rec.Root
}

func recordPath(sessionDir string) string { return filepath.Join(sessionDir, recordFileName) }

// ReadRecord reads the conversation record of reply-id replyID from the
// dashboard state directory dir. ws-mcp reads it to recognise a
// conversation's own key (its tracker gate); the record is the daemon's,
// written only by the runner.
func ReadRecord(dir, replyID string) (Record, error) {
	if !wsdashboard.ValidReplyID(replyID) {
		return Record{}, fmt.Errorf("invalid reply-id %q", replyID)
	}
	return readRecord(wsdashboard.SessionDir(dir, replyID))
}

// WriteRecordForTest writes rec as reply-id rec.ReplyID's conversation
// record under dir, as the runner does. It exists for other packages' tests
// of ReadRecord callers; production code never writes a record outside the
// runner.
func WriteRecordForTest(dir string, rec Record) error {
	return writeRecord(wsdashboard.SessionDir(dir, rec.ReplyID), rec)
}

func readRecord(sessionDir string) (Record, error) {
	raw, err := readRecordFile(sessionDir)
	if err != nil {
		return Record{}, err
	}
	return decodeRecord(recordPath(sessionDir), filepath.Base(sessionDir), raw)
}

// decodeRecord is readRecord's decode of the agent.json at path in the
// session directory of replyID.
func decodeRecord(path, replyID string, raw []byte) (Record, error) {
	var rec Record
	if err := json.Unmarshal(raw, &rec); err != nil {
		return Record{}, fmt.Errorf("parse %s: %w", path, err)
	}
	if rec.ReplyID != replyID || rec.WSKey == "" || rec.Root == "" {
		return Record{}, fmt.Errorf("%s is not a complete agent record", path)
	}
	return rec, nil
}

// ValidateLegacyRecord reports whether readRecord would accept raw as the
// agent.json of replyID's session directory. The daemon metadata import uses
// it as its agent_record validator (wsmeta.LegacyValidator: rel, the
// capture's dashboard-relative path, is not needed), so a record the legacy
// reader rejects stays out of the live store.
func ValidateLegacyRecord(_, replyID string, raw []byte) error {
	_, err := decodeRecord(recordFileName, replyID, raw)
	return err
}

func writeRecord(sessionDir string, rec Record) error {
	if rec.cloneStaged || rec.silent != nil {
		return nil
	}
	if rec.SchemaVersion == 0 {
		rec.SchemaVersion = recordSchemaVersion
	}
	raw, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	if err := writeFileAtomic(recordPath(sessionDir), append(raw, '\n'), 0o600); err != nil {
		return err
	}
	if observe := recordWritten.Load(); observe != nil {
		(*observe)(sessionDir, rec)
	}
	return nil
}

// recordWritten, when set by a test, observes every record written, so a
// test can restart from the record as it stood after any one write.
var recordWritten atomic.Pointer[func(sessionDir string, rec Record)]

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

// liveWriter keeps one conversation's wslive state and writes it to the
// session directory: ring entries as they finish, snapshots for recovery.
// A hosted slot receives every change; file-only writers keep disk heartbeats.
type liveWriter struct {
	dir string
	st  *wslive.State
	now func() time.Time
	log io.Writer
	// beforeSnapshot refreshes daemon-owned rows in this writer's loop.
	beforeSnapshot func()
	owner          func() (func(), bool)
	// ownerRAM is owner's in-memory fence for a publish that only reaches
	// the live slot (applyRAM); owner is used when it is unset.
	ownerRAM func() (func(), bool)
	wake     func()
	slotMu   sync.Mutex
	slot     wsdashboard.HostedSlot
	// stateRev increments whenever disk-visible snapshot state changes through
	// liveWriter mutators; diskRev records the stateRev of the latest
	// successful disk snapshot write (or matching startup seed).
	stateRev uint64
	diskRev  uint64
	// seedPrev* cache the last seedSpawnRows projection (loop-owned): the
	// projected evidence, the sorted AgentRows and stateRev they left.
	// Bounded by the kept selection's evidence budget; invalidated by
	// evictions and rev/row drift.
	seedPrevEvidence []seedEvidence
	seedPrevRows     []wslive.AgentRow
	seedPrevRev      uint64
	seedPrevValid    bool
	// lastDiskHost tracks the ForDisk-projected Host at diskRev so
	// memory-only BgExec* host updates do not dirty disk snapshots.
	lastDiskHost *wslive.Host
	lastDiskAt   time.Time
	// ringDirty is loop-owned: only an attempted ring append advances the replay fence.
	ringDirty bool
	// unwritten retains only uncommitted tools; non-tool entries stay best effort.
	unwritten []wslive.RingEntry
	// cancelRingRetry and unwritten are protected by the shared ring order fence.
	cancelRingRetry func()
	// writeSnapshotFile is the atomic writer, replaceable for deterministic IO counts.
	writeSnapshotFile func(string, []byte, os.FileMode) error
	// marshalSnapshot serializes the disk snapshot (json.Marshal when nil),
	// replaceable for deterministic serialization counts in tests.
	marshalSnapshot func(wslive.Snapshot) ([]byte, error)
	// appendRing is the ring appender (wslive.AppendRingN), replaceable so a
	// test can stall one session's ring I/O under its owner locks.
	appendRing  func(string, []wslive.RingEntry) (int, error)
	observedLog *wslive.ObservedLog
	// outputRates is a lazy held append handle; pendingOutputRate is persisted
	// only with an existing snapshot recovery flush, never in apply's hot path.
	outputRates       *wslive.OutputRateLog
	pendingOutputRate *wslive.OutputRate
	// Only an observed holder agent_start supplies this real identity.
	summarySource     string
	summaryNaturalEnd bool
	// observedSeeded reports that st seeded from the whole evidence
	// store (wsdashboard.ObservedFoldSlot).
	observedSeeded bool
	// restored is what the snapshot an earlier daemon left says of agy
	// native rows, for the first replay to end (takeRestored).
	restored restoredAgyNative
	// extra and extraDisk are the session's extra file (wslive.SnapshotExtra)
	// as last read or written, and its bytes; nil when the file is missing.
	// It is rewritten ahead of a recovery snapshot write only when the
	// content to write differs.
	extra     wslive.SnapshotExtra
	extraDisk []byte
	// coverage names the holder records the state applied, written into the
	// recovery file (wslive.Snapshot.HolderID, HolderSeq); unset writes none
	// (tests that build a bare writer).
	coverage func() (holderID string, seq uint64)
	// diskHold keeps the recovery file as an earlier daemon left it while
	// a rejoin's replay has not yet folded that file's evidence (its running
	// agy native rows, its holder coverage) into the state: a write before
	// then would replace the checkpoint a second interruption recovers
	// from with one that lacks it. Snapshots still reach the live slot.
	// Loop-owned; set before the conversation's first write and cleared
	// once the replay's rows are resolved (conv.finishAgyNativeReplay).
	diskHold bool
	// batch holds every snapshot publication and write back while a
	// rejoin's fold changes many rows (beginBatch, endBatch): readers see
	// only the folded, retained roster, never an intermediate uncapped one.
	// Ring and evidence appends still go out as they happen. batchChanged
	// records that a held change needs the closing write, batchWake that a
	// held ring append owes file-only readers a wake after it. Loop-owned.
	batch, batchChanged, batchWake bool
	// streamPending tracks a file-only streaming delta skipped by throttling;
	// streamTimer schedules its trailing flush at the end of the throttle window
	// (loop-owned).
	streamPending bool
	streamTimer   *time.Timer
	// runningNativeAgents mirrors the count of running host-native subagent
	// rows (AgentKind == "") currently in st for lock-free reads off the
	// conversation loop.
	runningNativeAgents atomic.Int32
}

func (w *liveWriter) syncRunningNativeAgents() {
	if w == nil || w.st == nil {
		return
	}
	// It runs after every agent event, replays and spawn-row seeding
	// included: a whole Snapshot here (activity views, batch and model
	// copies) was the daemon's hottest allocation path.
	w.runningNativeAgents.Store(int32(w.st.RunningNativeAgents()))
}

func (w *liveWriter) hasRunningNativeAgents() bool {
	return w != nil && w.runningNativeAgents.Load() > 0
}

// beginBatch starts holding the writer's publications (batch).
func (w *liveWriter) beginBatch() {
	w.batch, w.batchChanged, w.batchWake = true, false, false
}

// endBatch ends a batch with one snapshot write of the state it left, when
// anything changed or force asks for it, then the ring wake a held append
// owed (as write orders them: snapshot first). It reports whether it wrote.
func (w *liveWriter) endBatch(force bool) bool {
	changed, wake := w.batchChanged, w.batchWake
	w.batch, w.batchChanged, w.batchWake = false, false, false
	if !changed && !force {
		return false
	}
	wrote := w.writeSnapshot()
	if changed && w.wake != nil && (wake || (w.currentSlot() == nil && wrote)) {
		w.wake()
	}
	return true
}

// restoredAgyNative is what a restored snapshot says of agy native rows: the
// rows it lists (any status), those it lists running (as listed), its write
// time, and the holder records it covers (covered, with holderID and
// coveredSeq; unset from a writer that predates them). readable is false
// when no snapshot of this session could be read. erased is set when the
// snapshot lacks coverage although a daemon that records it wrote this
// session before (wslive.SnapshotExtra.Coverage): an older writer replaced
// the file and dropped the rows it does not seed, so the file's absences
// say nothing of retention.
type restoredAgyNative struct {
	readable   bool
	updatedAt  int64
	listed     map[string]bool
	running    map[string]wslive.Agent
	covered    bool
	erased     bool
	holderID   string
	coveredSeq uint64
}

// evicted reports whether a row a replay rebuilt from records the previous
// daemon applied alone, first seen at holder record startSeq of holderID,
// was evicted by retention: the snapshot is readable and does not list it,
// and its start is one the snapshot covers. Without the snapshot's coverage
// (a writer that predates it) an unlisted row counts as evicted, unless an
// older writer replaced a file that had it (erased): that writer removes rows
// itself, so the row is rebuilt from the holder's retained records, which
// retention then bounds like any rebuilt roster. Coverage
// of another holder covers none of this one's records, a known empty
// coverage (seq 0) none of any, and a snapshot written with no holder
// (seq 0, no holder ID) none either.
func (r restoredAgyNative) evicted(id, holderID string, startSeq uint64) bool {
	if !r.readable || r.listed[id] {
		return false
	}
	if !r.covered {
		return !r.erased
	}
	return r.holderID != "" && r.holderID == holderID && startSeq <= r.coveredSeq
}

// restoredAgyNativeOf reads prev, a snapshot of session replyID.
func restoredAgyNativeOf(prev wslive.Snapshot, replyID string) restoredAgyNative {
	if prev.ReplyID != replyID {
		return restoredAgyNative{}
	}
	r := restoredAgyNative{readable: true, updatedAt: prev.UpdatedAt, listed: map[string]bool{}, running: map[string]wslive.Agent{}}
	if prev.HolderSeq != nil {
		r.covered, r.holderID, r.coveredSeq = true, prev.HolderID, *prev.HolderSeq
	}
	for _, a := range prev.Agents {
		if !strings.HasPrefix(a.ID, wslive.NativeAgyPrefix) {
			continue
		}
		r.listed[a.ID] = true
		if a.Status == wslive.StatusRunning {
			r.running[a.ID] = a
		}
	}
	return r
}

// takeRestored returns what the restored snapshot said, once: after the
// first replay ended, the writer's own state is the record a later one
// would rebuild against, readable and with nothing restored running.
func (w *liveWriter) takeRestored() restoredAgyNative {
	r := w.restored
	w.restored = restoredAgyNative{readable: true}
	return r
}

// apply applies ev and writes what it changed; it reports whether anything
// was written.
func (w *liveWriter) apply(ev wslive.Event) bool {
	return w.applyMode(ev, false)
}

// applyCoalesced publishes ev in RAM but leaves its recovery write to the
// immediately following TurnEnd snapshot.
func (w *liveWriter) applyCoalesced(ev wslive.Event) bool {
	return w.applyMode(ev, true)
}

// applyRAM applies ev and publishes it to the live slot alone, under the
// in-memory ownership fence (ownerRAM): no file is read or written. What it
// changed reaches disk with the next snapshot write.
func (w *liveWriter) applyRAM(ev wslive.Event) bool {
	// Process-local ordering precedes registration/generation/slot ownership.
	// Cover even RAM events: an unexpected ring-producing result is safe too.
	releaseOrder := wslive.LockRingOrder(wslive.RingDir(w.dir))
	defer releaseOrder()
	res, err := w.st.Apply(ev, w.now().UnixMilli())
	if err != nil {
		fmt.Fprintf(w.log, "agent %s: drop %s event: %v\n", w.st.ReplyID(), ev.Kind, err)
		return false
	}
	if ev.Kind == wslive.KindAgent {
		w.syncRunningNativeAgents()
	}
	if len(res.Ring) > 0 || len(res.Observed) > 0 || res.OutputRate != nil {
		// Not a RAM-only change after all: take the file-fenced path.
		return w.write(res, nil, ev.Kind, true)
	}
	if !res.Changed {
		return false
	}
	w.stateRev++
	if w.batch {
		w.batchChanged = true
		return true
	}
	slot := w.currentSlot()
	if slot == nil {
		return true
	}
	fence := w.ownerRAM
	if fence == nil {
		fence = w.owner
	}
	if fence != nil {
		release, ok := fence()
		if !ok {
			return true
		}
		defer release()
	}
	slot.Publish(w.st.Snapshot(w.now().UnixMilli()))
	return true
}

func (w *liveWriter) applyMode(ev wslive.Event, coalesceTurnEnd bool) bool {
	// Process-local ordering precedes registration/generation/slot ownership.
	// Cover even RAM events: an unexpected ring-producing result is safe too.
	releaseOrder := wslive.LockRingOrder(wslive.RingDir(w.dir))
	defer releaseOrder()
	var res wslive.Result
	var err error
	if ev.ReasoningSummary != nil || (ev.Kind == wslive.KindTurnEnd && w.st.Snapshot(w.now().UnixMilli()).Lead.ReasoningSummary != nil) {
		res, err = w.applySummary(ev)
	} else {
		res, err = w.st.Apply(ev, w.now().UnixMilli())
	}
	if err == nil && ev.Kind == wslive.KindAgent {
		w.syncRunningNativeAgents()
	}
	// A backend may attach a stable native identity to a finished reply.
	// Keep it in the existing ring source member, in the same write as the
	// text, so lost-holder-ring recovery can distinguish persisted output
	// from a genuinely missed reply without a second checkpoint file.
	if ev.Kind == wslive.KindReply && ev.Final && ev.Source != "" {
		for i := range res.Ring {
			if res.Ring[i].Kind == wslive.RingReply {
				res.Ring[i].Source = ev.Source
			}
		}
	}
	changed := w.writeWithStream(res, err, ev.Kind, coalesceTurnEnd, streamSnapshotEvent(ev))
	if w.owner != nil {
		w.retrySummaries()
	}
	return changed
}

func (w *liveWriter) clearReplayedCompaction() {
	if w.st.ClearReplayedCompaction(w.now().UnixMilli()) {
		w.stateRev++
	}
}

// applyQuiet applies a replayed event to the state alone: its ring entries
// were written under an earlier daemon, and the snapshot is written once
// the replay ends.
func (w *liveWriter) applyQuiet(ev wslive.Event) {
	res, err := w.st.Apply(ev, w.now().UnixMilli())
	if err == nil {
		if res.Changed {
			w.stateRev++
		}
		if ev.Kind == wslive.KindAgent {
			w.syncRunningNativeAgents()
		}
		w.writeObserved(res.Observed)
		w.holdOutputRate(res.OutputRate)
	}
}

// card applies a tracker card reference the lead showed, as apply does.
func (w *liveWriter) card(ref wslive.CardRef) bool {
	releaseOrder := wslive.LockRingOrder(wslive.RingDir(w.dir))
	defer releaseOrder()
	res, err := w.st.Card(ref, w.now().UnixMilli())
	return w.write(res, err, wslive.RingCard, false)
}

// ui applies a dashboard UI command the lead sent, as apply does.
func (w *liveWriter) ui(cmd wslive.UICommand) bool {
	releaseOrder := wslive.LockRingOrder(wslive.RingDir(w.dir))
	defer releaseOrder()
	res, err := w.st.UI(cmd, w.now().UnixMilli())
	return w.write(res, err, wslive.RingUI, false)
}

// notice writes a typed failure line, as apply does.
func (w *liveWriter) notice(n wslive.Notice) bool {
	releaseOrder := wslive.LockRingOrder(wslive.RingDir(w.dir))
	defer releaseOrder()
	res, err := w.st.Notice(n, w.now().UnixMilli())
	return w.write(res, err, wslive.RingNotice, false)
}

// setHost replaces the snapshot's host state and, unless quiet, writes the
// snapshot when it changed, which it reports.
func (w *liveWriter) setHost(h *wslive.Host, quiet bool) bool {
	if !w.st.SetHost(h) {
		return false
	}
	if w.stateRev != w.diskRev || !reflect.DeepEqual(diskHostCopy(h), w.lastDiskHost) {
		w.stateRev++
	}
	if !quiet {
		w.writeSnapshot()
	}
	return true
}

func diskHostCopy(h *wslive.Host) *wslive.Host {
	if h == nil {
		return nil
	}
	c := *h
	c.BgExecCount, c.BgExecSelf, c.BgExecDesc = 0, 0, 0
	if reflect.DeepEqual(c, wslive.Host{}) {
		return nil
	}
	return &c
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
