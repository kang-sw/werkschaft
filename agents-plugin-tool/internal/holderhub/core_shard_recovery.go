package holderhub

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	core "github.com/kang-sw/devenv/internal/wsholdergo"
)

// Bounds match Core live/terminal limits and the tenant registry residency and
// lifetime caps. Churn beyond one complete working set is uncertainty.
const (
	maxCoreShardCensusTenants  = 128 * 8
	maxCoreShardCensusChildren = 2*4096 + maxCoreShardCensusTenants*core.DefaultShardLifetime
)

var errCoreShardInventory = errors.New("Core tenant inventory is incomplete")

func tenantCapable(c *core.Client) bool {
	return c != nil && (c.Endpoint().Kind == "" || c.Endpoint().Kind == "core") &&
		c.Supports(core.FeatureMultiTenantShards)
}

// Both inventories are authenticated, position-paginated views, not snapshots.
// Collect every page before publishing any membership. A racing lifecycle change
// is uncertainty and can be retried; it is never permission to invent a gc- ID.
func correlatedCoreInventory(ctx context.Context, c *core.Client) (core.Inventory, map[string]bool, error) {
	result := core.Inventory{}
	listed := make(map[string]core.Status)
	for after := ""; ; {
		page, err := c.List(ctx, core.ListOptions{After: after})
		if err != nil {
			return result, nil, err
		}
		if page.Children == nil {
			return result, nil, errCoreShardInventory
		}
		if result.State != "" && result.State != page.State {
			return result, nil, errCoreShardInventory
		}
		result.State = page.State
		if len(page.Children) == 0 {
			if page.Next != "" || after != "" {
				return result, nil, errCoreShardInventory
			}
			break
		}
		last := after
		for _, st := range page.Children {
			if st.ChildID <= last || len(listed) >= maxCoreShardCensusChildren {
				return result, nil, errCoreShardInventory
			}
			last = st.ChildID
			listed[st.ChildID] = st
			result.Children = append(result.Children, st)
		}
		if page.Next == "" {
			break
		}
		if page.Next != last || last == after {
			return result, nil, errCoreShardInventory
		}
		after = page.Next
	}

	members := make(map[string]bool)
	metadata := make(map[string]core.ShardTenant)
	for after := ""; ; {
		page, err := c.ShardInventory(ctx, core.ShardInventoryOptions{ListOptions: core.ListOptions{After: after}})
		if err != nil {
			return result, nil, err
		}
		if page.State != result.State || (after != "" && len(page.Tenants) == 0) {
			return result, nil, errCoreShardInventory
		}
		for _, tenant := range page.Tenants {
			if old, ok := metadata[tenant.TenantID]; ok &&
				(old.Key != tenant.Key || old.State != tenant.State || len(old.Children) == 0 || len(tenant.Children) == 0) {
				return result, nil, errCoreShardInventory
			}
			// Keep only metadata and the empty/nonempty distinction between pages.
			meta := tenant
			meta.Children = nil
			if len(tenant.Children) != 0 {
				meta.Children = []core.Status{{}}
			}
			metadata[tenant.TenantID] = meta
			if len(metadata) > maxCoreShardCensusTenants {
				return result, nil, errCoreShardInventory
			}
			for _, st := range tenant.Children {
				ordinary, ok := listed[st.ChildID]
				if !ok || members[st.ChildID] || !sameCoreShardStatus(ordinary, st) ||
					!allocatedChild(tenant.TenantID, st.ChildID) || allocatedChild(c.Endpoint().ID, st.ChildID) {
					return result, nil, errCoreShardInventory
				}
				members[st.ChildID] = true
			}
		}
		if page.Next == "" {
			break
		}
		if page.Next <= after {
			return result, nil, errCoreShardInventory
		}
		after = page.Next
	}
	for raw := range listed {
		if !members[raw] && !allocatedChild(c.Endpoint().ID, raw) {
			return result, nil, errCoreShardInventory
		}
	}
	return result, members, nil
}

func allocatedChild(owner, raw string) bool {
	prefix := owner + ":"
	if owner == "" || !strings.HasPrefix(raw, prefix) {
		return false
	}
	allocation := strings.TrimPrefix(raw, prefix)
	n, err := strconv.ParseUint(allocation, 10, 64)
	return err == nil && n != 0 && strconv.FormatUint(n, 10) == allocation
}

// Sequence counters and attachment epochs may advance between the two reads.
// Lifecycle/session disagreements need a new census rather than mixed evidence.
func sameCoreShardStatus(a, b core.Status) bool {
	if a.ChildID != b.ChildID || a.State != b.State || a.Kind != b.Kind || a.Acked != b.Acked ||
		a.StartedAt != b.StartedAt || a.PID != b.PID || !bytes.Equal(a.Session, b.Session) {
		return false
	}
	if a.Exit == nil || b.Exit == nil {
		return a.Exit == nil && b.Exit == nil
	}
	return *a.Exit == *b.Exit
}

// Caller holds mu. A raw child has exactly one generation and public identity.
// Neither a stale census nor a launch reply may overwrite an existing owner.
func (h *Hub) entryKindLocked(g *generation, st core.Status, kind string) *entry {
	id, valid := h.entryIdentityLocked(g, st.ChildID, kind)
	if !valid {
		h.markIncompleteLocked(g.record.Kind)
		return nil
	}
	e := h.entries[id]
	if e != nil {
		if e.generation != g || e.raw != st.ChildID {
			h.markIncompleteLocked(g.record.Kind)
			return nil
		}
		return e
	}
	e = &entry{id: id, done: make(chan struct{}), workerDone: make(chan struct{}),
		generation: g, role: childRole(g.record.Kind, st.Session), raw: st.ChildID, status: st,
		coreShard: kind == "shard" && g.record.Kind != "shard",
		queue:     make(chan delivery, 64), exitDelivered: make(chan struct{})}
	h.entries[id] = e
	h.rawIDs[st.ChildID] = id
	h.wg.Add(1)
	go h.deliver(id, e)
	return e
}

func (h *Hub) censusEntryLocked(g *generation, st core.Status, members map[string]bool) *entry {
	kind := g.record.Kind
	if members[st.ChildID] {
		kind = "shard"
	}
	return h.entryKindLocked(g, st, kind)
}

// Validate the entire ownership map before any attachment or exit mutation.
// Retirement/setup pins keep the physical generation stable through this call.
func (h *Hub) correlateCoreShardEntries(g *generation, c *core.Client, inv core.Inventory, members map[string]bool) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.coreShards = true
	if h.generations[g.record.ID] != g || c.Endpoint().ID != g.record.ID {
		return errCoreShardInventory
	}
	seen := make(map[string]bool, len(inv.Children))
	for _, st := range inv.Children {
		seen[st.ChildID] = true
		kind := g.record.Kind
		if members[st.ChildID] {
			kind = "shard"
		}
		if _, valid := h.entryIdentityLocked(g, st.ChildID, kind); !valid {
			return errCoreShardInventory
		}
	}
	// The inflight == 0 gate also proves no pendingSpawn reservation exists
	// on g (each holds a transferred inflight pin), so retiring expired
	// reservations here can never release such a pin and owes no
	// post-unlock retirement signal.
	if g.inflight == 0 {
		for _, e := range h.entries {
			if e.generation == g && e.coreShard && e.status.State == "reserved" && !seen[e.raw] {
				// Complete authenticated absence expires a reservation. It does
				// not acknowledge an exit or replace an ambiguous Spawn.
				h.retireEntryLocked(e)
			}
		}
	}
	return nil
}

func coreShardInventoryError(err error) error {
	return fmt.Errorf("%w: %v", errCoreShardInventory, err)
}

// Preserve the public ID of an expired native/standalone reservation that was
// renewed by Spawn. That intentional alias still requires the same raw owner,
// physical generation and authenticated logical kind.
func (h *Hub) entryIdentityLocked(g *generation, raw, kind string) (string, bool) {
	id := mappedKind(kind, raw)
	if h.generations[g.record.ID] != g {
		return id, false
	}
	if alias := h.rawIDs[raw]; alias != "" {
		e := h.entries[alias]
		if e == nil || e.generation != g || e.raw != raw || e.coreShard != (kind == "shard" && g.record.Kind != "shard") {
			return id, false
		}
		if (kind == "shard" && !IsShardID(alias)) || (kind == "pty" && !IsPTYID(alias)) ||
			(kind != "shard" && kind != "pty" && !IsCoreID(alias)) {
			return id, false
		}
		id = alias
	}
	if e := h.entries[id]; e != nil && (e.generation != g || e.raw != raw ||
		e.coreShard != (kind == "shard" && g.record.Kind != "shard")) {
		return id, false
	}
	return id, true
}
