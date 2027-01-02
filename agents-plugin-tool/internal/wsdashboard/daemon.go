package wsdashboard

import (
	"context"
	"errors"
	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsalerthistory"
	"github.com/kang-sw/devenv/internal/wscatalog"
	"github.com/kang-sw/devenv/internal/wschat"
	"github.com/kang-sw/devenv/internal/wsconvidx"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsharnessupdate"
	"github.com/kang-sw/devenv/internal/wslockhistory"
	"github.com/kang-sw/devenv/internal/wsmailarchive"
	"github.com/kang-sw/devenv/internal/wsmeeting"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wspiruntime"
	"github.com/kang-sw/devenv/internal/wsprovenance"
	"github.com/kang-sw/devenv/internal/wsrationalecache"
	"github.com/kang-sw/devenv/internal/wsremote"
	"github.com/kang-sw/devenv/internal/wstasks"
	"github.com/kang-sw/devenv/internal/wsweather"
	"io"
	"net"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

var _ LiveHost = (*Daemon)(nil)

// ErrLocked reports that another daemon holds the single-instance lock.
var ErrLocked = errors.New("another dashboard daemon holds the lock")

// DefaultLockWait bounds how long a starting daemon waits for the lock. It
// covers a predecessor that is shutting down during a replacement handoff; a
// holder still alive after it is left running.
const DefaultLockWait = 5 * time.Second

// SuccessorLockWait bounds how long a detached replacement successor waits for
// the single-instance lock while a busy predecessor drains sessions and flushes
// stores before unlocking. Kept separate from DefaultLockWait so proxy drain
// and credential budgets derived from DefaultLockWait stay tight.
const SuccessorLockWait = 180 * time.Second

const (
	lockRetryDelay   = 50 * time.Millisecond
	shutdownDeadline = 3 * time.Second
	// healthService names the daemon in its /health answer, so a client can
	// tell it from an unrelated server that took the recorded port.
	healthService = "ws-dashboard"
)

// SessionGCCandidate carries the key store's classification evidence. Missing
// keys are considered only for stale mailbox and local do-state cleanup.
type SessionGCCandidate struct {
	ReplyID        string
	Harness        string
	ParentlessLead bool
	Missing        bool
}

// SessionGCCheck returns permission by reply ID for this batch only. An
// absent decision or any error preserves the candidate and its side data.
type SessionGCCheck func(context.Context, []SessionGCCandidate) (map[string]bool, error)

// SessionGC runs on the cache maintenance loop after registration discovery.
// The time and configured retention are shared by all three stores.
type SessionGC func(context.Context, time.Time, time.Duration, SessionGCCheck) error

// DaemonOptions configures StartDaemon.
type DaemonOptions struct {
	ArchiveRuntime SessionArchiveRuntime

	// SessionKeys owns the session database for this daemon. StartDaemon
	// binds it under the singleton lock, starts legacy import only after
	// the endpoint is published, and closes it before releasing the lock.
	SessionKeys interface {
		BindSessions(cacheRoot string) error
		ImportSessions(context.Context) error
		Close() error
	}

	// Dir is the state directory (Dir's result); it is created when absent.
	Dir string
	// Home isolates the daemon's local account-usage reader, including its
	// config search roots. Empty uses os.UserHomeDir and config environment
	// overrides; an explicit home uses only that home's .claude/.codex/.pi.
	Home string
	// ScratchCapture serves synthetic picker roots and empty account usage.
	ScratchCapture bool
	// Port is the preferred port; 0 asks the OS for one. A taken port falls
	// back to the port the last daemon bound (last-port file), then to an
	// OS-assigned one, so a restart keeps its origin while the preferred
	// port stays taken.
	Port int
	// LAN binds every interface instead of loopback only, and admits a
	// request that is not from this machine only with the LAN access token
	// (access.go).
	LAN bool
	// Version is reported by /health and written to the endpoint file.
	Version string
	// StartIntent records why the starter invoked this daemon (absence,
	// upgrade, or replace) so StartDaemon applies the same minor-floor
	// admission rule under the singleton lock. Empty defaults to absence.
	StartIntent StartIntent
	// BelowFloor admits a candidate below dir's daemon-minor-floor and lowers
	// the floor to this daemon's minor under the singleton lock.
	BelowFloor bool
	// CutoverStopHolders, on a minor-crossing holder cutover only, requests the
	// lock-protected stop of prior-minor holders before the fail-closed
	// re-preflight and minor-floor advancement. It is explicit CLI consent
	// only (never environment-implied); without it the read-only preflight
	// refusal is unchanged.
	CutoverStopHolders bool
	// OnCutoverQuarantine, when non-nil, is called under dashboard.lock
	// with the quarantine batch directory produced by a successful
	// locked cutover ladder run (corrupt-intent backup, floor repair,
	// or post-floor remediation), so the command layer can report the
	// additive T0 quarantine_path diagnostic on a successful start. It
	// must be cheap and non-blocking; nil reports nothing.
	OnCutoverQuarantine func(quarantinePath string)
	// BuildTime is reported by /health (ExecutableBuildTime); zero is
	// unknown and is omitted.
	BuildTime int64
	// ContentHash is the daemon executable's sha256 (ExecutableContentHash),
	// reported by /health; empty is unknown and is omitted.
	ContentHash string
	// Executable is this daemon's executable, when supplied by the command
	// layer. Startup retains it and records its identity under the singleton
	// lock so hosted launchers can restart without a plugin installation.
	Executable string
	// ExecutableInfo is stable identity captured around the startup hash.
	ExecutableInfo os.FileInfo
	// Proxy builds the MCP sessions the daemon hosts for the launchers
	// that connect to ProxyPath (proxy.go); nil leaves the route off.
	Proxy ProxyHandler
	// LockWait bounds the wait for the single-instance lock; zero means
	// DefaultLockWait.
	LockWait time.Duration
	// Log receives diagnostics; nil discards them.
	Log io.Writer

	// LogUnderLock begins logging after acquiring the singleton lock. Its
	// returned callback ends logging before unlock, including startup failures.
	LogUnderLock func() func()
	// BoardExecutionActive reports an in-flight board writer by dashboard reply ID.
	// Nil leaves answer checks independent of board execution.
	BoardExecutionActive func(replyID string) bool
	// Sessions reads registered sessions' stores for the session index; nil
	// runs the daemon without one (no polling, and /nudge answers 404).
	Sessions SessionSource
	Config   *ConfigBackend
	// RationaleCache is the rationale.query commit cache shared with hosted
	// servers. Once StartDaemon succeeds the daemon owns it: it warms each
	// indexed clone once after a post-boot delay (rationale_warm.go), enables
	// lazy backfill only after that pass, and closes it in Close. On a start
	// error the caller still owns it. nil runs no warm-up.
	RationaleCache *wsrationalecache.Manager
	// RationaleCorpusCache reports the counters of the in-RAM rationale corpus
	// cache for /api/self/metrics. The caller keeps ownership; nil reports none.
	RationaleCorpusCache CounterSource
	// rationaleWarmer, rationaleRunner, and rationaleWarmAfter replace the
	// warm-up's cache, git runner, and delay timer (tests).
	rationaleWarmer    rationaleWarmer
	rationaleRunner    wsgit.StdinStreamRunner
	rationaleWarmAfter func(time.Duration) <-chan time.Time
	// WeatherOptions injects weather providers and clocks; nil uses production defaults.
	WeatherOptions *wsweather.ServiceOptions
	// PollInterval is the polling backstop period; zero means
	// DefaultPollInterval.
	PollInterval time.Duration
	// Agents is the agent runner the daemon hosts; nil serves no agent
	// routes.
	Agents AgentHost
	// MeetingDeliver adapts runner errors to wsmeeting.ErrLeadBusy/ErrTargetGone.
	MeetingDeliver func(replyID, text string) error
	// MeetingAlarmPending yields meeting delivery to an alarm evaluation.
	MeetingAlarmPending func(replyID string) bool
	// AlarmDisarmer removes a one-shot alarm after an alert channel accepts it.
	// Nil leaves alarms untouched.
	AlarmDisarmer AlarmDisarmer
	// LeadNudges starts after runner recovery and stops before the daemon
	// releases its cache-root lock. It runs without pages or an index.
	LeadNudges interface {
		Start()
		Close()
	}
	// BeforeUnlock runs in Close after the daemon has stopped serving and
	// before the cache-root lock is released, so work a successor must not
	// overlap (the mailbox export for a previous version) finishes while
	// the lock is still held. Nil runs nothing.
	BeforeUnlock func()
	// Tracker is the tracker host the tracker routes serve (tracker_routes.go);
	// nil serves no tracker route and sends no tracker stream event.
	Tracker TrackerHost
	// Worktrees reads a session's project worktree pool for the
	// pooled-worktree routes (worktrees.go); nil serves none.
	Worktrees WorktreeSource
	// Support serves the tracker support conversations under
	// SupportRoutePrefix (the agent runner's per-store conversations); nil
	// serves none.
	Support http.Handler
	// Holders is the session holder manager (holders.go): the daemon runs
	// its scans and serves the holders routes; nil runs none.
	Holders HolderHost
	// Pprof serves net/http/pprof under /debug/pprof/ to loopback viewers
	// only (pprof_route.go; PprofEnv); false serves no such route.
	// It also turns on automatic heap captures under Dir/profiles.
	Pprof bool
	// ProfileCalls snapshots the MCP calls a heap capture's sidecar lists;
	// nil lists none. It is called on the sampling goroutine, so it must not
	// block or do I/O, and the caller owns the returned slices. Pprof off
	// never calls it.
	ProfileCalls func() ProfileCalls
	// WorkspacesFile is the stored workspace list's file (workspaces.go),
	// which belongs in the config home; empty keeps no stored workspace and
	// serves no workspace route (workspace_routes.go).
	WorkspacesFile string
	// MailWake wakes the mailbox waits this process hosts: Wake after a
	// board-answer inbox write the routes made, Nudge on every /nudge
	// before its session is checked, since the nudge's sender may have
	// written mail any waiter watches. Nil wakes none.
	MailWake MailWaker
	// CommitProvenance answers one batch lookup of commit provenance rows
	// for the Git drawer's log page (root is the session root, oids the page's
	// commits). It must not create state and may return nil. Nil disables the
	// badge.
	CommitProvenance func(ctx context.Context, root string, oids []string) map[string]wsprovenance.Provenance
	// Harnesses declares how each registered harness differs on dashboard
	// surfaces (harness_traits.go), by harness name. Nil registers none, so
	// no harness has special behavior and the HUD names none.
	Harnesses HarnessTraitSet
	// AgyCommand resolves the agy CLI program and leading arguments for
	// user-triggered /usage probes without spawning. Nil skips agy probes.
	AgyCommand func() (string, []string, error)
	// BoardAudit runs user-triggered in-board checks; nil disables the route.
	BoardAudit BoardAuditBackend
	// CompanionPool runs the companion agent director's lightweight ephemeral
	// calls with bounded warm rotation (companion_director.go); nil leaves the
	// agent director inert, and rules mode is unaffected.
	CompanionPool CompanionEphemeralRunner
	// EphemeralCalls exposes the daemon's in-memory EphemeralPool call log for
	// the local-only audit routes and rail event (ephemeral_calls.go); nil
	// hides the surface and returns 404 on its routes.
	EphemeralCalls EphemeralCallLogSource
	ClaudeImport   ClaudeImportBridge
	// SessionMigration enables local session clone and move routes when set.
	SessionMigration SessionMigrationBridge
	// AccountChanged invalidates processes bound to account credentials.
	AccountChanged func()
	// CardBound reports whether replyID is bound to a subordinate whiteboard
	// agent card whose Record.Parent stays unset; nil defaults to false.
	CardBound func(replyID string) bool
	// ExecJobs counts the live exec jobs this process runs, by their
	// worktree root; the rail counts them on the rows they sit under
	// (RailRow.ExecJobs). It must read memory only: the rail calls it once
	// per render. Nil counts none. ExecJobsChanged re-renders the rail
	// after the counts change.
	ExecJobs func() map[string]int
	// HostedExecJobs counts the hosted exec jobs still running by their
	// owning conversation (reply id); the rail counts them on that
	// session's row only (RailRow.OwnExecJobs). Same contract as ExecJobs:
	// memory only, once per render, nil counts none, and ExecJobsChanged
	// re-renders the rail after the counts change.
	HostedExecJobs func() map[string]int
	// HostedAgentExecJobs counts agent-origin hosted exec jobs still running
	// by their owning conversation (reply id), including agent web research;
	// the rail counts them for the amber agent badge and descendant rollup
	// (RailRow.OwnAgentExecJobs, RailRow.SubtreeExecJobs). Same contract as
	// HostedExecJobs: memory only, once per render, nil falls back to
	// HostedExecJobs, and ExecJobsChanged re-renders the rail.
	HostedAgentExecJobs func() map[string]int
	// HostedUserExecJobs counts user-origin hosted exec jobs still running by
	// their owning conversation (reply id); the rail counts them for the
	// green user-exec badge on that session's row only (RailRow.OwnUserExecJobs).
	// Same contract as HostedExecJobs: memory only, once per render, nil
	// counts none, and ExecJobsChanged re-renders the rail.
	HostedUserExecJobs func() map[string]int
	// SessionForgotten is called with the reply id of each session that left
	// the index, after the daemon dropped its caches. A drop from the index
	// alone is not a session's end (an unmounted project or an identity
	// mismatch also drops one), so a caller confirms before it acts. It runs
	// on the index's change path and must not block. Nil is none.
	SessionForgotten func(replyID string)
	// Credentials is the provider credential store the daemon owns
	// (credential_routes.go): while the daemon runs it is the credential
	// file's only writer. Nil serves no credential and takes no change.
	// Close closes it to changes before it releases the lock, so a store
	// serves one daemon.
	Credentials *wscred.Store
	// AccountSlots is the per-harness account slot registry the daemon owns
	// (D11). Loaded once at StartDaemon and served from memory thereafter.
	AccountSlots *wscred.AccountSlotRegistry
	// SlotAuthPreflight optionally validates a newly logged-in harness slot
	// directory before registering it (D14). Nil falls back to wscred.SlotAuthReady.
	SlotAuthPreflight func(harness, configDir string) error
	// PiRuntime resolves the bundled SDK and its host. Nil leaves the
	// runtime and login routes unavailable.
	PiRuntime *wspiruntime.Manager
	// OnPiRuntimeChanged runs after Pi account slot mutations
	// so cached model choices invalidate immediately.
	OnPiRuntimeChanged func()
	// AgentRecordValidator validates legacy agent.json captures during the
	// one-time SQLite metadata cutover (wsmeta.StoreAgentRecord). Production
	// supplies wsagent.ValidateLegacyRecord; leaving it nil rejects a state
	// directory that contains legacy agent.json files.
	AgentRecordValidator wsmeta.LegacyValidator
	// OnMetaReady runs under the singleton lock after SQLite cutover and
	// startup snapshot load succeed, before Agents.Start and before the full
	// HTTP handler serves any request.
	OnMetaReady func(d *Daemon, store *wsmeta.Store, snap *wsmeta.Snapshot)
	// OnAgentsReady runs after runner recovery and before the full HTTP
	// handler serves any request.
	OnAgentsReady func(d *Daemon)
	// OnLegacyFallback runs under the singleton lock when SQLite cutover
	// returns wsmeta.ErrCutoverUnsupported, so deferred legacy stores load
	// from legacy JSON files instead.
	OnLegacyFallback func()
	// OnStartupProgress is an optional non-blocking callback invoked as
	// StartDaemon advances through its pre-publication startup stages ("lock",
	// "metadata", "subsystems", "agents", "server"). Nil disables reporting.
	OnStartupProgress func(stage string)
	// RemoteBridgeEnabled reports that the caller attaches a remote bridge in
	// OnMetaReady, so startup status and /health carry remote_bridge from
	// "pending" on. False omits the field until a bridge setter is called.
	RemoteBridgeEnabled bool
	// ScreenshotPlaywrightModule optionally configures a runtime Playwright
	// module path for ws/daemon.screenshot Tier B headless route rendering
	// (distinct from test-only WS_PLAYWRIGHT_MODULE; empty falls back to
	// WS_DAEMON_SCREENSHOT_PLAYWRIGHT_MODULE or Tier C dom_fallback).
	ScreenshotPlaywrightModule string

	// bindHost overrides the address the daemon binds, so a test runs LAN
	// mode on loopback; empty derives it from LAN.
	bindHost string
	// openSystem replaces the system-open route's OS open command, so a
	// test never starts a browser; nil runs systemOpen.
	openSystem func(target string) error
	// hostFiles replaces the host the file browser's host route acts on
	// (fs_act_route.go), so a test never opens a window; nil is the host
	// the daemon runs on.
	hostFiles *hostFiles
	// browseRoots supplies local filesystem roots. Nil discovers host roots.
	browseRoots func() browseRoots
	// terminalShell replaces the shell a new terminal runs, so a test's
	// shell does not depend on the machine's; nil picks daemonShell.
	terminalShell func() terminalShell
	// gitRead replaces the git handle's read, so a test never runs git; nil
	// runs readGitBadge. noGitBadge turns the handle off: no read and no
	// handle, for the tests that pin which regions a stream sends.
	gitRead    func(root string) GitBadge
	noGitBadge bool
	// noArchiveWorker disables the background archive worker and expiry loop,
	// leaving startup reconciliation and manual archive operations intact.
	noArchiveWorker bool
	// auditRead replaces the audit store for the audit query, set before the
	// daemon serves so a test's reader needs no later, unsynchronized write.
	auditRead auditViewer
	// refreshInterval replaces sseRefreshInterval, so a test drives the
	// refresh tick; zero is sseRefreshInterval.
	refreshInterval time.Duration
	// foreignInterval replaces foreignSafetyInterval, so a test sees a
	// no-wake change within a few refresh ticks; zero is foreignSafetyInterval.
	foreignInterval time.Duration
	// keepAlive replaces sseKeepAlive, so a test drives the streams' idle
	// frame and the WebSocket read window; zero is sseKeepAlive.
	keepAlive time.Duration
	// ackDelay replaces ackCheckDelay, so a test drives the answer check;
	// zero is ackCheckDelay.
	ackDelay time.Duration
	// hireNow is a fixture clock for proposal expiry.
	hireNow func() time.Time
	// authNow is a fixture clock for login codes and failed exchanges.
	authNow func() time.Time
	// credentialSource replaces Credentials, so a test sees the requests
	// the token route makes; nil uses Credentials.
	credentialSource credentialStore
	// clipboard replaces the native login-link clipboard writer in tests.
	// Nil selects the platform writer; it never disables authentication.
	clipboard clipboardWriter
	// slotLoginCmd replaces the harness CLI binary/args for slot login in tests.
	slotLoginCmd func(harness string, mode wscred.SlotLoginMode) (string, []string, error)
	// slotSignInTimeout overrides the slot login timeout in tests.
	slotSignInTimeout time.Duration
	// harnessAuthCmd replaces the default-account harness auth CLI binary/args per login mode in tests.
	harnessAuthCmd func(harness string, mode wscred.SlotLoginMode) (string, []string, error)
	// harnessAuthTimeout overrides the single-account harness auth timeout in tests.
	harnessAuthTimeout time.Duration
	// piLoginTimeout overrides the max ephemeral Pi PTY login timeout in tests.
	piLoginTimeout time.Duration
	// piLoginIdleTimeout overrides the idle I/O timeout for Pi PTY login in tests.
	piLoginIdleTimeout time.Duration
	// piLoginDisconnectGrace overrides the WebSocket disconnect grace period in tests.
	piLoginDisconnectGrace time.Duration
	// piLoginCommand replaces the SDK host and arguments for PTY login in tests.
	piLoginCommand func(provider string) (string, []string, error)
	// CacheGC overrides the cache GC bounds; nil reads the WS_CACHE_GC*
	// environment once at start (CacheGCConfigFromEnv).
	CacheGC *CacheGCConfig
	// OnCacheGC runs after the dashboard cache pass with cancellation tied to
	// daemon shutdown. Nil leaves caller-owned cache maintenance disabled.
	OnCacheGC func(context.Context)
	// OnSessionGC is optional and requires a reliable session census.
	OnSessionGC SessionGC
	// devGoCache injects the development-build Go cache pruner's root,
	// clock, ticks, limits, and removal in tests; empty in release builds.
	devGoCache devGoCacheOptions
	// sessionPruneEvery overrides the hourly registration prune tick in tests.
	sessionPruneEvery time.Duration
	// writeEndpointFn and writeStartupHintFn replace the endpoint.json and
	// startup.json writers in tests; nil uses the real ones.
	writeEndpointFn    func(dir string, ep Endpoint) error
	writeStartupHintFn func(dir string, hint StartupHint) error
	// startupPIDAlive replaces the stale startup.json liveness check in tests.
	startupPIDAlive func(pid int) bool
	// listenFn replaces the daemon's bind in tests; nil is listen.
	listenFn func(host string, ports []int) (net.Listener, error)
	// onEarlyHTTPServing runs once the startup handler serves on port and the
	// startup hint was attempted (tests pause startup here).
	onEarlyHTTPServing func(port int)
}

// MailWaker receives the daemon's mailbox wake signals (DaemonOptions.MailWake).
type MailWaker interface {
	// Wake signals a write made in this process.
	Wake()
	// Nudge signals that another process reported a store change.
	Nudge()
}

// nudgeBodyLimit bounds a /nudge request body.
const nudgeBodyLimit = 4 << 10

// NudgeBody is the /nudge request body. Readers ignore unknown fields and
// treat absent ones as empty.
type NudgeBody struct {
	ReplyID string `json:"reply_id"`
	// Project is the session's root path, as its registration records it.
	Project string `json:"project"`
}

// Daemon is a running dashboard daemon: it holds the lock, listens on its
// port (loopback, or every interface in LAN mode), and has written its
// endpoint file.
type Daemon struct {
	archive          *sessionArchive
	archiveRuntime   SessionArchiveRuntime
	noArchiveWorker  bool
	runtimeFetchOnce sync.Once
	runtimeFetchGate chan struct{}

	fsGitMarks    fsGitMarksCache
	fileWatchOnce sync.Once
	fileWatches   *fileWatchHub

	liveAssetWatcher wsdevassets.WatchOwner
	liveAssetsMu     sync.Mutex

	miniPrivate sync.Map // private reply IDs retained through close/prune within this run
	mini        MiniAssistant
	miniDigest  func(context.Context, string, string) (string, error)
	hudTiers    hudTierCache
	tierBadges  tierBadgeCache
	// bootID is immutable after startup; package tests may supply a fixed identity.
	bootID               string
	gitReads             gitReadCache
	remoteBridge         atomic.Pointer[wsremote.Bridge]
	remoteSecretsBlocked atomic.Bool // bridge failed to open on unopenable sealed secrets
	// startupStatus is the stage and bridge state shared with the startup
	// handler; nil on a daemon StartDaemon did not build, where
	// remoteBridgePhase alone backs remoteBridgeHealth.
	startupStatus           *startupStatusState
	remoteBridgePhase       atomic.Int32
	companionRemoteBindings atomic.Pointer[wsremote.Store]
	companionRemoteMu       sync.Mutex
	remoteConnID            atomic.Uint64
	companionPacks          CompanionPackStore
	// companionSMMemory is this daemon's RAM-only state-machine memory slots
	// (zero value ready); smMemoryNow is its injected clock seam for tests.
	companionSMMemory              companionStateMachineMemoryStore
	smMemoryNow                    func() time.Time
	sceneryPacks                   SceneryPackStore
	companionStudio                companionStudioState
	companionStudioStopHook        atomic.Pointer[func(replyID string)]
	companionStudioGuardedStopHook atomic.Pointer[func(string, func(func()))]
	studioStopGrace                time.Duration
	companionStudioSession         atomic.Pointer[func(string, string) (CompanionStudioSession, error)]
	// companionFetch downloads pack sources, only on a user's click.
	companionFetch companionFetcher
	// companionSources holds the last fetched source zip for its install.
	companionSources companionSourceCache

	// Extension marketplace & ws-ext/v1 runtime host (extension_host.go).
	extensions                  ExtensionStore
	extLifecycleMu              sync.Mutex
	catalogMu                   sync.Mutex
	catalog                     atomic.Pointer[wscatalog.Resolver]
	extTestBeforeLifecycleLock  func(op string)
	extTestAfterLocalUnregister func(id string)
	extTestBeforeEnableWait     func(id string)
	extFetch                    extensionFetcher
	extSources                  extensionSourceCache
	extPanels                   extensionPanelStore
	extCache                    *wsext.CacheStore
	extCacheErr                 string
	extBlobs                    *wsext.BlobStore
	extEphemeral                *wsext.EphemeralBus
	extState                    *wsext.StateStore
	extSupervisor               *wsext.Supervisor
	extChat                     *wschat.Service
	extMailArchive              *wsmailarchive.Store
	// extMailRemoteImageLookupIP and extMailRemoteImageDial are the
	// per-daemon resolver/dial seam for the mail remote-image proxy. Nil
	// selects the production resolver / guarded dialer. The dial seam
	// receives only the guard-validated numeric IP:port, so a test dial may
	// rewrite it to a local server after the guard judged the address.
	extMailRemoteImageLookupIP func(ctx context.Context, host string) ([]net.IP, error)
	extMailRemoteImageDial     func(ctx context.Context, network, address string) (net.Conn, error)
	extMailArchiveErr          string
	extMailArchiveOverride     string
	extMailStreamErr           string
	extMailBackfill            *wschat.MailBackfillRunner
	extChatEvents              extChatEventBus
	extChatNamesMu             sync.RWMutex
	extChatNames               map[string]string

	// auditRead, when set, replaces the audit store for the audit query
	// routes (a test's fixture store).
	auditRead auditViewer

	initialRefreshDone chan struct{}
	mailboxActive      mailboxActiveSnapshot

	dir            string
	home           string
	lock           *flock.Flock
	server         *http.Server
	listener       net.Listener
	endpoint       Endpoint
	log            io.Writer
	index          *Index
	source         SessionSource
	mockupMu       sync.Once
	mockupLRU      *mockupLRU
	config         *ConfigBackend
	weather        *wsweather.Service
	weatherEnabled atomic.Bool
	audit          *auditState
	companion      companionState

	registryRetention time.Duration

	// Board export serialization and test hooks.
	boardExportMu       sync.Mutex
	boardExportNow      func() time.Time
	boardExportMaxBytes int64
	// frontendDump holds the latest browser-built diagnostics zip in memory.
	frontendDump   frontendDumpSlot
	frontendErrors frontendErrorLog
	// companionCommands broadcasts agent-director commands to rail streams.
	companionCommands companionCommandHub
	// companionEpochOnce mints companionEpochID once per daemon process so open
	// browser tabs detect same-binary restarts when monotonic seq resets to 1.
	companionEpochOnce sync.Once
	companionEpochID   string
	// convReveals broadcasts conv.reveal highlight/jump events to rail streams.
	convReveals convRevealHub
	// memosHub broadcasts global memo mutations as "memos" events to streams.
	memosHub memoEventHub
	// globalPanelsHub broadcasts global pinned panel/preset mutations as
	// "global-panels" events to all live streams (including framed iframes).
	globalPanelsHub globalPanelEventHub
	userAlertsOnce  sync.Once
	userAlerts      *UserAlertRouter
	localAlertSink  *LocalDashboardSink
	alarmDisarmer   atomic.Pointer[AlarmDisarmer]
	userAlarms      atomic.Pointer[UserAlarmService]
	alertHistory    atomic.Pointer[wsalerthistory.Store]
	alertHistoryHub alertHistoryHub
	alertDismissals pendingAlertDismissals
	// convIdx is the daemon's held Type 4 SQLite FTS5 conversation index
	// (conv_host.go), opened under dashboard.lock and closed before unlock.
	convIdx                 *wsconvidx.Store
	stopRingObserver        func()
	convDeltaMu             sync.Mutex
	convDeltaQueue          []convRingDelta
	convDeltaWake           chan struct{}
	convDeltaFlush          chan chan struct{}
	convDeltaStop           chan struct{}
	convDeltaDone           chan struct{}
	convBackfillOnce        sync.Once
	convBackfillMu          sync.Mutex
	convBackfillInFlight    map[string]struct{}
	convNonHostedReconciled map[string]bool
	convBackfillWG          sync.WaitGroup
	convReadQueue           *convReconcileQueue
	convBackfillClosed      bool // guarded by convBackfillMu; set before convBackfillWG.Wait
	// insights owns an independent ring observer and Type 4 RAM aggregate.
	insights        *insightsHost
	insightsReports *insightsReportsHost
	// companionPhone holds the in-memory 4-state embodiment & phone messenger store.
	companionPhone CompanionPhoneStore
	// companionAct fans out user messages and glass-knock events into blocked
	// ws/companion.act waiters strictly in memory.
	companionActOnce sync.Once
	companionAct     companionActHub
	// companionBurst tracks per-turn Tier-1 burst call counts strictly in memory (D11).
	companionBurst companionBurstHub
	// companionMem coordinates Portable Soul RAM cache + lazy Local Episodes SQLite FTS5.
	companionMemMu sync.Mutex
	companionMem   *CompanionMemory
	// companionMood holds Tier-1's in-memory dynamic mood state machine (zero disk writes).
	companionMood CompanionMoodTracker
	// companionRecall optionally overrides the per-wake <<<RECALL>>> snippet provider.
	companionRecallMu sync.RWMutex
	companionRecall   CompanionRecallProvider
	// companionBodyPersona* track the persona the live companion-body was
	// launched with, so a later change rides the next wake as an override.
	companionBodyPersonaMu       sync.Mutex
	companionBodyPersonaFP       string
	companionBodyPersonaDiverged bool
	// companionWake, when bound by cmd/ws-mcp, wakes the Tier-1 companion burst
	// session on incoming user messages or release with unread inbox.
	companionWake atomic.Pointer[func(reason string)]
	// companionMessengerClosed, when bound by cmd/ws-mcp, gets one debounced
	// call when the last Messenger closes while the companion holds the phone
	// (companion_phone_presence.go); companionPresence owns the debounce.
	companionMessengerClosed atomic.Pointer[func(holder string)]
	companionPresence        companionPresenceDebounce
	// messengerRing persists Messenger history (companion_messenger_ring.go).
	messengerRingMu sync.Mutex
	messengerRing   *companionMessengerRing
	// companionAgents, when bound by cmd/ws-mcp, computes the companion tier
	// readback (companion_agents_route.go).
	companionAgents atomic.Pointer[func() any]
	// companionBrain, when bound by cmd/ws-mcp, lazily ensures/attaches the
	// Mobile Full Lead Brain session (companion_brain_route.go).
	companionBrain atomic.Pointer[func() (CompanionBrainInfo, error)]
	// companionBrainReplyMu serializes SetCompanionBrainReplyID and
	// ClearCompanionBrainReplyIDIf across pointer publication, director reset,
	// and unread reset so an interleaved clear cannot clobber a newer Brain.
	companionBrainReplyMu sync.Mutex
	// Identity and computation fences are guarded by companionBrainReplyMu.
	companionBrainReplyGen          uint64
	companionBrainActivityTicket    uint64
	companionBrainActivityPublished uint64
	// companionBrainReplyID holds the active Brain replyID atomically for
	// lock-free Puppeteer direct observation (companion_director.go).
	companionBrainReplyID atomic.Pointer[string]
	// companionBrainReplyAfterStore is a nil-in-production test hook invoked
	// under companionBrainReplyMu right after updating companionBrainReplyID.
	companionBrainReplyAfterStore func(next string)
	// companionPersonaHook is notified (non-blocking) whenever a Soul
	// persona/preset/import write, persona approval, or companion config change
	// may alter the Brain's resolved persona head (SetCompanionPersonaChanged).
	companionPersonaHook  atomic.Pointer[func()]
	companionLevelOffHook atomic.Pointer[func()]
	// companionPuppeteerTier, when bound by cmd/ws-mcp, resolves Puppeteer's
	// harness/model/effort/provider from dashboard.companion_body_tier.
	companionPuppeteerTier atomic.Pointer[func() (CompanionPuppeteerTier, error)]
	// companionBrainStates broadcasts companion-brain-state transitions to rail streams.
	companionBrainStates companionBrainStateHub
	// companionBrainUnread counts the Brain's unread normal replies in RAM
	// and broadcasts companion-brain-unread (companion_brain_unread.go).
	companionBrainUnread companionBrainUnreadHub
	// director is the companion agent director (companion_director.go).
	director      companionDirector
	agents        AgentHost
	agentStarting atomic.Bool
	// composer is the chat composer's `!` command state (composer_exec.go).
	composer composerExec
	// userCmds is the user commands' service (composer_usercmd.go), nil until bound.
	userCmds atomic.Pointer[UserCommandService]
	// cron is the scheduled prompts' service and its per-lead revisions
	// (cron_routes.go); the service is nil until bound.
	cron cronState
	// credentials is DaemonOptions.Credentials (or a test's
	// credentialSource), nil without one.
	credentials credentialStore
	// httpAuth is the one HTTP auth service (http_auth.go) over the auth
	// directory, bound at startup to the listening port; nil without a
	// state directory.
	httpAuth                  *HTTPAuth
	accountSlots              *wscred.AccountSlotRegistry
	accountSignIn             accountSignIn
	slotSignIn                accountSlotSignIn
	slotAuthPreflight         func(harness, configDir string) error
	slotRestoreHooks          slotRestoreHooks
	slotLoginCmd              func(harness string, mode wscred.SlotLoginMode) (string, []string, error)
	setActiveSlotWithRevision func(harness, slotID string) (uint64, bool, error)
	removeSlotWithRevision    func(harness, slotID string) (uint64, bool, error)
	slotSignInTimeout         time.Duration
	harnessAuth               harnessAuthManager
	harnessAuthCmd            func(harness string, mode wscred.SlotLoginMode) (string, []string, error)
	harnessAuthTimeout        time.Duration
	piRuntime                 *wspiruntime.Manager
	onPiRuntimeChanged        func()
	piLogin                   piLoginController
	piNative                  piNativeController
	piLoginTimeout            time.Duration
	piLoginIdleTimeout        time.Duration
	piLoginDisconnectGrace    time.Duration
	piLoginCommand            func(provider string) (string, []string, error)
	accountRev                atomic.Int64
	// voice test hooks (nil in production).
	voiceBaseURLs   map[wscred.ProviderID]string
	voiceHTTPClient *http.Client
	voiceConfig     func() voiceSettings
	// voiceORModels is the memory-only OpenRouter STT catalog cache.
	voiceORModels       voiceORModelCache
	meetingMu           sync.Mutex
	meetingHub          *wsmeeting.Hub
	meetings            map[string]*voiceMeeting
	meetingsClosed      bool
	meetingDeliver      func(replyID, text string) error
	meetingAlarmPending func(replyID string) bool
	// Meeting clocks are unexported test seams; production uses real one-shot timers.
	meetingNow       func() time.Time
	meetingAfterFunc func(time.Duration, func()) func()
	leadNudges       interface {
		Start()
		Close()
	}
	broker *broker
	// mailWake is DaemonOptions.MailWake, nil without one.
	mailWake MailWaker
	// commitProvenance is DaemonOptions.CommitProvenance, nil when off.
	commitProvenance func(ctx context.Context, root string, oids []string) map[string]wsprovenance.Provenance
	// stats counts the live-update work (stream_stats.go).
	stats *streamStats
	// cache holds the renders open streams share (stream_cache.go);
	// refreshInterval is the streams' refresh tick, keepAlive their idle
	// frame's period.
	cache             *pageCache
	boardJSONPayloads boardJSONPayloadCache
	refreshInterval   time.Duration
	keepAlive         time.Duration
	// foreign is the refresh stamps' shared look at inputs no wake reports
	// (foreign_schedule.go).
	foreign *foreignSchedule
	// tracker is the tracker host, nil without one; trackerRev is the
	// revision TrackerChanged bumps and the streams send. trackerData is
	// the data revision the cached page reads are keyed by (trackerAnswers,
	// tracker_answers.go): TrackerChanged bumps it too, a change the daemon
	// applies to those answers itself (the seen marks) does not.
	tracker    TrackerHost
	trackerRev atomic.Int64
	// execHUD is the job HUD's service (SetExecJobs); execRev the revision of
	// the hosted exec job set the streams send as the opaque execjobs event
	// (ExecJobsChanged bumps it).
	execHUD                 atomic.Pointer[ExecJobsService]
	execInventory           atomic.Pointer[func() execjob.HostedInventory]
	execRev                 atomic.Int64
	lockService             atomic.Pointer[LockService]
	lockServiceMu           sync.Mutex
	lockServiceCh           chan struct{}
	lockHistory             atomic.Pointer[wslockhistory.Store]
	lockHistoryOpenMu       sync.Mutex
	lockHistoryOpen         func() (*wslockhistory.Store, error)
	lockHistoryAttempted    bool
	lockHistoryClosed       bool
	lockHistoryMu           sync.Mutex
	lockProfiles            atomic.Pointer[[]string]
	lockProfileLoadMu       sync.Mutex
	lockIdentityMu          sync.Mutex
	lockProfileFingerprints atomic.Pointer[map[string]string]
	lockIdentityEpoch       atomic.Uint64
	lockIdentityMemos       map[string]*lockIdentityMemo
	lockTransferTune        lockTransferTuneState
	localLockLanes          localLockLaneCache
	lockHistoryLanes        lockHistoryLaneCache
	trackerData             atomic.Int64
	trackerAnswers          trackerAnswers
	// entries caches rendered conversation entries per session.
	entries *entryCache
	// entryFiles caches the parsed drained entries per session (ring entries
	// stay in wslive's pinned RAM cache for active hosted sessions).
	entryFiles *entryFiles
	// snapshots caches the parsed live snapshots the pages, their refresh
	// stamps, and agent conversation re-reads read.
	snapshots *SnapshotCache
	// live is the hosted sessions' snapshot slots (live_hosted.go).
	live hostedSlots
	// inboxMu serializes the daemon's own inbox writes (sends and cancels,
	// and the answer check's record and nudge).
	inboxMu       sync.Mutex
	answerReplay  sync.Map                  // reply-id -> one active replay/retry loop
	answerPending map[string]bool           // inboxMu; absent means not yet checked at startup
	stagedReplays stagedReplays             // startup replays of staged actions (staged_actions.go)
	ackChecks     map[string]ackCheckRecord // inboxMu; SQLite-backed ack-check cache when meta != nil
	// attachPins counts in-flight staged sends' attachment names per inbox
	// dir, spared by every sweep (router_staging.go); inboxMu.
	attachPins map[string]map[string]int
	// acks runs the answer checks (ack_check.go), nil without a session
	// index.
	acks                 *ackChecker
	boardExecutionActive func(replyID string) bool
	// lan is LAN mode; tokenMu serializes minting the LAN token and the
	// localhost secret (persistedSecret) and guards both secret caches.
	lan              bool
	tokenMu          sync.Mutex
	publishedSecrets map[string]publishedSecret
	secretStates     map[string]secretState
	secretRestricted map[string]bool
	secretNow        func() time.Time
	// secretRead, secretSharing, secretRestrict, and secretRetryWait are nil in
	// production; tests set them to inject Windows sharing-violation races or
	// permission-tightening failures deterministically.
	secretRead      func(string) ([]byte, error)
	secretSharing   func(error) bool
	secretRestrict  func(string) error
	secretRetryWait time.Duration
	// auth holds bounded, ephemeral login codes and the exchange rate window.
	auth           localhostAuth
	clipboard      clipboardWriter
	memoMu         sync.Mutex          // serializes machine-global memo read/modify/write
	globalMemos    *cachedGlobalMemos  // memoMu; in-memory machine-global memo cache (0 disk reads)
	globalPanelsMu sync.Mutex          // serializes machine-global pinned panels and launch presets
	globalPanels   *cachedGlobalPanels // globalPanelsMu; in-memory cache (0 disk reads on GET)
	// labelMu and hiringMu are leaf locks ordered strictly after hireMu so
	// approveHireLocked -> CreateHireLead -> OnHired -> RecordHired never
	// reacquires hireMu.
	labelMu  sync.RWMutex
	labels   map[string]string
	hiringMu sync.RWMutex
	hiring   map[string]HiringMetadata
	// worktreeHeads is SessionAddressContext's bounded worktree ->
	// <admin>/HEAD cache (worktree_head.go); it owns its leaf mutex and its
	// zero value is ready.
	worktreeHeads worktreeHeadCache
	// latencyLog is the daemon-global slow dashboard HTTP request ring
	// (latency_log.go); its zero value is ready, so it needs no setup.
	latencyLog serverLatencyRing
	// tasks samples this machine for TaskSnapshotPath. Its zero value is ready
	// and holds nothing until a request.
	tasks wstasks.Collector
	// bootstrap is the unbootstrapped-repository prompt's cache and dismissals.
	bootstrap bootstrapPrompt
	// beforeConfigWrite runs between a config save's layer read and its
	// write (a test seam; nil in production).
	beforeConfigWrite func(key string)
	planUsage         *planUsageStore // daemon-private account usage, never credentials
	// harnesses is DaemonOptions.Harnesses.
	harnesses HarnessTraitSet
	// updates is the harness remote update check cache (updates_cache.go);
	// its zero value is ready and Close shuts it down.
	updates updatesCache
	// harnessOps serializes harness-scoped stop, update and install work per
	// harness (updates_routes.go); its zero value is ready.
	harnessOps harnessOpGate
	// harnessUpdatePlatform and harnessUpdateRun are per-daemon test seams
	// of the update routes: "" uses runtime.GOOS, nil uses
	// wsharnessupdate.Run.
	harnessUpdatePlatform string
	harnessUpdateRun      func(ctx context.Context, name, binaryPath string, preflight func() error) wsharnessupdate.Result
	// harnessInstalls owns daemon-wide install admission and retained attempts.
	// harnessInstallRun is a test seam set before serving; nil uses RunInstall.
	harnessInstalls   harnessInstallManager
	harnessInstallRun func(context.Context, string, func(string)) string
	// pprof serves the pprof routes (pprofHandler).
	pprof bool
	// buildTime is the build time /health reports; zero is unknown.
	// contentHash is the executable hash it reports; empty is unknown.
	buildTime   int64
	contentHash string
	// executable is DaemonOptions.Executable, the build the cache GC pins.
	// gcDone is closed when cacheGCLoop returns; nil when the loop is off.
	// sessionPruneEvery overrides the hourly registration prune tick in tests.
	executable        string
	gcDone            chan struct{}
	onCacheGC         func(context.Context)
	onSessionGC       SessionGC
	sessionPruneEvery time.Duration
	// devGoCache is the development-build Go cache pruner loop's state,
	// decided before Serve and joined by Close; empty in release builds.
	devGoCache devGoCacheState
	// Only the serialized cache GC loop advances this ephemeral hot-catalog cursor.
	childGC struct {
		after     int64
		progress  bool
		retryAt   time.Time
		reapRetry map[string]time.Time // detached wrapper cooldowns, independent of discovery
		// A nil result vetoes the batch, including on incomplete import.
		absent func(context.Context, []string) map[string]bool
		probe  func(string) func() bool // tests can hold the inbox inspection before lane acquisition
		remove func(string) error       // tests can pause detached cleanup outside archive locks
	}
	// rationaleCache is the owned rationale cache (nil without one); the
	// warm-up's cancel and done channel exist before Serve, like gcDone.
	rationaleCache      rationaleWarmer
	rationaleWarmCancel context.CancelFunc
	rationaleWarmDone   chan struct{}
	// rationaleCorpusCache is the caller-owned corpus cache's counters (nil
	// without one).
	rationaleCorpusCache CounterSource
	// openSystem opens a system-open route's target (systemOpen).
	openSystem func(target string) error
	// hostFiles is the host the file browser's host route acts on
	// (fs_act_route.go).
	hostFiles   *hostFiles
	browseRoots func() browseRoots
	// fsCapOnce draws fsCapSecret, the key of the HTML preview's
	// capabilities (fs_capability.go); fsNow replaces their clock in a test.
	fsCapOnce   sync.Once
	fsCapSecret []byte
	fsNow       func() time.Time
	// dragTickets holds the explorer's prepared native drags (fs_drag_route.go).
	dragTickets dragTickets
	// git reads the git handle of the roots open session pages show
	// (gitbadge.go); nil when the handle is off.
	git *gitWatcher
	// gitActing holds the roots a git drawer action runs in (gitpush.go),
	// one at a time per root; gitActMu guards it.
	gitActMu  sync.Mutex
	gitActing map[string]bool
	// worktrees reads worktree pools, nil without the routes; sizes
	// measures their worktrees' disk use (worktrees.go).
	worktrees WorktreeSource
	sizes     *sizeCache
	notes     sync.Map // project root -> *notesView, no background timer
	// rail reads the session rail's worktree lists while a page shows the
	// rail (railworktrees.go); railMsgs holds each session's last message
	// for it (railmessages.go).
	rail       *railLister
	railMsgs   *railMessages
	railInputs railInputCache
	squad      squadState // the Squad Leader projection (squad.go)
	// workspaces holds the stored workspaces, nil without them
	// (workspaces.go); wsAdmission holds rejected unregistered workspaces
	// (workspace_admission.go); pathHost is the machine whose rules read a
	// pasted folder path (workspacepath.go).
	workspaces  *workspaceStore
	wsAdmission *workspaceAdmissionStore
	pathHost    pathHost
	// layout holds the rail's shared row order, tree, and stars
	// (rail_layout.go).
	layout *railLayoutStore
	// virtualGroups holds the rail's named virtual groups and root
	// assignments in its separate T0 virtual_groups.sqlite store.
	virtualGroups *railVirtualGroupsStore
	// virtualRetain caches dormant catalog membership by catalog epoch.
	virtualRetain railVirtualRetainCache
	// hireMu serializes proposal decisions, flag changes, and rail nesting.
	hirePendingMu sync.RWMutex // leaf lock: never acquire hireMu while held
	hirePending   map[string][]RailHirePending
	hireMu        sync.Mutex
	hireNow       func() time.Time
	hireAfter     func(time.Duration) (<-chan time.Time, func())
	hireRead      func() ([]HireProposal, error)
	hireInLoop    bool // guarded by hireMu
	hireWake      chan struct{}
	hireDone      chan struct{}
	// httpAuthProposals holds durable HTTP auth secret requests
	// (http_auth_proposals.go).
	httpAuthProposals httpAuthProposalQueue
	// httpAuthNonces holds the owner's single-use form and decision nonces
	// (http_auth_nonce.go).
	httpAuthNonces httpAuthNonceStore
	// httpAuthOAuth holds the owner's in-memory interactive OAuth sign-ins
	// (http_auth_oauth_flow.go).
	httpAuthOAuth httpAuthOAuthFlows
	pollDone      chan struct{}
	// beforeUnlock is DaemonOptions.BeforeUnlock.
	beforeUnlock func()
	endLog       func()
	// files caches each session root's file list for the files route
	// (files_route.go).
	files *fileListCache
	// support serves SupportRoutePrefix, nil without the routes.
	support http.Handler
	// holders is the session holder manager, nil without the routes
	// (holders.go).
	holders           HolderHost
	boardAuditBackend BoardAuditBackend
	boardAudits       boardAuditHub
	cardOpens         cardOpenHub
	// ephemeralCalls is the in-memory EphemeralPool call log source, nil when
	// not wired (ephemeral_calls.go).
	accountChangedHook func()
	ephemeralCalls     EphemeralCallLogSource
	claudeImport       ClaudeImportBridge
	claudeImports      *claudeImportJobs
	sessionMigration   SessionMigrationBridge
	migrationGen       atomic.Uint64
	fullStopMu         sync.Mutex
	fullStopAccepted   bool
	// holderTrace is GET /holders/metrics's in-memory sample ring
	// (holders_metrics.go).
	holderTrace holderTrace
	// lockMetrics owns local host handles, history, and the joined sampler loop.
	lockMetrics *lockMetricsManager
	selfMetrics *selfMetricsManager
	// terminals are the shells on holder PTYs the session pages show, nil
	// unless the holder manager can host them (terminals.go); shell picks a
	// new one's shell.
	terminals *terminals
	shell     func() terminalShell
	// proxy builds the hosted MCP sessions (proxy.go), nil without the
	// route; proxyConns are the open ones, proxyWG counts their
	// goroutines, and proxyDraining refuses new ones once Close began.
	proxy         ProxyHandler
	proxyMu       sync.Mutex
	proxyConns    map[*proxyConn]struct{}
	proxyWG       sync.WaitGroup
	proxyDraining bool
	// httpSessions are ProxyHTTPPath's hosted sessions by token
	// (proxy_http.go), each also one of proxyConns; httpReplay numbers
	// their replayed initializes.
	httpMu       sync.Mutex
	httpSessions map[string]*httpMCPSession
	httpReplay   atomic.Uint64
	// web is the web card targets and their proxy listeners
	// (webcard_proxy.go).
	web       *webRegistry
	cardBound func(replyID string) bool
	// execJobs is DaemonOptions.ExecJobs; hostedExecJobs is
	// DaemonOptions.HostedExecJobs; hostedAgentExecJobs and
	// hostedUserExecJobs are DaemonOptions.HostedAgentExecJobs and
	// DaemonOptions.HostedUserExecJobs.
	execJobs            func() map[string]int
	hostedExecJobs      func() map[string]int
	hostedAgentExecJobs func() map[string]int
	hostedUserExecJobs  func() map[string]int
	// forgotten is DaemonOptions.SessionForgotten.
	forgotten func(replyID string)

	// meta is the single daemon-owned SQLite metadata store after cutover
	// (nil in legacy fallback); metaSnap is the startup snapshot read once
	// under dashboard.lock and released before serving requests.
	meta     *wsmeta.Store
	metaSnap *wsmeta.Snapshot

	// metaMu/metaClosed/metaWG gate /meta/* requests and in-process metadata
	// pruning so Close refuses new callers (503) and drains in-flight calls
	// before tearing down agents or metadata stores.
	metaMu     sync.RWMutex
	metaClosed bool
	metaWG     sync.WaitGroup

	// configChangedMu/configChangedClosed/configChangedWG gate /config/changed
	// requests so Close refuses new callers (503) and drains in-flight
	// invalidations before closing wsconfig watchers.
	configChangedMu        sync.RWMutex
	configChangedClosed    bool
	configChangedWG        sync.WaitGroup
	unregisterConfigNotify func()
	// onConfigChanged is a nil-in-production test seam invoked in
	// handleConfigChanged right before wsconfig.InvalidatePath.
	onConfigChanged func(path string)
	// claudeUsagePushed tracks closed/stale Claude sessions whose snapshot usage
	// was already folded into planUsage at their current (Rev, usageSeq), so
	// repeated /rail/usage walks do not re-read snapshots evicted past the cap.
	claudeUsageMu     sync.Mutex
	claudeUsagePushed map[string]claudeUsagePushKey

	// daemonBridge holds local-viewer shell tab heartbeats, per-tab push
	// channels, and pending 1-click confirmations / bridge replies (daemon_bridge.go).
	daemonBridge                  daemonBridge
	daemonConfirmTimeout          time.Duration
	daemonCurlTimeout             time.Duration
	screenshotAuth                screenshotAuthState
	screenshotPlaywrightModule    string
	daemonScreenshotNativeTimeout time.Duration
	daemonScreenshotRenderTimeout time.Duration

	closeOnce sync.Once
	stopOnce  sync.Once // guards close(stop): Close and the startup rollback
	stop      chan struct{}
	done      chan struct{}
}

// HealthInfo is the /health answer.
type HealthInfo struct {
	Service   string `json:"service"`
	Version   string `json:"version"`
	PID       int    `json:"pid"`
	Port      int    `json:"port"`
	StartedAt string `json:"started_at"`
	// LAN reports LAN mode; an older daemon omits it, which reads as off.
	LAN bool `json:"lan"`
	// BuildTime is the daemon's ws-mcp build time in Unix milliseconds
	// (ExecutableBuildTime); an older daemon omits it, which reads as older
	// than any known build.
	BuildTime int64 `json:"build_time,omitempty"`
	// ContentHash is the sha256 of the daemon's executable. At an equal
	// version it decides whether the build time matters at all: the same
	// content is the same build, whatever the file's mtime (each plugin
	// install is its own copy of one binary). An older daemon omits it.
	ContentHash string `json:"content_hash,omitempty"`
	// RemoteBridge is the remote bridge's coarse state; an older daemon, and
	// one without a bridge lifecycle, omits it.
	RemoteBridge *RemoteBridgeHealth `json:"remote_bridge,omitempty"`
}
