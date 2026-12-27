// runner_startup_run.go holds Runner.startWithServing startup execution.
package wsagent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func (r *Runner) startWithServing(notify func(replyID, project string), serving <-chan struct{}) {
	r.reloadProviderConfig()
	r.started.Store(true)
	r.startupMu.Lock()
	startupLoaded := r.startupLoaded
	if startupLoaded == nil {
		startupLoaded = make(chan struct{})
		r.startupLoaded = startupLoaded
	} else {
		select {
		case <-startupLoaded:
			startupLoaded = make(chan struct{})
			r.startupLoaded = startupLoaded
		default:
		}
	}
	r.serving = serving
	if r.shardStartupDone == nil {
		r.shardStartupDone = make(chan struct{})
	} else {
		select {
		case <-r.shardStartupDone:
			r.shardStartupDone = make(chan struct{})
		default:
		}
	}
	shardStartupDone := r.shardStartupDone
	if r.shardStartupIncomplete == nil {
		r.shardStartupIncomplete = make(chan struct{})
	} else {
		select {
		case <-r.shardStartupIncomplete:
			r.shardStartupIncomplete = make(chan struct{})
		default:
		}
	}
	shardStartupIncomplete := r.shardStartupIncomplete
	r.startupMu.Unlock()
	if notify != nil {
		r.notify = notify
	}
	private, recordsComplete := r.openDurableAgentRecords()
	recordsPhase := wsstate.BeginStartupPhase()
	var all, open []Record
	if r.meta != nil {
		privateIDs := make([]string, 0, len(private))
		for id := range private {
			privateIDs = append(privateIDs, id)
		}
		slices.Sort(privateIDs)
		for _, id := range privateIDs {
			all = append(all, private[id])
		}
		if r.metaSnap != nil {
			recordIDs := make([]string, 0, len(r.metaSnap.Records))
			for id := range r.metaSnap.Records {
				if _, ok := private[id]; ok {
					continue
				}
				recordIDs = append(recordIDs, id)
			}
			slices.Sort(recordIDs)
			for _, id := range recordIDs {
				ar := r.metaSnap.Records[id]
				rec, err := decodeRecord("sqlite agent record", id, ar.JSON)
				if err != nil {
					recordsComplete = false
					fmt.Fprintf(r.opts.Log, "agent: skip %s: %v\n", id, err)
					continue
				}
				if r.durableProcess(rec.Backend) {
					recordsComplete = false // missing authoritative private row
					rec = durableHistoryProjection(rec)
				}
				all = append(all, rec)
			}
		}
	} else {
		entries, err := wsstate.ReadDir(filepath.Join(r.opts.Dir, "sessions"))
		recordsComplete = recordsComplete && err == nil
		loadedPrivate := 0
		for _, e := range entries {
			if !e.IsDir() || !wsdashboard.ValidReplyID(e.Name()) {
				continue
			}
			dir := wsdashboard.SessionDir(r.opts.Dir, e.Name())
			if rec, ok := private[e.Name()]; ok {
				loadedPrivate++
				r.restoreDurableProjection(dir, rec)
				all = append(all, rec)
				continue
			}
			rec, err := readRecord(dir)
			if err != nil {
				if !errors.Is(err, os.ErrNotExist) {
					recordsComplete = false
					fmt.Fprintf(r.opts.Log, "agent: skip %s: %v\n", e.Name(), err)
				}
				continue
			}
			// The history projection is never an input to the durable scheduler.
			if r.durableProcess(rec.Backend) {
				recordsComplete = false // missing authoritative private row
				rec = durableHistoryProjection(rec)
			}
			all = append(all, rec)
		}
		recordsComplete = recordsComplete && loadedPrivate == len(private)
	}
	recordsPhase.Count("decoded", int64(len(all)))
	// Only the persisted, pre-replay inventory can prove a witness orphaned.
	// Neither legacy drain nor a worker may admit mail during this comparison.
	if recordsComplete {
		r.reconcileChildAdmissions(all, private != nil)
	}
	// Fold wsmeta Move tombstones onto the decoded records and settle any
	// Move a crash interrupted, before any record is loaded or started.
	all = r.reconcileSessionMigrationsAtStart(all)
	r.oweRestartDenials(all)
	// Startup record decoding has consumed all metadata from
	// metaSnap; release it so the full snapshot can be collected.
	r.metaSnap = nil
	// From the full set, before any record is loaded or rejoined, so a
	// child read before its parent is admitted from that parent.
	r.mu.Lock()
	r.nativeDiscardStartup = all
	r.mu.Unlock()
	defer func() { r.mu.Lock(); r.nativeDiscardStartup = nil; r.grantStartupRecords = nil; r.mu.Unlock() }()
	bindingScan := newStartupBindingScan(r, recordsPhase)
	r.recoverCapabilityGrantsWith(all, bindingScan.canonical)
	r.resolveSpawnerBackends(all)
	dead := map[string]*admissionRefusal{}
	bindings := map[string]resolvedAgentBinding{}
	retiredPiHolders := map[string]bool{}
	for i := range all {
		rec := all[i]
		if retainedPiBackend(rec.Backend) {
			recordsPhase.Count("retired_skipped", 1)
			if rec.HolderID != "" {
				retiredPiHolders[rec.HolderID] = true
				r.rememberRetiredPiBinding(rec)
			}
			if rec.ClosedAt == "" && !rec.handedOff() {
				// Retired Pi never rejoins or wakes. A settled historical row
				// keeps its durable bytes untouched even if retired legacy
				// child-mail metadata remains on it; no watcher is installed.
				if r.historicalSettledAssociationBase(rec) {
					if r.legacyMailSettled(rec) {
						recordsPhase.Count("historical_settled", 1)
					}
					all[i].retiredHistory = true
					rec.retiredHistory = true
					r.loadClosed(rec)
					continue
				}
				if r.closeAtStart(rec) {
					continue
				}
			}
			// Even if the record could not be written, never rejoin a Pi process.
			r.loadClosed(rec)
			continue
		}
		if rec.ClosedAt != "" || rec.handedOff() {
			recordsPhase.Count("closed", 1)
			// A handed-off session is a terminal harness's: nothing here
			// writes its row, watches its mail, or starts a process for it.
			r.loadClosed(rec)
			r.restoreRetainedReleaseOccupancy(rec, bindingScan)
		} else if r.historicalSettledAssociationBase(rec) {
			// A completed holder association left open by an older daemon
			// (durable stopped registration with recorded exit, no host PID,
			// and no pending work) stays historical. Carry the original record
			// through startup drain and expiry as historical so owed or
			// undecodable legacy payload is retried without ever reattaching,
			// activating its bearer, clearing it, or launching a process.
			if r.legacyMailSettled(rec) {
				recordsPhase.Count("historical_settled", 1)
			}
			rec.historicalAssociation = true
			all[i].historicalAssociation = true
			// Publish the historical association before drain so legacy child
			// mail addressed to it reaches its retained record and mail watch.
			r.loadHistorical(rec)
			open = append(open, rec)
		} else {
			open = append(open, rec)
			binding := bindingScan.resolveAgentBinding(rec)
			bindings[rec.ReplyID] = binding
			// A checkout removed with its release marker still ends the
			// binding: the gone path refuses it like a recorded release.
			if refusal := bindingScan.deadBindingRefusal(rec, binding.ended()); refusal != nil {
				dead[rec.ReplyID] = refusal
			}
		}
	}
	var drainedParents []string
	open, drainedParents = r.drainLegacyChildMail(all, open, dead)
	// Load historical associations from the updated open records after drain,
	// preserving any still-owed or undecodable legacy payload untouched.
	for i := range open {
		if open[i].historicalAssociation {
			r.loadHistorical(open[i])
		}
	}
	protected := make(map[string]bool, len(drainedParents))
	for _, id := range drainedParents {
		protected[id] = true
	}
	// Keep dead children in the expiry tree until it has protected their
	// ancestors. Their exit notices need an open parent after registration.
	open = r.expireBeforeServingProtected(open, dead, protected)
	orphans := r.orphansAtStart(open)
	// Historical associations only participate as reachable open parents;
	// they never enter parking or startup loops themselves.
	open = slices.DeleteFunc(open, func(rec Record) bool { return rec.historicalAssociation })
	startup := make([]*conv, 0, len(open))
	type startupTarget struct {
		rec     Record
		binding resolvedAgentBinding
	}
	toStart := make([]startupTarget, 0, len(open))
	var deadNotices []func()
	heldNotices := make(map[string]func())
	cold := r.coldParkable(open, dead, orphans)
	// Publish immutable lineage before loadParked can unpark an early record
	// or any toStart loop can classify mail from a later startup child.
	r.mu.Lock()
	for _, rec := range open {
		r.indexChildLocked(rec)
	}
	r.mu.Unlock()
	for _, rec := range open {
		binding := bindings[rec.ReplyID]
		refusal := dead[rec.ReplyID]
		if cold[rec.ReplyID] {
			// A waiting child with nothing pending holds no loop: its mail
			// or a send rehydrates it (unpark).
			r.loadParked(rec, binding)
			recordsPhase.Count("parked", 1)
			continue
		}
		// A cross-harness worker must finish the existing rejoin and
		// retirement path, including settlement of a cut-off turn.
		if refusal != nil && r.admitWorkerRecord(rec) == nil {
			if send := r.closeDeadAtStart(rec, refusal, binding); send != nil && dead[rec.Parent.ReplyID] == nil {
				if rec.HolderID == "" {
					deadNotices = append(deadNotices, send)
				} else {
					heldNotices[rec.ReplyID] = send
				}
			}
			continue
		}
		if refusal == nil && orphans[rec.ReplyID] && r.closeAtStart(rec) {
			continue
		}
		toStart = append(toStart, startupTarget{rec: rec, binding: binding})
	}
	// Populate per-token pending-recovery state synchronously before starting
	// any conversation loops or letting HTTP proxy requests hit the runner.
	// Eligibility takes r.mu itself, so collect first and register as a batch.
	var pending []pendingMCPToken
	for _, target := range toStart {
		if r.mcpTokenEligibleForRecovery(target.rec) {
			pending = append(pending, newPendingMCPToken(target.rec.ReplyID, target.rec.MCPToken))
		}
	}
	r.registerPendingMCPRecoveries(pending)
	for _, target := range toStart {
		// A lead whose process may still run under its holder rejoins
		// it there, before the scan below replays the holder's records.
		// A turn the last daemon's exit cut off settles there too.
		binding := target.binding
		c := r.startConvWith(target.rec, nil, false, nil, &binding)
		r.bindStartupMigrationSource(target.rec.ReplyID, c)
		startup = append(startup, c)
		recordsPhase.Count("resident", 1)
	}
	recordsPhase.Log(r.opts.Log, "agents", "startWithServing_records")
	// Parent loops and their mailbox watches now exist, regardless of record
	// order. Queue mail before the heartbeat may expire a waiting parent.
	for _, send := range deadNotices {
		send()
	}
	r.startStartupMigrationJobs()
	close(startupLoaded)
	for _, c := range startup {
		c.do(func() {
			if refusal := dead[c.rec.ReplyID]; refusal != nil && c.proc == nil && c.rec.HolderID == "" {
				c.closeDeadAfterRefusal(refusal)
				return
			}
			if r.durableProcess(c.rec.Backend) {
				c.kick()
				return
			}
			// Re-run only startup work whose earlier signal may have been
			// consumed by the all-records-loaded barrier. A held inbox send on
			// a processless conversation remains lazy until a new wake, as it
			// did before restart restore existed.
			c.mu.Lock()
			heldExec := c.heldExec
			c.mu.Unlock()
			if c.routerRecovery || c.proc != nil || len(c.rec.Queued) > 0 || len(c.rec.Mail) > 0 || len(c.rec.Reports) > 0 || heldExec > 0 {
				c.kick()
			}
		})
	}
	r.retainStartupClosed(all)
	// All records are loaded now, including children sorted after their lead.
	for _, c := range startup {
		c.do(func() {
			if c.refreshHolding() {
				c.watched()
			}
			c.spawnDirty = true
			c.live.writeSnapshot()
		})
	}
	r.flushDrainedLegacyParents(drainedParents)
	r.watchHistoricalAssociations()
	r.startParkSweeper()
	r.startSupervisor()
	if r.opts.Holders == nil {
		// No holder to wait for.
		sweepOrphanMCPConfigFiles(r.opts.Dir, r.instance, r.opts.Log)
		r.markScanned()
		r.finishMCPRejoin()
		close(shardStartupDone)
		return
	}
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		scanPhase := wsstate.BeginStartupPhase()
		host, split := r.opts.Holders.(startupHolderHost)
		var shardsDone <-chan struct{}
		if split {
			shardsDone = host.ScanForRunnerStartup()
		} else {
			r.opts.Holders.Scan()
		}
		scanPhase.Log(r.opts.Log, "agents", "Holders.Scan")
		r.markScanned()
		if hook := r.onScanned; hook != nil {
			hook()
		}
		var stillRecovering map[string]bool
		if shardsDone == nil {
			stillRecovering = r.holdersScanned(retiredPiHolders)
		} else {
			stillRecovering = r.reconcileHolders(retiredPiHolders, host.ListForStartup(false), nonShardStartup)
		}
		r.sendHeldNotices(heldNotices)
		sweepOrphanMCPConfigFiles(r.opts.Dir, r.instance, r.opts.Log)
		r.finishMCPRejoinWithActive(stillRecovering)

		// Stay in the joined startup goroutine. A partial pass can restore
		// attached workers, but cannot settle absent children. Retry only
		// shard discovery, with backoff for inaccessible generations.
		// Non-split hosts have no shard pass: the barrier is already met.
		if shardsDone == nil {
			close(shardStartupDone)
			return
		}
		defer close(shardStartupDone)
		for delay := time.Second; shardsDone != nil; delay = min(delay*2, 30*time.Second) {
			select {
			case <-r.quit:
				return
			case <-shardsDone:
			}
			inventory := host.ListForStartup(true)
			r.reconcileHolders(retiredPiHolders, inventory, shardStartup)
			r.sendHeldNotices(heldNotices)
			if !inventory.Incomplete {
				return
			}
			// First incomplete proof: wake any cutover waiter so it can
			// fail retryably (or proceed without shard candidates)
			// instead of blocking on retries that may never complete.
			// Ordinary publication never waits on this signal.
			select {
			case <-shardStartupIncomplete:
			default:
				close(shardStartupIncomplete)
			}
			retry, stop := r.opts.Timer(delay)
			select {
			case <-r.quit:
				stop()
				return
			case <-retry:
				stop()
			}
			shardsDone = host.ScanShardsForStartup()
		}
	}()
}
