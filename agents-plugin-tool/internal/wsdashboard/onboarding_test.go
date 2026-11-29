package wsdashboard

import "testing"

// TestHomeOnboardingContracts runs the Home setup wizard's unit suite: the
// view decision, the local-only boot, Step 1 readiness and the sign-in poll,
// Step 2 VRM import, completion persistence, and teardown.
func TestHomeOnboardingContracts(t *testing.T) {
	runNodeTestSuite(t, "testdata/onboarding.test.cjs")
}

// TestHomeOnboardingTourContracts runs the live tour suite: the visible-target
// filter, the shell runner's WsDaemonGuide script and state relay, and the
// framed Step 3 phases.
func TestHomeOnboardingTourContracts(t *testing.T) {
	runNodeTestSuite(t, "testdata/onboarding-tour.test.cjs")
}
