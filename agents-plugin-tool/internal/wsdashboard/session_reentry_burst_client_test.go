//go:build browser

package wsdashboard

import "testing"

func TestSessionReentryBurstClientContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/session-reentry-burst.test.cjs")
}
