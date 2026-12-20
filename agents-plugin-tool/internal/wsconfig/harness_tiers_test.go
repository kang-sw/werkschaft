package wsconfig

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func htPtr(s string) *string { return &s }

func htSet(model *string) HarnessTierEdit { return HarnessTierEdit{Action: "set", Model: model} }

func htReset() HarnessTierEdit { return HarnessTierEdit{Action: "reset"} }

func htAllSlots(small, medium, large, xlarge HarnessTierEdit) map[string]HarnessTierEdit {
	return map[string]HarnessTierEdit{
		"small": small, "medium": medium, "large": large, "xlarge": xlarge,
	}
}

func htOpts(t *testing.T) Options {
	t.Helper()
	return Options{ProjectRoot: t.TempDir(), ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
}

func htWriteRaw(t *testing.T, opts Options, global bool, content string) string {
	t.Helper()
	path, err := agentsConfigPath(opts, global)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	InvalidatePath(path)
	return path
}

func htWantTier(backend, model, effort, provider string) *AgentTier {
	return &AgentTier{Backend: backend, Model: model, Effort: effort, Provider: provider}
}

func checkHarnessTierSlot(t *testing.T, got map[string]HarnessTierSlot, tier string, wantStored *AgentTier, wantResolved AgentTier) {
	t.Helper()
	slot, ok := got[tier]
	if !ok {
		t.Fatalf("result missing slot %q: %v", tier, got)
	}
	if wantStored == nil {
		if slot.Stored != nil {
			t.Fatalf("tier %s stored = %+v, want nil (reset)", tier, *slot.Stored)
		}
	} else if slot.Stored == nil || *slot.Stored != *wantStored {
		t.Fatalf("tier %s stored = %+v, want %+v", tier, slot.Stored, *wantStored)
	}
	if slot.Resolved != wantResolved {
		t.Fatalf("tier %s resolved = %+v, want %+v", tier, slot.Resolved, wantResolved)
	}
}

func TestWriteHarnessTiersMixedSetResetProject(t *testing.T) {
	opts := htOpts(t)
	if _, err := SetGlobalAgentsTierForHarness(opts, "small", "claude", "global-small", "claude", "medium"); err != nil {
		t.Fatal(err)
	}
	if _, err := SetGlobalAgentsTierForHarness(opts, "medium", "claude", "global-medium", "claude", "low"); err != nil {
		t.Fatal(err)
	}
	globalPath, err := GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	globalBefore, err := os.ReadFile(globalPath)
	if err != nil {
		t.Fatal(err)
	}
	projectPath := htWriteRaw(t, opts, false, `{"schema_version":1,"agents":{"model_aliases":{`+
		`"small":{"claude":{"backend":"claude","model":"proj-small-old","effort":"high"}},`+
		`"large":{"claude":{"backend":"claude","model":"proj-large-old","effort":"high"},"agy":{"backend":"agy","model":"keep-agy","effort":"low"}},`+
		`"future-tier":{"future-harness":{"backend":"future","model":"future-tier-model","effort":"medium"}}}`+
		`},"overrides":{"future.knob":"retained"},"structured_overrides":{"future.object":{"nested":[1,"retained"]}}}`)

	got, err := WriteHarnessTiers(opts, ScopeProject, "claude", htAllSlots(
		HarnessTierEdit{Action: "set", Model: htPtr("proj-small-new"), Effort: htPtr("low")},
		htReset(),
		HarnessTierEdit{Action: "set", Effort: htPtr("xhigh")},
		HarnessTierEdit{Action: "set", Backend: htPtr(" Claude "), Model: htPtr("proj-xl-new")},
	))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 {
		t.Fatalf("result slots = %d, want 4", len(got))
	}
	checkHarnessTierSlot(t, got, "small",
		htWantTier("claude", "proj-small-new", "low", ""),
		AgentTier{Backend: "claude", Model: "proj-small-new", Effort: "low"})
	checkHarnessTierSlot(t, got, "medium", nil,
		AgentTier{Backend: "claude", Model: "global-medium", Effort: "low"})
	checkHarnessTierSlot(t, got, "large",
		htWantTier("claude", "proj-large-old", "xhigh", ""),
		AgentTier{Backend: "claude", Model: "proj-large-old", Effort: "xhigh"})
	checkHarnessTierSlot(t, got, "xlarge",
		htWantTier("claude", "proj-xl-new", "", ""),
		AgentTier{Backend: "claude", Model: "proj-xl-new"})

	// Resolved leaves agree with the canonical InspectTier resolution over
	// the post-mutation layers, including the reset medium slot revealing
	// the inherited global leaf.
	files, err := FileLayers(opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, tier := range harnessTierSizes {
		want := InspectTier(files, tier, "claude").Value
		if got[tier].Resolved != want {
			t.Errorf("tier %s resolved = %+v, InspectTier = %+v", tier, got[tier].Resolved, want)
		}
	}

	stored, err := loadConfigFile(projectPath, "project")
	if err != nil {
		t.Fatal(err)
	}
	aliases := stored.Agents.ModelAliases
	if aliases["small"]["claude"] != (AgentTier{Backend: "claude", Model: "proj-small-new", Effort: "low"}) {
		t.Fatalf("persisted small = %+v", aliases["small"])
	}
	if _, ok := aliases["medium"]["claude"]; ok {
		t.Fatalf("persisted medium still has claude leaf: %+v", aliases["medium"])
	}
	if aliases["large"]["agy"] != (AgentTier{Backend: "agy", Model: "keep-agy", Effort: "low"}) {
		t.Fatalf("unrelated agy leaf changed: %+v", aliases["large"])
	}
	if aliases["future-tier"]["future-harness"].Model != "future-tier-model" {
		t.Fatalf("unrelated future bucket changed: %+v", aliases["future-tier"])
	}
	if stored.Overrides["future.knob"] != "retained" {
		t.Fatalf("overrides lost: %+v", stored.Overrides)
	}
	var futureObject any
	if err := json.Unmarshal(stored.StructuredOverrides["future.object"], &futureObject); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(futureObject, map[string]any{"nested": []any{float64(1), "retained"}}) {
		t.Fatalf("structured overrides lost: %+v", futureObject)
	}
	globalAfter, err := os.ReadFile(globalPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(globalAfter) != string(globalBefore) {
		t.Fatalf("project write touched the global file:\nbefore: %s\nafter: %s", globalBefore, globalAfter)
	}
}

func TestWriteHarnessTiersGlobalLayerResolved(t *testing.T) {
	opts := htOpts(t)
	if _, err := SetAgentsTierForHarness(opts, "small", "claude", "proj-small", "claude", "low"); err != nil {
		t.Fatal(err)
	}
	if _, err := SetGlobalAgentsTierForHarness(opts, "small", "claude", "global-small", "claude", "high"); err != nil {
		t.Fatal(err)
	}

	got, err := WriteHarnessTiers(opts, ScopeGlobal, "claude", htAllSlots(
		HarnessTierEdit{Action: "set", Model: htPtr("global-small-new"), Effort: htPtr("medium")},
		htReset(),
		htReset(),
		htReset(),
	))
	if err != nil {
		t.Fatal(err)
	}
	// Resolved for the global layer is the global leaf plus builtin
	// defaults, never the project leaf sitting above it.
	checkHarnessTierSlot(t, got, "small",
		htWantTier("claude", "global-small-new", "medium", ""),
		AgentTier{Backend: "claude", Model: "global-small-new", Effort: "medium"})
	checkHarnessTierSlot(t, got, "medium", nil,
		AgentTier{Backend: "claude", Model: "sonnet", Effort: "medium"})
	checkHarnessTierSlot(t, got, "xlarge", nil,
		AgentTier{Backend: "claude", Model: "opus", Effort: "high"})

	got, err = WriteHarnessTiers(opts, ScopeGlobal, "claude", htAllSlots(
		htReset(), htReset(), htReset(), htReset(),
	))
	if err != nil {
		t.Fatal(err)
	}
	checkHarnessTierSlot(t, got, "small", nil,
		AgentTier{Backend: "claude", Model: "haiku", Effort: "high"})
	if present, err := HasProjectAgentsTierLeaf(opts, "small", "claude"); err != nil || !present {
		t.Fatalf("project leaf = %v, %v; want still present", present, err)
	}
}

func TestWriteHarnessTiersWerkProviderPreservation(t *testing.T) {
	opts := htOpts(t)
	if _, err := SetAgentTierValue(opts, true, "small", "werk",
		AgentTier{Model: "global-werk-small", Effort: "low", Provider: "openai"}); err != nil {
		t.Fatal(err)
	}

	got, err := WriteHarnessTiers(opts, ScopeProject, "werk", htAllSlots(
		HarnessTierEdit{Action: "set", Model: htPtr("proj-werk-small"), Effort: htPtr("high")},
		HarnessTierEdit{Action: "set", Model: htPtr("proj-werk-med"), Provider: htPtr("")},
		HarnessTierEdit{Action: "set", Model: htPtr("proj-werk-large"), Provider: htPtr("local/desk-2")},
		htReset(),
	))
	if err != nil {
		t.Fatal(err)
	}
	// Absent provider on small falls through to the inherited global one.
	checkHarnessTierSlot(t, got, "small",
		htWantTier("", "proj-werk-small", "high", "openai"),
		AgentTier{Model: "proj-werk-small", Effort: "high", Provider: "openai"})
	// Present-but-empty provider stores the empty/default representation.
	checkHarnessTierSlot(t, got, "medium",
		htWantTier("", "proj-werk-med", "", ""),
		AgentTier{Model: "proj-werk-med", Provider: WerkDefaultProvider})
	checkHarnessTierSlot(t, got, "large",
		htWantTier("", "proj-werk-large", "", "local/desk-2"),
		AgentTier{Model: "proj-werk-large", Provider: "local/desk-2"})
	checkHarnessTierSlot(t, got, "xlarge", nil, AgentTier{})

	got, err = WriteHarnessTiers(opts, ScopeProject, "werk", htAllSlots(
		HarnessTierEdit{Action: "set", Model: htPtr("proj-werk-small-2")},
		HarnessTierEdit{Action: "set", Effort: htPtr("low")},
		htReset(),
		HarnessTierEdit{Action: "set", Model: htPtr("proj-werk-xl")},
	))
	if err != nil {
		t.Fatal(err)
	}
	// Absent provider now preserves the selected layer's own provider.
	checkHarnessTierSlot(t, got, "small",
		htWantTier("", "proj-werk-small-2", "", "openai"),
		AgentTier{Model: "proj-werk-small-2", Provider: "openai"})
	// The medium leaf has no provider value, so preserving falls through
	// to the default representation, stored empty and resolved defaulted.
	checkHarnessTierSlot(t, got, "medium",
		htWantTier("", "proj-werk-med", "low", ""),
		AgentTier{Model: "proj-werk-med", Effort: "low", Provider: WerkDefaultProvider})
	// Reset reveals that no inherited large provider exists.
	checkHarnessTierSlot(t, got, "large", nil, AgentTier{})
	// A provider is never copied between slots.
	checkHarnessTierSlot(t, got, "xlarge",
		htWantTier("", "proj-werk-xl", "", ""),
		AgentTier{Model: "proj-werk-xl", Provider: WerkDefaultProvider})
}

func TestWriteHarnessTiersWerkLegacySeedProvider(t *testing.T) {
	opts := htOpts(t)
	htWriteRaw(t, opts, false, `{"schema_version":1,"agents":{"tiers":{`+
		`"small":{"model":"legacy-werk-small","effort":"low","provider":"openai"}}}}`)

	got, err := WriteHarnessTiers(opts, ScopeProject, "werk", htAllSlots(
		HarnessTierEdit{Action: "set", Effort: htPtr("high")},
		htReset(), htReset(), htReset(),
	))
	if err != nil {
		t.Fatal(err)
	}
	// An effort-only set seeds from the legacy tiers leaf (the historic
	// leaf-writer rule) and keeps its provider.
	checkHarnessTierSlot(t, got, "small",
		htWantTier("", "legacy-werk-small", "high", "openai"),
		AgentTier{Model: "legacy-werk-small", Effort: "high", Provider: "openai"})
	checkHarnessTierSlot(t, got, "medium", nil, AgentTier{})
}

func TestWriteHarnessTiersEffortOmissionAndBackendLock(t *testing.T) {
	opts := htOpts(t)
	if _, err := SetAgentsTierForHarness(opts, "small", "claude", "old-small", "claude", "high"); err != nil {
		t.Fatal(err)
	}

	got, err := WriteHarnessTiers(opts, ScopeProject, " CLAUDE ", htAllSlots(
		HarnessTierEdit{Action: "set", Backend: htPtr(" Claude "), Model: htPtr("new-small")},
		HarnessTierEdit{Action: "set", Model: htPtr(""), Effort: htPtr(" NONE ")},
		HarnessTierEdit{Action: "set", Effort: htPtr(" Low ")},
		HarnessTierEdit{Action: "set", Backend: htPtr("claude"), Model: htPtr("xl-model"), Effort: htPtr("xhigh")},
	))
	if err != nil {
		t.Fatal(err)
	}
	// Backend is locked to the canonical harness; an omitted effort clears
	// it, exactly like the legacy leaf writer.
	checkHarnessTierSlot(t, got, "small",
		htWantTier("claude", "new-small", "", ""),
		AgentTier{Backend: "claude", Model: "new-small"})
	// Empty model counts as omitted, so the mapping seeds from the
	// effective (builtin) leaf; "none" effort clears.
	checkHarnessTierSlot(t, got, "medium",
		htWantTier("claude", "sonnet", "", ""),
		AgentTier{Backend: "claude", Model: "sonnet"})
	// Effort-only seeds backend/model from the effective leaf.
	checkHarnessTierSlot(t, got, "large",
		htWantTier("claude", "sonnet", "low", ""),
		AgentTier{Backend: "claude", Model: "sonnet", Effort: "low"})
	checkHarnessTierSlot(t, got, "xlarge",
		htWantTier("claude", "xl-model", "xhigh", ""),
		AgentTier{Backend: "claude", Model: "xl-model", Effort: "xhigh"})
}

func TestWriteHarnessTiersPiRPCBackendLock(t *testing.T) {
	opts := htOpts(t)
	got, err := WriteHarnessTiers(opts, ScopeProject, "Pi-Rpc", htAllSlots(
		HarnessTierEdit{Action: "set", Model: htPtr("rpc-model")},
		HarnessTierEdit{Action: "set", Backend: htPtr("pi-rpc"), Model: htPtr("m2"), Effort: htPtr("low")},
		htReset(),
		HarnessTierEdit{Action: "set", Model: htPtr(""), Effort: htPtr("high")},
	))
	if err != nil {
		t.Fatal(err)
	}
	checkHarnessTierSlot(t, got, "small",
		htWantTier("pi-rpc", "rpc-model", "", ""),
		AgentTier{Backend: "pi-rpc", Model: "rpc-model"})
	checkHarnessTierSlot(t, got, "medium",
		htWantTier("pi-rpc", "m2", "low", ""),
		AgentTier{Backend: "pi-rpc", Model: "m2", Effort: "low"})
	// pi-rpc has no builtin bucket, so a reset with no inherited leaf
	// resolves to the zero tier.
	checkHarnessTierSlot(t, got, "large", nil, AgentTier{})
	// pi-rpc never takes the legacy tiers fallback seed.
	checkHarnessTierSlot(t, got, "xlarge",
		htWantTier("", "", "high", ""),
		AgentTier{Effort: "high"})
}

func TestHarnessTiersBuiltinIdentityNormalization(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want string
		ok   bool
	}{
		{"claude", "claude", true},
		{" Claude ", "claude", true},
		{"codex", "codex", true},
		{"AGY", "agy", true},
		{"werk", "werk", true},
		{"pi-rpc", "pi-rpc", true},
		{"PI-RPC", "pi-rpc", true},
		{"pi", "", false},
		{"default", "", false},
		{"", "", false},
		{"  ", "", false},
		{"custom-harness", "", false},
		{"claude-code", "", false},
	} {
		got, ok := NormalizeBuiltinHarness(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("NormalizeBuiltinHarness(%q) = %q, %v; want %q, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestWriteHarnessTiersMalformedInheritedGlobalAbortsProjectUpdate(t *testing.T) {
	opts := htOpts(t)
	projectSeed := `{"schema_version":1,"agents":{"model_aliases":{"small":{"claude":{"backend":"claude","model":"proj-small-old","effort":"high"}}}}}`
	projectPath := htWriteRaw(t, opts, false, projectSeed)
	globalSeed := `{"schema_version":1,"agents":`
	globalPath := htWriteRaw(t, opts, true, globalSeed)

	slots := htAllSlots(
		HarnessTierEdit{Action: "set", Model: htPtr("proj-small-new")},
		htReset(), htReset(), htReset(),
	)
	got, err := WriteHarnessTiers(opts, ScopeProject, "claude", slots)
	if err == nil {
		t.Fatal("WriteHarnessTiers with malformed inherited global succeeded, want load failure")
	}
	if errors.Is(err, ErrHarnessTierEdit) {
		t.Fatalf("err = %v, want inherited load failure, not ErrHarnessTierEdit", err)
	}
	if got != nil {
		t.Fatalf("result = %v, want nil on failure", got)
	}
	for name, tc := range map[string]struct {
		path string
		seed string
	}{
		"project": {projectPath, projectSeed},
		"global":  {globalPath, globalSeed},
	} {
		raw, rerr := os.ReadFile(tc.path)
		if rerr != nil {
			t.Fatal(rerr)
		}
		if string(raw) != tc.seed {
			t.Errorf("%s file changed on aborted transaction:\nbefore: %s\nafter: %s", name, tc.seed, raw)
		}
	}

	// Positive control: with a readable inherited global the same edits
	// commit, proving the abort came from the inherited load alone.
	htWriteRaw(t, opts, true, `{"schema_version":1}`)
	got, err = WriteHarnessTiers(opts, ScopeProject, "claude", slots)
	if err != nil {
		t.Fatal(err)
	}
	checkHarnessTierSlot(t, got, "small",
		htWantTier("claude", "proj-small-new", "", ""),
		AgentTier{Backend: "claude", Model: "proj-small-new"})
}

func TestWriteHarnessTiersValidationRollback(t *testing.T) {
	seed := `{"schema_version":1,"agents":{"model_aliases":{` +
		`"small":{"claude":{"backend":"claude","model":"seed-small","effort":"low"}}}}}`
	resets := func() map[string]HarnessTierEdit {
		return htAllSlots(htReset(), htReset(), htReset(), htReset())
	}
	cases := []struct {
		name    string
		scope   Scope
		harness string
		slots   func() map[string]HarnessTierEdit
	}{
		{"missing slot", ScopeProject, "claude", func() map[string]HarnessTierEdit {
			s := resets()
			delete(s, "xlarge")
			return s
		}},
		{"unknown slot", ScopeProject, "claude", func() map[string]HarnessTierEdit {
			s := resets()
			s["huge"] = htReset()
			return s
		}},
		{"unknown action", ScopeProject, "claude", func() map[string]HarnessTierEdit {
			s := resets()
			s["small"] = HarnessTierEdit{Action: "delete"}
			return s
		}},
		{"empty action", ScopeProject, "claude", func() map[string]HarnessTierEdit {
			s := resets()
			s["small"] = HarnessTierEdit{}
			return s
		}},
		{"reset with model", ScopeProject, "claude", func() map[string]HarnessTierEdit {
			s := resets()
			s["medium"] = HarnessTierEdit{Action: "reset", Model: htPtr("x")}
			return s
		}},
		{"reset with empty provider field", ScopeProject, "claude", func() map[string]HarnessTierEdit {
			s := resets()
			s["medium"] = HarnessTierEdit{Action: "reset", Provider: htPtr("")}
			return s
		}},
		{"backend mismatch", ScopeProject, "claude", func() map[string]HarnessTierEdit {
			s := resets()
			s["small"] = HarnessTierEdit{Action: "set", Backend: htPtr("codex"), Model: htPtr("x")}
			return s
		}},
		{"werk backend mismatch", ScopeProject, "werk", func() map[string]HarnessTierEdit {
			s := resets()
			s["small"] = HarnessTierEdit{Action: "set", Backend: htPtr("claude"), Model: htPtr("x")}
			return s
		}},
		{"pi backend for pi-rpc", ScopeProject, "pi-rpc", func() map[string]HarnessTierEdit {
			s := resets()
			s["small"] = HarnessTierEdit{Action: "set", Backend: htPtr("pi"), Model: htPtr("x")}
			return s
		}},
		{"non-werk provider", ScopeProject, "claude", func() map[string]HarnessTierEdit {
			s := resets()
			s["small"] = HarnessTierEdit{Action: "set", Model: htPtr("x"), Provider: htPtr("openai")}
			return s
		}},
		{"werk invalid provider", ScopeProject, "werk", func() map[string]HarnessTierEdit {
			s := resets()
			s["small"] = HarnessTierEdit{Action: "set", Model: htPtr("x"), Provider: htPtr("bogus")}
			return s
		}},
		{"retired pi harness", ScopeProject, "pi", resets},
		{"default harness", ScopeProject, "default", resets},
		{"extension harness", ScopeProject, "custom-harness", resets},
		{"empty harness", ScopeProject, "  ", resets},
		{"unsupported scope", ScopeSession, "claude", resets},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := htOpts(t)
			path := htWriteRaw(t, opts, false, seed)
			got, err := WriteHarnessTiers(opts, tc.scope, tc.harness, tc.slots())
			if !errors.Is(err, ErrHarnessTierEdit) {
				t.Fatalf("err = %v, want ErrHarnessTierEdit", err)
			}
			if got != nil {
				t.Fatalf("result = %v, want nil on failure", got)
			}
			raw, rerr := os.ReadFile(path)
			if rerr != nil {
				t.Fatal(rerr)
			}
			if string(raw) != seed {
				t.Fatalf("file changed on rejected transaction:\nbefore: %s\nafter: %s", seed, raw)
			}
		})
	}

	t.Run("invalid creates no file", func(t *testing.T) {
		opts := htOpts(t)
		slots := resets()
		slots["small"] = HarnessTierEdit{Action: "set", Backend: htPtr("codex"), Model: htPtr("x")}
		if _, err := WriteHarnessTiers(opts, ScopeProject, "claude", slots); !errors.Is(err, ErrHarnessTierEdit) {
			t.Fatalf("err = %v, want ErrHarnessTierEdit", err)
		}
		path, err := agentsConfigPath(opts, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("config file exists after rejected transaction (stat err = %v)", err)
		}
	})
}
