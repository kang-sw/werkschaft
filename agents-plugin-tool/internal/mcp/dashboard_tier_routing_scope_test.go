package mcp

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

func setTierRoutingStored(t *testing.T, opts wsconfig.Options, scope wsconfig.Scope, raw string) {
	t.Helper()
	resolver := wsconfig.NewResolver(opts, nil, nil, nil)
	if err := resolver.SetStructured(wsconfig.ItemAgentTierRouting, json.RawMessage(raw), scope); err != nil {
		t.Fatal(err)
	}
}

// A project that stores no value inherits the global graph: the view shows the
// graph agent.spawn runs, flags it as inherited, names the project file's own
// revision, and lists the four bare sizes with the pointer each applies.
func TestDashboardTierRoutingProjectViewInheritsTheGlobalGraph(t *testing.T) {
	rsrc, opts := dashboardTierFixture(t)
	setTierRoutingStored(t, opts, wsconfig.ScopeGlobal, `{"nodes":{"review":{"*":"codex.*"}}}`)
	view, err := dashboardTierRoutingScopedView(rsrc, opts, wsconfig.ScopeProject, nil, "claude", nil)
	if err != nil || view.Error != "" {
		t.Fatalf("project view: %v %q", err, view.Error)
	}
	if view.Scope != wsconfig.ScopeProject || !view.Inherits || view.Stored != nil || view.ProjectOverride {
		t.Fatalf("scope=%s inherits=%v stored=%v override=%v", view.Scope, view.Inherits, view.Stored, view.ProjectOverride)
	}
	if got := view.Routing.Nodes["review"]["*"]; got != "codex.*" {
		t.Fatalf("inherited graph pointer = %q", got)
	}
	_, projectRevision := mustProjectStored(t, opts)
	if view.Revision != projectRevision {
		t.Fatalf("revision %q is not the project file's %q", view.Revision, projectRevision)
	}
	if len(view.Bare) != len(wsconfig.TierSizes) {
		t.Fatalf("bare rows = %+v", view.Bare)
	}
	for i, row := range view.Bare {
		if row.Size != wsconfig.TierSizes[i] || row.Pointer != "" || row.Effective != "" || row.Route.Harness != "claude" || row.Route.Error != "" {
			t.Errorf("bare row %d = %+v", i, row)
		}
	}
	global, err := dashboardTierRoutingScopedView(rsrc, opts, wsconfig.ScopeGlobal, nil, "claude", nil)
	if err != nil || len(global.Bare) != 0 || global.Scope != wsconfig.ScopeGlobal || global.Inherits {
		t.Fatalf("global view: %+v %v", global, err)
	}
}

func mustProjectStored(t *testing.T, opts wsconfig.Options) (wsconfig.TierRoutingStored, string) {
	t.Helper()
	got, err := wsconfig.LoadTierRoutingStored(opts, wsconfig.ScopeProject)
	if err != nil {
		t.Fatal(err)
	}
	return got, got.Revision
}

// A stored project value is the whole graph the project edits: the view shows
// it, not the global one, its bare entries re-point the bare sizes, and a
// bare size resolves where its pointer sends it.
func TestDashboardTierRoutingProjectViewShowsStoredBare(t *testing.T) {
	rsrc, opts := dashboardTierFixture(t)
	setTierRoutingStored(t, opts, wsconfig.ScopeGlobal, `{"nodes":{"review":{"*":"codex.*"}}}`)
	setTierRoutingStored(t, opts, wsconfig.ScopeProject, `{"bare":{"large":"codex.small","*":"codex.*"}}`)
	view, err := dashboardTierRoutingScopedView(rsrc, opts, wsconfig.ScopeProject, nil, "claude", nil)
	if err != nil || view.Error != "" {
		t.Fatalf("project view: %v %q", err, view.Error)
	}
	if view.Inherits || view.Stored == nil || !view.ProjectOverride || view.Stored.Bare["large"] != "codex.small" {
		t.Fatalf("inherits=%v stored=%+v override=%v", view.Inherits, view.Stored, view.ProjectOverride)
	}
	if _, ok := view.Routing.Nodes["review"]; ok {
		t.Fatalf("a project value is not merged with the global graph: %+v", view.Routing)
	}
	bySize := map[string]dashboardTierBare{}
	for _, row := range view.Bare {
		bySize[row.Size] = row
	}
	if row := bySize["large"]; row.Pointer != "codex.small" || row.Effective != "codex.small" || row.Route.Harness != "codex" || row.Route.Error != "" {
		t.Errorf("large = %+v", row)
	}
	// "*" applies to a size with no entry of its own.
	if row := bySize["small"]; row.Pointer != "" || row.Effective != "codex.*" || row.Route.Harness != "codex" {
		t.Errorf("small = %+v", row)
	}
	// The global view still shows the global value at the global file's revision.
	global, err := dashboardTierRoutingScopedView(rsrc, opts, wsconfig.ScopeGlobal, nil, "claude", nil)
	if err != nil || global.Routing.Nodes["review"]["*"] != "codex.*" || global.Stored == nil || !global.ProjectOverride {
		t.Fatalf("global view %+v %v", global, err)
	}
}

// A draft is judged for the scope it belongs to: a global draft with a bare
// entry is refused (an older reader rejects it), a project draft with one is
// previewed, and a JSON null project draft is the cleared, inheriting view.
func TestDashboardTierRoutingScopedDrafts(t *testing.T) {
	rsrc, opts := dashboardTierFixture(t)
	setTierRoutingStored(t, opts, wsconfig.ScopeGlobal, `{"bundles":{"g":{"harness":"codex","model":"m-g"}}}`)
	bare := json.RawMessage(`{"bare":{"medium":"claude.large"}}`)
	view, err := dashboardTierRoutingScopedView(rsrc, opts, wsconfig.ScopeGlobal, bare, "claude", nil)
	if err != nil || view.Error == "" {
		t.Fatalf("global bare draft: %v %q", err, view.Error)
	}
	view, err = dashboardTierRoutingScopedView(rsrc, opts, wsconfig.ScopeProject, bare, "claude", nil)
	if err != nil || view.Error != "" || view.Inherits || len(view.Bare) != 4 {
		t.Fatalf("project bare draft: %v %q inherits=%v bare=%d", err, view.Error, view.Inherits, len(view.Bare))
	}
	for _, row := range view.Bare {
		if row.Size == "medium" && (row.Pointer != "claude.large" || row.Route.Harness != "claude") {
			t.Errorf("medium = %+v", row)
		}
	}
	cleared, err := dashboardTierRoutingScopedView(rsrc, opts, wsconfig.ScopeProject, json.RawMessage(`null`), "claude", nil)
	if err != nil || cleared.Error != "" || !cleared.Inherits || len(cleared.Routing.Bundles) != 1 {
		t.Fatalf("null project draft: %+v %v", cleared, err)
	}
	// A project bare pointer cycle or unknown target is refused with a reason.
	bad, err := dashboardTierRoutingScopedView(rsrc, opts, wsconfig.ScopeProject, json.RawMessage(`{"bare":{"large":"nosuch.large"}}`), "claude", nil)
	if err != nil || (bad.Error == "" && bad.Bare[2].Route.Error == "") {
		t.Fatalf("unknown bare target accepted: %+v %v", bad, err)
	}
}

func TestDashboardTierRoutingMultiBundlePreviewAndRefs(t *testing.T) {
	rsrc, opts := dashboardTierFixture(t)
	global := `{"nodes":{"implement":{"*":"budget:*"},"review":{"*":"legacy"}},"bundles":{"budget":{"slots":{"small":{"harness":"claude","model":"fast","effort":"low"}}},"legacy":{"harness":"claude","model":"old"}}}`
	setTierRoutingStored(t, opts, wsconfig.ScopeGlobal, global)
	seedProjectTierRouting(t, opts, `{"nodes":{"legacy":{},"implement":{"*":"budget:small"},"review":{"*":"legacy:*"},"orphan":{"small":"missing:*"}},"bare":{"large":"budget:*"}}`)
	view, err := dashboardTierRoutingScopedView(rsrc, opts, wsconfig.ScopeProject, nil, "claude", nil)
	if err != nil || view.Error != "" || !view.BundlesReadOnly || len(view.GlobalBundles) != 2 || len(view.Bundles) != 1 {
		t.Fatalf("project view: error %v, %+v", err, view)
	}
	b, legacy := view.GlobalBundles[0], view.GlobalBundles[1]
	if b.Name != "budget" || b.Mode != "multi" || !b.ReadOnly || b.Refs != 3 || b.Slots["small"].Model != "fast" || len(b.Routes) != 4 ||
		b.Routes[0].Model != "fast" || b.Routes[0].Effort != "low" || b.Routes[1].Resolved != "medium" || !b.Routes[1].CallerSink ||
		!strings.Contains(b.Routes[1].Trace, "caller_sink") {
		t.Fatalf("multi preview = %+v", b)
	}
	if legacy.Refs != 1 || legacy.Mode != "legacy" {
		t.Fatalf("shadowed Global refs = %+v", legacy)
	}
	for _, n := range view.Nodes {
		switch n.Name {
		case "legacy":
			if !n.ShadowsGlobalBundle {
				t.Errorf("missing shadow flag: %+v", n)
			}
		case "orphan":
			if len(n.Edges) != 2 || !n.Edges[1].Dangling || !strings.Contains(n.Routes[0].Error, "missing") {
				t.Errorf("missing dangling flag: %+v", n)
			}
		case "implement":
			if len(n.Edges) != 1 || n.Edges[0].Kind != "bundle" {
				t.Errorf("pin edge = %+v", n.Edges)
			}
		}
	}
	if bare := view.Bare[2]; !bare.Route.CallerSink || bare.Route.Harness != "claude" || bare.Dangling {
		t.Fatalf("bare preview = %+v", bare)
	}
	seedProjectTierRouting(t, opts, `{"nodes":{"implement":{"*":"budget"}},"bundles":{"budget":{"harness":"claude","model":"project-model"}}}`)
	view, err = dashboardTierRoutingScopedView(rsrc, opts, wsconfig.ScopeProject, nil, "claude", nil)
	if err != nil || len(view.Bundles) != 2 {
		t.Fatalf("legacy Project view: %v %+v", err, view)
	}
	local := view.Bundles[0]
	if !local.LegacyProject || !local.ShadowsGlobalBundle || local.Refs != 1 || local.Route.Model != "project-model" || view.GlobalBundles[0].Refs != 1 {
		t.Fatalf("legacy project projection = %+v; global = %+v", local, view.GlobalBundles[0])
	}
	preview, err := dashboardTierRoutingScopedView(rsrc, opts, wsconfig.ScopeGlobal, json.RawMessage(global), "claude", nil)
	if err != nil || preview.Error != "" || preview.GlobalBundles[0].Refs != 1 || preview.GlobalBundles[0].ReadOnly || !preview.GlobalBundles[0].Routes[3].CallerSink {
		t.Fatalf("Global preview: %v %+v", err, preview)
	}
}

// projectTierRoutingSaver starts a daemon on the real settings catalog and
// returns a Project agent.tier_routing save through /api/config/set at the
// stored revision, and the value the Project file stores.
func projectTierRoutingSaver(t *testing.T, opts wsconfig.Options) (save func(string) *httptest.ResponseRecorder, stored func() wsconfig.TierRoutingStored) {
	t.Helper()
	source := NewDashboardSessionSource()
	backend, err := DashboardConfigBackend("ws", opts, source, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := wsdashboard.Dir(opts.CacheHome)
	if err != nil {
		t.Fatal(err)
	}
	daemon, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: dir, Home: t.TempDir(), Config: backend, Sessions: source, WorkspacesFile: filepath.Join(dir, "workspaces.json")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(daemon.Close)
	base := fmt.Sprintf("http://127.0.0.1:%d", daemon.Endpoint().Port)
	cookie := dashboardCookieForTest(t, daemon)
	workspaceBody, _ := json.Marshal(map[string]string{"path": opts.ProjectRoot})
	add := httptest.NewRequest(http.MethodPost, base+"/rail/workspaces/add", strings.NewReader(string(workspaceBody)))
	add.RemoteAddr = "127.0.0.1:12345"
	add.AddCookie(cookie)
	add.Header.Set("Origin", base)
	added := httptest.NewRecorder()
	daemon.Handler().ServeHTTP(added, add)
	if added.Code != http.StatusOK {
		t.Fatalf("add fixture workspace = %d %s", added.Code, added.Body)
	}
	target := (wsdashboard.RailWorkspace{Path: opts.ProjectRoot}).SettingsID()
	stored = func() wsconfig.TierRoutingStored {
		t.Helper()
		got, err := wsconfig.LoadTierRoutingStored(opts, wsconfig.ScopeProject)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	save = func(value string) *httptest.ResponseRecorder {
		t.Helper()
		body := fmt.Sprintf(`{"scope":"project","target":%q,"key":"agent.tier_routing","value":%s,"revision":%q}`, target, value, stored().Revision)
		req := httptest.NewRequest(http.MethodPost, base+"/api/config/set", strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:12345"
		req.AddCookie(cookie)
		req.Header.Set("Origin", base)
		rec := httptest.NewRecorder()
		daemon.Handler().ServeHTTP(rec, req)
		return rec
	}
	return save, stored
}

func TestDashboardTierRoutingProjectSaveValidatesChangedTargets(t *testing.T) {
	_, opts := dashboardTierFixture(t)
	prior := `{"nodes":{"review":{"*":"gone:*"}}}`
	seedProjectTierRouting(t, opts, prior)
	setTierRoutingStored(t, opts, wsconfig.ScopeGlobal, `{"bundles":{"budget":{"slots":{"small":{"harness":"claude","model":"fast"}}}}}`)
	save, stored := projectTierRoutingSaver(t, opts)
	revision := stored().Revision
	for _, invalid := range []string{
		`{"nodes":{"review":{"*":"gone:*"},"mine":{"*":"missing:small"}}}`,
		`{"nodes":{"review":{"*":"gone:small"}}}`,
	} {
		got := save(invalid)
		if got.Code != http.StatusBadRequest || !strings.Contains(got.Body.String(), "unknown node or bundle") || stored().Revision != revision {
			t.Fatalf("unmatched Project pointer = %d %s", got.Code, got.Body)
		}
	}
	got := save(`{"nodes":{"review":{"*":"gone:*"},"implement":{"*":"budget:small"}}}`)
	if got.Code != http.StatusOK {
		t.Fatalf("save with unmodified dangling pointer = %d %s", got.Code, got.Body)
	}
	routing := stored().Routing
	if routing.Nodes["review"]["*"] != "gone:*" || routing.Nodes["implement"]["*"] != "budget:small" {
		t.Fatalf("saved Project = %+v", routing)
	}
}

func TestProjectTierPinDashboardView(t *testing.T) {
	rsrc, opts := dashboardTierFixture(t)
	const project = `{"nodes":{"review":{"*":"ws-pin-a"}},"bundles":{"legacy":{"harness":"claude","model":"old"},"ws-pin-a":{"harness":"codex","model":"pinned"},"ws-pin-orphan":{"harness":"claude","model":"o"},"ws-pin-wide":{"slots":{"small":{"harness":"claude","model":"w"}}}}}`
	view := func(scope wsconfig.Scope, draft string) map[string]dashboardTierBundle {
		t.Helper()
		var raw json.RawMessage
		if draft != "" {
			raw = json.RawMessage(draft)
		}
		got, err := dashboardTierRoutingScopedView(rsrc, opts, scope, raw, "claude", nil)
		if err != nil || got.Error != "" {
			t.Fatalf("%s view: %v %q", scope, err, got.Error)
		}
		byName := map[string]dashboardTierBundle{}
		for _, b := range got.Bundles {
			byName[b.Name] = b
		}
		if scope == wsconfig.ScopeGlobal && len(got.GlobalBundles) != len(got.Bundles) {
			t.Fatalf("Global view lists %d and %d bundles", len(got.GlobalBundles), len(got.Bundles))
		}
		return byName
	}
	check := func(bundles map[string]dashboardTierBundle, name string, legacy, shadows bool) {
		t.Helper()
		b, ok := bundles[name]
		if !ok || b.LegacyProject != legacy || b.ShadowsGlobalBundle != shadows {
			t.Fatalf("%s: present %v, legacy_project %v, shadows_global_bundle %v; want legacy %v, shadows %v", name, ok, b.LegacyProject, b.ShadowsGlobalBundle, legacy, shadows)
		}
		raw, err := json.Marshal(b)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), `"legacy_project":true`) != legacy {
			t.Fatalf("%s JSON disagrees with the flag: %s", name, raw)
		}
	}
	setTierRoutingStored(t, opts, wsconfig.ScopeGlobal, `{"bundles":{"shared":{"harness":"codex","model":"g"}}}`)
	seedProjectTierRouting(t, opts, project)
	for _, draft := range []string{"", project} {
		got := view(wsconfig.ScopeProject, draft)
		check(got, "ws-pin-a", false, false)
		check(got, "ws-pin-orphan", false, false)
		check(got, "legacy", true, false)
		check(got, "ws-pin-wide", true, false)
		check(got, "shared", false, false)
		if pin := got["ws-pin-a"]; len(got) != 5 || pin.Route.Model != "pinned" || pin.Refs != 1 || got["ws-pin-orphan"].Refs != 0 {
			t.Fatalf("project bundles = %+v", got)
		}
	}
	if got := view(wsconfig.ScopeGlobal, ""); len(got) != 1 || got["shared"].Model != "g" {
		t.Fatalf("Project bundles leaked into Global: %+v", got)
	}

	// The names reach Global afterwards, as a Project export imported there does.
	setTierRoutingStored(t, opts, wsconfig.ScopeGlobal, `{"bundles":{"shared":{"harness":"codex","model":"g"},"ws-pin-a":{"harness":"claude","model":"global"},"ws-pin-wide":{"harness":"claude","model":"global"}}}`)
	got := view(wsconfig.ScopeProject, "")
	check(got, "ws-pin-a", false, true)
	check(got, "ws-pin-wide", true, true)
	check(got, "ws-pin-orphan", false, false)
	if got["ws-pin-a"].Route.Model != "pinned" {
		t.Fatalf("shadowing pin = %+v", got["ws-pin-a"])
	}
	global := view(wsconfig.ScopeGlobal, "")
	check(global, "ws-pin-a", false, false)
	if len(global) != 3 || global["ws-pin-a"].Model != "global" || global["ws-pin-a"].Refs != 0 {
		t.Fatalf("Global view = %+v", global)
	}
}

func TestProjectTierPinDashboardSave(t *testing.T) {
	_, opts := dashboardTierFixture(t)
	setTierRoutingStored(t, opts, wsconfig.ScopeGlobal, `{"bundles":{"ws-pin-g":{"harness":"codex","model":"g"}}}`)
	global := transferCatalogBytes(t, opts, wsconfig.ScopeGlobal)
	save, stored := projectTierRoutingSaver(t, opts)
	for _, value := range []string{
		`{"bundles":{"ws-pin-a":{"harness":"claude","model":"one"}}}`,
		`{"nodes":{"review":{"*":"ws-pin-a"}},"bundles":{"ws-pin-a":{"harness":"claude","model":"two"}}}`,
	} {
		if got := save(value); got.Code != http.StatusOK {
			t.Fatalf("save %s = %d %s", value, got.Code, got.Body)
		}
	}
	if got := stored().Routing; got.Bundles["ws-pin-a"].Model != "two" || got.Nodes["review"]["*"] != "ws-pin-a" {
		t.Fatalf("saved Project = %+v", got)
	}
	revision := stored().Revision
	for _, value := range []string{
		`{"bundles":{"ws-pin-g":{"harness":"codex","model":"g"}}}`,
		`{"bundles":{"named":{"harness":"claude","model":"m"}}}`,
		`{"bundles":{"ws-pin-b":{"slots":{"small":{"harness":"claude","model":"m"}}}}}`,
	} {
		if got := save(value); got.Code != http.StatusBadRequest || stored().Revision != revision {
			t.Fatalf("save %s = %d %s", value, got.Code, got.Body)
		}
	}
	if string(transferCatalogBytes(t, opts, wsconfig.ScopeGlobal)) != string(global) {
		t.Fatal("Project saves changed Global")
	}
}
