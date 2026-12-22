//go:build browser

package wsdashboard

import (
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestConversationWhiteboardContinuationBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: browser")
	}
	wstestutil.RequirePlaywright(t)
	runNodeTestSuite(t, "testdata/conversation-continuation.browser.cjs")
}
