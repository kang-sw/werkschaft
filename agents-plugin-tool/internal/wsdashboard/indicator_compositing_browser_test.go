//go:build browser

package wsdashboard

import (
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestIndicatorCompositingBrowser traces every infinite stepped indicator in
// Chromium and requires each one outside the documented leftover list to run
// on the compositor with no idle main-thread restyles.
func TestIndicatorCompositingBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	wstestutil.RequirePlaywright(t)
	ensurePlaywrightBrowsersPath(t)
	runNodeTestSuite(t, "testdata/indicator-compositing.browser.cjs")
}
