//go:build browser

package wsdashboard

import (
	"testing"
	"time"
)

func TestBoardReadingRestoreBrowser(t *testing.T) {
	runSnapDeckBrowserSuite(t, "testdata/board-reading-restore.browser.cjs", 180*time.Second)
}
