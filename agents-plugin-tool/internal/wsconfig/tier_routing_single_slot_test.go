package wsconfig

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// singleSlotTestRoles builds the packaged-role inventory for the six
// single-slot roles. withInventory=false models an older reader that knows
// none of these names as packaged roles (only as stored nodes/bundles).
func singleSlotTestRoles(withInventory bool, only string) []TierRole {
	all := []TierRole{
		{Name: DecisionTierRole, Size: "small"},
		{Name: "compaction-summary", Size: "small"},
		{Name: "worker-supervisor-triage", Size: "small"},
		{Name: "worker-supervisor-alert", Size: "medium"},
		{Name: "whiteboard-executor", Parent: "@lead.medium", Size: "medium"},
		{Name: "whiteboard-explore", Parent: "explore:*", Size: "small"},
		{Name: "ops-runner", Parent: "ops:*", Size: "small"},
		{Name: "prose-writer", Parent: "design:*", Size: "medium"},
	}
	if !withInventory {
		return nil
	}
	if only == "" {
		return all
	}
	out := make([]TierRole, 0, 1)
	for _, r := range all {
		if r.Name == only {
			out = append(out, r)
		}
	}
	return out
}

var singleSlotRoleNames = []string{
	DecisionTierRole,
	"compaction-summary",
	"worker-supervisor-triage",
	"worker-supervisor-alert",
	"whiteboard-executor",
	"whiteboard-explore",
}

func seedGlobalRoutingRaw(t *testing.T, opts Options, raw string) {
	t.Helper()
	path, err := GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	doc := Config{StructuredOverrides: map[string]json.RawMessage{ItemAgentTierRouting: json.RawMessage(raw)}}
	encoded, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	InvalidatePath(path)
}

// (6181): every single-slot role ignores stored per-size selectors at
// runtime under the new packaged inventory, while an older reader (no
// packaged inventory) still honors them as an ordinary user node. Decision
// additionally resolves as unset when it has no explicit "*".
func TestSingleSlotLegacySelectorsIgnoredAllSixRoles(t *testing.T) {
	legacy := `{"small":"claude.large","medium":"codex.small","large":"agy.medium","xlarge":"pi.small"}`
	for _, role := range singleSlotRoleNames {
		t.Run(role, func(t *testing.T) {
			raw := `{"nodes":{"` + role + `":` + legacy + `}}`
			routing := mustRouting(t, raw)

			// Old reader: the stored node is a plain user node and every
			// per-size selector is honored verbatim.
			old := NewTierGraph(nil, routing, nil, testHarnesses)
			if err := old.Err(); err != nil {
				t.Fatalf("old inventory graph: %v", err)
			}
			for size, wantHarness := range map[string]string{"small": "claude", "medium": "codex", "large": "agy", "xlarge": "pi"} {
				res := mustResolve(t, old, role+":"+size, "codex")
				if res.Harness != wantHarness || res.Bundle != "" {
					t.Fatalf("old %s:%s = %+v, want legacy harness %s", role, size, res, wantHarness)
				}
			}
			// Stored text is unchanged by either reader.
			if routing.Nodes[role]["small"] != "claude.large" {
				t.Fatalf("stored routing mutated: %+v", routing.Nodes[role])
			}

			// New reader: the packaged single-slot role ignores every
			// per-size selector and follows only its "*" (packaged parent
			// or caller fallthrough).
			g := NewTierGraph(singleSlotTestRoles(true, role), routing, nil, testHarnesses)
			if err := g.Err(); err != nil {
				t.Fatalf("new inventory graph: %v", err)
			}
			nominal := SingleSlotNominalTier(role)
			nominalSize := nominal
			if _, suffix, ok := strings.Cut(nominal, "."); ok {
				nominalSize = suffix
			}
			res, err := g.ResolveNode(role, nominalSize, "codex", "claude")
			if err != nil {
				t.Fatalf("new ResolveNode(%s): %v", role, err)
			}
			switch role {
			case "whiteboard-executor":
				// A stored legacy user node drops the packaged parent and
				// keeps its caller fallthrough (legacy selectors still
				// ignored); with no stored node the packaged @lead.medium
				// parent applies.
				if res.Harness != "codex" || res.Size != "medium" || res.Bundle != "" || !res.CallerFallthrough {
					t.Fatalf("executor legacy node = %+v, want caller fallthrough medium", res)
				}
				bare := NewTierGraph(singleSlotTestRoles(true, role), TierRouting{}, nil, testHarnesses)
				if got, err := bare.ResolveNode(role, "medium", "codex", "claude"); err != nil || got.Harness != "claude" || got.Size != "medium" {
					t.Fatalf("unstored executor = %+v, %v, want @lead.medium", got, err)
				}
			case "whiteboard-explore":
				if res.Harness != "codex" || res.Size != nominalSize || !res.CallerFallthrough {
					t.Fatalf("explore = %+v, want explore fallthrough at %s", res, nominalSize)
				}
			case DecisionTierRole:
				if res.Harness != "codex" || res.Size != "small" || !res.CallerFallthrough {
					t.Fatalf("decision node = %+v, want caller fallthrough small", res)
				}
				// The actual decision invocation treats legacy-only as unset.
				dec, err := g.ResolveDecision("claude", "claude")
				if err != nil || dec.Model != "haiku" || dec.Harness != "claude" || dec.Size != "small" {
					t.Fatalf("ResolveDecision = %+v, %v, want claude haiku default", dec, err)
				}
			default:
				if res.Harness != "codex" || res.Size != nominalSize || !res.CallerFallthrough {
					t.Fatalf("%s = %+v, want caller fallthrough at %s (legacy ignored)", role, res, nominalSize)
				}
			}
			// A non-nominal size also ignores its legacy selector.
			res, err = g.ResolveNode(role, "large", "codex", "claude")
			if err != nil {
				t.Fatalf("new ResolveNode(%s:large): %v", role, err)
			}
			if res.Harness == "agy" && res.Size == "medium" {
				t.Fatalf("%s:large followed legacy agy.medium: %+v", role, res)
			}
			if role != "whiteboard-executor" && role != DecisionTierRole {
				if res.Harness != "codex" {
					t.Fatalf("%s:large = %+v, want caller/codex fallthrough", role, res)
				}
			}
		})
	}
}

// (6182) decision direction: a bundle or user node named decision predates
// the synthetic role. Both bundle shapes keep loading and keep selecting
// the bundle for direct/stored-pointer tokens under old and new
// inventories; a stored node beside the same-name bundle still collides.
func TestDecisionSingleSlotBundleCollisionBothReaderDirections(t *testing.T) {
	const name = DecisionTierRole
	for shape, bundle := range legacyBundleShapes {
		t.Run(shape, func(t *testing.T) {
			raw := `{"bundles":{"decision":` + bundle + `},"nodes":{"mine":{"*":"decision:*"}}}`
			routing := mustRouting(t, raw)
			wantModel := "legacy-s"
			if shape == "single" {
				wantModel = "legacy-m"
			}
			for label, inventory := range map[string][]TierRole{
				"new": singleSlotTestRoles(true, name),
				"old": nil,
			} {
				g := NewTierGraph(inventory, routing, nil, testHarnesses)
				if err := g.Err(); err != nil {
					t.Fatalf("%s inventory graph: %v", label, err)
				}
				if res := mustResolve(t, g, "mine:small", "codex"); res.Bundle != name || res.Model != wantModel || res.Harness != "claude" {
					t.Fatalf("%s stored pointer = %+v, want bundle %s/%s", label, res, name, wantModel)
				}
				if res := mustResolve(t, g, name+":small", "codex"); res.Bundle != name || res.Model != wantModel {
					t.Fatalf("%s direct token = %+v, want the bundle", label, res)
				}
				// The role itself (new inventory only) is not the bundle:
				// ResolveNode/ResolveDecision never select it without "*".
				if label == "new" {
					if res, err := g.ResolveNode(name, "small", "codex"); err != nil || res.Bundle != "" || res.Harness != "codex" || !res.CallerFallthrough {
						t.Fatalf("new ResolveNode = %+v, %v, want caller fallthrough", res, err)
					}
					if dec, err := g.ResolveDecision("claude", "claude"); err != nil || dec.Bundle != "" || dec.Model != "haiku" {
						t.Fatalf("new ResolveDecision = %+v, %v, want haiku default, not bundle", dec, err)
					}
				}
			}
			// Collision: storing a decision node beside its legacy bundle.
			collided := mustRouting(t, raw)
			collided.Nodes[name] = map[string]string{"*": "codex.*"}
			err := NewTierGraph(singleSlotTestRoles(true, name), collided, nil, testHarnesses).Err()
			if err == nil || !strings.Contains(err.Error(), `built-in role "decision"`) || !strings.Contains(err.Error(), "rename the bundle") {
				t.Fatalf("collision err = %v, want rename-the-bundle refusal", err)
			}
		})
	}
}

// (6182): the missing-target guard covers exactly executor and decision.
// A new Project inbound reference to either without a stored node/bundle
// is refused, an unchanged dangling reference survives unrelated saves but
// stays isolated at runtime, removing the stored target strands the
// reference, and an inherited Global bundle satisfies it. References to
// other after-bundle roles (ops-runner, prose-writer) are not guarded.
func TestSingleSlotGuardedInboundReferencesDecisionAndExecutor(t *testing.T) {
	for _, role := range []string{DecisionTierRole, executorTierRole} {
		t.Run(role, func(t *testing.T) {
			opts := Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
			roles := singleSlotTestRoles(true, role)
			ref := role + ":*"
			if role == executorTierRole {
				ref = role + ":medium"
			}
			candidate := mustRouting(t, `{"nodes":{"mine":{"*":"`+ref+`"}}}`)
			check := func(prior string, routing TierRouting) error {
				cfg := Config{StructuredOverrides: map[string]json.RawMessage{ItemAgentTierRouting: json.RawMessage(prior)}}
				return CheckProjectTierRoutingWrite(opts, routing, roles, testHarnesses, cfg)
			}
			// New inbound reference with no stored target: refused.
			if err := check("{}", candidate); err == nil || !strings.Contains(err.Error(), "store a "+role+" node") {
				t.Fatalf("new inbound = %v, want store-a-%s refusal", err, role)
			}
			// Global saves use the same strict guard.
			globalGraph := NewTierGraph(roles, candidate, nil, testHarnesses)
			if err := globalGraph.Err(); err == nil || !strings.Contains(err.Error(), "store a "+role+" node") {
				t.Fatalf("global new inbound graph err = %v", err)
			}
			// Unchanged dangling reference: an unrelated Project edit saves,
			// but the reference stays isolated (never redirected to the
			// packaged role) at runtime.
			unrelated := mustRouting(t, `{"nodes":{"mine":{"*":"`+ref+`"},"unrelated":{"*":"pi.*"}}}`)
			if err := check(`{"nodes":{"mine":{"*":"`+ref+`"}}}`, unrelated); err != nil {
				t.Fatalf("unrelated edit with dangling reference: %v", err)
			}
			g := NewProjectTierGraph(roles, unrelated, TierRouting{}, nil, testHarnesses, nil)
			if _, err := g.Resolve("mine:medium", "codex", "claude"); err == nil || !strings.Contains(err.Error(), role) {
				t.Fatalf("dangling mine resolved to packaged role or wrong error: %v", err)
			}
			// Inherited Global bundle satisfies the same reference.
			global := mustRouting(t, `{"bundles":{"`+role+`":`+legacyBundleShapes["single"]+`}}`)
			g = NewProjectTierGraph(roles, unrelated, global, nil, testHarnesses, nil)
			if got := mustResolve(t, g, "mine:medium", "codex"); got.Bundle != role {
				t.Fatalf("inherited bundle lost: %+v", got)
			}
			// Stranding: removing the stored bundle while the Project
			// pointer stays is refused.
			priorWithBundle := `{"bundles":{"` + role + `":` + legacyBundleShapes["single"] + `},"nodes":{"mine":{"*":"` + ref + `"}}}`
			if err := check(priorWithBundle, candidate); err == nil || !strings.Contains(err.Error(), "store a "+role+" node") {
				t.Fatalf("stranding removal = %v, want refusal", err)
			}
		})
	}

	// Unguarded after-bundle roles keep accepting new inbound references
	// to their packaged nodes (no stored node required).
	t.Run("unguarded_ops_and_prose", func(t *testing.T) {
		opts := Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
		for _, role := range []string{"ops-runner", "prose-writer"} {
			candidate := mustRouting(t, `{"nodes":{"mine":{"*":"`+role+`:*"}}}`)
			cfg := Config{StructuredOverrides: map[string]json.RawMessage{ItemAgentTierRouting: json.RawMessage(`{}`)}}
			if err := CheckProjectTierRoutingWrite(opts, candidate, singleSlotTestRoles(true, ""), testHarnesses, cfg); err != nil {
				t.Fatalf("%s new inbound refused: %v", role, err)
			}
			if err := NewTierGraph(singleSlotTestRoles(true, ""), candidate, nil, testHarnesses).Err(); err != nil {
				t.Fatalf("%s global inbound graph: %v", role, err)
			}
		}
	})
}

// (6181) strict authorship at the pure validator: new or changed per-size
// selectors for any single-slot role refuse; unchanged legacy selectors
// and "*" authoring pass; multi-slot roles are unaffected.
func TestSingleSlotValidatePointersStrictAuthorship(t *testing.T) {
	for _, role := range singleSlotRoleNames {
		t.Run(role, func(t *testing.T) {
			// New per-size selector.
			cand := mustRouting(t, `{"nodes":{"`+role+`":{"small":"claude.large"}}}`)
			if err := ValidateSingleSlotPointers(cand, TierRouting{}); err == nil || !strings.Contains(err.Error(), "single-slot role") {
				t.Fatalf("new selector err = %v", err)
			}
			// Changed legacy selector.
			prior := mustRouting(t, `{"nodes":{"`+role+`":{"small":"claude.large"}}}`)
			changed := mustRouting(t, `{"nodes":{"`+role+`":{"small":"codex.large"}}}`)
			if err := ValidateSingleSlotPointers(changed, prior); err == nil {
				t.Fatal("changed legacy selector accepted")
			}
			// Unchanged legacy selector plus a new "*" authors fine.
			ok := mustRouting(t, `{"nodes":{"`+role+`":{"*":"codex.small","small":"claude.large"}}}`)
			if err := ValidateSingleSlotPointers(ok, prior); err != nil {
				t.Fatalf("unchanged legacy + star: %v", err)
			}
			// Removing a legacy selector authors fine.
			if err := ValidateSingleSlotPointers(TierRouting{}, prior); err != nil {
				t.Fatalf("removal: %v", err)
			}
		})
	}
	multi := mustRouting(t, `{"nodes":{"ticket-worker":{"small":"claude.large","*":"codex.*"}}}`)
	if err := ValidateSingleSlotPointers(multi, TierRouting{}); err != nil {
		t.Fatalf("multi-slot per-size authoring refused: %v", err)
	}
}

// (6181) retention through ordinary saves: pre-existing legacy selectors
// survive an unrelated scalar write and an unrelated routing edit
// verbatim, a changed selector is refused without publishing, and
// single_slot metadata is never serialized into config.json.
func TestSingleSlotLegacyRetentionOnUnrelatedSave(t *testing.T) {
	opts := Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
	seed := `{"nodes":{"decision":{"small":"claude.large"},"compaction-summary":{"medium":"codex.small"},"worker-supervisor-alert":{"small":"agy.large"}}}`
	seedGlobalRoutingRaw(t, opts, seed)
	path, err := GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(before), "single_slot") {
		t.Fatal("single_slot leaked into stored config seed")
	}

	r := NewResolver(opts, nil, nil, nil)
	if err := r.Set("workflow.lang", "ko", SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	// Unrelated routing edit: legacy selectors carried verbatim.
	candidate := mustRouting(t, `{"nodes":{"decision":{"small":"claude.large"},"compaction-summary":{"medium":"codex.small"},"worker-supervisor-alert":{"small":"agy.large"},"mine":{"*":"pi.*"}}}`)
	if err := r.SetStructured(ItemAgentTierRouting, json.RawMessage(`{"nodes":{"decision":{"small":"claude.large"},"compaction-summary":{"medium":"codex.small"},"worker-supervisor-alert":{"small":"agy.large"},"mine":{"*":"pi.*"}}}`), ScopeGlobal); err != nil {
		t.Fatalf("unrelated routing save: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	stored, _, err := ReadStoredConfig(opts, ScopeGlobal)
	if err != nil {
		t.Fatal(err)
	}
	got := mustRouting(t, string(stored.StructuredOverrides[ItemAgentTierRouting]))
	for role, want := range candidate.Nodes {
		gotPointers := got.Nodes[role]
		if len(gotPointers) != len(want) {
			t.Fatalf("%s stored = %v, want %v", role, gotPointers, want)
		}
		for selector, pointer := range want {
			if gotPointers[selector] != pointer {
				t.Fatalf("%s[%s] = %q, want retained %q", role, selector, gotPointers[selector], pointer)
			}
		}
	}
	if strings.Contains(string(raw), "single_slot") {
		t.Fatal("single_slot serialized into config.json")
	}

	// A changed legacy selector refuses and publishes nothing.
	changed := `{"nodes":{"decision":{"small":"codex.large"},"compaction-summary":{"medium":"codex.small"},"worker-supervisor-alert":{"small":"agy.large"},"mine":{"*":"pi.*"}}}`
	if err := r.SetStructured(ItemAgentTierRouting, json.RawMessage(changed), ScopeGlobal); err == nil || !strings.Contains(err.Error(), "single-slot") {
		t.Fatalf("changed legacy save err = %v", err)
	}
	stored, _, _ = ReadStoredConfig(opts, ScopeGlobal)
	if again := mustRouting(t, string(stored.StructuredOverrides[ItemAgentTierRouting])); again.Nodes[DecisionTierRole]["small"] != "claude.large" {
		t.Fatalf("refused save published: %+v", again.Nodes[DecisionTierRole])
	}
}

// (6181) first Project edit: the inherited Global value is the prior, so
// carrying its legacy selectors verbatim passes while changing one refuses.
func TestSingleSlotProjectFirstEditInheritsGlobalPrior(t *testing.T) {
	opts := Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir(), ProjectRoot: t.TempDir()}
	seedGlobalRoutingRaw(t, opts, `{"nodes":{"decision":{"small":"claude.large"}}}`)
	roles := singleSlotTestRoles(true, DecisionTierRole)
	current := Config{} // Project stores nothing yet.

	carry := mustRouting(t, `{"nodes":{"decision":{"small":"claude.large"},"mine":{"*":"pi.*"}}}`)
	if err := CheckProjectTierRoutingWrite(opts, carry, roles, testHarnesses, current); err != nil {
		t.Fatalf("carry inherited legacy: %v", err)
	}
	changed := mustRouting(t, `{"nodes":{"decision":{"small":"codex.large"}}}`)
	if err := CheckProjectTierRoutingWrite(opts, changed, roles, testHarnesses, current); err == nil || !strings.Contains(err.Error(), "single-slot") {
		t.Fatalf("changed inherited legacy err = %v", err)
	}
	starOnly := mustRouting(t, `{"nodes":{"decision":{"*":"codex.small"}}}`)
	if err := CheckProjectTierRoutingWrite(opts, starOnly, roles, testHarnesses, current); err != nil {
		t.Fatalf("star-only first edit: %v", err)
	}
}

// (6185)/(6186) explicit decision routes: multi-slot bundles resolve at
// the nominal small slot, single bundles at their model, harness and
// dynamic terminals keep caller/lead context, node chains walk, and a
// coincident bundle/alias named decision is ignored without "*". A
// dangling explicit route refuses with no default retry.
func TestDecisionExplicitMultiSingleAndContextRoutes(t *testing.T) {
	roles := singleSlotTestRoles(true, DecisionTierRole)
	graph := func(raw string, aliases map[string]string) *TierGraph {
		g := NewTierGraph(roles, mustRouting(t, raw), aliases, testHarnesses)
		if err := g.Err(); err != nil {
			t.Fatalf("graph %s: %v", raw, err)
		}
		return g
	}

	// Multi-slot bundle at nominal small; alias on decision:small ignored.
	multi := `{"nodes":{"decision":{"*":"multi:*"}},"bundles":{"multi":{"slots":{"small":{"harness":"codex","model":"multi-small","effort":"low"},"medium":{"harness":"codex","model":"multi-medium","effort":"high"}}}}}`
	g := graph(multi, map[string]string{"decision:small": "agy.large"})
	res, err := g.ResolveDecision("claude", "claude")
	if err != nil || res.Bundle != "multi" || res.Harness != "codex" || res.Size != "small" || res.Model != "multi-small" || res.Effort != "low" {
		t.Fatalf("multi decision = %+v, %v", res, err)
	}

	// Single-slot (single-model) bundle.
	single := `{"nodes":{"decision":{"*":"single"}},"bundles":{"single":{"harness":"agy","model":"single-m","effort":"high"}}}`
	res, err = graph(single, nil).ResolveDecision("claude", "claude")
	if err != nil || res.Bundle != "single" || res.Harness != "agy" || res.Size != "small" || res.Model != "single-m" {
		t.Fatalf("single decision = %+v, %v", res, err)
	}

	// Harness wildcard keeps the nominal size.
	res, err = graph(`{"nodes":{"decision":{"*":"codex.*"}}}`, nil).ResolveDecision("claude", "claude")
	if err != nil || res.Harness != "codex" || res.Size != "small" || res.Bundle != "" {
		t.Fatalf("harness decision = %+v, %v", res, err)
	}

	// Dynamic terminals keep caller/lead context.
	res, err = graph(`{"nodes":{"decision":{"*":"@lead.large"}}}`, nil).ResolveDecision("codex", "claude")
	if err != nil || res.Harness != "claude" || res.Size != "large" {
		t.Fatalf("@lead decision = %+v, %v", res, err)
	}
	res, err = graph(`{"nodes":{"decision":{"*":"@caller.medium"}}}`, nil).ResolveDecision("codex", "claude")
	if err != nil || res.Harness != "codex" || res.Size != "medium" {
		t.Fatalf("@caller decision = %+v, %v", res, err)
	}

	// Node chain.
	res, err = graph(`{"nodes":{"decision":{"*":"helper:*"},"helper":{"*":"claude.small"}}}`, nil).ResolveDecision("codex", "codex")
	if err != nil || res.Harness != "claude" || res.Size != "small" {
		t.Fatalf("chain decision = %+v, %v", res, err)
	}

	// No explicit "*": a same-name bundle and alias are both ignored and
	// the caller's lightweight default applies.
	raw := `{"bundles":{"decision":{"harness":"codex","model":"bundle-m"}}}`
	res, err = graph(raw, map[string]string{"decision:small": "codex.large"}).ResolveDecision("agy", "agy")
	if err != nil || res.Model != "gemini-4-hydrogen" || res.Harness != "agy" || res.Bundle != "" {
		t.Fatalf("unset decision with bundle+alias = %+v, %v, want agy default", res, err)
	}

	// Dangling explicit route: graph refusal, no harness-default retry.
	bad := NewTierGraph(roles, mustRouting(t, `{"nodes":{"decision":{"*":"absent:*"}}}`), nil, testHarnesses)
	if bad.Err() == nil {
		t.Fatal("dangling explicit decision graph loaded cleanly")
	}
	res, err = bad.ResolveDecision("claude", "claude")
	if err == nil || res.Model != "" {
		t.Fatalf("dangling ResolveDecision = %+v, %v, want refusal without default", res, err)
	}
}
