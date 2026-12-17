package wsdashboard

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
)

func settingsTestBackend(t *testing.T) *ConfigBackend {
	t.Helper()
	tierBadgeRule := func(
		key string,
		parse func(json.RawMessage) (any, error),
		validate func(raw, routingRaw json.RawMessage) error,
	) wsconfigservice.Rule {
		return wsconfigservice.Rule{
			Key: key, Type: "object", Structured: true, GlobalOnly: true, Editable: true,
			NormalizeObject: func(value any, scope wsconfig.Scope) (json.RawMessage, error) {
				if _, ok := value.(map[string]any); !ok {
					return nil, wsconfigservice.ErrInvalid
				}
				if scope != wsconfig.ScopeGlobal {
					return nil, fmt.Errorf("is stored in global scope only")
				}
				raw, err := json.Marshal(value)
				if err != nil {
					return nil, err
				}
				parsed, err := parse(raw)
				if err != nil {
					return nil, err
				}
				return json.Marshal(parsed)
			},
			CheckObject: func(_ wsconfig.Options, _ wsconfig.Scope, raw json.RawMessage, current wsconfig.Config) error {
				return validate(raw, current.StructuredOverrides[wsconfig.ItemAgentTierRouting])
			},
		}
	}
	catalog, err := wsconfigservice.NewCatalog([]wsconfigservice.Rule{
		{Key: "workflow.profile", Default: "direct", Harnesses: []string{"codex", "*"}},
		{Key: "global.test", Default: "a", GlobalOnly: true},
		{Key: "agents.tier", Harnesses: []string{"codex", "default"}},
		{Key: "agent.profile.*", Structured: true, ValidateName: func(string) error { return nil },
			NormalizeObject: func(any, wsconfig.Scope) (json.RawMessage, error) { return nil, wsconfigservice.ErrInvalid }},
		tierBadgeRule(
			wsconfig.ItemAgentTierRoutingBadges,
			func(raw json.RawMessage) (any, error) { return wsconfig.ParseTierRoutingBadges(raw) },
			func(raw, routingRaw json.RawMessage) error {
				_, err := wsconfig.ValidateTierRoutingBadgesForRouting(raw, routingRaw)
				return err
			},
		),
		tierBadgeRule(
			wsconfig.ItemAgentTierRoutingTierBadges,
			func(raw json.RawMessage) (any, error) { return wsconfig.ParseTierRoutingTierBadges(raw) },
			func(raw, routingRaw json.RawMessage) error {
				_, err := wsconfig.ValidateTierRoutingTierBadgesForRouting(raw, routingRaw)
				return err
			},
		),
		{Key: "preference.*"},
		{Key: wsconfig.ItemAgentTierRoutingDynamicClassifier, GlobalOnly: true},
		{Key: wsconfig.ItemCompanionWorkTier, GlobalOnly: true},
		{Key: "dashboard.companion_body_tier", GlobalOnly: true},
		{Key: wsconfig.ItemAgentTierRouting, Type: "object", Structured: true, GlobalOnly: true, Editable: true, ProjectStored: true,
			NormalizeObject: func(value any, _ wsconfig.Scope) (json.RawMessage, error) { return json.Marshal(value) }},
	})
	if err != nil {
		t.Fatal(err)
	}
	return &ConfigBackend{Catalog: catalog, Options: wsconfig.Options{
		CacheHome: filepath.Join(t.TempDir(), "cache"), ConfigHome: filepath.Join(t.TempDir(), "global"),
	}, OrchestrateWarning: func(string) string { return "Harness has not been verified." }}
}

func settingsRequest(t *testing.T, d *Daemon, method, path, body, origin string) *httptest.ResponseRecorder {
	t.Helper()
	r := authRequest(method, path, body)
	r.AddCookie(authCookie(t, d))
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	return authServe(d, r)
}

func TestSettingsRoutesAuthorizationAndWrites(t *testing.T) {
	backend := settingsTestBackend(t)
	d := authFixture(t)
	d.config = backend
	d.lan = true
	token, err := d.lanToken()
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/settings", "/api/config/snapshot"} {
		r := authRequest(http.MethodGet, path+"?token="+url.QueryEscape(token), "")
		r.Host, r.RemoteAddr = "192.0.2.1:43210", "192.0.2.2:12345"
		if got := authServe(d, r); got.Code != 403 {
			t.Errorf("LAN %s = %d %s", path, got.Code, got.Body)
		}
		if got := settingsRequest(t, d, http.MethodGet, path, "", ""); got.Code != 200 {
			t.Errorf("local %s = %d %s", path, got.Code, got.Body)
		}
	}
	tokenPath := filepath.Join(d.dir, LANTokenFileName)
	if err := os.Remove(tokenPath); err != nil {
		t.Fatal(err)
	}
	if got := settingsRequest(t, d, http.MethodGet, "/settings", "", ""); got.Code != 200 {
		t.Fatalf("settings after removing LAN token = %d %s", got.Code, got.Body)
	}
	if _, err := os.Stat(tokenPath); !os.IsNotExist(err) {
		t.Fatalf("settings navigation recreated the LAN token: %v", err)
	}
	for _, dir := range []string{backend.Options.CacheHome, backend.Options.ConfigHome} {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("read touched settings directory %s: %v", dir, err)
		}
	}
	body := `{"scope":"global","key":"workflow.profile","selectors":{"harness":"codex"},"value":"orchestrate"}`
	for _, origin := range []string{"", "http://evil.example"} {
		if got := settingsRequest(t, d, http.MethodPost, "/api/config/set", body, origin); got.Code != 403 {
			t.Errorf("origin %q = %d %s", origin, got.Code, got.Body)
		}
	}
	own := "http://127.0.0.1:43210"
	if got := settingsRequest(t, d, http.MethodPost, "/api/config/set", body, own); got.Code != 200 || !strings.Contains(got.Body.String(), "unverified_harness") {
		t.Fatalf("set = %d %s", got.Code, got.Body)
	}
	for _, tc := range []struct {
		path, body, code string
		status           int
	}{
		{"/api/config/set", `{"scope":"missing","key":"global.test","value":"x"}`, "invalid_request", 400},
		{"/api/config/set", `{"scope":"global","key":"global.test","value":"x","selectors":{"tier":"small"}}`, "invalid_request", 400},
		{"/api/config/set", `{"scope":"global","key":"global.test","value":false}`, "invalid_request", 400},
		{"/api/config/reset", `{"scope":"global","key":"global.test","value":null}`, "invalid_request", 400},
		{"/api/config/set", `{"scope":"builtin","key":"global.test","value":"x"}`, "scope_unsupported", 409},
		{"/api/config/reset", `{"scope":"session","target":"expired","key":"global.test"}`, "target_not_found", 404},
	} {
		if got := settingsRequest(t, d, http.MethodPost, tc.path, tc.body, own); got.Code != tc.status || !strings.Contains(got.Body.String(), tc.code) {
			t.Errorf("%s %s = %d %s", tc.path, tc.body, got.Code, got.Body)
		}
	}
}

func TestSettingsDirectPiSelectorWritesCanonicalize(t *testing.T) {
	backend := settingsTestBackend(t)
	d := authFixture(t)
	d.config = backend
	own := "http://127.0.0.1:43210"
	for _, key := range []string{
		wsconfig.ItemAgentTierRoutingDynamicClassifier,
		wsconfig.ItemCompanionWorkTier,
		"dashboard.companion_body_tier",
	} {
		body := fmt.Sprintf(`{"scope":"global","key":%q,"value":"pi.small"}`, key)
		if got := settingsRequest(t, d, http.MethodPost, "/api/config/set", body, own); got.Code != 200 {
			t.Fatalf("set %s = %d %s", key, got.Code, got.Body)
		}
		stored, _, err := wsconfig.ReadStoredConfig(backend.Options, wsconfig.ScopeGlobal)
		if err != nil {
			t.Fatal(err)
		}
		if got := stored.Overrides[key]; got != "pi-rpc.small" {
			t.Fatalf("%s stored = %q, want canonical pi-rpc.small", key, got)
		}
	}
	body := `{"scope":"global","key":"global.test","value":"pi.small"}`
	if got := settingsRequest(t, d, http.MethodPost, "/api/config/set", body, own); got.Code != 200 {
		t.Fatalf("set non-selector = %d %s", got.Code, got.Body)
	}
	stored, _, err := wsconfig.ReadStoredConfig(backend.Options, wsconfig.ScopeGlobal)
	if err != nil {
		t.Fatal(err)
	}
	if got := stored.Overrides["global.test"]; got != "pi.small" {
		t.Fatalf("non-selector stored = %q, want raw pi.small", got)
	}
}

func TestSettingsSnapshotContextAndRedaction(t *testing.T) {
	backend := settingsTestBackend(t)
	backend.Session = func(reg Registration) (wsconfigservice.SessionLayer, wsconfig.SessionWriter, string, bool) {
		return wsconfigservice.SessionLayer{Effective: map[string]string{"workflow.profile.all": "session-" + reg.ReplyID}}, nil, "never-return-this-session-key", true
	}
	fixture := startPageFixture(t, func(o *DaemonOptions) { o.Config = backend })
	d := fixture.d
	repoOpts := backend.Options
	repoOpts.RepoRoot = fixture.project
	repo, _ := wsconfig.RepoPath(repoOpts)
	if err := os.MkdirAll(filepath.Dir(repo), 0o700); err != nil {
		t.Fatal(err)
	}
	raw := `{"overrides":{"workflow.profile.codex":"repo-specific","workflow.profile.all":"repo-all"},"structured_overrides":{"agent.profile.test":{"backend":"codex","nested":{"Api_Key":{"values":["secret-nested"]}},"mcp_servers":{"run":{"type":"stdio","command":"/private/bin/node --secret","args":["--api-key=secret-123"],"url":"https://user:secret@example.com/mcp?token=abc","env":{"OTHER":"secret-env"},"headers":{"Authorization":"secret-header"},"extra":{"unknown":["secret-other"]}},"quoted":{"command":"\"node --password secret-quoted\""}}}}}`
	if err := os.WriteFile(repo, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	global, err := wsconfig.GlobalPath(backend.Options)
	if err != nil {
		t.Fatal(err)
	}
	resolver := wsconfig.NewResolver(backend.Options, nil, nil, nil)
	if err := resolver.Set("workflow.profile.all", "global-all", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	worktree, workspace := settingsID("worktree", fixture.project), settingsID("workspace", fixture.project)
	for _, tc := range []struct {
		query, value string
		source       wsconfig.Scope
		conditional  bool
		path         string
	}{
		{"", "global-all", wsconfig.ScopeGlobal, true, global},
		{"?scope=repo&target=" + worktree + "&worktree=" + worktree, "repo-specific", wsconfig.ScopeRepo, true, repo},
		{"?scope=builtin&worktree=" + worktree, "repo-specific", wsconfig.ScopeRepo, true, ""},
		{"?scope=builtin&worktree=" + worktree + "&session=livesession", "repo-specific", wsconfig.ScopeRepo, false, ""},
		{"?scope=session&target=boardsession&worktree=" + worktree + "&session=boardsession", "repo-specific", wsconfig.ScopeRepo, false, ""},
		{"?scope=project&target=" + workspace, "global-all", wsconfig.ScopeGlobal, true, mustProjectConfigPath(t, repoOpts)},
	} {
		result := settingsRequest(t, d, http.MethodGet, "/api/config/snapshot"+tc.query, "", "")
		if result.Code != 200 {
			t.Fatalf("%s = %d %s", tc.query, result.Code, result.Body)
		}
		for _, secret := range []string{"secret-nested", "secret-123", "example.com", "secret-env", "secret-header", "secret-other", "secret-quoted", "/private/bin", "never-return-this-session-key"} {
			if strings.Contains(result.Body.String(), secret) {
				t.Fatalf("%s exposed %q", tc.query, secret)
			}
		}
		var view configSnapshot
		if err := json.Unmarshal(result.Body.Bytes(), &view); err != nil {
			t.Fatal(err)
		}
		if (view.Path == nil && tc.path != "") || (view.Path != nil && *view.Path != tc.path) {
			t.Errorf("%s returned wrong scope path: %v", tc.query, view.Path)
		}
		for _, e := range view.Entries {
			if e.Key == "workflow.profile" && e.Selectors["harness"] == "codex" && (e.Value != tc.value || e.SourceScope != tc.source || e.Conditional != tc.conditional) {
				t.Errorf("%s %#v", tc.query, e)
			}
			for _, layer := range e.Layers {
				if !layer.Evaluated && (layer.Present != nil || layer.Value != nil) {
					t.Errorf("unevaluated layer has a value: %#v", layer)
				}
			}
		}
		if strings.Contains(tc.query, "worktree=") && (!strings.Contains(result.Body.String(), `"command":"node"`) || !strings.Contains(result.Body.String(), `"args":["[redacted]"]`) || !strings.Contains(result.Body.String(), `"type":"stdio"`)) {
			t.Errorf("missing profile structure in %s", tc.query)
		}
	}
	for _, query := range []string{"?scope=builtin&session=livesession", "?scope=builtin&worktree=stale", "?scope=session&target=boardsession&worktree=" + worktree + "&session=livesession"} {
		result := settingsRequest(t, d, http.MethodGet, "/api/config/snapshot"+query, "", "")
		if result.Code != 400 || !strings.Contains(result.Body.String(), "invalid_context") {
			t.Errorf("%s = %d %s", query, result.Code, result.Body)
		}
	}
	if got := settingsRequest(t, d, http.MethodPost, "/api/config/set", `{"scope":"global","key":"agent.profile.test","value":{"mcp_servers":{"args":["--api-key=secret-123"]}}}`, "http://127.0.0.1:43210"); got.Code != 400 || strings.Contains(got.Body.String(), "secret-123") {
		t.Errorf("invalid profile = %d %s", got.Code, got.Body)
	}
}

func mustProjectConfigPath(t *testing.T, opts wsconfig.Options) string {
	t.Helper()
	path, err := wsconfig.Path(opts)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSettingsTierResetTargetsOnlyTheSelectedHarnessAndTier(t *testing.T) {
	d := authFixture(t)
	d.config = settingsTestBackend(t)
	own := "http://127.0.0.1:43210"
	for _, leaf := range []struct{ tier, harness, model string }{
		{"small", "codex", "target"}, {"small", "default", "same-tier"}, {"medium", "codex", "same-harness"},
	} {
		body, err := json.Marshal(map[string]any{"scope": "global", "key": "agents.tier",
			"selectors": map[string]string{"tier": leaf.tier, "harness": leaf.harness},
			"value":     map[string]string{"backend": "codex", "model": leaf.model},
		})
		if err != nil {
			t.Fatal(err)
		}
		if got := settingsRequest(t, d, http.MethodPost, "/api/config/set", string(body), own); got.Code != 200 {
			t.Fatalf("set tier = %d %s", got.Code, got.Body)
		}
	}
	body := `{"scope":"global","key":"agents.tier","selectors":{"tier":"small","harness":"codex"}}`
	if got := settingsRequest(t, d, http.MethodPost, "/api/config/reset", body, own); got.Code != 200 {
		t.Fatalf("reset tier = %d %s", got.Code, got.Body)
	}
	files, err := wsconfig.FileLayers(d.config.Options)
	if err != nil {
		t.Fatal(err)
	}
	tiers := files[wsconfig.ScopeGlobal].Agents.ModelAliases
	if _, found := tiers["small"]["codex"]; found || tiers["small"]["default"].Model != "same-tier" || tiers["medium"]["codex"].Model != "same-harness" {
		t.Errorf("reset targeted the wrong leaf: %+v", tiers)
	}
}

func TestSettingsMutationRefreshesCommonAndSpecificBucketSiblings(t *testing.T) {
	d := authFixture(t)
	d.config = settingsTestBackend(t)
	own := "http://127.0.0.1:43210"
	for _, tc := range []struct {
		action, body, wantCommon, wantCodex string
	}{
		{"set", `{"selectors":{"harness":"*"},"value":"common"}`, "common", "common"},
		{"set", `{"selectors":{"harness":"codex"},"value":"specific"}`, "common", "specific"},
		{"reset", `{"selectors":{"harness":"*"}}`, "direct", "specific"},
		{"reset", `{"selectors":{"harness":"codex"}}`, "direct", "direct"},
	} {
		payload := `{"scope":"global","key":"workflow.profile",` + tc.body[1:]
		got := settingsRequest(t, d, http.MethodPost, "/api/config/"+tc.action, payload, own)
		if got.Code != http.StatusOK {
			t.Fatalf("%s %s = %d %s", tc.action, payload, got.Code, got.Body)
		}
		var result configResult
		if err := json.Unmarshal(got.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		values := make(map[string]any)
		for _, entry := range result.Affected {
			values[entry.Selectors["harness"]] = entry.Value
		}
		if len(values) != 2 || values["*"] != tc.wantCommon || values["codex"] != tc.wantCodex {
			t.Errorf("affected %s values = %#v, want %q/%q", tc.action, values, tc.wantCommon, tc.wantCodex)
		}
	}
}

// TestSettingsSessionGearBindsContainingFolder: a live session started in a
// subdirectory of a stored plain-folder workspace sits under that folder in
// the rail; its gear's bound worktree ID is the folder's, and the snapshot
// route accepts it as the session's context.
func TestSettingsSessionGearBindsContainingFolder(t *testing.T) {
	backend := settingsTestBackend(t)
	backend.Session = func(reg Registration) (wsconfigservice.SessionLayer, wsconfig.SessionWriter, string, bool) {
		return wsconfigservice.SessionLayer{}, nil, "", true
	}
	f := startPageFixture(t, withWorkspaces(t), func(o *DaemonOptions) { o.Config = backend })
	stored := t.TempDir()
	sub := mkDir(t, filepath.Join(stored, "nested", "dir"))
	if _, err := f.d.workspaces.add(stored, false); err != nil {
		t.Fatal(err)
	}
	f.addSession(t, "subsession", sub, "sub")
	waitFor(t, "subdirectory session indexed", func() bool { _, ok := f.d.Index().Session("subsession"); return ok })

	want := settingsID("worktree", stored)
	var got string
	found := false
	for _, ws := range f.d.railView(f.d.pages()).Workspaces {
		for _, r := range ws.AllSessions() {
			if r.ReplyID == "subsession" {
				got, found = r.SettingsWorktree(), true
				if ws.Path != stored {
					t.Fatalf("session grouped under %s, want stored folder %s", ws.Path, stored)
				}
			}
		}
	}
	if !found || got != want {
		t.Fatalf("session gear worktree = %q (found %v), want the stored folder's %q", got, found, want)
	}
	if result := settingsRequest(t, f.d, http.MethodGet, "/api/config/snapshot?scope=builtin&worktree="+want+"&session=subsession", "", ""); result.Code != 200 {
		t.Fatalf("gear context = %d %s, want 200", result.Code, result.Body)
	}
	if result := settingsRequest(t, f.d, http.MethodGet, "/api/config/snapshot?scope=session&target=subsession&worktree="+want+"&session=subsession", "", ""); result.Code != 200 {
		t.Fatalf("session scope via gear = %d %s, want 200", result.Code, result.Body)
	}
	stale := settingsID("worktree", sub)
	if result := settingsRequest(t, f.d, http.MethodGet, "/api/config/snapshot?scope=builtin&worktree="+stale+"&session=subsession", "", ""); result.Code != 400 || !strings.Contains(result.Body.String(), "invalid_context") {
		t.Fatalf("unindexed project worktree = %d %s, want 400 invalid_context", result.Code, result.Body)
	}
}

func TestSettingsSnapshotSessionHarnessAndUnconfiguredWerk(t *testing.T) {
	catalog, err := wsconfigservice.NewCatalog([]wsconfigservice.Rule{
		{Key: "agents.tier", Harnesses: []string{"claude", "codex", "agy", "werk", "default"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	backend := &ConfigBackend{
		Catalog: catalog,
		Options: wsconfig.Options{
			CacheHome:  filepath.Join(t.TempDir(), "cache"),
			ConfigHome: filepath.Join(t.TempDir(), "global"),
		},
		Session: func(reg Registration) (wsconfigservice.SessionLayer, wsconfig.SessionWriter, string, bool) {
			return wsconfigservice.SessionLayer{}, nil, "", true
		},
	}
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(backend.Options, "small", "codex", "default-small", "codex"); err != nil {
		t.Fatal(err)
	}
	f := startPageFixture(t, func(o *DaemonOptions) { o.Config = backend })
	worktree := settingsID("worktree", f.project)

	noSess := settingsRequest(t, f.d, http.MethodGet, "/api/config/snapshot", "", "")
	if noSess.Code != 200 {
		t.Fatalf("snapshot without session = %d %s", noSess.Code, noSess.Body)
	}
	if strings.Contains(noSess.Body.String(), `"session_harness"`) {
		t.Errorf("snapshot without session should omit session_harness: %s", noSess.Body)
	}

	withSess := settingsRequest(t, f.d, http.MethodGet, "/api/config/snapshot?scope=builtin&worktree="+worktree+"&session=livesession", "", "")
	if withSess.Code != 200 {
		t.Fatalf("snapshot with session = %d %s", withSess.Code, withSess.Body)
	}
	var view configSnapshot
	if err := json.Unmarshal(withSess.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.SessionHarness != "claude" {
		t.Errorf("SessionHarness = %q, want %q", view.SessionHarness, "claude")
	}

	var sawWerk, sawCodex bool
	for _, e := range view.Entries {
		if e.Key != "agents.tier" || e.Selectors["tier"] != "small" {
			continue
		}
		switch e.Selectors["harness"] {
		case "werk":
			sawWerk = true
			if val, _ := e.Value.(map[string]any); len(val) != 0 {
				t.Errorf("unconfigured werk Value = %#v, want empty object", e.Value)
			}
			if def, _ := e.Default.(map[string]any); len(def) != 0 {
				t.Errorf("unconfigured werk Default = %#v, want empty object", e.Default)
			}
			for _, layer := range e.Layers {
				if layer.Scope == wsconfig.ScopeBuiltin {
					if layer.Present == nil || *layer.Present {
						t.Errorf("unconfigured werk builtin layer Present = %v, want false", layer.Present)
					}
				}
			}
		case "codex":
			sawCodex = true
			if val, _ := e.Value.(map[string]any); val["model"] != "default-small" {
				t.Errorf("codex Value = %#v, want default-small fallback", e.Value)
			}
		}
	}
	if !sawWerk || !sawCodex {
		t.Fatalf("missing expected tier entries: sawWerk=%v sawCodex=%v", sawWerk, sawCodex)
	}
}

func TestSettingsProjectScopeWithoutWorkspaceTarget(t *testing.T) {
	backend := settingsTestBackend(t)
	if _, err := wsconfig.SetAgentTierValue(backend.Options, true, "small", "default", wsconfig.AgentTier{Backend: "codex", Model: "global-default"}); err != nil {
		t.Fatal(err)
	}
	d := authFixture(t)
	d.config = backend
	globalSnap := settingsRequest(t, d, http.MethodGet, "/api/config/snapshot", "", "")
	if globalSnap.Code != http.StatusOK {
		t.Fatalf("global snapshot = %d %s", globalSnap.Code, globalSnap.Body)
	}
	var view configSnapshot
	if err := json.Unmarshal(globalSnap.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	var sawGlobal bool
	for _, e := range view.Entries {
		if e.Key != "agents.tier" || e.Selectors["tier"] != "small" || e.Selectors["harness"] != "default" {
			continue
		}
		for _, layer := range e.Layers {
			if layer.Scope == wsconfig.ScopeGlobal && layer.Selected != nil {
				sawGlobal = true
			}
			if layer.Scope == wsconfig.ScopeProject && layer.Selected != nil {
				t.Fatalf("context-free Global snapshot has a project value: %+v", layer)
			}
		}
	}
	if !sawGlobal {
		t.Fatal("Global snapshot lost the global override")
	}
	for _, target := range []string{"", "missing-workspace"} {
		got := settingsRequest(t, d, http.MethodGet, "/api/config/snapshot?scope=project&target="+target, "", "")
		if got.Code != 404 || !strings.Contains(got.Body.String(), "target_not_found") {
			t.Fatalf("project target %q = %d %s", target, got.Code, got.Body)
		}
	}
	body := `{"scope":"project","key":"agents.tier","selectors":{"tier":"small","harness":"default"}}`
	got := settingsRequest(t, d, http.MethodPost, "/api/config/reset", body, transferOwnOrigin)
	if got.Code != 404 || !strings.Contains(got.Body.String(), "target_not_found") {
		t.Fatalf("unanchored reset = %d %s", got.Code, got.Body)
	}
	files, err := wsconfig.FileLayers(backend.Options)
	if err != nil || files[wsconfig.ScopeGlobal].Agents.ModelAliases["small"]["default"].Model != "global-default" {
		t.Fatalf("refusal changed global config: %+v %v", files, err)
	}
}

func TestSettingsTierRoutingTierBadgesDirectWriteResetAndInvalidation(t *testing.T) {
	d := authFixture(t)
	d.config = settingsTestBackend(t)
	opts := d.config.Options
	root := settingsTestWorkspace(t, d)
	resolver := wsconfig.NewResolver(opts, nil, nil, nil)
	routing := json.RawMessage(`{"bundles":{"multi":{"slots":{"small":{"harness":"codex","model":"m"},"medium":{"harness":"claude","model":"m"},"large":{"harness":"agy","model":"m"}}},"legacy":{"harness":"codex","model":"m"}}}`)
	if err := resolver.SetStructured(wsconfig.ItemAgentTierRouting, routing, wsconfig.ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	load := func() wsconfig.Config {
		t.Helper()
		cfg, _, err := wsconfig.ReadStoredConfig(opts, wsconfig.ScopeGlobal)
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	send := func(action, body string, want int) string {
		t.Helper()
		got := settingsRequest(t, d, http.MethodPost, "/api/config/"+action, body, "http://127.0.0.1:43210")
		if got.Code != want {
			t.Fatalf("%s %s = %d %s want %d", action, body, got.Code, got.Body.String(), want)
		}
		return got.Body.String()
	}
	primeCache := func() {
		d.tierBadges.mu.Lock()
		d.tierBadges.badges = badgeTestMap()
		d.tierBadges.next = testNow.Add(time.Hour)
		d.tierBadges.mu.Unlock()
	}
	assertInvalidated := func(label string) {
		t.Helper()
		d.tierBadges.mu.Lock()
		defer d.tierBadges.mu.Unlock()
		if d.tierBadges.badges != nil || !d.tierBadges.next.IsZero() {
			t.Fatalf("%s did not invalidate tier badge cache", label)
		}
	}

	staleRev := wsconfig.TierRoutingRevision(load())
	primeCache()
	send("set", `{"scope":"global","key":"agent.tier_routing_tier_badges","value":{"multi":{"small":{"mode":"harness"},"medium":{"mode":"custom","color":"#aB09Ff"},"large":{"mode":"inherit"}}}}`, 200)
	assertInvalidated("direct set")
	want := wsconfig.TierRoutingTierBadges{
		"multi": {
			"small":  {Mode: "harness"},
			"medium": {Mode: "custom", Color: "#aB09Ff"},
		},
	}
	cfg := load()
	if got := wsconfig.ReadTierRoutingTierBadges(cfg.StructuredOverrides[wsconfig.ItemAgentTierRoutingTierBadges]); !reflect.DeepEqual(got, want) {
		t.Fatalf("stored tier badges=%+v want=%+v", got, want)
	}
	currentRev := wsconfig.TierRoutingRevision(cfg)
	if currentRev == staleRev {
		t.Fatal("tier-badge write did not advance graph revision")
	}

	// Conditional revision fence and validation refusals keep stored state unchanged.
	send("set", `{"scope":"global","key":"agent.tier_routing_tier_badges","value":{},"revision":"`+staleRev+`"}`, 409)
	send("reset", `{"scope":"global","key":"agent.tier_routing_tier_badges","revision":"`+staleRev+`"}`, 409)
	for _, badValue := range []string{
		`[]`,
		`{"legacy":{"small":{"mode":"harness"}}}`,
		`{"missing":{"small":{"mode":"harness"}}}`,
		`{"multi":{"xlarge":{"mode":"harness"}}}`,
		`{"multi":{"small":{"mode":"custom","text":"AB","color":"#123456"}}}`,
		`{"multi":{"small":{"mode":"harness","text":"AB","color":"#123456"}}}`,
		`{"multi":{"small":{"mode":"custom"}}}`,
	} {
		send("set", `{"scope":"global","key":"agent.tier_routing_tier_badges","value":`+badValue+`}`, 400)
	}
	for _, scope := range []string{"project", "repo", "session"} {
		target := ""
		if scope == "project" {
			target = `,"target":"` + settingsID("workspace", root) + `"`
		}
		for _, action := range []string{"set", "reset"} {
			value := ""
			if action == "set" {
				value = `,"value":{}`
			}
			got := settingsRequest(t, d, http.MethodPost, "/api/config/"+action, `{"scope":"`+scope+`","key":"agent.tier_routing_tier_badges"`+target+value+`}`, "http://127.0.0.1:43210")
			if got.Code == 200 {
				t.Fatalf("accepted %s %s", scope, action)
			}
		}
	}
	if wsconfig.TierRoutingRevision(load()) != currentRev {
		t.Fatal("refused write or reset mutated stored state")
	}

	// Direct reset with current revision removes the key and invalidates cache.
	primeCache()
	send("reset", `{"scope":"global","key":"agent.tier_routing_tier_badges","revision":"`+currentRev+`"}`, 200)
	assertInvalidated("direct reset")
	if load().StructuredOverrides[wsconfig.ItemAgentTierRoutingTierBadges] != nil {
		t.Fatal("reset retained tier badges key")
	}

	// Setting inherit-only / empty normalizes to empty and removes the key, and un-fenced reset succeeds.
	primeCache()
	send("set", `{"scope":"global","key":"agent.tier_routing_tier_badges","value":{"multi":{"small":{"mode":"custom","color":"#112233"}}},"revision":"`+wsconfig.TierRoutingRevision(load())+`"}`, 200)
	assertInvalidated("revision-fenced set")
	primeCache()
	send("set", `{"scope":"global","key":"agent.tier_routing_tier_badges","value":{"multi":{"small":{"mode":"inherit"}}}}`, 200)
	assertInvalidated("inherit-only set")
	if load().StructuredOverrides[wsconfig.ItemAgentTierRoutingTierBadges] != nil {
		t.Fatal("inherit-only set retained tier badges key")
	}
	primeCache()
	send("reset", `{"scope":"global","key":"agent.tier_routing_tier_badges"}`, 200)
	assertInvalidated("unfenced reset")
}
