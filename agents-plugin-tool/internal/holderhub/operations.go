package holderhub

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

func (h *Hub) target(id string) (*entry, *core.Client, uint64, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.entries[id]
	if e == nil {
		if IsPTYID(id) {
			return nil, nil, 0, wsholder.ErrDetached
		}
		if h.incompleteForLocked(id) {
			return nil, nil, 0, wsholder.ErrUnknownHolderIncomplete
		}
		return nil, nil, 0, wsholder.ErrUnknownHolder
	}
	c := e.clientLocked()
	if c == nil || c.Err() != nil {
		return nil, nil, 0, wsholder.ErrDetached
	}
	return e, c, e.status.AttachmentEpoch, nil
}

// stopTarget keeps Stop's inventory contract separate from consumer detachment.
func (h *Hub) stopTarget(id string) (*entry, *core.Client, uint64, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.entries[id]
	if e == nil {
		if h.incompleteForLocked(id) {
			return nil, nil, 0, wsholder.ErrUnknownHolderIncomplete
		}
		return nil, nil, 0, wsholder.ErrUnknownHolder
	}
	c := e.clientLocked()
	if c == nil || c.Err() != nil {
		// Keep the exact entry (with its epoch) alongside the error so
		// Stop can still cancel a never-attempted reservation locally;
		// callers that only RPC must keep treating err as fatal.
		return e, nil, e.status.AttachmentEpoch, wsholder.ErrDetached
	}
	return e, c, e.status.AttachmentEpoch, nil
}

// Only the current, complete inventory can establish that a PTY result is gone.
// A refusal from an old connection must not retire a rediscovered child.
func (h *Hub) stopError(id string, e *entry, c *core.Client, err error) error {
	var protocol *core.Error
	protocolErr := errors.As(err, &protocol)
	if IsPTYID(id) && protocolErr &&
		(protocol.Code == "not_found" || protocol.Code == "result_expired") {
		h.mu.Lock()
		if h.incomplete || e.clientLocked() != c || c.Err() != nil || (h.entries[id] != nil && h.entries[id] != e) {
			h.mu.Unlock()
			return wsholder.ErrUnknownHolderIncomplete
		}
		wake := h.retireEntryLocked(e)
		h.mu.Unlock()
		if wake {
			h.requestRetirement()
		}
		return wsholder.ErrUnknownHolder
	}
	// An authenticated terminal refusal from the current physical owner proves
	// that an unadmitted Core tenant reservation expired. Concurrent delivery
	// can advance state/Ack, so classify and validate the entry under the lock.
	h.mu.Lock()
	tenantReservation := e.coreShard && e.status.State == "reserved" && !e.status.Acked &&
		protocolErr && (protocol.Code == "result_expired" || protocol.Code == "not_found") &&
		(protocol.ChildID == "" || protocol.ChildID == e.raw)
	if !tenantReservation {
		h.mu.Unlock()
		return consumerError(id, c, err)
	}
	current := h.entries[id] == e && h.rawIDs[e.raw] == id &&
		e.generation != nil && h.generations[e.generation.record.ID] == e.generation &&
		e.clientLocked() == c && c != nil && c.Err() == nil &&
		c.Endpoint().ID == e.generation.record.ID && tenantCapable(c)
	if !current {
		h.mu.Unlock()
		return consumerError(id, c, err)
	}
	h.retireEntryLocked(e)
	h.dirtyShardLocked(e.generation)
	h.mu.Unlock()
	// One post-unlock signal covers both the dirty revision and any drained wake.
	h.requestRetirement()
	return nil
}

// withEpoch runs op with the child's attachment epoch, once more when Core
// refused it before admission because this hub itself attached the child again
// on the same connection (resync, a reconnect census) after the epoch was read.
// An epoch taken over by any other attachment still fails, and that refusal
// marks the entry displaced (noteDetachRefusalLocked).
func (h *Hub) withEpoch(e *entry, c *core.Client, epoch uint64, op func(uint64) error) error {
	err := op(epoch)
	if !isDetachedRefusal(err) {
		return err
	}
	// An attach in flight holds transportMu until its new epoch is recorded.
	e.transportMu.Lock()
	h.mu.Lock()
	newly := h.settleDetachLocked(e)
	current := e.status.AttachmentEpoch
	ours := e.clientLocked() == c && e.attachedClient == c
	retry := ours && current > epoch
	if !retry && h.noteDetachRefusalLocked(e, c, epoch) {
		newly = true
	}
	h.mu.Unlock()
	e.transportMu.Unlock()
	if newly {
		h.logDisplaced(e)
	}
	if !retry {
		return err
	}
	err = op(current)
	if isDetachedRefusal(err) {
		e.transportMu.Lock()
		h.mu.Lock()
		newly = h.noteDetachRefusalLocked(e, c, current)
		h.mu.Unlock()
		e.transportMu.Unlock()
		if newly {
			h.logDisplaced(e)
		}
	}
	return err
}
func (h *Hub) Input(id string, data []byte, eof bool) error {
	if !isGoID(id) {
		c := h.opts.Legacy.Client(id)
		if c == nil {
			return wsholder.ErrDetached
		}
		return legacyError(c, c.Input(data, eof))
	}
	e, c, epoch, err := h.target(id)
	if err != nil {
		return err
	}
	ctx, cancel := h.callContext()
	defer cancel()
	write := func(chunk []byte, eof bool) error {
		return h.withEpoch(e, c, epoch, func(current uint64) error {
			epoch = current
			_, err := c.Stdin(ctx, e.raw, current, chunk, eof)
			return consumerError(id, c, err)
		})
	}
	// Legacy accepts large writes; Core caps each accepted input operation.
	for len(data) > core.MaxInputBytes {
		if err = write(data[:core.MaxInputBytes], false); err != nil {
			return err
		}
		data = data[core.MaxInputBytes:]
	}
	return write(data, eof)
}
func (h *Hub) Status(id string) (wsholder.AttachInfo, error) {
	if !isGoID(id) {
		c := h.opts.Legacy.Client(id)
		if c == nil {
			return wsholder.AttachInfo{}, wsholder.ErrDetached
		}
		st, err := c.Status()
		return st, legacyError(c, err)
	}
	e, c, epoch, err := h.target(id)
	if err != nil {
		return wsholder.AttachInfo{}, err
	}
	ctx, cancel := h.callContext()
	defer cancel()
	st, err := c.Status(ctx, e.raw)
	if err != nil {
		return wsholder.AttachInfo{}, consumerError(id, c, err)
	}
	h.mu.Lock()
	e.updateStatusLocked(st)
	st = e.status
	h.mu.Unlock()
	return wsholder.AttachInfo{Protocol: 1, Child: childStatus(st), FirstSeq: st.FirstSeq, NextSeq: st.NextSeq, Audit: st.Audit, Conn: epoch}, nil
}
func (h *Hub) Replay(id string) error { return h.ReplayFrom(id, 0) }

func (h *Hub) ReplayFrom(id string, from uint64) error {
	if IsPTYID(id) {
		return h.replayPTY(id, from)
	}
	return h.replayCore(id, from)
}

func (h *Hub) replayCore(id string, from uint64) error {
	if !isGoID(id) {
		c := h.opts.Legacy.Client(id)
		if c == nil {
			return wsholder.ErrDetached
		}
		_, _, err := c.Replay(from)
		return legacyError(c, err)
	}
	e, c, _, err := h.target(id)
	if err != nil {
		return err
	}
	ctx, cancel := h.callContext()
	defer cancel()
	// Serialize with attach/resync on transportMu and record a fence-bounded
	// replay barrier:
	// - When the child is overflowed (or awaiting resync), frames on the old
	//   epoch would be dropped by enqueueLocked, so arming e.replay with
	//   epoch=0 lets resync reattach from the requested sequence on a fresh
	//   epoch and bind the barrier to that attach's (epoch, fence).
	// - When needsReattach is set (e.g. after a failed resync), or the entry
	//   is displaced (orphan-only, via attachRPC), reattach immediately from
	//   the requested sequence and bind to its (epoch, fence).
	// - Otherwise keep the existing attachment and call Replay on it; bind the
	//   barrier to the returned (epoch, fence) so queued pre-replay records
	//   keep their order, rewind happens on the matching epoch, and the
	//   matching replay_done fence clears the barrier even for empty/forward
	//   or server-coalesced replays.
	e.transportMu.Lock()
	defer e.transportMu.Unlock()
	h.mu.Lock()
	if e.clientLocked() != c || c.Err() != nil {
		h.mu.Unlock()
		return wsholder.ErrDetached
	}
	if h.settleDetachLocked(e) {
		defer h.logDisplaced(e)
	}
	epoch := e.status.AttachmentEpoch
	needsReattach := e.needsReattach || e.displaced
	overflowed := (e.overflowClient == c && epoch <= e.overflowEpoch) || e.resyncPending
	if overflowed && !needsReattach {
		if e.replay == nil || !e.replay.reset {
			e.replay = &replayBarrier{from: from, reset: true}
		} else {
			e.replay.epoch = 0
			e.replay.fence = 0
			e.replay.order = 0
			if from < e.replay.from {
				e.replay.from = from
			}
		}
		h.mu.Unlock()
		return nil
	}
	if needsReattach {
		h.mu.Unlock()
		return h.replayReattach(ctx, e, c, from)
	}
	h.mu.Unlock()
	f, err := c.Replay(ctx, e.raw, epoch, from)
	if err != nil {
		if !isDetachedRefusal(err) {
			return err
		}
		// A foreign steal whose detached frame is not delivered yet: the
		// refusal displaces the entry, which then reattaches orphan-only once.
		h.mu.Lock()
		newly := h.noteDetachRefusalLocked(e, c, epoch)
		displaced := e.displaced
		h.mu.Unlock()
		if newly {
			h.logDisplaced(e)
		}
		if !newly || !displaced {
			return err
		}
		return h.replayReattach(ctx, e, c, from)
	}
	h.mu.Lock()
	if e.clientLocked() == c {
		if (e.overflowClient == c && f.AttachmentEpoch <= e.overflowEpoch) || e.resyncPending {
			e.replay = &replayBarrier{from: from, reset: true}
		} else {
			e.replay = &replayBarrier{epoch: f.AttachmentEpoch, from: from, fence: f.NextSeq, order: f.ReplyOrder, reset: true}
		}
	}
	h.mu.Unlock()
	return nil
}

// replayReattach attaches again from the requested sequence (orphan-only when
// displaced) and binds a fresh replay barrier to it. The caller holds
// e.transportMu.
func (h *Hub) replayReattach(ctx context.Context, e *entry, c *core.Client, from uint64) error {
	replayFrom := from
	return h.attachRPC(ctx, e, c, false, func() (uint64, bool, error) {
		if e.replay != nil && e.replay.reset && e.replay.from < replayFrom {
			replayFrom = e.replay.from
		}
		return replayFrom, false, nil
	}, func(f core.Fence) {
		if e.clientLocked() != c {
			return
		}
		if (e.overflowClient == c && f.AttachmentEpoch <= e.overflowEpoch) || e.resyncPending {
			e.replay = &replayBarrier{from: replayFrom, reset: true}
		} else {
			e.replay = &replayBarrier{epoch: f.AttachmentEpoch, from: replayFrom, fence: f.NextSeq, order: f.ReplyOrder, reset: true}
		}
	})
}
func (h *Hub) AuditAttach(id string) (wsholder.Event, bool) {
	if !isGoID(id) {
		return h.opts.Legacy.AuditAttach(id)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.entries[id]
	if e == nil || e.status.Audit == 0 || e.status.AttachmentEpoch == 0 || e.needsReattach {
		return wsholder.Event{}, false
	}
	return wsholder.Event{Event: wsholder.EventAuditAttached, Next: e.status.NextSeq, Conn: e.status.AttachmentEpoch}, true
}
func (h *Hub) CaptureNote(id, text string) (bool, error) {
	if !isGoID(id) {
		c := h.opts.Legacy.Client(id)
		if c == nil {
			return false, wsholder.ErrDetached
		}
		captured, err := c.CaptureNote(text)
		return captured, legacyError(c, err)
	}
	e, c, _, err := h.target(id)
	if err != nil {
		return false, err
	}
	ctx, cancel := h.callContext()
	defer cancel()
	captured, err := c.CaptureNote(ctx, e.raw, text)
	return captured, consumerError(id, c, err)
}
func (h *Hub) Stop(id string) error {
	if !isGoID(id) {
		return h.opts.Legacy.Stop(id)
	}
	e, c, epoch, err := h.stopTarget(id)
	if err != nil {
		// A never-spawned reservation can be cancelled locally even when
		// its client is disconnected; no remote Stop is needed before
		// expiry. Operate only on the exact entry stopTarget captured:
		// the helper rechecks identity under transportMu -> Hub.mu, so an
		// unrelated replacement under the same ID is never cancelled, and
		// no fresh entries lookup is made after the error.
		if e != nil {
			if cancelled, _ := h.cancelReservedReservation(e); cancelled {
				return nil
			}
		}
		return err
	}
	if IsPTYID(id) {
		// A previously delivered exit does not prove a current replay drained.
		e.replayMu.Lock()
		defer e.replayMu.Unlock()
	}
	cancelled, waited := h.cancelReservedReservation(e)
	if cancelled {
		return nil
	}
	if waited {
		// The cancellation wait on transportMu may have spanned a whole
		// Spawn admission, which can replace the client/epoch snapshot
		// (or retire the entry on a definitive pre-admission refusal).
		// Recheck the exact entry before the RPC; never act on a stale
		// snapshot or on an unrelated replacement. transportMu itself is
		// not held into the RPC below.
		h.mu.Lock()
		if h.entries[id] != e {
			incomplete := h.incompleteForLocked(id)
			h.mu.Unlock()
			if incomplete {
				return wsholder.ErrUnknownHolderIncomplete
			}
			return wsholder.ErrUnknownHolder
		}
		nc := e.clientLocked()
		if nc == nil || nc.Err() != nil {
			h.mu.Unlock()
			return wsholder.ErrDetached
		}
		c, epoch = nc, e.status.AttachmentEpoch
		h.mu.Unlock()
	}
	// An attempted (possibly admitted) reservation reaches the Stop RPC
	// exactly like a Core tenant one: only an authenticated refusal or
	// census may retire it, never a local forget.
	ctx, cancel := h.callContext()
	defer cancel()
	if err = h.withEpoch(e, c, epoch, func(current uint64) error { return c.Stop(ctx, e.raw, current) }); err != nil {
		return h.stopError(id, e, c, err)
	}
	select {
	case <-e.exitDelivered:
	case <-ctx.Done():
		return ctx.Err()
	case <-h.done:
		return wsholder.ErrDetached
	}
	return h.stopError(id, e, c, h.persistExit(e))
}

// StopShardSession is optional on a ShardHost. Nil proves disposal of the
// owned exact child, exit delivery to sinks, and persistence, as in Stop.
// Only ErrShardCloseExpired permits the runner's graceful shard drain fallback;
// unknown, reserved, detached, old-peer and other failures remain unconfirmed.
// This opt-in path never falls back to legacy Stop or releases reservations.
func (h *Hub) StopShardSession(id string) error {
	if !IsShardID(id) {
		return errors.New("holder is not a shard session")
	}
	e, c, epoch, err := h.stopTarget(id)
	if err != nil {
		return err
	}
	h.mu.Lock()
	standalone := !h.opts.RequireCoreShards && !e.coreShard && e.generation.record.Kind == "shard"
	tenant := e.coreShard && e.generation.coreShardCapable && tenantCapable(c)
	owned := e.status.State == "running" && epoch != 0 && e.ownedEpoch == epoch &&
		e.attachedClient == c && !e.displaced && !e.needsReattach && !e.status.Acked
	h.mu.Unlock()
	if !standalone && !tenant {
		return errors.New("holder is not a virtual shard")
	}
	if !owned {
		return errors.New("shard session has no owned process")
	}
	ctx, cancel := h.callContext()
	defer cancel()
	err = h.withEpoch(e, c, epoch, func(current uint64) error { return c.StopShardSession(ctx, e.raw, current) })
	if err != nil {
		var protocol *core.Error
		if errors.As(err, &protocol) && protocol.Code == "shard_close_expired" {
			return wsholder.ErrShardCloseExpired
		}
		// Ordinary stopError can retire an expired Core reservation.
		// A scoped refusal never proves disposal or releases capacity.
		return err
	}
	select {
	case <-e.exitDelivered:
	case <-ctx.Done():
		return ctx.Err()
	case <-h.done:
		return wsholder.ErrDetached
	}
	return h.persistExit(e)
}

func (h *Hub) RequestStop(id string) error {
	if !isGoID(id) {
		c := h.opts.Legacy.Client(id)
		if c == nil {
			return wsholder.ErrDetached
		}
		return legacyError(c, c.Stop())
	}
	e, c, epoch, err := h.target(id)
	if err != nil {
		return err
	}
	ctx, cancel := h.callContext()
	defer cancel()
	return consumerError(id, c, h.withEpoch(e, c, epoch, func(current uint64) error { return c.RequestStop(ctx, e.raw, current) }))
}
func (h *Hub) infoLocked(id string, e *entry) wsholder.Info {
	st := e.status
	child := childStatus(st)
	started, _ := time.Parse(time.RFC3339Nano, st.StartedAt)
	pid := st.PID
	if st.State == "exited" {
		pid = 0
	}
	attached := e.clientLocked() != nil && e.clientLocked().Err() == nil && st.AttachmentEpoch != 0 && !e.needsReattach
	return wsholder.Info{ID: id, PID: pid, Attached: attached, Protocol: 1, StartedAt: started.UnixMilli(), RestartSafe: e.generation.record.IsRestartSafe(), Session: st.Session, Child: &child}
}
func (h *Hub) Snapshot() wsholder.Listing { return h.list(false, nil) }
func (h *Hub) List() wsholder.Listing     { return h.list(true, nil) }

// ListForStartup scopes both absence proofs and durable-exit retries. A
// stalled shard Ack must not hold up recovery of an unrelated Core child.
func (h *Hub) ListForStartup(shards bool) wsholder.Listing {
	return h.list(true, &shards)
}

func (h *Hub) list(retryExits bool, shards *bool) wsholder.Listing {
	var result wsholder.Listing
	if shards == nil || !*shards {
		result = h.opts.Legacy.List()
	}
	h.mu.Lock()
	if shards == nil || !*shards {
		result.Incomplete = result.Incomplete || h.incomplete
	}
	if shards == nil || *shards {
		result.Incomplete = result.Incomplete || h.shardScanning || h.shardIncomplete ||
			(h.coreShards && h.coreInventoryIncompleteLocked())
	}
	var retry []*entry
	for id, e := range h.entries {
		if e.status.Acked || (shards != nil && *shards != (e.generation.record.Kind == "shard" || e.coreShard)) {
			continue
		}
		result.Holders = append(result.Holders, h.infoLocked(id, e))
		// Slot failures leave unaffected entries attached, but the census is not
		// complete until every retained child can be reached again.
		c := e.clientLocked()
		result.Incomplete = result.Incomplete || e.needsReattach || c == nil || c.Err() != nil
		if retryExits && e.generation.record.Kind != "pty" && e.exitSeen && e.persistErr != nil {
			retry = append(retry, e)
		}
	}
	for id, g := range h.generations {
		if g.err != nil && (shards == nil || (*shards == (g.record.Kind == "shard") || (*shards && g.coreShardCapable))) {
			result.Incomplete = true
			result.Holders = append(result.Holders, wsholder.Info{ID: id, PID: g.record.PID, RestartSafe: g.record.IsRestartSafe()})
		}
	}
	h.mu.Unlock()
	// A listing retries failed durable writes, without rescanning discovery.
	for _, e := range retry {
		_ = h.persistExit(e)
	}
	return result
}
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
		err := h.finalGenerationInventory(ctx, g, c)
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

func finalInventory(ctx context.Context, c *core.Client) error {
	if c == nil {
		return wsholder.ErrDetached
	}
	if tenantCapable(c) {
		return finalCoreShardInventory(ctx, c)
	}
	var unacked string
	for after := ""; ; {
		inv, err := c.List(ctx, core.ListOptions{After: after})
		if err != nil {
			return err
		}
		for _, st := range inv.Children {
			if st.State == "reserved" {
				continue
			}
			if st.State != "exited" {
				return fmt.Errorf("%w: %s", errInventoryLive, mappedKind(c.Endpoint().Kind, st.ChildID))
			}
			if !st.Acked && unacked == "" {
				unacked = mappedKind(c.Endpoint().Kind, st.ChildID)
			}
		}
		if inv.Next == "" {
			if unacked != "" {
				return fmt.Errorf("%w: %s", errInventoryUnacked, unacked)
			}
			return nil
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
		err := h.finalGenerationInventory(ctx, g, c)
		if shard && !h.shardReadyForShutdown(ctx, g, c, revision, err) {
			cancel()
			continue
		}
		if coreTenants && !h.coreShardReadyForShutdown(g, c, revision, err) {
			cancel()
			continue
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
