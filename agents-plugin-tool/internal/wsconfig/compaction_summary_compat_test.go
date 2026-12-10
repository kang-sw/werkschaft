package wsconfig

import (
	"encoding/json"
	"os"
	"testing"
)

// Frozen pre-addition config representation from e2a6abc32 config.go:35-54.
// Keep independent types: decoding into the new Config would not model downgrade.
type preSummaryTier struct {
	Provider string `json:"provider,omitempty"`
	Backend  string `json:"backend,omitempty"`
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
}
type preSummaryConfig struct {
	SchemaVersion int `json:"schema_version"`
	Agents        struct {
		Tiers        map[string]preSummaryTier            `json:"tiers,omitempty"`
		ModelAliases map[string]map[string]preSummaryTier `json:"model_aliases,omitempty"`
	} `json:"agents"`
	Overrides           map[string]string          `json:"overrides,omitempty"`
	StructuredOverrides map[string]json.RawMessage `json:"structured_overrides,omitempty"`
}

func TestCompactionSummaryDowngradeRewriteAndReopen(t *testing.T) {
	for _, scope := range []Scope{ScopeGlobal, ScopeProject} {
		t.Run(string(scope), func(t *testing.T) {
			opts := Options{CacheHome: t.TempDir(), ConfigHome: t.TempDir(), RepoRoot: t.TempDir()}
			r := NewResolver(opts, nil, nil, nil)
			if err := r.Set(ItemCompactionSummaryMode+".codex", CompactionSummaryPooled, SetOptions{ExplicitScope: scope}); err != nil {
				t.Fatal(err)
			}
			rawRouting := json.RawMessage(`{"nodes":{"compaction-summary":{"*":"codex.small"}}}`)
			if err := r.SetStructured(ItemAgentTierRouting, rawRouting, scope); err != nil {
				t.Fatal(err)
			}
			path, err := r.StructuredScopePath(scope)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var old preSummaryConfig
			if err := json.Unmarshal(raw, &old); err != nil {
				t.Fatal(err)
			}
			// Without the added packaged role, the old graph treats the exact same
			// stored node as a user node and accepts its existing-shape pointer.
			routing, err := ParseTierRouting(old.StructuredOverrides[ItemAgentTierRouting])
			if err != nil {
				t.Fatal(err)
			}
			graph := NewTierGraph(nil, routing, nil, []string{"codex"})
			if err := graph.Err(); err != nil {
				t.Fatal(err)
			}
			found := false
			for _, n := range graph.Nodes() {
				if n.Name == "compaction-summary" {
					found = n.Kind == TierNodeUser
				}
			}
			if !found {
				t.Fatal("old graph lost ordinary user node")
			}
			// Exercise the pre-addition typed read/mutate/write shape used by config
			// rewrites: edit unrelated scalar and tier leaves, retaining raw objects.
			old.Overrides["workflow.lang"] = "ko"
			old.Agents.ModelAliases = map[string]map[string]preSummaryTier{"codex": {"small": {Backend: "codex", Model: "downgrade-model", Effort: "low"}}}
			rewritten, err := json.Marshal(old)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, rewritten, 0600); err != nil {
				t.Fatal(err)
			}
			// Emulate the old writer's publication: the process-wide snapshot of
			// path otherwise keeps the pre-rewrite bytes until the watcher fires.
			InvalidatePath(path)
			reopened := NewResolver(opts, nil, nil, nil)
			mode, _, err := reopened.Compaction("", ItemCompactionSummaryMode, "codex", "")
			if err != nil || mode.Value != CompactionSummaryPooled || mode.Scope != scope {
				t.Fatalf("reopened mode = %+v %v", mode, err)
			}
			routing, err = LoadTierRouting(opts)
			if err != nil {
				t.Fatal(err)
			}
			graph = NewTierGraph([]TierRole{{Name: "compaction-summary", Size: "medium"}}, routing, nil, []string{"codex"})
			resolved, err := graph.Resolve("compaction-summary:medium", "codex")
			if err != nil || resolved.Harness != "codex" || resolved.Size != "small" {
				t.Fatalf("reopened route = %+v %v", resolved, err)
			}
			cfg, err := LoadAgentTierConfig(opts)
			if err != nil || cfg.Agents.ModelAliases["codex"]["small"].Model != "downgrade-model" {
				t.Fatalf("unrelated old rewrite = %+v %v", cfg, err)
			}
		})
	}
}
