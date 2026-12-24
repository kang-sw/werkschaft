package wsdashboard

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
)

// TestConvoGalleryLiveShell pins the live page's conversation gallery DOM
// contract (dashboard.tmpl live Adapter branch) that the glue fragment, the
// gallery stylesheet and the cards runtime read: the strip's system group,
// scroller (user dots, then the hidden unified-mode right group with the board
// dot) and + dot, then a viewport holding Page 0 (the unchanged conversation
// shell) and the user pages' host. The column header, column tabs, tab bar and
// standalone Files tab are retired on live pages only.
func TestConvoGalleryLiveShell(t *testing.T) {
	f := startPageFixture(t)
	code, page := get(t, f.base+"/s/livesession?frame=1")
	if code != http.StatusOK {
		t.Fatalf("GET /s/livesession = %d", code)
	}
	markup := strings.Split(stripAppearanceFontsBootstrap(page), "<script>")[0]
	order := []string{
		`<section id="conv-gal" class="conv-gal" aria-label="Conversation gallery" data-cv-active="main">`,
		`<header id="conv-strip" class="conv-strip"`,
		`<div id="conv-sys-group" class="conv-sys-group"><button type="button" class="gal-dot main active" role="tab" data-tab-id="main" aria-selected="true"`,
		`<span class="conv-strip-sep" aria-hidden="true"></span><div id="conv-tabs-scroll" class="conv-tabs-scroll" role="tablist">`,
		`<div id="conv-user-dots" class="conv-user-dots"></div><div id="conv-right-group" class="conv-right-group" hidden><span class="conv-strip-sep" aria-hidden="true"></span><button type="button" class="gal-dot main" data-cv-right="board" aria-selected="false"`,
		`<button type="button" id="conv-tab-add" class="gal-dot empty conv-dot-add"`,
		`</header>`,
		`<div id="conv-viewport" class="conv-viewport"><div id="convo-shell" class="convo-shell">`,
		`<div id="convo" class="convo">`,
		`<div id="composer" class="composer">`,
		`<div id="conv-pages" class="conv-pages"></div></div></section>`,
		`<div id="bcol" class="bcol">`,
	}
	for _, removed := range []string{`conv-wheel-hint`, `modelhistory-trigger`, `class="csum"`} {
		if strings.Contains(markup, removed) {
			t.Errorf("removed header element remains: %s", removed)
		}
	}
	at := 0
	for _, want := range order {
		i := strings.Index(markup[at:], want)
		if i < 0 {
			t.Fatalf("live page lacks %q after offset %d", want, at)
		}
		at += i + len(want)
	}
	for _, gone := range []string{`id="tabbar"`, `id="chead"`, `id="ctabs"`, `data-ctab=`, `<section id="files"`, `d-tpanes`} {
		if strings.Contains(markup, gone) {
			t.Errorf("live page still carries retired %q", gone)
		}
	}

	// A board-only page renders no gallery.
	if _, board := get(t, f.base+"/s/boardsession?frame=1"); strings.Contains(board, `id="conv-gal"`) || strings.Contains(board, `id="conv-strip"`) {
		t.Error("board-only page must not render the conversation gallery")
	}

	// The saved-conversation (history) branch keeps its tab bar and bare #convo.
	session := liveSession("self", "/proj", testNow)
	v := buildSessionView(pageInputs{Session: session, Ring: []wslive.RingRecord{ringRecord(1, dashboardEffect("saved only"))}, Now: testNow})
	regions, err := renderSessionRegions(v, nil)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := renderSessionPage(v, regions, true, "")
	if err != nil {
		t.Fatal(err)
	}
	if v.Adapter || !v.SavedConversation || !strings.Contains(saved, `id="tabbar"`) || !strings.Contains(saved, `id="convo"`) || strings.Contains(saved, `id="conv-gal"`) {
		t.Error("saved conversation page must keep #tabbar and #convo without the gallery")
	}

	// The worktree branch keeps its Files header and pane.
	wf, root, _ := worktreePageFixture(t)
	_, wt := get(t, wf.base+worktreePagePath(root)+"?frame=1")
	if !strings.Contains(wt, `id="chead" class="thead"`) || !strings.Contains(wt, `<section id="files"`) || strings.Contains(wt, `id="conv-gal"`) {
		t.Error("worktree page must keep #chead and #files without the gallery")
	}
}

// TestConvoGalleryAssets pins the gallery stylesheet and glue fragment
// registration and the stylesheet's layer budget.
func TestConvoGalleryAssets(t *testing.T) {
	if i, g := slices.Index(dashboardStyleFiles, "dashboard-convo-gallery.css"), slices.Index(dashboardStyleFiles, "dashboard-gallery-global.css"); i < 0 || i != g+1 {
		t.Errorf("dashboard-convo-gallery.css must load right after dashboard-gallery-global.css (at %d, global at %d)", i, g)
	}
	if d, l, i := slices.Index(dashboardScriptFiles, "dashboard.js"), slices.Index(dashboardScriptFiles, "dashboard-layout-answers.js"), slices.Index(dashboardScriptFiles, "dashboard-convo-glue.js"); d < 0 || l != d+1 || i != d+2 {
		t.Errorf("dashboard.js, dashboard-layout-answers.js and dashboard-convo-glue.js must load contiguously (dashboard.js at %d, layout-answers at %d, convo-glue at %d)", d, l, i)
	}
	css := mustAsset(t, "dashboard-convo-gallery.css")
	if len(css) >= 40960 || strings.Contains(css, ":has(") || strings.Contains(css, "will-change") {
		t.Errorf("dashboard-convo-gallery.css must stay under 40960 B with no :has( or will-change (%d B)", len(css))
	}
	// Inactive pages hide by visibility so they keep layout, scroll and drafts.
	if !strings.Contains(css, `:is(.convo-shell, .conv-page-panel)[data-cv-off] { visibility: hidden`) &&
		!strings.Contains(css, `:is(.convo-shell, .conv-page-panel)[data-cv-off] * { visibility: hidden`) {
		t.Error("data-cv-off must hide pages by visibility")
	}
	if strings.Contains(css, "[data-cv-off] { display: none") {
		t.Error("data-cv-off must never take a page out of layout")
	}
}
