//go:build browser

package wsdashboard

import (
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestOverviewAgentsSpinnerBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	wstestutil.RequirePlaywright(t)
	ensurePlaywrightBrowsersPath(t)
	runNodeTestSuite(t, "testdata/overview-agents-spinner.browser.cjs")
}
