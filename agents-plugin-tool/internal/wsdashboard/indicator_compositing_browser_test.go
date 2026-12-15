//go:build browser

package wsdashboard

import (
	"os"
	"testing"
)

// TestIndicatorCompositingBrowser traces every infinite stepped indicator in
// Chromium and requires each one outside the documented leftover list to run
// on the compositor with no idle main-thread restyles.
func TestIndicatorCompositingBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for Chromium indicator compositing acceptance")
	}
	ensurePlaywrightBrowsersPath(t)
	runNodeTestSuite(t, "testdata/indicator-compositing.browser.cjs")
}
