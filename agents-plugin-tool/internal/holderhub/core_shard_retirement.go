package holderhub

import (
	"context"
	"errors"
	"time"

	core "github.com/kang-sw/devenv/internal/wsholdergo"
)

// Physical Core retirement must wait for delivery/persistence even if the
// remote bounded result expired between inventory pages. Durable local exits
// can survive a failed Ack; authenticated expiry releases local residency
// separately from consumption. A missing result alone never sets Acked.
func (h *Hub) coreShardReadyForShutdown(g *generation, c *core.Client, revision uint64, err error) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	// current requires g.inflight == 0. A pendingSpawn reservation holds a
	// transferred inflight pin, so no entry retired in this loop can ever
	// release such a pin (retireEntryLocked always reports no drain here)
	// and no post-unlock retirement signal is owed from this path.
	current := !h.closed && !h.stopping && h.generations[g.record.ID] == g &&
		g.liveClientLocked() == c && g.shard.revision == revision && g.setupUsers == 0 && g.inflight == 0
	if current && err == nil {
		for _, e := range h.entries {
			if e.generation != g || !e.coreShard || e.status.Acked {
				continue
			}
			if e.status.State == "reserved" {
				// The final correlated inventory contains no reservations and
				// g.retiring prevents a waiting Spawn from entering admission.
				h.retireEntryLocked(e)
			} else if !e.shardDurable {
				err = errInventoryUnacked
				break
			}
		}
		if err == nil {
			return true
		}
	}
	g.retiring = false
	if current {
		if (errors.Is(err, errInventoryLive) && !errors.Is(err, errInventoryReserved)) ||
			errors.Is(err, errInventoryUnacked) {
			g.shard.checked = revision
			g.shard.cancelRetry()
		} else {
			h.retryShardLocked(g, c)
		}
	}
	return false
}

// The caller holds mu after an Ack RPC for this exact raw ID. Only an
// authenticated terminal refusal from the current physical owner proves expiry;
// transport failures and inventory omissions cannot establish this outcome.
func (h *Hub) expireCoreShardExitLocked(e *entry, c *core.Client, err error) bool {
	var wire *core.Error
	if !e.coreShard || !e.shardDurable || !e.exitSeen || e.status.Acked ||
		h.entries[e.id] != e || h.rawIDs[e.raw] != e.id ||
		h.generations[e.generation.record.ID] != e.generation ||
		e.clientLocked() != c || c == nil || c.Err() != nil ||
		c.Endpoint().ID != e.generation.record.ID || !tenantCapable(c) ||
		!errors.As(err, &wire) || (wire.Code != "result_expired" && wire.Code != "not_found") ||
		(wire.ChildID != "" && wire.ChildID != e.raw) {
		return false
	}
	e.coreShardExpired = true
	h.retireEntryLocked(e)
	return true
}

// Both callers hold mu. Timers only start joined work after rechecking the
// entry identity; Close cancels the bounded one-timer-per-failing-exit set.
func (h *Hub) cancelCoreShardRetryLocked(e *entry) {
	if e.coreShardRetry != nil {
		e.coreShardRetry.Stop()
		e.coreShardRetry = nil
	}
	e.coreShardBackoff = 0
}

func (h *Hub) retryCoreShardExitLocked(e *entry) {
	if !e.coreShard || h.closed || h.entries[e.id] != e || e.status.Acked || e.coreShardRetry != nil {
		return
	}
	e.coreShardBackoff = min(max(2*e.coreShardBackoff, 250*time.Millisecond), 30*time.Second)
	var timer *time.Timer
	timer = time.AfterFunc(e.coreShardBackoff, func() {
		h.mu.Lock()
		if h.closed || h.entries[e.id] != e || e.coreShardRetry != timer {
			h.mu.Unlock()
			return
		}
		e.coreShardRetry = nil
		h.wg.Add(1)
		h.mu.Unlock()
		defer h.wg.Done()
		_ = h.persistExit(e)
	})
	e.coreShardRetry = timer
}

// cancelReservedReservation locally cancels a never-attempted reservation
// (Core tenant, native or PTY) under transportMu -> Hub.mu, serialized with
// the entire Spawn admission: Spawn holds transportMu across validation and
// its reply, so acquiring it here waits out any in-progress Spawn, after
// which state, attempt flag and entry identity are rechecked authoritatively.
// A merely peeked snapshot never suffices, because Spawn may start between
// the peek and the lock. Only a reserved entry is worth locking transportMu
// for; other entries (running/exited) skip the wait entirely. The peek never
// holds Hub.mu while waiting on transportMu, so a Spawn finishing its RPC
// can still take Hub.mu to record its status. An attempted reservation is
// never cancelled here: its remote outcome may be ambiguous, and only the
// Stop RPC (or census) can prove it. waited reports that transportMu was
// locked, i.e. an in-progress Spawn may have changed the entry's client or
// epoch since the caller snapshotted them and the caller must recheck.
// The caller must not hold Hub.mu; retirement is signalled only after both
// locks are released, and transportMu is never held into any RPC.
func (h *Hub) cancelReservedReservation(e *entry) (cancelled bool, waited bool) {
	h.mu.Lock()
	reserved := h.entries[e.id] == e && e.status.State == "reserved"
	h.mu.Unlock()
	if !reserved {
		return false, false
	}
	e.transportMu.Lock()
	h.mu.Lock()
	cancelled = h.entries[e.id] == e && e.status.State == "reserved" && !e.spawnAttempted
	wake := false
	if cancelled {
		wake = h.retireEntryLocked(e)
		if e.coreShard {
			h.dirtyShardLocked(e.generation)
		}
	}
	h.mu.Unlock()
	e.transportMu.Unlock()
	// Core tenant cancellation always dirties its shard revision; a native
	// cancellation signals only when releasing the transferred pin drained
	// the generation.
	if cancelled && (e.coreShard || wake) {
		h.requestRetirement()
	}
	return cancelled, true
}

func finalCoreShardInventory(ctx context.Context, c *core.Client) error {
	inv, _, err := correlatedCoreInventory(ctx, c)
	if err != nil {
		return coreShardInventoryError(err)
	}
	var unacked bool
	for _, st := range inv.Children {
		if st.State == "reserved" {
			return errInventoryReserved
		}
		if st.State != "exited" {
			return errInventoryLive
		}
		unacked = unacked || !st.Acked
	}
	if unacked {
		return errInventoryUnacked
	}
	return nil
}

// A known tenant-capable generation cannot fall back to legacy retirement if a
// replacement connection loses the capability. Legacy generations keep v1 List.
func (h *Hub) finalGenerationInventory(ctx context.Context, g *generation, c *core.Client) error {
	h.mu.Lock()
	required := g.coreShardCapable
	h.mu.Unlock()
	if required && !tenantCapable(c) {
		return errCoreShardInventory
	}
	return finalInventory(ctx, c)
}
