package wsdashboard

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

func settingsAboutAsset(t *testing.T, name string) string {
	t.Helper()
	body, err := embeddedDashboardAsset(name)
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return string(body)
}

// The About section is registered at every hard-coded Settings touch point:
// the system-adapters nav group, the page's section list (which gates the
// /settings?section=about deep link), visibility, render dispatch, teardown,
// and the cross-section search keywords.
func TestSettingsAboutSectionRegistered(t *testing.T) {
	nav := settingsAboutAsset(t, "dashboard-settings-nav.js")
	if !regexp.MustCompile(`id: "system-adapters"[^\n]*\["extensions"\], \["about"\]\]`).MatchString(nav) {
		t.Fatal(`dashboard-settings-nav.js: system-adapters group must end with ["about"]`)
	}
	page := settingsAboutAsset(t, "dashboard-settings.js")
	sections := regexp.MustCompile(`var sections = \[([^\]]*)\]`).FindStringSubmatch(page)
	if sections == nil || !strings.Contains(sections[1], `"about"`) {
		t.Fatal(`dashboard-settings.js: "about" missing from the sections list, so ?section=about falls back to account`)
	}
	if !strings.Contains(page, `activeSection = sections.includes(requestedSection) ? requestedSection : "account"`) {
		t.Fatal("dashboard-settings.js: deep link must select requestedSection when it is a known section")
	}
	for _, want := range []string{
		`about: "js.settings.section.about"`,
		`about: "js.settings.section_note.about"`,
		`name === "about" || isCompanionSection(name)`,
		`get aboutPanel() { return aboutPanel; }`,
		`window.WsSettingsAbout.create(`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("dashboard-settings.js missing %q", want)
		}
	}
	if !strings.Contains(settingsAboutAsset(t, "dashboard-settings-sections.js"), `name === "about" ? !!state.aboutPanel`) {
		t.Error("dashboard-settings-sections.js: sectionVisible must gate about on the panel")
	}
	render := settingsAboutAsset(t, "dashboard-settings-render.js")
	for _, want := range []string{
		`state.aboutPanel.teardown()`,
		`state.activeSection === "about" && state.aboutPanel`,
		`state.aboutPanel.open()`,
		`state.aboutPanel.destroy()`,
	} {
		if !strings.Contains(render, want) {
			t.Errorf("dashboard-settings-render.js missing %q", want)
		}
	}
	if !strings.Contains(settingsAboutAsset(t, "dashboard-settings-search.js"), `about: "js.settings.search.panel.about"`) {
		t.Error("dashboard-settings-search.js: About must be a panel search entry")
	}
	if !allowedUISettingsSection["about"] {
		t.Error("daemon.ui open_settings must accept the about section")
	}
}

// The panel script ships in the Settings bundle after the extensions panel
// and before the consumers that create it, and its stylesheet is in the
// Settings CSS.
func TestSettingsAboutScriptAndStyleWiring(t *testing.T) {
	about := slices.Index(dashboardSettingsScriptFiles, "dashboard-settings-about.js")
	ext := slices.Index(dashboardSettingsScriptFiles, "dashboard-settings-extensions.js")
	for _, consumer := range []string{"dashboard-settings-nav.js", "dashboard-settings-search.js", "dashboard-settings-sections.js", "dashboard-settings-render.js", "dashboard-settings.js"} {
		if idx := slices.Index(dashboardSettingsScriptFiles, consumer); about < 0 || idx < 0 || about >= idx {
			t.Fatalf("dashboard-settings-about.js (%d) must load before %s (%d)", about, consumer, idx)
		}
	}
	if ext < 0 || about != ext+1 {
		t.Fatalf("dashboard-settings-about.js (%d) must follow dashboard-settings-extensions.js (%d)", about, ext)
	}
	a, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(a.data.SettingsCSS), ".about-panel {") {
		t.Fatal("SettingsCSS does not include dashboard-settings-about.css")
	}
	if !strings.Contains(string(a.data.SettingsScript), "window.WsSettingsAbout = {create: create};") {
		t.Fatal("SettingsScript does not include dashboard-settings-about.js")
	}
}

// Nothing fetches the notices at page load or section open: the notices URL
// is fetched only by loadNotices, which only the expand toggle and the
// notices retry button call.
func TestSettingsAboutNoticesFetchIsLazy(t *testing.T) {
	src := settingsAboutAsset(t, "dashboard-settings-about.js")
	if n := strings.Count(src, `"/api/about/notices"`); n != 1 {
		t.Fatalf("notices URL literal appears %d times, want 1 (the NOTICES_URL constant)", n)
	}
	if n := strings.Count(src, "fetch("); n != 2 {
		t.Fatalf("fetch( appears %d times, want 2 (identity + notices)", n)
	}
	body := func(name string) string {
		start := strings.Index(src, "function "+name+"(")
		if start < 0 {
			t.Fatalf("function %s not found", name)
		}
		end := strings.Index(src[start:], "\n    }\n")
		if end < 0 {
			t.Fatalf("function %s end not found", name)
		}
		return src[start : start+end]
	}
	if !strings.Contains(body("loadNotices"), "fetch(NOTICES_URL") {
		t.Fatal("loadNotices must be the only notices fetch site")
	}
	if strings.Contains(body("loadAbout"), "NOTICES_URL") || strings.Contains(body("open"), "loadNotices") {
		t.Fatal("section open must not fetch the notices")
	}
	callers := regexp.MustCompile(`\bloadNotices\b`).FindAllStringIndex(src, -1)
	// Definition, the retry button binding, the toggle call, and the comment.
	var sites []string
	for _, loc := range callers {
		lineStart := strings.LastIndex(src[:loc[0]], "\n") + 1
		lineEnd := strings.Index(src[loc[0]:], "\n")
		sites = append(sites, strings.TrimSpace(src[lineStart:loc[0]+lineEnd]))
	}
	allowed := []string{
		`var noticeRetry = button("about-retry", tr("js.settings.about.retry"), loadNotices);`,
		`async function loadNotices() {`,
		`if (expanded && !blocks && !noticeCtl) loadNotices();`,
	}
	for _, site := range sites {
		if !slices.Contains(allowed, site) {
			t.Errorf("unexpected loadNotices reference: %s", site)
		}
	}
	if len(sites) != len(allowed) {
		t.Errorf("loadNotices references = %d, want %d: %q", len(sites), len(allowed), sites)
	}
	if !strings.Contains(body("toggleNotices"), "expanded = !expanded") {
		t.Fatal("toggleNotices must be the expand handler")
	}
	if !strings.Contains(body("teardown"), "noticeCtl.abort()") {
		t.Fatal("teardown must abort the in-flight notices request")
	}
}
