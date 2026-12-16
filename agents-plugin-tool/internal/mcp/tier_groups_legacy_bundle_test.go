package mcp

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
)

// legacyDesignBundleRouting is a global value stored before design became a
// built-in group: a bundle named design and a stored pointer into it.
const legacyDesignBundleRouting = `{"nodes":{"mine":{"*":"design:*"}},"bundles":{"design":{"harness":"claude","model":"legacy-design"}}}`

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

// config.tune keeps a legacy bundle through unrelated global and project
// saves while the packaged role still selects its group.
func TestConfigTuneKeepsALegacyGroupBundleThroughUnrelatedSaves(t *testing.T) {
	for _, tc := range []struct{ group, role, size string }{
		{"design", "mockup-writer", "medium"},
		{"design", "prose-writer", "medium"},
		{"triage", "ticket-selector", "small"},
		{"ops", "ops-runner", "small"},
	} {
		t.Run(tc.group, func(t *testing.T) {
			playbook := "---\nkind: render\nrole: worker\ntier: " + tc.size + "\ntier-role: " + tc.role + "\ntier-parent: " + tc.group + ":*\n---\nWork.\n"
			useResourceFixture(t, buildTestRsrcTree(t, map[string]string{"legacy-pb/legacy-pb.md": playbook}))
			f := daemonRenderFixture(t)
			initializePi(t, f.s)
			bundle := `"bundles":{"` + tc.group + `":{"harness":"claude","model":"legacy-model"}}`
			seedTierRouting(t, f.s.configOptions(), wsconfig.ScopeGlobal, `{`+bundle+`}`)
			unrelated := jsonObject(t, `{"nodes":{"mine":{"*":"`+tc.group+`:*"},"explore":{"*":"codex.*"}},`+bundle+`}`)
			text, isErr := tuneRouting(t, f, 1, unrelated, nil)
			if isErr {
				t.Fatalf("unrelated global save refused: %s", text)
			}
			for _, want := range []string{
				"trace: " + tc.role + ":" + tc.size + " -> " + tc.group + ":" + tc.size + " -> " + tc.size + " -> pi." + tc.size + "\n",
				"trace: mine:small -> " + tc.group + ":small\n",
			} {
				if !strings.Contains(text, want) {
					t.Errorf("global save echo lacks %q:\n%s", want, text)
				}
			}
			if got := storedRouting(t, f); !strings.Contains(got, `"legacy-model"`) || !strings.Contains(got, `"explore"`) {
				t.Fatalf("stored global = %s", got)
			}
			text, isErr = tuneRouting(t, f, 2, jsonObject(t, `{"nodes":{"mine":{"*":"`+tc.group+`:small"}}}`), map[string]any{"scope": "project"})
			if isErr || !strings.Contains(text, "trace: mine:small -> "+tc.group+":small\n") {
				t.Fatalf("project save inheriting the legacy bundle: error %v, %s", isErr, text)
			}
			graph, err := f.s.tierGraph(f.s.configOptions())
			if err != nil || graph.Err() != nil {
				t.Fatalf("effective project graph: %v, %v", err, graph.Err())
			}
			if res, err := graph.Resolve(tc.role+":"+tc.size, "pi"); err != nil || res.Bundle != "" || res.Trace() != tc.role+":"+tc.size+" -> "+tc.group+":"+tc.size+" -> "+tc.size+" -> pi."+tc.size {
				t.Errorf("project packaged role = %+v, %v", res, err)
			}
			if res, err := graph.Resolve("mine:large", "pi"); err != nil || res.Bundle != tc.group || res.Model != "legacy-model" {
				t.Errorf("project mine:large = %+v, %v", res, err)
			}
			text, isErr = tuneRouting(t, f, 3, jsonObject(t, `{"nodes":{"`+tc.group+`":{"*":"codex.*"}},`+bundle+`}`), nil)
			if !isErr || !strings.Contains(text, "both a node and a bundle") {
				t.Fatalf("group override beside the bundle = error %v: %s", isErr, text)
			}
		})
	}
}

// The dashboard's save rule accepts the same unrelated global and project
// saves over a stored legacy bundle.
func TestDashboardSettingsSaveKeepsALegacyGroupBundle(t *testing.T) {
	rsrc, opts := dashboardTierFixture(t)
	seedTierRouting(t, opts, wsconfig.ScopeGlobal, `{"bundles":{"critique":{"slots":{"medium":{"harness":"claude","model":"legacy-critique"}}},"orchestrate":{"harness":"codex","model":"legacy-orchestrate"},"triage":{"harness":"claude","model":"legacy-triage"}}}`)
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
	if err := save(wsconfig.ScopeGlobal, `{"nodes":{"implement":{"*":"codex.*"},"review":{"*":"critique:medium"}},"bundles":{"critique":{"slots":{"medium":{"harness":"claude","model":"legacy-critique"}}},"orchestrate":{"harness":"codex","model":"legacy-orchestrate"},"triage":{"harness":"claude","model":"legacy-triage"}}}`); err != nil {
		t.Fatalf("unrelated dashboard global save: %v", err)
	}
	if err := save(wsconfig.ScopeProject, `{"nodes":{"lead":{"*":"orchestrate"},"pick":{"*":"triage:*"},"review":{"*":"critique:medium"}}}`); err != nil {
		t.Fatalf("unrelated dashboard project save: %v", err)
	}
	if err := save(wsconfig.ScopeGlobal, `{"nodes":{"critique":{}},"bundles":{"critique":{"harness":"claude","model":"m"}}}`); err == nil {
		t.Fatal("dashboard stored critique override beside its bundle")
	}
	if err := save(wsconfig.ScopeGlobal, `{"nodes":{"triage":{}},"bundles":{"triage":{"harness":"claude","model":"m"}}}`); err == nil {
		t.Fatal("dashboard stored triage override beside its bundle")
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
		"pick:small":             "legacy-triage",
		"ticket-selector:small":  "",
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

// A Global pointer to an unstored role invalidates the entire graph for
// readers predating the role. Exercise both save surfaces and reopen the
// last accepted configuration with and without the packaged role.
func TestWhiteboardExecutorRoutingWrites(t *testing.T) {
	const linked = `{"nodes":{"mine":{"*":"whiteboard-executor:medium"},"whiteboard-executor":{"*":"@lead.medium"}}}`
	const dangling = `{"nodes":{"mine":{"*":"whiteboard-executor:medium"}}}`
	for _, surface := range []string{"config.tune", "dashboard"} {
		t.Run(surface, func(t *testing.T) {
			root, opts := dashboardTierFixture(t)
			roles, err := packagedTierRoles(root)
			if err != nil {
				t.Fatal(err)
			}
			var save func(string) error
			if surface == "config.tune" {
				f := daemonRenderFixture(t)
				opts = f.s.configOptions()
				save = func(raw string) error {
					if text, refused := tuneRouting(t, f, 1, jsonObject(t, raw), nil); refused {
						return errors.New(text)
					}
					return nil
				}
			} else {
				catalog, err := DashboardConfigCatalog("ws")
				if err != nil {
					t.Fatal(err)
				}
				save = func(raw string) error {
					m, err := catalog.Validate(wsconfig.ScopeGlobal, wsconfigservice.Operation{Key: wsconfig.ItemAgentTierRouting, Action: "set", Value: jsonObject(t, raw)})
					if err != nil {
						return err
					}
					return m.Apply(wsconfig.ScopeGlobal, opts, "", nil)
				}
			}
			if err := save(dangling); err == nil || !strings.Contains(err.Error(), "@lead.medium") {
				t.Fatalf("dangling reference: %v", err)
			}
			if err := save(linked); err != nil {
				t.Fatal(err)
			}
			if err := save(dangling); err == nil {
				t.Fatal("removed a referenced executor node")
			}
			old := slices.DeleteFunc(slices.Clone(roles), func(role wsconfig.TierRole) bool { return role.Name == whiteboardExecutorPlaybook })
			for _, inventory := range [][]wsconfig.TierRole{old, roles} {
				g, err := wsconfig.LoadTierGraph(opts, inventory, nil)
				if err != nil {
					t.Fatal(err)
				}
				res, err := g.Resolve("mine:small", "codex", "claude")
				if err != nil || res.Harness != "claude" || res.Size != "medium" {
					t.Fatalf("reopened route = %+v, %v", res, err)
				}
			}
		})
	}
}
