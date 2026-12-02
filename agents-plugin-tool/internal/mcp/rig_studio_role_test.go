package mcp

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRigStudioRoleInventoryAndExactRoot(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	cmd := exec.Command("git", "init", root)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %s %v", out, err)
	}
	pack := filepath.Join(root, "nested-pack")
	if err := os.Mkdir(pack, 0700); err != nil {
		t.Fatal(err)
	}
	keys := NewAgentKeyStore()
	key, err := keys.MintCompanionLead(pack, CompanionRoleRigStudio)
	if err != nil {
		t.Fatal(err)
	}
	if err := keys.EnsureCompanionLead(pack, key, CompanionRoleRigStudio); err != nil {
		t.Fatal(err)
	}
	s := NewServer(pack, "test")
	entry, ok := s.lookupSession(key)
	if !ok || entry.root != pack || entry.companionRole != CompanionRoleRigStudio {
		t.Fatalf("incorrect marker/root: %+v", entry)
	}
	for _, name := range []string{"convention.read", "call", "workflow_manual", "agent.spawn", "fs.write", "exec.run", "mailbox.send", "tickets.query", "companion.act", "git.status", "config.get"} {
		refusal := s.companionMarkerAllowsTool(entry, name)
		if (refusal == "") != (name == "convention.read") {
			t.Fatalf("%s: %q", name, refusal)
		}
	}
}

func TestRigStudioDiscoveryHasOnlyConvention(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	s := NewServer(root, "test")
	key := mintCompanionTestKey(t, s, root, CompanionRoleRigStudio)
	entry, _ := s.lookupSession(key)
	names := discoveryToolNames(s.callDiscoveryTools(key, entry, true))
	if len(names) != 1 || !names["convention.read"] {
		t.Fatalf("Studio inventory: %v", names)
	}
}
