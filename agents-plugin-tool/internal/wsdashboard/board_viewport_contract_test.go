package wsdashboard

import "testing"

func TestBoardViewportLifecycleContracts(t *testing.T) {
	runNodeTestSuite(t, "testdata/board-viewport-lifecycle.test.cjs")
}

func TestBoardViewportCoordinateContracts(t *testing.T) {
	runNodeTestSuite(t, "testdata/board-viewport-coordinates.test.cjs")
}
