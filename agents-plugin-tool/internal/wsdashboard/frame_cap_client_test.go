//go:build browser

package wsdashboard

import "testing"

func TestFrameCapClient(t *testing.T) {
	runNodeTestSuite(t, "testdata/frame-cap.test.cjs")
}
