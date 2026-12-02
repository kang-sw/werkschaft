package mcp

import (
	"strings"
	"testing"
)

// A pinned ws launcher keeps its runnable CLI command when the daemon serves
// the retained wsflow resources. Package consolidation must not replace it
// with the fallback placeholder or the new standalone shim name.
func TestLegacyLauncherRendersMailboxCLIFromRetainedPackage(t *testing.T) {
	setupMailboxTestEnv(t)
	root := t.TempDir()
	initGit(t, root)
	t.Setenv(envNamespace, "ws")
	t.Setenv(envCLIName, "ws-cli")
	t.Setenv(envNoAgent, "")
	t.Setenv(envMailbox, "")
	t.Setenv(envMailboxAuto, "")
	s := NewServer(root, "test")
	key := mailboxLogin(t, s, 1, root)
	body := callToolWithKey(t, s, 2, key, "playbook.read", map[string]any{"name": "lead-use-mailbox"})
	if want := "ws-cli mailbox wait --session-key " + key; !strings.Contains(body, want) {
		t.Fatalf("legacy launcher command %q missing from retained playbook: %s", want, body)
	}
	if strings.Contains(body, "python3 <plugin>/bin/ws-mcp-launcher.py mailbox wait") {
		t.Fatalf("retained playbook replaced the pinned launcher command: %s", body)
	}
	if !s.toolAllowed("exec.spawn") || !s.toolAllowed("agent.spawn") {
		t.Fatal("canonical resources changed the legacy caller's agent-enabled profile")
	}
}
