// explore_delegation.go bounds explore sub-delegation to one depth: a
// medium-or-larger explorer spawned by a non-explore caller may launch
// explore:small helpers through agent.spawn_playbook, and nothing else
// (ticket 261213, decisions (3814), (8760), (8761)).
package wsagent

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
)

// ExplorePlaybookStem names the only playbook whose holders may delegate
// under a scoped marker.
const ExplorePlaybookStem = "explore"

// ExploreDelegateSize is the only resolved size an explore holder may spawn.
const ExploreDelegateSize = "small"

// ExploreDelegateTarget is the only child spec an explore holder may spawn.
const ExploreDelegateTarget = ExplorePlaybookStem + ":" + ExploreDelegateSize

// exploreDelegateMinSize is the smallest holder size that may delegate.
const exploreDelegateMinSize = "medium"

// PlaybookExploreDelegateScopeMarker is the scoped marker line a delegating
// explore render adds beside PlaybookNoDelegatesMarker. A runner that knows
// it keeps only agent.spawn_playbook in the profile; an older runner matches
// only the retained legacy line and strips every spawn tool (fail-safe
// downgrade, T0). It is never the bare delegates=true form.
const PlaybookExploreDelegateScopeMarker = "<!-- ws:playbook delegate-scope=" + ExploreDelegateTarget + " -->"

// PlaybookDelegateScopeMarker returns the scoped marker line for a playbook
// stem declaring target, or "" when this runner would not honor that scope.
// The renderer consults it so it never emits delegation wording the runner
// would not admit.
func PlaybookDelegateScopeMarker(stem, target string) string {
	if stem != ExplorePlaybookStem || target != ExploreDelegateTarget {
		return ""
	}
	return PlaybookExploreDelegateScopeMarker
}

// HolderPlaybook is the playbook stem recorded for a token holder caller
// (Record.Playbook), "" for a lead. Renderers use it only to deny
// delegation wording to explore-held callers.
func (c AgentCaller) HolderPlaybook() string {
	if c.holder == nil {
		return ""
	}
	return c.holder.Playbook
}

// exploreDelegateScopePrompt reports whether a system prompt carrying
// PlaybookNoDelegatesMarker also carries the explore scoped marker for an
// explore playbook. The scope relaxes only agent.spawn_playbook.
func exploreDelegateScopePrompt(system string, lines []string) bool {
	if !slices.Contains(lines, PlaybookExploreDelegateScopeMarker) {
		return false
	}
	stem, _, ok := ParsePlaybookMeta(system)
	return ok && stem == ExplorePlaybookStem
}

func exploreDelegationRefusal(tool, detail string) error {
	return &requestError{status: http.StatusForbidden, msg: fmt.Sprintf(
		"%s: an explore conversation may spawn only %s helpers through %s; %s", tool, ExploreDelegateTarget, AgentSpawnPlaybookTool, detail)}
}

// checkExploreDelegation is the admission half of the explore boundary. It
// is deny-only and applies only to a holder whose Record.Playbook is
// explore: a deliberate exception to the rule that display identity never
// takes part in admission. The resolved child size is checked separately by
// checkExploreDelegateSize once tier routing has run.
func (r *Runner) checkExploreDelegation(caller AgentCaller, tool string, level PermissionLevel, playbook *agentPlaybookLaunch, member *collectionMember) error {
	h := caller.holder
	if h == nil || h.Playbook != ExplorePlaybookStem {
		return nil
	}
	switch {
	case tierRank(h.Tier) < tierRank(exploreDelegateMinSize):
		return exploreDelegationRefusal(tool, fmt.Sprintf("this explorer's own tier %q is below %s, so it is a leaf and spawns none", h.Tier, exploreDelegateMinSize))
	case r.exploreHeldHolder(*h):
		return exploreDelegationRefusal(tool, "this explorer was itself spawned by an explorer, so it is a leaf and spawns none")
	case member != nil:
		// Defense in depth; AgentSpawnBatch refuses explore holders first.
		return exploreDelegationRefusal(tool, AgentSpawnBatchTool+" members are not admitted")
	case playbook == nil:
		return exploreDelegationRefusal(tool, "a raw agent.spawn child is not admitted")
	case playbook.ref.Stem != ExplorePlaybookStem:
		return exploreDelegationRefusal(tool, fmt.Sprintf("playbook %q is not admitted", playbook.ref.Stem))
	case level != PermissionReadOnly:
		// Helpers never widen past read-only, whatever the explorer's own level.
		return exploreDelegationRefusal(tool, fmt.Sprintf("authority must be %s; got %s", PermissionReadOnly, level))
	}
	return nil
}

// checkExploreBatch refuses agent.spawn_batch from an explore holder as a
// whole: a non-collecting batch launches its items without a collection
// member, so the per-item member check alone would not see them.
func checkExploreBatch(caller AgentCaller) error {
	if h := caller.holder; h == nil || h.Playbook != ExplorePlaybookStem {
		return nil
	}
	return exploreDelegationRefusal(AgentSpawnBatchTool, AgentSpawnBatchTool+" is not admitted")
}

// checkExploreDelegateSize refuses an explore holder's child whose resolved
// size (after the default tier, any override and any group routing) is not
// ExploreDelegateSize.
func checkExploreDelegateSize(caller AgentCaller, tool, bare string) error {
	if h := caller.holder; h == nil || h.Playbook != ExplorePlaybookStem {
		return nil
	}
	if strings.TrimSpace(bare) != ExploreDelegateSize {
		return exploreDelegationRefusal(tool, fmt.Sprintf("the child resolves to size %q", bare))
	}
	return nil
}

// exploreHeldHolder reports whether rec's own parent is an explore
// conversation. An untraceable conversation parent counts as one (fail
// closed); a lead parent never does.
func (r *Runner) exploreHeldHolder(rec Record) bool {
	if rec.Parent == nil || rec.Parent.Kind != ParentConversation {
		return false
	}
	parent, ok := r.memoryRecordOf(rec.Parent.ReplyID)
	return !ok || parent.Playbook == ExplorePlaybookStem
}
