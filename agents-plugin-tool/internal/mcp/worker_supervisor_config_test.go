package mcp

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

// The supervisor toggle is a harness-bucketed, lead-only knob whose
// scope-less write lands in the project for the session's chosen bucket;
// the guardrails are global integer knobs of at least 1. All three list in
// config.list with their builtins.
func TestSupervisorConfigKnobsTuneAndList(t *testing.T) {
	entry := registryEntryByKey(wsconfig.ItemAgentWorkerSupervisor)
	if !entry.HarnessBucketed() || !entry.RequiresLeadAuthority || !entry.ResolverBacked || entry.NoAgentVisible || !entry.RepoScoped() {
		t.Fatalf("toggle entry = %+v", entry)
	}
	for _, key := range []string{wsconfig.ItemAgentWorkerSupervisorCooldownMinutes, wsconfig.ItemAgentWorkerSupervisorAlertCap} {
		if e, ok := resolveConfigEntryForKey(key); !ok || e.Key != key {
			t.Fatalf("%s does not resolve to a config entry", key)
		}
	}
	defaults := builtinConfigDefaults()
	for key, want := range map[string]string{
		wsconfig.ItemAgentWorkerSupervisor:                "off",
		wsconfig.ItemAgentWorkerSupervisorCooldownMinutes: "15",
		wsconfig.ItemAgentWorkerSupervisorAlertCap:        "3",
	} {
		if defaults[key] != want {
			t.Fatalf("builtin %s = %q, want %q", key, defaults[key], want)
		}
	}

	root := t.TempDir()
	if out, err := exec.Command("git", "init", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	cacheHome, configHome := t.TempDir(), t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cacheHome)
	t.Setenv("XDG_CONFIG_HOME", configHome)
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: []string{
		"PATH=" + os.Getenv("PATH"),
		"SystemRoot=" + os.Getenv("SystemRoot"),
		"XDG_CACHE_HOME=" + cacheHome,
		"XDG_CONFIG_HOME=" + configHome,
	}})
	t.Cleanup(s.Close)
	key, err := NewAgentKeyStore().MintLead(root)
	if err != nil {
		t.Fatal(err)
	}

	listRaw, failed, _ := invokeToolRaw(t, s, "config.list", map[string]any{"session_key": key, "format": "json"})
	if failed {
		t.Fatalf("config.list failed: %s", listRaw)
	}
	var view configListView
	if err := json.Unmarshal([]byte(listRaw), &view); err != nil {
		t.Fatalf("decode config.list: %v\n%s", err, listRaw)
	}
	knobs := map[string]tuningKnob{}
	for _, k := range view.Knobs {
		knobs[k.ID] = k
	}
	for id, want := range map[string]string{
		wsconfig.ItemAgentWorkerSupervisor:                "off",
		wsconfig.ItemAgentWorkerSupervisorCooldownMinutes: "15",
		wsconfig.ItemAgentWorkerSupervisorAlertCap:        "3",
	} {
		knob, ok := knobs[id]
		if !ok || knob.Kind != "worker_supervisor" {
			t.Fatalf("knob %s = %+v (listed %v)", id, knob, ok)
		}
		if cur, ok := knob.Current.(map[string]any); !ok || cur["value"] != want || cur["scope"] != string(wsconfig.ScopeBuiltin) {
			t.Fatalf("%s current = %#v, want %q from builtin", id, knob.Current, want)
		}
	}

	tune := func(args map[string]any) (string, bool) {
		t.Helper()
		args["session_key"] = key
		text, failed, _ := invokeToolRaw(t, s, "config.tune", args)
		return text, failed
	}
	if text, failed := tune(map[string]any{"key": wsconfig.ItemAgentWorkerSupervisor, "harness": "codex", "value": "on"}); failed {
		t.Fatalf("toggle write refused: %s", text)
	}
	if text, failed := tune(map[string]any{"key": wsconfig.ItemAgentWorkerSupervisor, "harness": "codex", "value": "maybe"}); !failed {
		t.Fatalf("an invalid toggle value was accepted: %s", text)
	}
	for _, tc := range []struct {
		key, val string
		wantErr  bool
	}{
		{wsconfig.ItemAgentWorkerSupervisorCooldownMinutes, "30", false},
		{wsconfig.ItemAgentWorkerSupervisorCooldownMinutes, "0", true},
		{wsconfig.ItemAgentWorkerSupervisorAlertCap, "5", false},
		{wsconfig.ItemAgentWorkerSupervisorAlertCap, "-1", true},
	} {
		if text, failed := tune(map[string]any{"key": tc.key, "value": tc.val}); failed != tc.wantErr {
			t.Errorf("config.tune(%s=%q) failed=%v want %v: %s", tc.key, tc.val, failed, tc.wantErr, text)
		}
	}

	resolver := s.sessionResolver(key, nil)
	values, err := resolver.ListScalars(key, wsconfig.ItemAgentWorkerSupervisor)
	if err != nil {
		t.Fatal(err)
	}
	scopes := map[string]wsconfig.Scope{}
	for _, v := range values {
		scopes[v.Key] = v.Scope
	}
	if want := map[string]wsconfig.Scope{
		wsconfig.ItemAgentWorkerSupervisor + ".codex":     wsconfig.ScopeProject,
		wsconfig.ItemAgentWorkerSupervisorCooldownMinutes: wsconfig.ScopeGlobal,
		wsconfig.ItemAgentWorkerSupervisorAlertCap:        wsconfig.ScopeGlobal,
	}; len(scopes) != len(want) || scopes[wsconfig.ItemAgentWorkerSupervisor+".codex"] != want[wsconfig.ItemAgentWorkerSupervisor+".codex"] ||
		scopes[wsconfig.ItemAgentWorkerSupervisorCooldownMinutes] != wsconfig.ScopeGlobal || scopes[wsconfig.ItemAgentWorkerSupervisorAlertCap] != wsconfig.ScopeGlobal {
		t.Fatalf("stored scopes = %v, want %v", scopes, want)
	}
	if got := wsconfig.ResolveWorkerSupervisor(&resolver, key, "codex"); !got.Enabled || got.CooldownMinutes != 30 || got.AlertCap != 5 {
		t.Fatalf("codex = %+v", got)
	}
	if got := wsconfig.ResolveWorkerSupervisor(&resolver, key, "claude"); got.Enabled {
		t.Fatalf("claude enabled by the codex bucket: %+v", got)
	}
}

// The two packaged supervisor roles list as role nodes of agent.tier_routing,
// route to Caller small and medium by default, and take independent stage
// override through config.tune.
func TestSupervisorTierRoutingListsAndOverridesRoles(t *testing.T) {
	useResourceFixture(t, filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc"))
	f := daemonRenderFixture(t)
	rsrcRoot, err := f.s.rsrcRoot()
	if err != nil {
		t.Fatal(err)
	}
	registries := wsagent.BuiltinBackendRegistrations()
	nodes := func() map[string]wsconfig.TierNodeInfo {
		t.Helper()
		_, knob := tierRoutingTuningKnob(rsrcRoot, f.s.configOptions(), wsagent.BackendCodex, registries)
		if knob.Error != "" {
			t.Fatalf("tier routing knob error: %s", knob.Error)
		}
		cur, ok := knob.Current.(tierRoutingCurrent)
		if !ok {
			t.Fatalf("tier routing current = %#v", knob.Current)
		}
		out := map[string]wsconfig.TierNodeInfo{}
		for _, n := range cur.Nodes {
			out[n.Name] = n
		}
		return out
	}
	listed := nodes()
	for role, size := range map[string]string{wsagent.SupervisorTriageRole: "small", wsagent.SupervisorAlertRole: "medium"} {
		if n, ok := listed[role]; !ok || n.Kind != wsconfig.TierNodeRole || n.Size != size {
			t.Fatalf("role %s = %+v (listed %v)", role, n, ok)
		}
	}

	resolve := func(tier string) resolveAgentTierResult {
		t.Helper()
		resp := callToolOnce(t, f.s, 4, "config.resolve_agent", map[string]any{"tier": tier, "harness": "codex", "format": "json"})
		if toolIsError(t, resp) {
			t.Fatalf("resolve %s: %s", tier, toolText(t, resp))
		}
		var got resolveAgentTierResult
		if err := json.Unmarshal([]byte(toolText(t, resp)), &got); err != nil {
			t.Fatalf("decode %s: %v", resp, err)
		}
		return got
	}
	triage, alert := wsagent.SupervisorTriageRole+":small", wsagent.SupervisorAlertRole+":medium"
	if got := resolve(triage); got.Backend != wsagent.BackendCodex || got.Trace != triage+" -> small -> codex.small" {
		t.Fatalf("default triage = %+v", got)
	}
	if got := resolve(alert); got.Backend != wsagent.BackendCodex || got.Trace != alert+" -> medium -> codex.medium" {
		t.Fatalf("default alert = %+v", got)
	}

	if text, isErr := tuneRouting(t, f, 5, map[string]any{"nodes": map[string]any{
		wsagent.SupervisorTriageRole: map[string]any{"*": "claude.*"},
	}}, nil); isErr {
		t.Fatalf("supervisor role override refused: %s", text)
	}
	if got := resolve(triage); got.Backend != wsagent.BackendClaude || got.Trace != triage+" -> claude.small" {
		t.Fatalf("overridden triage = %+v", got)
	}
	if got := resolve(alert); got.Backend != wsagent.BackendCodex {
		t.Fatalf("the triage override moved the alert role: %+v", got)
	}
	if n := nodes()[wsagent.SupervisorTriageRole]; n.Pointers["*"] != "claude.*" {
		t.Fatalf("listed override = %+v", n)
	}
}
