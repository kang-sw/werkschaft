package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
)

// Report generation belongs to the dashboard's user-confirmed HTTP route.
func TestInsightsAbsentFromToolsListAndRuntimeInventory(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	server := mcp.NewServer(t.TempDir(), "test", "test")
	defer server.Close()
	var out bytes.Buffer
	request := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}` + "\n"
	if err := server.ServeStdio(context.Background(), strings.NewReader(request), &out); err != nil {
		t.Fatal(err)
	}
	var response struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
		Error json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(out.Bytes(), &response); err != nil {
		t.Fatalf("%v: %s", err, out.String())
	}
	if len(response.Error) > 0 || len(response.Result.Tools) == 0 {
		t.Fatalf("tools/list: %s", out.String())
	}
	for _, tool := range response.Result.Tools {
		if strings.Contains(strings.ToLower(tool.Name), "insights") {
			t.Fatalf("insights MCP entry: %s", tool.Name)
		}
	}
	for _, mode := range [][]string{nil, {"WS_NO_AGENT=1"}} {
		for _, name := range mcp.LeadToolNamesFromEnv(mode, version) {
			if strings.Contains(strings.ToLower(name), "insights") {
				t.Fatalf("insights inventory entry: %s", name)
			}
		}
	}
}
