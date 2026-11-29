package mcp

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// projectRouting is the raw structured_overrides member of the project file.
func projectRouting(t *testing.T, f *piRecordFixture) string {
	t.Helper()
	path, err := wsconfig.Path(f.s.configOptions())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		StructuredOverrides map[string]json.RawMessage `json:"structured_overrides"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatalf("project file: %v", err)
	}
	member := file.StructuredOverrides[wsconfig.ItemAgentTierRouting]
	if member == nil {
		return ""
	}
	var compact strings.Builder
	var generic any
	if err := json.Unmarshal(member, &generic); err != nil {
		t.Fatal(err)
	}
	out, _ := json.Marshal(generic)
	compact.Write(out)
	return compact.String()
}

func TestConfigTuneTierRoutingProjectScope(t *testing.T) {
	f := roleRenderFixture(t)
	initializePi(t, f.s)
	globalValue := map[string]any{"nodes": map[string]any{"ticket-worker": map[string]any{"*": "review:*"}}}
	projectValue := map[string]any{"nodes": map[string]any{"ticket-worker": map[string]any{"large": "claude.large"}}}

	if text, isErr := tuneRouting(t, f, 1, globalValue, nil); isErr {
		t.Fatalf("global write refused: %s", text)
	}
	text, isErr := tuneRouting(t, f, 2, projectValue, map[string]any{"scope": "project"})
	if isErr {
		t.Fatalf("project write refused: %s", text)
	}
	if !strings.Contains(text, wsconfig.ItemAgentTierRouting+": ") || !strings.Contains(text, "[scope:project]") {
		t.Fatalf("echo does not name the project write: %s", text)
	}
	// The project value is its own file's member and replaces the global one
	// whole: the global pointer is not merged in.
	if got := projectRouting(t, f); got != `{"nodes":{"ticket-worker":{"large":"claude.large"}}}` {
		t.Fatalf("project routing = %s", got)
	}
	if got := storedRouting(t, f); !strings.Contains(got, `"review:*"`) {
		t.Fatalf("a project write changed the global value: %s", got)
	}
	routing, scope, shadowed, err := wsconfig.LoadTierRoutingScoped(f.s.configOptions())
	if err != nil || scope != wsconfig.ScopeProject || !shadowed {
		t.Fatalf("scoped load = %+v, %s, shadowed=%v, %v", routing, scope, shadowed, err)
	}
	if _, ok := routing.Nodes["ticket-worker"]["*"]; ok {
		t.Fatalf("project value merged the global pointer: %+v", routing)
	}
	// The write echo traces the effective (project) graph on the caller's harness.
	if !strings.Contains(text, "trace: ticket-worker:large -> claude.large\n") {
		t.Fatalf("echo does not trace the project route:\n%s", text)
	}
	if !strings.Contains(text, "trace: ticket-worker:medium -> implement:medium -> medium -> pi.medium\n") {
		t.Fatalf("echo does not show the packaged pointer for the unmerged selector:\n%s", text)
	}

	// A global write while a project value is set is reported as shadowed.
	text, isErr = tuneRouting(t, f, 3, globalValue, nil)
	if isErr || !strings.Contains(text, "shadowed: effective "+wsconfig.ItemAgentTierRouting+" [scope:project]") {
		t.Fatalf("global write under a project value = error %v: %s", isErr, text)
	}

	// config.list shows the layer in effect and the hidden global value.
	resp := callRaw(t, f, 4, "config.list", map[string]any{"format": "json"})
	knob := requireTuningKnob(t, parseTuningCatalogResponse(t, resp), wsconfig.ItemAgentTierRouting)
	raw, _ := json.Marshal(knob.Current)
	var cur tierRoutingCurrent
	if err := json.Unmarshal(raw, &cur); err != nil {
		t.Fatal(err)
	}
	if cur.Scope != wsconfig.ScopeProject || !cur.ShadowedGlobal || cur.Routing.Nodes["ticket-worker"]["large"] != "claude.large" {
		t.Fatalf("config.list current = %+v", cur)
	}
	// Effective pointers come from the project graph: the global "*" override
	// (review:*) is gone, so the packaged implement:* pointer shows again.
	for _, n := range cur.Nodes {
		if n.Name == "ticket-worker" && (n.Pointers["large"] != "claude.large" || n.Pointers["*"] != "implement:*") {
			t.Fatalf("effective pointers ignore the project value: %+v", n)
		}
	}

	// A project value that fails validation is refused before any write.
	text, isErr = tuneRouting(t, f, 5, map[string]any{"nodes": map[string]any{"x": map[string]any{"*": "nosuch:*"}}}, map[string]any{"scope": "project"})
	if !isErr {
		t.Fatalf("invalid project graph accepted: %s", text)
	}
	if got := projectRouting(t, f); got != `{"nodes":{"ticket-worker":{"large":"claude.large"}}}` {
		t.Fatalf("a refused write changed the project value: %s", got)
	}

	// Resetting the project scope lets the global graph apply again.
	text, isErr = tuneRouting(t, f, 6, nil, map[string]any{"scope": "project", "reset": true})
	if isErr || !strings.Contains(text, "reset [scope:project]") || !strings.Contains(text, "effective: "+wsconfig.ItemAgentTierRouting+" [scope:global]") {
		t.Fatalf("project reset = error %v: %s", isErr, text)
	}
	if got := projectRouting(t, f); got != "" {
		t.Fatalf("reset left %s", got)
	}
	_, scope, shadowed, err = wsconfig.LoadTierRoutingScoped(f.s.configOptions())
	if err != nil || scope != wsconfig.ScopeGlobal || shadowed {
		t.Fatalf("after reset: scope %s shadowed %v err %v", scope, shadowed, err)
	}

	// Repo and session stay refused.
	for i, scope := range []string{"repo", "session"} {
		text, isErr := tuneRouting(t, f, 10+i, projectValue, map[string]any{"scope": scope})
		if !isErr || !strings.Contains(text, "never "+scope+"-scoped") {
			t.Fatalf("%s scope = error %v: %s", scope, isErr, text)
		}
	}
}

// A project value that does not parse is the effective value's error, not a
// silent fall back to the global graph.
func TestConfigListTierRoutingProjectParseError(t *testing.T) {
	f := roleRenderFixture(t)
	resolver := wsconfig.NewResolver(f.s.configOptions(), nil, nil, nil)
	if err := resolver.SetStructured(wsconfig.ItemAgentTierRouting, json.RawMessage(`{"nodes":{"Bad Name":{}}}`), wsconfig.ScopeProject); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := wsconfig.LoadTierRoutingScoped(f.s.configOptions()); err == nil || !strings.Contains(err.Error(), "lowercase slug") {
		t.Fatalf("project parse error = %v", err)
	}
	resp := callRaw(t, f, 1, "config.list", map[string]any{"format": "json"})
	if toolIsError(t, resp) {
		t.Fatalf("config.list failed: %s", toolText(t, resp))
	}
	knob := requireTuningKnob(t, parseTuningCatalogResponse(t, resp), wsconfig.ItemAgentTierRouting)
	if !strings.Contains(knob.Error, "lowercase slug") {
		t.Fatalf("knob error = %q", knob.Error)
	}
}

// config.tune refuses an agents.tier backend naming another harness: the slot
// is launched on the bucket's own harness, so the write routes through
// agent.tier_routing instead. The default bucket keeps its free-form backend,
// and werk keeps an omitted backend for a vendor-prefixed model.
func TestConfigTuneAgentTierRefusesCrossBackend(t *testing.T) {
	f := roleRenderFixture(t)
	tune := func(id int, harness string, value map[string]any) (string, bool) {
		args := map[string]any{"key": "agents.tier", "scope": "global", "harness": harness, "value": value}
		resp := callRaw(t, f, id, "config.tune", args)
		return toolText(t, resp), toolIsError(t, resp)
	}
	text, isErr := tune(1, "agy", map[string]any{"tier": "large", "backend": "claude", "model": "sonnet"})
	if !isErr || !strings.Contains(text, "agent.tier_routing") {
		t.Fatalf("agy bucket naming claude = error %v: %s", isErr, text)
	}
	if text, isErr := tune(2, "werk", map[string]any{"tier": "small", "model": "anthropic/claude-haiku-4.5"}); isErr {
		t.Fatalf("werk write refused: %s", text)
	}
	cfg, err := wsconfig.LoadAgentTierConfig(f.s.configOptions())
	if err != nil {
		t.Fatal(err)
	}
	mapping := cfg.Agents.ModelAliases["small"]["werk"]
	if mapping.Backend != "" || mapping.Model != "anthropic/claude-haiku-4.5" {
		t.Fatalf("werk.small = %+v", mapping)
	}
	// The resolver reports werk, not the claude the model's prefix suggests.
	backend, model, _, from, err := wsconfig.ResolveAgentTierForHarness(f.s.configOptions(), "small", "werk")
	if err != nil || backend != "werk" || model != "anthropic/claude-haiku-4.5" || from != "werk" {
		t.Fatalf("resolve werk.small = %s %s from %s, %v", backend, model, from, err)
	}
	if text, isErr := tune(3, "default", map[string]any{"tier": "large", "model": "claude-opus-4"}); isErr {
		t.Fatalf("default bucket refused: %s", text)
	}
	cfg, err = wsconfig.LoadAgentTierConfig(f.s.configOptions())
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Agents.ModelAliases["large"]["default"].Backend; got != "claude" {
		t.Fatalf("default bucket backend = %q, want inferred claude", got)
	}
}
