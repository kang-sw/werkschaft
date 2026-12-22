package wsagent

import (
	"container/list"
	"context"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wsawake"
	"github.com/kang-sw/devenv/internal/wscomputeruse"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsexec"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wspiruntime"
)

// KeyStore mints and keeps the ws session key of each conversation. The
// daemon command supplies ws-mcp's key store, which this package cannot
// import.
type KeyStore interface {
	// Mint creates a new key rooted at root.
	Mint(root string) (string, error)
	// Ensure keeps key usable for root: it refreshes the key's record, or
	// writes it again when the key store pruned it.
	Ensure(root, key string) error
}

// ChildKeyStore is a KeyStore that can mint a spawned child's key so the key
// inherits its spawner's session-scope config (review_phase, the sage knobs).
// The runner uses it when the spawning caller supplies its ws key
// (AgentCaller.PolicyKey) and falls back to Mint otherwise.
type ChildKeyStore interface {
	MintChild(root, parentKey string) (string, error)
}

// PlaybookChildKeyStore mints the launch credential with the eligible playbook role.
type PlaybookChildKeyStore interface {
	MintPlaybookChild(root, parentKey, role string) (string, PlaybookCredential, error)
	EnsurePlaybookChild(root, key string, credential PlaybookCredential) error
}

// LeadKeyStore mints and keeps the lead ws session key of each hosted lead
// session (Profile.Lead); ws-mcp's key store implements it.
type LeadKeyStore interface {
	// LeadRoot is root's canonical setup root, where a lead key lives: its
	// git root, or a plain folder's canonical path when Git explicitly
	// reports no repository; any other Git failure is an error.
	LeadRoot(root string) (string, error)
	// MintLead creates a parent-less lead key at root's canonical setup root.
	MintLead(root string) (string, error)
	// EnsureLead keeps the lead key usable for its canonical root, as
	// KeyStore.Ensure does for a conversation key.
	EnsureLead(canonical, key string) error
	// LeadSession finds the lead key behind a registered session (the
	// parent-less lead key rooted at root whose reply-id is replyID) with
	// the harness conversation its last login reported, so the daemon can
	// take the session over under the same key. ok is false when no such
	// key is left.
	LeadSession(root, replyID string) (session LeadSession, ok bool)
}

// CompanionLeadKeyStore is an optional LeadKeyStore extension implemented by
// ws-mcp's AgentKeyStore to mint and maintain companion-scoped lead keys
// ("companion-body" or "companion-work") without requiring a git worktree root.
type CompanionLeadKeyStore interface {
	MintCompanionLead(root, role string) (string, error)
	EnsureCompanionLead(canonical, key, role string) error
}

// Optional per-launch cwd mint extensions. A store implementing one records
// the launch working directory cwd on the new (or restored) key alongside
// its root, so a later (root, cwd) projection can tell a split session
// from a same-root one. cwd is empty when the launch shape carries none:
// unknown stays unknown, and no binding is synthesized for a launch whose
// working directory is its root by construction. Stores that do not
// implement these keep the plain Mint/Ensure behavior above; the runner
// prefers the WithCwd form only when the store offers it, per launch,
// without mutating any shared store state.
type MintCwdKeyStore interface {
	MintWithCwd(root, cwd string) (string, error)
	EnsureWithCwd(root, key, cwd string) error
}

// ChildMintCwdKeyStore is the MintCwd extension of ChildKeyStore.
type ChildMintCwdKeyStore interface {
	MintChildWithCwd(root, parentKey, cwd string) (string, error)
}

// PlaybookMintCwdKeyStore is the MintCwd extension of PlaybookChildKeyStore,
// including the private whiteboard-executor sidecar mint.
type PlaybookMintCwdKeyStore interface {
	MintPlaybookChildWithCwd(root, parentKey, role, cwd string) (string, PlaybookCredential, error)
	MintBoardSidecarChildWithCwd(root, parentKey, cwd string) (string, PlaybookCredential, error)
	EnsurePlaybookChildWithCwd(root, key string, credential PlaybookCredential, cwd string) error
}

// LeadMintCwdKeyStore is the MintCwd extension of LeadKeyStore.
type LeadMintCwdKeyStore interface {
	MintLeadWithCwd(root, cwd string) (string, error)
	EnsureLeadWithCwd(canonical, key, cwd string) error
}

// CompanionMintCwdKeyStore is the MintCwd extension of CompanionLeadKeyStore.
type CompanionMintCwdKeyStore interface {
	MintCompanionLeadWithCwd(root, role, cwd string) (string, error)
	EnsureCompanionLeadWithCwd(canonical, key, role, cwd string) error
}

// LeadSession is a terminal lead session as its ws key record describes it.
type LeadSession struct {
	// Key is the session's lead key and Root its canonical setup root (a git
	// root or a plain folder).
	Key, Root string
	// Harness is the harness that last logged in with the key, Session its
	// own name for the conversation (a claude session id, a pi session
	// file path), and Cwd the directory it ran in. All three are empty for
	// a key whose logins reported none.
	Harness, Session, Cwd string
}

// LeadMail is the ws mailbox of the sessions the runner owns, hosted leads
// and spawned children, as the runner uses it: the daemon, not the
// session's own mailbox wait, delivers their mail. A child's address
// (AgentAddress) is its key's reply-id queue, so mail to it lives in the
// mailbox store's memory and restore ring, never in a file of the
// runner's.
type LeadMail interface {
	// Watch calls changed whenever the mailbox of key may hold new mail,
	// from any goroutine, until the returned stop is called. While watched,
	// the session reads to its peers as listening.
	Watch(root, key string, changed func()) (stop func())
	// Drain claims every message waiting for key and returns each as the
	// text the session's model reads for it, oldest first. relation, when
	// not nil, names how a sender (its reply-id) relates to the session
	// ("parent", "child", "peer"; "" for none), for the message's head.
	Drain(root, key string, relation func(sender string) string) ([]ClaimedMail, error)
	// Return puts texts, mail a Drain claimed and the session never read,
	// back in key's mailbox for its next claim: the session moved to a
	// terminal harness, whose own mailbox wait delivers it.
	Return(root, key string, texts []string) error
}

// ClaimedMail is one message Drain claimed: the text the session reads,
// and its sender's reply-id, "" for system mail or a sender with none.
type ClaimedMail struct {
	Text   string
	Sender string
}

// Env names the runner sets on a hosted lead session's harness. The flag
// and the key are what the hosted-session mode reads; the row is the
// session's registration file, whose host_pid names the one process the
// flag holds for.
const (
	EnvHostedSession    = "WS_HOSTED_SESSION"
	EnvHostedSessionKey = "WS_HOSTED_SESSION_KEY"
	EnvHostedSessionRow = "WS_HOSTED_SESSION_ROW"
)

// Env names the runner sets on an attached ws-mcp.
const (
	// EnvAllowedTools is ws-mcp's tool allowlist: a comma list of ws tool
	// names; tools/list advertises and tools/call accepts only these.
	EnvAllowedTools = "WS_MCP_ALLOWED_TOOLS"
	// EnvNoDashboard turns ws-mcp's dashboard off (no daemon ensure, no
	// session registration), whatever its config resolves.
	EnvNoDashboard = "WS_MCP_NO_DASHBOARD"
)

// mailboxIdentityEnv are the variables that give a ws-mcp process a mailbox
// identity of its own; the attached ws-mcp gets them blank.
var mailboxIdentityEnv = []string{"WS_MAILBOX", "WS_MAILBOX_AUTO"}

// AuditViewReader reads a session's persisted audit events (implemented by
// *wsauditstore.Store) for RAW history inspection.
type AuditViewReader interface {
	View(ctx context.Context, session string) (wsauditstore.View, error)
}

// Options configures a Runner.
// WorkerToolExposure carries the current launch facts used by MCP discovery.
type WorkerToolExposure struct {
	FileWrites         *wsfs.FileWriteSession
	Conversation       string
	ExecCutover        string
	NativeReadsRemoved bool
}

type Options struct {
	// SessionAddressContext reads current repository, branch and label. It runs
	// on every turn admission and steer, so it must not call back into the
	// runner or spawn subprocesses, and any filesystem lookup must stay strictly
	// bounded: at most a direct <admin>/HEAD read through a cached admin path,
	// never full git metadata walks or fingerprinting.
	SessionAddressContext func(replyID, root, label string) (repo, branch, liveLabel string)
	// CachedSessionLabel reads the daemon's cached display label from memory
	// only. It runs while a rail close preview resolves each node's label, so
	// it must not touch files, job maps, session indexes or Git evidence. Nil
	// leaves preview labels to Record.Label, createdLeadLabels and the reply ID.
	CachedSessionLabel func(replyID string) string
	// SquadContext reads the current worktree projection from RAM.
	SquadContext func(replyID string) (wsdashboard.SquadView, bool)

	EscalationClock EscalationClock
	// Lead lifecycle observers run on c.loop, only for hosted top-level leads
	// outside replay. They must be non-blocking and never re-enter c.do.
	OnLeadBusy        func(replyID string)
	OnLeadTurnSettled func(replyID string, snap LeadTurnSnapshot)
	OnLeadIdle        func(replyID string, snap LeadIdleSnapshot)
	OnLeadClosed      func(replyID string)

	// RemoteMail observes only trusted mail submitted to the active model turn.
	RemoteMail RemoteMailHooks

	// ParentHarness reads an external CLI lead's harness from the daemon's
	// in-memory session index. It must not read session files.
	ParentHarness func(replyID string) string

	// LoadProviderConfig refreshes the daemon's in-memory provider settings.
	// It runs before session recovery and after a global configuration change.
	LoadProviderConfig func(wsconfig.Options) error
	// DaemonVersion bounds hosted package registry roots to this daemon's minor.
	DaemonVersion string
	// Dir is the dashboard daemon's state directory; conversations live in
	// its session registry (wsdashboard.SessionDir).
	Dir      string
	Backends map[string]BackendRegistration
	Keys     KeyStore
	// RenderAgentPlaybook handles token-forwarded requests in the daemon.
	RenderAgentPlaybook AgentPlaybookRenderer
	// Config is the base of each profile resolution; RepoRoot is replaced by
	// the conversation's working root.
	Config wsconfig.Options
	// AgyModelWaitTimeoutSeconds is the selected hosted package's manifest
	// default for agy.model_wait_timeout_seconds. Nil uses the ws default.
	AgyModelWaitTimeoutSeconds *int
	// AgyModelWaitRetries is the selected hosted package's manifest default
	// for agy.model_wait_retries. Nil uses the ws default.
	AgyModelWaitRetries *int
	// AgyModelWaitBackoff returns the delay before automatic continue attempt
	// n (one-based). Nil uses bounded exponential jitter.
	AgyModelWaitBackoff func(attempt int) time.Duration
	// AgyLogDir is where agy writes its acp-worker-*.log files, which a
	// hosted agy lead's stall cutoff reads. Empty uses agy's own directory
	// under the user's home.
	AgyLogDir string
	// WSMCP is the stdio ws-mcp command serving root, without the runner's
	// environment; nil refuses profiles that allow ws tools.
	WSMCP func(root string) (MCPCommand, error)
	// DaemonMCP provides hosted-package MCP environment without a launcher.
	// Tests or standalone callers may supply the environment through WSMCP.
	DaemonMCP func(root string) (MCPCommand, error)
	// LeadManual renders the workflow manual of a hosted lead for its lead
	// key, from the selected package: backend is the lead's harness, dir
	// its working directory. LeadSessionState supplies the mutable state.
	// The lead's launch appends it to the harness's system prompt
	// (composeLeadInstructions), so the session reads it from its first
	// turn. internal/mcp renders the manual and imports this package, so the
	// daemon supplies the function; nil, or an error, leaves the prompt
	// with the key sentence alone.
	LeadManual func(backend, dir, key string) (string, error)
	// LeadManualWithMode is LeadManual at a launch whose workflow mode
	// the runner already captured: mode is that one pre-MCP target, so
	// the manual (and its catalog hash) render for the mode the stamp
	// will publish, never a second resolution. When set it takes
	// precedence over LeadManual; nil keeps the legacy callback.
	LeadManualWithMode func(backend, dir, key string, mode wsflowmode.ModeID) (string, error)
	// WorkerNotes renders the "# Worker Notes" block appended to every
	// non-lead agent.spawn child's instructions (composeInstructions),
	// resolved against the child record's Root. Nil, or an empty return,
	// appends nothing; an error is logged and degrades without failing the
	// spawn.
	WorkerNotes func(root string) (string, error)
	// HarnessInstructions resolves the effective harness-level and
	// harness-plus-model-level instruction text for an exact backend
	// registration name and exact resolved model ID ("" when unknown, which
	// resolves the harness level alone) from global settings only. Every
	// lead and worker launch composes the result as its own part
	// (composeInstructions, composeLeadInstructions). Nil composes none; an
	// error is logged and the returned parts are still used. It runs on
	// launches and on State reads, so it must answer from memory.
	HarnessInstructions func(backend, model string) (HarnessInstructionParts, error)
	// WorkerToolCatalog renders the role-filtered catalog once per worker launch.
	// workerForwards reports whether the launch will issue a forwarding capability
	// token (mayHoldToken), without passing any bearer secret to the renderer.
	// Nil or an empty result appends nothing; errors degrade without failing spawn.
	WorkerToolCatalog func(backend, dir, key string, allowedTools []string, permission PermissionLevel, workerForwards bool) (string, error)
	// WorkerDirectTools returns the directly exposed worker tools; nil retains legacy exposure.
	WorkerDirectTools func(backend, dir, key string, allowedTools []string, permission PermissionLevel, workerForwards bool, exposure WorkerToolExposure) ([]string, error)
	// LeadNativeAutoAllowedTools resolves the lead connection's authorized MCP rules.
	// A configured callback must succeed with a nonempty result before native auto launches.
	LeadNativeAutoAllowedTools func(backend, root, wsKey string, rec Record) ([]string, error)
	// LeadNativeAutoAllowedToolsWithMode is LeadNativeAutoAllowedTools
	// plus the launch's captured workflow-mode target, so a native-auto
	// allowlist renders for the pinned mode instead of resolving again.
	// When set it takes precedence; nil keeps the legacy callback.
	LeadNativeAutoAllowedToolsWithMode func(backend, root, wsKey string, rec Record, mode wsflowmode.ModeID) ([]string, error)
	// LeadSessionState renders current state for the first model-bound turn
	// after a lead process launches. A pending restore serves that turn instead.
	LeadSessionState func(backend, dir, key string) (LeadStartState, error)
	// RestoreBundle renders fresh hosted session state at the point it is
	// delivered after compaction or daemon restart. children is the caller's
	// direct agent.list projection; the daemon owns the renderer so this
	// package does not read the ws session store itself. Nil keeps the Phase 1
	// key-bearing pointer note and disables restart restore.
	// WorkerRestoreBundle preserves the active worker MCP profile on restore.
	WorkerRestoreBundle func(backend, dir, key string, cause RestoreCause, children []AgentChild, allowedTools []string, permission PermissionLevel, workerForwards bool) (string, error)
	RestoreBundle       func(backend, dir, key string, cause RestoreCause, children []AgentChild) (string, error)
	// PlaybookCommands lists the lead playbooks a hosted lead of a backend
	// with BackendRegistration.PlaybookCommands offers as dashboard
	// commands. The runner reads it once and keeps the list for its
	// lifetime; nil, or an error, offers none.
	PlaybookCommands func() ([]wslive.SlashCommand, error)
	// ExpandCommand renders the body of playbook command name for the
	// hosted lead whose key is key (backend its harness, dir its working
	// directory): the body the session's own playbook.read returns, which
	// the turn running the command carries, so the session needs no read of
	// its own. internal/mcp renders it, so the daemon supplies the function;
	// nil, or an error, sends a pointer to that read instead.
	ExpandCommand func(backend, dir, key, name string) (string, error)
	// Now is the clock; nil uses time.Now.
	Now func() time.Time
	// Timer starts the lever hold's cap timer (leverHoldCap): a channel
	// that fires once d passed, and a stop that ends it early; nil uses
	// time.NewTimer.
	Timer func(d time.Duration) (<-chan time.Time, func())
	// Log receives diagnostics; nil discards them.
	Log io.Writer
	// Holders is the session holder manager lead conversations run under,
	// LeadKeys their key store, and Mail their mailbox; a lead profile is
	// refused without the first two, and gets no mail without the third.
	Holders  HolderHost
	LeadKeys LeadKeyStore
	Mail     LeadMail
	// AuditSink receives the audit capture of every daemon-hosted lead and
	// worker process whose backend has an audit adapter (audit_capture.go);
	// nil captures nothing. A sink that also implements wsaudit.SourcedSink
	// gets source identities, so capture resumes across a restart without
	// duplicates. The holder manager should offer its audit channel
	// (wsholder.Options.AuditChannel) when this is set.
	AuditSink wsaudit.Sink
	// AuditViewer optionally supplies read access to persisted audit events
	// for RAW history inspection. When nil, the runner uses AuditSink
	// if it implements AuditViewReader (as *wsauditstore.Store does).
	AuditViewer AuditViewReader
	// AuditWindow supplies bounded evidence, falling back to AuditSink.
	AuditWindow AuditWindowReader
	// MailLegend places the sender legend on one submission of claimed mail
	// (a steer, or a turn's held mail): texts are exactly the mail texts
	// submitted together, in order, and senders the reply-ids Drain gave
	// them, nil for held texts (Record.Mail keeps no sender). It returns the
	// texts to submit. The legend is never stored: Record.Mail keeps Drain's
	// texts, so a held text gets a fresh legend when it is submitted. nil
	// submits the texts as they are.
	MailLegend func(root string, texts, senders []string) []string
	// Alive reports whether a process of this machine runs: what refuses a
	// takeover of a session whose terminal harness has not exited. nil is
	// wsstate.ProcessAlive.
	Alive func(pid int) bool
	// Trusted is the gate of a lead conversation's control writes (spawn,
	// settings, stop, close, approval answers); nil is
	// wsdashboard.TrustedWrite: a browser on this machine that sends the
	// daemon's own Origin.
	Trusted func(req *http.Request) (local, own bool)
	// CardBound reports whether conversation id is bound to a subordinate
	// whiteboard agent card (whose Record.Parent stays unset); nil defaults
	// to false. Used by IsChild for both HTTP settings refusal and SessionView.
	CardBound func(id string) bool
	// TrackerChanged, when not nil, is called after a conversation's
	// successful tracker write (an Event with TrackerWrite set), so the
	// daemon re-reads its tracker stores. It may be called from any
	// goroutine.
	TrackerChanged func()
	// AgyActivity, when not nil, is called after a live agy conversation's
	// turn settles. It may be called from any conversation loop and must not
	// block on the runner.
	AgyActivity func()
	// QuotaResetAt, when not nil, looks up a cached future quota reset time
	// (epoch ms) from daemon memory for (backend, model) when a usage-limit
	// alert arrives with ResetsAt == 0. Must not perform disk or network I/O.
	QuotaResetAt func(backend, model string) int64
	// QuotaResetAtForSlot, when not nil, looks up a cached future quota reset
	// time (epoch ms) from daemon memory scoped to a specific account slot
	// (backend, slotID, model). Falls back to QuotaResetAt when nil. Must not
	// perform disk or network I/O.
	QuotaResetAtForSlot func(backend, slotID, model string) int64
	// QuotaAdmissionForSlot returns strict cached exhaustion and correlated
	// live-probe evidence. It must perform zero disk/network I/O. The legacy
	// reset-only hooks above are exclusively post-failure backfill.
	QuotaAdmissionForSlot func(backend, slotID, model string) wslive.QuotaAdmission
	// WhiteboardRevision, when not nil, reads the in-memory revision of the
	// whiteboard a lead (working root, ws session key) already holds, 0 when
	// none is held. A whiteboard-only lead's turn that leaves it unchanged yet
	// answers at length in plain text earns a one-shot advisory. It must not
	// perform I/O or open a board, and may be called from any conversation loop.
	WhiteboardRevision func(root, key string) uint64
	// ReserveWhiteboardSidecarChange excludes whiteboard.execute for one
	// lead until release. The reservation must not hold a store lock.
	ReserveWhiteboardSidecarChange func(key string) (release func(), err error)
	// BoardRouter optionally shares the executor reservation with the page router.
	BoardRouter BoardRouter
	// QuotaContinuationJitter, when not nil, returns the jitter duration added
	// past ResetsAt + buffer when scheduling a quota continuation (clamped to
	// [0, max]). Nil uses bounded random jitter.
	QuotaContinuationJitter func(max time.Duration) time.Duration
	// ChildMail enqueues runtime mail at a parent's reply ID, attaching
	// hold in the same transaction. A nil hold means ordinary delivery.
	// The runner wakes the mailbox and flushes the parent after enqueue.
	ChildMail func(recipient string, env wsmailbox.Envelope, hold *CollectionMailHold) error
	// ChildMailStore supplies the production store for idempotent child mail.
	// Nil falls back to ChildMail for injectable posters.
	ChildMailStore func() wsmailbox.Store
	// SupervisorAlert, when not nil, delivers the worker supervisor's alert
	// about a spawned worker to its external lead parent (ParentLead): a
	// daemon notice independent of turn completion. Nil
	// drops such alerts to the log. A hosted conversation parent takes its
	// alert through its own loop instead (supervisor.go).
	SupervisorAlert func(parent ParentRef, text string)
	// WorktreeNudge, when not nil, returns the block a spawned child's
	// turn-done report appends naming the pooled worktrees the child (ws
	// session key wsKey, reply-id replyID) acquired and still holds, "" when
	// none (mcp.ChildWorktreeNudge). It never releases one. It must answer
	// from memory when the child holds no tracked lease: it runs on every
	// reported turn.
	WorktreeNudge func(wsKey, replyID string) string
	// SessionMigration, when not nil, supplies the out-of-runner stores a
	// session Clone/Move inspects and copies (session_migration.go). Nil
	// disables migration.
	SessionMigration SessionMigrationStores
	// OnCompanionTurnEnd, when not nil, is called when a companion-role
	// conversation's turn settles (normal turn end, start failure, or
	// process-loss turn failure). Must not block on the runner.
	OnCompanionTurnEnd func(role, replyID, wsKey, status, errText string)
	// OnCompanionActivity, when not nil, is called on live turn activity of a
	// companion session or of a child spawned by a companion session (used to
	// renew sliding lease/delegation deadlines). Must not block on the runner.
	OnCompanionActivity func(role, replyID, wsKey string)
	// OnCompanionFilesWritten runs only after a file-write tool batch completes.
	// Callbacks must return without waiting for filesystem work.
	OnCompanionFilesWritten func(role, replyID, wsKey string)
	// CompanionStudioContext reads current model-only context from RAM.
	CompanionStudioContext func(replyID string) string
	// OnCompanionClose, when not nil, is called when a companion-role
	// conversation closes or its backend process exits unexpectedly
	// (reason: "close" or "crash"). Must not block on the runner.
	OnCompanionClose func(role, replyID, wsKey, reason string)
	// OnRevokeDaemonGrants, when not nil, is called whenever a session's timed
	// daemon-control auto-approval grants must be revoked immediately: on
	// setDashboardControlAccess(false), conversation close (finishClose), and
	// every process exit (processEnded). Must not block on the runner.
	OnRevokeDaemonGrants func(replyID string)
	// LiveHost is the daemon's in-memory snapshot hand-off. The daemon sets
	// it before Start; nil keeps the legacy file-only projection.
	LiveHost wsdashboard.LiveHost
	// TierRoles, when not nil, lists the packaged playbook role nodes of
	// the agent.tier_routing graph agent.spawn and agent.tiers resolve
	// through. Nil leaves only the built-in groups and user nodes.
	TierRoles func() ([]wsconfig.TierRole, error)
	// Process dependencies are runner-scoped in fixtures; nil reads the package
	// defaults at call time.
	environ        func() []string
	lookPath       func(string) (string, error)
	binaryResolver *wsexec.HarnessResolver
	// heartbeat overrides wslive.HeartbeatInterval for tests.
	heartbeat time.Duration
	// companionLiveDebounce overrides defaultCompanionLiveDebounce for tests.
	companionLiveDebounce time.Duration
	// mailDebounce overrides subagentMailDebounce for tests; a test never
	// writes the package variable, which parallel runners read.
	mailDebounce time.Duration
	// beforeExpiryClose pauses heartbeat expiry before starting its close (tests).
	beforeExpiryClose func()
	// beforeExpiryCascade pauses expiry between snapshot and fenced close (tests).
	beforeExpiryCascade func(id string)
	// beforeExpiryNodeClose pauses expiry right before closing node id (tests).
	beforeExpiryNodeClose func(id string)
	// parkRace runs outside conversation and runner locks at lookup and
	// admission boundaries where a test can drive a parking transition.
	parkRace func(point string, c *conv)
	// beforeWorktreeIdleClose pauses after quiet validation, before atomic close (tests).
	beforeWorktreeIdleClose func(id string)
	// beforeOwnerCloseCascade pauses CloseConversation after mini teardown (tests).
	beforeOwnerCloseCascade func(id string)
	// admitCompletionAdmitting pauses AdmitCompletion between open and wmu (tests).
	admitCompletionAdmitting func(id string)
	// pageInputAdmitting pauses PageInput between conv lookup and wmu (tests).
	pageInputAdmitting func(id string)
	// WakeRefused, when not nil, tells the sender of a message Deliver
	// queued for a sleeping conversation whose start admission refused
	// now (from: the sender's reply-id, id: the conversation, reason).
	WakeRefused func(from, id, reason string)
	// WakeUndeliverable tells the sender when a permanent admission refusal
	// closes the worker. Nil falls back to WakeRefused.
	WakeUndeliverable func(from, id, reason string)
	// CheckoutReleased, when not nil, tells the sender of a message for a
	// spawned conversation whose checkout was released after it was bound
	// (from: the sender's reply-id, id: the conversation, checkout: the
	// released checkout, reason). Such a conversation never launches, wakes
	// or resumes there again. Nil falls back to WakeRefused.
	CheckoutReleased func(from, id, checkout, reason string)
	// ChildWaitingDays overrides agent.child_waiting_days; 0 reads it.
	ChildWaitingDays int
	// ParkIdleChildren lets a waiting spawned child leave memory until a
	// message, mail or control wakes it (runner_park.go). The daemon sets it.
	ParkIdleChildren bool
	// keepAwake replaces the platform's idle-sleep backend in tests.
	keepAwake wsawake.Backend
	// spawnListed observes global spawn-projection listings in tests.
	spawnListed func(string)
	// stateInboxRead observes state-held inbox scans in tests.
	stateInboxRead func(string)
	// detachFinishedAtShutdown makes a test runner's shutdown (letGo)
	// detach a finished-idle child's holder instead of putting it to sleep,
	// as a crash or a predecessor daemon without that sleep leaves it, so
	// a test can exercise the successor's rejoin of an idle held worker.
	detachFinishedAtShutdown bool
	// closedSnapshotRead observes closed/handed-off snapshot reads in tests.
	closedSnapshotRead func(string)
	closedWarmWindow   time.Duration
	closedColdCap      int
	// sendAdmitting observes the revival admission fence in tests.
	sendAdmitting func(string)
	// OnHired, when not nil, notifies the daemon's in-memory hiring and label
	// caches after SQLite MarkHired commits for a newly created hired lead.
	OnHired func(replyID, requestID, label string)
	// OnTokenUsage receives normalized per-model token usage deltas emitted
	// by live (non-replay) lead and worker conversations across all harnesses.
	OnTokenUsage func(TokenUsageDelta)
	// AccountSlots is the daemon's in-memory per-harness account slot registry
	// (D11). Nil uses the implicit default slot for every conversation.
	AccountSlots *wscred.AccountSlotRegistry
	// PiRuntime shares bundled SDK and host readiness across backends that
	// implement piRuntimeBinder. The daemon supplies a system resolver.
	// An unbound backend skips host discovery during availability checks.
	PiRuntime *wspiruntime.Manager
	// ExplicitHome mirrors DaemonOptions.Home for the D10 home resolver so an
	// explicit home suppresses inherited CODEX_HOME / CLAUDE_CONFIG_DIR env.
	ExplicitHome string
	// SlotAuthPreflight overrides a backend's default target-slot auth
	// pre-flight check in tests. Nil delegates to the backend's
	// accountSlotContinuity implementation.
	SlotAuthPreflight func(backend, configDir string) error
	// beforeDurableWrite injects a failed private record write in tests.
	beforeDurableWrite func(Record) error
	// beforeUnparkPublish pauses startConvWithCursor right before inserting an
	// unparking child into r.convs (tests).
	beforeUnparkPublish func(id string)
	// afterUnparkStartupReconcile pauses startConvWithCursor right after the
	// startup c.do no-op returns and before Mail.Watch/unpark return (tests).
	afterUnparkStartupReconcile func(id string)
	removeRetiredPiArchive      func(string) error // archive removal fault in tests
}

// Runner hosts the agent conversations of one dashboard daemon.
type Runner struct {
	userRouter atomic.Pointer[userRouter]

	// Separate from mu so state readers can sample a slot under conv.mu.
	// Never acquire a conversation lock while holding credMu.
	credMu  sync.RWMutex
	credGen map[[2]string]uint64 // harness, normalized slot ID

	shardVersions shardVersionCache
	shardProfiles shardProfiles

	archiveHooksMu  sync.RWMutex
	archivePromoter func(context.Context, string) (bool, error)
	archiveLocator  func(string) []string
	archiveAdoptMu  sync.Mutex
	parkedWatchMu   sync.Mutex // serializes watch registration with synchronous archive detach

	childMailScope string // immutable prefix derived from the runner directory
	childMailRetry childMailCleanup

	instance         string            // random per-runner launch identity, never a version
	scratchRoots     map[string]string // immutable reply-id lineage; under mu
	scratchCacheOnce sync.Once
	scratchCacheRoot string

	coldApproval coldApprovalParents
	// Test seam after the post-submit root observation.
	afterFoldRootLookup      func()
	escalations              *RootEscalationBroker
	leadLabelMu              sync.Mutex
	createdLeadLabels        map[string]string
	initializeLeadLabel      func(string, string, map[string]struct{}) (string, error)
	rollbackLeadLabel        func(string) error
	mini                     *MiniManager // bound once after startup, before serving requests
	closePlans               railClosePlanStore
	computerUse              wscomputeruse.Manager
	computerUsePrepared      bool               // under mu; automatic install attempts once per daemon
	computerUsePrepareCancel context.CancelFunc // under mu
	webResearch              webResearchState
	opts                     Options
	notify                   func(replyID, project string)
	// Opened during daemon startup under the dashboard lock, then held
	// until all conversations have drained.
	// meta and metaSnap bind the shared daemon SQLite metadata store when
	// cutover is active (SetMeta); the daemon owns closing meta.
	meta         *wsmeta.Store
	metaSnap     *wsmeta.Snapshot
	recordBaseMu sync.Mutex
	recordBase   map[string][]byte // reply-id -> last persisted JSON in SQLite
	perms        sync.Map          // reply-id -> *permissionSelection (when meta != nil)
	hiredByReqMu sync.Mutex
	hiredByReq   map[string]string // request-id -> reply-id (when meta != nil)
	// sessionRedirectCache is the bounded LRU of Move redirect answers for ids
	// with no resident record and for retirements not yet on a record
	// (lookupSessionRedirect). Writers (record/forget) serialize under
	// sessionRedirectMu, never nested with mu or c.mu; the cache's own mutex
	// is a leaf. sessionRedirectColdReads counts cold wsmeta lookups.
	sessionRedirectMu        sync.Mutex
	sessionRedirectCache     sessionRedirectCache
	sessionRedirectColdReads atomic.Int64
	durableRecords           *wsmeta.Store
	durableRecordsErr        error
	durableProjections       sync.Map   // reply-id -> last published projection digest
	deadClosureMu            sync.Mutex // serializes persistence of holder-backed dead closures
	piPurgeMu                sync.Mutex
	piPurgeStore             *wsmeta.Store
	piPurges                 map[string]string // reply ID -> worktree, loaded lazily under piPurgeMu
	piPurgeLoadErr           error
	// Full Quit refuses durable starts and input before draining transitions
	// that already hold admission.
	durableStopping    atomic.Bool
	durableAdmissionMu sync.RWMutex
	// fixedProfile belongs only to a private one-shot answer runner. Freeze
	// the checked ceiling so config edits cannot widen it between create
	// and process start. Ordinary conversations still resolve on every start.
	fixedProfile *ResolvedProfile
	// supervisor is the worker supervisor wiring (SetSupervisor), under mu;
	// supervisorDiff/Untracked/Commits replace the bounded git probes (tests).
	compactionSummary   CompactionSummaryWiring
	supervisorRunning   bool // under mu; per-slot-keyed bounded supervisor batch across ticks
	supervisor          SupervisorWiring
	supervisorDiff      func(ctx context.Context, dir string) string
	supervisorUntracked func(ctx context.Context, dir string) string
	supervisorCommits   func(ctx context.Context, dir string, turnStartSec int64) string

	mu    sync.Mutex
	convs map[string]*conv
	// workflowModeGen bumps on every RefreshWorkflowModes BEFORE its convs
	// snapshot (see workflow_mode_state.go): a conversation still
	// registering reads a generation past its settlement capture and
	// re-drives its own refresh after insertion. Atomic so registration
	// can compare without holding mu.
	workflowModeGen      atomic.Uint64
	closed               map[string]Record
	grantStartupRecords  map[string]Record // mu; canonical roots for pre-publication grant validation
	worktreeDiscardOnce  sync.Once
	worktreeDiscardSlots chan struct{} // immutable after Once; deletion walks only
	nativeDiscardStartup []Record      // mu; protects not-yet-loaded startup references
	closedIndex          map[string]closedSummary
	closedRev            uint64
	childGCRev           uint64 // mu; liveness and spawn reservations complement edge-only descendantRev
	closedCold           list.List
	closedLRU            map[string]*list.Element
	closedBasePrune      map[string]bool
	residentChildren     map[ParentRef]map[string]*conv // mu; only children currently in convs
	childrenIndex        map[ParentRef]map[string]bool  // mu; parent identity is immutable
	childrenIndexed      bool                           // mu; lazy index initialized for direct-constructed runners
	execPresentation     execPresentationState          // mu; independent of edge-only descendantRev
	descendantRev        atomic.Uint64                  // bumped only under mu on childrenIndex edge add/remove
	descendantCache      map[string][]string            // mu; cached DescendantIDs slices keyed by rootID, cleared on edge change
	pendingSpawns        map[ParentRef]int              // mu; in-flight width-checked spawns until registered
	// treeFences refcounts reversible tree-stop spawn-admission holds by
	// parent reply-id, under mu; independent of resumeMu and of each
	// other, so overlapping stops lift only their own holds.
	treeFences map[string]int
	// treeBarriers refcounts reversible tree-stop wake barriers by
	// conversation id, under mu; each StopTree operation releases only
	// its own holds. The per-conv mirror (conv.treeBarrier) lets input
	// admission and process starts check it without taking mu.
	treeBarriers map[string]int
	// spawnChangeC is closed and replaced under mu only while a tree-stop
	// settlement waits (spawnWaiters > 0); ordinary spawn reservations do
	// not allocate or broadcast on it.
	spawnChangeC chan struct{}
	spawnWaiters int // mu; live settleTreeSpawns waiters

	collectionMu      sync.Mutex
	collections       map[string]*spawnCollection
	collectionMembers map[string]*collectionMember
	// liveOwners mirrors resident *conv entries and parked records
	// (parkedOwnerSentinel) for lock-free OwnsLive lookups without r.mu or c.mu.
	liveOwners sync.Map
	// releases is each checkout's latest completed release this daemon
	// knows of, keyed by releaseKey: fed by worktree.release's notice and by
	// every marker a cold check reads. It holds only releases found, never
	// their absence, and only ever moves later (worktree_release.go). Under
	// relMu, a leaf lock that may be taken under r.mu or c.mu and never
	// takes either lock or performs file I/O.
	relMu    sync.Mutex
	releases map[string]time.Time
	// expiry is childWaitingExpiry's value, read once (expiryOnce).
	expiryOnce sync.Once
	expiry     time.Duration
	// awake holds the idle-sleep assertion while live turns run and
	// agent.keep_awake_during_turns is on (keep_awake.go); awakeReloadMu
	// serializes the setting's read with its publish.
	awake         *wsawake.Core
	awakeReloadMu sync.Mutex
	quit          chan struct{}
	wg            sync.WaitGroup
	once          sync.Once
	// stopping is set by BeginShutdown and never cleared; it is stored before
	// cancelStart runs, so a start the cancellation failed always observes it.
	// startCtx bounds non-durable backend start handshakes only (startBackend);
	// both are nil on literal-built test runners.
	stopping    atomic.Bool
	startCtx    context.Context
	cancelStart context.CancelFunc
	// summaryMu only guards the two maps below, briefly; it is never held
	// across another lock or I/O (summaryLock, setSummaryOwner,
	// summaryOwner). summaryLocks holds one mutex per reply-id, created
	// lazily and never deleted, so every conversation generation of a
	// session shares it: a writer holds its own session's mutex through
	// summary mutation/ring I/O (lockSummaryOwner) without blocking another
	// session's snapshot publish, and summaryOwners[id] changes only under
	// that mutex.
	summaryMu     sync.Mutex
	summaryOwners map[string]*conv
	summaryLocks  map[string]*sync.Mutex
	// closedRows caches immutable closed states under mu, until reopened.
	// Handed-off snapshots still belong to a terminal and are not cached.
	closedRows             map[string]State
	closedHydrationPending map[string]bool
	closedHydrationRunning bool
	// parked marks the ids of closed that are open, waiting spawned
	// children with no loop (runner_park.go): their record stays in closed
	// so every read of a record sees them, and a wake path rehydrates the
	// conversation (unpark). parkStop holds each one's mail watch stop and
	// unparking the rehydrations under way. expiring holds a close-barrier
	// channel per node while an expiry cascade is closing its tree, fencing
	// concurrent spawns against publishing live children under an expiring
	// ancestor. All under mu.
	// parkedMailFlush retains a transient debounce bypass under mu until resident
	// registration consumes it or dropParkedLocked discards the parked incarnation.
	// It is never persisted and survives an in-flight unpark.
	parkedMailFlush map[string]bool
	parked          map[string]bool
	parkStop        map[string]func()
	unparking       map[string]chan struct{}
	expiring        map[string]chan struct{}
	// historicalExpiry schedules only historical workers that satisfy the
	// summary eligibility rules (runner_core_expiry.go). Entries live in a
	// deadline-ready heap or a bounded retry heap under mu, independent of the
	// bounded retained closed-record bodies, so blocked overdue ancestors are
	// deferred without hydrating them or scanning closedIndex.
	historicalExpiry      map[string]*historicalExpiryEntry
	historicalExpiryReady historicalExpiryReadyHeap
	historicalExpiryRetry historicalExpiryRetryHeap
	// historicalWatchRetry holds historical associations whose one-shot mail
	// watcher fired while its cold body was not yet readable (or another
	// transition owned the id). The heartbeat sweep re-arms them with a
	// bounded, generation-checked attempt budget. All under mu.
	historicalWatchRetry map[string]historicalWatchRetryEntry
	// migrating tracks source reply-ids with an active Clone/Move execution in
	// flight (beginSessionMigration / endSessionMigration). Guarded by mu.
	migrating map[string]struct{}
	// migrationInputMu guards the bounded map of per-source input admission
	// gates. It is a leaf lock and is never held across I/O or callbacks.
	migrationInputMu    sync.Mutex
	migrationInputGates map[string]*migrationInputGate
	// migrationReservationOwners identifies which async job owns a source
	// migration reservation so late cleanup cannot release a newer one.
	// Guarded by mu, paired with migrating.
	migrationReservationOwners map[string]*sessionMigrationJob
	// Async migration job manager. migrationJobsMu guards the RAM maps and
	// recent terminal overlay; job locks are leaf locks and are never held
	// across inference or metadata writes. Views are RAM-only and warmed
	// explicitly at startup.
	migrationJobsMu       sync.Mutex
	migrationJobs         map[string]*sessionMigrationJob
	migrationJobsBySource map[string]*sessionMigrationJob
	migrationLoadedActive map[string]wsdashboard.SessionMigrationView
	migrationRecent       []wsdashboard.SessionMigrationView
	migrationViewsLoaded  bool
	migrationViewsLoadMu  sync.Mutex
	migrationWake         func()
	migrationJobsShutdown bool
	migrationJobWG        sync.WaitGroup
	// migrationReplayMu guards migrationReplaySettled, one-shot channels
	// closed when a restored Move source actor's rejoin replay ends. A closed
	// channel stays in the map so a late reader observes settlement.
	migrationReplayMu      sync.Mutex
	migrationReplaySettled map[*conv]chan struct{}
	// slotEpoch/harnessSlotCursor/harnessSlotTarget record the latest
	// QueueHarnessAccountSlot broadcast per harness combining durable registry
	// revisions with a runner-wide monotonic in-memory epoch so parked children
	// and archived leads adopt newer switches lazily with zero bulk disk
	// fan-out. parkedSlotCursor records the cursor a parked child had already
	// observed when parked or cold-loaded at startup. All under mu.
	slotEpoch         uint64
	harnessSlotCursor map[string]slotCursor
	harnessSlotTarget map[string]string
	parkedSlotCursor  map[string]slotCursor
	// convGen counts resident/parked incarnation transitions per reply-id under
	// mu so expiry fences detect any unpark, re-park, or reopen since snapshot.
	convGen map[string]uint64
	// closing is set under mu by Close before closing quit and calling wg.Wait,
	// fencing late park-wake and expiry callbacks from calling wg.Add.
	closing bool
	// Retired Pi process bindings are independent of the ended history rows.
	// The holder manager supplies their liveness. Guarded by mu.
	retiredPiBindings map[string]retiredPiBinding
	// Closed dead children can still occupy their checkout while a process lives.
	deadBindings map[string]deadBindingOccupancy
	deadRefusals map[string]*admissionRefusal
	// resumeMu serializes Pi child revival with close cascades without
	// holding mu over store writes or conversation startup.
	resumeMu sync.Mutex
	// hireMu serializes idempotent owner-approved creation retries.
	hireMu sync.Mutex
	// scanned is closed once the holder manager's first scan returned, or
	// at Start when there is no manager (scanDone); scanOnce closes it.
	scanned  chan struct{}
	scanOnce sync.Once
	// rejoined gates nested calls until held-process capabilities are validated.
	rejoined   chan struct{}
	rejoinOnce sync.Once
	// started is set when Start begins: from then until rejoined closes, a
	// token not yet registered may still be restored by the startup rejoin.
	started atomic.Bool
	// startupLoaded closes after Start installed every open record. Restore
	// markers may be present before then, but compactIdle sends none until the
	// complete direct-child projection exists. serving, when non-nil
	// (StartForPublication), closes once the daemon has published its endpoint
	// and started accepting connections; processless conversations defer
	// starting new harness processes until then so they never self-deadlock on
	// an unpublished /mcp/session endpoint.
	startupMu     sync.RWMutex
	startupLoaded chan struct{}
	serving       <-chan struct{}
	// shardStartupDone closes when the startup holder scan's shard pass
	// finishes (or immediately for a runner with no shard discovery).
	// StartForPublication does not wait for it; StartForCutoverPublication
	// waits for it only when a shard candidate needs the pass (see
	// awaitCutoverBarriers). Guarded by startupMu; recreated per start
	// generation like startupLoaded.
	shardStartupDone chan struct{}
	// shardStartupIncomplete closes when a shard startup pass reports an
	// incomplete inventory, so a cutover wait can fail retryably instead
	// of blocking on a scan that may never complete. Guarded by
	// startupMu; recreated per start generation like shardStartupDone.
	shardStartupIncomplete chan struct{}
	// cutoverCandidates is the consented candidate set of the current
	// StartForCutoverPublication generation, replaced (never mutated)
	// under startupMu. While cutoverProtects holds for an ID, lifecycle
	// settlement on that conversation retains its durable/unanswered
	// payloads instead of settling them as ordinary process loss would;
	// the protection lapses when serving closes, and ordinary starts
	// clear the set, so same-minor behavior is unchanged. Guarded by
	// startupMu.
	cutoverCandidates map[string]struct{}
	// onDeferKick, when non-nil in tests, runs between deferKickIfUnpublished's
	// initial !publicationReady() check and kickDeferred.Store(true) to exercise
	// the store-then-recheck boundary deterministically.
	onDeferKick func()
	// playbookCmds is Options.PlaybookCommands' list, read once
	// (playbookCommands) under playbookMu.
	playbookMu     sync.Mutex
	playbookLoaded bool
	playbookCmds   []wslive.SlashCommand

	// holders routes the session holders' events to the lead processes.
	holders holderTable

	// cron is the daemon's scheduler, told when a conversation is gone
	// for good (BindCron).
	cron atomic.Pointer[cronLink]

	// companionPrompts supplies a companion-work Brain's live persona text
	// (SetCompanionPromptSource).
	companionPrompts atomic.Pointer[companionPromptHolder]
	companionChoices atomic.Pointer[Support]
	// companionLive coalesces a Brain's live-context changes into mid-turn
	// deliveries (NotifyCompanionLiveChanged).
	companionLive companionLiveNotifier
	squadLive     companionLiveNotifier

	// watchers are Watch's callbacks, by registration (watchMu).
	watchMu  sync.Mutex
	watchers map[*func(State)]struct{}

	// The spawn tree (children.go), under mu: endpoint is the daemon's
	// loopback base URL (SetEndpoint), tokens the capability tokens of
	// the running processes by token, and tokenOf by conversation id.
	endpoint string
	tokens   map[string]workerToken
	tokenOf  map[string]string
	// mcpTokens are the hosted ws-mcp session tokens (mcp_session.go) by
	// token, and mcpTokenOf by conversation id.
	mcpTokens  map[string]*mcpToken
	mcpTokenOf map[string]string
	// mcpPending tracks persisted session tokens scheduled for startup
	// reattach before their process/holder restoration settles, keyed by
	// token, with mcpPendingByID indexing conversation reply-id -> token.
	// Guarded by mu.
	mcpPending     map[string]*mcpPendingRecovery
	mcpPendingByID map[string]string
	// mcpWaitMisses correlates early timeouts with later worker restoration.
	// It holds only bounded, ephemeral digests under mu.
	mcpWaitMisses map[[32]byte]struct{}
	// versions are the harness versions processes last reported, by
	// backend (harness_versions.go).
	versions *harnessVersions
	// exec is the hosted exec jobs' view (exec_lifecycle.go).
	exec execState
}

// environ returns the daemon environment for this runner's next start.
func (r *Runner) environ() []string {
	if r.opts.environ != nil {
		return r.opts.environ()
	}
	return environ()
}

func (r *Runner) lookPathFn() func(string) (string, error) {
	if r.opts.lookPath != nil {
		return r.opts.lookPath
	}
	return lookPath
}

func (r *Runner) harnessResolver() *wsexec.HarnessResolver {
	return harnessResolverFor(r.opts.binaryResolver)
}

// NewRunner returns a runner; Start loads its conversations.
