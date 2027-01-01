//go:build browser

package wsdashboard

import (
	"encoding/json"
	"testing"
)

const cardsDOMBase = `
var bad = [];
function check(what, got, want) { if (JSON.stringify(got) !== JSON.stringify(want)) bad.push(what + ": got " + JSON.stringify(got) + ", want " + JSON.stringify(want)); }
var now = 1000;
Date.now = function () { return now; };
function Cls(el) { this.el = el; }
Cls.prototype = {
  list: function () { return (this.el.attrs["class"] || "").split(/\s+/).filter(Boolean); },
  set: function (l) { this.el.attrs["class"] = l.join(" "); },
  contains: function (c) { return this.list().indexOf(c) >= 0; },
  add: function () { var l = this.list(); Array.prototype.forEach.call(arguments, function (c) { if (l.indexOf(c) < 0) l.push(c); }); this.set(l); },
  remove: function () { var a = Array.prototype.slice.call(arguments); this.set(this.list().filter(function (c) { return a.indexOf(c) < 0; })); },
  toggle: function (c, on) { if (on === undefined) on = !this.contains(c); if (on) this.add(c); else this.remove(c); return on; }
};
function El(tag, doc) {
  this.tagName = tag.toUpperCase(); this.nodeType = 1; this.attrs = {}; this.kids = []; this.parentNode = null; this.ownerDocument = doc;
  this.classList = new Cls(this); this.style = { props: {}, getPropertyValue: function (k) { return this.props[k] || ""; }, setProperty: function (k, v) { this.props[k] = v; }, removeProperty: function (k) { delete this.props[k]; } };
  this.listeners = {}; this.hidden = false; this.text = "";
}
El.prototype = {
  get className() { return this.attrs["class"] || ""; }, set className(v) { this.attrs["class"] = v; },
  get id() { return this.attrs.id || ""; }, set id(v) { this.attrs.id = v; },
  setAttribute: function (k, v) { this.attrs[k] = String(v); }, getAttribute: function (k) { return k in this.attrs ? this.attrs[k] : null; },
  hasAttribute: function (k) { return k in this.attrs; }, removeAttribute: function (k) { delete this.attrs[k]; },
  get childNodes() { return this.kids.slice(); }, get children() { return this.kids.slice(); },
  get firstChild() { return this.kids[0] || null; }, get firstElementChild() { return this.kids[0] || null; },
  get nextSibling() { var k = this.parentNode && this.parentNode.kids; return k ? k[k.indexOf(this) + 1] || null : null; },
  get nextElementSibling() { return this.nextSibling; },
  get previousElementSibling() { var k = this.parentNode && this.parentNode.kids; return k ? k[k.indexOf(this) - 1] || null : null; },
  get isConnected() { for (var n = this; n; n = n.parentNode) if (n === this.ownerDocument.documentElement) return true; return false; },
  contains: function (n) { for (; n; n = n.parentNode) if (n === this) return true; return false; },
  insertBefore: function (n, ref) {
    if (n.parentNode) n.parentNode.removeChild(n);
    this.kids.splice(ref ? this.kids.indexOf(ref) : this.kids.length, 0, n); n.parentNode = this; return n;
  },
  appendChild: function (n) { return this.insertBefore(n, null); },
  removeChild: function (n) { this.kids.splice(this.kids.indexOf(n), 1); n.parentNode = null; return n; },
  set innerHTML(v) { this.kids.forEach(function (k) { k.parentNode = null; }); this.kids = []; this.html = v; },
  get outerHTML() { return "<" + this.tagName + JSON.stringify(this.attrs) + ">" + this.kids.map(function (k) { return k.outerHTML; }).join("") + this.text; },
  get textContent() { return this.text + this.kids.map(function (k) { return k.textContent; }).join(""); },
  set textContent(v) { this.kids = []; this.text = String(v); },
  addEventListener: function (t, fn) { (this.listeners[t] = this.listeners[t] || []).push(fn); },
  removeEventListener: function (t, fn) { var l = this.listeners[t] || [], i = l.indexOf(fn); if (i >= 0) l.splice(i, 1); },
  fire: function (t, e) { (this.listeners[t] || []).forEach(function (fn) { fn(e); }); },
  focus: function () { this.ownerDocument.activeElement = this; }, getBoundingClientRect: function () { return { top: 0, bottom: 0, left: 0, right: 0, width: 0, height: 0 }; }, getClientRects: function () { return []; },
  matches: function (sel) { var me = this; return sel.split(",").some(function (s) { return match(me, s.trim().split(/\s+/)); }); },
  closest: function (sel) { for (var n = this; n && n.nodeType === 1; n = n.parentNode) if (n.matches(sel)) return n; return null; },
  querySelectorAll: function (sel) { var out = []; (function walk(n) { n.kids.forEach(function (k) { if (k.matches(sel) && k.inside(n, sel)) out.push(k); walk(k); }); })(this); return out; },
  querySelector: function (sel) { return this.querySelectorAll(sel)[0] || null; },
  inside: function () { return true; }
};
function one(el, s) {
  s = s.replace(/#([a-z0-9-]+)/gi, '[id="$1"]');
  var m = /^([a-z0-9]*)((?:\.[a-z0-9-]+|\[[a-z-]+(?:=(?:"[^"]*"|'[^']*'))?\])*)$/i.exec(s);
  if (!m) throw new Error("selector " + s);
  if (m[1] && el.tagName !== m[1].toUpperCase()) return false;
  var parts = m[2].match(/\.[a-z0-9-]+|\[[^\]]+\]/gi) || [];
  return parts.every(function (p) {
    if (p.charAt(0) === ".") return el.classList.contains(p.slice(1));
    var a = /^\[([a-z-]+)(?:=(?:"([^"]*)"|'([^']*)'))?\]$/i.exec(p);
    var want = a[2] !== undefined ? a[2] : a[3];
    return el.hasAttribute(a[1]) && (want === undefined || el.getAttribute(a[1]) === want);
  });
}
function match(el, chain) {
  if (!one(el, chain[chain.length - 1])) return false;
  var rest = chain.slice(0, -1);
  if (!rest.length) return true;
  if (rest[rest.length - 1] === ">") return !!el.parentNode && el.parentNode.nodeType === 1 && match(el.parentNode, rest.slice(0, -1));
  for (var n = el.parentNode; n && n.nodeType === 1; n = n.parentNode) if (match(n, rest)) return true;
  return false;
}
function Doc() {
  var d = this;
  this.listeners = {};
  this.documentElement = new El("html", d);
  this.body = this.documentElement.appendChild(new El("body", d));
}
Doc.prototype = {
  createElement: function (t) { return new El(t, this); },
  createElementNS: function (_, t) { return new El(t, this); },
  addEventListener: function (t, fn) { (this.listeners[t] = this.listeners[t] || []).push(fn); },
  getElementById: function (id) { return this.documentElement.querySelector('[id="' + id + '"]'); }
};
var page = null;
function wsT(k) { return k; }
function toolbarCounts() {
  var inline = page.W.toolbar().querySelector(".board-state-inline");
  function count(value) { return +inline.querySelector('[data-filter="' + value + '"] .board-state-count').textContent; }
  var closed = count("closed");
  return "open " + (count("all") - closed) + " · closed " + closed;
}
// mk builds an element: tag.class.class with attributes and children.
function mk(spec, attrs, kids) {
  var p = spec.split("."), e = new El(p[0], page.doc);
  if (p.length > 1) e.className = p.slice(1).join(" ");
  Object.keys(attrs || {}).forEach(function (k) { e.setAttribute(k, attrs[k]); });
  (kids || []).forEach(function (k) { e.appendChild(k); });
  return e;
}
// topic builds a topic section as the board serves it, its bar in its head:
// open since at (0: no durable entry, so no order attributes), or closed.
// o.seq is its order key (at by default, so a later time is a reopen), and
// o.updated its bar time, which an ordinary update alone changes.
function topic(name, at, closed, o) {
  o = o || {};
  var seq = o.seq !== undefined ? o.seq : at ? at : null, attrs = { "data-topic": name };
  if (seq !== null) { attrs["data-order-seq"] = seq; attrs["data-order-at"] = at; }
  var bar = mk("div.tbar", {}, [mk("button.btn.mini.topic-state.wb-topic-fold", { "aria-expanded": "true", "aria-label": "js.card.fold" }), mk("span.tlead", {}, [mk("span.tname")])].concat(closed ? [] : [mk("time.tago", { "data-at": o.updated || at })]).concat([mk("button.btn.mini.tnote-toggle")]));
  var t = mk("section.topic" + (closed ? ".closed" : ""), attrs, [mk("div.tophead", {}, [bar])]);
  t.label = name + (closed ? "/c" : "");
  return t;
}
function more(next, remainder) { var b = mk("button.btn.closed-more", { "data-closed-next": next }); if (remainder !== undefined) b.setAttribute("data-closed-more", remainder); b.label = "more" + next; return b; }
function reply() { var r = mk("div.reply"); r.label = "reply"; return r; }
function label(n) { return n.label || (n.hasAttribute("data-card") ? n.card || "card" : n.classList.contains("board-toolbar") ? "TOOLBAR" : n.tagName); }
function names(el) { return el.children.map(label); }
// boot loads gallery.js and cards.js into a fresh page whose board region
// holds served, over store (a reload keeps it), wide (2560px) or narrow
// (1000px; page.width changes it before a relayout), and with split a grid
// for the split handle (its resolved columns: page.gridCols). page.layouts
// records each change of whether the gallery shows as a column beside
// the board, page.states every layout state the framework hands the page.
function boot(store, served, o) {
  o = o || {};
  page = { doc: null, store: store, layouts: [], states: [], closedCalls: [], adopted: [], gridCols: "none", width: o.wide ? 2560 : 1000, tabs: false };
  page.doc = new Doc();
  var dbody = page.dbody = page.doc.body.appendChild(new El("div", page.doc));
  page.board = dbody.appendChild(new El("div", page.doc));
  page.board.id = "r-board";
  served().forEach(function (n) { page.board.appendChild(n); });
  if (o.convo) {
    page.cvMain = mk("button.gal-dot.main", { "role": "tab", "data-tab-id": "main", "aria-selected": "true" });
    page.cvDots = mk("div", { id: "conv-user-dots" });
    page.cvRight = mk("div", { id: "conv-right-group" }, [mk("button", { "data-cv-right": "board" })]);
    page.cvStrip = mk("header", { id: "conv-strip" }, [
      mk("div", { id: "conv-sys-group" }, [page.cvMain]),
      mk("div", { id: "conv-tabs-scroll" }, [page.cvDots, page.cvRight]),
      page.cvAdd = mk("button", { id: "conv-tab-add" })
    ]);
    page.cvShell = mk("div", { id: "convo-shell" }, [mk("div", { id: "convo" }), mk("textarea", { id: "composer" })]);
    page.cvPages = mk("div", { id: "conv-pages" });
    page.cvRoot = dbody.appendChild(mk("section", { id: "conv-gal" }, [page.cvStrip,
      mk("div", { id: "conv-viewport" }, [page.cvShell, page.cvPages])]));
  }
  page.split = o.split ? dbody.appendChild(new El("main", page.doc)) : null;
  var win = page.win = { listeners: {}, getSelection: function () { return null; }, addEventListener: function (type, fn) { (this.listeners[type] = this.listeners[type] || []).push(fn); }, removeEventListener: function (type, fn) { var l = this.listeners[type] || [], i = l.indexOf(fn); if (i >= 0) l.splice(i, 1); }, fire: function (type, e) { (this.listeners[type] || []).slice().forEach(function (fn) { fn(e); }); }, innerWidth: 2000, innerHeight: 800 };
  // The whiteboard's panel disclosure (stream.js), which cards.js drives.
  win.wbPanel = {
    isOpen: function (p) { return p.hasAttribute("data-open"); },
    setOpen: function (p, on) { if (on) p.setAttribute("data-open", ""); else p.removeAttribute("data-open"); }
  };
  new Function("document", "window", "wsT", "getComputedStyle", "requestAnimationFrame", "module", require("./testdata/scheduler-source.cjs")() + String.fromCharCode(10) + GALLERY + String.fromCharCode(10) + CARDS + String.fromCharCode(10) + ";window.wsLayoutFlush = wsLayoutFlush;")(page.doc, win, wsT, function () { return { overflowY: "visible", gridTemplateColumns: page.gridCols }; }, function () {}, undefined);
  page.W = win.WsCards;
  page.G = win.WsGallery;
  page.W.register("k", { open: function (c) { c.title({ name: c.data.name }); c.el.card = c.data.name; } });
  (o.kinds || []).forEach(function (kind) { page.W.register(kind, { open: function () {} }); });
  if (o.setup) o.setup(page);
  var col = false;
  page.writes = []; page.revealed = 0;
  page.mountOptions = {
    toolbar: o.toolbar, host: dbody,
    key: o.key || "cards", load: function (k) { return store[k] || null; }, save: function (k, v) { page.writes.push(k); if (v === null) delete store[k]; else store[k] = v; },
    convo: o.convo ? { root: page.cvRoot, key: (o.key || "cards") + ".convo", ctermKey: "cterm", revealed: function () { page.revealed++; } } : undefined,
    mode: function () { return { width: page.width, tabs: page.tabs }; }, split: page.split,
    layout: function (s) { page.states.push(s); var on = !!s.column; if (on !== col) { col = on; page.layouts.push(on); } },
    closed: function (from, done) { page.closedCalls.push(from); if (!o.pending) done(o.closed ? o.closed(from) : null); },
    adopted: function (n) { page.adopted.push(n.getAttribute("data-topic")); }
  };
  page.W.mount(page.board, page.mountOptions);
  win.wsLayoutFlush();
  // The gallery's element is the wide view's column, its width handle on it.
  page.col = page.W.gallery();
  return page;
}
// swap is the board morph's weave and settle for the nodes the board wants.
function swap(nodes, graft) {
  var p = page.W.weave(nodes);
  if (graft) graft(p);
  page.W.settle(page.board, p);
  return p;
}
function pinBtn(t) { return t.querySelector(".tbar .tpin"); }
function clickPin(t) { var b = pinBtn(t); (page.W.gallery().contains(t) ? page.W.gallery() : page.board).fire("click", { target: b }); }
// pinsOf is the docked units in pin order; pagesOf the gallery's pages,
// each its panes' units; shownOf the page shown (its index, "+" or "home").
function pinsOf() { return page.W.docked().map(label); }
// The pages' DOM order never changes (a page switch moves nothing), so
// pagesOf reads them in the stored gallery's order.
function pagesOf() {
  var els = page.W.gallery().querySelectorAll(".gal-page"), g = JSON.parse(page.store.cards || "{}").gallery || { pages: [] };
  check("one slide per page, +, and fixed system pages", els.length, g.pages.length + 1 + page.G.SYS.length);
  return g.pages.map(function (pg) { var p = els.filter(function (e) { return e.getAttribute("data-page") === pg.id; })[0]; return p ? p.querySelectorAll(".gal-pane").map(function (pane) { return pane.children.map(label).join(""); }) : null; });
}
function galOf() { return JSON.parse(page.store.cards || "{}").gallery; }
function paneOf(n) { return n.parentNode && n.parentNode.classList.contains("gal-pane") ? n.parentNode : null; }
`

// TestBoardTopicPins pins whiteboard topics in the card framework's
// placement (cards.js), the whole script executed under node over a
// minimal DOM when node is installed: a topic's title bar carries a pin
// button; a pinned topic stands in the pin list among the pinned cards, in
// pin order, atop the board or, where the page shows it, in the pinned
// column; an unpinned topic moved by hand stands where it was dropped through
// ordinary updates, until a topic created or reopened later rises above it,
// and its own close or reopen ends the move; an updated, closed, or no longer served pinned topic keeps its index (the
// update mark is the board's own); a topic updated through the frame graft
// keeps its pin button pressed; after a reload pins and moves come back
// from storage, a pinned topic the board lacks is fetched through the
// closed route page by page, and one the route ends without loses its pin,
// while a board with no show-more control (empty, not yet loaded) keeps
// every pin; a topic of a fetched closed page gets its pin button; a pin dropped while
// a pinned topic is still being fetched keeps that topic's order.
func TestBoardTopicPins(t *testing.T) {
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
	runNode(t, "board topic pins", "var CARDS = "+string(src)+";\n"+cardsDOM+`
var store = {}, A, B, C, R;
function served1() { A = topic("a", 300); B = topic("b", 200); C = topic("c", 100); var X = topic("x", 0, true); R = reply(); return [A, B, C, X, more(31), R]; }
boot(store, served1);
check("every topic bar has a pin button, then the maximize and back buttons, before its note pen, unpressed",
  [A, B, C].map(function (t) { var b = pinBtn(t); return [!!b, b && b.parentNode.children.slice(b.parentNode.children.indexOf(b)).map(function (x) { return x.className; }), b && b.getAttribute("aria-pressed")]; }),
  [A, B, C].map(function () { return [true, ["ibtn tpin", "ibtn d-max", "ibtn d-min", "btn mini tnote-toggle"], "false"]; }));
check("the toolbar heads the board, which holds no pin list", names(page.board), ["TOOLBAR", "a", "b", "c", "x/c", "more31", "reply"]);
check("the gallery joins the page body, always visible even with nothing docked", [page.W.gallery().parentNode === page.dbody, page.W.gallery().id, page.W.gallery().hidden], [true, "bgal", false]);

// A pinned topic docks among the docked cards, each on a page of its own.
now = 1100; var ca = page.W.open("k", { name: "Ca" }); ca.pin(true);
now = 1200; clickPin(B);
now = 1300; var cb = page.W.open("k", { name: "Cb" }); cb.pin(true);
check("a docked topic stands among the docked cards, in pin order", pinsOf(), ["Ca", "b", "Cb"]);
check("each docks on a new page before +", pagesOf(), [["Ca"], ["b"], ["Cb"]]);
check("its pin button is pressed and the section marked", [pinBtn(B).getAttribute("aria-pressed"), B.hasAttribute("data-docked")], ["true", true]);
check("the board keeps the rest in its order", names(page.board), ["TOOLBAR", "a", "c", "x/c", "more31", "reply"]);
cb.pin(false);
check("an undocked card enters the flow at its open time, its emptied page gone", [names(page.board), pagesOf()], [["TOOLBAR", "Cb", "a", "c", "x/c", "more31", "reply"], [["Ca"], ["b"]]]);
cb.close();

// An unpinned hand move outlasts ordinary updates; a later reopen stands above it.
now = 2000;
page.W.move(C, { pin: false, after: null, before: A });
check("a topic moved by hand stands where it was dropped", names(page.board), ["TOOLBAR", "c", "a", "x/c", "more31", "reply"]);
swap([topic("a", 300, false, { updated: 2400 }), topic("b", 200), C = topic("c", 100, false, { updated: 2450 }), topic("x", 0, true), more(31), reply()]);
check("ordinary updates move nothing", names(page.board), ["TOOLBAR", "c", "a", "x/c", "more31", "reply"]);
var A2 = topic("a", 2500);
swap([A2, C, topic("x", 0, true), more(31), reply()]);
check("a topic reopened later rises above it", names(page.board), ["TOOLBAR", "a", "c", "x/c", "more31", "reply"]);
var stash = JSON.parse(store.cards);
check("the move is kept with its order key", stash.topics.filter(function (r) { return r.n === "c"; }).map(function (r) { return [r.a > 2000 - 1, r.b]; }), [[true, 100]]);

// An updated docked topic keeps its pane and gains the update mark.
now = 2600; clickPin(A2);
check("pins before the update", pinsOf(), ["Ca", "b", "a"]);
var B2 = topic("b", 2700);
swap([B2, A2, C, topic("x", 0, true), more(31), reply()]);
check("an updated docked topic keeps its index", [pinsOf(), pagesOf()], [["Ca", "b", "a"], [["Ca"], ["b"], ["a"]]]);
check("its new bar carries the pressed pin", pinBtn(B2).getAttribute("aria-pressed"), "true");

// A docked topic updated through the frame graft keeps its pin pressed.
var oldHead = A2.querySelector(".tophead"), A3 = topic("a", 2800), paneA = paneOf(A2);
swap([B2, A3, C, topic("x", 0, true), more(31), reply()], function (p) {
  // The morph keeps the old section and gives it the new head's content.
  A2.removeChild(oldHead); A2.insertBefore(A3.querySelector(".tophead"), A2.firstChild);
  p.pins[p.pins.indexOf(A3)] = A2;
});
check("a docked topic updated through the graft keeps its section, pane and index", [pinsOf(), page.W.docked()[2] === A2, paneOf(A2) === paneA], [["Ca", "b", "a"], true, true]);
check("and its pin button pressed", pinBtn(A2) && pinBtn(A2).getAttribute("aria-pressed"), "true");

// A closed docked topic stays docked; past the closed cap it stays too.
var B3 = topic("b", 0, true);
swap([A2, C, B3, topic("x", 0, true), more(31), reply()]);
check("a docked topic that closes stays in its pane, closed", pinsOf(), ["Ca", "b/c", "a"]);
swap([A2, C, topic("x", 0, true), more(31), reply()]);
check("one the board no longer serves keeps its last node there", [pinsOf(), page.W.docked()[1] === B3, !!paneOf(B3)], [["Ca", "b/c", "a"], true, true]);

// The wide view: the gallery shows as a column beside the board.
var saved = store.cards;
boot(store, function () { return [topic("a", 2800), topic("c", 100), topic("x", 0, true), more(31), reply()]; }, {
  wide: true,
  closed: function (from) {
    if (from === 31) { var p = mk("div.closed-page", {}, [topic("y", 0, true), more(61)]); return p; }
    return mk("div.closed-page", {}, [topic("z", 0, true), topic("b", 0, true)]);
  }
});
check("after a reload the board's missing docked topic is fetched page by page", [page.closedCalls, page.adopted], [[31, 61], ["b"]]);
check("pins, pages and their order survive the reload, the gallery a column", [pinsOf(), pagesOf(), page.layouts], [["Ca", "b/c", "a"], [["Ca"], ["b/c"], ["a"]], [true]]);
check("the board column holds the rest, the hand-moved topic where it stood",
  names(page.board), ["TOOLBAR", "c", "x/c", "more31", "reply"]);
check("the docked topic has its pin pressed", pinBtn(page.W.docked()[2]).getAttribute("aria-pressed"), "true");
// Undocking the last ones keeps the always-open column; an open topic goes back in
// the server's order, a closed one to the head of the closed section.
page.W.list("k")[0].close();
clickPin(page.W.docked()[0]);
clickPin(page.W.docked()[0]);
check("the last undock clears user pages while keeping the always-open column", [page.layouts, names(page.board), pagesOf(), galOf().pages], [[true], ["TOOLBAR", "a", "c", "b/c", "x/c", "more31", "reply"], [], []]);

// A docked topic whose topic is gone is dropped, its page with it.
store = { cards: saved };
boot(store, function () { return [topic("a", 2800), topic("c", 100), more(31), reply()]; }, { closed: function () { return mk("div.closed-page", {}, [topic("q", 0, true)]); } });
check("a docked topic the closed route ends without leaves the record and the gallery",
  [page.closedCalls, JSON.parse(store.cards).topics.map(function (r) { return r.n; }).sort(), galOf().pages.map(function (p) { return page.G.leaves(p.root); }), pagesOf()],
  [[31], ["a", "c"], [["c:" + page.W.list("k")[0].id], ["t:a"]], [["Ca"], ["a"]]]);
// A board with no closed control (an empty board's placeholder, a board
// not yet loaded, or one serving every closed topic) cannot tell a topic
// past its cap from one that is gone: the pins stay.
store = { cards: saved };
boot(store, function () { return [topic("a", 2800), reply()]; });
page.W.list("k")[0].save(); // Normalization is saved by a user edit, never by mount (2767).
check("with no closed control a missing docked topic keeps its pin and its (empty) pane", [page.closedCalls, JSON.parse(store.cards).topics.map(function (r) { return r.n; }).sort(), pagesOf()], [[], ["a", "b"], [["Ca"], [""], ["a"]]]);
store = { cards: saved };
boot(store, function () { return []; });
check("an empty board keeps every pin", [page.closedCalls, JSON.parse(store.cards).topics.filter(function (r) { return r.p; }).map(function (r) { return r.n; }).sort()], [[], ["a", "b"]]);
// A failed fetch keeps the pin.
store = { cards: saved };
boot(store, function () { return [topic("a", 2800), more(31), reply()]; }, { closed: function () { return null; } });
page.W.list("k")[0].save();
check("a failed fetch keeps the pin", JSON.parse(store.cards).topics.map(function (r) { return r.n; }).sort(), ["a", "b"]);
// A record from before topics joined is the cards' list.
store = { cards: JSON.stringify([{ id: "c1", kind: "k", pinned: 5, at: 1, data: { name: "Old" } }]) };
var legacyRaw = store.cards;
boot(store, function () { return [topic("a", 2800), reply()]; });
check("legacy layout loads and renders without writing on mount", [store.cards === legacyRaw, page.writes, pinsOf(), page.W.gallery().querySelectorAll(".gal-pane").map(function (p) { return p.children.map(label); })], [true, [], ["Old"], [["Old"]]]);
page.W.list("k")[0].save();
check("an old record restores its cards, docked", [pinsOf(), pagesOf()], [["Old"], [["Old"]]]);
// A topic the page adds outside a board update gets its pin button.
var Q = topic("q", 0, true);
page.board.insertBefore(mk("div.closed-page", {}, [Q]), page.board.children[page.board.children.length - 1]);
page.W.decorate();
check("a topic of a fetched closed page gets its pin button", !!pinBtn(Q), true);
// A unit docked while a docked topic is still being fetched keeps that
// topic's page and order.
store = { cards: JSON.stringify({ cards: [{ id: "c1", kind: "k", pinned: 2, at: 1, data: { name: "Old" } }], topics: [{ n: "b", p: 1, a: 0, b: 0 }], w: 0 }) };
boot(store, function () { return [topic("a", 2800), more(31), reply()]; }, { pending: true });
page.W.move(page.board.querySelector('section.topic[data-topic="a"]'), { pin: true });
check("a unit docked while a docked topic is fetched docks after it",
  [pinsOf(), JSON.parse(store.cards).topics.map(function (r) { return [r.n, r.p]; }).sort(), JSON.parse(store.cards).cards[0].pinned, galOf().pages.map(function (p) { return page.G.leaves(p.root); })],
  [["Old", "a"], [["a", 3], ["b", 1]], 2, [["t:b"], ["c:c1"], ["t:a"]]]);
process.stdout.write(bad.join("\n"));
`)
}

// TestBoardTopicOrderCoordinates pins the two coordinates a topic carries: the
// server's order key, which seats an undocked topic and ends a hand move, and
// its creation or reopen time, which places the cards. Neither follows the
// topic's last update, and a missing or malformed key keeps the server's order.
func TestBoardTopicOrderCoordinates(t *testing.T) {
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
	runNode(t, "board topic order coordinates", "var CARDS = "+string(src)+";\n"+cardsDOM+`
var store;
function T(name, at, seq, updated) { return topic(name, at, false, { seq: seq, updated: updated }); }
function find(name) { return page.doc.body.querySelector('section[data-topic="' + name + '"]'); }
function rec(name) { return (store.cards ? JSON.parse(store.cards).topics : []).filter(function (r) { return r.n === name; })[0] || null; }
function start(nodes) { store = {}; boot(store, nodes); }
function top(name) { page.W.move(find(name), { pin: false, after: null, before: page.board.children[1] }); }
function topics() { return names(page.board).filter(function (n) { return n !== "TOOLBAR" && n !== "reply"; }); }

// A hand move ends with its topic's close, reopen or removal, and nothing else.
function moved() { start(function () { return [T("a", 300, 3), T("b", 200, 2), T("c", 100, 1), reply()]; }); top("c"); }
moved();
check("a hand move records the order key", [topics(), rec("c").b], [["c", "a", "b"], 1]);
swap([T("a", 300, 3, 5000), T("b", 200, 2, 6000), T("c", 100, 1, 7000), reply()]);
check("updates keep the hand move", [topics(), rec("c").b], [["c", "a", "b"], 1]);
swap([T("a", 300, 3), T("b", 200, 2), T("c", 100, "1x"), reply()]);
check("a malformed key is no evidence of a reopen", [topics(), rec("c").b], [["c", "a", "b"], 1]);
swap([T("a", 300, 3), T("b", 200, 2), T("c", 100, 1), reply()]);
check("nor is its return", topics(), ["c", "a", "b"]);
boot(store, function () { return [T("a", 300, 3), T("b", 200, 2), T("c", 100, 1, 9000), reply()]; });
check("the move survives a reload", topics(), ["c", "a", "b"]);
swap([T("d", 9000, 4), T("a", 300, 3), T("b", 200, 2), T("c", 100, 1), reply()]);
check("a new topic stands above it", topics(), ["d", "c", "a", "b"]);
moved();
swap([T("a", 300, 3), T("b", 200, 2), topic("c", 100, true, { seq: 1 }), reply()]);
check("a close ends the move", [topics(), rec("c")], [["a", "b", "c/c"], null]);
moved();
swap([T("a", 300, 3), T("b", 200, 2), reply()]); swap([T("a", 300, 3), T("b", 200, 2), T("c", 100, 1), reply()]);
check("a removal ends the move", [topics(), rec("c")], [["a", "b", "c"], null]);
start(function () { return [T("a", 300, 3), T("b", 200, 2), reply()]; });
page.W.move(find("a"), { pin: false, after: find("b"), before: null });
check("the first topic moves last", topics(), ["b", "a"]);
var plan = page.W.weave([T("a", 400, 4), find("b"), page.board.children[3]], true, ["a", "b"]);
page.W.settle(page.board, plan, true);
check("a reopen at the same index ends the move", topics(), ["a", "b"]);

// A topic without a durable entry has no key: its move lasts until the first one.
start(function () { return [T("a", 300, 3), topic("old", 0), topic("older", 0), reply()]; });
top("older");
check("an entry-less move records null", [topics(), rec("older").b], [["older", "a", "old"], null]);
swap([T("a", 300, 3), topic("old", 0), topic("older", 0, false, { updated: 8000 }), reply()]);
boot(store, function () { return [T("a", 300, 3), topic("old", 0), topic("older", 0), reply()]; });
check("it outlasts updates and a reload", topics(), ["older", "a", "old"]);
swap([T("older", 500, 5), T("a", 300, 3), topic("old", 0), reply()]);
check("the first entry ends it", [topics(), rec("older")], [["older", "a", "old"], null]);
page.W.move(find("older"), { pin: false, after: find("a"), before: find("old") });
swap([T("older", 500, 5, 9000), T("a", 300, 3), topic("old", 0), reply()]);
check("a later move then stands", [topics(), rec("older").b], [["a", "older", "old"], 5]);

// A record from before the order key held the bar time: the move lapses once,
// while the pin, the fold and the card's own time stay.
store = { cards: JSON.stringify({ cards: [{ id: "c1", kind: "k", pinned: 0, at: 250, data: { name: "K" } }], topics: [
  { n: "a", p: 1, a: 0, b: 1700000000000 }, { n: "b", p: 0, a: 0, b: 0, f: true }, { n: "c", p: 0, a: 900, b: 1700000000000 }] }) };
function upgraded() { return [T("a", 300, 3), T("b", 200, 2), T("c", 100, 1), reply()]; }
boot(store, upgraded);
check("the upgrade lapses only the hand move", [topics(), pinsOf(), find("b").getAttribute("data-size"), page.W.list()[0].at], [["K", "b", "c"], ["a"], "fold", 250]);
top("c"); swap(upgraded()); boot(store, upgraded);
check("a move after the upgrade stays", [topics(), rec("c").b], [["c", "K", "b"], 1]);

// An undocked topic returns to its place by key, whatever the times say.
function cycle(name) { clickPin(find(name)); clickPin(find(name)); return topics(); }
[["skewed", 100, 300, 200], ["equal", 100, 100, 100]].forEach(function (c) {
  start(function () { return [T("a", c[1], 3), T("b", c[2], 2), T("c", c[3], 1), reply()]; });
  ["a", "b", "c"].forEach(function (name) { check(c[0] + " times seat " + name + " by key", cycle(name), ["a", "b", "c"]); });
});
// Without a readable key the server's own order stands, docked topics included.
[null, "", "0", "-4", "1.5", "2x", "99999999999999999999"].forEach(function (seq) {
  start(function () { return [T("a", 300, 3), T("b", 200, seq), T("c", 100, 1), topic("x", 0, true), reply()]; });
  ["a", "b", "c"].forEach(function (name) { check("key " + JSON.stringify(seq) + " seats " + name, cycle(name), ["a", "b", "c", "x/c"]); });
});
// A reorder of the connected topics alone still learns where the docked one is.
start(function () { return [topic("a", 0), topic("b", 0), topic("c", 0), reply()]; });
clickPin(find("b"));
plan = page.W.weave([find("c"), find("a"), page.board.children[3]], true, ["c", "b", "a"]);
page.W.settle(page.board, plan, true);
clickPin(find("b"));
check("an undocked topic follows the served order the board lacked", topics(), ["c", "b", "a"]);
start(function () { return [topic("a", 0), topic("b", 0), topic("x", 0, true), reply()]; });
clickPin(find("a")); page.W.settle(page.board, page.W.weave([find("b"), topic("x", 0, true), reply()]));
clickPin(find("a"));
check("one with no known place passes no open topic", topics(), ["b", "a", "x/c"]);

[[["a", "b"], ["a", "b", "p"]], [["b", "q"], ["a", "p", "b", "q"]]].forEach(function (c) {
  var q = c[0][1] === "q";
  start(function () { return [topic("a", 0), topic("b", 0), topic("p", 0)].concat(q ? [topic("q", 0)] : [], [topic("x", 0, true), reply()]); });
  clickPin(find("b"));
  var rest = page.board.children.slice(1).filter(function (n) { return n !== find("b"); });
  page.W.settle(page.board, page.W.weave(rest, true, c[0]), true);
  clickPin(find("b"));
  check("peers missing from the served order " + c[0], topics(), c[1].concat("x/c"));
});

// Cards stand by time. A drop between topics created together stays there.
start(function () { return [T("a", 500, 5), T("b", 500, 4), T("c", 500, 3), reply()]; });
var card = page.W.open("k", { name: "K" });
check("a card opens above them", topics(), ["K", "a", "b", "c"]);
page.W.move(card.el, { pin: false, after: find("a"), before: find("b") });
check("a card drops between equal times", topics(), ["a", "K", "b", "c"]);
page.W.move(find("c"), { pin: false, after: find("a"), before: card.el });
check("a topic drops between an equal time and a card", topics(), ["a", "c", "K", "b"]);
function again() { return [T("a", 500, 5, 9000), T("b", 500, 4, 9100), T("c", 500, 3, 9200), reply()]; }
swap(again());
check("updates keep both", topics(), ["a", "c", "K", "b"]);
boot(store, again);
check("and a reload", topics(), ["a", "c", "K", "b"]);

// A closed topic adopted from a fetched page keeps its place until it reopens.
function adopt() {
  var far;
  start(function () { far = topic("y", 50, true, { seq: 1 }); return [T("a", 300, 3), topic("x", 100, true, { seq: 2 }), mk("div.closed-page", {}, [far]), reply()]; });
  page.W.open("k", { name: "K" }, undefined, far);
}
adopt();
check("an adopted closed topic stands below its card", [topics().slice(0, 3), rec("y").a, rec("y").b], [["a", "K", "y/c"], -1, -2]);
swap([T("a", 300, 3), topic("x", 100, true, { seq: 2 }), topic("y", 50, true, { seq: 1 }), reply()]);
check("and stays there", topics(), ["a", "K", "y/c", "x/c"]);
swap([T("y", 400, 4), T("a", 300, 3), topic("x", 100, true, { seq: 2 }), reply()]);
check("until it reopens", [topics(), rec("y")], [["y", "a", "K", "x/c"], null]);
process.stdout.write(bad.join("\n"));
`)
}
