package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// projectRouting is the raw structured_overrides member of the project file.
func projectRouting(t *testing.T, f *piRecordFixture) string {
	t.Helper()
	path, err := wsconfig.Path(f.s.sessionConfigOptions(f.leadKey))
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
	routing, scope, shadowed, err := wsconfig.LoadTierRoutingScoped(f.s.sessionConfigOptions(f.leadKey))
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
	_, scope, shadowed, err = wsconfig.LoadTierRoutingScoped(f.s.sessionConfigOptions(f.leadKey))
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
	seedProjectTierRouting(t, f.s.sessionConfigOptions(f.leadKey), `{"nodes":{"Bad Name":{}}}`)
	if _, _, _, err := wsconfig.LoadTierRoutingScoped(f.s.sessionConfigOptions(f.leadKey)); err == nil || !strings.Contains(err.Error(), "lowercase slug") {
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
	cfg, err := wsconfig.LoadAgentTierConfig(f.s.sessionConfigOptions(f.leadKey))
	if err != nil {
		t.Fatal(err)
	}
	mapping := cfg.Agents.ModelAliases["small"]["werk"]
	if mapping.Backend != "" || mapping.Model != "anthropic/claude-haiku-4.5" {
		t.Fatalf("werk.small = %+v", mapping)
	}
	// The resolver reports werk, not the claude the model's prefix suggests.
	backend, model, _, from, err := wsconfig.ResolveAgentTierForHarness(f.s.sessionConfigOptions(f.leadKey), "small", "werk")
	if err != nil || backend != "werk" || model != "anthropic/claude-haiku-4.5" || from != "werk" {
		t.Fatalf("resolve werk.small = %s %s from %s, %v", backend, model, from, err)
	}
	if text, isErr := tune(3, "default", map[string]any{"tier": "large", "model": "claude-opus-4"}); isErr {
		t.Fatalf("default bucket refused: %s", text)
	}
	cfg, err = wsconfig.LoadAgentTierConfig(f.s.sessionConfigOptions(f.leadKey))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Agents.ModelAliases["large"]["default"].Backend; got != "claude" {
		t.Fatalf("default bucket backend = %q, want inferred claude", got)
	}
}

func seedProjectTierRouting(t *testing.T, opts wsconfig.Options, raw string) {
	t.Helper()
	path, err := wsconfig.Path(opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"structured_overrides":{"agent.tier_routing":`+raw+`}}`), 0600); err != nil {
		t.Fatal(err)
	}
	wsconfig.InvalidatePath(path)
}

func TestConfigTuneProjectTierRoutingBundleGuard(t *testing.T) {
	f := roleRenderFixture(t)
	opts := f.s.sessionConfigOptions(f.leadKey)
	old := `{"bundles":{"legacy":{"harness":"claude","model":"old"}}}`
	seedProjectTierRouting(t, opts, old)
	project := map[string]any{"scope": "project"}
	for i, raw := range []string{
		`{"bundles":{"legacy":{"harness":"claude","model":"changed"}}}`,
		`{"bundles":{"added":{"harness":"claude","model":"new"}}}`,
		`{"bundles":{"added":{"slots":{"small":{"harness":"claude","model":"new"}}}}}`,
	} {
		var value map[string]any
		if err := json.Unmarshal([]byte(raw), &value); err != nil {
			t.Fatal(err)
		}
		text, isErr := tuneRouting(t, f, i+1, value, project)
		if !isErr || !strings.Contains(text, "only be added or changed in Global scope") || projectRouting(t, f) != old {
			t.Fatalf("project write %s: %v %s", raw, isErr, text)
		}
	}
	global := map[string]any{"bundles": map[string]any{"shared": map[string]any{"harness": "claude", "model": "global"}}}
	if text, isErr := tuneRouting(t, f, 4, global, nil); isErr {
		t.Fatal(text)
	}
	var value map[string]any
	if err := json.Unmarshal([]byte(`{"nodes":{"review":{"*":"shared:*"}}}`), &value); err != nil {
		t.Fatal(err)
	}
	if text, isErr := tuneRouting(t, f, 5, value, project); isErr {
		t.Fatal(text)
	}
	if got := projectRouting(t, f); strings.Contains(got, "legacy") || !strings.Contains(got, "shared:*") {
		t.Fatalf("project did not delete legacy bundle or save global pointer: %s", got)
	}
}

func TestProjectTierPinConfigTune(t *testing.T) {
	f := roleRenderFixture(t)
	opts := f.s.sessionConfigOptions(f.leadKey)
	id := 0
	tune := func(raw string, extra map[string]any) (string, bool) {
		t.Helper()
		var value map[string]any
		if err := json.Unmarshal([]byte(raw), &value); err != nil {
			t.Fatal(err)
		}
		id++
		return tuneRouting(t, f, id, value, extra)
	}
	const global = `{"bundles":{"shared":{"harness":"claude","model":"global"},"ws-pin-g":{"harness":"claude","model":"g"}}}`
	if text, isErr := tune(global, nil); isErr {
		t.Fatal(text)
	}
	seedProjectTierRouting(t, opts, `{"bundles":{"legacy":{"harness":"claude","model":"old"}}}`)
	project := map[string]any{"scope": "project"}
	accept := func(raw string) {
		t.Helper()
		text, isErr := tune(raw, project)
		if isErr || projectRouting(t, f) != raw || storedRouting(t, f) != global {
			t.Fatalf("project write %s = error %v: %s\nproject %s\nglobal %s", raw, isErr, text, projectRouting(t, f), storedRouting(t, f))
		}
	}
	refuse := func(raw string) {
		t.Helper()
		before, beforeGlobal := projectRouting(t, f), globalFile(t, f)
		if text, isErr := tune(raw, project); !isErr || projectRouting(t, f) != before || globalFile(t, f) != beforeGlobal {
			t.Fatalf("project write %s = error %v: %s", raw, isErr, text)
		}
	}
	// Staged edits: the pin first, unreferenced, beside the legacy bundle.
	accept(`{"bundles":{"legacy":{"harness":"claude","model":"old"},"ws-pin-a":{"harness":"claude","model":"one"}}}`)
	accept(`{"bundles":{"legacy":{"harness":"claude","model":"old"},"ws-pin-a":{"harness":"claude","model":"two"}}}`)
	accept(`{"bundles":{"ws-pin-a":{"harness":"claude","model":"two"}},"nodes":{"review":{"large":"ws-pin-a"}}}`)
	graph, err := f.s.tierGraph(opts)
	if err != nil {
		t.Fatal(err)
	}
	if res, err := graph.Resolve("review:large", "claude"); err != nil || res.Bundle != "ws-pin-a" || res.Model != "two" {
		t.Fatalf("review:large = %+v, %v", res, err)
	}
	refuse(`{"bundles":{"ws-pin-g":{"harness":"claude","model":"g"}}}`)
	refuse(`{"bundles":{"ws-pin-a":{"slots":{"small":{"harness":"claude","model":"two"}}}}}`)
	refuse(`{"bundles":{"ws-pin-A":{"harness":"claude","model":"two"}}}`)

	path, err := wsconfig.GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	wsconfig.InvalidatePath(path)
	refuse(`{"bundles":{"ws-pin-a":{"harness":"claude","model":"two"},"ws-pin-b":{"harness":"claude","model":"new"}},"nodes":{"review":{"large":"ws-pin-a"}}}`)
	if err := os.WriteFile(path, []byte(`{"structured_overrides":{"agent.tier_routing":`+global+`}}`), 0600); err != nil {
		t.Fatal(err)
	}
	wsconfig.InvalidatePath(path)
	accept(`{"nodes":{"review":{"large":"shared:large"}}}`)
}
