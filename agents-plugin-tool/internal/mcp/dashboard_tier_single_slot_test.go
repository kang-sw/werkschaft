package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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

// seedDashboardStoredRouting writes raw directly into the fixture's global
// config file, bypassing the structured writer so malformed and legacy-only
// values can be staged exactly as stored.
func seedDashboardStoredRouting(t *testing.T, opts wsconfig.Options, raw string) {
	t.Helper()
	path, err := wsconfig.GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	doc := wsconfig.Config{StructuredOverrides: map[string]json.RawMessage{wsconfig.ItemAgentTierRouting: json.RawMessage(raw)}}
	encoded, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	wsconfig.InvalidatePath(path)
}

func assertSingleRouteParseError(t *testing.T, view dashboardTierView) {
	t.Helper()
	if view.Error == "" || !strings.Contains(view.Error, "tiny") {
		t.Fatalf("view error = %q, want parse error naming selector tiny", view.Error)
	}
	if len(view.Routing.Nodes) != 0 {
		t.Fatalf("routing = %+v, want zero graph kept for legacy rendering", view.Routing)
	}
	decision := tierViewNode(t, view, wsconfig.DecisionTierRole)
	if len(decision.Routes) != 4 {
		t.Fatalf("decision legacy routes = %d, want 4 preserved", len(decision.Routes))
	}
	for name, tokenSize := range map[string]string{
		wsconfig.DecisionTierRole: "decision:small",
		"whiteboard-executor":     "whiteboard-executor:medium",
	} {
		route := tierViewNode(t, view, name).SingleRoute
		if route == nil {
			t.Fatalf("%s single_route nil on parse error", name)
		}
		if route.Error != view.Error || route.Model != "" || route.Harness != "" || route.Bundle != "" || route.BindingError != "" {
			t.Fatalf("%s single_route = %+v, want only token/size and the parse error (no binding lookup)", name, route)
		}
		if route.Token != tokenSize {
			t.Fatalf("%s single_route token = %q, want %q", name, route.Token, tokenSize)
		}
	}
}

// A value that does not parse renders the zero graph for legacy fields,
// but single_route must carry the parse error rather than resolving the
// explicit decision (or any single-slot role) to a default model.
func TestDashboardTierSingleSlotMalformedParseErrorPropagatesToSingleRoute(t *testing.T) {
	malformed := json.RawMessage(`{"nodes":{"decision":{"tiny":"codex.large"}}}`)

	// Malformed draft.
	rsrc, opts := dashboardTierFixture(t)
	view, err := dashboardTierRoutingScopedViewForLead(rsrc, opts, wsconfig.ScopeGlobal, malformed, "codex", "codex", nil)
	if err != nil {
		t.Fatal(err)
	}
	assertSingleRouteParseError(t, view)

	// Malformed stored value.
	rsrc, opts = dashboardTierFixture(t)
	seedDashboardStoredRouting(t, opts, string(malformed))
	view, err = dashboardTierRoutingScopedViewForLead(rsrc, opts, wsconfig.ScopeGlobal, nil, "codex", "codex", nil)
	if err != nil {
		t.Fatal(err)
	}
	assertSingleRouteParseError(t, view)
}

// A draft preview reports the save's single-slot authoring error for a
// newly authored per-size selector, while an unchanged selector against
// the stored prior (global, or inherited global for a Project first edit)
// is retained, and a stored legacy value is never re-judged.
func TestDashboardTierSingleSlotDraftAuthoringErrorMirrorsSave(t *testing.T) {
	// Newly authored selector against an empty prior.
	rsrc, opts := dashboardTierFixture(t)
	view, err := dashboardTierRoutingScopedViewForLead(rsrc, opts, wsconfig.ScopeGlobal, json.RawMessage(`{"nodes":{"decision":{"small":"claude.large"}}}`), "codex", "codex", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(view.Error, "single-slot role") || !strings.Contains(view.Error, wsconfig.DecisionTierRole) {
		t.Fatalf("new selector draft error = %q, want single-slot authoring error", view.Error)
	}

	// Unchanged existing selector carried into a Global draft.
	rsrc, opts = dashboardTierFixture(t)
	seedDashboardStoredRouting(t, opts, `{"nodes":{"decision":{"small":"claude.large"}}}`)
	view, err = dashboardTierRoutingScopedViewForLead(rsrc, opts, wsconfig.ScopeGlobal, json.RawMessage(`{"nodes":{"decision":{"*":"codex.small","small":"claude.large"}}}`), "codex", "codex", nil)
	if err != nil {
		t.Fatal(err)
	}
	if view.Error != "" {
		t.Fatalf("unchanged legacy draft error: %s", view.Error)
	}
	// The stored legacy value itself renders without an authoring error.
	view, err = dashboardTierRoutingScopedViewForLead(rsrc, opts, wsconfig.ScopeGlobal, nil, "codex", "codex", nil)
	if err != nil {
		t.Fatal(err)
	}
	if view.Error != "" {
		t.Fatalf("stored legacy view error: %s", view.Error)
	}
	// Project first edit: the inherited Global selector is unchanged when
	// carried verbatim and newly authored when changed. The Project file
	// stores nothing in this fixture.
	view, err = dashboardTierRoutingScopedViewForLead(rsrc, opts, wsconfig.ScopeProject, json.RawMessage(`{"nodes":{"decision":{"small":"claude.large"}}}`), "codex", "codex", nil)
	if err != nil {
		t.Fatal(err)
	}
	if view.Error != "" {
		t.Fatalf("inherited unchanged project draft error: %s", view.Error)
	}
	view, err = dashboardTierRoutingScopedViewForLead(rsrc, opts, wsconfig.ScopeProject, json.RawMessage(`{"nodes":{"decision":{"small":"codex.large"}}}`), "codex", "codex", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(view.Error, "single-slot role") {
		t.Fatalf("changed inherited project draft error = %q, want single-slot authoring error", view.Error)
	}
}
