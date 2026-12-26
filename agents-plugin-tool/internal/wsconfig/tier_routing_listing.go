package wsconfig

import (
	"fmt"
	"maps"
	"sort"
	"strings"
)

// Nodes lists every node, sorted: groups, then roles, then user nodes.
// Hidden roles are included and flagged; discovery listings use
// ListedNodes instead.
func (g *TierGraph) Nodes() []TierNodeInfo {
	order := map[TierNodeKind]int{TierNodeGroup: 0, TierNodeRole: 1, TierNodeUser: 2}
	out := make([]TierNodeInfo, 0, len(g.nodes))
	for name, node := range g.nodes {
		info := TierNodeInfo{Name: name, Kind: node.kind, Size: node.size, Hidden: node.hidden}
		if node.kind == TierNodeRole && len(node.modes) > 0 {
			info.Modes = append([]string(nil), node.modes...)
		}
		if len(node.pointers) > 0 {
			info.Pointers = map[string]string{}
			for k, v := range node.pointers {
				info.Pointers[k] = v
			}
		}
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool {
		if order[out[i].Kind] != order[out[j].Kind] {
			return order[out[i].Kind] < order[out[j].Kind]
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// ListedNodes is Nodes without hidden roles: what discovery surfaces
// (agent.tiers, config tier-routing listings, the dashboard tier view)
// show. A hidden role stays in the graph, so it still resolves, validates
// stored overlays and pointers, and routes renders.
func (g *TierGraph) ListedNodes() []TierNodeInfo {
	nodes := g.Nodes()
	out := nodes[:0]
	for _, node := range nodes {
		if !node.Hidden {
			out = append(out, node)
		}
	}
	return out
}

// Bundles lists the named bundles by name.
func (g *TierGraph) Bundles() map[string]TierBundle {
	out := make(map[string]TierBundle, len(g.bundles))
	for k, v := range g.bundles {
		v.Slots = maps.Clone(v.Slots)
		out[k] = v
	}
	return out
}

// RouteTokens is the routed tier set the resolution traces list, in
// Nodes order: each role at the size its playbook declares (all four when
// it declares none) and each group and user node at all four sizes.
// Hidden roles are omitted (ListedNodes). Bundles are listed by Bundles.
func (g *TierGraph) RouteTokens() []string {
	var out []string
	for _, node := range g.ListedNodes() {
		if node.Kind == TierNodeRole && node.Size != "" {
			out = append(out, node.Name+":"+node.Size)
			continue
		}
		for _, size := range TierSizes {
			out = append(out, node.Name+":"+size)
		}
	}
	return out
}

// Collisions names each legacy alias that shadows a graph name: an alias
// equal to a bundle or user-node name wins over it as a token, and an
// alias named <node>:<size> wins at that node and size.
func (g *TierGraph) Collisions() []string {
	var out []string
	for _, alias := range sortedKeys(g.aliases) {
		target := g.aliases[alias]
		if _, ok := g.bundles[alias]; ok {
			out = append(out, fmt.Sprintf("alias %s -> %s shadows bundle %s", alias, target, alias))
		}
		if _, ok := g.nodes[alias]; ok {
			out = append(out, fmt.Sprintf("alias %s -> %s shares node %s's name", alias, target, alias))
		}
		if name, size, ok := strings.Cut(alias, ":"); ok {
			if _, known := g.nodes[name]; known && isTierSize(size) {
				out = append(out, fmt.Sprintf("alias %s -> %s takes precedence over node %s's pointers at size %s", alias, target, name, size))
			}
		}
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
