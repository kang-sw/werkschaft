package main

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wscodeindex"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

func codeIndexServes(t *testing.T, m *wscodeindex.Manager) bool {
	t.Helper()
	_, err := m.Search(context.Background(), wscodeindex.Options{Disabled: true}, wscodeindex.Query{Pattern: "x"})
	if err != nil && !errors.Is(err, wscodeindex.ErrClosed) {
		t.Fatalf("disabled search: %v", err)
	}
	return err == nil
}

// The daemon's one manager reaches both hosted server kinds (a proxy MCP
// session and a hosted CLI call); neither server's Close closes it, and
// the daemon's close func is idempotent.
func TestCodeIndexDaemonManagerSharedByProxyAndHostedCLI(t *testing.T) {
	hello := cliHello(t)
	t.Setenv("WS_CACHE_HOME", hello.Env["WS_CACHE_HOME"])
	t.Setenv("WS_CONFIG_HOME", hello.Env["WS_CONFIG_HOME"])
	m, closeManager := newDaemonCodeIndex(io.Discard)
	t.Cleanup(closeManager)
	host := &proxyHost{logw: io.Discard, codeIndex: m}
	if got := host.mcpOptions(hello).CodeIndex; got != m {
		t.Fatal("proxy mcpOptions did not carry the daemon code index")
	}
	cli := hostedCLI{hello: hello, host: host, ctx: context.Background(), stdout: io.Discard, stderr: io.Discard, env: mcp.EnvFromMap(hello.Env)}
	if got := cli.serverOptions(hello.Cwd).CodeIndex; got != m {
		t.Fatal("hosted CLI serverOptions did not carry the daemon code index")
	}

	hello.Mode = wsdashboard.ProxyModeMCP
	session, err := host.Accept(hello)
	if err != nil {
		t.Fatal(err)
	}
	server := session.(*proxyMCPSession).server
	cliServer := cli.server(hello.Cwd)
	server.Close()
	cliServer.Close()
	if !codeIndexServes(t, m) {
		t.Fatal("a hosted server's Close closed the daemon code index")
	}
	closeManager()
	closeManager()
	if codeIndexServes(t, m) {
		t.Fatal("the daemon close func left the code index serving")
	}
}
