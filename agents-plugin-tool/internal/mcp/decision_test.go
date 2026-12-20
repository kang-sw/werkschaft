package mcp

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

// seedDecisionRoutingRawForTest stores a routing value directly in the
// fixture's global config file (preserving seeded tiers), bypassing the
// structured writer so legacy-only single-slot selectors can be staged.
func seedDecisionRoutingRawForTest(t *testing.T, cfg wsconfig.Options, raw string) {
	t.Helper()
	path, err := wsconfig.GlobalPath(cfg)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc wsconfig.Config
	if err := json.Unmarshal(encoded, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.StructuredOverrides == nil {
		doc.StructuredOverrides = map[string]json.RawMessage{}
	}
	doc.StructuredOverrides[wsconfig.ItemAgentTierRouting] = json.RawMessage(raw)
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, out, 0o600); err != nil {
		t.Fatal(err)
	}
	wsconfig.InvalidatePath(path)
}

func setDecisionLegacyClassifierKeys(t *testing.T, f *dynamicRouterSpawnFixture) {
	t.Helper()
	setGlobalConfigForTest(t, f.server, f.key, wsconfig.ItemAgentTiny, `{"harness":"codex","model":"deprecated-tiny","effort":"low"}`)
	setGlobalConfigForTest(t, f.server, f.key, wsconfig.ItemAgentTierRoutingDynamicClassifier, "codex.small")
}

// (6181)+(6185): a legacy-only decision selector is unset for the dynamic
// classifier too — neither it nor the deprecated classifier/tiny keys are
// read; the unset harness default classifies.
func TestDecisionDynamicClassifierIgnoresLegacySelectorsAndDeprecatedKeys(t *testing.T) {
	f := newDynamicRouterSpawnFixture(t)
	setGlobalConfigForTest(t, f.server, f.key, wsconfig.ItemAgentTierRoutingDynamic, "true")
	setDecisionLegacyClassifierKeys(t, f)
	seedDecisionRoutingRawForTest(t, f.cfg, `{"nodes":{"decision":{"small":"claude.large","medium":"codex.large"}}}`)

	spec, ok := f.server.resolveDynamicClassifier(wsagent.BackendClaude, f.cfg)
	if !ok || spec.Harness != wsagent.BackendClaude || spec.Model != "haiku" || spec.Effort != "low" {
		t.Fatalf("resolveDynamicClassifier(legacy-only) = %+v ok=%v, want claude haiku default", spec, ok)
	}

	f.claudePool.replyFn = func(string) (string, error) { return `{"tier":"large"}`, nil }
	raw := callToolWithKey(t, f.server, 2, f.key, "agent.spawn", map[string]any{
		"prompt": "inspect repo", "tier": "medium", "authority": "read-only", "format": "json",
	})
	var res wsagent.AgentSpawnResult
	if err := json.Unmarshal([]byte(raw), &res); err != nil || res.Address == "" {
		t.Fatalf("agent.spawn legacy-only decision = %q (%v)", raw, err)
	}
	if f.codexPool.startCount() != 0 || f.piRPCPool.startCount() != 0 {
		t.Fatalf("legacy classifier keys activated pools: codex=%d pi=%d", f.codexPool.startCount(), f.piRPCPool.startCount())
	}
	if len(f.claudePool.specs) != 1 || f.claudePool.specs[0].Model != "haiku" {
		t.Fatalf("classifier specs = %+v, want only the claude haiku default", f.claudePool.specs)
	}
	worker, _ := f.claudeWork.waitStart(t, 0)
	if worker.Model != "claude-opus-test" {
		t.Fatalf("spawned worker = %+v, want classifier-chosen large", worker)
	}
}

// (6186) explicit decision routes for the dynamic classifier: multi-slot
// bundles resolve at nominal small, single bundles at their model, and
// @caller keeps the caller's harness context.
func TestDecisionDynamicExplicitMultiSingleAndCallerRoutes(t *testing.T) {
	f := newDynamicRouterSpawnFixture(t)
	setDecisionLegacyClassifierKeys(t, f)

	setRouting(t, f.server, `{"nodes":{"decision":{"*":"multi:*"}},"bundles":{"multi":{"slots":{"small":{"harness":"codex","model":"multi-small","effort":"low"},"medium":{"harness":"codex","model":"multi-medium","effort":"high"}}}}}`)
	spec, ok := f.server.resolveDynamicClassifier(wsagent.BackendClaude, f.cfg)
	if !ok || spec.Harness != wsagent.BackendCodex || spec.Model != "multi-small" || spec.Effort != "low" {
		t.Fatalf("multi classifier = %+v ok=%v, want codex multi-small", spec, ok)
	}

	setRouting(t, f.server, `{"nodes":{"decision":{"*":"single"}},"bundles":{"single":{"harness":"claude","model":"single-m","effort":"high"}}}`)
	spec, ok = f.server.resolveDynamicClassifier(wsagent.BackendClaude, f.cfg)
	if !ok || spec.Harness != wsagent.BackendClaude || spec.Model != "single-m" || spec.Effort != "high" {
		t.Fatalf("single classifier = %+v ok=%v, want claude single-m", spec, ok)
	}

	setRouting(t, f.server, `{"nodes":{"decision":{"*":"@caller.small"}}}`)
	spec, ok = f.server.resolveDynamicClassifier(wsagent.BackendCodex, f.cfg)
	if !ok || spec.Harness != wsagent.BackendCodex || spec.Model != "codex-mini-test" {
		t.Fatalf("@caller classifier = %+v ok=%v, want codex codex-mini-test", spec, ok)
	}
}

// decisionCallerRefusalBinding refuses codex callers so the resolvedTierBinding
// caller-refusal branch is exercised through decisionBinding.
type decisionCallerRefusalBinding struct{ tierRootBinding }

func (decisionCallerRefusalBinding) CallerRefusal(_, harness string) string {
	if harness == wsagent.BackendCodex {
		return "codex refuses this caller for test"
	}
	return ""
}

// (6185) failure parity for dynamic routing: each explicit refusal kind
// fails closed to the originally requested tier with zero classifier
// pool starts — never a retry on another harness, the unset default, or
// a deprecated key.
func TestDecisionDynamicExplicitFailureParityNoLegacyRetry(t *testing.T) {
	cases := []struct {
		name   string
		route  string
		mutate func(f *dynamicRouterSpawnFixture)
	}{
		{
			name:  "dangling_target",
			route: `{"nodes":{"decision":{"*":"absent:*"}}}`,
		},
		{
			name:  "disabled_harness",
			route: `{"nodes":{"decision":{"*":"codex.small"}}}`,
			mutate: func(f *dynamicRouterSpawnFixture) {
				resolver := wsconfig.NewResolver(f.cfg, nil, nil, nil)
				if err := resolver.Set(wsconfig.ItemAgentDisabledHarnesses, wsagent.BackendCodex, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name:  "missing_binding",
			route: `{"nodes":{"decision":{"*":"werk.xlarge"}}}`,
		},
		{
			name:  "unavailable_harness",
			route: `{"nodes":{"decision":{"*":"agy.small"}}}`,
		},
		{
			name:  "caller_refusal",
			route: `{"nodes":{"decision":{"*":"codex.small"}}}`,
			mutate: func(f *dynamicRouterSpawnFixture) {
				f.server.callerBinding = decisionCallerRefusalBinding{}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newDynamicRouterSpawnFixture(t)
			setGlobalConfigForTest(t, f.server, f.key, wsconfig.ItemAgentTierRoutingDynamic, "true")
			setDecisionLegacyClassifierKeys(t, f)
			seedDecisionRoutingRawForTest(t, f.cfg, tc.route)
			if tc.mutate != nil {
				tc.mutate(f)
			}
			if spec, ok := f.server.resolveDynamicClassifier(wsagent.BackendClaude, f.cfg); ok {
				t.Fatalf("resolveDynamicClassifier(%s) = %+v, want refusal", tc.name, spec)
			}
			f.claudePool.replyFn = func(string) (string, error) { return `{"tier":"large"}`, nil }
			f.codexPool.replyFn = func(string) (string, error) { return `{"tier":"large"}`, nil }
			raw := callToolWithKey(t, f.server, 2, f.key, "agent.spawn", map[string]any{
				"prompt": "inspect repo", "tier": "medium", "authority": "read-only", "format": "json",
			})
			var res wsagent.AgentSpawnResult
			if err := json.Unmarshal([]byte(raw), &res); err != nil || res.Address == "" {
				t.Fatalf("agent.spawn(%s) = %q (%v)", tc.name, raw, err)
			}
			if f.claudePool.startCount() != 0 || f.codexPool.startCount() != 0 || f.piRPCPool.startCount() != 0 {
				t.Fatalf("%s: classifier pool started despite refusal (claude=%d codex=%d pi=%d)",
					tc.name, f.claudePool.startCount(), f.codexPool.startCount(), f.piRPCPool.startCount())
			}
			worker, _ := f.claudeWork.waitStart(t, 0)
			if worker.Model != "claude-sonnet-test" {
				t.Fatalf("%s: spawned %+v, want static requested medium fallback", tc.name, worker)
			}
		})
	}
}
