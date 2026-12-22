package wsagent

import (
	"encoding/json"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// workflowModeKeys is the harness key store plus layered session-scope
// config reads: the daemon's AgentKeyStore provides the same
// wsconfig.SessionReader surface in production (lead and token routes
// share one runner and key store), with the stored values here standing
// in for session overrides, walked through the parent chain like the
// daemon's session records.
type workflowModeKeys struct {
	*fakeKeys
	values map[string]string
}

func (k *workflowModeKeys) GetOverride(key, item string) (string, bool) {
	if item != wsconfig.ItemWorkflowMode {
		return "", false
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	for key != "" {
		if value, ok := k.values[key]; ok {
			return value, true
		}
		key = k.policyParents[key]
	}
	return "", false
}

func (k *workflowModeKeys) setSession(key, value string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if value == "" {
		delete(k.values, key)
		return
	}
	k.values[key] = value
}

var workflowModeRoles = []wsconfig.TierRole{
	{Name: "sw-role", Parent: "implement:*", Size: "medium", Modes: []string{"wsflow"}},
	{Name: "shared-role", Parent: "implement:*", Size: "small", Modes: []string{"vanilla", "wsflow"}},
	{Name: "vanilla-role", Parent: "implement:*", Size: "large", Modes: []string{"vanilla"}},
	{Name: wsconfig.DecisionTierRole, Size: wsconfig.SingleSlotNominalTier(wsconfig.DecisionTierRole), Modes: []string{"wsflow", "vanilla"}},
}

func workflowModeHarness(t *testing.T) (*harness, *workflowModeKeys) {
	t.Helper()
	h := routingHarnessWithRoles(t, workflowModeRoles)
	keys := &workflowModeKeys{fakeKeys: h.keys, values: map[string]string{}}
	h.runner.opts.Keys = keys
	setTierRouting(t, h.config.Config, `{
		"nodes":{"mine":{"*":"sw-role:*"}},
		"bundles":{"note-bundle":{"harness":"claude","model":"claude-medium","effort":"low"}}
	}`)
	return h, keys
}

func setWorkflowMode(t *testing.T, cfg wsconfig.Options, scope wsconfig.Scope, value string) {
	t.Helper()
	resolver := wsconfig.NewResolver(cfg, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemWorkflowMode, value, wsconfig.SetOptions{ExplicitScope: scope}); err != nil {
		t.Fatal(err)
	}
}

func workflowModeRoutes(t *testing.T, h *harness, caller AgentCaller) map[string]AgentRouteEntry {
	t.Helper()
	tiers, err := h.runner.AgentTiers(caller)
	if err != nil {
		t.Fatal(err)
	}
	if tiers.Routing == nil || tiers.Routing.Error != "" {
		t.Fatalf("routing = %+v", tiers.Routing)
	}
	routes := map[string]AgentRouteEntry{}
	for _, e := range tiers.Routing.Routes {
		routes[e.Tier] = e
	}
	return routes
}

func requireRouteModes(t *testing.T, routes map[string]AgentRouteEntry, token string, want []string) {
	t.Helper()
	e, ok := routes[token]
	if !ok {
		t.Fatalf("route %q missing from %v", token, routeTokens(routes))
	}
	if !reflect.DeepEqual(e.Modes, want) {
		t.Fatalf("route %q Modes = %v, want %v", token, e.Modes, want)
	}
}

func requireRouteAbsent(t *testing.T, routes map[string]AgentRouteEntry, token string) {
	t.Helper()
	if _, ok := routes[token]; ok {
		t.Fatalf("route %q must be filtered out in this mode, routes = %v", token, routeTokens(routes))
	}
}

func routeTokens(routes map[string]AgentRouteEntry) []string {
	out := make([]string, 0, len(routes))
	for token := range routes {
		out = append(out, token)
	}
	return out
}

// Discovery follows the caller's effective workflow.mode through scoped
// toggles (global, then a session override winning over it, then back),
// groups/user nodes/bundles stay unrestricted, and resolution is never
// filtered: an explicit filtered role, a stored user-node pointer to one,
// and a bundle all still spawn in vanilla.
func TestAgentTiersWorkflowModeScopedToggles(t *testing.T) {
	t.Parallel()
	h, keys := workflowModeHarness(t)
	caller := h.leadCaller()
	caller.PolicyKey = "mode-lead-key"

	// No stored mode: the builtin wsflow floor offers wsflow roles only.
	routes := workflowModeRoutes(t, h, caller)
	requireRouteModes(t, routes, "sw-role:medium", []string{"wsflow"})
	requireRouteModes(t, routes, "shared-role:small", []string{"vanilla", "wsflow"})
	requireRouteModes(t, routes, wsconfig.DecisionTierRole+":small", []string{"wsflow", "vanilla"})
	requireRouteAbsent(t, routes, "vanilla-role:large")
	requireRouteModes(t, routes, "implement:medium", nil)
	requireRouteModes(t, routes, "mine:small", nil)

	// Additive JSON shape: modes on packaged-role entries only.
	encoded, err := json.Marshal(routes["sw-role:medium"])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"modes":["wsflow"]`) {
		t.Fatalf("sw-role entry JSON = %s, want additive modes", encoded)
	}
	for _, token := range []string{"implement:medium", "mine:small"} {
		encoded, err := json.Marshal(routes[token])
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(encoded), `"modes"`) {
			t.Fatalf("%s entry JSON = %s, want modes omitted", token, encoded)
		}
	}

	// Global vanilla: wsflow-only offers leave discovery; shared, the
	// decision role, groups, user nodes and bundles stay.
	setWorkflowMode(t, caller.Config, wsconfig.ScopeGlobal, "vanilla")
	routes = workflowModeRoutes(t, h, caller)
	requireRouteAbsent(t, routes, "sw-role:medium")
	requireRouteModes(t, routes, "shared-role:small", []string{"vanilla", "wsflow"})
	requireRouteModes(t, routes, "vanilla-role:large", []string{"vanilla"})
	requireRouteModes(t, routes, wsconfig.DecisionTierRole+":small", []string{"wsflow", "vanilla"})
	requireRouteModes(t, routes, "implement:medium", nil)
	requireRouteModes(t, routes, "mine:small", nil)
	tiers, err := h.runner.AgentTiers(caller)
	if err != nil {
		t.Fatal(err)
	}
	if len(tiers.Routing.Bundles) != 1 || tiers.Routing.Bundles[0].Tier != "note-bundle" || tiers.Routing.Bundles[0].Modes != nil {
		t.Fatalf("bundles in vanilla = %+v, want the unrestricted bundle offer", tiers.Routing.Bundles)
	}

	// Filtering is discovery, not permission: explicit tiers and stored
	// references to a filtered role still resolve and spawn.
	if got := h.spawnBinding(caller, "sw-role:medium"); got.Model != "claude-medium" {
		t.Fatalf("explicit filtered role in vanilla = %+v", got)
	}
	if got := h.spawnBinding(caller, "mine:medium"); got.Model != "claude-medium" {
		t.Fatalf("stored user-node pointer to filtered role in vanilla = %+v", got)
	}
	if got := h.spawnBinding(caller, "note-bundle"); got.Model != "claude-medium" {
		t.Fatalf("bundle in vanilla = %+v", got)
	}

	// A session override wins over the global value, scoped to this
	// caller: wsflow offers return for the lead only.
	keys.setSession("mode-lead-key", "wsflow")
	routes = workflowModeRoutes(t, h, caller)
	requireRouteModes(t, routes, "sw-role:medium", []string{"wsflow"})
	requireRouteAbsent(t, routes, "vanilla-role:large")

	// Clearing the session override falls back to the global vanilla.
	keys.setSession("mode-lead-key", "")
	requireRouteAbsent(t, workflowModeRoutes(t, h, caller), "sw-role:medium")

	// Toggling the global value back restores the wsflow view.
	setWorkflowMode(t, caller.Config, wsconfig.ScopeGlobal, "wsflow")
	routes = workflowModeRoutes(t, h, caller)
	requireRouteModes(t, routes, "sw-role:medium", []string{"wsflow"})
	requireRouteAbsent(t, routes, "vanilla-role:large")

	// A hand-edited unknown stored mode falls back to the default
	// policy instead of wedging or emptying discovery.
	setWorkflowMode(t, caller.Config, wsconfig.ScopeGlobal, "bogus")
	if got := h.runner.callerWorkflowMode(caller); got != "wsflow" {
		t.Fatalf("invalid stored mode resolves to %q, want wsflow", got)
	}
	routes = workflowModeRoutes(t, h, caller)
	requireRouteModes(t, routes, "sw-role:medium", []string{"wsflow"})
	requireRouteAbsent(t, routes, "vanilla-role:large")
}

// A child minted under a lead's session inherits the lead's session
// workflow.mode through the key parent chain, like every other
// session-scope override.
func TestAgentTiersWorkflowModeInheritedSessionOverride(t *testing.T) {
	t.Parallel()
	h, keys := workflowModeHarness(t)
	caller := h.leadCaller()
	caller.PolicyKey = "mode-parent-key"
	setWorkflowMode(t, caller.Config, wsconfig.ScopeGlobal, "wsflow")
	keys.setSession("mode-parent-key", "vanilla")

	id := h.agentSpawn(caller, AgentSpawnRequest{Prompt: "x", Tier: "small", Authority: "read-only"})
	child := h.holderOf(id)
	if child.PolicyKey == caller.PolicyKey {
		t.Fatalf("child PolicyKey = %q, want a minted child key", child.PolicyKey)
	}
	routes := workflowModeRoutes(t, h, child)
	requireRouteAbsent(t, routes, "sw-role:medium")
	requireRouteModes(t, routes, "vanilla-role:large", []string{"vanilla"})
}

// Without a SessionReader key store the session layer is simply absent:
// project/repo/global resolution through the caller's config still
// drives discovery (the rejectBareSpawnTier fallback shape).
func TestCallerWorkflowModeWithoutSessionReader(t *testing.T) {
	t.Parallel()
	h := routingHarnessWithRoles(t, workflowModeRoles)
	caller := h.leadCaller()
	caller.PolicyKey = "mode-lead-key"
	if got := h.runner.callerWorkflowMode(caller); got != "wsflow" {
		t.Fatalf("unset mode = %q, want wsflow", got)
	}
	setWorkflowMode(t, caller.Config, wsconfig.ScopeGlobal, "vanilla")
	if got := h.runner.callerWorkflowMode(caller); got != "vanilla" {
		t.Fatalf("global vanilla without a session reader = %q, want vanilla", got)
	}
	setWorkflowMode(t, caller.Config, wsconfig.ScopeGlobal, "bogus")
	if got := h.runner.callerWorkflowMode(caller); got != "wsflow" {
		t.Fatalf("invalid stored mode = %q, want wsflow fallback", got)
	}
}

// A captured caller pin wins over live configuration in both directions:
// the MCP layer stamps every agent caller with its connection's immutable
// captured mode, so a later workflow.mode edit must not change a live
// session's discovery view. An unknown pin is not a capture and falls
// through to live resolution, as does a holder record's hiding
// restriction when the caller itself carries no pin.
func TestCallerWorkflowModeCapturedPinWinsOverLiveConfig(t *testing.T) {
	t.Parallel()
	h, _ := workflowModeHarness(t)
	caller := h.leadCaller()
	caller.PolicyKey = "mode-lead-key"
	setWorkflowMode(t, caller.Config, wsconfig.ScopeGlobal, "vanilla")
	if got := h.runner.callerWorkflowMode(caller); got != "vanilla" {
		t.Fatalf("unpinned global vanilla = %q, want vanilla", got)
	}

	pinnedWSFlow := caller
	pinnedWSFlow.ParentWorkflowMode = wsflowmode.ModeWSFlow
	if got := h.runner.callerWorkflowMode(pinnedWSFlow); got != "wsflow" {
		t.Fatalf("wsflow pin over global vanilla = %q, want wsflow", got)
	}
	routes := workflowModeRoutes(t, h, pinnedWSFlow)
	requireRouteModes(t, routes, "sw-role:medium", []string{"wsflow"})
	requireRouteAbsent(t, routes, "vanilla-role:large")

	setWorkflowMode(t, caller.Config, wsconfig.ScopeGlobal, "wsflow")
	pinnedVanilla := caller
	pinnedVanilla.ParentWorkflowMode = wsflowmode.ModeVanilla
	if got := h.runner.callerWorkflowMode(pinnedVanilla); got != "vanilla" {
		t.Fatalf("vanilla pin over global wsflow = %q, want vanilla", got)
	}

	bogusPin := caller
	bogusPin.ParentWorkflowMode = wsflowmode.ModeID("bogus")
	if got := h.runner.callerWorkflowMode(bogusPin); got != "wsflow" {
		t.Fatalf("unknown pin falls through to live wsflow = %q, want wsflow", got)
	}

	holderRec := Record{ReplyID: "holder-reply", Backend: BackendClaude, ParentWorkflowMode: wsflowmode.ModeVanilla}
	holderCaller := caller
	holderCaller.holder = &holderRec
	if got := h.runner.callerWorkflowMode(holderCaller); got != "vanilla" {
		t.Fatalf("holder-record vanilla over global wsflow = %q, want vanilla", got)
	}
}

// A config anchored at a plain folder (the lead route anchors RepoRoot
// at the session root, plain folders included) resolves to vanilla with
// no mode stored and no Git requirement, read-only; once the folder is
// a Git repository, wsflow applies again, and a project-scope value
// still wins over the global one.
func TestAgentTiersWorkflowModePlainFolderFallback(t *testing.T) {
	t.Parallel()
	h, _ := workflowModeHarness(t)
	plain := t.TempDir()
	caller := h.leadCaller()
	caller.PolicyKey = "mode-plain-key"
	caller.Config.RepoRoot = plain

	routes := workflowModeRoutes(t, h, caller)
	requireRouteAbsent(t, routes, "sw-role:medium")
	requireRouteModes(t, routes, "vanilla-role:large", []string{"vanilla"})

	// The probe is read-only: nothing was created in the folder.
	entries, err := os.ReadDir(plain)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("plain-folder probe wrote into %v", entries)
	}

	git, err := exec.LookPath("git")
	if err != nil {
		t.Skipf("git not available to promote the plain folder: %v", err)
	}
	if out, err := exec.Command(git, "init", plain).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	wsstate.ForgetPlainRoot(plain)
	routes = workflowModeRoutes(t, h, caller)
	requireRouteModes(t, routes, "sw-role:medium", []string{"wsflow"})
	requireRouteAbsent(t, routes, "vanilla-role:large")

	setWorkflowMode(t, caller.Config, wsconfig.ScopeProject, "vanilla")
	routes = workflowModeRoutes(t, h, caller)
	requireRouteAbsent(t, routes, "sw-role:medium")
	requireRouteModes(t, routes, "vanilla-role:large", []string{"vanilla"})
}
