package wsconfig

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// hiddenTestRoles mirrors the shipped shape: the deprecated implementer
// redirect stays a packaged role under implement:* but is hidden from
// discovery, beside a visible sibling.
func hiddenTestRoles() []TierRole {
	return []TierRole{
		{Name: "implementer", Parent: "implement:*", Size: "medium", Hidden: true},
		{Name: "delegate-implementer", Parent: "implement:*", Size: "medium"},
	}
}

func listedNames(nodes []TierNodeInfo) []string {
	out := make([]string, 0, len(nodes))
	for _, node := range nodes {
		out = append(out, node.Name)
	}
	return out
}

func TestTierGraphHiddenRoleKeptButOmittedFromListings(t *testing.T) {
	g := NewTierGraph(hiddenTestRoles(), TierRouting{}, nil, testHarnesses)
	if err := g.Err(); err != nil {
		t.Fatal(err)
	}
	all := modeNodesByName(t, g)
	impl, ok := all["implementer"]
	if !ok || !impl.Hidden || impl.Kind != TierNodeRole || impl.Size != "medium" || impl.Pointers["*"] != "implement:*" {
		t.Fatalf("Nodes implementer = %+v (present %v), want hidden role node under implement:*", impl, ok)
	}
	if all["delegate-implementer"].Hidden || all["implement"].Hidden {
		t.Fatal("only the declared role may be hidden")
	}
	listed := listedNames(g.ListedNodes())
	if slices.Contains(listed, "implementer") || !slices.Contains(listed, "delegate-implementer") || !slices.Contains(listed, "implement") {
		t.Fatalf("ListedNodes = %v, want implementer omitted and siblings kept", listed)
	}
	tokens := g.RouteTokens()
	for _, token := range tokens {
		if strings.HasPrefix(token, "implementer:") {
			t.Fatalf("RouteTokens lists hidden %s: %v", token, tokens)
		}
	}
	if !slices.Contains(tokens, "delegate-implementer:medium") {
		t.Fatalf("RouteTokens = %v, want delegate-implementer:medium", tokens)
	}
	// An explicit tier naming the hidden role still resolves through it.
	res, err := g.Resolve("implementer:medium", "codex")
	if err != nil || res.Harness != "codex" || res.Size != "medium" || len(res.Hops) == 0 || res.Hops[0].To != "implement:medium" {
		t.Fatalf("Resolve implementer:medium = %+v, %v", res, err)
	}
	// Hidden is in-memory only: the JSON of a flagged node is the same as
	// an unflagged one.
	flagged, err := json.Marshal(impl)
	if err != nil {
		t.Fatal(err)
	}
	impl.Hidden = false
	plain, err := json.Marshal(impl)
	if err != nil {
		t.Fatal(err)
	}
	if string(flagged) != string(plain) || strings.Contains(strings.ToLower(string(flagged)), "hidden") {
		t.Fatalf("TierNodeInfo JSON = %s, want %s without a hidden field", flagged, plain)
	}
}

// A stored agent.tier_routing value that overlays the hidden role and
// points another node at it keeps loading, validating and resolving, and
// round-trips verbatim, while listings still omit the hidden role.
func TestTierGraphStoredValuesReferencingHiddenRole(t *testing.T) {
	raw := `{"nodes":{"implementer":{"*":"codex.large"},"mine":{"*":"implementer:*"}}}`
	routing := mustRouting(t, raw)
	g := NewTierGraph(hiddenTestRoles(), routing, nil, testHarnesses)
	if err := g.Err(); err != nil {
		t.Fatalf("graph with stored hidden-role overlay and pointer: %v", err)
	}
	for _, token := range []string{"implementer:small", "mine:medium"} {
		res, err := g.Resolve(token, "claude")
		if err != nil || res.Harness != "codex" || res.Size != "large" {
			t.Fatalf("Resolve %s = %+v, %v, want the overlay's codex.large", token, res, err)
		}
	}
	listed := listedNames(g.ListedNodes())
	if slices.Contains(listed, "implementer") || !slices.Contains(listed, "mine") {
		t.Fatalf("ListedNodes = %v, want implementer omitted, mine kept", listed)
	}
	if node := modeNodesByName(t, g)["implementer"]; node.Kind != TierNodeRole || !node.Hidden || node.Pointers["*"] != "codex.large" {
		t.Fatalf("overlaid implementer = %+v, want hidden role with the stored pointer", node)
	}
	encoded, err := json.Marshal(g.Routing())
	if err != nil {
		t.Fatal(err)
	}
	var got, want any
	if err := json.Unmarshal(encoded, &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(raw), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("stored routing round-trip = %s, want %s", encoded, raw)
	}
}
