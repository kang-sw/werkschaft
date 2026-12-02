package wsconfig

import (
	"slices"
	"strings"
	"testing"
)

// groupTierRoles has one role under each built-in group, shaped like the
// packaged roles that moved into orchestrate, critique, and design.
var groupTierRoles = []TierRole{
	{Name: "playbook-explore", Parent: "explore:*", Size: "small"},
	{Name: "ticket-worker", Parent: "implement:*", Size: "medium"},
	{Name: "ticket-handler", Parent: "orchestrate:*", Size: "large"},
	{Name: "reviewer", Parent: "review:*", Size: "large"},
	{Name: "code-review-fit", Parent: "critique:*", Size: "medium"},
	{Name: "mockup-writer", Parent: "design:*", Size: "medium"},
}

func groupGraph(t *testing.T, raw string) *TierGraph {
	t.Helper()
	g := NewTierGraph(groupTierRoles, mustRouting(t, raw), nil, testHarnesses)
	if err := g.Err(); err != nil {
		t.Fatalf("graph %s invalid: %v", raw, err)
	}
	return g
}

func TestTierGroupsAreTheSixBuiltInGroups(t *testing.T) {
	want := []string{"explore", "implement", "orchestrate", "review", "critique", "design"}
	if !slices.Equal(TierGroups, want) {
		t.Fatalf("TierGroups = %v, want %v", TierGroups, want)
	}
	var groups []string
	for _, n := range groupGraph(t, `{}`).Nodes() {
		if n.Kind == TierNodeGroup {
			if len(n.Pointers) != 0 {
				t.Errorf("group %s carries a packaged pointer %v; every group falls through", n.Name, n.Pointers)
			}
			groups = append(groups, n.Name)
		}
	}
	if got := strings.Join(groups, " "); got != "critique design explore implement orchestrate review" {
		t.Fatalf("group nodes = %s", got)
	}
}

// A new group behaves like an old one: no pointer, so a role under it falls
// through to the bare size on the caller's harness.
func TestNewTierGroupsFallThroughToTheCallerHarness(t *testing.T) {
	g := groupGraph(t, `{}`)
	for token, want := range map[string]string{
		"ticket-handler:large":   "ticket-handler:large -> orchestrate:large -> large -> codex.large",
		"code-review-fit:medium": "code-review-fit:medium -> critique:medium -> medium -> codex.medium",
		"mockup-writer:medium":   "mockup-writer:medium -> design:medium -> medium -> codex.medium",
		"orchestrate:small":      "orchestrate:small -> small -> codex.small",
		"critique:xlarge":        "critique:xlarge -> xlarge -> codex.xlarge",
		"design:large":           "design:large -> large -> codex.large",
		"ticket-worker:medium":   "ticket-worker:medium -> implement:medium -> medium -> codex.medium",
		"playbook-explore:small": "playbook-explore:small -> explore:small -> small -> codex.small",
		"reviewer:large":         "reviewer:large -> review:large -> large -> codex.large",
	} {
		res := mustResolve(t, g, token, "codex")
		if res.Trace() != want || !res.CallerFallthrough {
			t.Errorf("%s = %q (caller fallthrough %v), want %q", token, res.Trace(), res.CallerFallthrough, want)
		}
	}
	// @lead on a group re-points it the way it does an old one.
	g = groupGraph(t, `{"nodes":{"orchestrate":{"*":"@lead.*"}}}`)
	res, err := g.Resolve("ticket-handler:large", "codex", "claude")
	if err != nil || res.Harness != "claude" || res.Size != "large" {
		t.Fatalf("orchestrate -> @lead.* = %+v, %v", res, err)
	}
}

// Re-pointing implement or review moves only that group: orchestrate and
// design stay on the caller after implement moves, critique after review
// moves, and each new group moves alone.
func TestTierGroupOverridesAreIndependent(t *testing.T) {
	harnessOf := func(g *TierGraph, token string) string {
		t.Helper()
		return mustResolve(t, g, token, "claude").Harness
	}
	for raw, want := range map[string]map[string]string{
		`{"nodes":{"implement":{"*":"codex.*"}}}`: {
			"ticket-worker:medium": "codex", "ticket-handler:large": "claude", "mockup-writer:medium": "claude",
			"reviewer:large": "claude", "code-review-fit:medium": "claude", "playbook-explore:small": "claude",
		},
		`{"nodes":{"review":{"*":"codex.*"}}}`: {
			"reviewer:large": "codex", "code-review-fit:medium": "claude", "ticket-handler:large": "claude",
			"ticket-worker:medium": "claude", "mockup-writer:medium": "claude",
		},
		`{"nodes":{"orchestrate":{"*":"codex.*"}}}`: {
			"ticket-handler:large": "codex", "ticket-worker:medium": "claude", "reviewer:large": "claude",
		},
		`{"nodes":{"critique":{"large":"codex.large","*":"pi.*"}}}`: {
			"code-review-fit:medium": "pi", "critique:large": "codex", "reviewer:large": "claude",
		},
		`{"nodes":{"design":{"*":"agy.*"}}}`: {
			"mockup-writer:medium": "agy", "ticket-worker:medium": "claude", "ticket-handler:large": "claude",
		},
	} {
		g := groupGraph(t, raw)
		for token, harness := range want {
			if got := harnessOf(g, token); got != harness {
				t.Errorf("%s: %s -> %s, want %s", raw, token, got, harness)
			}
		}
	}
}

// T1: a value written against the three-group set still parses and
// validates unchanged, and a new group name overlays its built-in node as an
// old one does. The original group names stay reserved against bundles; a
// bundle of a new group's name keeps loading (tier_routing_compat_test.go).
func TestThreeGroupRoutingValueLoadsAndNewGroupsAreBuiltIn(t *testing.T) {
	old := `{"nodes":{"explore":{"*":"codex.*"},"implement":{"*":"claude.*","large":"fast"},"review":{"small":"codex.small"},"mine":{"*":"review:*"}},"bundles":{"fast":{"harness":"codex","model":"codex-fast","effort":"low"}}}`
	g := groupGraph(t, old)
	for token, harness := range map[string]string{
		"ticket-worker:medium": "claude", "playbook-explore:small": "codex", "mine:small": "codex",
		"ticket-handler:large": "pi", "code-review-fit:medium": "pi", "mockup-writer:medium": "pi",
	} {
		if got := mustResolve(t, g, token, "pi").Harness; got != harness {
			t.Errorf("%s -> %s, want %s", token, got, harness)
		}
	}
	if res := mustResolve(t, g, "ticket-worker:large", "pi"); res.Bundle != "fast" || res.Model != "codex-fast" {
		t.Errorf("implement large exception = %+v", res)
	}

	g = groupGraph(t, `{"nodes":{"critique":{"*":"codex.*"},"design":{}}}`)
	for _, n := range g.Nodes() {
		if (n.Name == "critique" || n.Name == "design") && n.Kind != TierNodeGroup {
			t.Errorf("%s is listed as %s, want a built-in group overlay", n.Name, n.Kind)
		}
	}
	if got := mustResolve(t, g, "code-review-fit:medium", "claude").Harness; got != "codex" {
		t.Errorf("critique overlay -> %s, want codex", got)
	}

	for _, name := range []string{"explore", "implement", "review", "ticket-handler", "mockup-writer"} {
		raw := `{"bundles":{"` + name + `":{"harness":"codex","model":"m"}}}`
		err := NewTierGraph(groupTierRoles, mustRouting(t, raw), nil, testHarnesses).Err()
		if err == nil || !strings.Contains(err.Error(), "is a built-in node") {
			t.Errorf("bundle %q = %v, want the built-in node refusal", name, err)
		}
	}
	for _, name := range []string{"orchestrate", "critique", "design"} {
		raw := `{"bundles":{"` + name + `":{"harness":"codex","model":"m"}}}`
		if err := NewTierGraph(groupTierRoles, mustRouting(t, raw), nil, testHarnesses).Err(); err != nil {
			t.Errorf("legacy bundle %q = %v, want it to keep loading", name, err)
		}
	}
	if _, err := ParseTierRouting([]byte(`{"nodes":{"design":{}},"bundles":{"design":{"harness":"codex","model":"m"}}}`)); err == nil || !strings.Contains(err.Error(), "both a node and a bundle") {
		t.Errorf("node and bundle named design = %v", err)
	}
}

// A value stored before the split may route a group name at a role the
// packaged tree now parents under that group. The packaged edge yields; an
// authored one still refuses.
func TestLegacyGroupNodeCyclesLoadAndKeepLegacyParent(t *testing.T) {
	// pointer is the healed role's listed "*" pointer: the pre-split parent
	// when that holds, none (fall through to the caller) when it cycles too.
	for _, tc := range []struct{ raw, token, want, pointer string }{
		{`{"nodes":{"design":{"*":"mockup-writer:*"}}}`, "mockup-writer:medium", "mockup-writer:medium -> implement:medium -> medium -> codex.medium", "implement:*"},
		{`{"nodes":{"orchestrate":{"*":"ticket-handler:*"}}}`, "ticket-handler:large", "ticket-handler:large -> implement:large -> large -> codex.large", "implement:*"},
		{`{"nodes":{"critique":{"*":"code-review-fit:*"}}}`, "code-review-fit:medium", "code-review-fit:medium -> review:medium -> medium -> codex.medium", "review:*"},
		{`{"nodes":{"design":{"*":"my-alias:*"},"my-alias":{"*":"mockup-writer:*"}}}`, "mockup-writer:medium", "mockup-writer:medium -> implement:medium -> medium -> codex.medium", "implement:*"},
		{`{"nodes":{"design":{"small":"mockup-writer:small"}}}`, "mockup-writer:medium", "mockup-writer:medium -> implement:medium -> medium -> codex.medium", "implement:*"},
		{`{"nodes":{"design":{"*":"mockup-writer:*"},"implement":{"*":"design:*"}}}`, "mockup-writer:medium", "mockup-writer:medium -> medium -> codex.medium", ""},
	} {
		g := groupGraph(t, tc.raw)
		res, err := g.Resolve(tc.token, "codex")
		if err != nil || res.Trace() != tc.want {
			t.Errorf("%s: %s = %q, %v; want %q", tc.raw, tc.token, res.Trace(), err, tc.want)
		}
		role, listed := strings.SplitN(tc.token, ":", 2)[0], false
		for _, n := range g.Nodes() {
			if n.Name == role {
				listed = true
				if got := n.Pointers["*"]; got != tc.pointer {
					t.Errorf("%s: %s lists \"*\" = %q, want %q (%v)", tc.raw, role, got, tc.pointer, n.Pointers)
				}
			}
		}
		if !listed {
			t.Errorf("%s: graph listing lacks %s", tc.raw, role)
		}
	}
}

func TestLegacyGroupCycleOverridesStillRefuseOrStayUnaffected(t *testing.T) {
	raw := `{"nodes":{"design":{"*":"mockup-writer:*"},"mockup-writer":{"*":"design:*"}}}`
	if err := NewTierGraph(groupTierRoles, mustRouting(t, raw), nil, testHarnesses).Err(); err == nil || !strings.Contains(err.Error(), "pointer cycle") {
		t.Fatalf("authored cycle err = %v, want pointer cycle", err)
	}
	g := groupGraph(t, `{"nodes":{"design":{"*":"claude.*"}}}`)
	res, err := g.Resolve("mockup-writer:medium", "codex")
	if err != nil || res.Trace() != "mockup-writer:medium -> design:medium -> claude.medium" {
		t.Fatalf("design -> claude.* = %q, %v", res.Trace(), err)
	}
}

// chainRaw builds an acyclic user-node chain head -> n1 -> ... -> n7 -> codex
// with the given selector; extra names the nodes' total count past head.
func chainRaw(head, selector string, links int) string {
	sizeSuffix := ":" + selector
	if selector == "*" {
		sizeSuffix = ":*"
	}
	var parts []string
	prev := head
	for i := 1; i <= links; i++ {
		next := "n" + string(rune('0'+i))
		parts = append(parts, `"`+prev+`":{"`+selector+`":"`+next+sizeSuffix+`"}`)
		prev = next
	}
	end := "codex.*"
	if selector != "*" {
		end = "codex." + selector
	}
	parts = append(parts, `"`+prev+`":{"`+selector+`":"`+end+`"}`)
	return strings.Join(parts, ",")
}

func TestLegacyGroupEightHopChainsKeepLoading(t *testing.T) {
	for _, tc := range []struct{ head, role, token, parentVia string }{
		{"design", "mockup-writer", "mockup-writer:medium", "implement"},
		{"orchestrate", "ticket-handler", "ticket-handler:large", "implement"},
		{"critique", "code-review-fit", "code-review-fit:medium", "review"},
	} {
		size := strings.SplitN(tc.token, ":", 2)[1]
		g := groupGraph(t, `{"nodes":{`+chainRaw(tc.head, "*", 7)+`}}`)
		res, err := g.Resolve(tc.head+":"+size, "codex")
		if err != nil || len(res.Hops) != 8 {
			t.Errorf("%s chain = %q (%d hops), %v; want 8 hops", tc.head, res.Trace(), len(res.Hops), err)
		}
		res, err = g.Resolve(tc.token, "codex")
		want := tc.token + " -> " + tc.parentVia + ":" + size + " -> " + size + " -> codex." + size
		if err != nil || res.Trace() != want {
			t.Errorf("%s = %q, %v; want %q", tc.token, res.Trace(), err, want)
		}
	}
}

func TestLegacyGroupEightHopChainsBothParentsFallToCaller(t *testing.T) {
	// No role sits under implement here: one there would already have
	// exceeded the limit before the split.
	roles := slices.DeleteFunc(slices.Clone(groupTierRoles), func(r TierRole) bool { return r.Parent == "implement:*" })
	g := NewTierGraph(roles, mustRouting(t, `{"nodes":{`+chainRaw("design", "*", 7)+`,"implement":{"*":"m1:*"},"m1":{"*":"m2:*"},"m2":{"*":"m3:*"},"m3":{"*":"m4:*"},"m4":{"*":"m5:*"},"m5":{"*":"m6:*"},"m6":{"*":"m7:*"},"m7":{"*":"codex.*"}}}`), nil, testHarnesses)
	if err := g.Err(); err != nil {
		t.Fatal(err)
	}
	res, err := g.Resolve("mockup-writer:medium", "claude")
	if err != nil || res.Trace() != "mockup-writer:medium -> medium -> claude.medium" {
		t.Fatalf("both overflow = %q, %v", res.Trace(), err)
	}
}

func TestLegacyGroupPerSizeEightHopChainKeepsLoading(t *testing.T) {
	g := groupGraph(t, `{"nodes":{`+chainRaw("design", "small", 7)+`}}`)
	res, err := g.Resolve("design:small", "claude")
	if err != nil || len(res.Hops) != 8 {
		t.Fatalf("design:small = %q (%d hops), %v", res.Trace(), len(res.Hops), err)
	}
	// The role's small walk takes the packaged edge into the 8-hop small
	// chain, so the edge yields to implement at every size.
	res, err = g.Resolve("mockup-writer:medium", "claude")
	if err != nil || res.Trace() != "mockup-writer:medium -> implement:medium -> medium -> claude.medium" {
		t.Fatalf("mockup-writer:medium = %q, %v", res.Trace(), err)
	}
}

func TestLegacyGroupAuthoredOverlongChainsStillRefuse(t *testing.T) {
	for name, raw := range map[string]string{
		"nine-hop design chain": `{"nodes":{` + chainRaw("design", "*", 8) + `}}`,
		"stored role edge":      `{"nodes":{` + chainRaw("design", "*", 7) + `,"mockup-writer":{"*":"design:*"}}}`,
	} {
		err := NewTierGraph(groupTierRoles, mustRouting(t, raw), nil, testHarnesses).Err()
		if err == nil || !strings.Contains(err.Error(), "hops") {
			t.Errorf("%s: err = %v, want hop-limit refusal", name, err)
		}
	}
}
