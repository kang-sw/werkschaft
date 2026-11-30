package wsconfig

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const multiRouting = `{
	"bundles":{
		"budget":{"slots":{"small":{"harness":"codex","model":"rapid","effort":"low"},"medium":{"harness":"werk","provider":"openai","model":"fast"}}},
		"legacy":{"harness":"claude","model":"opus","effort":"high"}
	},
	"nodes":{"implement":{"*":"budget:*","large":"budget:medium"},"review":{"*":"legacy:small"},"explore":{"*":"budget"}}
}`

func TestTierRoutingMultiBundleSchema(t *testing.T) {
	routing := mustRouting(t, multiRouting)
	raw, err := json.Marshal(routing)
	if err != nil {
		t.Fatal(err)
	}
	if normalized := mustRouting(t, string(raw)); !reflect.DeepEqual(normalized, routing) {
		t.Fatalf("round trip changed bundles: %s", raw)
	}
	legacy, err := json.Marshal(routing.Bundles["legacy"])
	if err != nil || string(legacy) != `{"harness":"claude","model":"opus","effort":"high"}` {
		t.Fatalf("legacy wire shape = %s, %v", legacy, err)
	}
	for _, body := range []string{
		`{"slots":{}}`, `{"slots":null}`, `{"slots":{"huge":{"harness":"claude","model":"model"}}}`,
		`{"slots":{"small":null}}`, `{"slots":{"small":{"harness":"claude","model":"model","default":true}}}`,
		`{"slots":{"small":{"harness":"codex","provider":"openai","model":"model"}}}`,
		`{"slots":{"small":{"harness":"claude","model":"model"}},"model":""}`,
		`{"Slots":{"small":{"harness":"claude","model":"model"}},"effort":null}`,
	} {
		if _, err := ParseTierRouting(json.RawMessage(`{"bundles":{"bad":` + body + `}}`)); err == nil {
			t.Errorf("accepted %s", body)
		}
	}
	if _, err := ParseTierRouting(json.RawMessage(`{"nodes":{"bundle":{}},"bundles":{"bundle":{"harness":"claude","model":"m"}}}`)); err == nil {
		t.Fatal("accepted node/bundle name collision")
	}
}

func TestTierRoutingMultiBundleResolvesPinsAndCallerSink(t *testing.T) {
	harnesses := []string{"claude", "codex", "agy", "werk", "pi-rpc"}
	g := NewTierGraph(testTierRoles, mustRouting(t, multiRouting), nil, harnesses)
	if err := g.Err(); err != nil {
		t.Fatal(err)
	}
	for token, model := range map[string]string{"implement:small": "rapid", "implement:large": "fast", "review:xlarge": "opus", "budget:small": "rapid", "legacy:large": "opus", "legacy": "opus"} {
		res := mustResolve(t, g, token, "claude")
		if res.Model != model {
			t.Errorf("%s = %+v", token, res)
		}
	}
	for token, rank := range map[string]string{"implement:large": "medium", "review:xlarge": "small", "legacy:large": "large", "legacy": "xlarge", "budget:small": "small"} {
		if res := mustResolve(t, g, token, "claude"); res.Rank() != rank {
			t.Errorf("%s rank = %+v", token, res)
		}
	}
	for _, harness := range harnesses {
		for _, token := range []string{"implement:xlarge", "explore:xlarge", "budget:xlarge"} {
			res := mustResolve(t, g, token, harness)
			if res.Harness != harness || res.Rank() != "xlarge" || res.Bundle != "" || !res.CallerSink || !res.CallerFallthrough ||
				res.Hops[len(res.Hops)-1] != (TierHop{From: res.Hops[len(res.Hops)-1].From, To: harness + ".xlarge", Via: "caller_sink"}) {
				t.Errorf("%s/%s sink = %+v", harness, token, res)
			}
		}
	}
	if want := []string{"budget:small", "budget:medium", "legacy"}; !slices.Equal(g.BundleTokens(), want) {
		t.Fatalf("tokens = %v, want %v", g.BundleTokens(), want)
	}
	for _, token := range []string{"budget", "budget:*"} {
		if _, err := g.Resolve(token, "claude"); err == nil || !strings.Contains(err.Error(), "budget:small") {
			t.Errorf("direct %s error = %v", token, err)
		}
	}
	project := mustRouting(t, `{"bare":{"large":"budget:*","xlarge":"budget:small"},"nodes":{"explore":{"*":"budget:xlarge"}}}`)
	g = NewProjectTierGraph(testTierRoles, project, mustRouting(t, multiRouting), nil, harnesses, nil)
	for _, token := range []string{"large", "explore:small"} {
		if res := mustResolve(t, g, token, "agy"); !res.CallerSink || res.Harness != "agy" {
			t.Errorf("%s: %+v", token, res)
		}
	}
	if res := mustResolve(t, g, "xlarge", "agy"); res.Model != "rapid" || res.Rank() != "small" {
		t.Fatalf("bare pinned = %+v", res)
	}
}

func TestTierRoutingMultiBundleProjectIsolation(t *testing.T) {
	opts := Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
	project, err := Path(opts)
	if err != nil {
		t.Fatal(err)
	}
	save := func(path, raw string) {
		t.Helper()
		_, err := updateConfigFile(path, func(cfg *Config) error {
			cfg.StructuredOverrides = map[string]json.RawMessage{ItemAgentTierRouting: json.RawMessage(raw)}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	global, err := GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	load := func() *TierGraph {
		t.Helper()
		graph, err := LoadTierGraph(opts, testTierRoles, []string{"claude", "codex", "werk", "agy", "pi-rpc"})
		if err != nil {
			t.Fatal(err)
		}
		return graph
	}
	save(global, multiRouting)
	save(project, `{"nodes":{"legacy":{},"review":{"*":"legacy:*"},"implement":{"*":"budget:*"},"explore":{"*":"gone:*"}}}`)
	g := load()
	if err := g.Err(); err != nil {
		t.Fatal(err)
	}
	if res := mustResolve(t, g, "review:small", "agy"); res.Harness != "agy" || res.Bundle != "" {
		t.Fatalf("node shadow = %+v", res)
	}
	if res := mustResolve(t, g, "implement:small", "agy"); res.Model != "rapid" {
		t.Fatalf("inherited bundle = %+v", res)
	}
	if _, err := g.Resolve("explore:small", "agy"); err == nil || !strings.Contains(err.Error(), "gone") {
		t.Fatalf("dangling route = %v", err)
	}
	legacy := `{"nodes":{"implement":{"*":"budget"},"review":{"*":"claude.*"}},"bundles":{"budget":{"harness":"claude","model":"project"}},"bare":{"large":"gone:*"}}`
	save(project, legacy)
	for _, broken := range []string{`{"bundles":{"bad":{"slots":{}}}}`, `{"nodes":{"review":{"*":"global-gone:*"}}}`, `{"bare":{"small":"codex.*"}}`} {
		save(global, broken)
		g = load()
		if err := g.Err(); err != nil {
			t.Fatal(err)
		}
		if res := mustResolve(t, g, "implement:small", "agy"); res.Model != "project" {
			t.Fatalf("legacy shadow = %+v", res)
		}
		if res := mustResolve(t, g, "review:small", "agy"); res.Harness != "claude" {
			t.Fatalf("own route = %+v", res)
		}
		if _, err := g.Resolve("large", "agy"); err == nil || !strings.Contains(err.Error(), "Global tier routing") || !strings.Contains(err.Error(), "gone") {
			t.Fatalf("unreadable Global precedence = %v", err)
		}
	}
	save(project, `{"nodes":{"review":{"*":"budget:huge"}}}`)
	if err := load().Err(); err == nil || !strings.Contains(err.Error(), "huge") {
		t.Fatalf("stored unknown size = %v", err)
	}
}

func TestTierRoutingMultiBundleMaintainsHopLimit(t *testing.T) {
	routing := mustRouting(t, multiRouting)
	for i := range TierRoutingMaxHops {
		target := fmt.Sprintf("chain-%d:*", i+1)
		if i == TierRoutingMaxHops-1 {
			target = "budget:*"
		}
		routing.Nodes[fmt.Sprintf("chain-%d", i)] = map[string]string{"*": target}
	}
	if err := NewTierGraph(nil, routing, nil, nil).Err(); err == nil || !strings.Contains(err.Error(), "more than 8 hops") {
		t.Fatalf("bundle sink hop limit = %v", err)
	}
}
