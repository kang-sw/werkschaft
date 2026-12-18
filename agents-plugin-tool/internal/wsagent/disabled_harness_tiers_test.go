package wsagent

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func setDisabledHarnessPolicy(t *testing.T, cfg wsconfig.Options, value string) {
	t.Helper()
	resolver := wsconfig.NewResolver(cfg, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemAgentDisabledHarnesses, value, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatalf("set disabled harnesses %q: %v", value, err)
	}
}

func clearDisabledHarnessPolicy(t *testing.T, cfg wsconfig.Options) {
	t.Helper()
	resolver := wsconfig.NewResolver(cfg, nil, nil, nil)
	if err := resolver.Unset(wsconfig.ItemAgentDisabledHarnesses, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatalf("reset disabled harnesses: %v", err)
	}
}

func disabledHarnessTierHarness(t *testing.T) *harness {
	t.Helper()
	h, _ := agentHarness(t, func(o *Options) {
		o.Backends[BackendCodex] = BackendRegistration{Backend: o.Backends[BackendClaude].Backend, WorkerCapable: true, WorkerProfile: AgentWorkerProfile(BackendCodex)}
		o.Backends[BackendPiRPC] = BackendRegistration{Backend: o.Backends[BackendClaude].Backend, WorkerCapable: true, WorkerProfile: AgentWorkerProfile(BackendPiRPC)}
		o.TierRoles = func() ([]wsconfig.TierRole, error) { return testPackagedRoles, nil }
		for _, tier := range []string{"small", "large"} {
			if _, err := wsconfig.SetGlobalAgentsTierForHarness(o.Config, tier, "", "codex-"+tier, BackendCodex, "low"); err != nil {
				t.Fatal(err)
			}
		}
		for _, tier := range []string{"small", "medium", "large"} {
			if _, err := wsconfig.SetGlobalAgentsTierForHarness(o.Config, tier, "", "pi-"+tier, BackendPiRPC, "low"); err != nil {
				t.Fatal(err)
			}
		}
	})
	return h
}

func TestDisabledHarnessValidationGlobalOnlyAndFinalLeadGuard(t *testing.T) {
	opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir(), ProjectRoot: t.TempDir(), RepoRoot: t.TempDir()}
	if err := ValidateDisabledHarnesses(""); err != nil {
		t.Fatalf("empty list = %v", err)
	}
	got, err := NormalizeDisabledHarnesses(" codex , claude ")
	if err != nil || got != "codex,claude" {
		t.Fatalf("normalize = %q, %v", got, err)
	}
	for _, tc := range []struct {
		value string
		want  string
	}{
		{"123", "unknown or aliased"},
		{"pi", "unknown or aliased"},
		{"Claude", "unknown or aliased"},
		{"bogus", "unknown or aliased"},
		{"claude,claude", "duplicate"},
		{"claude,,codex", "empty harness"},
		{"claude,codex,agy,pi-rpc,werk", "cannot disable every lead-capable"},
	} {
		if _, err := NormalizeDisabledHarnesses(tc.value); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("NormalizeDisabledHarnesses(%q) = %v, want %q", tc.value, err, tc.want)
		}
	}
	if _, err := NormalizeDisabledHarnesses("claude,codex,agy,pi-rpc"); err != nil {
		t.Fatalf("four lead harnesses should leave werk enabled: %v", err)
	}

	resolver := wsconfig.NewResolver(opts, nil, nil, nil)
	for _, scope := range []wsconfig.Scope{wsconfig.ScopeProject, wsconfig.ScopeRepo, wsconfig.ScopeSession} {
		err := resolver.Set(wsconfig.ItemAgentDisabledHarnesses, "claude", wsconfig.SetOptions{ExplicitScope: scope, SessionKey: "s1"})
		if err == nil || !strings.Contains(err.Error(), "global-only") {
			t.Fatalf("raw %s write = %v, want global-only refusal", scope, err)
		}
	}
	if err := resolver.Set(wsconfig.ItemAgentDisabledHarnesses, "123", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err == nil || !strings.Contains(err.Error(), "unknown or aliased") {
		t.Fatalf("raw numeric write = %v", err)
	}
	if err := resolver.Set(wsconfig.ItemAgentDisabledHarnesses, "claude,codex,agy,pi-rpc", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatalf("raw four-harness write: %v", err)
	}
	before, err := wsconfig.GlobalOverrides(opts)
	if err != nil || before[wsconfig.ItemAgentDisabledHarnesses] != "claude,codex,agy,pi-rpc" {
		t.Fatalf("stored overrides = %v, %v", before, err)
	}
	if err := resolver.Set(wsconfig.ItemAgentDisabledHarnesses, "claude,codex,agy,pi-rpc,werk", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err == nil || !strings.Contains(err.Error(), "cannot disable every lead-capable") {
		t.Fatalf("raw final-lead write = %v", err)
	}
	after, err := wsconfig.GlobalOverrides(opts)
	if err != nil || after[wsconfig.ItemAgentDisabledHarnesses] != before[wsconfig.ItemAgentDisabledHarnesses] {
		t.Fatalf("refused final-lead write mutated stored overrides: %v, %v", after, err)
	}
	if err := resolver.Unset(wsconfig.ItemAgentDisabledHarnesses, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatalf("reset raw policy: %v", err)
	}
	if err := resolver.Set(wsconfig.ItemAgentDisabledHarnesses, "werk", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatalf("set after reset: %v", err)
	}
	clearDisabledHarnessPolicy(t, opts)
	if got, err := wsconfig.GlobalOverrides(opts); err != nil || got[wsconfig.ItemAgentDisabledHarnesses] != "" {
		t.Fatalf("reset left value: %v, %v", got, err)
	}
}

func TestDisabledHarnessAgentTiersFiltersAndRestores(t *testing.T) {
	h := routingHarness(t)
	cfg := h.config.Config
	resolver := wsconfig.NewResolver(cfg, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemAgentTierAliases, "codexalias=codex.large claudealias=claude.small", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	setTierRouting(t, cfg, `{"nodes":{"review":{"*":"codex.*"},"implement":{"*":"claude.*"}},"bundles":{"codexbundle":{"harness":"codex","model":"codex-thinking"}}}`)
	before, err := wsconfig.LoadTierRouting(cfg)
	if err != nil {
		t.Fatal(err)
	}
	lead := h.leadCaller()
	all, err := h.runner.AgentTiers(lead)
	if err != nil {
		t.Fatal(err)
	}
	hasExt := func(tiers AgentTiers, prefix string) bool {
		for _, e := range tiers.Ext {
			if strings.HasPrefix(e.Tier, prefix+".") {
				return true
			}
		}
		return false
	}
	hasAlias := func(tiers AgentTiers, name string) bool {
		for _, a := range tiers.Aliases {
			if a.Alias == name {
				return true
			}
		}
		return false
	}
	hasBundle := func(tiers AgentTiers, name string) bool {
		for _, b := range tiers.Routing.Bundles {
			if b.Tier == name {
				return true
			}
		}
		return false
	}
	if !hasExt(all, "codex") || !hasAlias(all, "codexalias") || !hasBundle(all, "codexbundle") {
		t.Fatalf("baseline tiers missing codex projections: %+v", all)
	}

	setDisabledHarnessPolicy(t, cfg, "codex")
	tiers, err := h.runner.AgentTiers(lead)
	if err != nil {
		t.Fatal(err)
	}
	if hasExt(tiers, "codex") {
		t.Fatalf("disabled codex remained in Ext: %+v", tiers.Ext)
	}
	if hasAlias(tiers, "codexalias") || !hasAlias(tiers, "claudealias") {
		t.Fatalf("aliases after disabling codex = %+v", tiers.Aliases)
	}
	if hasBundle(tiers, "codexbundle") {
		t.Fatalf("disabled codex bundle remained: %+v", tiers.Routing.Bundles)
	}
	for _, route := range tiers.Routing.Routes {
		if route.Harness == BackendCodex || strings.Contains(route.Trace, "codex") {
			t.Fatalf("disabled codex route remained: %+v", route)
		}
	}
	for _, u := range tiers.Unavailable {
		if strings.HasPrefix(u, BackendCodex+":") {
			t.Fatalf("disabled codex remained in unavailable: %v", tiers.Unavailable)
		}
	}
	spawned := len(h.runner.AgentList(lead))
	if _, err := h.runner.AgentSpawn(lead, AgentSpawnRequest{Prompt: "x", Tier: "codex.large", Authority: "read-only"}); err == nil {
		t.Fatal("disabled codex spawn succeeded")
	} else if !errors.Is(err, wsconfig.ErrDisabledHarness) && !strings.Contains(err.Error(), "disabled_harness") {
		t.Fatalf("disabled codex spawn error = %v", err)
	}
	if n := len(h.runner.AgentList(lead)); n != spawned {
		t.Fatalf("disabled spawn created %d children, was %d", n, spawned)
	}
	if after, err := wsconfig.LoadTierRouting(cfg); err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("stored routing mutated while disabled: %v, %v", after, err)
	}

	clearDisabledHarnessPolicy(t, cfg)
	tiers, err = h.runner.AgentTiers(lead)
	if err != nil {
		t.Fatal(err)
	}
	if !hasExt(tiers, "codex") || !hasAlias(tiers, "codexalias") || !hasBundle(tiers, "codexbundle") {
		t.Fatalf("re-enable did not restore codex projections: %+v", tiers)
	}
	got := h.spawnBinding(lead, "codex.large")
	if got.Backend != BackendCodex || got.Model != "codex-large" {
		t.Fatalf("re-enabled codex spawn = %+v", got)
	}
	if after, err := wsconfig.LoadTierRouting(cfg); err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("stored routing mutated after re-enable: %v, %v", after, err)
	}
}

func TestDisabledHarnessBareRoutingHidesCallerSlotUntilReenabled(t *testing.T) {
	h := routingHarness(t)
	cfg := h.config.Config
	cfg.RepoRoot = h.root
	h.config.Config.RepoRoot = h.root
	setProjectTierRouting(t, cfg, `{"bare":{"large":"codex.large"}}`)
	lead := h.leadCaller()

	hasNative := func(tiers AgentTiers, size string) (AgentTierEntry, bool) {
		for _, e := range tiers.Native {
			if e.Tier == size {
				return e, true
			}
		}
		return AgentTierEntry{}, false
	}
	hasBare := func(tiers AgentTiers, size string) (AgentRouteEntry, bool) {
		if tiers.Routing == nil {
			return AgentRouteEntry{}, false
		}
		for _, e := range tiers.Routing.Bare {
			if e.Tier == size {
				return e, true
			}
		}
		return AgentRouteEntry{}, false
	}
	baseline, err := h.runner.AgentTiers(lead)
	if err != nil {
		t.Fatal(err)
	}
	if e, ok := hasNative(baseline, "large"); !ok || e.Model != "codex-large" {
		t.Fatalf("baseline native large = %+v, %v", e, ok)
	}
	if e, ok := hasBare(baseline, "large"); !ok || e.Harness != BackendCodex {
		t.Fatalf("baseline bare large = %+v, %v", e, ok)
	}

	setDisabledHarnessPolicy(t, cfg, "codex")
	tiers, err := h.runner.AgentTiers(lead)
	if err != nil {
		t.Fatal(err)
	}
	if e, ok := hasNative(tiers, "large"); ok {
		t.Fatalf("caller slot for routed large leaked via Native while target disabled: %+v", e)
	}
	if e, ok := hasBare(tiers, "large"); ok {
		t.Fatalf("bare route ending on disabled harness was listed: %+v", e)
	}
	if _, ok := hasNative(tiers, "small"); !ok {
		t.Fatalf("unrouted small slot disappeared: %+v", tiers.Native)
	}
	spawned := len(h.runner.AgentList(lead))
	if _, err := h.runner.AgentSpawn(lead, AgentSpawnRequest{Prompt: "x", Tier: "large", Authority: "read-only"}); err == nil || !strings.Contains(err.Error(), "disabled_harness") {
		t.Fatalf("bare routed spawn = %v, want disabled_harness refusal", err)
	}
	if n := len(h.runner.AgentList(lead)); n != spawned {
		t.Fatalf("refused bare spawn created %d children, was %d", n, spawned)
	}

	clearDisabledHarnessPolicy(t, cfg)
	tiers, err = h.runner.AgentTiers(lead)
	if err != nil {
		t.Fatal(err)
	}
	if e, ok := hasNative(tiers, "large"); !ok || e.Model != "codex-large" {
		t.Fatalf("restored native large = %+v, %v; want codex-large", e, ok)
	}
	if e, ok := hasBare(tiers, "large"); !ok || e.Harness != BackendCodex || e.Model != "codex-large" {
		t.Fatalf("restored bare large = %+v, %v; want codex-large", e, ok)
	}
	got := h.spawnBinding(lead, "large")
	if got.Backend != BackendCodex || got.Model != "codex-large" {
		t.Fatalf("restored bare spawn = %+v", got)
	}
}

func TestDisabledHarnessSpawnAndPlaybookRefusalPrecedence(t *testing.T) {
	h := disabledHarnessTierHarness(t)
	cfg := h.config.Config
	setTierRouting(t, cfg, `{"nodes":{"review":{"*":"pi.*"}}}`)
	lead := h.leadCaller()
	spawned := len(h.runner.AgentList(lead))
	startCount := h.backend.startCount()

	setDisabledHarnessPolicy(t, cfg, "werk")
	// Disabled refusal precedes the missing werk.xlarge slot.
	if _, err := h.runner.AgentSpawn(lead, AgentSpawnRequest{Prompt: "x", Tier: "werk.xlarge", Authority: "read-only"}); err == nil {
		t.Fatal("disabled werk.xlarge spawn succeeded")
	} else if !strings.Contains(err.Error(), "disabled_harness") || !strings.Contains(err.Error(), `"werk"`) || strings.Contains(err.Error(), "has no usable model") {
		t.Fatalf("disabled werk.xlarge spawn = %v", err)
	}
	// A stored Pi route target runs on werk, so disabling werk refuses it even
	// while pi-rpc is enabled.
	if _, err := h.runner.AgentSpawn(lead, AgentSpawnRequest{Prompt: "x", Tier: "ticket-reviewer-design:large", Authority: "read-only"}); err == nil || !strings.Contains(err.Error(), "disabled_harness") || !strings.Contains(err.Error(), `"werk"`) {
		t.Fatalf("stored Pi route with werk disabled = %v", err)
	}
	// Fresh explicit pi.* expands to pi-rpc and succeeds while werk is disabled.
	direct := h.spawnBinding(lead, "pi.small")
	if direct.Backend != BackendPiRPC || direct.Model != "pi-small" {
		t.Fatalf("direct pi.small with werk disabled = %+v", direct)
	}

	// Playbook rendering resolves through the same policy before any launch.
	render := func(_ AgentCaller, _ AgentPlaybookRef, resolve func(string) (string, error)) (AgentPlaybook, error) {
		if _, err := resolve("werk.xlarge"); err != nil {
			return AgentPlaybook{}, err
		}
		return AgentPlaybook{Bind: func(string) string { return "should not bind" }}, nil
	}
	if _, err := h.runner.AgentSpawnPlaybook(lead, AgentPlaybookSpawnRequest{Playbook: "probe:explore:small", Prompt: "work", Authority: "read-only"}, render); err == nil {
		t.Fatal("disabled playbook target spawned")
	} else if !strings.Contains(err.Error(), "disabled_harness") || !strings.Contains(err.Error(), `"werk"`) || strings.Contains(err.Error(), "has no usable model") {
		t.Fatalf("disabled playbook target = %v", err)
	}
	if n := len(h.runner.AgentList(lead)); n != spawned+1 {
		t.Fatalf("refused spawns changed children: got %d, want %d (only direct pi child)", n, spawned+1)
	}
	h.backend.waitProc(t, startCount).nextSent(t)
	if got := h.backend.startCount(); got != startCount+1 {
		t.Fatalf("refused spawns started processes: got %d, want %d", got, startCount+1)
	}

	clearDisabledHarnessPolicy(t, cfg)
	setDisabledHarnessPolicy(t, cfg, "pi-rpc")
	// Fresh explicit pi.* expands to pi-rpc, refused even while werk is enabled.
	if _, err := h.runner.AgentSpawn(lead, AgentSpawnRequest{Prompt: "x", Tier: "pi.small", Authority: "read-only"}); err == nil || !strings.Contains(err.Error(), "disabled_harness") || !strings.Contains(err.Error(), `"pi-rpc"`) {
		t.Fatalf("direct pi.small with pi-rpc disabled = %v", err)
	}
	// Stored Pi route targets redirect to werk and launch while pi-rpc is disabled.
	stored := h.spawnBinding(lead, "ticket-reviewer-design:large")
	if stored.Backend != BackendWerk || stored.Model != "prov/large-model" {
		t.Fatalf("stored Pi route with pi-rpc disabled = %+v", stored)
	}
	renderPi := func(_ AgentCaller, _ AgentPlaybookRef, resolve func(string) (string, error)) (AgentPlaybook, error) {
		if _, err := resolve("pi.small"); err != nil {
			return AgentPlaybook{}, err
		}
		return AgentPlaybook{Bind: func(string) string { return "should not bind" }}, nil
	}
	if _, err := h.runner.AgentSpawnPlaybook(lead, AgentPlaybookSpawnRequest{Playbook: "probe:explore:small", Prompt: "work", Authority: "read-only"}, renderPi); err == nil || !strings.Contains(err.Error(), "disabled_harness") || !strings.Contains(err.Error(), `"pi-rpc"`) {
		t.Fatalf("direct pi.* playbook target with pi-rpc disabled = %v", err)
	}
}
