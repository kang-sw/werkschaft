//go:build browser

package wsdashboard

import (
	"testing"
	"time"
)

func TestOverviewRelatedAgentsBrowser(t *testing.T) {
	runSnapDeckBrowserSuite(t, "testdata/overview-related-agents.browser.cjs", 120*time.Second)
}
