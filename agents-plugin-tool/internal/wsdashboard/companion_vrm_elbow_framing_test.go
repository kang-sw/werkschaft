//go:build browser

package wsdashboard

import "testing"

func TestCompanionVrmElbowFraming(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/companion-vrm-elbow-framing.test.cjs")
}
