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
	if !strings.Contains(block, "<tool-catalog hash=") || !strings.Contains(block, "function diff(") || strings.Contains(block, "function commit(") || strings.Contains(block, "function workflow_manual(") {
		t.Fatal(block)
	}
}
