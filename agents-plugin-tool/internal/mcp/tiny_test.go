package mcp

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

func TestDynamicTierRouterUsesTinyDefaultWithPreRouterOff(t *testing.T) {
	f := newDynamicRouterSpawnFixture(t)
	if value, ok := wsconfig.GlobalOverride(f.cfg, wsconfig.ItemAgentUserMessagePreRouter); ok {
		t.Fatalf("legacy pre-router default = %q", value)
	}
	setGlobalConfigForTest(t, f.server, f.key, wsconfig.ItemAgentTierRoutingDynamic, "true")
	// decision is unset, so the dynamic router resolves the shared decision
	// default independently of the opt-in user-message pre-router flag.
	f.claudePool.replyFn = func(string) (string, error) { return `{"tier":"large"}`, nil }

	raw := callToolWithKey(t, f.server, 2, f.key, "agent.spawn", map[string]any{
		"prompt":    "inspect repo",
		"tier":      "medium",
		"authority": "read-only",
		"format":    "json",
	})
	var res wsagent.AgentSpawnResult
	if err := json.Unmarshal([]byte(raw), &res); err != nil || res.Address == "" {
		t.Fatalf("agent.spawn dynamic default tiny = %q (%v)", raw, err)
	}
	if f.claudePool.callCount() != 1 || f.codexPool.callCount() != 0 {
		t.Fatalf("classifier calls: claude=%d codex=%d, want 1, 0", f.claudePool.callCount(), f.codexPool.callCount())
	}
	if len(f.claudePool.specs) != 1 {
		t.Fatalf("classifier specs = %+v", f.claudePool.specs)
	}
	spec := f.claudePool.specs[0]
	if !spec.Ephemeral || spec.Model != "haiku" || spec.Effort != "low" {
		t.Fatalf("classifier StartSpec = %+v, want ephemeral claude default haiku/low", spec)
	}
	if value, ok := wsconfig.GlobalOverride(f.cfg, wsconfig.ItemAgentUserMessagePreRouter); ok {
		t.Fatalf("dynamic classifier set legacy pre-router = %q", value)
	}
	worker, _ := f.claudeWork.waitStart(t, 0)
	if worker.Model != "claude-opus-test" {
		t.Fatalf("spawned worker spec = %+v, want dynamically chosen large model claude-opus-test", worker)
	}
}

func TestLegacyPreRouterConfigRemainsT0CompatibleAndDocumentedNoOp(t *testing.T) {
	t.Parallel()
	server, _, lead := newParallelManifestServer(t)

	if resp := keyedCall(t, server, 950001, lead, "config.tune", map[string]any{
		"key": wsconfig.ItemAgentUserMessagePreRouter, "value": "true",
	}); toolIsError(t, resp) {
		t.Fatalf("legacy pre-router config.tune: %s", toolText(t, resp))
	}
	got := configGetJSON(t, server, 950002, map[string]any{
		"session_key": lead, "key": wsconfig.ItemAgentUserMessagePreRouter,
	})
	if got.Value != "true" || got.Scope != string(wsconfig.ScopeGlobal) {
		t.Fatalf("legacy pre-router config.get = %+v, want true at global scope", got)
	}
	list := keyedCall(t, server, 950003, lead, "config.list", map[string]any{})
	if toolIsError(t, list) {
		t.Fatalf("legacy pre-router config.list: %s", toolText(t, list))
	}
	text := toolText(t, list)
	for _, want := range []string{
		wsconfig.ItemAgentUserMessagePreRouter,
		"no runtime effect",
		"Unified Session Controls",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("config.list missing %q:\n%s", want, text)
		}
	}
	// The pre-router assertions above are the positive sentinels that the
	// listing rendered. agent.tiny is deprecated (6187): it stays directly
	// writable/readable but must not appear in config.list discovery.
	if strings.Contains(text, wsconfig.ItemAgentTiny) {
		t.Fatalf("config.list exposed deprecated %s:\n%s", wsconfig.ItemAgentTiny, text)
	}
}

func TestDynamicTierRouterExplicitDecisionRouteIgnoresTiny(t *testing.T) {
	f := newDynamicRouterSpawnFixture(t)
	setGlobalConfigForTest(t, f.server, f.key, wsconfig.ItemAgentTierRoutingDynamic, "true")
	// Both deprecated keys stay stored at the configuration surface but are
	// not read at runtime; the explicit decision route selects the classifier.
	setGlobalConfigForTest(t, f.server, f.key, wsconfig.ItemAgentTiny, `{"harness":"claude","model":"explicit-tiny","effort":"low"}`)
	setGlobalConfigForTest(t, f.server, f.key, wsconfig.ItemAgentTierRoutingDynamicClassifier, "codex.small")
	setRouting(t, f.server, `{"nodes":{"decision":{"*":"codex.small"}}}`)
	f.codexPool.replyFn = func(string) (string, error) { return `{"tier":"large"}`, nil }

	raw := callToolWithKey(t, f.server, 2, f.key, "agent.spawn", map[string]any{
		"prompt":    "inspect repo",
		"tier":      "medium",
		"authority": "read-only",
		"format":    "json",
	})
	var res wsagent.AgentSpawnResult
	if err := json.Unmarshal([]byte(raw), &res); err != nil || res.Address == "" {
		t.Fatalf("agent.spawn explicit classifier = %q (%v)", raw, err)
	}
	if f.codexPool.callCount() != 1 || f.claudePool.callCount() != 0 {
		t.Fatalf("classifier calls: codex=%d claude=%d, want 1, 0", f.codexPool.callCount(), f.claudePool.callCount())
	}
	if len(f.codexPool.specs) != 1 {
		t.Fatalf("classifier specs = %+v", f.codexPool.specs)
	}
	spec := f.codexPool.specs[0]
	if spec.Model != "codex-mini-test" || spec.Effort != "low" {
		t.Fatalf("explicit classifier StartSpec = %+v, want decision codex.small codex-mini-test/low", spec)
	}
	worker, _ := f.claudeWork.waitStart(t, 0)
	if worker.Model != "claude-opus-test" {
		t.Fatalf("spawned worker spec = %+v, want dynamically chosen large model claude-opus-test", worker)
	}
}

func TestDynamicTierRouterTinyConfigValidationAndMalformedIgnored(t *testing.T) {
	f := newDynamicRouterSpawnFixture(t)
	resolver := f.server.sessionResolver(f.key, builtinConfigDefaults())
	if v, err := resolver.Get(f.key, wsconfig.ItemAgentUserMessagePreRouter); err != nil || v.Value != "false" {
		t.Fatalf("default pre-router = (%+v, %v), want false", v, err)
	}
	if _, ok := wsconfig.GlobalOverride(f.cfg, wsconfig.ItemAgentUserMessagePreRouter); ok {
		t.Fatal("legacy pre-router default set")
	}
	if out := callToolWithKey(t, f.server, 2, f.key, "config.tune", map[string]any{
		"key": wsconfig.ItemAgentTiny, "value": `{"harness":"claude"}`,
	}); !strings.Contains(out, wsconfig.ItemAgentTiny+" requires") {
		t.Fatalf("malformed tiny tune = %q, want validation error naming %s", out, wsconfig.ItemAgentTiny)
	}
	if out := callToolWithKey(t, f.server, 3, f.key, "config.tune", map[string]any{
		"key": wsconfig.ItemAgentTiny, "value": ` { "harness" : "codex" , "model" : "gpt-5.6-luna" , "effort" : "low" } `,
	}); strings.Contains(out, "error") {
		t.Fatalf("valid tiny tune = %q", out)
	}
	if v, err := resolver.Get(f.key, wsconfig.ItemAgentTiny); err != nil || v.Value != `{"harness":"codex","model":"gpt-5.6-luna","effort":"low"}` {
		t.Fatalf("normalized tiny = (%+v, %v)", v, err)
	}

	// Deprecated (6187): the stored legacy tiny value stays directly
	// readable above, but config.list discovery (view and tuning knobs)
	// must not expose the key. A visible sentinel proves the listing
	// rendered before the absence assertion.
	listOut := callToolWithKey(t, f.server, 5, f.key, "config.list", map[string]any{"format": "json"})
	if !strings.Contains(listOut, "workflow.lang") {
		t.Fatalf("config.list sentinel workflow.lang missing; listing did not render:\n%s", listOut)
	}
	if strings.Contains(listOut, wsconfig.ItemAgentTiny) {
		t.Fatalf("config.list exposed deprecated tiny key:\n%s", listOut)
	}
	if v, err := resolver.Get(f.key, wsconfig.ItemAgentTiny); err != nil || v.Value != `{"harness":"codex","model":"gpt-5.6-luna","effort":"low"}` {
		t.Fatalf("tiny after hidden config.list = (%+v, %v), want preserved legacy value", v, err)
	}

	// No generic tier: tiny is a decision slot only.
	if wsconfig.NormalizedTier("tiny") != "" || f.server.validateDynamicTierChoice("tiny", wsagent.BackendClaude, f.cfg) {
		t.Fatal("tiny was accepted as a generic spawn tier")
	}

	setGlobalConfigForTest(t, f.server, f.key, wsconfig.ItemAgentTierRoutingDynamic, "true")
	path, err := wsconfig.GlobalPath(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	configBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc wsconfig.Config
	if err := json.Unmarshal(configBytes, &doc); err != nil {
		t.Fatal(err)
	}
	doc.Overrides[wsconfig.ItemAgentTiny] = `{broken`
	broken, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, broken, 0o600); err != nil {
		t.Fatal(err)
	}
	wsconfig.InvalidatePath(path)

	// A malformed stored agent.tiny is not read at runtime: the unset
	// decision still resolves to the claude lightweight default, whose
	// classifier reply (the fake pool's default small) selects claude small.
	raw := callToolWithKey(t, f.server, 4, f.key, "agent.spawn", map[string]any{
		"prompt":    "inspect repo",
		"tier":      "medium",
		"authority": "read-only",
		"format":    "json",
	})
	var res wsagent.AgentSpawnResult
	if err := json.Unmarshal([]byte(raw), &res); err != nil || res.Address == "" {
		t.Fatalf("agent.spawn malformed tiny = %q (%v)", raw, err)
	}
	if f.claudePool.startCount() != 1 || f.codexPool.startCount() != 0 {
		t.Fatalf("malformed tiny classifier starts: claude=%d codex=%d, want 1, 0 (decision default)", f.claudePool.startCount(), f.codexPool.startCount())
	}
	if spec := f.claudePool.specs[0]; !spec.Ephemeral || spec.Model != "haiku" || spec.Effort != "low" {
		t.Fatalf("classifier StartSpec = %+v, want ephemeral claude default haiku/low", spec)
	}
	worker, _ := f.claudeWork.waitStart(t, 0)
	if worker.Model != "claude-haiku-test" {
		t.Fatalf("malformed tiny spawn = %+v, want decision-selected small model claude-haiku-test", worker)
	}
}
