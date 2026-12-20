package wsconfig

import (
	"errors"
	"fmt"
)

// tierGroupsAfterBundles are the built-in groups added after a stored bundle
// could already take their names. A value stored before they existed may
// define a bundle named orchestrate, critique, design, triage, or ops, and a new
// binary may not reject valid old stored config (release-compatibility T4),
// so such a bundle keeps loading beside the group of the same name. That is
// valid in the one shared validator, so every save surface (config.tune and
// the dashboard, global or project, with or without inherited global bundles)
// accepts a value that keeps the bundle, and an unrelated save never breaks
// it. The original groups (explore, implement, review), the original roles, the tier
// spellings, and a stored node override of the same name keep refusing.
// Every group added to TierGroups must join this map and
// legacyTierGroupParent in the same change.
var tierGroupsAfterBundles = map[string]bool{"orchestrate": true, "critique": true, "design": true, "triage": true, "ops": true}

const executorTierRole = "whiteboard-executor"

// tierRolesAfterBundles preserves legacy bundles and the caller fallthrough
// of stored user nodes that predate these packaged roles.
var tierRolesAfterBundles = map[string]bool{
	"playbook-web-research": true,
	"ops-runner":            true,
	"prose-writer":          true,
	executorTierRole:        true,
	DecisionTierRole:        true,
}

func tierBuiltinCollisionKind(name string) (string, bool) {
	switch {
	case tierRolesAfterBundles[name]:
		return "role", true
	case tierGroupsAfterBundles[name]:
		return "group", true
	default:
		return "", false
	}
}

// validateBundleName refuses a bundle name taken by a tier spelling or a
// node, except a legacy bundle named in tierGroupsAfterBundles or
// tierRolesAfterBundles while the value stores no override for that node.
func (g *TierGraph) validateBundleName(name string) error {
	if kind, legacy := tierBuiltinCollisionKind(name); legacy {
		if _, stored := g.routing.Nodes[name]; !stored {
			return nil
		}
		return fmt.Errorf("%s: bundle %q has the name of built-in %s %q, which this value also overrides; rename the bundle before storing an override for the %s", ItemAgentTierRouting, name, kind, name, kind)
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
// routed through before the split. It stays keyed by group: every role moved
// into one group shared one pre-split parent. An empty value means no
// pre-split parent: heal straight to caller fallthrough. Every added group
// joins this map and tierGroupsAfterBundles together.
var legacyTierGroupParent = map[string]string{"orchestrate": "implement", "design": "implement", "critique": "review", "triage": "explore", "ops": ""}

// walkFailures lists the node:size walks that fail validation's walk (hop
// limit, bad pointer), ignoring a missing target, as validate does.
func (g *TierGraph) walkFailures() map[string]bool {
	out := map[string]bool{}
	for _, name := range sortedKeys(g.nodes) {
		for _, size := range TierSizes {
			if _, err := g.walkMode(name, size, "", "", false, true, false); err != nil && !errors.Is(err, errTierTargetMissing) {
				out[name+":"+size] = true
			}
		}
	}
	return out
}

// breaksValidation reports whether the graph now fails validation's cycle or
// walk checks in a way the baseline (the role's edge cleared) does not, so an
// authored failure elsewhere never blames the packaged edge.
func (g *TierGraph) breaksValidation(baseCycle bool, base map[string]bool) bool {
	if !baseCycle && g.findCycle(sortedKeys(g.nodes)) != nil {
		return true
	}
	for key := range g.walkFailures() {
		if !base[key] {
			return true
		}
	}
	return false
}

// healLegacyGroupParents keeps a stored value valid that stored user nodes
// named like a newly added group: the packaged parent edge into that group
// may cycle through, or lengthen past the hop limit, a chain the value
// authored before the split. Only an unoverridden packaged parent edge is
// rewritten, and only when it breaks cycle or hop-limit validation: to the
// pre-split parent when that holds, else to the caller. A stored "*" on the
// role is authored and keeps refusing, as does an authored overlong chain.
func (g *TierGraph) healLegacyGroupParents() {
	for _, name := range sortedKeys(g.nodes) {
		node := g.nodes[name]
		if node.kind != TierNodeRole || !node.packaged {
			continue
		}
		original, had := node.pointers[tierSelectorAll]
		target, err := parseTierTarget(original)
		legacy, added := legacyTierGroupParent[target.name]
		if !had || err != nil || target.kind != tierTargetNode || !added || g.nodes[target.name] == nil {
			continue
		}
		delete(node.pointers, tierSelectorAll)
		baseCycle, base := g.findCycle(sortedKeys(g.nodes)) != nil, g.walkFailures()
		node.pointers[tierSelectorAll] = original
		if !g.breaksValidation(baseCycle, base) {
			continue
		}
		node.pointers[tierSelectorAll] = legacy + ":*"
		if g.nodes[legacy] == nil || legacy == name || g.breaksValidation(baseCycle, base) {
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

// Older readers know the executor and decision names only as a stored node
// or bundle. Keep a dangling Project pointer aimed at its missing Global
// bundle instead of silently redirecting it to the new role. Direct role
// tokens still work. The guard covers exactly these two roles (see
// tierRolesAfterBundleMissingTargetGuard); other after-bundle roles keep
// accepting dangling references.
func (g *TierGraph) missingExecutorTarget(target tierTarget, packaged bool) bool {
	return g.missingGuardedTarget(target, packaged)
}

func missingExecutorTargetError() error {
	return errors.New("store a whiteboard-executor node before referencing it or use @lead.medium directly")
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
		if g.project && g.missingGuardedTarget(target, packaged) {
			return true
		}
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
	// Global saves and changed Project pointers both use strict validation.
	if target.kind == tierTargetNode && g.missingGuardedTarget(target, packaged) {
		if g.project {
			return nil
		}
		return missingGuardedTargetError(target.name)
	}
	// An unsized reference could name a Global bundle before this group
	// existed. Keep a dangling Project reference isolated; changed pointers
	// are checked strictly by checkChangedPointers before a save.
	if _, overridden := g.routing.Nodes[target.name]; g.project && !overridden &&
		target.kind == tierTargetBundle && (tierGroupsAfterBundles[target.name] || tierRolesAfterBundles[target.name]) {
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

func (g *TierGraph) checkChangedPointers(pointers, prior map[string]string) error {
	for _, selector := range sortedKeys(pointers) {
		pointer := pointers[selector]
		if pointer == prior[selector] {
			continue
		}
		target, err := parseTierTarget(pointer)
		if err != nil {
			return err
		}
		if target.kind == tierTargetHarness || target.kind == tierTargetDynamic {
			continue
		}
		strict := *g
		strict.project = false
		if err := strict.validateTarget(target, false, false); err != nil {
			return err
		}
	}
	return nil
}
