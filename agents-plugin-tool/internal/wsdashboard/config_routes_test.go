package wsdashboard

import (
	"encoding/json"
	"fmt"
	"maps"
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
	"github.com/kang-sw/devenv/internal/wstestutil"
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
		{Key: wsconfig.ItemPrepareMode, Type: "enum", Default: "off", NoRepo: true,
			Enum: []string{"off", "shadow", "warn", "enforce"},
			Normalize: func(value string) (string, error) {
				value = strings.ToLower(strings.TrimSpace(value))
				switch value {
				case "off", "shadow", "warn", "enforce":
					return value, nil
				default:
					return "", wsconfigservice.ErrInvalid
				}
			}},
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

// The route and config service stay real; only the daemon-owned session
// store is replaced so ancestor inheritance and writer errors are deterministic.
type settingsPrepareStore struct {
	own      map[string]map[string]string
	parents  map[string]string
	writeErr error
	writes   int
	changed  []string
}

type settingsPrepareWriter struct {
	store   *settingsPrepareStore
	replyID string
}

func (w settingsPrepareWriter) SetOverride(sessionKey, itemKey, value string) error {
	return w.write(sessionKey, itemKey, value, false)
}

func (w settingsPrepareWriter) DeleteOverride(sessionKey, itemKey string) error {
	return w.write(sessionKey, itemKey, "", true)
}

func (w settingsPrepareWriter) write(sessionKey, itemKey, value string, reset bool) error {
	if sessionKey != "prepare-test-key-"+w.replyID || itemKey != wsconfig.ItemPrepareMode {
		return fmt.Errorf("unexpected session write target")
	}
	w.store.writes++
	if w.store.writeErr != nil {
		return w.store.writeErr
	}
	if reset {
		delete(w.store.own[w.replyID], itemKey)
	} else {
		if w.store.own[w.replyID] == nil {
			w.store.own[w.replyID] = make(map[string]string)
		}
		w.store.own[w.replyID][itemKey] = value
	}
	return nil
}

func settingsPrepareFixture(t *testing.T, git bool) (*pageFixture, *settingsPrepareStore, string) {
	t.Helper()
	backend := settingsTestBackend(t)
	store := &settingsPrepareStore{own: make(map[string]map[string]string), parents: make(map[string]string)}
	backend.Session = func(reg Registration) (wsconfigservice.SessionLayer, wsconfig.SessionWriter, string, bool) {
		effective := make(map[string]string)
		maps.Copy(effective, store.own[store.parents[reg.ReplyID]])
		maps.Copy(effective, store.own[reg.ReplyID])
		return wsconfigservice.SessionLayer{Effective: effective, Own: maps.Clone(store.own[reg.ReplyID])},
			settingsPrepareWriter{store: store, replyID: reg.ReplyID}, "prepare-test-key-" + reg.ReplyID, true
	}
	backend.Changed = func(key string) { store.changed = append(store.changed, key) }
	f := startPageFixture(t, withWorkspaces(t), func(o *DaemonOptions) {
		o.Config = backend
		if git {
			o.Worktrees = gitWorktreeSource{}
		}
	})
	root := mkDir(t, filepath.Join(f.project, "stored"))
	if git {
		_, root = worktreeRepo(t)
	}
	if _, err := f.d.workspaces.add(root, git); err != nil {
		t.Fatal(err)
	}
	f.addSession(t, "preparesession", mkDir(t, filepath.Join(root, "nested", "dir")), "selected")
	f.addSession(t, "prepareancestor", root, "ancestor")
	f.addSession(t, "preparepeer", root, "peer")
	if git {
		// Production registrations carry the common directory even when the
		// session starts below the worktree root. The rail never probes parents.
		for _, id := range []string{"preparesession", "prepareancestor", "preparepeer"} {
			reg, err := ReadRegistration(f.dir, id)
			if err != nil {
				t.Fatal(err)
			}
			reg.GitCommonDir = filepath.Join(root, ".git")
			if err := WriteRegistration(f.dir, reg); err != nil {
				t.Fatal(err)
			}
		}
		f.d.Index().Refresh()
		// The production worktree lister reads only while a viewer is present.
		t.Cleanup(f.d.rail.watch())
	}
	worktree := settingsID("worktree", root)
	wstestutil.Wait(t, "selected session bound to its containing workspace", func() (bool, string) {
		_, _, sessions := f.d.settingsTargets()
		return sessions["preparesession"] == worktree, fmt.Sprintf("bound=%q, want=%q", sessions["preparesession"], worktree)
	})
	_, worktrees, sessions := f.d.settingsTargets()
	if _, ok := worktrees[settingsID("worktree", f.project)]; !ok {
		t.Fatal("fixture must include another valid worktree to test exact membership")
	}
	if target, ok := worktrees[worktree]; !ok || target.repo != git || sessions["preparesession"] != worktree {
		t.Fatalf("session gear membership = %+v, %q; want root %q, repo=%v", target, sessions["preparesession"], root, git)
	}
	return f, store, root
}

func settingsPrepareQuery(target, worktree, session string) string {
	return "/api/config/snapshot?" + url.Values{
		"scope": {"session"}, "target": {target}, "worktree": {worktree}, "session": {session},
	}.Encode()
}

func settingsPreparePayload(t *testing.T, target, worktree, session string, extra map[string]any) string {
	t.Helper()
	body := map[string]any{
		"scope": "session", "target": target, "key": "prepare.mode",
		"context": map[string]string{"session": session, "worktree": worktree},
	}
	maps.Copy(body, extra)
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func settingsPrepareEntry(t *testing.T, raw json.RawMessage, value string, scope wsconfig.Scope, inherited bool) {
	t.Helper()
	var entry wsconfigservice.Entry
	if err := json.Unmarshal(raw, &entry); err != nil {
		t.Fatal(err)
	}
	if entry.Key != "prepare.mode" || entry.Value != value || entry.SourceScope != scope || entry.SourceInherited != inherited || !entry.Editable || entry.Conditional {
		t.Fatalf("prepare entry = %+v, want %s from %s, inherited=%v", entry, value, scope, inherited)
	}
	if entry.Default != "off" || !reflect.DeepEqual(entry.Enum, []string{"off", "shadow", "warn", "enforce"}) {
		t.Fatalf("prepare default/choices = %v/%v", entry.Default, entry.Enum)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	if flag, present := fields["source_inherited"]; present != inherited || (present && string(flag) != "true") {
		t.Fatalf("source_inherited = %s (present=%v), want true only when inherited", flag, present)
	}
	foundSession := false
	for _, layer := range entry.Layers {
		if layer.Scope == wsconfig.ScopeSession {
			foundSession = true
			if !layer.Evaluated || layer.Present == nil || *layer.Present != (scope == wsconfig.ScopeSession) || layer.Inherited != inherited {
				t.Fatalf("session layer = %+v", layer)
			}
			if scope == wsconfig.ScopeSession {
				if layer.Value != value || (!inherited && layer.Selected != value) || (inherited && layer.Selected != nil) {
					t.Fatalf("own/inherited session selection = %+v", layer)
				}
			} else if layer.Selected != nil {
				t.Fatalf("reset left a selected session override: %+v", layer)
			}
		}
	}
	if !foundSession {
		t.Fatal("prepare entry omitted the session layer")
	}
}

func settingsPrepareSnapshot(t *testing.T, d *Daemon, target, worktree, value string, scope wsconfig.Scope, inherited bool) {
	t.Helper()
	got := settingsRequest(t, d, http.MethodGet, settingsPrepareQuery(target, worktree, target), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("prepare snapshot = %d %s", got.Code, got.Body)
	}
	var view struct {
		Entries []json.RawMessage `json:"entries"`
	}
	if err := json.Unmarshal(got.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, raw := range view.Entries {
		var key struct {
			Key string `json:"key"`
		}
		if err := json.Unmarshal(raw, &key); err != nil {
			t.Fatal(err)
		}
		if key.Key == "prepare.mode" {
			found++
			settingsPrepareEntry(t, raw, value, scope, inherited)
		}
	}
	if found != 1 {
		t.Fatalf("snapshot has %d prepare.mode entries, want 1", found)
	}
}

func settingsPrepareMutation(t *testing.T, d *Daemon, action, body, value string, scope wsconfig.Scope, inherited bool) {
	t.Helper()
	got := settingsRequest(t, d, http.MethodPost, "/api/config/"+action, body, "http://127.0.0.1:43210")
	if got.Code != http.StatusOK {
		t.Fatalf("prepare %s = %d %s", action, got.Code, got.Body)
	}
	var result struct {
		Entry    json.RawMessage   `json:"entry"`
		Affected []json.RawMessage `json:"affected_entries"`
		Warnings []configWarning   `json:"warnings"`
	}
	if err := json.Unmarshal(got.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	settingsPrepareEntry(t, result.Entry, value, scope, inherited)
	if len(result.Affected) != 1 || result.Warnings == nil || len(result.Warnings) != 0 {
		t.Fatalf("prepare %s affected/warnings = %s/%+v", action, result.Affected, result.Warnings)
	}
	settingsPrepareEntry(t, result.Affected[0], value, scope, inherited)
}

func TestSettingsSessionPrepareRoutes(t *testing.T) {
	for _, git := range []bool{true, false} {
		t.Run(map[bool]string{true: "git", false: "plain-folder"}[git], func(t *testing.T) {
			f, store, root := settingsPrepareFixture(t, git)
			worktree := settingsID("worktree", root)
			settingsPrepareSnapshot(t, f.d, "preparesession", worktree, "off", wsconfig.ScopeBuiltin, false)
			opts := f.d.config.Options
			opts.ProjectRoot, opts.RepoRoot = root, root
			resolver := wsconfig.NewResolver(opts, nil, nil, nil)
			for scope, value := range map[wsconfig.Scope]string{wsconfig.ScopeGlobal: "shadow", wsconfig.ScopeProject: "warn"} {
				if err := resolver.Set("prepare.mode", value, wsconfig.SetOptions{ExplicitScope: scope}); err != nil {
					t.Fatal(err)
				}
			}
			settingsPrepareSnapshot(t, f.d, "preparesession", worktree, "warn", wsconfig.ScopeProject, false)
			store.own["preparesession"] = map[string]string{"preference.keep": "selected"}
			store.own["preparepeer"] = map[string]string{"prepare.mode": "shadow"}
			for _, mode := range []string{"off", "shadow", "warn", "enforce"} {
				body := settingsPreparePayload(t, "preparesession", worktree, "preparesession", map[string]any{"value": mode})
				settingsPrepareMutation(t, f.d, "set", body, mode, wsconfig.ScopeSession, false)
				settingsPrepareSnapshot(t, f.d, "preparesession", worktree, mode, wsconfig.ScopeSession, false)
				settingsPrepareSnapshot(t, f.d, "preparepeer", worktree, "shadow", wsconfig.ScopeSession, false)
			}
			reset := settingsPreparePayload(t, "preparesession", worktree, "preparesession", nil)
			settingsPrepareMutation(t, f.d, "reset", reset, "warn", wsconfig.ScopeProject, false)
			settingsPrepareSnapshot(t, f.d, "preparesession", worktree, "warn", wsconfig.ScopeProject, false)

			store.parents["preparesession"] = "prepareancestor"
			store.own["prepareancestor"] = map[string]string{"prepare.mode": "enforce"}
			settingsPrepareSnapshot(t, f.d, "preparesession", worktree, "enforce", wsconfig.ScopeSession, true)
			body := settingsPreparePayload(t, "preparesession", worktree, "preparesession", map[string]any{"value": "off"})
			settingsPrepareMutation(t, f.d, "set", body, "off", wsconfig.ScopeSession, false)
			settingsPrepareMutation(t, f.d, "reset", reset, "enforce", wsconfig.ScopeSession, true)
			settingsPrepareSnapshot(t, f.d, "preparesession", worktree, "enforce", wsconfig.ScopeSession, true)
			settingsPrepareSnapshot(t, f.d, "prepareancestor", worktree, "enforce", wsconfig.ScopeSession, false)
			settingsPrepareSnapshot(t, f.d, "preparepeer", worktree, "shadow", wsconfig.ScopeSession, false)
			if !reflect.DeepEqual(store.own["preparesession"], map[string]string{"preference.keep": "selected"}) || store.writes != 7 || len(store.changed) != 7 {
				t.Fatalf("reset/writes/notifications = %+v/%d/%v", store.own, store.writes, store.changed)
			}
			for _, key := range store.changed {
				if key != "prepare.mode" {
					t.Fatalf("changed wrong key %q", key)
				}
			}
			for scope, value := range map[wsconfig.Scope]string{wsconfig.ScopeGlobal: "shadow", wsconfig.ScopeProject: "warn"} {
				stored, _, err := wsconfig.ReadStoredConfig(opts, scope)
				if err != nil || stored.Overrides["prepare.mode"] != value {
					t.Fatalf("session writes changed %s: %+v, %v", scope, stored, err)
				}
			}
		})
	}
}

func TestSettingsSessionPrepareRejectedWrites(t *testing.T) {
	for _, git := range []bool{true, false} {
		t.Run(map[bool]string{true: "git", false: "plain-folder"}[git], func(t *testing.T) {
			f, store, root := settingsPrepareFixture(t, git)
			worktree := settingsID("worktree", root)
			store.own["preparesession"] = map[string]string{"prepare.mode": "enforce"}
			store.own["preparepeer"] = map[string]string{"prepare.mode": "shadow"}
			before, err := json.Marshal(store.own)
			if err != nil {
				t.Fatal(err)
			}
			for _, tc := range []struct {
				name, target, worktree, session string
				status                          int
				code                            string
			}{
				{"other-worktree", "preparesession", settingsID("worktree", f.project), "preparesession", 400, "invalid_context"},
				{"unlisted-nested-folder", "preparesession", settingsID("worktree", filepath.Join(root, "nested", "dir")), "preparesession", 400, "invalid_context"},
				{"stale-worktree", "preparesession", "stale", "preparesession", 400, "invalid_context"},
				{"mismatched-session", "preparesession", worktree, "preparepeer", 400, "invalid_context"},
				{"missing-worktree", "preparesession", "", "preparesession", 400, "invalid_context"},
				{"missing-session", "preparesession", worktree, "", 400, "invalid_context"},
				{"expired-target", "expired", worktree, "expired", 404, "target_not_found"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					for _, action := range []string{"snapshot", "set", "reset"} {
						method, path, body := http.MethodGet, settingsPrepareQuery(tc.target, tc.worktree, tc.session), ""
						if action != "snapshot" {
							extra := map[string]any{}
							if action == "set" {
								extra["value"] = "off"
							}
							method, path = http.MethodPost, "/api/config/"+action
							body = settingsPreparePayload(t, tc.target, tc.worktree, tc.session, extra)
						}
						got := settingsRequest(t, f.d, method, path, body, "http://127.0.0.1:43210")
						settingsPrepareError(t, got, tc.status, tc.code)
					}
				})
			}
			for _, tc := range []struct {
				action string
				extra  map[string]any
			}{
				{"set", map[string]any{"value": "invalid"}},
				{"set", map[string]any{"value": false}},
				{"set", map[string]any{"value": nil}},
				{"set", map[string]any{}},
				{"set", map[string]any{"value": "off", "selectors": map[string]string{"harness": "codex"}}},
				{"reset", map[string]any{"value": nil}},
				{"reset", map[string]any{"value": "off"}},
			} {
				body := settingsPreparePayload(t, "preparesession", worktree, "preparesession", tc.extra)
				got := settingsRequest(t, f.d, http.MethodPost, "/api/config/"+tc.action, body, "http://127.0.0.1:43210")
				settingsPrepareError(t, got, 400, "invalid_request")
			}
			for _, action := range []string{"set", "reset"} {
				extra := map[string]any{}
				if action == "set" {
					extra["value"] = "off"
				}
				body := settingsPreparePayload(t, "preparesession", worktree, "preparesession", extra)
				for _, origin := range []string{"", "http://evil.example"} {
					got := settingsRequest(t, f.d, http.MethodPost, "/api/config/"+action, body, origin)
					settingsPrepareError(t, got, 403, "forbidden")
				}
			}
			if store.writes != 0 || len(store.changed) != 0 {
				t.Fatalf("refused requests reached writer/Changed: %d/%v", store.writes, store.changed)
			}
			store.writeErr = fmt.Errorf("injected session store failure")
			for _, action := range []string{"set", "reset"} {
				extra := map[string]any{}
				if action == "set" {
					extra["value"] = "off"
				}
				body := settingsPreparePayload(t, "preparesession", worktree, "preparesession", extra)
				got := settingsRequest(t, f.d, http.MethodPost, "/api/config/"+action, body, "http://127.0.0.1:43210")
				settingsPrepareError(t, got, 500, "config_error")
				settingsPrepareSnapshot(t, f.d, "preparesession", worktree, "enforce", wsconfig.ScopeSession, false)
			}
			after, err := json.Marshal(store.own)
			if err != nil {
				t.Fatal(err)
			}
			if string(after) != string(before) || store.writes != 2 || len(store.changed) != 0 {
				t.Fatalf("failed writes changed state/notifications: %s -> %s, writes=%d, Changed=%v", before, after, store.writes, store.changed)
			}
		})
	}
}

func settingsPrepareError(t *testing.T, got *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	var result struct {
		Error configWarning `json:"error"`
	}
	if err := json.Unmarshal(got.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if got.Code != status || result.Error.Code != code || result.Error.Message == "" {
		t.Fatalf("prepare request = %d %s, want %d %s with readable message", got.Code, got.Body, status, code)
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
