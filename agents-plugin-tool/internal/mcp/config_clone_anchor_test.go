package mcp

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func cloneSessionPair(t *testing.T) (*Server, [2]string) {
	t.Helper()
	f := roleRenderFixture(t)
	other := t.TempDir()
	initGit(t, other)
	key, err := f.s.sessions.mint(other, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	return f.s, [2]string{f.leadKey, key}
}

func TestConfigProjectCloneSessionIsolation(t *testing.T) {
	s, keys := cloneSessionPair(t)
	legacyPath, err := wsconfig.LegacyPath(s.configOptions())
	if err != nil {
		t.Fatal(err)
	}
	legacy := []byte("{\"schema_version\":1}\n")
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyPath, legacy, 0600); err != nil {
		t.Fatal(err)
	}
	paths := [2]string{}
	for i, key := range keys {
		paths[i], err = wsconfig.Path(s.sessionConfigOptions(key))
		if err != nil {
			t.Fatal(err)
		}
		resp := keyedCall(t, s, 10+i, key, "config.tune", map[string]any{
			"key": "agents.tier", "scope": "project", "harness": "codex",
			"value": map[string]any{"tier": "medium", "model": []string{"clone-alpha", "clone-beta"}[i]},
		})
		if toolIsError(t, resp) {
			t.Fatalf("clone %d tune: %s", i, toolText(t, resp))
		}
	}
	if paths[0] == paths[1] || paths[0] == legacyPath || paths[1] == legacyPath {
		t.Fatalf("project paths are not clone-specific: %q, legacy %s", paths, legacyPath)
	}
	for i, key := range keys {
		own, other := []string{"clone-alpha", "clone-beta"}[i], []string{"clone-beta", "clone-alpha"}[i]
		raw, err := os.ReadFile(paths[i])
		if err != nil || !bytes.Contains(raw, []byte(own)) || bytes.Contains(raw, []byte(other)) {
			t.Fatalf("clone file %s = %s, %v", paths[i], raw, err)
		}
		resp := keyedCall(t, s, 20+i, key, "config.list", map[string]any{"format": "json"})
		if toolIsError(t, resp) {
			t.Fatal(toolText(t, resp))
		}
		text := toolText(t, resp)
		if !strings.Contains(text, own) || strings.Contains(text, other) {
			t.Fatalf("clone %d list leaked another clone: %s", i, text)
		}
		resp = keyedCall(t, s, 30+i, key, "config.resolve_agent", map[string]any{"tier": "medium", "harness": "codex", "format": "json"})
		var got resolveAgentTierResult
		if toolIsError(t, resp) {
			t.Fatal(toolText(t, resp))
		}
		if err := json.Unmarshal([]byte(toolText(t, resp)), &got); err != nil || got.Model != own {
			t.Fatalf("clone %d effective tier = %+v, %v", i, got, err)
		}
	}
	if raw, err := os.ReadFile(legacyPath); err != nil || !bytes.Equal(raw, legacy) {
		t.Fatalf("legacy config changed: %s, %v", raw, err)
	}
}

// resolveAgentTier uses the same routedBinding seam as agent.spawn.
func TestConfigProjectCloneTierRouting(t *testing.T) {
	s, keys := cloneSessionPair(t)
	for i, key := range keys {
		target := []string{"claude.small", "codex.small"}[i]
		resp := keyedCall(t, s, 40+i, key, "config.tune", map[string]any{
			"key": wsconfig.ItemAgentTierRouting, "scope": "project",
			"value": map[string]any{"bare": map[string]any{"large": target}},
		})
		if toolIsError(t, resp) {
			t.Fatal(toolText(t, resp))
		}
	}
	for i, key := range keys {
		want := []string{"claude", "codex"}[i]
		got, err := s.resolveAgentTier("large", "codex", key)
		if err != nil || got.Backend != want || got.Trace != "large -> "+want+".small" {
			t.Fatalf("clone %d routing = %+v, %v", i, got, err)
		}
		resp := keyedCall(t, s, 50+i, key, "config.list", map[string]any{"format": "json"})
		if toolIsError(t, resp) {
			t.Fatal(toolText(t, resp))
		}
		knob := requireTuningKnob(t, parseTuningCatalogResponse(t, resp), wsconfig.ItemAgentTierRouting)
		raw, err := json.Marshal(knob.Current)
		if err != nil {
			t.Fatal(err)
		}
		var current tierRoutingCurrent
		if err := json.Unmarshal(raw, &current); err != nil || current.Scope != wsconfig.ScopeProject || current.Routing.Bare["large"] != want+".small" {
			t.Fatalf("clone %d routing catalog = %+v, %v", i, current, err)
		}
	}
	// A keyless adapter cannot accidentally read either clone.
	if got, err := s.resolveAgentTier("large", "codex", ""); err != nil || got.Backend != "codex" || got.Trace != "" {
		t.Fatalf("keyless adapter = %+v, %v", got, err)
	}
}

func TestConfigProjectTuneNeedsSessionAnchor(t *testing.T) {
	f := roleRenderFixture(t)
	resp := callToolOnce(t, f.s, 60, "config.tune", map[string]any{
		"key": "agents.tier", "scope": "project", "harness": "codex",
		"value": map[string]any{"tier": "medium", "model": "unanchored"},
	})
	if !toolIsError(t, resp) || !strings.Contains(toolText(t, resp), wsconfig.ErrNoProjectAnchor.Error()) {
		t.Fatalf("unanchored project tune = %s", resp)
	}
}

// FRESH has no session record yet, so its explicit root must anchor all reads.
func TestConfigProjectFreshManualAnchor(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	for key, value := range map[string]string{
		wsconfig.ItemWorkflowLang:                       "Korean",
		wsconfig.ItemWorkflowWhiteboardEnabled + ".all": "on",
		wsconfig.ItemWorkflowPreferDiagram:              "on",
		"prompt.UserPreferenceSection.all":              "Follow the caller clone preferences.",
	} {
		resolver := f.s.sessionResolver(f.key, builtinConfigAndPromptDefaults())
		if err := resolver.Set(key, value, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeProject}); err != nil {
			t.Fatal(err)
		}
	}
	body := callToolWithKey(t, f.s, 70, freshBootstrapKey, "workflow_manual", map[string]any{"root": f.root})
	for _, want := range []string{resolveWorkflowLangVar("Korean"), "Follow the caller clone preferences.", preferDiagramRule} {
		if !strings.Contains(body, want) {
			t.Fatalf("fresh manual missing project value %q: %s", want, body)
		}
	}
}
