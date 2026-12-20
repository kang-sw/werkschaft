package wsconfig

import (
	"fmt"
	"strings"
)

// tierRolesAfterBundleMissingTargetGuard lists the after-bundle roles whose
// inbound node references need a stored node (or same-name bundle) to resolve
// on older readers that know the name only as a stored node or bundle. It is
// deliberately limited to the executor and decision: other after-bundle roles
// (ops-runner, prose-writer) keep their current acceptance of dangling
// references. Metadata-driven so guarded-role parity stays one table instead
// of per-role branches.
var tierRolesAfterBundleMissingTargetGuard = []string{executorTierRole, DecisionTierRole}

func missingTargetGuardedRole(name string) bool {
	for _, role := range tierRolesAfterBundleMissingTargetGuard {
		if role == name {
			return true
		}
	}
	return false
}

// missingGuardedTarget reports whether target names a guarded after-bundle
// role (executor or decision) with no stored node or bundle shadowing it, so
// an older reader could not resolve the reference without a stored node.
func (g *TierGraph) missingGuardedTarget(target tierTarget, packaged bool) bool {
	return !packaged && missingTargetGuardedRole(target.name) && !g.routing.ShadowsBundle(target.name)
}

func missingGuardedTargetError(name string) error {
	if name == executorTierRole {
		return missingExecutorTargetError()
	}
	return fmt.Errorf("store a %s node before referencing it", name)
}

// packagedSingleSlot reports whether name is a packaged (role-kind) node whose
// metadata marks it single-slot. User nodes of the same name are not packaged
// roles and keep per-size pointers at runtime.
func (n *tierNode) packagedSingleSlot(name string) bool {
	return n != nil && n.kind == TierNodeRole && SingleSlotNominalTier(name) != ""
}

// ValidateSingleSlotPointers rejects newly authored per-size selectors for
// single-slot roles. Candidate selectors other than "*" must be unchanged
// from prior (legacy selectors already stored are retained verbatim for
// rollback, never stripped); any new or changed size exception is refused.
// Prior is the effective routing the save replaces (for a first Project edit
// copying Global, the inherited Global value).
func ValidateSingleSlotPointers(candidate, prior TierRouting) error {
	for _, name := range sortedKeys(candidate.Nodes) {
		if SingleSlotNominalTier(name) == "" {
			continue
		}
		for _, selector := range sortedKeys(candidate.Nodes[name]) {
			if selector == tierSelectorAll {
				continue
			}
			if prior.Nodes[name][selector] == candidate.Nodes[name][selector] && candidate.Nodes[name][selector] != "" {
				continue
			}
			return fmt.Errorf("%w: %s: single-slot role %q may only author selector \"*\"; size selector %q is new or changed (unchanged legacy selectors are retained)", ErrTierRoutingWrite, ItemAgentTierRouting, name, selector)
		}
	}
	return nil
}

// ResolveDecision resolves the shared lightweight decision role for a caller.
// Only an explicit stored decision "*" is used, at the nominal small size,
// regardless of a coincident alias or bundle named decision; every other
// stored selector is ignored. Without an explicit "*", the caller's harness
// lightweight default (see tinyDefaultTier) is returned as a concrete
// TierResolution with Model/Effort and no bundle, or, when the harness has no
// such default, the graph's small fallback. A malformed graph is refused
// rather than silently defaulted, and an explicit route that fails to resolve
// returns its error without retrying another harness or default.
func (g *TierGraph) ResolveDecision(callerHarness, leadHarness string) (TierResolution, error) {
	size := SingleSlotNominalTier(DecisionTierRole)
	token := DecisionTierRole + ":" + size
	if g == nil {
		return TierResolution{Token: token}, fmt.Errorf("%s: tier graph is unavailable", ItemAgentTierRouting)
	}
	if err := g.Err(); err != nil {
		return TierResolution{Token: token}, err
	}
	explicit := ""
	if pointers, ok := g.routing.Nodes[DecisionTierRole]; ok {
		explicit = strings.TrimSpace(pointers[tierSelectorAll])
	}
	if explicit != "" {
		return g.walkMode(DecisionTierRole, size, callerHarness, leadHarness, true, false, true)
	}
	if tier, ok := tinyDefaultTier(callerHarness); ok {
		return TierResolution{Token: token, Harness: tier.Backend, Size: size, Model: tier.Model, Effort: tier.Effort}, nil
	}
	return g.Resolve(size, callerHarness, leadHarness)
}
