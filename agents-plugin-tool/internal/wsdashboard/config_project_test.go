package wsdashboard

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// Populate the same in-memory workspace inventory used by settings targets,
// without a listener, background scanner, or synthetic production fallback.
func settingsTestWorkspace(t *testing.T, d *Daemon) string {
	t.Helper()
	if d.index == nil {
		d.index = NewIndex(IndexOptions{Dir: d.dir})
		d.snapshots = &SnapshotCache{}
		d.workspaces = openWorkspaceStore(filepath.Join(d.dir, "workspaces.json"))
	}
	root := t.TempDir()
	if _, err := d.workspaces.add(root, false); err != nil {
		t.Fatal(err)
	}
	return root
}

func settingsProjectSelection(root string) configSelection {
	return configSelection{Scope: wsconfig.ScopeProject, Target: settingsID("workspace", root)}
}

func settingsProjectSnapshot(t *testing.T, d *Daemon, root string) configSnapshot {
	t.Helper()
	got := settingsRequest(t, d, http.MethodGet, "/api/config/snapshot?scope=project&target="+settingsID("workspace", root), "", "")
	if got.Code != 200 {
		t.Fatalf("snapshot = %d %s", got.Code, got.Body)
	}
	var view configSnapshot
	if err := json.Unmarshal(got.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	return view
}

func TestSettingsProjectWorkspaceIsolation(t *testing.T) {
	d := authFixture(t)
	d.config = settingsTestBackend(t)
	roots := []string{settingsTestWorkspace(t, d), settingsTestWorkspace(t, d)}
	paths := map[string]bool{}
	for i, root := range roots {
		body, _ := json.Marshal(map[string]any{"scope": "project", "target": settingsID("workspace", root), "key": "preference.clone", "value": []string{"clone-a", "clone-b"}[i]})
		got := settingsRequest(t, d, http.MethodPost, "/api/config/set", string(body), transferOwnOrigin)
		if got.Code != 200 {
			t.Fatalf("set = %d %s", got.Code, got.Body)
		}
	}
	for i, root := range roots {
		view := settingsProjectSnapshot(t, d, root)
		opts := d.config.Options
		opts.ProjectRoot = root
		wantPath := mustProjectConfigPath(t, opts)
		if view.Path == nil || *view.Path != wantPath || paths[wantPath] {
			t.Fatalf("clone path = %v, duplicate=%v, want %s", view.Path, paths[wantPath], wantPath)
		}
		paths[wantPath] = true
		found := false
		for _, e := range view.Entries {
			if e.Key == "preference.clone" {
				found = e.Value == []string{"clone-a", "clone-b"}[i] && e.SourceScope == wsconfig.ScopeProject
			}
		}
		if !found {
			t.Fatalf("clone %d did not resolve its own value: %+v", i, view.Entries)
		}
		// Context-only selection anchors both paths; a target alone does not
		// start reading the target checkout's committed repo configuration.
		resolved, failure := d.resolveConfig(settingsProjectSelection(root))
		if failure.status != 0 || resolved.opts.ProjectRoot != root || resolved.opts.RepoRoot != "" {
			t.Fatalf("target options = %+v, %+v", resolved.opts, failure)
		}
		resolved, failure = d.resolveConfig(configSelection{Scope: wsconfig.ScopeProject, Context: configContext{Worktree: settingsID("worktree", root)}})
		if failure.status != 0 || resolved.path == nil || *resolved.path != wantPath || resolved.opts.ProjectRoot != root || resolved.opts.RepoRoot != root {
			t.Fatalf("context options = %+v, %+v", resolved, failure)
		}
	}
	// Even a backend constructed with a root cannot leak that root into a
	// request whose selection names no context.
	d.config.Options.ProjectRoot, d.config.Options.RepoRoot = roots[0], roots[0]
	resolved, failure := d.resolveConfig(configSelection{Scope: wsconfig.ScopeGlobal})
	if failure.status != 0 || resolved.opts.ProjectRoot != "" || resolved.opts.RepoRoot != "" {
		t.Fatalf("context-free global options = %+v, %+v", resolved.opts, failure)
	}
}

func TestSettingsProjectClearKeep(t *testing.T) {
	for _, action := range []string{"clear", "keep"} {
		t.Run(action, func(t *testing.T) {
			d := authFixture(t)
			d.config = settingsTestBackend(t)
			root := settingsTestWorkspace(t, d)
			opts := d.config.Options
			opts.ProjectRoot = root
			legacy, err := wsconfig.LegacyPath(opts)
			if err != nil {
				t.Fatal(err)
			}
			const original = `{"schema_version":1,"overrides":{"preference.clone":"copied"},"future":{"retained":true}}`
			if err := os.MkdirAll(filepath.Dir(legacy), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(legacy, []byte(original), 0600); err != nil {
				t.Fatal(err)
			}
			canonicalLegacy, err := filepath.EvalSymlinks(legacy)
			if err != nil {
				t.Fatal(err)
			}
			view := settingsProjectSnapshot(t, d, root)
			if view.LegacyCopy == nil || view.LegacyCopy.Source != canonicalLegacy || view.LegacyCopy.CopiedAt == "" {
				t.Fatalf("missing migration provenance: %+v", view.LegacyCopy)
			}
			global := settingsRequest(t, d, http.MethodGet, "/api/config/snapshot?worktree="+settingsID("worktree", root), "", "")
			if global.Code != 200 || strings.Contains(global.Body.String(), `"legacy_copy"`) {
				t.Fatalf("global provenance = %d %s", global.Code, global.Body)
			}
			var changed []string
			d.config.Changed = func(key string) { changed = append(changed, key) }
			body, _ := json.Marshal(settingsProjectSelection(root))
			got := settingsRequest(t, d, http.MethodPost, "/api/config/project/"+action, string(body), transferOwnOrigin)
			var response struct {
				OK   bool   `json:"ok"`
				Path string `json:"path"`
			}
			if err := json.Unmarshal(got.Body.Bytes(), &response); err != nil || got.Code != 200 || !response.OK || response.Path != *view.Path {
				t.Fatalf("action = %d %s, %v", got.Code, got.Body, err)
			}
			if !slices.Contains(changed, "legacy_copy") || !slices.Contains(changed, "preference.clone") {
				t.Fatalf("missing change notifications: %v", changed)
			}
			if after := settingsProjectSnapshot(t, d, root); after.LegacyCopy != nil {
				t.Fatalf("marker survived %s: %+v", action, after.LegacyCopy)
			}
			raw, err := os.ReadFile(response.Path)
			if err != nil {
				t.Fatal(err)
			}
			var stored map[string]any
			if err := json.Unmarshal(raw, &stored); err != nil {
				t.Fatal(err)
			}
			want := map[string]any{"schema_version": float64(1)}
			if action == "keep" {
				if err := json.Unmarshal([]byte(original), &want); err != nil {
					t.Fatal(err)
				}
			}
			if !reflect.DeepEqual(stored, want) {
				t.Fatalf("%s stored %s", action, raw)
			}
			// A fresh options value still sees the retained clone sentinel.
			cfg, _, err := wsconfig.ReadStoredConfig(opts, wsconfig.ScopeProject)
			if err != nil || cfg.LegacyCopy != nil || (action == "clear" && len(cfg.Overrides) != 0) {
				t.Fatalf("migration returned after %s: %+v %v", action, cfg, err)
			}
			legacyAfter, err := os.ReadFile(legacy)
			if err != nil || string(legacyAfter) != original {
				t.Fatalf("legacy source changed: %s %v", legacyAfter, err)
			}
		})
	}
}

func TestSettingsProjectActionsTrustAndScope(t *testing.T) {
	d := authFixture(t)
	d.config = settingsTestBackend(t)
	root := settingsTestWorkspace(t, d)
	body, _ := json.Marshal(settingsProjectSelection(root))
	for _, action := range []string{"clear", "keep"} {
		path := "/api/config/project/" + action
		for _, origin := range []string{"", "http://evil.example"} {
			got := settingsRequest(t, d, http.MethodPost, path, string(body), origin)
			if got.Code != 403 || !strings.Contains(got.Body.String(), "forbidden") {
				t.Fatalf("%s origin %q = %d %s", action, origin, got.Code, got.Body)
			}
		}
		d.lan = true
		token, err := d.lanToken()
		if err != nil {
			t.Fatal(err)
		}
		r := authRequest(http.MethodPost, path+"?token="+token, string(body))
		r.Host, r.RemoteAddr = "192.0.2.1:43210", "192.0.2.2:12345"
		r.Header.Set("Origin", "http://"+r.Host)
		if got := authServe(d, r); got.Code != 403 || !strings.Contains(got.Body.String(), "forbidden") {
			t.Fatalf("%s LAN = %d %s", action, got.Code, got.Body)
		}
		for _, scope := range []string{"global", "repo", "session", "builtin"} {
			got := settingsRequest(t, d, http.MethodPost, path, `{"scope":"`+scope+`"}`, transferOwnOrigin)
			if got.Code != 409 || !strings.Contains(got.Body.String(), "scope_unsupported") {
				t.Fatalf("%s scope %s = %d %s", action, scope, got.Code, got.Body)
			}
		}
		for _, bad := range []struct {
			body   string
			code   int
			reason string
		}{
			{`{"scope":"project"}`, 404, "target_not_found"},
			{`{"scope":"project","target":"stale"}`, 404, "target_not_found"},
			{`{"scope":"project","extra":1}`, 400, "invalid_request"},
		} {
			got := settingsRequest(t, d, http.MethodPost, path, bad.body, transferOwnOrigin)
			if got.Code != bad.code || !strings.Contains(got.Body.String(), bad.reason) {
				t.Fatalf("%s %s = %d %s", action, bad.body, got.Code, got.Body)
			}
		}
		if got := settingsRequest(t, d, http.MethodGet, path, "", ""); got.Code != 405 {
			t.Fatalf("%s GET = %d %s", action, got.Code, got.Body)
		}
	}
}
