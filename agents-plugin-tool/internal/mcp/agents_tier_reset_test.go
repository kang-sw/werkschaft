package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func tierTune(t *testing.T, s *Server, id int, args map[string]any) map[string]any {
	t.Helper()
	resp := callToolOnce(t, s, id, "config.tune", args)
	if toolIsError(t, resp) {
		t.Fatalf("config.tune failed: %s", resp)
	}
	var result map[string]any
	if err := json.Unmarshal([]byte(toolText(t, resp)), &result); err != nil {
		t.Fatalf("decode config.tune response: %v", err)
	}
	if _, ok := result["warnings"].([]any); !ok {
		t.Fatalf("agents.tier response has no warnings array: %#v", result)
	}
	return result
}

func tierWarnings(t *testing.T, result map[string]any) []any {
	t.Helper()
	return result["warnings"].([]any)
}

func TestConfigTuneAgentsTierResetAndShadow(t *testing.T) {
	t.Parallel()
	useLeadProfile(t)
	root := initTicketRepo(t, "260923-feat-config-tune-agents-tier-reset")
	env := parallelTestEnv(t, "WS_CACHE_HOME="+filepath.Join(t.TempDir(), "cache"), "WS_CONFIG_HOME="+filepath.Join(t.TempDir(), "global"))
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	key, _ := parseLoginResponse(t, callLogin(t, s, 100, root, nil))
	write := func(id int, scope, harness, model string) map[string]any {
		t.Helper()
		return tierTune(t, s, id, map[string]any{"session_key": key, "key": "agents.tier", "scope": scope, "harness": harness,
			"value": map[string]any{"tier": "medium", "backend": harness, "model": model}})
	}
	reset := func(id int, scope, harness string) map[string]any {
		t.Helper()
		return tierTune(t, s, id, map[string]any{"session_key": key, "key": "agents.tier", "scope": scope, "harness": harness,
			"reset": true, "value": map[string]any{"tier": "core"}})
	}
	resolve := func(id int, harness, model string) {
		t.Helper()
		resp := callToolOnce(t, s, id, "config.resolve_agent", map[string]any{"session_key": key, "tier": "medium", "harness": harness, "format": "json"})
		if toolIsError(t, resp) || !strings.Contains(toolText(t, resp), `"model":"`+model+`"`) {
			t.Fatalf("resolve %s: %s, want %s", harness, resp, model)
		}
	}
	if w := tierWarnings(t, write(1, "global", "agy", "global-agy")); len(w) != 0 {
		t.Fatalf("unshadowed global write warned: %v", w)
	}
	write(2, "global", "claude", "global-claude")
	write(3, "project", "agy", "project-agy")
	write(4, "project", "claude", "project-claude")
	resolve(5, "agy", "project-agy")
	resolve(6, "claude", "project-claude")
	if w := tierWarnings(t, write(7, "global", "agy", "global-agy-2")); len(w) != 1 || !strings.Contains(w[0].(string), "project scope") {
		t.Fatalf("shadowed global write warnings = %v", w)
	}
	if w := tierWarnings(t, reset(8, "project", "agy")); len(w) != 0 {
		t.Fatalf("project reset warned: %v", w)
	}
	resolve(9, "agy", "global-agy-2")
	resolve(10, "claude", "project-claude")
	if w := tierWarnings(t, reset(11, "project", "agy")); len(w) != 1 || !strings.Contains(w[0].(string), "absent") {
		t.Fatalf("absent reset warnings = %v", w)
	}
	if w := tierWarnings(t, reset(12, "global", "claude")); len(w) != 1 || !strings.Contains(w[0].(string), "project scope") {
		t.Fatalf("shadowed global reset warnings = %v", w)
	}
	resolve(13, "claude", "project-claude")
	if w := tierWarnings(t, reset(14, "global", "agy")); len(w) != 0 {
		t.Fatalf("unshadowed global reset warned: %v", w)
	}
}

func TestConfigTuneGlobalTierIgnoresBrokenProjectShadowLookup(t *testing.T) {
	t.Parallel()
	useLeadProfile(t)
	root := initTicketRepo(t, "260923-feat-config-tune-agents-tier-reset")
	cacheHome := filepath.Join(t.TempDir(), "cache")
	env := parallelTestEnv(t, "WS_CACHE_HOME="+cacheHome, "WS_CONFIG_HOME="+filepath.Join(t.TempDir(), "global"))
	projectPath, err := wsconfig.Path(wsconfig.Options{RepoRoot: root, CacheHome: cacheHome})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(projectPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(projectPath, []byte("{invalid-json"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	key, _ := parseLoginResponse(t, callLogin(t, s, 100, root, nil))
	write := tierTune(t, s, 1, map[string]any{"session_key": key, "key": "agents.tier", "scope": "global", "harness": "agy",
		"value": map[string]any{"tier": "medium", "model": "global-agy"}})
	if w := tierWarnings(t, write); len(w) != 1 || !strings.Contains(w[0].(string), "could not check project scope") {
		t.Fatalf("write should succeed with shadow lookup diagnostic: %v", w)
	}
	reset := tierTune(t, s, 2, map[string]any{"session_key": key, "key": "agents.tier", "scope": "global", "harness": "agy",
		"reset": true, "value": map[string]any{"tier": "medium"}})
	if w := tierWarnings(t, reset); len(w) != 1 || !strings.Contains(w[0].(string), "could not check project scope") {
		t.Fatalf("reset should succeed with shadow lookup diagnostic: %v", w)
	}
}

func TestConfigTuneAgentsTierResetValidationAndFallbackWarning(t *testing.T) {
	t.Parallel()
	useLeadProfile(t)
	root := initTicketRepo(t, "260923-feat-config-tune-agents-tier-reset")
	env := parallelTestEnv(t, "WS_CACHE_HOME="+filepath.Join(t.TempDir(), "cache"), "WS_CONFIG_HOME="+filepath.Join(t.TempDir(), "global"))
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	key, _ := parseLoginResponse(t, callLogin(t, s, 100, root, nil))
	for i, field := range []string{"backend", "model", "effort"} {
		resp := callToolOnce(t, s, i+1, "config.tune", map[string]any{"session_key": key, "key": "agents.tier", "reset": true,
			"value": map[string]any{"tier": "medium", field: ""}})
		if !toolIsError(t, resp) || !strings.Contains(toolText(t, resp), "only tier") {
			t.Fatalf("reset with %s should be rejected: %s", field, resp)
		}
	}
	for _, value := range []any{nil, map[string]any{}, "medium"} {
		resp := callToolOnce(t, s, 10, "config.tune", map[string]any{"session_key": key, "key": "agents.tier", "reset": true, "value": value})
		if !toolIsError(t, resp) {
			t.Fatalf("reset without tier object succeeded: %s", resp)
		}
	}
	tierTune(t, s, 11, map[string]any{"session_key": key, "key": "agents.tier", "scope": "project", "harness": "default",
		"value": map[string]any{"tier": "medium", "model": "project-default"}})
	if w := tierWarnings(t, tierTune(t, s, 12, map[string]any{"session_key": key, "key": "agents.tier", "scope": "global", "harness": "agy",
		"value": map[string]any{"tier": "medium", "model": "global-agy"}})); len(w) != 0 {
		t.Fatalf("harness fallback counted as shadow: %v", w)
	}
	if w := tierWarnings(t, tierTune(t, s, 13, map[string]any{"session_key": key, "key": "agents.tier", "scope": "global", "harness": "agy",
		"reset": true, "value": map[string]any{"tier": "medium"}})); len(w) != 0 {
		t.Fatalf("harness fallback counted as reset shadow: %v", w)
	}
	projectOpts := s.configOptions()
	projectOpts.RepoRoot = root
	projectPath, err := wsconfig.Path(projectOpts)
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(projectPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), `"default"`) {
		t.Fatalf("project fallback leaf lost: %s", content)
	}
}

func TestLeadTuneRenderExplainsAgentsTierReset(t *testing.T) {
	t.Parallel()
	useLeadProfile(t)
	env := parallelTestEnv(t, "WS_CACHE_HOME="+filepath.Join(t.TempDir(), "cache"), "WS_CONFIG_HOME="+filepath.Join(t.TempDir(), "global"))
	root := initTicketRepo(t, "260923-feat-config-tune-agents-tier-reset")
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	key, _ := parseLoginResponse(t, callLogin(t, s, 1, root, nil))
	resp := callToolOnce(t, s, 2, "playbook.render", map[string]any{"name": "lead-tune", "session_key": key})
	if toolIsError(t, resp) {
		t.Fatalf("playbook.render lead-tune: %s", resp)
	}
	path := strings.SplitN(toolText(t, resp), "\n", 2)[0]
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read rendered lead-tune: %v", err)
	}
	if strings.TrimSpace(string(body)) == "" {
		t.Fatal("empty rendered lead-tune document")
	}
}

func TestConfigCatalogAgentsTierResetWriter(t *testing.T) {
	t.Parallel()
	useLeadProfile(t)
	env := parallelTestEnv(t, "WS_CACHE_HOME="+filepath.Join(t.TempDir(), "cache"), "WS_CONFIG_HOME="+filepath.Join(t.TempDir(), "global"))
	root := initTicketRepo(t, "260923-feat-config-tune-agents-tier-reset")
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	resp := callToolOnce(t, s, 1, "config.list", map[string]any{"format": "json"})
	if toolIsError(t, resp) {
		t.Fatal(resp)
	}
	text := toolText(t, resp)
	var listing tuningCatalog
	if err := json.Unmarshal([]byte(text), &listing); err != nil {
		t.Fatal(err)
	}
	knob := requireTuningKnob(t, listing, "agents.tier")
	if knob.Reset == nil || knob.Reset.Tool != "config.tune" || knob.Reset.FixedArguments["reset"] != "true" {
		t.Fatalf("agents.tier reset writer missing: %+v", knob.Reset)
	}
	if !strings.Contains(knob.Description, "value.tier") {
		t.Fatalf("reset value guidance missing: %+v", knob)
	}
}

func TestConfigTuneWerkTierProvider(t *testing.T) {
	useLeadProfile(t)
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	s := NewServer(t.TempDir(), "test")
	for _, tc := range []struct {
		harness  string
		provider string
		want     string
	}{
		{"werk", "", ""},
		{"werk", "openrouter", ""},
		{"werk", "openai", ""},
		{"werk", "other", "unsupported werk provider"},
		{"claude", "openrouter", "only for werk tiers"},
	} {
		t.Run(tc.harness+"/"+tc.provider, func(t *testing.T) {
			value := map[string]any{"tier": "small", "model": "fixture/model"}
			if tc.provider != "" {
				value["provider"] = tc.provider
			}
			args := map[string]any{"key": "agents.tier", "scope": "global", "harness": tc.harness, "value": value}
			resp := callToolOnce(t, s, 1, "config.tune", args)
			if tc.want != "" {
				if !toolIsError(t, resp) || !strings.Contains(toolText(t, resp), tc.want) {
					t.Fatalf("write = %s, want %q", resp, tc.want)
				}
				return
			}
			if toolIsError(t, resp) {
				t.Fatalf("write = %s", resp)
			}
			wantProvider := tc.provider
			if wantProvider == "" {
				wantProvider = wsconfig.WerkDefaultProvider
			}
			tiers, err := wsconfig.HarnessTiers(wsconfig.Options{}, "werk")
			if err != nil || tiers["small"].Provider != wantProvider || tiers["small"].Model != "fixture/model" {
				t.Fatalf("werk.small = %+v, %v", tiers["small"], err)
			}
			data, err := os.ReadFile(filepath.Join(os.Getenv("WS_CONFIG_HOME"), "config.json"))
			if err != nil || strings.Contains(string(data), `"provider"`) != (tc.provider != "") {
				t.Fatalf("stored provider = %s, %v", data, err)
			}
		})
	}
}
