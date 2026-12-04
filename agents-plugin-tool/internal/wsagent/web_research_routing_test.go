package wsagent

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func webResearchRoutingHarness(t *testing.T) (*harness, AgentCaller) {
	t.Helper()
	h := webResearchHarness(t)
	for _, harness := range []string{BackendCodex, BackendAgy} {
		h.runner.opts.Backends[harness] = BackendRegistration{Backend: h.backend, WorkerCapable: true, WorkerProfile: AgentWorkerProfile(harness)}
		if _, err := wsconfig.SetGlobalAgentsTierForHarness(h.config.Config, "small", "", harness+"-small", harness, "low"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := wsconfig.SetAgentTierValue(h.config.Config, true, "small", BackendWerk, wsconfig.AgentTier{Backend: BackendWerk, Provider: "local/desk", Model: "local-model"}); err != nil {
		t.Fatal(err)
	}
	caller := h.leadCaller()
	caller.Harness = BackendWerk
	caller.VerifiedBackend = BackendWerk
	caller.RootLeadHarness = BackendWerk
	return h, caller
}

func TestWebResearchRoutingFallbackPrecedence(t *testing.T) {
	for _, lead := range []string{BackendClaude, BackendCodex, BackendAgy} {
		t.Run("root-"+lead, func(t *testing.T) {
			h, caller := webResearchRoutingHarness(t)
			caller.RootLeadHarness = lead
			got, err := h.runner.ResolveWebResearchTarget(caller, "", AgentPlaybookRef{Stem: WebResearchPlaybookStem})
			if err != nil || got.Harness != lead || got.Size != "small" {
				t.Fatalf("got=%+v err=%v", got, err)
			}
		})
	}
	t.Run("precedence", func(t *testing.T) {
		h, caller := webResearchRoutingHarness(t)
		ref := AgentPlaybookRef{Stem: WebResearchPlaybookStem}
		for _, want := range []string{BackendClaude, BackendCodex, BackendAgy} {
			got, err := h.runner.ResolveWebResearchTarget(caller, "", ref)
			if err != nil || got.Harness != want {
				t.Fatalf("want=%s got=%+v err=%v", want, got, err)
			}
			reg := h.runner.opts.Backends[want]
			reg.WorkerCapable = false
			h.runner.opts.Backends[want] = reg
		}
		// A configured cloud bundle is the only legal replacement for a local slot.
		setTierRouting(t, h.config.Config, `{"bundles":{"z-cloud":{"harness":"werk","provider":"openrouter","model":"cloud-z"},"a-cloud":{"slots":{"small":{"harness":"werk","provider":"openrouter","model":"cloud-a"}}}}}`)
		got, err := h.runner.ResolveWebResearchTarget(caller, "", ref)
		if err != nil || got.Harness != BackendWerk || got.Binding.Model != "cloud-a" || got.Binding.Provider != "openrouter" {
			t.Fatalf("cloud fallback=%+v err=%v", got, err)
		}
		setTierRouting(t, h.config.Config, `{}`)
		_, err = h.runner.ResolveWebResearchTarget(caller, "", ref)
		if err == nil || !strings.Contains(err.Error(), "agent.tier_routing") || !strings.Contains(err.Error(), WebResearchTierRole) {
			t.Fatalf("missing setup error: %v", err)
		}
	})
}

func TestWebResearchRoutingPrefersImmediateParent(t *testing.T) {
	h, caller := webResearchRoutingHarness(t)
	parent, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "parent", Tier: "codex.medium", Authority: "read-only"})
	child, _ := h.agentRunning(h.holderOf(parent), AgentSpawnRequest{Prompt: "caller", Tier: "werk.small", Authority: "read-only"})
	caller = h.holderOf(child)
	got, err := h.runner.ResolveWebResearchTarget(caller, "", AgentPlaybookRef{Stem: WebResearchPlaybookStem})
	if err != nil || got.Harness != BackendCodex {
		t.Fatalf("parent preference=%+v err=%v", got, err)
	}
}

func TestWebResearchRoutingExplicitSearchlessOverride(t *testing.T) {
	for _, raw := range []string{
		`{"nodes":{"playbook-web-research":{"*":"werk.*"}}}`,
		`{"nodes":{"playbook-web-research":{"small":"werk.small"}}}`,
		`{"nodes":{"explore":{"*":"werk.*"}}}`,
	} {
		h, caller := webResearchRoutingHarness(t)
		setTierRouting(t, h.config.Config, raw)
		ref := AgentPlaybookRef{Stem: WebResearchPlaybookStem}
		tier := WebResearchTierRole + ":small"
		if strings.Contains(raw, "explore") {
			ref.Group = "explore"
			tier = "explore:small"
		}
		_, err := h.runner.ResolveWebResearchTarget(caller, tier, ref)
		if err == nil || !strings.Contains(err.Error(), "anti-recursion") || !strings.Contains(err.Error(), "local/desk") || !strings.Contains(err.Error(), tier) {
			t.Fatalf("override must fail fast: %v", err)
		}
		_, err = h.runner.AgentSpawnPlaybook(caller, AgentPlaybookSpawnRequest{Playbook: WebResearchPlaybookStem + map[bool]string{true: ":explore:small", false: ""}[ref.Group != ""], Prompt: "research", Authority: "full"},
			func(_ AgentCaller, _ AgentPlaybookRef, resolve func(string) (string, error)) (AgentPlaybook, error) {
				_, err := resolve(tier)
				return AgentPlaybook{}, err
			})
		if err == nil || !strings.Contains(err.Error(), "anti-recursion") {
			t.Fatalf("direct override escaped guard: %v", err)
		}
	}
	t.Run("legacy-alias", func(t *testing.T) {
		h, caller := webResearchRoutingHarness(t)
		setTierAliases(t, h.config.Config, WebResearchTierRole+"=werk.small")
		_, err := h.runner.ResolveWebResearchTarget(caller, WebResearchTierRole, AgentPlaybookRef{Stem: WebResearchPlaybookStem})
		if err == nil || !strings.Contains(err.Error(), "anti-recursion") {
			t.Fatalf("legacy alias escaped guard: %v", err)
		}
	})
	t.Run("legacy-bundle", func(t *testing.T) {
		h, caller := webResearchRoutingHarness(t)
		setTierRouting(t, h.config.Config, `{"bundles":{"playbook-web-research":{"harness":"werk","provider":"local/desk","model":"local"}}}`)
		_, err := h.runner.ResolveWebResearchTarget(caller, WebResearchTierRole+":small", AgentPlaybookRef{Stem: WebResearchPlaybookStem})
		if err == nil || !strings.Contains(err.Error(), "anti-recursion") {
			t.Fatalf("legacy bundle escaped guard: %v", err)
		}
	})
}

func TestWebResearchRoutingNativeWerkAndSearchPolicy(t *testing.T) {
	for _, tc := range []struct {
		provider      string
		enabled, siwc bool
		want          string
	}{
		{"openrouter", true, false, BackendWerk},
		{"openai", true, true, BackendWerk},
		{"openrouter", false, false, BackendClaude},
		{"openai", true, false, BackendClaude},
	} {
		h, caller := webResearchRoutingHarness(t)
		if _, err := wsconfig.SetAgentTierValue(h.config.Config, true, "small", BackendWerk, wsconfig.AgentTier{Provider: tc.provider, Backend: BackendWerk, Model: "cloud"}); err != nil {
			t.Fatal(err)
		}
		resolver := wsconfig.NewResolver(h.config.Config, wsconfig.WerkWebSearchDefaults(), nil, nil)
		for key, value := range map[string]bool{wsconfig.ItemWerkWebSearch: tc.enabled, wsconfig.ItemWerkWebSearchSIWC: tc.siwc} {
			val := "false"
			if value {
				val = "true"
			}
			if err := resolver.Set(key, val, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
				t.Fatal(err)
			}
		}
		got, err := h.runner.ResolveWebResearchTarget(caller, "", AgentPlaybookRef{Stem: WebResearchPlaybookStem})
		if err != nil || got.Harness != tc.want {
			t.Fatalf("%+v got=%+v err=%v", tc, got, err)
		}
		if !tc.enabled || tc.provider == "openai" && !tc.siwc {
			setTierRouting(t, h.config.Config, `{"nodes":{"playbook-web-research":{"*":"werk.*"}}}`)
			_, err := h.runner.ResolveWebResearchTarget(caller, "", AgentPlaybookRef{Stem: WebResearchPlaybookStem})
			if err == nil || !strings.Contains(err.Error(), "anti-recursion") {
				t.Fatalf("disabled search override escaped guard: %v", err)
			}
		}
	}
}

func TestWebResearchRoutingPreservesCrossHarnessAdmission(t *testing.T) {
	h, caller := webResearchRoutingHarness(t)
	reg := h.runner.opts.Backends[BackendClaude]
	reg.crossHarnessRefusal = "fixture cross-harness boundary"
	h.runner.opts.Backends[BackendClaude] = reg
	got, err := h.runner.ResolveWebResearchTarget(caller, "", AgentPlaybookRef{Stem: WebResearchPlaybookStem})
	if err != nil || got.Harness != BackendCodex {
		t.Fatalf("cross-harness refusal bypassed: %+v %v", got, err)
	}
}

func TestWebResearchRoutingPlainSpawnTierToken(t *testing.T) {
	h := webResearchHarness(t)
	_, err := h.runner.AgentSpawn(h.leadCaller(), AgentSpawnRequest{Prompt: "ordinary spawn", Tier: WebResearchTierRole + ":small", Authority: "read-only"})
	if err != nil {
		t.Fatal(err)
	}
}

func TestWebResearchRoutingRefusesUnsupportedHarness(t *testing.T) {
	h, caller := webResearchRoutingHarness(t)
	h.runner.opts.Backends[BackendPiRPC] = BackendRegistration{Backend: h.backend, WorkerCapable: true, WorkerProfile: AgentWorkerProfile(BackendPiRPC)}
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(h.config.Config, "small", "", "fixture-model", BackendPiRPC, "low"); err != nil {
		t.Fatal(err)
	}
	setTierRouting(t, h.config.Config, `{"nodes":{"playbook-web-research":{"*":"pi-rpc.*"}}}`)
	_, err := h.runner.ResolveWebResearchTarget(caller, "", AgentPlaybookRef{Stem: WebResearchPlaybookStem})
	if err == nil || !strings.Contains(err.Error(), "anti-recursion") || !strings.Contains(err.Error(), BackendPiRPC) {
		t.Fatalf("unsupported sandbox route accepted: %v", err)
	}
}
