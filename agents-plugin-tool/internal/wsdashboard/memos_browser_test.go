//go:build browser

package wsdashboard

import (
	"os/exec"
	"testing"
)

func TestMemoScript(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; run testdata/memo_test.cjs locally")
	}
	// Run by path, not on stdin: the harness requires siblings relative to itself.
	out, err := exec.Command(node, "testdata/memo_test.cjs").CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("memo panel: %v", err)
	}
}
