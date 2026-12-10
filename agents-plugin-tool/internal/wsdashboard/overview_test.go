package wsdashboard

import (
	"strings"
	"testing"
)

func TestOverviewPageIntegration(t *testing.T) {
	js := mustAsset(t, "dashboard.js")
	for _, want := range []string{
		"window.WsOverview.holding()",
		"window.WsOverview.refresh()",
		"window.WsOverview.mount({",
		"keep: window.wbHistory.place",
		"window.WsOverview.pick(topic, o)",
		`doc.addEventListener("ws-overview", queue)`,
		"if (cardBoard) sessionAfterPaint(mountBoardOverview);",
		"filter: function (run) { if (window.WsOverview) window.WsOverview.filter(run); else run(); }",
		"function afterOverview(fn) { if (window.WsOverview) window.WsOverview.after(fn); else fn(); }",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("missing overview integration %q", want)
		}
	}
	for _, retired := range []string{"boardOverviewHeld", "suspendForOverview", "resumeFromOverview"} {
		if strings.Contains(js, retired) {
			t.Errorf("retired overview coupling %q must not remain in dashboard.js", retired)
		}
	}
	overview := mustAsset(t, "overview.js")
	for _, forbidden := range []string{"scrollIntoView(", "localStorage", ".fold(", "suspendForOverview", "resumeFromOverview", "spacer.style.height"} {
		if strings.Contains(overview, forbidden) {
			t.Errorf("overview must not contain retired/forbidden %q", forbidden)
		}
	}
	for _, want := range []string{
		"o.keep(n,",
		"ws.dashboard.overview.",
		"o.place(true)",
		"o.place(false)",
		"e.stopImmediatePropagation()",
		"focus({ preventScroll: true })",
	} {
		if !strings.Contains(overview, want) {
			t.Errorf("missing overview contract %q", want)
		}
	}
	cards := mustAsset(t, "cards.js")
	for _, want := range []string{
		"if (!opt || overviewOn || dg",
		"function maximize(c, floating)",
		"window.WsOverview.after(function () { maximize(c, floating); })",
		"if (opt.toolbar && opt.toolbar.filter) opt.toolbar.filter(run); else run();",
	} {
		if !strings.Contains(cards, want) {
			t.Errorf("missing card guard %q", want)
		}
	}
}
