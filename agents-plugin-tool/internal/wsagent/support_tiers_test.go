package wsagent

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

// The new-session dialog's named-tier picker reads the routing graph's
// bundles from the choices answer, resolved by the daemon as agent.spawn
// resolves a bare bundle name.
func TestSupportChoicesListNamedTiers(t *testing.T) {
	t.Parallel()
	h := routingHarness(t)
	s := NewSupport(SupportOptions{Runner: h.runner, Dir: t.TempDir(), Config: h.config.Config})
	if ans := s.Choices(context.Background()); ans.Tiers == nil || len(ans.Tiers) != 0 || ans.TiersError != "" {
		t.Fatalf("no routing: tiers %#v, error %q", ans.Tiers, ans.TiersError)
	}
	setTierRouting(t, h.config.Config, `{"bundles":{"discussion":{"harness":"codex","model":"codex-thinking","effort":"high"},"agy-deep":{"harness":"agy","model":"claude-opus-4-6-thinking"}}}`)
	ans := s.Choices(context.Background())
	want := []SupportTier{
		{Name: "agy-deep", Bundle: "agy-deep", Trace: "agy-deep", Harness: "agy", Model: "claude-opus-4-6-thinking"},
		{Name: "discussion", Bundle: "discussion", Trace: "discussion", Harness: "codex", Model: "codex-thinking", Effort: "high"},
	}
	if ans.TiersError != "" || !reflect.DeepEqual(ans.Tiers, want) {
		t.Fatalf("tiers = %#v (error %q), want %#v", ans.Tiers, ans.TiersError, want)
	}

	// An unusable stored graph lists no presets and says why; the launch
	// fields stay usable by hand.
	setTierRouting(t, h.config.Config, `{"nodes":{"a":{"*":"b:*"},"b":{"*":"a:*"}}}`)
	ans = s.Choices(context.Background())
	if len(ans.Tiers) != 0 || !strings.Contains(ans.TiersError, "cycle") || len(ans.Harnesses) == 0 {
		t.Fatalf("invalid graph: tiers %#v, error %q", ans.Tiers, ans.TiersError)
	}
}

func TestMultiBundleTierConsumers(t *testing.T) {
	t.Parallel()
	h := routingHarness(t)
	cfg := h.config.Config
	reg := h.runner.opts.Backends[BackendClaude]
	reg.LeadProfile = "test-lead"
	h.runner.opts.Backends[BackendClaude] = reg
	setTierRouting(t, cfg, `{"bundles":{"budget":{"slots":{"small":{"harness":"claude","model":"quick"},"medium":{"harness":"claude","model":"balanced"}}}}}`)
	lead := h.leadCaller()
	if got := h.spawnBinding(lead, "budget:small"); got.Model != "quick" || got.Tier != "small" {
		t.Fatalf("pinned spawn = %+v", got)
	}
	if got := h.spawnBinding(lead, "budget:large"); got.Model != "claude-large" || got.Tier != "large" {
		t.Fatalf("caller sink spawn = %+v", got)
	}
	for _, token := range []string{"budget", "budget:*"} {
		_, err := h.runner.AgentSpawn(lead, AgentSpawnRequest{Prompt: "x", Tier: token, Authority: "read-only"})
		if err == nil || !strings.Contains(err.Error(), "budget:small") {
			t.Errorf("direct %q: %v", token, err)
		}
	}
	tiers, err := h.runner.AgentTiers(lead)
	if err != nil || tiers.Routing == nil {
		t.Fatalf("agent.tiers = %+v, %v", tiers, err)
	}
	support := NewSupport(SupportOptions{Runner: h.runner, Dir: t.TempDir(), Config: cfg})
	var listed, choices, companion []string
	for _, entry := range tiers.Routing.Bundles {
		listed = append(listed, entry.Tier)
	}
	for _, entry := range support.Choices(context.Background()).Tiers {
		choices = append(choices, entry.Name)
	}
	for _, entry := range h.runner.CompanionTierOptions(cfg) {
		if entry.Kind == CompanionTierKindBundle {
			companion = append(companion, entry.Value)
		}
	}
	want := []string{"budget:small", "budget:medium"}
	for name, got := range map[string][]string{"agent.tiers": listed, "new-session": choices, "companion": companion} {
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
	}
	if res := h.runner.ResolveCompanionTier(cfg, "budget", "large"); !strings.Contains(res.FallbackReason, "budget:small") {
		t.Fatalf("stored bare companion bundle = %+v", res)
	}
}
