//go:build browser

package wsdashboard

import (
	"testing"
	"time"
)

// Chained every-frame acceptance for the single 50% center-line anchor:
// dehydrate, hydrate with stub fill and frame resize, growth in the viewed
// card, SSE morphs above, a select glide with late growth, and a wb:log
// arrival applied immediately while reading the next topic.
func TestBoardCenterAnchorBrowser(t *testing.T) {
	runSnapDeckBrowserSuite(t, "testdata/board-center-anchor.browser.cjs", 180*time.Second)
}
