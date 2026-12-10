//go:build browser

package wsdashboard

import (
	"testing"
)

func TestDaemonGuideStepsClientContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/daemon-guide-steps.test.cjs")
}
