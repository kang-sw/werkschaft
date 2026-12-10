//go:build browser

package wsdashboard

import (
	"os/exec"
	"testing"
)

func TestRemoteChatShortcut(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; run node --test testdata/remote-chat-shortcut.test.cjs locally")
	}
	out, err := exec.Command(node, "--test", "testdata/remote-chat-shortcut.test.cjs").CombinedOutput()
	if err != nil {
		t.Fatalf("remote chat shortcut: %v\n%s", err, out)
	}
	t.Log(string(out))
}
