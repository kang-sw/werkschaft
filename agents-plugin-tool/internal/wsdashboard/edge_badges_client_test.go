package wsdashboard

import "testing"

func TestEdgeBadgesClientContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/edge-badges.test.cjs")
}
