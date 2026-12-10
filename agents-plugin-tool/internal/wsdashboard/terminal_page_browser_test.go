//go:build browser

package wsdashboard

import (
	"os/exec"
	"testing"
)

// Run the VM contracts in the normal focused terminal test suite as well.
func TestTerminalLifecycleNode(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	out, err := exec.Command(node, "--test", "testdata/terminal-lifecycle.test.cjs").CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("terminal lifecycle contracts: %v", err)
	}
}
