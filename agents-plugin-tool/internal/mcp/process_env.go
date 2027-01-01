package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/gitbatch"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wschat"
	"github.com/kang-sw/devenv/internal/wscodeindex"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscron"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsdoc"
	"github.com/kang-sw/devenv/internal/wsdostate"
	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsharnessenv"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsnote"
	"github.com/kang-sw/devenv/internal/wspathenv"
	"github.com/kang-sw/devenv/internal/wsrationale"
	"github.com/kang-sw/devenv/internal/wsrationalecache"
	"github.com/kang-sw/devenv/internal/wsredact"
	"github.com/kang-sw/devenv/internal/wsremote"
	"github.com/kang-sw/devenv/internal/wsrsrc"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// process_env.go is the per-caller process context of a Server. A stdio
// server built with NewServer serves the process it runs in, so its
// environment, PID, and debug ring are the process's own. A server the
// dashboard daemon builds for one proxy connection serves another process:
// the launcher that holds the harness's stdio. Everything that used to be a
// process-global read (os.Getenv, os.Getpid, the debug ring) goes through
// the accessors here, so two connections hosted by one daemon never see each
// other's environment and never fall back to the daemon's own.

// ExtChatHost bridges trusted session policy and the shared chat service.
type ExtChatHost interface {
	ExtChatService() *wschat.Service
	ExtChatAccess(replyID string) []string
	ExtChatSessionLabel(replyID string) string
	ExtChatPlugins(allowlist []string) []wsdashboard.ExtChatPluginInfo
}

var _ ExtChatHost = (*wsdashboard.Daemon)(nil)

// ServerOptions configures a Server for one caller process.
type ServerOptions struct {
	// WebResearchMemo enables a one-second admission window for daemon servers.
	WebResearchMemo bool
	SessionRecords  *SessionRecordCaches
	// Endpoint supplies the hosting daemon endpoint; nil keeps file discovery.
	Endpoint wsdashboard.EndpointProvider
	// RegistrationLookup serves daemon-indexed raw rows; misses read the file.
	RegistrationLookup func(dir, replyID string) (wsdashboard.Registration, bool)
	// DoStates is daemon-owned; servers only close their own fallback registry.
	DoStates *wsdostate.DoStateStores
	// GeneratedPathTokens borrows the daemon's metadata store. A nil option
	// selects the process-wide fallback for standalone and legacy servers.
	GeneratedPathTokens generatedPathTokenStore
	// RationaleCache is the daemon's rationale.query commit cache, owned and
	// closed by the daemon. nil on a daemon-hosted server (Live set) means no
	// cache; a standalone server creates and owns one on its first query.
	RationaleCache *wsrationalecache.Manager
	// RationaleCorpusCache is the daemon's rationale.query corpus/BM25 cache
	// (wsrationale.CorpusCache), owned and cleared by the daemon alongside
	// RationaleCache. nil on a daemon-hosted server (Live set) means
	// uncached; a standalone server creates and owns one on its first
	// default/path/text query and clears it on Close. Pickaxe and site
	// queries never consult it.
	RationaleCorpusCache *wsrationale.CorpusCache
	// CodeIndex is the daemon's code index manager, owned and closed by the
	// daemon and shared by every hosted server (one store handle and queue
	// per clone, one parse cap). nil on a daemon-hosted server (Live set)
	// means no code index; a standalone server creates and owns one on its
	// first code index query and closes it on Close.
	CodeIndex *wscodeindex.Manager
	// CallTracker is the daemon's call tracker, shared by every hosted server;
	// nil tracks nothing.
	CallTracker *CallTracker
	// AuditSink receives inner ws/do call envelopes. Append must honor the wsaudit.Sink non-blocking contract.
	AuditSink wsaudit.Sink
	// LiveTokens supplies the daemon's live credentials, masked by exact value
	// in ws/do previews and sent mail. Set for every daemon-hosted connection,
	// workers included: it does not follow Agents. Nil masks none.
	LiveTokens wsredact.LiveLookup
	// BoardOwner identifies daemon-owned servers even before the dashboard binds.
	// Only the daemon and its internal servers admit board tools.
	BoardOwner bool
	// Boards is the daemon's shared whiteboard authority.
	Boards *WhiteboardStores
	// WhiteboardSeen is the daemon-shared RAM-only ask visibility tracker.
	WhiteboardSeen *WhiteboardSeen
	// LeadDelegationGate shares the RAM-only compaction-window nudge budget.
	LeadDelegationGate *LeadDelegationGate
	// PrepareRunner shares per-session prepare turn order and history across
	// the daemon's connections. Nil gives the server its own.
	PrepareRunner *PrepareRunner

	// WorkflowMode is a trusted explicit pin for the connection's workflow
	// mode: daemon token resolution (ProxyHello.WorkflowMode), a launch
	// capture threaded through a render callback, or a test. A valid id
	// (wsflowmode.ModeWSFlow or ModeVanilla) wins verbatim on every
	// surface; empty leaves capture to the first workflowMode() read
	// (see planWorkflowMode): true hosted, worker, and synthetic render
	// connections keep the wsflow default (a hiding launch env still
	// narrows), while standalone servers resolve the scoped
	// workflow.mode once. Never populated from wire or tool input.
	WorkflowMode wsflowmode.ModeID
	// Root is the repository root the server resolves tool roots from.
	Root string
	// Version is the ws-mcp version reported to the client.
	Version string
	// SourceCommit is the build's source commit; empty means "dev".
	SourceCommit string
	// Env is the caller process's environment as "KEY=value" entries. nil
	// means this process's own environment, read live on every access (the
	// stdio path); a non-nil slice, even an empty one, is the whole
	// environment the server sees.
	Env []string
	// OwnerPID is the PID that owns the server's mailbox presence and
	// listening markers: the launcher a proxy connection belongs to. Zero
	// means this process.
	OwnerPID int
	// Harness is the harness kind the caller reported, when known; the
	// server still detects it from the initialize handshake.
	Harness string
	// Diag receives the server's diagnostics (a rejected config manifest at
	// construction, a hosted session it could not confirm); nil means stderr.
	Diag io.Writer
	// Live is the dashboard daemon hosting this server: the dashboard live
	// layer hands each session's snapshot to it in memory, and writes the
	// snapshot file only for recovery (live_snapshot.go). nil is the direct
	// path, a ws-mcp in its own process, which writes the file and nudges.
	Live wsdashboard.LiveHost
	// Agents is the dashboard daemon's runner for spawning and reading
	// conversations. It is nil on the direct path.
	Agents AgentHost
	// WebResearch runs isolated research for leads and workers independently
	// of the delegation handle.
	WebResearch WebResearchHost
	// Companion is the dashboard daemon's in-memory companion embodiment and
	// phone messenger host. When nil and Live implements CompanionHost,
	// NewServerWithOptions binds Live automatically.
	Companion CompanionHost
	// CompanionDelegation bridges ws/companion.delegate_work and
	// ws/delegation.report to the daemon's in-memory delegation runtime.
	CompanionDelegation CompanionDelegationHost
	// DaemonControl is the dashboard daemon's local loopback curl and multi-tab
	// confirmation bridge host. When nil and Live implements DaemonControlHost,
	// NewServerWithOptions binds Live automatically.
	DaemonControl DaemonControlHost
	// CardOpen opens dashboard cards for session.open_card. When nil and Live
	// implements CardOpenHost, NewServerWithOptions binds Live automatically.
	CardOpen CardOpenHost
	// DashboardControlAccess snapshots whether this hosted lead opted into
	// ws/daemon.* at MCP token attach (ProxyHello.DashboardControlAccess).
	// Honored only when Conversation is set.
	DashboardControlAccess bool
	// ComputerUseAccess and ComputerUseRemoteAccess snapshot the local and
	// remote desktop grants at MCP token attach (in-process ProxyHello only);
	// ws/computer_use is listed when either was on and the live gate passes.
	ComputerUseAccess       bool
	ComputerUseRemoteAccess bool
	ComputerUse             ComputerUseHost
	// CurlHost and CurlAccessReader are independent trusted daemon/runner seams.
	// Discovery and execution read live access, never a hello snapshot.
	CurlHost         CurlHost
	CurlAccessReader CurlAccessReader
	// Conv is the dashboard daemon's conversation history search/read/reveal
	// host. When nil and Live implements ConvHost, NewServerWithOptions binds
	// Live automatically.
	Conv ConvHost
	// Transcript is the dashboard daemon's caller-scoped transcript
	// search/read host. When nil and Live implements TranscriptHost,
	// NewServerWithOptions binds Live automatically.
	Transcript TranscriptHost
	// Studio is the Rig Studio pack host; nil binds Live when it implements StudioHost.
	Studio StudioHost
	// ConvHistoryAccess is the process start-time snapshot of the bound hosted
	// lead's conv_history_access flag (wsdashboard.ProxyHello.ConvHistoryAccess),
	// gating whether conv.* tools appear in tools/list and agy DirectTools.
	ConvHistoryAccess bool
	ExtChat           ExtChatHost
	ExtChatAccess     []string // trusted token-resolved process-start discovery snapshot
	// EphemeralPool is the dashboard daemon's shared lightweight ephemeral
	// harness pool used by opt-in dynamic tier routing on agent.spawn. Nil
	// leaves dynamic tier routing inert (static fallback).
	EphemeralPool *wsagent.EphemeralPool
	// AgentBackends exposes the dashboard daemon's registered backend
	// descriptors without granting the lead runner handle (Agents). Set for
	// every daemon-hosted connection, including token-forwarding workers, so
	// each connection resolves its backend descriptor and profiles.
	AgentBackends AgentBackendRegistry
	// CallerBinding is the daemon runner's read-only, memory-only check of
	// the caller this connection is authenticated as (CallerBindingReader).
	// Set for every daemon-hosted connection, token-forwarding workers
	// included; nil falls back to Agents when it implements the check.
	CallerBinding CallerBindingReader
	// RecordReader is the daemon runner's read-only, memory-only agent record
	// lookup (AgentRecordReader). Set for every daemon-hosted connection,
	// token-forwarding workers included; nil falls back to Agents when it
	// implements the check, or to the authenticated daemon /meta/* client on
	// out-of-daemon processes.
	RecordReader AgentRecordReader
	// WorktreeChildren exposes the daemon's read-only bound-child query for
	// worktree.release without granting the lead runner handle (Agents).
	WorktreeChildren WorktreeChildrenReader
	// Notes is the daemon's shared presentation cache; nil on standalone servers.
	Notes *wsnote.Cache
	// Exec returns the daemon's hosted exec jobs, read at each call: the
	// daemon binds them just after it starts serving. nil (or a nil result)
	// on the direct path and on a daemon that could not open their store:
	// legacy exec launches then keep the file-backed path and the hosted
	// exec tools refuse.
	Exec func() *execjob.Hosted
	// Cron returns the daemon's scheduler, read at each call like Exec; nil
	// (or a nil result) on the direct path and on a daemon whose schedule
	// store could not open, where the cron tool refuses.
	Cron func() *wscron.Scheduler
	// UserCommands returns the daemon's user commands, read at each call like
	// Exec; nil (or a nil result) on the direct path and on a daemon whose
	// store could not open, where the user command tools are neither listed
	// nor served.
	UserCommands func() UserCommandHost
	// UserCommandsDiscovery is UserCommands for the tool list and the schema and
	// manual discovery only: it may wait (bounded) for a daemon that is still
	// starting to settle its user commands, which a registration or withdrawal
	// never does (those read UserCommands and refuse while it is nil). nil uses
	// UserCommands.
	UserCommandsDiscovery func() UserCommandHost
	// UserAlerts dispatches user attention alerts through the daemon; nil uses
	// the authenticated loopback endpoint for external CLI leads.
	UserAlerts UserAlertHost
	// Conversation is the hosted conversation a per-session token bound
	// this connection to (wsdashboard.ProxyHello.Conversation); empty for a
	// launcher connection. Only it attributes hosted exec jobs: a supplied
	// session_key grants a root, never ownership.
	Conversation string
	// WorkerMCP is the trusted runtime binding of a token-resolved worker
	// session (wsdashboard.ProxyHello.WorkerMCP): dispatch admission for
	// tools/call and, for forwarding workers only, the current credential
	// lookup. Credentials is present only for forwarding workers and
	// yields that worker's current capability; local-only workers carry
	// Admit with nil Credentials. In-process only, never decoded from a
	// hello; nil keeps ordinary behavior.
	WorkerMCP *wsdashboard.WorkerMCPBinding
	// RouterExplore is a deny-only launch fact supplied by the daemon.
	RouterExplore bool
	// FileWrites is the bound session's filesystem context and durable
	// intent recorder. A launcher hello never supplies it.
	FileWrites *FileWriteSession
	// ConnectionCwd is the daemon-accepted /mcp hello cwd of this
	// connection (wsdashboard.ProxyHello.Cwd): the launcher's working
	// directory when the daemon accepted it. It is a launch fact for the
	// split-base guard only, never a tool argument; empty is unknown.
	ConnectionCwd    string
	RecordExecLaunch func(context.Context, execjob.ModelLaunch) (bool, error)
	// ApprovalStrategy reads the live strategy of the token-bound process, never tool arguments.
	ApprovalStrategy func() string
	// ExecCutover is the bound conversation's harness when its process
	// launched under the exec cutover (wsdashboard.ProxyHello.ExecCutover);
	// empty otherwise and on every launcher connection.
	ExecCutover string
	// NativeReadsRemoved is a trusted process-launch discovery fact, carried
	// only with Conversation; never inferred from live file write authority.
	NativeReadsRemoved bool
	// MailGroups keeps the audiences of fan-out sends for mailbox.recipients;
	// nil is this process's shared store, which every connection a daemon
	// hosts uses.
	MailGroups *MailGroupStore
	// MailLabels resolves a mail sender's display label from its reply-id
	// (the daemon's agent and session views); nil shows addresses only.
	MailLabels MailLabelFunc
	// RemotePeers and RemoteClaims are daemon-owned hooks. Nil keeps local-only behavior.
	RemotePeers  wsremote.PeerHooks
	RemoteClaims wsremote.ClaimHook
}

// procEnv is a snapshot of one process's environment.
type procEnv struct {
	list  []string
	byKey map[string]string
}

func newProcEnv(list []string) *procEnv {
	e := &procEnv{list: append([]string(nil), list...), byKey: make(map[string]string, len(list))}
	for _, kv := range list {
		key, value, ok := strings.Cut(kv, "=")
		if !ok || key == "" {
			continue
		}
		if runtime.GOOS == "windows" {
			key = strings.ToUpper(key)
		}
		e.byKey[key] = value
	}
	return e
}

func (e *procEnv) get(key string) string {
	if runtime.GOOS == "windows" {
		key = strings.ToUpper(key)
	}
	return e.byKey[key]
}

// EnvFromMap turns an environment map into the "KEY=value" list
// ServerOptions.Env takes, in a stable order.
func EnvFromMap(env map[string]string) []string {
	out := make([]string, 0, len(env))
	for key, value := range env {
		out = append(out, key+"="+value)
	}
	sortStrings(out)
	return out
}

func sortStrings(list []string) {
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && list[j] < list[j-1]; j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
}

// NewServerWithOptions builds a server for the process opts describes.
func NewServerWithOptions(opts ServerOptions) *Server {
	commit := opts.SourceCommit
	if commit == "" {
		commit = "dev"
	}
	diag := opts.Diag
	if diag == nil {
		diag = os.Stderr
	}
	s := &Server{root: filepath.Clean(opts.Root), version: opts.Version, sourceCommit: commit, ownerPID: opts.OwnerPID, diag: diag, dispatchBlock: wsdoc.DispatchBlockForEnv}
	s.approvalStrategy = opts.ApprovalStrategy
	s.auditSink = opts.AuditSink
	s.liveTokens = opts.LiveTokens
	s.live.host = opts.Live
	s.notes = opts.Notes
	s.mailGroups = opts.MailGroups
	if s.mailGroups == nil {
		s.mailGroups = processMailGroups()
	}
	s.mailLabels = opts.MailLabels
	s.remotePeers, s.remoteClaims = opts.RemotePeers, opts.RemoteClaims
	if opts.Env != nil {
		s.env = newProcEnv(opts.Env)
		logPath := strings.TrimSpace(s.env.get(envDebugLog))
		s.debug = &debugRing{logPath: func() string { return logPath }}
		s.dashboard.cacheHome = s.env.get(wsstate.EnvCacheHome)
	} else {
		s.debug = processDebug
	}
	s.inflightDone = make(chan struct{})
	s.drainCtx, s.drainCancel = context.WithCancel(context.Background())
	s.sessions = newSessionStore()
	s.sessions.records = opts.SessionRecords
	// Plan the workflow mode now (pins only, no I/O); an unpinned server
	// resolves hosted-vs-configured once at its first workflowMode()
	// read, after construction has bound its conversation.
	s.planWorkflowMode(opts)
	s.webResearchMemoEnabled = opts.WebResearchMemo
	s.registrationLookup = opts.RegistrationLookup
	s.endpoint = opts.Endpoint
	s.doStates = opts.DoStates
	s.generatedPathTokens = opts.GeneratedPathTokens
	s.rationaleCache = opts.RationaleCache
	s.rationaleCorpus = opts.RationaleCorpusCache
	s.rationaleCacheHosted = opts.Live != nil
	s.codeIndex = opts.CodeIndex
	s.codeIndexHosted = opts.Live != nil
	s.callTracker = opts.CallTracker
	s.leadDelegationGate = opts.LeadDelegationGate
	if s.leadDelegationGate == nil {
		s.leadDelegationGate = fallbackLeadDelegationGate
	}
	s.whiteboardSeen = opts.WhiteboardSeen
	if s.whiteboardSeen == nil {
		s.whiteboardSeen = fallbackWhiteboardSeen
	}
	s.boardOwner = opts.BoardOwner
	if opts.BoardOwner {
		s.sessions.boards = opts.Boards
	}
	s.sessions.cacheHome = s.getenv(wsstate.EnvCacheHome)
	s.declared = loadDeclaredConfig(s.getenv(envConfigManifests))
	s.agentBackendSource = opts.AgentBackends
	for _, rejected := range s.declared.rejected {
		fmt.Fprintf(diag, "ws-mcp: config manifest rejected: %s\n", rejected)
		s.debugEvent("config.manifest_rejected", map[string]any{"manifest": rejected})
	}
	if opts.Harness != "" {
		s.observeHarness("hello", opts.Harness)
	}
	s.agents = opts.Agents
	if s.agents != nil {
		// Only agent hosts can dispatch a sidecar. Keep package loading
		// and its diagnostics out of standalone stdio startup.
		s.boardSidecarPromptBase = processBoardSidecarPromptBase()
	}
	s.webResearch = opts.WebResearch
	s.companion = opts.Companion
	if s.companion == nil && opts.Live != nil {
		if host, ok := opts.Live.(CompanionHost); ok {
			s.companion = host
		}
	}
	s.companionDelegation = opts.CompanionDelegation
	s.daemonControl = opts.DaemonControl
	if s.daemonControl == nil && opts.Live != nil {
		if host, ok := opts.Live.(DaemonControlHost); ok {
			s.daemonControl = host
		}
	}
	s.cardOpen = opts.CardOpen
	if s.cardOpen == nil && opts.Live != nil {
		if host, ok := opts.Live.(CardOpenHost); ok {
			s.cardOpen = host
		}
	}
	s.conv = opts.Conv
	if s.conv == nil && opts.Live != nil {
		if host, ok := opts.Live.(ConvHost); ok {
			s.conv = host
		}
	}
	s.transcript = opts.Transcript
	if s.transcript == nil && opts.Live != nil {
		if host, ok := opts.Live.(TranscriptHost); ok {
			s.transcript = host
		}
	}
	s.studio = opts.Studio
	if s.studio == nil && opts.Live != nil {
		if host, ok := opts.Live.(StudioHost); ok {
			s.studio = host
		}
	}
	s.ephemeralPool = opts.EphemeralPool
	s.prepareRunner = opts.PrepareRunner
	s.onPrepareReset = s.notifyPrepareRunner
	s.extChat = opts.ExtChat
	s.computerUse = opts.ComputerUse
	s.curlHost, s.curlAccessReader = opts.CurlHost, opts.CurlAccessReader
	s.exec, s.conversation = opts.Exec, opts.Conversation
	s.workerMCP = opts.WorkerMCP
	s.connectionCwd = opts.ConnectionCwd
	s.cron = opts.Cron
	s.userCommands, s.userCommandsDiscovery = opts.UserCommands, opts.UserCommandsDiscovery
	s.userAlerts = opts.UserAlerts
	if s.conversation != "" {
		s.execCutover = opts.ExecCutover
		s.nativeReadsRemoved = opts.NativeReadsRemoved
		s.dashboardControlEffective = opts.DashboardControlAccess
		s.computerUseListed = opts.ComputerUseAccess || opts.ComputerUseRemoteAccess
		s.convHistoryListed = opts.ConvHistoryAccess
		s.extChatListed = slices.Clone(opts.ExtChatAccess)
		slices.Sort(s.extChatListed)
		s.extChatListed = slices.Compact(s.extChatListed)
		for _, plugin := range s.extChatListed {
			if wsext.ValidatePluginID(plugin) != nil {
				s.extChatListed = nil
				break
			}
		}
		if len(s.extChatListed) == 0 {
			s.extChatListed = nil
		}
		s.recordExecLaunch = opts.RecordExecLaunch
		if opts.FileWrites != nil {
			binding := *opts.FileWrites
			s.fileWrites = &binding
		}
	}
	s.callerBinding = opts.CallerBinding
	if s.callerBinding == nil && opts.Agents != nil {
		if binding, ok := opts.Agents.(CallerBindingReader); ok {
			s.callerBinding = binding
		}
	}
	s.recordReader = opts.RecordReader
	if s.recordReader == nil && opts.Agents != nil {
		if reader, ok := opts.Agents.(AgentRecordReader); ok {
			s.recordReader = reader
		}
	}
	workerKey := s.getenv(wsagent.EnvAgentSessionKey)
	s.routerExplore = opts.RouterExplore || wsagent.IsRouterExploreKey(workerKey) || s.isRouterExplore(s.conversation)
	if opts.RouterExplore {
		s.routerBoard = s.sessions.boards.routerWorker(workerKey)
	}
	if s.routerExplore && !opts.RouterExplore {
		// A launch projection can name the conversation. Keep its restrictions,
		// but only a token-resolved hello can authenticate the private caller.
		s.conversation = ""
	}
	s.worktreeChildren = opts.WorktreeChildren
	if s.worktreeChildren == nil && opts.Agents != nil {
		if reader, ok := opts.Agents.(WorktreeChildrenReader); ok {
			s.worktreeChildren = reader
		}
	}
	s.startWorkerFeed()
	return s
}

// getenv reads one variable of the caller process's environment.
func (s *Server) getenv(key string) string {
	if s.env == nil {
		return os.Getenv(key)
	}
	return s.env.get(key)
}

// Getenv is getenv for the command layer that hosts proxy connections.
func (s *Server) Getenv(key string) string { return s.getenv(key) }

// environ is the environment every subprocess a tool starts runs under: the
// caller process's whole environment, without a worker's daemon credentials.
// In-process credential reads go through getenv, which stays raw.
func (s *Server) environ() []string {
	var env []string
	if s.env == nil {
		env = wspathenv.DarwinFallback(os.Environ())
	} else {
		env = wspathenv.DarwinFallback(append([]string(nil), s.env.list...))
	}
	if wsharnessenv.IsWorker(env) {
		return wsharnessenv.WorkerExec(env)
	}
	return env
}

// Environ is environ for the command layer.
func (s *Server) Environ() []string { return s.environ() }

// pid is the PID that owns this server's presence records and markers.
func (s *Server) pid() int {
	if s.ownerPID > 0 {
		return s.ownerPID
	}
	return os.Getpid()
}

// configOptions anchors wsconfig at the caller's WS_CONFIG_HOME and
// WS_CACHE_HOME rather than this process's.
func (s *Server) configOptions() wsconfig.Options {
	return wsconfig.Options{ConfigHome: s.getenv(wsconfig.EnvConfigHome), CacheHome: s.getenv(wsstate.EnvCacheHome), Env: s.environ()}
}

// stateOptions anchors wsstate at the caller's WS_CACHE_HOME.
func (s *Server) stateOptions() wsstate.Options {
	return wsstate.Options{CacheHome: s.getenv(wsstate.EnvCacheHome), Env: s.environ()}
}

// execStore is the exec-job store under the caller's cache home and
// environment. Its reads mask the daemon's live credentials.
func (s *Server) execStore() execjob.Store {
	return execjob.Store{State: s.stateOptions(), LiveTokens: s.liveTokens}
}

// mailboxPaths anchors the mailbox stores, reply registry, and listening
// markers at the caller's config and cache homes.
func (s *Server) mailboxPaths() wsmailbox.Paths {
	return wsmailbox.Paths{Config: s.configOptions(), State: s.stateOptions()}
}

// gitClient is the git client whose subprocesses run under the caller's
// environment.
func (s *Server) gitClient() wsgit.Client {
	return wsgit.Client{Runner: s.gitRunner()}
}

// gitRunner is the git runner whose subprocesses run under the caller's
// environment, for the call sites that take a bare wsgit.Runner.
func (s *Server) gitRunner() wsgit.ExecRunner {
	return wsgit.ExecRunner{Environ: s.environ}
}

// rationaleGitRunner is the git runner for rationale.query, binding process
// trees via gitbatch and capping streaming/output diagnostics.
func (s *Server) rationaleGitRunner() wsgit.Runner {
	if s.rationaleRunner != nil {
		return s.rationaleRunner
	}
	return wsgit.ExecRunner{Environ: s.environ, Output: gitbatch.RunOutput, Stream: gitbatch.RunStream}
}

// rsrcRoot selects build-owned resources using package identity, never the
// caller's resource path. The dev checkout is read from the daemon process by
// wspackage, not from this connection's environment.
func (s *Server) rsrcRoot() (fs.FS, error) {
	return wsrsrc.PackageResources(s.getenv("WS_MCP_NAMESPACE"))
}

func (s *Server) skillsRoot() (fs.FS, error) {
	return wsrsrc.PackageSkills(s.getenv("WS_MCP_NAMESPACE"))
}

func envFlagOn(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// noDashboardMode reports whether the caller's envNoDashboard turns the
// dashboard off.
func (s *Server) noDashboardMode() bool { return envFlagOn(s.getenv(envNoDashboard)) }

// hostedRowPoll and hostedRowWait pace the wait for a hosted session's
// registration to name its harness process (resolveHostedSession).
var (
	hostedRowPoll = 100 * time.Millisecond
	hostedRowWait = 3 * time.Second
)

// hostedSessionKey is the daemon-minted lead key of the session this server
// serves, when the dashboard daemon hosts that session; empty for every
// other caller. It is resolved at the first call and never again: a server
// that resolved as an ordinary one stays one, whatever the registration
// says later.
func (s *Server) hostedSessionKey() string {
	s.hostedOnce.Do(func() { s.hostedKey = s.resolveHostedSession() })
	return s.hostedKey
}

// resolveHostedSession uses the authenticated conversation when present.
// A launcher can inherit the hosted variables from an ancestor, so without
// token authentication it must prove that its own harness is the dedicated
// process named by the registration.
//
//   - envHostedSession off, or no key, row path, or harness PID: not hosted.
//     The harness PID comes from the launcher, so a ws-mcp started without
//     it is never hosted.
//   - shared holder: only the authenticated conversation can identify it.
//   - dedicated host_pid equal to the harness PID: hosted.
//   - host_pid another process: not hosted, silently. The variables were
//     inherited.
//   - host_pid zero or absent, or the row unreadable: the daemon writes the
//     PID right after it starts the harness, so this waits hostedRowWait
//     for it, then gives up with one warning.
func (s *Server) resolveHostedSession() string {
	if !envFlagOn(s.getenv(envHostedSession)) {
		return ""
	}
	key := strings.TrimSpace(s.getenv(envHostedSessionKey))
	// A daemon-authenticated HTTP MCP connection (durable or external) already
	// bound s.conversation from its per-session token; when its key's reply-id
	// matches that authenticated conversation, honor it directly even when the
	// durable process has no separate OS harness PID (OwnerPID == 0).
	if s.conversation != "" {
		if key != "" && wsmailbox.ReplyID(key) == s.conversation {
			return key
		}
		// Never fall back to PID equality across authenticated conversations.
		return ""
	}
	row := strings.TrimSpace(s.getenv(envHostedSessionRow))
	harness := s.harnessPID()
	if key == "" || row == "" || harness <= 0 {
		return ""
	}
	deadline := time.Now().Add(hostedRowWait)
	for {
		switch reg := readHostedRow(row); {
		case reg.SharedHolderID != "":
			return ""
		case reg.HostPID == harness:
			return key
		case reg.HostPID > 0:
			return ""
		}
		if !time.Now().Before(deadline) {
			break
		}
		time.Sleep(hostedRowPoll)
	}
	diag := s.diag
	if diag == nil {
		diag = os.Stderr
	}
	fmt.Fprintf(diag, "ws-mcp: %s is set, but %s named no harness process within %s; serving an ordinary session\n", envHostedSession, row, hostedRowWait)
	s.debugEvent("hosted_session.unconfirmed", map[string]any{"row": row, "harness_pid": harness})
	return ""
}

// readHostedRow returns the zero registration while the row is unavailable.
func readHostedRow(path string) wsdashboard.Registration {
	raw, err := os.ReadFile(path)
	var row wsdashboard.Registration
	if err != nil || json.Unmarshal(raw, &row) != nil {
		return wsdashboard.Registration{}
	}
	return row
}

// DropHarnessSessionEnv removes from this process's environment the
// variables that tie a ws-mcp to one harness session or spawned worker:
// the hosted-session variables, the harness PID, a hosted session's ws-mcp
// credentials, and a spawned worker's permission level, tool allowlist,
// dashboard flag, forwarding token, endpoint, configuration session key, and
// worker marker.
// The dashboard daemon calls it at start. Its environment is that of
// whichever session's launcher started it, and the conversations it spawns,
// with the ws-mcp each attaches without a launcher, would otherwise read
// that session's as their own, reach its server with its token, or inherit
// a read-only worker's authority gate.
func DropHarnessSessionEnv() {
	for _, name := range []string{envHostedSession, envHostedSessionKey, envHostedSessionRow, envHarnessPID, wsagent.EnvMCPSessionURL, wsagent.EnvMCPSessionToken, wsagent.EnvPermissionLevel, wsagent.EnvAllowedTools, wsagent.EnvNoDashboard, wsagent.EnvPiToken, wsagent.EnvPiEndpoint, wsagent.EnvAgentSessionKey, wsharnessenv.WorkerMarker} {
		_ = os.Unsetenv(name)
	}
}

// DashboardApplies reports whether this server's caller takes part in the
// dashboard at all: a loaded manifest declares the dashboard keys and the
// caller does not set WS_MCP_NO_DASHBOARD. A caller outside it has no say
// over the daemon (its global dashboard.lan_enabled reads as the manifest
// default, not as a decision).
func (s *Server) DashboardApplies() bool { return s.dashboardDeclared() && !s.noDashboardMode() }

// GlobalConfigPath is the global config file this server's caller reads,
// anchored at its WS_CONFIG_HOME.
func (s *Server) GlobalConfigPath() (string, error) {
	return wsconfig.GlobalPath(s.configOptions())
}

// noAgentMode reports whether the caller runs the agentless profile.
func (s *Server) noAgentMode() bool { return envFlagOn(s.getenv(envNoAgent)) }

// runtimeNamespace is the caller's tool namespace, "ws" by default. A
// connection whose sessions reach ws only as the daemon's own server
// (connectionDescriptor.playbookCommands) names that server, whatever
// package serves it: its host lists the tools under that name.
func (s *Server) runtimeNamespace() string {
	if s.connectionDescriptor().playbookCommands {
		return wsagent.ReservedMCPServer
	}
	if value := strings.TrimSpace(s.getenv(envNamespace)); value != "" {
		return value
	}
	return "ws"
}

// skillRef names the lead skill name as the caller invokes it: the
// namespaced skill (ws:lead-run), or, on a connection whose sessions have no
// ws skills (connectionDescriptor.playbookCommands), the dashboard command
// that runs its playbook (/lead-run).
func (s *Server) skillRef(name string) string {
	if s.connectionDescriptor().playbookCommands {
		return "/" + name
	}
	return s.runtimeNamespace() + ":" + name
}

// namespaced resolves a "{{ns}}" text (whiteboard_text.go): "{{ns}}:<skill>"
// through skillRef, every other "{{ns}}" to the runtime namespace.
func (s *Server) namespaced(text string) string {
	if s.connectionDescriptor().playbookCommands {
		text = strings.ReplaceAll(text, "{{ns}}:", "/")
	}
	return withNamespace(text, s.runtimeNamespace())
}

// cliCommandName is CLICommandName for the caller process.
func (s *Server) cliCommandName() string { return CLICommandNameFrom(s.getenv) }

// explicitAllowedTools parses the caller's WS_MCP_ALLOWED_TOOLS allowlist;
// nil means no allowlist.
func (s *Server) explicitAllowedTools() map[string]bool {
	return parseAllowedTools(s.getenv(envAllowedTools))
}

// requestStarted counts one request in flight; the returned func ends it.
// A draining server refuses it, so a request that arrives after the daemon
// began shutting down never starts work the proxy will have to abandon.
func (s *Server) requestStarted() (done func(), ok bool) {
	s.inflightMu.Lock()
	defer s.inflightMu.Unlock()
	if s.draining {
		return nil, false
	}
	s.inflight++
	return func() {
		s.inflightMu.Lock()
		defer s.inflightMu.Unlock()
		s.inflight--
		if s.inflight == 0 && s.draining {
			s.signalIdle()
		}
	}, true
}

// stopRequestAdmission closes admission without canceling active requests.
// inflightMu owns both the idle channel and the transition to draining. The
// constructor supplies the channel; skeletal servers may need it initialized.
func (s *Server) stopRequestAdmission() <-chan struct{} {
	s.inflightMu.Lock()
	defer s.inflightMu.Unlock()
	if s.inflightDone == nil {
		s.inflightDone = make(chan struct{})
	}
	s.draining = true
	if s.inflight == 0 {
		s.signalIdle()
	}
	return s.inflightDone
}

// signalIdle requires inflightMu and an initialized inflightDone. Drain,
// Close, and the last admitted request may all signal the same idle state.
func (s *Server) signalIdle() {
	select {
	case <-s.inflightDone:
	default:
		close(s.inflightDone)
	}
}

// drainContext ends when Drain begins. A tool call that blocks for a
// deadline of its own (exec.result with timeout_seconds) waits on it, so
// the drain cancels the wait at once and the call answers with the state
// it found, rather than holding the daemon for the rest of its deadline.
func (s *Server) drainContext() context.Context {
	if s.drainCtx == nil {
		return context.Background()
	}
	return s.drainCtx
}

// Drain stops the server taking new requests, cancels the long waits in
// flight (drainContext), and waits for the requests in flight to finish,
// or for ctx to end. It reports whether the server went idle. The caller
// closes the stream afterwards; ServeStdio returns then.
func (s *Server) Drain(ctx context.Context) bool {
	if s.drainCancel != nil {
		s.drainCancel()
	}
	done := s.stopRequestAdmission()
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	}
}

// Close releases what a server holds beyond its serve loop: the dashboard
// live sessions (a hosted one flushes its snapshot file and releases the
// daemon's copy), the dashboard nudge sender's goroutine, and the tracker
// host. A stdio server's process exit frees these; a daemon-hosted server
// must release them itself, or every ended session keeps its Server alive
// for the daemon's lifetime. Call it after ServeStdio has returned.
func (s *Server) Close() {
	// ServeStdio joins its background declaration readers on every return,
	// but an early write error can leave admitted handlers running. Closing
	// admission here keeps their startup snapshot alive without drainCancel.
	done := s.stopRequestAdmission()
	s.doStatesMu.Lock()
	var stores *wsdostate.DoStateStores
	if s.doStatesOwned && s.doStates != nil {
		stores, s.doStates = s.doStates, nil
	}
	s.doStatesMu.Unlock()
	if stores != nil {
		_ = stores.Close()
	}
	s.closeRationaleCache()
	s.closeCodeIndex()
	if s.stopWorkerWatch != nil {
		s.stopWorkerWatch()
	}
	if s.whiteboardAgentQueue != nil {
		s.whiteboardAgentQueue.close()
	}
	s.live.close()
	d := &s.dashboard
	d.mu.Lock()
	if d.nudges != nil && !d.nudgesClosed {
		close(d.nudges)
	}
	d.nudgesClosed = true
	d.mu.Unlock()
	if host := s.tracker.host; host != nil {
		_ = host.Close()
	}
	s.closeMetaHTTPClient()

	// Complete resource cleanup before waiting: handlers can depend on it to
	// finish. requestStarted's finish runs after handler/post-write readers;
	// only then may we drop their snapshot. inflightMu serializes repeated or
	// concurrent Close writes; no new handler can enter after admission stops.
	<-done
	s.inflightMu.Lock()
	s.declared = declaredConfig{}
	s.inflightMu.Unlock()
}

// debugRing is one server's recent debug events, mirrored to a log file
// when one is configured.
type debugRing struct {
	mu      sync.Mutex
	events  []map[string]any
	logPath func() string
}

// processDebug is the ring of the stdio server and of the process-level
// lifecycle records (RecordLifecycleEvent, recordPanic), which have no
// server to belong to.
var processDebug = &debugRing{logPath: func() string { return os.Getenv(envDebugLog) }}

func (r *debugRing) append(event string, fields map[string]any) {
	record := map[string]any{
		"ts":    time.Now().UTC().Format(time.RFC3339Nano),
		"event": event,
	}
	for key, value := range fields {
		record[key] = value
	}
	r.mu.Lock()
	r.events = append(r.events, record)
	if len(r.events) > maxDebugEvents {
		r.events = append([]map[string]any(nil), r.events[len(r.events)-maxDebugEvents:]...)
	}
	r.mu.Unlock()

	path := strings.TrimSpace(r.logPath())
	if path == "" {
		return
	}
	raw, err := json.Marshal(record)
	if err != nil {
		return
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer file.Close()
	_, _ = file.Write(append(raw, '\n'))
}

func (r *debugRing) recent(limit int) []map[string]any {
	if limit <= 0 || limit > maxDebugEvents {
		limit = maxDebugEvents
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	start := len(r.events) - limit
	if start < 0 {
		start = 0
	}
	out := make([]map[string]any, len(r.events[start:]))
	copy(out, r.events[start:])
	return out
}

func (r *debugRing) jsonl(limit int) (string, error) {
	var b strings.Builder
	for _, event := range r.recent(limit) {
		raw, err := json.Marshal(event)
		if err != nil {
			return "", err
		}
		b.Write(raw)
		b.WriteByte('\n')
	}
	return b.String(), nil
}

// debugEvent records an event in this server's ring.
func (s *Server) debugEvent(event string, fields map[string]any) {
	s.debug.append(event, fields)
}
