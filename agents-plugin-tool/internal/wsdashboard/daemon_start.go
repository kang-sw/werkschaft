// daemon_start.go holds daemon startup and listener selection.
package wsdashboard

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsostelemetry"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wsweather"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

// StartDaemon takes the single-instance lock, binds the port, writes the
// endpoint file, and starts serving. It returns ErrLocked when another
// daemon still holds the lock after the lock wait.
func StartDaemon(opts DaemonOptions) (*Daemon, error) {
	return startDaemonWithPricing(opts, func(s *planUsageStore) { s.startPricing() })
}

// startDaemonWithPricing lets fixtures omit external refreshes or supply a local
// pricing service, without changing production startup or the public options.
func startDaemonWithPricing(opts DaemonOptions, startPricing func(*planUsageStore)) (*Daemon, error) {
	return startDaemonWithHooks(opts, startPricing, defaultHolderCutoverStartHooks())
}

// startDaemonWithHooks adds package-local deterministic cutover fault seams for
// tests without mutating global state or widening the public options.
func startDaemonWithHooks(opts DaemonOptions, startPricing func(*planUsageStore), hooks holderCutoverStartHooks) (*Daemon, error) {
	hooks = hooks.normalize()
	totalPhase := wsstate.BeginStartupPhase()
	if opts.Dir == "" {
		return nil, errors.New("dashboard: empty state directory")
	}
	if err := os.MkdirAll(opts.Dir, 0o755); err != nil {
		return nil, err
	}
	wait := opts.LockWait
	if wait <= 0 {
		wait = DefaultLockWait
	}
	reportProgress := func(stage string) {
		if opts.OnStartupProgress != nil {
			opts.OnStartupProgress(stage)
		}
	}
	lock := flock.New(filepath.Join(opts.Dir, lockFileName))
	reportProgress("lock")
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	locked, err := lock.TryLockContext(ctx, lockRetryDelay)
	cancel()
	if !locked {
		_ = lock.Close()
		if err != nil && !errors.Is(err, context.DeadlineExceeded) {
			return nil, fmt.Errorf("dashboard lock: %w", err)
		}
		return nil, ErrLocked
	}

	var endLog func()
	if opts.LogUnderLock != nil {
		endLog = opts.LogUnderLock()
	}
	var (
		metaStore   *wsmeta.Store
		metaSnap    *wsmeta.Snapshot
		sessionKeys *sessionKeyLifecycle
		d           *Daemon
	)
	started := false
	defer func() {
		if !started {
			if d != nil {
				// Roll back resources opened before pre-publish failure. These
				// closes are idempotent with cleanupBeforePublish and pricing must
				// join before the metadata store closes.
				if d.planUsage != nil {
					d.planUsage.close(context.Background())
				}
				d.closeCompanionMessengerRing()
				d.foreign.close()
			}
			if sessionKeys != nil {
				sessionKeys.closeKeys()
			}
			if metaStore != nil {
				_ = metaStore.Close()
			}
			if endLog != nil {
				endLog()
			}
			_ = lock.Unlock()
		}
	}()

	logw := opts.Log
	if logw == nil {
		logw = io.Discard
	}
	defer totalPhase.Log(logw, "dashboard", "StartDaemon_total")
	floor, hasFloor, err := checkMinorFloorForIntent(opts.Dir, opts.Version, opts.StartIntent, opts.BelowFloor)
	if err != nil {
		fmt.Fprintf(logw, "dashboard: minor floor refused start: %v\n", err)
		return nil, err
	}
	crossing := firstHolderCutoverCrossing(opts.Version, floor, hasFloor)
	// Pending-recovery marker beside the floor. It is honored only when the
	// marker floor has committed (committed floor >= marker floor) and the
	// candidate is compatible with it (candidate minor >= marker floor):
	// the restart then recomputes the plan read-only, unions the original
	// candidate IDs, and finishes recovery without a destructive stop or
	// fresh consent. Forward retries keep working because both comparisons
	// are >=, never equality (a retry under a newer committed floor still
	// honors the marker). Once the floor has committed, the marker MUST
	// survive until settlement completes: an incompatible candidate (below
	// the marker floor, even with BelowFloor authorization) refuses with
	// the marker retained and the committed floor untouched — it is never
	// thrown away, and updateMinorFloor never lowers the floor out from
	// under pending recovery. A marker found before its floor commits is a
	// pre-floor crash remnant: clean it before any advance and never honor
	// it, so it cannot authorize a later unconsented crossing.
	intent, hasIntent, intentErr := hooks.readIntent(opts.Dir)
	if intentErr != nil {
		guided := holderCutoverIntentReadError(intentErr)
		fmt.Fprintf(logw, "dashboard: %v\n", guided)
		return nil, guided
	}
	committedFloor := hasFloor && floor.Compare(holderCutoverFloor) >= 0
	candidateMinor, candidateOK := parseMinorFromVersion(opts.Version)
	pendingRecovery := false
	if hasIntent {
		intentFloor, intentFloorErr := intentFloorMinor(intent)
		floorCommitted := committedFloor && floor.Compare(intentFloor) >= 0
		switch {
		case intentFloorErr != nil:
			guided := holderCutoverIntentReadError(intentFloorErr)
			fmt.Fprintf(logw, "dashboard: %v\n", guided)
			return nil, guided
		case floorCommitted && candidateOK && candidateMinor.Compare(intentFloor) >= 0:
			// Compatible candidate at or above the marker floor. BelowFloor
			// does not discard committed recovery; it is simply irrelevant
			// here because settlement must complete before the marker clears.
			pendingRecovery = true
		case floorCommitted:
			// The committed floor reached the marker floor, so the marker is
			// part of the committed cutover: refuse incompatible candidates
			// (below the marker floor, or unparseable) and retain it.
			guided := holderCutoverPendingError(errors.New("candidate minor is below the pending cutover intent floor"))
			fmt.Fprintf(logw, "dashboard: %v\n", guided)
			return nil, guided
		case committedFloor:
			// A committed cutover floor below the marker floor does not match
			// the committed state the marker claims: refuse and retain rather
			// than honor or discard. Unreachable in the production write
			// order (the marker floor commits itself); defense in depth.
			guided := holderCutoverPendingError(errors.New("committed minor floor does not reach the pending cutover intent floor"))
			fmt.Fprintf(logw, "dashboard: %v\n", guided)
			return nil, guided
		default:
			// Pre-floor remnant: its floor never committed, so it cannot
			// authorize anything. Clean it before any advance.
			if err := hooks.clearIntent(opts.Dir); err != nil {
				guided := holderCutoverIntentReadError(err)
				fmt.Fprintf(logw, "dashboard: %v\n", guided)
				return nil, guided
			}
			hasIntent = false
		}
	}
	var staged holderCutoverStage
	stagedOK := false
	cutoverPending := pendingRecovery
	var cutoverAgentIDs []string
	if pendingRecovery {
		// No stopPriorMinorHolders and no consent flag: the persisted
		// marker is the consent record. Quiescence first, so live or new
		// holder work refuses instead of being settled as dead.
		reportProgress(successorStageCutover)
		if err := hooks.verifyQuiescent(context.Background(), opts.Dir); err != nil {
			guided := holderCutoverPendingError(err)
			fmt.Fprintf(logw, "dashboard: %v\n", guided)
			return nil, guided
		}
		stage, stageErr := hooks.stage(context.Background(), opts.Dir)
		if stageErr != nil {
			guided := holderCutoverPendingError(stageErr)
			fmt.Fprintf(logw, "dashboard: %v\n", guided)
			return nil, guided
		}
		staged, stagedOK = stage, true
		union, unionErr := unionCutoverAgentIDs(intent.AgentIDs, stage.agentIDs())
		if unionErr != nil {
			guided := holderCutoverPendingError(unionErr)
			fmt.Fprintf(logw, "dashboard: %v\n", guided)
			return nil, guided
		}
		cutoverAgentIDs = union
	} else if crossing {
		reportProgress(successorStageCutover)
		if opts.CutoverStopHolders {
			if err := hooks.stopPriorMinorHolders(context.Background(), opts.Dir); err != nil {
				guided := holderCutoverOptInError(err)
				fmt.Fprintf(logw, "dashboard: %v\n", guided)
				return nil, guided
			}
			stage, stageErr := hooks.stage(context.Background(), opts.Dir)
			if stageErr != nil {
				guided := holderCutoverOptInError(stageErr)
				fmt.Fprintf(logw, "dashboard: %v\n", guided)
				return nil, guided
			}
			staged, stagedOK = stage, true
			if stage.hasWork() {
				// Part of the floor commit: persist the bounded intent
				// after the read-only stage, before the atomic floor
				// advance below. No store writes happen before it.
				if err := hooks.writeIntent(opts.Dir, holderCutoverIntentFromStage(opts.Version, stage)); err != nil {
					guided := holderCutoverOptInError(err)
					fmt.Fprintf(logw, "dashboard: %v\n", guided)
					return nil, guided
				}
				cutoverPending = true
				cutoverAgentIDs = stage.agentIDs()
			}
		} else if err := hooks.preflight(context.Background(), opts.Dir); err != nil {
			guided := holderCutoverLockedRecheckError(err)
			fmt.Fprintf(logw, "dashboard: %v\n", guided)
			return nil, guided
		}
	}
	if err := hooks.updateFloor(opts.Dir, opts.Version, floor, hasFloor, opts.BelowFloor); err != nil {
		fmt.Fprintf(logw, "dashboard: write minor floor: %v\n", err)
		return nil, fmt.Errorf("write minor floor: %w", err)
	}
	if err := verifyDurableMinorFloor(hooks.readFloor, opts.Dir, opts.Version); err != nil {
		fmt.Fprintf(logw, "dashboard: verify minor floor: %v\n", err)
		return nil, fmt.Errorf("verify minor floor: %w", err)
	}
	// Post-floor writable reconciliation, still under dashboard.lock and
	// before any store open or publication: registration repairs (never
	// agent records) then hosted-exec settlement. Both are idempotent;
	// on failure the intent stays pending for the next start and no
	// endpoint is published (the startup gate is not released).
	if cutoverPending && stagedOK {
		if err := hooks.reconcileRegistrations(opts.Dir, staged.records, logw); err != nil {
			guided := holderCutoverPendingError(err)
			fmt.Fprintf(logw, "dashboard: %v\n", guided)
			return nil, guided
		}
		if err := hooks.reconcileHosted(context.Background(), staged.hosted, logw); err != nil {
			guided := holderCutoverPendingError(err)
			fmt.Fprintf(logw, "dashboard: %v\n", guided)
			return nil, guided
		}
	}
	var nudgeAdapter *sessionNudgeAdapter
	var leadNudges leadNudgesLifecycle = opts.LeadNudges
	if opts.SessionKeys != nil {
		bindPhase := wsstate.BeginStartupPhase()
		bindErr := opts.SessionKeys.BindSessions(filepath.Dir(filepath.Clean(opts.Dir)))
		bindPhase.Log(logw, "dashboard", "SessionKeys.BindSessions")
		if bindErr != nil {
			fmt.Fprintf(logw, "dashboard: bind session store: %v\n", bindErr)
			return nil, fmt.Errorf("bind session store: %w", bindErr)
		}
		leadNudges, nudgeAdapter = wrapSessionNudgeAdapter(opts.LeadNudges)
		sessionKeys = newSessionKeyLifecycle(opts.SessionKeys, logw, nudgeAdapter)
	}

	// Open the single daemon-owned SQLite metadata store under dashboard.lock
	// (2122) and run the one-time legacy cutover (2125, 2135, 2136).
	reportProgress("metadata")
	metaPhase := wsstate.BeginStartupPhase()
	openedMeta, err := wsmeta.Open(opts.Dir, wsmeta.Options{})
	metaPhase.Log(logw, "dashboard", "wsmeta.Open")
	if err != nil {
		fmt.Fprintf(logw, "dashboard: open metadata store: %v\n", err)
		return nil, fmt.Errorf("open metadata store: %w", err)
	}
	validators := map[string]wsmeta.LegacyValidator{
		wsmeta.StoreUsageHistory:      ValidateLegacyUsageHistory,
		wsmeta.StoreUsageHistoryCodex: ValidateLegacyUsageHistory,
		wsmeta.StoreUsageHistoryAgy:   ValidateLegacyUsageHistory,
	}
	if opts.AgentRecordValidator != nil {
		validators[wsmeta.StoreAgentRecord] = opts.AgentRecordValidator
	} else if v, ok := opts.Agents.(AgentRecordValidatorHost); ok {
		validators[wsmeta.StoreAgentRecord] = v.ValidateLegacyRecord
	}
	metaPhase = wsstate.BeginStartupPhase()
	if _, err := openedMeta.Cutover(context.Background(), wsmeta.CutoverOptions{Validate: validators}); err != nil {
		metaPhase.Log(logw, "dashboard", "wsmeta.Cutover")
		_ = openedMeta.Close()
		if errors.Is(err, wsmeta.ErrCutoverUnsupported) {
			fmt.Fprintf(logw, "dashboard: metadata SQLite cutover unsupported, staying on legacy files: %v\n", err)
			if sm, ok := opts.Support.(SupportMetaHost); ok {
				sm.LoadLegacy()
			}
			if opts.OnLegacyFallback != nil {
				opts.OnLegacyFallback()
			}
		} else {
			fmt.Fprintf(logw, "dashboard: metadata SQLite cutover failed: %v\n", err)
			return nil, fmt.Errorf("metadata cutover: %w", err)
		}
	} else {
		metaPhase.Log(logw, "dashboard", "wsmeta.Cutover")
		metaPhase = wsstate.BeginStartupPhase()
		snap, err := openedMeta.LoadForDashboard(context.Background())
		metaPhase.Log(logw, "dashboard", "wsmeta.Load")
		if err != nil {
			_ = openedMeta.Close()
			fmt.Fprintf(logw, "dashboard: load metadata snapshot: %v\n", err)
			return nil, fmt.Errorf("load metadata snapshot: %w", err)
		}
		metaStore = openedMeta
		metaSnap = snap
	}

	reportProgress("subsystems")
	listener, err := listen(bindHostFor(opts), portCandidates(opts.Dir, opts.Port))
	if err != nil {
		return nil, err
	}
	// Recorded under the lock; losing it only costs the next restart its
	// sticky port.
	if err := writeLastPort(opts.Dir, listener.Addr().(*net.TCPAddr).Port); err != nil {
		fmt.Fprintf(logw, "dashboard: record last port: %v\n", err)
	}
	token, err := newToken()
	if err != nil {
		_ = listener.Close()
		return nil, err
	}
	if opts.Executable != "" {
		phase := wsstate.BeginStartupPhase()
		runningErr := recordRunningExecutable(opts.Dir, opts.Executable, opts.ContentHash, opts.Version, opts.BuildTime, opts.ExecutableInfo)
		phase.Log(logw, "dashboard", "recordRunningExecutable")
		if err := runningErr; err != nil {
			_ = listener.Close()
			return nil, fmt.Errorf("record running executable: %w", err)
		}
	}
	if opts.Pprof {
		enableContentionProfiles()
	}
	// A nil *wscred.Store must stay a nil interface: the routes test it.
	var credentials credentialStore = opts.credentialSource
	if credentials == nil && opts.Credentials != nil {
		credentials = opts.Credentials
	}
	// Under the lock, before the store's first use: a credential file a
	// pre-release build left beside this directory moves into it.
	migrateCredentials(credentials, logw)
	beforeUnlock := opts.BeforeUnlock
	if sessionKeys != nil {
		origBeforeUnlock := opts.BeforeUnlock
		beforeUnlock = func() {
			sessionKeys.joinImport()
			if origBeforeUnlock != nil {
				origBeforeUnlock()
			}
			sessionKeys.closeKeys()
		}
	}
	stats := &streamStats{}
	d = &Daemon{
		bootID:             newDaemonBootID(),
		initialRefreshDone: make(chan struct{}),

		archiveRuntime:             opts.ArchiveRuntime,
		dir:                        opts.Dir,
		home:                       opts.Home,
		lock:                       lock,
		endLog:                     endLog,
		listener:                   listener,
		log:                        logw,
		agents:                     opts.Agents,
		meetingDeliver:             opts.MeetingDeliver,
		meetingAlarmPending:        opts.MeetingAlarmPending,
		credentials:                credentials,
		accountSlots:               opts.AccountSlots,
		slotAuthPreflight:          opts.SlotAuthPreflight,
		slotLoginCmd:               opts.slotLoginCmd,
		slotSignInTimeout:          opts.slotSignInTimeout,
		harnessAuthCmd:             opts.harnessAuthCmd,
		harnessAuthTimeout:         opts.harnessAuthTimeout,
		piRuntime:                  opts.PiRuntime,
		onPiRuntimeChanged:         opts.OnPiRuntimeChanged,
		piLoginTimeout:             opts.piLoginTimeout,
		piLoginIdleTimeout:         opts.piLoginIdleTimeout,
		piLoginDisconnectGrace:     opts.piLoginDisconnectGrace,
		piLoginCommand:             opts.piLoginCommand,
		config:                     opts.Config,
		harnesses:                  opts.Harnesses,
		cardBound:                  opts.CardBound,
		execJobs:                   opts.ExecJobs,
		hostedExecJobs:             opts.HostedExecJobs,
		hostedAgentExecJobs:        opts.HostedAgentExecJobs,
		hostedUserExecJobs:         opts.HostedUserExecJobs,
		forgotten:                  opts.SessionForgotten,
		leadNudges:                 leadNudges,
		beforeUnlock:               beforeUnlock,
		mailWake:                   opts.MailWake,
		commitProvenance:           opts.CommitProvenance,
		tracker:                    opts.Tracker,
		broker:                     newBroker(stats),
		stats:                      stats,
		refreshInterval:            opts.refreshInterval,
		keepAlive:                  opts.keepAlive,
		noArchiveWorker:            opts.noArchiveWorker,
		entries:                    newEntryCache(),
		entryFiles:                 newEntryFiles(),
		snapshots:                  &SnapshotCache{},
		lan:                        opts.LAN,
		pprof:                      opts.Pprof,
		buildTime:                  opts.BuildTime,
		contentHash:                opts.ContentHash,
		executable:                 opts.Executable,
		onCacheGC:                  opts.OnCacheGC,
		onSessionGC:                opts.OnSessionGC,
		sessionPruneEvery:          opts.sessionPruneEvery,
		proxy:                      opts.Proxy,
		openSystem:                 opts.openSystem,
		hostFiles:                  opts.hostFiles,
		auditRead:                  opts.auditRead,
		browseRoots:                opts.browseRoots,
		worktrees:                  opts.Worktrees,
		sizes:                      newSizeCache(),
		files:                      newFileListCache(),
		support:                    opts.Support,
		holders:                    opts.Holders,
		boardAuditBackend:          opts.BoardAudit,
		ephemeralCalls:             opts.EphemeralCalls,
		claudeImport:               opts.ClaudeImport,
		sessionMigration:           opts.SessionMigration,
		accountChangedHook:         opts.AccountChanged,
		hireNow:                    opts.hireNow,
		auth:                       localhostAuth{now: opts.authNow},
		clipboard:                  opts.clipboard,
		hireWake:                   make(chan struct{}, 1),
		hireDone:                   make(chan struct{}),
		meta:                       metaStore,
		metaSnap:                   metaSnap,
		screenshotPlaywrightModule: opts.ScreenshotPlaywrightModule,
		stop:                       make(chan struct{}),
		done:                       make(chan struct{}),
		endpoint: Endpoint{
			SchemaVersion: endpointSchemaVersion,
			Port:          listener.Addr().(*net.TCPAddr).Port,
			PID:           os.Getpid(),
			Version:       opts.Version,
			Token:         token,
			StartedAt:     time.Now().UTC().Format(time.RFC3339),
		},
	}
	d.snapshots.viewedPaths = d.viewedSnapshotPaths
	if jobs, ok := d.sessionMigration.(SessionMigrationJobs); ok {
		jobs.SetSessionMigrationWake(d.wakeSessionMigration)
	}
	d.seedMiniPrivacy(metaSnap)
	d.SetAlarmDisarmer(opts.AlarmDisarmer)
	d.initMeetingsLocked()
	d.initUserAlerts()
	d.piLogin.daemon = d
	if d.accountSlots != nil {
		if err := d.accountSlots.Load(); err != nil {
			fmt.Fprintf(logw, "dashboard: load account slots: %v\n", err)
		}
		d.accountSlots.SetOnChange(d.accountChanged)
	}
	if err := d.initClaudeImport(); err != nil {
		_ = listener.Close()
		return nil, err
	}
	weatherOptions := wsweather.ServiceOptions{}
	if opts.WeatherOptions != nil {
		weatherOptions = *opts.WeatherOptions
	}
	d.weather = wsweather.NewService(weatherOptions)
	if err := d.refreshWeather(); err != nil {
		fmt.Fprintf(logw, "dashboard: load weather settings: %v\n", err)
	}
	d.director.pool = opts.CompanionPool
	_ = d.companionEpoch()
	if err := d.refreshCompanion(); err != nil {
		fmt.Fprintf(logw, "dashboard: load companion settings: %v\n", err)
	}
	d.openCompanionMessengerRing()
	if d.clipboard == nil {
		d.clipboard = newNativeClipboardWriter()
	}
	if opts.ScratchCapture {
		if d.browseRoots == nil {
			d.browseRoots = func() browseRoots {
				return browseRoots{Host: "scratch", Home: d.pathHost.Home, Volumes: []string{}}
			}
		}
	} else {
		home, getenv := opts.Home, os.Getenv
		if home == "" {
			home, _ = os.UserHomeDir()
		} else {
			// Explicit embedding/fixture homes must not escape through inherited
			// CLAUDE_CONFIG_DIR or CODEX_HOME overrides.
			getenv = func(string) string { return "" }
		}
		if d.meta != nil {
			var reconcileErr error
			d.planUsage, reconcileErr = newPlanUsageStoreFromMeta(opts.Dir, home, getenv, d.meta, d.metaSnap, planUsageStoreOptions{
				retention: d.sessionRetention, workspace: d.usageProjectWorkspace,
			})
			if reconcileErr != nil {
				// Best-effort backfill of a derived rollup: never fail startup
				// (and strand the bound listener) over it; the next start retries.
				fmt.Fprintf(logw, "dashboard: daily usage reconciliation deferred: %v\n", reconcileErr)
			}
		} else {
			d.planUsage = newPlanUsageStore(opts.Dir, home, getenv)
			d.planUsage.effectiveRetention = d.sessionRetention
			d.planUsage.resolveUsageWorkspace = d.usageProjectWorkspace
		}
		d.planUsage.explicitHome = opts.Home
		d.planUsage.accountSlots = d.accountSlots
		d.planUsage.credentials = d.credentials
		d.planUsage.resolveAgy = opts.AgyCommand
		d.planUsage.onAgyChange = d.refreshAccountView
		d.planUsage.setSessionUsageWarmHook(d.sessionUsageWarmed)
		d.planUsage.harnesses = opts.Harnesses
		d.planUsage.seedSlots()
		startPricing(d.planUsage)
	}
	d.cache = newPageCache(d.broker, stats)
	d.foreign = newForeignSchedule(opts.foreignInterval, opts.MailWake)
	if hooks.afterStartupResources != nil {
		hooks.afterStartupResources(d)
	}
	d.web = newWebRegistry(d.endpoint.Port, d.endpoint.Token, logw)
	if d.refreshInterval <= 0 {
		d.refreshInterval = sseRefreshInterval
	}
	if d.keepAlive <= 0 {
		d.keepAlive = sseKeepAlive
	}
	if d.openSystem == nil {
		d.openSystem = systemOpen
	}
	if d.hostFiles == nil {
		d.hostFiles = defaultHostFiles()
	}
	if host, ok := opts.Holders.(TerminalHost); ok {
		// The terminals take the holders' events before the first scan
		// (Run, below), so they see a predecessor's terminals attach.
		d.terminals = newTerminals(host, logw)
		host.AddSink(d.terminals)
		host.AddSink(&d.piLogin)
		if d.shell = opts.terminalShell; d.shell == nil {
			d.shell = daemonShell
		}
	}
	gitStamps := newGitStampCache()
	if !opts.noGitBadge {
		read := opts.gitRead
		if read == nil {
			read = readGitBadge
		}
		d.git = newGitWatcher(read, func(root string) {
			d.bootstrap.invalidate(root) // a change may be the bootstrap itself
			d.gitReads.invalidate(root)
			d.stats.WakeGit.Add(1)
			d.broker.wake(gitDep(root))
		}, d.stop)
		d.git.probe = gitStamps.probe
		d.git.probeFresh = gitStamps.probeFresh
	}
	var railRead func(string, []Registration) (RepoWorktrees, error)
	if src, ok := opts.Worktrees.(RepoWorktreeSource); ok {
		railRead = src.ReadRepoWorktrees
	}
	d.railMsgs = newRailMessages()
	d.rail = newRailLister(railRead, func() { d.broker.wake(railListRepoKey) }, d.stop)
	d.rail.directoryChanged = func() { d.squadDirty(); d.notifyRemoteDirectory() }
	d.rail.identityResolved = d.squadDirty
	d.rail.probe = gitStamps.probe
	d.rail.probeFresh = gitStamps.probeFresh
	d.workspaces = openWorkspaceStore(opts.WorkspacesFile)
	if d.workspaces != nil {
		d.workspaces.changed = d.squadDirty
	}
	d.wsAdmission = openWorkspaceAdmissionStore(WorkspaceAdmissionFilePath(opts.WorkspacesFile))
	if d.meta != nil {
		d.layout = openRailLayoutStoreFromMeta(opts.Dir, d.meta, d.metaSnap)
		if err := restoreArchiveLayout(context.Background(), d.layout, d.meta); err != nil {
			_ = listener.Close()
			return nil, fmt.Errorf("restore archived layout: %w", err)
		}
		d.loadMemosFromMeta(d.metaSnap)
		d.loadGlobalPanelsFromMeta(d.metaSnap)
		d.loadLabelsFromMeta(d.metaSnap)
		if d.metaSnap != nil {
			d.bootstrap.load(d.metaSnap.BootstrapDismissals, d.metaSnap.BootstrapStaleDismissals)
		}
		d.loadAckChecksFromMeta(d.metaSnap)
		d.loadHiringFromMeta(d.metaSnap)
	} else {
		d.layout = openRailLayoutStore(opts.Dir)
		d.loadGlobalMemosFallback()
		d.loadGlobalPanelsFallback()
	}
	d.rail.admission = newRailAdmissionTracker(d.layout)
	d.virtualGroups = openRailVirtualGroupsStore(opts.Dir)
	if snap := d.virtualGroups.current(); snap.Err != nil {
		fmt.Fprintf(logw, "dashboard: virtual groups store: %v\n", snap.Err)
	}
	d.pathHost = daemonPathHost()
	if d.workspaces != nil {
		d.rail.sweep = func() bool {
			c1 := d.workspaces.sweep()
			c2 := d.wsAdmission.sweep()
			return c1 || c2
		}
	}
	if _, _, err := d.persistedSecret(localhostSecretFile); err != nil {
		fmt.Fprintf(logw, "dashboard: localhost secret unavailable: %v\n", err)
	}
	if d.lan {
		// Mint the token now, so the localhost index shows it before any
		// LAN request; a failure leaves every LAN request refused.
		if _, err := d.lanToken(); err != nil {
			fmt.Fprintf(logw, "dashboard: LAN access token unavailable: %v\n", err)
		}
	}
	if !d.lan {
		// Seed an existing LAN secret without minting one in loopback mode.
		if _, err := d.readSecret(LANTokenFileName); err != nil {
			fmt.Fprintf(logw, "dashboard: LAN access token unavailable: %v\n", err)
		}
	}
	d.boardExecutionActive = opts.BoardExecutionActive
	if opts.Sessions != nil {
		d.source = agentSessions{inner: opts.Sessions, dir: opts.Dir, now: time.Now, snaps: d.snapshots, hosted: d.live.hasOwner, onNonHostedRead: d.reconcileNonHostedOnRead}
		d.pages().bindBoardAgents()
		if ms, ok := d.source.(BoardMockupSource); ok {
			ms.SetMockupEvictor(d.getMockupLRU().EvictBoard)
		}
		delay := opts.ackDelay
		if delay <= 0 {
			delay = ackCheckDelay
		}
		d.acks = &ackChecker{delay: delay, run: d.checkAnswers}
		if h, ok := opts.Agents.(interface {
			SetLeadLabelInitializer(func(string, string, map[string]struct{}) (string, error), func(string) error)
		}); ok {
			h.SetLeadLabelInitializer(d.InitializeLeadLabel, func(id string) error { return d.setSessionLabel(id, "") })
		}
		idxOpts := IndexOptions{Dir: opts.Dir, Source: d.source, Log: logw, ClosedAt: d.closedAt, OnChange: d.sessionChanged, OnHydrated: d.sessionHydrated, OnRemove: d.auditSessionRemoved}
		if d.meta != nil {
			idxOpts.LabelLookup = d.sessionLabel
			idxOpts.SessionIndex = d.meta
		}
		if h, ok := opts.Agents.(interface{ OwnsLive(replyID string) bool }); ok {
			// The runner's sessions never rewrite their heartbeat on disk:
			// their liveness is its memory.
			idxOpts.OwnedLive = h.OwnsLive
		}
		if h, ok := opts.Agents.(interface{ OwnsParked(string) bool }); ok {
			idxOpts.OwnedParked = h.OwnsParked
		}
		if h, ok := opts.Agents.(interface {
			ReconcileClosedRegistration(Registration) Registration
		}); ok {
			idxOpts.ReconcileRegistration = h.ReconcileClosedRegistration
		}
		d.index = NewIndex(idxOpts)
		d.index.hydrationStop = d.stop
		d.index.hydrationPaced = true
		d.index.listenRegistrations()
	}
	if keys, ok := opts.SessionKeys.(interface {
		AbsentSessionKeys(context.Context, []string) map[string]bool
	}); ok {
		d.childGC.absent = keys.AbsentSessionKeys
	}
	d.archive = newSessionArchive(d)
	if d.archive != nil && d.index != nil {
		d.index.opts.OnListed = d.archive.captureListed
	}
	d.loadSessionRetention()
	d.openInsights()
	if d.planUsage != nil {
		d.SetInsightsDailyUsageSource(d.planUsage)
	}
	d.openInsightsReports()
	d.loadBootstrapAlarm()
	phaseopenAudit := wsstate.BeginStartupPhase()
	d.openAudit(logw)
	phaseopenAudit.Log(logw, "dashboard", "openAudit")
	phaseopenConvIndex := wsstate.BeginStartupPhase()
	d.openConvIndex(logw)
	phaseopenConvIndex.Log(logw, "dashboard", "openConvIndex")
	phaseopenExtensions := wsstate.BeginStartupPhase()
	d.openExtensions(logw)
	phaseopenExtensions.Log(logw, "dashboard", "openExtensions")
	d.server = &http.Server{Handler: d.Handler(), ReadHeaderTimeout: 10 * time.Second}
	accepting := make(chan struct{})
	// Bind runner/support/hiring hooks onto the single daemon-owned SQLite
	// store before Agents.Start and before Serve accepts any request.
	if d.meta != nil {
		if am, ok := d.agents.(AgentMetaHost); ok {
			am.SetMeta(d.meta, d.metaSnap)
		}
		if sm, ok := d.support.(SupportMetaHost); ok {
			sm.LoadFromMeta(d.meta, d.metaSnap)
		}
		if opts.OnMetaReady != nil {
			opts.OnMetaReady(d, d.meta, d.metaSnap)
		}
	}
	// cleanupBeforePublish fully rolls back everything opened before
	// publication: stop channel, pricing, agents, index, the BeforeUnlock
	// drain for OnMetaReady stores, audit/conv/insights/extensions stores,
	// the metadata store, companion state, config watchers and the listener.
	// Every pre-publication failure after this point — agent settlement,
	// intent clear, and endpoint write alike — routes through it under the
	// singleton lock; the deferred rollback above only releases the lock
	// (and joins session keys), never a substitute for this cleanup.
	cleanupBeforePublish := func() {
		close(d.stop)
		if d.planUsage != nil {
			d.planUsage.close(context.Background())
		}
		if d.agents != nil {
			d.agents.Close()
		}
		if d.index != nil {
			d.index.Close()
		}
		// OnMetaReady may have opened daemon-owned stores before the runner
		// started. Drain them under the singleton on publication failure too.
		if d.beforeUnlock != nil {
			d.beforeUnlock()
		}
		d.closeAudit()
		d.closeConvIndex()
		d.closeInsightsReports()
		d.closeInsights()
		d.closeExtensions()
		if d.virtualGroups != nil {
			if err := d.virtualGroups.close(); err != nil {
				fmt.Fprintf(logw, "dashboard: virtual groups store close: %v\n", err)
			}
		}
		_ = wslive.UnpinRingsUnder(filepath.Join(d.dir, sessionsDirName))
		if metaStore != nil {
			_ = metaStore.Close()
			metaStore = nil
			d.meta = nil
		}
		d.closeCompanionMemory()
		d.companionPresence.cancel()
		d.closeCompanionMessengerRing()
		d.closeConfigWatchers()
		_ = listener.Close()
	}
	// The runner takes its change hook before the first request can reach
	// it.
	reportProgress("agents")
	if err := d.startAgentsForCutover(accepting, cutoverAgentIDs, cutoverPending); err != nil {
		// Settlement did not complete: keep the intent pending, publish
		// nothing, roll back fully through cleanupBeforePublish, and let
		// the deferred rollback release the lock. The next start resumes
		// recovery idempotently; hand-closing only the agents here would
		// leak the listener, index/stores and OnMetaReady hooks.
		cleanupBeforePublish()
		guided := holderCutoverPendingError(err)
		fmt.Fprintf(logw, "dashboard: %v\n", guided)
		return nil, guided
	}
	if cutoverPending {
		// Settlement completed: clear the marker after settlement and
		// before endpoint publication, then report recovery so the
		// starter's timing budget can stop measuring cutover work.
		if err := hooks.clearIntent(opts.Dir); err != nil {
			cleanupBeforePublish()
			guided := holderCutoverPendingError(err)
			fmt.Fprintf(logw, "dashboard: %v\n", guided)
			return nil, guided
		}
	}
	if cutoverPending || crossing {
		// A crossing with no pending work (strict preflight passed, or an
		// opt-in stop whose staged plan was empty) emits the same recovery
		// boundary: the starter stops measuring it as cutover work and the
		// remaining publication tail is ordinary startup. Same-minor
		// restarts emit neither cutover stage.
		reportProgress(successorStageCutoverRecovered)
	}
	if opts.OnAgentsReady != nil {
		opts.OnAgentsReady(d)
	}
	d.registerConfigNotify()
	reportProgress("server")
	endpointPhase := wsstate.BeginStartupPhase()
	endpointErr := writeEndpoint(opts.Dir, d.endpoint)
	endpointPhase.Log(logw, "dashboard", "writeEndpoint")
	if err := endpointErr; err != nil {
		// A detached daemon's returned error has no reader; the log does.
		fmt.Fprintf(logw, "dashboard: write endpoint file: %v\n", err)
		cleanupBeforePublish()
		return nil, fmt.Errorf("write endpoint file: %w", err)
	}
	// Read the agents' global settings only now that the endpoint is
	// published: a writer that committed while no endpoint was discoverable
	// could not notify, and this serialized read still observes its value.
	d.reloadAgentGlobalConfig()
	if d.leadNudges != nil {
		if d.index != nil {
			if roster, ok := opts.LeadNudges.(interface {
				SetSessionRoster(<-chan struct{}, func() []string)
			}); ok {
				roster.SetSessionRoster(d.InitialRefreshDone(), d.index.memberIDs)
			}
		}
		d.leadNudges.Start()
	}
	// Read them once more as Serve starts accepting: a writer's notification
	// is one attempt with a timeout, so one that could not be served before
	// this point committed before this read, and every later one is served.
	serving := &servingListener{Listener: listener, first: func() {
		close(accepting)
		go d.reloadAgentGlobalConfig()
		if sessionKeys != nil {
			sessionKeys.startImport(d.stop)
		}
	}}
	// Decide the cache GC loop and create its done channel before Serve
	// starts: a Serve failure calls Close from its own goroutine, and Close
	// reads gcDone. The loop itself starts below, and Close then waits for it
	// to observe the stop.
	var gcCfg *CacheGCConfig
	if _, ok := cacheRootOf(opts.Dir); ok {
		cfg := CacheGCConfigFromEnv(os.Getenv)
		if opts.CacheGC != nil {
			cfg = *opts.CacheGC
		}
		if cfg.Enabled {
			gcCfg = &cfg
			d.gcDone = make(chan struct{})
		}
	}
	// The rationale cache warm-up's join channel and cancel likewise exist
	// before Serve; it only waits (initial refresh, then the post-boot delay)
	// before any git, so it never delays startup or InitialRefreshDone.
	d.startRationaleWarm(opts)
	// All recovery consumers have copied their state before publication.
	if d.index != nil {
		d.index.HydrateFromSnapshot(d.metaSnap)
	}
	d.metaSnap = nil
	d.liveAssetWatcher = wsdevassets.OwnWatcher()
	// Publish the manager and its join channel before Serve can call Close.
	d.lockMetrics = newLockMetricsManager(wsostelemetry.NewHostSampler(), realLockMetricsClock())
	var audit func() wsauditstore.Counters
	if s := d.AuditStore(); s != nil {
		audit = s.Counters
	}
	d.selfMetrics = newSelfMetricsManager(wsostelemetry.NewSelfCollector(), audit, realLockMetricsClock())
	go func() {
		if err := d.server.Serve(serving); err != nil && !errors.Is(err, http.ErrServerClosed) {
			fmt.Fprintf(d.log, "dashboard: serve: %v\n", err)
			d.Close()
		}
	}()
	go d.hireLoop()
	go d.lockMetrics.run(d.stop)
	go d.selfMetrics.run(d.stop)
	if d.index != nil {
		d.pollDone = make(chan struct{})
		go d.poll(opts.PollInterval)
	} else {
		d.pokeHires()
	}
	go d.web.run(webSweepEvery)
	// Background cache GC: asynchronous, after startup, then slowly. The
	// loop's done channel was created before Serve started.
	if gcCfg != nil {
		go d.cacheGCLoop(*gcCfg)
	}
	// The holder scans start only now, under the single-instance lock: a
	// predecessor has let go of its holders before this daemon attaches.
	if d.holders != nil {
		go func() {
			if d.terminals != nil {
				d.terminals.firstScan()
			}
			d.sweepOrphanPiLoginHolders()
			d.holders.Run()
		}()
	}
	fmt.Fprintf(d.log, "dashboard: version %s listening on %s (lan %v, pid %d)\n", d.endpoint.Version, listener.Addr(), d.lan, d.endpoint.PID)
	started = true
	return d, nil
}

// servingListener runs first once, on Serve's goroutine, when Serve first
// asks for a connection: from then on the daemon serves what it accepts.
// first must not block, or it holds up the accept loop.
type servingListener struct {
	net.Listener
	once  sync.Once
	first func()
}

func (l *servingListener) Accept() (net.Conn, error) {
	l.once.Do(l.first)
	return l.Listener.Accept()
}

// bindHostFor is the address a daemon binds: loopback, or every interface
// (the empty host) in LAN mode.
func bindHostFor(opts DaemonOptions) string {
	switch {
	case opts.bindHost != "":
		return opts.bindHost
	case opts.LAN:
		return ""
	}
	return "127.0.0.1"
}

// portCandidates is the order a daemon tries ports: the preferred port, then
// the recorded last port when it differs, each only when valid. An
// OS-assigned port (0) is always the final fallback and is left to listen. A
// request for an OS-assigned port (preferred 0) skips the record, so it stays
// deterministic.
func portCandidates(dir string, preferred int) []int {
	if preferred <= 0 {
		return nil
	}
	ports := []int{preferred}
	if last, ok := readLastPort(dir); ok && last != preferred {
		ports = append(ports, last)
	}
	return ports
}

// listen binds the first of ports that is free on host, falling back to an
// OS-assigned port when none is.
func listen(host string, ports []int) (net.Listener, error) {
	for _, port := range ports {
		if l, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port))); err == nil {
			return l, nil
		}
	}
	return net.Listen("tcp", net.JoinHostPort(host, "0"))
}

func newToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// startAgents is the ordinary no-cutover entry point.
func (d *Daemon) startAgents(accepting <-chan struct{}) {
	_ = d.startAgentsForCutover(accepting, nil, false)
}

// startAgentsForCutover completes held-session ownership recovery before enabling audit
// dormancy. StartForPublication waits on Runner.rejoined, not on accepting;
// only fresh process launches wait for publication. While a committed-floor
// cutover recovery is pending (cutoverPending with candidate IDs), the
// settlement runs through AgentCutoverStartupHost instead, scoped to those
// IDs only, and its error keeps recovery pending so the caller publishes
// nothing. Ordinary startup is unchanged.
func (d *Daemon) startAgentsForCutover(accepting <-chan struct{}, cutoverIDs []string, cutoverPending bool) error {
	// Nonempty durable candidates must never silently skip settlement: a
	// nil agent host (or one without the cutover settlement surface below)
	// keeps recovery pending and publishes nothing, exactly like a
	// settlement error. Registration-only pending work (empty cutoverIDs)
	// is unaffected — there is no agent settlement to skip. Production
	// installs the runner, which implements AgentCutoverStartupHost.
	if cutoverPending && len(cutoverIDs) > 0 && d.agents == nil {
		return fmt.Errorf("agent host is unavailable for cutover publication settlement for %d candidate(s)", len(cutoverIDs))
	}
	_, hasLive := d.agents.(interface{ OwnsLive(string) bool })
	_, hasParked := d.agents.(interface{ OwnsParked(string) bool })
	waitForOwnership := hasLive && hasParked
	if !waitForOwnership {
		d.auditRunnersKnown()
	}
	if d.agents != nil {
		if lh, ok := d.agents.(AgentLiveHost); ok {
			lh.SetLiveHost(d)
		}
		if eh, ok := d.agents.(AgentEndpointHost); ok {
			eh.SetEndpoint(endpointURL(d.endpoint, ""))
		}
		if ah, ok := d.agents.(AgentAuditHost); ok {
			ah.SetAuditSink(d.AuditSink())
		}
		d.agentStarting.Store(true)
		if cutoverPending && len(cutoverIDs) > 0 {
			ch, ok := d.agents.(AgentCutoverStartupHost)
			if !ok {
				d.agentStarting.Store(false)
				return fmt.Errorf("agent host does not support cutover publication settlement for %d candidate(s)", len(cutoverIDs))
			}
			err := ch.StartForCutoverPublication(d.agentChanged, accepting, cutoverIDs)
			d.agentStarting.Store(false)
			if err != nil {
				return err
			}
		} else if startup, ok := d.agents.(AgentStartupHost); ok {
			startup.StartForPublication(d.agentChanged, accepting)
			d.agentStarting.Store(false)
		} else {
			d.agents.Start(d.agentChanged)
			d.agentStarting.Store(false)
		}
	}
	if waitForOwnership {
		d.auditRunnersKnown()
	}
	return nil
}
