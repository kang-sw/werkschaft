package mcp

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsrsrc"
)

// tierRolesFromDeclarations carries each declaration's modes through the
// internal carrier (cloned, never persisted), leaves an untagged
// declaration's set empty for the graph to default, keeps a declared
// decision role's own modes, and otherwise synthesizes the decision role
// offered in every mode.
func TestTierRolesFromDeclarationsCarriesModes(t *testing.T) {
	t.Parallel()
	declared := []wsrsrc.PlaybookTierRole{
		{Role: "shared-role", Parent: "implement:*", Size: "small", Modes: []string{"vanilla", "wsflow"}},
		{Role: "sw-role", Parent: "implement:*", Size: "medium"},
		{Role: wsconfig.DecisionTierRole, Size: "small", Modes: []string{"vanilla"}},
	}
	roles := tierRolesFromDeclarations(declared)
	want := []wsconfig.TierRole{
		{Name: "shared-role", Parent: "implement:*", Size: "small", Modes: []string{"vanilla", "wsflow"}},
		{Name: "sw-role", Parent: "implement:*", Size: "medium"},
		{Name: wsconfig.DecisionTierRole, Size: "small", Modes: []string{"vanilla"}},
	}
	if !reflect.DeepEqual(roles, want) {
		t.Fatalf("roles = %+v, want %+v", roles, want)
	}
	// The carrier clones: rewriting the declaration cannot rewrite the role.
	declared[0].Modes[0] = "bogus"
	if roles[0].Modes[0] != "vanilla" {
		t.Fatalf("role modes alias the declaration: %v", roles[0].Modes)
	}

	// The graph applies the effective default to an untagged role and
	// rejects nothing here.
	graph := wsconfig.NewTierGraph(roles, wsconfig.TierRouting{}, nil, nil)
	if err := graph.Err(); err != nil {
		t.Fatal(err)
	}
	nodes := map[string]wsconfig.TierNodeInfo{}
	for _, info := range graph.Nodes() {
		nodes[info.Name] = info
	}
	if got := nodes["sw-role"].Modes; !reflect.DeepEqual(got, []string{"wsflow"}) {
		t.Fatalf("untagged role graph Modes = %v, want effective [wsflow]", got)
	}
	if got := nodes[wsconfig.DecisionTierRole].Modes; !reflect.DeepEqual(got, []string{"vanilla"}) {
		t.Fatalf("declared decision graph Modes = %v, want its declared [vanilla]", got)
	}

	// With no declared decision role, the synthetic one is offered in
	// both modes (registry display order).
	roles = tierRolesFromDeclarations(declared[:2])
	last := roles[len(roles)-1]
	if last.Name != wsconfig.DecisionTierRole || !reflect.DeepEqual(last.Modes, []string{"wsflow", "vanilla"}) {
		t.Fatalf("synthetic decision role = %+v, want both modes", last)
	}
}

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
