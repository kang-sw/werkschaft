package wsdashboard

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
)

func TestSettingsTierRoutingWorkspaceOptions(t *testing.T) {
	d := authFixture(t)
	d.config = settingsTestBackend(t)
	roots := []string{settingsTestWorkspace(t, d), settingsTestWorkspace(t, d)}
	d.config.TierRouting = func(opts wsconfig.Options, scope wsconfig.Scope, draft json.RawMessage, _ wsconfig.TierContext) (any, error) {
		if opts.ProjectRoot == "" || opts.RepoRoot != "" || scope != wsconfig.ScopeProject {
			t.Fatalf("wrong resolved tier options: %+v %s", opts, scope)
		}
		stored, err := wsconfig.LoadTierRoutingStored(opts, scope)
		if err != nil {
			return nil, err
		}
		path, err := wsconfig.Path(opts)
		return map[string]any{"path": path, "routing": stored.Routing, "preview": draft != nil}, err
	}
	for i, root := range roots {
		opts := d.config.Options
		opts.ProjectRoot = root
		stored, err := wsconfig.LoadTierRoutingStored(opts, wsconfig.ScopeProject)
		if err != nil {
			t.Fatal(err)
		}
		value := fmt.Sprintf(`{"nodes":{"clone%d":{"*":"codex.*"}}}`, i)
		body := fmt.Sprintf(`{"scope":"project","target":%q,"key":"agent.tier_routing","value":%s,"revision":%q}`, settingsID("workspace", root), value, stored.Revision)
		if got := settingsRequest(t, d, http.MethodPost, "/api/config/set", body, transferOwnOrigin); got.Code != 200 {
			t.Fatalf("project graph save = %d %s", got.Code, got.Body)
		}
	}
	for i, root := range roots {
		get := settingsRequest(t, d, http.MethodGet, "/api/config/tier-routing?scope=project&target="+settingsID("workspace", root), "", "")
		body := fmt.Sprintf(`{"scope":"project","target":%q,"value":null}`, settingsID("workspace", root))
		preview := settingsRequest(t, d, http.MethodPost, "/api/config/tier-routing/preview", body, transferOwnOrigin)
		for _, got := range []struct {
			code int
			body string
		}{{get.Code, get.Body.String()}, {preview.Code, preview.Body.String()}} {
			if got.code != 200 || !strings.Contains(got.body, fmt.Sprintf("clone%d", i)) || strings.Contains(got.body, fmt.Sprintf("clone%d", 1-i)) || !strings.Contains(got.body, `"path":`) {
				t.Fatalf("clone graph = %d %s", got.code, got.body)
			}
		}
	}
	for _, scope := range []string{"repo", "session"} {
		got := settingsRequest(t, d, http.MethodGet, "/api/config/tier-routing?scope="+scope, "", "")
		if got.Code != 409 || !strings.Contains(got.Body.String(), "scope_unsupported") {
			t.Fatalf("scope %s = %d %s", scope, got.Code, got.Body)
		}
		got = settingsRequest(t, d, http.MethodPost, "/api/config/tier-routing/preview", `{"scope":"`+scope+`","value":{}}`, transferOwnOrigin)
		if got.Code != 409 || !strings.Contains(got.Body.String(), "scope_unsupported") {
			t.Fatalf("preview scope %s = %d %s", scope, got.Code, got.Body)
		}
	}
	// A backend rejecting a supported scope still uses the shared HTTP shape.
	d.config.TierRouting = func(wsconfig.Options, wsconfig.Scope, json.RawMessage, wsconfig.TierContext) (any, error) {
		return nil, wsconfigservice.ErrScope
	}
	if got := settingsRequest(t, d, http.MethodGet, "/api/config/tier-routing", "", ""); got.Code != 409 || !strings.Contains(got.Body.String(), "scope_unsupported") {
		t.Fatalf("backend scope error = %d %s", got.Code, got.Body)
	}
}

func TestSettingsGlobalBundleChecksSelectedCloneOnly(t *testing.T) {
	d := authFixture(t)
	d.config = settingsTestBackend(t)
	rootA, rootB := settingsTestWorkspace(t, d), settingsTestWorkspace(t, d)
	optsB := d.config.Options
	optsB.ProjectRoot = rootB
	global := `{"bundles":{"budget":{"harness":"codex","model":"fast"}}}`
	project := `{"nodes":{"economy":{},"review":{"*":"budget:*"}}}`
	globalResolver := wsconfig.NewResolver(d.config.Options, nil, nil, nil)
	if err := globalResolver.SetStructured(wsconfig.ItemAgentTierRouting, json.RawMessage(global), wsconfig.ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	projectResolver := wsconfig.NewResolver(optsB, nil, nil, nil)
	if err := projectResolver.SetStructured(wsconfig.ItemAgentTierRouting, json.RawMessage(project), wsconfig.ScopeProject); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"set", "reset", "rename"} {
		for _, root := range []string{rootB, rootA, ""} {
			resolver := wsconfig.NewResolver(d.config.Options, nil, nil, nil)
			if err := resolver.SetStructured(wsconfig.ItemAgentTierRouting, json.RawMessage(global), wsconfig.ScopeGlobal); err != nil {
				t.Fatal(err)
			}
			stored, err := wsconfig.LoadTierRoutingStored(d.config.Options, wsconfig.ScopeGlobal)
			if err != nil {
				t.Fatal(err)
			}
			body := map[string]any{"scope": "global", "key": wsconfig.ItemAgentTierRouting, "revision": stored.Revision}
			if root != "" {
				body["context"] = configContext{Worktree: settingsID("worktree", root)}
			}
			endpoint := action
			if action == "set" {
				body["value"] = map[string]any{}
			} else if action == "rename" {
				endpoint = "set"
				body["value"] = json.RawMessage(global)
				body["bundle_rename"] = map[string]string{"from": "budget", "to": "economy"}
			}
			raw, _ := json.Marshal(body)
			got := settingsRequest(t, d, http.MethodPost, "/api/config/"+endpoint, string(raw), transferOwnOrigin)
			if root == rootB {
				if got.Code != 400 || (!strings.Contains(got.Body.String(), "still references") && !strings.Contains(got.Body.String(), "shadows")) {
					t.Fatalf("selected referencing clone %s = %d %s", action, got.Code, got.Body)
				}
			} else if got.Code != 200 || strings.Contains(got.Body.String(), "project_references_left") {
				t.Fatalf("unrelated clone blocked %s = %d %s", action, got.Code, got.Body)
			}
		}
	}
}
