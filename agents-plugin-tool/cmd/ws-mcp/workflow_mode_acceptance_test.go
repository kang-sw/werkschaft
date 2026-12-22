package main

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
)

// TestWorkflowModeAcceptanceRealRendererManualAndRestoreCoherence drives
// the daemon's real cmd renderers (renderLeadManualWithMode and
// renderHostedRestoreBundle over the builtin Claude registration) in both
// modes against an isolated temp cache/config home and a minted lead key:
// the vanilla manual and first-send restore catalog hide every software-
// workflow surface the wsflow render carries, the wsflow render keeps
// them, and the two renders differ. No daemon is contacted; the renders
// are the same production calls dashboard_runner wires into the runner.
func TestWorkflowModeAcceptanceRealRendererManualAndRestoreCoherence(t *testing.T) {
	hello := cliHello(t)
	t.Setenv("WS_CACHE_HOME", hello.Env["WS_CACHE_HOME"])
	t.Setenv("WS_CONFIG_HOME", hello.Env["WS_CONFIG_HOME"])
	t.Setenv("WS_RSRC_ROOT", hello.Env["WS_RSRC_ROOT"])
	root := hello.Cwd
	key, err := mcp.NewAgentKeyStore().MintLead(root)
	if err != nil {
		t.Fatal(err)
	}

	// Code Mode on, so manuals/restore bundles carry the <tool-catalog>
	// the mode gate must filter.
	resolver := wsconfig.NewResolver(wsconfig.Options{
		ConfigHome: hello.Env["WS_CONFIG_HOME"], CacheHome: hello.Env["WS_CACHE_HOME"],
		RepoRoot: root, ProjectRoot: root,
	}, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemMCPCodeMode+".all", "on", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}

	reg := wsagent.BuiltinBackendRegistrations()[wsagent.BackendClaude]
	base := withConversation(hostedRender(reg, nil, nil), key)

	manualVanilla, err := renderLeadManualWithMode(base, root, key, wsflowmode.ModeVanilla)
	if err != nil {
		t.Fatal(err)
	}
	manualWSFlow, err := renderLeadManualWithMode(base, root, key, wsflowmode.ModeWSFlow)
	if err != nil {
		t.Fatal(err)
	}
	if manualVanilla == manualWSFlow {
		t.Fatalf("vanilla and wsflow manuals identical (%d bytes)", len(manualVanilla))
	}
	for _, sw := range []string{"git.commit", "tickets.query", "worktree.acquire"} {
		if strings.Contains(manualVanilla, sw) {
			t.Errorf("vanilla manual contains SW tool %s", sw)
		}
		if !strings.Contains(manualWSFlow, sw) {
			t.Errorf("wsflow manual missing SW tool %s", sw)
		}
	}
	if !strings.Contains(manualVanilla, "fs.read") {
		t.Errorf("vanilla manual lost non-SW fs.read surface")
	}

	restore := func(mode wsflowmode.ModeID) string {
		t.Helper()
		render := base
		render.WorkflowMode = mode
		bundle, err := renderHostedRestoreBundle(render, root, key, "restart", nil)
		if err != nil {
			t.Fatal(err)
		}
		return bundle
	}
	bundleVanilla := restore(wsflowmode.ModeVanilla)
	bundleWSFlow := restore(wsflowmode.ModeWSFlow)
	if !strings.Contains(bundleWSFlow, "<tool-catalog") {
		t.Fatalf("wsflow restore bundle has no tool catalog:\n%s", bundleWSFlow)
	}
	if strings.Contains(bundleVanilla, "namespace git {") || strings.Contains(bundleVanilla, "git.commit") || strings.Contains(bundleVanilla, "ws.tickets.") {
		t.Fatalf("vanilla restore catalog carries SW surface:\n%s", bundleVanilla)
	}
	if !strings.Contains(bundleWSFlow, "ws.tickets.acquire") {
		t.Fatalf("wsflow restore catalog missing SW tickets surface:\n%s", bundleWSFlow)
	}
}
