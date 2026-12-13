//go:build browser

package wsdashboard

import "testing"

// TestDashboardCronVM runs the cron capsule adapter (dashboard-cron.js) over
// the shipped model bundle in a fake page: reset and boot, the generation
// guard, stream wakes, denial, delete failures, and the lease-paused ETA tick.
func TestDashboardCronVM(t *testing.T) {
	runNodeTestSuite(t, "testdata/dashboard-cron.test.cjs")
}

// TestSessionSwitchStaleHudContracts runs the session-switch cleanup suite,
// the composer #cronbadge reset included.
func TestSessionSwitchStaleHudContracts(t *testing.T) {
	runNodeTestSuite(t, "testdata/session-switch-stale-hud.test.cjs")
}
