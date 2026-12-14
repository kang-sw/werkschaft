package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

func TestGeneratedPathProxyAndHostedCLIUseDaemonStore(t *testing.T) {
	hello := cliHello(t)
	t.Setenv("WS_CACHE_HOME", hello.Env["WS_CACHE_HOME"])
	t.Setenv("WS_CONFIG_HOME", hello.Env["WS_CONFIG_HOME"])
	hello.Env["WS_AGENT_PERMISSION_LEVEL"] = ""
	key, err := mcp.NewAgentKeyStore().MintLead(hello.Cwd)
	if err != nil {
		t.Fatal(err)
	}
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: t.TempDir(), Port: 0, Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if d.Meta() == nil {
		t.Fatal("daemon metadata store missing")
	}
	host := &proxyHost{logw: io.Discard}
	host.live.Store(d)
	hello.Mode = wsdashboard.ProxyModeMCP
	session, err := host.Accept(hello)
	if err != nil {
		t.Fatal(err)
	}
	proxyServer := session.(*proxyMCPSession).server
	defer proxyServer.Close()
	cli := hostedCLI{hello: hello, host: host, ctx: context.Background(), stdout: io.Discard, stderr: io.Discard, env: mcp.EnvFromMap(hello.Env)}
	cliServer := cli.server(hello.Cwd)
	defer cliServer.Close()
	call := func(t *testing.T, server *mcp.Server, name string, args map[string]any) string {
		t.Helper()
		args["session_key"] = key
		resp, err := cli.mcpLine(server, "tools/call", map[string]any{"name": name, "arguments": args})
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
			t.Fatalf("%s: %s", name, resp.Result)
		}
		return strings.TrimSpace(result.Content[0].Text)
	}
	for _, tc := range []struct {
		name            string
		generate, write *mcp.Server
	}{
		{"proxy-to-cli", proxyServer, cliServer},
		{"cli-to-proxy", cliServer, proxyServer},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := call(t, tc.generate, "path.generate", map[string]any{"kind": "report", "stems": []any{tc.name}})
			content := tc.name + "\n"
			call(t, tc.write, "path.write", map[string]any{"path": path, "content": content})
			if got, err := os.ReadFile(path); err != nil || string(got) != content {
				t.Fatalf("written artifact = %q, %v", got, err)
			}
			// Store keys use native separators on Windows; tool paths use slashes.
			_, err := d.Meta().ConsumeGeneratedPath(context.Background(), wsmeta.GeneratedPathKey{SessionKey: key, Path: filepath.FromSlash(path)})
			if !errors.Is(err, wsmeta.ErrGeneratedPathConsumed) {
				t.Fatalf("daemon token state = %v, want consumed", err)
			}
		})
	}
}
