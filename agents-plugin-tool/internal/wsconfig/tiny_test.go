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

func TestTinyResolveDefaultsAndSmallFallbackAcrossHarnesses(t *testing.T) {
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

func TestTinyResolveExplicitGlobalOverridesHarnessDefaults(t *testing.T) {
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
	if got, found, err := ResolveTiny(reopened, "claude"); err != nil || !found || got != (AgentTier{Backend: "codex", Model: "gpt-legacy", Effort: "low"}) {
		t.Fatalf("ResolveTiny after legacy writer/reopen = (%+v, %t, %v)", got, found, err)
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
	if got, found, err := ResolveTiny(reopened, "werk"); err != nil || !found || got.Model != "gpt-legacy" {
		t.Fatalf("ResolveTiny after unrelated write/reopen = (%+v, %t, %v)", got, found, err)
	}
	if value, ok := GlobalOverride(reopened, ItemAgentUserMessagePreRouter); !ok || value != "true" {
		t.Fatalf("legacy pre-router scalar lost across unrelated write/reopen: (%q, %t)", value, ok)
	}
}
