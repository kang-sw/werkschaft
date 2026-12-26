package wsagent

import (
	"os"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsrsrc"
)

// shippedWorkflowModeRoles converts the REAL shipped tier-role declarations
// (35 playbooks) the same way the daemon's packaged conversion does, plus
// the synthetic decision role offered in every mode. It fails loudly if the
// shipped tree drifts from the pinned count instead of silently testing a
// subset.
func shippedWorkflowModeRoles(t *testing.T) ([]wsconfig.TierRole, map[string]wsconfig.TierRole) {
	t.Helper()
	declared, err := wsrsrc.TierRoles(os.DirFS("../../../agents-plugin-wsflow/rsrc"))
	if err != nil {
		t.Fatal(err)
	}
	if len(declared) != 35 {
		t.Fatalf("shipped tier-role declarations = %d, want 35", len(declared))
	}
	roles := make([]wsconfig.TierRole, 0, len(declared)+1)
	byName := map[string]wsconfig.TierRole{}
	for _, d := range declared {
		role := wsconfig.TierRole{
			Name:   d.Role,
			Parent: d.Parent,
			Size:   wsconfig.NormalizedTier(d.Size),
			Modes:  append([]string(nil), d.Modes...),
			Hidden: d.Hidden,
		}
		roles = append(roles, role)
		byName[role.Name] = role
	}
	var decisionModes []string
	for _, spec := range wsflowmode.List() {
		decisionModes = append(decisionModes, string(spec.ID))
	}
	decision := wsconfig.TierRole{
		Name:  wsconfig.DecisionTierRole,
		Size:  wsconfig.SingleSlotNominalTier(wsconfig.DecisionTierRole),
		Modes: decisionModes,
	}
	roles = append(roles, decision)
	byName[decision.Name] = decision
	return roles, byName
}

// shippedVanillaRoles is the exact role set discoverable under vanilla: the
// 9 user-facing shared roles plus compaction-summary and the two internal
// worker-supervisor stages (the synthetic decision role is offered in both
// modes separately).
var shippedVanillaRoles = map[string]bool{
	"playbook-explore":         true,
	"file-editor":              true,
	"mockup-writer":            true,
	"ops-runner":               true,
	"prose-writer":             true,
	"playbook-web-research":    true,
	"whiteboard-executor":      true,
	"whiteboard-explore":       true,
	"wsflow-guide":             true,
	"compaction-summary":       true,
	"worker-supervisor-alert":  true,
	"worker-supervisor-triage": true,
}

// Real shipped roles through actual agent.tiers discovery under mutable
// workflow.mode toggles: file-editor (and every shared/internal role) is
// offered in both modes, every software-engineering role leaves vanilla
// discovery, and explicit/stored/bundle references to a filtered role
// still spawn (filtering is discovery, not permission).
func TestAgentTiersShippedRolesWorkflowModeToggles(t *testing.T) {
	t.Parallel()
	roles, byName := shippedWorkflowModeRoles(t)
	if len(shippedVanillaRoles) != 12 {
		t.Fatalf("vanilla role pin = %d roles, want the exact 12", len(shippedVanillaRoles))
	}
	h := routingHarnessWithRoles(t, roles)
	keys := &workflowModeKeys{fakeKeys: h.keys, values: map[string]string{}}
	h.runner.opts.Keys = keys
	setTierRouting(t, h.config.Config, `{
		"nodes":{"mine":{"*":"ticket-worker:*"}},
		"bundles":{"note-bundle":{"harness":"claude","model":"claude-medium","effort":"low"}}
	}`)
	caller := h.leadCaller()
	caller.PolicyKey = "shipped-mode-lead-key"

	token := func(role wsconfig.TierRole) string {
		return role.Name + ":" + role.Size
	}

	// wsflow (builtin default, nothing stored): file-editor and a SW role
	// are both offered with their shipped effective modes.
	routes := workflowModeRoutes(t, h, caller)
	requireRouteModes(t, routes, token(byName["file-editor"]), []string{"vanilla", "wsflow"})
	requireRouteModes(t, routes, token(byName["ticket-worker"]), []string{"wsflow"})
	requireRouteModes(t, routes, token(byName[wsconfig.DecisionTierRole]), []string{"wsflow", "vanilla"})

	// Global vanilla: exactly the 12 shared/internal playbook roles (plus
	// the mode-agnostic decision role, groups, user nodes and bundles)
	// remain discoverable; every SW-only role is filtered out.
	setWorkflowMode(t, caller.Config, wsconfig.ScopeGlobal, "vanilla")
	routes = workflowModeRoutes(t, h, caller)
	for name, role := range byName {
		if name == wsconfig.DecisionTierRole {
			requireRouteModes(t, routes, token(role), []string{"wsflow", "vanilla"})
			continue
		}
		if shippedVanillaRoles[name] {
			requireRouteModes(t, routes, token(role), []string{"vanilla", "wsflow"})
		} else {
			requireRouteAbsent(t, routes, token(role))
		}
	}
	requireRouteModes(t, routes, "implement:medium", nil)
	requireRouteModes(t, routes, "mine:small", nil)

	// Filtering is discovery only: an explicit filtered SW role, a stored
	// user-node pointer to one, and a bundle still spawn under vanilla.
	if got := h.spawnBinding(caller, "ticket-worker:medium"); got.Model != "claude-medium" {
		t.Fatalf("explicit SW role in vanilla = %+v", got)
	}
	if got := h.spawnBinding(caller, "mine:medium"); got.Model != "claude-medium" {
		t.Fatalf("stored user-node pointer in vanilla = %+v", got)
	}
	if got := h.spawnBinding(caller, "note-bundle"); got.Model != "claude-medium" {
		t.Fatalf("bundle in vanilla = %+v", got)
	}
	if got := h.spawnBinding(caller, "file-editor:small"); got.Model != "claude-small" {
		t.Fatalf("file-editor in vanilla = %+v", got)
	}

	// Toggling back to wsflow restores SW discovery; file-editor stays.
	setWorkflowMode(t, caller.Config, wsconfig.ScopeGlobal, "wsflow")
	routes = workflowModeRoutes(t, h, caller)
	requireRouteModes(t, routes, token(byName["file-editor"]), []string{"vanilla", "wsflow"})
	requireRouteModes(t, routes, token(byName["ticket-worker"]), []string{"wsflow"})

	// A hand-edited unknown stored mode falls back to wsflow discovery
	// instead of wedging or emptying the listing.
	setWorkflowMode(t, caller.Config, wsconfig.ScopeGlobal, "bogus")
	if got := h.runner.callerWorkflowMode(caller); got != "wsflow" {
		t.Fatalf("invalid stored mode resolves to %q, want wsflow", got)
	}
	routes = workflowModeRoutes(t, h, caller)
	requireRouteModes(t, routes, token(byName["file-editor"]), []string{"vanilla", "wsflow"})
	requireRouteModes(t, routes, token(byName["ticket-worker"]), []string{"wsflow"})
}
