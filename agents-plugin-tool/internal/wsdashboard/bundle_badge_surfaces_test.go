//go:build browser

package wsdashboard

import "testing"

// TestBundleBadgeSurfaces runs the HUD node/tooltip and live composer custom
// tier bundle badge contracts against the shared frontend/src/bundle-badge.ts
// module.
func TestBundleBadgeSurfaces(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/bundle-badge-surfaces.test.cjs")
}
