// runner_conversation.go holds conversation lifecycle and registration.
package wsagent

import (
	"fmt"
	"slices"
	"sync"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// BeginShutdown stops new processless starts and cancels in-flight
// non-durable start handshakes. Idempotent and non-blocking: it takes no
// runner or conversation lock. The daemon calls it before it stops serving
// HTTP; Close calls it first for runners closed without a daemon.
func (r *Runner) BeginShutdown() {
	r.stopping.Store(true) // before cancel: a canceled start always observes stopping
	if r.cancelStart != nil {
		r.cancelStart()
	}
	r.cancelSessionMigrationJobsForShutdown()
	r.cancelCurlJobsForShutdown()
	r.denyApprovalsForShutdown()
}

func (r *Runner) Close() {
	r.BeginShutdown()
	phase := wsstate.BeginStartupPhase()
	defer func() {
		if r.opts.Log != nil {
			phase.Log(r.opts.Log, "agents", "shutdown_runner")
		}
	}()
	r.once.Do(func() {
		// Before any conversation ends: each canceled request and denied
		// approval still owes its owner one notice.
		r.finishCurlJobs()
		r.finishApprovals()
		r.closePlans.clear()
		if r.escalations != nil {
			r.escalations.Close()
		}
		// No live-context round may fire into a closing runner.
		r.stopCompanionLive()
		r.stopSquadLive()
		r.mu.Lock()
		r.closing = true
		stops := make([]func(), 0, len(r.parkStop))
		for id, stop := range r.parkStop {
			if stop != nil {
				stops = append(stops, stop)
			}
			delete(r.parkStop, id)
		}
		computerUseIDs := make([]string, 0, len(r.convs))
		for id := range r.convs {
			computerUseIDs = append(computerUseIDs, id)
		}
		close(r.quit)
		r.mu.Unlock()
		r.stopComputerUse(computerUseIDs)
		r.stopWebResearch("", true)
		r.stopCollections()
		for _, stop := range stops {
			stop()
		}
	})
	r.shutdownSessionMigrationJobs()
	r.wg.Wait()
	// Every loop has ended: parked-retained MCP entries (including
	// conversations maybePark evicted from memory, whose loops ended
	// earlier) are terminal now - sweep their RAM entries and persisted
	// MCP fields. Detached active entries stay for the next daemon's
	// rejoin.
	r.sweepParkedMCP()
	for _, reg := range r.opts.Backends {
		if b, ok := reg.Backend.(WerkBackend); ok {
			b.efforts.close()
			b.localWindows.close()
		}
		if b, ok := reg.Backend.(PiRPCBackend); ok {
			b.efforts.close()
		}
	}
	r.mu.Lock()
	r.metaSnap = nil
	r.clearAllPendingMCPRecoveryLocked()
	r.mu.Unlock()
	r.piPurgeMu.Lock()
	if r.piPurgeStore != nil && r.piPurgeStore != r.durableRecords && r.piPurgeStore != r.meta {
		if err := r.piPurgeStore.Close(); err != nil {
			fmt.Fprintf(r.opts.Log, "agent: close retired Pi purge store: %v\n", err)
		}
	}
	r.piPurgeMu.Unlock()
	if r.durableRecords != nil && r.durableRecords != r.meta {
		if err := r.durableRecords.Close(); err != nil {
			fmt.Fprintf(r.opts.Log, "agent: close durable records: %v\n", err)
		}
	}
	// Every loop has removed its membership; drain the backend so no late
	// acquisition outlives the runner.
	r.awake.Close()
}

// InboxChanged tells the runner a conversation's inbox changed from the
// session page (a message, cancel, steer, or interrupt), so it delivers or
// interrupts as for its own routes. It returns at once: the loop does the
// work (inboxChanged). An unknown reply-id is ignored.
func (r *Runner) InboxChanged(replyID string) {
	for {
		r.mu.Lock()
		c := r.convs[replyID]
		parked := r.parked[replyID]
		historical := c == nil && !parked && r.historicalLocked(replyID)
		if c != nil {
			// Signal while holding r.mu so a concurrent maybePark either sees
			// len(c.inboxC) != 0 under r.mu+c.mu and aborts parking, or has
			// already moved replyID from r.convs to r.parked (handled below).
			c.signalInbox()
			r.mu.Unlock()
			return
		}
		r.mu.Unlock()
		if parked {
			if r.unpark(replyID) == nil {
				return
			}
			continue
		}
		if historical {
			if r.wakeHistorical(replyID) == nil {
				return
			}
			continue
		}
		return
	}
}

// resident is the open conversation replyID with a loop now, never waking a
// parked one: for status reads and bookkeeping that need no loop.
func (r *Runner) resident(replyID string) *conv {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.convs[replyID]
}

// conv is the open conversation replyID, rehydrating a parked child: for an
// action that needs its loop.
func (r *Runner) conv(replyID string) *conv {
	if _, err := r.promoteUnknown(replyID); err != nil {
		return nil
	}
	return r.convKnown(replyID)
}

// convKnown is for internal routing that may already hold a conversation lock.
// It must never call the archive owner (which can call back into the runner).
func (r *Runner) convKnown(replyID string) *conv {
	r.mu.Lock()
	c, parked := r.convs[replyID], r.parked[replyID]
	r.mu.Unlock()
	if c == nil && parked {
		return r.unpark(replyID)
	}
	return c
}

// summaryLock returns replyID's summary writer mutex, the same one for
// every conversation generation of the session. Only the map guard is
// taken, and it is released before the caller locks the mutex.
func (r *Runner) summaryLock(replyID string) *sync.Mutex {
	r.summaryMu.Lock()
	defer r.summaryMu.Unlock()
	if r.summaryLocks == nil {
		r.summaryLocks = map[string]*sync.Mutex{}
	}
	l := r.summaryLocks[replyID]
	if l == nil {
		l = &sync.Mutex{}
		r.summaryLocks[replyID] = l
	}
	return l
}

// setSummaryOwner makes c replyID's summary writer generation. It waits
// for a writer of the session that holds the summary lock (a ring or
// snapshot write, or a heartbeat sweep), so the owner never changes under
// one.
func (r *Runner) setSummaryOwner(replyID string, c *conv) {
	l := r.summaryLock(replyID)
	l.Lock()
	defer l.Unlock()
	r.summaryMu.Lock()
	defer r.summaryMu.Unlock()
	if r.summaryOwners == nil {
		r.summaryOwners = map[string]*conv{}
	}
	r.summaryOwners[replyID] = c
}

// summaryOwner reads replyID's summary writer generation, unpinned: it can
// change once this returns. Use lockSummaryOwner to decide a write on it.
func (r *Runner) summaryOwner(replyID string) *conv {
	r.summaryMu.Lock()
	defer r.summaryMu.Unlock()
	return r.summaryOwners[replyID]
}

// trackResidentChildLocked runs under r.mu before the conversation loop
// starts. Parent identity is immutable for the lifetime of a reply ID.
func (r *Runner) trackResidentChildLocked(c *conv) {
	if r.residentChildren == nil {
		r.residentChildren = make(map[ParentRef]map[string]*conv)
	}
	if c.rec.Parent == nil {
		return
	}
	parent := *c.rec.Parent
	kids := r.residentChildren[parent]
	if kids == nil {
		kids = make(map[string]*conv)
		r.residentChildren[parent] = kids
	}
	kids[c.rec.ReplyID] = c
}

// removeResidentLocked removes only this incarnation under r.mu. The caller
// supplies its record so parking can call this while already holding c.mu.
// Historical childrenIndex edges survive both parking and closure.
func (r *Runner) removeResidentLocked(c *conv, rec Record) bool {
	if c == nil || r.convs[rec.ReplyID] != c {
		return false
	}
	delete(r.convs, rec.ReplyID)
	if rec.Parent != nil {
		kids := r.residentChildren[*rec.Parent]
		if kids[rec.ReplyID] == c {
			delete(kids, rec.ReplyID)
			if len(kids) == 0 {
				delete(r.residentChildren, *rec.Parent)
			}
		}
	}
	return true
}

// startConv starts serving rec. It writes the registration and the
// snapshot, and tells the daemon, before it takes r.mu to list the
// conversation, so no other conversation's Get, List, or act waits on
// those writes; r.mu is not held. seed, when not empty, is the command
// list the first snapshot shows (lastCommands); a process's own list
// replaces it.
func (r *Runner) startConv(rec Record, seed []wslive.SlashCommand) *conv {
	return r.startConvWith(rec, seed, false, nil, nil)
}

func (r *Runner) startConvWith(rec Record, seed []wslive.SlashCommand, spawnPending bool, claimWidth func(), loaded *resolvedAgentBinding) *conv {
	return r.startConvInternal(rec, seed, spawnPending, claimWidth, loaded, slotCursor{}, false, false, false)
}

func (r *Runner) startConvWithMigrationHold(rec Record, seed []wslive.SlashCommand, spawnPending bool, claimWidth func()) *conv {
	return r.startConvInternal(rec, seed, spawnPending, claimWidth, nil, slotCursor{}, false, false, true)
}

func (r *Runner) startConvWithCursor(rec Record, seed []wslive.SlashCommand, spawnPending bool, claimWidth func(), loaded *resolvedAgentBinding, initCursor slotCursor, hasInitCursor bool, syncSlotOnStart bool) *conv {
	return r.startConvInternal(rec, seed, spawnPending, claimWidth, loaded, initCursor, hasInitCursor, syncSlotOnStart, false)
}

func (r *Runner) startConvInternal(rec Record, seed []wslive.SlashCommand, spawnPending bool, claimWidth func(), loaded *resolvedAgentBinding, initCursor slotCursor, hasInitCursor bool, syncSlotOnStart bool, migrationHold bool) *conv {
	rec.ExtChatAccess = slices.Clone(rec.ExtChatAccess)
	rec.MCPExtChatAccess = slices.Clone(rec.MCPExtChatAccess)
	rec.CurlSlotGrants = slices.Clone(rec.CurlSlotGrants)
	dir := wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID)
	if rec.silent != nil {
		dir = rec.silent.dir
	}
	var validatedSlotCursor slotCursor
	if !hasInitCursor {
		var repaired bool
		validatedSlotCursor, repaired = r.reconcileLoadedSlotProvenance(&rec)
		if repaired {
			_ = r.persistAgentRecord(dir, rec)
		}
	}
	c := &conv{
		silent:       rec.silent,
		r:            r,
		id:           rec.ReplyID,
		dir:          dir,
		inbox:        wsinbox.Dir(dir),
		rec:          rec,
		live:         newLiveWriter(dir, rec.WSKey, rec.Backend, r.opts.Now, r.opts.Log),
		reqs:         make(chan func()),
		inboxC:       make(chan struct{}, 1),
		spawnC:       make(chan struct{}, 1),
		spawnDirty:   true,
		spawnPending: spawnPending,
		mailC:        make(chan struct{}, 1),
		done:         make(chan struct{}),
		settleC:      make(chan struct{}),
		// A deletion timeout must wake even a loop still handling another request.
		worktreeCloseC: make(chan string, 1),
	}
	c.restoreIdleNudgeEpochs()
	c.companionHold.Store(rec.CompanionHandoffHeld || rec.CompanionHandoffSource != "")
	if rec.topLevelInteractiveLead() {
		c.boardAdmission = make(chan func())
		if loaded != nil {
			// Restore only open Leads, before publishing the actor. A
			// concurrent page admission can never join this recovery pass.
			c.routerRecovery = c.recoverBoardForwards()
		}
	}
	// Startup rebuilds settlement fences before constructing any actors.
	// A restored recipient must also hold its first kick and watcher.
	holdSource := migrationHold || r.provisionalMigrationDestination(rec.ReplyID)
	if !holdSource {
		r.mu.Lock()
		if owner := r.migrationReservationOwners[rec.ReplyID]; owner != nil && owner.mode == wsdashboard.MigrationMove {
			holdSource = true
		}
		r.mu.Unlock()
	}
	if holdSource {
		c.migrationHold.Store(true)
	}
	if rec.Parent != nil {
		c.tokenUsageParentID = rec.Parent.ReplyID
	}
	// A rehydrated owner's next turn must not reuse its last charged
	// generation. Counters remain memory-only across parking and revival.
	r.webResearch.mu.Lock()
	c.turnGen.Store(max(r.webResearch.budgets[rec.ReplyID].turnGen, r.webResearch.interrupted[rec.ReplyID].turnGen))
	r.webResearch.mu.Unlock()
	if rec.Lead && rec.CompanionRole == "" {
		c.bumpWhiteboardOnlyRevLocked()
	}
	if r.userMessagePreRouterCapable(rec) {
		c.bumpUserMessagePreRouterRevLocked()
	}
	c.refreshAmbient()
	c.parkedReports = restoredParkedReports(rec, r.opts.Now().UnixMilli())
	// Its root and effective working directory never change after this:
	// resolved once here, they serve every occupancy scan (boundConvs) from
	// memory.
	binding := resolvedAgentBinding{}
	if loaded != nil {
		binding = *loaded
	} else {
		binding = r.resolveAgentBinding(rec)
	}
	c.canonRoot, c.canonCwd = binding.root, binding.cwd
	c.canonRootResolved, c.canonCwdResolved = binding.rootResolved, binding.cwdResolved
	c.checkouts, c.releasedCheckout = binding.checkouts, binding.ended()
	// Derived from the record's immutable backend on every load, with no
	// stored field, and before any profile or config read.
	refusal := r.admitWorkerRecord(rec)
	if rec.silent != nil {
		c.workerPermissionLevel, c.workerPermissionSource = PermissionReadOnly, "router"
	} else if !rec.Lead && refusal == nil {
		if level, source, err := r.currentWorkerPermission(rec); err == nil {
			c.workerPermissionLevel = level
			c.workerPermissionSource = source
		} else {
			c.lastErr = appendDiagnostic(c.lastErr, "worker permission selection: "+err.Error())
		}
	}
	c.recoveringBoardSidecar = rec.isBoardSidecar() && (rec.BoardSidecarRequest != "" || rec.TurnOpen ||
		rec.DurableTurn != nil || slices.ContainsFunc(rec.Queued, queuedBoardSidecarNotice))
	originalJournal := rec.UnansweredInputs
	recoveredInputs := c.recoverUnanswered()
	rec = c.rec
	stalePendingCompaction := false
	if loaded != nil && c.recoveringBoardSidecar &&
		rec.PendingCompaction != nil && rec.PendingCompaction.Resume {
		rec.PendingCompaction, c.rec.PendingCompaction = nil, nil
		stalePendingCompaction = true
	}
	if (loaded != nil || originalJournal != nil) && rec.PendingCompaction != nil {
		pc := rec.PendingCompaction
		durable := r.durableProcess(rec.Backend)
		bound := rec.matchesUnanswered()
		c.compactCutResume = bound || durable && pc.Resume && rec.DurableTurn == nil &&
			(pc.Stage == compactStageQueued || pc.Stage == compactStageCompleted)
		staleDurableWorker := durable && !rec.Lead && !c.compactCutResume
		deadHolderStage := !bound && !durable && rec.HolderID == "" &&
			(pc.Stage == compactStageQueued || !rec.Lead && pc.Stage == compactStageRunning)
		// A live apply intent keeps its mirror across the restart: the
		// rotation summarizes the current ring at dispatch, so neither
		// an overtaken send count nor a holderless queued stage makes
		// the accepted target stale.
		intentLive := rec.Lead && workflowModeIntentOf(rec) != nil
		if pc.Recovery == nil && !intentLive && ((!bound && pc.RotatedAfterSends != nil && rec.Sends > *pc.RotatedAfterSends) || staleDurableWorker || deadHolderStage) {
			// An older daemon (which preserves unknown Record fields as T0)
			// ran at least one newer turn after rotation without consuming
			// PendingCompaction, or a holder exited before completing
			// compaction. Drop the stale handoff and fall through to normal
			// restart restore.
			stalePendingCompaction = true
			c.compactCutResume = false
			c.rec.PendingCompaction = nil
			if !c.cutoverProtected() {
				c.rec.UnansweredInputs = nil
			}
			// A protected candidate keeps its journal in this same
			// recovery mutation (persisted atomically with the dropped
			// stale handoff below) instead of losing it here and having
			// no snapshot left to restore later; ordinary starts clear
			// it exactly as before.
		} else {
			if bound && !durable && rec.HolderID == "" && c.rec.retireMissingCutHolder() {
				pc = c.rec.PendingCompaction
				recoveredInputs = true
			}
			// Restore a carry-forward compaction handoff before the loop or
			// any inbox/mail signal can kick. canKick's scan/replay gates
			// order delivery after holder reconciliation.
			c.restorePendingCompaction(pc)
		}
	} else if loaded != nil && rec.PendingCompaction == nil {
		// The durable intent survived a close/reopen whose transient
		// queues were cleared, but its compaction mirror did not.
		// Reconstruct the queued rotation from the intent itself;
		// fresh clone destinations (loaded == nil) never inherit one.
		if intent := workflowModeIntentOf(rec); intent != nil && rec.Lead {
			c.compactPending = newWorkflowModeApplyRequest(intent.Target, workflowModeApplyTriggerPath)
		}
	} else if loaded == nil && rec.PendingCompaction != nil && rec.PendingCompaction.Origin == migrationCompactionOrigin {
		// Newly created migrated leads carry a seeded checkpoint so their
		// first turn renders <ws-restore> with the checkpoint. Only the
		// migration origin restores here: no other loaded == nil start
		// (unpark, reopen, take-over) carries a PendingCompaction today, and
		// one that later does must choose its restore path explicitly.
		c.restorePendingCompaction(rec.PendingCompaction)
	}
	if loaded != nil && (rec.PendingCompaction == nil || stalePendingCompaction) && r.opts.RestoreBundle != nil {
		// Install the marker before the loop or any inbox/mail signal can
		// kick. canKick's scan/replay gates then order delivery after holder
		// reconciliation without admitting sessions spawned during the scan.
		c.compactNote = restartRestoreMarker
	}
	if !c.companionHold.Load() && rec.Lead && rec.NativeDiscardedAt != "" && rec.SessionID == "" && (c.compactNote == "" || c.compactNote == restartRestoreMarker) {
		if c.sessionRecoveryWired() {
			if err := c.stageSessionRecovery(nativeRecoveryTriggerPath, nil, false); err != nil {
				c.lastErr = "stage native recovery: " + err.Error()
			}
		} else {
			c.queueNativeRecoveryRestore()
		}
	}
	if !spawnPending && rec.isBoardSidecar() {
		c.restoreBoardSidecarInbox()
	} else {
		c.refreshHeld()
	}
	c.live.coverage = c.snapshotCoverage
	if rec.Lead {
		c.leadCompactionMode(rec)
		_, _, _ = r.refreshPermissionSelection(rec.ReplyID, dir)
		r.setSummaryOwner(rec.ReplyID, c)
		c.live.owner = c.lockSummaryWriter
		c.live.ownerRAM = c.lockSummaryWriterRAM
	}
	c.rearmGrantLaunch()
	if rec.Lead {
		hidden, err := wsdashboard.ReadSessionHidden(r.opts.Dir, rec.ReplyID)
		if err != nil {
			// Fail closed before any startup inbox/mail/replay signal can kick.
			hidden = true
			c.lastErr = "read session visibility: " + err.Error()
			fmt.Fprintf(r.opts.Log, "agent %s: %s\n", rec.ReplyID, c.lastErr)
		}
		c.hidden = hidden
		// Reattachment can run loop helpers before the final state sync.
		c.hiddenMirror.Store(hidden)
	}
	c.live.wake = func() {
		if slot := c.live.currentSlot(); slot != nil {
			slot.RingAppended()
		} else {
			r.notify(rec.ReplyID, rec.Root)
		}
	}
	c.live.beforeSnapshot = c.seedSpawnRows
	c.observations = c.live.st.ObservedResponses("")
	own := c.live.st.Snapshot(r.opts.Now().UnixMilli())
	if own.Lead.Observed != nil {
		observed := own.Lead.Observed.Current
		c.observed = &observed
	}
	if own.Lead.OutputRate != nil {
		rate := own.Lead.OutputRate.OutputTps
		c.outputTps = &rate
	}
	if usage := own.Usage; usage != nil && usage.Context != nil && usage.Context.Tokens != nil {
		tokens := float64(*usage.Context.Tokens)
		c.contextTokens = &tokens
	}
	if usage := own.Usage; usage != nil && usage.Context != nil && usage.Context.Window > 0 {
		c.contextWindow = usage.Context.Window
		c.contextCompaction = cloneUsageCompaction(usage.Context.Compaction)
	}
	if seed == nil && rec.Lead {
		// A rejoined lead's list is its snapshot's, which an earlier daemon
		// may have written without this runner's playbook commands.
		if merged := r.withPlaybookCommands(rec, own.Commands); !slices.Equal(merged, own.Commands) {
			seed = merged
		}
	}
	if len(seed) > 0 {
		c.live.applyQuiet(wslive.Event{Kind: wslive.KindCommands, Commands: seed})
	}
	c.offeredCommands = slices.Clone(c.live.st.Snapshot(r.opts.Now().UnixMilli()).Commands)
	c.restoreSendCoverage()
	c.restoreReported()
	if refusal != nil {
		// A cross-harness worker shows why it does not run,
		// whatever its last turn says (interrupted settles a turn left
		// open with this reason too).
		c.lastErr = refusal.Error()
	}
	recoveredWork := c.frozenCut() || c.hasSessionRecoveryResume() || recoveredInputs && len(rec.Mail) > 0
	foreign := false
	if !rec.cloneStaged && rec.silent == nil {
		c.reserveUnansweredClaims(originalJournal)
		foreign = c.startRegistration(stalePendingCompaction || recoveredInputs)
	}
	if rec.HolderID != "" && !foreign && !rec.historicalAssociation {
		c.compactInternalTurn = c.r.internalPrompt(rec)
		// A frozen task remains open for its parent. The old prompt
		// already ended. A running command has its own watchdog.
		if rec.Parent != nil && (rec.TurnOpen || c.compactInternalTurn) && !c.frozenCut() {
			c.turn = true
			c.live.applyQuiet(wslive.Event{Kind: wslive.KindTurnStart})
		}
		// Rejoined before the loop runs: what the loop takes first (waiting
		// mail, a message from the page) would otherwise start a second
		// process, and end this one to do it.
		c.reattach()
		// Publish the replay boundary before exposing this conversation so
		// release validation can wait without reading replaying off-loop.
		c.syncLoopBusy()
	}
	if rec.historicalAssociation {
		// Real fresh work owns this open conversation now: its loop may
		// retire the old holder and mint a new bearer/process normally.
		rec.historicalAssociation = false
		c.mu.Lock()
		c.rec.historicalAssociation = false
		c.mu.Unlock()
	}
	// Mirror initial lifecycle and awake state before exposing c in r.convs or liveOwners.
	c.syncStateLocked()
	if syncSlotOnStart && r.opts.beforeUnparkPublish != nil {
		r.opts.beforeUnparkPublish(rec.ReplyID)
	}
	r.mu.Lock()
	if r.closing {
		if claimWidth != nil {
			claimWidth()
		}
		r.mu.Unlock()
		c.live.closeSlot()
		close(c.done)
		return c
	}
	c.syncSlotOnStart = syncSlotOnStart
	switch {
	case hasInitCursor:
		c.harnessSlotCursor = initCursor
	case loaded != nil:
		c.harnessSlotCursor = validatedSlotCursor
	default:
		cur := r.harnessSlotCursor[rec.Backend]
		if cur.rev == validatedSlotCursor.rev {
			c.harnessSlotCursor = cur
		} else {
			c.harnessSlotCursor = validatedSlotCursor
		}
	}
	r.convs[rec.ReplyID] = c
	// A conversation (re)registered while a tree stop bars its id joins
	// the barrier at the runner's current count; installs after this
	// increment the mirror directly.
	c.treeBarrier.Store(int64(r.treeBarriers[rec.ReplyID]))
	r.trackResidentChildLocked(c)
	if r.parkedMailFlush[rec.ReplyID] {
		c.mailDebounce.flush.Store(true)
		c.signalMail()
		delete(r.parkedMailFlush, rec.ReplyID)
	}
	if migrationHold || r.migrationReservationOwners[rec.ReplyID] != nil {
		if r.migrating == nil {
			r.migrating = make(map[string]struct{})
		}
		r.migrating[rec.ReplyID] = struct{}{}
	}
	if r.convGen == nil {
		r.convGen = map[string]uint64{}
	}
	r.convGen[rec.ReplyID]++
	// Store live *conv in liveOwners before removing parked state so a
	// concurrent lock-free OwnsLive never observes a gap across unpark.
	r.liveOwners.Store(rec.ReplyID, c)
	r.removeClosedLocked(rec.ReplyID)
	r.indexChildLocked(rec)
	delete(r.parked, rec.ReplyID)
	delete(r.parkedSlotCursor, rec.ReplyID)
	staleParkStop := r.parkStop[rec.ReplyID]
	delete(r.parkStop, rec.ReplyID)
	if claimWidth != nil {
		claimWidth()
	}
	r.wg.Add(1)
	if rec.cloneStaged {
		go c.awaitClonePublication()
	} else {
		go c.loop()
	}
	r.mu.Unlock()
	if !foreign && !rec.cloneStaged {
		// Close the registration window: startRegistration settled the
		// launch-pin projection before this conversation entered r.convs,
		// so a config mutation landing between that settlement and the
		// insertion above was absent from RefreshWorkflowModes' snapshot.
		// The generation bump it left behind re-drives the settlement
		// here; no bump, no goroutine. Clone-staged destinations settle
		// at publication (startRegistration there) instead.
		c.enqueueWorkflowModeRefreshIfGenerationChanged()
	}
	if staleParkStop != nil {
		staleParkStop()
	}
	// Do not expose a previous LastTurn while startup still reconciles the
	// later TurnOpen. The loop reconciles before it accepts this request.
	c.do(func() {})
	if syncSlotOnStart && r.opts.afterUnparkStartupReconcile != nil {
		r.opts.afterUnparkStartupReconcile(rec.ReplyID)
	}
	if !rec.cloneStaged && !foreign && rec.silent == nil {
		c.startMailWatch(rec)
	}
	c.mu.Lock()
	heldExec := c.heldExec
	c.mu.Unlock()
	if (len(rec.Queued) > 0 || len(rec.Reports) > 0 || heldExec > 0 || recoveredWork) && !foreign {
		// Drained input or an exec completion notice an earlier daemon left
		// in c.inbox: nothing else would send it or wake a held turn before
		// the next message. A rejoin's replay end sends it instead (kick waits for it).
		c.signalInbox()
	}
	if !foreign && !rec.cloneStaged && rec.silent == nil && rec.UserMessagePreRouter {
		// Enabled-lead initialization (fresh, recovery, reopen, unpark):
		// arrange a non-blocking prewarm. The revalidation inside drops
		// disabled, child, foreign, closed, or stale incarnations, and
		// the bounded warming gate caps concurrent work during recovery.
		r.arrangeRouterWarm(c)
	}
	return c
}

func (c *conv) startRegistration(persistRecovery bool) bool {
	r, dir := c.r, c.dir
	rec := c.record()
	c.writeRegistration()
	// A row a terminal login took while no daemon ran: the loop lets the
	// session go before it takes anything else (settle), and nothing below
	// starts for it.
	foreign := c.isForeign()
	if !foreign {
		if c.recheckSteerClaims {
			c.retrySteerClaims()
		}
		if persistRecovery {
			c.wmu.Lock()
			c.persistRecord()
			c.wmu.Unlock()
		}
		if r.opts.LiveHost != nil {
			if slot, ok := r.opts.LiveHost.OpenHostedSlot(dir); ok {
				c.live.setSlot(slot)
				if live, ok := slot.(wsdashboard.InProcessLiveSlot); ok {
					live.KeepAliveInProcess()
				}
				if folder, ok := slot.(wsdashboard.ObservedFoldSlot); ok && c.live.observedSeeded {
					folder.FoldsObserved()
				}
			}
		}
		if rec.Lead {
			// Bind after the slot is fixed: summary retries can wake off-loop.
			c.live.summaryStore().SetWake(c.live.wake)
		}
		// A rejoin keeps the recovery file an earlier daemon left until its
		// replay folds that file's evidence (finishAgyNativeReplay): this
		// write, and any before then, reaches the live slot alone.
		c.live.diskHold = rec.HolderID != ""
		// Rejoin/creation settlement: settle the launch-pin projection
		// from the record's validated stamp against live scoped config.
		// The snapshot flush stays with the writeSnapshot below (exactly
		// one flush carries both), so settlement itself does not publish.
		c.settleWorkflowModeState(false)
		c.live.writeSnapshot()
	}
	return foreign
}

func (c *conv) startMailWatch(rec Record) {
	r := c.r
	if (rec.Lead || rec.Parent != nil) && r.opts.Mail != nil && !c.isMailStopped() {
		// Mail that waited while no daemon ran is found by the first check.
		// A spawned child is watched asleep too: mail to its address wakes
		// it.
		var stop func()
		if dw, ok := r.opts.Mail.(DeferringWatcher); ok {
			stop = dw.WatchDeferring(rec.Root, rec.WSKey, c.signalMail, c.mailDeferring)
		} else {
			stop = r.opts.Mail.Watch(rec.Root, rec.WSKey, c.signalMail)
		}
		if c.installMailStop(stop) {
			c.signalMail()
		}
	}
}
