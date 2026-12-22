package wsconfig

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func modeNodesByName(t *testing.T, g *TierGraph) map[string]TierNodeInfo {
	t.Helper()
	if err := g.Err(); err != nil {
		t.Fatal(err)
	}
	out := map[string]TierNodeInfo{}
	for _, node := range g.Nodes() {
		out[node.Name] = node
	}
	return out
}

func TestTierGraphModesCarriedForRoleKindOnly(t *testing.T) {
	taggedModes := []string{"vanilla", "wsflow"}
	roles := []TierRole{
		{Name: fileEditorTierRole, Parent: "implement:*", Size: "small", Modes: taggedModes},
		{Name: "legacy-role", Parent: "implement:*", Size: "medium"},
		{Name: "trimmed-role", Parent: "implement:*", Size: "small", Modes: []string{" vanilla "}},
	}
	routing := mustRouting(t, `{"nodes":{"mine":{"*":"implement:*"}}}`)
	g := NewTierGraph(roles, routing, nil, testHarnesses)
	nodes := modeNodesByName(t, g)

	if got := nodes[fileEditorTierRole].Modes; !reflect.DeepEqual(got, []string{"vanilla", "wsflow"}) {
		t.Fatalf("file-editor Modes = %v", got)
	}
	if nodes[fileEditorTierRole].Kind != TierNodeRole {
		t.Fatalf("file-editor kind = %q, want role", nodes[fileEditorTierRole].Kind)
	}
	if got := nodes["legacy-role"].Modes; !reflect.DeepEqual(got, []string{"wsflow"}) {
		t.Fatalf("legacy nil-Modes role = %v, want default [wsflow] for role-kind discovery", got)
	}
	if got := nodes["trimmed-role"].Modes; !reflect.DeepEqual(got, []string{"vanilla"}) {
		t.Fatalf("trimmed-role Modes = %v, want trimmed clone", got)
	}
	if got := nodes["implement"].Modes; got != nil {
		t.Fatalf("group Modes = %v, want nil/unrestricted", got)
	}
	if got := nodes["mine"].Modes; got != nil {
		t.Fatalf("user node Modes = %v, want nil/unrestricted", got)
	}

	// Immutable: neither the caller's slice nor a listed copy may rewrite
	// the graph's stored metadata.
	taggedModes[0] = "bogus"
	nodes[fileEditorTierRole].Modes[0] = "bogus"
	again := modeNodesByName(t, g)
	if got := again[fileEditorTierRole].Modes; !reflect.DeepEqual(got, []string{"vanilla", "wsflow"}) {
		t.Fatalf("graph Modes after caller/listing mutation = %v", got)
	}
}

func TestTierGraphModesJSONIsAdditiveAndOmittedForNonRoles(t *testing.T) {
	g := NewTierGraph([]TierRole{{Name: fileEditorTierRole, Parent: "implement:*", Size: "small", Modes: []string{"vanilla", "wsflow"}}}, TierRouting{}, nil, testHarnesses)
	nodes := modeNodesByName(t, g)

	encoded, err := json.Marshal(nodes[fileEditorTierRole])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"modes":["vanilla","wsflow"]`) {
		t.Fatalf("role TierNodeInfo JSON = %s, want additive modes", encoded)
	}
	encoded, err = json.Marshal(nodes["implement"])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "modes") {
		t.Fatalf("group TierNodeInfo JSON = %s, want modes omitted", encoded)
	}
}

func TestTierGraphRejectsUnknownRoleModes(t *testing.T) {
	for _, modes := range [][]string{{"bogus"}, {"vanilla", "bogus"}, {""}, {"  "}} {
		g := NewTierGraph([]TierRole{{Name: "probe", Size: "small", Modes: modes}}, TierRouting{}, nil, testHarnesses)
		if err := g.Err(); err == nil || !strings.Contains(err.Error(), "mode") {
			t.Fatalf("Modes %q: Err = %v, want unknown-mode rejection", modes, err)
		}
	}
}

func TestTierRoutingPersistedSchemaHasNoModes(t *testing.T) {
	// Modes is in-memory discovery metadata only: the strict persisted
	// agent.tier_routing schema is unchanged.
	if _, err := ParseTierRouting(json.RawMessage(`{"modes":["vanilla"]}`)); err == nil {
		t.Fatal("ParseTierRouting accepted a top-level modes field")
	}
	routing := TierRouting{
		Nodes:   map[string]map[string]string{"mine": {"*": "implement:*"}},
		Bundles: map[string]TierBundle{"b": {Harness: "claude", Model: "m"}},
	}
	encoded, err := json.Marshal(routing)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "modes") {
		t.Fatalf("persisted TierRouting JSON = %s, want no modes field", encoded)
	}
	back, err := ParseTierRouting(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back.Nodes, routing.Nodes) {
		t.Fatalf("round-trip Nodes = %v, want %v", back.Nodes, routing.Nodes)
	}
}
