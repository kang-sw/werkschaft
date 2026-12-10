//go:build browser

package wsdashboard

import (
	"os/exec"
	"testing"
)

func TestCloseRequestComposerLifecycle(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	out, err := exec.Command(node, "testdata/close-request.test.cjs").CombinedOutput()
	if err != nil {
		t.Fatalf("close request fixture: %v\n%s", err, out)
	}
	t.Log(string(out))
}
