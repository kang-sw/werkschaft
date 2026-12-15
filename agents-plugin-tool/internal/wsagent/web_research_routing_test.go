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
		if err != nil || got.Harness != BackendWerk || got.Size != "small" || got.Binding.Model != "cloud-a" || got.Binding.Provider != "openrouter" || got.TierBundle != "a-cloud" || got.TierBundleTier != "small" {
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
		useStrictClaudeBackend(&h.config)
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

		// Authenticate the named owner before simulating credential loss.
		slotAuth[filepath.Clean(slotBDir)] = true
		owner, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "owner", Tier: "claude.small", Authority: "read-only"})
		if slot := h.record(owner).AccountSlotID; slot != "slot-b" {
			t.Fatalf("owner inherited slot %q", slot)
		}
		slotAuth[filepath.Clean(slotBDir)] = false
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
		for _, source := range []AgentCaller{caller, h.holderOf(owner)} {
			got, err = h.runner.ResolveWebResearchTarget(source, "", AgentPlaybookRef{Stem: WebResearchPlaybookStem})
			if !errors.Is(err, os.ErrPermission) || got.Harness != BackendClaude {
				t.Fatalf("explicit Claude route ignored rejection or redirected: got=%+v err=%v", got, err)
			}
		}
	})
}

func TestWebResearchExplicitRoutePreservesOtherSlotPolicies(t *testing.T) {
	for _, harness := range []string{BackendCodex, BackendAgy} {
		t.Run(harness, func(t *testing.T) {
			h, caller := webResearchRoutingHarness(t)
			reg, _ := compactionSlotRegistry(t, harness)
			if err := reg.SetActive(harness, "slot-next"); err != nil {
				t.Fatal(err)
			}
			h.runner.Close()
			h.config.AccountSlots = reg
			h.config.SlotAuthPreflight = func(string, string) error { return os.ErrPermission }
			h.start()
			setTierRouting(t, h.config.Config, `{"nodes":{"playbook-web-research":{"small":"`+harness+`.small"}}}`)
			got, err := h.runner.ResolveWebResearchTarget(caller, "", AgentPlaybookRef{Stem: WebResearchPlaybookStem})
			if err != nil || got.Harness != harness {
				t.Fatalf("explicit %s route = %+v, %v", harness, got, err)
			}
		})
	}
}

func TestWebResearchRoutingBundleSlots(t *testing.T) {
	t.Parallel()
	renderResearch := func(tierOverride string) AgentPlaybookRenderer {
		return func(_ AgentCaller, _ AgentPlaybookRef, resolve func(string) (string, error)) (AgentPlaybook, error) {
			tier := tierOverride
			if tier == "" {
				tier = WebResearchTierRole + ":small"
			}
			if _, err := resolve(tier); err != nil {
				return AgentPlaybook{}, err
			}
			return AgentPlaybook{
				Role:            "leaf",
				WebResearchOnly: true,
				Bind:            func(string) string { return PlaybookWebResearchOnlyMarker + "\nResearch external sources." },
			}, nil
		}
	}
	assertPlaybookSpawn := func(t *testing.T, h *harness, caller AgentCaller, tierOverride, wantTier, wantBundle, wantSlot string) {
		t.Helper()
		res, err := h.runner.AgentSpawnPlaybook(caller, AgentPlaybookSpawnRequest{
			Playbook: WebResearchPlaybookStem, Prompt: "research", Authority: "read-only",
		}, renderResearch(tierOverride))
		if err != nil {
			t.Fatalf("AgentSpawnPlaybook(tier=%q): %v", tierOverride, err)
		}
		id := agentID(res.Address)
		rec := h.record(id)
		st := h.state(id)
		ev := SpawnAgentEvent(st, rec.WSKey)
		if rec.Tier != wantTier || rec.TierBundle != wantBundle || rec.TierBundleTier != wantSlot ||
			st.Tier != wantTier || st.TierBundle != wantBundle || st.TierBundleTier != wantSlot ||
			ev.TierBundle != wantBundle || ev.TierBundleTier != wantSlot {
			t.Fatalf("spawn provenance tier=%q rec=%+v st=%+v ev=%+v", tierOverride, rec, st, ev)
		}
	}
	writeProjectTierRouting := func(t *testing.T, cfg wsconfig.Options, raw string) {
		t.Helper()
		projectPath, err := wsconfig.Path(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(projectPath), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(projectPath, []byte(`{"schema_version":1,"structured_overrides":{"agent.tier_routing":`+raw+`}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		// Raw os.WriteFile bypasses wsconfig's write-through invalidation after prior resolution cached absence.
		wsconfig.InvalidatePath(projectPath)
	}

	t.Run("direct_multi_and_single_slot_bundles", func(t *testing.T) {
		h, caller := webResearchRoutingHarness(t)
		setTierRouting(t, h.config.Config, `{
			"nodes":{"playbook-web-research":{"*":"multi:*"}},
			"bundles":{
				"multi":{"slots":{"small":{"harness":"claude","model":"multi-small","effort":"low"},"medium":{"harness":"claude","model":"multi-medium","effort":"high"}}},
				"single":{"harness":"claude","model":"single-model","effort":"high"}
			}
		}`)
		ref := AgentPlaybookRef{Stem: WebResearchPlaybookStem}

		for _, tc := range []struct {
			tier    string
			size    string
			bundle  string
			slot    string
			wantMod string
			spawn   bool
		}{
			{tier: "", size: "small", bundle: "multi", slot: "small", wantMod: "multi-small", spawn: true},
			{tier: WebResearchTierRole + ":medium", size: "medium", bundle: "multi", slot: "medium", wantMod: "multi-medium"},
			{tier: "multi:medium", size: "medium", bundle: "multi", slot: "medium", wantMod: "multi-medium"},
			{tier: "single", size: "xlarge", bundle: "single", slot: "", wantMod: "single-model", spawn: true},
		} {
			got, err := h.runner.ResolveWebResearchTarget(caller, tc.tier, ref)
			if err != nil || got.Harness != BackendClaude || got.Size != tc.size || got.TierBundle != tc.bundle || got.TierBundleTier != tc.slot || got.Binding.Model != tc.wantMod {
				t.Fatalf("tier=%q got=%+v err=%v", tc.tier, got, err)
			}
			if tc.spawn {
				assertPlaybookSpawn(t, h, caller, tc.tier, tc.size, tc.bundle, tc.slot)
			}
		}

		// Pointing playbook-web-research at a single-slot bundle keeps TierBundleTier empty.
		setTierRouting(t, h.config.Config, `{
			"nodes":{"playbook-web-research":{"*":"single:*"}},
			"bundles":{"single":{"harness":"claude","model":"single-model","effort":"high"}}
		}`)
		got, err := h.runner.ResolveWebResearchTarget(caller, "", ref)
		if err != nil || got.Harness != BackendClaude || got.Size != "small" || got.TierBundle != "single" || got.TierBundleTier != "" || got.Binding.Model != "single-model" {
			t.Fatalf("single-slot node route got=%+v err=%v", got, err)
		}
		assertPlaybookSpawn(t, h, caller, "", "small", "single", "")
	})

	t.Run("direct_project_single_slot_shadow", func(t *testing.T) {
		h, caller := webResearchRoutingHarness(t)
		h.config.Config.RepoRoot = h.root
		h.config.Config.ProjectRoot = h.root
		h.runner.Close()
		h.start()
		caller.Config = h.config.Config

		setTierRouting(t, h.config.Config, `{"nodes":{"playbook-web-research":{"*":"shadow:*"}},"bundles":{"shadow":{"slots":{"small":{"harness":"claude","model":"global-small","effort":"low"}}}}}`)
		writeProjectTierRouting(t, h.config.Config, `{"nodes":{"playbook-web-research":{"*":"shadow:*"}},"bundles":{"shadow":{"harness":"claude","model":"project-single","effort":"high"}}}`)

		got, err := h.runner.ResolveWebResearchTarget(caller, "", AgentPlaybookRef{Stem: WebResearchPlaybookStem})
		if err != nil || got.Harness != BackendClaude || got.Size != "small" || got.TierBundle != "shadow" || got.TierBundleTier != "" || got.Binding.Model != "project-single" {
			t.Fatalf("project shadow direct got=%+v err=%v", got, err)
		}
		assertPlaybookSpawn(t, h, caller, "", "small", "shadow", "")

		// Unconfigured playbook-web-research node falling through bare re-point also respects Project single-slot shadow.
		setTierRouting(t, h.config.Config, `{"bundles":{"shadow":{"slots":{"small":{"harness":"claude","model":"global-small","effort":"low"}}}}}`)
		writeProjectTierRouting(t, h.config.Config, `{"bare":{"small":"shadow:*"},"bundles":{"shadow":{"harness":"claude","model":"project-single","effort":"high"}}}`)
		got, err = h.runner.ResolveWebResearchTarget(caller, "", AgentPlaybookRef{Stem: WebResearchPlaybookStem})
		if err != nil || got.Harness != BackendClaude || got.Size != "small" || got.TierBundle != "shadow" || got.TierBundleTier != "" || got.Binding.Model != "project-single" {
			t.Fatalf("project shadow bare fallthrough got=%+v err=%v", got, err)
		}
		assertPlaybookSpawn(t, h, caller, "", "small", "shadow", "")
	})

	t.Run("provider_fallback_multi_single_and_project_shadow", func(t *testing.T) {
		h, caller := webResearchRoutingHarness(t)
		h.config.Config.RepoRoot = h.root
		h.config.Config.ProjectRoot = h.root
		for _, native := range []string{BackendClaude, BackendCodex, BackendAgy} {
			reg := h.config.Backends[native]
			reg.WorkerCapable = false
			h.config.Backends[native] = reg
		}
		h.runner.Close()
		h.start()
		caller.Config = h.config.Config

		ref := AgentPlaybookRef{Stem: WebResearchPlaybookStem}

		// Multi-tier cloud Werk bundle carries TierBundleTier="small".
		setTierRouting(t, h.config.Config, `{"bundles":{"a-cloud":{"slots":{"small":{"harness":"werk","provider":"openrouter","model":"cloud-multi","effort":"low"}}}}}`)
		got, err := h.runner.ResolveWebResearchTarget(caller, "", ref)
		if err != nil || got.Harness != BackendWerk || got.Size != "small" || got.TierBundle != "a-cloud" || got.TierBundleTier != "small" || got.Binding.Model != "cloud-multi" {
			t.Fatalf("provider fallback multi got=%+v err=%v", got, err)
		}
		assertPlaybookSpawn(t, h, caller, "", "small", "a-cloud", "small")

		// Single-slot cloud Werk bundle leaves TierBundleTier empty.
		setTierRouting(t, h.config.Config, `{"bundles":{"z-cloud":{"harness":"werk","provider":"openrouter","model":"cloud-single","effort":"low"}}}`)
		got, err = h.runner.ResolveWebResearchTarget(caller, "", ref)
		if err != nil || got.Harness != BackendWerk || got.Size != "small" || got.TierBundle != "z-cloud" || got.TierBundleTier != "" || got.Binding.Model != "cloud-single" {
			t.Fatalf("provider fallback single got=%+v err=%v", got, err)
		}
		assertPlaybookSpawn(t, h, caller, "", "small", "z-cloud", "")

		// Project single-slot cloud bundle shadowing Global multi-tier cloud bundle keeps TierBundleTier empty.
		setTierRouting(t, h.config.Config, `{"bundles":{"a-cloud":{"slots":{"small":{"harness":"werk","provider":"openrouter","model":"global-cloud","effort":"low"}}}}}`)
		writeProjectTierRouting(t, h.config.Config, `{"bundles":{"a-cloud":{"harness":"werk","provider":"openrouter","model":"project-cloud","effort":"high"}}}`)
		got, err = h.runner.ResolveWebResearchTarget(caller, "", ref)
		if err != nil || got.Harness != BackendWerk || got.Size != "small" || got.TierBundle != "a-cloud" || got.TierBundleTier != "" || got.Binding.Model != "project-cloud" {
			t.Fatalf("provider fallback project shadow got=%+v err=%v", got, err)
		}
		assertPlaybookSpawn(t, h, caller, "", "small", "a-cloud", "")
	})
}

func TestWebResearchDirectPlaybookPinsCheckedSlot(t *testing.T) {
	t.Cleanup(wscred.SetClaudeKeychainForTest(nil))
	for _, scenario := range []string{"named", "default", "lost-auth", "lost-registry"} {
		t.Run(scenario, func(t *testing.T) {
			h, caller := webResearchRoutingHarness(t)
			reg, dir := compactionSlotRegistry(t, BackendClaude)
			initial, next := "slot-next", wscred.DefaultAccountSlotID
			if scenario == "default" {
				initial, next = next, initial
			}
			if err := reg.SetActive(BackendClaude, initial); err != nil {
				t.Fatal(err)
			}
			h.runner.Close()
			useStrictClaudeBackend(&h.config)
			h.config.AccountSlots = reg
			h.config.SlotAuthPreflight = nil
			h.config.ExplicitHome = t.TempDir()
			h.start()
			setTierRouting(t, h.config.Config, `{"nodes":{"playbook-web-research":{"small":"claude.small"}}}`)
			starts := h.backend.startCount()
			render := func(_ AgentCaller, _ AgentPlaybookRef, resolve func(string) (string, error)) (AgentPlaybook, error) {
				if _, err := resolve(WebResearchTierRole + ":small"); err != nil {
					return AgentPlaybook{}, err
				}
				if err := reg.SetActive(BackendClaude, next); err != nil {
					t.Fatal(err)
				}
				switch scenario {
				case "lost-auth":
					if err := os.Remove(filepath.Join(dir, ".credentials.json")); err != nil {
						t.Fatal(err)
					}
				case "lost-registry":
					h.runner.opts.AccountSlots = nil
				}
				return AgentPlaybook{Role: "leaf", WebResearchOnly: true,
					Bind: func(string) string { return PlaybookWebResearchOnlyMarker + "\nResearch." }}, nil
			}
			res, err := h.runner.AgentSpawnPlaybook(caller, AgentPlaybookSpawnRequest{
				Playbook: WebResearchPlaybookStem, Prompt: "research", Authority: "read-only",
			}, render)
			if strings.HasPrefix(scenario, "lost-") {
				want := "claude_slot_unauthenticated"
				if scenario == "lost-registry" {
					want = "slot_unauthenticated"
				}
				if err == nil || err.Error() != want {
					t.Errorf("playbook refusal = %v, want %q", err, want)
				}
				if n := h.backend.startCount() - starts; n != 0 || res.Address != "" {
					t.Errorf("refused playbook returned %q and started %d processes", res.Address, n)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			h.backend.waitProc(t, starts).nextSent(t)
			launch := h.backend.start(starts)
			wantDir := dir
			if initial == wscred.DefaultAccountSlotID {
				wantDir = ""
			}
			if launch.AccountSlotID != initial || launch.AccountConfigDir != wantDir {
				t.Fatalf("launch slot=%q dir=%q, want %q dir=%q", launch.AccountSlotID, launch.AccountConfigDir, initial, wantDir)
			}
			rec := h.record(agentID(res.Address))
			if wscred.NormalizeAccountSlotID(rec.AccountSlotID) != initial {
				t.Fatalf("checked slot %q became %q", initial, rec.AccountSlotID)
			}
			_, rev := reg.ActiveSlotState(BackendClaude)
			if rec.AccountSlotRev != rev {
				t.Fatalf("creation revision = %d, want %d", rec.AccountSlotRev, rev)
			}
		})
	}
}
