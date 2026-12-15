//go:build browser

package wsdashboard

import "testing"

// TestPanelFreezeContracts runs the WsPanelFreeze controller fixture: freeze
// and thaw on visibility, page activation, conversation tabs and hidden tabs,
// keep-awake exclusions, forced thaw, and scroll-offset honesty.
func TestPanelFreezeContracts(t *testing.T) {
	runNodeTestSuite(t, "testdata/panel-freeze.test.cjs")
}
