package holderhub

import (
	"context"
	"errors"

	core "github.com/kang-sw/devenv/internal/wsholdergo"
)

// HolderSuperseded reports whether holder id currently belongs to a Core
// generation that the retirement worker treats as superseded: a drain-only
// namespace, or a binary hash that differs from the Core manager's expected
// executable hash (the same predicate as the Core retirement candidate scan).
// Unknown ids, non-Core generations, a nil Core manager and an unavailable
// expected hash all report false, so callers stay inert when unsure.
//
// The expected hash comes from Manager.ExpectedExecutable, which is
// identityOnce-cached; it is read before taking Hub.mu, so no file I/O ever
// runs under the Hub lock and steady-state calls perform none at all.
func (h *Hub) HolderSuperseded(id string) bool {
	_, superseded := h.HolderCoreState(id)
	return superseded
}

// HolderCoreState reports whether holder id is an entry of a current Core
// generation (known) and, if so, whether that generation is superseded under
// HolderSuperseded's predicate. Unknown ids, non-Core generations and
// generations no longer current report known=false, superseded=false; a
// caller that must fail closed (the superseded-Core recycle's exec scope)
// treats !known as blocking. Memory only: the expected hash is read before
// Hub.mu exactly as in HolderSuperseded, and no RPC is made (unlike Status).
func (h *Hub) HolderCoreState(id string) (known, superseded bool) {
	var expected string
	if h.opts.Core != nil {
		if identity, err := h.opts.Core.ExpectedExecutable(); err == nil {
			expected = identity.Hash
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.entries[id]
	if e == nil || e.generation == nil {
		return false, false
	}
	g := e.generation
	if g.record.Kind != "core" || h.generations[g.record.ID] != g {
		return false, false
	}
	if h.drainOnly[g.record.ID] {
		return true, true
	}
	return true, expected != "" && g.record.BinaryHash != "" && g.record.BinaryHash != expected
}

// errCoreShardTenantDrain marks a failed superseded-tenant drain attempt. It
// deliberately wraps neither errInventoryLive nor errInventoryUnacked, so
// coreShardReadyForShutdown keeps the retryShardLocked backoff armed instead
// of parking the generation until the next child lifecycle change.
var errCoreShardTenantDrain = errors.New("superseded Core tenant drain failed")

// coreShardTenantDrainPage is the largest Limit shard_inventory accepts.
const coreShardTenantDrainPage = 128

// drainSupersededCoreTenants closes admission on every resident tenant of a
// superseded Core while leaving active children attached. Tenants belong to
// arbitrary (usually previous) daemon boots, so each drain carries the
// tenant's own boot, TenantID[:16] (Core inventory enforces this equality),
// never this Hub's ensureShardBootLocked boot. CredGen 0 creates no credential
// floor. Only shipped shard_inventory/shard_drain RPCs are used, and only on a
// tenant-capable client. The caller must not hold Hub.mu.
func (h *Hub) drainSupersededCoreTenants(ctx context.Context, c *core.Client) error {
	if !tenantCapable(c) {
		return nil
	}
	type drainKey struct{ boot, harness, slot, profile string }
	var keys []drainKey
	seen := make(map[drainKey]bool)
	tenants := make(map[string]bool)
	after := ""
	for pages := 0; ; pages++ {
		if pages >= maxCoreShardCensusTenants {
			return errCoreShardInventory
		}
		page, err := c.ShardInventory(ctx, core.ShardInventoryOptions{
			ListOptions: core.ListOptions{After: after, Limit: coreShardTenantDrainPage},
		})
		if err != nil {
			return err
		}
		if after != "" && len(page.Tenants) == 0 {
			return errCoreShardInventory
		}
		for _, tenant := range page.Tenants {
			if !tenants[tenant.TenantID] {
				tenants[tenant.TenantID] = true
				if len(tenants) > maxCoreShardCensusTenants {
					return errCoreShardInventory
				}
			}
			if tenant.State == "draining" || tenant.State == "closed" {
				continue
			}
			if len(tenant.TenantID) < 16 || !lowerHex(tenant.TenantID[:16]) || tenant.Key.Harness == "" {
				continue // Malformed rows cannot be addressed by a boot-scoped drain.
			}
			k := drainKey{tenant.TenantID[:16], tenant.Key.Harness, tenant.Key.Slot, tenant.Key.Profile}
			if !seen[k] {
				seen[k] = true
				keys = append(keys, k)
			}
		}
		if page.Next == "" {
			break
		}
		if page.Next <= after {
			return errCoreShardInventory
		}
		after = page.Next
	}
	var errs []error
	for _, k := range keys {
		profile := k.profile
		if err := c.ShardDrain(ctx, core.ShardDrainOptions{
			DaemonBootNonce: k.boot, Harness: k.harness, Slot: k.slot, Profile: &profile, CredGen: 0,
		}); err != nil {
			errs = append(errs, err)
			if ctx.Err() != nil {
				break
			}
		}
	}
	return errors.Join(errs...)
}

func lowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		if (s[i] < '0' || s[i] > '9') && (s[i] < 'a' || s[i] > 'f') {
			return false
		}
	}
	return true
}
