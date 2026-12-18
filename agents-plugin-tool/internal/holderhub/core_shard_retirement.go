package holderhub

import (
	"context"
	"errors"
	"time"

	core "github.com/kang-sw/devenv/internal/wsholdergo"
)

// Physical Core retirement must wait for delivery/persistence even if the
// remote bounded result expired between inventory pages. Durable local exits
// can survive a failed Ack; only authenticated Ack or actual physical retirement
// settles them. A missing result alone never sets Acked.
func (h *Hub) coreShardReadyForShutdown(g *generation, c *core.Client, revision uint64, err error) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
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

// Serialize local cancellation with the entire Spawn admission, including
// validation and its reply. Stop never forgets a reservation while Spawn owns it.
func (h *Hub) cancelCoreShardReservation(e *entry) bool {
	e.transportMu.Lock()
	defer e.transportMu.Unlock()
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.entries[e.id] == e && e.status.State == "reserved" && !e.spawnAttempted {
		h.retireEntryLocked(e)
		h.dirtyShardLocked(e.generation)
		h.requestRetirement()
		return true
	}
	return false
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
