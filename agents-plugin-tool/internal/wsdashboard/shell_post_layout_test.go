//go:build browser

package wsdashboard

import (
	"os/exec"
	"testing"
)

func TestShellPostLayout(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; run testdata/shell-post-layout.test.cjs locally")
	}
	out, err := exec.Command(node, "testdata/shell-post-layout.test.cjs").CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("shell post layout: %v", err)
	}
}

func TestTrackerDrawerOverlay(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; run testdata/tkdrawer-overlay.test.cjs locally")
	}
	out, err := exec.Command(node, "--test", "testdata/tkdrawer-overlay.test.cjs").CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("tracker drawer overlay: %v", err)
	}
}
