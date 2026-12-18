package mcp

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

func disabledHarnessTune(t *testing.T, f *piRecordFixture, id int, key string, args map[string]any) (string, bool) {
	t.Helper()
	if key == "" {
		delete(args, "session_key")
	} else {
		args["session_key"] = key
	}
	resp := callToolOnce(t, f.s, id, "config.tune", args)
	return toolText(t, resp), toolIsError(t, resp)
}

func disabledHarnessSetPolicy(t *testing.T, f *piRecordFixture, id int, value string) {
	t.Helper()
	text, isErr := disabledHarnessTune(t, f, id, f.leadKey, map[string]any{
		"key":   wsconfig.ItemAgentDisabledHarnesses,
		"scope": "global",
		"value": value,
	})
	if isErr {
		t.Fatalf("set disabled harnesses %q: %s", value, text)
	}
}

func disabledHarnessResetPolicy(t *testing.T, f *piRecordFixture, id int) {
	t.Helper()
	text, isErr := disabledHarnessTune(t, f, id, f.leadKey, map[string]any{
		"key":   wsconfig.ItemAgentDisabledHarnesses,
		"scope": "global",
		"reset": true,
	})
	if isErr {
		t.Fatalf("reset disabled harnesses: %s", text)
	}
}

func disabledHarnessResolveAgent(t *testing.T, f *piRecordFixture, id int, tier, harness string) (resolveAgentTierResult, string, bool) {
	t.Helper()
	resp := callToolOnce(t, f.s, id, "config.resolve_agent", map[string]any{
		"session_key": f.leadKey,
		"tier":        tier,
		"harness":     harness,
		"format":      "json",
	})
	text := toolText(t, resp)
	if toolIsError(t, resp) {
		return resolveAgentTierResult{}, text, true
	}
	var got resolveAgentTierResult
	if err := json.Unmarshal([]byte(text), &got); err != nil {
		t.Fatalf("decode config.resolve_agent %s/%s: %v (%s)", tier, harness, err, text)
	}
	return got, text, false
}

func disabledHarnessContains(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}

func TestDisabledHarnessConfigTuneValidationScopeAndLeadAuthority(t *testing.T) {
	f := roleRenderFixture(t)
	opts := f.s.configOptions()
	stored := func() string {
		t.Helper()
		overrides, err := wsconfig.GlobalOverrides(opts)
		if err != nil {
			t.Fatal(err)
		}
		return overrides[wsconfig.ItemAgentDisabledHarnesses]
	}

	text, isErr := disabledHarnessTune(t, f, 1, f.leadKey, map[string]any{
		"key":   wsconfig.ItemAgentDisabledHarnesses,
		"scope": "global",
		"value": " codex , claude ",
	})
	if isErr || !strings.Contains(text, wsconfig.ItemAgentDisabledHarnesses+": codex,claude [scope:global]") {
		t.Fatalf("canonical write = error %v: %s", isErr, text)
	}
	if got := stored(); got != "codex,claude" {
		t.Fatalf("stored disabled harnesses = %q, want codex,claude", got)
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
		text, isErr := disabledHarnessTune(t, f, 2, f.leadKey, map[string]any{
			"key":   wsconfig.ItemAgentDisabledHarnesses,
			"scope": "global",
			"value": tc.value,
		})
		if !isErr || !strings.Contains(text, tc.want) {
			t.Errorf("config.tune disabled harnesses %q = error %v: %s; want %q", tc.value, isErr, text, tc.want)
		}
		if got := stored(); got != "codex,claude" {
			t.Fatalf("refused value %q changed stored policy to %q", tc.value, got)
		}
	}

	for _, scope := range []string{"project", "repo", "session"} {
		text, isErr := disabledHarnessTune(t, f, 3, f.leadKey, map[string]any{
			"key":   wsconfig.ItemAgentDisabledHarnesses,
			"scope": scope,
			"value": "codex",
		})
		if !isErr || !strings.Contains(text, "global-only") {
			t.Errorf("config.tune %s scope = error %v: %s; want global-only refusal", scope, isErr, text)
		}
		if got := stored(); got != "codex,claude" {
			t.Fatalf("refused %s scope changed stored policy to %q", scope, got)
		}
	}

	delegate := "disabled-harness-delegate"
	writeSessionRecordForTest(t, f.s.sessions, delegate, f.root, roleDelegate, f.leadKey)
	rawResp := func(args map[string]any) string {
		t.Helper()
		raw, err := json.Marshal(f.s.handleConfigTune(json.RawMessage("1"), args))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	if resp := rawResp(map[string]any{
		"session_key": delegate,
		"key":         wsconfig.ItemAgentDisabledHarnesses,
		"scope":       "global",
		"value":       "agy",
	}); !strings.Contains(resp, "must belong to a lead session") {
		t.Fatalf("delegate config.tune = %s; want lead-authority refusal", resp)
	}
	if got := stored(); got != "codex,claude" {
		t.Fatalf("delegate write changed stored policy to %q", got)
	}
	if resp := rawResp(map[string]any{
		"key":   wsconfig.ItemAgentDisabledHarnesses,
		"scope": "global",
		"value": "agy",
	}); !strings.Contains(resp, "session_key is required") {
		t.Fatalf("keyless config.tune = %s; want session_key requirement", resp)
	}

	text, isErr = disabledHarnessTune(t, f, 6, f.leadKey, map[string]any{
		"key":   wsconfig.ItemAgentDisabledHarnesses,
		"scope": "global",
		"reset": true,
	})
	if isErr {
		t.Fatalf("reset = %s", text)
	}
	if got := stored(); got != "" {
		t.Fatalf("reset stored policy = %q, want empty", got)
	}
	if got := wsconfig.LoadHarnessPolicy(opts).Disabled("codex"); got {
		t.Fatal("reset left codex disabled")
	}
}

func TestDisabledHarnessDashboardFinalLeadGuardAndReset(t *testing.T) {
	_, opts := dashboardTierFixture(t)
	backend, err := DashboardConfigBackend("ws", opts, NewDashboardSessionSource(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	daemon, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: t.TempDir(), Home: t.TempDir(), Config: backend})
	if err != nil {
		t.Fatal(err)
	}
	defer daemon.Close()
	base := fmt.Sprintf("http://127.0.0.1:%d", daemon.Endpoint().Port)
	cookie := dashboardCookieForTest(t, daemon)
	post := func(path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, base+path, strings.NewReader(string(raw)))
		req.RemoteAddr = "127.0.0.1:12345"
		req.AddCookie(cookie)
		req.Header.Set("Origin", base)
		req.Header.Set("Content-Type", "application/json")
		out := httptest.NewRecorder()
		daemon.Handler().ServeHTTP(out, req)
		return out
	}
	stored := func() string {
		t.Helper()
		overrides, err := wsconfig.GlobalOverrides(opts)
		if err != nil {
			t.Fatal(err)
		}
		return overrides[wsconfig.ItemAgentDisabledHarnesses]
	}

	out := post("/api/config/set", map[string]any{"scope": "global", "key": wsconfig.ItemAgentDisabledHarnesses, "value": "codex,claude"})
	if out.Code != http.StatusOK {
		t.Fatalf("dashboard set = %d %s", out.Code, out.Body)
	}
	if got := stored(); got != "codex,claude" {
		t.Fatalf("dashboard stored policy = %q, want codex,claude", got)
	}

	for _, value := range []string{"claude,codex,agy,pi-rpc,werk", "123", "pi"} {
		out = post("/api/config/set", map[string]any{"scope": "global", "key": wsconfig.ItemAgentDisabledHarnesses, "value": value})
		if out.Code != http.StatusBadRequest {
			t.Fatalf("dashboard set %q = %d %s; want 400", value, out.Code, out.Body)
		}
		if got := stored(); got != "codex,claude" {
			t.Fatalf("refused dashboard value %q changed stored policy to %q", value, got)
		}
	}
	out = post("/api/config/reset", map[string]any{"scope": "global", "key": wsconfig.ItemAgentDisabledHarnesses})
	if out.Code != http.StatusOK {
		t.Fatalf("dashboard reset = %d %s", out.Code, out.Body)
	}
	if got := stored(); got != "" {
		t.Fatalf("dashboard reset stored policy = %q, want empty", got)
	}
	if wsconfig.LoadHarnessPolicy(opts).Disabled("codex") || wsconfig.LoadHarnessPolicy(opts).Disabled("claude") {
		t.Fatal("dashboard reset left harnesses disabled")
	}
}

func TestDisabledHarnessT0RoundTripAndGraphResave(t *testing.T) {
	f := roleRenderFixture(t)
	opts := f.s.configOptions()
	path, err := wsconfig.GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	seed := `{"schema_version":1,"future_field":{"keep":true},"overrides":{"future.override":"keep"},"structured_overrides":{"agent.tier_routing":{"nodes":{"review":{"*":"codex.*"}},"bundles":{"codexbundle":{"harness":"codex","model":"codex-model"}}}}}`
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}
	wsconfig.InvalidatePath(path)

	disabledHarnessSetPolicy(t, f, 1, "codex")
	got := configGetJSON(t, f.s, 2, map[string]any{"key": wsconfig.ItemAgentDisabledHarnesses, "session_key": f.leadKey})
	if got.Value != "codex" || got.Scope != "global" {
		t.Fatalf("config.get disabled harnesses = %+v, want codex at global", got)
	}
	beforeRouting := storedRouting(t, f)
	before, err := wsconfig.LoadTierRouting(opts)
	if err != nil {
		t.Fatal(err)
	}

	// Re-saving the stored graph while codex is disabled keeps its disabled
	// references and leaves the sibling scalar and unknown T0 members intact.
	text, isErr := tuneRouting(t, f, 3, map[string]any{
		"nodes":   map[string]any{"review": map[string]any{"*": "codex.*"}},
		"bundles": map[string]any{"codexbundle": map[string]any{"harness": "codex", "model": "codex-model"}},
	}, nil)
	if isErr {
		t.Fatalf("re-save stored graph while codex disabled: %s", text)
	}
	if afterRouting := storedRouting(t, f); afterRouting != beforeRouting {
		t.Fatalf("graph re-save mutated stored routing:\n before %s\n after  %s", beforeRouting, afterRouting)
	}
	after, err := wsconfig.LoadTierRouting(opts)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("graph re-save changed parsed routing: %v, %+v", err, after)
	}
	overrides, err := wsconfig.GlobalOverrides(opts)
	if err != nil || overrides[wsconfig.ItemAgentDisabledHarnesses] != "codex" || overrides["future.override"] != "keep" {
		t.Fatalf("graph re-save lost sibling overrides: %v, %v", overrides, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"future_field"`) || !strings.Contains(string(raw), `"future.override"`) {
		t.Fatalf("graph re-save lost T0 unknown members: %s", raw)
	}
	if !strings.Contains(string(raw), `"agent.disabled_harnesses": "codex"`) && !strings.Contains(string(raw), `"agent.disabled_harnesses":"codex"`) {
		t.Fatalf("graph re-save lost disabled scalar: %s", raw)
	}
}

func TestDisabledHarnessConfigResolveAgentAndAutomaticFallback(t *testing.T) {
	f := roleRenderFixture(t)
	opts := f.s.configOptions()
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(opts, "medium", "claude", "claude-medium", "", "high"); err != nil {
		t.Fatalf("set default medium: %v", err)
	}
	baseline, text, isErr := disabledHarnessResolveAgent(t, f, 1, "medium", "custom")
	if isErr || baseline.Backend != "claude" || baseline.Model != "claude-medium" || baseline.Effort != "high" {
		t.Fatalf("baseline medium = %+v (%v): %s", baseline, isErr, text)
	}

	disabledHarnessSetPolicy(t, f, 2, "claude")
	fallback, text, isErr := disabledHarnessResolveAgent(t, f, 3, "medium", "custom")
	if isErr || fallback.Backend != "codex" || fallback.Model == "" {
		t.Fatalf("alias fallback with claude disabled = %+v (%v): %s", fallback, isErr, text)
	}
	if _, text, isErr := disabledHarnessResolveAgent(t, f, 4, "medium", "claude"); !isErr || !strings.Contains(text, "disabled_harness") || !strings.Contains(text, `"claude"`) {
		t.Fatalf("explicit disabled claude = error %v: %s; want disabled_harness naming claude", isErr, text)
	}

	disabledHarnessSetPolicy(t, f, 5, "claude,codex")
	if _, text, isErr := disabledHarnessResolveAgent(t, f, 6, "medium", "custom"); !isErr || !strings.Contains(text, "disabled_harness") {
		t.Fatalf("all fallback targets disabled = error %v: %s; want disabled_harness", isErr, text)
	}
	disabledHarnessResetPolicy(t, f, 7)
	restored, text, isErr := disabledHarnessResolveAgent(t, f, 8, "medium", "custom")
	if isErr || restored.Backend != "claude" || restored.Model != "claude-medium" {
		t.Fatalf("restored medium = %+v (%v): %s", restored, isErr, text)
	}

	// Stored Pi routing redirects to werk; fresh direct pi.* resolves pi-rpc.
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(opts, "large", "werk", "prov/large-model", "werk", "high"); err != nil {
		t.Fatalf("set werk large: %v", err)
	}
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(opts, "small", "pi-rpc", "pi-small", "pi-rpc", "low"); err != nil {
		t.Fatalf("set pi-rpc small: %v", err)
	}
	setRouting(t, f.s, `{"nodes":{"implement":{"*":"pi.*"}}}`)

	disabledHarnessSetPolicy(t, f, 9, "werk")
	if _, text, isErr := disabledHarnessResolveAgent(t, f, 10, "ticket-worker:large", "claude"); !isErr || !strings.Contains(text, "disabled_harness") || !strings.Contains(text, `"werk"`) {
		t.Fatalf("stored Pi route with werk disabled = error %v: %s; want disabled_harness naming werk", isErr, text)
	}
	direct, text, isErr := disabledHarnessResolveAgent(t, f, 11, "pi.small", "pi")
	if isErr || direct.Backend != "pi-rpc" || direct.Model != "pi-small" {
		t.Fatalf("direct pi.small with werk disabled = %+v (%v): %s", direct, isErr, text)
	}

	disabledHarnessResetPolicy(t, f, 12)
	disabledHarnessSetPolicy(t, f, 13, "pi-rpc")
	if _, text, isErr := disabledHarnessResolveAgent(t, f, 14, "pi.small", "pi"); !isErr || !strings.Contains(text, "disabled_harness") || !strings.Contains(text, `"pi-rpc"`) {
		t.Fatalf("direct pi.small with pi-rpc disabled = error %v: %s; want disabled_harness naming pi-rpc", isErr, text)
	}
	stored, text, isErr := disabledHarnessResolveAgent(t, f, 15, "ticket-worker:large", "claude")
	if isErr || stored.Backend != "werk" || stored.Model != "prov/large-model" {
		t.Fatalf("stored Pi route with pi-rpc disabled = %+v (%v): %s", stored, isErr, text)
	}
}

func TestDisabledHarnessDashboardTierViewStoredRefsAndReenable(t *testing.T) {
	rsrc, opts := dashboardTierFixture(t)
	raw := `{"nodes":{"review":{"*":"codex.*"}},"bundles":{"codexbundle":{"harness":"codex","model":"codex-model"}}}`
	setTierRoutingStored(t, opts, wsconfig.ScopeGlobal, raw)
	resolver := wsconfig.NewResolver(opts, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemAgentDisabledHarnesses, "codex", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	before, err := wsconfig.LoadTierRoutingStored(opts, wsconfig.ScopeGlobal)
	if err != nil {
		t.Fatal(err)
	}
	view, err := dashboardTierRoutingView(rsrc, opts, nil, "claude", nil)
	if err != nil {
		t.Fatal(err)
	}
	if view.Error != "" {
		t.Fatalf("dashboard view error: %s", view.Error)
	}
	if !disabledHarnessContains(view.DisabledHarnesses, "codex") || disabledHarnessContains(view.Harnesses, "codex") || !disabledHarnessContains(view.Harnesses, "claude") {
		t.Fatalf("dashboard harness filtering: disabled=%v harnesses=%v", view.DisabledHarnesses, view.Harnesses)
	}
	if view.Stored == nil || view.Stored.Nodes["review"]["*"] != "codex.*" || view.Stored.Bundles["codexbundle"].Model != "codex-model" {
		t.Fatalf("dashboard stored refs were not preserved: %+v", view.Stored)
	}
	if why := view.Unavailable["codex"]; !strings.Contains(why, "disabled_harness") || !strings.Contains(why, `"codex"`) {
		t.Fatalf("dashboard unavailable codex = %q; want disabled_harness naming codex", why)
	}
	reviewRoute := tierViewRoute(t, tierViewNode(t, view, "review"), "large")
	if reviewRoute.Harness != "codex" || !strings.Contains(reviewRoute.Unavailable, "disabled_harness") || reviewRoute.BindingError != reviewRoute.Unavailable {
		t.Fatalf("disabled stored route = %+v", reviewRoute)
	}
	foundBundle := false
	for _, bundle := range view.Bundles {
		if bundle.Name != "codexbundle" {
			continue
		}
		foundBundle = true
		if bundle.Route.Harness != "codex" || !strings.Contains(bundle.Route.Unavailable, "disabled_harness") {
			t.Fatalf("disabled stored bundle route = %+v", bundle.Route)
		}
	}
	if !foundBundle {
		t.Fatalf("stored bundle missing from dashboard view: %+v", view.Bundles)
	}
	after, err := wsconfig.LoadTierRoutingStored(opts, wsconfig.ScopeGlobal)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("dashboard read mutated stored routing: %v, %+v", err, after)
	}

	if err := resolver.Unset(wsconfig.ItemAgentDisabledHarnesses, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	restored, err := dashboardTierRoutingView(rsrc, opts, nil, "claude", nil)
	if err != nil || restored.Error != "" {
		t.Fatalf("restored dashboard view: %v %q", err, restored.Error)
	}
	if len(restored.DisabledHarnesses) != 0 || !disabledHarnessContains(restored.Harnesses, "codex") {
		t.Fatalf("re-enable did not restore selector: disabled=%v harnesses=%v", restored.DisabledHarnesses, restored.Harnesses)
	}
	if why := restored.Unavailable["codex"]; why != "" {
		t.Fatalf("re-enable left codex unavailable: %q", why)
	}
	restoredRoute := tierViewRoute(t, tierViewNode(t, restored, "review"), "large")
	if restoredRoute.Harness != "codex" || restoredRoute.Unavailable != "" || restoredRoute.BindingError != "" {
		t.Fatalf("re-enabled stored route = %+v", restoredRoute)
	}
	afterRestore, err := wsconfig.LoadTierRoutingStored(opts, wsconfig.ScopeGlobal)
	if err != nil || !reflect.DeepEqual(before, afterRestore) {
		t.Fatalf("re-enable mutated stored routing: %v, %+v", err, afterRestore)
	}
}

func TestDisabledHarnessSpawnRefusalPrecedesRunnerAndRouting(t *testing.T) {
	agents := newFakePiAgents()
	f := agentLeadFixture(t, wsManifests(), agents)
	tune := func(id int, value string) {
		t.Helper()
		resp := callToolOnce(t, f.server, id, "config.tune", map[string]any{
			"session_key": f.key,
			"key":         wsconfig.ItemAgentDisabledHarnesses,
			"scope":       "global",
			"value":       value,
		})
		if toolIsError(t, resp) {
			t.Fatalf("set disabled harnesses %q: %s", value, toolText(t, resp))
		}
	}
	spawn := func(id int, tier string) (string, bool) {
		t.Helper()
		resp := callToolOnce(t, f.server, id, "agent.spawn", map[string]any{
			"session_key": f.key,
			"prompt":      "x",
			"tier":        tier,
			"authority":   "read-only",
		})
		return toolText(t, resp), toolIsError(t, resp)
	}

	tune(1, "codex")
	text, isErr := spawn(2, "codex.small")
	if !isErr || !strings.Contains(text, "disabled_harness") || !strings.Contains(text, `"codex"`) {
		t.Fatalf("disabled codex.small spawn = error %v: %s", isErr, text)
	}
	if len(agents.agent.requests) != 0 || len(agents.agent.callers) != 0 {
		t.Fatalf("disabled spawn reached runner: requests=%d callers=%d", len(agents.agent.requests), len(agents.agent.callers))
	}

	tune(3, "pi-rpc")
	text, isErr = spawn(4, "pi.small")
	if !isErr || !strings.Contains(text, "disabled_harness") || !strings.Contains(text, `"pi-rpc"`) {
		t.Fatalf("disabled pi.small spawn = error %v: %s", isErr, text)
	}
	if len(agents.agent.requests) != 0 || len(agents.agent.callers) != 0 {
		t.Fatalf("disabled pi spawn reached runner: requests=%d callers=%d", len(agents.agent.requests), len(agents.agent.callers))
	}

	// werk disabled leaves a fresh direct pi.* launchable on pi-rpc.
	tune(5, "werk")
	if text, isErr = spawn(6, "pi.small"); isErr {
		t.Fatalf("direct pi.small with werk disabled = %s", text)
	}
	if len(agents.agent.requests) != 1 || agents.agent.requests[0].Tier != "pi-rpc.small" {
		t.Fatalf("runner requests = %+v, want one pi-rpc.small", agents.agent.requests)
	}
}
