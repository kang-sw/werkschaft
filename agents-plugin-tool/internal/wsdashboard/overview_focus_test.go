package wsdashboard

import (
	"strings"
	"testing"
)

func TestOverviewDismissDoesNotTouchBoardScroll(t *testing.T) {
	js := mustAsset(t, "overview.js")
	for _, want := range []string{
		`if (!selKey) {`,
		`teardownPreview(samePreview ? { skipReconcile: true, keepLiveAttr: true } : undefined);`,
		`unmountOverlay();`,
		`root.removeAttribute("data-overview");`,
		`if (window.wbPill && window.wbPill.apply)`,
		`commitLand(selKey, done, options, liveKeep);`,
	} {
		if !strings.Contains(js, want) {
			t.Errorf("missing dismiss/commit contract %q", want)
		}
	}
	for _, retired := range []string{"motion(", "suspendForOverview", "resumeFromOverview", "spacer"} {
		if strings.Contains(js, retired) {
			t.Errorf("retired flow-switching helper %q must not remain in overview.js", retired)
		}
	}
}
