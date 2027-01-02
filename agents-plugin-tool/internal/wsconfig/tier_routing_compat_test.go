package wsconfig

import (
	"encoding/json"
	"strings"
	"testing"
)

// legacyGroupBundles pairs names that bundles could take before their group
// existed with a packaged role now parented under that group.
var legacyGroupBundles = []struct{ group, role, size string }{
	{"triage", "ticket-selector", "small"},
	{"ops", "ops-runner", "small"},
	{"orchestrate", "ticket-handler", "large"},
	{"critique", "code-review-fit", "medium"},
	{"design", "mockup-writer", "medium"},
}

var legacyBundleShapes = map[string]string{
	"single": `{"harness":"claude","model":"legacy-m","effort":"high"}`,
	"sized":  `{"slots":{"small":{"harness":"claude","model":"legacy-s"},"medium":{"harness":"claude","model":"legacy-md"},"large":{"harness":"claude","model":"legacy-l"}}}`,
}

// T4 guard: a stored bundle named after a new group keeps loading. Direct
// tokens and stored pointers still select the bundle, while each packaged
// role keeps falling through its group, and the node itself resolves as the
// group.
func TestLegacyBundleNamedAfterANewGroupKeepsLoading(t *testing.T) {
	for _, c := range legacyGroupBundles {
		for shape, bundle := range legacyBundleShapes {
			raw := `{"nodes":{"mine":{"*":"` + c.group + `:*"},"pinned":{"*":"` + c.group + `:small"}},"bundles":{"` + c.group + `":` + bundle + `}}`
			g := groupGraph(t, raw)
			name := c.group + "/" + shape

			roleToken := c.role + ":" + c.size
			want := roleToken + " -> " + c.group + ":" + c.size + " -> " + c.size + " -> codex." + c.size
			if res := mustResolve(t, g, roleToken, "codex"); res.Trace() != want || res.Bundle != "" || !res.CallerFallthrough {
				t.Errorf("%s: packaged %s = %q bundle %q, want group fallthrough %q", name, roleToken, res.Trace(), res.Bundle, want)
			}
			if g.PointerSelectsBundle(c.role, "*") {
				t.Errorf("%s: packaged %s parent edge selects the legacy bundle", name, c.role)
			}
			for _, size := range TierSizes {
				res, err := g.ResolveNode(c.group, size, "codex")
				if err != nil || res.Bundle != "" || res.Trace() != c.group+":"+size+" -> "+size+" -> codex."+size {
					t.Errorf("%s: ResolveNode(%s) = %q bundle %q, %v", name, size, res.Trace(), res.Bundle, err)
				}
			}

			direct := mustResolve(t, g, c.group+":small", "codex")
			pinned := mustResolve(t, g, "pinned:large", "codex")
			stored := mustResolve(t, g, "mine:small", "codex")
			wantModel := "legacy-s"
			if shape == "single" {
				wantModel = "legacy-m"
				if res := mustResolve(t, g, c.group, "codex"); res.Bundle != c.group || res.Model != "legacy-m" {
					t.Errorf("%s: direct %s = %+v", name, c.group, res)
				}
			} else if _, err := g.Resolve(c.group, "codex"); err == nil || !strings.Contains(err.Error(), "concrete bundle size") {
				t.Errorf("%s: bare sized bundle token = %v", name, err)
			}
			for label, res := range map[string]TierResolution{"direct": direct, "stored pointer": stored, "pinned pointer": pinned} {
				if res.Bundle != c.group || res.Model != wantModel || res.Harness != "claude" {
					t.Errorf("%s: %s = %+v, want bundle %s model %s", name, label, res, c.group, wantModel)
				}
			}
			if !g.PointerSelectsBundle("mine", "*") {
				t.Errorf("%s: stored pointer mine -> %s:* does not select the bundle", name, c.group)
			}

			// A stored role override replaces the packaged parent: the same
			// text now names the bundle, as a stored pointer always could.
			g = groupGraph(t, `{"nodes":{"`+c.role+`":{"*":"`+c.group+`:*"}},"bundles":{"`+c.group+`":`+bundle+`}}`)
			if res := mustResolve(t, g, roleToken, "codex"); res.Bundle != c.group || res.Harness != "claude" {
				t.Errorf("%s: stored role override = %+v, want the bundle", name, res)
			}
			// Original roles retain their parent; newly added roles preserve
			// the stored user node's unspecified-size fallthrough.
			g = groupGraph(t, `{"nodes":{"`+c.role+`":{"xlarge":"codex.xlarge"}},"bundles":{"`+c.group+`":`+bundle+`}}`)
			wantTrace := roleToken + " -> " + c.group + ":" + c.size + " -> " + c.size + " -> pi." + c.size
			if tierRolesAfterBundles[c.role] {
				wantTrace = roleToken + " -> " + c.size + " -> pi." + c.size
			}
			if res := mustResolve(t, g, roleToken, "pi"); res.Bundle != "" || res.Trace() != wantTrace {
				t.Errorf("%s: per-size override moved the packaged parent: %q %+v", name, res.Trace(), res)
			}
		}
	}
}

// A stored node override and a bundle of the same name still refuse: the
// legacy bundle must be renamed before its group is overridden.
func TestStoredGroupOverrideBesideItsLegacyBundleRefuses(t *testing.T) {
	for _, c := range legacyGroupBundles {
		if _, err := ParseTierRouting([]byte(`{"nodes":{"` + c.group + `":{}},"bundles":{"` + c.group + `":{"harness":"codex","model":"m"}}}`)); err == nil || !strings.Contains(err.Error(), "both a node and a bundle") {
			t.Errorf("parse %s node+bundle = %v", c.group, err)
		}
		routing := TierRouting{
			Nodes:   map[string]map[string]string{c.group: {"*": "codex.*"}},
			Bundles: map[string]TierBundle{c.group: {Harness: "codex", Model: "m"}},
		}
		err := NewTierGraph(groupTierRoles, routing, nil, testHarnesses).Err()
		if err == nil || !strings.Contains(err.Error(), "rename the bundle") {
			t.Errorf("graph %s node+bundle = %v", c.group, err)
		}
	}
}

// Cycle analysis selects targets exactly as traversal does: a packaged parent
// edge is a node edge into its group, and a stored pointer of the same text
// is a bundle edge that closes no cycle.
func TestTierCycleAnalysisUsesTheSharedTargetSelection(t *testing.T) {
	bundle := `"bundles":{"design":{"harness":"claude","model":"m"}}`
	g := groupGraph(t, `{`+bundle+`}`)
	g.nodes["design"].pointers["*"] = "mockup-writer:*"
	if cycle := g.findCycle(sortedKeys(g.nodes)); strings.Join(cycle, " ") != "design mockup-writer design" {
		t.Fatalf("packaged parent cycle = %v", cycle)
	}
	g = groupGraph(t, `{"nodes":{"mockup-writer":{"*":"design:*"}},`+bundle+`}`)
	g.nodes["design"].pointers["*"] = "mockup-writer:*"
	if cycle := g.findCycle(sortedKeys(g.nodes)); cycle != nil {
		t.Fatalf("stored pointer to the legacy bundle reported cycle %v", cycle)
	}
	if err := g.validateTarget(tierTarget{kind: tierTargetNode, name: "design", size: "*"}, false, true); err != nil {
		t.Fatalf("packaged target into the group = %v", err)
	}
}

// A global legacy bundle reaches a project that stores its own routes, and a
// project save that leaves it alone validates; a project override of the
// group drops the inherited bundle as any stored project node does.
func TestGlobalLegacyGroupBundleInheritedByProject(t *testing.T) {
	opts := Options{ProjectRoot: t.TempDir(), ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
	r := NewResolver(opts, nil, nil, nil)
	global := `{"bundles":{"design":{"harness":"claude","model":"global-design"},"triage":{"harness":"claude","model":"global-triage"},"critique":{"slots":{"medium":{"harness":"claude","model":"global-critique"}}}}}`
	if err := r.SetStructured(ItemAgentTierRouting, json.RawMessage(global), ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	project := `{"nodes":{"mine":{"*":"design:*"},"pick":{"*":"triage:*"},"review":{"*":"critique:medium"}}}`
	if err := r.SetStructured(ItemAgentTierRouting, json.RawMessage(project), ScopeProject); err != nil {
		t.Fatal(err)
	}
	g, err := LoadTierGraph(opts, groupTierRoles, testHarnesses)
	if err != nil || g.Err() != nil {
		t.Fatalf("LoadTierGraph = %v, %v", err, g.Err())
	}
	if res := mustResolve(t, g, "mine:small", "codex"); res.Bundle != "design" || res.Model != "global-design" {
		t.Errorf("project pointer to inherited bundle = %+v", res)
	}
	if res := mustResolve(t, g, "reviewer:large", "codex"); res.Bundle != "critique" || res.Model != "global-critique" {
		t.Errorf("project review -> critique:medium = %+v", res)
	}
	if res := mustResolve(t, g, "pick:small", "codex"); res.Bundle != "triage" || res.Model != "global-triage" {
		t.Errorf("project pointer to inherited triage bundle = %+v", res)
	}
	for token, want := range map[string]string{
		"ticket-selector:small":  "ticket-selector:small -> triage:small -> small -> codex.small",
		"mockup-writer:medium":   "mockup-writer:medium -> design:medium -> medium -> codex.medium",
		"code-review-fit:medium": "code-review-fit:medium -> critique:medium -> medium -> codex.medium",
	} {
		if res := mustResolve(t, g, token, "codex"); res.Trace() != want || res.Bundle != "" {
			t.Errorf("%s = %q bundle %q, want %q", token, res.Trace(), res.Bundle, want)
		}
	}
	cfg, err := loadProjectConfig(opts)
	if err != nil {
		t.Fatal(err)
	}
	edited := mustRouting(t, `{"nodes":{"mine":{"*":"design:*"},"pick":{"*":"triage:*"},"review":{"*":"critique:medium"},"explore":{"*":"codex.*"}}}`)
	if err := CheckProjectTierRoutingWrite(opts, edited, groupTierRoles, testHarnesses, cfg); err != nil {
		t.Fatalf("unrelated project save = %v", err)
	}
	overridden := mustRouting(t, `{"nodes":{"design":{"*":"pi.*"},"mine":{"*":"design:*"},"triage":{"*":"pi.*"},"pick":{"*":"triage:*"}}}`)
	g = NewProjectTierGraph(groupTierRoles, overridden, mustRouting(t, global), nil, testHarnesses, nil)
	if g.Err() != nil {
		t.Fatalf("project group override beside global legacy bundle = %v", g.Err())
	}
	if res := mustResolve(t, g, "pick:small", "codex"); res.Bundle != "" || res.Harness != "pi" {
		t.Errorf("project-overridden triage = %+v, want the group", res)
	}
	if res := mustResolve(t, g, "mine:small", "codex"); res.Bundle != "" || res.Harness != "pi" {
		t.Errorf("project-overridden design = %+v, want the group", res)
	}
}

func TestProjectDanglingLegacyGroupBundleIsolation(t *testing.T) {
	for group := range tierGroupsAfterBundles {
		for _, bare := range []bool{false, true} {
			label := group + "/node"
			fragment, token := `"nodes":{"pending":{"*":"`+group+`"},"mine":{"*":"claude.*"}}`, "pending:small"
			if bare {
				label = group + "/bare"
				fragment, token = `"bare":{"large":"`+group+`"},"nodes":{"mine":{"*":"claude.*"}}`, "large"
			}
			t.Run(label, func(t *testing.T) {
				opts := Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
				routing := mustRouting(t, `{`+fragment+`}`)
				prior := Config{StructuredOverrides: map[string]json.RawMessage{ItemAgentTierRouting: json.RawMessage(`{` + fragment + `}`)}}
				global := mustRouting(t, `{"bundles":{"`+group+`":{"harness":"claude","model":"legacy"}}}`)
				for _, bundles := range []TierRouting{global, {}} {
					g := NewProjectTierGraph(groupTierRoles, routing, bundles, nil, testHarnesses, nil)
					if err := g.Err(); err != nil {
						t.Fatal(err)
					}
					if res := mustResolve(t, g, "mine:small", "codex"); res.Harness != "claude" {
						t.Fatalf("unrelated route = %+v", res)
					}
					_, err := g.Resolve(token, "codex")
					if len(bundles.Bundles) == 0 && (err == nil || !strings.Contains(err.Error(), group)) {
						t.Fatalf("missing bundle route = %v", err)
					}
					if len(bundles.Bundles) != 0 && err != nil {
						t.Fatal(err)
					}
				}
				if err := CheckProjectTierRoutingWrite(opts, routing, groupTierRoles, testHarnesses, prior); err != nil {
					t.Fatalf("retained save = %v", err)
				}
				routing.Nodes["unrelated"] = map[string]string{"*": "codex.*"}
				if err := CheckProjectTierRoutingWrite(opts, routing, groupTierRoles, testHarnesses, prior); err != nil {
					t.Fatalf("unrelated save = %v", err)
				}
				if err := CheckProjectTierRoutingWrite(opts, routing, groupTierRoles, testHarnesses, Config{}); err == nil {
					t.Fatal("accepted freshly authored unsized group target")
				}
				routing.Nodes[group] = map[string]string{}
				if err := NewProjectTierGraph(groupTierRoles, routing, TierRouting{}, nil, testHarnesses, nil).Err(); err == nil {
					t.Fatal("accepted unsized explicit node target")
				}
				if err := NewTierGraph(groupTierRoles, mustRouting(t, `{`+fragment+`}`), nil, testHarnesses).Err(); err == nil {
					t.Fatal("accepted unsized Global node target")
				}
			})
		}
	}
}

// Adding a packaged role must not make previously valid stored bundles unreadable.
func TestLegacyBundleNamedAfterNewRole(t *testing.T) {
	for _, role := range []string{"playbook-web-research", "ops-runner", "prose-writer", fileEditorTierRole, "review-router"} {
		parent := ""
		if role == "ops-runner" {
			parent = "ops:*"
		} else if role == "prose-writer" {
			parent = "design:*"
		} else if role == fileEditorTierRole {
			parent = "implement:*"
		} else if role == "review-router" {
			parent = "review:*"
		}
		roles := []TierRole{{Name: role, Parent: parent, Size: "small"}}
		for shape, bundle := range legacyBundleShapes {
			t.Run(role+"/"+shape, func(t *testing.T) {
				raw := `{"bundles":{"` + role + `":` + bundle + `},"nodes":{"mine":{"*":"` + role + `:*"}}}`
				opts := Options{ProjectRoot: t.TempDir(), ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
				r := NewResolver(opts, nil, nil, nil)
				if err := r.SetStructured(ItemAgentTierRouting, json.RawMessage(raw), ScopeGlobal); err != nil {
					t.Fatal(err)
				}
				g, err := LoadTierGraph(opts, roles, testHarnesses)
				if err != nil {
					t.Fatal(err)
				}
				if err := g.Err(); err != nil {
					t.Fatal(err)
				}
				if direct := mustResolve(t, g, role+":small", "codex"); direct.Bundle != role {
					t.Fatalf("direct token = %+v", direct)
				}
				res, err := g.ResolveNode(role, "small", "codex")
				if err != nil || res.Bundle != "" || !res.CallerFallthrough {
					t.Fatalf("role = %+v, %v", res, err)
				}
				if parent != "" && res.Trace() != role+":small -> "+strings.TrimSuffix(parent, "*")+"small -> small -> codex.small" {
					t.Fatalf("packaged parent = %q", res.Trace())
				}
				if res := mustResolve(t, g, "mine:small", "codex"); res.Bundle != role {
					t.Fatalf("stored pointer = %+v", res)
				}
				// Saving the loaded graph remains valid.
				routing := mustRouting(t, raw)
				if err := NewTierGraph(roles, routing, nil, testHarnesses).Err(); err != nil {
					t.Fatal(err)
				}
				saved, err := json.Marshal(routing)
				if err != nil {
					t.Fatal(err)
				}
				if err := r.SetStructured(ItemAgentTierRouting, json.RawMessage(saved), ScopeGlobal); err != nil {
					t.Fatal(err)
				}
				routing.Nodes[role] = map[string]string{"*": "codex.*"}
				err = NewTierGraph(roles, routing, nil, testHarnesses).Err()
				if err == nil || !strings.Contains(err.Error(), `built-in role "`+role+`"`) {
					t.Fatalf("collision = %v", err)
				}
			})
		}
	}
}

// A bundle, a user node or a legacy alias could already use the after-bundle
// role's name. Model old and new readers by varying only the packaged role
// inventory. Parameterized over the single-slot executor and the
// multi-slot file-editor; every pre-existing executor case is retained
// verbatim (same stored raws, inventories, and tokens).
func TestWhiteboardExecutorPreservesStoredRoutes(t *testing.T) {
	for _, tc := range []struct {
		name       string
		parent     string
		size       string
		singleSlot bool
	}{
		{"whiteboard-executor", "@lead.medium", "medium", true},
		{fileEditorTierRole, "implement:*", "small", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := tc.name
			roles := []TierRole{{Name: name, Parent: tc.parent, Size: tc.size}}
			for label, raw := range map[string]string{
				"bundle":       `{"bundles":{"` + name + `":` + legacyBundleShapes["single"] + `},"nodes":{"mine":{"*":"` + name + `:*"}}}`,
				"sized bundle": `{"bundles":{"` + name + `":` + legacyBundleShapes["sized"] + `},"nodes":{"mine":{"*":"` + name + `:*"}}}`,
				"partial node": `{"nodes":{"` + name + `":{"small":"pi.large"},"mine":{"*":"` + name + `:*"}}}`,
			} {
				t.Run(label, func(t *testing.T) {
					aliases := map[string]string{name + ":large": "pi.small"}
					routing := mustRouting(t, raw)
					old := NewTierGraph(nil, routing, aliases, testHarnesses)
					for _, inventory := range [][]TierRole{roles, nil, roles} {
						encoded, err := json.Marshal(routing)
						if err != nil {
							t.Fatal(err)
						}
						routing = mustRouting(t, string(encoded))
						g := NewTierGraph(inventory, routing, aliases, testHarnesses)
						if err := g.Err(); err != nil {
							t.Fatal(err)
						}
						for _, token := range []string{name + ":small", name + ":medium", name + ":large", "mine:medium"} {
							want, err := old.Resolve(token, "codex", "claude")
							if err != nil {
								t.Fatal(err)
							}
							got, err := g.Resolve(token, "codex", "claude")
							// Single-slot (6181): a packaged executor ignores the legacy
							// per-size selector and falls through; the pre-role user node
							// (nil inventory) keeps it. Stored text is unchanged either way.
							// The multi-slot file-editor keeps the per-size selector
							// in both readers, so it shares the old reader's trace.
							if tc.singleSlot && label == "partial node" && token == name+":small" && inventory != nil {
								if err != nil || got.Harness != "codex" || got.Size != "small" || got.Bundle != "" || !got.CallerFallthrough {
									t.Errorf("%s packaged resolved to %+v, %v, want caller fallthrough", token, got, err)
								}
								continue
							}
							if err != nil || got.Trace() != want.Trace() || got.Bundle != want.Bundle || got.Model != want.Model || got.Harness != want.Harness || got.Size != want.Size {
								t.Errorf("%s resolved to %+v, %v, want %+v", token, got, err, want)
							}
						}
					}
				})
			}
		})
	}
}

func TestWhiteboardExecutorProjectPointers(t *testing.T) {
	// Parameterized over the single-slot executor (@lead.medium fallback)
	// and the multi-slot file-editor (implement:small fallback); every
	// pre-existing executor pointer shape is retained for both roles.
	for _, tc := range []struct {
		name     string
		parent   string
		size     string
		guidance string
	}{
		{"whiteboard-executor", "@lead.medium", "medium", "@lead.medium"},
		{fileEditorTierRole, "implement:*", "small", "implement:small"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := tc.name
			roles := []TierRole{{Name: name, Parent: tc.parent, Size: tc.size}}
			for _, raw := range []string{
				`{"nodes":{"mine":{"*":"` + name + `:` + tc.size + `"}}}`,
				`{"nodes":{"mine":{"*":"` + name + `:*"}}}`,
				`{"bare":{"` + tc.size + `":"` + name + `:` + tc.size + `"}}`,
			} {
				t.Run(raw, func(t *testing.T) {
					opts := Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
					routing := mustRouting(t, raw)
					check := func(prior string) error {
						cfg := Config{StructuredOverrides: map[string]json.RawMessage{ItemAgentTierRouting: json.RawMessage(prior)}}
						return CheckProjectTierRoutingWrite(opts, routing, roles, testHarnesses, cfg)
					}
					for _, prior := range []string{"{}", `{"nodes":{"` + name + `":{},"mine":{"*":"` + name + `:` + tc.size + `"}}}`} {
						if err := check(prior); err == nil || !strings.Contains(err.Error(), tc.guidance) {
							t.Fatalf("missing target accepted or no guidance, prior %s, err %v", prior, err)
						}
					}
					if routing.Nodes == nil {
						routing.Nodes = map[string]map[string]string{}
					}
					routing.Nodes["unrelated"] = map[string]string{"*": "pi.*"}
					if err := check(raw); err != nil {
						t.Fatalf("unrelated edit with dangling reference: %v", err)
					}
					token := "mine:" + tc.size
					if len(routing.Bare) != 0 {
						token = tc.size
					}
					g := NewProjectTierGraph(roles, routing, TierRouting{}, nil, testHarnesses, nil)
					if _, err := g.Resolve(token, "codex", "claude"); err == nil || !strings.Contains(err.Error(), name) {
						t.Fatalf("dangling %s redirected to the packaged role: %v", token, err)
					}
					global := mustRouting(t, `{"bundles":{"`+name+`":`+legacyBundleShapes["single"]+`}}`)
					g = NewProjectTierGraph(roles, routing, global, nil, testHarnesses, nil)
					if got := mustResolve(t, g, token, "codex"); got.Bundle != name {
						t.Fatalf("inherited bundle lost: %+v", got)
					}
				})
			}
		})
	}
}
