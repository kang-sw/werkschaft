package mcp

import (
	"github.com/kang-sw/devenv/internal/wsconfig"
	"strings"
	"testing"
)

func TestConfigHostedLeadIdleTimeout(t *testing.T) {
	useLeadProfile(t)
	useResourceFixture(t, buildOverrideTestTree(t))
	t.Setenv("WS_MCP_NO_AGENT", "1")
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	root := t.TempDir()
	initGit(t, root)
	s := NewServer(root, "test")
	key, _ := parseLoginResponse(t, callLogin(t, s, 900703, root, nil))
	const item = wsconfig.ItemHostedLeadIdleTimeoutSeconds
	entry, ok := resolveConfigEntryForKey(item)
	if !ok || entry.GlobalOnly() || !entry.RepoScoped() || entry.DefaultScope() != wsconfig.ScopeGlobal || entry.Declared == nil || entry.Declared.Type != declaredTypeInteger {
		t.Fatalf("registry posture: %+v", entry)
	}
	check := func(value, scope string) {
		t.Helper()
		got := configGetJSON(t, s, 1, map[string]any{"key": item, "session_key": key})
		if got.Value != value || got.Scope != scope {
			t.Fatalf("get = %+v, want %s/%s", got, value, scope)
		}
	}
	check("900", "builtin")
	catalog := parseTuningCatalogResponse(t, keyedCall(t, s, 2, key, "config.list", map[string]any{"format": "json"}))
	knob := requireTuningKnob(t, catalog, item)
	if knob.Writer.Tool != "config.tune" || knob.Reset == nil {
		t.Fatalf("knob = %+v", knob)
	}
	for _, value := range []string{"-1", "1.5", "abc", "9223372036854775808"} {
		if resp := keyedCall(t, s, 3, key, "config.tune", map[string]any{"key": item, "value": value}); !toolIsError(t, resp) {
			t.Fatalf("accepted %q: %s", value, resp)
		}
	}
	if resp := keyedCall(t, s, 4, key, "config.tune", map[string]any{"key": item, "value": "0"}); toolIsError(t, resp) {
		t.Fatal(string(resp))
	}
	check("0", "global")
	for _, scope := range []string{"global", "project", "repo", "session"} {
		if resp := keyedCall(t, s, 5, key, "config.tune", map[string]any{"key": item, "value": "1200", "scope": scope}); toolIsError(t, resp) {
			t.Fatalf("%s: %s", scope, resp)
		}
		check("1200", scope)
		if resp := keyedCall(t, s, 6, key, "config.tune", map[string]any{"key": item, "reset": true, "scope": scope}); toolIsError(t, resp) {
			t.Fatalf("reset %s: %s", scope, resp)
		}
	}
	check("900", "builtin")
}

func TestHostedIdleTimeoutExcludedFromAdapterManifests(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"config-manifest.json", "agy-config-manifest.json", "dashboard-config-manifest.json"} {
		path := "../../../agents-plugin-wsflow/" + name
		manifest := readManifestJSON(t, path)
		for _, obj := range manifestKeyObjects(t, path, manifest) {
			if strings.HasPrefix(obj["key"].(string), "hosted.") {
				t.Fatalf("%s declares builtin hosted key %s", name, obj["key"])
			}
		}
	}
}
