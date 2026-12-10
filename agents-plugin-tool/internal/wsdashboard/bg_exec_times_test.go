//go:build browser

package wsdashboard

import (
	"os/exec"
	"testing"
)

func TestBgExecTimesClient(t *testing.T) {
	if testing.Short() {
		t.Skip("subprocess fixture")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	out, err := exec.Command(node, "--test", "testdata/bg-exec-times.test.cjs").CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("background exec times: %v", err)
	}
}
