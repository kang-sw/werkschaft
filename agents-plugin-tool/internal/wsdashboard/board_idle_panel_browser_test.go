//go:build browser

package wsdashboard

import (
	"testing"
	"time"
)

func TestBoardIdlePanelBrowser(t *testing.T) {
	runSnapDeckBrowserSuite(t, "testdata/board-idle-panel.browser.cjs", 90*time.Second)
}
