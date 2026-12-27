package wsagent

import (
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsrsrc"
)

// TierRoleFromPlaybook converts one playbook tier-role declaration into the
// routing graph's role node.
//
// Modes is in-memory discovery metadata only: declared playbook modes ride the
// internal carrier into the graph (which defaults an empty set to [wsflow] and
// rejects unknown mode IDs) and are never serialized into the persisted
// agent.tier_routing schema. Hidden rides the same carrier: the node stays in
// the graph, and only discovery listings omit it.
func TierRoleFromPlaybook(d wsrsrc.PlaybookTierRole) wsconfig.TierRole {
	return wsconfig.TierRole{Name: d.Role, Parent: d.Parent, Size: wsconfig.NormalizedTier(d.Size), Modes: append([]string(nil), d.Modes...), Hidden: d.Hidden}
}

// TierRolesFromPlaybooks converts a resource tree's tier-role declarations
// into the routing graph's packaged role nodes, appending the synthetic
// decision role unless a playbook declares it.
func TierRolesFromPlaybooks(declared []wsrsrc.PlaybookTierRole) []wsconfig.TierRole {
	roles := make([]wsconfig.TierRole, 0, len(declared)+1)
	seenDecision := false
	for _, d := range declared {
		if d.Role == wsconfig.DecisionTierRole {
			seenDecision = true
		}
		roles = append(roles, TierRoleFromPlaybook(d))
	}
	// The shared lightweight decision role has no playbook; register it once
	// synthetically (wsrsrc inventory stays playbook-only). Its size is the
	// single-slot nominal tier, so listings show it at that one size. It is
	// shared internal runtime available in every mode: unlike a playbook role
	// it carries no mode-specific instructions, so discovery offers it under
	// wsflow and vanilla (and any future mode, via the registry list) alike.
	if !seenDecision {
		modeSpecs := wsflowmode.List()
		decisionModes := make([]string, 0, len(modeSpecs))
		for _, spec := range modeSpecs {
			decisionModes = append(decisionModes, string(spec.ID))
		}
		roles = append(roles, wsconfig.TierRole{Name: wsconfig.DecisionTierRole, Size: wsconfig.SingleSlotNominalTier(wsconfig.DecisionTierRole), Modes: decisionModes})
	}
	return roles
}
