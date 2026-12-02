package mcp

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
)

func TestExploreMailboxOptOutAcrossSpawnPaths(t *testing.T) {
	for _, mode := range []string{"inline", "batch", "render", "read-only", "any_mail"} {
		t.Run(mode, func(t *testing.T) {
			f := newDynamicRouterSpawnFixture(t, func(opts *wsagent.Options) { opts.Keys = NewAgentKeyStore() })
			useResourceFixture(t, shippedRsrcRootForTest())
			var address string
			switch mode {
			case "inline":
				raw := callToolWithKey(t, f.server, 1, f.key, spawnPlaybookTool, map[string]any{"playbook": "explore", "prompt": "Investigate", "format": "json"})
				var res wsagent.AgentSpawnResult
				if err := json.Unmarshal([]byte(raw), &res); err != nil {
					t.Fatalf("spawn: %s (%v)", raw, err)
				}
				address = res.Address
			case "batch", "any_mail":
				item := map[string]any{"playbook": "explore", "prompt": "Investigate"}
				if mode == "any_mail" {
					item = batchObject("Interactive question")
				}
				args := map[string]any{"agents": []any{item}, "collect": true}
				if mode == "any_mail" {
					args["mode"] = "any_mail"
				}
				res := batchToolResult(t, f.server, f.key, args)
				if len(res.Results) != 1 || !res.Results[0].OK {
					t.Fatalf("batch: %+v", res)
				}
				address = res.Results[0].Address
			default:
				args := map[string]any{"tier": "small", "authority": "read-only", "prompt": "Investigate", "format": "json"}
				if mode == "render" {
					rendered := callToolWithKey(t, f.server, 2, f.key, "playbook.render", map[string]any{"name": "explore"})
					path, _, _ := strings.Cut(rendered, "\n")
					args["system_prompt_path"] = path
				}
				raw := callToolWithKey(t, f.server, 3, f.key, "agent.spawn", args)
				var res wsagent.AgentSpawnResult
				if err := json.Unmarshal([]byte(raw), &res); err != nil {
					t.Fatalf("spawn: %s (%v)", raw, err)
				}
				address = res.Address
			}
			if address == "" {
				t.Fatal("no child spawned")
			}
			spec, _ := f.claudeWork.waitStart(t, 0)
			rec, ok := f.runner.RecordByReplyID(strings.TrimPrefix(address, "id:"))
			if !ok {
				t.Fatal("child record missing")
			}
			disabled := mode == "inline" || mode == "batch" || mode == "render"
			allowed := strings.Split(spec.WSMCP.Env[wsagent.EnvAllowedTools], ",")
			for _, tool := range allowed {
				if disabled && strings.HasPrefix(tool, "mailbox.") {
					t.Errorf("WS_MCP_ALLOWED_TOOLS contains %s", tool)
				}
			}
			if !disabled && !strings.Contains(spec.WSMCP.Env[wsagent.EnvAllowedTools], "mailbox.send") {
				t.Fatal("interactive mailbox.send lost")
			}
			body, err := os.ReadFile(spec.Instructions)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(body), "mailbox.send") == disabled {
				t.Fatalf("mailbox instructions: %s", body)
			}
			worker := NewServerWithOptions(ServerOptions{Root: f.root, Env: append(os.Environ(), EnvFromMap(spec.WSMCP.Env)...)})
			t.Cleanup(worker.Close)
			listed := false
			for _, tool := range worker.filteredTools() {
				name := tool["name"].(string)
				if disabled && strings.HasPrefix(name, "mailbox.") {
					t.Errorf("tools/list contains %s", name)
				}
				if name == "mailbox.send" {
					listed = true
				}
			}
			if listed == disabled {
				t.Fatalf("mailbox.send listed=%v, disabled=%v", listed, disabled)
			}
			if disabled {
				raw := callToolOnce(t, worker, 4, "mailbox.send", map[string]any{"session_key": rec.WSKey, "to": "id:parent", "content": "forbidden"})
				var res response
				if err := json.Unmarshal([]byte(raw), &res); err != nil || res.Error == nil || res.Error.Code != -32601 || !strings.Contains(res.Error.Message, "tool not available") {
					t.Fatalf("mailbox.send refusal: %s (%v)", raw, err)
				}
			}
		})
	}
}
