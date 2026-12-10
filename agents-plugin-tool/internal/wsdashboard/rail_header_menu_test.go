//go:build browser

package wsdashboard

import (
	"os/exec"
	"testing"
)

func TestRailHeaderContextMenu(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	if out, err := exec.Command(node, "--test", "testdata/rail-header-menu.test.cjs").CombinedOutput(); err != nil {
		t.Fatalf("rail header menu: %v\n%s", err, out)
	}
}
