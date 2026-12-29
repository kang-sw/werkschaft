package wsdashboard

import (
	"regexp"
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
		`doc.addEventListener("ws-overview", queue)`,
		"if (cardBoard) sessionAfterPaint(mountBoardOverview);",
		"filter: function (run) { if (window.WsOverview) window.WsOverview.filter(run); else run(); }",
		"function afterOverview(fn) { if (window.WsOverview) window.WsOverview.after(fn); else fn(); }",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("missing overview integration %q", want)
		}
	}
	// A held overview exits asynchronously: palettePick awaits shown before it
	// loads, mounts and lands on the selected topic.
	palette := regexp.MustCompile(`(?s)\n  function palettePick\([^)]*\) \{.*?\n  \}\n`).FindString(js)
	if palette == "" {
		t.Fatal("dashboard.js has no palettePick to carry the held-overview handoff")
	}
	shown := regexp.MustCompile(`(?s)\n    function shown\(\) \{.*?\n    \}\n`).FindString(palette)
	if shown == "" {
		t.Fatal("palettePick has no shown transition")
	}
	rest := strings.Join(strings.Fields(shown), " ")
	for _, step := range []string{
		`var overview = window.WsOverview; if (!overview || !overview.holding()) return;`,
		`return new Promise(function (resolve) { overview.exit(null, resolve, { keep: keep }); }).then(applied);`,
	} {
		_, after, ok := strings.Cut(rest, step)
		if !ok {
			t.Fatalf("palettePick shown missing or out of order: %s", step)
		}
		rest = after
	}
	rest = strings.Join(strings.Fields(palette), " ")
	for _, step := range []string{
		`return applied().then(shown)`,
		`loadClosedTopic(row.topic, nav)`,
		`return present ? mount() : null`,
		`.then(reveal)`,
	} {
		_, after, ok := strings.Cut(rest, step)
		if !ok {
			t.Fatalf("palettePick missing or out of order: %s", step)
		}
		rest = after
	}
	for _, landing := range []string{
		`paletteLand(owner, row, focus, nav.gated)`,
		`wbHistory.seekPalette(owner, seek,`,
	} {
		if !strings.Contains(rest, landing) {
			t.Errorf("palettePick missing selected-topic landing after reveal: %s", landing)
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
