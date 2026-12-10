//go:build browser

package wsdashboard

import "testing"

func TestSessionSwapSlicing(t *testing.T) {
	runNodeTestSuite(t, "testdata/session-swap-slicing.test.cjs")
}
