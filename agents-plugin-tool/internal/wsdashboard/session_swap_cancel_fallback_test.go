//go:build browser

package wsdashboard

import "testing"

func TestSessionSwapCancelFallback(t *testing.T) {
	runNodeTestSuite(t, "testdata/session-swap-cancel-fallback.test.cjs")
}
