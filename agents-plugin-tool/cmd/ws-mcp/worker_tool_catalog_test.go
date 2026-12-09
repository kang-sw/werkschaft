package main

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

func TestWorkerToolCatalogRendererUsesWorkerAuthority(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	// Inherited values must be replaced by the worker's arguments.
	t.Setenv(wsagent.EnvAllowedTools, "workflow_manual")
	t.Setenv(wsagent.EnvPermissionLevel, "full")
	root := t.TempDir()
	runGit(t, root, "init")
	key, err := mcp.NewAgentKeyStore().Mint(root)
	if err != nil {
		t.Fatal(err)
	}
	render := mcp.HostedRender{Harness: "claude"}
	allowed := []string{"doc", "do", "git.diff", "git.commit", "workflow_manual"}
	ordinaryCLIInventory(t, "")
	off, err := renderWorkerToolCatalog(render, root, key, allowed, wsagent.PermissionReadOnly)
	if err != nil || off != "" {
		t.Fatalf("%q %v", off, err)
	}
	resolver := wsconfig.NewResolver(wsconfig.Options{}, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemMCPCodeMode+".all", "on", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	block, err := renderWorkerToolCatalog(render, root, key, allowed, wsagent.PermissionReadOnly)
	if err != nil {
		t.Fatal(err)
	}

	for _, cause := range []wsagent.RestoreCause{wsagent.RestoreCompaction, wsagent.RestoreRestart} {
		restored, err := renderWorkerRestoreBundle(render, root, key, cause, nil, allowed, wsagent.PermissionReadOnly)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(restored, block) {
			t.Fatalf("catalog parity (%s): %s", cause, restored)
		}
		for _, absent := range []string{"function agenda_clear(", "function clear(", "function merge(", "function tune(", "function list(", "function remove(", "function index_init("} {
			if strings.Contains(restored, absent) {
				t.Fatalf("restore advertises %s: %s", absent, restored)
			}
		}
	}
	if !strings.Contains(block, "<tool-catalog hash=") || !strings.Contains(block, "function diff(") || strings.Contains(block, "function commit(") || strings.Contains(block, "function workflow_manual(") {
		t.Fatal(block)
	}
}

func TestWorkerToolCatalogFullLoadoutStripsAmbientForwarding(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	t.Setenv(wsagent.EnvPiToken, "ambient-worker-token")
	t.Setenv(wsagent.EnvPiEndpoint, "http://127.0.0.1:1")
	t.Setenv(wsagent.EnvAgentSessionKey, "ambient-worker-key")
	root := t.TempDir()
	runGit(t, root, "init")
	key, err := mcp.NewAgentKeyStore().Mint(root)
	if err != nil {
		t.Fatal(err)
	}
	resolver := wsconfig.NewResolver(wsconfig.Options{}, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemMCPCodeMode+".all", "on", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	block, err := renderWorkerToolCatalog(mcp.HostedRender{Harness: "claude"}, root, key, wsagent.AgentWSTools, wsagent.PermissionReadOnly)
	if err != nil {
		t.Fatal(err)
	}
	for _, absent := range []string{"namespace agent {", "function set(", "function render(", "function commit("} {
		if strings.Contains(block, absent) {
			t.Fatalf("worker catalog advertises %q: %s", absent, block)
		}
	}
	if !strings.Contains(block, "function diff(") || !strings.Contains(block, "namespace todo {") {
		t.Fatal(block)
	}
}
