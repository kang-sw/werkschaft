package wsconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestSetAgentsTierForHarnessClearsNoneEffort(t *testing.T) {
	projectRoot := t.TempDir()
	cache := filepath.Join(t.TempDir(), "cache")
	if _, err := SetAgentsTierForHarness(Options{ProjectRoot: projectRoot, CacheHome: cache}, "large", "", "", "codex", "high"); err != nil {
		t.Fatalf("SetAgentsTierForHarness high returned error: %v", err)
	}
	cfg, err := SetAgentsTierForHarness(Options{ProjectRoot: projectRoot, CacheHome: cache}, "large", "", "", "codex", "none")
	if err != nil {
		t.Fatalf("SetAgentsTierForHarness none returned error: %v", err)
	}
	if mapping := cfg.Agents.ModelAliases["large"]["codex"]; mapping.Effort != "" {
		t.Fatalf("effort was not cleared = %#v", mapping)
	}
}

func TestSetAgentsTierForHarnessClearsEffortWhenOmittedFromMappingUpdate(t *testing.T) {
	projectRoot := t.TempDir()
	cache := filepath.Join(t.TempDir(), "cache")
	if _, err := SetAgentsTierForHarness(Options{ProjectRoot: projectRoot, CacheHome: cache}, "medium", "", "", "codex", "medium"); err != nil {
		t.Fatalf("SetAgentsTierForHarness effort returned error: %v", err)
	}
	cfg, err := SetAgentsTierForHarness(Options{ProjectRoot: projectRoot, CacheHome: cache}, "medium", "codex", "gpt-5.4", "codex")
	if err != nil {
		t.Fatalf("SetAgentsTierForHarness model returned error: %v", err)
	}
	if mapping := cfg.Agents.ModelAliases["medium"]["codex"]; mapping.Backend != "codex" || mapping.Model != "gpt-5.4" || mapping.Effort != "" {
		t.Fatalf("effort was not cleared = %#v", mapping)
	}
}

func TestSetAgentsTierForHarnessClearsEffortWhenOnlyTierProvided(t *testing.T) {
	projectRoot := t.TempDir()
	cache := filepath.Join(t.TempDir(), "cache")
	if _, err := SetAgentsTierForHarness(Options{ProjectRoot: projectRoot, CacheHome: cache}, "medium", "", "", "codex", "medium"); err != nil {
		t.Fatalf("SetAgentsTierForHarness effort returned error: %v", err)
	}
	cfg, err := SetAgentsTierForHarness(Options{ProjectRoot: projectRoot, CacheHome: cache}, "medium", "", "", "codex")
	if err != nil {
		t.Fatalf("SetAgentsTierForHarness tier-only returned error: %v", err)
	}
	if mapping := cfg.Agents.ModelAliases["medium"]["codex"]; mapping.Backend != "codex" || mapping.Model != "gpt-6.1-terra" || mapping.Effort != "" {
		t.Fatalf("tier-only update did not preserve model while clearing effort = %#v", mapping)
	}
}

func TestSetAgentsTierForHarnessRoundTripsArbitraryEfforts(t *testing.T) {
	projectRoot := t.TempDir()
	for _, tc := range []struct {
		name  string
		input string
		want  string
	}{
		{name: "max", input: "max", want: "max"},
		{name: "explicit off", input: "off", want: "off"},
		{name: "non-enumerated label", input: "provider-specific-reasoning", want: "provider-specific-reasoning"},
		{name: "case normalization", input: "  MaX  ", want: "max"},
		{name: "empty unset", input: "", want: ""},
		{name: "none unset", input: "none", want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := Options{ProjectRoot: projectRoot, CacheHome: filepath.Join(t.TempDir(), "cache")}
			cfg, err := SetAgentsTierForHarness(opts, "medium", "", "", "codex", tc.input)
			if err != nil {
				t.Fatalf("SetAgentsTierForHarness returned error: %v", err)
			}
			if got := cfg.Agents.ModelAliases["medium"]["codex"].Effort; got != tc.want {
				t.Fatalf("written effort = %q, want %q", got, tc.want)
			}

			loaded, err := LoadAgentTierConfig(opts)
			if err != nil {
				t.Fatalf("LoadAgentTierConfig returned error: %v", err)
			}
			if got := loaded.Agents.ModelAliases["medium"]["codex"].Effort; got != tc.want {
				t.Fatalf("persisted effort = %q, want %q", got, tc.want)
			}

			backend, model, effort, err := ResolveAgentForHarnessConfig(opts, "medium", "", "", "codex")
			if err != nil {
				t.Fatalf("ResolveAgentForHarnessConfig returned error: %v", err)
			}
			if backend != "codex" || model != "gpt-6.1-terra" || effort != tc.want {
				t.Fatalf("resolved backend/model/effort = %q/%q/%q, want codex/gpt-6.1-terra/%q", backend, model, effort, tc.want)
			}
		})
	}
}

func TestSetAgentsTierForHarnessRejectsUnknownHarness(t *testing.T) {
	projectRoot := t.TempDir()
	cache := filepath.Join(t.TempDir(), "cache")
	if _, err := SetAgentsTierForHarness(Options{ProjectRoot: projectRoot, CacheHome: cache}, "medium", "codex", "gpt-5.4", "unknown"); err == nil {
		t.Fatal("SetAgentsTierForHarness accepted unknown harness")
	}
}

func TestResolveAgentExplicitBackendDoesNotBorrowCrossBackendModel(t *testing.T) {
	projectRoot := t.TempDir()
	cache := filepath.Join(t.TempDir(), "cache")
	path, err := Path(Options{ProjectRoot: projectRoot, CacheHome: cache})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	// Config uses capability key "medium" directly.
	if err := os.WriteFile(path, []byte(`{
  "schema_version": 1,
  "agents": {
    "tiers": {
      "medium": {
        "backend": "claude",
        "model": "claude-sonnet-4-6"
      }
    },
    "model_aliases": {
      "medium": {
        "default": {
          "backend": "claude",
          "model": "claude-sonnet-4-6"
        }
      }
    }
  }
}
`), 0o644); err != nil {
		t.Fatal(err)
	}

	backend, model, err := ResolveAgentForHarness(Options{ProjectRoot: projectRoot, CacheHome: cache}, "medium", "codex", "", "")
	if err != nil {
		t.Fatalf("ResolveAgentForHarness returned error: %v", err)
	}
	if backend != "codex" || model != "" {
		t.Fatalf("explicit codex should not borrow claude model = %q/%q", backend, model)
	}
}

func TestShowReturnsPathAndDefaultWithoutCreatingFile(t *testing.T) {
	projectRoot := t.TempDir()
	cache := filepath.Join(t.TempDir(), "cache")
	view, err := Show(Options{ProjectRoot: projectRoot, CacheHome: cache})
	if err != nil {
		t.Fatalf("Show returned error: %v", err)
	}
	dir, err := wsstate.CloneProjectDir(wsstate.Options{CacheHome: cache}, projectRoot)
	if err != nil {
		t.Fatal(err)
	}
	wantPath := filepath.Join(dir, "config.json")
	if view.Path != wantPath {
		t.Fatalf("path = %q, want %q", view.Path, wantPath)
	}
	if view.Config.SchemaVersion != schemaVersion {
		t.Fatalf("schema_version = %d", view.Config.SchemaVersion)
	}
	if len(view.Config.Agents.Tiers) != 4 {
		t.Fatalf("default tiers = %#v", view.Config.Agents.Tiers)
	}
	if small := view.Config.Agents.Tiers["small"]; small.Backend != "codex" || small.Model != "gpt-5.6-luna" || small.Effort != "high" {
		t.Fatalf("default small tier = %#v", small)
	}
	if medium := view.Config.Agents.Tiers["medium"]; medium.Backend != "codex" || medium.Model != "gpt-6.1-terra" || medium.Effort != "high" {
		t.Fatalf("default medium tier = %#v", medium)
	}
	if large := view.Config.Agents.Tiers["large"]; large.Backend != "codex" || large.Model != "gpt-6.2-sol" || large.Effort != "high" {
		t.Fatalf("default large tier = %#v", large)
	}
	if xlarge := view.Config.Agents.Tiers["xlarge"]; xlarge.Backend != "codex" || xlarge.Model != "gpt-6.2-sol" || xlarge.Effort != "xhigh" {
		t.Fatalf("default xlarge tier = %#v", xlarge)
	}
	if _, err := os.Stat(wantPath); !os.IsNotExist(err) {
		t.Fatalf("Show created config file or stat failed: %v", err)
	}
}

func TestShowReturnsConfiguredMapping(t *testing.T) {
	projectRoot := t.TempDir()
	cache := filepath.Join(t.TempDir(), "cache")
	if _, err := SetAgentsTier(Options{ProjectRoot: projectRoot, CacheHome: cache}, "small", "", "claude-sonnet-4"); err != nil {
		t.Fatalf("SetAgentsTier returned error: %v", err)
	}
	view, err := Show(Options{ProjectRoot: projectRoot, CacheHome: cache})
	if err != nil {
		t.Fatalf("Show returned error: %v", err)
	}
	mapping := view.Config.Agents.Tiers["small"]
	if mapping.Backend != "claude" || mapping.Model != "claude-sonnet-4" {
		t.Fatalf("small mapping = %#v", mapping)
	}
}

// TestLoadReadCompatLegacyKeys is the load-bearing read-compat test: a config.json
// written with legacy keys (light/core/deep) must resolve custom models through
// the capability vocabulary after load-time key migration.
func TestLoadReadCompatLegacyKeys(t *testing.T) {
	projectRoot := t.TempDir()
	cache := filepath.Join(t.TempDir(), "cache")
	path, err := Path(Options{ProjectRoot: projectRoot, CacheHome: cache})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	// Simulate a persisted config.json written before the capability vocabulary
	// migration: keys are light/core/deep, custom models differ from defaults.
	if err := os.WriteFile(path, []byte(`{
  "schema_version": 1,
  "agents": {
    "tiers": {
      "light": {
        "backend": "gemini",
        "model": "gemini-3-1-pro"
      }
    },
    "model_aliases": {
      "light": {
        "claude": {
          "backend": "claude",
          "model": "X-custom-light"
        }
      },
      "core": {
        "default": {
          "backend": "codex",
          "model": "gpt-custom-core"
        }
      },
      "deep": {
        "default": {
          "backend": "codex",
          "model": "gpt-custom-deep"
        }
      }
    }
  }
}
`), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(Options{ProjectRoot: projectRoot, CacheHome: cache})
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}

	// Legacy light → capability small: tiers map should be keyed by "small".
	if small := cfg.Agents.Tiers["small"]; small.Backend != "gemini" || small.Model != "gemini-3-1-pro" {
		t.Fatalf("small tier from legacy light = %#v", small)
	}
	if _, ok := cfg.Agents.Tiers["light"]; ok {
		t.Fatal("legacy light tier key must be removed after migration")
	}

	// medium and large defaults must be backfilled.
	if medium := cfg.Agents.Tiers["medium"]; medium.Backend != "codex" || medium.Model != "gpt-6.1-terra" || medium.Effort != "high" {
		t.Fatalf("medium tier (backfilled) = %#v", medium)
	}
	if large := cfg.Agents.Tiers["large"]; large.Backend != "codex" || large.Model != "gpt-6.2-sol" || large.Effort != "high" {
		t.Fatalf("large tier (backfilled) = %#v", large)
	}

	// Alias custom models must resolve through capability keys.
	// light → small: claude harness → X-custom-light (NOT the built-in haiku default).
	backend, model, err := ResolveAgentForHarness(Options{ProjectRoot: projectRoot, CacheHome: cache}, "small", "", "", "claude")
	if err != nil {
		t.Fatalf("ResolveAgentForHarness small/claude: %v", err)
	}
	if backend != "claude" || model != "X-custom-light" {
		t.Fatalf("small/claude resolved = %q/%q, want claude/X-custom-light", backend, model)
	}

	// Querying by legacy "light" synonym must also resolve.
	backend, model, err = ResolveAgentForHarness(Options{ProjectRoot: projectRoot, CacheHome: cache}, "light", "", "", "claude")
	if err != nil {
		t.Fatalf("ResolveAgentForHarness light/claude: %v", err)
	}
	if backend != "claude" || model != "X-custom-light" {
		t.Fatalf("light/claude synonym resolved = %q/%q, want claude/X-custom-light", backend, model)
	}

	// core → medium: default harness → gpt-custom-core.
	backend, model, err = ResolveAgent(Options{ProjectRoot: projectRoot, CacheHome: cache}, "medium", "", "")
	if err != nil {
		t.Fatalf("ResolveAgent medium: %v", err)
	}
	if backend != "codex" || model != "gpt-custom-core" {
		t.Fatalf("medium resolved = %q/%q, want codex/gpt-custom-core", backend, model)
	}

	// deep → large: default harness → gpt-custom-deep.
	backend, model, err = ResolveAgent(Options{ProjectRoot: projectRoot, CacheHome: cache}, "large", "", "")
	if err != nil {
		t.Fatalf("ResolveAgent large: %v", err)
	}
	if backend != "codex" || model != "gpt-custom-deep" {
		t.Fatalf("large resolved = %q/%q, want codex/gpt-custom-deep", backend, model)
	}

	// Querying by the legacy "core"/"deep" synonyms must also resolve to the
	// custom models (symmetry with the "light" synonym check above): the
	// synonym + custom-alias intersection is pinned for all three legacy names.
	backend, model, err = ResolveAgent(Options{ProjectRoot: projectRoot, CacheHome: cache}, "core", "", "")
	if err != nil {
		t.Fatalf("ResolveAgent core synonym: %v", err)
	}
	if backend != "codex" || model != "gpt-custom-core" {
		t.Fatalf("core synonym resolved = %q/%q, want codex/gpt-custom-core", backend, model)
	}
	backend, model, err = ResolveAgent(Options{ProjectRoot: projectRoot, CacheHome: cache}, "deep", "", "")
	if err != nil {
		t.Fatalf("ResolveAgent deep synonym: %v", err)
	}
	if backend != "codex" || model != "gpt-custom-deep" {
		t.Fatalf("deep synonym resolved = %q/%q, want codex/gpt-custom-deep", backend, model)
	}
}

func TestLoadBackfillsMissingDefaultTiers(t *testing.T) {
	projectRoot := t.TempDir()
	cache := filepath.Join(t.TempDir(), "cache")
	path, err := Path(Options{ProjectRoot: projectRoot, CacheHome: cache})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	// Uses capability key "small" directly (post-migration config).
	if err := os.WriteFile(path, []byte(`{
  "schema_version": 1,
  "agents": {
    "tiers": {
      "small": {
        "backend": "gemini",
        "model": "gemini-3-1-pro"
      }
    }
  }
}
`), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(Options{ProjectRoot: projectRoot, CacheHome: cache})
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	if small := cfg.Agents.Tiers["small"]; small.Backend != "gemini" || small.Model != "gemini-3-1-pro" {
		t.Fatalf("small mapping was overwritten: %#v", small)
	}
	if medium := cfg.Agents.Tiers["medium"]; medium.Backend != "codex" || medium.Model != "gpt-6.1-terra" || medium.Effort != "high" {
		t.Fatalf("medium mapping = %#v", medium)
	}
	if large := cfg.Agents.Tiers["large"]; large.Backend != "codex" || large.Model != "gpt-6.2-sol" || large.Effort != "high" {
		t.Fatalf("large mapping = %#v", large)
	}
}

// TestSetAgentsTierRejectsInvalidTier verifies the new capability error message.
func TestSetAgentsTierRejectsInvalidTier(t *testing.T) {
	projectRoot := t.TempDir()
	cache := filepath.Join(t.TempDir(), "cache")
	_, err := SetAgentsTier(Options{ProjectRoot: projectRoot, CacheHome: cache}, "bogus", "", "gpt-5.5")
	if err == nil {
		t.Fatal("SetAgentsTier accepted invalid tier")
	}
	if got := err.Error(); got != "tier must be small, medium, large, or xlarge" {
		t.Fatalf("unexpected error message: %q", got)
	}
}

// TestSetAgentsTierLegacySynonymsAccepted verifies that legacy tier names
// (light/core/deep) are still accepted by SetAgentsTier as synonyms.
func TestSetAgentsTierLegacySynonymsAccepted(t *testing.T) {
	projectRoot := t.TempDir()
	cache := filepath.Join(t.TempDir(), "cache")
	// light → small
	cfg, err := SetAgentsTier(Options{ProjectRoot: projectRoot, CacheHome: cache}, "light", "", "claude-custom-light")
	if err != nil {
		t.Fatalf("SetAgentsTier light returned error: %v", err)
	}
	if m := cfg.Agents.Tiers["small"]; m.Model != "claude-custom-light" {
		t.Fatalf("light synonym did not write to small: %#v", m)
	}
}

// TestModelAliasCapabilityVocabulary verifies that ModelAlias returns capability
// keys for alias names and "" for concrete model names (haiku/sonnet/opus must NOT
// be treated as alias redirects).
func TestModelAliasCapabilityVocabulary(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"small", "small"},
		{"light", "small"},
		{"medium", "medium"},
		{"core", "medium"},
		{"large", "large"},
		{"deep", "large"},
		{"xlarge", "xlarge"},
		// Concrete model names must NOT be alias-redirected (regression guard).
		{"haiku", ""},
		{"sonnet", ""},
		{"opus", ""},
		{"gpt-5.6-terra", ""},
		{"claude-sonnet-4", ""},
		{"", ""},
		{"bogus", ""},
	}
	for _, tc := range cases {
		if got := ModelAlias(tc.input); got != tc.want {
			t.Errorf("ModelAlias(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

// TestXlargeIndependentOfLarge verifies that xlarge and large are independently
// configurable: setting one does not change the other. Unset, xlarge is seeded
// with the same default model as large — an independent seed, NOT a live follow
// of large's configured value (the strong pin below confirms a custom large does
// not propagate to xlarge).
func TestXlargeIndependentOfLarge(t *testing.T) {
	projectRoot := t.TempDir()
	cache := filepath.Join(t.TempDir(), "cache")

	// Unset, xlarge shares large's default seed (same hardcoded default model).
	backendL, modelL, err := ResolveAgent(Options{ProjectRoot: projectRoot, CacheHome: cache}, "large", "", "")
	if err != nil {
		t.Fatalf("ResolveAgent large: %v", err)
	}
	backendX, modelX, err := ResolveAgent(Options{ProjectRoot: projectRoot, CacheHome: cache}, "xlarge", "", "")
	if err != nil {
		t.Fatalf("ResolveAgent xlarge: %v", err)
	}
	if backendL != backendX || modelL != modelX {
		t.Fatalf("unset xlarge should default to large: large=%q/%q xlarge=%q/%q", backendL, modelL, backendX, modelX)
	}

	// Configure large with a custom model.
	if _, err := SetAgentsTier(Options{ProjectRoot: projectRoot, CacheHome: cache}, "large", "", "gpt-custom-large"); err != nil {
		t.Fatalf("SetAgentsTier large: %v", err)
	}

	// xlarge must NOT pick up the large custom model.
	backendX, modelX, err = ResolveAgent(Options{ProjectRoot: projectRoot, CacheHome: cache}, "xlarge", "", "")
	if err != nil {
		t.Fatalf("ResolveAgent xlarge after large change: %v", err)
	}
	if modelX == "gpt-custom-large" {
		t.Fatal("setting large must not change xlarge resolved model")
	}

	// Now configure xlarge independently.
	if _, err := SetAgentsTier(Options{ProjectRoot: projectRoot, CacheHome: cache}, "xlarge", "", "gpt-custom-xlarge"); err != nil {
		t.Fatalf("SetAgentsTier xlarge: %v", err)
	}
	backendX, modelX, err = ResolveAgent(Options{ProjectRoot: projectRoot, CacheHome: cache}, "xlarge", "", "")
	if err != nil {
		t.Fatalf("ResolveAgent xlarge after xlarge set: %v", err)
	}
	if backendX != "codex" || modelX != "gpt-custom-xlarge" {
		t.Fatalf("xlarge after set = %q/%q, want codex/gpt-custom-xlarge", backendX, modelX)
	}

	// large must still return its custom model after xlarge was set.
	backendL, modelL, err = ResolveAgent(Options{ProjectRoot: projectRoot, CacheHome: cache}, "large", "", "")
	if err != nil {
		t.Fatalf("ResolveAgent large after xlarge set: %v", err)
	}
	if backendL != "codex" || modelL != "gpt-custom-large" {
		t.Fatalf("large after xlarge set = %q/%q, want codex/gpt-custom-large", backendL, modelL)
	}
}

// TestResolveAgentTierForHarnessEachPiTier covers the ticket's "each tier
// under pi with a set value" case: for every fixed tier, seed a "pi" bucket
// via SetAgentsTierForHarness, then assert ResolveAgentTierForHarness returns
// that exact backend/model/effort with resolvedFrom == "pi" (260905 Phase 3).
func TestResolveAgentTierForHarnessEachPiTier(t *testing.T) {
	projectRoot := t.TempDir()
	for _, tier := range []string{"small", "medium", "large", "xlarge"} {
		t.Run(tier, func(t *testing.T) {
			cache := filepath.Join(t.TempDir(), "cache")
			model := "pi-model-" + tier
			if _, err := SetAgentsTierForHarness(Options{ProjectRoot: projectRoot, CacheHome: cache}, tier, "pi", model, "pi", "high"); err != nil {
				t.Fatalf("SetAgentsTierForHarness: %v", err)
			}
			backend, gotModel, effort, resolvedFrom, err := ResolveAgentTierForHarness(Options{ProjectRoot: projectRoot, CacheHome: cache}, tier, "pi")
			if err != nil {
				t.Fatalf("ResolveAgentTierForHarness returned error: %v", err)
			}
			if backend != "pi" || gotModel != model || effort != "high" {
				t.Fatalf("resolution = %q/%q/%q, want pi/%q/high", backend, gotModel, effort, model)
			}
			if resolvedFrom != "pi" {
				t.Fatalf("resolvedFrom = %q, want %q", resolvedFrom, "pi")
			}
		})
	}
}

// TestResolveAgentTierForHarnessFallsBackToDefault covers the ticket's
// "fallback to default with the answering bucket reported" case: with
// nothing set for the "pi" bucket, ResolveAgentTierForHarness must resolve
// at the seeded "default" bucket (Codebase Findings: applyDefaultModelAliases
// always seeds "default"/"codex", never "pi") and report resolvedFrom ==
// "default".
func TestResolveAgentTierForHarnessFallsBackToDefault(t *testing.T) {
	projectRoot := t.TempDir()
	cache := filepath.Join(t.TempDir(), "cache")
	backend, model, effort, resolvedFrom, err := ResolveAgentTierForHarness(Options{ProjectRoot: projectRoot, CacheHome: cache}, "medium", "pi")
	if err != nil {
		t.Fatalf("ResolveAgentTierForHarness returned error: %v", err)
	}
	if backend != "codex" || model != "gpt-6.1-terra" || effort != "high" {
		t.Fatalf("resolution = %q/%q/%q, want the seeded default medium tier", backend, model, effort)
	}
	if resolvedFrom != "default" {
		t.Fatalf("resolvedFrom = %q, want %q", resolvedFrom, "default")
	}
}

// TestResolveAgentTierForHarnessRejectsUnknownTier covers the ticket's
// "unknown tier rejected" case, mirroring SetAgentsTierForHarness's own
// unknown-tier rejection message.
func TestResolveAgentTierForHarnessRejectsUnknownTier(t *testing.T) {
	projectRoot := t.TempDir()
	cache := filepath.Join(t.TempDir(), "cache")
	_, _, _, _, err := ResolveAgentTierForHarness(Options{ProjectRoot: projectRoot, CacheHome: cache}, "bogus", "pi")
	if err == nil {
		t.Fatal("expected error for unknown tier, got nil")
	}
	if !strings.Contains(err.Error(), "tier must be small, medium, large, or xlarge") {
		t.Fatalf("error = %v, want it to mention the valid tier set", err)
	}
}

func TestUnsetAgentsTierForHarnessPreservesSiblingLeaves(t *testing.T) {
	projectRoot := t.TempDir()
	tests := []struct {
		name  string
		set   func(Options, string, string, string) error
		unset func(Options, string, string) (Config, bool, error)
		load  func(Options) (Config, error)
	}{
		{
			name: "project",
			set: func(opts Options, tier, harness, model string) error {
				_, err := SetAgentsTierForHarness(opts, tier, harness, model, harness)
				return err
			},
			unset: UnsetAgentsTierForHarness,
			load:  loadProjectConfig,
		},
		{
			name: "global",
			set: func(opts Options, tier, harness, model string) error {
				_, err := SetGlobalAgentsTierForHarness(opts, tier, harness, model, harness)
				return err
			},
			unset: UnsetGlobalAgentsTierForHarness,
			load:  loadGlobalConfig,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			opts := Options{ProjectRoot: projectRoot,
				CacheHome:  filepath.Join(t.TempDir(), "cache"),
				ConfigHome: filepath.Join(t.TempDir(), "global"),
			}
			if err := tc.set(opts, "large", "claude", "claude-leaf"); err != nil {
				t.Fatalf("set claude leaf: %v", err)
			}
			if err := tc.set(opts, "large", "pi", "pi-sibling"); err != nil {
				t.Fatalf("set pi leaf: %v", err)
			}

			_, removed, err := tc.unset(opts, "deep", " CLAUDE ")
			if err != nil {
				t.Fatalf("unset claude leaf: %v", err)
			}
			if !removed {
				t.Fatal("unset did not report removing the persisted leaf")
			}
			stored, err := tc.load(opts)
			if err != nil {
				t.Fatalf("load stored config: %v", err)
			}
			aliases := stored.Agents.ModelAliases["large"]
			if _, exists := aliases["claude"]; exists {
				t.Fatalf("claude leaf remains: %#v", aliases)
			}
			if got := aliases["pi"].Model; got != "pi-sibling" {
				t.Fatalf("pi sibling = %q, want pi-sibling", got)
			}
			if len(aliases) != 1 {
				t.Fatalf("remaining aliases = %#v, want only pi sibling", aliases)
			}
		})
	}
}

func TestUnsetAgentsTierForHarnessCleansEmptyTierMap(t *testing.T) {
	projectRoot := t.TempDir()
	opts := Options{ProjectRoot: projectRoot, CacheHome: filepath.Join(t.TempDir(), "cache")}
	if _, err := SetAgentsTierForHarness(opts, "small", "pi", "only-leaf", "pi"); err != nil {
		t.Fatalf("set pi leaf: %v", err)
	}
	_, removed, err := UnsetAgentsTierForHarness(opts, "small", "pi")
	if err != nil {
		t.Fatalf("unset pi leaf: %v", err)
	}
	if !removed {
		t.Fatal("unset did not report removing the persisted leaf")
	}
	stored, err := loadProjectConfig(opts)
	if err != nil {
		t.Fatalf("load stored config: %v", err)
	}
	if _, exists := stored.Agents.ModelAliases["small"]; exists {
		t.Fatalf("empty small alias map was retained: %#v", stored.Agents.ModelAliases)
	}
}

func TestUnsetAgentsTierForHarnessPreservesLegacyTierFallback(t *testing.T) {
	projectRoot := t.TempDir()
	opts := Options{ProjectRoot: projectRoot, CacheHome: filepath.Join(t.TempDir(), "cache")}
	legacy := AgentTier{Backend: "claude", Model: "legacy-large", Effort: "low"}
	projectPath, err := Path(opts)
	if err != nil {
		t.Fatalf("Path: %v", err)
	}
	if _, err := updateConfigFile(projectPath, func(cfg *Config) error {
		*cfg = Config{Agents: AgentsConfig{
			Tiers: map[string]AgentTier{"large": legacy},
			ModelAliases: map[string]map[string]AgentTier{
				"large": {"pi": {Backend: "pi", Model: "explicit-pi"}},
			},
		}}
		return nil
	}); err != nil {
		t.Fatalf("save legacy config: %v", err)
	}

	cfg, removed, err := UnsetAgentsTierForHarness(opts, "large", "pi")
	if err != nil {
		t.Fatalf("unset pi leaf: %v", err)
	}
	if !removed {
		t.Fatal("unset did not report removing the persisted leaf")
	}
	if got := cfg.Agents.ModelAliases["large"]["default"]; got != legacy {
		t.Fatalf("default alias fallback = %#v, want legacy tier %#v", got, legacy)
	}
	if got := cfg.Agents.Tiers["large"]; got != legacy {
		t.Fatalf("presentation tier = %#v, want legacy tier %#v", got, legacy)
	}
	stored, err := loadProjectConfig(opts)
	if err != nil {
		t.Fatalf("load stored config: %v", err)
	}
	if got := stored.Agents.Tiers["large"]; got != legacy {
		t.Fatalf("persisted legacy tier = %#v, want %#v", got, legacy)
	}
	if _, exists := stored.Agents.ModelAliases["large"]; exists {
		t.Fatalf("last alias removal retained an empty map: %#v", stored.Agents.ModelAliases)
	}
}

func TestUnsetAgentsTierForHarnessNoOpDoesNotSave(t *testing.T) {
	projectRoot := t.TempDir()
	tests := []struct {
		name  string
		set   func(Options, string, string, string) error
		unset func(Options, string, string) (Config, bool, error)
		path  func(Options) (string, error)
	}{
		{
			name: "project",
			set: func(opts Options, tier, harness, model string) error {
				_, err := SetAgentsTierForHarness(opts, tier, harness, model, harness)
				return err
			},
			unset: UnsetAgentsTierForHarness,
			path:  Path,
		},
		{
			name: "global",
			set: func(opts Options, tier, harness, model string) error {
				_, err := SetGlobalAgentsTierForHarness(opts, tier, harness, model, harness)
				return err
			},
			unset: UnsetGlobalAgentsTierForHarness,
			path:  GlobalPath,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			opts := Options{ProjectRoot: projectRoot,
				CacheHome:  filepath.Join(t.TempDir(), "cache"),
				ConfigHome: filepath.Join(t.TempDir(), "global"),
			}
			if err := tc.set(opts, "medium", "pi", "pi-leaf"); err != nil {
				t.Fatalf("set pi leaf: %v", err)
			}
			path, err := tc.path(opts)
			if err != nil {
				t.Fatalf("config path: %v", err)
			}
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read config before no-op: %v", err)
			}
			oldTime := time.Unix(1, 0)
			if err := os.Chtimes(path, oldTime, oldTime); err != nil {
				t.Fatalf("set old modification time: %v", err)
			}

			_, removed, err := tc.unset(opts, "medium", "claude")
			if err != nil {
				t.Fatalf("unset absent leaf: %v", err)
			}
			if removed {
				t.Fatal("unset reported removing an absent leaf")
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read config after no-op: %v", err)
			}
			if string(after) != string(before) {
				t.Fatalf("no-op changed persisted config:\nbefore: %s\nafter: %s", before, after)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatalf("stat config after no-op: %v", err)
			}
			if !info.ModTime().Equal(oldTime) {
				t.Fatalf("no-op rewrote config: mtime = %v, want %v", info.ModTime(), oldTime)
			}

			missingOpts := Options{ProjectRoot: projectRoot,
				CacheHome:  filepath.Join(t.TempDir(), "missing-cache"),
				ConfigHome: filepath.Join(t.TempDir(), "missing-global"),
			}
			_, removed, err = tc.unset(missingOpts, "small", "pi")
			if err != nil {
				t.Fatalf("unset from absent config: %v", err)
			}
			if removed {
				t.Fatal("unset from absent config reported a removal")
			}
			missingPath, err := tc.path(missingOpts)
			if err != nil {
				t.Fatalf("missing config path: %v", err)
			}
			if _, err := os.Stat(missingPath); !os.IsNotExist(err) {
				t.Fatalf("no-op created config file or stat failed: %v", err)
			}
		})
	}
}

func TestHasProjectAgentsTierLeafDoesNotCountHarnessFallback(t *testing.T) {
	projectRoot := t.TempDir()
	opts := Options{ProjectRoot: projectRoot,
		CacheHome:  filepath.Join(t.TempDir(), "cache"),
		ConfigHome: filepath.Join(t.TempDir(), "global"),
	}
	if _, err := SetAgentsTierForHarness(opts, "medium", "codex", "project-default", "default"); err != nil {
		t.Fatalf("set default leaf: %v", err)
	}

	has, err := HasProjectAgentsTierLeaf(opts, "core", " PI ")
	if err != nil {
		t.Fatalf("check pi leaf: %v", err)
	}
	if has {
		t.Fatal("default harness fallback was reported as a persisted pi leaf")
	}
	has, err = HasProjectAgentsTierLeaf(opts, "medium", "default")
	if err != nil {
		t.Fatalf("check default leaf: %v", err)
	}
	if !has {
		t.Fatal("persisted default leaf was not found")
	}
	_, model, _, resolvedFrom, err := ResolveAgentTierForHarness(opts, "medium", "pi")
	if err != nil {
		t.Fatalf("resolve pi fallback: %v", err)
	}
	if model != "project-default" || resolvedFrom != "default" {
		t.Fatalf("pi fallback = model %q from %q, want project-default from default", model, resolvedFrom)
	}
}

// TestHarnessTiersReadsOnlyTheHarnessBucket pins that a harness's tiers come
// from its own bucket alone: the default and codex buckets every tier has
// do not fill the gaps, and a project leaf joins the global ones.
func TestHarnessTiersReadsOnlyTheHarnessBucket(t *testing.T) {
	projectRoot := t.TempDir()
	opts := Options{ProjectRoot: projectRoot,
		CacheHome:  filepath.Join(t.TempDir(), "cache"),
		ConfigHome: filepath.Join(t.TempDir(), "global"),
	}
	tiers, err := HarnessTiers(opts, "pi")
	if err != nil || len(tiers) != 0 {
		t.Fatalf("no pi bucket gives no tiers: %#v, %v", tiers, err)
	}
	if _, err := SetGlobalAgentsTierForHarness(opts, "small", "pi", "global-pi", "pi", "low"); err != nil {
		t.Fatal(err)
	}
	if _, err := SetAgentsTierForHarness(opts, "large", "", "project-pi", "pi", "high"); err != nil {
		t.Fatal(err)
	}
	tiers, err = HarnessTiers(opts, "pi")
	if err != nil {
		t.Fatal(err)
	}
	if len(tiers) != 2 || tiers["small"].Model != "global-pi" || tiers["small"].Effort != "low" || tiers["large"].Model != "project-pi" {
		t.Fatalf("pi tiers = %#v, want small and large only", tiers)
	}
}
