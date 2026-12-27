package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/acpshard"
	"github.com/kang-sw/devenv/internal/codexshard"
	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/pishard"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsexec"
	"github.com/kang-sw/devenv/internal/wsharnessenv"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wspiruntime"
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

// captureShardHolders is a session holder that records each shard launch's
// virtual child and then refuses it, so no harness process ever runs.
type captureShardHolders struct {
	wsagent.ManagerHost
	launched atomic.Int64
	spawns   chan wsholder.SpawnSpec
}

func (h *captureShardHolders) LaunchShard(wsholder.LaunchSpec, wsholder.ShardKey) (string, error) {
	return fmt.Sprintf("gs-capture-%d", h.launched.Add(1)), nil
}
func (h *captureShardHolders) DrainShards(string, string, uint64) {}
func (h *captureShardHolders) LaunchWith(wsholder.LaunchSpec) (string, error) {
	return "", errors.New("dedicated launch in a shared-host test")
}
func (h *captureShardHolders) Spawn(_ string, spec wsholder.SpawnSpec) (wsholder.ChildStatus, error) {
	select {
	case h.spawns <- spec:
	default:
	}
	return wsholder.ChildStatus{}, errors.New("capture only")
}
func (h *captureShardHolders) Stop(string) error { return nil }

// captureNative records what a shard adapter would execute and starts nothing.
type captureNative struct{ spec wsholdergo.SpawnSpec }

func (c *captureNative) Start(_ context.Context, spec wsholdergo.SpawnSpec) (wsholdergo.Process, error) {
	c.spec = spec
	c.spec.Env = append([]string(nil), spec.Env...)
	return nil, errors.New("capture only")
}

// sharedHostShell is one shared host: how to register it on a runner and how
// to turn a virtual child into the environment its native shell sees.
type sharedHostShell struct {
	backend  string
	register func(*testing.T) wsagent.Backend
	shellEnv func(*testing.T, wsholder.SpawnSpec) []string
}

// physicalLaunch runs the virtual child through a real shard adapter.
func physicalLaunch(t *testing.T, adapter func(wsholdergo.Starter, string) wsholdergo.ShardStarter, spec wsholder.SpawnSpec, neutral string) wsholdergo.SpawnSpec {
	t.Helper()
	native := &captureNative{}
	var env []string
	for name, value := range spec.Env {
		env = append(env, name+"="+value)
	}
	_, err := adapter(native, neutral).Start(context.Background(), wsholdergo.SpawnSpec{
		ChildID: "a", Kind: "lead", Mode: "pipe", Cwd: spec.Cwd, Argv: spec.Argv, Env: env,
	})
	if native.spec.Argv == nil {
		t.Fatalf("shard adapter started no process: %v", err)
	}
	return native.spec
}

// fakeSharedCommand is a harness binary that only answers a version probe.
func fakeSharedCommand(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in harness is a shell script")
	}
	path := filepath.Join(wstestutil.CanonicalTempDir(t), "harness")
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho 'codex-cli 0.177.1'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

// sharedHostLaunch launches one lead or worker of host through a real runner
// and returns its native shell environment. The runner and daemon stay up for
// the nested CLI calls.
func sharedHostLaunch(t *testing.T, host sharedHostShell, lead bool) (map[string]string, *wsagent.Runner, *atomic.Int64) {
	t.Helper()
	root, config := cliHello(t).Cwd, wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(config, "small", "", "fixture/test", host.backend, "low"); err != nil {
		t.Fatal(err)
	}
	resolver := wsconfig.NewResolver(config, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemAgyACPMultiplexer, "true", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	reg := wsagent.BuiltinBackendRegistrations()[host.backend]
	reg.Backend = host.register(t)
	reg.WorkerCapable, reg.WorkerHTTPMCP, reg.WorkerAutoApprove = true, true, true
	reg.WorkerProfile = wsagent.AgentWorkerProfile(host.backend)
	holders := &captureShardHolders{
		ManagerHost: wsagent.ManagerHost{Manager: wsholder.New(wsholder.Options{Dir: t.TempDir()})},
		spawns:      make(chan wsholder.SpawnSpec, 1),
	}
	keys := mcp.NewAgentKeyStore()
	runner := wsagent.NewRunner(wsagent.Options{Dir: t.TempDir(), Config: config, Keys: keys, LeadKeys: keys, Holders: holders, Log: io.Discard,
		Backends: map[string]wsagent.BackendRegistration{host.backend: reg},
		WSMCP:    func(string) (wsagent.MCPCommand, error) { return wsagent.MCPCommand{Command: "unused"}, nil },
	})
	requests := &atomic.Int64{}
	handler := runner.Handler()
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(daemon.Close)
	runner.SetEndpoint(daemon.URL)
	runner.Start(nil)
	t.Cleanup(runner.Close)

	failed := make(chan error, 1)
	if lead {
		state, err := runner.CreateLead(host.backend, root, wsagent.LeadOptions{})
		if err != nil {
			t.Fatal(err)
		}
		// The capture refuses the launch, so the send itself may report it.
		go func() { _, err := runner.Send(state.ID, "work"); failed <- err }()
	} else {
		caller := wsagent.LeadCaller("parentreplyid", root, host.backend, config)
		go func() {
			_, err := runner.AgentSpawn(caller, wsagent.AgentSpawnRequest{Prompt: "work", Tier: host.backend + ".small", Authority: "workdir-write"})
			failed <- err
		}()
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	var spec wsholder.SpawnSpec
	var launchErr error
	for spec.Argv == nil {
		select {
		case spec = <-holders.spawns:
		case launchErr = <-failed:
			failed = nil
		case <-ctx.Done():
			t.Fatalf("no shared launch (lead=%v): %v", lead, launchErr)
		}
	}
	return envMap(host.shellEnv(t, spec)), runner, requests
}

// TestHostedCLISharedHostWorkerAndLeadNativeShellEnv takes the native shell
// environment of a worker shard and a lead shard of every shared host, and
// runs a tokenless nested CLI and an unbound proxy connection from each.
func TestHostedCLISharedHostWorkerAndLeadNativeShellEnv(t *testing.T) {
	hosts := []sharedHostShell{
		{
			backend:  wsagent.BackendCodex,
			register: func(t *testing.T) wsagent.Backend { return wsagent.CodexBackend{Command: fakeSharedCommand(t)} },
			shellEnv: func(t *testing.T, spec wsholder.SpawnSpec) []string {
				return physicalLaunch(t, func(native wsholdergo.Starter, neutral string) wsholdergo.ShardStarter {
					return codexshard.New(native, neutral, io.Discard, "test")
				}, spec, wstestutil.CanonicalTempDir(t)).Env
			},
		},
		{
			backend:  wsagent.BackendAgy,
			register: func(t *testing.T) wsagent.Backend { return wsagent.AgyBackend{Command: fakeSharedCommand(t)} },
			shellEnv: func(t *testing.T, spec wsholder.SpawnSpec) []string {
				return physicalLaunch(t, func(native wsholdergo.Starter, neutral string) wsholdergo.ShardStarter {
					return acpshard.New(native, neutral, io.Discard)
				}, spec, wstestutil.CanonicalTempDir(t)).Env
			},
		},
		{
			backend: wsagent.BackendPiRPC,
			register: func(t *testing.T) wsagent.Backend {
				if _, err := exec.LookPath("node"); err != nil {
					t.Skip("node is not installed")
				}
				t.Setenv("WS_DESKTOP_ELECTRON_BINARY", "")
				opts := wspiruntime.SystemOptions()
				opts.CacheRoot = wstestutil.CanonicalTempDir(t)
				return wsagent.PiRPCBackend{Runtime: wspiruntime.NewManager(opts)}
			},
			shellEnv: func(t *testing.T, spec wsholder.SpawnSpec) []string {
				neutral := wstestutil.CanonicalTempDir(t)
				physical := physicalLaunch(t, func(native wsholdergo.Starter, neutral string) wsholdergo.ShardStarter {
					return pishard.New(native, neutral, io.Discard)
				}, spec, neutral)
				return bundledPiShellEnv(t, physical)
			},
		},
	}
	for _, host := range hosts {
		for _, lead := range []bool{false, true} {
			role := map[bool]string{false: "worker", true: "lead"}[lead]
			t.Run(host.backend+"/"+role, func(t *testing.T) {
				home := wstestutil.CanonicalTempDir(t)
				for name, value := range map[string]string{
					"HOME": home, "USERPROFILE": home, "CODEX_HOME": filepath.Join(home, ".codex"),
					"PI_CODING_AGENT_DIR": filepath.Join(home, "pi"),
					// Another worker's identity, inherited by the daemon.
					wsharnessenv.WorkerMarker: "inherited", wsagent.EnvMCPSessionToken: "inherited-canary",
					wsagent.EnvPiToken: "inherited-canary", wsagent.EnvHostedSession: "inherited-canary",
				} {
					t.Setenv(name, value)
				}
				for _, dir := range []string{".codex", "pi"} {
					if err := os.MkdirAll(filepath.Join(home, dir), 0o700); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.WriteFile(filepath.Join(home, ".codex", "auth.json"), []byte(`{"tokens":{"access_token":"synthetic"}}`), 0o600); err != nil {
					t.Fatal(err)
				}
				shell, runner, requests := sharedHostLaunch(t, host, lead)
				for name, value := range shell {
					upper := strings.ToUpper(name)
					if upper == wsagent.EnvMCPSessionToken || upper == wsagent.EnvPiToken || upper == wsagent.EnvAgentSessionKey || strings.HasPrefix(upper, wsagent.EnvHostedSession) {
						t.Errorf("native shell received %s", name)
					}
					if strings.Contains(value, "inherited-canary") {
						t.Errorf("native shell received an inherited value in %s", name)
					}
				}
				if marker, set := shell[wsharnessenv.WorkerMarker]; lead && set || !lead && marker != "1" {
					t.Fatalf("%s shard worker marker set=%v value=%q", role, set, marker)
				}

				// The nested CLI's environment is the shell's, over the paths
				// the fixture needs; nothing inherited by this test process.
				hello := cliHello(t)
				for _, name := range []string{wsharnessenv.WorkerMarker, wsagent.EnvMCPSessionToken, wsagent.EnvPiToken, wsagent.EnvAgentSessionKey, wsagent.EnvHostedSession} {
					delete(hello.Env, name)
				}
				for name, value := range shell {
					if strings.HasPrefix(name, "WS_MCP_") {
						hello.Env[name] = value
					}
				}
				t.Setenv("WS_CACHE_HOME", hello.Env["WS_CACHE_HOME"])
				key, err := mcp.NewAgentKeyStore().MintLead(hello.Cwd)
				if err != nil {
					t.Fatal(err)
				}
				proxy := runnerProxyHost(t, runner)
				if granted := proxy.mcpOptions(hello).Agents != nil; granted != lead {
					t.Errorf("unbound proxy: runner granted=%v, want %v", granted, lead)
				}
				sent := requests.Load()
				out, stderr, code := hostedCLIResultWithHost(t, proxy, hello, "call", "agent.list", fmt.Sprintf(`{"session_key":%q}`, key))
				if lead && code != 0 {
					t.Errorf("lead agent.list: %q %q %d", out, stderr, code)
				}
				if !lead && (code == 0 || !strings.Contains(stderr, "agent.list: not available") || !strings.Contains(stderr, "own MCP tools")) {
					t.Errorf("worker agent.list: %q %q %d", out, stderr, code)
				}
				if got := requests.Load(); got != sent {
					t.Errorf("the CLI call sent %d daemon requests", got-sent)
				}
			})
		}
	}
}

// bundledPiShellEnv runs the physical Pi shard launch (the real bundled
// pi-mux-host.mjs), opens one virtual session against local model and MCP
// stubs, has the model call bash with env, and returns the tool result.
func bundledPiShellEnv(t *testing.T, launch wsholdergo.SpawnSpec) []string {
	t.Helper()
	root := wstestutil.CanonicalTempDir(t)
	cwd, sessions := filepath.Join(root, "work"), filepath.Join(root, "sessions")
	for _, dir := range []string{cwd, sessions} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	var agentDir string
	for _, pair := range launch.Env {
		if value, ok := strings.CutPrefix(pair, "PI_CODING_AGENT_DIR="); ok {
			agentDir = value
		}
	}
	shell := make(chan string, 1)
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Context struct {
				Messages []struct {
					Role    string
					Content json.RawMessage
				}
			}
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Context.Messages) == 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		events := []map[string]any{{"type": "start"}}
		reason := "stop"
		if last := req.Context.Messages[len(req.Context.Messages)-1]; last.Role == "toolResult" {
			var content []struct{ Text string }
			if json.Unmarshal(last.Content, &content) == nil && len(content) != 0 {
				select {
				case shell <- content[0].Text:
				default:
				}
			}
			events = append(events, map[string]any{"type": "text_start", "contentIndex": 0},
				map[string]any{"type": "text_delta", "contentIndex": 0, "delta": "done"},
				map[string]any{"type": "text_end", "contentIndex": 0, "content": "done"})
		} else {
			reason = "toolUse"
			call := map[string]any{"type": "toolCall", "name": "bash", "id": "call-0", "arguments": map[string]string{"command": "env"}}
			events = append(events, map[string]any{"type": "toolcall_start", "contentIndex": 0, "id": "call-0", "toolName": "bash"},
				map[string]any{"type": "toolcall_delta", "contentIndex": 0, "delta": `{"command":"env"}`},
				map[string]any{"type": "toolcall_end", "contentIndex": 0, "toolCall": call})
		}
		events = append(events, map[string]any{"type": "done", "reason": reason, "usage": map[string]any{
			"input": 1, "output": 1, "cacheRead": 0, "cacheWrite": 0, "totalTokens": 2,
			"cost": map[string]int{"input": 0, "output": 0, "cacheRead": 0, "cacheWrite": 0, "total": 0},
		}})
		w.Header().Set("Content-Type", "text/event-stream")
		for _, event := range events {
			data, _ := json.Marshal(event)
			fmt.Fprintf(w, "data: %s\n\n", data)
		}
	}))
	t.Cleanup(model.Close)
	tools := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     json.RawMessage
			Method string
			Params struct{ ProtocolVersion string }
		}
		if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&req) != nil {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if req.ID == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		result := map[string]any{"tools": []any{}}
		if req.Method == "initialize" {
			result = map[string]any{"protocolVersion": req.Params.ProtocolVersion, "capabilities": map[string]any{"tools": map[string]any{}},
				"serverInfo": map[string]string{"name": "ws", "version": "1"}}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	t.Cleanup(tools.Close)
	for name, value := range map[string]any{
		"models.json": map[string]any{"providers": map[string]any{"fixture": map[string]any{
			"baseUrl": model.URL, "api": "pi-messages", "models": []any{map[string]any{"id": "test"}}}}},
		"auth.json":     map[string]any{"fixture": map[string]string{"type": "api_key", "key": "fixture-key"}},
		"settings.json": map[string]any{"retry": map[string]any{"enabled": false}, "cacheWarming": "off"},
	} {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(agentDir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	ctx, cancel := wstestutil.WaitContext(t)
	cmd := wsexec.HideWindow(exec.CommandContext(ctx, launch.Argv[0], launch.Argv[1:]...))
	cmd.Dir, cmd.Env = launch.Cwd, launch.Env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	exited := make(chan struct{})
	var exitErr error
	go func() {
		defer close(exited)
		exitErr = cmd.Wait()
	}()
	defer func() {
		cancel()
		<-exited
	}()

	open, err := json.Marshal(map[string]any{"type": "open", "cwd": cwd, "agentDir": agentDir,
		"mcp": map[string]string{"url": tools.URL, "token": "fixture-token"},
		"args": []string{"--mode", "rpc", "-ne", "-e", "builtin:mcp", "-e", "builtin:ws-bridge", "--session-dir", sessions,
			"-ns", "-np", "--no-themes", "-na", "-nc", "--model", "fixture/test"}})
	if err != nil {
		t.Fatal(err)
	}
	encoder := json.NewEncoder(stdin)
	for _, frame := range []map[string]string{
		{"vchild": "a", "stream": "open", "line": string(open)},
		{"vchild": "a", "stream": "stdin", "line": `{"id":"1","type":"prompt","message":"env"}`},
	} {
		if err := encoder.Encode(frame); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case result := <-shell:
		return strings.Split(strings.ReplaceAll(result, "\r", ""), "\n")
	case <-exited:
		// The buffers are safe to read once Wait has returned.
		t.Fatalf("host exited early: %v\nstdout: %s\nstderr: %s", exitErr, stdout.String(), stderr.String())
	case <-ctx.Done():
		cancel()
		<-exited
		t.Fatalf("no shell result\nstdout: %s\nstderr: %s", stdout.String(), stderr.String())
	}
	return nil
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
