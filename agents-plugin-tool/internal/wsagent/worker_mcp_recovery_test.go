package wsagent

import (
	"strings"
	"testing"
)

func workerMCPInit(status string) string {
	return jsonLine(map[string]any{"type": "system", "subtype": "init", "session_id": "claude-s1", "permissionMode": "dontAsk", "mcp_servers": []map[string]any{{"name": "ws", "status": status}}})
}

func workerMCPFailure(h *leadHarness, holder string) {
	h.holders.out(holder,
		`{"type":"assistant","uuid":"mcp-failure","message":{"id":"mcp-msg","content":[{"type":"tool_use","id":"mcp-call","name":"mcp__ws__exec_shell","input":{}}]}}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"mcp-call","is_error":true,"content":"Connection closed"}]}}`)
}

func TestWorkerMCPRecovery(t *testing.T) {
	for _, recover := range []bool{true, false} {
		name := "restart"
		if recover {
			name = "in stream"
		}
		t.Run(name, func(t *testing.T) {
			h, _ := workerRecoveryHarness(t, BackendClaude)
			id, holder := spawnHeldRecoveryWorker(t, h, BackendClaude, "workdir-write")
			h.holders.out(holder, workerMCPInit(MCPConnected))
			status := `{"mcpServers":[{"name":"ws","status":"failed"}]}`
			h.holders.setControl("mcp_status", "", status)
			h.holders.setControl("mcp_reconnect", "refused", "")
			if recover {
				// A successful reconnect is confirmed by the next status request.
				h.holders.setControl("mcp_reconnect", "", "")
				h.holders.setControl("mcp_status", "", `{"mcpServers":[{"name":"ws","status":"connected"}]}`)
				// Explicit failed init selects the reconnect without a status probe.
				h.holders.out(holder, workerMCPInit(MCPFailed))
			} else {
				workerMCPFailure(h, holder)
			}
			c := h.runner.conv(id)
			eventually(t, "MCP check completed", func() bool {
				ready := false
				c.do(func() { ready = !c.mcpChecking && (recover && c.mcpSeen["ws"] || !recover && len(c.mcpBroken) > 0) })
				return ready && strings.Contains(strings.Join(h.controlSubtypes(holder), ","), "mcp_reconnect")
			})
			if h.holders.opCount("stop") != 0 {
				t.Fatal("worker restarted during its turn")
			}
			completeRecoveryWorker(t, h, BackendClaude, holder)
			if recover {
				h.idle(id)
				h.quiesce(id)
				if h.holders.opCount("stop") != 0 {
					t.Fatal("successful reconnect restarted")
				}
				return
			}
			eventually(t, "worker restarted", func() bool { return h.holders.opCount("launch") == 2 && h.holder(id) != holder })
			second := h.holder(id)
			h.send(id, "continue")
			h.holders.out(second, stateLine(HarnessRunning), workerMCPInit(MCPFailed))
			eventually(t, "second failure settled", func() bool {
				ready := false
				c.do(func() { ready = len(c.mcpBroken) > 0 && !c.mcpChecking })
				return ready
			})
			completeRecoveryWorker(t, h, BackendClaude, second)
			h.idle(id)
			h.quiesce(id)
			if h.holders.opCount("launch") != 2 {
				t.Fatal("worker entered restart loop")
			}
			if len(h.state(id).MCPBroken) != 0 {
				t.Fatal("worker exposed MCP failure")
			}
		})
	}
}

func TestWorkerMCPQuietReplay(t *testing.T) {
	h, _ := workerRecoveryHarness(t, BackendClaude)
	id, holder := spawnHeldRecoveryWorker(t, h, BackendClaude, "workdir-write")
	c := h.runner.conv(id)
	c.do(func() {
		c.mcpReported([]MCPServer{{Name: "ws", Status: MCPFailed}}, true)
		c.handle(Event{MCPCheck: true, Replay: true})
	})
	h.quiesce(id)
	for _, s := range h.controlSubtypes(holder) {
		if s == "mcp_status" || s == "mcp_reconnect" {
			t.Fatalf("replay sent %s", s)
		}
	}
}

// TestWorkerMCPToolTableRecovery distinguishes an evicted tool table from a
// business error returned by an otherwise healthy MCP server.
func TestWorkerMCPToolTableRecovery(t *testing.T) {
	for _, tc := range []struct {
		name, status, message, reconnectError string
		wantReconnect, wantBroken             bool
	}{
		{"connected missing tool", MCPConnected, "No such tool available: mcp__ws__exec_shell", "", true, false},
		{"vanished missing tool", "", "No such tool available: mcp__ws__exec_shell", "server gone", true, true},
		{"connected business error", MCPConnected, "invalid command argument", "", false, false},
		{"disconnected", "disconnected", "Connection closed", "refused", true, true},
		{"needs auth", "needs-auth", "Connection closed", "refused", true, true},
		{"vanished transport", "", "Connection closed", "refused", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := workerRecoveryHarness(t, BackendClaude)
			id, holder := spawnHeldRecoveryWorker(t, h, BackendClaude, "workdir-write")
			h.holders.out(holder, workerMCPInit(MCPConnected))
			status := jsonLine(map[string]any{"mcpServers": []MCPServer{{Name: "ws", Status: tc.status}}})
			if tc.status == "" {
				status = `{"mcpServers":[]}`
			}
			h.holders.setControl("mcp_status", "", status)
			h.holders.setControl("mcp_reconnect", tc.reconnectError, "")
			failure := func(uuid string) {
				h.holders.out(holder, jsonLine(map[string]any{"type": "assistant", "uuid": uuid, "message": map[string]any{"id": uuid, "content": []map[string]any{{"type": "tool_use", "id": uuid, "name": "mcp__ws__exec_shell", "input": map[string]any{}}}}}),
					jsonLine(map[string]any{"type": "user", "message": map[string]any{"content": []map[string]any{{"type": "tool_result", "tool_use_id": uuid, "is_error": true, "content": tc.message}}}}))
			}
			c := h.runner.conv(id)
			failure("first")
			eventually(t, "tool failure check completed", func() bool {
				done := false
				c.do(func() { done = !c.mcpChecking })
				return done && len(h.controlSubtypes(holder)) > 0
			})
			countReconnect := func() int {
				n := 0
				for _, sub := range h.controlSubtypes(holder) {
					if sub == "mcp_reconnect" {
						n++
					}
				}
				return n
			}
			if got := countReconnect() > 0; got != tc.wantReconnect {
				t.Fatalf("reconnect=%v controls=%v", got, h.controls(holder))
			}
			for _, control := range h.controls(holder) {
				req := control.(map[string]any)
				if req["subtype"] == "mcp_reconnect" && req["serverName"] != "ws" {
					t.Fatalf("wrong server: %v", req)
				}
			}
			broken := func() bool {
				got := false
				c.do(func() { got = len(c.mcpBroken) > 0 })
				return got
			}
			if broken() != tc.wantBroken {
				t.Fatalf("broken=%v", broken())
			}
			if tc.name == "connected missing tool" {
				failure("second")
				eventually(t, "repeated missing tool requires restart", broken)
				if countReconnect() != 1 {
					t.Fatalf("repeated refresh reconnected again: %v", h.controls(holder))
				}
			}
			if broken() {
				if h.holders.opCount("stop") != 0 {
					t.Fatal("restart before idle")
				}
				completeRecoveryWorker(t, h, BackendClaude, holder)
				eventually(t, "idle restart", func() bool { return h.holders.opCount("launch") == 2 })
				second := h.holder(id)
				h.holders.setControl("mcp_reconnect", "replacement still unavailable", "")
				h.send(id, "continue")
				if tc.name == "connected missing tool" {
					holder = second
					h.holders.setControl("mcp_reconnect", "", "")
					h.holders.out(second, stateLine(HarnessRunning), workerMCPInit(MCPConnected))
					failure("replacement-first")
					eventually(t, "replacement reconnect complete", func() bool {
						done := false
						c.do(func() { done = c.mcpReconnectAttempted["ws"] && !c.mcpChecking })
						return done
					})
					failure("replacement-second")
				} else {
					h.holders.out(second, stateLine(HarnessRunning), workerMCPInit(MCPFailed))
				}
				eventually(t, "replacement check complete", func() bool {
					done := false
					c.do(func() { done = !c.mcpChecking && len(c.mcpBroken) > 0 })
					return done
				})
				completeRecoveryWorker(t, h, BackendClaude, second)
				h.idle(id)
				h.quiesce(id)
				if h.holders.opCount("launch") != 2 {
					t.Fatal("restart loop")
				}
				if tc.name == "connected missing tool" {
					// A real successful tool result releases the tool-table bound.
					h.send(id, "tools restored")
					h.holders.out(second, stateLine(HarnessRunning),
						`{"type":"assistant","uuid":"success","message":{"id":"success","content":[{"type":"tool_use","id":"success","name":"mcp__ws__exec_shell","input":{}}]}}`,
						`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"success","content":"ok"}]}}`)
					eventually(t, "successful tool releases restart bound", func() bool {
						released := false
						c.do(func() { released = !c.mcpToolRestarted["ws"] && !c.mcpToolBroken["ws"] && len(c.mcpBroken) == 0 })
						return released
					})
					failure("after-success")
					eventually(t, "tools can request recovery again", func() bool {
						due := false
						c.do(func() { due = c.mcpRestartDue() })
						return due
					})
				}
			}
		})
	}
}
