package main

import (
	"io"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsnote"
	"github.com/kang-sw/devenv/internal/wspiruntime"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// newAgentRunner is the daemon's agent runner: the registered backends,
// ws-mcp's key store for conversation keys, and the plugin's Python launcher
// for the ws-mcp it attaches to a conversation whose profile allows ws tools.
// trackerChanged runs after a conversation's successful tracker write;
// agyActivity runs after a hosted agy turn settles. labels resolves the
// sender legend of the mail the runner delivers; nil shows none.
func newAgentRunner(dir string, logw io.Writer, trackerChanged, agyActivity func(), quotaResetAt func(backend, model string) int64, holders wsagent.HolderHost, boards *mcp.WhiteboardStores, labels mcp.MailLabelFunc, credentials *wscred.Store) *wsagent.Runner {
	return newAgentRunnerWithHired(dir, logw, trackerChanged, agyActivity, quotaResetAt, nil, nil, holders, boards, labels, credentials, nil)
}

type companionRunnerHooks struct {
	sessionRecords        *mcp.SessionRecordCaches
	endpoint              wsdashboard.EndpointProvider
	registrationLookup    func(string, string) (wsdashboard.Registration, bool)
	sessionAddressContext func(string, string, string) (string, string, string)
	cachedSessionLabel    func(string) string
	squadContext          func(string) (wsdashboard.SquadView, bool)
	remote                *remoteMailbox
	nativeAutoOptions     func(wsdashboard.ProxyHello) mcp.ServerOptions
	nativeAutoHostsReady  <-chan struct{}
	onTurnEnd             func(role, replyID, wsKey, status, errText string)
	onActivity            func(role, replyID, wsKey string)
	onFilesWritten        func(role, replyID, wsKey string)
	studioContext         func(replyID string) string
	onClose               func(role, replyID, wsKey, reason string)
	leadWakeNotice        func(replyID string, now time.Time) (wsagent.LeadWakeNotice, error)
	onLeadWoken           func(replyID string)
	// transcript late-binds the daemon's transcript host for hosted renders;
	// nil (or a nil result before the daemon is bound) lists no transcript.*.
	transcript func() mcp.TranscriptHost
	// quotaAdmissionForSlot late-binds the daemon's strict quota admission
	// snapshot; nil reports no evidence.
	quotaAdmissionForSlot func(backend, slotID, model string) wslive.QuotaAdmission
}

func newAgentRunnerWithHired(dir string, logw io.Writer, trackerChanged, agyActivity func(), quotaResetAt func(backend, model string) int64, onHired func(replyID, requestID, label string), onWerkUsage func(wsdashboard.WerkUsageDelta), holders wsagent.HolderHost, boards *mcp.WhiteboardStores, labels mcp.MailLabelFunc, credentials *wscred.Store, accountSlots *wscred.AccountSlotRegistry) *wsagent.Runner {
	return newAgentRunnerWithHooks(dir, logw, trackerChanged, agyActivity, quotaResetAt, nil, onHired, onWerkUsage, nil, nil, nil, nil, companionRunnerHooks{}, holders, boards, labels, credentials, accountSlots, nil, nil)
}

func workerNotesHook(notes *wsnote.Cache) func(root, prepareMode string) (string, error) {
	if notes == nil {
		return nil
	}
	return func(root, prepareMode string) (string, error) {
		return wsnote.WorkerNotesBlock(notes, root, wsconfig.Options{}, wsstate.Options{}, prepareMode == mcp.PrepareModeEnforce)
	}
}

func newAgentRunnerWithHooks(dir string, logw io.Writer, trackerChanged, agyActivity func(), quotaResetAt func(backend, model string) int64, quotaResetAtForSlot func(backend, slotID, model string) int64, onHired func(replyID, requestID, label string), onWerkUsage func(wsdashboard.WerkUsageDelta), onTokenUsage func(wsagent.TokenUsageDelta), onRevokeDaemonGrants func(replyID string), alarms *userAlarmsHost, meetings *meetingHost, companion companionRunnerHooks, holders wsagent.HolderHost, boards *mcp.WhiteboardStores, labels mcp.MailLabelFunc, credentials *wscred.Store, accountSlots *wscred.AccountSlotRegistry, piRuntime *wspiruntime.Manager, notes *wsnote.Cache, parentHarness ...func(string) string) *wsagent.Runner {
	modelWaitSeconds := wsagent.DefaultAgyModelWaitTimeoutSeconds
	modelWaitRetries := wsagent.DefaultAgyModelWaitRetries
	if name, _, err := wsagent.ResolveHostedPackage(); err == nil && name == "wsflow" {
		modelWaitSeconds = 0
	}
	keys := mcp.NewAgentKeyStore(boards)
	keys.ShareSessionRecords(companion.sessionRecords)
	if piRuntime == nil {
		piRuntime = wspiruntime.NewManager(wspiruntime.Options{})
	}
	backends := wsagent.WithPiRuntime(wsagent.BuiltinBackendRegistrations(), piRuntime)
	var loadProviderConfig func(wsconfig.Options) error
	var openRouterKeyGen func() uint64
	if credentials != nil {
		backends = wsagent.WithProviderCredentials(backends, credentials, credentialStatus(credentials))
		loadProviderConfig = credentials.LoadLocalEndpoints
		openRouterKeyGen = credentials.OpenRouterKeyGeneration
	}
	if onWerkUsage != nil {
		backends = wsagent.WithWerkUsageReporter(backends, onWerkUsage)
	}
	var lookupParentHarness func(string) string
	if len(parentHarness) > 0 {
		lookupParentHarness = parentHarness[0]
	}
	var runner *wsagent.Runner
	mail := mcp.NewLeadMailbox(dir).WithLabels(labels)
	mail.ShareSessionRecords(companion.sessionRecords)
	mail.SetEndpointProvider(companion.endpoint)
	mail.SetRegistrationLookup(companion.registrationLookup)
	render := func(reg wsagent.BackendRegistration) mcp.HostedRender {
		r := hostedRender(reg, boards, runner)
		r.SessionRecords = companion.sessionRecords
		r.Endpoint = companion.endpoint
		r.RegistrationLookup = companion.registrationLookup
		if companion.transcript != nil {
			r.Transcript = companion.transcript()
		}
		return r
	}
	restoreRender := func(backend, key string, cause wsagent.RestoreCause) mcp.HostedRender {
		r := withConversation(render(backends[backend]), key)
		r.Log = logw
		if cause == wsagent.RestoreCompaction {
			r.CompactionRestoreToken = runner.PendingCompactionRestoreID(key)
		}
		return r
	}
	var remote wsagent.RemoteMailHooks
	wakeRefused, undeliverable, released := mcp.AgentWakeRefused(logw), mcp.AgentWakeUndeliverable(logw), mcp.AgentCheckoutReleased(logw)
	if companion.remote != nil {
		remote = companion.remote
		mail.WithRemote(companion.remote, companion.remote)
		wakeRefused, undeliverable, released = companion.remote.wakeRefused(), companion.remote.undeliverable(), companion.remote.checkoutReleased()
	}
	var boardRouter wsagent.BoardRouter
	var routerBoardIndex wsagent.RouterBoardIndexProvider
	if boards != nil {
		boardRouter = boards
		routerBoardIndex = boards
	}
	var stagedActions func(replyID string, accepted []string, unprepared []wsinbox.StagedDelivery) error
	if boards != nil {
		stagedActions = boards.DeliverStagedActions
	}
	runner = wsagent.NewRunner(wsagent.Options{
		BoardRouter:      boardRouter,
		RouterBoardIndex: routerBoardIndex,
		HarnessInstructions: func(backend, model string) (wsagent.HarnessInstructionParts, error) {
			value, err := wsconfig.GlobalHarnessInstructions(wsconfig.Options{}, backend)
			harness, exactModel := value.Effective(model)
			return wsagent.HarnessInstructionParts{Harness: harness, Model: exactModel}, err
		},
		ParentHarness:              lookupParentHarness,
		RemoteMail:                 remote,
		LoadProviderConfig:         loadProviderConfig,
		AccountSlots:               accountSlots,
		OpenRouterKeyGeneration:    openRouterKeyGen,
		PiRuntime:                  piRuntime,
		Dir:                        dir,
		DaemonVersion:              version,
		AgyModelWaitTimeoutSeconds: &modelWaitSeconds,
		AgyModelWaitRetries:        &modelWaitRetries,
		Backends:                   backends,
		Keys:                       keys,
		RenderAgentPlaybook: func(caller wsagent.AgentCaller, ref wsagent.AgentPlaybookRef, resolve func(string) (string, error)) (wsagent.AgentPlaybook, error) {
			return renderWorkerPlaybook(render(backends[caller.Harness]), caller, ref, resolve)
		},
		// A lead session's process runs under a session holder with a lead
		// key of its own.
		Holders:  holders,
		LeadKeys: keys,
		// The daemon, not the session's own mailbox wait, delivers a lead
		// session's mail, each submission with its sender legend.
		Mail:       mail,
		MailLegend: mail.Legend,
		// A waiting child holds no loop: its record stays and a send or its
		// mail rehydrates it (the idle-child I/O storm fix).
		ParkIdleChildren: true,
		WSMCP: func(root string) (wsagent.MCPCommand, error) {
			return agentMCPCommand(root, version)
		},
		DaemonMCP: agentDaemonMCP,
		// A hosted lead's launch appends its workflow manual to its prompt,
		// and a lead without ws skills runs the package's lead playbooks as
		// dashboard commands whose turn carries the playbook body.
		LeadManual: func(backend, dir, key string) (string, error) {
			return renderLeadManual(withConversation(render(backends[backend]), key), dir, key)
		},
		LeadManualWithMode: func(backend, dir, key string, mode wsflowmode.ModeID) (string, error) {
			return renderLeadManualWithMode(withConversation(render(backends[backend]), key), dir, key, mode)
		},
		LeadManualWithExposure: func(backend, dir, key string, mode wsflowmode.ModeID, exposure wsagent.WorkerToolExposure) (string, error) {
			return renderLeadManualWithMode(withPrepareExposure(withConversation(render(backends[backend]), key), exposure), dir, key, mode)
		},
		WorkerNotes: workerNotesHook(notes),
		WorkerToolProjection: func(backend, dir, key string, allowed []string, permission wsagent.PermissionLevel, forwards bool, exposure wsagent.WorkerToolExposure) (wsagent.WorkerToolProjection, error) {
			projection := render(backends[backend])
			projection.Conversation = exposure.Conversation
			projection.WorkflowMode = exposure.WorkflowMode
			projection.ExecCutover = exposure.ExecCutover
			projection.ApprovalStrategy = exposure.ApprovalStrategy
			projection.NativeReadsRemoved = exposure.NativeReadsRemoved
			projection.FileWrites = exposure.FileWrites
			return renderWorkerToolProjection(projection, dir, key, allowed, permission, forwards)
		},
		WorkerToolCatalog: func(backend, dir, key string, allowedTools []string, permission wsagent.PermissionLevel, workerForwards bool) (string, error) {
			return renderWorkerToolCatalog(withConversation(render(backends[backend]), key), dir, key, allowedTools, permission, workerForwards)
		},
		LeadNativeAutoHostsReady: companion.nativeAutoHostsReady,
		LeadNativeAutoAllowedToolsWithMode: func(backend, root, key string, rec wsagent.Record, mode wsflowmode.ModeID, scratch wsfs.ScratchBinding) ([]string, error) {
			env, err := hostedRenderEnv(root)
			if err != nil {
				return nil, err
			}
			hello := wsdashboard.ProxyHello{
				Cwd: root, ProjectRoot: rec.Root, Env: map[string]string{}, Harness: backend,
				Conversation: rec.ReplyID, ConvHistoryAccess: rec.ConvHistoryAccess,
				WorkflowMode:           mode,
				DashboardControlAccess: rec.DashboardControlAccess,
				ComputerUseAccess:      rec.ComputerUseAccess, ExtChatAccess: rec.ExtChatAccess,
				// The caller supplies the effective launch bit, including reattach.
				ComputerUseRemoteAccess: rec.ComputerUseRemoteAccess,
				FileWrites:              &wsfs.FileWriteSession{Root: rec.Root, Cwd: root, Authority: wsfs.AuthorityWorkdirWrite, Scratch: scratch},
			}
			for _, kv := range env {
				if name, value, ok := strings.Cut(kv, "="); ok {
					hello.Env[name] = value
				}
			}
			// rec carries this launch's cutover facts (not the previous holder).
			if rec.ExecCutoverHolder != "" {
				hello.ExecCutover = backend
			}
			hello.NativeReadsRemoved = rec.NativeReadsRemovedHolder != ""
			hello.Env[wsagent.EnvHostedSession] = "1"
			hello.Env[wsagent.EnvHostedSessionKey] = key
			env = mcp.EnvFromMap(hello.Env)
			opts := mcp.ServerOptions{
				Root: root, Env: env, Harness: backend, RecordReader: runner,
				SessionRecords: companion.sessionRecords, BoardOwner: true, Boards: boards,
				AgentBackends: runner, CallerBinding: runner, Agents: runner,
				Conversation: rec.ReplyID, ExecCutover: hello.ExecCutover,
				NativeReadsRemoved: hello.NativeReadsRemoved, FileWrites: hello.FileWrites,
				WorkflowMode: mode,
			}
			if companion.nativeAutoOptions != nil {
				opts = companion.nativeAutoOptions(callerHello(hello))
			}
			return mcp.ClaudeNativeAutoAllowedTools(opts, backends[backend], key)
		},
		WorkerRestoreBundle: func(backend, dir, key string, cause wsagent.RestoreCause, children []wsagent.AgentChild, allowed []string, permission wsagent.PermissionLevel, workerForwards bool) (string, error) {
			return renderWorkerRestoreBundle(restoreRender(backend, key, cause), dir, key, cause, children, allowed, permission, workerForwards)
		},
		WorkerRestoreBundleWithExposure: func(backend, dir, key string, cause wsagent.RestoreCause, children []wsagent.AgentChild, allowed []string, permission wsagent.PermissionLevel, workerForwards bool, exposure wsagent.WorkerToolExposure) (string, error) {
			return renderWorkerRestoreBundle(withPrepareExposure(restoreRender(backend, key, cause), exposure), dir, key, cause, children, allowed, permission, workerForwards)
		},
		RestoreBundleWithExposure: func(backend, dir, key string, cause wsagent.RestoreCause, children []wsagent.AgentChild, exposure wsagent.WorkerToolExposure) (string, error) {
			return renderHostedRestoreBundle(withPrepareExposure(restoreRender(backend, key, cause), exposure), dir, key, cause, children)
		},
		LeadSessionState: func(backend, dir, key string) (wsagent.LeadStartState, error) {
			return renderHostedLeadStartState(render(backends[backend]), dir, key)
		},
		RestoreBundle: func(backend, dir, key string, cause wsagent.RestoreCause, children []wsagent.AgentChild) (string, error) {
			return renderHostedRestoreBundle(restoreRender(backend, key, cause), dir, key, cause, children)
		},
		PlaybookCommands: hostedPlaybookCommands,
		ExpandCommand: func(backend, dir, key, name string) (string, error) {
			return renderLeadPlaybook(render(backends[backend]), dir, key, name)
		},
		Log:                     logw,
		TrackerChanged:          trackerChanged,
		AgyActivity:             agyActivity,
		QuotaResetAt:            quotaResetAt,
		QuotaResetAtForSlot:     quotaResetAtForSlot,
		QuotaAdmissionForSlot:   companion.quotaAdmissionForSlot,
		WhiteboardRevision:      boards.Revision,
		StagedActions:           stagedActions,
		OnHired:                 onHired,
		OnTokenUsage:            onTokenUsage,
		OnCompanionTurnEnd:      companion.onTurnEnd,
		OnCompanionActivity:     companion.onActivity,
		OnCompanionFilesWritten: companion.onFilesWritten,
		CompanionStudioContext:  companion.studioContext,
		LeadWakeNotice:          companion.leadWakeNotice,
		OnLeadWoken:             companion.onLeadWoken,
		SessionAddressContext:   companion.sessionAddressContext,
		CachedSessionLabel:      companion.cachedSessionLabel,
		SquadContext:            companion.squadContext,
		OnCompanionClose:        companion.onClose,
		OnRevokeDaemonGrants:    onRevokeDaemonGrants,
		OnLeadBusy:              alarms.onLeadBusy,
		OnLeadTurnSettled:       alarms.onLeadTurnSettled,
		OnLeadIdle:              composeMeetingIdle(alarms.onLeadIdle, meetings.onLeadIdle),
		OnLeadClosed:            composeMeetingClosed(composeMeetingClosed(alarms.onLeadClosed, meetings.onLeadClosed), meetings.onCardOpenLeadClosed),
		ChildMail:               mcp.PostChildMail,
		ChildMailStore:          (wsmailbox.Paths{}).Store,
		// Share admission with all of the daemon's hosted MCP connections.
		ReserveWhiteboardSidecarChange: boards.ReserveWhiteboardSidecarChange,
		// A worker supervisor alert for an external lead is mail of its own,
		// never a turn report.
		SupervisorAlert: mcp.SupervisorAlertPoster(logw),
		// A spawned child's turn report names the pooled worktrees it
		// acquired and still holds, from memory when it holds none.
		WorktreeNudge: mcp.ChildWorktreeNudge,
		// Cross-workspace Clone/Move inspects and copies external session
		// stores (boards, attachments, agenda, mailbox queue, worktree leases).
		SessionMigration: mcp.NewSessionMigrationStores(mcp.SessionMigrationStoresOptions{
			DashboardDir:   dir,
			Boards:         boards,
			Mailbox:        mail,
			SessionRecords: companion.sessionRecords,
			Log:            logw,
		}),
		// agent.spawn routes role tiers through the packaged playbook
		// roles' agent.tier_routing graph.
		TierRoles: mcp.PackagedTierRoles,
		// A message that cannot wake its sleeping agent stays queued; its
		// sender hears why once.
		WakeRefused:       wakeRefused,
		WakeUndeliverable: undeliverable,
		// A message for an agent whose worktree was released after it was
		// bound there never reaches it; its sender hears why.
		CheckoutReleased: released,
	})
	return runner
}

// dashboardSpawner starts a detached daemon process with the given ws-mcp
// arguments.
type dashboardSpawner func(args []string) error

type dashboardPreparer func(args []string) (func(bool) error, error)
