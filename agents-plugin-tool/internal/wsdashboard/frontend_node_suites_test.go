package wsdashboard

import "testing"

func TestRailForgetHoldContracts(t *testing.T) {
	runNodeTestSuite(t, "testdata/rail-forget-hold.test.cjs")
}

func TestFrontendBootstrapPromptContracts(t *testing.T) {
	runNodeTestSuite(t, "frontend-bootstrap-prompt.test.js")
}

func TestFrontendViewportFirstSwitchContracts(t *testing.T) {
	runNodeTestSuite(t, "frontend-viewport-first-switch.test.js")
}
