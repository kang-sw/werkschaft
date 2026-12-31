package wsagent

import (
	"io"
	"net/http"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsawake"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsexec"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wspiruntime"
)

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

	// StagedActions applies the board changes the user staged with messages.
	// accepted lists, in order, the inbox entry IDs whose text the harness just
	// took: the callback accepts them (wsinbox.AcceptStagedActions) and replays
	// the journal. unprepared holds the actions of taken entries the journal
	// could not store; accepted leaves their IDs out. The callback owns them from
	// then on, also when it returns an error (wsinbox.StagedFallbacks.Replay).
	//
	// An error repeats the call on the next inbox pass with the same IDs, so a
	// repeated ID must be harmless, and without unprepared. The callback returns
	// one while StagedFallbacks.Pending. Both arguments are nil for a call that
	// only asks for a replay: after such an error, or when an inbox pass finds
	// actions an earlier replay left. It runs on c.loop with no runner lock held
	// and must not re-enter c.do. Nil only accepts and drops unprepared.
	StagedActions func(replyID string, accepted []string, unprepared []wsinbox.StagedDelivery) error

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
	// WSMCP supplies hosted MCP metadata and an optional stdio command serving
	// root, without the runner's environment. Empty Command permits HTTP attach;
	// a nil resolver refuses profiles that allow ws tools.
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
	// LeadManualWithExposure takes precedence at launch when supplied. Exposure
	// describes the planned connection; renderers apply it only in enforce.
	LeadManualWithExposure func(backend, dir, key string, mode wsflowmode.ModeID, exposure WorkerToolExposure) (string, error)
	// WorkerNotes renders the "# Worker Notes" block appended to every
	// non-lead agent.spawn child's instructions (composeInstructions),
	// resolved against the child record's Root using its canonical effective
	// prepareMode from WorkerToolProjection. Nil, or an empty return,
	// appends nothing; an error is logged and degrades without failing the
	// spawn.
	WorkerNotes func(root, prepareMode string) (string, error)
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
	// WorkerToolProjection takes precedence over WorkerDirectTools and also
	// reports the canonical prepare decision for launch-time rendering.
	WorkerToolProjection func(backend, dir, key string, allowedTools []string, permission PermissionLevel, workerForwards bool, exposure WorkerToolExposure) (WorkerToolProjection, error)
	// LeadNativeAutoAllowedTools resolves the lead connection's authorized MCP rules.
	// A configured callback must succeed with a nonempty result before native auto launches.
	LeadNativeAutoAllowedTools func(backend, root, wsKey string, rec Record) ([]string, error)
	// LeadNativeAutoAllowedToolsWithMode is LeadNativeAutoAllowedTools
	// plus the captured workflow mode and daemon-owned scratch binding. The
	// binding resolves from recorded ancestry even before the MCP token exists.
	// When set it takes precedence; nil keeps the legacy callback.
	LeadNativeAutoAllowedToolsWithMode func(backend, root, wsKey string, rec Record, mode wsflowmode.ModeID, scratch wsfs.ScratchBinding) ([]string, error)
	// LeadNativeAutoHostsReady closes after the launch resolver's exec,
	// user-command and cron hosts have settled, including unavailable hosts.
	// Rejoined leads stay manual until then. Nil means already settled.
	LeadNativeAutoHostsReady <-chan struct{}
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
	// These optional refinements supplement the existing restore providers,
	// preserving their availability checks and callback compatibility. Facts
	// come from the bound live connection, never the supplied session key.
	RestoreBundleWithExposure       func(backend, dir, key string, cause RestoreCause, children []AgentChild, exposure WorkerToolExposure) (string, error)
	WorkerRestoreBundleWithExposure func(backend, dir, key string, cause RestoreCause, children []AgentChild, allowedTools []string, permission PermissionLevel, workerForwards bool, exposure WorkerToolExposure) (string, error)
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
	// RouterBoardIndex is independent of board executor eligibility.
	RouterBoardIndex RouterBoardIndexProvider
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
	// LeadWakeNotice, when not nil, returns the notice the turn that wakes a
	// hosted lead carries (lead_wake_notice.go). It runs off the conversation
	// loop, holding none of its locks, and an answer after leadWakeLimit is
	// dropped, so a call that may answer late must not record anything.
	LeadWakeNotice func(replyID string, now time.Time) (LeadWakeNotice, error)
	// OnLeadWoken, when not nil, is called when Runner.LeadWoken turns true for
	// a lead. It runs on the conversation loop, holding none of its locks, and
	// must not block.
	OnLeadWoken func(replyID string)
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
	// probeHarnessVersion overrides defaultHarnessVersionProbe for the
	// pre-launch version probe (prelaunch_version_probe.go).
	probeHarnessVersion harnessVersionProbeFunc
	// preLaunchNow overrides time.Now for the pre-launch probe cache's
	// negative TTL.
	preLaunchNow func() time.Time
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
	// OpenRouterKeyGeneration optionally supplies the key-change-only shared
	// OpenRouter generation counter from wscred.Store. When nil, Runner falls
	// back to inspecting PiRPCBackend's bound credential source if it exposes
	// OpenRouterKeyGeneration() uint64.
	OpenRouterKeyGeneration func() uint64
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
