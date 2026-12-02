package wsdashboard

import "testing"

// TestCompanionSoulMeterNodeSuite runs the classic persona launch-sheet byte
// meter unit and DOM tests in CI via runNodeTestSuite.
func TestCompanionSoulMeterNodeSuite(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "frontend-companion-soul-meter.test.js")
}

// TestCompanionVrmTexturesNodeSuite runs the VRM >1024px texture downscale
// contracts (canvas fallback, alpha bleed, thumbnail preservation) in CI.
func TestCompanionVrmTexturesNodeSuite(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "frontend-companion-vrm-textures.test.js")
}
