//go:build browser

package wsdashboard

import "testing"

func TestSessionSwapSafeGateBrowser(t *testing.T) {
	runPageBrowser(t, "testdata/session-swap-gate.browser.cjs", func(f *pageFixture) { addLivePeer(t, f) })
}
