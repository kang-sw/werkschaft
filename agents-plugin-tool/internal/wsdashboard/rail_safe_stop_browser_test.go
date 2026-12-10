//go:build browser

package wsdashboard

import (
	"os/exec"
	"testing"
)

func TestHoldConfirmClient(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; run node --test testdata/hold-confirm.test.cjs locally")
	}
	out, err := exec.Command(node, "--test", "testdata/hold-confirm.test.cjs").CombinedOutput()
	if err != nil {
		t.Fatalf("hold-confirm cases failed: %v\n%s", err, out)
	}
	t.Log(string(out))
}
