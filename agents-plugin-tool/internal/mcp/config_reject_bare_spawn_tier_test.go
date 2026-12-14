package mcp

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func TestConfigRejectBareSpawnTier(t *testing.T) {
	t.Parallel()
	s, root, key := tierManualFixture(t)
	const item = wsconfig.ItemAgentRejectBareSpawnTier
	entry := registryEntryByKey(item)
	if !entry.RequiresLeadAuthority || !entry.NoAgentVisible || !entry.ResolverBacked {
		t.Fatalf("registry posture = %+v", entry)
	}
	if wsconfig.DefaultScope(item) != wsconfig.ScopeGlobal || builtinConfigDefaults()[item] != "false" {
		t.Fatal("strict spawning must default to false with global writes")
	}
	catalog := parseTuningCatalogResponse(t, keyedCall(t, s, 2, key, "config.list", map[string]any{"format": "json"}))
	knob := requireTuningKnob(t, catalog, item)
	if !strings.Contains(knob.Description, "Builtin false") || knob.Reset == nil {
		t.Fatalf("catalog knob = %+v", knob)
	}
	check := func(value, scope string) {
		t.Helper()
		got := configGetJSON(t, s, 3, map[string]any{"key": item, "session_key": key})
		if got.Value != value || got.Scope != scope {
			t.Fatalf("config.get = %+v, want %s/%s", got, value, scope)
		}
	}
	check("false", "builtin")
	for _, scope := range []string{"global", "repo", "project", "session"} {
		mustTune(t, s, 4, key, map[string]any{"key": item, "value": "true", "scope": scope})
		check("true", scope)
		mustTune(t, s, 5, key, map[string]any{"key": item, "reset": true, "scope": scope})
		check("false", "builtin")
	}
	worker, err := s.sessions.mint(root, roleDelegate, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, scope := range []string{"global", "repo", "project", "session"} {
		for _, args := range []map[string]any{
			{"key": item, "value": "false", "scope": scope},
			{"key": item, "reset": true, "scope": scope},
		} {
			args["session_key"] = worker
			raw := callToolOnce(t, s, 6, "config.tune", args)
			if !strings.Contains(raw, "tool not available in current ws MCP profile: config.tune") {
				t.Fatalf("worker tune was not refused: %s", raw)
			}
		}
	}
	check("false", "builtin")
}
