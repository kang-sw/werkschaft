package wsagent

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
	h := webResearchHarness(t)
	_, err := h.runner.AgentSpawn(h.leadCaller(), AgentSpawnRequest{Prompt: "ordinary spawn", Tier: WebResearchTierRole + ":small", Authority: "read-only"})
	if err != nil {
		t.Fatal(err)
	}
}

func TestWebResearchRoutingRefusesUnsupportedHarness(t *testing.T) {
	t.Parallel()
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

func TestWebResearchRoutingSkipsUnauthenticatedNativeHarness(t *testing.T) {
	t.Parallel()
	writeCodexAuth := func(dir string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "auth.json"), []byte(`{"tokens":{"access_token":"tok"}}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("initial-target-skips-unauthenticated-claude-to-codex", func(t *testing.T) {
		h, caller := webResearchRoutingHarness(t)
		home := t.TempDir()
		h.runner.Close()
		h.config.ExplicitHome = home
		h.config.SlotAuthPreflight = func(backend, dir string) error {
			if backend == BackendClaude {
				return errors.New("claude_slot_unauthenticated")
			}
			if backend == BackendAgy || wscred.SlotAuthReady(backend, dir) {
				return nil
			}
			return errors.New("slot_unauthenticated")
		}
		builtin := BuiltinBackendRegistrations()
		for _, backend := range []string{BackendClaude, BackendCodex} {
			reg := builtin[backend]
			reg.WorkerCapable = true
			reg.WorkerProfile = AgentWorkerProfile(backend)
			h.config.Backends[backend] = reg
		}
		h.start()
		// Explicit auth rejection skips CLI-managed Claude; Codex has valid auth.json.
		writeCodexAuth(filepath.Join(home, ".codex"))
		caller.RootLeadHarness = BackendClaude

		got, err := h.runner.ResolveWebResearchTarget(caller, "", AgentPlaybookRef{Stem: WebResearchPlaybookStem})
		if err != nil || got.Harness != BackendCodex || got.Size != "small" {
			t.Fatalf("expected fallback to authenticated codex, got=%+v err=%v", got, err)
		}
	})

	t.Run("fallback-candidates-skip-unauthenticated-to-agy-and-cloud-werk", func(t *testing.T) {
		h, caller := webResearchRoutingHarness(t)
		home := t.TempDir()
		h.runner.Close()
		h.config.ExplicitHome = home
		h.config.SlotAuthPreflight = func(backend, dir string) error {
			if backend == BackendClaude {
				return errors.New("claude_slot_unauthenticated")
			}
			if backend == BackendAgy || wscred.SlotAuthReady(backend, dir) {
				return nil
			}
			return errors.New("slot_unauthenticated")
		}
		builtin := BuiltinBackendRegistrations()
		for _, backend := range []string{BackendClaude, BackendCodex, BackendAgy} {
			reg := builtin[backend]
			reg.WorkerCapable = true
			reg.WorkerProfile = AgentWorkerProfile(backend)
			h.config.Backends[backend] = reg
		}
		h.start()
		// Claude is explicitly rejected and Codex has no credentials; Agy uses keychain auth.
		got, err := h.runner.ResolveWebResearchTarget(caller, "", AgentPlaybookRef{Stem: WebResearchPlaybookStem})
		if err != nil || got.Harness != BackendAgy {
			t.Fatalf("expected fallback to agy, got=%+v err=%v", got, err)
		}

		// Disable Agy and configure a cloud Werk bundle -> should land on cloud Werk.
		regAgy := h.runner.opts.Backends[BackendAgy]
		regAgy.WorkerCapable = false
		h.runner.opts.Backends[BackendAgy] = regAgy
		setTierRouting(t, h.config.Config, `{"bundles":{"cloud-openrouter":{"slots":{"small":{"harness":"werk","provider":"openrouter","model":"cloud-model"}}}}}`)
		got, err = h.runner.ResolveWebResearchTarget(caller, "", AgentPlaybookRef{Stem: WebResearchPlaybookStem})
		if err != nil || got.Harness != BackendWerk || got.Binding.Model != "cloud-model" {
			t.Fatalf("expected fallback to cloud werk, got=%+v err=%v", got, err)
		}
	})

	t.Run("slot-selection-parity-and-explicit-route-fail-fast", func(t *testing.T) {
		h, caller := webResearchRoutingHarness(t)
		registry := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
		t.Cleanup(registry.Close)
		slotBDir := t.TempDir()
		if _, err := registry.AddSlot(wscred.AccountSlot{Harness: BackendClaude, ID: "slot-b", ConfigDir: slotBDir}); err != nil {
			t.Fatal(err)
		}
		if err := registry.SetActive(BackendClaude, "slot-b"); err != nil {
			t.Fatal(err)
		}
		defaultClaudeDir := filepath.Join(t.TempDir(), ".claude")
		slotAuth := map[string]bool{
			filepath.Clean(defaultClaudeDir): true,
			filepath.Clean(slotBDir):         false,
		}
		h.runner.Close()
		h.config.ExplicitHome = filepath.Dir(defaultClaudeDir)
		h.config.AccountSlots = registry
		h.config.SlotAuthPreflight = func(harness, configDir string) error {
			if harness == BackendClaude && !slotAuth[filepath.Clean(configDir)] {
				return os.ErrPermission
			}
			return nil
		}
		h.start()

		// Active slot on Claude is unauthenticated slot-b -> must skip Claude (even though default is authenticated).
		caller.RootLeadHarness = BackendClaude
		got, err := h.runner.ResolveWebResearchTarget(caller, "", AgentPlaybookRef{Stem: WebResearchPlaybookStem})
		if err != nil || got.Harness != BackendCodex {
			t.Fatalf("active unauthenticated slot should skip claude, got=%+v err=%v", got, err)
		}

		// Spawn owner while slot-b is active (so owner gets AccountSlotID "slot-b"), then switch
		// active slot to authenticated default: routing must inspect slot-b and still skip Claude.
		owner, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "owner", Tier: "claude.small", Authority: "read-only"})
		if err := registry.SetActive(BackendClaude, wscred.DefaultAccountSlotID); err != nil {
			t.Fatal(err)
		}
		got, err = h.runner.ResolveWebResearchTarget(h.holderOf(owner), "", AgentPlaybookRef{Stem: WebResearchPlaybookStem})
		if err != nil || got.Harness != BackendCodex {
			t.Fatalf("owner slot-b should skip claude when slot-b unauthenticated, got=%+v err=%v", got, err)
		}

		// Invert auth: default is unauthenticated, slot-b is authenticated -> owner on slot-b uses Claude.
		slotAuth[filepath.Clean(defaultClaudeDir)] = false
		slotAuth[filepath.Clean(slotBDir)] = true
		got, err = h.runner.ResolveWebResearchTarget(h.holderOf(owner), "", AgentPlaybookRef{Stem: WebResearchPlaybookStem})
		if err != nil || got.Harness != BackendClaude {
			t.Fatalf("owner authenticated slot-b should use claude, got=%+v err=%v", got, err)
		}

		// Explicit route pointing to unauthenticated Claude (active default) must NOT silently reroute to Codex.
		slotAuth[filepath.Clean(slotBDir)] = false
		setTierRouting(t, h.config.Config, `{"nodes":{"playbook-web-research":{"small":"claude.small"}}}`)
		got, err = h.runner.ResolveWebResearchTarget(caller, "", AgentPlaybookRef{Stem: WebResearchPlaybookStem})
		if err != nil || got.Harness != BackendClaude {
			t.Fatalf("explicit route must not silently reroute, got=%+v err=%v", got, err)
		}
	})
}
