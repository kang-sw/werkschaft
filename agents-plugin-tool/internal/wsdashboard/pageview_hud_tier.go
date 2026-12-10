package wsdashboard

import (
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

var hudTierSizes = []string{"small", "medium", "large", "xlarge"}

type hudTierConfig struct {
	tiers     map[string]map[string]wsconfig.AgentTier
	routing   wsconfig.TierRouting
	harnesses HarnessTraitSet
}

// HUDTierPolicy is backend-owned display metadata, never persisted.
type HUDTierPolicy struct {
	Name        string
	Lookup      string
	Aliases     []string
	ModelsMatch func(string, string) bool
}

func hudTierHarness(h string, sets ...HarnessTraitSet) string {
	h = strings.ToLower(strings.TrimSpace(h))
	for _, set := range sets {
		for name, traits := range set {
			if h == name {
				if traits.Tier != nil && traits.Tier.Name != "" {
					return traits.Tier.Name
				}
				return h
			}
			if traits.Tier == nil {
				continue
			}
			for _, alias := range traits.Tier.Aliases {
				if h == alias {
					return traits.Tier.Name
				}
			}
		}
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

func hudTierModelsMatch(harness, a, b string, sets ...HarnessTraitSet) bool {
	a = strings.ToLower(strings.TrimSpace(a))
	b = strings.ToLower(strings.TrimSpace(b))
	if a == b {
		return true
	}
	for _, set := range sets {
		for name, traits := range set {
			if hudTierHarness(name, set) == harness && traits.Tier != nil && traits.Tier.ModelsMatch != nil {
				return traits.Tier.ModelsMatch(a, b)
			}
		}
	}
	return false
}

func resolveHUDTierRank(harness, model, effort string, cfg hudTierConfig) (string, string) {
	harness = hudTierHarness(harness, cfg.harnesses)
	model = strings.TrimSpace(model)
	effort = hudTierEffort(effort)
	if model == "" {
		return "unknown", ""
	}
	sameModel := func(m string) bool { return hudTierModelsMatch(harness, model, m, cfg.harnesses) }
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
		return (strings.TrimSpace(t.Harness) == "" || hudTierHarness(t.Harness, cfg.harnesses) == harness) && sameModel(t.Model) && hudTierEffort(t.Effort) == effort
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

func loadHUDTierConfig(opts wsconfig.Options, sets ...HarnessTraitSet) hudTierConfig {
	cfg := hudTierConfig{tiers: make(map[string]map[string]wsconfig.AgentTier)}
	// This runs off the interactive path. ResolveAgentTierForHarness includes
	// builtin defaults and precisely the same configured bucket fallback as spawn.
	if len(sets) > 0 {
		cfg.harnesses = sets[0]
	}
	for name, traits := range cfg.harnesses {
		h := hudTierHarness(name, cfg.harnesses)
		cfg.tiers[h] = make(map[string]wsconfig.AgentTier)
		lookup := name
		if traits.Tier != nil && traits.Tier.Lookup != "" {
			lookup = traits.Tier.Lookup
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
	mu        sync.Mutex
	loads     sync.WaitGroup
	closed    bool
	entries   map[string]*hudTierEntry
	rev       uint64
	load      func(wsconfig.Options) hudTierConfig
	harnesses HarnessTraitSet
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
	if !c.closed && !e.loading && !now.Before(e.next) {
		e.loading = true
		opts.ProjectRoot = root
		opts.RepoRoot = root
		load := c.load
		if load == nil {
			set := c.harnesses
			load = func(opts wsconfig.Options) hudTierConfig { return loadHUDTierConfig(opts, set) }
		}
		c.loads.Add(1)
		go func() {
			defer c.loads.Done()
			cfg := load(opts)
			c.mu.Lock()
			defer c.mu.Unlock()
			e.loading = false
			if c.closed {
				return
			}
			e.next = now.Add(30 * time.Second)
			// Harness policies are immutable daemon metadata. Compare the resolved
			// config, excluding policy callbacks which DeepEqual cannot compare.
			if !reflect.DeepEqual(e.cfg.tiers, cfg.tiers) || !reflect.DeepEqual(e.cfg.routing, cfg.routing) {
				c.rev++
			}
			e.cfg = cfg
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

func (c *hudTierCache) configure(set HarnessTraitSet) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.harnesses = set
}

// close fences new loads and joins readers before config watchers are closed.
func (c *hudTierCache) close() {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	c.loads.Wait()
}
