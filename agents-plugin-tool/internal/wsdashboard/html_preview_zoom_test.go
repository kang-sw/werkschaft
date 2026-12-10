//go:build browser

package wsdashboard

import "testing"

func TestHTMLPreviewZoomContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/html-preview-zoom.test.cjs")
}
