package wsagent

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

// An unusable graph lists no native tiers either.
func TestSupportChoicesInvalidGraphHasNoNativeTiers(t *testing.T) {
	t.Parallel()
	h := routingHarness(t)
	s := NewSupport(SupportOptions{Runner: h.runner, Dir: t.TempDir(), Config: h.config.Config})
	setTierRouting(t, h.config.Config, `{"nodes":{"a":{"*":"b:*"},"b":{"*":"a:*"}}}`)
	ans := s.Choices(context.Background())
	if ans.Tiers == nil || len(ans.Tiers) != 0 || ans.TiersError == "" {
		t.Fatalf("tiers %#v, error %q", ans.Tiers, ans.TiersError)
	}
}

// The new-session dialog's named-tier picker reads the routing graph's
// bundles from the choices answer, resolved by the daemon as agent.spawn
// resolves a bare bundle name.
func TestSupportChoicesListNamedTiers(t *testing.T) {
	t.Parallel()
	h := routingHarness(t)
	s := NewSupport(SupportOptions{Runner: h.runner, Dir: t.TempDir(), Config: h.config.Config})
	if ans := s.Choices(context.Background()); ans.Tiers == nil || ans.TiersError != "" {
		t.Fatalf("no routing: tiers %#v, error %q", ans.Tiers, ans.TiersError)
	} else {
		for _, tier := range ans.Tiers {
			if tier.Group != SupportTierGroupNative {
				t.Fatalf("no routing: non-native tier %#v", tier)
			}
		}
	}
	setTierRouting(t, h.config.Config, `{"bundles":{"discussion":{"harness":"codex","model":"codex-thinking","effort":"high"},"agy-deep":{"harness":"agy","model":"claude-opus-4-6-thinking"}}}`)
	ans := s.Choices(context.Background())
	want := []SupportTier{
		{Group: SupportTierGroupBundle, Name: "agy-deep", Bundle: "agy-deep", Trace: "agy-deep", Harness: "agy", Model: "claude-opus-4-6-thinking"},
		{Group: SupportTierGroupBundle, Name: "discussion", Bundle: "discussion", Trace: "discussion", Harness: "codex", Model: "codex-thinking", Effort: "high"},
	}
	var bundles []SupportTier
	for _, tier := range ans.Tiers {
		if tier.Group == SupportTierGroupBundle {
			bundles = append(bundles, tier)
		}
	}
	if ans.TiersError != "" || !reflect.DeepEqual(bundles, want) {
		t.Fatalf("bundle tiers = %#v (error %q), want %#v", bundles, ans.TiersError, want)
	}

	// An unusable stored graph lists no presets and says why; the launch
	// fields stay usable by hand.
	setTierRouting(t, h.config.Config, `{"nodes":{"a":{"*":"b:*"},"b":{"*":"a:*"}}}`)
	ans = s.Choices(context.Background())
	if ans.Tiers == nil || len(ans.Tiers) != 0 || !strings.Contains(ans.TiersError, "cycle") || len(ans.Harnesses) == 0 {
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
		if entry.Group == SupportTierGroupBundle {
			choices = append(choices, entry.Name)
		}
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

// nativeTiers returns the native entries of a choices answer.
func nativeTiers(tiers []SupportTier) []SupportTier {
	var out []SupportTier
	for _, tier := range tiers {
		if tier.Group == SupportTierGroupNative {
			out = append(out, tier)
		}
	}
	return out
}

// Native harness tiers follow the bundles, ordered by the choices' lead
// harness order then wsconfig.TierSizes, carry no bundle, and resolve to the
// harness's concrete binding.
func TestSupportChoicesNativeTiers(t *testing.T) {
	t.Parallel()
	h := routingHarness(t)
	reg := h.runner.opts.Backends[BackendCodex]
	reg.LeadProfile = "test-lead"
	h.runner.opts.Backends[BackendCodex] = reg
	creg := h.runner.opts.Backends[BackendClaude]
	creg.LeadProfile = "test-lead"
	h.runner.opts.Backends[BackendClaude] = creg
	s := NewSupport(SupportOptions{Runner: h.runner, Dir: t.TempDir(), Config: h.config.Config})

	// Native-only: no bundles configured.
	ans := s.Choices(context.Background())
	var leads []string
	for _, hs := range ans.Harnesses {
		if hs.Lead {
			leads = append(leads, hs.Harness)
		}
	}
	if len(leads) == 0 || ans.TiersError != "" {
		t.Fatalf("leads %v, error %q", leads, ans.TiersError)
	}
	var wantNames []string
	for _, lead := range leads {
		for _, size := range []string{"small", "medium", "large", "xlarge"} {
			wantNames = append(wantNames, lead+"."+size)
		}
	}
	var gotNames []string
	for _, tier := range ans.Tiers {
		gotNames = append(gotNames, tier.Name)
		if tier.Group != SupportTierGroupNative || tier.Bundle != "" || tier.TierBundleTier != "" {
			t.Fatalf("native-only tier = %#v", tier)
		}
	}
	if !reflect.DeepEqual(gotNames, wantNames) {
		t.Fatalf("native names = %v, want %v", gotNames, wantNames)
	}
	for _, tier := range ans.Tiers {
		if tier.Name == "codex.small" && (tier.Harness != "codex" || tier.Model != "codex-small" || tier.Effort != "low" || tier.Error != "") {
			t.Fatalf("codex.small = %#v", tier)
		}
		if tier.Harness == "" && tier.Error == "" {
			t.Fatalf("tier %q neither resolved nor failed: %#v", tier.Name, tier)
		}
	}

	// Bundles come first, then natives.
	setTierRouting(t, h.config.Config, `{"bundles":{"discussion":{"harness":"codex","model":"codex-thinking","effort":"high"}}}`)
	ans = s.Choices(context.Background())
	if len(ans.Tiers) != 1+len(wantNames) || ans.Tiers[0].Group != SupportTierGroupBundle || ans.Tiers[0].Name != "discussion" {
		t.Fatalf("tiers = %#v", ans.Tiers)
	}
	for i, tier := range ans.Tiers[1:] {
		if tier.Group != SupportTierGroupNative || tier.Name != wantNames[i] {
			t.Fatalf("tier %d = %#v, want native %s", i+1, tier, wantNames[i])
		}
	}

	// A disabled harness lists no native tiers.
	setDisabledHarnessPolicy(t, h.config.Config, BackendCodex)
	remaining := nativeTiers(s.Choices(context.Background()).Tiers)
	if len(remaining) == 0 {
		t.Fatalf("other harnesses lost their native tiers")
	}
	for _, tier := range remaining {
		if tier.Harness == "codex" || strings.HasPrefix(tier.Name, "codex.") {
			t.Fatalf("disabled harness listed: %#v", tier)
		}
	}
}
