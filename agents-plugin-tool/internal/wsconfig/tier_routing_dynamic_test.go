package wsconfig

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTierRoutingDynamicTargets(t *testing.T) {
	for _, kind := range []string{"@caller", "@lead"} {
		for _, pin := range append([]string{"*"}, TierSizes...) {
			for _, bare := range []bool{false, true} {
				routing := TierRouting{Nodes: map[string]map[string]string{"caller": {}, "lead": {}, "route": {"*": kind + "." + pin}}}
				token := "route:medium"
				if bare {
					routing.Bare = map[string]string{"medium": kind + "." + pin}
					token = "medium"
				}
				raw, _ := json.Marshal(routing)
				parsed, err := ParseTierRouting(raw)
				if err != nil {
					t.Fatal(err)
				}
				g := NewTierGraph(nil, parsed, nil, []string{"codex", "claude"})
				if err := g.Err(); err != nil {
					t.Fatal(err)
				}
				got, err := g.Resolve(token, "codex", "claude")
				if err != nil {
					t.Fatal(err)
				}
				h, size := "codex", pin
				if kind == "@lead" {
					h = "claude"
				}
				if pin == "*" {
					size = "medium"
				}
				if got.Harness != h || got.Size != size || got.CallerFallthrough || got.Hops[len(got.Hops)-1].Via != kind {
					t.Fatalf("%s %s: %+v", kind, pin, got)
				}
				fallback, err := g.Resolve(token, "codex")
				if err != nil || fallback.Harness != "codex" {
					t.Fatalf("fallback: %+v %v", fallback, err)
				}
				if _, err := g.Resolve(token, ""); err == nil || !strings.Contains(err.Error(), kind) {
					t.Fatalf("missing context: %v", err)
				}
				if _, err := g.Resolve(token, "unknown", "unknown"); err == nil {
					t.Fatal("unknown context accepted")
				}
				symbolic, err := g.Resolve(token, "<caller>")
				if err != nil || symbolic.Harness != kind {
					t.Fatalf("symbolic: %+v %v", symbolic, err)
				}
			}
		}
	}
}

func TestTierRoutingDynamicExceptionsBypassBare(t *testing.T) {
	g := NewTierGraph(nil, TierRouting{
		Nodes: map[string]map[string]string{"explicit": {"*": "@caller.*", "large": "@lead.small"}, "implicit": {}},
		Bare:  map[string]string{"*": "claude.xlarge"},
	}, nil, []string{"claude", "codex"})
	if err := g.Err(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ token, terminal string }{
		{"explicit:small", "codex.small"}, {"explicit:large", "claude.small"}, {"implicit:small", "claude.xlarge"},
	} {
		res, err := g.Resolve(tc.token, "codex", "claude")
		if err != nil || res.Terminal() != tc.terminal {
			t.Fatalf("%s: %+v %v", tc.token, res, err)
		}
	}
}

func TestTierRoutingDynamicGrammarAndAliasIsolation(t *testing.T) {
	for _, target := range []string{"@foo.*", "@caller:large", "@caller.huge", "@caller", "@lead.*.large"} {
		_, err := ParseTierRouting(json.RawMessage(`{"nodes":{"route":{"*":"` + target + `"}}}`))
		if err == nil || !strings.Contains(err.Error(), "@caller") {
			t.Fatalf("%s: %v", target, err)
		}
	}
	if _, err := ParseTierRouting(json.RawMessage(`{"bundles":{"lead":{"harness":"@lead","model":"m"}}}`)); err == nil {
		t.Fatal("dynamic bundle harness accepted")
	}
	g := mustGraph(t, `{"nodes":{"caller":{},"test":{"*":"@caller.*"}},"bundles":{"lead":{"harness":"codex","model":"m"}}}`, map[string]string{"bad": "@lead.large", "good": "codex.large", "test:small": "@caller.small"})
	for _, token := range []string{"@caller.large", "@lead.*", "@lead.haiku", "@lead", "bad", "test:small"} {
		if _, err := g.Resolve(token, "codex"); err == nil || !strings.Contains(err.Error(), "pointer targets") {
			t.Fatalf("%s: %v", token, err)
		}
	}
	for _, token := range []string{"good", "caller:large", "lead", "test:large"} {
		if _, err := g.Resolve(token, "codex"); err != nil {
			t.Fatalf("%s: %v", token, err)
		}
	}
	ordinary, err := ParseTierRouting(json.RawMessage(`{"nodes":{"route":{"*":"caller.large"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := NewTierGraph(nil, ordinary, nil, []string{"codex"}).Err(); err == nil || !strings.Contains(err.Error(), `unknown harness "caller"`) {
		t.Fatalf("ordinary harness: %v", err)
	}
}

func TestDirectLeadTier(t *testing.T) {
	g := mustGraph(t, `{"bare":{"*":"claude.large"}}`, nil)
	for _, size := range TierSizes {
		token := "  @LEAD." + strings.ToUpper(size) + "  "
		if got, ok := ParseDirectLeadTier(token); !ok || got != size {
			t.Fatalf("parse %q = %q, %v", token, got, ok)
		}
		if err := RefuseDirectDynamicTierToken(token); err != nil {
			t.Fatal(err)
		}
		if err := RefuseDynamicTierToken(token); err == nil {
			t.Fatal("alias guard accepted direct lead tier")
		}
		for _, tc := range []struct{ caller, lead, want string }{
			{"codex", "claude", "claude"},
			{"codex", "", "codex"},
			{"<caller>", "", "@lead"},
			{"codex", "<lead>", "@lead"},
		} {
			got, err := g.Resolve(token, tc.caller, tc.lead)
			if err != nil || got.Harness != tc.want || got.Size != size || got.CallerFallthrough || got.CallerSink || len(got.Hops) != 1 || got.Hops[0].Via != "@lead" {
				t.Fatalf("%q %+v: %+v, %v", token, tc, got, err)
			}
		}
		for _, tc := range []struct{ caller, lead string }{{"", ""}, {"unknown", ""}, {"codex", "unknown"}} {
			if _, err := g.Resolve(token, tc.caller, tc.lead); err == nil || !strings.Contains(err.Error(), "harness context") {
				t.Fatalf("runtime context %+v: %v", tc, err)
			}
		}
	}
	for _, token := range []string{"@lead", "@lead.*", "@lead.haiku", "@lead.sonnet", "@lead.opus", "@lead.light", "@lead.core", "@lead.deep", "@caller.small", "@caller.*", "@other.large"} {
		if _, ok := ParseDirectLeadTier(token); ok {
			t.Fatalf("parsed invalid direct tier %q", token)
		}
		if err := RefuseDirectDynamicTierToken(token); err == nil {
			t.Fatalf("allowed invalid direct tier %q", token)
		}
		if _, err := g.Resolve(token, "codex"); err == nil {
			t.Fatalf("resolved invalid direct tier %q", token)
		}
	}
	aliases, err := ParseTierAliases("bad=@lead.large")
	if err != nil || RefuseDynamicTierToken(aliases["bad"]) == nil {
		t.Fatalf("dynamic alias target was not refused: %v, %v", aliases, err)
	}
	aliasGraph := mustGraph(t, `{}`, map[string]string{"bad": "@lead.large"})
	if _, err := aliasGraph.Resolve("bad", "codex"); err == nil {
		t.Fatal("resolved dynamic alias")
	}
	var absent *TierGraph
	if _, err := absent.Resolve("@lead.small", "<caller>"); err != nil {
		t.Fatalf("nil graph preview: %v", err)
	}
	if _, err := absent.Resolve("@lead.small", ""); err == nil {
		t.Fatal("nil graph accepted missing runtime context")
	}
}
