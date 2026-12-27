package wsagent

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// A hidden packaged role (the deprecated implementer redirect) is omitted
// from agent.tiers Routes, even when a stored value overlays it or points
// at it, while an explicit tier and stored references keep resolving.
func TestAgentTiersOmitsHiddenRoleButResolvesIt(t *testing.T) {
	t.Parallel()
	h := routingHarnessWithRoles(t, []wsconfig.TierRole{
		{Name: "implementer", Parent: "implement:*", Size: "medium", Hidden: true},
		{Name: "delegate-implementer", Parent: "implement:*", Size: "medium"},
	})
	caller := h.leadCaller()

	routes := workflowModeRoutes(t, h, caller)
	requireRouteAbsent(t, routes, "implementer:medium")
	requireRouteModes(t, routes, "delegate-implementer:medium", []string{"wsflow"})
	if got := h.spawnBinding(caller, "implementer:medium"); got.Model == "" {
		t.Fatalf("explicit hidden role = %+v, want a binding", got)
	}

	setTierRouting(t, h.config.Config, `{
		"nodes":{"implementer":{"*":"note-bundle"},"mine":{"*":"implementer:*"}},
		"bundles":{"note-bundle":{"harness":"claude","model":"claude-medium","effort":"low"}}
	}`)
	routes = workflowModeRoutes(t, h, caller)
	for token := range routes {
		if name, _, _ := strings.Cut(token, ":"); name == "implementer" {
			t.Fatalf("overlaid hidden role listed as %q: %v", token, routeTokens(routes))
		}
	}
	requireRouteModes(t, routes, "mine:small", nil)
	for _, tier := range []string{"implementer:large", "mine:small"} {
		if got := h.spawnBinding(caller, tier); got.Model != "claude-medium" {
			t.Fatalf("%s through the stored overlay = %+v, want claude-medium", tier, got)
		}
	}
}
