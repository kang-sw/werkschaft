//go:build browser

package wsdashboard

import (
	"os"
	"testing"
)

func TestOverviewAgentsSpinnerBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for Chromium spinner alignment acceptance")
	}
	ensurePlaywrightBrowsersPath(t)
	runNodeTestSuite(t, "testdata/overview-agents-spinner.browser.cjs")
}
