package wsconfig

import (
	"errors"
	"fmt"
	"strings"
)

// tierMissingTargetGuard is one guarded after-bundle role: older readers
// know the name only as a stored node or bundle, so inbound references
// need a stored node (or same-name bundle) to resolve there. hint is the
// refusal text for a missing stored target.
type tierMissingTargetGuard struct {
	role string
	hint string
}

// tierRolesAfterBundleMissingTargetGuards is deliberately limited to the
// executor, decision, prepare, and file-editor: other after-bundle roles
// (ops-runner, prose-writer) keep their current acceptance of dangling
// references.
var tierRolesAfterBundleMissingTargetGuards = []tierMissingTargetGuard{
	{role: executorTierRole, hint: "store a whiteboard-executor node before referencing it or use @lead.medium directly"},
	{role: DecisionTierRole, hint: "store a decision node before referencing it"},
	{role: PrepareTierRole, hint: "store a prepare node before referencing it"},
	{role: fileEditorTierRole, hint: "store a file-editor node before referencing it or use implement:small directly"},
}

func missingTargetGuard(name string) (tierMissingTargetGuard, bool) {
	for _, guard := range tierRolesAfterBundleMissingTargetGuards {
		if guard.role == name {
			return guard, true
		}
	}
	return tierMissingTargetGuard{}, false
}

// MissingGuardedTierTarget reports whether name is a guarded after-bundle
// role that routing stores no node or bundle for: the shared predicate
// behind the graph's missing-target guard and the dashboard's dangling
// projection.
func MissingGuardedTierTarget(name string, routing TierRouting) bool {
	_, guarded := missingTargetGuard(name)
	return guarded && !routing.ShadowsBundle(name)
}

// missingGuardedTarget reports whether target names a guarded after-bundle
// role (executor, decision, prepare, or file-editor) with no stored node or bundle
// shadowing it, so
// an older reader could not resolve the reference without a stored node.
// A packaged parent edge never counts: it already names the built-in node.
func (g *TierGraph) missingGuardedTarget(target tierTarget, packaged bool) bool {
	return !packaged && MissingGuardedTierTarget(target.name, g.routing)
}

func missingGuardedTargetError(name string) error {
	if guard, ok := missingTargetGuard(name); ok {
		return errors.New(guard.hint)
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

// singleSlotPriorRelevant reports whether candidate carries a non-empty
// per-size selector on a single-slot role: the only case where
// ValidateSingleSlotPointers' outcome depends on the prior value, so the
// only case a first Project edit must read the inherited Global prior.
func singleSlotPriorRelevant(routing TierRouting) bool {
	for name, pointers := range routing.Nodes {
		if SingleSlotNominalTier(name) == "" {
			continue
		}
		for selector, pointer := range pointers {
			if selector != tierSelectorAll && pointer != "" {
				return true
			}
		}
	}
	return false
}

// ResolveDecision resolves the decision role with no bundle context:
// ResolveDecisionIn with blank caller and lead bundles.
func (g *TierGraph) ResolveDecision(callerHarness, leadHarness string) (TierResolution, error) {
	return g.ResolveDecisionIn(harnessTierContext(callerHarness, []string{leadHarness}))
}

// ResolveDecisionIn resolves the shared lightweight decision role for a
// caller in ctx. Only an explicit stored decision "*" is used, at the nominal
// small size, regardless of a coincident alias or bundle named decision;
// every other stored selector is ignored. An explicit route's @caller/@lead
// terminals are bundle-first per ResolveIn. Without an explicit "*", the
// caller's harness lightweight default (see tinyDefaultTier) is returned as
// a concrete TierResolution with Model/Effort and no bundle, or, when the
// harness has no such default, the graph's small fallback; both key on
// ctx.CallerHarness alone. A malformed graph is refused rather than silently
// defaulted, and an explicit route that fails to resolve returns its error
// without retrying another harness or default.
func (g *TierGraph) ResolveDecisionIn(ctx TierContext) (TierResolution, error) {
	callerHarness := ctx.CallerHarness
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
		return g.walkMode(DecisionTierRole, size, ctx, tierWalkDecisionEntry)
	}
	if tier, ok := tinyDefaultTier(callerHarness); ok {
		return TierResolution{Token: token, Harness: tier.Backend, Size: size, Model: tier.Model, Effort: tier.Effort}, nil
	}
	return g.ResolveIn(size, ctx)
}
