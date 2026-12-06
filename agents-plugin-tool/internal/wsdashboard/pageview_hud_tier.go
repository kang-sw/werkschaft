package wsdashboard

import (
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

var hudTierSizes = []string{"small", "medium", "large", "xlarge"}

type hudTierConfig struct {
	tiers   map[string]map[string]wsconfig.AgentTier
	routing wsconfig.TierRouting
}

func hudTierHarness(h string) string {
	h = strings.ToLower(strings.TrimSpace(h))
	switch h {
	case "antigravity":
		return "agy"
	case "pi-rpc":
		return "pi"
	}
	return h
}
func hudTierEffort(e string) string {
	e = strings.ToLower(strings.TrimSpace(e))
	if e == "none" {
		return ""
	}
	return e
}

// Claude accepts family aliases on launch but reports versioned response IDs.
// Only a bare family aliases a concrete ID: two pinned versions remain distinct.
func hudTierModelsMatch(harness, a, b string) bool {
	a = strings.ToLower(strings.TrimSpace(a))
	b = strings.ToLower(strings.TrimSpace(b))
	if a == b {
		return true
	}
	if harness != "claude" {
		return false
	}
	aliasMatches := func(alias, concrete string) bool {
		switch alias {
		case "haiku", "sonnet", "opus":
		default:
			return false
		}
		suffix, ok := strings.CutPrefix(concrete, "claude-"+alias+"-")
		return ok && len(suffix) > 0 && suffix[0] >= '0' && suffix[0] <= '9'
	}
	return aliasMatches(a, b) || aliasMatches(b, a)
}

func resolveHUDTierRank(harness, model, effort string, cfg hudTierConfig) (string, string) {
	harness = hudTierHarness(harness)
	model = strings.TrimSpace(model)
	effort = hudTierEffort(effort)
	if model == "" {
		return "unknown", ""
	}
	sameModel := func(m string) bool { return hudTierModelsMatch(harness, model, m) }
	for _, size := range hudTierSizes {
		t := cfg.tiers[harness][size]
		if sameModel(t.Model) && effort == hudTierEffort(t.Effort) {
			return size, harness + "." + size
		}
	}
	// Missing telemetry permits a model-only inference only when unambiguous.
	if effort == "" {
		found := ""
		for _, size := range hudTierSizes {
			if sameModel(cfg.tiers[harness][size].Model) {
				if found != "" {
					found = ""
					break
				}
				found = size
			}
		}
		if found != "" {
			return found, harness + "." + found
		}
	}
	names := make([]string, 0, len(cfg.routing.Bundles))
	for name := range cfg.routing.Bundles {
		names = append(names, name)
	}
	sort.Strings(names)
	match := func(t wsconfig.TierSlot) bool {
		return (strings.TrimSpace(t.Harness) == "" || hudTierHarness(t.Harness) == harness) && sameModel(t.Model) && hudTierEffort(t.Effort) == effort
	}
	for _, name := range names {
		b := cfg.routing.Bundles[name]
		if b.Slots == nil {
			if match(wsconfig.TierSlot{Harness: b.Harness, Model: b.Model, Effort: b.Effort}) {
				return "small", "bundle:" + name
			}
			continue
		}
		for _, size := range hudTierSizes {
			if t, ok := b.Slots[size]; ok && match(t) {
				return size, "bundle:" + name + "/" + size
			}
		}
	}
	return "unknown", ""
}

func loadHUDTierConfig(opts wsconfig.Options) hudTierConfig {
	cfg := hudTierConfig{tiers: make(map[string]map[string]wsconfig.AgentTier)}
	// This runs off the interactive path. ResolveAgentTierForHarness includes
	// builtin defaults and precisely the same configured bucket fallback as spawn.
	for _, h := range []string{"claude", "codex", "agy", "pi", "werk"} {
		cfg.tiers[h] = make(map[string]wsconfig.AgentTier)
		lookup := h
		if h == "pi" {
			lookup = "pi-rpc"
		}
		for _, size := range hudTierSizes {
			_, m, e, _, err := wsconfig.ResolveAgentTierForHarness(opts, size, lookup)
			if err == nil {
				cfg.tiers[h][size] = wsconfig.AgentTier{Model: m, Effort: e}
			}
		}
	}
	cfg.routing, _ = wsconfig.LoadTierRouting(opts)
	return cfg
}

type hudTierEntry struct {
	cfg     hudTierConfig
	next    time.Time
	loading bool
}

// No file operations occur under this cache's lock or in its callers. A cold
// entry renders unknown until publication; stale entries remain usable during
// the bounded refresh. Only one loader per root can run at a time.
type hudTierCache struct {
	mu      sync.Mutex
	entries map[string]*hudTierEntry
	rev     uint64
	load    func(wsconfig.Options) hudTierConfig
}

func (c *hudTierCache) revision() uint64 { c.mu.Lock(); defer c.mu.Unlock(); return c.rev }
func (c *hudTierCache) get(root string, opts wsconfig.Options, now time.Time) hudTierConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[string]*hudTierEntry)
	}
	e := c.entries[root]
	if e == nil {
		e = &hudTierEntry{}
		c.entries[root] = e
	}
	if !e.loading && !now.Before(e.next) {
		e.loading = true
		opts.ProjectRoot = root
		opts.RepoRoot = root
		load := c.load
		if load == nil {
			load = loadHUDTierConfig
		}
		go func() {
			cfg := load(opts)
			c.mu.Lock()
			defer c.mu.Unlock()
			e.cfg = cfg
			e.loading = false
			e.next = now.Add(30 * time.Second)
			c.rev++
		}()
	}
	return e.cfg
}
func (c *hudTierCache) project(nodes []HUDNode, root string, opts wsconfig.Options, now time.Time, rootFor func(string) string) {
	for i := range nodes {
		n := &nodes[i]
		nodeRoot := root
		if rootFor != nil {
			if registered := rootFor(n.ReplyID); registered != "" {
				nodeRoot = registered
			}
		}
		n.TierRank, n.TierSource = resolveHUDTierRank(n.Harness, n.Model, n.Effort, c.get(nodeRoot, opts, now))
		c.project(n.Children, nodeRoot, opts, now, rootFor)
	}
}
