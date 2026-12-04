package main

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

type proxyWebResearchAgents struct {
	mcp.AgentHost
	mcp.WebResearchHost
	root string
}

func (a proxyWebResearchAgents) RecordByReplyID(replyID string) (wsagent.Record, bool) {
	return wsagent.Record{
		ReplyID:  replyID,
		Root:     a.root,
		Cwd:      a.root,
		Backend:  wsagent.BackendWerk,
		Provider: "local/fixture",
	}, true
}

func TestProxyHostWiresWebResearchForLeadAndTokenWorker(t *testing.T) {
	runner := wsagent.NewRunner(wsagent.Options{Dir: t.TempDir()})
	t.Cleanup(runner.Close)
	repo := t.TempDir()
	host := runnerProxyHost(t, runner)
	host.dir = t.TempDir()
	host.agents = proxyWebResearchAgents{
		AgentHost:       runner,
		WebResearchHost: runner,
		root:            repo,
	}

	for _, tc := range []struct {
		name  string
		token string
	}{
		{name: "lead"},
		{name: "worker", token: "worker-token"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{
				"WS_CACHE_HOME":  t.TempDir(),
				"WS_CONFIG_HOME": t.TempDir(),
			}
			if tc.token != "" {
				env[wsagent.EnvPiToken] = tc.token
			}
			session, err := host.Accept(wsdashboard.ProxyHello{
				Mode: wsdashboard.ProxyModeMCP, Version: "0.50.8", Cwd: repo,
				ProjectRoot: repo, Conversation: tc.name, ExecCutover: wsagent.BackendWerk,
				Harness: wsagent.BackendWerk, Env: env, OwnerPID: os.Getpid(),
			})
			if err != nil {
				t.Fatal(err)
			}
			server := session.(*proxyMCPSession).server
			defer server.Close()

			request := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"web.research","arguments":{"prompt":"fixture"}}}` + "\n"
			var output bytes.Buffer
			if err := server.ServeStdio(context.Background(), strings.NewReader(request), &output); err != nil {
				t.Fatal(err)
			}
			response := output.String()
			if strings.Contains(response, "isolated research is unavailable on this server") {
				t.Fatalf("%s connection did not receive WebResearchHost: %s", tc.name, response)
			}
			if !strings.Contains(response, "unknown agent conversation") {
				t.Fatalf("%s connection did not reach the deterministic runner error: %s", tc.name, response)
			}
		})
	}
}
