package wsconfig

import (
	"os"
	"testing"
)

// legacySlotConfig is a global file written before the own-slot backend rule:
// harness-own buckets name another harness's backend.
const legacySlotConfig = `{"schema_version":1,"agents":{"model_aliases":{"large":{
  "claude":{"backend":"agy","model":"opus","effort":"high"},
  "agy":{"backend":"claude","model":"gemini-4-neon"},
  "werk":{"backend":"claude","model":"glm-4.7"},
  "default":{"backend":"claude","model":"free-form"}
}}}}`

func writeLegacySlotConfig(t *testing.T) Options {
	projectRoot := t.TempDir()
	t.Helper()
	opts := Options{ProjectRoot: projectRoot, ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
	path, err := GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(legacySlotConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	return opts
}

func TestLegacyOwnBucketBackendsReadHealedEverywhere(t *testing.T) {
	opts := writeLegacySlotConfig(t)

	cfg, err := LoadAgentTierConfig(opts)
	if err != nil {
		t.Fatal(err)
	}
	aliases := cfg.Agents.ModelAliases["large"]
	for key, want := range map[string]string{"claude": "claude", "agy": "agy", "werk": "", "default": "claude"} {
		if got := aliases[key].Backend; got != want {
			t.Errorf("LoadAgentTierConfig large/%s backend = %q, want %q", key, got, want)
		}
	}
	if aliases["claude"].Model != "opus" || aliases["claude"].Effort != "high" {
		t.Errorf("healing changed more than the backend: %+v", aliases["claude"])
	}

	for harness, want := range map[string]string{"claude": "claude", "agy": "agy", "werk": ""} {
		tiers, err := HarnessTiers(opts, harness)
		if err != nil {
			t.Fatal(err)
		}
		if got := tiers["large"].Backend; got != want {
			t.Errorf("HarnessTiers(%s) large backend = %q, want %q", harness, got, want)
		}
	}

	// The effective read and config.resolve_agent agree.
	backend, model, err := ResolveAgentForHarness(opts, "large", "", "", "claude")
	if err != nil || backend != "claude" || model != "opus" {
		t.Fatalf("ResolveAgentForHarness(claude) = %q/%q, %v", backend, model, err)
	}

	files, err := FileLayers(opts)
	if err != nil {
		t.Fatal(err)
	}
	claude := InspectTier(files, "large", "claude")
	layer := claude.Layers[ScopeGlobal]
	if claude.Value.Backend != "claude" || layer.Value.Backend != "claude" || layer.Selected == nil || layer.Selected.Backend != "claude" || layer.Selected.Model != "opus" {
		t.Fatalf("claude InspectTier = %#v", claude)
	}
	if def := InspectTier(files, "large", "default"); def.Value.Backend != "claude" || def.Layers[ScopeGlobal].Selected.Backend != "claude" {
		t.Fatalf("default bucket must keep its free-form backend: %#v", def)
	}
	// The stored file is untouched by reads.
	path, _ := GlobalPath(opts)
	if raw, err := os.ReadFile(path); err != nil || string(raw) != legacySlotConfig {
		t.Fatalf("a read rewrote the stored file: %v", err)
	}
}

func TestInspectTierWerkHealsBackendButKeepsTheMissingProviderVisible(t *testing.T) {
	opts := writeLegacySlotConfig(t)
	files, err := FileLayers(opts)
	if err != nil {
		t.Fatal(err)
	}
	werk := InspectTier(files, "large", "werk")
	layer := werk.Layers[ScopeGlobal]
	if layer.Selected == nil || layer.Selected.Backend != "" || layer.Selected.Model != "glm-4.7" {
		t.Fatalf("werk selected leaf = %+v, want backend healed to omitted", layer.Selected)
	}
	if layer.Selected.Provider != "" {
		t.Fatalf("werk selected leaf hides the missing provider: %+v", layer.Selected)
	}
	if werk.Value.Provider != WerkDefaultProvider || werk.Value.Backend != "" {
		t.Fatalf("werk effective value = %+v", werk.Value)
	}
}

func TestLegacyOwnBucketRowsResaveFromTheHealedValue(t *testing.T) {
	opts := writeLegacySlotConfig(t)
	files, err := FileLayers(opts)
	if err != nil {
		t.Fatal(err)
	}
	// The dashboard posts back the selected leaf it displayed.
	for _, harness := range []string{"claude", "agy", "werk"} {
		selected := InspectTier(files, "large", harness).Layers[ScopeGlobal].Selected
		if selected == nil {
			t.Fatalf("%s: no selected leaf", harness)
		}
		if _, err := SetGlobalAgentsTierForHarness(opts, "large", selected.Backend, selected.Model, harness, selected.Effort); err != nil {
			t.Fatalf("re-saving the displayed %s row: %v", harness, err)
		}
	}
	files, err = FileLayers(opts)
	if err != nil {
		t.Fatal(err)
	}
	if got := files[ScopeGlobal].Agents.ModelAliases["large"]["claude"]; got.Backend != "claude" || got.Model != "opus" {
		t.Fatalf("stored claude row after re-save = %+v", got)
	}
}

func TestEffortOnlyEditHealsALegacyOwnBucket(t *testing.T) {
	opts := writeLegacySlotConfig(t)
	if _, err := SetGlobalAgentsTierForHarness(opts, "large", "", "", "claude", "medium"); err != nil {
		t.Fatalf("effort-only edit: %v", err)
	}
	files, err := FileLayers(opts)
	if err != nil {
		t.Fatal(err)
	}
	got := files[ScopeGlobal].Agents.ModelAliases["large"]["claude"]
	if got.Backend != "claude" || got.Model != "opus" || got.Effort != "medium" {
		t.Fatalf("stored row after effort-only edit = %+v", got)
	}
}

func TestLegacyTiersSeedKeepsItsBackendOnFallbackBuckets(t *testing.T) {
	projectRoot := t.TempDir()
	// A bucket seeded from the legacy tiers map is not a stored own-bucket row:
	// an explicit codex backend must still not borrow another harness's model.
	opts := Options{ProjectRoot: projectRoot, ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
	path, err := GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"schema_version":1,"agents":{"tiers":{"medium":{"backend":"claude","model":"claude-sonnet-4-6"}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	backend, model, err := ResolveAgentForHarness(opts, "medium", "codex", "", "codex")
	if err != nil || backend != "codex" || model != "" {
		t.Fatalf("explicit codex borrowed the seed: %q/%q, %v", backend, model, err)
	}
}
