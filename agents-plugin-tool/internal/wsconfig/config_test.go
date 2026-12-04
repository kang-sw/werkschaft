package wsconfig

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSaveStampsSchemaVersionOnFirstWrite guards the C2 fix: a brand-new
// config file created by the first-ever config.tune write must persist
// "schema_version": 1 on disk, matching the legacy Load path's in-memory
// stamp (effectiveAgentConfig), rather than the zero value carried by the
// pre-save `stored` layer (Config{} from a missing project/global file).
// Covers both scopes (project and global), since both route through the
// shared updateConfigFile writer.
func TestSaveStampsSchemaVersionOnFirstWrite(t *testing.T) {
	projectRoot := t.TempDir()
	opts := Options{ProjectRoot: projectRoot,
		CacheHome:  filepath.Join(t.TempDir(), "cache"),
		ConfigHome: filepath.Join(t.TempDir(), "global"),
	}

	if _, err := SetAgentsTier(opts, "small", "", "claude-sonnet-4"); err != nil {
		t.Fatalf("SetAgentsTier returned error: %v", err)
	}
	projectPath, err := Path(opts)
	if err != nil {
		t.Fatalf("Path: %v", err)
	}
	assertPersistedSchemaVersion(t, projectPath, 1)

	if _, err := SetGlobalAgentsTierForHarness(opts, "medium", "claude", "global-claude", "claude", "low"); err != nil {
		t.Fatalf("SetGlobalAgentsTierForHarness returned error: %v", err)
	}
	globalPath, err := GlobalPath(opts)
	if err != nil {
		t.Fatalf("GlobalPath: %v", err)
	}
	assertPersistedSchemaVersion(t, globalPath, 1)
}

func assertPersistedSchemaVersion(t *testing.T, path string, want int) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var onDisk struct {
		SchemaVersion int `json:"schema_version"`
	}
	if err := json.Unmarshal(raw, &onDisk); err != nil {
		t.Fatalf("unmarshal %s: %v", path, err)
	}
	if onDisk.SchemaVersion != want {
		t.Fatalf("persisted schema_version = %d, want %d (raw: %s)", onDisk.SchemaVersion, want, raw)
	}
}

func TestSetAgentsTierInfersBackend(t *testing.T) {
	projectRoot := t.TempDir()
	cache := filepath.Join(t.TempDir(), "cache")
	cfg, err := SetAgentsTier(Options{ProjectRoot: projectRoot, CacheHome: cache}, "small", "", "claude-sonnet-4")
	if err != nil {
		t.Fatalf("SetAgentsTier returned error: %v", err)
	}
	if got := cfg.Agents.Tiers["small"].Backend; got != "claude" {
		t.Fatalf("backend = %q", got)
	}
	backend, model, err := ResolveAgent(Options{ProjectRoot: projectRoot, CacheHome: cache}, "small", "", "")
	if err != nil {
		t.Fatalf("ResolveAgent returned error: %v", err)
	}
	if backend != "claude" || model != "claude-sonnet-4" {
		t.Fatalf("resolved backend/model = %q/%q", backend, model)
	}
}

func TestResolveAgentExplicitModelWinsAndInfersBackend(t *testing.T) {
	projectRoot := t.TempDir()
	cache := filepath.Join(t.TempDir(), "cache")
	if _, err := SetAgentsTier(Options{ProjectRoot: projectRoot, CacheHome: cache}, "medium", "codex", "gpt-5.2"); err != nil {
		t.Fatal(err)
	}
	backend, model, err := ResolveAgent(Options{ProjectRoot: projectRoot, CacheHome: cache}, "medium", "", "claude-sonnet-4")
	if err != nil {
		t.Fatalf("ResolveAgent returned error: %v", err)
	}
	if backend != "claude" || model != "claude-sonnet-4" {
		t.Fatalf("resolved backend/model = %q/%q", backend, model)
	}
}

func TestResolveAgentDefaultCoreModel(t *testing.T) {
	projectRoot := t.TempDir()
	tmp := t.TempDir()
	backend, model, effort, err := ResolveAgentForHarnessConfig(Options{ProjectRoot: projectRoot, CacheHome: filepath.Join(tmp, "cache"), ConfigHome: filepath.Join(tmp, "global")}, "sonnet", "", "", "")
	if err != nil {
		t.Fatalf("ResolveAgentForHarnessConfig returned error: %v", err)
	}
	if backend != "codex" || model != "gpt-6.1-terra" || effort != "high" {
		t.Fatalf("resolved backend/model/effort = %q/%q/%q", backend, model, effort)
	}
}

func TestResolveAgentDefaultTierModels(t *testing.T) {
	projectRoot := t.TempDir()
	tmp := t.TempDir()
	opts := Options{ProjectRoot: projectRoot, CacheHome: filepath.Join(tmp, "cache"), ConfigHome: filepath.Join(tmp, "global")}
	tests := []struct {
		tier   string
		model  string
		effort string
	}{
		{tier: "small", model: "gpt-5.6-luna", effort: "high"},
		{tier: "medium", model: "gpt-6.1-terra", effort: "high"},
		{tier: "large", model: "gpt-6.2-sol", effort: "high"},
		{tier: "xlarge", model: "gpt-6.2-sol", effort: "xhigh"},
	}
	for _, tc := range tests {
		t.Run(tc.tier, func(t *testing.T) {
			backend, model, effort, err := ResolveAgentForHarnessConfig(opts, tc.tier, "", "", "")
			if err != nil {
				t.Fatalf("ResolveAgentForHarnessConfig returned error: %v", err)
			}
			if backend != "codex" || model != tc.model || effort != tc.effort {
				t.Fatalf("resolved backend/model/effort = %q/%q/%q, want codex/%s/%s", backend, model, effort, tc.model, tc.effort)
			}
		})
	}
}

func TestResolveAgentDefaultClaudeTierModels(t *testing.T) {
	projectRoot := t.TempDir()
	tmp := t.TempDir()
	opts := Options{ProjectRoot: projectRoot, CacheHome: filepath.Join(tmp, "cache"), ConfigHome: filepath.Join(tmp, "global")}
	tests := []struct {
		tier   string
		model  string
		effort string
	}{
		{tier: "small", model: "haiku", effort: "high"},
		{tier: "medium", model: "sonnet", effort: "medium"},
		{tier: "large", model: "sonnet", effort: "high"},
		{tier: "xlarge", model: "opus", effort: "high"},
	}
	for _, tc := range tests {
		t.Run(tc.tier, func(t *testing.T) {
			backend, model, effort, err := ResolveAgentForHarnessConfig(opts, tc.tier, "", "", "claude")
			if err != nil {
				t.Fatalf("ResolveAgentForHarnessConfig returned error: %v", err)
			}
			if backend != "claude" || model != tc.model || effort != tc.effort {
				t.Fatalf("resolved backend/model/effort = %q/%q/%q, want claude/%s/%s", backend, model, effort, tc.model, tc.effort)
			}
		})
	}
}

func TestDefaultCodexTierSeedsAgreeAndPreserveStoredAliases(t *testing.T) {
	want := map[string]AgentTier{
		"small":  {Backend: "codex", Model: "gpt-5.6-luna", Effort: "high"},
		"medium": {Backend: "codex", Model: "gpt-6.1-terra", Effort: "high"},
		"large":  {Backend: "codex", Model: "gpt-6.2-sol", Effort: "high"},
		"xlarge": {Backend: "codex", Model: "gpt-6.2-sol", Effort: "xhigh"},
	}
	tiers := map[string]AgentTier{}
	applyDefaultTiers(tiers)
	aliases := defaultModelAliases(nil)
	for tier, expected := range want {
		if got := tiers[tier]; got != expected {
			t.Errorf("default tier %s = %#v, want %#v", tier, got, expected)
		}
		for _, harness := range []string{"default", "codex"} {
			if got := aliases[tier][harness]; got != expected {
				t.Errorf("defaultModelAliases[%s][%s] = %#v, want %#v", tier, harness, got, expected)
			}
		}
	}

	configuredTier := AgentTier{Backend: "codex", Model: "stored-tier-model", Effort: "provider-effort"}
	configuredTiers := map[string]AgentTier{"medium": configuredTier}
	applyDefaultTiers(configuredTiers)
	if configuredTiers["medium"] != configuredTier {
		t.Fatalf("applyDefaultTiers overwrote configured tier = %#v", configuredTiers["medium"])
	}
	configuredAliases := defaultModelAliases(configuredTiers)
	for _, harness := range []string{"default", "codex"} {
		if got := configuredAliases["medium"][harness]; got != configuredTier {
			t.Errorf("configured defaultModelAliases[%s] = %#v, want %#v", harness, got, configuredTier)
		}
	}

	storedDefault := AgentTier{Backend: "codex", Model: "stored-default", Effort: "default-effort"}
	storedCodex := AgentTier{Backend: "codex", Model: "stored-codex", Effort: "codex-effort"}
	storedPi := AgentTier{Backend: "pi", Model: "stored-pi", Effort: "pi-effort"}
	storedAliases := map[string]map[string]AgentTier{
		"medium": {"default": storedDefault, "codex": storedCodex, "pi": storedPi},
	}
	applyDefaultModelAliases(configuredTiers, storedAliases)
	for harness, expected := range map[string]AgentTier{"default": storedDefault, "codex": storedCodex, "pi": storedPi} {
		if got := storedAliases["medium"][harness]; got != expected {
			t.Errorf("stored medium/%s alias overwritten = %#v, want %#v", harness, got, expected)
		}
	}
	cfg := Config{Agents: AgentsConfig{Tiers: configuredTiers, ModelAliases: storedAliases}}
	for _, tc := range []struct {
		harness string
		model   string
		source  string
	}{
		{harness: "codex", model: "stored-codex", source: "codex"},
		{harness: "pi", model: "stored-pi", source: "pi"},
		{harness: "other", model: "stored-default", source: "default"},
	} {
		mapping, source, ok := resolveAliasMapping(cfg, "medium", "", tc.harness)
		if !ok || mapping.Model != tc.model || source != tc.source {
			t.Errorf("medium/%s resolution = %#v from %q (ok %t), want %s from %s", tc.harness, mapping, source, ok, tc.model, tc.source)
		}
	}
}

// TestResolveAgentLegacyTierSynonyms verifies that legacy tier names
// (light/core/deep) still resolve unchanged via normalizedTier synonym support.
func TestResolveAgentLegacyTierSynonyms(t *testing.T) {
	projectRoot := t.TempDir()
	tmp := t.TempDir()
	opts := Options{ProjectRoot: projectRoot, CacheHome: filepath.Join(tmp, "cache"), ConfigHome: filepath.Join(tmp, "global")}
	tests := []struct {
		tier   string
		model  string
		effort string
	}{
		{tier: "light", model: "gpt-5.6-luna", effort: "high"}, // light → small
		{tier: "core", model: "gpt-6.1-terra", effort: "high"}, // core → medium
		{tier: "deep", model: "gpt-6.2-sol", effort: "high"},   // deep → large
	}
	for _, tc := range tests {
		t.Run(tc.tier, func(t *testing.T) {
			backend, model, effort, err := ResolveAgentForHarnessConfig(opts, tc.tier, "", "", "")
			if err != nil {
				t.Fatalf("ResolveAgentForHarnessConfig(%q) returned error: %v", tc.tier, err)
			}
			if backend != "codex" || model != tc.model || effort != tc.effort {
				t.Fatalf("resolved backend/model/effort = %q/%q/%q, want codex/%s/%s", backend, model, effort, tc.model, tc.effort)
			}
		})
	}
}

func TestResolveAgentModelAliasUsesHarness(t *testing.T) {
	projectRoot := t.TempDir()
	tmp := t.TempDir()
	opts := Options{ProjectRoot: projectRoot, CacheHome: filepath.Join(tmp, "cache"), ConfigHome: filepath.Join(tmp, "global")}
	backend, model, err := ResolveAgentForHarness(opts, "", "", "medium", "claude")
	if err != nil {
		t.Fatalf("ResolveAgentForHarness returned error: %v", err)
	}
	if backend != "claude" || model != "sonnet" {
		t.Fatalf("resolved claude alias = %q/%q", backend, model)
	}

	backend, model, err = ResolveAgentForHarness(opts, "", "", "medium", "codex")
	if err != nil {
		t.Fatalf("ResolveAgentForHarness returned error: %v", err)
	}
	if backend != "codex" || model != "gpt-6.1-terra" {
		t.Fatalf("resolved codex alias = %q/%q", backend, model)
	}
}

func TestResolveAgentConcreteModelWinsOverHarnessAlias(t *testing.T) {
	projectRoot := t.TempDir()
	backend, model, err := ResolveAgentForHarness(Options{ProjectRoot: projectRoot, CacheHome: filepath.Join(t.TempDir(), "cache")}, "large", "", "gpt-5.5", "claude")
	if err != nil {
		t.Fatalf("ResolveAgentForHarness returned error: %v", err)
	}
	if backend != "codex" || model != "gpt-5.5" {
		t.Fatalf("resolved concrete model = %q/%q", backend, model)
	}
}

func TestResolveAgentLegacyTierUsesHarness(t *testing.T) {
	projectRoot := t.TempDir()
	backend, model, err := ResolveAgentForHarness(Options{ProjectRoot: projectRoot, CacheHome: filepath.Join(t.TempDir(), "cache")}, "large", "", "", "claude")
	if err != nil {
		t.Fatalf("ResolveAgentForHarness returned error: %v", err)
	}
	if backend != "claude" || model != "sonnet" {
		t.Fatalf("resolved legacy tier = %q/%q", backend, model)
	}
}

func TestSetAgentsTierDoesNotOverwriteOtherBackendAliasMappings(t *testing.T) {
	projectRoot := t.TempDir()
	cache := filepath.Join(t.TempDir(), "cache")
	if _, err := SetAgentsTier(Options{ProjectRoot: projectRoot, CacheHome: cache}, "medium", "", "claude-sonnet-4-6"); err != nil {
		t.Fatalf("SetAgentsTier returned error: %v", err)
	}

	backend, model, err := ResolveAgentForHarness(Options{ProjectRoot: projectRoot, CacheHome: cache}, "medium", "codex", "", "")
	if err != nil {
		t.Fatalf("ResolveAgentForHarness returned error: %v", err)
	}
	if backend != "codex" || model != "gpt-6.1-terra" {
		t.Fatalf("explicit codex alias was overwritten = %q/%q", backend, model)
	}

	backend, model, err = ResolveAgent(Options{ProjectRoot: projectRoot, CacheHome: cache}, "medium", "", "")
	if err != nil {
		t.Fatalf("ResolveAgent returned error: %v", err)
	}
	if backend != "claude" || model != "claude-sonnet-4-6" {
		t.Fatalf("default alias mapping = %q/%q", backend, model)
	}
}

func TestSetAgentsTierForHarnessTargetsHarnessAlias(t *testing.T) {
	projectRoot := t.TempDir()
	cache := filepath.Join(t.TempDir(), "cache")
	// The slot is claude's own, so a backend naming another harness is refused
	// (tier routing is how a tier reaches another harness).
	if _, err := SetAgentsTierForHarness(Options{ProjectRoot: projectRoot, CacheHome: cache}, "medium", "codex", "gpt-5.4", "claude"); err == nil || !strings.Contains(err.Error(), "agent.tier_routing") {
		t.Fatalf("cross-harness backend accepted: %v", err)
	}
	cfg, err := SetAgentsTierForHarness(Options{ProjectRoot: projectRoot, CacheHome: cache}, "medium", "claude", "claude-sonnet-x", "claude")
	if err != nil {
		t.Fatalf("SetAgentsTierForHarness returned error: %v", err)
	}
	if mapping := cfg.Agents.ModelAliases["medium"]["claude"]; mapping.Backend != "claude" || mapping.Model != "claude-sonnet-x" {
		t.Fatalf("claude alias mapping = %#v", mapping)
	}
	if mapping := cfg.Agents.ModelAliases["medium"]["default"]; mapping.Backend != "codex" || mapping.Model != "gpt-6.1-terra" || mapping.Effort != "high" {
		t.Fatalf("default alias mapping was overwritten = %#v", mapping)
	}

	backend, model, err := ResolveAgentForHarness(Options{ProjectRoot: projectRoot, CacheHome: cache}, "medium", "", "", "claude")
	if err != nil {
		t.Fatalf("ResolveAgentForHarness returned error: %v", err)
	}
	if backend != "claude" || model != "claude-sonnet-x" {
		t.Fatalf("claude harness resolution = %q/%q", backend, model)
	}
}

// A legacy claude bucket that stores another harness's backend (written before
// the slot rule) resolves to the harness agent.spawn launches, never the
// stored backend.
func TestResolveAgentTierForHarnessReportsTheLaunchedHarness(t *testing.T) {
	projectRoot := t.TempDir()
	opts := Options{ProjectRoot: projectRoot, CacheHome: filepath.Join(t.TempDir(), "cache")}
	path, err := Path(opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	legacy := `{"schema_version":1,"agents":{"model_aliases":{"large":{"agy":{"backend":"claude","model":"sonnet"},"werk":{"backend":"claude","model":"anthropic/claude-haiku-4.5"}}}}}`
	if err := os.WriteFile(path, []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, harness := range []string{"agy", "werk"} {
		backend, _, _, from, err := ResolveAgentTierForHarness(opts, "large", harness)
		if err != nil || backend != harness || from != harness {
			t.Fatalf("%s resolution = %q from %q, %v", harness, backend, from, err)
		}
		backend, _, _, err = ResolveAgentForHarnessConfig(opts, "large", "", "", harness)
		if err != nil || backend != harness {
			t.Fatalf("%s config resolution = %q, %v", harness, backend, err)
		}
	}
}

// The slot rule: a harness's own bucket refuses another harness's backend, an
// omitted backend is the harness (werk keeps it omitted, so a vendor-prefixed
// model is not read as claude), and the default bucket keeps inferring.
func TestSetAgentsTierForHarnessSlotBackend(t *testing.T) {
	projectRoot := t.TempDir()
	cases := []struct {
		harness, backend, model string
		want                    string
		wantErr                 bool
	}{
		{"agy", "claude", "sonnet", "", true},
		{"claude", "codex", "gpt-5.4", "", true},
		{"werk", "claude", "m", "", true},
		{"agy", "", "agy-model", "agy", false},
		{"agy", "agy", "agy-model", "agy", false},
		{"claude", "", "claude-sonnet-x", "claude", false},
		{"werk", "", "anthropic/claude-haiku-4.5", "", false},
		{"pi-rpc", "", "m", "pi-rpc", false},
		{"default", "", "claude-opus-4", "claude", false},
		{"default", "codex", "claude-opus-4", "codex", false},
	}
	for _, tc := range cases {
		cache := filepath.Join(t.TempDir(), "cache")
		cfg, err := SetAgentsTierForHarness(Options{ProjectRoot: projectRoot, CacheHome: cache}, "large", tc.backend, tc.model, tc.harness)
		if tc.wantErr {
			if err == nil || !strings.Contains(err.Error(), "agent.tier_routing") {
				t.Errorf("%s/%s/%s: err = %v, want a tier_routing pointer", tc.harness, tc.backend, tc.model, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s/%s/%s: %v", tc.harness, tc.backend, tc.model, err)
			continue
		}
		if got := cfg.Agents.ModelAliases["large"][tc.harness].Backend; got != tc.want {
			t.Errorf("%s/%s/%s: stored backend %q, want %q", tc.harness, tc.backend, tc.model, got, tc.want)
		}
	}
	// werk reports werk even though the stored backend stays omitted.
	opts := Options{ProjectRoot: projectRoot, CacheHome: filepath.Join(t.TempDir(), "cache")}
	if _, err := SetAgentsTierForHarness(opts, "small", "", "anthropic/claude-haiku-4.5", "werk"); err != nil {
		t.Fatal(err)
	}
	if backend, model, _, _, err := ResolveAgentTierForHarness(opts, "small", "werk"); err != nil || backend != "werk" || model != "anthropic/claude-haiku-4.5" {
		t.Fatalf("werk.small = %q/%q, %v", backend, model, err)
	}
}

func TestGlobalAgentsTierWriterAndProjectLeafOverlay(t *testing.T) {
	projectRoot := t.TempDir()
	opts := Options{ProjectRoot: projectRoot,
		CacheHome:  filepath.Join(t.TempDir(), "cache"),
		ConfigHome: filepath.Join(t.TempDir(), "global"),
	}

	if _, err := SetGlobalAgentsTierForHarness(opts, "medium", "claude", "global-claude", "claude", "low"); err != nil {
		t.Fatalf("SetGlobalAgentsTierForHarness(claude): %v", err)
	}
	if _, err := SetGlobalAgentsTierForHarness(opts, "medium", "pi", "global-pi", "pi", "low"); err != nil {
		t.Fatalf("SetGlobalAgentsTierForHarness(pi): %v", err)
	}
	globalCfg, err := loadGlobalConfig(opts)
	if err != nil {
		t.Fatalf("loadGlobalConfig: %v", err)
	}
	if aliases := globalCfg.Agents.ModelAliases["medium"]; len(aliases) != 2 || aliases["claude"].Model != "global-claude" || aliases["pi"].Model != "global-pi" {
		t.Fatalf("global aliases = %#v, want only the configured leaves", aliases)
	}
	if _, err := SetAgentsTierForHarness(opts, "medium", "pi", "project-pi", "pi", "high"); err != nil {
		t.Fatalf("SetAgentsTierForHarness: %v", err)
	}

	// The introspection resolver must retain a global leaf that the project did
	// not set.
	backend, model, effort, resolvedFrom, err := ResolveAgentTierForHarness(opts, "medium", "claude")
	if err != nil {
		t.Fatalf("ResolveAgentTierForHarness: %v", err)
	}
	if backend != "claude" || model != "global-claude" || effort != "low" || resolvedFrom != "claude" {
		t.Fatalf("global resolution = %q/%q/%q from %q", backend, model, effort, resolvedFrom)
	}

	// A project leaf wins over the same global tier/harness leaf.
	backend, model, effort, resolvedFrom, err = ResolveAgentTierForHarness(opts, "medium", "pi")
	if err != nil {
		t.Fatalf("ResolveAgentTierForHarness project leaf: %v", err)
	}
	if backend != "pi" || model != "project-pi" || effort != "high" || resolvedFrom != "pi" {
		t.Fatalf("project precedence = %q/%q/%q from %q", backend, model, effort, resolvedFrom)
	}

	// The agent-spawn resolver must retain the global-only sibling and apply
	// project precedence for the overlapping leaf, rather than replacing a
	// whole tier map or reading only project scope.
	backend, model, effort, err = ResolveAgentForHarnessConfig(opts, "medium", "", "", "claude")
	if err != nil {
		t.Fatalf("ResolveAgentForHarnessConfig global sibling: %v", err)
	}
	if backend != "claude" || model != "global-claude" || effort != "low" {
		t.Fatalf("spawn-path global sibling = %q/%q/%q", backend, model, effort)
	}
	backend, model, effort, err = ResolveAgentForHarnessConfig(opts, "medium", "", "", "pi")
	if err != nil {
		t.Fatalf("ResolveAgentForHarnessConfig project leaf: %v", err)
	}
	if backend != "pi" || model != "project-pi" || effort != "high" {
		t.Fatalf("spawn-path project precedence = %q/%q/%q", backend, model, effort)
	}
}

// TestSetAgentsTierForHarnessTargetsPiAlias mirrors
// TestSetAgentsTierForHarnessTargetsHarnessAlias for the "pi" harness,
// proving SetAgentsTierForHarness/ResolveAgentForHarness round-trip for
// harness="pi" independent of the MCP dispatch layer, and that the
// "default" bucket is left untouched (Decision: default bucket semantics
// unchanged).
func TestSetAgentsTierForHarnessTargetsPiAlias(t *testing.T) {
	projectRoot := t.TempDir()
	cache := filepath.Join(t.TempDir(), "cache")
	cfg, err := SetAgentsTierForHarness(Options{ProjectRoot: projectRoot, CacheHome: cache}, "medium", "pi", "pi-model-1", "pi")
	if err != nil {
		t.Fatalf("SetAgentsTierForHarness returned error: %v", err)
	}
	if mapping := cfg.Agents.ModelAliases["medium"]["pi"]; mapping.Backend != "pi" || mapping.Model != "pi-model-1" {
		t.Fatalf("pi alias mapping = %#v", mapping)
	}
	if mapping := cfg.Agents.ModelAliases["medium"]["default"]; mapping.Backend != "codex" || mapping.Model != "gpt-6.1-terra" || mapping.Effort != "high" {
		t.Fatalf("default alias mapping was overwritten = %#v", mapping)
	}

	backend, model, err := ResolveAgentForHarness(Options{ProjectRoot: projectRoot, CacheHome: cache}, "medium", "", "", "pi")
	if err != nil {
		t.Fatalf("ResolveAgentForHarness returned error: %v", err)
	}
	if backend != "pi" || model != "pi-model-1" {
		t.Fatalf("pi harness resolution = %q/%q", backend, model)
	}
}

func TestSetAgentsTierForHarnessStoresEffortWithoutModelChange(t *testing.T) {
	projectRoot := t.TempDir()
	cache := filepath.Join(t.TempDir(), "cache")
	cfg, err := SetAgentsTierForHarness(Options{ProjectRoot: projectRoot, CacheHome: cache}, "medium", "", "", "codex", "medium")
	if err != nil {
		t.Fatalf("SetAgentsTierForHarness returned error: %v", err)
	}
	mapping := cfg.Agents.ModelAliases["medium"]["codex"]
	if mapping.Backend != "codex" || mapping.Model != "gpt-6.1-terra" || mapping.Effort != "medium" {
		t.Fatalf("codex medium alias mapping = %#v", mapping)
	}
	if legacy := cfg.Agents.Tiers["medium"]; legacy.Effort != "high" {
		t.Fatalf("default tier effort unexpected = %#v", legacy)
	}

	backend, model, effort, err := ResolveAgentForHarnessConfig(Options{ProjectRoot: projectRoot, CacheHome: cache}, "medium", "", "", "codex")
	if err != nil {
		t.Fatalf("ResolveAgentForHarnessConfig returned error: %v", err)
	}
	if backend != "codex" || model != "gpt-6.1-terra" || effort != "medium" {
		t.Fatalf("resolved backend/model/effort = %q/%q/%q", backend, model, effort)
	}
}
