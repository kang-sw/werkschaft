package mcp

import (
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsflowmode"
)

// workflow_mode_worker_test.go covers the worker half of workflow-mode
// gating: the runner's deny-only launch stamp (WS_MCP_WORKFLOW_MODE beside
// the filtered allowlist) makes a worker's own MCP connection vanilla with
// actionable refusals, and a lead connection stamps its captured mode onto
// every spawn caller (raw, playbook, and batch alike).

func workerModeTestServer(t *testing.T, extraEnv ...string) (*Server, string, string) {
	t.Helper()
	root := t.TempDir()
	initGit(t, root)
	// Mint the delegate key first, then build the worker server carrying
	// that exact key as its agent session key, mirroring a real launch:
	// connection discovery resolves its entry from the env key.
	mintEnv, configHome, cacheHome := workflowModeTestEnv(t, append([]string{wsagent.EnvAgentSessionKey + "=placeholder"}, extraEnv...)...)
	mintServer := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: mintEnv})
	key, err := mintServer.sessions.mint(root, roleDelegate, "")
	if err != nil {
		mintServer.Close()
		t.Fatal(err)
	}
	mintServer.Close()
	env := parallelTestEnv(t, append([]string{
		"WS_CONFIG_HOME=" + configHome,
		"WS_CACHE_HOME=" + cacheHome,
		wsagent.EnvAgentSessionKey + "=" + key,
		envHostedSession + "=",
		envHostedSessionKey + "=",
	}, extraEnv...)...)
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	t.Cleanup(s.Close)
	names := make([]string, 0, len(toolCatalog))
	for _, meta := range toolCatalog {
		names = append(names, meta.Name)
	}
	aliases, err := buildToolAliasTable(wsagent.ToolNameSchemeSanitize, names)
	if err != nil {
		t.Fatal(err)
	}
	s.descriptor = connectionDescriptor{aliases: aliases, callFallback: true}
	s.descriptorResolved = true
	return s, key, root
}

// TestWorkflowModeWorkerEnvVanillaDenial: a worker launch carrying the
// vanilla stamp hides every SW tool (allowlist filtered upstream, mode
// gate on top) and refuses direct, aliased, ws/do, and ws/call attempts
// with the actionable vanilla message.
func TestWorkflowModeWorkerEnvVanillaDenial(t *testing.T) {
	t.Parallel()
	s, key, _ := workerModeTestServer(t,
		wsagent.EnvWorkflowMode+"="+string(wsflowmode.ModeVanilla),
		envAllowedTools+"=doc,do,fs.read,agent.spawn,mailbox.send",
	)
	wantMode(t, s, wsflowmode.ModeVanilla)

	listed := listedToolNames(t, s)
	for _, name := range hiddenSWTools(t) {
		alias := strings.ReplaceAll(name, ".", "_")
		if listed[name] || listed[alias] {
			t.Errorf("worker tools/list advertises hidden %s", name)
		}
	}
	if !listed["do"] || !listed["doc"] {
		t.Fatalf("worker tools/list lost harmless allowlisted tools: do=%v doc=%v", listed["do"], listed["doc"])
	}

	for _, name := range []string{"git.status", "git_status", "review.receipt", "tickets.query"} {
		raw := keyedCall(t, s, 1, key, name, map[string]any{})
		assertModeRefusal(t, toolText(t, raw))
	}

	resp := runDo(t, s, key, `ws.git.status({}); return 1;`)
	if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "static validation failed") {
		t.Fatalf("worker ws/do static refusal = %q", doResponseText(resp))
	}
	assertModeRefusal(t, doResponseText(resp))

	raw := callToolOnce(t, s, 2, "call", map[string]any{"tool": "git.status", "arguments": map[string]any{}})
	assertModeRefusal(t, toolText(t, raw))
}

// TestWorkflowModeWorkerEnvWSFlowLegacy: without a hiding stamp — or with
// an explicit wsflow stamp, which the deny-only env must never honor as a
// grant — a worker connection keeps the legacy wsflow behavior.
func TestWorkflowModeWorkerEnvWSFlowLegacy(t *testing.T) {
	t.Parallel()
	s, _, _ := workerModeTestServer(t,
		wsagent.EnvWorkflowMode+"="+string(wsflowmode.ModeWSFlow),
		envAllowedTools+"=doc,git.status,review.receipt",
	)
	wantMode(t, s, wsflowmode.ModeWSFlow)
	listed := listedToolNames(t, s)
	if !(listed["git.status"] || listed["git_status"]) || !(listed["review.receipt"] || listed["review_receipt"]) {
		t.Fatalf("wsflow worker lost legacy SW listing: %v", listed)
	}

	bare, _, _ := workerModeTestServer(t, envAllowedTools+"=doc,git.status")
	wantMode(t, bare, wsflowmode.ModeWSFlow)
}

// TestWorkflowModeWorkerEmptyAllowlistSentinel: a launch whose filtered
// list is empty carries the deny sentinel, so its MCP lists nothing (not
// the unrestricted empty-allowlist surface) while SW attempts still get
// the vanilla refusal.
func TestWorkflowModeWorkerEmptyAllowlistSentinel(t *testing.T) {
	t.Parallel()
	s, key, _ := workerModeTestServer(t,
		wsagent.EnvWorkflowMode+"="+string(wsflowmode.ModeVanilla),
		envAllowedTools+"="+wsagent.DeniedWSToolsSentinel,
	)
	wantMode(t, s, wsflowmode.ModeVanilla)
	listed := listedToolNames(t, s)
	for _, name := range []string{"git.status", "fs.read", "doc", "tickets.query", "review.receipt"} {
		if listed[name] {
			t.Errorf("sentinel-allowlist worker lists %s (empty-allowlist leak)", name)
		}
	}
	raw := keyedCall(t, s, 1, key, "git.status", map[string]any{})
	assertModeRefusal(t, toolText(t, raw))
}

// workflowModeAgentHost records the AgentCaller of playbook/batch spawns
// (the embedded fake already records raw agent.spawn callers).
type workflowModeAgentHost struct {
	*fakePiAgents
	mu      sync.Mutex
	callers []wsagent.AgentCaller
}

func (h *workflowModeAgentHost) recordCaller(caller wsagent.AgentCaller) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.callers = append(h.callers, caller)
}

func (h *workflowModeAgentHost) AgentSpawnPlaybook(caller wsagent.AgentCaller, _ wsagent.AgentPlaybookSpawnRequest, _ wsagent.AgentPlaybookRenderer) (wsagent.AgentSpawnResult, error) {
	h.recordCaller(caller)
	return wsagent.AgentSpawnResult{Address: "id:kid1", Status: wsagent.AgentStarting}, nil
}

func (h *workflowModeAgentHost) AgentSpawnBatch(caller wsagent.AgentCaller, _ wsagent.AgentBatchRequest, _ wsagent.AgentPlaybookRenderer) (wsagent.AgentBatchResult, error) {
	h.recordCaller(caller)
	return wsagent.AgentBatchResult{}, nil
}

func (h *workflowModeAgentHost) recorded() []wsagent.AgentCaller {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]wsagent.AgentCaller(nil), h.callers...)
}

// TestWorkflowModeAgentCallerPropagation: a vanilla lead connection stamps
// its captured mode onto the caller of raw agent.spawn, agent.spawn_playbook,
// and agent.spawn_batch alike; a wsflow connection stamps wsflow (which
// wsagent normalizes to no restriction). No tool argument carries the mode.
func TestWorkflowModeAgentCallerPropagation(t *testing.T) {
	t.Parallel()
	for _, mode := range []wsflowmode.ModeID{wsflowmode.ModeVanilla, wsflowmode.ModeWSFlow} {
		t.Run(string(mode), func(t *testing.T) {
			env, _, _ := workflowModeTestEnv(t)
			root := t.TempDir()
			initGit(t, root)
			host := &workflowModeAgentHost{fakePiAgents: newFakePiAgents()}
			s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env, WorkflowMode: mode, Agents: host})
			defer s.Close()
			key, err := s.sessions.mint(root, roleLead, "")
			if err != nil {
				t.Fatal(err)
			}

			_ = callToolWithKey(t, s, 2, key, "agent.spawn", map[string]any{
				"prompt": "work", "tier": "small", "authority": "read-only",
			})
			host.fakePiAgents.mu.Lock()
			rawCallers := append([]wsagent.AgentCaller(nil), host.agent.callers...)
			host.fakePiAgents.mu.Unlock()
			if len(rawCallers) == 0 {
				t.Fatal("agent.spawn reached no runner caller")
			}
			for _, caller := range rawCallers {
				if caller.ParentWorkflowMode != mode {
					t.Fatalf("agent.spawn caller mode = %q, want captured %q", caller.ParentWorkflowMode, mode)
				}
			}

			_ = callToolWithKey(t, s, 3, key, "agent.spawn_playbook", map[string]any{
				"playbook": "explore", "prompt": "look", "authority": "read-only",
			})
			_ = callToolWithKey(t, s, 4, key, "agent.spawn_batch", map[string]any{
				"agents": []any{map[string]any{"prompt": "work", "tier": "small", "authority": "read-only"}},
			})
			recorded := host.recorded()
			if len(recorded) < 2 {
				t.Fatalf("playbook+batch recorded %d callers, want at least 2", len(recorded))
			}
			for _, caller := range recorded {
				if caller.ParentWorkflowMode != mode {
					t.Fatalf("playbook/batch caller mode = %q, want captured %q", caller.ParentWorkflowMode, mode)
				}
			}
		})
	}
}
