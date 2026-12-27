package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// The shipped deprecated implementer redirect stays a packaged role node
// under implement:* (so explicit tiers, stored references and daemon render
// routing keep working) and is the only role marked hidden.
func TestPackagedTierRolesHideOnlyImplementer(t *testing.T) {
	rsrc, _ := dashboardTierFixture(t)
	roles, err := packagedTierRoles(rsrc)
	if err != nil {
		t.Fatal(err)
	}
	var hidden []wsconfig.TierRole
	for _, role := range roles {
		if role.Hidden {
			hidden = append(hidden, role)
		}
	}
	if len(hidden) != 1 || hidden[0].Name != "implementer" || hidden[0].Parent != "implement:*" || hidden[0].Size != "medium" {
		t.Fatalf("hidden roles = %+v, want only implementer under implement:* at medium", hidden)
	}
	// Render routing keeps the role: daemon-delegating callers are still
	// recommended implementer:medium (through implement:* overrides),
	// native callers the bare size.
	if got := roleRecommendedTier(true, hidden[0].Name, hidden[0].Size); got != "implementer:medium" {
		t.Fatalf("daemon render tier = %q, want implementer:medium", got)
	}
	if got := roleRecommendedTier(false, hidden[0].Name, hidden[0].Size); got != "medium" {
		t.Fatalf("native render tier = %q, want medium", got)
	}
}

// Stored values that overlay implementer and point another node at it keep
// loading and round-trip verbatim; the dashboard lists no implementer card
// and marks the pointer as a non-dangling hidden_target edge, and the
// config.list knob omits implementer from its nodes and traces.
func TestHiddenImplementerOmittedFromDashboardAndConfigListings(t *testing.T) {
	rsrc, opts := dashboardTierFixture(t)
	raw := `{"nodes":{"implementer":{"*":"codex.*"},"mine":{"*":"implementer:*"}}}`
	setTierRoutingStored(t, opts, wsconfig.ScopeGlobal, raw)
	setTierRoutingStored(t, opts, wsconfig.ScopeProject, raw)

	for _, scope := range []wsconfig.Scope{wsconfig.ScopeGlobal, wsconfig.ScopeProject} {
		view, err := dashboardTierRoutingScopedView(rsrc, opts, scope, nil, "claude", nil)
		if err != nil || view.Error != "" {
			t.Fatalf("%s view: %v %q", scope, err, view.Error)
		}
		if view.Inherits {
			t.Fatalf("%s view inherits; the project stores its own value", scope)
		}
		for _, node := range view.Nodes {
			if node.Name == "implementer" {
				t.Fatalf("%s view lists the hidden implementer card: %+v", scope, node)
			}
		}
		tierViewNode(t, view, "delegate-implementer")
		mine := tierViewNode(t, view, "mine")
		var star *dashboardTierEdge
		for i := range mine.Edges {
			if mine.Edges[i].Selector == "*" {
				star = &mine.Edges[i]
			}
		}
		if star == nil || star.Kind != "node" || star.To != "implementer" || !star.HiddenTarget || star.Dangling {
			t.Fatalf("%s mine * edge = %+v, want a non-dangling hidden_target node edge", scope, star)
		}
		if encoded, err := json.Marshal(star); err != nil || !strings.Contains(string(encoded), `"hidden_target":true`) {
			t.Fatalf("%s edge JSON = %s, %v", scope, encoded, err)
		}
		for _, route := range mine.Routes {
			if route.Error != "" || route.Harness != "codex" {
				t.Fatalf("%s mine route = %+v, want codex through the stored overlay", scope, route)
			}
		}
		if got := view.Routing.Nodes["implementer"]["*"]; got != "codex.*" {
			t.Fatalf("%s stored implementer overlay = %q, want it preserved verbatim", scope, got)
		}
		// Edges into listed nodes never carry the flag, and their JSON omits
		// the key entirely (byte-identical to pre-change payloads).
		listedEdges := 0
		for _, node := range view.Nodes {
			for _, edge := range node.Edges {
				if edge.To == "implementer" {
					continue
				}
				if edge.HiddenTarget {
					t.Fatalf("%s edge %s -> %s wrongly marked hidden_target", scope, node.Name, edge.To)
				}
				encoded, err := json.Marshal(edge)
				if err != nil || strings.Contains(string(encoded), "hidden_target") {
					t.Fatalf("%s edge %s -> %s JSON = %s, %v, want no hidden_target key", scope, node.Name, edge.To, encoded, err)
				}
				listedEdges++
			}
		}
		if listedEdges == 0 {
			t.Fatalf("%s view has no edges into listed nodes to check", scope)
		}
	}

	_, knob := tierRoutingTuningKnob(rsrc, opts, "claude")
	if knob.Error != "" {
		t.Fatalf("knob error: %s", knob.Error)
	}
	current, ok := knob.Current.(tierRoutingCurrent)
	if !ok {
		t.Fatalf("knob current = %#v", knob.Current)
	}
	for _, node := range current.Nodes {
		if node.Name == "implementer" {
			t.Fatalf("config.list nodes list hidden implementer: %+v", node)
		}
	}
	for _, line := range current.Traces {
		if strings.HasPrefix(line, "implementer:") {
			t.Fatalf("config.list traces list hidden implementer: %s", line)
		}
	}
	if got := current.Routing.Nodes["implementer"]["*"]; got != "codex.*" {
		t.Fatalf("config.list routing implementer overlay = %q, want stored value", got)
	}
	encoded, err := json.Marshal(current)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), `"name":"implementer"`) || strings.Contains(strings.ToLower(string(encoded)), `"hidden"`) {
		t.Fatalf("config.list current JSON exposes the hidden node: %s", encoded)
	}
}

// Decision (8645): the post-write trace omits the hidden implementer:medium
// route while no implementer overlay is stored (a group write under
// implement:* no longer advertises it), and still echoes it once the user's
// own stored value names implementer. Asserts on the trace line prefix, not
// on the resolved route text.
func TestConfigTuneWriteTraceHiddenImplementer(t *testing.T) {
	useResourceFixture(t, buildTestRsrcTree(t, map[string]string{
		"impl-pb/impl-pb.md": "---\nkind: render\nrole: worker\ntier: medium\ntier-role: implementer\ntier-parent: implement:*\ntier-hidden: true\n---\nbody\n",
		"sw-pb/sw-pb.md":     "---\nkind: render\nrole: worker\ntier: medium\ntier-role: sw-role\ntier-parent: implement:*\n---\nbody\n",
	}))
	f := daemonRenderFixture(t)
	initializePi(t, f.s)

	text, isErr := tuneRouting(t, f, 1, map[string]any{"nodes": map[string]any{"implement": map[string]any{"*": "claude.*"}}}, nil)
	if isErr {
		t.Fatalf("group write refused: %s", text)
	}
	if !strings.Contains(text, "trace: sw-role:") {
		t.Fatalf("group write trace lacks the visible sibling role:\n%s", text)
	}
	if strings.Contains(text, "trace: implementer:") {
		t.Fatalf("group write trace advertises the hidden implementer without a stored overlay:\n%s", text)
	}

	text, isErr = tuneRouting(t, f, 2, map[string]any{"nodes": map[string]any{
		"implement":   map[string]any{"*": "claude.*"},
		"implementer": map[string]any{"*": "codex.*"},
	}}, nil)
	if isErr {
		t.Fatalf("overlay write refused: %s", text)
	}
	if got := storedRouting(t, f); !strings.Contains(got, `"implementer":{"*":"codex.*"}`) {
		t.Fatalf("stored routing dropped the implementer overlay: %s", got)
	}
	if !strings.Contains(text, "trace: implementer:medium") {
		t.Fatalf("write trace does not echo the stored implementer overlay:\n%s", text)
	}
}
