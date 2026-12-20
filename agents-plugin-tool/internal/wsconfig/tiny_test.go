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

func decisionGraphForTest(t *testing.T, opts Options) *TierGraph {
	t.Helper()
	graph, err := LoadTierGraph(opts, nil, []string{"claude", "codex", "agy", "pi-rpc", "werk"})
	if err != nil {
		t.Fatal(err)
	}
	return graph
}

func TestDecisionResolveDefaultsAndSmallFallbackAcrossHarnesses(t *testing.T) {
	opts := newTinyTestOptions(t)
	graph := decisionGraphForTest(t, opts)
	cases := []struct {
		harness string
		want    TierResolution
	}{
		{harness: "claude", want: TierResolution{Token: "decision:small", Harness: "claude", Size: "small", Model: "haiku", Effort: "low"}},
		{harness: "codex", want: TierResolution{Token: "decision:small", Harness: "codex", Size: "small", Model: "gpt-5.6-luna", Effort: "low"}},
		{harness: "agy", want: TierResolution{Token: "decision:small", Harness: "agy", Size: "small", Model: "gemini-4-hydrogen", Effort: "low"}},
		{harness: "pi-rpc", want: TierResolution{Token: "small", Harness: "pi-rpc", Size: "small"}},
		{harness: "werk", want: TierResolution{Token: "small", Harness: "werk", Size: "small"}},
	}
	for _, tc := range cases {
		got, err := graph.ResolveDecision(tc.harness, tc.harness)
		if err != nil || got.Token != tc.want.Token || got.Harness != tc.want.Harness || got.Size != tc.want.Size || got.Model != tc.want.Model || got.Effort != tc.want.Effort || got.Bundle != "" {
			t.Errorf("ResolveDecision(%q) = (%+v, %v), want %+v with no bundle", tc.harness, got, err, tc.want)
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

func TestDecisionIgnoresExplicitGlobalTiny(t *testing.T) {
	opts := newTinyTestOptions(t)
	resolver := NewResolver(opts, nil, nil, nil)
	raw := `{"harness":"codex","model":"gpt-explicit","effort":"low"}`
	if err := resolver.Set(ItemAgentTiny, raw, SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	// The legacy agent.tiny value keeps its configuration read/write surface
	// (below) but is not read at runtime: an unset decision still resolves
	// to each caller's harness lightweight default.
	graph := decisionGraphForTest(t, opts)
	for harness, wantModel := range map[string]string{"claude": "haiku", "codex": "gpt-5.6-luna", "agy": "gemini-4-hydrogen"} {
		got, err := graph.ResolveDecision(harness, harness)
		if err != nil || got.Model != wantModel || got.Harness != harness {
			t.Errorf("ResolveDecision(%q) with stored legacy tiny = (%+v, %v), want %s default", harness, got, err, wantModel)
		}
	}
	if value, ok := GlobalOverride(opts, ItemAgentTiny); !ok || value != raw {
		t.Fatalf("stored legacy tiny = (%q, %t), want configuration value retained", value, ok)
	}
	if err := resolver.Unset(ItemAgentTiny, SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	if got, err := decisionGraphForTest(t, opts).ResolveDecision("claude", "claude"); err != nil || got.Model != "haiku" {
		t.Fatalf("ResolveDecision(claude) after reset = (%+v, %v), want builtin haiku", got, err)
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

	// A malformed legacy value already stored by a hand edit is retained at
	// the configuration surface but not read at runtime: decision resolution
	// still returns the caller's harness default instead of failing on it.
	path, err := GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"schema_version":1,"overrides":{"agent.tiny":"{broken"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	InvalidatePath(path)
	if got, err := decisionGraphForTest(t, opts).ResolveDecision("claude", "claude"); err != nil || got.Model != "haiku" {
		t.Fatalf("ResolveDecision(malformed stored tiny) = (%+v, %v), want builtin haiku default", got, err)
	}
}

func TestUserMessagePreRouterGlobalOnlyLegacyScalar(t *testing.T) {
	opts := newTinyTestOptions(t)
	if value, ok := GlobalOverride(opts, ItemAgentUserMessagePreRouter); ok || value != "" {
		t.Fatalf("pre-router default override = (%q, %t), want unset", value, ok)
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
	// The retired global gate keeps its legacy scalar text verbatim so old
	// callers and config files round-trip unchanged.
	for _, raw := range []string{"true", "false", " FALSE ", "1", "yes", "on", "", " TRUE "} {
		if err := resolver.Set(ItemAgentUserMessagePreRouter, raw, SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
			t.Fatalf("set legacy scalar %q: %v", raw, err)
		}
		if got, ok := GlobalOverride(opts, ItemAgentUserMessagePreRouter); !ok || got != raw {
			t.Fatalf("legacy scalar after set %q = (%q, %t)", raw, got, ok)
		}
	}
	if got, err := resolver.Get("", ItemAgentUserMessagePreRouter); err != nil || got.Value != " TRUE " || got.Scope != ScopeGlobal {
		t.Fatalf("resolver legacy scalar = (%+v, %v)", got, err)
	}

	// An unreadable global config still reports an error to config readers.
	path, err := GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"overrides":`), 0o600); err != nil {
		t.Fatal(err)
	}
	InvalidatePath(path)
	if _, err := GlobalOverrides(opts); err == nil {
		t.Fatal("malformed global config did not report an error")
	}
}

func TestTinyScalarOverridesSurviveLegacyWriterUnrelatedWriteAndReopen(t *testing.T) {
	opts := newTinyTestOptions(t)
	path, err := GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	tinyRaw := `{"harness":"codex","model":"gpt-legacy","effort":"low"}`
	writer := NewResolver(opts, nil, nil, nil)
	for key, value := range map[string]string{
		ItemAgentTiny:                 tinyRaw,
		ItemAgentUserMessagePreRouter: "true",
		"unknown.setting":             "old",
	} {
		if err := writer.Set(key, value, SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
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
	// The stored legacy tiny survives the legacy writer at the configuration
	// surface, but decision resolution does not read it.
	if got, err := decisionGraphForTest(t, reopened).ResolveDecision("claude", "claude"); err != nil || got.Harness != "claude" || got.Model != "haiku" || got.Effort != "low" {
		t.Fatalf("ResolveDecision after legacy writer/reopen = (%+v, %v), want claude haiku default", got, err)
	}
	if value, ok := GlobalOverride(reopened, ItemAgentUserMessagePreRouter); !ok || value != "true" {
		t.Fatalf("legacy pre-router scalar lost across legacy writer/reopen: (%q, %t)", value, ok)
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
	if got, err := decisionGraphForTest(t, reopened).ResolveDecision("werk", "werk"); err != nil || got.Harness != "werk" || got.Model != "" {
		t.Fatalf("ResolveDecision after unrelated write/reopen = (%+v, %v), want werk small fallback", got, err)
	}
	if value, ok := GlobalOverride(reopened, ItemAgentUserMessagePreRouter); !ok || value != "true" {
		t.Fatalf("legacy pre-router scalar lost across unrelated write/reopen: (%q, %t)", value, ok)
	}
}
