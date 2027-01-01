//go:build browser

package wsdashboard

import (
	"encoding/json"
	"testing"
)

func TestBoardModeWidthsSurviveOtherModeSaves(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	data, err := dashboardTestAsset("assets/cards.js")
	if err != nil {
		t.Fatal(err)
	}
	src, _ := json.Marshal(string(data))
	runNode(t, "board mode widths", "var CARDS = "+string(src)+";\n"+cardsDOM+`
var store = {}, A;
function served() { A = topic("a", 300); return [A, reply()]; }
function width() { return page.doc.documentElement.style.props["--bgal-w"] || null; }
function saved() { return store["ws.dashboard.bgal.w"] || null; }
function drag(edge, by) {
  function ev(x) { return { button: 0, clientX: x, pointerId: 1, preventDefault: function () {} }; }
  edge.fire("pointerdown", ev(1000)); edge.fire("pointermove", ev(1000 + by)); edge.fire("pointerup", ev(1000 + by));
}
boot(store, served, {wide: true});
page.col.getBoundingClientRect = function () { return {width: 540}; };
drag(page.col.querySelector(".bp-edge"), -80);
check("board-only drag persists global --bgal-w", [width(), saved()], ["620px", "620"]);
boot(store, served, {wide: true, split: true});
check("switching to live restores the same global --bgal-w", [width(), saved()], ["620px", "620"]);
clickPin(A);
check("pinning in live mode preserves --bgal-w", [width(), saved()], ["620px", "620"]);
page.col.getBoundingClientRect = function () { return {width: 620}; };
drag(page.col.querySelector(".bp-edge"), 120);
check("live drag updates global --bgal-w", [width(), saved()], ["500px", "500"]);
boot(store, served, {wide: true});
check("board reload restores updated global --bgal-w", width(), "500px");
page.col.querySelector(".bp-edge").fire("dblclick", {});
check("dblclick resets global --bgal-w to 540px", [width(), saved()], ["540px", "540"]);
process.stdout.write(bad.join("\n"));
`)
}

// TestBoardPinnedClosedPagesCount pins the closed pages' show-more index
// under pins (dashboard.js morphBoard with cards.js, executed under node
// over the minimal DOM when node is installed): a topic pinned out of a
// fetched closed page leaves a slot there, and a pinned closed topic that a
// newly closed one pushes past the cap stays in the pin list with a slot
// at the pages' head, so the next page starts where the server's index
// does, neither skipping a topic nor showing one twice.
func TestBoardPinnedClosedPagesCount(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	cards, err := dashboardTestAsset("assets/cards.js")
	if err != nil {
		t.Fatal(err)
	}
	src := dashboardFuncs(t, "openKey", "restoreOpenOne", "restoreOpen", "forgetOpen", "topicKey", "topicSeen", "holdEcho", "morphBoard", "boardSheetGraftable", "frameKeep", "frameKept", "frameChain", "frameGraftable", "frameGrafts", "settleMoves", "keepTopicHead", "frameGraft", "isFold", "foldOpen", "setFoldOpen", "wbPanelApi")
	lit, err := json.Marshal(string(cards))
	if err != nil {
		t.Fatal(err)
	}
	runNode(t, "pinned closed pages count", "var CARDS = "+string(lit)+";\n"+cardsDOM+`
var boardSwapGen = 0;
// Browser APIs used by keepTopicHead during the real morph.
Object.defineProperty(El.prototype, "attributes", { get: function () {
  var self = this; return Object.keys(this.attrs).map(function (name) { return { name: name, value: self.attrs[name] }; });
} });
El.prototype.replaceChild = function (next, old) { this.insertBefore(next, old); this.removeChild(old); return old; };
var window = {}, doc = null, openState = {}, boardSeen = {};
function q(sel, el) { try { return el.querySelectorAll(sel); } catch (e) { return []; } }
function frag(nodes) { return { childNodes: nodes }; }
function boardNodes(input) { return frag(input).childNodes; }
function isPeer() { return false; }
function isPanel() { return false; }
`+src+`
function served(closed) { return [topic("A", 500)].concat(closed.map(function (n) { return topic(n, 0, true); })).concat([more(1, 5), reply()]); }
function start() {
  var first;
  boot({}, function () { first = served(["X"]); return first; });
  window.WsCards = page.W; doc = page.doc;
  first.forEach(function (n) { var k = topicKey(n); if (k !== null) boardSeen["t:" + k] = n.outerHTML; });
  // "show more" fetched the page from index 1: Y and Z, then more from 3.
  var btn = page.board.querySelector("button.closed-more");
  var p = mk("div.closed-page", {}, [topic("Y", 0, true), topic("Z", 0, true), more(3, 3)]);
  page.board.insertBefore(p, btn);
  page.board.removeChild(btn);
  return p;
}
function tail() { var b = page.board.querySelectorAll("button.closed-more"); return b.length ? b[b.length - 1].getAttribute("data-closed-next") : null; }

var p = start();
morphBoard(page.board, served(["X"]));
check("with nothing pinned the pages count on from the board's control", tail(), "3");
check("landed morph maintains remainder and total", [page.board.querySelector("button.closed-more").getAttribute("data-closed-more"), toolbarCounts()], ["3", "open 1 · closed 6"]);
clickPin(p.querySelector('section.topic[data-topic="Y"]'));
check("a topic pinned out of a page leaves a slot there", [pinsOf(), p.querySelectorAll(".closed-slot").map(function (s) { return s.getAttribute("data-slot"); })], [["Y/c"], ["Y"]]);
morphBoard(page.board, served(["X"]));
check("the slot counts as the topic did", tail(), "3");

p = start();
clickPin(page.board.querySelector('section.topic[data-topic="X"]'));
morphBoard(page.board, served(["W"]));
check("a pinned closed topic pushed past the cap stays pinned", pinsOf(), ["X/c"]);
check("and a slot at the pages' head counts it", [p.firstChild.getAttribute("data-slot"), tail()], ["X", "4"]);
morphBoard(page.board, served(["W"]));
check("a later swap counts it once", [p.querySelectorAll(".closed-slot").length, tail()], [1, "4"]);
check("pinned slots consume remainder without counting as shown topics", [page.board.querySelector("button.closed-more").getAttribute("data-closed-more"), toolbarCounts()], ["2", "open 1 · closed 6"]);
process.stdout.write(bad.join("\n"));
`)
}

// TestFilesToolbarSheet keeps the page-owned explorer separate from the tab
// through the shared sheet lifecycle, board swaps and card/preview reveal.
func TestFilesToolbarSheet(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	cards, _ := json.Marshal(mustAsset(t, "cards.js"))
	runNode(t, "Files toolbar sheet", "var CARDS = "+string(cards)+";\n"+cardsDOM+`
El.prototype.focus = function () { this.ownerDocument.activeElement = this; };
var notices = 0, A, owner = { el: null, shown: function () { notices++; }, hidden: function () { notices++; } };
boot({}, function () { A = topic("a", 300); return [A]; }, { toolbar: { files: owner } });
var grid = page.doc.body.appendChild(mk("div", { "data-tab": "board", "data-ctab": "convo" }));
var slot = grid.appendChild(mk("span.fsum")), root = slot.appendChild(mk("span.froot"));
var tab = grid.appendChild(mk("section.fpane", { id: "files" }));
var pane = owner.el = page.doc.body.appendChild(mk("section.fpane", { id: "toolbar-files" }, [mk("div.fhd"), mk("input.fq"), mk("div.ftree")]));
pane.hidden = true;
page.doc.querySelector = function (s) { return s === "#chead .fsum" ? slot : null; };
var filter = pane.querySelector(".fq"), tree = pane.querySelector(".ftree"), bar = page.W.toolbar(), btn = bar.querySelector(".board-files");
filter.value = "keep query"; tree.scrollTop = 73;
function toggle() { btn.fire("click", {}); }
function esc(consumed) {
  var e = { key: "Escape", defaultPrevented: !!consumed, preventDefault: function () { this.defaultPrevented = true; } };
  page.doc.listeners.keydown.forEach(function (f) { f(e); });
  return e.defaultPrevented;
}
function state() { return [pane.hasAttribute("data-max"), btn.getAttribute("aria-expanded"), !!bar.hasAttribute("data-files")]; }
toggle();
check("Files toggles its owned explorer into the shared sheet", [state(), pane.hidden], [[true, "true", true], false]);
check("opening focuses search without borrowing the tab or root label", [page.doc.activeElement === filter, root.parentNode === slot, tab.parentNode === grid, pane.parentNode === page.doc.body], [true, true, true, true]);
check("no tab switch", [grid.getAttribute("data-tab"), grid.getAttribute("data-ctab")], ["board", "convo"]);
swap([A, topic("b", 400)]);
check("a board swap does not mistake Files for a removed topic", state(), [true, "true", true]);
esc(true);
check("consumed Escape does not close the sheet", state(), [true, "true", true]);
toggle();
check("second click closes", state(), [false, "false", false]);
check("dismissal hides its owner and returns focus without rebuilding state", [root.parentNode === slot, pane.hidden, page.doc.activeElement === btn, pane.querySelector(".fq") === filter, filter.value, tree.scrollTop, notices], [true, true, true, true, "keep query", 73, 2]);
toggle(); esc(false);
check("unconsumed Escape dismisses and returns focus", [state(), page.doc.activeElement === btn], [[false, "false", false], true]);
page.board.fire("click", { target: A.querySelector(".d-max"), preventDefault: function () {} });
toggle();
check("Files replaces another maximized sheet", [pane.hasAttribute("data-max"), A.hasAttribute("data-max")], [true, false]);
page.board.fire("click", { target: A.querySelector(".d-max"), preventDefault: function () {} });
check("another sheet replaces Files without moving its label", [pane.hasAttribute("data-max"), A.hasAttribute("data-max"), root.parentNode === slot, pane.hidden], [false, true, true, true]);
toggle();
var c = page.W.open("k", { name: "preview" }); c.show();
check("preview reveal dismisses Files instead of hiding the preview behind it", state(), [false, "false", false]);
grid.setAttribute("data-ctab", "files"); toggle(); esc(false);
check("existing Files-tab access remains selected on dismissal", [grid.getAttribute("data-ctab"), tab.parentNode === grid, root.parentNode === slot], ["files", true, true]);
process.stdout.write(bad.join("\n"));
`)
}

// TestBoardSheet draws a topic and a topic's panel large through the card
// framework's maximize sheet (cards.js), executed under node when it is
// installed: a topic's maximize button marks the topic large over the
// shared scrim; a board update that brings the topic as a new section, or
// grafts the new bar into the old one, draws it large there; one thing is
// large at a time, a card, a topic, or a panel; the back button, Escape,
// and the scrim restore it; a panel's buttons never fold it, a
// closed panel opens as it grows, its entry keeps its place meanwhile, and a
// panel's head click is left to the whiteboard's disclosure (stream-panels.js);
// a large node the board stops serving takes the scrim with it.
func TestBoardSheet(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	data, err := dashboardTestAsset("assets/cards.js")
	if err != nil {
		t.Fatal(err)
	}
	src, err := json.Marshal(string(data))
	if err != nil {
		t.Fatal(err)
	}
	runNode(t, "board sheet", "var CARDS = "+string(src)+";\n"+cardsDOM+`
var store = {}, A, B;
function panel(key) {
  var tools = mk("span.entry-panel-tools", {}, [mk("button.ibtn.d-max"), mk("button.ibtn.d-min"), mk("button.pchev")]);
  return mk("article.wb-entry", {}, [mk("div.entry-panel", { "data-key": key }, [mk("button.entry-panel-head", {}, [mk("span.pmeta")]), tools, mk("div.doc-body.entry-body")])]);
}
function served() { A = topic("a", 300); B = topic("b", 200); B.appendChild(panel("entry:p1")); return [A, B, reply()]; }
boot(store, served);
function btn(t, cls) { return t.querySelector(".tbar ." + cls); }
function pbtn(t, cls) { return t.querySelector(".entry-panel > .entry-panel-tools > ." + cls); }
function ev(target) { return { target: target, prevented: false, preventDefault: function () { this.prevented = true; } }; }
function click(b) { var e = ev(b); (b.closest("aside") || page.board).fire("click", e); return e; }
function scrims() { return page.doc.body.children.filter(function (n) { return n.classList.contains("bc-scrim") && !n.hidden; }).length; }
function esc() { var e = { key: "Escape", defaultPrevented: false, preventDefault: function () { this.defaultPrevented = true; } }; page.doc.listeners.keydown.forEach(function (fn) { fn(e); }); }
function large() { return page.board.querySelectorAll("[data-max]").map(function (n) { return n.getAttribute("data-topic") || n.getAttribute("data-key") || "card"; }); }

click(btn(A, "d-max"));
check("a topic's maximize button draws it large over the scrim", [large(), scrims()], [["a"], 1]);
var A2 = topic("a", 400);
swap([A2, B, reply()]);
check("a board update that brings the topic anew draws the new section large", [large(), scrims(), A.hasAttribute("data-max")], [["a"], 1, false]);
var A3 = topic("a", 500), oldHead = A2.querySelector(".tophead");
swap([A3, B, reply()], function (p) {
  // The frame graft keeps the old section, taking the new one's attributes and head.
  A2.removeAttribute("data-max"); A2.removeChild(oldHead); A2.insertBefore(A3.querySelector(".tophead"), A2.firstChild);
  p.board[p.board.indexOf(A3)] = A2;
});
check("a grafted update keeps the old section large, with its buttons", [large(), !!btn(A2, "d-min"), scrims()], [["a"], true, 1]);
click(btn(A2, "d-min"));
check("the back button restores it and hides the scrim", [large(), scrims()], [[], 0]);

var d = B.querySelector("div.entry-panel"), e = click(pbtn(B, "d-max"));
check("a panel's maximize button opens and draws it large without folding it", [large(), d.hasAttribute("data-open"), e.prevented, scrims()], [["entry:p1"], true, true, 1]);
check("its entry keeps its place", d.parentNode.style.height, "0px");
check("its head click stays with the whiteboard's disclosure while large", [click(d.querySelector(".entry-panel-head")).prevented, d.hasAttribute("data-open")], [false, true]);
click(btn(A2, "d-max"));
check("maximizing a topic restores the panel: one is large at a time", [large(), d.parentNode.style.height, scrims()], [["a"], "", 1]);
var c = page.W.open("k", { name: "K" });
c.maxBtn.fire("click");
check("maximizing a card restores the topic", [large(), scrims()], [["card"], 1]);
click(pbtn(B, "d-max"));
check("maximizing a panel restores the card", [large(), c.el.hasAttribute("data-max")], [["entry:p1"], false]);
esc();
check("Escape restores the panel", [large(), scrims()], [[], 0]);
check("a restored panel's head click stays there too", click(d.querySelector(".entry-panel-head")).prevented, false);

click(btn(A2, "d-max"));
page.doc.body.children.filter(function (n) { return n.classList.contains("bc-scrim"); })[0].fire("click", ev(null));
check("the scrim restores the topic", [large(), scrims()], [[], 0]);
click(btn(A2, "d-max"));
swap([B, reply()]);
check("a large topic the board no longer serves takes the scrim with it", [large(), scrims()], [[], 0]);
process.stdout.write(bad.join("\n"));
`)
}

// TestFullscreenPanelWidth exercises the shared transient width state through
// actual cards, topics, entry panels, Files and live renderer replacements.
func TestFullscreenPanelWidth(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	cards, _ := json.Marshal(mustAsset(t, "cards.js"))
	runNode(t, "fullscreen panel width", "var CARDS = "+string(cards)+";\n"+cardsDOM+`
var A, panel, owner = { el: null, shown: function () {}, hidden: function () {} }, store = {};
function served() {
  A = topic("A", 100);
  panel = mk("div.entry-panel", { "data-key": "entry:p1" }, [mk("button.entry-panel-head"), mk("span.entry-panel-tools", {}, [mk("button.d-max"), mk("button.d-min"), mk("button.pchev")]), mk("div", { "data-kind": "diff" })]);
  A.appendChild(mk("article.wb-entry", { "data-kind": "panel" }, [panel]));
  return [A];
}
boot(store, served, { wide: true, toolbar: { files: owner } });
El.prototype.focus = function () { this.ownerDocument.activeElement = this; };
var sized = 0;
["preview", "terminal", "web", "approval", "system", "other"].forEach(function (kind) {
  page.W.register(kind, { open: function () {}, sized: function () { sized++; } });
});
function resize(w) { page.win.innerWidth = w; (page.win.listeners.resize || []).forEach(function (fn) { fn(); }); }
function click(n) { page.board.fire("click", { target: n, preventDefault: function () {} }); }
function inset(n) { return n.style.props["--sheet-inset"]; }
function widthBtn(n) { return n.querySelector(".sheet-width"); }
function toggle(n) { widthBtn(n).fire("click", { preventDefault: function () {} }); }
function closeCard(c) { c.minBtn.fire("click"); }
function card(kind, semantic) { var c = page.W.open(kind, {}); if (semantic) c.el.setAttribute("data-preview-kind", semantic); return c; }
resize(2400);
// The preview renderer exposes text responses as code, and prose as markdown.
[["markdown", 1280], ["code", 1440], ["diff", 1760], ["frame", 1600], ["image", 1600], ["video", 1600], ["unknown", 1920]].forEach(function (item) {
  var c = card("preview", item[0]); c.body.appendChild(mk("div", { "data-kind": "diff" })); c.maxBtn.fire("click");
  check(item[0] + " uses owning renderer, not nested content", inset(c.el), ((2400 - item[1]) / 2) + "px");
  check("effective extension is offered", widthBtn(c.el).hidden, false);
  toggle(c.el);
  check("extension exceeds 1920 cap and exposes next action", [inset(c.el), widthBtn(c.el).getAttribute("aria-pressed"), widthBtn(c.el).title], ["16px", "true", "js.card.width.normal"]);
  toggle(c.el);
  check("same toggle restores width without leaving sheet", [inset(c.el), c.el.hasAttribute("data-max"), widthBtn(c.el).getAttribute("aria-pressed"), widthBtn(c.el).title], [((2400 - item[1]) / 2) + "px", true, "false", "js.card.width.extend"]);
  toggle(c.el); closeCard(c);
  check("minimize discards width and toggle", [inset(c.el), widthBtn(c.el)], [undefined, null]);
  c.maxBtn.fire("click"); check("reopen is normal", widthBtn(c.el).getAttribute("aria-pressed"), "false"); closeCard(c);
});
[["web", 1600], ["approval", 1024], ["system", 1024], ["other", 1920]].forEach(function (item) {
  var c = card(item[0]); c.maxBtn.fire("click"); check(item[0], inset(c.el), ((2400 - item[1]) / 2) + "px"); closeCard(c);
});
var term = card("terminal"), reads = 0, span = 812;
page.board.getBoundingClientRect = function () { reads++; return { width: span }; };
term.maxBtn.fire("click"); var initialReads = reads;
check("Terminal captures board column", inset(term.el), "794px");
span = 1111; resize(1000); resize(2400);
check("resize never remeasures owning column", [inset(term.el), reads], ["794px", initialReads]);
closeCard(term); term.pin(true);
page.col.querySelector(".gal-viewport").getBoundingClientRect = function () { return { width: 620 }; };
term.maxBtn.fire("click"); check("docked Terminal captures the gallery's viewport", inset(term.el), "890px"); closeCard(term);
term.pin(false); span = 0; term.maxBtn.fire("click"); check("Terminal fallback is 960", inset(term.el), "720px"); closeCard(term);
span = 2600; term.maxBtn.fire("click"); check("column snapshot also has 1920 cap", inset(term.el), "240px"); closeCard(term);
var convo = page.doc.body.appendChild(mk("div", { id: "convo" }));
convo.getBoundingClientRect = function () { return { left: 16, right: 1116, width: 1100 }; };
var bcol = page.doc.body.appendChild(mk("div", { id: "bcol" })), bcolRect = { left: 1130, right: 2384, width: 1254 };
bcol.getBoundingClientRect = function () { return bcolRect; };
function sides(n) { return [n.style.props["--sheet-left"], n.style.props["--sheet-right"]]; }
owner.el = page.doc.body.appendChild(mk("section.fpane", {}, [mk("input.fq")]));
var files = page.W.toolbar().querySelector(".board-files"); files.fire("click", {});
check("Files spans the main (board) column", [inset(owner.el), sides(owner.el)], ["573px", ["1130px", "16px"]]);
var filesWidthBtn = page.W.toolbar().querySelector(".sheet-width");
filesWidthBtn.fire("click", { preventDefault: function () {} }); resize(1000); resize(2400);
check("Files extend ignores the column", [inset(owner.el), sides(owner.el)], ["16px", [undefined, undefined]]);
filesWidthBtn.fire("click", { preventDefault: function () {} });
bcolRect = { left: 1200, right: 2384, width: 1184 }; resize(2400);
check("Files follows its column across resizes", [inset(owner.el), sides(owner.el)], ["608px", ["1200px", "16px"]]);
files.fire("click", {}); bcolRect = { left: 0, right: 0, width: 0 }; files.fire("click", {});
check("Files falls back to the conversation where the board is hidden", [inset(owner.el), sides(owner.el)], ["650px", ["16px", "1284px"]]);
files.fire("click", {}); convo.getBoundingClientRect = function () { return { width: 0 }; }; files.fire("click", {});
check("Files fallback is 1280 and resets on close", [inset(owner.el), sides(owner.el), page.W.toolbar().querySelector(".sheet-width").getAttribute("aria-pressed")], ["560px", [undefined, undefined], "false"]);
files.fire("click", {});
click(A.querySelector(".d-max")); check("topic outranks nested diff", inset(A), "480px"); toggle(A);
var A2 = topic("A", 200); swap([A2]);
check("live replacement keeps width state on the new owner", [inset(A), inset(A2), widthBtn(A2).getAttribute("aria-pressed")], [undefined, "16px", "true"]);
click(A2.querySelector(".d-min"));
swap(served()); click(panel.querySelector(".d-max"));
check("panel category outranks nested diff", inset(panel), "480px");
var child = panel.children[panel.children.length - 1]; toggle(panel); resize(640);
check("mobile hides ineffective extension", [widthBtn(panel).hidden, panel.hasAttribute("data-max")], [true, true]);
resize(1280); check("wide but clamped hides ineffective extension", widthBtn(panel).hidden, true);
resize(1900); check("resize keeps node/disclosure while exposing extension", [widthBtn(panel).hidden, panel.children[panel.children.length - 1] === child, panel.hasAttribute("data-open")], [false, true, true]);
click(panel.querySelector(".d-min"));
var p = card("preview", "unknown"); p.maxBtn.fire("click"); p.el.setAttribute("data-preview-kind", "markdown"); p.paint();
check("late preview renderer identity sizes an already open sheet", inset(p.el), "310px"); closeCard(p);
resize(2400);
var remembered = page.W.open("k", { name: "reload" }); remembered.maxBtn.fire("click"); toggle(remembered.el);
check("storage excludes sheet geometry", /normalWidth|extended|sheet-inset/.test(store.cards), false);
boot(store, served); var restored = page.W.list("k")[0]; restored.maxBtn.fire("click");
check("reload does not remember extension", widthBtn(restored.el).getAttribute("aria-pressed"), "false");
process.stdout.write(bad.join("\n"));
`)
}

// TestBoardJSONReplacedTopic pins when a board JSON update must place its topics
// again although their order stands: a topic closed, reopened or gained its
// first entry. Any other change of the topic's shell leaves the cards alone.
func TestBoardJSONReplacedTopic(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	src := dashboardFuncs(t, "boardJsonReplaced")
	runNode(t, "board JSON replaced topic", cardsDOM+src+`
page = { doc: new Doc() };
var live, next, reads;
function boardJsonSection() { return live; }
var boardJsonCtrl = { topicShell: function () { reads++; return next; } };
function projection(ref) { return { root: "topic", nodes: { topic: { ref: ref } } }; }
function html(cls, attrs) { return '<section class="' + cls + '" id="t" data-topic="a &#34; data-order-seq="' + attrs + '><div data-order-seq="99"></div></section>'; }
function replaced(cls, attrs, o) {
  o = o || {};
  reads = 0; next = html(cls, attrs);
  return boardJsonReplaced("a", { projections: { a: projection(o.ref || "new") }, hashes: { a: o.th || "2" } }, { projections: { a: projection("old") } });
}
live = topic("a", 300, false, { seq: 3 }); live.setAttribute("data-th", "1");
var same = ' data-order-seq="3" data-order-at="300"';
check("a state change stays", replaced("topic quiet", same + ' data-state="researching"'), false);
check("a reopen", replaced("topic", ' data-order-seq="4" data-order-at="400"'), true);
check("a reopen at the same time", replaced("topic", ' data-order-seq="4" data-order-at="300"'), true);
check("a corrected time", replaced("topic", ' data-order-seq="3" data-order-at="301"'), true);
check("a close", replaced("topic closed", same), true);
check("lost attributes", replaced("topic", ""), true);
check("an unchanged shell is not read", [replaced("topic", "", { ref: "old" }), reads], [false, 0]);
check("nor is a topic already shown", [replaced("topic", "", { th: "1" }), reads], [false, 0]);
live = topic("a", 0); live.setAttribute("data-th", "1");
check("a first entry", replaced("topic", same), true);
check("still no entry", replaced("topic", ""), false);
live = null;
check("a topic not mounted yet", replaced("topic", same), false);
process.stdout.write(bad.join("\n"));
`)
}
