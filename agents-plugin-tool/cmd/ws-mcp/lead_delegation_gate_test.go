package main

import (
	"context"
	"io"
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

func TestLeadDelegationGateDaemonSharedWiring(t *testing.T) {
	hello := cliHello(t)
	gate := mcp.NewLeadDelegationGate(&whiteboardEpoch{})
	host := &proxyHost{logw: io.Discard, leadDelegationGate: gate}
	for range 2 {
		opts := host.mcpOptions(hello)
		if opts.LeadDelegationGate != gate {
			t.Fatal("proxy options lost daemon gate")
		}
		hello.Mode = wsdashboard.ProxyModeMCP
		session, err := host.Accept(hello)
		if err != nil {
			t.Fatal(err)
		}
		server := session.(*proxyMCPSession).server
		t.Cleanup(server.Close)
		assertSharedLeadGate(t, server, gate)
	}
	cli := &hostedCLI{hello: hello, host: host, ctx: context.Background(), env: mcp.EnvFromMap(hello.Env), stderr: io.Discard}
	server := cli.server(hello.Cwd)
	t.Cleanup(server.Close)
	assertSharedLeadGate(t, server, gate)
}

// Inspect the private pointer without adding a production accessor solely for
// the wiring test. Behavioral once-per-window coverage lives in internal/mcp.
func assertSharedLeadGate(t *testing.T, server *mcp.Server, gate *mcp.LeadDelegationGate) {
	t.Helper()
	got := reflect.ValueOf(server).Elem().FieldByName("leadDelegationGate").Pointer()
	if got != reflect.ValueOf(gate).Pointer() {
		t.Fatal("server did not retain daemon gate")
	}
}
