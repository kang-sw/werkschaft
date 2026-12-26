package mcp

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// The dashboard view exposes each packaged role's effective modes as
// additive JSON and omits the field on groups and user nodes, without
// filtering any node out: the full graph stays listed for mode chips.
func TestDashboardTierNodeModesFromGraph(t *testing.T) {
	t.Parallel()
	root := buildTestRsrcTree(t, map[string]string{
		"shared-pb/shared-pb.md": "---\nkind: render\nrole: worker\ntier: small\ntier-role: shared-role\ntier-parent: implement:*\nmodes:\n  - vanilla\n  - wsflow\n---\nbody\n",
		"sw-pb/sw-pb.md":         "---\nkind: render\nrole: worker\ntier: medium\ntier-role: sw-role\ntier-parent: implement:*\n---\nbody\n",
	})
	opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir(), ProjectRoot: t.TempDir()}
	draft := json.RawMessage(`{"nodes":{"mine":{}},"bundles":{"note-bundle":{"harness":"claude","model":"claude-medium","effort":"low"}}}`)
	view, err := dashboardTierRoutingView(os.DirFS(root), opts, draft, "claude", nil)
	if err != nil {
		t.Fatal(err)
	}
	if view.Error != "" {
		t.Fatalf("view error = %q", view.Error)
	}

	shared := tierViewNode(t, view, "shared-role")
	if !reflect.DeepEqual(shared.Modes, []string{"vanilla", "wsflow"}) {
		t.Fatalf("shared-role Modes = %v", shared.Modes)
	}
	if encoded, err := json.Marshal(shared); err != nil || !strings.Contains(string(encoded), `"modes":["vanilla","wsflow"]`) {
		t.Fatalf("shared-role JSON = %s, %v, want additive modes", encoded, err)
	}

	// Untagged roles present their effective default, and stay listed
	// beside the shared ones (no mode filtering in the dashboard).
	sw := tierViewNode(t, view, "sw-role")
	if !reflect.DeepEqual(sw.Modes, []string{"wsflow"}) {
		t.Fatalf("sw-role Modes = %v, want effective [wsflow]", sw.Modes)
	}
	decision := tierViewNode(t, view, wsconfig.DecisionTierRole)
	if !reflect.DeepEqual(decision.Modes, []string{"wsflow", "vanilla"}) {
		t.Fatalf("decision Modes = %v, want both modes", decision.Modes)
	}

	for _, name := range []string{"implement", "mine"} {
		node := tierViewNode(t, view, name)
		if node.Modes != nil {
			t.Fatalf("%s Modes = %v, want unrestricted (nil)", name, node.Modes)
		}
		if encoded, err := json.Marshal(node); err != nil || strings.Contains(string(encoded), `"modes"`) {
			t.Fatalf("%s JSON = %s, %v, want modes omitted", name, encoded, err)
		}
	}
}

// Mode metadata gates discovery only: a wsflow-only (untagged) playbook
// still renders under a vanilla workflow.mode, and renders identically
// when the mode is toggled back.
func TestPlaybookRenderIgnoresWorkflowMode(t *testing.T) {
	// Not parallel: roleRenderFixture sets process env via t.Setenv.
	f := roleRenderFixture(t)
	baseline := metadata(renderResponse(t, f.s, f.leadKey, "role-pb", codexInitNative, nil))
	if !strings.Contains(baseline, "recommended-tier: medium") {
		t.Fatalf("baseline render = %q", baseline)
	}
	resolver := f.s.sessionResolver(f.leadKey, builtinConfigDefaults())
	for _, mode := range []string{"vanilla", "wsflow"} {
		if err := resolver.Set(wsconfig.ItemWorkflowMode, mode, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
		if got := metadata(renderResponse(t, f.s, f.leadKey, "role-pb", codexInitNative, nil)); got != baseline {
			t.Fatalf("render under workflow.mode=%s changed:\n got %q\nwant %q", mode, got, baseline)
		}
	}
}
