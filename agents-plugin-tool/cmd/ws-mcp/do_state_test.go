package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsdostate"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestProxyAndHostedCLIShareDoStates(t *testing.T) {
	hello := cliHello(t)
	t.Setenv("WS_CACHE_HOME", hello.Env["WS_CACHE_HOME"])
	t.Setenv("WS_CONFIG_HOME", hello.Env["WS_CONFIG_HOME"])
	hello.Env["WS_AGENT_PERMISSION_LEVEL"] = ""
	key, err := mcp.NewAgentKeyStore().MintLead(hello.Cwd)
	if err != nil {
		t.Fatal(err)
	}
	registry, closeStates := newDaemonDoStates(io.Discard)
	defer closeStates()
	host := &proxyHost{logw: io.Discard, doStates: registry}
	hello.Mode = wsdashboard.ProxyModeMCP
	session, err := host.Accept(hello)
	if err != nil {
		t.Fatal(err)
	}
	server := session.(*proxyMCPSession).server
	defer server.Close()
	cli := hostedCLI{hello: hello, host: host, ctx: context.Background(), stdout: io.Discard, stderr: io.Discard, env: mcp.EnvFromMap(hello.Env)}
	call := func(s *mcp.Server, code string) string {
		t.Helper()
		resp, err := cli.mcpLine(s, "tools/call", map[string]any{"name": "do", "arguments": map[string]any{"session_key": key, "code": code}})
		if err != nil {
			t.Fatal(err)
		}
		var result struct {
			IsError bool
			Content []struct{ Text string }
		}
		if err := json.Unmarshal(resp.Result, &result); err != nil {
			t.Fatal(err)
		}
		if result.IsError || len(result.Content) != 1 {
			t.Fatalf("do: %s", resp.Result)
		}
		return result.Content[0].Text
	}
	call(server, `ws.local.set("cursor",7); return ws.global.set("shared",1);`)
	projectDir, err := wsstate.CloneProjectDir(wsstate.Options{CacheHome: hello.Env["WS_CACHE_HOME"], Env: cli.env}, hello.Cwd)
	if err != nil {
		t.Fatal(err)
	}
	held := registry.Existing(projectDir)
	if held == nil {
		t.Fatal("proxy server did not use daemon registry")
	}
	server.Close()
	cliServer := cli.server(hello.Cwd)
	defer cliServer.Close()
	if text := call(cliServer, `return [ws.local.get("cursor"),ws.global.get("shared")];`); !strings.HasPrefix(text, "[7,1]") {
		t.Fatal(text)
	}
	cliServer.Close()
	if registry.Existing(projectDir) != held {
		t.Fatal("child server closed daemon registry")
	}
	// The same close callback used by BeforeUnlock closes shared held handles.
	closeStates()
	closeStates()
	if _, err := registry.GetOrOpen(projectDir); !errors.Is(err, wsdostate.ErrClosed) {
		t.Fatalf("daemon registry still open: %v", err)
	}
	if _, _, _, err := held.Get(context.Background(), "global", "global", "shared"); !errors.Is(err, wsdostate.ErrClosed) {
		t.Fatalf("daemon held store still open: %v", err)
	}
}
