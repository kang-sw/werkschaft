package holderhub

import (
	"context"
	"errors"
	"fmt"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

func (h *Hub) StopAllFenced() (wsholder.StopAllResult, func()) {
	return h.stopAllFenced(false)
}

// StopAllFencedIgnoreUnverifiedRemote is the explicit opt-in full stop: it
// behaves exactly like StopAllFenced except that hosted-probe survivors
// positively marked as durable known-terminal remote rows with no cleanup
// proof recorded are filtered out before any generation is drained. Every
// other failure - live or attached holders, local domains, unknown states,
// orphan rows, unmarked or malformed marker fields - still blocks the stop
// fail-closed. It synthesizes no cleanup Ack and reads no Session data.
func (h *Hub) StopAllFencedIgnoreUnverifiedRemote() (wsholder.StopAllResult, func()) {
	return h.stopAllFenced(true)
}

// ignoreUnverifiedRemoteFailure revalidates the marker's own fields at the
// hub boundary: a positive marker with a nonempty domain, a safe remote
// profile and empty cleanup state. The hosted census is the authority for
// durability and terminal state; this check never trusts Error or Session.
func ignoreUnverifiedRemoteFailure(f wsholder.StopFailure) bool {
	return f.RemoteUnverifiedTerminal && f.LockDomain != "" &&
		f.RemoteCleanupState == "" && wslockremote.ValidateProfileName(f.LockProfile) == nil
}

func (h *Hub) stopAllFenced(ignoreUnverifiedRemote bool) (wsholder.StopAllResult, func()) {
	h.lifecycleMu.Lock()
	defer h.lifecycleMu.Unlock()
	h.mu.Lock()
	h.stopping = true
	// Release abandoned reservation pins immediately, before the admission
	// wait below: a Launch* caller may never call Spawn or Stop.
	wake := h.sweepPendingSpawnLocked()
	h.waitAdmissionsLocked()
	h.mu.Unlock()
	if wake {
		h.requestRetirement()
	}
	result, releaseLegacy := h.opts.Legacy.StopAllFenced()
	release := func() { releaseLegacy(); h.mu.Lock(); h.stopping = false; h.mu.Unlock() }
	h.Scan()
	h.mu.Lock()
	entries := map[string]*entry{}
	for id, e := range h.entries {
		if !e.status.Acked && e.status.State != "reserved" {
			entries[id] = e
		}
	}
	gens := make(map[string]*generation, len(h.generations))
	for id, g := range h.generations {
		gens[id] = g
	}
	h.mu.Unlock()
	// Stop children while generations remain accepting. Shutdown is irreversible,
	// so no generation is drained if any child or durable exit cannot complete.
	retiredShards := map[string]bool{}
	shardRetired := func(ctx context.Context, record core.Record) bool {
		if record.ID == "" {
			return false
		}
		if retired, checked := retiredShards[record.ID]; checked {
			return retired
		}
		if ctx == nil {
			var cancel context.CancelFunc
			ctx, cancel = h.callContext()
			defer cancel()
		}
		if ctx.Err() != nil {
			return false
		}
		retired := h.shardRetiredOnDisk(ctx, record)
		retiredShards[record.ID] = retired
		return retired
	}
	for id, e := range entries {
		err := h.stopReclaiming(id, e)
		h.mu.Lock()
		acked := e.status.Acked
		gone := IsPTYID(id) && h.entries[id] == nil &&
			errors.Is(err, wsholder.ErrUnknownHolder) && !errors.Is(err, wsholder.ErrUnknownHolderIncomplete)
		var shardRec core.Record
		var checkShardRetired bool
		if err != nil && !acked && !gone && e.generation != nil && e.generation.record.Kind == "shard" && e.generation.err == nil && !errors.Is(err, context.DeadlineExceeded) {
			c := e.clientLocked()
			var onExitErr onExitPersistError
			if (c == nil || c.Err() != nil) && !errors.As(err, &onExitErr) && !errors.As(e.persistErr, &onExitErr) {
				shardRec = e.generation.record
				checkShardRetired = true
			}
		}
		h.mu.Unlock()
		if checkShardRetired {
			gone = shardRetired(nil, shardRec)
		}
		if err != nil && !acked && !gone {
			h.mu.Lock()
			info := h.infoLocked(id, e)
			h.mu.Unlock()
			result.Remaining = append(result.Remaining, wsholder.StopFailure{Info: info, Error: err.Error()})
		} else {
			result.Stopped = append(result.Stopped, id)
		}
	}
	h.mu.Lock()
	probe := h.domainSurvivors
	h.mu.Unlock()
	if probe != nil {
		failures := probe()
		if ignoreUnverifiedRemote {
			// Filter while admissions are still fenced and before the
			// Remaining checks below gate irreversible generation
			// shutdown, so a stop whose only survivors are marked
			// remote-unverified rows can drain its generations.
			var kept []wsholder.StopFailure
			for _, failure := range failures {
				if !ignoreUnverifiedRemoteFailure(failure) {
					kept = append(kept, failure)
				}
			}
			failures = kept
		}
		result.AddDomainSurvivors(failures)
	}
	for id, g := range gens {
		h.mu.Lock()
		err, c, client := g.err, g.liveClientLocked(), g.clients[harnessRole]
		h.mu.Unlock()
		if err != nil || c == nil {
			if err == nil && g.record.Kind == "shard" && shardRetired(nil, g.record) {
				h.retireGeneration(id, g, client)
				delete(gens, id)
				continue
			}
			result.Remaining = append(result.Remaining, wsholder.StopFailure{Info: wsholder.Info{ID: id, PID: g.record.PID}, Error: "Go holder inventory is unavailable"})
		}
	}
	if len(result.Remaining) > 0 {
		return result, release
	}
	// Validate every generation before draining any of them. A failed preflight
	// must leave the entire collection accepting after fence release.
	for id, g := range gens {
		h.mu.Lock()
		c, client := g.liveClientLocked(), g.clients[harnessRole]
		h.mu.Unlock()
		ctx, cancel := h.callContext()
		_, err := h.finalGenerationInventory(ctx, g, c)
		if err != nil && g.record.Kind == "shard" && (c == nil || c.Err() != nil) && shardRetired(ctx, g.record) {
			cancel()
			h.retireGeneration(id, g, client)
			delete(gens, id)
			continue
		}
		cancel()
		if err != nil {
			result.Remaining = append(result.Remaining, wsholder.StopFailure{Info: wsholder.Info{ID: id, PID: g.record.PID}, Error: err.Error()})
		}
	}
	if len(result.Remaining) > 0 {
		return result, release
	}
	for id, g := range gens {
		h.mu.Lock()
		c, client := g.liveClientLocked(), g.clients[harnessRole]
		h.mu.Unlock()
		if c == nil {
			if g.record.Kind == "shard" && shardRetired(nil, g.record) {
				h.retireGeneration(id, g, client)
				continue
			}
			result.Remaining = append(result.Remaining, wsholder.StopFailure{Info: wsholder.Info{ID: id, PID: g.record.PID}, Error: "Go holder connection is unavailable"})
			continue
		}
		ctx, cancel := h.callContext()
		stopped, err := c.Shutdown(ctx, core.ShutdownOptions{})
		if err == nil && (!stopped.ShuttingDown || len(stopped.Remaining) > 0) {
			err = errors.New("Go holder shutdown is incomplete")
		}
		if err != nil && g.record.Kind == "shard" && c.Err() != nil && shardRetired(ctx, g.record) {
			cancel()
			h.retireGeneration(id, g, c)
			continue
		}
		cancel()
		if err != nil {
			result.Remaining = append(result.Remaining, wsholder.StopFailure{Info: wsholder.Info{ID: id, PID: g.record.PID}, Error: err.Error()})
			continue
		}
		h.retireGeneration(id, g, c)
	}
	return result, release
}

// stopReclaiming is Full Stop's per-child Stop: it makes at most one
// orphan-only reclaim attempt for a displaced child (known before Stop, or
// revealed by Stop's own detached refusal) and never waits on the reclaim
// backoff. A child a live foreign connection owns stays fenced and its Stop
// error is reported as a remaining survivor.
func (h *Hub) stopReclaiming(id string, e *entry) error {
	h.mu.Lock()
	displaced := e.displaced
	h.mu.Unlock()
	if displaced {
		ctx, cancel := h.callContext()
		_ = h.reclaim(ctx, e)
		cancel()
		return h.Stop(id)
	}
	err := h.Stop(id)
	var refused *core.Error
	if !errors.As(err, &refused) || refused.Code != "detached" {
		return err
	}
	h.mu.Lock()
	displaced = e.displaced
	h.mu.Unlock()
	if !displaced {
		return err
	}
	ctx, cancel := h.callContext()
	reclaimErr := h.reclaim(ctx, e)
	cancel()
	if reclaimErr != nil {
		return err
	}
	return h.Stop(id)
}

// Keep a shard's last client slot and undelivered or unpersisted exits
// reachable. The delivery worker or a List retry retires them after OnExit.
// Once retirement is proven, no remote Ack is needed for a durable exit.
func (h *Hub) forgetGenerationLocked(id string, g *generation) bool {
	if h.generations[id] != g {
		return false
	}
	delete(h.generations, id)
	delete(h.drainOnly, id)
	h.clearCoreGenerationVerifiedLocked(g)
	g.shard.cancelRetry()
	g.wakeReclaimLocked()
	wake := false
	for _, e := range h.entries {
		if e.generation != g {
			continue
		}
		if e.coreShard && !e.status.Acked {
			if !e.shardDurable && (e.exitSeen || e.status.State == "exited" ||
				(e.shardExitClient != nil && e.shardExitClient == e.clientLocked())) {
				continue
			}
			// Physical retirement can release a durable result without forging
			// an Ack for a result that legitimately expired.
		} else if g.record.Kind == "shard" && !e.status.Acked {
			if e.shardDurable {
				e.status.Acked = true
				e.persistErr = nil
			} else if e.exitSeen || (e.shardExitClient != nil && e.shardExitClient == e.clientLocked()) {
				continue
			}
		}
		if h.retireEntryLocked(e) {
			wake = true
		}
	}
	return wake
}

// retireGeneration drops an authoritatively shut-down generation and closes
// its client immediately so a follow-up Scan, List, or StopAllFenced never
// races remote socket teardown (EOF in finalInventory or a spurious reconnect).
func (h *Hub) retireGeneration(id string, g *generation, c *core.Client) {
	h.mu.Lock()
	wake := false
	var clients [roleCount]*core.Client
	if h.generations[id] == g && (g.clients[harnessRole] == c || g.clients[execRole] == c) {
		clients = g.clients
		// Keep shard client slots intact so deliver() can drain queued frames
		// (including OnExit and exitDelivered) after e.done closes, matching scanRecords.
		if g.record.Kind != "shard" && !g.coreShardCapable {
			g.clients = [roleCount]*core.Client{}
		}
		wake = h.forgetGenerationLocked(id, g)
	}
	h.mu.Unlock()
	if wake {
		h.requestRetirement()
	}
	for _, slot := range clients {
		if slot != nil {
			_ = slot.Close()
		}
	}
}

var (
	errInventoryLive     = errors.New("Go child remains live")
	errInventoryUnacked  = errors.New("Go child remains unacknowledged")
	errInventoryReserved = fmt.Errorf("%w: reservation remains", errInventoryLive)
)

// The legacy List path reports no pin set: parking diagnostics exist only for
// tenant-capable Cores.
func finalInventory(ctx context.Context, c *core.Client) (retirementPins, error) {
	if c == nil {
		return retirementPins{}, wsholder.ErrDetached
	}
	if tenantCapable(c) {
		return finalCoreShardInventory(ctx, c)
	}
	var unacked string
	for after := ""; ; {
		inv, err := c.List(ctx, core.ListOptions{After: after})
		if err != nil {
			return retirementPins{}, err
		}
		for _, st := range inv.Children {
			if st.State == "reserved" {
				continue
			}
			if st.State != "exited" {
				return retirementPins{}, fmt.Errorf("%w: %s", errInventoryLive, mappedKind(c.Endpoint().Kind, st.ChildID))
			}
			if !st.Acked && unacked == "" {
				unacked = mappedKind(c.Endpoint().Kind, st.ChildID)
			}
		}
		if inv.Next == "" {
			if unacked != "" {
				return retirementPins{}, fmt.Errorf("%w: %s", errInventoryUnacked, unacked)
			}
			return retirementPins{}, nil
		}
		after = inv.Next
	}
}

func (h *Hub) Client(id string) *wsholder.Client { return h.opts.Legacy.Client(id) }

func (h *Hub) RetainsExits() bool { return true }

// legacyError preserves protocol errors while giving id-addressed consumers the
// same transport-loss signal as Go children.
func legacyError(c *wsholder.Client, err error) error {
	if err != nil {
		select {
		case <-c.Done():
			return errors.Join(wsholder.ErrDetached, err)
		default:
		}
	}
	return err
}

func consumerError(id string, c *core.Client, err error) error {
	if err == nil || !IsPTYID(id) {
		return err
	}
	var protocol *core.Error
	if c == nil || c.Err() != nil || (errors.As(err, &protocol) &&
		(protocol.Code == "detached" || protocol.Code == "result_expired" || protocol.Code == "not_found" || protocol.Code == "closed" || protocol.Code == "disconnected")) {
		return errors.Join(wsholder.ErrDetached, err)
	}
	return err
}

func (h *Hub) Resize(id string, rows, cols int) error {
	if !isGoID(id) {
		c := h.opts.Legacy.Client(id)
		if c == nil {
			return wsholder.ErrDetached
		}
		return legacyError(c, c.Resize(rows, cols))
	}
	e, c, epoch, err := h.target(id)
	if err != nil {
		return err
	}
	ctx, cancel := h.callContext()
	defer cancel()
	err = h.withEpoch(e, c, epoch, func(current uint64) error { return c.Resize(ctx, e.raw, current, rows, cols) })
	return consumerError(id, c, err)
}

// replayPTY uses a fresh attachment to separate queued live frames from the
// requested range. The bounded delivery queue owns completion, not the reply
// reader: replay_done follows every replay record through the sinks.
func (h *Hub) replayPTY(id string, from uint64) error {
	e, _, _, err := h.target(id)
	if err != nil {
		return err
	}
	e.replayMu.Lock()
	defer e.replayMu.Unlock()
	_, c, _, err := h.target(id)
	if err != nil {
		return err
	}
	ctx, cancel := h.callContext()
	defer cancel()
	var r *replayBarrier
	e.transportMu.Lock()
	err = h.attachRPC(ctx, e, c, false, func() (uint64, bool, error) { return from, false, nil }, func(f core.Fence) {
		r = &replayBarrier{epoch: f.AttachmentEpoch, from: from, reset: true, done: make(chan struct{})}
		e.replay = r
	})
	e.transportMu.Unlock()
	if err != nil {
		return consumerError(id, c, err)
	}
	select {
	case <-r.done:
		return nil
	case <-c.Done():
		return wsholder.ErrDetached
	case <-e.done:
		return wsholder.ErrDetached
	case <-h.done:
		return wsholder.ErrDetached
	case <-ctx.Done():
		return ctx.Err()
	}
}

// ReplayRestored recovers a late-bound exec sink on a fresh attachment. Never
// call it from a sink or OnExit: the delivery worker owns its completion.
// No Hosted, Hub, transport or persistence mutex is held while waiting.
func (h *Hub) ReplayRestored(recoveryCtx context.Context, id string) error {
	e, c, _, err := h.target(id)
	if err != nil {
		return err
	}
	e.replayMu.Lock()
	defer e.replayMu.Unlock()
	ctx, cancel := h.callContext()
	defer cancel()
	// Hosted.Close may precede Hub.Close. Cancel both Attach and the fence
	// wait without waiting for the hub's ordinary RPC timeout.
	stopCancel := context.AfterFunc(recoveryCtx, cancel)
	defer stopCancel()
	if err := recoveryCtx.Err(); err != nil {
		return err
	}
	var r *replayBarrier
	e.transportMu.Lock()
	err = h.attachRPC(ctx, e, c, false, func() (uint64, bool, error) { return 0, false, nil }, func(f core.Fence) {
		r = &replayBarrier{epoch: f.AttachmentEpoch, reset: true, done: make(chan struct{})}
		e.recovery = r
	})
	e.transportMu.Unlock()
	if err != nil {
		return err
	}
	select {
	case <-r.done:
		return nil
	case <-c.Done():
		return wsholder.ErrDetached
	case <-e.workerDone:
		// A successful Ack retires the entry before completing recovery.
		select {
		case <-r.done:
			return nil
		default:
			return wsholder.ErrDetached
		}
	case <-h.done:
		return wsholder.ErrDetached
	case <-ctx.Done():
		return ctx.Err()
	}
}

// requestRetirement never waits for operation, scan or persistence locks.
func (h *Hub) requestRetirement() {
	select {
	case h.retireWake <- struct{}{}:
	default:
	}
	select {
	case h.shardRetireWake <- struct{}{}:
	default:
	}
}

func (h *Hub) retirementWorker(wake <-chan struct{}, shards bool) {
	defer h.wg.Done()
	for {
		select {
		case <-h.done:
			return
		case <-wake:
			h.retireNamespace(shards)
		}
	}
}

// retireOtherHashes synchronously settles both namespaces. Background
// retirement runs each independently so neither worker waits for the other.
func (h *Hub) retireOtherHashes() {
	h.retireNamespace(false)
	h.retireNamespace(true)
}

// Hold only the corresponding scan lock to prevent re-adoption during shutdown.
// Production scans/admissions begin only under StartDaemon's dashboard lock;
// the predecessor has closed its hub before releasing that lock. Other-hash
// generations receive no new reservations from this daemon. Drain-only
// (pre-cutover namespace) generations never receive reservations either, so
// they retire under the same final inventory regardless of their hash.
func (h *Hub) retireNamespace(shards bool) {
	if shards && h.opts.RequireCoreShards {
		// Production Core-required Hubs never discover or retire standalone
		// shard generations; Core tenant retirement runs in the Core namespace.
		return
	}
	var managers map[string]*core.Manager
	if shards {
		h.shardScanMu.Lock()
		defer h.shardScanMu.Unlock()
		managers = map[string]*core.Manager{"shard": h.shardDiscovery}
	} else {
		h.scanMu.Lock()
		defer h.scanMu.Unlock()
		managers = map[string]*core.Manager{"core": h.opts.Core, "pty": h.opts.PTY}
	}
	expected := map[string]string{}
	for kind, manager := range managers {
		if manager != nil {
			identity, err := manager.ExpectedExecutable()
			if err == nil {
				expected[kind] = identity.Hash
			}
		}
	}
	h.mu.Lock()
	if h.closed || h.stopping {
		h.mu.Unlock()
		return
	}
	candidates := map[string]*generation{}
	for id, g := range h.generations {
		if (g.record.Kind == "shard") != shards || (g.shard.revision != 0 && !g.shard.pending()) {
			continue
		}
		c := g.liveClientLocked()
		if c == nil || g.err != nil || c.Err() != nil {
			continue
		}
		ep := c.Endpoint()
		if ep.Kind != g.record.Kind || ep.BinaryHash != g.record.BinaryHash {
			continue
		}
		hash := expected[g.record.Kind]
		if h.drainOnly[id] || (hash != "" && ep.BinaryHash != hash) {
			candidates[id] = g
		}
	}
	h.mu.Unlock()
	for id, g := range candidates {
		h.mu.Lock()
		c := g.liveClientLocked()
		active := !h.closed && !h.stopping && !g.retiring && g.setupUsers == 0 && g.inflight == 0 && h.generations[id] == g && c != nil && g.err == nil
		shard := g.record.Kind == "shard"
		coreTenants := g.coreShardCapable
		tracked := shard || coreTenants
		if active && tracked {
			if g.shard.revision == 0 {
				g.shard.revision++
			}
			active = g.shard.pending()
		}
		revision := g.shard.revision
		if active {
			g.retiring = true
		}
		h.mu.Unlock()
		if !active {
			continue
		}
		ctx, cancel := h.callContext()
		pins, err := h.finalGenerationInventory(ctx, g, c)
		if coreTenants && ((errors.Is(err, errInventoryLive) && !errors.Is(err, errInventoryReserved)) ||
			errors.Is(err, errInventoryUnacked)) {
			// Children still pin this superseded Core: close admission on its
			// resident tenants so they skip IdleGrace once empty. Success keeps the
			// live/unacked disposition (the next child lifecycle change re-arms);
			// a failed attempt must keep retryShardLocked backoff rather than
			// cancelRetry, so it is reported as a distinct retryable error.
			if drainErr := h.drainSupersededCoreTenants(ctx, c); drainErr != nil {
				h.logf("superseded Core %s tenant drain failed: %v", id, drainErr)
				err = fmt.Errorf("%w: %w", errCoreShardTenantDrain, drainErr)
			}
		}
		if shard && !h.shardReadyForShutdown(ctx, g, c, revision, err) {
			cancel()
			continue
		}
		if coreTenants {
			if ready, _ := h.coreShardReadyForShutdown(g, c, revision, pins, err); !ready {
				cancel()
				continue
			}
		}
		if err == nil {
			stopped, shutdownErr := c.Shutdown(ctx, core.ShutdownOptions{})
			err = shutdownErr
			if err == nil && (!stopped.ShuttingDown || len(stopped.Remaining) != 0) {
				err = errors.New("Go holder shutdown is incomplete")
			}
		}
		if err != nil && shard && c.Err() != nil && h.shardRetiredOnDisk(ctx, g.record) {
			err = nil
		}
		cancel()
		if err == nil {
			h.retireGeneration(id, g, c)
		} else {
			h.mu.Lock()
			g.retiring = false
			if tracked && revision == g.shard.revision {
				h.retryShardLocked(g, c)
			}
			h.mu.Unlock()
		}
	}
}

func (h *Hub) shardRetiredOnDisk(ctx context.Context, record core.Record) bool {
	if h.shardDiscovery == nil {
		return false
	}
	return h.shardDiscovery.ShardRetired(ctx, record)
}

// SharedProcessPIDs reports known Go generation processes from the active
// census. These are infrastructure, never a child row's private sampling root.
// Retained uncertain generations stay excluded until a later complete census.
func (h *Hub) SharedProcessPIDs() []int {
	h.mu.Lock()
	defer h.mu.Unlock()
	seen := map[int]bool{}
	var pids []int
	for _, g := range h.generations {
		if pid := g.record.PID; pid > 0 && !seen[pid] {
			seen[pid] = true
			pids = append(pids, pid)
		}
	}
	for _, e := range h.entries {
		if e.generation == nil || e.status.Acked || e.status.State == "exited" {
			continue
		}
		if e.generation.record.Kind != "shard" && !e.coreShard {
			continue
		}
		if pid := e.status.PID; pid > 0 && !seen[pid] {
			seen[pid] = true
			pids = append(pids, pid)
		}
	}
	return pids
}
