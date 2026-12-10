//go:build browser

package wsdashboard

import "testing"

func TestFrontendDumpClientContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/frontend-dump.test.cjs")
}
