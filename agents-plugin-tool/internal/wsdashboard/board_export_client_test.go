//go:build browser

package wsdashboard

import "testing"

func TestBoardExportHandoffContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/board-export-handoff.test.cjs")
}
