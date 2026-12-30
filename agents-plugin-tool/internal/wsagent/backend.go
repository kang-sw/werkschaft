package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsexec"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsredact"
)

// Backend starts one harness's headless process. A backend owns the
// harness's flags, its output parsing, and its init check; the runner owns
// the conversation around it (turns, held sends, the session directory).
type Backend interface {
	// Start launches a sustained process for one conversation. A non-empty
	// spec.SessionID resumes that backend session; empty starts a new one,
	// whose id arrives as an Event.SessionID.
	Start(ctx context.Context, spec StartSpec) (Process, error)
}

// registrationBackend is the built-in adapter's descriptor provider. Backends
// registered by a caller can still supply a BackendRegistration directly.
type registrationBackend interface {
	Backend
	registration() (string, BackendRegistration)
}

// StartSpec is what a backend launches a process from.
type StartSpec struct {
	// workerDirectTools is nil for legacy exposure; otherwise it is the direct discovery projection.
	workerDirectTools []string
	// prepareMode and prepareListingNarrowed come from the canonical MCP
	// projection captured before composing launch instructions.
	prepareMode            string
	prepareListingNarrowed bool
	// parentWorkflowMode is the record's trusted deny-only workflow
	// restriction for this launch: backends consult it where they project
	// approvals from the profile (Claude read-only rules, Codex child-safe
	// tools) so a fallback can never re-approve a hidden tool. The
	// profile's WSTools already carry the filtered list.
	parentWorkflowMode wsflowmode.ModeID
	lookPath           func(string) (string, error)
	binaryResolver     *wsexec.HarnessResolver
	ApprovalStrategy   ApprovalStrategy
	// HeldNativeAuto marks a holder reattach (ApprovalStrategy stays Manual)
	// whose record proves the held worker launched under native auto
	// (Record.heldNativeAuto). The Claude mapper then checks that process's
	// replayed and live init permission mode against native auto; every
	// other init check stays as for the spec.
	HeldNativeAuto bool
	// NativeAutoAllowedTools contains the authorized worker MCP catalog split.
	NativeAutoAllowedTools []string
	// DaemonVersion identifies the ws runtime on hosted lead and worker launches.
	DaemonVersion string
	// Root is the conversation's working root: the child's working
	// directory, and the root relative profile paths resolve against.
	Root string
	// Dir is the conversation's session directory, where a backend may keep
	// files it launches with (the composed instruction file is already
	// there).
	Dir     string
	Profile Profile
	// Model and Effort are the conversation's current values; empty leaves
	// the harness default.
	Model    string
	Effort   string
	Provider string
	// SessionID is the backend session to resume; empty starts a new one.
	SessionID string
	// Cwd is the child's working directory when it is not Root, and
	// SessionFile the session file a lead conversation runs on in place of
	// its own (Record.Cwd, Record.SessionFile).
	Cwd         string
	SessionFile string
	// Instructions is the composed instruction file to append to the
	// harness's own system prompt; empty appends none.
	Instructions      string
	instructionsBytes int
	onInjectedPrompt  func(int)
	// Ephemeral launches a lightweight non-persistent process without session
	// directory, holder, audit, or ws-MCP plumbing (for EphemeralPool).
	Ephemeral bool
	// A silent router worker keeps authenticated read-only MCP across
	// turns but shares the ephemeral process and native history lifetime.
	silentReport bool
	// WebResearchOnly restricts both persistent and ephemeral helpers to web tools.
	WebResearchOnly bool
	// SystemPrompt is inline system prompt text appended without writing a
	// file to disk (used by Ephemeral launches).
	SystemPrompt string
	// ephemeralStateDir isolates native harness state for Ephemeral launches
	// whose backend declares LifecyclePolicy.EphemeralIsolatedStateDir so the
	// user's home harness state directory is untouched.
	ephemeralStateDir string
	// The pool's absolute launch deadline applies only to the initial handshake.
	// The process itself may outlive both startup and the requesting caller.
	ephemeralStartupDeadline time.Time
	// ephemeralChildStarted records the actual exit barrier before Start
	// returns, including when a later handshake fails after launch. A bounded
	// Close alone cannot prove that the child has released its state.
	ephemeralChildStarted func(exited <-chan struct{})
	// WSMCP is the ws-mcp server to attach, carrying the profile's ws tool
	// allowlist even without a stdio command; nil when the profile allows no ws tool.
	WSMCP *MCPCommand
	// MCPSession, when set, attaches the ws-mcp over the daemon's HTTP
	// route (mcp_session.go) in place of WSMCP's command.
	MCPSession *MCPSession
	// Env is the environment the child starts from; the backend removes the
	// harness variables an inherited parent session leaves behind.
	Env []string
	// AccountSlotID is the harness account slot bound to this process launch
	// (empty normalizes to the implicit default slot). Additive T0 field.
	AccountSlotID string
	// AccountConfigDir is the resolved isolated config home for this launch
	// (e.g., CODEX_HOME or CLAUDE_CONFIG_DIR). Empty uses the harness's
	// inherited environment or default home. Additive T0 field.
	AccountConfigDir string
	// Lead is set for a lead conversation (Profile.Lead): user settings stay
	// active, while the daemon supplies its ws-mcp and workflow manual.
	Lead *LeadSpec
	// SessionState is set for an agent.spawn worker whose harness reports its
	// session state and native background tasks (Claude): the worker's turn
	// follows the harness's running/idle states and its background-task list
	// keeps it non-idle, as a lead's does. A backend without them ignores it.
	SessionState bool
	// Holder selects durable transport independently of lead privileges.
	Holder *holderChild
	// shardVersions and shardLog supply the runner's binary-version cache and
	// diagnostic log even for fresh launches without a holder (for example,
	// silent report workers or holderless direct workers).
	shardVersions *shardVersionCache
	shardLog      io.Writer
	// mcpConfigDir is the runner-scoped private directory for temporary
	// per-launch MCP config files, and mcpConfigInstance tags filenames with
	// the runner's instance nonce so startup orphan sweeps preserve active
	// launches from the current runner.
	mcpConfigDir      string
	mcpConfigInstance string
	// PermissionLevel is the explicit authority of this launch: a lead's
	// selection, or the level an agent.spawn child was spawned with. Empty
	// keeps legacy native settings. It does not grant tools; a backend reads
	// it only where it maps the level to its own per-run controls (Codex).
	PermissionLevel PermissionLevel
	// CapabilityGrants reads the worker's current daemon-enforced reach from
	// memory. A per-turn sandbox consumes it anew; nil grants no extra roots.
	CapabilityGrants func() wsfs.CapabilityGrants
	// RemoveSubagents removes the harness's native subagent tool from the
	// launch whatever the profile or the user's settings allow, so the
	// conversation delegates through agent.spawn (RemovesSubagents). A
	// backend whose harness has no such tool ignores it.
	RemoveSubagents bool
	// ExecCutover starts the process with its harness's native process tools
	// (shell, background shell, monitor) removed, the ws exec tools standing
	// in for them (exec_cutover.go). A backend without such tools ignores it.
	ExecCutover bool
	// FSCutover removes verified native file tools for this process start.
	// Its direct read projection is fixed by NativeReadsRemovedHolder.
	FSCutover bool
	// ScratchWrites snapshots the effective bound file-write surface at launch.
	ScratchWrites bool
	// RecoveredSteers are the unconsumed worker steers persisted before a
	// holder reattach. A backend may use them to map replayed acknowledgements
	// back to the runner without persisting backend request ids.
	RecoveredSteers         []string
	recoverExec             func(context.Context, string) (string, error)
	restoredUsage           *wslive.Usage
	closedTurnID            string
	compactState            func(time.Time) compactionState
	summarizeCompaction     compactionSummaryFunc
	priorSummary            func(context.Context) *wscompact.LeadSummary
	sessionSecret           string
	liveTokens              wsredact.LiveLookup
	modelContextWindow      func(string) int64
	normalizeWerkEffort     func(model, effort string) (string, bool)
	onWerkEffortUnsupported func(model, requested string, supported []string)
	omitWerkReasoning       bool
	// compactAdvisory and compactHard are a worker's compaction.worker_*
	// thresholds as loaded for this start (conv.loadCompaction). A backend
	// whose harness compacts by itself maps them to its own automatic
	// compaction (claudeAutoCompactEnv). Both are zero for a lead.
	compactAdvisory, compactHard wsconfig.Threshold
	// sessionConfig returns the conversation's layered config options,
	// optional session override reader, and session key for backends that
	// resolve per-turn config directly. Nil when the runner disables session
	// config lookup (for example, a private fixed-profile runner).
	sessionConfig func() (wsconfig.Options, wsconfig.SessionReader, string)
	// fsPipeEnabled is this launch's opt-in snapshot for native approvals.
	// MCP must independently resolve the live gate at invocation time.
	fsPipeEnabled bool

	// reattachedPromptAfter is the holder sequence before the worker's
	// outstanding daemon-sent prompt. Nil means there is no such prompt.
	reattachedPromptAfter *uint64
	reattachedPiCut       piReattachedCut
	// wsManagedCompaction selects the session-local Pi override before first input.
	wsManagedCompaction bool

	// audit is the session's audit capture tap (Options.AuditSink); nil
	// captures nothing.
	audit *auditTap
}

// LeadSpec is what a lead conversation's process starts with.
type LeadSpec struct {
	// NativeAutoAllowedTools names explicit Claude MCP rules, never a server-wide grant.
	NativeAutoAllowedTools []string
	// RigStudio isolates permission settings for the pack-scoped coauthor. Runtime only.
	RigStudio bool
	// DaemonVersion is the running daemon's version, not the plugin starter's.
	DaemonVersion string
	// PermissionMode is the native permission mode to launch a lead in.
	PermissionMode string
	// PluginIsolation is default (replace ws only) or isolated (bundled only).
	PluginIsolation string
	// PluginWarning records a launch warning on the session; empty clears it.
	PluginWarning func(string)
	// WSMCP resolves the bundled MCP launcher if Pi needs its bridge fallback.
	WSMCP func() (MCPCommand, error)
	// WSMCPErr is why WSMCP gave this start no command, which a Claude
	// lead's refusal names (claudeLeadMCPArgs).
	WSMCPErr error
	// PluginNote is the package fallback warning of the ws-mcp this start
	// resolved, which a Claude lead reports through PluginWarning.
	PluginNote string
	// Manual is the workflow manual the lead reads from its first turn
	// (Options.LeadManual), "" when there is none; Pi's bridge fallback
	// appends it, as the native extension it stands in for would.
	Manual func() string
	// Env is set on the child over the backend's own scrub: the
	// hosted-session variables.
	Env map[string]string
	// Spawned records a new process before Start returns, for a backend
	// whose start waits on its harness reaching ws-mcp (agy's session
	// request): ws-mcp confirms a hosted session by the registration's
	// host_pid, so the row must name the process first.
	Spawned func(holderID string, pid int)
	// PreferNativeSubagent reports whether the hosted lead's resolved
	// subagent policy keeps its native subagent tool active.
	PreferNativeSubagent bool
	// FrameTrace, when not empty, is the capture file of an opt-in HTTP/2
	// frame trace: agy starts with GODEBUG=http2debug=2 and its holder
	// keeps only filtered frame summaries of that stderr output there.
	FrameTrace string
}

// MCPCommand carries hosted MCP metadata and an optional stdio launch command.
// Empty Command and Args mean only HTTP or in-process attachment is available.
type MCPCommand struct {
	// PluginWarning is a runtime-only package fallback notice for this launch.
	PluginWarning string `json:"-"`
	// Plugin is the hosted bundle the launcher belongs to, when known.
	Plugin  string            `json:"-"`
	Command string            `json:"command"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
}

// Process is one running backend process. Its methods are safe to call from
// one goroutine at a time (the runner's conversation loop).
type Process interface {
	// Events delivers the process's output in order; it is closed after the
	// process exits.
	Events() <-chan Event
	// Send submits one user turn.
	Send(text string) error
	// Interrupt asks the running turn to stop; the turn still ends with a
	// TurnEnd event.
	Interrupt() error
	// SetModel and SetEffort change the value for the next turn in-stream;
	// ErrUnsupported makes the runner restart the process on the same
	// backend session instead.
	SetModel(model string) error
	SetEffort(effort string) error
	// Close ends the process: it closes the child's input, waits a grace
	// period, then terminates and finally kills it. On success the child
	// has exited and Events is closed. A shutdown timeout leaves the
	// stream open until the actual exit.
	Close() error
}

// approvalAnswerer is a Process that takes the answer to a tool permission
// prompt, and modeSetter one whose permission mode changes in-stream
// (ErrUnsupported when it cannot); a lead's claude process is both.
type approvalAnswerer interface {
	AnswerApproval(req ApprovalRequest, allow bool, message string) error
}

// errNoApprovalAnswer marks an AnswerApproval that wrote nothing because the
// process could not build the answer; any other error is a failed write.
var errNoApprovalAnswer = errors.New("no answer was written")

type modeSetter interface {
	SetPermissionMode(mode string) error
}

// mcpController is a Process whose harness reports its MCP servers'
// status and reconnects one in-stream; a lead's claude process is one.
type mcpController interface {
	MCPStatus() ([]MCPServer, error)
	ReconnectMCP(server string) error
}

// MCPServer is one MCP server of a harness and its connection status, in
// Claude Code's words (MCPConnected, MCPFailed, and others: pending,
// needs-auth, disabled).
type MCPServer struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

// MCP server statuses the runner acts on.
const (
	MCPConnected = "connected"
	MCPFailed    = "failed"
)

// steerer is a Process that takes a user message while its turn runs: the
// harness works it in at its next step, inside the same turn.
type steerer interface {
	Steer(text string) error
}

// reportSteerer is a steerer that can take a child's report into its
// running turn (children.go): its events answer each steer (SteerAnswer)
// and tell which user messages its run took (UserTaken), and ClearSteered
// drops the steered messages it queued and no run took, so such a report
// is sent once as a turn instead.
type reportSteerer interface {
	steerer
	ClearSteered() error
}

// commandRunner is a Process that runs a dashboard slash command through a
// mapping of its own (pi's /compact is its compact command); any other
// Process gets the command's bare typed line as a turn.
type commandRunner interface {
	RunCommand(cmd wsinbox.Command) error
}

// turnProber is a Process whose harness answers whether a turn runs (a
// lead's pi process: its get_state). A rejoin whose replay cannot tell asks
// it rather than wait for a turn end an idle harness never sends.
type turnProber interface {
	TurnRunning() (bool, error)
}

// recoveryStreamSettlementOwner is an internal marker for harnesses whose
// turn probe also maps a FIFO recovery response. Their mapped stream, rather
// than the probe callback, owns idle settlement ordering.
type recoveryStreamSettlementOwner interface {
	recoveryStreamOwnsSettlement() bool
}

// turnStartDependent marks a harness whose mapper drops a turn's items unless
// it saw that turn start. A steer can promote a running internal turn after
// its start, so losing records before the boundary can still lose the reply.
type turnStartDependent interface {
	replayNeedsTurnStart()
}

// workerRecoverer reconciles a worker's saved messages after a replay gap.
// This is separate from turnProber: knowing a harness is idle alone cannot
// recover a child's final reply or which steered messages it took. A Codex
// worker has none: its saved turn arrives on the mapped stream, which alone
// settles it (codexTurnRead).
type workerRecoverer interface {
	turnProber
	recoveryReply(startedAt int64) (message, turnErr string, taken []string, err error)
}

// conversationResetter is a Process that clears its conversation context
// in-stream between turns (for EphemeralPool warm reuse). ErrUnsupported
// tells the pool to close and restart the slot instead.
type conversationResetter interface {
	Reset(ctx context.Context) error
}

// processControls is the runner's control boundary for one launched process.
// Nil optional controls are unavailable; required Process controls still
// decide support from their arguments (notably Pi model/effort changes).
// It owns no input queue or event reader: delivery stays in the conv loop.
type processControls struct {
	Process
	approval approvalAnswerer
	mode     modeSetter
	mcp      mcpController
	steer    steerer
	reports  reportSteerer
	// queuedSteers survives a turn abort. Leads can also have a queue
	// even when the steer call itself confirms submission.
	queuedSteers reportSteerer
	commands     commandRunner
	turns        turnProber
	recovery     workerRecoverer
	reset        conversationResetter
	// replacesTurn marks a steer that ends the running turn and starts
	// another (agy's replacement prompt) rather than joining it: a tool
	// call in flight loses its turn to it.
	replacesTurn bool
	// confirmSteer marks a steer transport whose writes do not confirm
	// delivery immediately: the harness confirms acceptance or refusal later
	// through SteerAnswer / UserTaken (e.g. ACP session/prompt).
	confirmSteer bool
}

// steerTransport selects the write handle and whether to journal a steer
// until the harness acknowledges it. Workers prefer their report handle.
// A plain stdin write has no acceptance event and must never be replayed
// after it succeeds.
func (c processControls) steerTransport(lead bool) (st steerer, confirmed bool) {
	if !lead && c.reports != nil {
		return c.reports, true
	}
	return c.steer, lead && c.confirmSteer
}

// turnReplacingSteerer is the optional-interface form of
// processControls.replacesTurn, for a Process with no control provider.
type turnReplacingSteerer interface {
	SteerReplacesTurn() bool
}

// confirmedSteerer is the optional-interface form of
// processControls.confirmSteer, for a Process with no control provider.
type confirmedSteerer interface {
	SteerConfirmed() bool
}

// processControlProvider narrows a method set when support depends on how
// the process was launched, rather than just which methods its type has.
type processControlProvider interface {
	processControls() processControls
}

func controlsFor(proc Process) processControls {
	if provider, ok := proc.(processControlProvider); ok {
		return provider.processControls()
	}
	// Optional interfaces remain the extension point for other Process
	// implementations, including isolated test processes.
	c := processControls{Process: proc}
	c.approval, _ = proc.(approvalAnswerer)
	c.mode, _ = proc.(modeSetter)
	c.mcp, _ = proc.(mcpController)
	c.steer, _ = proc.(steerer)
	c.reports, _ = proc.(reportSteerer)
	c.queuedSteers = c.reports
	c.commands, _ = proc.(commandRunner)
	c.turns, _ = proc.(turnProber)
	c.recovery, _ = proc.(workerRecoverer)
	c.reset, _ = proc.(conversationResetter)
	if r, ok := proc.(turnReplacingSteerer); ok {
		c.replacesTurn = r.SteerReplacesTurn()
	}
	if cs, ok := proc.(confirmedSteerer); ok {
		c.confirmSteer = cs.SteerConfirmed()
	}
	return c
}

func (c processControls) resetConversation(ctx context.Context) error {
	if c.reset == nil {
		return ErrUnsupported
	}
	return c.reset.Reset(ctx)
}

func (c processControls) runCommand(cmd wsinbox.Command) error {
	if c.commands != nil {
		return c.commands.RunCommand(cmd)
	}
	return c.Send(cmd.Line())
}

func (c processControls) setPermissionMode(mode string) error {
	if c.mode == nil {
		return ErrUnsupported
	}
	return c.mode.SetPermissionMode(mode)
}

// ErrUnsupported is a Process's answer to a control it has no in-stream
// form of.
var ErrUnsupported = errors.New("not supported in-stream")

// injectedPromptSizer returns a byte count, or -1 when an attached process
// has no launch measurement; zero is a measured empty prompt.
type injectedPromptSizer interface {
	injectedPromptBytes() int
}

func reportInjectedPrompt(spec StartSpec, n int) {
	if spec.onInjectedPrompt != nil {
		spec.onInjectedPrompt(n)
	}
}

// ApprovalRequest is a tool permission prompt a lead's harness waits on
// (claude's can_use_tool control request). Field names are the record's
// on-disk format and the route's answer.
type ApprovalRequest struct {
	DecisionReasonType string `json:"decision_reason_type,omitempty"`
	DecisionReason     string `json:"decision_reason,omitempty"`
	// ID is the harness's request id: what an answer names.
	ID   string `json:"id"`
	Tool string `json:"tool"`
	// Kind is the harness-reported tool category when present (e.g. ACP
	// toolCall.kind such as "edit", "read", "execute"); additive and optional.
	Kind string `json:"kind,omitempty"`
	// Input is the tool call's input as the harness sent it; an allow hands
	// it back unchanged.
	Input       json.RawMessage `json:"input,omitempty"`
	Description string          `json:"description,omitempty"`
	// ToolUseID is the tool call the prompt is for; its tool result settles
	// the prompt when the answer itself was not seen (a replay).
	ToolUseID string `json:"tool_use_id,omitempty"`
	// AgentID names the subagent whose tool call asks; empty is the lead.
	AgentID   string `json:"agent_id,omitempty"`
	StartedAt int64  `json:"started_at,omitempty"`
	// DeadlineAt is the server deadline in Unix milliseconds, like StartedAt.
	DeadlineAt     int64          `json:"deadline_at,omitempty"`
	EscalationKind EscalationKind `json:"escalation_kind,omitempty"`
	SourceConvID   string         `json:"source_conv_id,omitempty"`
	SourceLabel    string         `json:"source_label,omitempty"`
	Nonce          string         `json:"nonce,omitempty"`
}

// Harness states (Event.HarnessState), under the names Claude Code's
// session_state_changed line gives them: a turn runs, the harness waits on
// the user's answer to a prompt, or it waits for input.
const (
	HarnessRunning = "running"
	HarnessWaiting = "requires_action"
	HarnessIdle    = "idle"
)

// A steerIdentity correlates an accepted echo with the exact text sent to
// the backend. When present it is authoritative, since different inputs
// can have the same redacted echo.
type steerIdentity interface {
	matches(text string) bool
}

// Event is one item of a process's output. Metadata such as Seq, Replay,
// ToolBoundary, and FinalUsage accompanies the event it describes.
type Event struct {
	degeneration *degenerationTrip
	// piSelectionChanged invalidates the live session projection only.
	piSelectionChanged bool
	// piEffortFailure rides only on a TurnEnd whose newest terminal
	// assistant message_end carried authoritative HTTP 400 effort-rejection
	// evidence (see pirpc_effort_evidence.go). Runner interceptors must
	// consume it before publishing the failure; it is never set for replay,
	// degeneration, abort, or any turn with emitted output/tool activity.
	piEffortFailure *piEffortFailure
	// piSideEffects reports whether the logical pi agent run behind a
	// TurnEnd emitted any output, thinking, tool call, or other activity
	// (including across SDK auto-retries). It stays true even when
	// piEffortFailure is nil, so fallback interception can veto checkpoint
	// restoration after externally visible effects.
	piSideEffects    bool
	piPolicyReply    *pirpcEnvelope
	PermissionDenial *wslive.PermissionDenial
	// ToolBoundary accompanies the final result of a tool batch. Forced
	// batch closures at turn end are displayed but carry no boundary.
	ToolBoundary bool
	// GenuineActivity marks a verified non-alerted model reply or tool
	// completion from the harness (never speculative partials, alerts,
	// synthetic lines, local commands, or TurnStart/ModelContent), clearing
	// a stale NoticeLogin failure once the session resumes real work.
	GenuineActivity bool
	boundary        compactBoundaryStamp
	boundaryGate    *compactBoundaryGate
	toolStarted     bool
	turnEnding      bool
	// Seq is the holder record sequence of the line the event came from;
	// 0 for the daemon's own child. Replay marks a line the runner already
	// applied under an earlier daemon: it rebuilds state and writes
	// nothing. LineEnd (no other part) follows a holder line's last event.
	Seq     uint64
	Replay  bool
	LineEnd bool
	// ReplayDone (no other part but ReplayLost): every record the holder
	// held when the daemon attached again has been delivered. ReplayLost
	// marks a replay whose ring has dropped records (its first is past 1),
	// so the turn state it rebuilds may miss a turn boundary.
	ReplayDone bool
	ReplayLost bool
	// ReplayGap (no other part): records left the holder's ring before
	// they reached this daemon, at this point of the stream.
	ReplayGap bool
	// lossBeforeTurn accompanies ReplayLost or ReplayGap when every lost
	// record precedes the open worker turn. False makes no such claim. The
	// loss itself is still reported: mappers and summaries depend on it.
	lossBeforeTurn bool
	// TurnStart: the harness began a turn. A lead's backend sends it for
	// every turn, since a turn may start with no send (a background task's
	// completion, a compaction, a pushed batch); the runner starts one
	// unless its own send already did.
	TurnStart bool
	// TurnStartCompact marks a TurnStart emitted by a harness-originated
	// compaction status before CompactStart arrives, so turn-start hooks
	// recognize the turn as internal compaction.
	TurnStartCompact bool
	// TurnID correlates a durable boundary or reply to its admitted input.
	TurnID string
	// codexTurnID is the Codex turn a TurnStart began or a UserTaken belongs
	// to. It is separate from TurnID, which filters events against a durable
	// turn.
	codexTurnID string
	// codexRead is the answer to a worker's read of its open Codex turn. It
	// comes alone first. A finished turn's TurnEnd then carries it again.
	codexRead *codexTurnRead
	// Approval is a tool permission prompt now waiting; ApprovalDone names
	// one (by request id) that is settled: withdrawn by the harness, or its
	// tool call returned.
	Approval     *ApprovalRequest
	ApprovalDone string
	// UnrequestedCommand names (by tool call id) a native process tool call
	// whose execution the stream shows with no permission request for it.
	UnrequestedCommand string
	// UnrequestedSubagent names (by tool call id) a native subagent tool call
	// observed in a cutover session whose policy does not prefer native
	// subagents.
	UnrequestedSubagent string
	// PermissionMode is the permission mode the harness reports it runs in.
	PermissionMode string
	// ReportedModel is the current model id an ACP agent reports for its
	// session (session/new models or the model config option). It is display
	// metadata for the live host state only: it never becomes an observed
	// model and never re-attributes token usage or pricing.
	ReportedModel string
	// HarnessState is the state the harness reports it moved to
	// (HarnessRunning, HarnessWaiting, HarnessIdle).
	HarnessState string
	// Notice is a line for the daemon's log: something the harness did
	// that the conversation does not show.
	Notice string
	// CommandError reports a refused command without settling the active
	// run. It updates State.Error, not the conversation or typed failure.
	CommandError string
	// A compaction control can settle without a model turn of its own.
	compactCommandDone bool
	// BackgroundTasks is the harness's aggregate background task count. A
	// whole-list update also replaces the optional split counts: nil means
	// the stream could not classify every task. The aggregate still includes
	// background subagents and gates idle stop and recovery.
	BackgroundTasks *int
	Background      *int
	Monitors        *int
	// Alert is a typed failure the harness reported for the lead's request
	// (a login needed, a model unavailable, a usage limit): a conversation
	// line, and the session's failure state until a turn succeeds.
	Alert *wslive.Notice
	// AlertManualOnly marks a usage-limit alert (such as a provider plan pause)
	// that must not auto-schedule continuation under agent.quota_continuation=auto;
	// an explicit manual UI reservation can still schedule a probe.
	AlertManualOnly bool
	// Retry is an API request retry the harness started; RetryEnd that the
	// retrying is over (a response came, or the turn ended).
	Retry    *wslive.Retry
	RetryEnd bool
	// Harness is the catalog report of a process's start: its harness
	// version and the items its init shape demotes (catalog.go).
	Harness *HarnessReport
	// MCPServers is the MCP server list the harness reported with each
	// server's status (an init line).
	MCPServers []MCPServer
	// MCPCheck: something on the stream suggests an MCP server broke (a
	// failed MCP tool call, the lead asking for a reconnect), so the runner
	// asks the harness for its servers' status.
	MCPCheck bool
	// MCPRefresh targets a server whose tool table must be refreshed even
	// when the transport still reports connected. Internal stream intent only.
	MCPRefresh string
	// MCPFailedServer names the MCP server whose tool invocation returned an
	// error result (riding on an MCPCheck event). Used to detect ws tool loss
	// during turns that span a daemon rejoin without widening ordinary
	// non-rejoin tool errors. Internal stream intent only.
	MCPFailedServer string
	// MCPToolsAvailable reports a successful tool invocation, independently
	// of transport status, to release the tool-table restart bound.
	MCPToolsAvailable string
	// MCPToolsMissing names a server whose expected tools a live (non-replay)
	// init omitted while the same init reported it connected; it rides on an
	// MCPCheck event. Internal stream intent only.
	MCPToolsMissing string
	// MCPInitToolsPresent names a server whose tools a live init listed. It
	// clears only init-evicted tracking; unlike MCPToolsAvailable it never
	// releases the tool-table restart bound, since a listed tool can still
	// answer "No such tool available".
	MCPInitToolsPresent string

	// Live is a content event for the conversation's wslive state: a reply,
	// the lead's tool batches, or usage figures. The runner applies turn
	// boundaries and user messages itself; a backend never sends
	// turn_start, turn_end, user, or reset.
	Live *wslive.Event
	// TokenUsages carries normalized per-model token deltas emitted during this
	// stream event (live non-replay delivery triggers Options.OnTokenUsage).
	TokenUsages []TokenUsageDelta
	// An ephemeral ACP prompt has one terminal usage report. Keep its
	// optional split separate from the deltas used for metering.
	acpOutput *acpOutputBreakdown
	// LiveCoalescesTurnEnd marks a live status immediately followed by this
	// mapper's TurnEnd. File-only recovery can persist both in one snapshot.
	LiveCoalescesTurnEnd bool
	// FinalUsage is a settled model run's status. It can trigger idle
	// compaction, since the caller may still be processing its turn end.
	FinalUsage bool
	// ReasoningSummary is a validated lead-only widget projection, never an
	// extension-supplied lifecycle/usage/key command.
	ReasoningSummary *wslive.ReasoningSummary
	// Card is a tracker card the lead showed: a successful tracker.show call
	// of the attached ws-mcp whose result opens with its card line.
	Card *wslive.CardRef
	// UI is a dashboard UI command the lead sent: a successful tracker.ui
	// call of the attached ws-mcp whose result opens with its ui line.
	UI *wslive.UICommand
	// TrackerWrite: a successful tracker.update call of the attached ws-mcp
	// (TrackerWriteTool) returned, so a tracker store may have changed.
	TrackerWrite bool
	// SessionID is the backend session id, once known; the runner persists
	// it for resume.
	SessionID string
	// TurnEnd ends the running turn; TurnError describes a turn that ended
	// in an error (a refusal, an interrupt). ModelFailure (with TurnEnd) carries
	// an in-band API/stream failure that remained at the reply tail through the
	// end. ModelFailureUpdate is an internal-only change to that terminal-tail
	// candidate; an empty value clears a candidate after later model output.
	TurnEnd            bool
	TurnError          string
	TurnErrorVal       error
	TurnReason         string
	ModelFailure       string
	ModelFailureUpdate *string
	// ModelActivity is an internal-only signal that a raw stream update arrived
	// during a turn, carrying the count of currently pending tool calls
	// (including daemon commands) so the model-wait watchdog can reset or pause.
	ModelActivity *int
	// ModelContent marks a ModelActivity update that carried model content
	// (agent text, thought, or plan): the current model request has a
	// response, so it is not a headerless stall.
	ModelContent bool
	// acpReplay carries the mapper's in-memory observation at ReplayDone.
	acpReplay *acpReplayObservation
	// CompactRequested (with TurnEnd): the ending turn carried a successful
	// harness compaction lever call. The runner holds queued
	// input until that compaction starts (leverHoldCap at most), so the
	// compaction runs before the next turn.
	CompactRequested bool
	// Fatal ends the process with an error the conversation reports, such as
	// a failed init check; the process exits after it.
	Fatal error
	// SteerAnswer is a non-lead process's answer to its next unanswered
	// steer command (a child's report, children.go), in the order they
	// were written; UserTaken is the text of a user message its run took
	// (a prompt, or a steered message it worked in).
	SteerAnswer    *SteerAnswer
	UserTaken      string
	userTakenID    steerIdentity // nil keeps exact UserTaken text matching
	userItemID     string        // the UserTaken message's Codex item id
	durableSteerID string
	// answeredSteers identifies durable receipts included in this model request.
	answeredSteers    []string
	compactSteerReply *compactSteerReply
}

// TokenUsageDelta carries one normalized per-turn or per-message token usage
// delta from any harness. Input is always raw non-cached input tokens (>= 0).
type TokenUsageDelta struct {
	// OpenRouterFingerprint is SHA-256 hex from credential use. Empty means unattributed.
	OpenRouterFingerprint string `json:"-"`

	Werk        *wsmeta.WerkUsageDetail
	Provider    string
	EventKind   string
	Cost        wsmeta.ReportedCost
	ProjectRoot string
	At          time.Time
	Harness     string
	AccountKey  string
	Model       string
	Input       int64
	Output      int64
	CacheRead   int64
	CacheWrite  int64

	// SourceEventTokenUsage is the resolved registration policy for this
	// delivery. The runner and ephemeral pool overwrite it from registration
	// before forwarding; a mapper never decides the dashboard admission path.
	SourceEventTokenUsage bool

	// Session identity, filled by the runner at live emission (conv.emitTokenUsages);
	// empty for deltas that never pass through a runner conversation.
	// EventID is the replay-stable source identity. Pi hashes its event kind,
	// provider, and responseId (or SDK wsUsageID), falling back to
	// "<replyID>:<holderID>:<seq>:<index>" for seq > 0 and staying empty for an
	// unstamped seq-0 legacy replay. Other harnesses use
	// "<replyID>:<holderID>:<seq>:<index>" for Seq > 0, else
	// "<replyID>:d:<atMs>:<process-local counter>".
	EventID     string
	ReplyID     string // conversation that consumed the tokens
	RootReplyID string // top-level ancestor of ReplyID (ReplyID itself when top-level)
	AgentID     string // agent identity within ReplyID; equals ReplyID for runner conversations
	ParentID    string // direct parent reply ID; empty for top-level
}

func normalizeTokenUsageDelta(d TokenUsageDelta) (TokenUsageDelta, bool) {
	if d.Input < 0 {
		d.Input = 0
	}
	if d.Output < 0 {
		d.Output = 0
	}
	if d.CacheRead < 0 {
		d.CacheRead = 0
	}
	if d.CacheWrite < 0 {
		d.CacheWrite = 0
	}
	d.Provider = strings.TrimSpace(d.Provider)
	d.EventKind = strings.TrimSpace(d.EventKind)
	d.Harness = strings.TrimSpace(d.Harness)
	d.AccountKey = strings.TrimSpace(d.AccountKey)
	d.Model = strings.TrimSpace(d.Model)
	d.EventID = strings.TrimSpace(d.EventID)
	d.ReplyID = strings.TrimSpace(d.ReplyID)
	d.RootReplyID = strings.TrimSpace(d.RootReplyID)
	d.AgentID = strings.TrimSpace(d.AgentID)
	d.ParentID = strings.TrimSpace(d.ParentID)
	if d.Input == 0 && d.Output == 0 && d.CacheRead == 0 && d.CacheWrite == 0 && !hasReportedCost(d.Cost) {
		return TokenUsageDelta{}, false
	}
	return d, true
}

// hasReportedCost distinguishes a cost-bearing observation (including an
// explicit zero total) from one that reported no cost fields at all.
func hasReportedCost(c wsmeta.ReportedCost) bool {
	return c.Total != nil || c.Input != nil || c.Output != nil || c.CacheRead != nil ||
		c.CacheWrite != nil || c.TotalFromProvider != nil
}

// SteerAnswer is how the harness answered a steer command: Refusal is
// empty when it queued or accepted the message for its run. Text, when set,
// identifies the exact steered prompt text (for harnesses such as ACP that
// correlate answers by prompt identity rather than strict FIFO order).
type SteerAnswer struct {
	Refusal string
	Text    string
	// request is the id of the Codex request this answers.
	request string
}

// compactSteerReply acknowledges guidance without accounting for a report.
type compactSteerReply struct {
	id, refusal string
}

// harnessEnv returns env without the variables a parent harness session
// leaves behind for its own children (session ids, sockets, plugin
// directories), keeping the user's configuration and credentials: a name
// with one of dropPrefixes is dropped unless keep lists it.
func harnessEnv(env []string, dropPrefixes []string, keep map[string]bool, set map[string]string) []string {
	out := make([]string, 0, len(env)+len(set))
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if _, override := set[name]; override {
			continue
		}
		drop := false
		for _, prefix := range dropPrefixes {
			if strings.HasPrefix(name, prefix) && !keep[name] {
				drop = true
				break
			}
		}
		if !drop {
			out = append(out, kv)
		}
	}
	for name, value := range set {
		out = append(out, name+"="+value)
	}
	return out
}

// closeGrace is how long Close waits for the child to exit on its own after
// its input closes, and then after SIGTERM, before it kills it.
var closeGrace = 3 * time.Second

// stopChild gives the harness one grace period each for EOF, SIGTERM
// and forced termination. A blocked write can hold Close on the input
// pipe, so start the grace period without waiting for Close to return.
// Only the process waiter may publish exit, even after the final timeout.
func stopChild(cmd *exec.Cmd, closeInput func() error, exited <-chan struct{}, kill func()) {
	go func() { _ = closeInput() }()
	wait := func() bool {
		timer := time.NewTimer(closeGrace)
		defer timer.Stop()
		select {
		case <-exited:
			return true
		case <-timer.C:
			return false
		}
	}
	if wait() {
		return
	}
	if cmd.Process != nil {
		_ = cmd.Process.Signal(syscall.SIGTERM)
	}
	if wait() {
		return
	}
	kill()
	wait()
}

// lookPath resolves a harness command; a test replaces it.
var lookPath = exec.LookPath

// hostWindows gates the cmd-shim unwrap in harnessCommand; a test
// replaces it.
var hostWindows = runtime.GOOS == "windows"

// harnessCommand resolves the program and leading arguments a harness
// start runs: command when set, else name from PATH. On Windows an npm
// cmd-shim (.cmd/.bat) is unwrapped to node and its script, or to the
// native exe it runs, because Windows runs a .cmd through cmd.exe: the
// started PID would be cmd.exe's, not the harness's, and a hosted session's
// host PID must be the harness process itself (ws-mcp and the Pi extension
// compare it with their own parent / own PID). A shim it will not unwrap is
// refused with a remedy for name. Elsewhere a set command passes through
// untouched.
func harnessCommand(command, name string) (string, []string, error) {
	return harnessCommandFor(command, name, nil, nil)
}

func harnessCommandFor(command, name string, lookup func(string) (string, error), resolver *wsexec.HarnessResolver) (string, []string, error) {
	if lookup == nil {
		lookup = lookPath
	}
	if command == "" || hostWindows {
		if command == "" {
			command = name
		}
		path, err := lookup(command)
		if err != nil {
			return "", nil, err
		}
		command = path
	}
	if !hostWindows {
		return command, nil, nil
	}
	switch strings.ToLower(filepath.Ext(command)) {
	case ".cmd", ".bat":
	default:
		return command, nil, nil
	}
	text, err := os.ReadFile(command)
	if err != nil {
		return "", nil, fmt.Errorf("read %s: %w", command, err)
	}
	prog, pre, err := cmdShimArgvFor(command, string(text), fileExists, resolver)
	if errors.Is(err, errShimRefused) {
		return "", nil, fmt.Errorf("%w; %s", err, shimRemedy(command, name))
	}
	return prog, pre, err
}

// shimRemedy tells the user how to get a refused shim out of the way of
// harness name.
func shimRemedy(shim, name string) string {
	// Retained name check: the remedy keys on the program the shim wraps
	// (claude.exe), an executable name, not a backend (TestHarnessCommandRefusalNamesARemedy).
	if name == "claude" {
		return fmt.Sprintf(`install Claude Code's native build, or put the directory holding the native claude.exe (for example %%USERPROFILE%%\.local\bin) ahead of %s on PATH`, filepath.Dir(shim))
	}
	return fmt.Sprintf("install %s's native build, or put the directory holding its real executable ahead of %s on PATH", name, filepath.Dir(shim))
}

// fileExists reports whether path names an existing file.
func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// cmdShimLine is the launch line of an npm cmd-shim (npm's cmd-shim
// generator): `"%_prog%"  "%dp0%\<script>" %*`, the script relative to the
// shim's directory.
var cmdShimLine = regexp.MustCompile(`(?m)"%_prog%"\s+"%dp0%\\([^"]+)"\s+%\*\s*$`)

// cmdShimNode is the shim's node fallback, which names node as the program;
// a shim for another interpreter does not have it.
var cmdShimNode = regexp.MustCompile(`(?m)^\s*SET "_prog=node"\s*$`)

// cmdShimExe is the launch line of an npm cmd-shim for a native binary
// (e.g. @anthropic-ai/claude-code): `"%dp0%\<path>.exe"   %*`, the exe
// relative to the shim's directory and run with no leading arguments.
var cmdShimExe = regexp.MustCompile(`(?m)^[ \t]*"%dp0%\\([^"]+\.(?i:exe))"[ \t]+%\*[ \t]*\r?$`)

// errShimRefused marks a .cmd/.bat that cmdShimArgv will not unwrap.
var errShimRefused = errors.New("a .cmd would run under cmd.exe, whose PID is not the harness's")

// cmdShimArgv unwraps the npm cmd-shim at shim, whose content is text, to
// the program and leading arguments it runs. A node shim runs node.exe
// beside the shim when exists says it is there, else node from PATH, then
// the script; a native-binary shim runs its exe, which exists must find.
// Any other .cmd is refused (errShimRefused) rather than run through
// cmd.exe.
func cmdShimArgv(shim, text string, exists func(string) bool) (string, []string, error) {
	return cmdShimArgvFor(shim, text, exists, nil)
}

func cmdShimArgvFor(shim, text string, exists func(string) bool, resolver *wsexec.HarnessResolver) (string, []string, error) {
	dir := filepath.Dir(shim)
	m := cmdShimLine.FindStringSubmatch(text)
	if m == nil || !cmdShimNode.MatchString(text) {
		e := cmdShimExe.FindStringSubmatch(text)
		if e == nil {
			return "", nil, fmt.Errorf("%s is not an npm cmd-shim that can be started directly; %w", shim, errShimRefused)
		}
		rel := strings.ReplaceAll(e[1], `\`, "/")
		if strings.HasPrefix(rel, "/") || strings.Contains(rel, ":") || slices.Contains(strings.Split(rel, "/"), "..") {
			return "", nil, fmt.Errorf("%s runs %s, which is not inside the shim's directory; %w", shim, e[1], errShimRefused)
		}
		exe := filepath.Join(dir, filepath.FromSlash(rel))
		if !exists(exe) {
			return "", nil, fmt.Errorf("%s runs %s, which does not exist; %w", shim, exe, errShimRefused)
		}
		return exe, nil, nil
	}
	// %dp0% ends in a separator and the shim adds another; Join cleans both.
	script := filepath.Join(dir, filepath.FromSlash(strings.ReplaceAll(m[1], `\`, "/")))
	node := filepath.Join(dir, "node.exe")
	if !exists(node) {
		resolved, err := harnessResolverFor(resolver).ResolveNode(nil)
		path := resolved.Path
		if err != nil {
			return "", nil, fmt.Errorf("%s runs node, which is not beside it or on PATH: %w", shim, err)
		}
		node = path
	}
	return node, []string{script}, nil
}

// environ is the environment a child starts from; a test replaces it.
var environ = os.Environ

// workDir is the child's working directory.
func (s StartSpec) workDir() string {
	if s.Cwd != "" {
		return s.Cwd
	}
	return s.Root
}
