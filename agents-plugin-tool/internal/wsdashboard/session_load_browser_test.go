//go:build browser

package wsdashboard

import (
	"os/exec"
	"testing"
)

func TestFreshSessionLoadClient(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; run node --test testdata/session-load.test.cjs locally")
	}
	out, err := exec.Command(node, "--test", "testdata/session-load.test.cjs").CombinedOutput()
	if err != nil {
		t.Fatalf("fresh session load: %v\n%s", err, out)
	}
	t.Log(string(out))
}

// TestSessionViewBoardAnchorClient pins the session-switch save of the board
// anchor: one forced layout, no read inside a content-visibility-skipped part.
func TestSessionViewBoardAnchorClient(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; run node --test testdata/session-view-anchors.test.cjs locally")
	}
	out, err := exec.Command(node, "--test", "testdata/session-view-anchors.test.cjs").CombinedOutput()
	if err != nil {
		t.Fatalf("session view board anchor: %v\n%s", err, out)
	}
}
