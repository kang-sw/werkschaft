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
// decision and prepare roles unless a playbook declares them.
func TierRolesFromPlaybooks(declared []wsrsrc.PlaybookTierRole) []wsconfig.TierRole {
	roles := make([]wsconfig.TierRole, 0, len(declared)+2)
	seen := map[string]bool{}
	for _, d := range declared {
		seen[d.Role] = true
		roles = append(roles, TierRoleFromPlaybook(d))
	}
	// These shared internal runtime roles have no playbook; register each once
	// synthetically (wsrsrc inventory stays playbook-only). Unlike a playbook
	// role they carry no mode-specific instructions, so discovery offers them
	// under wsflow and vanilla (and any future mode, via the registry list)
	// alike. decision is single-slot, so listings show it at its nominal tier;
	// prepare is multi-slot and small is only its nominal size.
	for _, role := range []wsconfig.TierRole{
		{Name: wsconfig.DecisionTierRole, Size: wsconfig.SingleSlotNominalTier(wsconfig.DecisionTierRole)},
		{Name: wsconfig.PrepareTierRole, Size: "small"},
	} {
		if seen[role.Name] {
			continue
		}
		for _, spec := range wsflowmode.List() {
			role.Modes = append(role.Modes, string(spec.ID))
		}
		roles = append(roles, role)
	}
	return roles
}
