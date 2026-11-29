package wsdashboard

import (
	"encoding/json"
	"net/http"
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
		if value != "" {
			body += `,"value":` + value
		}
		got := settingsRequest(t, d, http.MethodPost, "/api/config/"+action, body+`,"revision":"`+revision+`"}`, own)
		return got.Code, got.Body.String()
	}
	global := `{"bundles":{"g":{"harness":"codex","model":"m-g"}}}`
	project := `{"bundles":{"p":{"harness":"claude","model":"m-p"}},"bare":{"large":"claude.*"}}`

	if code, body := save("global", "set", global, stored(wsconfig.ScopeGlobal).Revision); code != 200 {
		t.Fatalf("global save = %d %s", code, body)
	}
	opened := stored(wsconfig.ScopeProject)
	if opened.Stored {
		t.Fatalf("project stores %+v before any save", opened)
	}
	if code, body := save("project", "set", project, opened.Revision); code != 200 {
		t.Fatalf("project save = %d %s", code, body)
	}
	got := stored(wsconfig.ScopeProject)
	if !got.Stored || got.Routing.Bare["large"] != "claude.*" || got.Routing.Bundles["p"].Model != "m-p" || got.Revision == opened.Revision {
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
