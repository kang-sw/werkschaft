//go:build browser

package wsdashboard

import (
	"os/exec"
	"testing"
)

func TestWsInputComponent(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; run node --test testdata/ws-input.test.cjs locally")
	}
	out, err := exec.Command(node, "--test", "testdata/ws-input.test.cjs").CombinedOutput()
	if err != nil {
		t.Fatalf("ws-input.test.cjs failed:\n%s", string(out))
	}
}
