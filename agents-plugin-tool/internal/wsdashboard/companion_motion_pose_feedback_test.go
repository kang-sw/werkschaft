//go:build browser

package wsdashboard

import "testing"

// TestCompanionMotionPoseFeedbackContracts runs the node contracts for the
// companion motion/pose feedback: inactive-session phone browsing (relay and
// rail signals, scroll flicks, yawns, exits to higher beats), open-eyed
// thinking, and the seated rail-alert peek with the zero-alloc desk arm lock
// (VRM 0.x / 1.0 parity, pinned hands, mounted-rig integration).
func TestCompanionMotionPoseFeedbackContracts(t *testing.T) {
	runNodeTestSuite(t, "testdata/companion-motion-pose-feedback.test.cjs")
}
