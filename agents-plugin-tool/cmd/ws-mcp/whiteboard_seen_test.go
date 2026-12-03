package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

type whiteboardEpoch struct{ count int }

func (e *whiteboardEpoch) CompactionCount(string) (int, bool) { return e.count, true }

func TestWhiteboardStaleAsksDaemonShared(t *testing.T) {
	hello := cliHello(t)
	for _, name := range []string{"WS_CACHE_HOME", "WS_CONFIG_HOME", "WS_MCP_PROJECT_ROOT", "WS_RSRC_ROOT", "WS_MCP_NO_DASHBOARD", "WS_MCP_CONFIG_MANIFESTS"} {
		t.Setenv(name, hello.Env[name])
	}
	boards := mcp.NewWhiteboardStores(filepath.Join(hello.Env["WS_CACHE_HOME"], "dashboard"), io.Discard)
	t.Cleanup(func() {
		if err := boards.Close(); err != nil {
			t.Error(err)
		}
	})
	epoch := &whiteboardEpoch{}
	host := &proxyHost{logw: io.Discard, boards: boards, whiteboardSeen: mcp.NewWhiteboardSeen(epoch)}
	hello.Mode = wsdashboard.ProxyModeMCP
	session, err := host.Accept(hello)
	if err != nil {
		t.Fatal(err)
	}
	server := session.(*proxyMCPSession).server
	defer server.Close()
	client, pipe := net.Pipe()
	done := make(chan struct{})
	go func() { defer close(done); defer pipe.Close(); _ = server.ServeStdio(context.Background(), pipe, pipe) }()
	defer func() { _ = client.Close(); <-done }()
	conn := &hostedConn{t: t, conn: client, r: bufio.NewReader(client)}
	key := conn.login(hello.Cwd)
	seed := `<wb:topic name="t"><wb:add class="technical"><wb:title>First ask</wb:title></wb:add></wb:topic>`
	text := toolText(t, conn.tool("whiteboard.update", map[string]any{"session_key": key, "commands": seed}))
	if !strings.Contains(text, "ids: (01)") {
		t.Fatal(text)
	}
	panel := `<wb:topic name="t"><wb:panel recap="progress">progress</wb:panel></wb:topic>`
	cliUpdate := func() string {
		var stdout, stderr strings.Builder
		cli := &hostedCLI{hello: hello, host: host, ctx: context.Background(), env: mcp.EnvFromMap(hello.Env), stdout: &stdout, stderr: &stderr}
		args, _ := json.Marshal(map[string]any{"session_key": key, "commands": panel})
		if code := cli.mcpCommand("call", []string{"whiteboard.update", string(args)}); code != 0 {
			t.Fatalf("code=%d stderr=%s", code, &stderr)
		}
		return stdout.String()
	}
	if text = cliUpdate(); !strings.Contains(text, "(01) —") {
		t.Fatalf("CLI lost proxy add visibility: %s", text)
	}
	epoch.count = 1
	if text = cliUpdate(); !strings.Contains(text, `(01) "First ask"`) {
		t.Fatalf("CLI lost compaction epoch: %s", text)
	}
	text = toolText(t, conn.tool("whiteboard.update", map[string]any{"session_key": key, "commands": panel}))
	if !strings.Contains(text, "(01) —") || strings.Contains(text, `(01) "First ask"`) {
		t.Fatalf("proxy lost CLI reminder visibility: %s", text)
	}
}
