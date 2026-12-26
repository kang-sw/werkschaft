package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsharnessenv"
)

func envList(env map[string]string) []string {
	out := make([]string, 0, len(env))
	for name, value := range env {
		out = append(out, name+"="+value)
	}
	return out
}

func envMap(env []string) map[string]string {
	out := make(map[string]string, len(env))
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		out[name] = value
	}
	return out
}

// TestWorkerExecRunnerGrant: any worker identity withholds the lead runner
// from a CLI or an unbound proxy connection. A connection the daemon resolved
// to a conversation loses it only with a capability token or forwarding
// binding. Worktree occupancy stays readable in every case.
func TestWorkerExecRunnerGrant(t *testing.T) {
	runner := wsagent.NewRunner(wsagent.Options{Dir: t.TempDir()})
	defer runner.Close()
	host := runnerProxyHost(t, runner)
	for _, tc := range []struct {
		name, key, value    string
		cli, unbound, bound bool
	}{
		{"no identity", "", "", true, true, true},
		{"blank token", wsharnessenv.WorkerToken, "  ", true, true, true},
		{"issued token", wsharnessenv.WorkerToken, strings.Repeat("ab", 32), false, false, false},
		{"sentinel", wsharnessenv.WorkerToken, wsharnessenv.WorkerTokenSentinel, false, false, false},
		{"marker", wsharnessenv.WorkerMarker, "1", false, false, true},
		{"session key", wsharnessenv.WorkerSessionKey, "synthetic", false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hello := cliHello(t)
			if tc.key != "" {
				hello.Env[tc.key] = tc.value
			}
			check := func(route string, opts mcp.ServerOptions, want bool) {
				t.Helper()
				if got := opts.Agents != nil; got != want {
					t.Errorf("%s: runner granted = %v, want %v", route, got, want)
				}
				if opts.WorktreeChildren == nil {
					t.Errorf("%s: no worktree occupancy reader", route)
				}
			}
			cli := hostedCLI{hello: hello, host: host, ctx: context.Background(), stdout: io.Discard, stderr: io.Discard, env: mcp.EnvFromMap(hello.Env)}
			check("cli", cli.serverOptions(hello.Cwd), tc.cli)
			check("unbound proxy", host.mcpOptions(hello), tc.unbound)
			hello.Conversation = "synthetic"
			check("resolved proxy", host.mcpOptions(hello), tc.bound)
			hello.WorkerMCP = &wsdashboard.WorkerMCPBinding{Credentials: func(string) (string, string, bool) { return "", "", false }}
			check("forwarding proxy", host.mcpOptions(hello), false)
		})
	}
}

// TestWorkerExecCLIKeepsOrdinaryTools runs real CLI calls: a lead's reach the
// runner; a worker exec's agent calls are refused while its other tools work.
func TestWorkerExecCLIKeepsOrdinaryTools(t *testing.T) {
	base := cliHello(t)
	t.Setenv("WS_CACHE_HOME", base.Env["WS_CACHE_HOME"])
	t.Setenv("WS_CONFIG_HOME", base.Env["WS_CONFIG_HOME"])
	key, err := mcp.NewAgentKeyStore().MintLead(base.Cwd)
	if err != nil {
		t.Fatal(err)
	}
	const ticket = "260101-chore-synthetic"
	if err := os.WriteFile(filepath.Join(base.Cwd, "ai-docs", "tickets", "idea", ticket+".md"), []byte("---\ntitle: Synthetic\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runner := wsagent.NewRunner(wsagent.Options{Dir: t.TempDir()})
	defer runner.Close()
	host := runnerProxyHost(t, runner)
	args := fmt.Sprintf(`{"session_key":%q}`, key)
	plain := envList(base.Env)
	for _, tc := range []struct {
		name   string
		env    []string
		worker bool
	}{
		{"lead", plain, false},
		{"scrubbed", wsharnessenv.WorkerExec(plain), true},
		{"marker only", append(envList(base.Env), wsharnessenv.WorkerMarker+"=1"), true},
		{"session key only", append(envList(base.Env), wsharnessenv.WorkerSessionKey+"=synthetic"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hello := base
			hello.Env = envMap(tc.env)
			for _, tc := range []struct {
				want string
				argv []string
			}{
				{"", []string{"version"}},
				{"AGENTS.md", []string{"call", "git.status", args}},
				{ticket, []string{"call", "tickets.query", args}},
			} {
				out, stderr, code := hostedCLIResultWithHost(t, host, hello, tc.argv...)
				if code != 0 || strings.TrimSpace(out) == "" || !strings.Contains(out, tc.want) {
					t.Errorf("%v: %q %q %d", tc.argv, out, stderr, code)
				}
			}
			out, stderr, code := hostedCLIResultWithHost(t, host, hello, "call", "agent.list", args)
			if !tc.worker {
				if code != 0 {
					t.Errorf("lead agent.list: %q %q %d", out, stderr, code)
				}
				return
			}
			if code == 0 || !strings.Contains(stderr, "agent.list: not available") || !strings.Contains(stderr, "own MCP tools") {
				t.Errorf("nested agent.list: %q %q %d", out, stderr, code)
			}
		})
	}
}
