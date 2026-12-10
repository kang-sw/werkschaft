//go:build browser

package wsdashboard

import "testing"

// TestTierRoutingBadgesUI runs the settings badge editor and custom badge
// display contracts against the shared frontend/src/bundle-badge.ts module.
func TestTierRoutingBadgesUI(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/tier-routing-badges-ui.test.cjs")
}
