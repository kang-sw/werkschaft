package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

const projectBareRouting = `{"bare":{"large":"claude.large","xlarge":"claude.xlarge"}}`

func setProjectRouting(t *testing.T, f *piRecordFixture, raw string) {
	t.Helper()
	resolver := wsconfig.NewResolver(f.s.sessionConfigOptions(f.leadKey), nil, nil, nil)
	if err := resolver.SetStructured(wsconfig.ItemAgentTierRouting, json.RawMessage(raw), wsconfig.ScopeProject); err != nil {
		t.Fatal(err)
	}
}

func resolveAgent(t *testing.T, f *piRecordFixture, id int, tier, harness string) resolveAgentTierResult {
	t.Helper()
	args := map[string]any{"session_key": f.leadKey, "tier": tier, "format": "json"}
	if harness != "" {
		args["harness"] = harness
	}
	resp := callToolOnce(t, f.s, id, "config.resolve_agent", args)
	if toolIsError(t, resp) {
		t.Fatalf("config.resolve_agent %s on %q: %s", tier, harness, toolText(t, resp))
	}
	var got resolveAgentTierResult
	if err := json.Unmarshal([]byte(toolText(t, resp)), &got); err != nil {
		t.Fatalf("decode %s: %v", resp, err)
	}
	return got
}

// A project routing's "bare" map re-points a bare size on config.resolve_agent
// and on role tiers whose chain ends at that size; an explicit <harness>.<size>
// is untouched; resetting the project value restores the caller's harness.
func TestProjectBareRoutingOnResolveAgent(t *testing.T) {
	f := roleRenderFixture(t)
	setProjectRouting(t, f, projectBareRouting)
	for i, size := range []string{"large", "xlarge"} {
		got := resolveAgent(t, f, 10+i, size, "codex")
		if got.Backend != "claude" || got.Model == "" || got.Trace != size+" -> claude."+size {
			t.Fatalf("bare %s on codex = %+v", size, got)
		}
	}
	role := resolveAgent(t, f, 20, "ticket-worker:large", "codex")
	if role.Backend != "claude" || role.Trace != "ticket-worker:large -> implement:large -> large -> claude.large" {
		t.Fatalf("role on routed bare size = %+v", role)
	}
	// Unlisted sizes keep the caller's harness; explicit agy.large stays agy.
	if got := resolveAgent(t, f, 21, "small", "codex"); got.Backend != "codex" {
		t.Fatalf("unrouted small = %+v", got)
	}
	if got := resolveAgent(t, f, 22, "agy.large", "codex"); got.Backend != "agy" {
		t.Fatalf("explicit agy.large = %+v", got)
	}

	resolver := wsconfig.NewResolver(f.s.sessionConfigOptions(f.leadKey), nil, nil, nil)
	if err := resolver.UnsetStructured(wsconfig.ItemAgentTierRouting, wsconfig.ScopeProject); err != nil {
		t.Fatal(err)
	}
	if got := resolveAgent(t, f, 23, "large", "codex"); got.Backend != "codex" {
		t.Fatalf("bare large after the project reset = %+v", got)
	}
}

// playbook.render recommends the routed binding for a bare tier_override and,
// for a daemon caller, for a role tier at a routed size; a native caller keeps
// its own harness's binding.
func TestProjectBareRoutingOnPlaybookRender(t *testing.T) {
	f := roleRenderFixture(t)
	setProjectRouting(t, f, projectBareRouting)
	nativeBaseline := metadata(renderResponse(t, f.s, f.leadKey, "role-pb", codexInitNative, nil))

	for _, size := range []string{"large", "xlarge"} {
		daemon := metadata(renderResponse(t, f.s, f.leadKey, "role-pb", codexInitDaemon, map[string]any{"tier_override": size}))
		if !strings.HasPrefix(daemon, "recommended-tier: claude."+size+"\n") {
			t.Fatalf("daemon tier_override %s metadata = %q", size, daemon)
		}
	}
	// The role's own size (medium) is not routed.
	if daemon := metadata(renderResponse(t, f.s, f.leadKey, "role-pb", codexInitDaemon, nil)); strings.Contains(daemon, "claude.") {
		t.Fatalf("unrouted medium role was re-pointed: %q", daemon)
	}
	if native := metadata(renderResponse(t, f.s, f.leadKey, "role-pb", codexInitNative, nil)); native != nativeBaseline {
		t.Fatalf("native metadata changed: %q vs %q", native, nativeBaseline)
	}

	// Removing the project value restores the caller-harness recommendation.
	resolver := wsconfig.NewResolver(f.s.sessionConfigOptions(f.leadKey), nil, nil, nil)
	if err := resolver.UnsetStructured(wsconfig.ItemAgentTierRouting, wsconfig.ScopeProject); err != nil {
		t.Fatal(err)
	}
	if daemon := metadata(renderResponse(t, f.s, f.leadKey, "role-pb", codexInitDaemon, map[string]any{"tier_override": "large"})); strings.Contains(daemon, "claude.") {
		t.Fatalf("tier_override large after reset = %q", daemon)
	}
}

// "bare" is project-only: config.tune refuses it in global scope and the echo
// of a project write traces the bare tokens it re-points.
func TestConfigTuneTierRoutingBareIsProjectOnly(t *testing.T) {
	f := roleRenderFixture(t)
	value := map[string]any{"bare": map[string]any{"large": "claude.large"}}
	text, isErr := tuneRouting(t, f, 1, value, map[string]any{"scope": "global"})
	if !isErr || !strings.Contains(text, "project scope only") {
		t.Fatalf("global bare = error %v: %s", isErr, text)
	}
	if got := storedRouting(t, f); got != "" {
		t.Fatalf("a refused global write stored %s", got)
	}
	// A node target is refused even in project scope.
	text, isErr = tuneRouting(t, f, 2, map[string]any{"bare": map[string]any{"large": "implement:*"}}, map[string]any{"scope": "project"})
	if !isErr {
		t.Fatalf("bare naming a node accepted: %s", text)
	}
	text, isErr = tuneRouting(t, f, 3, value, map[string]any{"scope": "project"})
	if isErr || !strings.Contains(text, "trace: large -> claude.large\n") {
		t.Fatalf("project bare write = error %v:\n%s", isErr, text)
	}
	if got := projectRouting(t, f); got != `{"bare":{"large":"claude.large"}}` {
		t.Fatalf("project routing = %s", got)
	}
	// config.list reports the bare map and its listed tokens as part of the knob.
	resp := callRaw(t, f, 4, "config.list", map[string]any{"format": "json"})
	knob := requireTuningKnob(t, parseTuningCatalogResponse(t, resp), wsconfig.ItemAgentTierRouting)
	raw, _ := json.Marshal(knob.Current)
	var cur tierRoutingCurrent
	if err := json.Unmarshal(raw, &cur); err != nil {
		t.Fatal(err)
	}
	if cur.Scope != wsconfig.ScopeProject || cur.Routing.Bare["large"] != "claude.large" {
		t.Fatalf("config.list current = %+v", cur)
	}
}

// A global file that stores bare is reported as an error instead of re-pointing
// bare sizes from a scope an older binary could not have honoured.
func TestConfigListGlobalBareReportsAnError(t *testing.T) {
	f := roleRenderFixture(t)
	path, err := wsconfig.GlobalPath(f.s.sessionConfigOptions(f.leadKey))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"schema_version":1,"structured_overrides":{"agent.tier_routing":{"bare":{"large":"agy.large"}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	wsconfig.InvalidatePath(path)
	resp := callRaw(t, f, 1, "config.list", map[string]any{"format": "json"})
	if toolIsError(t, resp) {
		t.Fatalf("config.list failed: %s", toolText(t, resp))
	}
	knob := requireTuningKnob(t, parseTuningCatalogResponse(t, resp), wsconfig.ItemAgentTierRouting)
	if !strings.Contains(knob.Error, "project scope only") {
		t.Fatalf("knob error = %q", knob.Error)
	}
	if got := resolveAgent(t, f, 2, "large", "codex"); got.Backend != "codex" {
		t.Fatalf("global bare re-pointed large: %+v", got)
	}
}

// config.list (text and JSON) and config.resolve_agent agree on a stored legacy
// own-bucket row whose backend names another harness: all report the slot's
// own harness, and the stored file is left alone.
func TestLegacyOwnBucketBackendAgreesAcrossConfigSurfaces(t *testing.T) {
	f := roleRenderFixture(t)
	path, err := wsconfig.Path(f.s.sessionConfigOptions(f.leadKey))
	if err != nil {
		t.Fatal(err)
	}
	const legacy = `{"schema_version":1,"agents":{"model_aliases":{"large":{"claude":{"backend":"agy","model":"opus","effort":"high"}}}}}`
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	wsconfig.InvalidatePath(path)
	if got := resolveAgent(t, f, 1, "large", "claude"); got.Backend != "claude" || got.Model != "opus" {
		t.Fatalf("config.resolve_agent = %+v", got)
	}
	text := toolText(t, callToolOnce(t, f.s, 2, "config.list", map[string]any{"session_key": f.leadKey}))
	if !strings.Contains(text, "claude: claude/opus effort=high") || strings.Contains(text, "claude: agy/opus") {
		t.Fatalf("config.list text does not report the healed backend:\n%s", text)
	}
	resp := callRaw(t, f, 3, "config.list", map[string]any{"format": "json"})
	if toolIsError(t, resp) {
		t.Fatalf("config.list: %s", toolText(t, resp))
	}
	var view struct {
		Config struct {
			Agents struct {
				ModelAliases map[string]map[string]struct {
					Backend string `json:"backend"`
					Model   string `json:"model"`
				} `json:"model_aliases"`
			} `json:"agents"`
		} `json:"config"`
	}
	if err := json.Unmarshal([]byte(toolText(t, resp)), &view); err != nil {
		t.Fatal(err)
	}
	if got := view.Config.Agents.ModelAliases["large"]["claude"]; got.Backend != "claude" || got.Model != "opus" {
		t.Fatalf("config.list model_aliases = %+v", got)
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != legacy {
		t.Fatalf("a read rewrote the stored file: %v", err)
	}
}

// The dashboard editor writes the global value, which cannot carry "bare": a
// draft preview that includes it reports the scope error, and a project bare
// value is shown as an override without leaking into the editor's value.
func TestDashboardTierRoutingViewRefusesGlobalBare(t *testing.T) {
	rsrc, opts := dashboardTierFixture(t)
	view, err := dashboardTierRoutingView(rsrc, opts, json.RawMessage(projectBareRouting), "claude", nil)
	if err == nil && !strings.Contains(view.Error, "project scope only") {
		t.Fatalf("draft with bare accepted: %+v", view)
	}
	if err != nil && !strings.Contains(err.Error(), "project scope only") {
		t.Fatalf("draft with bare err = %v", err)
	}

	resolver := wsconfig.NewResolver(opts, nil, nil, nil)
	if err := resolver.SetStructured(wsconfig.ItemAgentTierRouting, json.RawMessage(projectBareRouting), wsconfig.ScopeProject); err != nil {
		t.Fatal(err)
	}
	view, err = dashboardTierRoutingView(rsrc, opts, nil, "claude", nil)
	if err != nil || !view.ProjectOverride || len(view.Routing.Bare) != 0 {
		t.Fatalf("project bare view: override=%v bare=%v err=%v", view.ProjectOverride, view.Routing.Bare, err)
	}
}
