// runner_startup.go holds Runner construction and startup recovery.
package wsagent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func NewRunner(opts Options) *Runner {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Timer == nil {
		opts.Timer = func(d time.Duration) (<-chan time.Time, func()) {
			t := time.NewTimer(d)
			return t.C, func() { t.Stop() }
		}
	}
	if opts.AgyModelWaitBackoff == nil {
		opts.AgyModelWaitBackoff = defaultAgyModelWaitBackoff
	}
	if opts.Log == nil {
		opts.Log = io.Discard
	}
	if opts.heartbeat <= 0 {
		opts.heartbeat = wslive.HeartbeatInterval
	}
	if opts.companionLiveDebounce <= 0 {
		opts.companionLiveDebounce = defaultCompanionLiveDebounce
	}
	if opts.mailDebounce <= 0 {
		opts.mailDebounce = subagentMailDebounce
	}
	if opts.Trusted == nil {
		opts.Trusted = wsdashboard.TrustedWrite
	}
	if opts.Alive == nil {
		opts.Alive = wsstate.ProcessAlive
	}
	if opts.Backends != nil && (opts.AccountSlots != nil || opts.PiRuntime != nil) {
		var cloned map[string]BackendRegistration
		ensureCloned := func() {
			if cloned == nil {
				cloned = make(map[string]BackendRegistration, len(opts.Backends))
				for k, v := range opts.Backends {
					cloned[k] = v
				}
			}
		}
		for name, reg := range opts.Backends {
			changed := false
			if opts.AccountSlots != nil {
				if binder, ok := reg.Backend.(slotHomeBinder); ok {
					harness := name
					slots := opts.AccountSlots
					explicitHome := opts.ExplicitHome
					reg.Backend = binder.withSlotHomeResolver(func() string {
						// Some CLIs bind named slots through argv rather than a
						// config-home environment variable (for example agy).
						if home := slots.ActiveSlot(harness).ConfigDir; home != "" {
							return home
						}
						return wscred.ResolveHarnessHomeFromRegistry(slots, harness, "", explicitHome, nil)
					})
					changed = true
				}
			}
			if opts.PiRuntime != nil {
				if binder, ok := reg.Backend.(piRuntimeBinder); ok {
					reg.Backend = binder.withPiRuntime(opts.PiRuntime)
					changed = true
				}
			}
			if changed {
				ensureCloned()
				cloned[name] = reg
			}
		}
		if cloned != nil {
			opts.Backends = cloned
		}
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		panic(fmt.Sprintf("runner instance nonce: %v", err))
	}
	r := &Runner{instance: hex.EncodeToString(nonce[:]), opts: opts, versions: loadHarnessVersions(opts.Dir, opts.Log), convs: map[string]*conv{}, closed: map[string]Record{}, quit: make(chan struct{}), scanned: make(chan struct{}), rejoined: make(chan struct{}), startupLoaded: make(chan struct{}), notify: func(string, string) {}}
	r.childMailScope = childAdmissionScope(opts.Dir)
	r.startCtx, r.cancelStart = context.WithCancel(context.Background())
	r.escalations = NewRootEscalationBroker(opts.EscalationClock, DefaultRootEscalationTimeout, r.escalationsChanged, r.escalationNotice)
	r.awake = newKeepAwake(opts)
	if opts.Holders != nil {
		// Before the manager's first scan, so a predecessor's holders are
		// seen attaching.
		opts.Holders.AddSink(&r.holders)
	}
	return r
}

// SetLiveHost binds the daemon's RAM projection before Start.
func (r *Runner) SetLiveHost(host wsdashboard.LiveHost) { r.opts.LiveHost = host }

// SetAuditSink binds the daemon's capture sink before Start.
func (r *Runner) SetAuditSink(sink wsaudit.Sink) { r.opts.AuditSink = sink }

// Start loads every conversation record from the session registry, with no
// process (lazy resume), and starts serving them. notify is called after
// each write to a conversation's stores, so the daemon re-reads it. The
// daemon calls Start once it holds its lock.
func (r *Runner) Start(notify func(replyID, project string)) {
	// Ordinary starts install no cutover retention protection.
	r.setCutoverCandidates(nil)
	r.startWithServing(notify, nil)
}

// StartForPublication waits for non-shard recovery before publication.
// Shard recovery can continue while the daemon accepts requests.
func (r *Runner) StartForPublication(notify func(replyID, project string), serving <-chan struct{}) {
	// Ordinary publication installs no cutover retention protection;
	// only StartForCutoverPublication scopes candidates, and only
	// until its serving gate closes.
	r.setCutoverCandidates(nil)
	r.startWithServing(notify, serving)
	rejoinPhase := wsstate.BeginStartupPhase()
	<-r.rejoined
	rejoinPhase.Log(r.opts.Log, "agents", "rejoined")
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		select {
		case <-serving:
			r.kickAfterServing()
		case <-r.quit:
		}
	}()
}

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
	for _, target := range toStart {
		if r.mcpTokenEligibleForRecovery(target.rec) {
			r.registerPendingMCPRecovery(target.rec.ReplyID, target.rec.MCPToken)
		}
	}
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
		var stillRecovering map[string]bool
		if shardsDone == nil {
			stillRecovering = r.holdersScanned(retiredPiHolders)
		} else {
			stillRecovering = r.reconcileHolders(retiredPiHolders, host.ListForStartup(false), nonShardStartup)
		}
		r.sendHeldNotices(heldNotices)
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

// The Hub can partition startup by holder namespace. Keep the single
// Scan/List contract for legacy managers without independent discovery.
type startupHolderHost interface {
	ScanForRunnerStartup() <-chan struct{}
	ScanShardsForStartup() <-chan struct{}
	ListForStartup(shards bool) wsholder.Listing
}

type startupScope uint8

const (
	allStartup startupScope = iota
	nonShardStartup
	shardStartup
)

func (scope startupScope) covers(id string) bool {
	return scope == allStartup || (scope == shardStartup) == strings.HasPrefix(id, "gs-")
}

// Keep exit retries and absence checks in the holder's own namespace.
// In particular, a Core retirement must not wait on a shard acknowledgement.
func holderInventory(host HolderHost, id string) wsholder.Listing {
	if split, ok := host.(startupHolderHost); ok {
		return split.ListForStartup(shardStartup.covers(id))
	}
	return host.List()
}

// Publication only waits for the non-shard scan. A shard can still be
// missing from the index during its first pass and subsequent retries.
func (r *Runner) holderScanDone(id string) bool {
	return r.scanDone() && (!shardStartup.covers(id) || !holderInventory(r.opts.Holders, id).Incomplete)
}

// Failed stops and writes leave the binding pending. Each completed
// namespace can release its notices once, independently of the other.
func (r *Runner) sendHeldNotices(notices map[string]func()) {
	for id, send := range notices {
		r.mu.Lock()
		binding, pending := r.deadBindings[id]
		r.mu.Unlock()
		if !pending || binding.closurePersisted {
			delete(notices, id)
			send()
		}
	}
}

func (r *Runner) startupReady() bool {
	if r == nil {
		return true
	}
	r.startupMu.RLock()
	startupLoaded := r.startupLoaded
	r.startupMu.RUnlock()
	if startupLoaded == nil {
		return true
	}
	select {
	case <-startupLoaded:
		return true
	default:
		return false
	}
}

// WaitStartupLoaded blocks until startup record loading finishes or ctx ends.
func (r *Runner) WaitStartupLoaded(ctx context.Context) error {
	if r == nil {
		return nil
	}
	r.startupMu.RLock()
	startupLoaded := r.startupLoaded
	r.startupMu.RUnlock()
	if startupLoaded == nil {
		return nil
	}
	select {
	case <-startupLoaded:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// publicationReady reports whether new process launches may dial the daemon's
// published endpoint. Plain Start sets no serving channel, so it is true at
// once; StartForPublication gates processless launches until serving closes.
func (r *Runner) publicationReady() bool {
	if r == nil {
		return true
	}
	r.startupMu.RLock()
	serving := r.serving
	r.startupMu.RUnlock()
	if serving == nil {
		return true
	}
	select {
	case <-serving:
		return true
	default:
		return false
	}
}

// kickAfterServing wakes conversations whose processless start kick was
// deferred until the daemon published its endpoint and started accepting.
func (r *Runner) kickAfterServing() {
	r.mu.Lock()
	convs := make([]*conv, 0, len(r.convs))
	for _, c := range r.convs {
		convs = append(convs, c)
	}
	r.mu.Unlock()
	for _, c := range convs {
		select {
		case <-r.quit:
			return
		default:
		}
		if c.kickDeferred.Swap(false) {
			c.signalInbox()
		}
	}
}

// expireBeforeServing applies the purge guard before any open record starts
// a loop. A descendant that could not be retired still protects its ancestors.
func (r *Runner) expireBeforeServing(open []Record, dead map[string]*admissionRefusal) []Record {
	return r.expireBeforeServingProtected(open, dead, nil)
}

func (r *Runner) expireBeforeServingProtected(open []Record, dead map[string]*admissionRefusal, protected map[string]bool) []Record {
	expired := r.expiredAtStartProtected(open, dead, protected)
	if len(expired) == 0 {
		return open
	}
	startupOpen := make(map[string]Record, len(open))
	r.mu.Lock()
	for _, rec := range open {
		startupOpen[rec.ReplyID] = rec
		r.indexChildLocked(rec)
	}
	r.mu.Unlock()
	for _, id := range expired {
		rec := startupOpen[id]
		r.mu.Lock()
		retain := r.hasLiveDescendantsLocked(safeStopParent(id, rec.Lead), startupOpen)
		r.mu.Unlock()
		if retain {
			continue
		}
		retired := false
		if rec.historicalAssociation {
			retired = r.retireHistoricalExpiredAtStart(rec)
		} else {
			retired = r.retireExpiredAtStart(rec)
		}
		if !retired {
			continue
		}
		delete(startupOpen, id)
	}
	return slices.DeleteFunc(open, func(rec Record) bool {
		_, keep := startupOpen[rec.ReplyID]
		return !keep
	})
}

// legacyMailSettled reports whether rec's retired legacy child-mail keys hold
// no outstanding delivery and decode cleanly. Genuinely inert bookkeeping
// keys (report_id, last_reported_turn) and unrelated unknown keys are settled.
func (r *Runner) legacyMailSettled(rec Record) bool {
	return legacyMailSettledQuiet(rec)
}

// historicalSettledAssociationBase reports whether rec is an open record whose
// holder association already settled before this daemon started. It requires
// durable evidence in the session's registration row, not merely HostPID 0:
// a recorded stopped host with a durable exit, no host process, and a record
// with no pending turn, input, or handoff fence. Startup classifies such a
// record as historical before legacy child-mail drain, and pending or
// undecodable legacy child mail keeps it protected from expiry until that drain
// settles it; legacyMailSettled only controls a startup counter.
func (r *Runner) historicalSettledAssociationBase(rec Record) bool {
	if rec.ClosedAt != "" || rec.handedOff() || rec.HandedOffAt != "" ||
		rec.HolderID == "" || rec.HostPID != 0 ||
		rec.TurnOpen || rec.DurableTurn != nil || len(rec.DurableSteers) != 0 ||
		rec.PendingCompaction != nil || rec.QuotaContinuation != nil ||
		rec.BoardSidecarRequest != "" || rec.UnansweredInputs != nil ||
		rec.CloseAfterReport || rec.DeadBindingClosure != nil ||
		len(rec.Mail) != 0 || len(rec.Queued) != 0 || len(rec.Reports) != 0 ||
		len(rec.Steered) != 0 || len(rec.DurableInboxClaims) != 0 {
		return false
	}
	reg, err := wsdashboard.ReadRegistrationFresh(r.opts.Dir, rec.ReplyID)
	if err != nil {
		return false
	}
	return historicalSettledRegistration(rec, reg)
}

func historicalSettledRegistration(rec Record, reg wsdashboard.Registration) bool {
	if reg.EndedAt != "" {
		return false
	}
	return historicalStoppedRegistrationProof(rec, reg)
}

// loadHistorical lists open record rec at Start as a historical association:
// present as open in memory with no loop, no stale attach or bearer recovery,
// and no disk mutation. Its full record and durable exit registration remain
// untouched until real fresh work wakes it.
func (r *Runner) loadHistorical(rec Record) {
	rec.historicalAssociation = true
	r.loadClosed(rec)
}

// loadClosed lists closed (or handed-off) record rec at Start.
func (r *Runner) loadClosed(rec Record) {
	closure := rec.DeadBindingClosure
	dead := rec.ClosedAt != "" && closure != nil && closure.Reason != ""
	if dead && rec.HolderID != "" {
		// A retained release closure can reach disk while its holder still
		// owns the running process (an older daemon detached it, or its stop
		// failed). Keep the generic orphan sweep off it: the complete startup
		// inventory ends it through finalizeDeadHolders.
		r.holders.reject(rec.HolderID)
	}
	defer r.pruneClosedBase()
	stoppedProof := false
	// Only closed workers can lose a retained holder to child finalization.
	// Retired Pi ownership is independent and its closed history stays cold.
	if !rec.Lead && !retainedPiBackend(rec.Backend) && !dead && rec.ClosedAt != "" && rec.HolderID != "" && r.opts.Dir != "" {
		if reg, err := wsdashboard.ReadRegistrationFresh(r.opts.Dir, rec.ReplyID); err == nil {
			stoppedProof = historicalStoppedRegistrationProof(rec, reg)
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.indexClosedLocked(rec, r.closedRecordState(rec))
	if stoppedProof {
		s := r.closedIndex[rec.ReplyID]
		s.holderStopped = true
		s.archiveFacts = recordArchiveFactsWithProof(rec, true)
		r.closedIndex[rec.ReplyID] = s
	}
	if r.closedPinnedLocked(rec.ReplyID, r.closedIndex[rec.ReplyID]) {
		r.closed[rec.ReplyID] = rec
	} else {
		r.queueClosedBasePruneLocked(rec.ReplyID)
	}
	r.indexChildLocked(rec)
	if dead {
		r.rememberDeadRefusalLocked(rec.ReplyID, &admissionRefusal{reason: closure.Reason, checkout: closure.Checkout})
	}
}

// closeAtStart closes open record rec at Start, with no loop started, and
// reports whether it did.
func (r *Runner) closeAtStart(rec Record) bool {
	if !r.persistClosedAtStart(&rec) {
		return false
	}
	r.loadClosed(rec)
	return true
}

// persistClosedAtStart stamps open record rec closed and writes its record
// and registration, with no loop started and without listing it (loadClosed).
// It reports whether the record write succeeded; rec is stamped either way.
func (r *Runner) persistClosedAtStart(rec *Record) bool {
	now := r.opts.Now()
	if r.cutoverProtects(rec.ReplyID) {
		// A protected cutover candidate keeps its UnansweredInputs
		// journal even when startup closes it terminally (orphan
		// close): stampClosed clears the journal as an ordinary close
		// disposition, so stamp the close here without that clear and
		// let the single persist below carry journal and close
		// together. Queued, Mail and Reports already survive unchanged.
		// (The dead-binding close path is distinct and keeps its
		// ordinary clearing.)
		rec.ClosedAt = now.UTC().Format(time.RFC3339)
		rec.OpenGen++ // completion fence, as closeIf
		rec.PendingCompaction = nil
		finishActiveTurn(rec, now.UnixMilli())
		rec.TurnOpen = false
	} else {
		// An orphan's cut-off turn ends here, as close ends a running one.
		stampClosed(rec, now)
	}
	if !rec.Lead && (rec.HolderID == "" || r.opts.Holders == nil) {
		if r.opts.Holders == nil {
			rec.HolderID, rec.HostPID, rec.HolderSeq = "", 0, 0
		}
		r.discardChildNativeSession(rec, now)
	}
	if err := r.persistAgentRecord(wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID), *rec); err != nil {
		fmt.Fprintf(r.opts.Log, "agent %s: record write: %v\n", rec.ReplyID, err)
		return false
	}
	if err := wsdashboard.WriteRegistration(r.opts.Dir, registration(*rec, now)); err != nil {
		fmt.Fprintf(r.opts.Log, "agent %s: registration write: %v\n", rec.ReplyID, err)
	}
	r.notify(rec.ReplyID, rec.Root)
	return true
}

// orphansAtStart picks the open spawned children a daemon start closes
// instead of serving (closeAtStart): one whose conversation parent is
// closed or gone, so no report of it reaches one, or that descends from
// one. A finished child is not closed: it sleeps (agent_tools.go).
func (r *Runner) orphansAtStart(open []Record) map[string]bool {
	byID := make(map[string]*Record, len(open))
	for i := range open {
		byID[open[i].ReplyID] = &open[i]
	}
	done := map[string]bool{}
	// Unlike ordinary ParentLead workers, a private executor can lose
	// authority while both conversations still exist (a crash just after
	// the binding CAS). Never rejoin that predecessor. An external lead
	// has no runner row and is authenticated by the host on dispatch.
	for _, rec := range open {
		if rec.historicalAssociation || !rec.isBoardSidecar() {
			continue
		}
		id := rec.Parent.ReplyID
		if lead := byID[id]; lead != nil {
			if !lead.topLevelInteractiveLead() || !rec.BoardSidecarFor(lead.WSKey, lead.BoardSidecarKey) {
				done[rec.ReplyID] = true
			}
		} else if _, known := r.memoryRecordOf(id); known {
			done[rec.ReplyID] = true
		}
	}
	stays := func(id string) bool {
		rec := byID[id]
		return rec != nil && (rec.historicalAssociation || !done[id])
	}
	for changed := true; changed; {
		changed = false
		for _, rec := range open {
			id := rec.ReplyID
			// Legacy direct non-Pi children keep their existing next-launch
			// admission refusal when a parent disappears. Held and durable
			// workers end during startup when their conversation parent is gone.
			recoverable := rec.HolderID != "" || r.durableProcess(rec.Backend)
			if done[id] || rec.historicalAssociation || rec.Lead || rec.Parent == nil || !recoverable {
				continue
			}
			if rec.Parent.Kind == ParentConversation && !stays(rec.Parent.ReplyID) {
				done[id], changed = true, true
			}
		}
	}
	return done
}

// markScanned closes scanned, once however often it is called.
func (r *Runner) markScanned() {
	r.scanOnce.Do(func() { close(r.scanned) })
}

// holdersScanned follows the first holder scan of this daemon: each
// rejoined process learns where its replay ends (or that its holder is
// gone), and a lead holder no conversation runs under is ended, so no
// second process of a session stays behind a crash between a spawn and its
// record.
func (r *Runner) holdersScanned(retiredPiHolders map[string]bool) map[string]bool {
	return r.reconcileHolders(retiredPiHolders, r.opts.Holders.List(), allStartup)
}

func (r *Runner) reconcileHolders(retiredPiHolders map[string]bool, inventory wsholder.Listing, scope startupScope) map[string]bool {
	// Listed before the conversations are taken and asked: a conversation
	// opened after the listing launched no holder in it, and a holder a
	// start launched meanwhile is in its record by the time the
	// conversation's loop answers.
	deadHolders := slices.DeleteFunc(r.deadHolderRecords(), func(rec Record) bool { return !scope.covers(rec.HolderID) })
	listed := inventory.Holders
	r.mu.Lock()
	convs := make([]*conv, 0, len(r.convs))
	for _, c := range r.convs {
		convs = append(convs, c)
	}
	r.mu.Unlock()
	owned := map[string]bool{}
	stillRecovering := map[string]bool{}
	for _, c := range convs {
		if scope != allStartup {
			rec := c.record()
			if !scope.covers(rec.HolderID) {
				if scope == nonShardStartup {
					// Keep pending MCP recovery until the shard's own
					// ownership check, even across endpoint publication.
					stillRecovering[rec.ReplyID] = true
				}
				continue
			}
		}
		c.do(func() {
			c.checkReattach()
			if scope == shardStartup && inventory.Incomplete {
				if id := c.rec.HolderID; id != "" {
					owned[id] = true
				}
				return
			}
			if c.hiddenMirror.Load() {
				c.requestStop("")
				if err := c.retireHolder(); err != nil {
					c.setStatus(func() { c.lastErr = "archive process: " + err.Error() })
				}
			}
			if c.proc == nil {
				// A start kick put off until the scan (a rejoin that failed).
				// During StartForPublication, never start a fresh harness CLI
				// before endpoint publication (<-serving) and finishMCPRejoin;
				// defer pending kicks until kickAfterServing wakes them.
				if r.publicationReady() {
					c.kick()
				} else if c.hasPendingKick() && !c.deferKickIfUnpublished() {
					c.kick()
				}
			}
			if id := c.rec.HolderID; id != "" {
				owned[id] = true
				if c.replaying && c.proc != nil && !c.crossHarnessRejoin && !c.retiringHolder() {
					stillRecovering[c.rec.ReplyID] = true
				}
			}
		})
	}
	select {
	case <-r.quit:
		// The daemon closes: a loop that ended on it let its process go
		// under its holder for the next daemon (letGo) and answered nothing
		// above, so its holder would read as no conversation's. The next
		// daemon's first scan sweeps instead.
		return stillRecovering
	default:
	}
	if !inventory.Incomplete {
		r.finalizeDeadHolders(deadHolders, listed)
	}
	stopped := map[string]bool{}
	present := map[string]bool{}
	for _, info := range listed {
		present[info.ID] = true
	}
	for _, info := range listed {
		var meta holderSession
		if json.Unmarshal(info.Session, &meta) != nil || retiredPiHolders[info.ID] || meta.retiredPi() {
			// Pi history is closed, but its holders retain ownership of their processes.
			continue
		}
		// Older lead descriptors recorded only the profile name. A custom
		// profile could have launched Pi, and current config cannot establish
		// the backend that originally launched an orphaned holder.
		if meta.Kind == holderKindLead && meta.Backend == "" {
			continue
		}
		if (meta.Kind != holderKindLead && meta.Kind != holderKindAgentWorker) || owned[info.ID] || r.holders.isRejected(info.ID) {
			continue
		}
		if scope == shardStartup {
			// Publication can admit a new shard while discovery runs. Its
			// reservation is visible before Spawn records the holder ID.
			// Ask that conversation on its loop, after the launch settles.
			r.mu.Lock()
			owner := r.convs[meta.ReplyID]
			r.mu.Unlock()
			if owner != nil {
				var claimed bool
				owner.do(func() { claimed = owner.rec.HolderID == info.ID })
				if claimed {
					continue
				}
			}
		}
		// A durably proven stopped historical association retains its holder
		// identity as evidence: never stop or prune it as an orphan holder.
		r.mu.Lock()
		if summary, ok := r.closedIndex[meta.ReplyID]; ok && summary.holderStopped && summary.holderID == info.ID {
			r.mu.Unlock()
			continue
		}
		r.mu.Unlock()
		// An unresolved Move withheld this record from admission. It
		// still owns its holder until a healthy startup can reconcile it.
		if r.migrationRecoveryPending(meta.ReplyID) {
			continue
		}
		fmt.Fprintf(r.opts.Log, "agent: ending conversation holder %s of %s: no open conversation runs under it\n", info.ID, meta.ReplyID)
		if err := r.opts.Holders.Stop(info.ID); err != nil && (!errors.Is(err, wsholder.ErrUnknownHolder) || errors.Is(err, wsholder.ErrUnknownHolderIncomplete)) {
			fmt.Fprintf(r.opts.Log, "agent: stop holder %s: %v\n", info.ID, err)
		} else if meta.Kind == holderKindAgentWorker {
			stopped[info.ID] = true
		}
	}
	// The native-session finalizer considers every closed child. Absence
	// in this pass proves nothing about holders in the other namespace.
	if scope != allStartup && !inventory.Incomplete {
		r.mu.Lock()
		for _, summary := range r.closedIndex {
			if !scope.covers(summary.holderID) {
				present[summary.holderID] = true
			}
		}
		r.mu.Unlock()
	}
	// Positive durable stopped-exit proof keeps a retired historical holder ID
	// as preserved evidence instead of an orphan holder to clear.
	r.mu.Lock()
	for _, summary := range r.closedIndex {
		if summary.holderStopped && summary.holderID != "" {
			present[summary.holderID] = true
		}
	}
	r.mu.Unlock()
	r.finalizeOrphanChildHolders(stopped, present, deadHolders, !inventory.Incomplete)
	return stillRecovering
}

// Retained name check: retained Pi history backend at the persisted boundary (TestRetiredPiRealHolderSurvivesStartup).
func retainedPiBackend(backend string) bool {
	return backend == BackendPi
}

func (meta holderSession) retiredPi() bool {
	return meta.Kind == holderKindPiWorker || retainedPiBackend(meta.Backend)
}

// scanDone reports completion of the initial non-shard scan. Shard
// absence additionally requires a complete shard listing. Until then,
// a missing holder may still run and must not be replaced.
func (r *Runner) scanDone() bool {
	select {
	case <-r.scanned:
		return true
	default:
		return false
	}
}

// Close ends every conversation's process and stops the runner; the
// conversations stay open on disk and resume lazily under the next daemon.
// A lead conversation's process is let go, not ended: it runs on under its
// session holder, and the next daemon rejoins it.

// resolveSpawnerBackends derives the spawner stamp of each record made before
// it (Record.SpawnerBackend) on a backend registered with a cross-harness
// refusal: its parent's record backend, found by Parent.ReplyID among all
// the records read at startup. A record whose parent has no record keeps no
// stamp, so admitWorkerRecord refuses it as cross-harness. The one derived
// value then drives every admission of the record: rejoin classification,
// holder retirement, wake, and the stop retry. It is kept in memory and
// rides the record's next write.
func (r *Runner) resolveSpawnerBackends(all []Record) {
	backends := make(map[string]string, len(all))
	for _, rec := range all {
		backends[rec.ReplyID] = rec.Backend
	}
	for i := range all {
		rec := &all[i]
		if rec.Lead || rec.Parent == nil || rec.SpawnerBackend != "" || r.opts.Backends[rec.Backend].crossHarnessRefusal == "" {
			continue
		}
		rec.SpawnerBackend = backends[rec.Parent.ReplyID]
	}
}
