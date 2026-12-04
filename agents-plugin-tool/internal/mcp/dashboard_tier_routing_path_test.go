package mcp

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
)

func TestDashboardTierRoutingScopePathsAndRefusal(t *testing.T) {
	rsrc, opts := dashboardTierFixture(t)
	other := opts
	other.ProjectRoot = t.TempDir()
	setTierRoutingStored(t, opts, wsconfig.ScopeProject, `{"nodes":{"first":{"*":"codex.*"}}}`)
	setTierRoutingStored(t, other, wsconfig.ScopeProject, `{"nodes":{"second":{"*":"claude.*"}}}`)
	for _, selection := range []struct {
		opts wsconfig.Options
		node string
	}{{opts, "first"}, {other, "second"}} {
		path, err := wsconfig.Path(selection.opts)
		if err != nil {
			t.Fatal(err)
		}
		view, err := dashboardTierRoutingScopedViewForLead(rsrc, selection.opts, wsconfig.ScopeProject, nil, "codex", "codex", nil)
		if err != nil || view.Path != path || len(view.Routing.Nodes) != 1 || view.Routing.Nodes[selection.node]["*"] == "" {
			t.Fatalf("project clone view = %+v %v", view, err)
		}
		preview, err := dashboardTierRoutingScopedViewForLead(rsrc, selection.opts, wsconfig.ScopeProject, json.RawMessage(`null`), "codex", "codex", nil)
		if err != nil || preview.Path != path || !preview.Inherits {
			t.Fatalf("project preview = %+v %v", preview, err)
		}
	}
	path, err := wsconfig.GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, draft := range []json.RawMessage{nil, json.RawMessage(`{}`)} {
		view, err := dashboardTierRoutingScopedViewForLead(rsrc, wsconfig.Options{ConfigHome: opts.ConfigHome, CacheHome: opts.CacheHome}, wsconfig.ScopeGlobal, draft, "codex", "codex", nil)
		if err != nil || view.Path != path || view.ProjectOverride {
			t.Fatalf("global view without context = %+v %v", view, err)
		}
	}
	for _, scope := range []wsconfig.Scope{wsconfig.ScopeRepo, wsconfig.ScopeSession, wsconfig.ScopeBuiltin, "", "other"} {
		_, err := dashboardTierRoutingScopedViewForLead(rsrc, opts, scope, nil, "codex", "codex", nil)
		if !errors.Is(err, wsconfigservice.ErrScope) {
			t.Fatalf("scope %q = %v, want unsupported scope", scope, err)
		}
	}
}
