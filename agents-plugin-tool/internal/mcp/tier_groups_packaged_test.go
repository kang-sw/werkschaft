package mcp

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// packagedTierGroupMapping is the built-in group every routed packaged
// playbook role points to by default; the internal supervisor and compaction
// stages point to none.
var packagedTierGroupMapping = map[string][]string{
	"explore":     {"playbook-explore", "reference-discovery", "wsflow-guide", "whiteboard-explore"},
	"triage":      {"ticket-selector", "review-router", "ticket-batch-selector", "ticket-classifier"},
	"implement":   {"implementer", "delegate-implementer", "ticket-worker", "file-editor"},
	"orchestrate": {"ticket-worker-elevated", "ticket-handler", "ship-handler", "review-handler"},
	"review":      {"code-review-integration", "reviewer", "code-review-correctness", "code-review-performance", "code-review-lite", "code-review-test", "ticket-fact-populator", "ticket-reviewer-completeness"},
	"critique":    {"ticket-reviewer-design", "code-review-fit", "fresh-reader-audit", "fresh-read-doc-auditor"},
	"design":      {"mockup-writer", "prose-writer"},
	"ops":         {"ops-runner"},
}

// Group-routed roles inherit the caller's bare size. The board executor
// points directly to the lead's medium slot outside those eight groups.
func TestPackagedTierRolesUseTheEightGroups(t *testing.T) {
	rsrc, _ := dashboardTierFixture(t)
	roles, err := packagedTierRoles(rsrc)
	if err != nil {
		t.Fatal(err)
	}
	parents := map[string]string{}
	for _, role := range roles {
		parents[role.Name] = role.Parent
	}
	routed := 0
	for _, group := range wsconfig.TierGroups {
		members, ok := packagedTierGroupMapping[group]
		if !ok {
			t.Fatalf("group %s has no mapping row", group)
		}
		for _, name := range members {
			routed++
			if got := parents[name]; got != group+":*" {
				t.Errorf("%s parent = %q, want %s:*", name, got, group)
			}
		}
	}
	if len(packagedTierGroupMapping) != 8 || len(packagedTierGroupMapping) != len(wsconfig.TierGroups) || routed != 31 {
		t.Fatalf("mapping covers %d groups and %d roles, want 8 and 31", len(packagedTierGroupMapping), routed)
	}
	if got := parents[whiteboardExecutorPlaybook]; got != "@lead.medium" {
		t.Fatalf("executor parent = %q, want @lead.medium", got)
	}
	routed++
	for name, parent := range parents {
		if parent == "" {
			if !slices.Contains([]string{"compaction-summary", "worker-supervisor-alert", "worker-supervisor-triage", "playbook-web-research", wsconfig.DecisionTierRole, wsconfig.PrepareTierRole}, name) {
				t.Errorf("%s has no parent", name)
			}
			routed++
		}
	}
	if routed != len(roles) {
		t.Errorf("%d packaged roles, %d accounted for", len(roles), routed)
	}

	graph := wsconfig.NewTierGraph(roles, wsconfig.TierRouting{}, nil, nil)
	if err := graph.Err(); err != nil {
		t.Fatal(err)
	}
	for _, lead := range []string{"claude", "codex"} {
		res, err := graph.Resolve(whiteboardExecutorPlaybook+":medium", "pi", lead)
		if err != nil || res.Harness != lead || res.Size != "medium" || res.CallerFallthrough {
			t.Errorf("executor on lead %s = %+v, %v", lead, res, err)
		}
	}
	for group, members := range packagedTierGroupMapping {
		for _, name := range members {
			res, err := graph.Resolve(name+":medium", "codex")
			if err != nil {
				t.Fatal(err)
			}
			if want := name + ":medium -> " + group + ":medium -> medium -> codex.medium"; res.Trace() != want {
				t.Errorf("trace = %q, want %q", res.Trace(), want)
			}
		}
	}
}

// Re-pointing implement or review in the packaged graph keeps the roles that
// moved out of them on the caller: orchestrate and design after implement,
// critique after review.
func TestPackagedTierGroupOverridesStayInTheirGroup(t *testing.T) {
	rsrc, _ := dashboardTierFixture(t)
	roles, err := packagedTierRoles(rsrc)
	if err != nil {
		t.Fatal(err)
	}
	for moved, groups := range map[string][]string{
		`{"nodes":{"explore":{"*":"codex.*"}}}`:                                                         {"explore"},
		`{"nodes":{"ops":{"*":"codex.*"}}}`:                                                             {"ops"},
		`{"nodes":{"triage":{"*":"codex.*"}}}`:                                                          {"triage"},
		`{"nodes":{"implement":{"*":"codex.*"}}}`:                                                       {"implement"},
		`{"nodes":{"review":{"*":"codex.*"}}}`:                                                          {"review"},
		`{"nodes":{"orchestrate":{"*":"codex.*"},"critique":{"*":"codex.*"},"design":{"*":"codex.*"}}}`: {"orchestrate", "critique", "design"},
	} {
		routing, err := wsconfig.ParseTierRouting(json.RawMessage(moved))
		if err != nil {
			t.Fatal(err)
		}
		graph := wsconfig.NewTierGraph(roles, routing, nil, nil)
		for group, members := range packagedTierGroupMapping {
			want := "claude"
			if slices.Contains(groups, group) {
				want = "codex"
			}
			for _, name := range members {
				res, err := graph.Resolve(name+":large", "claude")
				if err != nil {
					t.Fatal(err)
				}
				if res.Harness != want {
					t.Errorf("%s: %s -> %s, want %s", moved, name, res.Harness, want)
				}
			}
		}
	}
}

// The discovery catalog must expose the packaged integration role's routing.
func TestPackagedIntegrationConfigListReviewRouting(t *testing.T) {
	t.Setenv("WS_RSRC_DEV_CHECKOUT", "") // Exercise the embedded package, not the single-role test tree.
	f := daemonRenderFixture(t)
	resp := callRaw(t, f, 1, "config.list", map[string]any{"format": "json"})
	if toolIsError(t, resp) {
		t.Fatal(toolText(t, resp))
	}
	knob := requireTuningKnob(t, parseTuningCatalogResponse(t, resp), wsconfig.ItemAgentTierRouting)
	raw, err := json.Marshal(knob.Current)
	if err != nil {
		t.Fatal(err)
	}
	var current tierRoutingCurrent
	if err := json.Unmarshal(raw, &current); err != nil {
		t.Fatal(err)
	}
	for _, node := range current.Nodes {
		if node.Name == "code-review-integration" {
			if node.Pointers["*"] != "review:*" {
				t.Fatalf("integration routing = %+v", node)
			}
			return
		}
	}
	t.Fatal("integration role missing from config.list")
}
