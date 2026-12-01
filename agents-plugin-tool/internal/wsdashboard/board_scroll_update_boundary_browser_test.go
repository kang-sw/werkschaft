package wsdashboard

import (
	"testing"
	"time"
)

func TestBoardScrollUpdateBoundaryBrowser(t *testing.T) {
	runSnapDeckBrowserSuite(t, "testdata/board-scroll-update-boundary.browser.cjs", 180*time.Second)
}
