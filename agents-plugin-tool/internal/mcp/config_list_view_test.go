package mcp

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func TestConfigListStructuredCloneViews(t *testing.T) {
	s, keys := cloneSessionPair(t)
	paths := [2]string{}
	for i, key := range keys {
		opts := s.sessionConfigOptions(key)
		var err error
		paths[i], err = wsconfig.Path(opts)
		if err != nil {
			t.Fatal(err)
		}
		resp := keyedCall(t, s, 100+i, key, "config.tune", map[string]any{
			"key": wsconfig.ItemAgentTierRouting, "scope": "project",
			"value": map[string]any{"bare": map[string]any{"large": []string{"claude.small", "codex.small"}[i]}},
		})
		if toolIsError(t, resp) {
			t.Fatal(toolText(t, resp))
		}
		r := wsconfig.NewResolver(opts, nil, nil, nil)
		for _, scope := range []wsconfig.Scope{wsconfig.ScopeGlobal, wsconfig.ScopeRepo, wsconfig.ScopeProject} {
			raw := json.RawMessage(fmt.Sprintf(`{"clone":%d,"scope":%q}`, i, scope))
			if err := r.SetStructured("worktree.profile.sample", raw, scope); err != nil {
				t.Fatal(err)
			}
		}
	}
	if paths[0] == paths[1] {
		t.Fatalf("clone paths coincide: %s", paths[0])
	}
	for i, key := range keys {
		resp := keyedCall(t, s, 110+i, key, "config.list", map[string]any{"format": "json"})
		if toolIsError(t, resp) {
			t.Fatal(toolText(t, resp))
		}
		var view wsconfig.View
		if err := json.Unmarshal([]byte(toolText(t, resp)), &view); err != nil {
			t.Fatal(err)
		}
		opts := s.sessionConfigOptions(key)
		global, _ := wsconfig.GlobalPath(opts)
		repo, _ := wsconfig.RepoPath(opts)
		if view.Path != paths[i] || view.Paths == nil || view.Paths.Project != paths[i] || view.Paths.Global != global || view.Paths.Repo != repo {
			t.Fatalf("paths: %+v", view)
		}
		rows := map[string]wsconfig.ScopedItem{}
		for _, row := range view.ResolvedOverrides {
			rows[row.Key] = row
		}
		for _, name := range []string{wsconfig.ItemAgentTierRouting, "worktree.profile.sample"} {
			row := rows[name]
			if row.Scope != wsconfig.ScopeProject || row.Value != "<object>" || len(row.StructuredValue) == 0 {
				t.Fatalf("row %s: %+v", name, row)
			}
		}
		if !strings.Contains(string(rows["worktree.profile.sample"].StructuredValue), fmt.Sprintf(`"clone":%d`, i)) {
			t.Fatalf("wrong clone row: %+v", rows)
		}
		text := toolText(t, keyedCall(t, s, 120+i, key, "config.list", map[string]any{}))
		for _, want := range []string{"path: " + paths[i], "  project: " + paths[i], "  global: " + global, "  repo: " + repo, "agent.tier_routing: <object>  [scope:project]", "worktree.profile.sample: <object>  [scope:project]"} {
			if !strings.Contains(text, want) {
				t.Fatalf("missing %q in %s", want, text)
			}
		}
	}
	resp := callToolOnce(t, s, 130, "config.list", map[string]any{"format": "json"})
	if toolIsError(t, resp) {
		t.Fatal(toolText(t, resp))
	}
	var view wsconfig.View
	if err := json.Unmarshal([]byte(toolText(t, resp)), &view); err != nil {
		t.Fatal(err)
	}
	if view.Path != "" || view.Paths == nil || view.Paths.Project != "" || view.Paths.Repo != "" {
		t.Fatalf("unanchored paths: %+v", view)
	}
	for _, row := range view.ResolvedOverrides {
		if row.Scope == wsconfig.ScopeProject {
			t.Fatalf("unanchored project row: %+v", row)
		}
	}
	text := toolText(t, callToolOnce(t, s, 131, "config.list", map[string]any{}))
	if !strings.Contains(text, "  project: none (no session root anchors it)") {
		t.Fatalf("unanchored text: %s", text)
	}
}

func TestConfigListStructuredDiscoveryHidden(t *testing.T) {
	f := roleRenderFixture(t)
	opts := f.s.sessionConfigOptions(f.leadKey)
	r := wsconfig.NewResolver(opts, nil, nil, nil)
	const hidden = "agent.tier_routing_dynamic"
	if err := r.SetStructured(hidden, json.RawMessage(`{"enabled":true}`), wsconfig.ScopeProject); err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"json", "text"} {
		resp := keyedCall(t, f.s, 140, f.leadKey, "config.list", map[string]any{"format": format})
		if toolIsError(t, resp) {
			t.Fatal(toolText(t, resp))
		}
		if strings.Contains(toolText(t, resp), hidden) {
			t.Fatalf("hidden key leaked: %s", toolText(t, resp))
		}
	}
}
