//go:build browser

package wsdashboard

import "testing"

// TestCompanionPhoneTypingIKContracts runs the node contracts for the
// closed-loop phone-typing right-arm IK (vrmIk.createPhoneTapArm): positive
// screen clearance, zero-alloc solver parity, finite blends at w = 0 / 0.5 / 1,
// VRM 0.x / 1.0 parity, and flip-free desk <-> phone transitions.
func TestCompanionPhoneTypingIKContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/companion-phone-typing-ik.test.cjs")
}
