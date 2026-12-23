// agent_tier_project_scope_test.go holds agent.spawn and agent.tiers tests for
// a project-scope agent.tier_routing and for the slot-backend contract: a
// harness's agents.tier slot is reported and launched on that harness.
package wsagent

import (
	"encoding/json"
	"os/exec"
	"strings"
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
	t.Parallel()
	h := routingHarness(t)
	// The project anchor stands for a clone root: initialize it as a Git
	// repository so workflow-mode discovery treats the workspace as
	// Git-backed (a plain folder would filter the default-mode roles
	// out of agent.tiers, which this routing test does not exercise).
	cmd := exec.Command("git", "init")
	cmd.Dir = h.root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init project root: %v\n%s", err, out)
	}
	h.config.Config.RepoRoot = h.root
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

	// An unmatched Project target fails the affected token only.
	setProjectTierRouting(t, h.config.Config, `{"nodes":{"review":{"*":"nosuch:*"}}}`)
	tiers, err = h.runner.AgentTiers(lead)
	if err != nil || tiers.Routing == nil || tiers.Routing.Error != "" {
		t.Fatalf("invalid project graph listing = %+v, %v", tiers, err)
	}
	found := false
	for _, route := range tiers.Routing.Routes {
		if route.Tier == "ticket-reviewer-design:large" {
			found = strings.Contains(route.Error, "nosuch")
		}
	}
	if !found {
		t.Fatalf("dangling route missing from %+v", tiers.Routing.Routes)
	}

	resolver := wsconfig.NewResolver(h.config.Config, nil, nil, nil)
	if err := resolver.UnsetStructured(wsconfig.ItemAgentTierRouting, wsconfig.ScopeProject); err != nil {
		t.Fatal(err)
	}
	if got := h.spawnBinding(lead, "ticket-reviewer-design:small"); got.Backend != BackendCodex {
		t.Fatalf("global routing not restored after the project reset: %+v", got)
	}
}

// A project routing's "bare" map re-points a bare size off the caller's
// harness on every agent.spawn and agent.tiers path, while an explicit
// <harness>.<size> stays untouched and removing the project value restores the
// caller-harness behaviour.
func TestAgentSpawnAndTiersUseProjectBareRouting(t *testing.T) {
	t.Parallel()
	h := routingHarness(t)
	h.config.Config.RepoRoot = h.root
	pi := LeadCaller(leadParent.ReplyID, h.root, BackendWerk, h.config.Config)
	if got := h.spawnBinding(pi, "large"); got.Backend != BackendWerk {
		t.Fatalf("before routing, werk caller large = %+v", got)
	}

	setProjectTierRouting(t, h.config.Config, `{"bare":{"large":"codex.large"}}`)
	if got := h.spawnBinding(pi, "large"); got.Backend != BackendCodex || got.Model != "codex-large" {
		t.Fatalf("bare large not routed by spawn: %+v", got)
	}
	// The role chain ends at the bare size, so role tiers follow it.
	if got := h.spawnBinding(pi, "ticket-reviewer-design:large"); got.Backend != BackendCodex || got.Model != "codex-large" {
		t.Fatalf("role tier ignores the bare route: %+v", got)
	}
	// An unlisted size and an explicit dotted token are untouched.
	if got := h.spawnBinding(pi, "small"); got.Backend != BackendWerk {
		t.Fatalf("unlisted bare small was re-pointed: %+v", got)
	}
	if got := h.spawnBinding(pi, "claude.large"); got.Backend != BackendClaude {
		t.Fatalf("explicit claude.large was re-pointed: %+v", got)
	}

	tiers, err := h.runner.AgentTiers(pi)
	if err != nil || tiers.Routing == nil || tiers.Routing.Error != "" {
		t.Fatalf("AgentTiers = %+v, %v", tiers, err)
	}
	if len(tiers.Routing.Bare) != 1 || tiers.Routing.Bare[0].Tier != "large" || tiers.Routing.Bare[0].Harness != BackendCodex || tiers.Routing.Bare[0].Model != "codex-large" {
		t.Fatalf("routing.bare = %+v", tiers.Routing.Bare)
	}
	native := map[string]AgentTierEntry{}
	for _, e := range tiers.Native {
		native[e.Tier] = e
	}
	if e := native["large"]; e.Model != "codex-large" {
		t.Fatalf("agent.tiers native large does not follow the bare route: %+v", e)
	}

	resolver := wsconfig.NewResolver(h.config.Config, nil, nil, nil)
	if err := resolver.UnsetStructured(wsconfig.ItemAgentTierRouting, wsconfig.ScopeProject); err != nil {
		t.Fatal(err)
	}
	if got := h.spawnBinding(pi, "large"); got.Backend != BackendWerk {
		t.Fatalf("bare routing not removed by the project reset: %+v", got)
	}
	if tiers, err = h.runner.AgentTiers(pi); err != nil || tiers.Routing == nil || len(tiers.Routing.Bare) != 0 {
		t.Fatalf("routing.bare after reset = %+v, %v", tiers.Routing, err)
	}
}

// The slot binding names the harness agent.spawn launches. werk keeps an
// omitted stored backend for a vendor-prefixed model (it is not read as
// claude), and a legacy slot whose stored backend names another harness still
// reports its own.
func TestHarnessSlotNamesTheHarnessSpawnLaunches(t *testing.T) {
	t.Parallel()
	h := routingHarness(t)
	h.config.Config.RepoRoot = h.root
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
