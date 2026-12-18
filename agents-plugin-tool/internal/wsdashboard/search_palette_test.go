package wsdashboard

import (
	"strings"
	"testing"
)

func TestSearchPaletteAssets(t *testing.T) {
	tracker, err := dashboardTestAsset("assets/tracker.js")
	if err != nil {
		t.Fatal(err)
	}
	page, err := dashboardTestAsset("assets/dashboard.js")
	if err != nil {
		t.Fatal(err)
	}
	css, err := dashboardTestAsset("assets/tracker.css")
	if err != nil {
		t.Fatal(err)
	}
	hostCSS, err := dashboardTestAsset("assets/dashboard.css")
	if err != nil {
		t.Fatal(err)
	}

	// Unified Command Search + Mini-Assistant modal styles & bridges exist.
	for _, want := range []string{".cq-back {", ".cq-modal {", "z-index: var(--z-modal, 70);", ".cq-hpick {", ".cq-qstrip {"} {
		if !strings.Contains(string(hostCSS), want) {
			t.Errorf("host CSS lacks unified command modal rule %q", want)
		}
	}
	for _, want := range []string{"window.WsBoardPaletteBridge", "cancelNavigation: paletteCancel", "paletteRows", "palettePick", "holdTarget(row.topic)", "loadClosedTopic(row.topic, nav)", "wbHistory.seekPalette", `p.open = true`} {
		if !strings.Contains(string(page), want) {
			t.Errorf("host lacks board navigation bridge hook %q", want)
		}
	}
	for _, want := range []string{"function trackerSearchAll(", "searchAll: trackerSearchAll", "openItem: function", "function qShortcut("} {
		if !strings.Contains(string(tracker), want) {
			t.Errorf("tracker lacks unified modal search adapter %q", want)
		}
	}
	for _, want := range []string{"prefers-reduced-motion: reduce", ".palette-flash { animation: none; }"} {
		if !strings.Contains(string(css), want) {
			t.Errorf("tracker CSS lacks board jump flash rule %q", want)
		}
	}

	// The renderer stays host-agnostic: the file hooks never enter tracker.js.
	for _, forbidden := range []string{"WsPreview", "/fs/"} {
		if strings.Contains(string(tracker), forbidden) {
			t.Errorf("tracker reaches the page's %q itself", forbidden)
		}
	}
}

func TestSearchDrawerSplitOwnership(t *testing.T) {
	for _, tc := range []struct {
		logical string
		owner   string
		markers []string
	}{
		{"dashboard.js", "dashboard-drawer.js", []string{"function drMax()", "function drHeaderBottom()"}},
		{"dashboard.js", "dashboard-tracker-palette.js", []string{"window.WsBoardPaletteBridge", "function paletteCancel("}},
		{"dashboard.css", "dashboard-command-modal.css", []string{".cq-comp-slot {", ".cq-hpick {"}},
	} {
		whole, err := dashboardTestAsset("assets/" + tc.logical)
		if err != nil {
			t.Fatal(err)
		}
		owner, err := dashboardFS.ReadFile("assets/" + tc.owner)
		if err != nil {
			t.Fatal(err)
		}
		opening, err := dashboardFS.ReadFile("assets/" + tc.logical)
		if err != nil {
			t.Fatal(err)
		}
		for _, marker := range tc.markers {
			if strings.Count(string(whole), marker) != 1 || !strings.Contains(string(owner), marker) || strings.Contains(string(opening), marker) {
				t.Errorf("%q must occur once, in %s rather than the opening fragment", marker, tc.owner)
			}
		}
	}
}

func TestSearchPaletteChromeDeletions(t *testing.T) {
	tracker, err := dashboardTestAsset("assets/tracker.js")
	if err != nil {
		t.Fatal(err)
	}
	css, err := dashboardTestAsset("assets/tracker.css")
	if err != nil {
		t.Fatal(err)
	}
	hostCSS, err := dashboardTestAsset("assets/dashboard.css")
	if err != nil {
		t.Fatal(err)
	}
	page, err := dashboardTestAsset("assets/dashboard.js")
	if err != nil {
		t.Fatal(err)
	}

	// Retired 5-cell legacy palette & top-pulled search drawer must be gone.
	for _, removed := range []string{"tkqpop", "tkqin", "dr-search-palette", "tkqscope", "tkqjump", "function qStrip(", "function qEnterJump(", "tkqanswer", "searchAsk", "searchAnswerMount", "js.search.askhint"} {
		if strings.Contains(string(tracker), removed) {
			t.Errorf("retired tracker palette symbol remains: %s", removed)
		}
	}
	for _, removed := range []string{".tk.tk-palette", ".tk-qgrid", `grid-template-areas: "board content tracker"`, ".tk-qanswer", ".with-answer", ".tk-qcite", ".tk-qsources"} {
		if strings.Contains(string(css), removed) {
			t.Errorf("retired 5-cell palette CSS remains: %s", removed)
		}
	}
	for _, removed := range []string{".dr-search-handle", ".dr-fold.search", ".drawer.open.search"} {
		if strings.Contains(string(hostCSS), removed) {
			t.Errorf("retired search drawer CSS remains: %s", removed)
		}
	}
	for _, removed := range []string{"DR_SEARCH", "function paletteSearch(", "function searchAnswerClient(", "/search-answers/"} {
		if strings.Contains(string(page), removed) {
			t.Errorf("retired search drawer/answer JS remains: %s", removed)
		}
	}
}
