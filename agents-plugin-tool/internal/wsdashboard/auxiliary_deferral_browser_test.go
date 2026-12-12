//go:build browser

package wsdashboard

import "testing"

func TestAuxiliaryDeferralContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("Node contract fixture")
	}
	runNodeTestSuite(t, "testdata/auxiliary-deferral.test.cjs")
}
