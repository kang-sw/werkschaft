package wsagent

import (
	"container/list"
	"context"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wsawake"
	"github.com/kang-sw/devenv/internal/wscomputeruse"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsexec"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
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
	// ("parent", "child", "peer"; "" for none), for the message's head
	// and ClaimedMail.Relation.
	Drain(root, key string, relation func(sender string) string) ([]ClaimedMail, error)
	// Return puts texts, mail a Drain claimed and the session never read,
	// back in key's mailbox for its next claim: the session moved to a
	// terminal harness, whose own mailbox wait delivers it.
	Return(root, key string, texts []string) error
}

// ClaimedMail is one message Drain claimed: the text the session reads,
// and its sender's reply-id, "" for system mail or a sender with none.
// Body is the raw message body before envelope formatting and Relation the
// relation Drain computed for Sender ("parent", "child", "peer", "remote",
// ...); both are in-memory only. The daemon's Drain always sets them; when a
// Drain (a test fake) leaves them empty, parentMailInstruction falls back to
// Runner.mailRelation and strips a formatMailEnvelope-shaped Text.
type ClaimedMail struct {
	Text     string
	Sender   string
	Body     string
	Relation string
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
	WorkflowMode       wsflowmode.ModeID
	FileWrites         *wsfs.FileWriteSession
	Conversation       string
	ExecCutover        string
	ApprovalStrategy   ApprovalStrategy
	NativeReadsRemoved bool
}

// WorkerToolProjection is the connection discovery result for a launch.
// Narrowed distinguishes active prepare listings from legacy code-mode lists;
// neither DirectTools nor PrepareMode changes execution authority.
type WorkerToolProjection struct {
	// PrepareReporting is the enforce projection's proven mailbox exemption.
	PrepareReporting bool
	DirectTools      []string
	PrepareMode      string
	Narrowed         bool
	// ToolCatalog is the enforce worker catalog from the same launch projection.
	// Nil retains the legacy callback; a non-nil empty string suppresses it.
	ToolCatalog *string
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

	// supersededInertOnce logs once that the holder host cannot report
	// superseded holders (superseded_core.go).
	supersededInertOnce sync.Once

	childMailScope string // immutable prefix derived from the runner directory
	childMailRetry childMailCleanup

	instance         string            // random per-runner launch identity, never a version
	scratchRoots     map[string]string // immutable reply-id lineage; under mu
	scratchCacheOnce sync.Once
	scratchCacheRoot string

	// curlGrantMu orders session curl slot grant writers (read side) against
	// PurgeCurlSlot (write side); see curl_grants.go for the lock order.
	curlGrantMu       sync.RWMutex
	curlSlotValidator func(string) bool // under curlGrantMu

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
	curlJobs                 curlJobState
	approvals                requestApprovalState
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
	// restartDenials holds the reply IDs still owed the daemon-restart
	// approval notice (request_approval_recovery.go).
	restartDenials sync.Map
	parkStop       map[string]func()
	unparking      map[string]chan struct{}
	expiring       map[string]chan struct{}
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
	// onScanned, when non-nil in tests, runs in the holder startup
	// goroutine between markScanned and the startup scan's reconcile pass
	// (and its processless kicks), to open that window deterministically.
	// Set before Start; never written afterwards.
	onScanned func()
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
	// random is the source of capability tokens and association nonces
	// (drawSecret); nil is crypto/rand. Set it before Start.
	random io.Reader
	// mcpTokens are the hosted ws-mcp session tokens (mcp_session.go) by
	// token, and mcpTokenOf by conversation id.
	mcpTokens  map[string]*mcpToken
	mcpTokenOf map[string]string
	// mcpNamespaces is each token-bound conversation's MCP tool-namespace
	// history by reply ID (board_sidecar_mcp_namespace.go), kept across idle
	// eviction and dropped on purge (dropClosed).
	mcpNamespaces map[string]mcpNamespaceState
	// mcpPending tracks persisted session tokens scheduled for startup
	// reattach before their process/holder restoration settles, keyed by
	// token, with mcpPendingByID indexing conversation reply-id -> token.
	// Guarded by mu.
	mcpPending     map[string]*mcpPendingRecovery
	mcpPendingByID map[string]string
	// liveTokens publishes the values of tokens, mcpTokens and mcpPending for
	// exact-value redaction (live_tokens.go).
	liveTokens liveTokenState
	// mcpWaitMisses correlates early timeouts with later worker restoration.
	// It holds only bounded, ephemeral digests under mu.
	mcpWaitMisses map[[32]byte]struct{}
	// versions are the harness versions processes last reported, by
	// backend (harness_versions.go).
	versions *harnessVersions
	// preLaunch dedupes and remembers opt-in harnesses' pre-launch version
	// probes by launch fingerprint (prelaunch_version_probe.go).
	preLaunch preLaunchVersionCache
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
