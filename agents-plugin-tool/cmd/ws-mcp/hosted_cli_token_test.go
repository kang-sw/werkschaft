package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsharnessenv"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type cliTokenBackend struct{ starts chan wsagent.StartSpec }

func (b *cliTokenBackend) Start(_ context.Context, spec wsagent.StartSpec) (wsagent.Process, error) {
	b.starts <- spec
	return &cliTokenProcess{events: make(chan wsagent.Event)}, nil
}

type cliTokenProcess struct {
	events chan wsagent.Event
	once   sync.Once
}

func (p *cliTokenProcess) Events() <-chan wsagent.Event { return p.events }
func (p *cliTokenProcess) Send(string) error            { return nil }
func (p *cliTokenProcess) Interrupt() error             { return nil }
func (p *cliTokenProcess) SetModel(string) error        { return nil }
func (p *cliTokenProcess) SetEffort(string) error       { return nil }
func (p *cliTokenProcess) Close() error {
	p.once.Do(func() { close(p.events) })
	return nil
}

func TestHostedCLIWorkerTokenRouting(t *testing.T) {
	hello := cliHello(t)
	t.Setenv("WS_CACHE_HOME", hello.Env["WS_CACHE_HOME"])
	t.Setenv("WS_CONFIG_HOME", hello.Env["WS_CONFIG_HOME"])
	keys := mcp.NewAgentKeyStore()
	key, err := keys.Mint(hello.Cwd)
	if err != nil {
		t.Fatal(err)
	}
	config := wsconfig.Options{ConfigHome: hello.Env["WS_CONFIG_HOME"], CacheHome: hello.Env["WS_CACHE_HOME"]}
	for _, tier := range []string{"small", "medium", "large"} {
		if _, err := wsconfig.SetGlobalAgentsTierForHarness(config, tier, "", "provider/"+tier, wsagent.BackendClaude, "low"); err != nil {
			t.Fatal(err)
		}
	}
	backend := &cliTokenBackend{starts: make(chan wsagent.StartSpec, 8)}
	runner := wsagent.NewRunner(wsagent.Options{Dir: t.TempDir(), Config: config, Keys: keys,
		Backends: map[string]wsagent.BackendRegistration{
			wsagent.BackendClaude: {
				Backend: backend, WorkerCapable: true, WorkerProfile: wsagent.AgentWorkerProfile(wsagent.BackendClaude),
				Permission: wsagent.BuiltinBackendRegistrations()[wsagent.BackendClaude].Permission,
			},
		},
		WSMCP: func(string) (wsagent.MCPCommand, error) { return wsagent.MCPCommand{Command: "unused"}, nil },
	})
	var requests atomic.Int64
	handler := runner.Handler()
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		handler.ServeHTTP(w, r)
	}))
	defer daemon.Close()
	runner.SetEndpoint(daemon.URL)
	runner.Start(nil)
	defer runner.Close()
	parent := wsagent.LeadCaller("parentreplyid", hello.Cwd, wsagent.BackendClaude, config)
	spawnWorker := func() string {
		t.Helper()
		_, err := runner.AgentSpawn(parent, wsagent.AgentSpawnRequest{Prompt: "work", Tier: "medium", Authority: "read-only"})
		if err != nil {
			t.Fatal(err)
		}
		timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
		defer timer.Stop()
		select {
		case spec := <-backend.starts:
			if spec.WSMCP == nil || spec.WSMCP.Env[wsagent.EnvPiToken] == "" {
				t.Fatal("worker has no capability token")
			}
			return spec.WSMCP.Env[wsagent.EnvPiToken]
		case <-timer.C:
			t.Fatal("worker did not start")
			return ""
		}
	}
	tokenA, tokenB := spawnWorker(), spawnWorker()
	hello.Env[wsagent.EnvPiEndpoint] = daemon.URL
	hello.Env[wsagent.EnvPiToken] = tokenA
	hello.Env["WS_MCP_ALLOWED_TOOLS"] = "agent.spawn,agent.list,agent.interrupt,pi.wait"
	host := runnerProxyHost(t, runner)
	// Legacy Pi calls remain hidden for worker and lead sessions.
	for _, token := range []string{tokenA, "  "} {
		hello.Env[wsagent.EnvPiToken] = token
		out, stderr, code := hostedCLIResultWithHost(t, host, hello, "tools", "pi.spawn")
		if code == 0 || !strings.Contains(stderr, "tool not found: pi.spawn") {
			t.Fatalf("schema with token %q: %q %q %d", token, out, stderr, code)
		}
	}
	hello.Env[wsagent.EnvPiToken] = tokenA
	call := func(tool, args string) (string, string, int) {
		t.Helper()
		return hostedCLIResultWithHost(t, host, hello, "call", tool, args)
	}
	out, stderr, code := call("agent.spawn", fmt.Sprintf(`{"session_key":%q,"prompt":"child","tier":"small","authority":"read-only","format":"json"}`, key))
	if code != 0 {
		t.Fatalf("spawn: %q %q %d", out, stderr, code)
	}
	var child wsagent.AgentSpawnResult
	if err := json.Unmarshal([]byte(out), &child); err != nil || child.Address == "" {
		t.Fatalf("child: %q %v", out, err)
	}
	args := fmt.Sprintf(`{"session_key":%q}`, key)
	out, stderr, code = call("agent.list", args)
	if code != 0 || !strings.Contains(out, child.Address) {
		t.Fatalf("own list: %q %q %d", out, stderr, code)
	}
	hello.Env[wsagent.EnvPiToken] = tokenB
	out, stderr, code = call("agent.list", args)
	if code != 0 || strings.Contains(out, child.Address) {
		t.Fatalf("foreign list: %q %q %d", out, stderr, code)
	}
	out, stderr, code = call("agent.spawn", fmt.Sprintf(`{"session_key":%q,"prompt":"too high","tier":"large","authority":"read-only","format":"json"}`, key))
	if code == 0 || !strings.Contains(stderr, "above this conversation's own tier") {
		t.Fatalf("tier cap: %q %q %d", out, stderr, code)
	}
	// 0.53 removed the pi.wait refusal stub; the dispatcher now answers it
	// as an unknown tool.
	out, stderr, code = call("pi.wait", fmt.Sprintf(`{"session_key":%q,"id":%q}`, key, child.Address))
	if code == 0 || !strings.Contains(stderr, "unknown tool: pi.wait") {
		t.Fatalf("legacy wait: %q %q %d", out, stderr, code)
	}

	// The same worker's exec job holds no usable token. Keep a live endpoint
	// so that a forwarded sentinel would reach the daemon.
	hello.Env = envMap(wsharnessenv.WorkerExec(envList(hello.Env)))
	hello.Env[wsagent.EnvPiEndpoint] = daemon.URL
	sent, conversations := requests.Load(), len(runner.List())
	if sent == 0 {
		t.Fatal("the issued tokens never reached the daemon")
	}
	for tool, args := range map[string]string{
		"agent.list":  args,
		"agent.spawn": fmt.Sprintf(`{"session_key":%q,"prompt":"child","tier":"small","authority":"read-only"}`, key),
	} {
		out, stderr, code = call(tool, args)
		if code == 0 || !strings.Contains(stderr, tool+": not available") || !strings.Contains(stderr, "own MCP tools") {
			t.Fatalf("scrubbed %s: %q %q %d", tool, out, stderr, code)
		}
	}
	if got := requests.Load(); got != sent {
		t.Fatalf("scrubbed calls sent %d daemon requests", got-sent)
	}
	if got := len(runner.List()); got != conversations {
		t.Fatalf("scrubbed calls changed the conversation count from %d to %d", conversations, got)
	}
}

func TestHostedCLIForwardsHiddenPlaybookContext(t *testing.T) {
	for _, namespace := range []string{"ws", "wsflow"} {
		t.Run(namespace, func(t *testing.T) {
			hello := cliHello(t)
			hello.Env["WS_MCP_NAMESPACE"] = namespace
			if namespace == "wsflow" {
				hello.Env["WS_MCP_NO_AGENT"] = "1"
			}
			t.Setenv("WS_CACHE_HOME", hello.Env["WS_CACHE_HOME"])
			t.Setenv("WS_CONFIG_HOME", hello.Env["WS_CONFIG_HOME"])
			key, err := mcp.NewAgentKeyStore().MintLead(hello.Cwd)
			if err != nil {
				t.Fatal(err)
			}
			call := func(tool, args string) string {
				t.Helper()
				out, stderr, code := hostedCLIResult(t, hello, "call", tool, args)
				if code != 0 {
					t.Fatalf("%s: %q %q %d", tool, out, stderr, code)
				}
				return strings.TrimSpace(out)
			}
			body := call("playbook.read", `{"name":"fresh-read-doc-auditor","context":{"TargetFiles":"audit-probe.md"}}`)
			if !strings.Contains(body, "Read only audit-probe.md") {
				t.Fatalf("declared variable did not reach the read: %s", body)
			}
			result := call("playbook.render", fmt.Sprintf(`{"session_key":%q,"name":"delegate-implementer","context":{"plan_stem":"bridge-probe"}}`, key))
			lines := strings.Split(result, "\n")
			path, ok := strings.CutPrefix(lines[len(lines)-1], "plan-path: ")
			if !ok || !strings.HasSuffix(path, "-bridge-probe.md") {
				t.Fatalf("named plan did not reach render: %s", result)
			}
			reserved, err := os.ReadFile(path)
			if err != nil || len(reserved) != 0 {
				t.Fatalf("empty plan reservation: %v, size %d", err, len(reserved))
			}
			if err := os.WriteFile(path, []byte("# Authored plan\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if namespace == "wsflow" {
				rendered := call("playbook.render", fmt.Sprintf(`{"session_key":%q,"name":"reference-discovery","context":{"probe":"legacy free text"}}`, key))
				prompt, err := os.ReadFile(strings.SplitN(rendered, "\n", 2)[0])
				if err != nil || !strings.Contains(string(prompt), "- probe: legacy free text") {
					t.Fatalf("wsflow legacy render context: %v, %s", err, prompt)
				}
			}
		})
	}
}
