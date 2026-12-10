//go:build browser

package wsdashboard

import (
	"testing"
	"time"
)

func TestBoardScrollUpdateBoundaryBrowser(t *testing.T) {
	runSnapDeckBrowserSuite(t, "testdata/board-scroll-update-boundary.browser.cjs", 180*time.Second)
	// Post-navigation acceptance: no snap-back, zero drift, zero oscillation.
	runSnapDeckBrowserSuite(t, "testdata/board-viewport-nav-bounce.browser.cjs", 120*time.Second)
}
