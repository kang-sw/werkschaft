//go:build browser

package wsdashboard

import "testing"

// TestCompanionHeadAnchorContracts covers the per-frame head-crown anchor:
// load-time crown from head-weighted vertices (with fallback), rig
// getHeadAnchor projection in docked/overlay modes, and alert/quip placement
// with device-pixel snapping and dirty-checked writes.
func TestCompanionHeadAnchorContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/companion-head-anchor.test.cjs")
}
