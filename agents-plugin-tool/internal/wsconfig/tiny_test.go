package wsconfig

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

func newTinyTestOptions(t *testing.T) Options {
	t.Helper()
	return Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
}

func TestResolveTinyDefaultsAndSmallFallbackAcrossHarnesses(t *testing.T) {
	opts := newTinyTestOptions(t)
	cases := []struct {
		harness string
		want    AgentTier
		found   bool
	}{
		{harness: "claude", want: AgentTier{Backend: "claude", Model: "haiku", Effort: "low"}, found: true},
		{harness: "codex", want: AgentTier{Backend: "codex", Model: "gpt-5.6-luna", Effort: "low"}, found: true},
		{harness: "agy", want: AgentTier{Backend: "agy", Model: "gemini-4-hydrogen", Effort: "low"}, found: true},
		{harness: "pi-rpc"},
		{harness: "werk"},
	}
	for _, tc := range cases {
		got, found, err := ResolveTiny(opts, tc.harness)
		if err != nil || found != tc.found || got != tc.want {
			t.Errorf("ResolveTiny(%q) = (%+v, %t, %v), want (%+v, %t, nil)", tc.harness, got, found, err, tc.want, tc.found)
		}
	}

	// tiny is a decision-only slot, not a fifth general-purpose tier.
	if slices.Contains(TierSizes, "tiny") {
		t.Fatalf("TierSizes = %v, must not include tiny", TierSizes)
	}
	if got := NormalizedTier("tiny"); got != "" {
		t.Fatalf("NormalizedTier(tiny) = %q, want empty", got)
	}
	graph, err := LoadTierGraph(opts, nil, []string{"claude", "codex", "agy", "pi-rpc", "werk"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := graph.Resolve("tiny", "claude"); err == nil {
		t.Fatal("tier graph resolved tiny as a generic tier")
	}
}

func TestResolveTinyExplicitGlobalOverridesHarnessDefaults(t *testing.T) {
	opts := newTinyTestOptions(t)
	resolver := NewResolver(opts, nil, nil, nil)
	raw := `{"harness":"codex","model":"gpt-explicit","effort":"low"}`
	if err := resolver.Set(ItemAgentTiny, raw, SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	want := AgentTier{Backend: "codex", Model: "gpt-explicit", Effort: "low"}
	for _, harness := range []string{"claude", "codex", "agy", "pi-rpc", "werk"} {
		got, found, err := ResolveTiny(opts, harness)
		if err != nil || !found || got != want {
			t.Errorf("ResolveTiny(%q) with explicit global tiny = (%+v, %t, %v), want (%+v, true, nil)", harness, got, found, err, want)
		}
	}
	if err := resolver.Unset(ItemAgentTiny, SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	if got, found, err := ResolveTiny(opts, "claude"); err != nil || !found || got.Model != "haiku" {
		t.Fatalf("ResolveTiny(claude) after reset = (%+v, %t, %v), want builtin haiku", got, found, err)
	}
}

func TestTinyRejectsMalformedInput(t *testing.T) {
	bad := []string{
		"",
		"null",
		"[]",
		"claude",
		"{}",
		`{"harness":"claude","model":"haiku"}`,
		`{"harness":"claude","model":"haiku","effort":""}`,
		`{"harness":"claude","model":"","effort":"low"}`,
		`{"harness":"claude","model":"haiku","effort":"low","extra":"x"}`,
		`{"Harness":"claude","model":"haiku","effort":"low"}`,
		`{"harness":"claude","harness":"codex","model":"haiku","effort":"low"}`,
		`{"harness":"claude","model":"haiku","effort":"low"}{}`,
		`{"harness":"claude","model":7,"effort":"low"}`,
		`{"harness":"gemini","model":"x","effort":"low"}`,
		`{"harness":"pi","model":"x","effort":"low"}`,
		`{"harness":"Claude","model":"haiku","effort":"low"}`,
		`{"harness":"claude","model":"https://example/model","effort":"low"}`,
		`{"harness":"claude","model":"haiku","effort":"LOW"}`,
	}
	opts := newTinyTestOptions(t)
	resolver := NewResolver(opts, nil, nil, nil)
	for _, raw := range bad {
		if got, err := NormalizeTiny(raw); err == nil || got != "" {
			t.Errorf("NormalizeTiny(%q) = (%q, %v), want error", raw, got, err)
		}
		if err := resolver.Set(ItemAgentTiny, raw, SetOptions{ExplicitScope: ScopeGlobal}); err == nil {
			t.Errorf("Set(agent.tiny=%q) succeeded, want validation error", raw)
		}
	}
	if got, err := NormalizeTiny(` { "harness" : " claude ", "model" : " haiku ", "effort" : " low " } `); err != nil || got != `{"harness":"claude","model":"haiku","effort":"low"}` {
		t.Fatalf("NormalizeTiny(valid) = (%q, %v), want canonical JSON", got, err)
	}

	// A malformed value already stored by a hand edit or damaged file must be
	// reported rather than silently falling back to a harness default.
	path, err := GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"schema_version":1,"overrides":{"agent.tiny":"{broken"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	InvalidatePath(path)
	if got, found, err := ResolveTiny(opts, "claude"); err == nil || found {
		t.Fatalf("ResolveTiny(malformed stored tiny) = (%+v, %t, %v), want error", got, found, err)
	}
}

func TestUserMessagePreRouterEnabledOptInAndGlobalPrecedence(t *testing.T) {
	opts := newTinyTestOptions(t)
	if UserMessagePreRouterEnabled(opts) {
		t.Fatal("pre-router must default off")
	}
	if !GlobalOnly(ItemAgentTiny) || !GlobalOnly(ItemAgentUserMessagePreRouter) {
		t.Fatal("tiny and user_message_pre_router must be global-only")
	}
	resolver := NewResolver(opts, nil, nil, nil)
	for _, key := range []string{ItemAgentTiny, ItemAgentUserMessagePreRouter} {
		value := `{"harness":"claude","model":"haiku","effort":"low"}`
		if key == ItemAgentUserMessagePreRouter {
			value = "true"
		}
		if err := resolver.Set(key, value, SetOptions{ExplicitScope: ScopeProject}); err == nil {
			t.Errorf("%s accepted a project-scope write", key)
		}
	}
	if err := resolver.Set(ItemAgentUserMessagePreRouter, "true", SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	if !UserMessagePreRouterEnabled(opts) {
		t.Fatal("pre-router global true did not opt in")
	}
	for _, raw := range []string{"false", " FALSE ", "1", "yes", "on", ""} {
		if err := resolver.Set(ItemAgentUserMessagePreRouter, raw, SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
		if UserMessagePreRouterEnabled(opts) {
			t.Errorf("pre-router value %q enabled routing", raw)
		}
	}
	if err := resolver.Set(ItemAgentUserMessagePreRouter, " TRUE ", SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	if !UserMessagePreRouterEnabled(opts) {
		t.Fatal("trimmed case-insensitive true did not opt in")
	}

	// An unreadable global config fails closed.
	path, err := GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"overrides":`), 0o600); err != nil {
		t.Fatal(err)
	}
	InvalidatePath(path)
	if UserMessagePreRouterEnabled(opts) {
		t.Fatal("malformed global config enabled pre-router")
	}
}

func TestTinyScalarOverridesSurviveLegacyWriterUnrelatedWriteAndReopen(t *testing.T) {
	opts := newTinyTestOptions(t)
	path, err := GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	tinyRaw := `{"harness":"codex","model":"gpt-legacy","effort":"low"}`
	raw, err := json.Marshal(map[string]any{
		"schema_version": 1,
		"future":         map[string]bool{"flag": true},
		"overrides": map[string]string{
			ItemAgentTiny:                 tinyRaw,
			ItemAgentUserMessagePreRouter: "true",
			"unknown.setting":             "old",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	// Simulate an older writer that knows only Config: it drops unknown
	// top-level members but reserializes the known overrides map.
	var legacy Config
	if err := json.Unmarshal(raw, &legacy); err != nil {
		t.Fatal(err)
	}
	legacy.Overrides["workflow.lang"] = "Korean"
	rewritten, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, rewritten, 0o600); err != nil {
		t.Fatal(err)
	}
	InvalidatePath(path)
	reopened := Options{ConfigHome: opts.ConfigHome, CacheHome: opts.CacheHome}
	if got, found, err := ResolveTiny(reopened, "claude"); err != nil || !found || got != (AgentTier{Backend: "codex", Model: "gpt-legacy", Effort: "low"}) {
		t.Fatalf("ResolveTiny after legacy writer/reopen = (%+v, %t, %v)", got, found, err)
	}
	if !UserMessagePreRouterEnabled(reopened) {
		t.Fatal("pre-router opt-in lost across legacy writer/reopen")
	}
	files, err := FileLayers(reopened)
	if err != nil {
		t.Fatal(err)
	}
	if files[ScopeGlobal].Overrides[ItemAgentTiny] != tinyRaw || files[ScopeGlobal].Overrides["unknown.setting"] != "old" || files[ScopeGlobal].Overrides["workflow.lang"] != "Korean" {
		t.Fatalf("legacy round-trip changed overrides: %#v", files[ScopeGlobal].Overrides)
	}
	if files[ScopeGlobal].StructuredOverrides[ItemAgentTiny] != nil {
		t.Fatal("tiny was stored as a structured override instead of a scalar string")
	}

	resolver := NewResolver(reopened, nil, nil, nil)
	if err := resolver.Set("workflow.lang", "English", SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	InvalidatePath(path)
	files, err = FileLayers(reopened)
	if err != nil {
		t.Fatal(err)
	}
	if files[ScopeGlobal].Overrides[ItemAgentTiny] != tinyRaw || files[ScopeGlobal].Overrides[ItemAgentUserMessagePreRouter] != "true" {
		t.Fatalf("unrelated new write lost decision settings: %#v", files[ScopeGlobal].Overrides)
	}
	if got, found, err := ResolveTiny(reopened, "werk"); err != nil || !found || got.Model != "gpt-legacy" {
		t.Fatalf("ResolveTiny after unrelated write/reopen = (%+v, %t, %v)", got, found, err)
	}
	if !UserMessagePreRouterEnabled(reopened) {
		t.Fatal("pre-router opt-in lost across unrelated write/reopen")
	}
}
