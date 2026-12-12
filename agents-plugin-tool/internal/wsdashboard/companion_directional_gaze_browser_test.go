//go:build browser

package wsdashboard

import "testing"

// TestCompanionDirectionalGazeContracts exercises the live VRM renderer with
// real THREE and shipped phone/laptop clips, including post-clip gaze,
// convergence attenuation, smooth transitions and camera/prop world targets.
func TestCompanionDirectionalGazeContracts(t *testing.T) {
	runNodeTestSuite(t, "testdata/companion-directional-gaze.test.cjs")
}
