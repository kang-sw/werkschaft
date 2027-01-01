package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/holderhub"
	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wsdostate"
	"github.com/kang-sw/devenv/internal/wsexec"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wspiruntime"
	"github.com/kang-sw/devenv/internal/wsprovenance"
	"github.com/kang-sw/devenv/internal/wsrationale"
	"github.com/kang-sw/devenv/internal/wssecret"
	"github.com/kang-sw/devenv/internal/wssplash"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstrackerhook"
	"github.com/kang-sw/devenv/internal/wstrackerhost"
	"github.com/kang-sw/devenv/internal/wswake"
)

type dashboardServeHooks struct {
	admission    func() bool
	onProgress   func(string)
	desktopStart bool
	// onFailure receives startup errors when the process has redirected its
	// standard streams (in-process successor serve), so the starter can report
	// the error through its outcome channel instead of only the diagnostic log.
	onFailure func(error)
	// onCutoverQuarantine receives the quarantine batch directory of a
	// successful locked cutover (in-process successor serve), so the
	// starter can report the additive quarantine_path on success.
	onCutoverQuarantine func(quarantinePath string)
}

// dashboardCommand runs the machine-wide dashboard daemon in the foreground.
// The launcher's `daemon-start` starts it detached through wsdashboard.Ensure;
// running it by hand is for diagnosis and, with WS_MCP_DASHBOARD_DEV_SOURCE
// set, for editing the page assets live.
func dashboardCommand(args []string) {
	if code := dashboardServeCommand(args, dashboardServeHooks{}); code != 0 {
		os.Exit(code)
	}
}

// The surfaces find the lookup by type assertion, which would fail silently.
var _ wsdashboard.AgentLiveTokenHost = (*wsagent.Runner)(nil)

// daemonEphemeralPoolOptions binds the daemon's ephemeral pool to its runner.
func daemonEphemeralPoolOptions(agents *wsagent.Runner, accountSlots *wscred.AccountSlotRegistry, onTokenUsage func(wsagent.TokenUsageDelta), scratchRoot string) wsagent.EphemeralPoolOptions {
	backends := make(map[string]wsagent.Backend)
	for name, reg := range agents.BackendRegistrations() {
		if reg.Backend != nil {
			backends[name] = reg.Backend
		}
	}
	return wsagent.EphemeralPoolOptions{
		Backends:            backends,
		OnTokenUsage:        onTokenUsage,
		ResolveAccountSlot:  agents.ResolveEphemeralAccountSlot,
		ActiveAccountSlotID: func(harness string) string { id, _ := accountSlots.ActiveSlotState(harness); return id },
		ScratchRoot:         scratchRoot,
		LiveTokens:          agents.LiveTokens,
	}
}

// hooks.admission runs at the same pre-lock boundary as detached desktop preflight.
func dashboardServeCommand(args []string, hooks dashboardServeHooks) int {
	totalPhase := wsstate.BeginStartupPhase()
	// cutoverDiagWriter is armed once the dashboard directory is
	// resolved, when a same-build starter passed the private
	// --cutover-diag-id flag; nil keeps this process purely log-based.
	var cutoverDiagWriter *daemonCutoverDiagnosticWriter
	fail := func(err error) int {
		// Preserve the actionable cutover classification in the
		// detached successor's log: the typed diagnostic's
		// reason/sub_reason/survivors/quarantine_path would
		// otherwise be lost to the cause message text alone.
		// The line is token-free by construction. When the starter
		// armed the diagnostic transfer, the same sanitized
		// diagnostic also goes to the attempt's single slot file
		// (best-effort, advisory only) before any exit, so the
		// starter can merge it into its result instead of
		// re-classifying from its own preflight alone.
		diag := wsdashboard.ExtractCutoverDiagnostic(err)
		if line := formatCutoverDiagnosticForLog(diag); line != "" {
			fmt.Fprintf(os.Stderr, "ws-mcp dashboard: %s\n", line)
		}
		cutoverDiagWriter.write(diag)
		if hooks.onFailure != nil {
			fmt.Fprintf(os.Stderr, "ws-mcp dashboard: %v\n", err)
			hooks.onFailure(err)
			return 1
		}
		fatal("dashboard", err)
		return 1
	}
	fs := flag.NewFlagSet("dashboard", flag.ExitOnError)
	port := fs.Int("port", wsdashboard.DefaultPort, "preferred loopback port; 0 lets the OS choose, and a taken port falls back to an OS-chosen one")
	lan := fs.Bool("lan", false, "listen on every network interface and admit a request from another device only with the LAN access token; the starter (daemon-start) passes it when the global dashboard.lan_enabled value is on")
	buildTime := fs.Int64("build-time", 0, "the ws-mcp build time in Unix milliseconds to report in /health; the starter passes the time of the executable it measured, and 0 reads this executable's")
	lockWait := fs.Duration("lock-wait", wsdashboard.DefaultLockWait, "how long to wait for another daemon to release the single-instance lock")
	preflight := fs.Bool("desktop-preflight", false, "report pre-lock readiness and wait for the starter's admission")
	startIntent := fs.String("start-intent", "", "why the starter invoked this daemon (absence, upgrade, or replace); empty defaults to absence")
	belowFloor := fs.Bool("below-floor", false, "admit starting below the state directory's daemon-minor-floor and lower the floor to this daemon's minor")
	cutoverStopHolders := fs.Bool("cutover-stop-holders", false, "on a minor-crossing holder cutover, stop prior-minor holders under dashboard.lock before advancing the minor floor; explicit consent only")
	cutoverDiagID := fs.String(daemonCutoverDiagFlag, "", "private same-build detached-starter correlation id for the cutover diagnostic slot; empty disables transfer")
	_ = fs.Parse(args)
	if err := wsdashboard.ValidateCommandVersion(version); err != nil {
		return fail(err)
	}
	intent, err := wsdashboard.ParseStartIntent(*startIntent)
	if err != nil {
		return fail(err)
	}

	// Before anything reads the environment or spawns from it: the session
	// that started this daemon is not one it hosts.
	mcp.DropHarnessSessionEnv()
	// Escape inherited low priority / EcoQoS throttling on Windows before
	// spawning holders or children.
	wsdashboard.LiftProcessPriority()
	// Warm process PATH from Windows Registry.
	wsexec.RefreshProcessPath()
	dir, err := wsdashboard.Dir("")
	if err != nil {
		return fail(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fail(err)
	}
	cutoverDiagWriter = newDaemonCutoverDiagnosticWriter(dir, *cutoverDiagID)
	configureDashboardCrashOutput(dir)
	exe, _ := os.Executable()
	if *buildTime <= 0 && exe != "" {
		*buildTime = wsdashboard.ExecutableBuildTime(exe)
	}
	// The content hash is this executable's own: the staged copy a launcher
	// made has the plugin binary's content, so the launcher's and the
	// starter's hashes of their binaries compare against it.
	hashPhase := wsstate.BeginStartupPhase()
	contentHash, exeInfo := hashExecutableWithStableInfo(exe)
	hashPhase = hashPhase.Finish()
	// Capture once before resources/holders are constructed; both kinds launch
	// retain this captured identity if its pathname is replaced later.
	holderExecutable := wsholdergo.ExecutableIdentity{Path: exe, Hash: contentHash}
	if holderExecutable.Path == "" || holderExecutable.Hash == "" {
		return fail(errors.New("cannot capture holder executable identity"))
	}
	configPath, _ := wsconfig.GlobalPath(wsconfig.Options{})
	logw := openDashboardLog(dir)
	// A reduced-protection keyring warns in the daemon log, before either
	// sealed store opens it.
	defer wssecret.SetWarningWriter(logw)()
	// Dev assets switch on before the daemon serves its first request. The
	// notice waits for StartDaemon to acquire the singleton lock.
	devRoot, err := wsdashboard.EnableDevAssets(os.Getenv(wsdashboard.DevSourceEnv))
	if err != nil {
		return fail(err)
	}
	// Preflight may return before a daemon takes ownership of this mount.
	if devRoot != nil {
		owner := wsdevassets.OwnWatcher()
		defer owner.Close()
	}
	// One tracker host per daemon, shared by the poll and the tracker
	// routes; a host that cannot be created still goes in, so the page
	// shows why.
	tracker, trackerErr := wstrackerhost.New(wstrackerhost.Options{Log: logw})
	closeTracker := func() {
		if tracker != nil {
			_ = tracker.Close()
		}
	}
	doStates, closeDoStates := newDaemonDoStates(logw)
	defer closeDoStates()
	rationaleCache, closeRationaleCache := newDaemonRationaleCache(logw)
	defer closeRationaleCache()
	codeIndex, closeCodeIndex := newDaemonCodeIndex(logw)
	defer closeCodeIndex()
	// One daemon-owned corpus cache shared by every hosted server (proxy
	// and hosted CLI), alongside the commit manager above; cleared when the
	// daemon command returns. No single server owns or clears it.
	rationaleCorpusCache := wsrationale.NewCorpusCache(wsrationale.CorpusCacheLimits{})
	defer rationaleCorpusCache.Clear()
	boards := mcp.NewWhiteboardStores(dir, logw)
	// Keep records unbound pre-lock; StartDaemon owns BindSessions, background
	// legacy import, and Close under dashboard.lock via DaemonOptions.SessionKeys.
	records, sessions, readers := newDaemonReaders(boards)
	enableDaemonProcessCaches()
	// StartDaemon starts the runner before it returns the daemon, so the
	// runner's daemon callbacks are bound once the daemon exists.
	var trackerChanged lateFunc
	var agyActivity lateFunc
	var quotaResetAt atomic.Pointer[func(backend, model string) int64]
	callQuotaResetAt := func(backend, model string) int64 {
		if fn := quotaResetAt.Load(); fn != nil && *fn != nil {
			return (*fn)(backend, model)
		}
		return 0
	}
	var quotaResetAtForSlot atomic.Pointer[func(backend, slotID, model string) int64]
	callQuotaResetAtForSlot := func(backend, slotID, model string) int64 {
		if fn := quotaResetAtForSlot.Load(); fn != nil && *fn != nil {
			return (*fn)(backend, slotID, model)
		}
		return 0
	}
	var quotaAdmissionForSlot atomic.Pointer[func(backend, slotID, model string) wslive.QuotaAdmission]
	callQuotaAdmissionForSlot := func(backend, slotID, model string) wslive.QuotaAdmission {
		if fn := quotaAdmissionForSlot.Load(); fn != nil && *fn != nil {
			return (*fn)(backend, slotID, model)
		}
		return wslive.QuotaAdmission{}
	}
	var onHired atomic.Pointer[func(replyID, requestID, label string)]
	callOnHired := func(replyID, requestID, label string) {
		if fn := onHired.Load(); fn != nil && *fn != nil {
			(*fn)(replyID, requestID, label)
		}
	}
	var companionRT atomic.Pointer[companionRuntime]
	companionHooks := readers.runnerHooks(records, companionRunnerHooks{
		onTurnEnd: func(role, replyID, wsKey, status, errText string) {
			if rt := companionRT.Load(); rt != nil {
				rt.OnCompanionTurnEnd(role, replyID, wsKey, status, errText)
			}
		},
		onFilesWritten: func(role, replyID, wsKey string) {
			if rt := companionRT.Load(); rt != nil {
				rt.OnCompanionFilesWritten(role, replyID, wsKey)
			}
		},
		studioContext: func(replyID string) string {
			if rt := companionRT.Load(); rt != nil {
				if d := rt.liveDaemon(); d != nil {
					return d.CompanionStudioContext(replyID)
				}
			}
			return ""
		},
		onActivity: func(role, replyID, wsKey string) {
			if rt := companionRT.Load(); rt != nil {
				rt.OnCompanionActivity(role, replyID, wsKey)
			}
		},
		onClose: func(role, replyID, wsKey, reason string) {
			if rt := companionRT.Load(); rt != nil {
				rt.OnCompanionClose(role, replyID, wsKey, reason)
			}
		},
	})
	var harnessTokenUsage atomic.Pointer[func(wsdashboard.HarnessTokenUsageDelta)]
	callHarnessTokenUsage := func(delta wsagent.TokenUsageDelta) {
		fn := harnessTokenUsage.Load()
		if fn == nil || *fn == nil {
			return
		}
		var atMs int64
		if !delta.At.IsZero() {
			atMs = delta.At.UnixMilli()
		}
		(*fn)(wsdashboard.HarnessTokenUsageDelta{
			OpenRouterFingerprint: delta.OpenRouterFingerprint,
			Werk:                  delta.Werk,
			Provider:              delta.Provider,
			EventKind:             delta.EventKind,
			Cost:                  delta.Cost,
			ProjectRoot:           delta.ProjectRoot,
			AtMs:                  atMs,
			Harness:               delta.Harness,
			AccountKey:            delta.AccountKey,
			Model:                 delta.Model,
			Input:                 delta.Input,
			Output:                delta.Output,
			CacheRead:             delta.CacheRead,
			CacheWrite:            delta.CacheWrite,
			SourceEventTokenUsage: delta.SourceEventTokenUsage,
			Turns:                 1,
			EventID:               delta.EventID,
			ReplyID:               delta.ReplyID,
			RootReplyID:           delta.RootReplyID,
			AgentID:               delta.AgentID,
			ParentID:              delta.ParentID,
		})
	}
	// Bound once the mailbox sweep and tracker hooks start; Close calls them
	// before closing SQLite and releasing the dashboard lock (2122).
	var exportMailbox lateFunc
	var stopTrackers lateFunc
	var stopRemoteMail lateFunc
	var stopMailboxRelief lateFunc
	var remoteStartupMu sync.Mutex
	remoteMailCtx, cancelRemoteMail := context.WithCancel(context.Background())
	defer cancelRemoteMail()
	// The holders a predecessor left running are found in the state
	// directory; the interpreter for a new one is the launcher's own. The
	// runner takes the manager first: it rejoins its lead sessions'
	// processes before the manager's first scan replays their records.
	// The hosted exec jobs bind after StartDaemon (their store opens under
	// the lock); their holders' records and exits go through execLink.
	execLink := &hostedExecLink{}
	cron := newCronHost()
	defer cron.markReady()
	companionHooks.nativeAutoHostsReady = cron.ready
	alarmsHost := &userAlarmsHost{}
	meetingsHost := &meetingHost{}
	holders := newDashboardHolders(dir, logw, execLink, holderExecutable)
	// Mail sender labels read the runner and the daemon once each exists.
	labels := &mailLabels{}
	// The one provider credential store: the daemon's token route and its
	// change route serve it, and hosted `credential` commands apply to it. The
	// runner uses the status for availability and supplies the in-process
	// source to backends that request a model credential.
	var credentials *wscred.Store
	if credPath, err := wscred.DefaultPath(""); err != nil {
		fmt.Fprintf(logw, "dashboard: credential store unavailable: %v\n", err)
	} else {
		credentials = wscred.NewStore(credPath)
	}
	var accountSlots *wscred.AccountSlotRegistry
	if slotsPath, err := wscred.DefaultAccountSlotsPath(""); err != nil {
		fmt.Fprintf(logw, "dashboard: account slot registry unavailable: %v\n", err)
	} else {
		accountSlots = wscred.NewAccountSlotRegistry(slotsPath)
	}
	var host *proxyHost
	parentHarness := func(replyID string) string {
		if host != nil {
			if d := host.live.Load(); d != nil && d.Index() != nil {
				if parent, ok := d.Index().Session(replyID); ok {
					return parent.Harness
				}
			}
		}
		return ""
	}
	revokeDaemonGrants := func(replyID string) {
		if host != nil {
			if d := host.live.Load(); d != nil {
				d.RevokeDaemonGrantsForSession(replyID)
			}
		}
	}
	piRuntime, stopPiProbe := wspiruntime.NewDaemonManager(wspiruntime.SystemOptions())
	remoteMail := newRemoteMailbox(logw)
	remoteBridge := newRemoteBridge(logw)
	companionHooks.remote = remoteMail
	companionHooks.nativeAutoOptions = func(hello wsdashboard.ProxyHello) mcp.ServerOptions {
		return host.mcpOptions(hello)
	}
	companionHooks.quotaAdmissionForSlot = callQuotaAdmissionForSlot
	agents := newAgentRunnerWithHooks(dir, logw, trackerChanged.call, agyActivity.call, callQuotaResetAt, callQuotaResetAtForSlot, callOnHired, nil, callHarnessTokenUsage, revokeDaemonGrants, alarmsHost, meetingsHost, companionHooks, holders, boards, labels.label, credentials, accountSlots, piRuntime, sessions.Notes, parentHarness)
	// The hosted exec jobs bind after the runner starts (openHostedExec):
	// until then no held report is released and no session sleeps.
	agents.ExpectExecJobs()
	labels.agents.Store(agents)
	ephemeralPool := wsagent.NewEphemeralPool(daemonEphemeralPoolOptions(agents, accountSlots, callHarnessTokenUsage, companionScratchRoot(dir, logw)))
	if stage, err := mcp.PackagedCompactionSummaryStage(); err != nil {
		fmt.Fprintf(logw, "dashboard: compaction summary resource unavailable: %v\n", err)
	} else {
		agents.SetCompactionSummary(wsagent.CompactionSummaryWiring{Pool: ephemeralPool, Stage: stage})
	}
	var closePoolOnce sync.Once
	closePool := func() {
		closePoolOnce.Do(func() {
			if err := ephemeralPool.Close(); err != nil {
				fmt.Fprintf(logw, "dashboard: ephemeral pool close: %v\n", err)
			}
		})
	}
	nudges := mcp.NewWhiteboardNudges(dir, agents, logw, boards)
	readers.bindNudges(nudges, records, dir)
	userCmdsReady := make(chan struct{})
	execReady := make(chan struct{})
	host = &proxyHost{sessionRecords: records, whiteboardSeen: mcp.NewWhiteboardSeen(agents), leadDelegationGate: mcp.NewLeadDelegationGate(agents), prepareRunner: mcp.NewPrepareRunner(), userCmdsReady: userCmdsReady, execReady: execReady, credentials: credentials, notes: sessions.Notes, dir: dir, port: *port, lan: *lan, buildTime: *buildTime, contentHash: contentHash, logw: logw, configPath: filepath.Clean(configPath), agents: agents, ephemeralPool: ephemeralPool, boards: boards, doStates: doStates, rationaleCache: rationaleCache, rationaleCorpusCache: rationaleCorpusCache, codeIndex: codeIndex, mailLabels: labels.label, remote: remoteMail}
	// Set before anything can serve: hosted servers copy the pointer.
	pprofEnabled := wsdashboard.PprofEnabled(os.Getenv(wsdashboard.PprofEnv))
	var profileCalls func() wsdashboard.ProfileCalls
	if pprofEnabled {
		host.callTracker = mcp.NewCallTracker()
		profileCalls = host.callTracker.Snapshot
	}
	// The worker supervisor uses the pool only for opted-in worker harnesses.
	agents.SetSupervisor(wsagent.SupervisorWiring{
		Pool:          ephemeralPool,
		Policy:        wsagent.ConfigSupervisorPolicy,
		Stages:        mcp.PackagedSupervisorStages,
		ParentHarness: parentHarness,
	})
	companion := newCompanionRuntime(dir, "", agents, host.live.Load, logw)
	companionRT.Store(companion)
	boards.SetExecutionReleased(func(replyID string) {
		if d := host.live.Load(); d != nil {
			d.PokeAnswerCheck(replyID)
		}
	})
	boards.SetChanged(func(root, key string) {
		if d := host.live.Load(); d != nil {
			d.InvalidateBoardAudit(wsmailbox.ReplyID(key))
			d.Index().Reread(wsmailbox.ReplyID(key))
		}
		nudges.Poke(filepath.Dir(dir), root, key)
	})
	// A staged action changes the page, never the board revision: no nudge.
	boards.SetStagedChanged(func(replyID string) {
		if d := host.live.Load(); d != nil {
			d.Index().Reread(replyID)
		}
	})
	// A store's support conversation runs in the store's clone, so an
	// unregister ends it: right after the dashboard's own, and on the store
	// watch's change for one another process ran (tk:unregister).
	support := wsagent.NewSupport(wsagent.SupportOptions{
		Runner:    agents,
		Dir:       dir,
		StoreRoot: trackerStoreRoot(tracker, trackerErr),
		DeferLoad: true,
	})
	packageName, _, packageErr := wsagent.ResolveHostedPackage()
	var settings *wsdashboard.ConfigBackend
	if packageErr == nil {
		settings, packageErr = mcp.DashboardConfigBackend(packageName, wsconfig.Options{}, sessions, agents.RefreshAmbient, agents.HarnessAvailability, agents.BackendRegistrations())
		if packageErr == nil {
			settings.Catalog.ValidateCompanionChoice = agents.ValidateCompanionModelChoice
		}
	}
	if settings != nil {
		settings.HarnessInstructionsChanged = agents.HarnessInstructionsChanged
		settings.WorkflowModeChanged = agents.RefreshWorkflowModes
		settings.HarnessInstructionHarnesses = func() []string {
			var names []string
			for name := range agents.BackendRegistrations() {
				names = append(names, name)
			}
			return names
		}
	}
	if packageErr != nil {
		fmt.Fprintln(logw, "dashboard: settings catalog unavailable:", packageErr)
	}
	if (hooks.admission != nil && !hooks.admission()) || (*preflight && !wsdashboard.AwaitDesktopPreflight(os.Stdin, os.Stdout)) {
		stopPiProbe()
		_ = records.Close()
		closePool()
		closeTracker()
		return 0
	}
	progress := dashboardStartupProgress{
		onProgress: hooks.onProgress,
		launch: func() *wssplash.Sink {
			return wssplash.Launch(wssplash.LaunchOptions{
				Executable: exe,
				Guard:      dashboardSplashGuardInput(runtime.GOOS, os.Getenv, hooks, nil),
			})
		},
	}
	miniChat := &miniChatWiring{runner: agents, host: host, log: logw}
	var trackerHookSnapshot *wsmeta.Snapshot
	daemon, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir:                dir,
		Port:               *port,
		LAN:                *lan,
		Version:            version,
		StartIntent:        intent,
		BelowFloor:         *belowFloor,
		CutoverStopHolders: *cutoverStopHolders,
		OnCutoverQuarantine: func(quarantinePath string) {
			if hooks.onCutoverQuarantine != nil {
				hooks.onCutoverQuarantine(quarantinePath)
			}
			// Detached successor: hand the successful quarantine to
			// the starter through the attempt slot as well. The
			// in-process serve passes no diag id, so its writer is
			// nil and only the hook above runs, unchanged.
			cutoverDiagWriter.write(wsdashboard.CutoverDiagnostic{QuarantinePath: quarantinePath})
		},
		BuildTime:         *buildTime,
		ContentHash:       contentHash,
		Executable:        exe,
		ExecutableInfo:    exeInfo,
		LockWait:          *lockWait,
		Log:               logw,
		LogUnderLock:      logw.begin,
		OnStartupProgress: progress.report,
		// OnMetaReady opens the bridge below.
		RemoteBridgeEnabled: true,
		Proxy:               host,
		Pprof:               pprofEnabled,
		ProfileCalls:        profileCalls,
		// User-curated, so beside the config file rather than in the cache.
		WorkspacesFile:       wsdashboard.WorkspacesFilePath(configPath),
		BoardExecutionActive: boards.ExecutionActiveForReplyID,
		Sessions:             sessions,
		SessionKeys:          records,
		Config:               settings,
		// Warmed after a post-boot delay, then closed by the daemon.
		RationaleCache: rationaleCache,
		// Cleared by this function, not by the daemon.
		RationaleCorpusCache: rationaleCorpusCache,
		Worktrees:            sessions,
		MailWake:             wswake.Mailbox,
		// Best-effort badge data: reads an existing do-state.db only and
		// never creates one.
		CommitProvenance: func(ctx context.Context, root string, oids []string) map[string]wsprovenance.Provenance {
			dir, err := wsstate.CloneProjectDir(wsstate.Options{}, root)
			if err != nil {
				return nil
			}
			rows, err := wsdostate.ReadCommitProvenance(ctx, doStates, dir, oids)
			if err != nil {
				return nil
			}
			return rows
		},
		AgyCommand: wsagent.AgyBackend{}.ResolveCommand,
		// How each registered harness differs on the dashboard's surfaces,
		// from its registration.
		Harnesses:         agents.DashboardHarnesses(),
		Agents:            agents,
		ArchiveRuntime:    dashboardArchiveRuntime{Runner: agents, cron: cron},
		Credentials:       credentials,
		AccountSlots:      accountSlots,
		SlotAuthPreflight: wsagent.SlotAuthPreflight,
		PiRuntime:         piRuntime,
		OnPiRuntimeChanged: func() {
			wsagent.ClearPiRPCChoices("")
			// A warm ephemeral process keeps the account home and runtime
			// binary it started with, so a slot or runtime change retires it.
			wsagent.InvalidatePiRPCEphemeral(ephemeralPool)
			support.InvalidateChoices("")
		},
		// Meeting errors are adapted here; dashboard never imports the runner.
		MeetingDeliver:      meetingDelivery(agents.DeliverMeetingTranscript),
		MeetingAlarmPending: alarmsHost.meetingAlarmPending,
		LeadNudges:          nudges,
		Tracker:             &dashboardTracker{h: tracker, err: trackerErr, unregistered: func() { support.CloseUnregistered() }},
		Holders:             holders,
		Support:             support,
		ScratchCapture:      os.Getenv("WS_MCP_DASHBOARD_SCRATCH_CAPTURE") == "1",
		// The servers this daemon hosts for launcher sessions run their exec
		// jobs in this process, so its own job set is what the rail counts.
		ExecJobs: execjob.ActiveRoots,
		// The runner merges hosted exec and isolated research jobs by owner,
		// including research started before hosted exec jobs bind.
		HostedExecJobs:      agents.ExecLiveCounts,
		HostedAgentExecJobs: agents.ExecLiveAgentCounts,
		HostedUserExecJobs:  agents.ExecLiveUserCounts,
		// A session that left the index may have ended for good: its
		// scheduled prompts go once the runner no longer knows it.
		SessionForgotten: func(id string) {
			cron.sessionForgotten(agents, id)
			alarmsHost.sessionForgotten(id)
		},
		// The companion director's lightweight warm pool, shared across the
		// daemon's registered harness backends.
		BoardAudit:           boardAuditAdapter{boards: boards, agents: agents, pool: ephemeralPool},
		CompanionPool:        companionPoolAdapter{pool: ephemeralPool},
		EphemeralCalls:       ephemeralCallLogAdapter{log: ephemeralPool.CallLog(), runner: agents},
		ClaudeImport:         claudeImportAdapter{agents: agents, pool: ephemeralPool},
		SessionMigration:     agents,
		AccountChanged:       func() { ephemeralPool.InvalidateHarness("") },
		AgentRecordValidator: wsagent.ValidateLegacyRecord,
		OnSessionGC: func(ctx context.Context, now time.Time, retention time.Duration, check wsdashboard.SessionGCCheck) error {
			return records.PruneSessions(ctx, now, retention, check, doStates)
		},
		OnCacheGC: func(ctx context.Context) {
			agents.SweepClosedNativeDiscards(ctx)
			agents.SweepOrphanNativeSessions(ctx)
		},
		OnAgentsReady: miniChat.start,
		OnMetaReady: func(d *wsdashboard.Daemon, store *wsmeta.Store, snap *wsmeta.Snapshot) {
			if snap != nil {
				trackerHookSnapshot = &wsmeta.Snapshot{TrackerHooks: snap.TrackerHooks}
			}
			miniChat.bind(d, store, snap)
			meetingsHost.live.Store(d)
			if err := remoteMail.open(dir, d, agents); err != nil {
				fmt.Fprintf(logw, "dashboard: remote mailbox unavailable: %v\n", err)
			}
			if err := remoteBridge.open(dir, d, remoteMail); err != nil {
				fmt.Fprintf(logw, "dashboard: remote bridge unavailable: %v\n", err)
			}
			hiredFn := d.RecordHired
			onHired.Store(&hiredFn)
		},
		BeforeUnlock: func() {
			miniChat.close()
			alarmsHost.closeWatcher()
			remoteStartupMu.Lock()
			cancelRemoteMail()
			stopMailboxRelief.call()
			wsmailbox.ResetActiveSessions()
			stopRemoteMail.call()
			remoteStartupMu.Unlock()
			var wg sync.WaitGroup
			run := func(fn func()) {
				wg.Add(1)
				go func() {
					defer wg.Done()
					fn()
				}()
			}
			run(func() {
				if err := boards.Close(); err != nil {
					fmt.Fprintf(logw, "dashboard: whiteboard close: %v\n", err)
				}
			})
			run(closeDoStates)
			run(exportMailbox.call)
			// Stop tracker watch/poll/hooks before SQLite closes and before
			// dashboard.lock is released so no hook writes race teardown (2122).
			run(stopTrackers.call)
			// Under the lock, so the successor never fires the same schedules.
			run(func() { cron.close(logw) })
			run(func() { alarmsHost.close(logw) })
			// And so the successor's user commands are the only ones that commit.
			run(func() {
				if u := host.userCmds.Load(); u != nil {
					if err := u.Close(); err != nil {
						fmt.Fprintf(logw, "dashboard: user commands close: %v\n", err)
					}
				}
			})
			// Terminate cached ephemeral processes and prune temp dirs before
			// releasing the singleton lock.
			run(stopPiProbe)
			run(closePool)
			run(companion.Close)
			wg.Wait()
			if err := remoteBridge.close(); err != nil {
				fmt.Fprintf(logw, "dashboard: remote bridge close: %v\n", err)
			}
			if err := remoteMail.close(); err != nil {
				fmt.Fprintf(logw, "dashboard: remote mailbox close: %v\n", err)
			}
		},
	})
	splash := progress.splash
	defer splash.Close()
	if err != nil {
		stopPiProbe()
		closeDoStates()
		// Pre-bind failures leave ownership here. After a successful bind,
		// StartDaemon has already closed the store under the lock.
		_ = records.Close()
		_ = remoteBridge.close()
		_ = remoteMail.close()
	}
	if errors.Is(err, wsdashboard.ErrLocked) {
		closePool()
		closeTracker()
		fmt.Fprintln(os.Stderr, "ws-mcp dashboard: another dashboard daemon is running (it holds the lock); exiting")
		return 3
	}
	if err != nil {
		splash.Close()
		closePool()
		closeTracker()
		return fail(err)
	}
	progress.bindDaemon(daemon)
	progress.report(wssplash.StageIndex)
	postStartDone := make(chan struct{})
	stopReadyBarrier := startStartupReadyBarrier(
		daemon.InitialRefreshDone(),
		postStartDone,
		daemon.Done(),
		func() {
			completeStartupReady(progress.report, splash, wssplash.DefaultReadyDrainTimeout)
		},
		func() {
			splash.Close()
		},
	)
	defer stopReadyBarrier()
	agents.SetUserRouter(ephemeralPool, daemon.RouterChanged)
	bindArchiveRunner(agents, daemon, dir)
	hashPhase.Log(logw, "dashboard", "executableHash")
	// Open the store now, so the start's import of the legacy files (and a
	// wait on a predecessor still releasing the ring) is not on a session's
	// first mailbox call.
	mailPhase := wsstate.BeginStartupPhase()
	if _, err := wsmailbox.OpenPersistent(wsmailbox.Paths{}); err != nil {
		fmt.Fprintf(logw, "dashboard: mailbox store: %v\n", err)
	} else {
		remoteStartupMu.Lock()
		stopMailboxRelief.set(startMailboxReliefAfterRefresh(remoteMailCtx, daemon.InitialRefreshDone(), wsmailbox.TriggerStartupRelief))
		remoteStartupMu.Unlock()
	}
	mailPhase.Log(logw, "dashboard", "OpenPersistent")
	// Serialize worker creation/binding with teardown: cancellation before a
	// late binding must never let reconciliation race the closed stores.
	remoteStartupMu.Lock()
	stopRemoteMail.set(startRemoteMailAfterRefresh(remoteMailCtx, daemon.InitialRefreshDone(), remoteMail.reconcile, remoteBridge.start, logw))
	remoteStartupMu.Unlock()
	stopMailboxSweep := startMailboxSweep(logw)
	// The export for a previous version runs under the dashboard lock: an
	// older daemon that takes the lock after it never has its own mail
	// overwritten by it. The sweep stops first, so it makes no store call
	// once the persistent mode is off.
	exportMailbox.set(func() {
		stopMailboxSweep()
		if err := wsmailbox.ClosePersistent(); err != nil {
			fmt.Fprintf(logw, "dashboard: mailbox store close: %v\n", err)
		}
	})
	wsdashboard.LogDevAssets(logw, devRoot)
	// Old staged builds, rollback entries and proj/ artifacts are collected
	// by the daemon's background cache GC (wsdashboard.CacheGCConfig), never
	// on this startup path; the running build and the one recorded for
	// restart are pinned.
	trackerChanged.set(daemon.TrackerChanged)
	agyActivity.set(daemon.AgyActivity)
	quotaFn := daemon.QuotaResetAt
	quotaResetAt.Store(&quotaFn)
	quotaSlotFn := daemon.QuotaResetAtForSlot
	quotaResetAtForSlot.Store(&quotaSlotFn)
	quotaAdmissionFn := daemon.QuotaAdmissionForSlot
	quotaAdmissionForSlot.Store(&quotaAdmissionFn)
	harnessTokenUsageFn := daemon.RecordHarnessTokenUsage
	harnessTokenUsage.Store(&harnessTokenUsageFn)
	readers.bind(host, daemon)
	labels.daemon.Store(daemon)
	daemon.SetCompanionHolderAlive(companion.IsHolderAlive)
	daemon.SetCompanionWake(companion.OnUserWake)
	daemon.SetCompanionMessengerClosed(companion.OnMessengerClosed)
	daemon.SetCompanionAgents(companion.AgentsReadback)
	daemon.SetCompanionBrain(companion.BrainEndpoint)
	daemon.SetCompanionStudioSession(companion.StudioSession)
	daemon.SetCompanionPuppeteerTier(companion.PuppeteerTier)
	daemon.SetCompanionPersonaChanged(companion.OnPersonaChanged)
	daemon.SetCompanionLevelOff(companion.OnCompanionDisabled)
	daemon.SetCompanionStudioGuardedStop(companion.StopStudioSessionGuarded)
	companion.Start()
	execJobsChanged := func() {
		// Publish the RAM count projection before waking directory readers.
		agents.ExecJobsChanged()
		if d := host.live.Load(); d != nil {
			d.ExecJobsChanged()
		}
	}
	agents.SetExecPresentationChanged(execJobsChanged)
	defer agents.SetExecPresentationChanged(nil)
	agents.SetWebResearchChanged(execJobsChanged)
	execjob.SetActiveObserver(execJobsChanged)
	defer execjob.SetActiveObserver(nil)
	// Under the lock and with the runner started: a completion notice for
	// a conversation the runner does not know yet would be dropped.
	registerLockHistory(dir, daemon)
	defer daemon.CloseLockHistory()
	execLink.lockFinished = daemon.RecordLockFinished
	execLink.locksReady = daemon.LockServiceChanged
	execLink.lockHosts = daemon.LockHosts
	// Alert history opens later in alarmsHost.open. AlertExecNotice loads its
	// store atomically per call and passes text through while it is nil.
	execLink.notice = daemon.AlertExecNotice
	hostedExec := openHostedExecWithHolders(dir, holders, agents, execLink, logw, execJobsChanged)
	daemon.SetLockService(execLink)
	host.exec.Store(hostedExec)
	// Settled either way (nil when unavailable): a cutover connection that
	// arrived during the start lists its exec tools now, or learns there are none.
	close(execReady)
	if hostedExec != nil {
		// The dashboard's `!` commands run on the same jobs and runner.
		daemon.SetComposerExec(composerExec{hosted: hostedExec, runner: agents})
		// And the job HUD's reads and stop: the same binding.
		daemon.SetExecJobs(composerExec{hosted: hostedExec, runner: agents})
		daemon.SetExecInventory(hostedExec.Inventory)
	}
	// The user commands (command slots) open under the lock too, once the
	// runner knows its conversations: the commands of a conversation it lost
	// are dropped, and each change wakes the open pages.
	if u, err := openUserCommands(dir, agents, daemon.UserCommandsChanged, logw); err != nil {
		fmt.Fprintf(logw, "dashboard: user commands unavailable: %v\n", err)
	} else {
		host.userCmds.Store(u)
		daemon.SetUserCommands(u)
	}
	// Settled either way: a lead that connected during the start lists its tools now.
	close(userCmdsReady)
	alarmsHost.open(dir, daemon, agents, boards, ephemeralPool, host, logw)
	// The jobs a predecessor left are settled: the runner's report holds,
	// sleep and close cascade read them from now on.
	if hostedExec != nil {
		agents.BindExecJobs(hostedExec)
	} else {
		agents.BindExecJobs(nil)
	}
	// Start ran before this Store, so its wakes read no jobs: a job a
	// predecessor left running reaches the rail with this one.
	execJobsChanged()
	// Scheduled prompts open under the lock too, once the runner knows its
	// conversations: the start reaps schedules of sessions it lost and
	// rebuilds which fires still wait in an inbox.
	if sched := openCron(dir, agents, logw); sched != nil {
		cron.sched.Store(sched)
		host.cron.Store(sched)
		agents.BindCron(sched)
		// The composer's cron capsule reads and deletes the lead's schedules,
		// and every change wakes the open pages with an opaque revision.
		bindCronDashboard(daemon, sched)
		// A conversation the runner forgot between the start's existence
		// check and the binding had its notice dropped: reap it now, after the
		// binding, so none is missed on either side.
		sched.Reconcile()
	}
	cron.markReady()
	// The hooks read the stores on every change signal the page gets from
	// the watch and the poll; the watch also sees the daemon's own writes.
	nudgeHooks, stopHooks := startTrackerHooksWithMeta(tracker, trackerErr, dir, daemon.Endpoint().Port, logw, daemon.Meta(), trackerHookSnapshot)
	trackerHookSnapshot = nil
	stopPoll := startTrackerPoll(tracker, trackerErr, func() {
		daemon.TrackerChanged()
		nudgeHooks()
	}, logw)
	stopWatch := startTrackerWatch(tracker, trackerErr, func() {
		daemon.TrackerChanged()
		support.CloseUnregistered()
		nudgeHooks()
	})
	var stopTrackersOnce sync.Once
	stopAllTrackers := func() {
		stopTrackersOnce.Do(func() {
			stopWatch()
			stopPoll()
			stopHooks()
		})
	}
	stopTrackers.set(stopAllTrackers)
	totalPhase.Log(logw, "dashboard", "dashboardCommand_total")
	close(postStartDone)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	select {
	case sig := <-signals:
		shutdownDashboardSignal(logw, sig, daemon.Close)
	case <-daemon.Done():
	}
	// Close already exported the mailbox under the lock; this is the
	// fallback for a Close that ran before the export was bound, and a
	// no-op after it (stopMailboxSweep and ClosePersistent are idempotent).
	stopMailboxSweep()
	if err := wsmailbox.ClosePersistent(); err != nil {
		fmt.Fprintf(logw, "dashboard: mailbox store close: %v\n", err)
	}
	// The lock and endpoint are released (the successor is starting); a
	// hosted call that outlived the drain budget still runs and ends on its
	// own, and the replacement goroutine, when one runs, spawns the
	// successor. Both finish before this process exits.
	linger, cancel := context.WithTimeout(context.Background(), hostedCallLinger)
	if !daemon.WaitProxy(linger) {
		fmt.Fprintf(logw, "dashboard: a hosted call still runs after %s; exiting\n", hostedCallLinger)
	}
	cancel()
	host.wait()
	// The jobs keep running under their holders for the next daemon.
	if hosted := host.exec.Load(); hosted != nil {
		if err := hosted.Close(); err != nil {
			fmt.Fprintf(logw, "dashboard: hosted exec close: %v\n", err)
		}
	}
	cron.close(logw)
	alarmsHost.close(logw)
	stopAllTrackers()
	companion.Close()
	closePool()
	// Daemon.Close joins its agent runner before Done; WaitProxy bounds proxy
	// callers (one outliving hostedCallLinger may still admit work, which this
	// bounded drain reports) and host.wait joins replacement work.
	drainCtx, drainCancel := context.WithTimeout(context.Background(), dashboardBackgroundDrainBudget)
	if sweeps, renders := mcp.DrainBackground(drainCtx); sweeps != 0 || renders != 0 {
		fmt.Fprintf(logw, "dashboard: background drain expired: sweeps=%d renders=%d\n", sweeps, renders)
	}
	drainCancel()
	closeTracker()
	return 0
}

const dashboardBackgroundDrainBudget = 10 * time.Second

// companionPoolAdapter bridges *wsagent.EphemeralPool to wsdashboard's
// CompanionEphemeralRunner interface (wsdashboard cannot import wsagent).
type companionPoolAdapter struct {
	pool *wsagent.EphemeralPool
}

func (a companionPoolAdapter) SupportsHarness(harness string) bool {
	return a.pool != nil && a.pool.SupportsHarness(harness)
}

// InvalidateHarness evicts only harness's warm pool slots for the harness
// update stop. An empty harness evicts nothing here: the pool reads it as
// every harness, which the update helper must never request.
func (a companionPoolAdapter) InvalidateHarness(harness string) int {
	if a.pool == nil || strings.TrimSpace(harness) == "" {
		return 0
	}
	return a.pool.InvalidateHarness(harness)
}

func (a companionPoolAdapter) Execute(ctx context.Context, req wsdashboard.CompanionEphemeralRequest) (string, error) {
	mode := wsagent.PureOneShot
	if req.Mode == wsdashboard.CompanionModeBoundedRotation {
		mode = wsagent.BoundedRotation
	}
	return a.pool.Execute(ctx, wsagent.EphemeralRequest{
		Acquire: wsagent.AcquireSpec{
			Harness:      req.Harness,
			Model:        req.Model,
			Effort:       req.Effort,
			Provider:     req.Provider,
			Mode:         mode,
			MaxTurns:     req.MaxTurns,
			MaxTokens:    req.MaxTokens,
			SystemPrompt: req.SystemPrompt,
			IdleTTL:      req.IdleTTL,
		},
		Prompt:  req.Prompt,
		Timeout: req.Timeout,
		Attribution: wsagent.EphemeralAttribution{
			Role:    req.Role,
			Tier:    req.Tier,
			Session: req.Session,
		},
	})
}

// ephemeralCallLogAdapter bridges *wsagent.EphemeralCallLog to wsdashboard's
// EphemeralCallLogSource interface (wsdashboard cannot import wsagent).
type ephemeralCallLogAdapter struct {
	log *wsagent.EphemeralCallLog
	// runner is nil-safe: companion-only constructions leave it nil and
	// List then omits the optional router_pre_execute field.
	runner *wsagent.Runner
}

func (a ephemeralCallLogAdapter) List(session string) wsdashboard.EphemeralCallList {
	src := a.log.List(session)
	calls := make([]wsdashboard.EphemeralCallSummary, len(src.Calls))
	for i, c := range src.Calls {
		calls[i] = adaptEphemeralSummary(c)
	}
	return wsdashboard.EphemeralCallList{
		Rev:              src.Rev,
		Capacity:         src.Capacity,
		OnCount:          src.OnCount,
		ErrCount:         src.ErrCount,
		TotalRecorded:    src.TotalRecorded,
		EvictedCount:     src.EvictedCount,
		Calls:            calls,
		RouterPreExecute: a.runner.RouterPreExecute(session),
	}
}

func (a ephemeralCallLogAdapter) Get(id string) (wsdashboard.EphemeralCallDetail, bool) {
	src, ok := a.log.Get(id)
	if !ok {
		return wsdashboard.EphemeralCallDetail{}, false
	}
	return adaptEphemeralDetail(src), true
}

func (a ephemeralCallLogAdapter) Status() (rev uint64, on int, errCount int, wake <-chan struct{}) {
	return a.log.Status()
}

func adaptEphemeralDetail(d wsagent.EphemeralCallDetail) wsdashboard.EphemeralCallDetail {
	return wsdashboard.EphemeralCallDetail{
		EphemeralCallSummary: adaptEphemeralSummary(d.EphemeralCallSummary),
		SystemPrompt:         adaptEphemeralBody(d.SystemPrompt),
		Prompt:               adaptEphemeralBody(d.Prompt),
		Output:               adaptEphemeralBody(d.Output),
		Error:                adaptEphemeralBody(d.Error),
		// Get already returns a detached verdict.
		RouterVerdict: d.RouterVerdict,
	}
}

func adaptEphemeralSummary(c wsagent.EphemeralCallSummary) wsdashboard.EphemeralCallSummary {
	// List and Get already return detached snapshots, including token counts.
	var usage *wsdashboard.EphemeralCallUsage
	if c.Usage != nil {
		u := wsdashboard.EphemeralCallUsage(*c.Usage)
		usage = &u
	}
	var fold *wsdashboard.EphemeralFoldDiagnostics
	if c.Fold != nil {
		f := wsdashboard.EphemeralFoldDiagnostics(*c.Fold)
		fold = &f
	}
	return wsdashboard.EphemeralCallSummary{
		ID:        c.ID,
		Seq:       c.Seq,
		Status:    string(c.Status),
		Role:      c.Role,
		Tier:      c.Tier,
		Session:   c.Session,
		Harness:   c.Harness,
		Model:     c.Model,
		Effort:    c.Effort,
		Mode:      c.Mode,
		CreatedAt: c.CreatedAt,
		StartedAt: c.StartedAt,
		EndedAt:   c.EndedAt,
		Usage:     usage,
		Fold:      fold,
		ErrorCode: c.ErrorCode,
		Flags: wsdashboard.EphemeralCallFlags{
			Redacted:  c.Flags.Redacted,
			Truncated: c.Flags.Truncated,
			Rejected:  c.Flags.Rejected,
		},
	}
}

func adaptEphemeralBody(b *wsagent.EphemeralCallBody) *wsdashboard.EphemeralCallBody {
	if b == nil {
		return nil
	}
	cp := wsdashboard.EphemeralCallBody{
		Text:          b.Text,
		OriginalBytes: b.OriginalBytes,
		Truncated:     b.Truncated,
		Redactions:    b.Redactions,
	}
	return &cp
}

// trackerWatchInterval is the daemon's tracker store watch period (a test
// seam).
var trackerWatchInterval = wstrackerhost.DefaultWatchInterval

// startTrackerWatch runs the tracker's store watch in the daemon on h, so a
// write by another process (a lead session's or a support agent's ws-mcp)
// calls onChange within trackerWatchInterval; onChange is
// also what a page read that served the last state calls when the store's
// reload lands. newErr is h's creation error: the daemon runs without the
// watch. The caller closes h.
func startTrackerWatch(h *wstrackerhost.Host, newErr error, onChange func()) (stop func()) {
	if newErr != nil {
		return func() {}
	}
	return h.StartWatch(trackerWatchInterval, onChange)
}

// startTrackerHooks runs the tracker event hooks (wstrackerhook) on h, with
// the hooks file and their state in the daemon's state directory dir and
// each event's url on the daemon's loopback port. nudge asks for a read of
// every store; stop kills a running hook and drops the queued ones. newErr
// is h's creation error: no hook runs. The caller closes h after stop.
func startTrackerHooks(h *wstrackerhost.Host, newErr error, dir string, port int, logw io.Writer) (nudge, stop func()) {
	return startTrackerHooksWithMeta(h, newErr, dir, port, logw, nil, nil)
}

func startTrackerHooksWithMeta(h *wstrackerhost.Host, newErr error, dir string, port int, logw io.Writer, meta *wsmeta.Store, snap *wsmeta.Snapshot) (nudge, stop func()) {
	if newErr != nil {
		return func() {}, func() {}
	}
	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	r := wstrackerhook.Start(wstrackerhook.Options{Dir: dir, Source: h, Log: logw, BaseURL: func() string { return base }, Meta: meta, MetaSnapshot: snap})
	return r.Nudge, r.Close
}

// startTrackerPoll runs the tracker's background poll in the daemon on h:
// every wstrackerhost.DefaultPollInterval, a fetch of every registered
// store, whatever workflow.tracker_enabled says (the knob gates only manual
// text), and onRound after the first round and each later one that changed
// something (wstrackerhost.Host.PollOnce). While it runs, a ws-mcp's pre-read
// check leaves the network to it. newErr is h's creation error: it is
// logged once, and the daemon runs without the poll. The caller closes h.
func startTrackerPoll(h *wstrackerhost.Host, newErr error, onRound func(), logw io.Writer) (stop func()) {
	if newErr != nil {
		fmt.Fprintf(logw, "ws-mcp dashboard: tracker poll not started: %v\n", wstrackerhost.RedactCredentials(newErr.Error()))
		return func() {}
	}
	return h.StartPoll(wstrackerhost.DefaultPollInterval, onRound)
}

// trackerStoreRoot returns a tracker store's working root for the support
// conversations: the registry entry's directory on the daemon's tracker
// host h, the same root the tracker gate pins a support conversation's
// writes to. newErr is h's creation error; every store is unknown then.
func trackerStoreRoot(h *wstrackerhost.Host, newErr error) func(id string) (string, error) {
	return func(id string) (string, error) {
		if newErr != nil {
			return "", redacted(newErr)
		}
		e, err := h.Entry(id)
		if errors.Is(err, wstrackerhost.ErrNotRegistered) {
			return "", fmt.Errorf("%w: %v", wsagent.ErrStoreUnregistered, redacted(err))
		}
		if err != nil {
			return "", redacted(err)
		}
		return e.Dir, nil
	}
}

// mailLabels is the daemon's mail sender-label view (mcp.MailLabelFunc): a
// spawned child's agent.spawn label, else a session's dashboard title, both
// read from memory. Each source binds once it exists; until then a sender
// has no label from it.
type mailLabels struct {
	agents atomic.Pointer[wsagent.Runner]
	daemon atomic.Pointer[wsdashboard.Daemon]
}

func (l *mailLabels) label(viewerRoot, replyID string) string {
	label := ""
	if r := l.agents.Load(); r != nil {
		label = r.SpawnLabel(replyID)
	}
	if d := l.daemon.Load(); d != nil {
		return d.MailHierarchy(viewerRoot, replyID, label)
	}
	return label
}

// credentialStatus is the provider credential store's status as the agent
// runner reads it: whether a provider has a credential configured. It never
// returns a key. A nil store (unavailable) answers nothing, so no harness is
// held back by it.
func credentialStatus(store *wscred.Store) func(provider string) (bool, error) {
	if store == nil {
		return nil
	}
	return func(provider string) (bool, error) {
		statuses, err := store.Status()
		if err != nil {
			return false, err
		}
		for _, st := range statuses {
			if string(st.Provider) == provider {
				return st.Configured, nil
			}
		}
		return false, nil
	}
}

func newDashboardHolders(dir string, logw io.Writer, execLink *hostedExecLink, executable wsholdergo.ExecutableIdentity) *holderhub.Hub {
	// Production Core/PTY holders live under <dashboardDir>/live/holders-go so
	// they stay disjoint from <dashboardDir>/holders-go, where pre-64e1cf37 test
	// binaries resolved their implicit default root. Pre-cutover production
	// holders found there are drained, never extended (newDashboardHoldersWithCore).
	return newDashboardHoldersWithCore(dir, logw, execLink, wsholdergo.EnsureOptions{CacheDir: filepath.Join(dir, "live"), Executable: executable})
}

func newDashboardHoldersWithCore(dir string, logw io.Writer, execLink *hostedExecLink, opts wsholdergo.EnsureOptions) *holderhub.Hub {
	var hub *holderhub.Hub
	onExit := execLink.onExit(persistHolderExit(dir, logw, func() wsholder.Listing {
		if hub == nil {
			return wsholder.Listing{}
		}
		return hub.Snapshot()
	}))

	holders := wsholder.New(wsholder.Options{
		Dir:          filepath.Join(dir, wsholder.DirName),
		Log:          logw,
		OnExit:       onExit,
		AuditChannel: true,
	})
	if opts.PrepareLaunch == nil {
		opts.PrepareLaunch = dashboardHolderLaunch(dir, logw, opts)
		if opts.PrepareShardLaunch == nil {
			opts.PrepareShardLaunch = dashboardShardLaunch(opts.PrepareLaunch)
		}
	}
	coreManager, err := wsholdergo.NewManager(opts)
	if err != nil {
		panic(err)
	} // dir is the daemon's already resolved absolute state directory.
	ptyOpts := opts
	ptyOpts.Kind = "pty"
	ptyManager, err := wsholdergo.NewManager(ptyOpts)
	if err != nil {
		panic(err)
	}
	hubOpts := holderhub.Options{Legacy: holders, Core: coreManager, PTY: ptyManager, RequireCoreShards: true, OnExit: onExit, Log: logw}
	// A v0.55.6 daemon kept its Core/PTY generations under <dir>/holders-go[/pty].
	// Drain-only managers let this daemon adopt, stop and retire those children
	// (clean forward upgrade) while every new generation starts under
	// opts.CacheDir. They are omitted when opts.CacheDir already is dir.
	if filepath.Clean(opts.CacheDir) != filepath.Clean(dir) {
		drainOpts := wsholdergo.EnsureOptions{CacheDir: dir, Executable: opts.Executable, Observe: opts.Observe, DrainOnly: true}
		if hubOpts.LegacyCore, err = wsholdergo.NewManager(drainOpts); err != nil {
			panic(err)
		}
		drainOpts.Kind = "pty"
		if hubOpts.LegacyPTY, err = wsholdergo.NewManager(drainOpts); err != nil {
			panic(err)
		}
	}
	hub = holderhub.New(hubOpts)
	hub.AddSink(execLink)
	return hub
}

var prepareDashboardSuccessor = wsdashboard.PrepareDetachedSuccessor

// dashboardStarters wires the detached diagnostic transfer. Each
// spawn or prepare mints a fresh attempt nonce and appends the private flag to the same-build
// candidate's arguments (the candidate is this executable or its
// staged copy), so a detached successor can report its typed cutover
// diagnostic back through the attempt slot. A nil transfer creates an
// ephemeral one for callers that never read the slot (LAN replacement);
// the daemon-start starter passes its own so it can merge the result.
// The in-process serve path never goes through here.
func dashboardStarters(ctx context.Context, dir string, candidate func() (string, error), strict bool, transfer *daemonCutoverDiagnosticTransfer) (dashboardSpawner, dashboardPreparer, func() <-chan error) {
	if transfer == nil {
		transfer = newDaemonCutoverDiagnosticTransfer(dir)
	}
	// Replace latestDone on every cold spawn so a wait never observes
	// a stale exit from an earlier spawn.
	var mu sync.Mutex
	var latestDone <-chan error
	spawn := func(args []string) error {
		exe, err := candidate()
		if err != nil {
			return err
		}
		args = appendDaemonCutoverDiagFlag(args, transfer.mint())
		done, err := wsdashboard.SpawnDetachedContextWithExit(ctx, exe, append(args, "--lock-wait", wsdashboard.SuccessorLockWait.String()), dir, strict)
		mu.Lock()
		latestDone = done
		mu.Unlock()
		return err
	}
	successorDone := func() <-chan error {
		mu.Lock()
		defer mu.Unlock()
		return latestDone
	}
	prepare := func(args []string) (func(bool) error, error) {
		exe, err := candidate()
		if err != nil {
			return nil, err
		}
		args = appendDaemonCutoverDiagFlag(args, transfer.mint())
		preflight, cancel := context.WithTimeout(ctx, 2*wsdashboard.DefaultStartWait)
		defer cancel()
		return prepareDashboardSuccessor(preflight, exe, args, dir, strict)
	}
	return spawn, prepare, successorDone
}

// startDashboard ensures a daemon at least as new as this ws-mcp runs, in the
// LAN mode the global dashboard.lan_enabled value asks for (a same-version
// daemon in the other mode, or from an older build time, is replaced), when
// the dashboard key is on. Retained for Ensure option-wiring tests; errors and
// unavailable outcomes are logged to logw.
func startDashboard(ctx context.Context, settings mcp.DashboardSettings, dir string, buildTime int64, contentHash string, spawn dashboardSpawner, prepare dashboardPreparer, logw io.Writer) wsdashboard.Outcome {
	if !settings.Enabled {
		return ""
	}
	if err := wsdashboard.ValidateCommandVersion(version); err != nil {
		fmt.Fprintf(logw, "ws-mcp: dashboard unavailable: %v\n", err)
		return wsdashboard.OutcomeUnavailable
	}
	outcome, err := wsdashboard.Ensure(ctx, wsdashboard.EnsureOptions{
		Dir:                 dir,
		Version:             version,
		BuildTime:           buildTime,
		ContentHash:         contentHash,
		Port:                settings.Port,
		LAN:                 settings.LAN,
		Spawn:               spawn,
		SpawnBeforeShutdown: true,
		JoinStarterLock:     true,
		PrepareSuccessor:    prepare,
		Log:                 logw,
	})
	if err != nil {
		fmt.Fprintf(logw, "ws-mcp: dashboard unavailable: %v\n", err)
	} else if outcome == wsdashboard.OutcomeUnavailable {
		fmt.Fprintln(logw, "ws-mcp: dashboard unavailable: no daemon answered after starting one (another may hold the lock without answering)")
	}
	return outcome
}
