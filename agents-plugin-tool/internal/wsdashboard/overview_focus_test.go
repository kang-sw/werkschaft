package wsdashboard

import (
	"regexp"
	"strings"
	"testing"
)

// Roving keyboard navigation in Overview scrolls only the overlay's own scroll
// container (overlay.scroll), never #bcol or o.keep.
func TestOverviewKeyboardExposedViewport(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	js := mustAsset(t, "overview.js")
	var src strings.Builder
	for _, name := range []string{"revealOverlayCard", "rove", "key"} {
		pattern := `(?s)\n  function ` + name + `\([^\n]*\) \{.*?\n  \}\n`
		f := regexp.MustCompile(pattern).FindString(js)
		if f == "" {
			t.Fatalf("missing %s", name)
		}
		src.WriteString(f)
	}
	runNode(t, "overview exposed overlay keyboard viewport", `
var bad = [], on = true, rovedKey = null, kept = [];
function check(name, got, want) { if (JSON.stringify(got)!==JSON.stringify(want)) bad.push(name+": "+JSON.stringify(got)); }
var scrollBox = { scrollTop: 100, getBoundingClientRect: function () { return { top: 80, bottom: 380, height: 300 }; } };
function card(name, top) {
  return {
    name: name, top: top, attrs: { "data-ov-key": "t:" + name },
    getAttribute: function (k) { return k in this.attrs ? this.attrs[k] : null; },
    setAttribute: function (k, v) { this.attrs[k] = v; },
    getBoundingClientRect: function () { return { top: this.top, bottom: this.top + 48, height: 48 }; },
    focus: function () { doc.activeElement = this; }
  };
}
var list = [card("previous", 40), card("next", 200)];
var doc = { activeElement: list[1] };
var overlay = { scroll: scrollBox, cards: new Map([["t:previous", list[0]], ["t:next", list[1]]]) };
function overlayCards() { return list; }
function layer() { return "overview"; }
function classify() { return "item"; }
function swallow() {}
function canPreview() { return false; }
function previewKeepsKey() { return false; }
function exit() {}
function keep() { kept.push("keep"); }
`+src.String()+`
// ArrowUp to card above scrollBox top (40 < 80+8) scrolls overlay.scroll upward by 40 - 88 = -48.
key({ key: "ArrowUp", target: list[1] });
check("above overlay viewport scrolls overlay.scroll up", scrollBox.scrollTop, 52);
check("roving identity moves to previous", doc.activeElement === list[0], true);
check("board scroll keep is never called", kept, []);
// Already exposed card stays put.
list[1].top = 200;
key({ key: "ArrowDown", target: list[0] });
check("already exposed card leaves overlay.scrollTop unchanged", scrollBox.scrollTop, 52);
// Below overlay viewport (bottom 408 > 380-8=372) scrolls overlay.scroll down by +36.
list[1].top = 360;
doc.activeElement = list[0];
key({ key: "ArrowDown", target: list[0] });
check("below overlay viewport scrolls overlay.scroll down", scrollBox.scrollTop, 88);
check("board scroll keep still never called", kept, []);
process.stdout.write(bad.join("\n"));
`)
}

func TestOverviewDismissDoesNotTouchBoardScroll(t *testing.T) {
	js := mustAsset(t, "overview.js")
	for _, want := range []string{
		`if (!selKey) {`,
		`teardownPreview(samePreview ? { skipReconcile: true, keepLiveAttr: true } : undefined);`,
		`unmountOverlay();`,
		`root.removeAttribute("data-overview");`,
		`if (window.wbPill && window.wbPill.apply)`,
		`commitLand(selKey, done, options, liveKeep);`,
	} {
		if !strings.Contains(js, want) {
			t.Errorf("missing dismiss/commit contract %q", want)
		}
	}
	for _, retired := range []string{"motion(", "suspendForOverview", "resumeFromOverview", "spacer"} {
		if strings.Contains(js, retired) {
			t.Errorf("retired flow-switching helper %q must not remain in overview.js", retired)
		}
	}
}
