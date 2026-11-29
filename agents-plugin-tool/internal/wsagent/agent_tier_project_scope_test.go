// agent_tier_project_scope_test.go holds agent.spawn and agent.tiers tests for
// a project-scope agent.tier_routing and for the slot-backend contract: a
// harness's agents.tier slot is reported and launched on that harness.
package wsagent

import (
	"encoding/json"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func setProjectTierRouting(t *testing.T, cfg wsconfig.Options, raw string) {
	t.Helper()
	resolver := wsconfig.NewResolver(cfg, nil, nil, nil)
	if err := resolver.SetStructured(wsconfig.ItemAgentTierRouting, json.RawMessage(raw), wsconfig.ScopeProject); err != nil {
		t.Fatal(err)
	}
}

// A project routing replaces the global graph whole where agent.spawn and
// agent.tiers run: the routes it defines apply, the global pointers it does
// not repeat do not, and removing it restores the global graph.
func TestAgentSpawnAndTiersUseProjectTierRoutingOverGlobal(t *testing.T) {
	h := routingHarness(t)
	setTierRouting(t, h.config.Config, `{"nodes":{"review":{"*":"codex.*"}}}`)
	lead := h.leadCaller()
	if got := h.spawnBinding(lead, "ticket-reviewer-design:small"); got.Backend != BackendCodex {
		t.Fatalf("global routing: %+v", got)
	}

	// The project graph points implement at codex and says nothing of review:
	// review falls back to the packaged default (the caller's harness).
	setProjectTierRouting(t, h.config.Config, `{"nodes":{"implement":{"*":"codex.*"}}}`)
	if got := h.spawnBinding(lead, "ticket-worker:small"); got.Backend != BackendCodex || got.Model != "codex-small" {
		t.Fatalf("project route not used by spawn: %+v", got)
	}
	if got := h.spawnBinding(lead, "ticket-reviewer-design:small"); got.Backend != BackendClaude {
		t.Fatalf("global pointer merged into the project graph: %+v", got)
	}
	tiers, err := h.runner.AgentTiers(lead)
	if err != nil || tiers.Routing == nil || tiers.Routing.Error != "" {
		t.Fatalf("AgentTiers = %+v, %v", tiers, err)
	}
	routes := map[string]AgentRouteEntry{}
	for _, e := range tiers.Routing.Routes {
		routes[e.Tier] = e
	}
	if e := routes["ticket-worker:medium"]; e.Trace != "ticket-worker:medium -> implement:medium -> codex.medium" {
		t.Fatalf("agent.tiers ignores the project graph: %+v", e)
	}
	if e := routes["ticket-reviewer-design:large"]; e.Trace != "ticket-reviewer-design:large -> review:large -> large -> claude.large" {
		t.Fatalf("agent.tiers merged the global graph: %+v", e)
	}

	// An invalid project value is the listing's error; it never falls back to
	// the valid global one.
	setProjectTierRouting(t, h.config.Config, `{"nodes":{"review":{"*":"nosuch:*"}}}`)
	tiers, err = h.runner.AgentTiers(lead)
	if err != nil || tiers.Routing == nil || tiers.Routing.Error == "" {
		t.Fatalf("invalid project graph listing = %+v, %v", tiers, err)
	}

	resolver := wsconfig.NewResolver(h.config.Config, nil, nil, nil)
	if err := resolver.UnsetStructured(wsconfig.ItemAgentTierRouting, wsconfig.ScopeProject); err != nil {
		t.Fatal(err)
	}
	if got := h.spawnBinding(lead, "ticket-reviewer-design:small"); got.Backend != BackendCodex {
		t.Fatalf("global routing not restored after the project reset: %+v", got)
	}
}

// The slot binding names the harness agent.spawn launches. werk keeps an
// omitted stored backend for a vendor-prefixed model (it is not read as
// claude), and a legacy slot whose stored backend names another harness still
// reports its own.
func TestHarnessSlotNamesTheHarnessSpawnLaunches(t *testing.T) {
	h := routingHarness(t)
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(h.config.Config, "small", "", "anthropic/claude-haiku-4.5", BackendWerk, "low"); err != nil {
		t.Fatal(err)
	}
	cfg, err := wsconfig.LoadAgentTierConfig(h.config.Config)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Agents.ModelAliases["small"][BackendWerk].Backend; got != "" {
		t.Fatalf("werk.small stored backend = %q, want it omitted", got)
	}
	resolver := NewTierBindingResolver(h.config.Config)
	slot, err := resolver.harnessSlot(BackendWerk, "small")
	if err != nil || slot.Backend != BackendWerk || slot.Model != "anthropic/claude-haiku-4.5" {
		t.Fatalf("werk slot = %+v, %v", slot, err)
	}
	// The spawn runs on werk with that model, not on claude.
	pi := LeadCaller(leadParent.ReplyID, h.root, BackendWerk, h.config.Config)
	if got := h.spawnBinding(pi, "small"); got.Backend != BackendWerk || got.Model != "anthropic/claude-haiku-4.5" {
		t.Fatalf("werk small spawn = %+v", got)
	}
	if got := h.spawnBinding(h.leadCaller(), "werk.small"); got.Backend != BackendWerk || got.Model != "anthropic/claude-haiku-4.5" {
		t.Fatalf("explicit werk.small spawn = %+v", got)
	}
}
