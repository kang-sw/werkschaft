package wsdashboard

import "testing"

func TestFrontendDumpClientContracts(t *testing.T) {
	runNodeTestSuite(t, "testdata/frontend-dump.test.cjs")
}
