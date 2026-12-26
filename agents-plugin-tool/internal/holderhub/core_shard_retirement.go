package holderhub

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	core "github.com/kang-sw/devenv/internal/wsholdergo"
)

// Physical Core retirement must wait for delivery/persistence even if the
// remote bounded result expired between inventory pages. Durable local exits
// can survive a failed Ack; authenticated expiry releases local residency
// separately from consumption. A missing result alone never sets Acked.
//
// pins is the set the caller's final inventory already found. When the
// generation parks, the returned set adds the hub entries still pinning it and
// one diagnostic line is written per change of that set.
func (h *Hub) coreShardReadyForShutdown(g *generation, c *core.Client, revision uint64, pins retirementPins, err error) (bool, retirementPins) {
	var parked string
	// Registered before the unlock below so it runs after it: logf must not
	// run under Hub.mu.
	defer func() {
		if parked != "" {
			h.logf("%s", parked)
		}
	}()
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
			if e.pinsRetirementLocked(g) {
				pins.entries = append(pins.entries, e.id)
			} else if e.generation == g && e.coreShard && !e.status.Acked && e.status.State == "reserved" {
				// The final correlated inventory contains no reservations and
				// g.retiring prevents a waiting Spawn from entering admission.
				h.retireEntryLocked(e)
			}
		}
		if len(pins.entries) == 0 {
			return true, pins
		}
		// The inventory reported every child exited and acked, so these
		// entries are what remains unacknowledged.
		pins.unacked = max(pins.unacked, len(pins.entries))
		err = errInventoryUnacked
	}
	g.retiring = false
	if current {
		if (errors.Is(err, errInventoryLive) && !errors.Is(err, errInventoryReserved)) ||
			errors.Is(err, errInventoryUnacked) {
			g.shard.checked = revision
			g.shard.cancelRetry()
			if len(pins.entries) == 0 {
				// The inventory parked the generation: name the hub entries
				// that would pin it too, without retiring any.
				for _, e := range h.entries {
					if e.pinsRetirementLocked(g) {
						pins.entries = append(pins.entries, e.id)
					}
				}
			}
			slices.Sort(pins.children)
			slices.Sort(pins.entries)
			if signature := pins.signature(); signature != g.parkedPins {
				g.parkedPins = signature
				parked = fmt.Sprintf("superseded Core %s retirement parked: %s", g.record.ID, pins)
			}
		} else {
			h.retryShardLocked(g, c)
		}
	}
	return false, pins
}

// pinsRetirementLocked reports whether e is a child of g whose result is
// neither acknowledged nor durable, so g cannot retire yet. A reservation is
// not one: retirement decides it separately. The caller holds Hub.mu.
func (e *entry) pinsRetirementLocked(g *generation) bool {
	return e.generation == g && e.coreShard && !e.status.Acked && e.status.State != "reserved" && !e.shardDurable
}

// maxLoggedPins bounds the IDs of each kind written in one parking line.
const maxLoggedPins = 16

// retirementPins is what keeps a superseded Core generation from retiring:
// inventory counts, the pinning remote child IDs and the pinning hub entry IDs.
type retirementPins struct {
	live, unacked     int
	children, entries []string
}

// signature covers every ID, so a change beyond the logged prefix still counts.
func (p retirementPins) signature() string {
	return fmt.Sprintf("%d %d %q %q", p.live, p.unacked, p.children, p.entries)
}

func (p retirementPins) String() string {
	bounded := func(ids []string) string {
		if len(ids) <= maxLoggedPins {
			return strings.Join(ids, ",")
		}
		return fmt.Sprintf("%s,+%d more", strings.Join(ids[:maxLoggedPins], ","), len(ids)-maxLoggedPins)
	}
	return fmt.Sprintf("live=%d unacked=%d pins=[children(%d)=%s entries(%d)=%s]",
		p.live, p.unacked, len(p.children), bounded(p.children), len(p.entries), bounded(p.entries))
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

// finalCoreShardInventory classifies by the first child that is not exited (a
// reservation or a live child) and otherwise by any unacked child, while the
// pin set covers the whole inventory.
func finalCoreShardInventory(ctx context.Context, c *core.Client) (retirementPins, error) {
	var pins retirementPins
	inv, _, err := correlatedCoreInventory(ctx, c)
	if err != nil {
		return pins, coreShardInventoryError(err)
	}
	var pinned error
	for _, st := range inv.Children {
		if st.State != "exited" {
			pins.live++
			if pinned == nil {
				if st.State == "reserved" {
					pinned = errInventoryReserved
				} else {
					pinned = errInventoryLive
				}
			}
		} else if !st.Acked {
			pins.unacked++
		} else {
			continue
		}
		pins.children = append(pins.children, st.ChildID)
	}
	if pinned == nil && pins.unacked > 0 {
		pinned = errInventoryUnacked
	}
	return pins, pinned
}

// A known tenant-capable generation cannot fall back to legacy retirement if a
// replacement connection loses the capability. Legacy generations keep v1 List.
func (h *Hub) finalGenerationInventory(ctx context.Context, g *generation, c *core.Client) (retirementPins, error) {
	h.mu.Lock()
	required := g.coreShardCapable
	h.mu.Unlock()
	if required && !tenantCapable(c) {
		return retirementPins{}, errCoreShardInventory
	}
	return finalInventory(ctx, c)
}
