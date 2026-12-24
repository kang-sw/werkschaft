package wsdashboard

import (
	"strings"
	"testing"
)

// TestIdeShellPhase1Assets pins the Variant D outer chrome, inset stage well,
// 36px topbar, 26px bottom bar, active tonal+left-bar rail row, and scrolled
// well clip rules in the bundled dashboard assets.
func TestIdeShellPhase1Assets(t *testing.T) {
	css := mustAsset(t, "dashboard-ide-shell.css") + mustAsset(t, "dashboard-ide-shell-handles.css")
	for _, want := range []string{
		"--d-shell-bg: #e7e7e2;",
		"--d-stage-bg: #f4f4f1;",
		"--d-shell-bg: #111216;",
		"--d-stage-bg: #16181d;",
		"--stage-rim: color-mix(in srgb, var(--wb-fg) 8%, transparent);",
		"--botbar-h: 26px;",
		"--rail-w: 280px;",
		"--well-radius: 12px;",
		".stage-well-bg {",
		"box-shadow: inset 0 0 0 1px var(--stage-rim);",
		":root[data-shell] .frames {",
		"bottom: var(--botbar-h, 26px);",
		`:root[data-shell][data-fscrolled]:not([data-fpopover]):not([data-fdim]) .frames {`,
		".shell-bottom {",
		".rail-splitter {",
		`:root[data-rail-collapsed="true"] {`,
	} {
		if !strings.Contains(css, want) {
			t.Errorf("dashboard-ide-shell.css lacks %q", want)
		}
	}

	dashCSS := mustAsset(t, "dashboard.css")
	if !strings.Contains(dashCSS, ":root { --toph: 36px; --topgap: 12px; }") {
		t.Errorf("dashboard.css must set --toph: 36px")
	}

	railCSS := mustAsset(t, "dashboard.css")
	for _, want := range []string{
		".rail .rs.cur {",
		"background: color-mix(in srgb, var(--wb-primary) 13%, transparent);",
		".rail .rs.cur:not(.attn)::before {",
		"width: 2.5px;",
		"background: var(--wb-primary);",
	} {
		if !strings.Contains(railCSS, want) {
			t.Errorf("dashboard.css lacks active row rule %q", want)
		}
	}
	if at := strings.Index(railCSS, ".rail .rs.cur {"); at >= 0 {
		curRule := railCSS[at : at+strings.Index(railCSS[at:], "}")+1]
		if strings.Contains(curRule, "box-shadow") {
			t.Errorf(".rail .rs.cur must not carry neon box-shadow glow: %s", curRule)
		}
	}

	tmpl := mustAsset(t, "dashboard.tmpl")
	for _, want := range []string{
		`<div class="stage-well-bg" id="stage-well-bg" aria-hidden="true"></div>`,
		`<div class="rail-splitter" id="rail-splitter"`,
		`<footer class="shell-bottom" id="shell-bottom" aria-label="Status bar">`,
		`ws.dashboard.railWidth`,
		`ws.dashboard.railCollapsed`,
	} {
		if !strings.Contains(tmpl, want) {
			t.Errorf("dashboard.tmpl lacks %q", want)
		}
	}
}

// TestIdeShellPhase2AssetsAndUnframedFallback pins the Phase 2 26px 3-column
// global bottom bar CSS/markup, modal dimming, compact .bu rules, and verifies
// that unframed (Frame: false) standalone renders keep their in-page .rfoot
// and .tcen controls per decision (1724).
func TestIdeShellPhase2AssetsAndUnframedFallback(t *testing.T) {
	css := mustAsset(t, "dashboard-ide-shell.css") + mustAsset(t, "dashboard-ide-shell-handles.css")
	for _, want := range []string{
		// Side cells size to content while #talert is hidden so the usage pill can
		// use the free middle space; a visible #talert restores symmetric 1fr columns.
		"grid-template-columns: minmax(max-content, auto) minmax(0, 1fr) minmax(0, auto);",
		"@media (max-width: 600px), (min-width: 1100px) {",
		".shell-bottom:has(.talert:not([hidden])) {",
		"grid-template-columns: minmax(max-content, 1fr) minmax(0, auto) minmax(0, 1fr);",
		"z-index: 46;",
		":root[data-shell][data-fdim] .shell-bottom,",
		":root[data-shell][data-fdim] .shell-bottom::after {",
		".shell-bottom .bot-left {",
		".shell-bottom .bot-center {",
		".shell-bottom .bot-right {",
		".shell-bottom .talert {",
		".shell-bottom .talert[hidden],",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("dashboard-ide-shell.css lacks Phase 2 rule %q", want)
		}
	}

	usageCSS := mustAsset(t, "usage.css")
	for _, want := range []string{
		".shell-bottom .usage-toggle {",
		".shell-bottom.bu .usage-toggle {",
		".dwrap > .top.tu .tcen > .usage-toggle {",
	} {
		if !strings.Contains(usageCSS, want) {
			t.Errorf("usage.css lacks %q", want)
		}
	}

	tmpl := mustAsset(t, "dashboard.tmpl")
	for _, want := range []string{
		`id="slot-bot-left"`,
		`id="slot-bot-center"`,
		`id="slot-bot-right"`,
		`{{define "rfoot"}}`,
		`{{region . "rail"}}{{region . "rhseq"}}{{template "railhistory"}}{{template "rfoot"}}</aside>`,
	} {
		if !strings.Contains(tmpl, want) {
			t.Errorf("dashboard.tmpl lacks Phase 2 markup %q", want)
		}
	}

	// Verify unframed standalone render (Frame: false) still includes in-page
	// .rfoot and .tcen and never includes shell-only #shell-bottom.
	unframedIdx, err := renderIndexPage(IndexView{Lang: "en"}, nil, nil, true, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<div class="rfoot">`, `<span class="tcen">`, `id="gear"`, `id="talert"`, `class="usage-toggle"`} {
		if !strings.Contains(unframedIdx, want) {
			t.Errorf("unframed index render lacks %q", want)
		}
	}
	if strings.Contains(unframedIdx, `id="shell-bottom"`) {
		t.Errorf("unframed index render must not include shell-only #shell-bottom")
	}
	assertSettingsOwner(t, unframedIdx, true)
}

// TestIdeShellDaemonConfirmOverlayCSS pins shell-mode overrides for the 1-click
// daemon confirmation banner ([data-daemon-confirm]): dashboard-ide-shell.css
// loads after dashboard-daemon-confirm.css, keeps the non-shell fallback intact,
// aligns .daemon-confirm-banner to --rail-reserve, includes --daemon-confirm-space
// in .stage-well-bg and .rail-splitter top offsets, and omits --toph from
// docked .rail margin-block-start under :root[data-shell].
func TestIdeShellDaemonConfirmOverlayCSS(t *testing.T) {
	indexOf := func(name string) int {
		for i, f := range dashboardStyleFiles {
			if f == name {
				return i
			}
		}
		return -1
	}
	confirmIdx := indexOf("dashboard-daemon-confirm.css")
	shellIdx := indexOf("dashboard-ide-shell.css")
	if confirmIdx < 0 || shellIdx <= confirmIdx {
		t.Fatalf("dashboardStyleFiles must load dashboard-ide-shell.css (%d) after dashboard-daemon-confirm.css (%d)", shellIdx, confirmIdx)
	}

	shellCSS := mustAsset(t, "dashboard-ide-shell.css") + mustAsset(t, "dashboard-ide-shell-handles.css")
	for _, want := range []string{
		"top: calc(var(--toph, 36px) + var(--account-banner-space, 0px) + var(--daemon-confirm-space, 0px));",
		"top: calc(var(--toph, 36px) + var(--account-banner-space, 0px) + var(--daemon-confirm-space, 0px) + 8px);",
		":root[data-shell] .daemon-confirm-banner {",
		"margin-inline-start: calc(var(--rail-reserve, 288px) + var(--sh-stage-side, 0px));",
		":root[data-shell][data-account-banner] .dwrap .dbody > .rail,\n  :root[data-shell][data-daemon-confirm] .dwrap .dbody > .rail {",
		"margin-block-start: calc(-1 * (var(--account-banner-space, 0px) + var(--daemon-confirm-space, 0px)));",
	} {
		if !strings.Contains(shellCSS, want) {
			t.Errorf("dashboard-ide-shell.css lacks daemon-confirm shell rule %q", want)
		}
	}

	confirmCSS := mustAsset(t, "dashboard-daemon-confirm.css")
	for _, want := range []string{
		".daemon-confirm-banner { margin-inline-start: calc(348px + var(--sh-stage-side, 0px)); }",
		":root[data-daemon-confirm] .dwrap .dbody > .rail {\n    margin-block-start: calc(-1 * (var(--toph) + var(--account-banner-space, 0px) + var(--daemon-confirm-space, 0px)));",
	} {
		if !strings.Contains(confirmCSS, want) {
			t.Errorf("dashboard-daemon-confirm.css non-shell fallback changed unexpectedly; lacks %q", want)
		}
	}
}
