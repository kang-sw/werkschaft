//go:build browser

package wsdashboard

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

// TestGalleryLayoutModes runs the dynamic 4-band layout mapping (cards.js
// canFitFourCol + dashboard.js galMode + layout hook over WsGallery.layout)
// under node: the 3-column narrow view (34px rail strip over #bcol) holds
// until Band 4 opens the 4th column iff !tabs && vw >= 1600 && spare stage
// width fits a column as wide as the board (>= 2382px on default 5:7 live
// pages with the left rail open, >= 2094px with it collapsed, >= 2128px on
// 900px board-first pages).
func TestGalleryLayoutModes(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	js := mustAsset(t, "dashboard.js")
	cardsJS := mustAsset(t, "cards.js")
	mode := regexp.MustCompile(`(?s)\n  function galMode\(\) \{.*?\n  \}\n`).FindString(js)
	hook := regexp.MustCompile(`(?s)\n        layout: function \(s\) \{.*?\n        \},\n`).FindString(js)
	place := regexp.MustCompile(`\n        placeNarrow: [^\n]*,\n`).FindString(js)
	canFit := regexp.MustCompile(`(?s)\n  function canFitFourCol\(vw, tabs\) \{.*?\n  \}\n`).FindString(cardsJS)
	if mode == "" || hook == "" || place == "" || canFit == "" {
		t.Fatal("dashboard.js/cards.js holds no galMode / layout / placeNarrow / canFitFourCol")
	}
	for _, want := range []string{
		`if (PIN_WIDE && PIN_WIDE.addEventListener) PIN_WIDE.addEventListener("change", function () { window.WsCards.relayout(); });`,
		"host: dbody || doc.body, mode: galMode,",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("dashboard.js lacks %q", want)
		}
	}
	gallery, _ := json.Marshal(mustAsset(t, "gallery.js"))
	hook = strings.TrimSuffix(strings.TrimSpace(hook), ",")
	runNode(t, "gallery layout modes", "var GALLERY = "+string(gallery)+";\n"+`
var bad = [];
function check(what, got, want) { if (JSON.stringify(got) !== JSON.stringify(want)) bad.push(what + ": got " + JSON.stringify(got) + ", want " + JSON.stringify(want)); }
var w = {}; new Function("window", "module", GALLERY)(w, undefined); var G = w.WsGallery;
var attrs = {}, props = {}, rails = 0, placed = 0, width = 0, layoutKey = "auto";
var root = {
  hasAttribute: function (k) { return k in attrs; },
  getAttribute: function (k) { return k in attrs ? attrs[k] : null; },
  setAttribute: function (k, v) { attrs[k] = String(v); },
  removeAttribute: function (k) { delete attrs[k]; },
  style: {
    setProperty: function (k, v) { props[k] = String(v); },
    getPropertyValue: function (k) { return props[k] || ""; },
    removeProperty: function (k) { delete props[k]; }
  }
};
var grid = { getAttribute: function () { return layoutKey; } }, live = true, LAYOUT_KEY = "layout";
var CONVW_MIN = 320, SPLITB_MIN = 360, boardw = 0, convow = 0, board = null, opt = { split: {} };
function load() { return layoutKey; }
var galFrame = 0, galNarrow = false;
var window = { get innerWidth() { return width; } };
function railOpen() { rails++; }
function placeGallery() { placed++; }
function queueGallery() { galFrame = 1; placeGallery(); }
var cancels = 0;
function cancelGallery() { cancels++; galFrame = null; }
function readRailReserve() { return attrs["data-rail-collapsed"] === "true" ? 0 : (parseFloat(props["--rail-w"]) || 280) + 8; }
`+canFit+mode+`
var optLayout = { `+place+hook+` };
function at(px, pages, dragging, tabs) {
  width = px; layoutKey = tabs ? "tabs" : "auto";
  var m = galMode(), s = G.layout({ width: m.width, tabs: m.tabs, fourCol: canFitFourCol(m.width, m.tabs), pages: pages, dragging: dragging });
  s.pages = pages; s.dragging = dragging;
  optLayout.layout(s);
  return [attrs["data-gal"] || null, "data-pincol" in attrs, s.overlay];
}
check("Band 1 1599px, no page: always-open narrow view", at(1599, 0, false), ["narrow", false, false]);
check("Band 1 1599px, a page: the narrow view", at(1599, 1, false), ["narrow", false, false]);
check("Band 1 1599px, a drag with no page: the narrow rail", at(1599, 0, true), ["narrow", false, false]);
check("3-col 1600px, no page: stays the narrow view", at(1600, 0, false), ["narrow", false, false]);
check("3-col 1640px, a page: stays the narrow view", at(1640, 1, false), ["narrow", false, false]);
check("3-col 1920px, no page: stays the narrow view (no pincol)", at(1920, 0, false), ["narrow", false, false]);
check("3-col 2381px live default, rail open: no spare width yet", at(2381, 0, false), ["narrow", false, false]);
check("Band 4 2382px live default, rail open: 4-col gallery with pincol", at(2382, 0, false), ["col", true, false]);
check("Band 4 2560px live default, no page: 4-col gallery with pincol", at(2560, 0, false), ["col", true, false]);
check("Band 4 2560px live default, a page: 4-col gallery with pincol", at(2560, 1, false), ["col", true, false]);
check("Band 4 2560px, a drag with no page: stays in 4-col gallery", at(2560, 0, true), ["col", true, false]);
attrs["data-rail-collapsed"] = "true";
check("rail collapsed 2093px: still no spare width", at(2093, 0, false), ["narrow", false, false]);
check("rail collapsed 2094px: 4-col gallery with pincol", at(2094, 0, false), ["col", true, false]);
check("rail collapsed 1920px: stays the narrow view", at(1920, 0, false), ["narrow", false, false]);
delete attrs["data-rail-collapsed"];
check("rail expanded again 2094px: back to the narrow view", at(2094, 0, false), ["narrow", false, false]);
opt = { split: null }; board = null;
check("non-split 2127px rail open: no spare width", at(2127, 0, false), ["narrow", false, false]);
check("non-split 2128px rail open: 4-col", at(2128, 0, false), ["col", true, false]);
opt = { split: {} };
check("tabs at 2560px, no page: always-open narrow view", at(2560, 0, false, true), ["narrow", false, false]);
check("tabs at 2560px, a page: the narrow view", at(2560, 1, false, true), ["narrow", false, false]);
rails = 0; at(1400, 0, false); at(2560, 0, false); at(1400, 0, false);
check("each pincol transition closes the session rail overlay once", rails, 2);
placed = 0; at(1400, 0, false);
check("narrow places the gallery over the board column", [placed, galNarrow], [1, true]);
galNarrow = false; optLayout.placeNarrow(); // a swap clears the flag; the same shape skips layout()
check("placeNarrow resumes placing after a swap", [placed, galNarrow], [2, true]);
at(2560, 0, false);
check("wide stops placing the narrow overlay", galNarrow, false);
at(1400, 0, false); cancels = 0; at(2560, 0, false);
check("wide cancels the pending narrow placement", [cancels, galFrame], [1, null]);
process.stdout.write(bad.join("\n"));
`)
}

// TestBgalWidthContracts runs the Band 4 #bgal width expansion and dynamic
// viewport-clamp unit suite without a browser.
func TestBgalWidthContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/bgal-width.test.cjs")
}
