//go:build browser

package wsdashboard

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

// TestBoardGallery pins the paged docking gallery's DOM side (cards.js over
// gallery.js), the whole script executed under node over the minimal DOM:
// the stored record migrates into the gallery (flat pins one per page in
// pin order, the bare cards list of old, a gallery reconciled against flat
// pins a previous build rewrote) and every save dual-writes the flat pin
// orders beside it; the pin and unpin buttons dock on a new page before +
// (shown) and undock (an emptied page goes); a preview card's transient
// state ends through its kind's pinned hook; a docked topic's body is
// wrapped in its pane's scroller and unwrapped back to stock markup; the
// rail's dots are buttons (the narrow view's ⌂, a pane count per page, +)
// and a drag docks on +, appends on a page's dot, undocks on ⌂, and a
// dragged dot reorders the pages; on the page shown a pane's edge zone
// splits it and a docked pane's center swaps the two, a split holds a
// divider whose keys and double click set its ratio; activate shows a
// node's page; and
// neither a page switch, a width crossing nor a board morph moves a
// docked unit's node.
func TestBoardGallery(t *testing.T) {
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
	if !strings.Contains(mustAsset(t, "preview.js"), "pinned: function (card) { card.preview = false; changed(card); }") {
		t.Error("preview.js no longer ends a preview's transient state through its pinned hook")
	}
	runNode(t, "board gallery", "var CARDS = "+string(src)+";\n"+cardsDOM+`
function rec() { return JSON.parse(page.store.cards); }
function leavesOf(g) { return g.pages.map(function (p) { return page.G.leaves(p.root); }); }
function dots() { return page.W.gallery().querySelectorAll(".gal-dot"); }
function dotTexts() { return dots().map(function (b) { return [b.getAttribute("data-pos"), b.getAttribute("data-sys") ? "sys:" + b.getAttribute("data-sys") : (b.classList.contains("empty") ? "+" : b.getAttribute("data-count") || b.textContent), b.classList.contains("active")]; }); }
function shown() { var a = page.W.gallery().querySelectorAll(".gal-page").filter(function (p) { return p.hasAttribute("data-active"); }); return a.map(function (p) { return p.getAttribute("data-page"); }); }
function pageIds() { return galOf().pages.map(function (p) { return p.id; }); }
function clickDot(pos) { var b = dots().filter(function (d) { return d.getAttribute("data-pos") === String(pos); })[0]; page.W.gallery().querySelector(".gal-dots").fire("click", { target: b }); }

// Migration: flat pins, one page each in pin order, the flat orders kept.
var store = { cards: JSON.stringify({ cards: [{ id: "c1", kind: "k", pinned: 3, at: 1, data: { name: "One" } }, { id: "c2", kind: "k", pinned: 0, at: 2, data: { name: "Two" } }], topics: [{ n: "a", p: 1, a: 0, b: 0 }, { n: "b", p: 2, a: 0, b: 0 }] }) };
boot(store, function () { return [topic("a", 300), topic("b", 200), topic("c", 100), reply()]; });
// A user save materializes the repaired record; mounting itself is read-only.
page.W.list()[0].save();
check("flat pins migrate one per page in pin order", leavesOf(galOf()), [["t:a"], ["t:b"], ["c:c1"]]);
check("the pages show them in that order", pagesOf(), [["a"], ["b"], ["One"]]);
check("the flat orders are dual-written as the gallery's", [rec().topics.map(function (r) { return [r.n, r.p]; }), rec().cards.map(function (c) { return [c.id, c.pinned]; })], [[["a", 1], ["b", 2]], [["c1", 3], ["c2", 0]]]);
// A previous build that rewrote the record: a cleared pin leaves its page,
// a new flat pin gets one of its own, a deleted item's leaf goes.
var g = galOf(); g.pages.push({ id: "gone", root: { card: "zz" } });
var r = rec(); r.gallery = g; r.topics = r.topics.filter(function (t) { return t.n !== "a"; }); r.cards[1].pinned = 9;
store = { cards: JSON.stringify(r) };
boot(store, function () { return [topic("a", 300), topic("b", 200), reply()]; });
// A user save materializes the repaired record; mounting itself is read-only.
page.W.list()[0].save();
check("reconcile: a cleared pin and a deleted item leave, a new flat pin is appended", leavesOf(galOf()), [["t:b"], ["c:c1"], ["c:c2"]]);
check("and the orders follow", [rec().topics.map(function (r) { return [r.n, r.p]; }), rec().cards.map(function (c) { return [c.id, c.pinned]; })], [[["b", 1]], [["c1", 2], ["c2", 3]]]);
// The bare cards list of old.
store = { cards: JSON.stringify([{ id: "o1", kind: "k", pinned: 2, at: 1, data: { name: "Old" } }, { id: "o2", kind: "k", pinned: 1, at: 1, data: { name: "Older" } }]) };
boot(store, function () { return [topic("a", 300), reply()]; });
// A user save materializes the repaired record; mounting itself is read-only.
page.W.list()[0].save();
check("a bare cards list migrates in pin order", [leavesOf(galOf()), rec().cards.map(function (c) { return c.pinned; })], [[["c:o2"], ["c:o1"]], [2, 1]]);

// The pin and unpin buttons.
store = {};
var A, B;
boot(store, function () { A = topic("a", 300); B = topic("b", 200); return [A, B, reply()]; }, { kinds: ["preview"] });
check("narrow, nothing docked: always-open rail with home, +, separator, and 3 system pages", [page.W.gallery().hidden, dotTexts()], [false, [["-1", "⌂", true], ["0", "+", false], ["1", "sys:workpanel", false], ["2", "sys:ticketmap", false], ["3", "sys:git", false]]]);
check("the + button holds the vector glyph, not text", dots().filter(function (b) { return b.classList.contains("empty"); }).map(function (b) { return String(b.html).indexOf('class="gal-plus-svg"') >= 0; }), [true]);
check("rail structure: home, +, .gal-sep, .gal-group-global, .gal-sep-sys, .gal-group-sys", page.W.gallery().querySelector(".gal-dots").children.map(function (n) { return n.className; }), ["gal-dot main active", "gal-dot empty", "gal-sep", "gal-group-global", "gal-sep gal-sep-sys", "gal-group-sys"]);
now = 1100; var c = page.W.open("k", { name: "Ca" });
c.pinBtn.fire("click");
check("pin docks on a new page, shown", [pagesOf(), galOf().active === pageIds()[0], shown(), page.W.gallery().hidden], [[["Ca"]], true, [pageIds()[0]], false]);
check("the narrow rail: home, the page's pane count, +, then 3 system pages", dotTexts(), [["-1", "⌂", false], ["0", "1", true], ["1", "+", false], ["2", "sys:workpanel", false], ["3", "sys:ticketmap", false], ["4", "sys:git", false]]);
check("a repaint leaves the + glyph, with no text written over it", dots().filter(function (b) { return b.classList.contains("empty"); }).map(function (b) { return [String(b.html).indexOf('class="gal-plus-svg"') >= 0, b.textContent]; }), [[true, ""]]);
check("dots are buttons", dots().map(function (b) { return [b.tagName, b.type]; }), [["BUTTON", "button"], ["BUTTON", "button"], ["BUTTON", "button"], ["BUTTON", "button"], ["BUTTON", "button"], ["BUTTON", "button"]]);
clickPin(A);
check("a topic's pin docks it on a page before +, shown", [pagesOf(), shown(), pinBtn(A).getAttribute("aria-pressed")], [[["Ca"], ["a"]], [pageIds()[1]], "true"]);
check("a docked topic's body stands in its pane's scroller", [A.children.map(function (n) { return n.className; }), paneOf(A).getAttribute("data-ref")], [["tophead", "gal-pbody"], "t:a"]);
clickDot(0);
check("a dot shows its page", [shown(), dotTexts()[1][2]], [[pageIds()[0]], true]);
function away() { return [page.doc.documentElement.hasAttribute("data-gal-away"), !!page.board.inert]; }
check("narrow: a shown page stands the Main Board off the view, inert", away(), [true, true]);
clickDot(-1);
check("home shows the Main Board: every page off the view", [shown(), page.W.gallery().getAttribute("data-pos")], [[], "-1"]);
check("and the Main Board back in it", away(), [false, false]);
check("a page off the view stays mounted, translated, inert", page.W.gallery().querySelectorAll(".gal-page").map(function (p) { return [p.style.props["--gal-off"], p.inert, p.getAttribute("aria-hidden")]; }), [["1", true, "true"], ["2", true, "true"], ["3", true, "true"], ["4", true, "true"], ["5", true, "true"], ["6", true, "true"]]);
check("activate shows a docked node's page", [page.W.activate(A.querySelector(".tbar")), shown()], [true, [pageIds()[1]]]);
check("activate on the shown page switches nothing", page.W.activate(A), false);
check("narrow: a board node shows Page 0", [page.W.activate(B), shown()], [true, []]);
check("showSys switches to a fixed system page and persists separately from WsGallery v1", [page.W.showSys("git"), shown(), JSON.parse(page.store["ws.dashboard.bgal.cursor"]), galOf().active], [true, ["git"], { scope: "sys", id: "git" }, null]);
clickPin(A);
check("unpin undocks, its emptied page gone, its markup stock again", [pagesOf(), names(page.board), A.children.map(function (n) { return n.className; }), pinBtn(A).getAttribute("aria-pressed")], [[["Ca"]], ["TOOLBAR", "a", "b", "reply"], ["tophead"], "false"]);
c.pinBtn.fire("click");
check("the last unpin leaves no user pages while keeping the always-open gallery visible", [pagesOf(), galOf().pages, page.W.gallery().hidden, names(page.board)], [[], [], false, ["TOOLBAR", "Ca", "a", "b", "reply"]]);
// A preview's transient state ends when it docks (its kind's pinned hook).
var pv = null;
page.W.register("preview", { open: function (x) { x.title({ name: "pv" }); x.el.card = "pv"; }, pinned: function (x) { x.preview = false; } });
pv = page.W.open("preview", {}); pv.preview = true;
pv.pin(true);
check("docking a preview ends its transient state", [pv.preview, !!pv.pinned, pagesOf()], [false, true, [["pv"]]]);
pv.pin(false);

// Drag: the rail shows on a drag start, + docks, a page's dot appends,
// home undocks, a dragged dot reorders the pages.
store = {};
boot(store, function () { A = topic("a", 300); B = topic("b", 200); return [A, B, reply()]; });
now = 1200; c = page.W.open("k", { name: "Cd" });
var zero = { top: 0, bottom: 0, left: 0, right: 0, width: 0, height: 0 };
function box(l, t, w, h) { return { left: l, top: t, right: l + w, bottom: t + h, width: w, height: h }; }
function geo(n) {
  if (n.classList.contains("gal-dot")) return box(10, 100 + 30 * +n.getAttribute("data-pos"), 20, 20);
  if (n.classList.contains("gal-rail") || n.classList.contains("gal-dots")) return box(0, 60, 40, 240);
  if (n === page.board) return box(100, 0, 600, 800);
  return null;
}
El.prototype.getClientRects = function () { return geo(this) ? [1] : []; };
El.prototype.getBoundingClientRect = function () { return geo(this) || zero; };
function each(type, e) { (page.doc.listeners[type] || []).forEach(function (fn) { fn(e); }); }
function dragTo(from, head, x, y) {
  from.fire("pointerdown", { target: head, isPrimary: true, button: 0, pointerId: 1, pointerType: "mouse", clientX: 300, clientY: 300 });
  each("pointermove", { pointerId: 1, pointerType: "mouse", buttons: 1, clientX: x, clientY: y, preventDefault: function () {} });
  var during = [page.W.dragging(), page.W.gallery().hidden, page.states[page.states.length - 1].rail];
  each("pointerup", { pointerId: 1, type: "pointerup" });
  return during;
}
check("a drag start shows the rail with nothing docked", dragTo(page.board, c.el.querySelector(".bc-hd"), 20, 110), [true, false, true]);
check("a drop on + docks on a new page", [pagesOf(), galOf().pages.length, page.W.dragging()], [[["Cd"]], 1, false]);
dragTo(page.board, A.querySelector(".tbar"), 20, 110);
check("a drop on a page's dot appends below what it holds", [pagesOf(), dotTexts()[1][1], page.G.isSplit(galOf().pages[0].root) && galOf().pages[0].root.axis], [[["Cd", "a"]], "2", "col"]);
check("the split renders as a column of two panes", page.W.gallery().querySelectorAll(".gal-split").map(function (s) { return s.className; }), ["gal-split col"]);
dragTo(page.W.gallery(), c.el.querySelector(".bc-hd"), 20, 70);
check("a drop on home undocks, the Main Board shown", [pagesOf(), names(page.board)[1], page.W.gallery().getAttribute("data-pos")], [[["a"]], "Cd", "-1"]);
c.pin(true);
check("two pages", pagesOf(), [["a"], ["Cd"]]);
var rail = page.W.gallery().querySelector(".gal-rail"), d0 = dots()[1];
rail.fire("pointerdown", { target: d0, isPrimary: true, pointerType: "mouse", button: 0, pointerId: 2, clientX: 20, clientY: 110 });
each("pointermove", { pointerId: 2, buttons: 1, clientX: 20, clientY: 140, preventDefault: function () {} });
each("pointerup", { pointerId: 2, type: "pointerup" });
check("a page's dot dropped on another's moves its page there, shown", [pagesOf(), shown().length === 1 && shown()[0] === pageIds()[1]], [[["Cd"], ["a"]], true]);
// Zones: on the docked page shown, a pane's edge splits it (here from
// another page, whose emptied page goes), a docked pane's center swaps
// the two; the divider's keys set the ratio, kept in the record.
var dotGeo = geo;
geo = function (n) {
  if (n.classList.contains("gal-viewport")) return box(800, 0, 400, 800);
  if (n.classList.contains("gal-pane")) return n.getAttribute("data-ref") === "t:a" ? box(800, 0, 200, 800) : box(1000, 0, 200, 800);
  return dotGeo(n);
};
dragTo(page.W.gallery(), c.el.querySelector(".bc-hd"), 990, 400);
check("a right-edge drop splits the pane in a row, the emptied page gone", [pagesOf(), galOf().pages[0].root.axis, dotTexts().map(function (t) { return t[1]; })], [[["a", "Cd"]], "row", ["⌂", "2", "+", "sys:workpanel", "sys:ticketmap", "sys:git"]]);
check("the split holds its panes and a divider between them", page.W.gallery().querySelectorAll(".gal-split")[0].children.map(function (n) { return n.className; }), ["gal-pane", "gal-div", "gal-pane"]);
check("the preview is gone after the drop", [page.W.gallery().querySelectorAll(".gal-pane").filter(function (p) { return p.hasAttribute("data-dz"); }).length, page.W.gallery().querySelector(".gal-overlay").hidden], [0, true]);
dragTo(page.W.gallery(), A.querySelector(".tbar"), 1100, 400);
check("a docked pane's center drop swaps the two", pagesOf(), [["Cd", "a"]]);
var div = page.W.gallery().querySelector(".gal-div");
check("the divider is a focusable vertical separator at 50", [div.getAttribute("role"), div.getAttribute("aria-orientation"), div.getAttribute("aria-valuenow"), div.tabIndex], ["separator", "vertical", "50", 0]);
div.fire("keydown", { key: "ArrowRight", preventDefault: function () {} });
div.fire("keydown", { key: "ArrowUp", preventDefault: function () {} });
check("ArrowRight nudges a row's ratio (ArrowUp does not), saved", [galOf().pages[0].root.ratio, div.getAttribute("aria-valuenow")], [0.55, "55"]);
div.fire("dblclick", {});
check("a double click resets to half", galOf().pages[0].root.ratio, 0.5);
geo = dotGeo;
El.prototype.getClientRects = function () { return []; };
El.prototype.getBoundingClientRect = function () { return zero; };

// No remount: a page switch, a width crossing and a board morph move no
// docked unit's node.
store = {};
var T;
boot(store, function () { T = topic("t", 300); A = topic("a", 200); return [T, A, reply()]; });
c = page.W.open("k", { name: "Cn" }); c.pin(true); clickPin(T);
var paneC = paneOf(c.el), paneT = paneOf(T), moved = [], ins = El.prototype.insertBefore;
El.prototype.insertBefore = function (n, ref) { if (n === c.el || n === T || (n.hasAttribute && (n.hasAttribute("data-page") || n.classList.contains("gal-pane")))) moved.push(label(n)); return ins.call(this, n, ref); };
clickDot(0); clickDot(1); clickDot(-1); clickDot(2); clickDot(0);
check("page switches move no node, only transforms", [moved, paneOf(c.el) === paneC, paneOf(T) === paneT], [[], true, true]);
page.width = 2560; page.W.relayout(); page.width = 1000; page.W.relayout();
check("a width crossing moves no node", [moved, page.layouts], [[], [true, false]]);
swap([T, A, reply()]);
var A2 = topic("a", 900);
swap([A2, T, reply()]);
check("board morphs move no docked node", [moved, paneOf(c.el) === paneC, paneOf(T) === paneT, page.W.docked().map(label)], [[], true, true, ["Cn", "t"]]);
var T2 = topic("t", 950);
swap([T2, A2, reply()]);
check("a docked topic updated anew lands in its own pane, wrapped", [paneOf(T2) === paneT, T2.children.map(function (n) { return n.className; }), T.parentNode], [true, ["tophead", "gal-pbody"], null]);
El.prototype.insertBefore = ins;
check("the record keeps the shown page", galOf().active, galOf().pages[0].id);

// Closing a split topic page returns every original node to the Main Board.
// Removing only the model's references must not discard detached topic DOM.
store = { cards: JSON.stringify({ cards: [], topics: [{ n: "a", p: 1 }, { n: "b", p: 2 }],
  gallery: { v: 1, active: "pair", rev: 1, pages: [{ id: "pair", root: { axis: "row", ratio: 0.4, a: { topic: "a" }, b: { topic: "b" } } }] } }) };
boot(store, function () { A = topic("a", 300); B = topic("b", 200); return [A, B, reply()]; });
check("split topics start in one page", pagesOf(), [["a", "b"]]);
// Topics have no generic close button. Drag the page dot onto the Main Board,
// the supported whole-page undock path, so every split leaf returns together.
El.prototype.getClientRects = function () { return geo(this) ? [1] : []; };
El.prototype.getBoundingClientRect = function () { return geo(this) || zero; };
var pairDot = page.W.gallery().querySelector(".gal-dot[data-pos='0']");
var pairHome = page.W.gallery().querySelector(".gal-dot.main");
var pairRail = page.W.gallery().querySelector(".gal-rail");
var pairHomeRect = pairHome.getBoundingClientRect();
pairRail.fire("pointerdown", { target: pairDot, isPrimary: true, pointerType: "mouse", button: 0, pointerId: 3, clientX: 20, clientY: 110 });
each("pointermove", { pointerId: 3, buttons: 1, clientX: pairHomeRect.left + 10, clientY: pairHomeRect.top + 10, preventDefault: function () {} });
each("pointerup", { pointerId: 3, type: "pointerup" });
check("whole-page undock restores every topic node and removes docking ownership", [A.parentNode === page.board, B.parentNode === page.board, page.W.isDocked(A), page.W.isDocked(B)], [true, true, false, false]);
check("whole-page undock leaves no stale topic pane", page.W.gallery().querySelectorAll(".gal-pane[data-ref]").length, 0);
process.stdout.write(bad.join("\n"));
`)
}

// TestGalleryRecordInPreviousBuild is the (10)=b stale-asset check: a
// record the gallery build persisted, with a split page whose flat pin
// orders it dual-wrote, opened by the previous asset build (cards.js at
// d10d68e64, frozen unedited in testdata/pre_gallery) renders every docked
// item as a flat pin in its pin list, in the gallery's depth-first order,
// and leaves the rest on the board. The previous build's own save keeps
// those pins and drops the gallery field (the owner-accepted layout loss),
// and the gallery build reading that save migrates the flat pins back one
// per page.
func TestGalleryRecordInPreviousBuild(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	old, err := os.ReadFile("testdata/pre_gallery/cards.js")
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(old)); got != "980be0e0581b7188b4aa8b1b449a0fa85b9ef7c73c2f1c042a263561637d9b8d" {
		t.Fatal("previous build fixture changed: " + got)
	}
	data, err := dashboardTestAsset("assets/cards.js")
	if err != nil {
		t.Fatal(err)
	}
	src, err := json.Marshal(string(data))
	if err != nil {
		t.Fatal(err)
	}
	oldSrc, err := json.Marshal(string(old))
	if err != nil {
		t.Fatal(err)
	}
	runNode(t, "gallery record in the previous build", "var CARDS = "+string(src)+";\nvar OLD_CARDS = "+string(oldSrc)+";\n"+cardsDOM+`
// bootOld is the previous build's page: cards.js alone (no gallery.js), its
// pin list in the board, mounted with that build's options.
function bootOld(store, served) {
  page = { doc: null, store: store, layouts: [], closedCalls: [], adopted: [], gridCols: "none" };
  page.doc = new Doc();
  var dbody = page.doc.body.appendChild(new El("div", page.doc));
  page.board = dbody.appendChild(new El("div", page.doc));
  page.board.id = "r-board";
  served().forEach(function (n) { page.board.appendChild(n); });
  var win = { listeners: {}, getSelection: function () { return null; }, addEventListener: function (type, fn) { (this.listeners[type] = this.listeners[type] || []).push(fn); }, innerWidth: 1000, innerHeight: 800 };
  new Function("document", "window", "wsT", "getComputedStyle", "requestAnimationFrame", OLD_CARDS)(page.doc, win, wsT, function () { return { overflowY: "visible", gridTemplateColumns: "none" }; }, function () {});
  page.W = win.WsCards;
  check("the fixture is the previous build", [typeof page.W.pinList, typeof win.WsGallery], ["function", "undefined"]);
  page.W.register("k", { open: function (c) { c.title({ name: c.data.name }); c.el.card = c.data.name; } });
  page.W.mount(page.board, {
    key: "cards", load: function (k) { return store[k] || null; }, save: function (k, v) { if (v === null) delete store[k]; else store[k] = v; },
    column: null, shows: function () { return false; }, layout: function () {},
    closed: function (from, done) { done(null); }, adopted: function () {}
  });
  return page;
}
function served() { return [topic("a", 300), topic("b", 200), topic("c", 100), reply()]; }

// The gallery build: page 1 holds Cb, page 2 a column split of b over Ca,
// page 3 a; Free and c stay on the board.
var store = { cards: JSON.stringify({ cards: [{ id: "c1", kind: "k", pinned: 1, at: 1, data: { name: "Ca" } }, { id: "c2", kind: "k", pinned: 2, at: 2, data: { name: "Cb" } }, { id: "c3", kind: "k", pinned: 0, at: 3, data: { name: "Free" } }],
  topics: [{ n: "a", p: 3, a: 0, b: 0 }, { n: "b", p: 4, a: 0, b: 0 }],
  gallery: { v: 1, active: null, pages: [{ id: "p1", root: { card: "c2" } }, { id: "p2", root: { axis: "col", ratio: 0.5, a: { topic: "b" }, b: { card: "c1" } } }, { id: "p3", root: { topic: "a" } }] } }) };
boot(store, served);
// A user save materializes the repaired record; mounting itself is read-only.
page.W.list()[0].save();
check("the gallery build keeps the split page", pagesOf(), [["Cb"], ["b", "Ca"], ["a"]]);
var saved = JSON.parse(store.cards);
check("it dual-writes the depth-first orders",
  [saved.cards.map(function (c) { return [c.id, c.pinned]; }), saved.topics.map(function (r) { return [r.n, r.p]; }).sort()],
  [[["c1", 3], ["c2", 1], ["c3", 0]], [["a", 4], ["b", 2]]]);

// The previous build over that record: flat pins in that order.
var persisted = store.cards;
bootOld(store, served);
check("the previous build renders the docked items as flat pins, in order", page.W.pinList().children.map(label), ["Cb", "b", "Ca", "a"]);
check("and the rest on its board, by recency", names(page.board).filter(function (n) { return n !== "DIV"; }), ["TOOLBAR", "c", "Free", "reply"]);
var rewritten = JSON.parse(store.cards);
check("its save keeps the flat pins and drops the gallery (accepted layout loss)",
  [rewritten.gallery, rewritten.cards.map(function (c) { return [c.id, c.pinned]; }), rewritten.topics.map(function (r) { return [r.n, r.p]; }).sort()],
  [undefined, [["c1", 3], ["c2", 1], ["c3", 0]], [["a", 4], ["b", 2]]]);
check("the record it read was the gallery build's", JSON.parse(persisted).gallery.pages.length, 3);

// The gallery build reading the previous build's save: one pin per page.
boot(store, served);
// A user save materializes the repaired record; mounting itself is read-only.
page.W.list()[0].save();
check("the flat pins migrate back one per page in order", pagesOf(), [["Cb"], ["b"], ["Ca"], ["a"]]);
// The old writer owns only its legacy key. Its whole-record save cannot see
// companion cards or an unfolded/unmoved live topic held only in v2 tabs.
store["cards.convo"] = JSON.stringify({v:2,activeTabId:"cvtab",rev:1,
  tabs:[{id:"main",main:true},{id:"cvtab",root:{axis:"row",ratio:0.5,a:{card:"cv-card"},b:{topic:"cv-topic"}}}],
  cards:[{id:"cv-card",kind:"k",data:{name:"Companion"}}]});
function servedConvo() { return served().concat([topic("cv-topic",500)]); }
boot(store,servedConvo,{convo:true});
var companionSnapshot = store["cards.convo"];
check("legacy has no conv cards or unplaced topic", [JSON.parse(store.cards).cards.some(function(c){return c.id==="cv-card";}),JSON.parse(store.cards).topics.some(function(r){return r.n==="cv-topic";})], [false,false]);
bootOld(store,servedConvo);
check("old writer preserves companion byte for byte",store["cards.convo"],companionSnapshot);
check("old board contains no companion card",page.W.list().some(function(c){return c.id==="cv-card";}),false);
boot(store,servedConvo,{convo:true});
check("new reopen recovers companion card/topic", [page.W.list().filter(function(c){return c.convo;}).map(function(c){return c.id;}),page.W.convo.holds(page.cvPages.querySelector('section.topic[data-topic="cv-topic"]'))], [["cv-card"],true]);
// A hand move does not cross builds: this one records the order key, the old
// one the bar time. Each lapses it once and keeps the pins and the card's time.
function keyed() { return [topic("a", 300, false, {seq:3}), topic("b", 200, false, {seq:2}), topic("c", 100, false, {seq:1}), reply()]; }
function sec(name) { return page.doc.body.querySelector('section.topic[data-topic="' + name + '"]'); }
function onBoard() { return names(page.board).filter(function (n) { return n !== "DIV"; }); }
function kept() { var r = JSON.parse(store.cards); return [r.topics.map(function (x) { return [x.n, !!x.p, !!x.a]; }).sort(), r.cards.map(function (c) { return c.at; })]; }
store = { cards: JSON.stringify({ cards: [{ id: "c1", kind: "k", pinned: 0, at: 50, data: { name: "K" } }], topics: [{ n: "b", p: 1, a: 0, b: 0 }] }) };
boot(store, keyed);
page.W.move(sec("c"), { pin: false, after: null, before: sec("a") });
check("a hand move before the rollback", [onBoard(), kept()], [["TOOLBAR", "c", "a", "K", "reply"], [[["b", true, false], ["c", false, true]], [50]]]);
bootOld(store, keyed);
check("the rollback lapses it", onBoard(), ["TOOLBAR", "a", "c", "K", "reply"]);
page.W.move(sec("c"), { pin: false, after: null, before: sec("a") });
check("the rollback keeps the pin and the card", kept(), [[["b", true, false], ["c", false, true]], [50]]);
boot(store, keyed);
check("the upgrade lapses its move in turn", [onBoard(), pinsOf(), page.W.list()[0].at], [["TOOLBAR", "a", "c", "K", "reply"], ["b"], 50]);
process.stdout.write(bad.join("\n"));
`)
}

// grabEndChecks drives, on one width handle e saved under key, every way a held
// drag ends besides its release: each reverts live() to orig without saving. A
// drag of dx shows moved, and its release saves saved.
const grabEndChecks = `
function grabEnds(name, e, key, live, dx, orig, moved, saved) {
  function blurs() { return (page.win.listeners.blur || []).length; }
  function stored() { return store[key] === undefined ? null : store[key]; }
  function other(x) { return { button: 0, clientX: x, pointerId: 2, preventDefault: function () {} }; }
  var was = stored(), writes = page.writes.length;
  function snap() { return [e.classList.contains("drag"), live(), stored(), page.writes.length - writes, blurs()]; }
  var held = [true, moved, was, 0, 1], idle = [false, orig, was, 0, 0];
  function hold() {
    e.fire("pointerdown", ev(1000)); e.fire("pointermove", ev(1000 + dx));
    check(name + " holds a live unsaved drag with a blur listener", snap(), held);
  }
  hold(); e.fire("lostpointercapture", { pointerId: 1 });
  check(name + " lostpointercapture cancels", snap(), idle);
  e.fire("pointerup", ev(1000 + dx));
  check(name + " a late release after a cancel changes nothing", snap(), idle);
  hold(); page.win.fire("blur", {});
  check(name + " window blur cancels", snap(), idle);
  hold();
  var applied = false;
  e.fire("pointermove", { pointerId: 1, buttons: 0, get clientX() { applied = true; return 1000 + 2 * dx; } });
  check(name + " a move with no button held cancels", snap(), idle);
  check(name + " a move with no button held is not applied", applied, false);
  hold();
  e.fire("pointerdown", other(500)); e.fire("pointermove", other(1000 + 3 * dx));
  check(name + " ignores another pointer's down and move", snap(), held);
  e.fire("pointerup", other(1000)); e.fire("pointercancel", other(1000)); e.fire("lostpointercapture", other(1000));
  check(name + " ignores another pointer's up, cancel and lost capture", snap(), held);
  e.fire("pointermove", { pointerId: 1, buttons: 1, clientX: 1000 + dx });
  check(name + " keeps its own press origin", snap(), held);
  e.fire("pointercancel", ev(1000));
  check(name + " pointercancel cancels", snap(), idle);
  hold(); e.fire("pointerdown", ev(1000));
  check(name + " a second press of the same pointer reverts the lost drag first", snap(), [true, orig, was, 0, 1]);
  e.fire("pointercancel", ev(1000));
  check(name + " the second drag started from the reverted width", snap(), idle);
  e.releasePointerCapture = function (id) { e.fire("lostpointercapture", { pointerId: id }); };
  hold(); e.fire("pointerup", ev(1000 + dx)); e.fire("lostpointercapture", { pointerId: 1 });
  check(name + " a release saves once and the lost capture after it changes nothing", [e.classList.contains("drag"), live(), stored(), page.writes.slice(writes).filter(function (k) { return k === key; }).length, blurs()], [false, moved, saved, 1, 0]);
  delete e.releasePointerCapture;
}
`

// TestPinnedColumnWidth pins the always-open gallery width handle (.bp-edge in
// cards.js): dragging left widens --bgal-w (RAF-throttled) and dragging right
// narrows it, clamped to >= 350px up to dynamic available width (default 540px;
// 1832px at 2560px non-split with rail open), persisted globally in
// ws.dashboard.bgal.w on release; dblclick resets to 540px; non-primary buttons
// drag nothing; legacy per-session w/bw/bb fields are ignored.
func TestPinnedColumnWidth(t *testing.T) {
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
	runNode(t, "pinned column width", "var CARDS = "+string(src)+";\n"+cardsDOM+grabEndChecks+`
var store = {}, colW = 540, frames = [];
function served() { return [topic("a", 300), reply()]; }
function start() {
  frames = [];
  boot(store, served, { wide: true });
  page.col.getBoundingClientRect = function () { return { top: 0, bottom: 0, left: 0, right: colW, width: colW, height: 0 }; };
}
start();
function bgalw() { return page.doc.documentElement.style.props["--bgal-w"] || null; }
function bgalEff() { return page.doc.documentElement.style.props["--bgal-eff-w"] || null; }
function savedW() { return store["ws.dashboard.bgal.w"] || null; }
function ev(x, button) { return { button: button === undefined ? 0 : button, clientX: x, pointerId: 1, preventDefault: function () {} }; }
function drag(e, by) { e.fire("pointerdown", ev(1000)); e.fire("pointermove", ev(1000 + by)); }
function release(e) { e.fire("pointerup", ev(1000)); }
var hs = page.col.querySelectorAll(".bp-edge");
check("the column has one handle, on its left edge", hs.map(function (e) { return e.getAttribute("data-edge"); }), ["left"]);
check("default width is 540px", [bgalw(), bgalEff()], ["540px", "540px"]);
var e = hs[0];
drag(e, -100);
check("dragging left starts drag without writing storage before release", [e.classList.contains("drag"), savedW()], [true, null]);
release(e);
check("the release applies and persists the widened gallery width", [bgalw(), savedW(), e.classList.contains("drag")], ["640px", "640", false]);
colW = 640;
drag(e, 60);
release(e);
check("dragging right narrows the gallery", [bgalw(), savedW()], ["580px", "580"]);
colW = 580;
drag(e, 5000);
release(e);
check("it clamps at BGAL_W_MIN (350px)", [bgalw(), savedW()], ["350px", "350"]);
colW = 350;
drag(e, -5000);
release(e);
check("it widens past 720px and clamps at dynamic avail (1832px at 2560 non-split rail-open)", [bgalw(), bgalEff(), savedW()], ["1832px", "1832px", "1832"]);
e.fire("dblclick", {});
check("a double click resets to 540px", [bgalw(), savedW()], ["540px", "540"]);
e.fire("pointerdown", ev(1000, 2));
e.fire("pointermove", ev(900));
check("another button drags nothing", bgalw(), "540px");
colW = 540;
drag(e, -80);
release(e);
start();
check("a reload brings the global gallery width back", bgalw(), "620px");
page.width = 1600; page.W.relayout();
check("at 1600px effective width respects viewport floors while preserving stored width", [bgalw(), parseInt(bgalEff(), 10) <= 620], ["620px", true]);
store = { "ws.dashboard.bgal.w": "1200" };
start();
check("stored width >720px reloads intact at 2560px", [bgalw(), bgalEff()], ["1200px", "1200px"]);
page.width = 1600; page.W.relayout();
check("at 1600px stored 1200px clamps effective width to avail (872px) while preserving --bgal-w", [bgalw(), bgalEff()], ["1200px", "872px"]);
page.width = 2560; page.W.relayout();
check("widening back to 2560px restores effective width to 1200px", [bgalw(), bgalEff()], ["1200px", "1200px"]);
store = { cards: JSON.stringify({ cards: [], topics: [], w: 640, bw: 900, bb: 800 }) };
start();
check("legacy w/bw/bb fields are ignored and default 540px applies", [bgalw(), page.doc.documentElement.style.props["--boardw"] || null], ["540px", null]);
store = {}; colW = 540;
start();
// The fixture never runs a frame, so a relayout applies the dragged width.
grabEnds(".bp-edge", page.col.querySelector(".bp-edge"), "ws.dashboard.bgal.w", function () { page.W.relayout(); return bgalw(); }, -100, "540px", "640px", "640");
process.stdout.write(bad.join("\n"));
`)
}

// TestConversationSplitWidth pins the conversation/board split handle
// (cards.js splitHandle), the whole script executed under node over the
// minimal DOM when node is installed: the page's grid gets one separator,
// and dragging it sets the conversation's column live through --convow
// (with data-convow) from the grid's resolved tracks; the width stops at
// CONVW_MIN and where the board would drop below SPLITB_MIN, is saved globally
// in ws.dashboard.convow on release (never into per-session cw), and comes back
// after a reload; a one-column grid drags nothing; a double click goes
// back to the stylesheet's split; a press of another button drags nothing.
func TestConversationSplitWidth(t *testing.T) {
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
	runNode(t, "conversation split width", "var CARDS = "+string(src)+";\n"+cardsDOM+grabEndChecks+`
var store = {};
function served() { return [topic("a", 300), reply()]; }
function start() { boot(store, served, { split: true }); page.gridCols = "840px 1036px"; }
start();
function convow() { return page.doc.documentElement.style.props["--convow"] || null; }
function flagged() { return page.doc.documentElement.hasAttribute("data-convow"); }
function savedW() { return store["ws.dashboard.convow"] !== undefined ? Number(store["ws.dashboard.convow"]) : null; }
function ev(x, button) { return { button: button === undefined ? 0 : button, clientX: x, pointerId: 1, preventDefault: function () {} }; }
function drag(e, by) { e.fire("pointerdown", ev(1000)); e.fire("pointermove", ev(1000 + by)); }
function release(e) { e.fire("pointerup", ev(1000)); }
var hs = page.split.querySelectorAll(".dcv-edge");
check("the grid has one split handle, a separator", hs.map(function (e) { return e.getAttribute("role"); }), ["separator"]);
check("no split is set before a drag", [convow(), flagged(), savedW()], [null, false, null]);
var e = hs[0];
drag(e, 100);
check("dragging right widens the conversation live", [convow(), flagged(), e.classList.contains("drag"), savedW()], ["940px", true, true, null]);
release(e);
check("the release saves the width globally without writing per-session cw", [savedW(), e.classList.contains("drag"), JSON.parse(store.cards || "{}").cw], [940, false, undefined]);
page.gridCols = "940px 936px";
drag(e, -5000);
release(e);
check("it stops at CONVW_MIN", [convow(), savedW()], ["320px", 320]);
page.gridCols = "320px 1556px";
drag(e, 5000);
release(e);
check("it stops where the board keeps SPLITB_MIN", [convow(), savedW()], ["1516px", 1516]);
page.gridCols = "1892px";
drag(e, -400);
release(e);
check("a one-column grid drags nothing", [convow(), e.classList.contains("drag")], ["1516px", false]);
e.fire("dblclick", {});
check("a double click goes back to the stylesheet's split", [convow(), flagged(), savedW()], [null, false, 0]);
page.gridCols = "840px 1036px";
e.fire("pointerdown", ev(1000, 2));
e.fire("pointermove", ev(1100));
check("another button drags nothing", convow(), null);
drag(e, -40);
release(e);
start();
check("a reload brings the width back", [convow(), flagged()], ["800px", true]);
store = {};
start();
grabEnds(".dcv-edge", page.split.querySelector(".dcv-edge"), "ws.dashboard.convow", convow, 100, null, "940px", "940");
process.stdout.write(bad.join("\n"));
`)
}

// TestColumnGrabsPush pins the two width handles together on a live split page:
// .bp-edge sizes the always-open gallery column (--bgal-w in ws.dashboard.bgal.w,
// >= 350px up to dynamic avail) and holds the conversation track at its current width so #convo
// does not jump, while .dcv-edge sizes the conversation column (--convow, saved
// globally in ws.dashboard.convow, keeping SPLITB_MIN for the board) without ever writing retired
// --boardw / data-boardw / bw / bb or per-session cw.
func TestColumnGrabsPush(t *testing.T) {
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
	runNode(t, "column grabs push", "var CARDS = "+string(src)+";\n"+cardsDOM+`
var store = {}, colW = 540, A;
function served() { A = topic("a", 300); return [A, reply()]; }
function start(pin) {
  boot(store, served, { wide: true, split: true });
  page.width = 2560; page.W.relayout();
  page.col.getBoundingClientRect = function () { return { top: 0, bottom: 0, left: 0, right: colW, width: colW, height: 0 }; };
  if (pin) clickPin(A);
}
function prop(k) { return page.doc.documentElement.style.props[k] || null; }
function widths() { return [prop("--convow"), prop("--bgal-w"), page.doc.documentElement.hasAttribute("data-boardw")]; }
function saved() { var r = JSON.parse(store.cards || "{}"); return [store["ws.dashboard.convow"] || null, store["ws.dashboard.bgal.w"] || null, r.cw, r.bw, r.bb]; }
function ev(x, button) { return { button: button === undefined ? 0 : button, clientX: x, pointerId: 1, preventDefault: function () {} }; }
function drag(e, by) { e.fire("pointerdown", ev(1000)); e.fire("pointermove", ev(1000 + by)); e.fire("pointerup", ev(1000)); }
start(true);
check("the always-open column shows", page.layouts[page.layouts.length - 1], true);
var be = page.col.querySelector(".bp-edge"), ce = page.split.querySelector(".dcv-edge");
page.gridCols = "600px 840px";
drag(be, -100);
check(".bp-edge widens the gallery and holds --convow without writing data-boardw or per-session cw", [widths(), saved()], [["600px", "640px", false], ["600", "640", undefined, undefined, undefined]]);
colW = 640;
drag(ce, 50);
check(".dcv-edge widens the conversation and preserves --bgal-w", [widths(), saved()], [["650px", "640px", false], ["650", "640", undefined, undefined, undefined]]);
page.gridCols = "650px 790px";
drag(ce, 5000);
check(".dcv-edge stops where the board keeps SPLITB_MIN", widths(), ["1080px", "640px", false]);
ce.fire("dblclick", {});
check("a double click on .dcv-edge resets conversation alone while keeping --bgal-w", [widths(), saved()], [[null, "640px", false], ["0", "640", undefined, undefined, undefined]]);
be.fire("dblclick", {});
check("a double click on .bp-edge resets --bgal-w to 540px", [widths(), saved()], [[null, "540px", false], ["0", "540", undefined, undefined, undefined]]);
store = { cards: JSON.stringify({ cards: [], topics: [], bw: 1200, bb: 900, cw: 0 }) };
start(false);
check("legacy bw/bb are ignored on load", [widths(), page.states[page.states.length - 1].column, page.states[page.states.length - 1].empty], [[null, "540px", false], true, false]);
process.stdout.write(bad.join("\n"));
`)
}
