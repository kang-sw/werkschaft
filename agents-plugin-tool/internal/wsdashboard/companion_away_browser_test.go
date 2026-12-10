//go:build browser

package wsdashboard

import (
	"testing"
)

// TestCompanionAlertAwayNodeSuite runs the rail alert pill, permission
// posture, and browser away-detector Node suite under go test.
func TestCompanionAlertAwayNodeSuite(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/companion-alert-away.test.cjs")
}
