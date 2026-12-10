//go:build browser

package wsdashboard

import "testing"

func TestBoardScrollUpdateBoundaryContracts(t *testing.T) {
	runNodeTestSuite(t, "testdata/board-scroll-update-boundary.test.cjs")
}
