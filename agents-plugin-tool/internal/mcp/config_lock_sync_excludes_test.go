package mcp

import (
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

func TestConfigTuneLockSyncExcludes(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	t.Setenv("WS_CONFIG_HOME", filepath.Join(t.TempDir(), "config"))
	root := t.TempDir()
	initGit(t, root)
	s := NewServer(root, "test")
	key, _ := parseLoginResponse(t, callLogin(t, s, 900800, root, nil))
	for _, scope := range []string{"global", "repo", "project"} {
		for _, raw := range []string{`[]`, `["**/cache/","*.tmp"]`} {
			resp := keyedCall(t, s, 1, key, "config.tune", map[string]any{"key": wslockremote.SyncExcludesConfigKey, "value": raw, "scope": scope})
			if toolIsError(t, resp) {
				t.Fatal(resp)
			}
		}
		resp := keyedCall(t, s, 2, key, "config.tune", map[string]any{"key": wslockremote.SyncExcludesConfigKey, "value": `["../bad"]`, "scope": scope})
		if !toolIsError(t, resp) {
			t.Fatal("accepted invalid pattern", resp)
		}
	}
	resp := keyedCall(t, s, 3, key, "config.tune", map[string]any{"key": wslockremote.SyncExcludesConfigKey, "value": `[]`, "scope": "session"})
	if !toolIsError(t, resp) {
		t.Fatal("accepted session scope", resp)
	}
	catalog, err := DashboardConfigCatalog("wsflow")
	if err != nil {
		t.Fatal(err)
	}
	op := wsconfigservice.Operation{Action: "set", Key: wslockremote.SyncExcludesConfigKey, Value: `["**/cache/"]`}
	for _, scope := range []wsconfig.Scope{wsconfig.ScopeGlobal, wsconfig.ScopeRepo, wsconfig.ScopeProject} {
		if _, err := catalog.Validate(scope, op); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := catalog.Validate(wsconfig.ScopeSession, op); err == nil {
		t.Fatal("accepted session scope")
	}
}
