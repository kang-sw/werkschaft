package wsagent

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func newTinyDecisionRunner(t *testing.T, configure func(*wsconfig.Options)) (*Runner, wsconfig.Options, *fakeSupervisorPool) {
	t.Helper()
	setLookPath(t, func(file string) (string, error) { return file, nil })
	cfg := testConfig(t)
	for harness, model := range map[string]string{
		BackendClaude: "claude-small",
		BackendCodex:  "codex-small",
		BackendAgy:    "agy-small",
		BackendPiRPC:  "pi-small",
		BackendWerk:   "werk-small",
	} {
		if _, err := wsconfig.SetGlobalAgentsTierForHarness(cfg, "small", "", model, harness, "high"); err != nil {
			t.Fatalf("configure %s small tier: %v", harness, err)
		}
	}
	if configure != nil {
		configure(&cfg)
	}
	backends := map[string]BackendRegistration{}
	for _, harness := range []string{BackendClaude, BackendCodex, BackendAgy, BackendPiRPC, BackendWerk} {
		backends[harness] = BackendRegistration{
			Backend:       &fakeBackend{},
			Permission:    builtinPermission(harness),
			Lifecycle:     builtinLifecycle(harness),
			WorkerCapable: true,
			WorkerProfile: AgentWorkerProfile(harness),
		}
	}
	runner := NewRunner(Options{
		Dir:      t.TempDir(),
		Config:   cfg,
		Backends: backends,
		Keys:     &fakeKeys{},
		WSMCP: func(root string) (MCPCommand, error) {
			return MCPCommand{Command: "/bin/ws-mcp", Args: []string{"serve", "--stdio", "--root", root}}, nil
		},
	})
	t.Cleanup(runner.Close)
	return runner, cfg, newFakeSupervisorPool()
}

func TestTinyAcquireResolvesDefaultsAndSmallFallbackAcrossHarnesses(t *testing.T) {
	runner, cfg, pool := newTinyDecisionRunner(t, nil)
	if value, ok := wsconfig.GlobalOverride(cfg, wsconfig.ItemAgentUserMessagePreRouter); ok {
		t.Fatalf("legacy pre-router default = %q", value)
	}
	cases := []struct {
		harness string
		want    AcquireSpec
	}{
		{BackendClaude, AcquireSpec{Harness: BackendClaude, Model: "haiku", Effort: "low", Mode: PureOneShot, SystemPrompt: "decision system"}},
		{BackendCodex, AcquireSpec{Harness: BackendCodex, Model: "gpt-5.6-luna", Effort: "low", Mode: PureOneShot, SystemPrompt: "decision system"}},
		{BackendAgy, AcquireSpec{Harness: BackendAgy, Model: "gemini-4-hydrogen", Effort: "low", Mode: PureOneShot, SystemPrompt: "decision system"}},
		{BackendPiRPC, AcquireSpec{Harness: BackendPiRPC, Model: "pi-small", Effort: "high", Mode: PureOneShot, SystemPrompt: "decision system"}},
		{BackendWerk, AcquireSpec{Harness: BackendWerk, Provider: wsconfig.WerkDefaultProvider, Model: "werk-small", Effort: "high", Mode: PureOneShot, SystemPrompt: "decision system"}},
	}
	for _, tc := range cases {
		got, err := runner.tinyAcquire(pool, t.TempDir(), "reply-"+tc.harness, tc.harness, "decision system")
		if err != nil || got != tc.want {
			t.Errorf("tinyAcquire(%q) = (%+v, %v), want %+v", tc.harness, got, err, tc.want)
		}
	}
}

func TestTinyAcquireExplicitDecisionRouteWinsAcrossHarnesses(t *testing.T) {
	runner, cfg, pool := newTinyDecisionRunner(t, func(cfg *wsconfig.Options) {
		resolver := wsconfig.NewResolver(*cfg, nil, nil, nil)
		// A stored legacy agent.tiny is retained at the configuration surface
		// but no longer read at runtime; the explicit decision route wins.
		if err := resolver.Set(wsconfig.ItemAgentTiny, `{"harness":"codex","model":"deprecated-tiny","effort":"low"}`, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
		if err := resolver.Set(wsconfig.ItemAgentUserMessagePreRouter, "false", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
		if _, err := wsconfig.SetGlobalAgentsTierForHarness(*cfg, "small", "", "explicit-tiny", BackendClaude, "low"); err != nil {
			t.Fatal(err)
		}
		if err := resolver.SetStructured(wsconfig.ItemAgentTierRouting, json.RawMessage(`{"nodes":{"decision":{"*":"claude.small"}}}`), wsconfig.ScopeGlobal); err != nil {
			t.Fatal(err)
		}
	})
	if value, ok := wsconfig.GlobalOverride(cfg, wsconfig.ItemAgentUserMessagePreRouter); !ok || value != "false" {
		t.Fatalf("legacy pre-router scalar = %q, %t, want false", value, ok)
	}
	want := AcquireSpec{Harness: BackendClaude, Model: "explicit-tiny", Effort: "low", Mode: PureOneShot, SystemPrompt: "decision system"}
	for _, harness := range []string{BackendClaude, BackendCodex, BackendAgy, BackendPiRPC, BackendWerk} {
		got, err := runner.tinyAcquire(pool, t.TempDir(), "reply-"+harness, harness, "decision system")
		if err != nil || got != want {
			t.Errorf("tinyAcquire(%q) with explicit decision route = (%+v, %v), want %+v", harness, got, err, want)
		}
	}
}

func TestTinyAcquireIgnoresMalformedStoredTinyAndRejectsMalformedDecisionGraph(t *testing.T) {
	runner, cfg, pool := newTinyDecisionRunner(t, nil)
	if _, err := runner.tinyAcquire(nil, t.TempDir(), "reply", BackendClaude, "decision system"); err == nil {
		t.Fatal("nil pool accepted")
	}
	pool.refusing = map[string]bool{BackendClaude: true}
	if _, err := runner.tinyAcquire(pool, t.TempDir(), "reply", BackendClaude, "decision system"); err == nil {
		t.Fatal("pool refusing the selected harness accepted")
	}
	pool.refusing = nil

	path, err := wsconfig.GlobalPath(cfg)
	if err != nil {
		t.Fatal(err)
	}
	writeGlobal := func(mutate func(*wsconfig.Config)) {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var doc wsconfig.Config
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		mutate(&doc)
		broken, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, broken, 0o600); err != nil {
			t.Fatal(err)
		}
		wsconfig.InvalidatePath(path)
	}
	// A malformed legacy agent.tiny is not read at runtime: the unset
	// decision still resolves to the claude lightweight default.
	writeGlobal(func(doc *wsconfig.Config) {
		if doc.Overrides == nil {
			doc.Overrides = map[string]string{}
		}
		doc.Overrides[wsconfig.ItemAgentTiny] = `{"harness":"claude"}`
	})
	if got, err := runner.tinyAcquire(pool, t.TempDir(), "reply", BackendClaude, "decision system"); err != nil || got.Model != "haiku" || got.Harness != BackendClaude {
		t.Fatalf("tinyAcquire(malformed stored tiny) = (%+v, %v), want claude haiku default", got, err)
	}
	// A malformed tier-routing graph is refused rather than silently
	// defaulted: ResolveDecision surfaces the graph error with no retry.
	writeGlobal(func(doc *wsconfig.Config) {
		if doc.StructuredOverrides == nil {
			doc.StructuredOverrides = map[string]json.RawMessage{}
		}
		doc.StructuredOverrides[wsconfig.ItemAgentTierRouting] = json.RawMessage(`{"nodes":[]}`)
	})
	if _, err := runner.tinyAcquire(pool, t.TempDir(), "reply", BackendClaude, "decision system"); err == nil {
		t.Fatal("tinyAcquire(malformed decision graph) succeeded, want graph refusal")
	}
}

func TestRunAlarmWatcherUsesTinyWithPreRouterOffAndSmallFallback(t *testing.T) {
	runner, cfg, pool := newTinyDecisionRunner(t, nil)
	if value, ok := wsconfig.GlobalOverride(cfg, wsconfig.ItemAgentUserMessagePreRouter); ok {
		t.Fatalf("legacy pre-router default = %q", value)
	}
	const answer = `{"suspected":[]}`
	schema := json.RawMessage(`{"type":"object"}`)
	pool.script("haiku", supervisorPoolReply{text: answer})
	got, err := runner.RunAlarmWatcher(context.Background(), pool, t.TempDir(), "alarm-claude", BackendClaude, "alarm snapshot", "alarm system", schema)
	if err != nil || got != answer {
		t.Fatalf("claude watcher = (%q, %v)", got, err)
	}
	req := pool.requests()[0]
	if req.Acquire.Model != "haiku" || req.Acquire.Effort != "low" || req.Acquire.Harness != BackendClaude || req.Attribution.Tier != "tiny" {
		t.Fatalf("claude watcher request = %+v", req)
	}

	// pi-rpc and werk have no built-in decision default and retain the existing
	// small route, still attributed to the shared decision slot.
	pool.script("werk-small", supervisorPoolReply{text: answer})
	got, err = runner.RunAlarmWatcher(context.Background(), pool, t.TempDir(), "alarm-werk", BackendWerk, "alarm snapshot", "alarm system", schema)
	if err != nil || got != answer {
		t.Fatalf("werk watcher = (%q, %v)", got, err)
	}
	req = pool.requests()[1]
	if req.Acquire.Model != "werk-small" || req.Acquire.Effort != "high" || req.Acquire.Harness != BackendWerk || req.Attribution.Tier != "tiny" {
		t.Fatalf("werk watcher request = %+v", req)
	}
}
