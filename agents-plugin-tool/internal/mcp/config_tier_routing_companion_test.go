package mcp

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// Exercise the public writer, rather than repeating the resolver's guard
// matrix. MCP has whole-graph writes; atomic bundle_rename belongs to HTTP.
func TestConfigTuneCompanionRoutingProtection(t *testing.T) {
	for _, aliases := range []string{"", "old=claude.small"} {
		for _, action := range []string{"replace", "reset"} {
			t.Run(map[bool]string{true: "alias_shadows", false: "selected_bundle"}[aliases != ""]+"/"+action, func(t *testing.T) {
				t.Setenv(envConfigManifests, filepath.Join("..", "..", "..", "agents-plugin-wsflow", "dashboard-config-manifest.json"))
				f := roleRenderFixture(t)
				initializePi(t, f.s)
				graph := func(name string) any {
					return map[string]any{"bundles": map[string]any{name: map[string]any{"harness": "codex", "model": "model"}}}
				}
				if text, bad := tuneRouting(t, f, 1, graph("old"), nil); bad {
					t.Fatal(text)
				}
				// Seed only the selected preset: the mutation under test is still
				// the real config.tune handler, with its normal catalog and writer.
				if err := wsconfig.SaveCompanionWorkChoice(f.s.configOptions(), "old", nil); err != nil {
					t.Fatal(err)
				}
				if aliases != "" {
					tuneAliases(t, f, 2, aliases)
				}
				before := globalFile(t, f)
				var value any = graph("new")
				var extra map[string]any
				if action == "reset" {
					value, extra = nil, map[string]any{"reset": true}
				}
				text, bad := tuneRouting(t, f, 10, value, extra)
				if aliases == "" {
					if !bad || !strings.Contains(text, "selected by "+wsconfig.ItemCompanionWorkTier) || globalFile(t, f) != before {
						t.Fatalf("%s did not atomically protect selected preset: error=%v %s", action, bad, text)
					}
				} else if bad {
					t.Fatalf("%s protected a shadowed bundle: %s", action, text)
				}
				cfg, _, err := wsconfig.ReadStoredConfig(f.s.configOptions(), wsconfig.ScopeGlobal)
				if err != nil || cfg.Overrides[wsconfig.ItemCompanionWorkTier] != "old" {
					t.Fatalf("graph write changed Companion preset: %v", err)
				}
				if aliases == "" && action == "replace" {
					// Explicitly choosing another preset releases the protection.
					// Do not infer a rename from a whole-graph replacement.
					resp := callRaw(t, f, 20, "config.tune", map[string]any{"key": wsconfig.ItemCompanionWorkTier, "value": "auto"})
					if toolIsError(t, resp) {
						t.Fatal(toolText(t, resp))
					}
					if text, bad := tuneRouting(t, f, 21, graph("new"), nil); bad {
						t.Fatal(text)
					}
					var saved wsconfig.TierRouting
					if err := json.Unmarshal([]byte(storedRouting(t, f)), &saved); err != nil || len(saved.Bundles) != 1 || saved.Bundles["new"].Model != "model" {
						t.Fatalf("replacement not saved: %v", err)
					}
					if text, bad := tuneRouting(t, f, 22, nil, map[string]any{"reset": true}); bad || storedRouting(t, f) != "" {
						t.Fatalf("reset after explicit preset change: error=%v %s", bad, text)
					}
				}
			})
		}
	}
}
