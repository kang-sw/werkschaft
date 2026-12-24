package wsconfig

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// bundleFirstRouting has a multi-slot bundle with an empty medium slot, a
// single-slot bundle, and nodes pointing at every dynamic target shape.
const bundleFirstRouting = `{
	"nodes": {
		"pin": {"*": "@caller.large"},
		"wild": {"*": "@caller.*"},
		"leadpin": {"*": "@lead.large"},
		"leadwild": {"*": "@lead.*"},
		"hop": {"*": "wild:*"}
	},
	"bundles": {
		"multi": {"slots": {
			"small": {"harness": "codex", "model": "m-small", "effort": "low"},
			"large": {"harness": "claude", "model": "m-large", "effort": "high"}
		}},
		"single": {"harness": "agy", "model": "single-m", "effort": "high"}
	}
}`

func bundleFirstGraph(t *testing.T) *TierGraph {
	t.Helper()
	return mustGraph(t, bundleFirstRouting, nil)
}

func mustResolveIn(t *testing.T, g *TierGraph, token string, ctx TierContext) TierResolution {
	t.Helper()
	res, err := g.ResolveIn(token, ctx)
	if err != nil {
		t.Fatalf("ResolveIn(%q, %+v): %v", token, ctx, err)
	}
	return res
}

// wantBundleHit checks a bundle-first terminal and its single final hop.
func wantBundleHit(t *testing.T, res TierResolution, bundle, to, via, harness, model, size string) {
	t.Helper()
	last := res.Hops[len(res.Hops)-1]
	if res.Bundle != bundle || res.Harness != harness || res.Model != model || res.Size != size ||
		res.BundleFallback != "" || res.CallerSink || res.CallerFallthrough ||
		last.To != to || last.Via != via {
		t.Fatalf("%s: got %+v (%s), want bundle %s via %s -> %s.%s %s", res.Token, res, res.Trace(), bundle, via, harness, size, model)
	}
}

// wantHarnessFallback checks a harness terminal after a skipped bundle.
func wantHarnessFallback(t *testing.T, res TierResolution, fallback, via, harness, size string) {
	t.Helper()
	last := res.Hops[len(res.Hops)-1]
	if res.Bundle != "" || res.Harness != harness || res.Size != size || res.BundleFallback != fallback ||
		res.Model != "" || last.To != harness+"."+size || last.Via != via {
		t.Fatalf("%s: got %+v (%s), want %s.%s via %s with fallback %q", res.Token, res, res.Trace(), harness, size, via, fallback)
	}
}

func TestBundleFirstMultiSlotCallerHit(t *testing.T) {
	g := bundleFirstGraph(t)
	ctx := TierContext{CallerHarness: "codex", CallerBundle: "multi"}
	res := mustResolveIn(t, g, "pin:small", ctx)
	wantBundleHit(t, res, "multi", "multi:large", "@caller", "claude", "m-large", "large")
	if res.Provider != "" || res.Effort != "high" || res.Terminal() != "multi" {
		t.Fatalf("slot fields: %+v", res)
	}
	if !strings.Contains(res.Trace(), "multi:large [@caller]") {
		t.Fatalf("trace = %s", res.Trace())
	}
	// "*" carries the incoming size into the slot lookup.
	wantBundleHit(t, mustResolveIn(t, g, "wild:small", ctx), "multi", "multi:small", "@caller", "codex", "m-small", "small")
	wantBundleHit(t, mustResolveIn(t, g, "wild:large", ctx), "multi", "multi:large", "@caller", "claude", "m-large", "large")
	// The slug is normalized before the live lookup.
	wantBundleHit(t, mustResolveIn(t, g, "wild:small", TierContext{CallerHarness: "codex", CallerBundle: " MULTI "}), "multi", "multi:small", "@caller", "codex", "m-small", "small")
}

func TestBundleFirstMultiSlotLeadHit(t *testing.T) {
	g := bundleFirstGraph(t)
	ctx := TierContext{CallerHarness: "codex", CallerBundle: "single", LeadHarness: "pi", LeadBundle: "multi"}
	wantBundleHit(t, mustResolveIn(t, g, "leadpin:small", ctx), "multi", "multi:large", "@lead", "claude", "m-large", "large")
	wantBundleHit(t, mustResolveIn(t, g, "leadwild:small", ctx), "multi", "multi:small", "@lead", "codex", "m-small", "small")
	// @caller in the same context reads the caller pair.
	wantBundleHit(t, mustResolveIn(t, g, "wild:small", ctx), "single", "single", "@caller", "agy", "single-m", "small")
}

func TestBundleFirstDirectLeadToken(t *testing.T) {
	g := bundleFirstGraph(t)
	res := mustResolveIn(t, g, "@lead.large", TierContext{CallerHarness: "codex", LeadHarness: "pi", LeadBundle: "multi"})
	wantBundleHit(t, res, "multi", "multi:large", "@lead", "claude", "m-large", "large")
	if len(res.Hops) != 1 || res.Hops[0].From != "@lead.large" {
		t.Fatalf("direct @lead hops = %+v", res.Hops)
	}
	// An empty slot falls back to the lead harness.
	wantHarnessFallback(t, mustResolveIn(t, g, "@lead.medium", TierContext{CallerHarness: "codex", LeadHarness: "pi", LeadBundle: "multi"}), "multi", "@lead", "pi", "medium")
}

func TestBundleFirstMultiSlotEmptySlotFallsBackToHarness(t *testing.T) {
	g := bundleFirstGraph(t)
	res := mustResolveIn(t, g, "wild:medium", TierContext{CallerHarness: "codex", CallerBundle: "multi"})
	wantHarnessFallback(t, res, "multi", "@caller", "codex", "medium")
	raw, err := json.Marshal(res)
	if err != nil || !strings.Contains(string(raw), `"bundle_fallback":"multi"`) {
		t.Fatalf("json = %s, %v", raw, err)
	}
	// Fallback keeps the harness context error.
	if _, err := g.ResolveIn("wild:medium", TierContext{CallerBundle: "multi"}); err == nil || !strings.Contains(err.Error(), "missing or unknown harness") {
		t.Fatalf("empty harness fallback err = %v", err)
	}
}

func TestBundleFirstSingleSlotStaysOnSelfAtAnySize(t *testing.T) {
	g := bundleFirstGraph(t)
	ctx := TierContext{CallerHarness: "codex", CallerBundle: "single", LeadHarness: "claude", LeadBundle: "single"}
	for _, tc := range []struct{ token, via, size string }{
		{"pin:small", "@caller", "large"},
		{"wild:medium", "@caller", "medium"},
		{"wild:xlarge", "@caller", "xlarge"},
		{"leadpin:small", "@lead", "large"},
		{"leadwild:small", "@lead", "small"},
		{"@lead.medium", "@lead", "medium"},
	} {
		res := mustResolveIn(t, g, tc.token, ctx)
		wantBundleHit(t, res, "single", "single", tc.via, "agy", "single-m", tc.size)
		if res.Effort != "high" || res.Rank() != tc.size {
			t.Fatalf("%s: %+v", tc.token, res)
		}
	}
}

func TestBundleFirstDeletedBundleFallsBackWithoutError(t *testing.T) {
	g := bundleFirstGraph(t)
	ctx := TierContext{CallerHarness: "codex", CallerBundle: "renamed", LeadHarness: "claude", LeadBundle: "gone"}
	wantHarnessFallback(t, mustResolveIn(t, g, "pin:small", ctx), "renamed", "@caller", "codex", "large")
	wantHarnessFallback(t, mustResolveIn(t, g, "leadwild:small", ctx), "gone", "@lead", "claude", "small")
	wantHarnessFallback(t, mustResolveIn(t, g, "@lead.xlarge", ctx), "gone", "@lead", "claude", "xlarge")
}

func TestBundleFirstLeadSideFollowsCallerWhenLeadHarnessBlank(t *testing.T) {
	g := bundleFirstGraph(t)
	// Blank LeadHarness: @lead uses the caller harness and caller bundle,
	// even when a stray LeadBundle is set.
	ctx := TierContext{CallerHarness: "codex", CallerBundle: "multi", LeadBundle: "single"}
	wantBundleHit(t, mustResolveIn(t, g, "leadpin:small", ctx), "multi", "multi:large", "@lead", "claude", "m-large", "large")
	wantBundleHit(t, mustResolveIn(t, g, "@lead.small", ctx), "multi", "multi:small", "@lead", "codex", "m-small", "small")
	// A set LeadHarness with a blank LeadBundle is harness-only.
	harnessOnly := TierContext{CallerHarness: "codex", CallerBundle: "multi", LeadHarness: "claude"}
	wantHarnessFallback(t, mustResolveIn(t, g, "leadpin:small", harnessOnly), "", "@lead", "claude", "large")
	wantHarnessFallback(t, mustResolveIn(t, g, "@lead.small", harnessOnly), "", "@lead", "claude", "small")
}

func TestBundleFirstPlaceholdersAndValidationNeverHit(t *testing.T) {
	g := bundleFirstGraph(t)
	res := mustResolveIn(t, g, "wild:small", TierContext{CallerHarness: "<caller>", CallerBundle: "multi"})
	if res.Harness != "@caller" || res.Bundle != "" || res.BundleFallback != "" || res.Size != "small" {
		t.Fatalf("placeholder: %+v", res)
	}
	res = mustResolveIn(t, g, "leadwild:small", TierContext{CallerHarness: "codex", CallerBundle: "multi", LeadHarness: "<lead>", LeadBundle: "multi"})
	if res.Harness != "@lead" || res.Bundle != "" || res.BundleFallback != "" {
		t.Fatalf("lead placeholder: %+v", res)
	}
	// A non-runtime (validation) walk stays symbolic with a concrete context.
	res = TierResolution{Token: "wild:small"}
	ctx := TierContext{CallerHarness: "codex", CallerBundle: "multi"}
	if err := g.resolveDynamic(&res, "wild:small", tierTarget{kind: tierTargetDynamic, name: "@caller"}, "small", ctx, false); err != nil {
		t.Fatal(err)
	}
	if res.Harness != "@caller" || res.Bundle != "" || res.BundleFallback != "" {
		t.Fatalf("validation: %+v", res)
	}
}

func TestBundleFirstBareRouteAndNodePointers(t *testing.T) {
	routing := mustRouting(t, bundleFirstRouting)
	routing.Bare = map[string]string{"*": "@caller.*"}
	routing.Nodes["implicit"] = map[string]string{}
	g := NewTierGraph(testTierRoles, routing, nil, testHarnesses)
	if err := g.Err(); err != nil {
		t.Fatal(err)
	}
	ctx := TierContext{CallerHarness: "pi", CallerBundle: "multi"}
	// Bare token -> Bare "*" -> @caller.*.
	res := mustResolveIn(t, g, "large", ctx)
	wantBundleHit(t, res, "multi", "multi:large", "@caller", "claude", "m-large", "large")
	if len(res.Hops) != 1 || res.Hops[0].From != "large" {
		t.Fatalf("bare hops = %+v", res.Hops)
	}
	// Node fallthrough -> bare -> @caller.*; a fallback is carried out of
	// the bare route.
	wantBundleHit(t, mustResolveIn(t, g, "implicit:small", ctx), "multi", "multi:small", "@caller", "codex", "m-small", "small")
	wantHarnessFallback(t, mustResolveIn(t, g, "implicit:medium", ctx), "multi", "@caller", "pi", "medium")
	// Node -> node -> @caller.*.
	res = mustResolveIn(t, g, "hop:small", ctx)
	wantBundleHit(t, res, "multi", "multi:small", "@caller", "codex", "m-small", "small")
	if res.Trace() != "hop:small -> wild:small -> multi:small [@caller]" {
		t.Fatalf("trace = %s", res.Trace())
	}
	// ResolveNodeIn walks the same pointers.
	node, err := g.ResolveNodeIn("hop", "small", ctx)
	if err != nil {
		t.Fatal(err)
	}
	wantBundleHit(t, node, "multi", "multi:small", "@caller", "codex", "m-small", "small")
}

func TestBundleFirstResolveDecisionIn(t *testing.T) {
	routing := mustRouting(t, bundleFirstRouting)
	routing.Nodes[DecisionTierRole] = map[string]string{"*": "@caller.*"}
	g := NewTierGraph(singleSlotTestRoles(true, DecisionTierRole), routing, nil, testHarnesses)
	if err := g.Err(); err != nil {
		t.Fatal(err)
	}
	res, err := g.ResolveDecisionIn(TierContext{CallerHarness: "claude", CallerBundle: "multi"})
	if err != nil {
		t.Fatal(err)
	}
	wantBundleHit(t, res, "multi", "multi:small", "@caller", "codex", "m-small", "small")
	legacy, err := g.ResolveDecision("claude", "")
	if err != nil || legacy.Harness != "claude" || legacy.Size != "small" || legacy.Bundle != "" || legacy.BundleFallback != "" {
		t.Fatalf("legacy decision = %+v, %v", legacy, err)
	}
}

func TestBundleFirstVisitedBundleGuard(t *testing.T) {
	g := bundleFirstGraph(t)
	ctx := TierContext{CallerHarness: "codex", CallerBundle: "multi"}
	caller := tierTarget{kind: tierTargetDynamic, name: "@caller"}
	for _, prior := range []TierHop{
		{From: "x:small", To: "multi:small", Via: "@caller"},
		{From: "x:small", To: "multi:large", Via: "exact"},
		{From: "x:small", To: "multi", Via: "default"},
	} {
		res := TierResolution{Token: "x:small", Hops: []TierHop{prior}}
		err := g.resolveDynamic(&res, prior.To, caller, "small", ctx, true)
		if err == nil || !strings.Contains(err.Error(), ItemAgentTierRouting) || !strings.Contains(err.Error(), "x:small") ||
			!strings.Contains(err.Error(), "re-enters bundle \"multi\"") || !strings.Contains(err.Error(), prior.To) {
			t.Fatalf("prior %+v: err = %v", prior, err)
		}
		if res.Bundle != "" || len(res.Hops) != 1 {
			t.Fatalf("prior %+v: guard mutated %+v", prior, res)
		}
	}
	// Single-slot bundles are guarded by name.
	res := TierResolution{Token: "y:small", Hops: []TierHop{{From: "y:small", To: "single", Via: "@caller"}}}
	if err := g.resolveDynamic(&res, "single", caller, "small", TierContext{CallerHarness: "codex", CallerBundle: "single"}, true); err == nil || !strings.Contains(err.Error(), "re-enters bundle \"single\"") {
		t.Fatalf("single guard err = %v", err)
	}
	// A node hop sharing a name:size shape is a bundle visit only when no
	// node owns that name or the hop was itself bundle-first.
	nodeHop := []TierHop{{From: "hop:small", To: "wild:small", Via: "default"}}
	if g.hopVisitedBundle(nodeHop, "wild") {
		t.Fatal("node hop misread as a bundle visit")
	}
	if !g.hopVisitedBundle([]TierHop{{From: "hop:small", To: "wild:small", Via: "@caller"}}, "wild") {
		t.Fatal("bundle-first hop to a node-named bundle not seen")
	}
}

func TestBundleFirstHopCap(t *testing.T) {
	// n1 -> ... -> n8 -> @caller.*: seven node hops plus the bundle hop.
	var parts []string
	for i := 1; i < TierRoutingMaxHops; i++ {
		parts = append(parts, fmt.Sprintf(`"n%d":{"*":"n%d:*"}`, i, i+1))
	}
	parts = append(parts, fmt.Sprintf(`"n%d":{"*":"@caller.*"}`, TierRoutingMaxHops))
	routing := mustRouting(t, `{"nodes":{`+strings.Join(parts, ",")+`}}`)
	routing.Bundles = mustRouting(t, bundleFirstRouting).Bundles
	g := NewTierGraph(testTierRoles, routing, nil, testHarnesses)
	if err := g.Err(); err != nil {
		t.Fatal(err)
	}
	res := mustResolveIn(t, g, "n1:small", TierContext{CallerHarness: "codex", CallerBundle: "multi"})
	wantBundleHit(t, res, "multi", "multi:small", "@caller", "codex", "m-small", "small")
	if len(res.Hops) != TierRoutingMaxHops {
		t.Fatalf("hops = %d (%s), want %d", len(res.Hops), res.Trace(), TierRoutingMaxHops)
	}
	// The bundle hop itself is subject to the cap.
	full := TierResolution{Token: "z:small"}
	for i := 0; i < TierRoutingMaxHops; i++ {
		full.Hops = append(full.Hops, TierHop{From: fmt.Sprintf("z%d:small", i), To: fmt.Sprintf("z%d:small", i+1), Via: "default"})
	}
	err := g.resolveDynamic(&full, "z8:small", tierTarget{kind: tierTargetDynamic, name: "@caller"}, "small", TierContext{CallerHarness: "codex", CallerBundle: "multi"}, true)
	if err == nil || !strings.Contains(err.Error(), "more than 8 hops") {
		t.Fatalf("capped bundle hop err = %v", err)
	}
}

func TestBundleFirstLegacyEntryPointsStayHarnessOnly(t *testing.T) {
	g := bundleFirstGraph(t)
	for _, tc := range []struct{ token, harness, size string }{
		{"pin:small", "codex", "large"},
		{"wild:medium", "codex", "medium"},
		{"leadwild:small", "claude", "small"},
		{"@lead.large", "claude", "large"},
	} {
		res, err := g.Resolve(tc.token, "codex", "claude")
		if err != nil || res.Harness != tc.harness || res.Size != tc.size || res.Bundle != "" || res.BundleFallback != "" {
			t.Fatalf("Resolve(%s) = %+v, %v", tc.token, res, err)
		}
		in := mustResolveIn(t, g, tc.token, TierContext{CallerHarness: "codex", LeadHarness: "claude"})
		if in.Terminal() != res.Terminal() || in.Trace() != res.Trace() {
			t.Fatalf("ResolveIn(%s) = %+v, Resolve = %+v", tc.token, in, res)
		}
	}
	node, err := g.ResolveNode("wild", "small", "codex")
	if err != nil || node.Terminal() != "codex.small" || node.Bundle != "" {
		t.Fatalf("ResolveNode = %+v, %v", node, err)
	}
}

// ResolveDynamicIn ends an explicit @caller/@lead terminal exactly as a node
// pointer to it does: bundle-first per side, labelled with the target, and
// agreeing with the same walk through a node.
func TestBundleFirstResolveDynamicIn(t *testing.T) {
	g := bundleFirstGraph(t)
	ctx := TierContext{CallerHarness: "codex", LeadHarness: "claude", CallerBundle: " Multi ", LeadBundle: "single"}
	res, err := g.ResolveDynamicIn("@caller", "large", ctx)
	if err != nil || res.Token != "@caller.large" || res.Trace() != "@caller.large -> multi:large [@caller]" {
		t.Fatalf("@caller.large = %+v (%s), %v", res, res.Trace(), err)
	}
	wantBundleHit(t, res, "multi", "multi:large", "@caller", "claude", "m-large", "large")
	if node := mustResolveIn(t, g, "pin:small", ctx); node.Bundle != res.Bundle || node.Model != res.Model || node.Harness != res.Harness {
		t.Fatalf("node walk %+v disagrees with %+v", node, res)
	}
	res, err = g.ResolveDynamicIn("@caller", "medium", ctx)
	if err != nil || res.Trace() != "@caller.medium -> codex.medium [@caller]" {
		t.Fatalf("@caller.medium = %+v (%s), %v", res, res.Trace(), err)
	}
	wantHarnessFallback(t, res, "multi", "@caller", "codex", "medium")
	res, err = g.ResolveDynamicIn(" @LEAD ", "medium", ctx)
	if err != nil || res.Token != "@lead.medium" || res.Trace() != "@lead.medium -> single [@lead]" {
		t.Fatalf("@lead.medium = %+v (%s), %v", res, res.Trace(), err)
	}
	wantBundleHit(t, res, "single", "single", "@lead", "agy", "single-m", "medium")
	// A blank lead harness mirrors the caller side, bundle included.
	res, err = g.ResolveDynamicIn("@lead", "small", TierContext{CallerHarness: "codex", CallerBundle: "multi"})
	if err != nil {
		t.Fatal(err)
	}
	wantBundleHit(t, res, "multi", "multi:small", "@lead", "codex", "m-small", "small")
	for _, bad := range [][2]string{{"@self", "small"}, {"codex", "small"}, {"@caller", "huge"}, {"@caller", "*"}} {
		if _, err := g.ResolveDynamicIn(bad[0], bad[1], ctx); err == nil {
			t.Fatalf("ResolveDynamicIn(%q, %q) succeeded", bad[0], bad[1])
		}
	}
}

// ContextBundleKeeps is the resolver's hit rule: a single-slot bundle at any
// size, a multi-slot bundle per defined slot (every slot for "*"), and no
// blank or undefined bundle, with the same slug normalization.
func TestBundleFirstContextBundleKeeps(t *testing.T) {
	g := bundleFirstGraph(t)
	for _, tc := range []struct {
		bundle, size string
		want         bool
	}{
		{"single", "small", true},
		{"single", "xlarge", true},
		{"single", "*", true},
		{" MULTI ", "large", true},
		{"multi", "small", true},
		{"multi", "medium", false},
		{"multi", "*", false},
		{"multi", "bogus", false},
		{"gone", "small", false},
		{"", "small", false},
	} {
		if got := g.ContextBundleKeeps(tc.bundle, tc.size); got != tc.want {
			t.Fatalf("ContextBundleKeeps(%q, %q) = %v, want %v", tc.bundle, tc.size, got, tc.want)
		}
		if tc.size == "*" || tc.size == "bogus" {
			continue
		}
		res, err := g.ResolveDynamicIn("@caller", tc.size, TierContext{CallerHarness: "codex", CallerBundle: tc.bundle})
		if hit := err == nil && res.Bundle != ""; hit != tc.want {
			t.Fatalf("%q at %s: keeps %v but resolver hit %v (%+v, %v)", tc.bundle, tc.size, tc.want, hit, res, err)
		}
	}
}
