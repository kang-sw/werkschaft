//go:build browser

package wsdashboard

import (
	"testing"
	"time"
)

func TestBoardDialLegendBrowser(t *testing.T) {
	runSnapDeckBrowserSuite(t, "testdata/board-dial-legend.browser.cjs", 240*time.Second)
}
