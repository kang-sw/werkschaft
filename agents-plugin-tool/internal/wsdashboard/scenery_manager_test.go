//go:build browser

package wsdashboard

import (
	"os/exec"
	"testing"
)

func TestGalleryLaunchSceneryManager(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; run testdata/scenery-manager.test.cjs locally")
	}
	out, err := exec.Command(node, "--test", "testdata/scenery-manager.test.cjs", "testdata/scenery-manager-pack.test.cjs").CombinedOutput()
	if err != nil {
		t.Fatalf("scenery manager contracts: %v\n%s", err, out)
	}
}
