//go:build browser

package wsdashboard

import (
	"testing"
	"time"
)

func TestBoardViewportLiveBlankBrowser(t *testing.T) {
	runSnapDeckBrowserSuite(t, "testdata/board-viewport-live-blank.browser.cjs", 180*time.Second)
}
