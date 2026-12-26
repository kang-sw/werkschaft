package main

import (
	"context"
	"io"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
)

func TestCallTrackerSharedByProxyAndHostedCLI(t *testing.T) {
	hello := cliHello(t)
	t.Setenv("WS_CACHE_HOME", hello.Env["WS_CACHE_HOME"])
	t.Setenv("WS_CONFIG_HOME", hello.Env["WS_CONFIG_HOME"])
	for name, tracker := range map[string]*mcp.CallTracker{"on": mcp.NewCallTracker(), "off": nil} {
		host := &proxyHost{logw: io.Discard, callTracker: tracker}
		if got := host.mcpOptions(hello).CallTracker; got != tracker {
			t.Fatalf("%s: proxy mcpOptions carried %p, want %p", name, got, tracker)
		}
		cli := hostedCLI{hello: hello, host: host, ctx: context.Background(), stdout: io.Discard, stderr: io.Discard, env: mcp.EnvFromMap(hello.Env)}
		if got := cli.serverOptions(hello.Cwd).CallTracker; got != tracker {
			t.Fatalf("%s: hosted CLI serverOptions carried %p, want %p", name, got, tracker)
		}
	}
}
