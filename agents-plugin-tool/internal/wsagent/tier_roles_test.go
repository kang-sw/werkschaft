package wsagent

import (
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsrsrc"
)

// TierRolesFromPlaybooks carries each declaration's modes through the
// internal carrier (cloned, never persisted), leaves an untagged
// declaration's set empty for the graph to default, keeps a declared
// decision role's own modes, and otherwise synthesizes the decision role
// offered in every mode.
func TestTierRolesFromPlaybooksCarriesModes(t *testing.T) {
	t.Parallel()
	declared := []wsrsrc.PlaybookTierRole{
		{Role: "shared-role", Parent: "implement:*", Size: "small", Modes: []string{"vanilla", "wsflow"}},
		{Role: "sw-role", Parent: "implement:*", Size: "medium", Hidden: true},
		{Role: wsconfig.DecisionTierRole, Size: "small", Modes: []string{"vanilla"}},
	}
	roles := TierRolesFromPlaybooks(declared)
	want := []wsconfig.TierRole{
		{Name: "shared-role", Parent: "implement:*", Size: "small", Modes: []string{"vanilla", "wsflow"}},
		{Name: "sw-role", Parent: "implement:*", Size: "medium", Hidden: true},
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
	roles = TierRolesFromPlaybooks(declared[:2])
	last := roles[len(roles)-1]
	if last.Name != wsconfig.DecisionTierRole || !reflect.DeepEqual(last.Modes, []string{"wsflow", "vanilla"}) {
		t.Fatalf("synthetic decision role = %+v, want both modes", last)
	}
}
