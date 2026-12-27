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
// decision or prepare role's own modes, and otherwise synthesizes each of
// them offered in every mode.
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
		{Name: wsconfig.PrepareTierRole, Size: "small", Modes: []string{"wsflow", "vanilla"}},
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

	// With neither declared, both synthetic roles are offered in both modes
	// (registry display order).
	roles = TierRolesFromPlaybooks(declared[:2])
	want = []wsconfig.TierRole{
		{Name: wsconfig.DecisionTierRole, Size: "small", Modes: []string{"wsflow", "vanilla"}},
		{Name: wsconfig.PrepareTierRole, Size: "small", Modes: []string{"wsflow", "vanilla"}},
	}
	if !reflect.DeepEqual(roles[2:], want) {
		t.Fatalf("synthetic roles = %+v, want %+v", roles[2:], want)
	}

	// A declared prepare role suppresses only its own synthetic copy.
	roles = TierRolesFromPlaybooks([]wsrsrc.PlaybookTierRole{{Role: wsconfig.PrepareTierRole, Size: "medium", Modes: []string{"wsflow"}}})
	want = []wsconfig.TierRole{
		{Name: wsconfig.PrepareTierRole, Size: "medium", Modes: []string{"wsflow"}},
		{Name: wsconfig.DecisionTierRole, Size: "small", Modes: []string{"wsflow", "vanilla"}},
	}
	if !reflect.DeepEqual(roles, want) {
		t.Fatalf("declared prepare roles = %+v, want %+v", roles, want)
	}
}
