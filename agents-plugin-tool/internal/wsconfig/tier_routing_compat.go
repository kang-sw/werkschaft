package wsconfig

import "fmt"

// tierGroupsAfterBundles are the built-in groups added after a stored bundle
// could already take their names. A value stored before they existed may
// define a bundle named orchestrate, critique, or design, and a new binary
// may not reject valid old stored config (release-compatibility T4), so such
// a bundle keeps loading beside the group of the same name. That is valid in
// the one shared validator, so every save surface (config.tune and the
// dashboard, global or project, with or without inherited global bundles)
// accepts a value that keeps the bundle, and an unrelated save never breaks
// it. The original groups (explore, implement, review), the roles, the tier
// spellings, and a stored node override of the same name keep refusing.
var tierGroupsAfterBundles = map[string]bool{"orchestrate": true, "critique": true, "design": true}

// validateBundleName refuses a bundle name taken by a tier spelling or a
// node, except a pre-existing bundle that keeps the name of a group in
// tierGroupsAfterBundles while the value stores no override for that group.
func (g *TierGraph) validateBundleName(name string) error {
	if _, stored := g.routing.Nodes[name]; tierGroupsAfterBundles[name] {
		if !stored {
			return nil
		}
		return fmt.Errorf("%s: bundle %q has the name of built-in group %q, which this value also overrides; rename the bundle before storing an override for the group", ItemAgentTierRouting, name, name)
	}
	if why, bad := g.reserved(name); bad {
		return fmt.Errorf("%s: bundle %q is %s; pick another name", ItemAgentTierRouting, name, why)
	}
	if _, isNode := g.nodes[name]; isNode {
		return fmt.Errorf("%s: bundle %q has a node's name", ItemAgentTierRouting, name)
	}
	return nil
}

// legacyTierGroupParent is the group a role of a newly added built-in group
// routed through before the split.
var legacyTierGroupParent = map[string]string{"orchestrate": "implement", "design": "implement", "critique": "review"}

// reaches reports whether node from reaches node to over node edges of any
// selector, by the target selection traversal and cycle analysis share.
func (g *TierGraph) reaches(from, to string) bool {
	seen := map[string]bool{}
	var visit func(string) bool
	visit = func(name string) bool {
		node := g.nodes[name]
		if node == nil || seen[name] {
			return false
		}
		seen[name] = true
		for _, selector := range sortedKeys(node.pointers) {
			target, err := parseTierTarget(node.pointers[selector])
			if err != nil || target.kind != tierTargetNode || g.targetsBundle(target, node.packagedAt(selector)) || g.nodes[target.name] == nil {
				continue
			}
			if target.name == to || visit(target.name) {
				return true
			}
		}
		return false
	}
	return visit(from)
}

// breakLegacyGroupCycles keeps a stored value valid that stored a user node
// named like a newly added group, whose pointers lead to a role the packaged
// tree now parents under that group. Only an unoverridden packaged parent
// edge is rewritten: to the pre-split parent when that does not cycle, else
// to the caller. A stored "*" on the role is authored and keeps refusing.
func (g *TierGraph) breakLegacyGroupCycles() {
	for _, name := range sortedKeys(g.nodes) {
		node := g.nodes[name]
		if node.kind != TierNodeRole || !node.packaged {
			continue
		}
		target, err := parseTierTarget(node.pointers[tierSelectorAll])
		legacy, added := legacyTierGroupParent[target.name]
		if err != nil || target.kind != tierTargetNode || !added || g.nodes[target.name] == nil || !g.reaches(target.name, name) {
			continue
		}
		if g.nodes[legacy] != nil && legacy != name && !g.reaches(legacy, name) {
			node.pointers[tierSelectorAll] = legacy + ":*"
		} else {
			delete(node.pointers, tierSelectorAll)
		}
	}
}

// packagedAt reports whether the node's pointer at selector is its packaged
// role parent: recorded when the role node is built and cleared when a stored
// override replaces that selector, never inferred from the pointer's text (a
// stored "design:*" has always been able to name a bundle).
func (n *tierNode) packagedAt(selector string) bool {
	return n.packaged && selector == tierSelectorAll
}

// targetsBundle is the one target selection that traversal, target
// validation, and cycle analysis share: whether a node or bundle target
// selects a bundle rather than a node. A packaged parent edge always selects
// its built-in group node, never a legacy bundle that kept the group's name;
// a stored pointer keeps bundle precedence over a node of the same name.
func (g *TierGraph) targetsBundle(target tierTarget, packaged bool) bool {
	switch target.kind {
	case tierTargetBundle:
		return true
	case tierTargetNode:
		_, bundle := g.bundles[target.name]
		return bundle && !(packaged && g.nodes[target.name] != nil)
	}
	return false
}

// PointerSelectsBundle reports whether node name's effective pointer at
// selector ends at a declared bundle, by the selection resolution uses.
func (g *TierGraph) PointerSelectsBundle(name, selector string) bool {
	node := g.nodes[name]
	if node == nil {
		return false
	}
	target, err := parseTierTarget(node.pointers[selector])
	_, bundle := g.bundles[target.name]
	return err == nil && bundle && g.targetsBundle(target, node.packagedAt(selector))
}

// ResolveNode resolves node name at size as a node, even when a legacy bundle
// shares its name (where the token name:size would select the bundle).
func (g *TierGraph) ResolveNode(name, size, callerHarness string, leadHarnesses ...string) (TierResolution, error) {
	token, canonical := name+":"+size, NormalizedTier(size)
	if _, shadowed := g.bundles[name]; !shadowed || g.nodes[name] == nil || canonical == "" {
		return g.Resolve(token, callerHarness, leadHarnesses...)
	}
	if err := g.Err(); err != nil {
		return TierResolution{Token: token}, err
	}
	leadHarness := ""
	if len(leadHarnesses) > 0 {
		leadHarness = leadHarnesses[0]
	}
	return g.walk(name, canonical, callerHarness, leadHarness, true)
}

func (g *TierGraph) validateTarget(target tierTarget, bare, packaged bool) error {
	if target.kind == tierTargetDynamic {
		return nil
	}
	if target.kind == tierTargetHarness {
		return g.validateStoredHarness(target.name)
	}
	if _, ok := g.bundles[target.name]; ok && g.targetsBundle(target, packaged) {
		return nil
	}
	if _, ok := g.nodes[target.name]; ok {
		if bare {
			return fmt.Errorf("target %q may not point to a node", target.name)
		}
		if target.kind == tierTargetBundle {
			return fmt.Errorf("target %q needs a bundle or a node with a size selector", target.name)
		}
		return nil
	}
	if g.project {
		return nil
	}
	return g.missingTarget(target)
}

// findCycle runs a depth-first search over node edges of every selector and
// returns the first cycle found as a closed node list, or nil.
func (g *TierGraph) findCycle(names []string) []string {
	const (
		unvisited = iota
		active
		done
	)
	state := map[string]int{}
	var stack []string
	var visit func(string) []string
	visit = func(name string) []string {
		state[name] = active
		stack = append(stack, name)
		node := g.nodes[name]
		for _, selector := range sortedKeys(node.pointers) {
			target, err := parseTierTarget(node.pointers[selector])
			if err != nil || target.kind != tierTargetNode || g.targetsBundle(target, node.packagedAt(selector)) || g.nodes[target.name] == nil {
				continue
			}
			switch state[target.name] {
			case active:
				for i, n := range stack {
					if n == target.name {
						return append(append([]string{}, stack[i:]...), target.name)
					}
				}
			case unvisited:
				if c := visit(target.name); c != nil {
					return c
				}
			}
		}
		stack = stack[:len(stack)-1]
		state[name] = done
		return nil
	}
	for _, name := range names {
		if state[name] == unvisited {
			if c := visit(name); c != nil {
				return c
			}
		}
	}
	return nil
}
