package wsdashboard

import (
	"maps"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

type tierBadgeMap map[string]tierBadgeEntry

// A slug can carry a bundle default, slot overrides, or both.
type tierBadgeEntry struct {
	wsconfig.TierRoutingBadge
	Slots map[string]wsconfig.TierRoutingTierBadge
}

// TierBadge is the render-only badge payload shared by HTML and the HUD JSON.
// Execution identity remains in Harness even when a bundle supplies the emblem.
type TierBadge struct {
	Text  string `json:"text,omitempty"`
	Color string `json:"color,omitempty"`
	FG    string `json:"fg,omitempty"`
}

func resolveTierBadge(slug, size, harness string, badges tierBadgeMap) *TierBadge {
	if slug == "" {
		return nil
	}
	entry, ok := badges[slug]
	if !ok {
		return nil
	}
	hasBundle := entry.Valid()
	if size != "" {
		if slot, hasSlot := entry.Slots[size]; hasSlot {
			switch slot.Mode {
			case "custom":
				if wsconfig.ValidTierBadgeColor(slot.Color) {
					var text string
					if hasBundle {
						text = entry.Text
					}
					return &TierBadge{
						Text:  text,
						Color: slot.Color,
						FG:    wsconfig.TierRoutingBadge{Color: slot.Color}.Foreground(),
					}
				}
			case "harness":
				if harness != "" {
					if !hasBundle {
						return nil
					}
					return &TierBadge{Text: entry.Text}
				}
			}
		}
	}
	if !hasBundle {
		return nil
	}
	return &TierBadge{Text: entry.Text, Color: entry.Color, FG: entry.Foreground()}
}

// tierBadgeCache holds one immutable Global map, shared across project roots.
// Loads read the watched in-memory wsconfig snapshot, with no disk reads on
// unchanged refreshes; each render reuses one snapshot for every row.
// A cold or invalidated entry renders the ordinary harness emblem.
type tierBadgeCache struct {
	mu         sync.Mutex
	loads      sync.WaitGroup
	closed     bool
	badges     tierBadgeMap
	next       time.Time
	loading    bool
	epoch, rev uint64
	load       func(wsconfig.Options) tierBadgeMap
}

func loadTierBadges(opts wsconfig.Options) tierBadgeMap {
	bundleBadges, tierBadges := wsconfig.GlobalTierRoutingBadgeSnapshot(opts)
	if len(bundleBadges) == 0 && len(tierBadges) == 0 {
		return nil
	}
	out := make(tierBadgeMap, len(bundleBadges)+len(tierBadges))
	for slug, badge := range bundleBadges {
		out[slug] = tierBadgeEntry{TierRoutingBadge: badge}
	}
	for slug, slots := range tierBadges {
		entry := out[slug]
		entry.Slots = slots
		out[slug] = entry
	}
	return out
}

func (c *tierBadgeCache) get(opts wsconfig.Options, now time.Time) tierBadgeMap {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.closed && !c.loading && !now.Before(c.next) {
		c.loading = true
		epoch := c.epoch
		load := c.load
		if load == nil {
			load = loadTierBadges
		}
		c.loads.Add(1)
		go func() {
			defer c.loads.Done()
			badges := load(opts)
			c.mu.Lock()
			defer c.mu.Unlock()
			c.loading = false
			// An in-flight read must never resurrect a pruned or renamed badge.
			if c.closed || c.epoch != epoch {
				return
			}
			c.next = now.Add(30 * time.Second)
			// Page stamps fold rev in: an identical (or still empty) map must
			// not advance it, or every idle page re-renders on each refresh.
			if !maps.EqualFunc(c.badges, badges, func(a, b tierBadgeEntry) bool {
				return a.TierRoutingBadge == b.TierRoutingBadge && maps.Equal(a.Slots, b.Slots)
			}) {
				c.badges = badges
				c.rev++
			}
		}()
	}
	return c.badges
}

func (c *tierBadgeCache) invalidate() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.badges = nil
	c.next = time.Time{}
	c.epoch++
	c.rev++
}

func (c *tierBadgeCache) revision() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.rev
}

func (r pageReader) badgeSnapshot() tierBadgeMap {
	if r.badges == nil {
		return nil
	}
	return r.badges.get(r.tierOptions, r.clock())
}

func (v *SessionView) projectTierBadges(badges tierBadgeMap) {
	v.Badge = resolveTierBadge(v.TierBundle, v.TierBundleTier, v.Harness, badges)
	var agents func([]AgentNode)
	agents = func(nodes []AgentNode) {
		for i := range nodes {
			n := &nodes[i]
			n.Badge = resolveTierBadge(n.TierBundle, n.TierBundleTier, n.Harness, badges)
			agents(n.Children)
		}
	}
	agents(v.Tree.Agents)
	agents(v.Tree.CompactAgents)
	for i := range v.Tree.Peers.Live {
		agents(v.Tree.Peers.Live[i].Agents)
	}
	for i := range v.Tree.Peers.Ended {
		agents(v.Tree.Peers.Ended[i].Agents)
	}
	var hud func([]HUDNode)
	hud = func(nodes []HUDNode) {
		for i := range nodes {
			n := &nodes[i]
			n.Badge = resolveTierBadge(n.TierBundle, n.TierBundleTier, n.Harness, badges)
			hud(n.Children)
		}
	}
	hud(v.Tree.HUD.Roots)
}

// close prevents new reads and joins the outstanding loader before daemon
// teardown returns; no config read may outlive its owner.
func (c *tierBadgeCache) close() {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	c.loads.Wait()
}
