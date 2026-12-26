package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsdostate"
	"github.com/kang-sw/devenv/internal/wsrationale"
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

// TestProxyAndHostedCLIShareRationaleCorpusCache proves the one daemon-owned
// corpus cache reaches both the proxy session server and a hosted-CLI
// server through the same proxyHost, and that closing the CLI sibling does
// not clear or drop it for the surviving proxy server. The cache's counters
// show the reuse, the owner Clear and the store that follows it.
func TestProxyAndHostedCLIShareRationaleCorpusCache(t *testing.T) {
	hello := cliHello(t)
	t.Setenv("WS_CACHE_HOME", hello.Env["WS_CACHE_HOME"])
	t.Setenv("WS_CONFIG_HOME", hello.Env["WS_CONFIG_HOME"])
	hello.Env["WS_AGENT_PERMISSION_LEVEL"] = ""
	root := hello.Cwd
	if err := os.WriteFile(filepath.Join(root, "widget.go"), []byte("package svc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.test", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.test")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("add", "widget.go")
	git("commit", "-m", "seed\n\n## AI Context\n- wired the corpus widget")

	key, err := mcp.NewAgentKeyStore().MintLead(hello.Cwd)
	if err != nil {
		t.Fatal(err)
	}
	corpus := wsrationale.NewCorpusCache(wsrationale.CorpusCacheLimits{})
	t.Cleanup(corpus.Clear)
	counters := func(step string, entries, stores, misses, hits int64) {
		t.Helper()
		got := corpus.Counters()
		if got["entries"] != entries || got["stores"] != stores || got["misses"] != misses || got["hits"] != hits || (got["bytes"] > 0) != (entries > 0) {
			t.Fatalf("%s: counters=%v, want entries=%d stores=%d misses=%d hits=%d", step, got, entries, stores, misses, hits)
		}
	}
	host := &proxyHost{logw: io.Discard, rationaleCorpusCache: corpus}
	if got := host.mcpOptions(hello).RationaleCorpusCache; got != corpus {
		t.Fatal("proxy mcpOptions did not carry the daemon corpus cache")
	}
	hello.Mode = wsdashboard.ProxyModeMCP
	session, err := host.Accept(hello)
	if err != nil {
		t.Fatal(err)
	}
	server := session.(*proxyMCPSession).server
	defer server.Close()
	cli := hostedCLI{hello: hello, host: host, ctx: context.Background(), stdout: io.Discard, stderr: io.Discard, env: mcp.EnvFromMap(hello.Env)}
	call := func(s *mcp.Server) string {
		t.Helper()
		resp, err := cli.mcpLine(s, "tools/call", map[string]any{"name": "rationale.query", "arguments": map[string]any{"session_key": key, "query": "widget"}})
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
			t.Fatalf("rationale.query: %s", resp.Result)
		}
		return result.Content[0].Text
	}
	if text := call(server); !strings.Contains(text, "corpus widget") {
		t.Fatalf("proxy rationale.query missing fixture: %s", text)
	}
	counters("proxy query", 1, 1, 1, 0)
	cliServer := cli.server(hello.Cwd)
	defer cliServer.Close()
	if text := call(cliServer); !strings.Contains(text, "corpus widget") {
		t.Fatalf("hosted CLI rationale.query missing fixture: %s", text)
	}
	counters("hosted CLI query", 1, 1, 1, 1)
	cliServer.Close()
	counters("CLI sibling Close", 1, 1, 1, 1)
	if got := host.mcpOptions(hello).RationaleCorpusCache; got != corpus {
		t.Fatal("hosted CLI sibling Close dropped the daemon corpus cache")
	}
	if text := call(server); !strings.Contains(text, "corpus widget") {
		t.Fatalf("proxy rationale.query after CLI sibling Close missing fixture: %s", text)
	}
	counters("query after sibling Close", 1, 1, 1, 2)
	corpus.Clear()
	counters("owner Clear", 0, 1, 1, 2)
	if text := call(server); !strings.Contains(text, "corpus widget") {
		t.Fatalf("proxy rationale.query after owner Clear missing fixture: %s", text)
	}
	counters("query after owner Clear", 1, 2, 2, 2)
}
