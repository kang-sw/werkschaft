// daemon_runtime.go holds daemon change hooks, polling, and shutdown.
package wsdashboard

import (
	"context"
	"fmt"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// sessionChanged is the index's change hook: it wakes the streams whose
// page shows the session, and drops a session's cached conversation entries,
// entry files, and snapshot, and the source's caches of it
// (SessionForgetter), once it left the index.
func (d *Daemon) sessionChanged(replyID string) {
	defer d.squadSessionChanged(replyID)
	d.archive.notifyArchive(replyID)
	defer d.notifyRemoteSession(replyID)
	defer d.syncCatalogLiveRoots()
	defer d.syncMailboxActiveSession(replyID)
	// The companion live-context hook only schedules a debounced in-memory
	// roster diff (companion_live_context.go); it never blocks this lane.
	defer d.daemonBridge.notifyLive()
	// Expire the snapshot's file validation window first: the 5 s FileCache
	// interval would otherwise serve the pre-change snapshot to the plan-usage
	// push below and to the stream woken at the end. Pure in-memory.
	d.invalidateSnapshot(replyID)
	pending := false
	if d.index != nil {
		if session, ok := d.index.PeekSession(replyID); ok {
			d.auditSessionSeen(session.Registration)
			pending = d.index.hydrationPending(replyID)
			// Lightweight discovery publishes membership only. Store-dependent
			// hooks run on full hydration, even when its presentation is unchanged.
			if !pending {
				d.scheduleAnswerReplay(session.Registration)
				d.scheduleStagedReplay(session.Registration)
				if d.planUsage != nil && d.harnesses.pushesClaudeUsage(session.Harness) {
					d.pushClaudeFromSession(session, d.snapshotClock())
				}
			}
		} else {
			d.clearClaudeUsagePushed(replyID)
			// Retained history rows depend on membership even with no armed alarms.
			if !d.archive.evicting(replyID) {
				d.AlertHistoryChanged()
			}
			d.entries.drop(replyID)
			d.entryFiles.drop(replyID)
			d.railMsgs.drop(replyID)
			d.live.drop(replyID)
			d.stagedReplays.forget(replyID)
			d.snapshots.Forget(d.dir, replyID)
			forgetRegistration(RegistrationPath(d.dir, replyID))
			wslive.DropRing(wslive.RingDir(SessionDir(d.dir, replyID)))
			if f, ok := d.source.(SessionForgetter); ok {
				f.ForgetSession(replyID)
			}
			if d.forgotten != nil && !d.archive.evicting(replyID) {
				d.forgotten(replyID)
			}
		}
	}
	d.stats.WakeSession.Add(1)
	d.broker.wake(replyID)
	if !pending && replyID == d.CompanionBrainReplyID() {
		d.refreshBrainActivity()
	}
	if !pending {
		d.acks.poke(replyID)
	}
	d.pokeHires()
}

// sessionHydrated finishes store-dependent hooks for an unchanged cold row.
// Membership and presentation were already published; no stream wake, page
// invalidation, or roster broadcast is needed for this completion alone.
func (d *Daemon) sessionHydrated(replyID string) {
	if session, ok := d.index.PeekSession(replyID); ok {
		d.scheduleAnswerReplay(session.Registration)
		d.scheduleStagedReplay(session.Registration)
		if d.planUsage != nil && d.harnesses.pushesClaudeUsage(session.Harness) {
			d.pushClaudeFromSession(session, d.snapshotClock())
		}
		if replyID == d.CompanionBrainReplyID() {
			d.refreshBrainActivity()
		}
		d.acks.poke(replyID)
	}
}

// invalidateSnapshot expires the daemon's snapshot cache validation for
// replyID after a change signal (nudge, in-process notification, index change
// hook, agent write), so the next read re-stats snapshot.json instead of
// waiting out the FileCache validation interval. In-memory only: no file I/O.
func (d *Daemon) invalidateSnapshot(replyID string) {
	if d == nil || d.snapshots == nil || d.dir == "" || !ValidReplyID(replyID) {
		return
	}
	d.clearClaudeUsagePushed(replyID)
	d.snapshots.Invalidate(d.dir, replyID)
}

// agentChanged is the agent runner's write hook, called from the
// conversation's loop for every write: it schedules a re-read of the one
// conversation, as a ws-mcp's nudge does for a lead session, and returns
// without waiting for it (Index.Reread). The page wakes at once, since its
// stream reads the conversation's own live files; the re-read's change, if
// any, wakes it again when it lands.
func (d *Daemon) agentChanged(replyID, _ string) {
	d.archive.notifyArchive(replyID)
	defer d.notifyRemoteSession(replyID)
	if d.agentStarting.Load() {
		// Bulk startup runs before Serve and before poll's initial
		// Index.Refresh; skip per-conversation RereadLive storms here.
		return
	}
	d.auditAgentChanged(replyID)
	d.invalidateSnapshot(replyID)
	// Mail a hosted Brain claims (LeadMailbox.Drain) is appended to the ring
	// without a slot hand-off; this write hook is where the director sees it.
	d.directorNotifyBrainRing(replyID)
	if d.index != nil {
		// The runner changes live stores, not ws-mcp's record/board/mailbox.
		d.index.RereadLive(replyID)
	}
	d.stats.WakeAgent.Add(1)
	d.broker.wake(replyID)
	d.acks.poke(replyID)
}

// accountChanged notifies connected local viewers and invalidates cached
// per-slot plan usage detection whenever account credentials or active slots
// change (D11/D13). Only credential mutations invalidate pooled workers.
func (d *Daemon) accountChanged() {
	if d.accountChangedHook != nil {
		d.accountChangedHook()
	}
	d.refreshAccountView()
}

// refreshSupportChoices synchronously expires cached /support/choices state
// when supported, warms each affected harness in the background, and emits
// accountChanged after RefreshChoices completes so viewers re-fetch warmed data.
func (d *Daemon) refreshSupportChoices(harnesses ...string) {
	if d == nil {
		return
	}
	invalidator, hasInvalidator := d.support.(SupportChoicesInvalidator)
	refresher, hasRefresher := d.support.(SupportChoicesRefresher)
	if !hasInvalidator && !hasRefresher {
		return
	}
	seen := make(map[string]struct{}, len(harnesses))
	for _, raw := range harnesses {
		harness := strings.TrimSpace(raw)
		if harness == "" {
			continue
		}
		if _, dup := seen[harness]; dup {
			continue
		}
		seen[harness] = struct{}{}
		select {
		case <-d.stop:
			return
		default:
		}
		if hasInvalidator {
			invalidator.InvalidateChoices(harness)
		}
		if !hasRefresher {
			continue
		}
		go func(h string) {
			select {
			case <-d.stop:
				return
			default:
			}
			refresher.RefreshChoices(h)
			select {
			case <-d.stop:
				return
			default:
			}
			d.accountChanged()
		}(harness)
	}
}

// refreshAccountView updates usage detection and viewers without retiring warm
// workers: completing an AGY usage probe does not mutate credentials.
func (d *Daemon) refreshAccountView() {
	if d.planUsage != nil {
		d.planUsage.invalidateSlots()
	}
	d.accountRev.Add(1)
	if d.broker != nil {
		d.broker.signalAll()
	}
}

// ExecJobsChanged re-renders the rail once after the live exec job counts
// (DaemonOptions.ExecJobs) changed. It reads no file: it wakes the rail
// streams as a layout change does, and their render reuses its cached
// inputs, asking ExecJobs again. Wakes coalesce in the broker's window and
// the rail's minimum interval, so a burst of jobs renders once.
//
// It also bumps the revision of the hosted exec job set and wakes every
// stream, which sends it as the opaque execjobs event (never any job
// content: every viewer shares the stream, and a page refetches the list
// from the localhost-only job route). It fires on every job start and end
// and when a user stop's notice outcome is recorded.
func (d *Daemon) ExecJobsChanged() {
	d.execRev.Add(1)
	if b := d.remoteBridge.Load(); b != nil {
		b.NotifyTaskCountsChanged()
	}
	if d.broker == nil {
		return
	}
	d.refreshBrainActivity()
	d.broker.wake(railListRepoKey)
	d.broker.signalAll()
}

// AgyActivity schedules a usage refresh after a hosted agy turn settles.
// The handoff must not wait for the plan-usage store's lock.
func (d *Daemon) AgyActivity() {
	d.agyActivity(nil)
}

// RecordWerkUsage accumulates one completed werk model response's token and
// cost figures into the daemon's in-memory per-model usage store and schedules
// a debounced wsmeta SQLite flush.
func (d *Daemon) RecordWerkUsage(delta WerkUsageDelta) {
	if d == nil || d.planUsage == nil {
		return
	}
	d.planUsage.recordWerkUsage(delta)
}

// RecordHarnessTokenUsage accumulates one normalized harness turn or message
// token delta into the daemon's in-memory 35-day token matrix and schedules a
// debounced wsmeta SQLite flush.
func (d *Daemon) RecordHarnessTokenUsage(delta HarnessTokenUsageDelta) {
	if d == nil || d.planUsage == nil {
		return
	}
	d.planUsage.recordTokenUsage(delta)
}

// QuotaResetAt returns a cached future quota reset timestamp (epoch ms) from
// the daemon's in-memory plan usage store, or 0 when unavailable.
func (d *Daemon) QuotaResetAt(backend, model string) int64 {
	if d == nil || d.planUsage == nil {
		return 0
	}
	return d.planUsage.quotaResetAt(backend, model)
}

// QuotaResetAtForSlot returns a cached future quota reset timestamp (epoch ms)
// scoped to (backend, slotID, model) from the daemon's in-memory plan usage
// store, or 0 when unavailable or healthy. Zero disk/network I/O.
func (d *Daemon) QuotaResetAtForSlot(backend, slotID, model string) int64 {
	if d == nil || d.planUsage == nil {
		return 0
	}
	return d.planUsage.quotaResetAtForSlot(backend, slotID, model)
}

// QuotaAdmissionForSlot returns the strict cached-exhaustion snapshot
// (confirmed >=100%/disabled only, never the post-429 >=90% backfill) with
// usage/reset diagnostics and producer-owned healthy live-probe evidence
// for (backend, slotID, model). An empty slotID queries the active slot.
// Zero disk/network I/O; safe for pre-dispatch admission checks.
func (d *Daemon) QuotaAdmissionForSlot(backend, slotID, model string) wslive.QuotaAdmission {
	if d == nil || d.planUsage == nil {
		return wslive.QuotaAdmission{}
	}
	return d.planUsage.quotaAdmissionForSlot(backend, slotID, model)
}

// agyActivity exposes completion of the lock-taking handoff to package tests.
func (d *Daemon) agyActivity(done chan<- struct{}) {
	if d.planUsage == nil {
		return
	}
	go func() {
		d.planUsage.refreshAgy()
		if done != nil {
			close(done)
		}
	}()
}

// poll lists sessions once, then checks known non-ended directory stamps
// at the external safety interval. Clock-only checks retain the old
// cadence, with targeted reads only when known liveness evidence expires.
func (d *Daemon) poll(interval time.Duration) {
	if d.pollDone != nil {
		defer close(d.pollDone)
	}
	if interval <= 0 {
		interval = DefaultPollInterval
	}
	phase := wsstate.BeginStartupPhase()
	d.index.RefreshCounted(phase)
	d.syncMailboxActiveSessions()
	d.syncCatalogLiveRoots()
	// Readiness is the membership/roster barrier. Cold hydration is already
	// joined separately by Index; synchronous archive recovery/reconciliation
	// can wait on archive/index work after that worker starts, so it must not
	// delay this signal. Explicit action promotion still runs recoverID under
	// the archive owner before adopting a session.
	if d.initialRefreshDone != nil {
		close(d.initialRefreshDone)
	}
	archiveCtx, archiveCancel := context.WithCancel(context.Background())
	archiveStopped := make(chan struct{})
	defer close(archiveStopped)
	defer func() {
		archiveCancel()
		if d.archive != nil && d.archive.workerDone != nil {
			<-d.archive.workerDone
		}
	}()
	go func() {
		select {
		case <-d.stop:
			archiveCancel()
		case <-archiveStopped:
		}
	}()
	if err := d.archive.start(archiveCtx); err != nil {
		fmt.Fprintf(d.log, "dashboard: archive recovery: %v\n", err)
	}
	phase.Log(d.log, "dashboard", "initial_index_refresh")
	d.scheduleConvBackfill()
	d.startInsightsBackfill()
	d.auditFirstSweep()
	d.pokeHires()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	clock := time.NewTicker(min(indexClockInterval, interval))
	defer clock.Stop()
	// A long-running daemon expires old sessions itself instead of waiting
	// for the next ws-mcp start to ask (registration pruning).
	pruneEvery := d.sessionPruneEvery
	if pruneEvery <= 0 {
		pruneEvery = sessionPruneEveryDefault
	}
	prune := time.NewTicker(pruneEvery)
	defer prune.Stop()
	for {
		select {
		case <-d.stop:
			return
		case <-ticker.C:
			d.index.RefreshKnown()
			d.syncMailboxActiveSessions()
			d.pokeHires()
		case <-clock.C:
			d.index.RefreshClock()
			now := time.Now()
			d.sweepSnapshotCache(now)
			d.companionPacks.sweepBytes(now)
		case <-prune.C:
			d.pruneSessionsTick(time.Now())
			d.pruneOpenRouterQuotaCacheTick(time.Now())
		}
	}
}

// Index returns the daemon's session index; nil when it runs without a
// session source.
func (d *Daemon) Index() *Index { return d.index }

// Meta returns the daemon's single SQLite metadata store, or nil when the
// daemon stayed on legacy files after ErrCutoverUnsupported.
func (d *Daemon) Meta() *wsmeta.Store { return d.meta }

// pruneOpenRouterQuotaCacheTick drops idle OpenRouter quota projections
// from RAM on the existing prune tick (no disk writes, no new timer).
func (d *Daemon) pruneOpenRouterQuotaCacheTick(now time.Time) {
	if d == nil || d.planUsage == nil {
		return
	}
	s := d.planUsage
	s.mu.Lock()
	defer s.mu.Unlock()
	s.evictIdleOpenRouterQuotaViewsLocked(now.UnixMilli())
}

// MetaSnapshot returns recovery metadata during startup, or loads a caller-owned
// snapshot through the held SQLite store afterwards. The loaded snapshot is not
// retained by the daemon. Legacy fallback and unavailable stores return nil.
func (d *Daemon) MetaSnapshot() *wsmeta.Snapshot {
	if d.metaSnap != nil {
		return d.metaSnap
	}
	if d.meta == nil {
		return nil
	}
	snap, err := d.meta.Load(context.Background())
	if err != nil {
		return nil
	}
	return snap
}

// Endpoint returns what the daemon wrote to its endpoint file.
func (d *Daemon) Endpoint() Endpoint { return d.endpoint }

// Done is closed once the daemon has stopped serving, removed its endpoint
// file, and released the lock.
func (d *Daemon) Done() <-chan struct{} { return d.done }

// closeStop closes the stop channel once, whichever of Close and the startup
// rollback comes first.
func (d *Daemon) closeStop() {
	d.stopOnce.Do(func() { close(d.stop) })
}

// Close stops the daemon. The endpoint file is removed before the lock is
// released, so a successor that takes the lock never has its own file
// deleted. Close is idempotent. A hosted call that outlives the drain
// budget is still running when Close returns (drainProxy); WaitProxy waits
// for it.
func (d *Daemon) Close() {
	d.closeOnce.Do(func() {
		totalPhase := wsstate.BeginStartupPhase()
		closeStart := time.Now()
		phaseStart := closeStart
		d.closeStop()
		// Installers outlive HTTP requests; cancel and join their rescan/cache
		// work before closing account notifications or the stores they use.
		d.harnessInstalls.shutdown()
		// Before the holders, jobs and locks that a process pass reads. A pass in
		// progress ends with its request, which the HTTP drain waits for.
		d.tasks.Close()
		// Before any teardown or the HTTP drain: the agent host stops admitting
		// new processless starts and cancels in-flight start handshakes, which
		// would otherwise dial a listener that is about to close.
		if sh, ok := d.agents.(AgentShutdownHost); ok {
			sh.BeginShutdown()
		}
		marksDrained := d.fsGitMarks.beginClose()
		d.frontendErrors.close()
		d.closeClaudeImport()
		d.tierBadges.close()
		d.hudTiers.close()
		d.closeMeetings()
		d.cancelCompanionStudioStops()
		d.boardAudits.close()
		// The companion director's coalesce and idle timers stop with it.
		d.director.stop()
		d.closeGuideMonitors()
		// Interactive OAuth sign-ins end and their device pollers join.
		d.httpAuthOAuth.close()
		// The HTTP auth request loop writes the metadata store; join it first.
		if d.httpAuthProposals.done != nil {
			<-d.httpAuthProposals.done
		}
		d.closeMeta()
		d.closeConfigChanged()
		d.accountSignIn.stop()
		d.slotSignIn.stop()
		d.harnessAuth.stop()
		// Cancels and joins a background remote update check, so a GET
		// waiting on a cold check returns before the HTTP drain.
		d.updates.shutdown()
		d.piLogin.stop()
		d.piNative.stop(d)
		// The composer's runs and background loop end with the stop (a
		// running launch converts on it); none writes after Close returns.
		d.composerWait()
		if d.hireDone != nil {
			<-d.hireDone
		}
		if d.pollDone != nil {
			<-d.pollDone
		}
		if d.gcDone != nil {
			<-d.gcDone
		}
		d.waitDevGoCache()
		d.stopRationaleWarm()
		if d.lockMetrics != nil {
			<-d.lockMetrics.done
			d.lockMetrics.close()
		}
		if d.selfMetrics != nil {
			<-d.selfMetrics.done
			d.selfMetrics.close()
		}
		if d.leadNudges != nil {
			d.leadNudges.Close()
		}
		d.acks.close()
		setupMS := time.Since(phaseStart).Milliseconds()
		phaseStart = time.Now()
		// Shutdown closes the listener at once, so no new session or page
		// connects, and the hosted sessions drain meanwhile (proxy.go):
		// the whole stop stays under the successor's lock wait.
		ctx, cancel := context.WithTimeout(context.Background(), shutdownDeadline)
		if d.planUsage != nil {
			d.planUsage.beginClose()
		}
		shutdownDone := make(chan struct{})
		go func() {
			_ = d.server.Shutdown(ctx)
			close(shutdownDone)
		}()
		d.drainProxy()
		<-shutdownDone
		select {
		case <-marksDrained:
		case <-ctx.Done():
		}
		if d.planUsage != nil {
			d.planUsage.waitClose(ctx)
		}
		cancel()
		// Shutdown closes only the listeners Serve has registered, and Serve
		// runs on its own goroutine: a Close before that goroutine is
		// scheduled would leave the port bound past Close, so a restart could
		// not rebind it. Closing it here makes Close release the port.
		_ = d.listener.Close()
		httpMS := time.Since(phaseStart).Milliseconds()
		phaseStart = time.Now()
		d.closeDevAssets()
		devAssetsMS := time.Since(phaseStart).Milliseconds()
		// The web card listeners, foreign schedule, and agent/holder teardown
		// are independent; keep holders.Close after agents.Close so a
		// conversation's finishLine can still read remaining holder output.
		var webMS, foreignScheduleMS, agentsMS, holdersMS int64
		var teardownWG sync.WaitGroup
		teardownWG.Add(3)
		go func() {
			branchStart := time.Now()
			defer teardownWG.Done()
			d.web.close()
			webMS = time.Since(branchStart).Milliseconds()
		}()
		go func() {
			branchStart := time.Now()
			defer teardownWG.Done()
			d.foreign.close()
			foreignScheduleMS = time.Since(branchStart).Milliseconds()
		}()
		go func() {
			defer teardownWG.Done()
			if d.agents != nil {
				agentsPhase := wsstate.BeginStartupPhase()
				agentsStart := time.Now()
				d.agents.Close()
				agentsMS = time.Since(agentsStart).Milliseconds()
				agentsPhase.Log(d.log, "dashboard", "shutdown_agents")
			}
			// Detaches only: the holders and their children outlive the daemon.
			holdersStart := time.Now()
			if d.holders != nil {
				d.holders.Close()
			}
			holdersMS = time.Since(holdersStart).Milliseconds()
		}()
		teardownWG.Wait()
		teardownMS := time.Since(phaseStart).Milliseconds()
		phaseStart = time.Now()
		// Flush and join async index reread workers (bypassing per-session
		// cooldowns) after HTTP, poller, web, foreign, and agent callbacks have
		// stopped, and strictly before audit/SQLite teardown so pending
		// board-hold or label updates write through before d.meta.Close().
		indexPhase := wsstate.BeginStartupPhase()
		if d.index != nil {
			d.index.Close()
		}
		// Only index hooks start these replays, and they use the boards that
		// BeforeUnlock closes.
		d.stagedReplays.close()
		indexPhase.Log(d.log, "dashboard", "shutdown_index")
		indexMS := time.Since(phaseStart).Milliseconds()
		phaseStart = time.Now()
		// After the runner and holders let go, so no capture appends race
		// the final flush. Each store teardown below is independent, so run
		// them in parallel before removing the endpoint and releasing the lock.
		var flushWG sync.WaitGroup
		runFlush := func(fn func()) {
			flushWG.Add(1)
			go func() {
				defer flushWG.Done()
				fn()
			}()
		}
		runFlush(d.closeAudit)
		runFlush(func() {
			_ = wslive.UnpinRingsUnder(filepath.Join(d.dir, sessionsDirName))
		})
		if d.credentials != nil {
			runFlush(d.credentials.Close)
		}
		if d.accountSlots != nil {
			runFlush(d.accountSlots.Close)
		}
		if d.beforeUnlock != nil {
			runFlush(d.beforeUnlock)
		}
		flushWG.Wait()
		// Seal usage admission and flush final token/cost and werk deltas
		// emitted while agents were closing before shutting down SQLite.
		if d.planUsage != nil {
			if err := d.planUsage.finishClose(context.Background()); err != nil {
				fmt.Fprintf(d.log, "dashboard: finish usage close: %v\n", err)
			}
		}
		flushMS := time.Since(phaseStart).Milliseconds()
		phaseStart = time.Now()
		// Close SQLite only after every HTTP route, poller, ack checker,
		// usage probe, runner, and BeforeUnlock hook (including tracker
		// hooks) has drained, and strictly before releasing dashboard.lock
		// so a successor never overlaps a live writer (2122).
		metaPhase := wsstate.BeginStartupPhase()
		d.closeExtensions()
		d.closeConvIndex()
		d.closeInsightsReports()
		d.closeInsights()
		// After hosted calls (which query it) drained, before SQLite metadata
		// closes and the lock is released.
		d.closeRationaleCache()
		if d.virtualGroups != nil {
			if err := d.virtualGroups.close(); err != nil {
				fmt.Fprintf(d.log, "dashboard: virtual groups store close: %v\n", err)
			}
		}
		if d.meta != nil {
			if err := d.meta.Close(); err != nil {
				fmt.Fprintf(d.log, "dashboard: metadata store close: %v\n", err)
			}
		}
		metaPhase.Log(d.log, "dashboard", "shutdown_meta")
		d.closeCompanionMemory()
		d.companionPresence.cancel()
		d.closeCompanionMessengerRing()
		d.closeConfigWatchers()
		removeEndpointIfOwned(d.dir, d.endpoint.Token)
		removeStartupHintIfOwned(d.dir, d.bootID)
		fmt.Fprintf(d.log, "dashboard: shutdown setup_ms=%d http_shutdown_ms=%d teardown_agents_holders_ms=%d dev_assets_ms=%d web_ms=%d foreign_schedule_ms=%d agents_ms=%d holders_ms=%d index_close_ms=%d flush_and_before_unlock_ms=%d meta_close_ms=%d close_total_ms=%d\n", setupMS, httpMS, teardownMS, devAssetsMS, webMS, foreignScheduleMS, agentsMS, holdersMS, indexMS, flushMS, time.Since(phaseStart).Milliseconds(), time.Since(closeStart).Milliseconds())
		fmt.Fprintf(d.log, "dashboard: stopped (pid %d)\n", d.endpoint.PID)
		totalPhase.Log(d.log, "dashboard", "shutdown_total")
		if d.endLog != nil {
			d.endLog()
		}
		_ = d.lock.Unlock()
		close(d.done)
	})
}

// InitialRefreshDone closes after the initial index refresh. Without a session
// source no poll starts, so there is no refresh to wait for.
func (d *Daemon) InitialRefreshDone() <-chan struct{} {
	if d.index == nil {
		return noInitialRefresh
	}
	return d.initialRefreshDone
}

var noInitialRefresh = func() <-chan struct{} { c := make(chan struct{}); close(c); return c }()

// viewedSnapshotPaths captures active sessions and stream dependencies without
// holding cache locks. It also protects new viewers between periodic sweeps.
func (d *Daemon) viewedSnapshotPaths() map[string]bool {
	paths := map[string]bool{}
	if d.index != nil {
		for _, s := range d.index.Sessions() {
			if d.regLive(s.Registration, time.Now()) {
				paths[wslive.SnapshotPath(SessionDir(d.dir, s.ReplyID))] = true
			}
		}
	}
	if d.broker == nil {
		return paths
	}
	d.broker.mu.Lock()
	defer d.broker.mu.Unlock()
	for sub := range d.broker.subs {
		for dep := range sub.deps {
			id, ok := strings.CutPrefix(dep, "live:")
			if ok && ValidReplyID(id) {
				paths[wslive.SnapshotPath(SessionDir(d.dir, id))] = true
			}
		}
	}
	return paths
}

func (d *Daemon) sweepSnapshotCache(now time.Time) {
	if d.snapshots != nil {
		d.snapshots.sweepAt(now)
	}
}

// execLockJobsChanged orders the optional in-memory Hosted reconciliation
// before the existing opaque exec wake. Projectors never call back into Hosted.
func (d *Daemon) execLockJobsChanged(svc LockService) {
	if syncer, ok := svc.(interface{ SyncHUDLocks() }); ok {
		syncer.SyncHUDLocks()
	}
	d.ExecJobsChanged()
}
