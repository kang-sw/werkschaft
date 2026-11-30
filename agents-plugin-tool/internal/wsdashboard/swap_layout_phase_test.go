package wsdashboard

import (
	"os/exec"
	"testing"
)

func TestSwapLayoutPhaseContracts(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; run testdata/session-swap-layout.test.cjs locally")
	}
	out, err := exec.Command(node, "--test", "testdata/session-swap-layout.test.cjs", "testdata/layout-phase.test.cjs").CombinedOutput()
	if err != nil {
		t.Fatalf("swap layout phase cases failed: %v\n%s", err, out)
	}
}
