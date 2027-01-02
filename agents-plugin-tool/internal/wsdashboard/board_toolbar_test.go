package wsdashboard

import (
	"regexp"
	"strings"
	"testing"
)

func TestBoardToolbarBackdrop(t *testing.T) {
	css := mustAsset(t, "dashboard.css")
	rule := regexp.MustCompile(`(?s)\.board-toolbar\[data-floating\] \.board-toolbar-face::before\s*\{([^}]+)\}`).FindStringSubmatch(css)
	if len(rule) != 2 {
		t.Fatal("floating toolbar needs an opaque top-gap backing attached to its compact face")
	}
	// The positioned face, not the taller reserved slot, bounds the backing's
	// zero bottom inset. Keep the upward mask without intercepting pointers.
	face := regexp.MustCompile(`(?s)\.board-toolbar-face\s*\{([^}]+)\}`).FindStringSubmatch(css)
	if len(face) != 2 || !strings.Contains(face[1], "position: relative") {
		t.Fatal("backing must be positioned relative to the compact face")
	}
	if regexp.MustCompile(`\.board-toolbar\[data-floating\]::before\s*\{`).MatchString(css) {
		t.Error("reserved toolbar slot must not paint a backing below the face")
	}
	for _, want := range []string{"position: absolute", "inset: calc(-12px - var(--toolbar-top, 0px)) 0 0", "background: var(--wb-bg)", "z-index: -1", "pointer-events: none"} {
		if !strings.Contains(rule[1], want) {
			t.Errorf("backdrop missing %q", want)
		}
	}
}

func TestToolbarPageActionHooks(t *testing.T) {
	js := mustAsset(t, "dashboard.js")
	for _, want := range []string{
		// The download saves the session board's zip; worktree pages have no session board.
		`download: worktree ? null : function () {`,
		`a.href = "/s/" + rid + "/board.zip"; a.download = "";`,
		// Worktree pages carry their own Files pane, so their toolbar omits the files sheet (d384c5136).
		`files: worktree ? null : filesSheet`,
		`stageFill: toggleStageFill`,
		`filesTab = createFiles(fpane, chead && chead.querySelector(".fsum"), false)`,
		`var sheetInstance = null`,
		`if (!sheetInstance) sheetInstance = createFiles(sheet, null, true)`,
		`if (sheetInstance) { sheetInstance.cancelPreview(); sheetInstance.hidden(); }`,
		`load("ws.dashboard.toolbar." + k)`,
		`save("ws.dashboard.toolbar." + k, v)`,
		`if (fs !== filesSeen && filesTab)`,
		`var notifyFiles = filesTab;`,
		`if (phased) sessionRaf(function () { if (fs) notifyFiles.shown(); else notifyFiles.hidden(); }, "notifyFiles");`,
		`else if (fs) notifyFiles.shown();`,
		`else notifyFiles.hidden();`,
		`local: function () { return root.hasAttribute("data-sysopen"); }`,
	} {
		if !strings.Contains(js, want) {
			t.Errorf("missing toolbar page hook %s", want)
		}
	}
	morph := regexp.MustCompile(`(?s)\n  function morphBoard\([^)]*\) \{.*?\n  \}\n`).FindString(js)
	if morph == "" {
		t.Fatal("dashboard.js has no morphBoard to carry the closed-page remainder hook")
	}
	rest := strings.Join(strings.Fields(morph), " ")
	for _, step := range []string{
		`var left = Math.max(0, (+more.getAttribute("data-closed-more") || 0) - count)`,
		`tail.setAttribute("data-closed-more", String(left))`,
	} {
		_, after, ok := strings.Cut(rest, step)
		if !ok {
			t.Fatalf("closed-page remainder missing or out of order: %s", step)
		}
		rest = after
	}
	// The live column tabs (#ctabs) are retired: the conversation gallery's
	// strip selects terminals and files, so no click handler reads them.
	if strings.Contains(js, `#ctabs [data-ctab]`) {
		t.Error("retired #ctabs click handler is still wired")
	}
}
