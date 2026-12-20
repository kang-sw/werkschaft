package wsagent

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

// seedDecisionRoutingRaw stores a tier-routing value directly in the
// global config file, bypassing the structured writer. Legacy per-size
// selectors for single-slot roles can only exist as such pre-existing
// stored text (new writes refuse them), which is the (6181) scenario.
func seedDecisionRoutingRaw(t *testing.T, cfg wsconfig.Options, raw string) {
	t.Helper()
	path, err := wsconfig.GlobalPath(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var doc wsconfig.Config
	if existing, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(existing, &doc); err != nil {
			t.Fatal(err)
		}
	}
	if doc.StructuredOverrides == nil {
		doc.StructuredOverrides = map[string]json.RawMessage{}
	}
	doc.StructuredOverrides[wsconfig.ItemAgentTierRouting] = json.RawMessage(raw)
	encoded, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	wsconfig.InvalidatePath(path)
}

func setDecisionLegacyKeys(t *testing.T, cfg wsconfig.Options) {
	t.Helper()
	resolver := wsconfig.NewResolver(cfg, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemAgentTiny, `{"harness":"codex","model":"deprecated-tiny","effort":"low"}`, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	if err := resolver.Set(wsconfig.ItemAgentTierRoutingDynamicClassifier, "codex.small", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
}

// (6181)+(6185): a decision node carrying only legacy per-size selectors
// is unset — tinyAcquire uses the caller's harness lightweight default
// (or small fallback), never a legacy selector or deprecated key.
func TestDecisionTinyAcquireIgnoresLegacySelectorsAndDeprecatedKeys(t *testing.T) {
	runner, cfg, pool := newTinyDecisionRunner(t, nil)
	setDecisionLegacyKeys(t, cfg)
	seedDecisionRoutingRaw(t, cfg, `{"nodes":{"decision":{"small":"claude.large","medium":"codex.large"}}}`)

	got, err := runner.tinyAcquire(pool, t.TempDir(), "reply-claude", BackendClaude, "decision system")
	if err != nil || got.Harness != BackendClaude || got.Model != "haiku" || got.Effort != "low" {
		t.Fatalf("tinyAcquire(claude, legacy-only decision) = %+v, %v, want haiku default", got, err)
	}
	got, err = runner.tinyAcquire(pool, t.TempDir(), "reply-werk", BackendWerk, "decision system")
	if err != nil || got.Harness != BackendWerk || got.Model != "werk-small" || got.Provider != wsconfig.WerkDefaultProvider {
		t.Fatalf("tinyAcquire(werk, legacy-only decision) = %+v, %v, want werk small fallback", got, err)
	}
}

// (6186) explicit routes: the shared decision acquisition resolves
// multi-slot bundles at the nominal small slot and single bundles at
// their only model, for any caller harness.
func TestDecisionTinyAcquireExplicitMultiAndSingleBundleRoutes(t *testing.T) {
	runner, cfg, pool := newTinyDecisionRunner(t, nil)
	setDecisionLegacyKeys(t, cfg)

	seedDecisionRoutingRaw(t, cfg, `{"nodes":{"decision":{"*":"multi:*"}},"bundles":{"multi":{"slots":{"small":{"harness":"codex","model":"multi-small","effort":"low"},"medium":{"harness":"codex","model":"multi-medium","effort":"high"}}}}}`)
	got, err := runner.tinyAcquire(pool, t.TempDir(), "reply", BackendClaude, "decision system")
	if err != nil || got.Harness != BackendCodex || got.Model != "multi-small" || got.Effort != "low" {
		t.Fatalf("tinyAcquire(multi) = %+v, %v, want codex multi-small", got, err)
	}

	seedDecisionRoutingRaw(t, cfg, `{"nodes":{"decision":{"*":"single"}},"bundles":{"single":{"harness":"agy","model":"single-m","effort":"high"}}}`)
	got, err = runner.tinyAcquire(pool, t.TempDir(), "reply", BackendWerk, "decision system")
	if err != nil || got.Harness != BackendAgy || got.Model != "single-m" || got.Effort != "high" {
		t.Fatalf("tinyAcquire(single) = %+v, %v, want agy single-m", got, err)
	}
}

// (6185) failure parity at the shared acquisition: every explicit-route
// refusal (dangling target, missing slot binding, disabled harness,
// pool-unavailable harness, provider gap) errors without falling back to
// a default model, another harness, or a deprecated key.
func TestDecisionTinyAcquireExplicitFailureParity(t *testing.T) {
	cases := []struct {
		name   string
		route  string
		mutate func(t *testing.T, runner *Runner, cfg wsconfig.Options, pool *fakeSupervisorPool)
	}{
		{
			name:  "dangling_target",
			route: `{"nodes":{"decision":{"*":"absent:*"}}}`,
		},
		{
			name:  "missing_slot_binding",
			route: `{"nodes":{"decision":{"*":"werk.xlarge"}}}`,
		},
		{
			name:  "disabled_harness",
			route: `{"nodes":{"decision":{"*":"codex.small"}}}`,
			mutate: func(t *testing.T, _ *Runner, cfg wsconfig.Options, _ *fakeSupervisorPool) {
				t.Helper()
				resolver := wsconfig.NewResolver(cfg, nil, nil, nil)
				if err := resolver.Set(wsconfig.ItemAgentDisabledHarnesses, BackendCodex, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name:  "pool_unavailable_harness",
			route: `{"nodes":{"decision":{"*":"codex.small"}}}`,
			mutate: func(t *testing.T, _ *Runner, _ wsconfig.Options, pool *fakeSupervisorPool) {
				t.Helper()
				pool.refusing = map[string]bool{BackendCodex: true}
			},
		},
		{
			name:  "provider_gap",
			route: `{"nodes":{"decision":{"*":"codex.small"}}}`,
			mutate: func(t *testing.T, runner *Runner, _ wsconfig.Options, _ *fakeSupervisorPool) {
				t.Helper()
				reg := runner.opts.Backends[BackendCodex]
				reg.Backend = providerGatedFakeBackend{
					fakeBackend: &fakeBackend{},
					gap:         func(string) string { return "missing codex credential for test" },
				}
				runner.opts.Backends[BackendCodex] = reg
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runner, cfg, pool := newTinyDecisionRunner(t, nil)
			setDecisionLegacyKeys(t, cfg)
			seedDecisionRoutingRaw(t, cfg, tc.route)
			if tc.mutate != nil {
				tc.mutate(t, runner, cfg, pool)
			}
			got, err := runner.tinyAcquire(pool, t.TempDir(), "reply", BackendClaude, "decision system")
			if err == nil {
				t.Fatalf("tinyAcquire(%s) = %+v, want refusal (no default/legacy retry)", tc.name, got)
			}
			if got.Model != "" || got.Harness != "" {
				t.Fatalf("tinyAcquire(%s) partial spec = %+v, want zero spec on refusal", tc.name, got)
			}
			if len(pool.requests()) != 0 {
				t.Fatalf("tinyAcquire(%s) executed pool requests despite refusal", tc.name)
			}
		})
	}
}

// The real alarm acquisition path (RunAlarmWatcher -> tinyAcquire):
// legacy-only decision selectors and deprecated keys are ignored, an
// explicit multi-bundle route is acquired, and an explicit refusal
// errors without executing any model or falling back.
func TestDecisionAlarmWatcherLegacyExplicitAndFailure(t *testing.T) {
	runner, cfg, pool := newTinyDecisionRunner(t, nil)
	setDecisionLegacyKeys(t, cfg)
	const answer = `{"suspected":[]}`
	schema := json.RawMessage(`{"type":"object"}`)

	seedDecisionRoutingRaw(t, cfg, `{"nodes":{"decision":{"small":"claude.large"}}}`)
	pool.script("haiku", supervisorPoolReply{text: answer})
	got, err := runner.RunAlarmWatcher(context.Background(), pool, t.TempDir(), "alarm-legacy", BackendClaude, "snap", "alarm system", schema)
	if err != nil || got != answer {
		t.Fatalf("alarm legacy-only = (%q, %v)", got, err)
	}
	if req := pool.requests()[0]; req.Acquire.Model != "haiku" || req.Acquire.Harness != BackendClaude {
		t.Fatalf("alarm legacy-only acquire = %+v, want haiku default", req.Acquire)
	}

	seedDecisionRoutingRaw(t, cfg, `{"nodes":{"decision":{"*":"multi:*"}},"bundles":{"multi":{"slots":{"small":{"harness":"codex","model":"multi-small","effort":"low"}}}}}`)
	pool.script("multi-small", supervisorPoolReply{text: answer})
	got, err = runner.RunAlarmWatcher(context.Background(), pool, t.TempDir(), "alarm-multi", BackendWerk, "snap", "alarm system", schema)
	if err != nil || got != answer {
		t.Fatalf("alarm explicit multi = (%q, %v)", got, err)
	}
	if req := pool.requests()[1]; req.Acquire.Model != "multi-small" || req.Acquire.Harness != BackendCodex {
		t.Fatalf("alarm explicit multi acquire = %+v, want codex multi-small", req.Acquire)
	}

	seedDecisionRoutingRaw(t, cfg, `{"nodes":{"decision":{"*":"absent:*"}}}`)
	before := len(pool.requests())
	if _, err := runner.RunAlarmWatcher(context.Background(), pool, t.TempDir(), "alarm-fail", BackendClaude, "snap", "alarm system", schema); err == nil {
		t.Fatal("alarm explicit dangling route succeeded, want acquisition failure")
	}
	if len(pool.requests()) != before {
		t.Fatalf("alarm failure executed %d pool requests, want no execution (no legacy/default retry)", len(pool.requests())-before)
	}
}

// The real user-message pre-router path (ClassifyPageInput ->
// tinyAcquire): a legacy-only decision selector still classifies with
// the unset default, an explicit decision bundle is the acquired model,
// and an explicit refusal fails open (no route, no pool execution).
func TestRouterClassifierDecisionLegacyExplicitAndFailure(t *testing.T) {
	f := newRouterFixture(t)
	cfg := f.config.Config
	setDecisionLegacyKeys(t, cfg)

	seedDecisionRoutingRaw(t, cfg, `{"nodes":{"decision":{"small":"codex.large","medium":"codex.large"}}}`)
	route, _ := f.classify(t, "explore_new", "Where is the entry point?")
	if route == nil {
		t.Fatal("pre-router legacy-only decision produced no route")
	}
	if req := f.pool.requests()[len(f.pool.requests())-1]; req.Acquire.Model != "haiku" || req.Acquire.Harness != BackendClaude {
		t.Fatalf("pre-router legacy-only acquire = %+v, want claude haiku default", req.Acquire)
	}

	seedDecisionRoutingRaw(t, cfg, `{"nodes":{"decision":{"*":"dbundle"}},"bundles":{"dbundle":{"harness":"claude","model":"decision-explicit","effort":"low"}}}`)
	staged, err := wsinbox.StageMessage(routerQuestion("What changed?"), time.Now(), false)
	if err != nil {
		t.Fatal(err)
	}
	f.pool.script("decision-explicit", supervisorPoolReply{text: routerDecision("explore_new")})
	if route := f.runner.ClassifyPageInput(context.Background(), f.c.id, staged.Entry()); route == nil {
		t.Fatal("pre-router explicit decision bundle produced no route")
	}
	if req := f.pool.requests()[len(f.pool.requests())-1]; req.Acquire.Model != "decision-explicit" {
		t.Fatalf("pre-router explicit acquire = %+v, want decision-explicit bundle model", req.Acquire)
	}

	seedDecisionRoutingRaw(t, cfg, `{"nodes":{"decision":{"*":"absent:*"}}}`)
	staged, err = wsinbox.StageMessage(routerQuestion("Anything else?"), time.Now(), false)
	if err != nil {
		t.Fatal(err)
	}
	before := len(f.pool.requests())
	if route := f.runner.ClassifyPageInput(context.Background(), f.c.id, staged.Entry()); route != nil {
		t.Fatal("pre-router explicit dangling decision produced a route, want fail-open nil")
	}
	if len(f.pool.requests()) != before {
		t.Fatal("pre-router failure executed the classifier pool (legacy/default retry)")
	}
}
