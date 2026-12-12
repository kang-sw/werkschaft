//go:build browser

package wsdashboard

import (
	"os/exec"
	"testing"
)

// TestCompanionDirectionalGazeContracts exercises the live VRM renderer with
// real THREE and shipped phone/laptop clips, including post-clip gaze,
// convergence attenuation, smooth transitions and camera/prop world targets.
func TestCompanionDirectionalGazeContracts(t *testing.T) {
	// This bounded fake-DOM fixture uses no browser or build and also runs in
	// short mode; runNodeTestSuite intentionally skips every suite in that mode.
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	out, err := exec.Command(node, "--test", "testdata/companion-directional-gaze.test.cjs").CombinedOutput()
	if err != nil {
		t.Fatalf("directional gaze contracts: %v\n%s", err, out)
	}
	t.Log(string(out))
}
