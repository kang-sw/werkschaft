package wsconfig

import (
	"fmt"
	"strings"
)

// TierRoutingStored is what one scope's own file stores for agent.tier_routing,
// read from that file alone: the dashboard's graph editor edits it whole and
// saves it back at Revision. Stored is false when the file holds no value (a
// project that then inherits the global graph); Routing is then zero.
type TierRoutingStored struct {
	// Badges and TierBadges are the forgiving Global display maps, read in the same snapshot.
	Badges     TierRoutingBadges
	TierBadges TierRoutingTierBadges
	Routing    TierRouting
	Revision   string
	Stored     bool
}

// LoadTierRoutingStored reads scope's stored agent.tier_routing (global or
// project, never the merged effective value LoadTierRoutingScoped returns) and
// the revision of that file's value (TierRoutingRevision), which is set
// whenever the file was read, even when the stored value does not parse. A
// value the scope may not store (a global "bare") is returned as the error, as
// LoadTierRoutingRevision does for the global file.
func LoadTierRoutingStored(opts Options, scope Scope) (TierRoutingStored, error) {
	var cfg Config
	var err error
	switch scope {
	case ScopeGlobal:
		cfg, err = loadGlobalConfig(opts)
	case ScopeProject:
		cfg, err = loadProjectConfig(opts)
	default:
		return TierRoutingStored{}, fmt.Errorf("%s is stored in project or global scope only; got scope %s", ItemAgentTierRouting, scope)
	}
	if err != nil {
		return TierRoutingStored{}, err
	}
	out := TierRoutingStored{Revision: TierRoutingRevision(cfg)}
	if scope == ScopeGlobal {
		out.Badges = ReadTierRoutingBadges(cfg.StructuredOverrides[ItemAgentTierRoutingBadges])
		out.TierBadges = ReadTierRoutingTierBadges(cfg.StructuredOverrides[ItemAgentTierRoutingTierBadges])
	}
	raw, ok := cfg.StructuredOverrides[ItemAgentTierRouting]
	if !ok {
		if scope == ScopeGlobal {
			out.TierBadges.Prune(out.Routing.Bundles)
		}
		return out, nil
	}
	out.Stored = true
	out.Routing, err = ParseTierRouting(raw)
	if scope == ScopeGlobal {
		out.TierBadges.Prune(out.Routing.Bundles)
	}
	if err == nil {
		err = ValidateTierRoutingScope(out.Routing, scope)
	}
	return out, err
}

// ReadGlobalTierRoutingFresh reads, parses, and scope-checks the Global value
// from the file itself, bypassing snapshots, so a writer holding the Global
// lock sees the published bytes. A missing file is an empty value, but an empty
// or malformed one is an error. A value that parses and only fails the scope
// check is returned with its error, for callers that merely compare to it.
func ReadGlobalTierRoutingFresh(opts Options) (TierRouting, error) {
	path, err := GlobalPath(opts)
	if err != nil {
		return TierRouting{}, err
	}
	cfg, err := readConfigFresh(path)
	if err != nil {
		return TierRouting{}, err
	}
	routing, err := ParseTierRouting(cfg.StructuredOverrides[ItemAgentTierRouting])
	if err != nil {
		return TierRouting{}, err
	}
	return routing, ValidateTierRoutingScope(routing, ScopeGlobal)
}

// TierBundleReference identifies one stored pointer into a bundle by scope,
// its node (empty for a bare pointer), and selector.
type TierBundleReference struct {
	Scope    Scope  `json:"scope"`
	Node     string `json:"node,omitempty"`
	Selector string `json:"selector"`
	Target   string `json:"target"`
}

// BundleReferences returns the references that this scope's value gives name.
func (r TierRouting) BundleReferences(scope Scope, name string) []TierBundleReference {
	var refs []TierBundleReference
	collect := func(node string, pointers map[string]string) {
		for _, selector := range sortedKeys(pointers) {
			pointer := pointers[selector]
			target, err := parseTierTarget(pointer)
			if err == nil && target.kind != tierTargetHarness && target.name == name {
				refs = append(refs, TierBundleReference{Scope: scope, Node: node, Selector: selector, Target: pointer})
			}
		}
	}
	for _, node := range sortedKeys(r.Nodes) {
		collect(node, r.Nodes[node])
	}
	collect("", r.Bare)
	return refs
}

func (r TierRouting) ShadowsBundle(name string) bool {
	_, node := r.Nodes[name]
	_, bundle := r.Bundles[name]
	return node || bundle
}

// RenameGlobalTierBundle renames a bundle and rewrites its stored Global pointers.
func RenameGlobalTierBundle(global *TierRouting, from, to string) error {
	bundle, exists := global.Bundles[from]
	if !exists || from == to || !tierSlugPattern.MatchString(to) || global.ShadowsBundle(to) {
		return fmt.Errorf("cannot rename tier bundle %q to %q", from, to)
	}
	for _, ref := range global.BundleReferences(ScopeGlobal, from) {
		pointers := global.Nodes[ref.Node]
		if ref.Node == "" {
			pointers = global.Bare
		}
		pointers[ref.Selector] = to + strings.TrimPrefix(ref.Target, from)
	}
	delete(global.Bundles, from)
	global.Bundles[to] = bundle
	return nil
}
