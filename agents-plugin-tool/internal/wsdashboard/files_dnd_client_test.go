//go:build browser

package wsdashboard

import (
	"os/exec"
	"testing"
)

// TestFilesDndClient runs the explorer's drag-and-drop and file clipboard
// client tests (frontend-files-dnd.test.js) under node.
func TestFilesDndClient(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; run node --test frontend-files-dnd.test.js locally")
	}
	out, err := exec.Command(node, "--test", "frontend-files-dnd.test.js").CombinedOutput()
	if err != nil {
		t.Fatalf("files dnd client: %v\n%s", err, out)
	}
	t.Log(string(out))
}

// TestFrontendFilesWriteContracts runs the explorer's write client tests
// (frontend-files-write.test.js: cut, paste, drag-move, drop-in) under node.
func TestFrontendFilesWriteContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "frontend-files-write.test.js")
}
