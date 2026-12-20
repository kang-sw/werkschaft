package mcp

import (
	"encoding/json"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

var dashboardSingleSlotNominal = map[string]string{
	wsconfig.DecisionTierRole:  "small",
	"compaction-summary":       "small",
	"worker-supervisor-triage": "small",
	"worker-supervisor-alert":  "medium",
	"whiteboard-executor":      "@lead.medium",
	"whiteboard-explore":       "small",
}

// (6186) DTO shape over raw JSON: every node always emits single_slot;
// exactly the six single-slot roles add nominal_tier and an authoritative
// single_route; multi-slot nodes omit both single-slot-only fields while
// retaining the legacy size/routes fields.
func TestDashboardTierSingleSlotDTOJSONAllSixAndMulti(t *testing.T) {
	rsrc, opts := dashboardTierFixture(t)
	view, err := dashboardTierRoutingView(rsrc, opts, nil, "codex", nil)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Nodes []json.RawMessage `json:"nodes"`
	}
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	byName := map[string]map[string]json.RawMessage{}
	nodeMaps := make([]map[string]json.RawMessage, 0, len(decoded.Nodes))
	for _, raw := range decoded.Nodes {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		nodeMaps = append(nodeMaps, fields)
		var head struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(raw, &head); err != nil {
			t.Fatal(err)
		}
		byName[head.Name] = fields
	}

	for name, wantNominal := range dashboardSingleSlotNominal {
		rawNode, ok := byName[name]
		if !ok {
			t.Fatalf("view missing single-slot node %q", name)
		}
		node := tierViewNode(t, view, name)
		if !node.SingleSlot {
			t.Fatalf("%s: SingleSlot=false, want true", name)
		}
		if node.NominalTier != wantNominal {
			t.Fatalf("%s: NominalTier=%q, want %q", name, node.NominalTier, wantNominal)
		}
		if node.SingleRoute == nil {
			t.Fatalf("%s: SingleRoute nil", name)
		}
		var singleSlot bool
		if err := json.Unmarshal(rawNode["single_slot"], &singleSlot); err != nil || !singleSlot {
			t.Fatalf("%s: raw single_slot = %s (%v), want true", name, rawNode["single_slot"], err)
		}
		var nominal string
		if err := json.Unmarshal(rawNode["nominal_tier"], &nominal); err != nil || nominal != wantNominal {
			t.Fatalf("%s: raw nominal_tier = %q (%v), want %q", name, nominal, err, wantNominal)
		}
		var route map[string]json.RawMessage
		if err := json.Unmarshal(rawNode["single_route"], &route); err != nil {
			t.Fatalf("%s: raw single_route: %v", name, err)
		}
		wantSize := wantNominal
		if name == "whiteboard-executor" {
			wantSize = "medium"
		}
		var token string
		if err := json.Unmarshal(route["token"], &token); err != nil || token != name+":"+wantSize {
			t.Fatalf("%s: single_route token = %q, want %s:%s", name, token, name, wantSize)
		}
		var size string
		if err := json.Unmarshal(route["size"], &size); err != nil || size != wantSize {
			t.Fatalf("%s: single_route size = %q, want %q", name, size, wantSize)
		}
		if _, ok := rawNode["routes"]; !ok {
			t.Fatalf("%s: legacy routes field dropped", name)
		}
	}
	// Decision unset for a codex caller: shared lightweight default.
	if route := tierViewNode(t, view, wsconfig.DecisionTierRole).SingleRoute; route == nil || route.Harness != "codex" || route.Model != "gpt-5.6-luna" || route.Size != "small" {
		t.Fatalf("decision single_route = %+v, want codex gpt-5.6-luna small", route)
	}

	for _, rawNode := range nodeMaps {
		encodedNode, _ := json.Marshal(rawNode)
		var head struct {
			Name string `json:"name"`
		}
		_ = json.Unmarshal(encodedNode, &head)
		if _, isSingle := dashboardSingleSlotNominal[head.Name]; isSingle {
			continue
		}
		var singleSlot bool
		raw, ok := rawNode["single_slot"]
		if !ok {
			t.Fatalf("multi node %s omits always-emitted single_slot", head.Name)
		}
		if err := json.Unmarshal(raw, &singleSlot); err != nil || singleSlot {
			t.Fatalf("multi node %s single_slot = %s, want false", head.Name, raw)
		}
		if _, ok := rawNode["nominal_tier"]; ok {
			t.Fatalf("multi node %s emits nominal_tier", head.Name)
		}
		if _, ok := rawNode["single_route"]; ok {
			t.Fatalf("multi node %s emits single_route", head.Name)
		}
		if node := tierViewNode(t, view, head.Name); node.SingleSlot || node.NominalTier != "" || node.SingleRoute != nil {
			t.Fatalf("multi node %s projected single-slot fields: %+v", head.Name, node)
		}
	}
}

// (6186) single_route resolution context and explicit routes: caller and
// root lead harness apply, multi/single bundles resolve at the nominal
// tier, legacy selectors are ignored in projection, and refusal evidence
// (unavailability, graph error) rides the single_route DTO.
func TestDashboardTierSingleSlotContextAndExplicitRoutes(t *testing.T) {
	rsrc, opts := dashboardTierFixture(t)

	// Lead context: executor nominal @lead.medium lands on the lead
	// harness while decision's unset default stays on the caller.
	view, err := dashboardTierRoutingScopedViewForLead(rsrc, opts, wsconfig.ScopeGlobal, nil, "codex", "claude", nil)
	if err != nil {
		t.Fatal(err)
	}
	if route := tierViewNode(t, view, "whiteboard-executor").SingleRoute; route == nil || route.Harness != "claude" || route.Size != "medium" || route.Resolved != "medium" {
		t.Fatalf("executor single_route (lead ctx) = %+v, want claude/medium", route)
	}
	if route := tierViewNode(t, view, wsconfig.DecisionTierRole).SingleRoute; route == nil || route.Harness != "codex" || route.Model != "gpt-5.6-luna" {
		t.Fatalf("decision single_route (caller ctx) = %+v, want codex default", route)
	}

	// Explicit multi-slot bundle for decision.
	multi := json.RawMessage(`{"nodes":{"decision":{"*":"multi:*"}},"bundles":{"multi":{"slots":{"small":{"harness":"codex","model":"multi-small","effort":"low"},"medium":{"harness":"codex","model":"multi-medium","effort":"high"}}}}}`)
	view, err = dashboardTierRoutingScopedViewForLead(rsrc, opts, wsconfig.ScopeGlobal, multi, "claude", "claude", nil)
	if err != nil {
		t.Fatal(err)
	}
	if view.Error != "" {
		t.Fatalf("multi draft error: %s", view.Error)
	}
	if route := tierViewNode(t, view, wsconfig.DecisionTierRole).SingleRoute; route == nil || route.Bundle != "multi" || route.Model != "multi-small" || route.Harness != "codex" || route.Size != "small" {
		t.Fatalf("decision multi single_route = %+v, want multi-small at small", route)
	}

	// Explicit single-model bundle for decision.
	single := json.RawMessage(`{"nodes":{"decision":{"*":"single"}},"bundles":{"single":{"harness":"agy","model":"single-m","effort":"high"}}}`)
	view, err = dashboardTierRoutingScopedViewForLead(rsrc, opts, wsconfig.ScopeGlobal, single, "claude", "claude", nil)
	if err != nil {
		t.Fatal(err)
	}
	if route := tierViewNode(t, view, wsconfig.DecisionTierRole).SingleRoute; route == nil || route.Bundle != "single" || route.Model != "single-m" || route.Harness != "agy" {
		t.Fatalf("decision single single_route = %+v, want agy single-m", route)
	}

	// Explicit @lead route uses the root lead harness.
	leadRoute := json.RawMessage(`{"nodes":{"decision":{"*":"@lead.large"}}}`)
	view, err = dashboardTierRoutingScopedViewForLead(rsrc, opts, wsconfig.ScopeGlobal, leadRoute, "codex", "claude", nil)
	if err != nil {
		t.Fatal(err)
	}
	if route := tierViewNode(t, view, wsconfig.DecisionTierRole).SingleRoute; route == nil || route.Harness != "claude" || route.Size != "small" || route.Resolved != "large" {
		t.Fatalf("decision @lead single_route = %+v, want claude/large", route)
	}

	// Legacy selectors ignored in projection: compaction-summary legacy
	// small and decision legacy-only must not steer single_route.
	legacy := json.RawMessage(`{"nodes":{"decision":{"small":"claude.large"},"compaction-summary":{"small":"claude.large"}}}`)
	view, err = dashboardTierRoutingScopedViewForLead(rsrc, opts, wsconfig.ScopeGlobal, legacy, "codex", "codex", nil)
	if err != nil {
		t.Fatal(err)
	}
	if route := tierViewNode(t, view, "compaction-summary").SingleRoute; route == nil || route.Harness != "codex" || route.Size != "small" || route.Resolved != "small" {
		t.Fatalf("compaction legacy single_route = %+v, want codex fallthrough small", route)
	}
	if route := tierViewNode(t, view, wsconfig.DecisionTierRole).SingleRoute; route == nil || route.Harness != "codex" || route.Model != "gpt-5.6-luna" {
		t.Fatalf("decision legacy single_route = %+v, want codex unset default", route)
	}

	// Unavailable terminal: evidence rides single_route, model withheld.
	unavailable := func(_, h string) (string, bool) {
		if h == "codex" {
			return "codex unavailable for test", true
		}
		return "", true
	}
	view, err = dashboardTierRoutingView(rsrc, opts, nil, "codex", unavailable)
	if err != nil {
		t.Fatal(err)
	}
	if route := tierViewNode(t, view, wsconfig.DecisionTierRole).SingleRoute; route == nil || route.Unavailable != "codex unavailable for test" || route.BindingError != "codex unavailable for test" || route.Model != "" {
		t.Fatalf("decision unavailable single_route = %+v", route)
	}

	// Dangling explicit decision route: graph refusal evidence.
	dangling := json.RawMessage(`{"nodes":{"decision":{"*":"absent:*"}}}`)
	view, err = dashboardTierRoutingScopedViewForLead(rsrc, opts, wsconfig.ScopeGlobal, dangling, "codex", "codex", nil)
	if err != nil {
		t.Fatal(err)
	}
	if view.Error == "" {
		t.Fatal("dangling decision draft produced no view error")
	}
	if route := tierViewNode(t, view, wsconfig.DecisionTierRole).SingleRoute; route == nil || route.Error == "" || route.Model != "" {
		t.Fatalf("decision dangling single_route = %+v, want error evidence", route)
	}
}

// (6182) projection of the guarded dangling rule: Project edges and bare
// rows into decision/executor without a stored target are dangling,
// while edges into unguarded after-bundle roles are not.
func TestDashboardTierSingleSlotProjectDanglingGuardedOnly(t *testing.T) {
	rsrc, opts := dashboardTierFixture(t)
	draft := json.RawMessage(`{"nodes":{"to-decision":{"*":"decision:*"},"to-executor":{"*":"whiteboard-executor:*"},"to-ops":{"*":"ops-runner:*"},"to-prose":{"*":"prose-writer:*"}},"bare":{"small":"decision:small","medium":"ops-runner:small"}}`)
	view, err := dashboardTierRoutingScopedViewForLead(rsrc, opts, wsconfig.ScopeProject, draft, "codex", "claude", nil)
	if err != nil {
		t.Fatal(err)
	}
	edgeDangling := func(nodeName string) bool {
		t.Helper()
		node := tierViewNode(t, view, nodeName)
		for _, e := range node.Edges {
			if e.Selector == "*" {
				return e.Dangling
			}
		}
		t.Fatalf("%s has no * edge: %+v", nodeName, node.Edges)
		return false
	}
	if !edgeDangling("to-decision") {
		t.Fatal("decision edge not dangling without stored decision target")
	}
	if !edgeDangling("to-executor") {
		t.Fatal("executor edge not dangling without stored executor target")
	}
	if edgeDangling("to-ops") {
		t.Fatal("ops-runner edge marked dangling (unguarded role)")
	}
	if edgeDangling("to-prose") {
		t.Fatal("prose-writer edge marked dangling (unguarded role)")
	}
	if len(view.Bare) != 4 {
		t.Fatalf("bare rows = %d, want 4", len(view.Bare))
	}
	if !view.Bare[0].Dangling {
		t.Fatalf("bare small -> decision:small not dangling: %+v", view.Bare[0])
	}
	if view.Bare[1].Dangling {
		t.Fatalf("bare medium -> ops-runner:small marked dangling: %+v", view.Bare[1])
	}
}
