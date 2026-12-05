package mcp

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

func TestRigStudioStatePersistenceAndCallUser(t *testing.T) {
	setupMailboxTestEnv(t)
	root := t.TempDir()
	base := NewServer(root, "test")
	key := mintCompanionTestKey(t, base, root, CompanionRoleRigStudio)
	other := mintCompanionTestKey(t, base, root, CompanionRoleRigStudio)
	newConnection := func() *Server {
		s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Harness: wsagent.BackendAgy,
			Conversation: wsmailbox.ReplyID(key),
			Env:          []string{wsagent.EnvHostedSession + "=1", wsagent.EnvHostedSessionKey + "=" + key}})
		t.Cleanup(func() { s.Close() })
		return s
	}
	s := newConnection()
	call := func(name string, args map[string]any) string {
		t.Helper()
		text, failed := rigStudioCallTool(t, s, name, args)
		if failed {
			t.Fatalf("%s: %s", name, text)
		}
		return text
	}
	call("agenda.set", map[string]any{"key": "rig", "value": map[string]any{"clip": "wave"}})
	call("todo.add", map[string]any{"key": "a", "title": "Author wave", "instruction": "Preserve wrist"})
	call("todo.add", map[string]any{"key": "b", "title": "Preview wave"})
	call("todo.check", map[string]any{"key": "a", "status": "done"})
	call("todo.reorder", map[string]any{"span": map[string]any{"from_key": "b", "to_key": "b"}, "position": map[string]any{"before": "a"}})
	for _, name := range []string{"agenda.list", "todo.list", "workflow_state", "session.call_user"} {
		args := map[string]any{"session_key": other}
		if name == "session.call_user" {
			args["message"] = "escape"
		}
		if text, failed := rigStudioCallTool(t, s, name, args); !failed {
			t.Fatalf("%s accepted other key: %s", name, text)
		}
	}
	// A fresh connection must restore the marker, agenda, and todos from their durable store.
	s = newConnection()
	if text := call("workflow_state", map[string]any{}); !strings.Contains(text, "wave") || !strings.Contains(text, "Author wave") {
		t.Fatal(text)
	}
	if text := call("todo.read", map[string]any{"key": "a"}); !strings.Contains(text, "Preserve wrist") {
		t.Fatal(text)
	}
	if text := call("agenda.list", map[string]any{}); !strings.Contains(text, "rig: {clip}") {
		t.Fatal(text)
	}
	if text := call("todo.list", map[string]any{"mode": "full"}); strings.Index(text, "Preview wave") > strings.Index(text, "Author wave") || !strings.Contains(text, "[x]") {
		t.Fatal(text)
	}
	h := &callUserHostStub{result: UserAlertResult{AlertID: "rig-alert", Status: "queued"}}
	s.userAlerts = h
	call("session.call_user", map[string]any{"message": "Review wave"})
	if len(h.requests) != 1 || h.requests[0].ReplyID != wsmailbox.ReplyID(key) {
		t.Fatalf("%+v", h.requests)
	}
	call("todo.erase", map[string]any{"key": "a"})
	call("todo.clear", map[string]any{})
	call("agenda.clear", map[string]any{"all": true})
	s = newConnection()
	if text := call("workflow_state", map[string]any{}); strings.Contains(text, "Author wave") || strings.Contains(text, "Preview wave") || strings.Contains(text, "wave") {
		t.Fatal(text)
	}
}

func TestRigStudioCodeModeTier0Inventory(t *testing.T) {
	setupMailboxTestEnv(t)
	root := t.TempDir()
	base := NewServer(root, "test")
	key := mintCompanionTestKey(t, base, root, CompanionRoleRigStudio)
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Conversation: wsmailbox.ReplyID(key), Env: []string{wsagent.EnvHostedSession + "=1", wsagent.EnvHostedSessionKey + "=" + key}})
	defer s.Close()
	for _, name := range wsagent.RigStudioToolset {
		if !s.isCodeModeTier0Tool(name) {
			t.Fatalf("missing %s", name)
		}
	}
	for _, name := range []string{"do", "doc", "agent.spawn", "exec.shell", "whiteboard.update"} {
		if s.isCodeModeTier0Tool(name) {
			t.Fatalf("unexpected %s", name)
		}
	}
}
