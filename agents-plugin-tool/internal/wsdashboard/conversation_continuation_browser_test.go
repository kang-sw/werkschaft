//go:build browser

package wsdashboard

import (
	"os"
	"testing"
)

func TestConversationWhiteboardContinuationBrowser(t *testing.T) {
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run the focused Chromium continuation gate")
	}
	runNodeTestSuite(t, "testdata/conversation-continuation.browser.cjs")
}
