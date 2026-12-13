package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsfs"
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
	off, err := renderWorkerToolCatalog(render, root, key, allowed, wsagent.PermissionReadOnly, false)
	if err != nil || off != "" {
		t.Fatalf("%q %v", off, err)
	}
	resolver := wsconfig.NewResolver(wsconfig.Options{}, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemMCPCodeMode+".all", "on", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	block, err := renderWorkerToolCatalog(render, root, key, allowed, wsagent.PermissionReadOnly, false)
	if err != nil {
		t.Fatal(err)
	}

	for _, cause := range []wsagent.RestoreCause{wsagent.RestoreCompaction, wsagent.RestoreRestart} {
		restored, err := renderWorkerRestoreBundle(render, root, key, cause, nil, allowed, wsagent.PermissionReadOnly, false)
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
	block, err := renderWorkerToolCatalog(mcp.HostedRender{Harness: "claude"}, root, key, wsagent.AgentWSTools, wsagent.PermissionReadOnly, false)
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

func TestWorkerToolCatalogForwardingProjectsRoleDelegateAgentTools(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	t.Setenv(wsagent.EnvPiToken, "")
	t.Setenv(wsagent.EnvPiEndpoint, "")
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

	// Read-only reviewer on AgY (sanitized names) with workerForwards=true sees agent_spawn_playbook only.
	agyRender := mcp.HostedRender{Harness: wsagent.BackendAgy, ToolNameScheme: wsagent.ToolNameSchemeSanitize}
	reviewerBlock, err := renderWorkerToolCatalog(agyRender, root, key, wsagent.AgentWSTools, wsagent.PermissionReadOnly, true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(reviewerBlock, "function agent_spawn_playbook(") {
		t.Fatalf("read-only reviewer catalog omitted agent_spawn_playbook:\n%s", reviewerBlock)
	}
	for _, absent := range []string{"function agent_spawn(", "function agent_spawn_batch(", "function agent_list(", "ws.agent_tiers"} {
		if strings.Contains(reviewerBlock, absent) {
			t.Fatalf("read-only reviewer catalog leaked %q:\n%s", absent, reviewerBlock)
		}
	}

	// delegates: false read-only worker sees no agent.* tools even when workerForwards=true.
	noDelegatesTools := slices.DeleteFunc(slices.Clone(wsagent.AgentWSTools), func(name string) bool {
		return name == "agent.spawn" || name == wsagent.AgentSpawnPlaybookTool || name == "agent.spawn_batch"
	})
	noDelegatesBlock, err := renderWorkerToolCatalog(agyRender, root, key, noDelegatesTools, wsagent.PermissionReadOnly, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, absent := range []string{"function agent_", "ws.agent_", "namespace agent {"} {
		if strings.Contains(noDelegatesBlock, absent) {
			t.Fatalf("delegates:false worker catalog leaked %q:\n%s", absent, noDelegatesBlock)
		}
	}

	// Explicit-render roleDelegate review-handler (workdir-write) sees its allowed agent.* tools.
	handlerBlock, err := renderWorkerToolCatalog(mcp.HostedRender{Harness: wsagent.BackendClaude}, root, key, wsagent.AgentWSTools, wsagent.PermissionWorkdirWrite, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, cause := range []wsagent.RestoreCause{wsagent.RestoreCompaction, wsagent.RestoreRestart} {
		restored, err := renderWorkerRestoreBundle(mcp.HostedRender{Harness: wsagent.BackendClaude}, root, key, cause, nil, wsagent.AgentWSTools, wsagent.PermissionWorkdirWrite, true)
		if err != nil || !strings.Contains(restored, handlerBlock) {
			t.Fatalf("forwarding catalog/hash mismatch: %v\n%s", err, restored)
		}
	}
	for _, want := range []string{"namespace agent {", "function spawn(", "function spawn_playbook(", "function list(", "ws.agent.tiers"} {
		if !strings.Contains(handlerBlock, want) {
			t.Fatalf("review-handler catalog missing %q:\n%s", want, handlerBlock)
		}
	}
}

func TestWorkerDirectToolsFollowCodeMode(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	root := t.TempDir()
	runGit(t, root, "init")
	key, err := mcp.NewAgentKeyStore().Mint(root)
	if err != nil {
		t.Fatal(err)
	}
	allowed := []string{"do", "doc", "compact", "mailbox.send", "git.status"}
	resolver := wsconfig.NewResolver(wsconfig.Options{}, nil, nil, nil)
	for _, mode := range []string{"off", "on"} {
		if err := resolver.Set(wsconfig.ItemMCPCodeMode+".all", mode, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
		got, err := renderWorkerDirectTools(mcp.HostedRender{Harness: "claude"}, root, key, allowed, wsagent.PermissionWorkdirWrite, false)
		if err != nil {
			t.Fatal(err)
		}
		if mode == "off" {
			if got != nil {
				t.Fatalf("legacy projection: %v", got)
			}
		} else if !slices.Equal(got, []string{"do", "doc", "compact"}) {
			t.Fatalf("Code Mode projection: %v", got)
		}
	}
}

func TestWorkerDirectToolsCutoverAuthority(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	root := t.TempDir()
	runGit(t, root, "init")
	key, err := mcp.NewAgentKeyStore().Mint(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, permission := range []wsagent.PermissionLevel{wsagent.PermissionReadOnly, wsagent.PermissionWorkdirWrite} {
		render := mcp.HostedRender{Harness: wsagent.BackendClaude, Conversation: "child", ExecCutover: wsagent.BackendClaude, NativeReadsRemoved: true, FileWrites: &wsfs.FileWriteSession{Root: root, Cwd: root, Authority: wsfs.Authority(permission)}}
		got, err := renderWorkerDirectTools(render, root, key, wsagent.AgentWSTools, permission, false)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"do", "doc", "compact", "fs.read", "fs.grep", "fs.list", "fs.glob", "exec.shell", "exec.run", "exec.locked", "exec.tail", "exec.list", "exec.stop", "exec.write"} {
			if !slices.Contains(got, name) {
				t.Errorf("%s missing %s: %v", permission, name, got)
			}
		}
		for _, name := range []string{"fs.write", "fs.edit"} {
			if slices.Contains(got, name) != (permission == wsagent.PermissionWorkdirWrite) {
				t.Errorf("%s authority mismatch %s: %v", permission, name, got)
			}
		}
		if slices.Contains(got, "mailbox.send") {
			t.Fatal("Tier 1 leaked")
		}
	}
}
