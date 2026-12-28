package wsdashboard

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
)

// The project scope stores its own whole graph: a save and a reset (the unset
// the editor's "Reset Project Override" commits) address the project file at
// the project file's revision and never touch the global graph.
func TestSettingsTierRoutingProjectScopeSaveAndReset(t *testing.T) {
	catalog, err := wsconfigservice.NewCatalog([]wsconfigservice.Rule{
		{Key: wsconfig.ItemAgentTierRouting, Type: "object", Structured: true, GlobalOnly: true, Editable: true, ProjectStored: true,
			NormalizeObject: func(value any, _ wsconfig.Scope) (json.RawMessage, error) { return json.Marshal(value) }},
	})
	if err != nil {
		t.Fatal(err)
	}
	opts := wsconfig.Options{CacheHome: filepath.Join(t.TempDir(), "cache"), ConfigHome: filepath.Join(t.TempDir(), "global")}
	d := authFixture(t)
	d.config = &ConfigBackend{Catalog: catalog, Options: opts}
	root := settingsTestWorkspace(t, d)
	opts.ProjectRoot = root
	own := "http://127.0.0.1:43210"
	stored := func(scope wsconfig.Scope) wsconfig.TierRoutingStored {
		t.Helper()
		got, err := wsconfig.LoadTierRoutingStored(opts, scope)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	save := func(scope, action, value string, revision string) (int, string) {
		body := `{"scope":"` + scope + `","key":"agent.tier_routing"`
		if scope == "project" {
			body += `,"target":"` + settingsID("workspace", root) + `"`
		}
		if value != "" {
			body += `,"value":` + value
		}
		got := settingsRequest(t, d, http.MethodPost, "/api/config/"+action, body+`,"revision":"`+revision+`"}`, own)
		return got.Code, got.Body.String()
	}
	global := `{"bundles":{"g":{"harness":"codex","model":"m-g"}}}`
	project := `{"nodes":{"caller":{"*":"@caller.*"},"lead":{"*":"@lead.large"}},"bare":{"small":"@caller.medium","medium":"@lead.*","large":"g:*"}}`
	legacy := `{"bundles":{"p":{"harness":"claude","model":"m-p"}},"bare":{"large":"g:*"}}`

	if code, body := save("global", "set", global, stored(wsconfig.ScopeGlobal).Revision); code != 200 {
		t.Fatalf("global save = %d %s", code, body)
	}
	opened := stored(wsconfig.ScopeProject)
	if opened.Stored {
		t.Fatalf("project stores %+v before any save", opened)
	}
	if code, body := save("project", "set", legacy, opened.Revision); code != 400 || !strings.Contains(body, "only be added or changed in Global scope") {
		t.Fatalf("project bundle addition = %d %s", code, body)
	}
	path, err := wsconfig.Path(opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"structured_overrides":{"agent.tier_routing":`+legacy+`}}`), 0600); err != nil {
		t.Fatal(err)
	}
	wsconfig.InvalidatePath(path) // Fixture publishes before opening the stored revision.
	seeded := stored(wsconfig.ScopeProject)
	changed := strings.Replace(legacy, "m-p", "different-model", 1)
	if code, body := save("project", "set", changed, seeded.Revision); code != 400 || !strings.Contains(body, "only be added or changed in Global scope") {
		t.Fatalf("project bundle mutation = %d %s", code, body)
	}
	if code, body := save("project", "set", project, seeded.Revision); code != 200 {
		t.Fatalf("project save = %d %s", code, body)
	}
	got := stored(wsconfig.ScopeProject)
	if !got.Stored || got.Routing.Bare["large"] != "g:*" || got.Routing.Bare["small"] != "@caller.medium" || got.Routing.Bare["medium"] != "@lead.*" || got.Routing.Nodes["caller"]["*"] != "@caller.*" || got.Routing.Nodes["lead"]["*"] != "@lead.large" || len(got.Routing.Bundles) != 0 || got.Revision == opened.Revision {
		t.Fatalf("project store = %+v", got)
	}
	if g := stored(wsconfig.ScopeGlobal); len(g.Routing.Bundles) != 1 || g.Routing.Bundles["g"].Model != "m-g" || len(g.Routing.Bare) != 0 {
		t.Fatalf("a project save changed the global graph: %+v", g)
	}
	// A project-scope save at the global file's revision is a stale save.
	if code, body := save("project", "set", project, stored(wsconfig.ScopeGlobal).Revision); code != 409 || !strings.Contains(body, "stale_revision") {
		t.Fatalf("project save at another file's revision = %d %s", code, body)
	}
	if code, body := save("project", "reset", "", opened.Revision); code != 409 || !strings.Contains(body, "stale_revision") {
		t.Fatalf("stale project reset = %d %s", code, body)
	}
	if !stored(wsconfig.ScopeProject).Stored {
		t.Fatal("a stale reset removed the project value")
	}
	if code, body := save("project", "reset", "", got.Revision); code != 200 {
		t.Fatalf("project reset = %d %s", code, body)
	}
	after := stored(wsconfig.ScopeProject)
	if after.Stored || after.Revision != opened.Revision {
		t.Fatalf("project after reset = %+v, want the empty store's revision %s", after, opened.Revision)
	}
	if g := stored(wsconfig.ScopeGlobal); len(g.Routing.Bundles) != 1 {
		t.Fatalf("a project reset changed the global graph: %+v", g)
	}
	// Resetting an inheriting project is a no-op that still checks the revision.
	if code, body := save("project", "reset", "", after.Revision); code != 200 {
		t.Fatalf("no-op project reset = %d %s", code, body)
	}
	// Session, repo and builtin never store the graph.
	for _, scope := range []string{"repo", "session", "builtin"} {
		if code, _ := save(scope, "set", global, after.Revision); code == 200 {
			t.Errorf("scope %s save accepted", scope)
		}
	}
}

func TestSettingsTierRoutingBundleRenameReferences(t *testing.T) {
	d := authFixture(t)
	d.config = settingsTestBackend(t)
	opts := d.config.Options
	root := settingsTestWorkspace(t, d)
	opts.ProjectRoot = root
	context := `,"context":{"worktree":"` + settingsID("worktree", root) + `"}`
	resolver := wsconfig.NewResolver(opts, nil, nil, nil)
	own := "http://127.0.0.1:43210"
	rename := func(global, project, from, to string) (int, string) {
		t.Helper()
		if err := resolver.SetStructured(wsconfig.ItemAgentTierRouting, json.RawMessage(global), wsconfig.ScopeGlobal); err != nil {
			t.Fatal(err)
		}
		path, err := wsconfig.Path(opts)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(`{"structured_overrides":{"agent.tier_routing":`+project+`}}`), 0600); err != nil {
			t.Fatal(err)
		}
		wsconfig.InvalidatePath(path)
		_, revision, err := wsconfig.LoadTierRoutingRevision(opts)
		if err != nil {
			t.Fatal(err)
		}
		body := `{"scope":"global","key":"agent.tier_routing","value":` + global + `,"revision":"` + revision + `"`
		if from != "" {
			body += `,"bundle_rename":{"from":"` + from + `","to":"` + to + `"}`
		}
		got := settingsRequest(t, d, http.MethodPost, "/api/config/set", body+context+`}`, own)
		unchanged, err := wsconfig.LoadTierRoutingStored(opts, wsconfig.ScopeProject)
		if err != nil || !unchanged.Stored {
			t.Fatalf("Project was changed by rename: %v %+v", err, unchanged)
		}
		return got.Code, got.Body.String()
	}
	global := `{"nodes":{"implement":{"*":"budget:*","small":"budget:small","medium":"budget"}},"bundles":{"budget":{"slots":{"small":{"harness":"codex","model":"fast"}}}}}`
	project := `{"nodes":{"review":{"*":"budget:*"}},"bare":{"small":"budget:small"}}`
	if code, body := rename(global, project, "budget", "economy"); code != http.StatusOK || !strings.Contains(body, `"project_references_left":[`) ||
		!strings.Contains(body, `"target":"budget:small"`) || !strings.Contains(body, `"target":"budget:*"`) {
		t.Fatalf("rename response = %d %s", code, body)
	}
	now, _, err := wsconfig.LoadTierRoutingRevision(opts)
	if err != nil || now.Bundles["economy"].Slots["small"].Model != "fast" || len(now.Bundles) != 1 ||
		now.Nodes["implement"]["*"] != "economy:*" || now.Nodes["implement"]["small"] != "economy:small" || now.Nodes["implement"]["medium"] != "economy" {
		t.Fatalf("stored Global rewrite = %+v, %v", now, err)
	}
	for _, scope := range []string{
		`{"nodes":{"economy":{}}}`,
		`{"bundles":{"economy":{"harness":"claude","model":"project"}}}`,
	} {
		if code, body := rename(global, scope, "budget", "economy"); code != http.StatusBadRequest || !strings.Contains(body, "shadows") {
			t.Errorf("shadowed rename = %d %s", code, body)
		}
	}
	for _, shadow := range []string{
		`{"nodes":{"budget":{},"review":{"*":"budget:*"}}}`,
		`{"nodes":{"review":{"*":"budget:*"}},"bundles":{"budget":{"harness":"claude","model":"project"}}}`,
	} {
		if code, body := rename(global, shadow, "budget", "economy"); code != http.StatusOK || strings.Contains(body, "project_references_left") {
			t.Errorf("rename of shadowed Global bundle = %d %s", code, body)
		}
	}
	if err := resolver.SetStructured(wsconfig.ItemAgentTierRouting, json.RawMessage(global), wsconfig.ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	if err := resolver.SetStructured(wsconfig.ItemAgentTierRouting, json.RawMessage(project), wsconfig.ScopeProject); err != nil {
		t.Fatal(err)
	}
	_, revision, err := wsconfig.LoadTierRoutingRevision(opts)
	if err != nil {
		t.Fatal(err)
	}
	for action, value := range map[string]string{"set": `,"value":{}`, "reset": ""} {
		body := `{"scope":"global","key":"agent.tier_routing","revision":"` + revision + `"` + value + context + `}`
		got := settingsRequest(t, d, http.MethodPost, "/api/config/"+action, body, own)
		if got.Code != http.StatusBadRequest || !strings.Contains(got.Body.String(), "still references") {
			t.Fatalf("referenced %s = %d %s", action, got.Code, got.Body)
		}
	}
}

// The settings route stores a Project concrete model pin whether or not the
// draft references it, and reports a guard refusal as a bad request, also when
// Global cannot be read.
func TestProjectTierPinSettingsSave(t *testing.T) {
	d := authFixture(t)
	d.config = settingsTestBackend(t)
	opts := d.config.Options
	root := settingsTestWorkspace(t, d)
	opts.ProjectRoot = root
	globalPath, err := wsconfig.GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	seedGlobal := func(text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(globalPath), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(globalPath, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		wsconfig.InvalidatePath(globalPath)
	}
	stored := func() wsconfig.TierRoutingStored {
		t.Helper()
		got, err := wsconfig.LoadTierRoutingStored(opts, wsconfig.ScopeProject)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	save := func(value string, want int) {
		t.Helper()
		before := stored().Revision
		body := `{"scope":"project","target":"` + settingsID("workspace", root) + `","key":"agent.tier_routing","value":` + value + `,"revision":"` + before + `"}`
		got := settingsRequest(t, d, http.MethodPost, "/api/config/set", body, "http://127.0.0.1:43210")
		if got.Code != want || (stored().Revision != before) != (want == http.StatusOK) {
			t.Fatalf("save %s = %d %s, want %d", value, got.Code, got.Body, want)
		}
	}
	const pin = `"ws-pin-a":{"harness":"claude","model":"one"}`
	seedGlobal(`{"structured_overrides":{"agent.tier_routing":{"bundles":{"ws-pin-g":{"harness":"codex","model":"g"}}}}}`)
	save(`{"bundles":{`+pin+`}}`, http.StatusOK)
	save(`{"bundles":{`+pin+`,"ws-pin-g":{"harness":"codex","model":"g"}}}`, http.StatusBadRequest)
	save(`{"bundles":{`+pin+`,"ws-pin-b":{"slots":{"small":{"harness":"codex","model":"m"}}}}}`, http.StatusBadRequest)

	seedGlobal(`{"structured_overrides":{"agent.tier_routing":{"bundles":[]}}}`)
	save(`{"bundles":{`+pin+`,"ws-pin-b":{"harness":"claude","model":"two"}}}`, http.StatusBadRequest)
	save(`{"nodes":{"review":{"*":"ws-pin-a"}},"bundles":{`+pin+`}}`, http.StatusOK)
	save(`{"nodes":{"review":{"*":"claude.*"}}}`, http.StatusOK)
	if got := stored().Routing; len(got.Bundles) != 0 || got.Nodes["review"]["*"] != "claude.*" {
		t.Fatalf("stored Project = %+v", got)
	}
}
