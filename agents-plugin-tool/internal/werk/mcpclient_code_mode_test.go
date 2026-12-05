package werk_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/werk"
)

// Bridge the real MCP server's stdio transport to the Werk HTTP client,
// keeping the test independent of a daemon, model provider or external network.
func TestMCPClientCodeModeDefault(t *testing.T) {
	root := t.TempDir()
	if out, err := exec.Command("git", "init", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %s %v", out, err)
	}
	s := mcp.NewServerWithOptions(mcp.ServerOptions{Root: root, Env: []string{
		"WS_CONFIG_HOME=" + t.TempDir(),
		"WS_CACHE_HOME=" + t.TempDir(),
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + t.TempDir(),
		// Include a non-Tier-0 tool so ordinary discovery would fail the list assertion.
		"WS_MCP_ALLOWED_TOOLS=doc,do,git.status",
		"WS_MCP_NO_AGENT=1",
		"WS_MCP_NO_DASHBOARD=1",
	}})
	defer s.Close()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- s.ServeStdio(context.Background(), inR, outW); outW.Close() }()
	defer func() {
		inW.Close()
		outR.Close()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	reader := bufio.NewReader(outR)
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		var req struct {
			ID json.RawMessage `json:"id"`
		}
		if err = json.Unmarshal(raw, &req); err != nil {
			t.Error(err)
			return
		}
		if _, err = inW.Write(append(raw, '\n')); err != nil {
			t.Error(err)
			return
		}
		if len(req.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		line, err := reader.ReadBytes('\n')
		if err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(line)
	}))
	defer srv.Close()
	client := &werk.MCP{URL: srv.URL}
	tools, err := client.ListTools(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, tool := range tools {
		names = append(names, tool.Name)
	}
	if !reflect.DeepEqual(names, []string{"doc", "do"}) {
		t.Fatalf("tools=%v", names)
	}
	for _, call := range []struct{ name, args string }{{"doc", `{}`}, {"do", `{"code":"return 42;"}`}} {
		result, err := client.Call(context.Background(), call.name, json.RawMessage(call.args))
		if err != nil || result.IsError || result.Text == "" {
			t.Fatalf("%s: %+v, %v", call.name, result, err)
		}
		if call.name == "do" && !strings.Contains(result.Text, "42") {
			t.Fatalf("do result: %s", result.Text)
		}
	}
}
