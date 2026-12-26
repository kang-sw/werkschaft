package mcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsharnessenv"
)

const workerExecGuidance = "own MCP tools"

// TestWorkerExecNestedToolRefusal covers who may use the runner-backed tools:
// a ws-mcp nested in a worker's exec job is refused before anything is sent or
// written, while an issued token, a worker's own connection and a server the
// daemon granted a runner keep their routes.
func TestWorkerExecNestedToolRefusal(t *testing.T) {
	setupMailboxTestEnv(t)
	var hits atomic.Int32
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		http.Error(w, "synthetic refusal", http.StatusForbidden)
	}))
	defer daemon.Close()
	token := func(value string) string { return wsharnessenv.WorkerToken + "=" + value }
	endpoint, marker := wsharnessenv.WorkerEndpoint+"="+daemon.URL, wsharnessenv.WorkerMarker+"=1"
	for _, tc := range []struct {
		name, conversation string
		env                []string
		agents, refused    bool
	}{
		{name: "scrubbed", env: wsharnessenv.WorkerExec(nil), refused: true},
		// A live endpoint proves that the sentinel itself is never sent.
		{name: "sentinel with endpoint", env: []string{token(wsharnessenv.WorkerTokenSentinel), endpoint}, refused: true},
		{name: "marker only", env: []string{marker}, refused: true},
		{name: "session key only", env: []string{wsharnessenv.WorkerSessionKey + "=synthetic"}, refused: true},
		{name: "issued token", env: []string{token(strings.Repeat("ab", 32)), endpoint, marker}},
		{name: "no identity"},
		{name: "own connection", env: []string{marker}, conversation: "synthetic", agents: true},
		{name: "granted runner", env: []string{marker}, agents: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			opts := ServerOptions{Root: root, Version: "test", Env: parallelTestEnv(t, tc.env...), Conversation: tc.conversation}
			if tc.agents {
				opts.Agents = &compactAgendaTestRunner{result: wsagent.CompactResult{Status: "queued"}}
			}
			s := NewServerWithOptions(opts)
			defer s.Close()
			s.descriptor, s.descriptorResolved = connectionDescriptor{callFallback: true}, true
			key, err := s.sessions.mint(root, roleLead, "")
			if err != nil {
				t.Fatal(err)
			}
			hits.Store(0)
			check := func(route, tool, out string) {
				t.Helper()
				refused := strings.Contains(out, tool+": not available") && strings.Contains(out, workerExecGuidance)
				if refused != tc.refused || refused && !toolIsError(t, out) {
					t.Errorf("%s: refused=%v, want %v: %s", route, refused, tc.refused, out)
				}
			}
			check("compact", "compact", keyedCall(t, s, 1, key, "compact", nil))
			// The compaction fake implements no other runner method.
			if !tc.agents {
				for i, tool := range []string{"agent.list", "agent.spawn", "agent.interrupt", "pi.list"} {
					check(tool, tool, keyedCall(t, s, 10+i, key, tool, nil))
				}
				check("ws/call", "agent.list", keyedCall(t, s, 20, key, "call", map[string]any{"tool": "ws/agent.list", "arguments": map[string]any{}}))
			}
			if schema := keyedCall(t, s, 21, key, "call", map[string]any{"tool": "agent.list"}); strings.Contains(schema, workerExecGuidance) {
				t.Errorf("schema lookup refused: %s", schema)
			}
			if !tc.refused {
				if forwarded := tc.name == "issued token"; forwarded != (hits.Load() > 0) {
					t.Errorf("daemon requests = %d, want some: %v", hits.Load(), forwarded)
				}
				return
			}
			// The script's own earlier write must not happen either.
			check("ws/do", "agent.list", keyedCall(t, s, 30, key, "do", map[string]any{"code": "ws.agenda.set({key:'probe',value:{a:1}}); return ws.agent.list({})"}))
			agenda := keyedCall(t, s, 31, key, "agenda.list", nil)
			if toolIsError(t, agenda) || strings.Contains(agenda, "probe") {
				t.Errorf("agenda after the refused script: %s", agenda)
			}
			if out := keyedCall(t, s, 32, key, "do", map[string]any{"code": "return ws.todo.list({})"}); toolIsError(t, out) {
				t.Errorf("unrelated script refused: %s", out)
			}
			if got := hits.Load(); got != 0 {
				t.Errorf("daemon requests = %d, want none", got)
			}
		})
	}
}

// TestWorkerExecWorktreeOccupancy: a nested ws-mcp without a runner handle
// still sees which children are bound to a worktree.
func TestWorkerExecWorktreeOccupancy(t *testing.T) {
	setupMailboxTestEnv(t)
	root, base := worktreeFixture(t)
	children := &fakeWorktreeChildren{}
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: wsharnessenv.WorkerExec(os.Environ()), WorktreeChildren: children})
	defer s.Close()
	key, err := s.sessions.mint(canonicalRootForTest(t, root), roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	acq := acquireForTest(t, s, 1, key, base, "impl/test/worker-exec")
	children.set(acq.Path, wsagent.BoundWorktreeChild{Address: "id:syntheticchild", State: wsagent.AgentRunning, Cwd: acq.Path})
	release := map[string]any{"session_key": key, "path": acq.Path}
	if out := callToolOnce(t, s, 2, "worktree.release", release); !toolIsError(t, out) || !strings.Contains(out, "id:syntheticchild") {
		t.Fatalf("release with a bound child: %s", out)
	}
	children.set(acq.Path)
	if out := callToolOnce(t, s, 3, "worktree.release", release); toolIsError(t, out) {
		t.Fatalf("release without a child: %s", out)
	}
}

// TestWorkerExecSentinelNeverForwarded calls the forwarding helper that the
// tool-level refusal shields.
func TestWorkerExecSentinelNeverForwarded(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	daemon := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer daemon.Close()
	s := NewServerWithOptions(ServerOptions{Root: t.TempDir(), Version: "test", Env: parallelTestEnv(t,
		wsharnessenv.WorkerToken+"="+wsharnessenv.WorkerTokenSentinel, wsharnessenv.WorkerEndpoint+"="+daemon.URL)})
	defer s.Close()
	var out any
	if err := s.workerCall(context.Background(), "list", map[string]any{}, workerForwardTimeout, &out); err == nil || !strings.Contains(err.Error(), workerExecGuidance) {
		t.Fatalf("workerCall = %v", err)
	}
	if got := hits.Load(); got != 0 {
		t.Fatalf("daemon requests = %d, want none", got)
	}
}

// TestWorkerExecRenderStripsIdentity: a daemon that inherited a worker's
// environment renders lead and worker prompts without that identity.
func TestWorkerExecRenderStripsIdentity(t *testing.T) {
	setupMailboxTestEnv(t)
	root := t.TempDir()
	key, err := NewAgentKeyStore().MintLead(root)
	if err != nil {
		t.Fatal(err)
	}
	env := append(wsharnessenv.WorkerExec(os.Environ()), wsharnessenv.WorkerSessionKey+"=synthetic")
	for name, render := range map[string]HostedRender{
		"lead":   {Harness: "claude"},
		"worker": {Harness: "claude", WorkerForwards: true},
	} {
		t.Run(name, func(t *testing.T) {
			s, release, err := hostedRenderServer(env, root, render, key)
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			for _, name := range []string{wsharnessenv.WorkerToken, wsharnessenv.WorkerEndpoint, wsharnessenv.WorkerSessionKey, wsharnessenv.WorkerMarker} {
				if s.getenv(name) != "" {
					t.Errorf("render server kept %s", name)
				}
			}
		})
	}
}
