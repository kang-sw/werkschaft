//go:build browser

package wsdashboard

import "testing"

func TestBoardScalarResidencyContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/board-scalar-residency.test.cjs")
}
