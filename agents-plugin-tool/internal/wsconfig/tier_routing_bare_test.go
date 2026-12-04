package wsconfig

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestTierRoutingBareRoutesBareSizesAndRoles(t *testing.T) {
	g := mustGraph(t, `{"bare":{"large":"claude.large","xlarge":"claude.xlarge"}}`, nil)
	for _, size := range []string{"large", "xlarge"} {
		res := mustResolve(t, g, size, "codex")
		if res.Harness != "claude" || res.Size != size || res.CallerFallthrough {
			t.Fatalf("bare %s on codex = %+v", size, res)
		}
		if got, want := res.Trace(), size+" -> claude."+size; got != want {
			t.Fatalf("trace = %q, want %q", got, want)
		}
	}
	// Unlisted sizes keep the caller-harness fallthrough.
	for _, size := range []string{"small", "medium"} {
		res := mustResolve(t, g, size, "codex")
		if res.Harness != "codex" || !res.CallerFallthrough {
			t.Fatalf("unrouted bare %s = %+v", size, res)
		}
	}
	// Role tiers reach the bare size last, so they follow the bare route too.
	role := mustResolve(t, g, "ticket-reviewer-design:large", "codex")
	if role.Harness != "claude" || role.Size != "large" {
		t.Fatalf("role on routed bare size = %+v", role)
	}
	// An explicit dotted token is never rewritten.
	explicit := mustResolve(t, g, "agy.large", "codex")
	if explicit.Harness != "agy" || explicit.Size != "large" {
		t.Fatalf("explicit agy.large = %+v", explicit)
	}
}

func TestTierRoutingBareWildcardAndPinnedSizes(t *testing.T) {
	g := mustGraph(t, `{"bare":{"*":"claude.*","small":"agy.medium"}}`, nil)
	if res := mustResolve(t, g, "large", "codex"); res.Harness != "claude" || res.Size != "large" {
		t.Fatalf("wildcard large = %+v", res)
	}
	// Exact beats the wildcard; a pinned size replaces the requested one.
	if res := mustResolve(t, g, "small", "codex"); res.Harness != "agy" || res.Size != "medium" {
		t.Fatalf("pinned small = %+v", res)
	}
	if got := g.BareTokens(); !slices.Equal(got, []string{"small", "medium", "large", "xlarge"}) {
		t.Fatalf("BareTokens = %v", got)
	}
	only := mustGraph(t, `{"bare":{"xlarge":"claude.xlarge","large":"claude.large"}}`, nil)
	if got := only.BareTokens(); !slices.Equal(got, []string{"large", "xlarge"}) {
		t.Fatalf("BareTokens = %v", got)
	}
}

func TestTierRoutingBareBundleTarget(t *testing.T) {
	g := mustGraph(t, `{"bundles":{"premium":{"harness":"claude","model":"opus"}},"bare":{"large":"premium"}}`, nil)
	res := mustResolve(t, g, "large", "codex")
	if res.Harness != "claude" || res.Bundle != "premium" || res.Size != "large" {
		t.Fatalf("bundle bare target = %+v", res)
	}
}

func TestTierRoutingBareValidation(t *testing.T) {
	for raw, want := range map[string]string{
		`{"bare":{"huge":"claude.large"}}`:                  "huge",
		`{"bare":{"large":"claude.huge"}}`:                  "huge",
		`{"bare":{"large":"nowhere.large"}}`:                "nowhere",
		`{"bare":{"large":"missing-bundle"}}`:               "missing-bundle",
		`{"bare":{"large":"mynode"},"nodes":{"mynode":{}}}`: "node",
	} {
		routing, err := ParseTierRouting(json.RawMessage(raw))
		if err == nil {
			g := NewTierGraph(testTierRoles, routing, nil, testHarnesses)
			err = g.Err()
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want mention of %q", raw, err, want)
		}
	}
	if _, err := ParseTierRouting(json.RawMessage(`{"bare":{"large":"claude.large"},"unknown":1}`)); err == nil {
		t.Fatal("unknown field accepted next to bare")
	}
}

func TestTierRoutingBareIsProjectScopeOnly(t *testing.T) {
	routing := mustRouting(t, `{"bare":{"large":"claude.large"}}`)
	if err := ValidateTierRoutingScope(routing, ScopeProject); err != nil {
		t.Fatalf("project scope refused bare: %v", err)
	}
	for _, scope := range []Scope{ScopeGlobal, ScopeBuiltin, ScopeRepo} {
		err := ValidateTierRoutingScope(routing, scope)
		if err == nil || !strings.Contains(err.Error(), "project scope only") {
			t.Errorf("scope %s: err = %v, want project-scope-only refusal", scope, err)
		}
	}
	if err := ValidateTierRoutingScope(mustRouting(t, `{"nodes":{"review":{"*":"codex.*"}}}`), ScopeGlobal); err != nil {
		t.Fatalf("global routing without bare refused: %v", err)
	}
	if !routing.RoutesBare("Large") || routing.RoutesBare("small") || routing.RoutesBare("agy.large") {
		t.Fatalf("RoutesBare: %+v", routing)
	}
	if !mustRouting(t, `{"bare":{"*":"claude.*"}}`).RoutesBare("small") {
		t.Fatal("wildcard bare does not route small")
	}
}

func TestLoadTierGraphProjectBareAppliesAndResetRestoresCallerFallthrough(t *testing.T) {
	opts := Options{ProjectRoot: t.TempDir(), ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
	r := NewResolver(opts, nil, nil, nil)
	if err := r.SetStructured(ItemAgentTierRouting, json.RawMessage(`{"bare":{"large":"claude.large"}}`), ScopeProject); err != nil {
		t.Fatal(err)
	}
	g, err := LoadTierGraph(opts, testTierRoles, testHarnesses)
	if err != nil {
		t.Fatal(err)
	}
	if res := mustResolve(t, g, "large", "codex"); res.Harness != "claude" {
		t.Fatalf("project bare not applied: %+v", res)
	}
	if err := r.UnsetStructured(ItemAgentTierRouting, ScopeProject); err != nil {
		t.Fatal(err)
	}
	g, err = LoadTierGraph(opts, testTierRoles, testHarnesses)
	if err != nil {
		t.Fatal(err)
	}
	if res := mustResolve(t, g, "large", "codex"); res.Harness != "codex" || !res.CallerFallthrough {
		t.Fatalf("reset did not restore the caller fallthrough: %+v", res)
	}
}

func TestGlobalBareIsRefusedWhenRead(t *testing.T) {
	home := t.TempDir()
	opts := Options{ConfigHome: home, CacheHome: t.TempDir()}
	global := filepath.Join(home, "config.json")
	if err := os.WriteFile(global, []byte(`{"schema_version":1,"structured_overrides":{"agent.tier_routing":{"bare":{"large":"agy.large"}}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := LoadTierRoutingScoped(opts); err == nil || !strings.Contains(err.Error(), "project scope only") {
		t.Fatalf("global bare read err = %v", err)
	}
	if _, _, err := LoadTierRoutingRevision(opts); err == nil || !strings.Contains(err.Error(), "project scope only") {
		t.Fatalf("global bare revision err = %v", err)
	}
	// The graph degrades to the legacy, caller-harness behaviour rather than
	// silently re-pointing bare sizes from a scope that must not carry them.
	g, err := LoadTierGraph(opts, testTierRoles, testHarnesses)
	if err != nil {
		t.Fatal(err)
	}
	if g.Err() == nil {
		if res := mustResolve(t, g, "large", "codex"); res.Harness != "codex" {
			t.Fatalf("global bare applied: %+v", res)
		}
	}
}
