//go:build browser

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
