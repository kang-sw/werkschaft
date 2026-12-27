package wsagent

import (
	"strings"
	"sync"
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
			h, got := workerRecoveryHarness(t, BackendClaude)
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
			second := waitForWSContinuation(t, h, id, holder)
			h.holders.out(second, stateLine(HarnessRunning), workerMCPInit(MCPFailed))
			eventually(t, "second failure settled", func() bool {
				ready := false
				c.do(func() { ready = len(c.mcpBroken) > 0 && !c.mcpChecking })
				return ready
			})
			completeRecoveryWorker(t, h, BackendClaude, second)
			h.idle(id)
			h.quiesce(id)
			if h.holders.opCount("launch") != 2 || len(h.userInputs(second)) != 1 {
				t.Fatal("worker entered restart loop")
			}
			if mails := got.list(); len(mails) != 1 || !strings.Contains(mails[0].env.Content, wsToolLossWarningHeader) {
				t.Fatalf("parent mail = %+v, want one with the warning", mails)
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
				return workerMCPCheckCompleted(c, c.do, h, holder)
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
				second := waitForWSContinuation(t, h, id, holder)
				h.holders.setControl("mcp_reconnect", "replacement still unavailable", "")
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
				if n := len(h.userInputs(second)); n != 1 {
					t.Fatalf("automatic continuations = %d, want 1", n)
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

// Read entry evidence and completion in one loop callback. A pre-entry idle
// snapshot combined with later control history can mistake an active probe for
// completion, before it has even requested reconnect. The observe argument
// lets the regression advance recovery exactly after the loop observation.
func workerMCPCheckCompleted(c *conv, observe func(func()) bool, h *leadHarness, holder string) bool {
	done := false
	observe(func() { done = len(h.controlSubtypes(holder)) > 0 && !c.mcpChecking })
	return done
}

func TestWorkerMCPCheckCompletionBarrier(t *testing.T) {
	h, _ := workerRecoveryHarness(t, BackendClaude)
	id, holder := spawnHeldRecoveryWorker(t, h, BackendClaude, "workdir-write")
	c := h.runner.conv(id)
	h.holders.out(holder, workerMCPInit(MCPConnected))
	h.holders.drain()
	c.do(func() {})
	h.holders.setControl("mcp_status", "", `{"mcpServers":[]}`)
	h.holders.setControl("mcp_reconnect", "refused", "")
	entered, gate := make(chan struct{}), make(chan struct{})
	var once, released sync.Once
	release := func() { released.Do(func() { close(gate) }) }
	defer release() // Release before harness cleanup drains the stream.
	h.holders.set(func() {
		h.holders.controlReplyHook = func(subtype string) {
			if subtype == "mcp_status" {
				once.Do(func() { close(entered); <-gate })
			}
		}
	})
	// Advance recovery immediately after the predicate's loop observation.
	// With split reads, that observation sees idle, then the later history
	// read sees the held status request and incorrectly returns complete.
	observe := func(fn func()) bool {
		ran := c.do(fn)
		workerMCPFailure(h, holder)
		wait(t, "status response held", entered)
		return ran
	}
	if workerMCPCheckCompleted(c, observe, h, holder) {
		t.Fatal("completion barrier combined pre-entry idle with active recovery")
	}
	if workerMCPCheckCompleted(c, c.do, h, holder) {
		t.Fatal("completion barrier passed while status response was held")
	}
	if got := h.controlSubtypes(holder); len(got) != 1 || got[0] != "mcp_status" {
		t.Fatalf("held recovery controls=%v", got)
	}
	release()
	eventually(t, "held recovery completed", func() bool { return workerMCPCheckCompleted(c, c.do, h, holder) })
	broken := false
	c.do(func() { broken = len(c.mcpBroken) > 0 })
	if !broken || !strings.Contains(strings.Join(h.controlSubtypes(holder), ","), "mcp_reconnect") {
		t.Fatalf("recovery did not settle: broken=%v controls=%v", broken, h.controls(holder))
	}
}
