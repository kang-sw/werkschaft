package wsdashboard

import "testing"

// TestCompanionRelayOverlayNodeSuite runs the relay pointer and focus contracts:
// companion overlay pointers never clear right-column hover, and a leave from
// inside the companion frame probes the parent viewport through the frame rect.
func TestCompanionRelayOverlayNodeSuite(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "frontend-companion-relay-overlay.test.js")
}

// TestCompanionPhoneParityNodeSuite runs the phone pose parity contracts for the
// phone-grip and phone_check clips and the procedural phone targets on VRM 0.x
// and 1.0 skeletons. Its engine checks run when the clip-v2 bundle is built, and
// fail rather than skip when WS_REQUIRE_FRONTEND_BUILD=1 and the bundle is absent.
func TestCompanionPhoneParityNodeSuite(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/companion-phone-parity.test.cjs")
}
