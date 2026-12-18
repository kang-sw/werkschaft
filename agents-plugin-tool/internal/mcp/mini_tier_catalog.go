package mcp

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

type miniTierEntry struct {
	tier     wsagent.MiniResolvedTier
	why      string
	disabled bool
}

type miniTierSnapshot struct {
	lead  string
	tiers map[string]miniTierEntry
}

// MiniTierCatalog separates explicit config refreshes from zero-I/O State
// queries. Refresh after startup and config, harness, or lead-key mutations.
type MiniTierCatalog struct {
	server    *Server
	available func(string) string
	mu        sync.RWMutex
	leads     map[string]miniTierSnapshot
	harnesses []string
}

// NewMiniTierCatalog caches canonical small tiers. available returns an empty
// reason only for a currently available harness; nil fails closed.
func (s *Server) NewMiniTierCatalog(available func(string) string) *MiniTierCatalog {
	return &MiniTierCatalog{server: s, available: available, leads: map[string]miniTierSnapshot{}}
}

// Refresh may read config and availability. Never call it from State/Resolve.
func (c *MiniTierCatalog) Refresh(key, lead string) {
	registrations := wsagent.BuiltinBackendRegistrations()
	if sources := c.server.agentBackends(); len(sources) > 0 {
		registrations = sources[0]
	}
	snapshot := miniTierSnapshot{lead: lead, tiers: map[string]miniTierEntry{}}
	policy := wsconfig.LoadHarnessPolicy(c.server.sessionConfigOptions(key))
	var available []string
	for h := range registrations {
		entry := miniTierEntry{}
		if err := policy.Check(wsagent.TierRuntimeHarness(h)); err != nil {
			entry.disabled = errors.Is(err, wsconfig.ErrDisabledHarness)
			entry.why = err.Error()
			snapshot.tiers[h] = entry
			continue
		}
		why := "harness availability is not configured"
		if c.available != nil {
			why = c.available(h)
		}
		if why == "" {
			available = append(available, h)
		}
		entry.why = why
		if why == "" {
			resolved, err := c.server.resolveAgentTier(h+".small", h, key, lead)
			switch {
			case err != nil:
				entry.why = err.Error()
			case resolved.Backend != h:
				entry.why = fmt.Sprintf("small tier resolves to %q instead of requested harness %q", resolved.Backend, h)
			case resolved.Model == "":
				entry.why = "small tier has no configured model"
			default:
				entry.tier = wsagent.MiniResolvedTier{Harness: h, Provider: resolved.Provider, Model: resolved.Model, Effort: resolved.Effort}
			}
		}
		snapshot.tiers[h] = entry
	}
	sort.Strings(available)
	c.mu.Lock()
	c.leads[key] = snapshot
	c.harnesses = available
	c.mu.Unlock()
}

// Resolve implements wsagent.MiniTierResolver using resident snapshots only.
// explicit is a persisted selector: never re-alias it here. Fresh explicit
// mini selections canonicalize before SetHarness saves them.
func (c *MiniTierCatalog) Resolve(ctx context.Context, explicit, lead, key string) (wsagent.MiniResolvedTier, error) {
	if err := ctx.Err(); err != nil {
		return wsagent.MiniResolvedTier{}, err
	}
	h := strings.TrimSpace(explicit)
	if h == "" {
		h = strings.TrimSpace(lead)
	}
	c.mu.RLock()
	snapshot, warm := c.leads[key]
	entry, found := snapshot.tiers[h]
	c.mu.RUnlock()
	why := entry.why
	if !warm || snapshot.lead != lead {
		why = "mini-assistant tier catalog needs refresh for this lead"
	} else if !found {
		why = "requested harness is not registered"
	} else if entry.disabled {
		return wsagent.MiniResolvedTier{}, &wsagent.MiniUnavailableError{Code: "disabled_harness", Harness: h, Message: why, Cause: fmt.Errorf("%w: harness %q is disabled in Harness adapters settings", wsconfig.ErrDisabledHarness, h)}
	}
	if why != "" {
		return wsagent.MiniResolvedTier{}, &wsagent.MiniUnavailableError{Code: "mini_harness_unavailable", Harness: h, Message: why}
	}
	return entry.tier, nil
}

// AvailableHarnesses returns the cached availability snapshot, without probes.
func (c *MiniTierCatalog) AvailableHarnesses() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return append([]string(nil), c.harnesses...)
}
