package holderhub

import (
	"context"
	"errors"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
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
