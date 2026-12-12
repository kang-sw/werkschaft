//go:build browser

package wsdashboard

import "testing"

func TestStreamOpeningAttributionBrowser(t *testing.T) {
	runPageBrowser(t, "testdata/stream-opening.browser.cjs", func(f *pageFixture) { addLivePeer(t, f) })
}

func TestStreamRegionTasks(t *testing.T) {
	runNodeTestSuite(t, "testdata/stream-region-tasks.test.cjs")
}
