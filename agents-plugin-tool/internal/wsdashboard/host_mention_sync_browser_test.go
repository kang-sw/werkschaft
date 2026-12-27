//go:build browser

package wsdashboard

import "testing"

// TestHostMentionSyncBrowser drives the board selection mention chip on a
// large board in Chromium: typing and caret moves traverse nothing, drag,
// shift-extend, rapid, scroll and resize syncs stay bounded and scheduled
// (no unscheduled forced layout on the mention path, at most one per
// scheduler flush), traversal does not grow with the board, and the
// mention's insert/edit/remove still works. HOST_MENTION_MEASURE=1 prints
// the counts without the gates.
func TestHostMentionSyncBrowser(t *testing.T) {
	runPageBrowser(t, "testdata/host-mention-sync.browser.cjs", nil)
}
