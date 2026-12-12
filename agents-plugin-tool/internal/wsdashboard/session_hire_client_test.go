//go:build browser

package wsdashboard

import "testing"

// TestSessionHireClientContracts runs the session hire fragment's vm suite:
// arrival toasts, the badge, queue ordering, approval prefill and bodies,
// countdowns, the LAN note, and the root switch.
func TestSessionHireClientContracts(t *testing.T) {
	runNodeTestSuite(t, "frontend-session-hire.test.js")
}
