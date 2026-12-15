package mcp

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
)

func TestChildConfigReads(t *testing.T) {
	t.Parallel()
	for _, role := range []toolRole{roleLeaf, roleDelegate} {
		t.Run(string(role), func(t *testing.T) {
			s, parent := newParallelDoTestServer(t)
			enableCatalogMode(t, s, parent)
			key, err := s.sessions.mint(s.root, role, parent)
			if err != nil {
				t.Fatal(err)
			}
			s.env = newProcEnv(append(s.environ(), wsagent.EnvPermissionLevel+"=read-only"))
			for _, name := range []string{"config.get", "config.list"} {
				args := map[string]any{}
				if name == "config.get" {
					args["key"] = "agent.child_waiting_days"
				}
				resp := keyedCall(t, s, 1, key, name, args)
				var read response
				if err := json.Unmarshal([]byte(resp), &read); err != nil || read.Error != nil || toolIsError(t, resp) {
					t.Fatalf("direct %s: %s", name, resp)
				}
				code := "return ws." + name + "({});"
				if name == "config.get" {
					code = "return ws.config.get({key: 'agent.child_waiting_days'});"
				}
				out := runDo(t, s, key, code)
				if responseIsError(out) {
					t.Fatalf("code mode %s: %s", name, doResponseText(out))
				}
				assertDocVisibility(t, s, key, name, true)
			}
			resp := keyedCall(t, s, 2, key, "config.tune", map[string]any{"key": "workflow.lang", "value": "en"})
			var denied response
			if err := json.Unmarshal([]byte(resp), &denied); err != nil || denied.Error == nil || denied.Error.Code != -32601 || !strings.Contains(denied.Error.Message, "tool not available in current ws MCP profile") {
				t.Fatalf("direct tune: %s", resp)
			}
			out := runDo(t, s, key, "return ws.config.tune({key:'workflow.lang', value:'en'});")
			if !responseIsError(out) || !strings.Contains(doResponseText(out), "permission denied") {
				t.Fatalf("code mode tune: %s", doResponseText(out))
			}
			assertDocVisibility(t, s, key, "config.tune", false)
		})
	}
}

// These reads expose resolved values to child keys. A future credential-shaped
// key must receive an explicit redaction decision before joining that surface.
func TestChildConfigCredentialKeyAudit(t *testing.T) {
	t.Parallel()

	keys := builtinConfigKeySet()
	for key := range builtinConfigAndPromptDefaults() {
		keys[key] = struct{}{}
	}
	paths, err := filepath.Glob(filepath.Join(filepath.Dir(claudeManifestPath), "*config-manifest.json"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("shipped manifests: %v, %v", paths, err)
	}
	for _, path := range paths {
		for _, obj := range manifestKeyObjects(t, path, readManifestJSON(t, path)) {
			key, ok := obj["key"].(string)
			if !ok || key == "" {
				t.Fatalf("%s: missing key id", path)
			}
			keys[key] = struct{}{}
		}
	}
	allowed := map[string]string{
		"compaction.idle_nudge_tokens":          "Token count used to trigger a context nudge, not an authentication token.",
		"claude.display_summary_context_tokens": "Caption model context window size, not an authentication token.",
	}
	for key := range allowed {
		if _, ok := keys[key]; !ok {
			t.Errorf("stale credential audit allowlist entry: %s", key)
		}
	}
	for key := range keys {
		for _, pattern := range []string{"token", "secret", "password", "credential", "api_key", "apikey"} {
			if strings.Contains(strings.ToLower(key), pattern) && allowed[key] == "" {
				t.Errorf("%s: a secret-bearing key needs a redaction decision before child keys (which can read config.get/config.list) can read it", key)
				break
			}
		}
	}
}
