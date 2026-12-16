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
	checkOrder := func(scope string, steps []struct{ what, pattern string }) {
		prevAt, prevWhat := -1, ""
		for _, step := range steps {
			loc := regexp.MustCompile(step.pattern).FindStringIndex(scope)
			if loc == nil {
				t.Errorf("missing %s", step.what)
				continue
			}
			if prevAt >= 0 && loc[0] < prevAt {
				t.Errorf("%s must follow %s", step.what, prevWhat)
			}
			prevAt, prevWhat = loc[0], step.what
		}
	}
	checkOrder(shown, []struct{ what, pattern string }{
		{"held-overview guard", `var\s+overview\s*=\s*window\.WsOverview\s*;\s*if\s*\(\s*!overview\s*\|\|\s*!overview\.holding\(\)\s*\)\s*return\s*;`},
		{"promise resolved by overview.exit with reapplication", `return\s+new\s+Promise\s*\(\s*function\s*\(\s*resolve\s*\)\s*\{\s*overview\.exit\s*\(\s*null\s*,\s*resolve\s*,\s*\{\s*keep\s*:\s*keep\s*\}\s*\)\s*;\s*\}\s*\)\s*\.then\s*\(\s*applied\s*\)`},
	})
	checkOrder(palette, []struct{ what, pattern string }{
		{"awaited shown before topic navigation", `return\s+applied\(\)\.then\s*\(\s*shown\s*\)`},
		{"selected topic load", `loadClosedTopic\s*\(\s*row\.topic\s*,\s*nav\s*\)`},
		{"selected topic mount", `present\s*\?\s*mount\(\)\s*:\s*null`},
		{"selected topic reveal", `\.then\s*\(\s*reveal\s*\)`},
		{"selected topic landing", `paletteLand\s*\(\s*owner\s*,\s*row\s*,\s*focus\s*\)`},
		{"selected item seek landing", `wbHistory\.seekPalette\s*\(\s*owner\s*,\s*seek\s*,`},
	})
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
