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
	"reflect"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsexec"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsrsrc"
)

func TestCallFallbackRegistrationAndRenderDescriptor(t *testing.T) {
	holders := wsholder.New(wsholder.Options{Dir: t.TempDir()})
	defer holders.Close()
	runner := newAgentRunner(t.TempDir(), io.Discard, nil, nil, nil, wsagent.ManagerHost{Manager: holders}, nil, nil, nil)
	defer runner.Close()
	for name, reg := range runner.BackendRegistrations() {
		if reg.CallFallback != (name == wsagent.BackendAgy) {
			t.Fatalf("backend %q fallback = %v; only agy opts in", name, reg.CallFallback)
		}
		render := hostedRender(reg, nil, nil)
		if render.CallFallback != reg.CallFallback || render.ToolNameScheme != reg.ToolNameScheme {
			t.Fatalf("backend %q loses fallback or alias data in prompt rendering: %+v", name, render)
		}
	}
}

type renderWorkerRecord struct{ wsagent.Record }

func (r renderWorkerRecord) RecordByReplyID(id string) (wsagent.Record, bool) {
	return r.Record, r.ReplyID == id
}

func TestAgentWorkerPlaybookRenderMatchesConnection(t *testing.T) {
	cache, configHome, root := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("WS_CACHE_HOME", cache)
	t.Setenv("WS_CONFIG_HOME", configHome)
	runGit(t, root, "init")
	key, err := mcp.NewAgentKeyStore().Mint(root)
	if err != nil {
		t.Fatal(err)
	}
	const harness = wsagent.BackendClaude
	rec := wsagent.Record{
		WSKey: key, ReplyID: wsmailbox.ReplyID(key), Root: root,
		Backend: harness, Profile: wsagent.AgentWorkerProfile(harness),
		Tier: "large", Parent: &wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: "lead001"},
	}
	records := renderWorkerRecord{rec}
	render := hostedRender(wsagent.BuiltinBackendRegistrations()[harness], nil, records)
	caller := wsagent.LeadCaller(rec.ReplyID, root, harness, wsconfig.Options{
		CacheHome: cache, ConfigHome: configHome, RepoRoot: root,
	})
	caller.Parent.Kind = wsagent.ParentConversation
	caller.PolicyKey = key
	ref := wsagent.AgentPlaybookRef{Stem: "ticket-reviewer-design", Size: "small"}
	packageName, _, err := wsagent.ResolveHostedPackage()
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name, allow, want, absent string
	}{
		{"restricted", "", "spawn_agent.reasoning_effort", "/agent.spawn_playbook(playbook: \"explore"},
		{"hosted", ",agent.spawn,mailbox.send", "a read-only `explore` subagent (`" + packageName + "/agent.spawn_playbook`)", "spawn_agent.reasoning_effort"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller.AllowedTools = "playbook.render,agent.spawn_playbook" + tc.allow
			env := map[string]string{
				"WS_CACHE_HOME": cache, "WS_CONFIG_HOME": configHome, "WS_MCP_NAMESPACE": packageName,
				"PATH":                  os.Getenv("PATH"),
				wsagent.EnvAllowedTools: caller.AllowedTools, wsagent.EnvAgentSessionKey: key,
				wsagent.EnvPiToken: "worker-token", wsagent.EnvPiEndpoint: "http://127.0.0.1:1",
			}
			server := mcp.NewServerWithOptions(mcp.ServerOptions{
				Root: root, Env: mcp.EnvFromMap(env), Harness: harness, RecordReader: records,
			})
			defer server.Close()
			req, err := json.Marshal(map[string]any{
				"jsonrpc": "2.0", "id": 1, "method": "tools/call",
				"params": map[string]any{"name": "playbook.render", "arguments": map[string]string{
					"name": ref.Stem, "tier_override": ref.Size, "session_key": key,
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			if err := server.ServeStdio(context.Background(), bytes.NewReader(append(req, '\n')), &out); err != nil {
				t.Fatal(err)
			}
			var resp struct {
				Result struct {
					IsError bool
					Content []struct{ Text string }
				}
			}
			if err := json.Unmarshal(out.Bytes(), &resp); err != nil || resp.Result.IsError || len(resp.Result.Content) != 1 {
				t.Fatalf("explicit render: %s (%v)", &out, err)
			}
			path, _, _ := strings.Cut(resp.Result.Content[0].Text, "\n")
			explicit, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}

			playbook, err := renderWorkerPlaybook(render, caller, ref, func(string) (string, error) {
				return harness, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			body := playbook.Bind("child-key")
			if body != string(explicit) {
				t.Fatalf("daemon hook diverged from explicit render:\n%s\n\nexplicit:\n%s", body, explicit)
			}
			if !strings.Contains(body, tc.want) || strings.Contains(body, tc.absent) {
				t.Fatalf("unexpected %s exploration wording:\n%s", tc.name, body)
			}
		})
	}
}

func TestHostedRestoreBundleMapsAgentChildProjection(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	root := t.TempDir()
	runGit(t, root, "init")
	key, err := mcp.NewAgentKeyStore().MintLead(root)
	if err != nil {
		t.Fatal(err)
	}
	children := []wsagent.AgentChild{
		{
			Address: "id:child-1", Label: "mapped child", Tier: "codex.large",
			Authority: wsagent.PermissionWorkdirWrite, State: wsagent.AgentRunning,
			Model: "gpt-fixture", Effort: "high", Cwd: filepath.Join(root, "child"), Held: 2,
			Error: "fixture error", CreatedAt: "2026-11-20T00:00:00Z",
		},
	}
	got, err := renderHostedRestoreBundle(mcp.HostedRender{Harness: "claude"}, root, key, wsagent.RestoreRestart, children)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Your ws session key is `" + key + "`", "The daemon restarted.",
		"id:child-1 (mapped child): running; tier=codex.large; authority=workdir-write",
		"error=fixture error",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("mapped restore bundle lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "last=") {
		t.Fatalf("mapped restore bundle kept retired last= report:\n%s", got)
	}
}

func TestAgentMCPCommandUsesEmbeddedLauncherWithoutPlugin(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	python := filepath.Join(t.TempDir(), "chosen python")
	if goruntime.GOOS == "windows" {
		python += ".exe"
	}
	if err := os.WriteFile(python, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv(wsholder.PythonEnv, python)
	t.Setenv("WS_MCP_PROJECT_ROOT", filepath.Join(t.TempDir(), "lead"))
	root := filepath.Join(t.TempDir(), "worker worktree")
	if os.Getenv("WS_TEST_EMBEDDED_PACKAGES") == "1" {
		t.Setenv("WS_RSRC_DEV_CHECKOUT", "")
	}
	for _, name := range []string{"ws", "wsflow"} {
		t.Run(name, func(t *testing.T) {
			r := wsconfig.NewResolver(wsconfig.Options{}, nil, nil, nil)
			if err := r.Set(wsconfig.HostedPluginPackageKey, name, wsconfig.SetOptions{}); err != nil {
				t.Fatal(err)
			}
			t.Setenv(wsrsrc.EnvRsrcRoot, filepath.Join(t.TempDir(), "missing", "rsrc"))
			cmd, err := agentMCPCommand(root, "0.50.1")
			if err != nil {
				t.Fatal(err)
			}
			launcher := filepath.Join(cmd.Plugin, "bin", "ws-mcp-launcher.py")
			if want := []string{launcher, "serve", "--stdio"}; cmd.Command != python || !reflect.DeepEqual(cmd.Args, want) {
				t.Fatalf("worker MCP = %+v, want %s %v", cmd, python, want)
			}
			if _, err := os.Stat(launcher); err != nil {
				t.Fatal(err)
			}
			if cmd.Env["WS_MCP_HOSTED_PACKAGE"] != "1" {
				t.Fatal("missing launch-only hosted marker")
			}
			if cmd.Env["WS_MCP_PROJECT_ROOT"] != root || cmd.Env[wsrsrc.EnvRsrcRoot] != filepath.Join(cmd.Plugin, "rsrc") {
				t.Fatalf("worker MCP env = %v; root and package must override the daemon's inherited values", cmd.Env)
			}
		})
	}
}

// Keep the real lookup deterministic even when Windows refreshes the process PATH.
func agentMCPNoPythonEnv(t *testing.T, invalidOverride bool) {
	t.Helper()
	t.Cleanup(wsexec.DisableWindowsFallbackForTest())
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	t.Setenv(wsholder.PythonEnv, "")
	if err := os.Unsetenv(wsholder.PythonEnv); err != nil {
		t.Fatal(err)
	}
	if invalidOverride {
		python := filepath.Join(bin, "python3")
		if goruntime.GOOS == "windows" {
			python += ".exe"
			t.Setenv("PATHEXT", ".EXE")
		}
		if err := os.WriteFile(python, nil, 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := exec.LookPath("python3"); err != nil {
			t.Fatalf("fixture python3 must be discoverable: %v", err)
		}
		t.Setenv(wsholder.PythonEnv, filepath.Join(bin, "missing-python"))
	} else {
		if _, ok := os.LookupEnv(wsholder.PythonEnv); ok {
			t.Fatal("Python override must be genuinely unset")
		}
		for _, name := range []string{"python", "python3", "py"} {
			if path, err := exec.LookPath(name); err == nil {
				t.Fatalf("controlled PATH unexpectedly resolves %s to %s", name, path)
			}
		}
	}
}

func assertAgentMCPHostedMetadata(t *testing.T, cmd wsagent.MCPCommand, root string) {
	t.Helper()
	if cmd.Command != "" || len(cmd.Args) != 0 {
		t.Fatalf("Python-unavailable descriptor has a stdio command: %+v", cmd)
	}
	if !filepath.IsAbs(cmd.Plugin) {
		t.Fatalf("hosted plugin root must be absolute: %q", cmd.Plugin)
	}
	for _, path := range []string{cmd.Plugin, filepath.Join(cmd.Plugin, ".claude-plugin", "plugin.json"), filepath.Join(cmd.Plugin, "runtime.json"), filepath.Join(cmd.Plugin, "bin", "ws-mcp-launcher.py")} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("hosted package path %q is unusable: %v", path, err)
		}
	}
	for name, want := range map[string]string{
		"WS_MCP_PROJECT_ROOT":   root,
		"WS_MCP_HOSTED_PACKAGE": "1",
		"WS_MCP_CLI_NAME":       "wsflow-cli",
		"WS_MCP_NAMESPACE":      "wsflow",
		"WS_MCP_NO_AGENT":       "0",
		"WS_RSRC_ROOT":          filepath.Join(cmd.Plugin, "rsrc"),
		"WS_SKILLS_ROOT":        filepath.Join(cmd.Plugin, "skills"),
	} {
		if got := cmd.Env[name]; got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	for _, name := range []string{"WS_MCP_SETUP_TOOL", "WS_MCP_CONFIG_MANIFESTS"} {
		if strings.TrimSpace(cmd.Env[name]) == "" {
			t.Errorf("hosted descriptor has blank %s", name)
		}
	}
	for _, path := range strings.Split(cmd.Env["WS_MCP_CONFIG_MANIFESTS"], ";") {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("hosted config manifest %q is unusable: %v", path, err)
		}
	}
}

func TestAgentMCPCommandWithoutPython(t *testing.T) {
	for _, tc := range []struct {
		name            string
		invalidOverride bool
	}{
		{name: "absent_interpreters"},
		{name: "invalid_override_with_python3_on_PATH", invalidOverride: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("WS_CACHE_HOME", t.TempDir())
			t.Setenv("WS_CONFIG_HOME", t.TempDir())
			t.Setenv("WS_MCP_PROJECT_ROOT", filepath.Join(t.TempDir(), "inherited-lead"))
			root := t.TempDir()
			agentMCPNoPythonEnv(t, tc.invalidOverride)
			cmd, err := agentMCPCommand(root, "0.57.1")
			if err != nil {
				t.Fatal(err)
			}
			assertAgentMCPHostedMetadata(t, cmd, root)

			t.Run("werk", func(t *testing.T) {
				cmd, err := agentDaemonMCP(root)
				if err != nil {
					t.Fatal(err)
				}
				assertAgentMCPHostedMetadata(t, cmd, root)
				for _, name := range []string{"WS_CACHE_HOME", "WS_CONFIG_HOME"} {
					want, err := filepath.Abs(os.Getenv(name))
					if err != nil {
						t.Fatal(err)
					}
					if got := cmd.Env[name]; got != want {
						t.Errorf("Werk %s = %q, want %q", name, got, want)
					}
				}
			})
		})
	}
}

func TestAgentMCPCommandFailsWithoutBuildInputs(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	t.Setenv("WS_RSRC_DEV_CHECKOUT", t.TempDir())
	cmd, err := agentMCPCommand(t.TempDir(), "0.50.1")
	if err == nil || !strings.Contains(err.Error(), "cannot stage ws-mcp launcher") || cmd.Command != "" {
		t.Fatalf("must refuse, never use daemon executable: %+v, %v", cmd, err)
	}
}

// A launcher-hosted worker must retain its token-scoped pi.* forwarding,
// rather than being treated as a lead merely because the daemon has a runner.
func TestAgentMCPHostedWorkerKeepsTokenForwarding(t *testing.T) {
	cache, root := t.TempDir(), t.TempDir()
	t.Setenv("WS_CACHE_HOME", cache)
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	called := make(chan string, 1)
	route := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called <- r.URL.Path + " " + r.Header.Get("Authorization")
		_, _ = io.WriteString(w, `{"conversations":[]}`)
	}))
	defer route.Close()
	key, err := mcp.NewAgentKeyStore().Mint(root)
	if err != nil {
		t.Fatal(err)
	}
	holders := wsholder.New(wsholder.Options{Dir: t.TempDir()})
	defer holders.Close()
	runner := newAgentRunner(t.TempDir(), io.Discard, nil, nil, nil, wsagent.ManagerHost{Manager: holders}, nil, nil, nil)
	defer runner.Close()
	host := runnerProxyHost(t, runner)
	session, err := host.Accept(wsdashboard.ProxyHello{
		Mode: wsdashboard.ProxyModeMCP, Version: "0.50.1", Cwd: root, ProjectRoot: root, OwnerPID: os.Getpid(),
		Env: map[string]string{
			"WS_CACHE_HOME": cache, "WS_CONFIG_HOME": os.Getenv("WS_CONFIG_HOME"),
			wsrsrc.EnvRsrcRoot: os.Getenv(wsrsrc.EnvRsrcRoot), "WS_MCP_NO_DASHBOARD": "1",
			"WS_MCP_ALLOWED_TOOLS": "pi.list", wsagent.EnvPiToken: "worker-token", wsagent.EnvPiEndpoint: route.URL,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	server := session.(*proxyMCPSession).server
	defer server.Close()
	request, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "pi.list", "arguments": map[string]any{"session_key": key}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := server.ServeStdio(context.Background(), bytes.NewReader(append(request, '\n')), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "no Pi subagents") {
		t.Fatalf("hosted worker's pi.list must forward on its token, not require a lead key: %s", &out)
	}
	select {
	case got := <-called:
		if got != "/agents/by-token/list Bearer worker-token" {
			t.Fatalf("forwarded request = %q", got)
		}
	default:
		t.Fatal("hosted worker never called the token route")
	}
}

// TestAgentMCPHostedWorkerDescriptorThroughProxy goes through the real
// proxyHost.Accept token path (with WS_MCP_PI_TOKEN set, so opts.Agents stays
// nil) and pins:
//   - an agy worker gets sanitized underscore tool names, alwaysLoad metadata,
//     full schemas, and its full worker allowlist (not the lead's DirectTools
//     filter);
//   - Claude/Codex/Pi workers keep their dotted names and no metadata;
//   - no worker lists or can invoke call, no worker gets lead session_key
//     substitution, and agent.* calls still forward over the capability token.
func TestAgentMCPHostedWorkerDescriptorThroughProxy(t *testing.T) {
	for _, backend := range []string{wsagent.BackendAgy, wsagent.BackendClaude, wsagent.BackendCodex, wsagent.BackendPi} {
		t.Run(backend, func(t *testing.T) {
			for _, mode := range []struct {
				name string
				off  bool
			}{
				{name: "code-mode-on"},
				{name: "code-mode-off", off: true},
			} {
				t.Run(mode.name, func(t *testing.T) {
					testAgentMCPHostedWorkerDescriptorThroughProxy(t, backend, mode.off)
				})
			}
		})
	}
}

func testAgentMCPHostedWorkerDescriptorThroughProxy(t *testing.T, backend string, codeModeOff bool) {
	cache, configHome, root := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("WS_CACHE_HOME", cache)
	t.Setenv("WS_CONFIG_HOME", configHome)
	// Select both modes explicitly so the fixture does not depend on defaults.
	resolver := wsconfig.NewResolver(wsconfig.Options{ConfigHome: configHome}, nil, nil, nil)
	mode := "on"
	if codeModeOff {
		mode = "off"
	}
	if err := resolver.Set(wsconfig.ItemMCPCodeMode+".all", mode, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	dashDir, err := wsdashboard.Dir(cache)
	if err != nil {
		t.Fatal(err)
	}
	called := make(chan string, 1)
	route := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called <- r.URL.Path + " " + r.Header.Get("Authorization")
		_, _ = io.WriteString(w, `{"agents":[]}`)
	}))
	defer route.Close()

	key, err := mcp.NewAgentKeyStore().Mint(root)
	if err != nil {
		t.Fatal(err)
	}
	rec := wsagent.Record{
		ReplyID:   wsmailbox.ReplyID(key),
		WSKey:     key,
		Root:      root,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
		Backend:   backend,
		Profile:   wsagent.AgentWorkerProfile(backend),
		Tier:      "medium",
		Parent:    &wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: "lead0001"},
	}
	if err := wsagent.WriteRecordForTest(dashDir, rec); err != nil {
		t.Fatal(err)
	}

	// Build the descriptor in this fixture rather than a filterable subtest.
	callerPath := os.Getenv("PATH")
	agentMCPNoPythonEnv(t, false)
	cmd, err := agentMCPCommand(root, "0.57.1")
	if err != nil {
		t.Fatal(err)
	}
	assertAgentMCPHostedMetadata(t, cmd, root)
	t.Setenv("PATH", callerPath)

	holders := wsholder.New(wsholder.Options{Dir: t.TempDir()})
	defer holders.Close()
	runner := newAgentRunner(dashDir, io.Discard, nil, nil, nil, wsagent.ManagerHost{Manager: holders}, nil, nil, nil)
	runner.Start(nil)
	defer runner.Close()
	host := runnerProxyHost(t, runner)
	// Keep the caller's Git-capable environment after the isolated Python lookup.
	env := cmd.Env
	for name, value := range map[string]string{
		"PATH":                     os.Getenv("PATH"),
		"SystemRoot":               os.Getenv("SystemRoot"),
		"WS_CACHE_HOME":            cache,
		"WS_CONFIG_HOME":           configHome,
		"WS_MCP_NO_DASHBOARD":      "1",
		wsagent.EnvAllowedTools:    strings.Join(wsagent.AgentWSTools, ","),
		wsagent.EnvAgentSessionKey: key,
		wsagent.EnvPiToken:         "worker-token",
		wsagent.EnvPiEndpoint:      route.URL,
	} {
		env[name] = value
	}
	session, err := host.Accept(wsdashboard.ProxyHello{
		Mode:        wsdashboard.ProxyModeMCP,
		Version:     "0.50.8",
		Cwd:         root,
		ProjectRoot: root,
		OwnerPID:    os.Getpid(),
		Env:         env,
	})
	if err != nil {
		t.Fatal(err)
	}
	server := session.(*proxyMCPSession).server
	defer server.Close()

	rpcCall := func(method string, params any) map[string]any {
		t.Helper()
		req, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := server.ServeStdio(context.Background(), bytes.NewReader(append(req, '\n')), &out); err != nil {
			t.Fatal(err)
		}
		var resp map[string]any
		if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &resp); err != nil {
			t.Fatalf("unmarshal %s response %q: %v", method, out.String(), err)
		}
		return resp
	}

	listResp := rpcCall("tools/list", map[string]any{})
	result, _ := listResp["result"].(map[string]any)
	rawTools, _ := result["tools"].([]any)
	isAgy := backend == wsagent.BackendAgy
	wantNames := map[string]struct{}{}
	if codeModeOff {
		// The exec, fs.* and code.symbols tools are on the allowlist but listed only
		// on a trusted binding to a conversation started under the exec
		// cutover; this launcher connection has none. Referenced-file
		// reads also stay hidden because this worker is not a board explorer.
		// transcript.* needs a conversation-bound connection and the
		// daemon's transcript host; this launcher connection has neither.
		// The curl tools need a live writable conversation; this worker is
		// read-only and unbound.
		// The deprecated batch tools stay callable but are hidden from
		// discovery through 0.55.x. prepare stays hidden while
		// prepare.mode defaults to off.
		for _, canonical := range wsagent.AgentWSTools {
			if strings.HasPrefix(canonical, "exec.") || strings.HasPrefix(canonical, "fs.") || canonical == "code.symbols" || strings.HasPrefix(canonical, "transcript.") || canonical == "whiteboard.read_referenced" ||
				canonical == "prepare" || canonical == "curl" || strings.HasPrefix(canonical, "curl.") ||
				canonical == wsagent.AgentSpawnBatchTool || canonical == wsagent.AgentCollectionReleaseTool {
				continue
			}
			name := canonical
			if isAgy {
				name = strings.ReplaceAll(canonical, ".", "_")
			}
			wantNames[name] = struct{}{}
		}
		if len(wantNames) != 64 {
			t.Fatalf("direct worker expectation = %d tools, want 64", len(wantNames))
		}
	} else {
		// Code Mode's hosted-worker Tier-0 surface. Role-specific
		// cutover tools are not listed for this read-only,
		// non-explorer worker.
		for _, name := range []string{"compact", "do", "doc"} {
			wantNames[name] = struct{}{}
		}
	}
	if len(rawTools) != len(wantNames) {
		t.Fatalf("listed %d tools, want %d", len(rawTools), len(wantNames))
	}
	byName := make(map[string]map[string]any, len(rawTools))
	for _, item := range rawTools {
		tool, _ := item.(map[string]any)
		name, _ := tool["name"].(string)
		byName[name] = tool
		if _, expected := wantNames[name]; !expected {
			t.Fatalf("%s worker listed unexpected tool %q", backend, name)
		}
		delete(wantNames, name)
		if strings.HasPrefix(name, "exec") || strings.HasPrefix(name, "fs") {
			t.Fatalf("%s worker without the cutover lists %s", backend, name)
		}
	}
	if len(wantNames) != 0 {
		t.Fatalf("%s worker missing expected tools: %v", backend, wantNames)
	}
	if _, hasCall := byName["call"]; hasCall {
		t.Fatalf("%s worker must not list call", backend)
	}
	if !codeModeOff {
		return
	}

	for _, hidden := range []string{"prepare", "whiteboard.read_referenced", "whiteboard_read_referenced", "whiteboard.explore", "whiteboard_explore", "transcript.search", "transcript_search", "transcript.read", "transcript_read", "curl", "curl.result", "curl_result", "curl.list", "curl_list", "curl.stop", "curl_stop"} {
		if _, listed := byName[hidden]; listed {
			t.Fatalf("%s read-only, unbound, non-explorer worker listed %s", backend, hidden)
		}
	}
	for _, canonical := range wsagent.AgentWSTools {
		if strings.HasPrefix(canonical, "exec.") || strings.HasPrefix(canonical, "fs.") || canonical == "code.symbols" || strings.HasPrefix(canonical, "transcript.") || canonical == "whiteboard.read_referenced" ||
			canonical == "prepare" || canonical == "curl" || strings.HasPrefix(canonical, "curl.") ||
			canonical == wsagent.AgentSpawnBatchTool || canonical == wsagent.AgentCollectionReleaseTool {
			continue
		}
		wantName := canonical
		if isAgy {
			wantName = strings.ReplaceAll(canonical, ".", "_")
		}
		tool, ok := byName[wantName]
		if !ok {
			t.Fatalf("%s worker missing tool %q (canonical %q)", backend, wantName, canonical)
		}
		if isAgy && strings.Contains(canonical, ".") {
			if _, dotted := byName[canonical]; dotted {
				t.Fatalf("agy worker still listed dotted name %q", canonical)
			}
		}
		if isAgy {
			meta, ok := tool["_meta"].(map[string]any)
			if !ok || meta["antigravity/alwaysLoad"] != true {
				t.Fatalf("agy worker tool %q missing alwaysLoad meta: %v", wantName, tool["_meta"])
			}
		} else if _, hasMeta := tool["_meta"]; hasMeta {
			t.Fatalf("%s worker tool %q has unexpected _meta: %v", backend, wantName, tool["_meta"])
		}
	}

	ticketsName, agentListName, noteQueryName := "tickets.query", "agent.list", "note.query"
	if isAgy {
		ticketsName, agentListName, noteQueryName = "tickets_query", "agent_list", "note_query"
	}
	schema, _ := byName[ticketsName]["inputSchema"].(map[string]any)
	props, _ := schema["properties"].(map[string]any)
	if _, ok := props["session_key"]; !ok {
		t.Fatalf("%s worker %s missing session_key in inputSchema: %v", backend, ticketsName, schema)
	}
	if _, ok := props["ticket_stem"]; !ok {
		t.Fatalf("%s worker %s missing ticket_stem in inputSchema: %v", backend, ticketsName, schema)
	}

	// call stays lead-only.
	callResp := rpcCall("tools/call", map[string]any{
		"name":      "call",
		"arguments": map[string]any{"tool": noteQueryName, "arguments": map[string]any{"session_key": key}},
	})
	errObj, _ := callResp["error"].(map[string]any)
	if msg, _ := errObj["message"].(string); !strings.Contains(msg, "not available") {
		t.Fatalf("%s worker must refuse call: %v", backend, callResp)
	}

	// agent.list (by alias on agy) still forwards on the capability token.
	agentResp := rpcCall("tools/call", map[string]any{
		"name":      agentListName,
		"arguments": map[string]any{"session_key": key},
	})
	if res, _ := agentResp["result"].(map[string]any); res == nil || res["isError"] == true {
		t.Fatalf("%s worker %s failed: %v", backend, agentListName, agentResp)
	}
	select {
	case got := <-called:
		if got != "/agents/by-token/agent.list Bearer worker-token" {
			t.Fatalf("%s worker forwarded request = %q", backend, got)
		}
	default:
		t.Fatalf("%s worker %s did not forward through the token route", backend, agentListName)
	}

	// Workers still do not get hosted-lead session_key substitution.
	missingKeyResp := rpcCall("tools/call", map[string]any{
		"name":      noteQueryName,
		"arguments": map[string]any{"layer": "machine"},
	})
	if res, _ := missingKeyResp["result"].(map[string]any); res == nil || res["isError"] != true {
		t.Fatalf("%s worker %s without session_key must fail: %v", backend, noteQueryName, missingKeyResp)
	}
	withKeyResp := rpcCall("tools/call", map[string]any{
		"name":      noteQueryName,
		"arguments": map[string]any{"session_key": key, "layer": "machine"},
	})
	if res, _ := withKeyResp["result"].(map[string]any); res == nil || res["isError"] == true {
		t.Fatalf("%s worker %s with session_key failed: %v", backend, noteQueryName, withKeyResp)
	}
}

func TestAgentMCPPythonResolution(t *testing.T) {
	for _, tc := range []struct {
		name, preferred string
		windows         bool
		available       map[string]string
		want            string
		prefix, lookups []string
	}{
		{name: "launcher interpreter", preferred: "/chosen/python", available: map[string]string{"/chosen/python": "/chosen/python"}, want: "/chosen/python", lookups: []string{"/chosen/python"}},
		{name: "Windows launcher interpreter avoids Store alias", preferred: "chosen-python.exe", windows: true, available: map[string]string{"chosen-python.exe": "chosen-python.exe", "python3": "store-alias.exe"}, want: "chosen-python.exe", lookups: []string{"chosen-python.exe"}},
		{name: "Linux python3", available: map[string]string{"python3": "/bin/python3"}, want: "/bin/python3", lookups: []string{"python3"}},
		{name: "Windows python3", windows: true, available: map[string]string{"python3": "python3.exe", "py": "py.exe"}, want: "python3.exe", lookups: []string{"python3"}},
		{name: "Windows py fallback", windows: true, available: map[string]string{"py": "py.exe"}, want: "py.exe", prefix: []string{"-3"}, lookups: []string{"python3", "py"}},
		{name: "Linux does not use py", available: map[string]string{"py": "py"}, lookups: []string{"python3"}},
		{name: "missing Python", windows: true, lookups: []string{"python3", "py"}},
		{name: "invalid explicit Python fails", preferred: "/missing/python", available: map[string]string{"python3": "/bin/python3"}, lookups: []string{"/missing/python"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var looked []string
			lookup := func(name string) (string, error) {
				looked = append(looked, name)
				if path := tc.available[name]; path != "" {
					return path, nil
				}
				return "", errors.New("not found")
			}
			path, prefix, err := agentMCPPython(tc.preferred, tc.windows, lookup)
			if path != tc.want || !reflect.DeepEqual(prefix, tc.prefix) || !reflect.DeepEqual(looked, tc.lookups) || (err != nil) != (tc.want == "") {
				t.Fatalf("Python = %q %v, %v; looked up %v; want %+v", path, prefix, err, looked, tc)
			}
			if err != nil && !strings.Contains(err.Error(), "ws-mcp launcher") {
				t.Fatalf("Python refusal must name the launcher: %v", err)
			}
		})
	}
}

// TestAgentRunnerCatalogs pins the independent lead catalogs and worker
// descriptors. Pi stays handle-only until it has a catalog of its own.
func TestAgentRunnerCatalogs(t *testing.T) {
	holders := wsholder.New(wsholder.Options{Dir: t.TempDir()})
	defer holders.Close()
	runner := newAgentRunner(t.TempDir(), io.Discard, nil, nil, nil, wsagent.ManagerHost{Manager: holders}, nil, nil, nil)
	defer runner.Close()
	regs := runner.BackendRegistrations()
	if !reflect.DeepEqual(regs[wsagent.BackendClaude].Catalog, wsagent.ClaudeCatalog()) {
		t.Errorf("claude catalog = %+v, want the reference profile", regs[wsagent.BackendClaude].Catalog)
	}
	if regs[wsagent.BackendPi].Catalog != nil {
		t.Errorf("pi has a catalog profile; it stays handle-only until its own profile")
	}
	if !reflect.DeepEqual(regs[wsagent.BackendCodex].Catalog, wsagent.CodexCatalog()) {
		t.Error("codex must retain its lead and worker catalog")
	}
	if !reflect.DeepEqual(regs[wsagent.BackendCodex].PermissionLevels, wsagent.LeadPermissionLevels()) {
		t.Errorf("codex common permission levels = %v", regs[wsagent.BackendCodex].PermissionLevels)
	}
	if !reflect.DeepEqual(regs[wsagent.BackendAgy].Catalog, wsagent.AgyCatalog()) {
		t.Error("agy must retain its lead and worker catalog")
	}
	if !reflect.DeepEqual(regs[wsagent.BackendWerk].Catalog, wsagent.WerkCatalog()) ||
		!reflect.DeepEqual(regs[wsagent.BackendWerk].PermissionLevels, wsagent.LeadPermissionLevels()) {
		t.Error("werk must expose independent lead and worker catalogs and common permission levels")
	}
	for _, want := range []struct {
		backend, lead, worker string
		capable, http, auto   bool
	}{
		{wsagent.BackendClaude, wsagent.LeadProfileClaude, wsagent.AgentWorkerProfile(wsagent.BackendClaude), true, true, false},
		{wsagent.BackendAgy, wsagent.LeadProfileAgy, wsagent.AgentWorkerProfile(wsagent.BackendAgy), true, true, true},
		{wsagent.BackendCodex, wsagent.LeadProfileCodex, wsagent.AgentWorkerProfile(wsagent.BackendCodex), true, true, true},
		{wsagent.BackendWerk, wsagent.LeadProfileWerk, wsagent.AgentWorkerProfile(wsagent.BackendWerk), true, false, false},
	} {
		reg := regs[want.backend]
		if reg.LeadProfile != want.lead || reg.WorkerProfile != want.worker || reg.WorkerCapable != want.capable || reg.WorkerHTTPMCP != want.http || reg.WorkerAutoApprove != want.auto {
			t.Errorf("%s descriptor = %+v; want %+v", want.backend, reg, want)
		}
	}
}

func TestWorkerPlaybookColdCloneEnvironment(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		t.Run(fmt.Sprint(explicit), func(t *testing.T) {
			root := t.TempDir()
			runGit(t, root, "init")
			cache, home := t.TempDir(), t.TempDir()
			t.Setenv("WS_CACHE_HOME", cache)
			t.Setenv("WS_CONFIG_HOME", home)
			key, err := mcp.NewAgentKeyStore().Mint(root)
			if err != nil {
				t.Fatal(err)
			}
			caller := wsagent.LeadCaller(wsmailbox.ReplyID(key), root, wsagent.BackendClaude, wsconfig.Options{CacheHome: cache, ConfigHome: home, RepoRoot: root})
			caller.PolicyKey = key
			caller.AllowedTools = "playbook.render,agent.spawn_playbook"
			if explicit {
				caller.Config.Env = append(os.Environ(), "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=safe.directory", "GIT_CONFIG_VALUE_0="+root)
			}
			render := hostedRender(wsagent.BuiltinBackendRegistrations()[wsagent.BackendClaude], nil, nil)
			_, err = renderWorkerPlaybook(render, caller, wsagent.AgentPlaybookRef{Stem: "ticket-reviewer-design", Size: "small"}, func(string) (string, error) { return wsagent.BackendClaude, nil })
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestWorkerPlaybookEnvRejectsCaseVariantOverrides(t *testing.T) {
	overrides := map[string]string{
		"WS_MCP_NAMESPACE": "wsflow", "WS_MCP_NO_AGENT": "0",
		wsagent.EnvAllowedTools: "playbook.render", "WS_CACHE_HOME": "cache",
		"WS_CONFIG_HOME": "config", "WS_MAILBOX": "", "WS_MAILBOX_AUTO": "",
	}
	base := []string{"PATH=caller-path", "SystemRoot=caller-windows", "GIT_DIR=caller-git"}
	for key := range overrides {
		base = append(base, key+"=inherited", strings.ToLower(key)+"=lowercase", "Ws_"+strings.TrimPrefix(key, "WS_")+"=mixed")
	}
	env := workerPlaybookEnv(base, overrides)
	// Simulate Windows newProcEnv's case folding and last-value-wins behavior
	// after EnvFromMap sorting, even when this test runs on a Unix host.
	folded := map[string]string{}
	for _, kv := range mcp.EnvFromMap(env) {
		key, value, _ := strings.Cut(kv, "=")
		folded[strings.ToUpper(key)] = value
		for owned := range overrides {
			if strings.EqualFold(key, owned) && key != owned {
				t.Errorf("inherited alias survived: %q", key)
			}
		}
	}
	for key, want := range overrides {
		if got := folded[key]; got != want {
			t.Errorf("%s=%q, want %q", key, got, want)
		}
	}
	for key, want := range map[string]string{"PATH": "caller-path", "SYSTEMROOT": "caller-windows", "GIT_DIR": "caller-git"} {
		if got := folded[key]; got != want {
			t.Errorf("caller %s=%q, want %q", key, got, want)
		}
	}
}
