package wsdashboard

import (
	"regexp"
	"strings"
	"testing"
)

// The board swap captures before mutation, prepares inner scrollers and card
// layout, then closes its owner handles once after pending state publication.
// Generic numeric restoration never writes an owned scroller.
func TestBoardKeepWiring(t *testing.T) {
	data, err := dashboardTestAsset("assets/dashboard.js")
	if err != nil {
		t.Fatal(err)
	}
	js := string(data)
	swap := dashboardFuncs(t, "prepareSwap")
	order := []string{
		"boardUpdate = BoardScroll.beginUpdate(\"board\");",
		"var staged = boardStageInput(boardLatest.html || html, forceBoard);",
		"html = staged;",
		"var anchored = board ? anchorCards() : null;",
		"kept = board ? boardKeep() : null",
		"ins = morphBoard(el, html, boardPrev);",
		"window.wbHistory.sweep();",
		"window.wbHistory.restore(n, history);",
		"watchBoard(n);",
		"restoreScroll(scroll);",
		"anchorSettle(anchored);",
		"boardRecordPending(); boardPendingBadge(); boardHoldIndicators();",
		"if (kept) kept.h.apply();",
	}
	at := 0
	for _, s := range order {
		i := strings.Index(swap[at:], s)
		if i < 0 {
			t.Fatalf("swap lacks %q after offset %d", s, at)
		}
		at += i + len(s)
	}
	if !regexp.MustCompile(`(?s)var staged = boardStageInput\(boardLatest\.html \|\| html, forceBoard\);\s*if \(staged === null && typeof html === "string"\) \{[^{}]*boardLatest\.raw = html;[^{}]*boardRecordPending\(\); boardPendingBadge\(\);[^{}]*finish\(\);[^{}]*return;[^{}]*\}\s*html = staged;`).MatchString(swap) {
		t.Error("swap must preserve an unkeyable raw snapshot and record it pending before returning, then commit staged html")
	}
	stageInput := dashboardFuncs(t, "boardStageInput")
	if !regexp.MustCompile(`(?s)if \(forced && input && typeof input === "object" && input\.forced\) input\.forced = false;.*var prevBoardRelease = boardRelease;\s*boardRelease = true;\s*try \{\s*return boardWithSnap\(function \(\) \{ return boardStageSnap\(input\); \}\);\s*\}\s*finally \{\s*boardRelease = prevBoardRelease;\s*\}`).MatchString(stageInput) {
		t.Error("boardStageInput must consume forced flag and save/restore boardRelease in try/finally")
	}
	for _, finalizer := range []string{"if (kept && kept.h.end) kept.h.end();", "if (boardUpdate) BoardScroll.commitUpdate(boardUpdate);"} {
		if !strings.Contains(swap, finalizer) {
			t.Errorf("prepared swap lacks finalizer %s", finalizer)
		}
	}
	if strings.Count(swap, "kept.h.apply()") != 1 {
		t.Error("swap must apply its owner captures exactly once, outside animation setup")
	}
	for _, retired := range []string{"function boardAnchor(", "function boardKeepSettle(", "function boardView(", "function boardKept("} {
		if strings.Contains(js, retired) {
			t.Errorf("retired ordinary target selection remains: %s", retired)
		}
	}
	if !strings.Contains(js, "\n  boardBoxes().forEach(watchBoard);\n") ||
		!strings.Contains(js, "function decorateClosed(scope) {\n    watchBoard(scope);") ||
		!strings.Contains(js, "btn.parentNode.replaceChild(page, btn);") ||
		!strings.Contains(js, "scopes.forEach(decorateClosed);") {
		t.Error("initial and fetched board sections must remain watched")
	}
	for _, re := range []string{
		`(?s)\n  var modeHash = "", hiddenRegions = \{\}, treeRendered = null, entryRendered = null, panelRendered = null;\n.*?\n  function pageHidden\(\) \{ return docHidden\(\) \|\| shHidden; \}\n`,
		`(?s)function receiveRegion\(ev, railFlushed\) \{.*?\n      if \(pageHidden\(\)\) \{\s*var forceHeldBoard = ev\.name === "board" && \(ev\.forced \|\| hiddenRegions\.board\?\.forced\);\s*delete hiddenRegions\[ev\.name\];\s*hiddenRegions\[ev\.name\] = \{ hash: ev\.hash, html: ev\.html \};\s*if \(forceHeldBoard\) hiddenRegions\.board\.forced = true;`,
		`function showRegions\(\) \{\n    if \(typeof assetsSkewed !== "undefined" && assetsSkewed\) return;\n    if \(pageHidden\(\)\) \{ holdPendingRegions\(\); return; \}`,
	} {
		if !regexp.MustCompile(re).MatchString(js) {
			t.Errorf("dashboard.js does not match %s", re)
		}
	}
	if !strings.Contains(dashboardFuncs(t, "topicResized"), "s.wbScrollOwner") {
		t.Error("resize observer remains a competing writer on owned scrollers")
	}
}
