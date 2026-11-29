package wsdashboard

import "testing"

func TestDaemonGuideIntroClientContracts(t *testing.T) {
	runNodeTestSuite(t, "testdata/daemon-guide-intro.test.cjs")
}
