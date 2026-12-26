// Package holderhub joins permanent legacy draining with multiplexed Go children.
package holderhub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/childenv"
	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
)

type Options struct {
	Legacy *wsholder.Manager
	Core   *core.Manager
	PTY    *core.Manager
	// LegacyCore and LegacyPTY are optional drain-only managers over a
	// pre-cutover Go holder namespace. Their generations are discovered,
	// adopted, stopped and retired like other-hash generations, but every new
	// generation is selected only through Core/PTY.
	LegacyCore *core.Manager
	LegacyPTY  *core.Manager
	// RequireCoreShards commits production shard admission, discovery and
	// retirement to Core tenants only. Standalone shard namespaces are never
	// discovered, admitted or retired, and a missing/unauthenticated capable
	// Core refuses rather than falling back. Internal production wiring sets
	// this unconditionally; it is not a user setting.
	RequireCoreShards  bool
	OnExit             func(wsholder.Descriptor, wsholder.Exit) error
	InitialScanTimeout time.Duration
	// Log receives displacement and orphan-reclaim transitions; nil is silent.
	Log io.Writer
}
type Hub struct {
	opts            Options
	domainSurvivors func() []wsholder.StopFailure
	mu              sync.Mutex
	ensureMu        sync.Mutex
	lifecycleMu     sync.Mutex // serializes full Stop and Close, never admissions
	drained         *sync.Cond // uses mu
	selecting       int
	admissionWait   func() // test seam, called with mu before waiting
	// launchSelected, when non-nil, is called on each successful launch
	// selection (LaunchShard and launchManaged) after ensure locks are
	// released and before the admission lock is taken. Nil in production.
	launchSelected func(*generation)
	// launchReserved, when non-nil, is called immediately after a successful
	// managed Reserve and before the reserved entry is published, outside all
	// locks. Nil in production.
	launchReserved func()
	// launchRetryAfter, when non-nil, supplies the paced-retry timer for
	// transient pre-RPC retiring/replaced generation races. Nil uses a real
	// timer with the same durations. Production is nil.
	launchRetryAfter func(time.Duration) <-chan time.Time
	scanMu           sync.Mutex
	startupMu        sync.Mutex
	initialScanned   bool
	attachGeneration func(context.Context, core.Record) (*core.Client, error)
	dialRole         func(context.Context, core.Endpoint) (*core.Client, error)
	generations      map[string]*generation
	shardScanMu      sync.Mutex // independent discovery, reconnect and retirement
	shardScan        uint64     // completed shard scans, protected by mu
	shardScanDone    chan struct{}
	shardScanning    bool
	shardIncomplete  bool
	// drainOnly marks legacy namespaces and foreign shards under mu.
	drainOnly  map[string]bool
	entries    map[string]*entry
	rawIDs     map[string]string
	sinks      []wsholder.Sink
	incomplete bool
	// coreUncertain marks Core inventory/authentication uncertainty separately
	// from PTY so shard admission fails closed only on Core uncertainty.
	coreUncertain         bool
	coreUncertainFailure  uint64 // increments on every Core inventory failure
	coreInventoryInFlight int    // active full Core discovery/census passes
	stopping, closed      bool
	ctx                   context.Context
	cancel                context.CancelFunc
	done                  chan struct{}
	wg                    sync.WaitGroup
	retireWake            chan struct{}
	shardRetireWake       chan struct{}
	// attachForResync is a test seam for failing resync attach without closing
	// the shared client connection. Nil uses h.attach(..., true).
	attachForResync func(context.Context, *entry, *core.Client, uint64) error
	// reclaimInitial/reclaimCeiling are test seams for the orphan reclaim
	// backoff; zero selects 250ms doubling to 30s.
	reclaimInitial, reclaimCeiling time.Duration
	// reclaimAttempted is a test seam called by the reclaim loop after each
	// attempt, outside every lock. Nil in production.
	reclaimAttempted func(id string, err error)
	logMu            sync.Mutex
	shardDiscovery   *core.Manager
	shardBoot        string
	shards           map[wsholder.ShardKey]*shardBucket
	shardLRUHead     *shardBucket
	shardLRUTail     *shardBucket
	shardSlots       map[shardSlotKey]map[*shardInstance]struct{}
	shardByID        map[string]*shardInstance
	shardFloor       map[shardSlotKey]uint64
	// Core tenant identity and fences belong to this Hub, not a Core generation.
	coreShards            bool // explicit adapter selection or authenticated tenant capability
	coreShardSequence     uint64
	coreShardOldest       uint64
	coreShardPending      [coreShardCandidateWindow]*coreShardAdmission
	coreShardFloors       map[shardSlotKey]uint64
	coreShardFloorVersion uint64
}
type generation struct {
	coreShardCapable      bool         // authenticated Core hello; protected by Hub.mu
	coreShardFloorVersion uint64       // last fully applied Hub floor snapshot; protected by Hub.mu
	coreShardVerified     *core.Client // current harness client verified by a complete census; protected by Hub.mu
	setupUsers            int          // pins map identity across setupMu waits; protected by Hub.mu
	setupMu               sync.Mutex   // serializes this generation's adopt/census
	record                core.Record
	clients               [roleCount]*core.Client
	err                   error
	errVersion            uint64 // increments on every err assignment; protected by Hub.mu
	inflight              int    // protected by Hub.mu
	retiring              bool
	shard                 shardRetirement
	parkedPins            string // last logged retirement-parking pin set; protected by Hub.mu
	// reclaiming marks a running orphan reclaim loop per role; reclaimWake
	// (lazily created, capacity 1) restarts its backoff on a new displacement.
	// Both are protected by Hub.mu.
	reclaiming  [roleCount]bool
	reclaimWake [roleCount]chan struct{}
}
type delivery struct {
	event  core.Event
	client *core.Client
}
type replayBarrier struct {
	epoch uint64
	from  uint64
	fence uint64
	order uint64
	reset bool
	done  chan struct{}
}

type entry struct {
	replayMu sync.Mutex
	replay   *replayBarrier
	// recovery is a startup-only fresh attachment; completion follows sinks and Ack.
	recovery         *replayBarrier
	id               string
	done, workerDone chan struct{}
	// overflowClient/overflowEpoch name the attachment whose event did not fit
	// this child's queue: its later events are dropped (they would skip the
	// missing record) until resync attaches again on the same connection from
	// the last delivered sequence. A newer epoch supersedes the filter, so a
	// single slow child never closes the connection its siblings share.
	overflowClient *core.Client
	overflowEpoch  uint64
	resyncPending  bool
	// needsReattach marks an attachment that must be re-established on the next
	// census (for example after a failed resync or connection drop). Status
	// refreshes must never clear it.
	needsReattach  bool
	spawnAttempted bool
	// pendingSpawn transfers the launching generation admission pin to this
	// reserved entry at publication. Spawn consumes it without incrementing
	// inflight again; retireEntryLocked releases it exactly once. Protected
	// by Hub.mu.
	pendingSpawn   bool
	generation     *generation
	role           connectionRole
	raw            string
	launch         wsholder.LaunchSpec
	transportMu    sync.Mutex
	attachedClient *core.Client
	attachedNext   uint64
	// ownedEpoch is the epoch of this hub's latest successful own attach
	// (Spawn, Attach, AttachOrphan). Unlike status.AttachmentEpoch, which
	// Status/List replies max-merge with foreign epochs, it only ever names an
	// attachment this hub created. Protected by Hub.mu.
	ownedEpoch uint64
	// detachedEpoch is the highest AttachmentEpoch of a detached frame from
	// the entry's role client, or raised by detached-refusal evidence. It is
	// recorded on the reader goroutine and settled into displaced only under
	// transportMu + Hub.mu (settleDetachLocked). Protected by Hub.mu.
	detachedEpoch uint64
	// displaced is settled when a foreign attach replaced this hub's
	// ownership. While set, every reattach uses AttachOrphan only, so a live
	// foreign owner is never stolen from. Protected by Hub.mu.
	displaced bool
	// reclaimParked stops reclaim-loop polling: Core reported the child gone
	// (not_found, result_expired) or the holder lacks attach_orphan_only. The
	// entry stays displaced and fenced. Protected by Hub.mu.
	reclaimParked bool
	// reclaimRefusalLogged records the first-refusal log line of the current
	// displacement episode. Protected by Hub.mu.
	reclaimRefusalLogged bool
	status               core.Status
	seq                  uint64
	queue                chan delivery
	exitDelivered        chan struct{}
	exitSeen             bool
	persistMu            sync.Mutex
	persistErr           error
	coreShard            bool // authenticated Core tenant, independent of physical kind
	coreShardRetry       *time.Timer
	coreShardBackoff     time.Duration
	shardExitClient      *core.Client // exit enqueued on this client, including delivery in progress
	shardDurable         bool         // OnExit succeeded, Ack may still be pending
	coreShardExpired     bool         // durable result expired remotely; never an Ack
}

func New(o Options) *Hub {
	ctx, cancel := context.WithCancel(context.Background())
	var shardDiscovery *core.Manager
	if !o.RequireCoreShards && o.Core != nil {
		if sd, err := o.Core.ShardManager(""); err == nil {
			shardDiscovery = sd
		}
	}
	h := &Hub{
		opts:            o,
		shardDiscovery:  shardDiscovery,
		shardBoot:       newShardBootNonce(),
		retireWake:      make(chan struct{}, 1),
		shardRetireWake: make(chan struct{}, 1),
		generations:     map[string]*generation{},
		drainOnly:       map[string]bool{},
		entries:         map[string]*entry{},
		rawIDs:          map[string]string{},
		shards:          map[wsholder.ShardKey]*shardBucket{},
		shardSlots:      map[shardSlotKey]map[*shardInstance]struct{}{},
		shardByID:       map[string]*shardInstance{},
		shardFloor:      map[shardSlotKey]uint64{},
		coreShards:      o.RequireCoreShards,
		ctx:             ctx,
		cancel:          cancel,
		done:            make(chan struct{}),
	}
	h.drained = sync.NewCond(&h.mu)
	if o.RequireCoreShards {
		h.wg.Add(1)
		go h.retirementWorker(h.retireWake, false)
	} else {
		h.wg.Add(2)
		go h.retirementWorker(h.retireWake, false)
		go h.retirementWorker(h.shardRetireWake, true)
	}
	return h
}

// logf writes one diagnostic line. Never call it while holding Hub.mu: the
// reader callback takes Hub.mu, so compute messages under the lock and write
// them after unlocking.
func (h *Hub) logf(format string, args ...any) {
	if h.opts.Log == nil {
		return
	}
	h.logMu.Lock()
	defer h.logMu.Unlock()
	fmt.Fprintf(h.opts.Log, "holderhub: "+format+"\n", args...)
}
func mapped(raw string) string { return "gc-" + strings.ReplaceAll(raw, ":", "-") }
func IsCoreID(id string) bool  { return strings.HasPrefix(id, "gc-") }
func IsPTYID(id string) bool   { return strings.HasPrefix(id, "gp-") }
func IsShardID(id string) bool { return strings.HasPrefix(id, "gs-") }
func isGoID(id string) bool    { return IsCoreID(id) || IsPTYID(id) || IsShardID(id) }
func mappedKind(kind, raw string) string {
	switch kind {
	case "pty":
		return "gp-" + strings.ReplaceAll(raw, ":", "-")
	case "shard":
		return "gs-" + strings.ReplaceAll(raw, ":", "-")
	default:
		return mapped(raw)
	}
}
func (h *Hub) callContext() (context.Context, context.CancelFunc) {
	return h.scanContext(30 * time.Second)
}

// errRetiringGenerationRetry is an internal selection signal, consumed only
// by CoreShardHost.LaunchShard's paced retry, when the ensured generation
// was excluded solely for retiring or lost map identity before re-lock.
// Real lack of support still returns unsupported_feature.
var errRetiringGenerationRetry = errors.New("holderhub: selected Core generation is retiring; retry selection")

// waitLaunchRetry paces one transient pre-RPC retry with no lock or
// generation pin held. Stopping wins over ctx expiry, on entry and on wake.
func (h *Hub) waitLaunchRetry(ctx context.Context, delay time.Duration) error {
	h.mu.Lock()
	stopped := h.stopping || h.closed
	h.mu.Unlock()
	if stopped {
		return wsholder.ErrStopping
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var timer <-chan time.Time
	if h.launchRetryAfter != nil {
		timer = h.launchRetryAfter(delay)
	} else {
		timer = time.After(delay)
	}
	select {
	case <-ctx.Done():
	case <-timer:
	}
	h.mu.Lock()
	stopped = h.stopping || h.closed
	h.mu.Unlock()
	if stopped {
		return wsholder.ErrStopping
	}
	return ctx.Err()
}
func (h *Hub) scanContext(budget time.Duration) (context.Context, context.CancelFunc) {
	if budget <= 0 {
		budget = 30 * time.Second
	}
	base := h.ctx
	if base == nil {
		base = context.Background()
	}
	return context.WithTimeout(base, budget)
}
func (h *Hub) AddSink(s wsholder.Sink) {
	h.mu.Lock()
	h.sinks = append(h.sinks, s)
	h.mu.Unlock()
	h.opts.Legacy.AddSink(s)
}

// Run discovers Core children before legacy scanning starts. A legacy exit
// hook (cleanup during a legacy scan) consults this hub's listing to tell
// whether a newer Core lead owns the session's row; before Core discovery
// that listing has no Core children, so a stale legacy exit could overwrite
// a live Core lead's registration.
func (h *Hub) Run() {
	h.mu.Lock()
	closed := h.closed
	h.mu.Unlock()
	if closed {
		return
	}
	h.ScanShardsForStartup()
	budget := h.opts.InitialScanTimeout
	if budget <= 0 {
		budget = 10 * time.Second
	}
	h.startupMu.Lock()
	h.mu.Lock()
	complete := h.initialScanned && !h.incomplete
	h.mu.Unlock()
	complete = complete && !h.opts.Legacy.List().Incomplete
	if !complete {
		h.scanCoreWithBudget(budget)
	}
	h.startupMu.Unlock()
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.wg.Add(1)
	// Legacy.Run starts with its own legacy scan, then rescans periodically.
	go func() {
		defer h.wg.Done()
		if complete {
			h.opts.Legacy.RunAfterScan()
		} else {
			h.opts.Legacy.Run()
		}
	}()
	h.mu.Unlock()
	<-h.done
}
func (h *Hub) Close() {
	h.lifecycleMu.Lock()
	defer h.lifecycleMu.Unlock()
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.closed = true
	close(h.done)
	if h.cancel != nil {
		h.cancel()
	}
	for _, e := range h.entries {
		h.cancelCoreShardRetryLocked(e)
	}
	// Release abandoned reservation pins before any admission wait: a
	// Launch* caller may never call Spawn or Stop.
	wake := h.sweepPendingSpawnLocked()
	var clients []*core.Client
	for _, g := range h.generations {
		g.shard.cancelRetry()
		for _, c := range g.clients {
			if c != nil {
				clients = append(clients, c)
			}
		}
	}
	h.mu.Unlock()
	if wake {
		h.requestRetirement()
	}
	for _, c := range clients {
		c.Close()
	}
	h.opts.Legacy.Close()
	if h.opts.Core != nil {
		_ = h.opts.Core.Close()
	}
	if h.shardDiscovery != nil {
		_ = h.shardDiscovery.Close()
	}
	if h.opts.PTY != nil {
		_ = h.opts.PTY.Close()
	}
	if h.opts.LegacyCore != nil {
		_ = h.opts.LegacyCore.Close()
	}
	if h.opts.LegacyPTY != nil {
		_ = h.opts.LegacyPTY.Close()
	}
	// Cancellation and the closed clients abort in-flight admission RPCs; join
	// them here (the former opMu barrier position) rather than before cancel,
	// so a stalled Reserve/Spawn never delays Close by its call timeout. The
	// closed flag already refuses new admissions before any RPC.
	h.mu.Lock()
	h.waitAdmissionsLocked()
	h.mu.Unlock()
	h.scanMu.Lock()
	h.scanMu.Unlock()
	h.shardScanMu.Lock()
	h.shardScanMu.Unlock()
	h.ensureMu.Lock()
	h.ensureMu.Unlock()
	h.closeShards()
	h.wg.Wait()
}
func (h *Hub) ensure(ctx context.Context) (*generation, error) {
	return h.ensureManager(ctx, h.opts.Core, "core")
}
func (h *Hub) ensureManager(ctx context.Context, manager *core.Manager, kind string) (*generation, error) {
	return h.ensureManagerScoped(ctx, manager, kind, &h.ensureMu)
}
func (h *Hub) ensureManagerScoped(ctx context.Context, manager *core.Manager, kind string, ensureMu *sync.Mutex) (*generation, error) {
	if ensureMu == nil {
		ensureMu = &h.ensureMu
	}
	ensureMu.Lock()
	defer ensureMu.Unlock()
	return h.ensureManagerLocked(ctx, manager, kind)
}

func (h *Hub) ensureManagerLocked(ctx context.Context, manager *core.Manager, kind string) (*generation, error) {
	if manager == nil {
		return nil, errors.New(kind + " holder manager is unavailable")
	}
	c, err := manager.Ensure(ctx)
	if err != nil {
		return nil, err
	}
	endpoint := c.Endpoint()
	r := core.Record{ID: endpoint.ID, Kind: endpoint.Kind, BinaryHash: endpoint.BinaryHash, ProtocolVersion: endpoint.ProtocolVersion}
	for _, d := range manager.Index() {
		if d.Record.ID == r.ID {
			r = d.Record
			break
		}
	}
	g := h.beginSetup(r)
	defer h.endSetup(g)
	h.mu.Lock()
	changed := g.clients[harnessRole] != c
	h.mu.Unlock()
	g = h.adopt(r, c)
	if changed {
		h.census(ctx, g, c)
	}
	return g, nil
}
func (h *Hub) adopt(r core.Record, c *core.Client) *generation {
	h.mu.Lock()
	g := h.generations[r.ID]
	if g == nil {
		g = &generation{record: r}
		h.generations[r.ID] = g
	}
	h.mu.Unlock()
	return h.adoptRole(g, c, harnessRole)
}
func (h *Hub) adoptRole(g *generation, c *core.Client, role connectionRole) *generation {
	return h.installRole(g, c, role, nil)
}

// A targeted redial must still own the disconnected slot at publication.
func (h *Hub) installRole(g *generation, c *core.Client, role connectionRole, replacing *core.Client) *generation {
	h.mu.Lock()
	if h.closed || h.generations[g.record.ID] != g {
		h.mu.Unlock()
		c.Close()
		return g
	}
	if g.clients[role] == c {
		h.mu.Unlock()
		return g
	}
	h.mu.Unlock()
	// Install the non-blocking per-child dispatcher outside h.mu (maintaining
	// strict client.eventMu -> h.mu lock order) before exposing g.clients[role].
	c.SetEventHandler(func(ev core.Event) { h.dispatchEvent(g, c, ev) })
	h.mu.Lock()
	if h.closed || h.generations[g.record.ID] != g ||
		(replacing != nil && (h.stopping || g.retiring || g.clients[role] != replacing)) {
		h.mu.Unlock()
		c.Close()
		return g
	}
	if g.clients[role] == c {
		h.mu.Unlock()
		return g
	}
	old := g.clients[role]
	g.clients[role] = c
	g.coreShardCapable = g.coreShardCapable || tenantCapable(c)
	h.coreShards = h.coreShards || g.coreShardCapable
	h.dirtyShardLocked(g)
	if role == harnessRole {
		h.clearCoreGenerationVerifiedLocked(g)
		h.setGenerationErrorLocked(g, nil)
	}
	h.wg.Add(1)
	h.mu.Unlock()
	go h.demux(g, role, c)
	if old != nil {
		go old.Close()
	}
	return g
}
func (h *Hub) newEntryLocked(g *generation, st core.Status) *entry {
	return h.entryKindLocked(g, st, g.record.Kind)
}

// The caller holds Hub.mu. Durable exits have drained through their sinks.
// It reports whether releasing a transferred pendingSpawn pin drained the
// generation; the caller signals retirement only after unlocking.
func (h *Hub) retireEntryLocked(e *entry) bool {
	if h.entries[e.id] != e {
		return false
	}
	if e.status.Acked || e.coreShardExpired {
		h.dirtyShardLocked(e.generation)
	}
	h.cancelCoreShardRetryLocked(e)
	delete(h.entries, e.id)
	delete(h.rawIDs, e.raw)
	close(e.done)
	if e.pendingSpawn {
		e.pendingSpawn = false
		return h.endAdmissionLocked(e.generation)
	}
	return false
}

// The caller holds Hub.mu. Retiring every pendingSpawn reservation releases
// each transferred pin exactly once, so an abandoned Launch* reservation can
// never deadlock Close or a fenced stop. The caller signals after unlocking.
func (h *Hub) sweepPendingSpawnLocked() bool {
	wake := false
	for _, e := range h.entries {
		if e.pendingSpawn && h.retireEntryLocked(e) {
			wake = true
		}
	}
	return wake
}
func (h *Hub) LaunchWith(spec wsholder.LaunchSpec) (string, error) {
	return h.launch(spec, h.opts.Core, "core")
}
func (h *Hub) Launch(session json.RawMessage) (string, error) {
	var v struct {
		Kind string `json:"kind"`
	}
	if err := json.Unmarshal(session, &v); err != nil {
		return "", err
	}
	if v.Kind != "terminal" && v.Kind != "pi-login" {
		return "", errors.New("PTY session kind must be terminal or pi-login")
	}
	return h.launch(wsholder.LaunchSpec{Session: session}, h.opts.PTY, "pty")
}
func (h *Hub) launch(spec wsholder.LaunchSpec, manager *core.Manager, kind string) (string, error) {
	return h.launchManaged(spec, manager, kind, nil)
}
func (h *Hub) launchManaged(spec wsholder.LaunchSpec, manager *core.Manager, kind string, shard *shardInstance) (string, error) {
	h.mu.Lock()
	stopping := h.stopping || h.closed
	h.mu.Unlock()
	if stopping {
		return "", wsholder.ErrStopping
	}
	// Validate the session cap before even reserving an allocation.
	if len(spec.Session) > 16<<10 {
		return "", errors.New("session exceeds 16 KiB")
	}
	// Track selection too: Stop/Close must not miss an Ensure still publishing
	// its generation. A fence during selection refuses Reserve before any mutation.
	h.mu.Lock()
	if h.stopping || h.closed {
		h.mu.Unlock()
		return "", wsholder.ErrStopping
	}
	h.selecting++
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		h.selecting--
		h.drained.Broadcast()
		h.mu.Unlock()
	}()
	ctx, cancel := h.callContext()
	defer cancel()
	ensureMu := &h.ensureMu
	if shard != nil {
		ensureMu = &shard.ensureMu
	}
	// Selection/admission loop, entered only before Reserve. A retiring or
	// replaced generation is a transient race for unpinned calls while the
	// Hub is live; it is never retried past Reserve below.
	var g *generation
	for backoff := time.Duration(0); ; backoff = min(max(backoff*2, 5*time.Millisecond), 200*time.Millisecond) {
		if backoff > 0 {
			if err := h.waitLaunchRetry(ctx, backoff); err != nil {
				return "", err
			}
		}
		selected, err := h.ensureManagerScoped(ctx, manager, kind, ensureMu)
		if err != nil {
			return "", err
		}
		g = selected
		if h.launchSelected != nil {
			h.launchSelected(g)
		}
		h.mu.Lock()
		if shard != nil {
			shard.adopted = true
		}
		if h.stopping || h.closed {
			h.mu.Unlock()
			return "", wsholder.ErrStopping
		}
		if shard != nil && g.retiring {
			// Pinned standalone shards keep their retiring-only rejection.
			h.mu.Unlock()
			return "", wsholder.ErrStopping
		}
		if shard == nil && (g.retiring || h.generations[g.record.ID] != g) {
			h.mu.Unlock()
			continue
		}
		// Retirement may have won the gap between setup and admission. Never
		// recreate an empty generation via beginSetup for the retired identity.
		if shard != nil && (shard.draining || shard.dead || h.generations[g.record.ID] != g) {
			h.mu.Unlock()
			return "", &core.ErrHolderDraining{HolderID: shard.instanceID}
		}
		g.inflight++
		h.mu.Unlock()
		break
	}
	transferred := false
	defer func() {
		if !transferred {
			h.endAdmission(g)
		}
	}()
	setup := h.beginSetup(g.record)
	c, err := h.roleClient(ctx, setup, childRole(kind, spec.Session))
	h.endSetup(setup)
	if err != nil {
		return "", err
	}
	raw, err := c.Reserve(ctx)
	if err != nil {
		return "", err
	}
	if h.launchReserved != nil {
		h.launchReserved()
	}
	h.mu.Lock()
	if h.stopping || h.closed {
		h.mu.Unlock()
		return "", wsholder.ErrStopping
	}
	e := h.newEntryLocked(g, core.Status{ChildID: raw, State: "reserved", Session: spec.Session})
	if e == nil {
		h.mu.Unlock()
		return "", errCoreShardInventory
	}
	e.launch = spec
	e.pendingSpawn = true
	transferred = true
	h.mu.Unlock()
	return e.id, nil
}

// normalizeEnvironment follows os/exec's last-entry-wins rule, dropping the
// Windows hidden per-drive entries which Core deliberately does not accept.
func normalizeEnvironment(env []string, windows bool) []string {
	env = childenv.Scrub(env, windows)
	out := make([]string, 0, len(env))
	seen := map[string]bool{}
	for i := len(env) - 1; i >= 0; i-- {
		key, _, ok := strings.Cut(env[i], "=")
		if windows && key == "" {
			continue
		}
		if windows {
			key = strings.ToUpper(key)
		}
		if ok && seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, env[i])
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}
func (h *Hub) Spawn(id string, spec wsholder.SpawnSpec) (result wsholder.ChildStatus, spawnErr error) {
	if !isGoID(id) {
		c := h.opts.Legacy.Client(id)
		if c == nil {
			return wsholder.ChildStatus{}, wsholder.ErrDetached
		}
		st, err := c.Spawn(spec)
		return st, legacyError(c, err)
	}
	h.mu.Lock()
	if h.stopping || h.closed {
		wake := false
		if e := h.entries[id]; e != nil && e.pendingSpawn {
			wake = h.retireEntryLocked(e)
		}
		h.mu.Unlock()
		if wake {
			h.requestRetirement()
		}
		return wsholder.ChildStatus{}, wsholder.ErrStopping
	}
	e := h.entries[id]
	if e == nil {
		h.mu.Unlock()
		if IsPTYID(id) {
			return wsholder.ChildStatus{}, wsholder.ErrDetached
		}
		return wsholder.ChildStatus{}, wsholder.ErrUnknownHolder
	}
	h.mu.Unlock()
	e.transportMu.Lock()
	transportHeld := true
	defer func() {
		if transportHeld {
			e.transportMu.Unlock()
		}
	}()
	h.mu.Lock()
	if h.stopping || h.closed {
		wake := false
		if e.pendingSpawn {
			wake = h.retireEntryLocked(e)
		}
		h.mu.Unlock()
		if wake {
			h.requestRetirement()
		}
		return wsholder.ChildStatus{}, wsholder.ErrStopping
	}
	if h.entries[id] != e {
		h.mu.Unlock()
		if IsPTYID(id) {
			return wsholder.ChildStatus{}, wsholder.ErrDetached
		}
		return wsholder.ChildStatus{}, wsholder.ErrUnknownHolder
	}
	if e.generation.retiring || h.generations[e.generation.record.ID] != e.generation {
		if !e.spawnAttempted {
			wake := h.retireEntryLocked(e)
			h.mu.Unlock()
			if wake {
				h.requestRetirement()
			}
			return wsholder.ChildStatus{}, &core.ErrHolderDraining{HolderID: e.raw}
		}
		// An attempted Spawn may already be admitted remotely (its outcome
		// can be ambiguous), so it must never be retried as a fresh
		// reservation: retain the entry for census/Stop proof and refuse
		// non-retryably instead of reporting a drain retry.
		h.mu.Unlock()
		return wsholder.ChildStatus{}, wsholder.ErrDetached
	}
	if e.pendingSpawn {
		e.pendingSpawn = false
	} else {
		e.generation.inflight++
	}
	defer h.endAdmission(e.generation)
	launch, c := e.launch, e.clientLocked()
	firstAttempt := !e.spawnAttempted
	e.spawnAttempted = true
	submitted := false
	h.mu.Unlock()
	defer func() { spawnErr = consumerError(id, c, spawnErr) }()
	defer func() {
		if spawnErr == nil {
			return
		}
		var protocol *core.Error
		// Ambiguous mutation outcomes can hide a child: retain them for census.
		if submitted && (!errors.As(spawnErr, &protocol) || !protocol.PreAdmission) {
			return
		}
		h.mu.Lock()
		// pendingSpawn was already consumed at admission above, so this
		// retire can never release a transferred pin; the deferred
		// endAdmission (registered before this defer, hence run after it)
		// signals retirement if this admission drained the generation.
		if e.status.State == "reserved" {
			h.retireEntryLocked(e)
		}
		h.mu.Unlock()
	}()
	if c == nil {
		return wsholder.ChildStatus{}, wsholder.ErrDetached
	}
	var session struct {
		Kind string `json:"kind"`
	}
	if err := json.Unmarshal(launch.Session, &session); err != nil {
		return wsholder.ChildStatus{}, err
	}
	kind := "worker"
	if session.Kind == "lead" || session.Kind == "exec" {
		kind = session.Kind
	}
	if IsPTYID(id) {
		kind = session.Kind
	}
	var env []string
	if spec.Env == nil {
		env = childenv.ScrubInheritedGoTmp(os.Environ(), runtime.GOOS == "windows")
	} else {
		env = make([]string, 0, len(spec.Env))
		keys := make([]string, 0, len(spec.Env))
		for key := range spec.Env {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			env = append(env, key+"="+spec.Env[key])
		}
	}
	env = normalizeEnvironment(env, runtime.GOOS == "windows")
	cwd := spec.Cwd
	if cwd == "" {
		var err error
		cwd, err = os.Getwd()
		if err != nil {
			return wsholder.ChildStatus{}, err
		}
	}
	ring := int64(32 << 20)
	if kind == "exec" {
		ring = 2 << 20
	}
	initial, rest := spec.Input, []byte(nil)
	if len(initial) > core.MaxInputBytes {
		initial, rest = initial[:core.MaxInputBytes], initial[core.MaxInputBytes:]
	}
	request := core.SpawnSpec{ChildID: e.raw, Kind: kind, Session: launch.Session, Argv: spec.Argv, Cwd: cwd, Env: env, Mode: spec.Mode, Rows: spec.Rows, Cols: spec.Cols, Input: initial, InputEOF: spec.InputEOF && len(rest) == 0, RingBytes: ring, RingSkip: launch.RingSkip, RingPulse: launch.RingPulse, Coalesce: kind == "exec", MonitorCPU: spec.MonitorCPU}
	if spec.HTTP2Capture != nil {
		request.HTTP2Capture = &core.HTTP2Capture{Path: spec.HTTP2Capture.Path, MaxBytes: spec.HTTP2Capture.MaxBytes}
	}
	ctx, cancel := h.callContext()
	defer cancel()
	submitted = true
	st, err := c.Spawn(ctx, request)
	var expired *core.Error
	if firstAttempt && (!IsShardID(id) || e.generation.record.Kind == "shard") && errors.As(err, &expired) && expired.Code == "result_expired" {
		// Only authoritative expiry of a never-spawned reservation can allocate anew.
		// Core tenant reservations must never fall back to native Core Reserve.
		// Preserve consumer bindings without periodic refresh I/O or wire changes.
		replacement, reserveErr := c.Reserve(ctx)
		if reserveErr != nil {
			return wsholder.ChildStatus{}, reserveErr
		}
		h.mu.Lock()
		delete(h.rawIDs, e.raw)
		e.raw = replacement
		h.rawIDs[replacement] = id
		e.status.ChildID = replacement
		h.mu.Unlock()
		request.ChildID = replacement
		st, err = c.Spawn(ctx, request)
	}
	if err != nil {
		return wsholder.ChildStatus{}, err
	}
	h.mu.Lock()
	e.updateStatusLocked(st)
	e.attachedClient = c
	e.attachedNext = st.NextSeq
	e.needsReattach = false
	e.ownedEpoch = st.AttachmentEpoch
	h.mu.Unlock()
	e.transportMu.Unlock()
	transportHeld = false
	if len(rest) > 0 {
		if err := h.Input(id, rest, spec.InputEOF); err != nil {
			return childStatus(st), err
		}
	}
	return childStatus(st), nil
}
func childStatus(st core.Status) wsholder.ChildStatus {
	state := st.State
	if state == "cleanup_pending" || state == "pending" {
		state = "running"
	}
	mode := "pipe"
	if st.Kind == "terminal" || st.Kind == "pi-login" {
		mode = "pty"
	}
	v := wsholder.ChildStatus{State: state, PID: st.PID, PayloadPID: st.PayloadPID, CPUAdvisory: st.CPUAdvisory, Mode: mode, InputClosed: &st.InputClosed}
	if st.Exit != nil {
		v.PID = 0
		v.ExitCode = &st.Exit.Code
		v.Signal = signalNumber(st.Exit.Signal)
		v.Reason = st.Exit.Reason
		v.Detail = st.Exit.Detail
		v.StoppedAt = st.Exit.StoppedAt
	}
	return v
}
func signalNumber(name string) *int {
	numbers := map[string]int{"INT": 2, "SIGINT": 2, "TERM": 15, "SIGTERM": 15, "KILL": 9, "SIGKILL": 9, "HUP": 1, "SIGHUP": 1, "QUIT": 3, "SIGQUIT": 3, "PIPE": 13, "SIGPIPE": 13}
	if n, ok := numbers[name]; ok {
		return &n
	}
	return nil
}

// Lock order: lifecycleMu -> (scanMu or shardScanMu) -> generation.setupMu -> mu; selection
// takes ensureMu (Hub.ensureMu for Core/PTY or shardInstance.ensureMu for
// shards) -> generation.setupMu -> mu, then mu for registration.
// Retirement never takes ensureMu/setupMu. client.eventMu -> mu remains unchanged. Never wait for
// admissions while holding scanMu/ensureMu: they may need census to finish.
func (h *Hub) waitAdmissionsLocked() {
	for {
		busy := h.selecting != 0
		for _, g := range h.generations {
			busy = busy || g.inflight != 0
		}
		if !busy {
			return
		}
		if h.admissionWait != nil {
			h.admissionWait()
		}
		h.drained.Wait()
	}
}

// The caller holds Hub.mu and reports drained so it can signal retirement
// only after unlocking.
func (h *Hub) endAdmissionLocked(g *generation) bool {
	g.inflight--
	drained := g.inflight == 0
	if drained && g.coreShardCapable {
		h.dirtyShardLocked(g)
	}
	h.drained.Broadcast()
	return drained
}

func (h *Hub) endAdmission(g *generation) {
	h.mu.Lock()
	drained := h.endAdmissionLocked(g)
	h.mu.Unlock()
	if drained {
		h.requestRetirement()
	}
}

// Pin the generation before waiting for setupMu: a complete scan must not
// remove its disconnected map entry while Ensure is replacing the client.
func (h *Hub) beginSetup(r core.Record) *generation {
	h.mu.Lock()
	g := h.generations[r.ID]
	if g == nil {
		g = &generation{record: r}
		h.generations[r.ID] = g
	}
	g.setupUsers++
	h.mu.Unlock()
	g.setupMu.Lock()
	return g
}

func (h *Hub) endSetup(g *generation) {
	g.setupMu.Unlock()
	h.mu.Lock()
	g.setupUsers--
	wake := g.setupUsers == 0 && g.shard.pending()
	h.mu.Unlock()
	if wake {
		h.requestRetirement()
	}
}
