package mcp

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
)

// legacyDesignBundleRouting is a global value stored before design became a
// built-in group: a bundle named design and a stored pointer into it.
const legacyDesignBundleRouting = `{"nodes":{"mine":{"*":"design:*"}},"bundles":{"design":{"harness":"claude","model":"legacy-design"}}}`

const legacyDesignPlaybook = `---
kind: render
role: worker
tier: medium
tier-role: mockup-writer
tier-parent: design:*
---
# Mockup

Draw.
`

func seedTierRouting(t *testing.T, opts wsconfig.Options, scope wsconfig.Scope, raw string) {
	t.Helper()
	resolver := wsconfig.NewResolver(opts, nil, nil, nil)
	if err := resolver.SetStructured(wsconfig.ItemAgentTierRouting, json.RawMessage(raw), scope); err != nil {
		t.Fatal(err)
	}
}

func jsonObject(t *testing.T, raw string) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// config.tune keeps a stored legacy design bundle through unrelated global
// and project saves, traces the packaged role through its group, and still
// refuses a design override stored beside the bundle.
func TestConfigTuneKeepsALegacyGroupBundleThroughUnrelatedSaves(t *testing.T) {
	useResourceFixture(t, buildTestRsrcTree(t, map[string]string{"mockup-pb/mockup-pb.md": legacyDesignPlaybook}))
	f := daemonRenderFixture(t)
	initializePi(t, f.s)
	seedTierRouting(t, f.s.configOptions(), wsconfig.ScopeGlobal, legacyDesignBundleRouting)

	unrelated := jsonObject(t, `{"nodes":{"mine":{"*":"design:*"},"explore":{"*":"codex.*"}},"bundles":{"design":{"harness":"claude","model":"legacy-design"}}}`)
	text, isErr := tuneRouting(t, f, 1, unrelated, nil)
	if isErr {
		t.Fatalf("unrelated global save refused: %s", text)
	}
	for _, want := range []string{
		"trace: mockup-writer:medium -> design:medium -> medium -> pi.medium\n",
		"trace: mine:small -> design:small\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("global save echo lacks %q:\n%s", want, text)
		}
	}
	if got := storedRouting(t, f); !strings.Contains(got, `"legacy-design"`) || !strings.Contains(got, `"explore"`) {
		t.Fatalf("stored global = %s", got)
	}

	text, isErr = tuneRouting(t, f, 2, jsonObject(t, `{"nodes":{"mine":{"*":"design:small"}}}`), map[string]any{"scope": "project"})
	if isErr {
		t.Fatalf("project save inheriting the legacy bundle refused: %s", text)
	}
	if !strings.Contains(text, "trace: mine:small -> design:small\n") {
		t.Errorf("project save echo:\n%s", text)
	}
	graph, err := f.s.tierGraph(f.s.configOptions())
	if err != nil || graph.Err() != nil {
		t.Fatalf("effective project graph: %v, %v", err, graph.Err())
	}
	if res, err := graph.Resolve("mockup-writer:medium", "pi"); err != nil || res.Bundle != "" || res.Trace() != "mockup-writer:medium -> design:medium -> medium -> pi.medium" {
		t.Errorf("project mockup-writer:medium = %+v, %v", res, err)
	}
	if res, err := graph.Resolve("mine:large", "pi"); err != nil || res.Bundle != "design" || res.Model != "legacy-design" {
		t.Errorf("project mine:large = %+v, %v", res, err)
	}

	text, isErr = tuneRouting(t, f, 3, jsonObject(t, `{"nodes":{"design":{"*":"codex.*"}},"bundles":{"design":{"harness":"claude","model":"legacy-design"}}}`), nil)
	if !isErr || !strings.Contains(text, "both a node and a bundle") {
		t.Fatalf("design override beside the bundle = error %v: %s", isErr, text)
	}
}

// The dashboard's save rule accepts the same unrelated global and project
// saves over a stored legacy bundle.
func TestDashboardSettingsSaveKeepsALegacyGroupBundle(t *testing.T) {
	rsrc, opts := dashboardTierFixture(t)
	seedTierRouting(t, opts, wsconfig.ScopeGlobal, `{"bundles":{"critique":{"slots":{"medium":{"harness":"claude","model":"legacy-critique"}}},"orchestrate":{"harness":"codex","model":"legacy-orchestrate"}}}`)
	catalog, err := DashboardConfigCatalog("ws")
	if err != nil {
		t.Fatal(err)
	}
	save := func(scope wsconfig.Scope, raw string) error {
		m, err := catalog.Validate(scope, wsconfigservice.Operation{Key: wsconfig.ItemAgentTierRouting, Action: "set", Value: jsonObject(t, raw)})
		if err != nil {
			return err
		}
		return m.Apply(scope, opts, "", nil)
	}
	if err := save(wsconfig.ScopeGlobal, `{"nodes":{"implement":{"*":"codex.*"},"review":{"*":"critique:medium"}},"bundles":{"critique":{"slots":{"medium":{"harness":"claude","model":"legacy-critique"}}},"orchestrate":{"harness":"codex","model":"legacy-orchestrate"}}}`); err != nil {
		t.Fatalf("unrelated dashboard global save: %v", err)
	}
	if err := save(wsconfig.ScopeProject, `{"nodes":{"lead":{"*":"orchestrate"},"review":{"*":"critique:medium"}}}`); err != nil {
		t.Fatalf("unrelated dashboard project save: %v", err)
	}
	if err := save(wsconfig.ScopeGlobal, `{"nodes":{"critique":{}},"bundles":{"critique":{"harness":"claude","model":"m"}}}`); err == nil {
		t.Fatal("dashboard stored critique override beside its bundle")
	}
	roles, err := packagedTierRoles(rsrc)
	if err != nil {
		t.Fatal(err)
	}
	graph, err := wsconfig.LoadTierGraph(opts, roles, nil)
	if err != nil || graph.Err() != nil {
		t.Fatalf("saved graph: %v, %v", err, graph.Err())
	}
	for token, want := range map[string]string{
		"lead:small":             "legacy-orchestrate",
		"reviewer:large":         "legacy-critique",
		"ticket-handler:large":   "",
		"code-review-fit:medium": "",
	} {
		res, err := graph.Resolve(token, "codex")
		if err != nil || res.Model != want || (want == "") != (res.Bundle == "") {
			t.Errorf("%s = %+v, %v; want model %q", token, res, err, want)
		}
	}
}

// Node inspection follows the graph's target selection: the packaged parent
// edge reaches the design group and its card resolves the group, while the
// stored pointer is a bundle edge into the legacy bundle.
func TestDashboardTierViewSeparatesAGroupFromItsLegacyBundle(t *testing.T) {
	rsrc, opts := dashboardTierFixture(t)
	seedTierRouting(t, opts, wsconfig.ScopeGlobal, legacyDesignBundleRouting)
	check := func(view dashboardTierView, label string) {
		t.Helper()
		if view.Error != "" {
			t.Fatalf("%s: view error %s", label, view.Error)
		}
		role := tierViewNode(t, view, "mockup-writer")
		if e := role.Edges[0]; e.Kind != "node" || e.To != "design" || e.Dangling {
			t.Errorf("%s: packaged edge = %+v", label, e)
		}
		if role.Depth != 2 {
			t.Errorf("%s: mockup-writer depth = %d", label, role.Depth)
		}
		if r := tierViewRoute(t, role, "medium"); r.Bundle != "" || r.Trace != "mockup-writer:medium -> design:medium -> medium -> codex.medium" {
			t.Errorf("%s: mockup-writer:medium = %+v", label, r)
		}
		mine := tierViewNode(t, view, "mine")
		if e := mine.Edges[0]; e.Kind != "bundle" || e.To != "design" || e.Dangling {
			t.Errorf("%s: stored edge = %+v", label, e)
		}
		if r := tierViewRoute(t, mine, "small"); r.Bundle != "design" || r.Model != "legacy-design" {
			t.Errorf("%s: mine:small = %+v", label, r)
		}
		group := tierViewNode(t, view, "design")
		if group.Kind != wsconfig.TierNodeGroup || group.ShadowsGlobalBundle || !slices.Contains(group.Inbound, "mockup-writer *") || slices.Contains(group.Inbound, "mine *") {
			t.Errorf("%s: design group = %+v", label, group)
		}
		for _, size := range wsconfig.TierSizes {
			if r := tierViewRoute(t, group, size); r.Bundle != "" || r.Trace != "design:"+size+" -> "+size+" -> codex."+size {
				t.Errorf("%s: design card %s = %+v", label, size, r)
			}
		}
		var bundle *dashboardTierBundle
		for i := range view.Bundles {
			if view.Bundles[i].Name == "design" {
				bundle = &view.Bundles[i]
			}
		}
		if bundle == nil || !slices.Contains(bundle.Inbound, "mine *") || slices.Contains(bundle.Inbound, "mockup-writer *") || bundle.Route.Model != "legacy-design" {
			t.Errorf("%s: design bundle = %+v", label, bundle)
		}
	}
	view, err := dashboardTierRoutingView(rsrc, opts, nil, "codex", nil)
	if err != nil {
		t.Fatal(err)
	}
	check(view, "global")

	// A project that stores its own routes inherits the global legacy bundle.
	seedTierRouting(t, opts, wsconfig.ScopeProject, `{"nodes":{"mine":{"*":"design:*"},"explore":{"*":"codex.*"}}}`)
	view, err = dashboardTierRoutingScopedView(rsrc, opts, wsconfig.ScopeProject, nil, "codex", nil)
	if err != nil {
		t.Fatal(err)
	}
	check(view, "project")
}
