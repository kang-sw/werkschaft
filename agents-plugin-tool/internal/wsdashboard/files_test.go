package wsdashboard

import (
	"regexp"
	"strings"
	"testing"
)

// TestFilesExplorerOnTheSessionPage pins where the file explorer lives: a
// live session page carries no standalone Files pane or conversation-header
// tabs any more (the conversation gallery's strip heads the column, and
// explorers open as cards), yet still loads the explorer script, after the
// preview kind it opens files in and before the page script that mounts it.
// A board-first page (no conversation column) and the index page carry none
// of it.
func TestFilesExplorerOnTheSessionPage(t *testing.T) {
	f := startPageFixture(t)
	_, live := get(t, f.base+"/s/livesession?frame=1")
	markup := strings.Split(stripAppearanceFontsBootstrap(live), "<script>")[0]
	live = frameDependencies(t, live)
	if !strings.Contains(live, "window.WsFiles = {") {
		t.Error("the live session page lacks the explorer script")
	}
	for _, retired := range []string{`id="chead"`, `id="ctabs"`, `data-ctab=`, `<section id="files"`} {
		if strings.Contains(markup, retired) {
			t.Errorf("the live session page still carries %q", retired)
		}
	}
	if i, j, k := strings.Index(live, "window.WsPreview = {"), strings.Index(live, "window.WsFiles = {"), strings.Index(live, `<script src="/s/dashboard-`); i < 0 || j < i || k < j {
		t.Error("the explorer script is not between the preview kind and the page script")
	}
	if j, k := strings.Index(live, `id="conv-strip"`), strings.Index(live, `<div id="convo" class="convo">`); j < 0 || k < j || strings.Contains(live, `id="splitter"`) {
		t.Error("the conversation gallery's strip does not head the conversation")
	}
	_, board := get(t, f.base+"/s/boardsession?frame=1")
	if strings.Contains(board, `id="ctabs"`) || strings.Contains(board, `id="files"`) || strings.Contains(board, `id="conv-gal"`) {
		t.Error("the board-first page, which has no conversation column, carries the Files tab or the conversation gallery")
	}
	if _, index := get(t, f.base+"/?frame=1"); strings.Contains(frameDependencies(t, index), "window.WsFiles = {") {
		t.Error("the index page carries the file explorer")
	}
	css := mustAsset(t, "dashboard.css")
	for _, retired := range []string{`[data-ctab="files"] > .fpane`, `.dgrid.live > .chead`, `.dgrid.live > .tabbar`, `.dgrid.live > .fpane`, `.chead .fsum .froot`} {
		if strings.Contains(css, retired) {
			t.Errorf("the stylesheet still carries the retired live rule %q", retired)
		}
	}
}

func TestFilesWorkspacePickerShellAssets(t *testing.T) {
	for _, local := range []bool{false, true} {
		page, err := renderShellPage(shellPageData{Lang: "en", SysOpen: local, Src: "/?frame=1"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(page, "window.WsFiles = {"); got != local {
			t.Errorf("local=%v explorer loaded=%v", local, got)
		}
		if local {
			cards := strings.Index(page, "window.WsCards = {")
			files := strings.Index(page, "window.WsFiles = {")
			script := strings.Index(page, "The dashboard page script")
			if cards < 0 || files < cards || script < files {
				t.Error("shell must load card helpers, explorer, then the popover consumer")
			}
		}
	}
	css := mustAsset(t, "dashboard.css")
	if !strings.Contains(css, ".fpicker .fdot { opacity: .5; }") || !strings.Contains(css, ".fworkspace-picker > .fpane { display: flex; height: 100%; }") {
		t.Error("picker requires translucent hidden directories and a bounded shared pane")
	}
}

func TestFilesExplorerRootPopoverLayout(t *testing.T) {
	css := mustAsset(t, "dashboard.css")
	for selector, values := range map[string][]string{
		`.froot-pop .froot-list`:       {"max-height: 300px", "overflow-y: auto"},
		`.froot-pop .froot-row`:        {"height: 26px", "display: flex"},
		`.froot-pop .froot-filter`:     {"height: 26px", "var(--wb-muted)", "var(--wb-fg)"},
		`.froot-pop .froot-branch`:     {"text-overflow: ellipsis", "direction: rtl", "var(--wb-mono)", "var(--wb-muted-fg)"},
		`.froot-pop .froot-branch bdi`: {"direction: ltr", "unicode-bidi: isolate"},
	} {
		rule := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(selector) + ` \{[^}]+\}`).FindString(css)
		for _, value := range values {
			if !strings.Contains(rule, value) {
				t.Errorf("%s lacks %q", selector, value)
			}
		}
	}
	if regexp.MustCompile(`(?m)^\.fi[\s.{:]`).MatchString(css) {
		t.Error("root choices must not override the explorer's fi icons")
	}
}

func TestFilesExplorerPathBarLayout(t *testing.T) {
	css := mustAsset(t, "dashboard.css")
	for _, want := range []string{
		`.fcrumb-trail[hidden], .fpath[hidden] { display: none; }`,
		`.fpath { flex: 1 1 auto; min-width: 0; width: 0; height: 24px; box-sizing: border-box;`,
		`.fback .li { transform: rotate(180deg); }`,
	} {
		if !strings.Contains(css, want) {
			t.Errorf("path bar stylesheet lacks %q", want)
		}
	}
}

func TestExplorerSidebarTone(t *testing.T) {
	css := mustAsset(t, "dashboard.css")
	for selector, want := range map[string][]string{
		`.li`:                              {"width: 14px", "height: 14px", "stroke-width: 1.75"},
		`.ibtn`:                            {"color: color-mix(in srgb, var(--wb-muted-fg) 82%, transparent)"},
		`.ibtn:hover`:                      {"color: var(--wb-fg)"},
		`.ibtn .li`:                        {"width: 14px", "height: 14px"},
		`.fpane .fr .ch .li`:               {"width: 12px", "height: 12px", "stroke-width: 2"},
		`.ftab-close.ibtn .li`:             {"width: 11px", "height: 11px"},
		`.fattachment .btn .li`:            {"width: 12px", "height: 12px"},
		`.flocation`:                       {"flex: 1 1 0"},
		`.fcrumb-root, .fcrumb.last`:       {"flex: none"},
		`.fbar`:                            {"background: var(--l2-side)"},
		`.ffooter`:                         {"background: var(--l2-side)"},
		`.fworkspace > .ftree`:             {"padding: 0 4px 8px", "font-size: 11.5px", "background: var(--l2-side)"},
		`.ftree-head`:                      {"position: sticky", "top: 0", "height: 28px", "margin: 0 -4px 2px", "background: var(--l2-side)"},
		`.fdetail-head`:                    {"height: 28px", "margin: 0 0 2px", "background: var(--l2-band)"},
		`.fdirectory`:                      {"padding: 0 0 6px", "repeating-linear-gradient", "var(--l2-zebra)", "0 30px", "no-repeat local"},
		`.fentry, .fdetail-head`:           {"border-bottom: 1px solid transparent"},
		`.fentry`:                          {"border-radius: 0", "padding: 0 12px"},
		`.fentry.sel`:                      {"var(--wb-primary) 24%, var(--wb-card)"},
		`.fpane .fr.cur`:                   {"var(--wb-fg) 8%, transparent"},
		`.fpane .fr.cur .fn`:               {"color: var(--wb-fg)", "font-weight: 600"},
		`.fpane .fr.cur .fi`:               {"color: var(--wb-primary)"},
		`.fentry.sel .fn`:                  {"color: var(--wb-fg)", "font-weight: 600"},
		`.fentry.sel .fi`:                  {"color: var(--wb-primary)"},
		`.fcount`:                          {"display: flex", "grid-column: 1 / -1", "height: 26px", "var(--wb-muted-fg) 70%"},
		`:root[data-theme="light"] .fpane`: {"var(--wb-bg) 75%", "var(--wb-fg) 3%, var(--wb-card)", "var(--wb-fg) 3%, transparent"},
	} {
		rule := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(selector) + ` \{[^}]+\}`).FindString(css)
		for _, value := range want {
			if !strings.Contains(rule, value) {
				t.Errorf("%s lacks %q", selector, value)
			}
		}
	}
	for _, value := range []string{"--l2-side: color-mix(in srgb, var(--wb-bg) 62%, var(--wb-card))", "--l2-band: color-mix(in srgb, var(--wb-fg) 4%, var(--wb-card))", "--l2-zebra: color-mix(in srgb, var(--wb-fg) 2.2%, transparent)"} {
		if !strings.Contains(css, value) {
			t.Errorf("dark sidebar tone lacks %q", value)
		}
	}
	button := regexp.MustCompile(`(?m)^\.ibtn \{[^}]+\}`).FindString(css)
	if strings.Contains(button, "opacity:") {
		t.Error("icon buttons must use muted color, not opacity")
	}
	if strings.Contains(css, ".lk ") || strings.Contains(css, ".l2 ") {
		t.Error("explorer styling must not depend on mockup look classes")
	}
}

// TestFilesExplorerGitMarkTracks pins the row-1 track of the git mark in the
// two grid views, at every Details breakpoint.
func TestFilesExplorerGitMarkTracks(t *testing.T) {
	css := mustAsset(t, "dashboard.css")
	for _, want := range []string{
		`.fcolumn .fentry { grid-template-columns: 18px minmax(0, 1fr) 14px 14px; border: 0; }`,
		`.fcolumn .fentry > .gmk { grid-column: 3; grid-row: 1; }`,
		`.fcolumn-chevron { display: inline-flex; grid-column: 4; grid-row: 1;`,
		`--dcols: 16px minmax(0, 1fr) 140px 76px 84px 14px; }`,
		`--dcols: 16px minmax(0, 1fr) 138px 50px 68px 14px; }`,
		`--dcols: 16px minmax(0, 1fr) 138px 68px 14px; }`,
		`--dcols: 16px minmax(0, 1fr) 68px 14px; }`,
		`.fdirectory[data-view="details"] .fentry > .gmk { grid-column: -2; grid-row: 1; }`,
		`.fcolumn .fentry > .gmk, .fdirectory[data-view="details"] .fentry > .gmk { padding-left: 0; justify-self: end; }`,
	} {
		if !strings.Contains(css, want) {
			t.Errorf("stylesheet lacks %q", want)
		}
	}
}

func TestFilesExplorerColumnLayout(t *testing.T) {
	css := mustAsset(t, "dashboard.css")
	for _, want := range []string{
		`.fworkspace[data-view="column"] { grid-template-columns: minmax(0, 1fr); }`,
		`.fworkspace[data-view="column"] > .ftree { display: none; }`,
		`.fdirectory[data-view="column"] { display: flex; padding: 0; overflow-x: auto; overflow-y: hidden; }`,
		`.fcolumn { flex: 0 0 224px; box-sizing: border-box; min-width: 0; overflow-y: auto;`,
	} {
		if !strings.Contains(css, want) {
			t.Errorf("column view stylesheet lacks %q", want)
		}
	}
}
