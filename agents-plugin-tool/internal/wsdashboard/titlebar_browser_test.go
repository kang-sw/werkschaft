//go:build browser

package wsdashboard

import (
	"os/exec"
	"testing"
)

func TestDesktopTitlebarUpdates(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node unavailable")
	}
	out, err := exec.Command(node, "testdata/titlebar.test.cjs").CombinedOutput()
	if err != nil {
		t.Fatalf("titlebar updates: %v: %s", err, out)
	}
}
