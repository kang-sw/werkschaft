package wsdashboard

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

// holdNodeSource executes the real cards framework with the dashboard's pure
// start helpers. Only geometry and browser services are supplied by the harness;
// neither placement nor the hold map is reimplemented here.
func holdNodeSource(t *testing.T) string {
	t.Helper()
	cards, err := dashboardFS.ReadFile("assets/cards.js")
	if err != nil {
		t.Fatal(err)
	}
	lit, err := json.Marshal(string(cards))
	if err != nil {
		t.Fatal(err)
	}
	return "var CARDS = " + string(lit) + ";\n" + cardsDOM + `
var window = {}, doc, shHidden = false, columnVisible = true, maximized = false;
var bcol = { getBoundingClientRect: function () { return rect(0, 300); } };
function $(id) { return id === "bcol" ? bcol : null; }
function visible() { return columnVisible; }
function rect(y, h) { return { top: y, bottom: y + h, height: h }; }
function geo(n, y, h) { n.getBoundingClientRect = function () { return rect(y, h === undefined ? 80 : h); }; return n; }
function topicKey(n) { return n && n.tagName === "SECTION" ? n.getAttribute("data-topic") : null; }
var stickyHeads = [];
function q(sel, root) { return sel === ".board-toolbar, .tophead, .bc-hd" ? stickyHeads : root.querySelectorAll(sel); }
function getComputedStyle(n) { return { position: n.sticky ? "sticky" : "static", top: "0px" }; }
function start(o) {
  o = o || {}; shHidden = false; columnVisible = true; maximized = false; stickyHeads = [];
  boot({}, function () { return [geo(topic("a", 300), -200), geo(topic("b", 200), -100), geo(topic("t", 100), 100), geo(topic("u", 50), 200), reply()]; }, o);
  doc = page.doc; doc.hidden = false;
  // The ordinary session header always has a data-max label limit.
  doc.querySelector = function () { return { tagName: "SPAN" }; };
  page.W.maximized = function () { return maximized; };
  window = { WsCards: page.W, innerHeight: 300, wbHistory: { seen: function () { throw new Error("hold start consulted stale observer state"); } } };
  geo(page.board, -300, 900); geo(page.W.pinList(), -300, 100);
}
function node(name) { return page.board.querySelector('section.topic[data-topic="' + name + '"]'); }
function update(base, spots) {
  var view = boardHoldView(page.board, spots || null);
  var p = page.W.weave(base, view && function (natural, holds) { boardHoldStart(view, natural, holds); });
  page.W.settle(page.board, p);
  return p;
}
function unhold(names) {
  // release currently places directly; the planned public-settle API returns
  // its plan instead. Both must produce the same observable final placement.
  var p = page.W.release(names);
  if (p) page.W.settle(page.board, p);
}
` + whiteboardBridgeFunctions(t, mustAsset(t, "dashboard.js"), "pageHidden", "boardBounds", "boardIdentity", "boardHoldView", "boardHoldStart")
}

func TestBoardHoldPlacementUnderNode(t *testing.T) {
	runNode(t, "board hold placement", holdNodeSource(t)+`
start();
var a = node("a"), b = node("b"), u = node("u");
var card = page.W.open("k", { name: "C" }, 250); geo(card.el, -150);
var t2 = topic("t", 400);
var callback = 0, view = boardHoldView(page.board, null);
var p = page.W.weave([t2, a, b, u, reply()], function (natural, holds) {
  callback++;
  check("start callback gets natural board order including cards and pins", natural.map(label), ["TOOLBAR", "PINS", "t", "a", "C", "b", "u", "reply"]);
  check("callback receives the ephemeral Map", holds instanceof Map, true);
  boardHoldStart(view, natural, holds);
});
page.W.settle(page.board, p);
check("one start callback per weave", callback, 1);
check("a card above T stays above its held place", names(page.board), ["TOOLBAR", "PINS", "a", "C", "b", "t", "u", "reply"]);
check("hold uses pre-update time, not the new bar", [page.W.held("t").at, page.W.placement(t2)], [100, 100]);
check("release tracks stable crossed topics/cards by identity", page.W.held("t").involved, ["t:a", "c:" + card.el.getAttribute("data-card"), "t:b"]);
check("content is the freshly served node in its old slot", node("t") === t2, true);
geo(t2, 100);
var t3 = topic("t", 500), original = page.W.held("t");
update([t3, a, b, u, reply()]);
check("re-update retains original record and time without creeping", [page.W.held("t") === original, page.W.placement(t3), names(page.board)], [true, 100, ["TOOLBAR", "PINS", "a", "C", "b", "t", "u", "reply"]]);
var during = page.W.open("k", { name: "During" }, 150);
check("card arrangement also uses held time rather than updated bar", names(page.board), ["TOOLBAR", "PINS", "a", "C", "b", "During", "t", "u", "reply"]);
during.close();
var moves = [], put = page.board.insertBefore;
page.board.insertBefore = function (n, ref) { moves.push(label(n)); return put.call(this, n, ref); };
unhold(["t"]);
check("release returns to latest server order around a fixed card", names(page.board), ["TOOLBAR", "PINS", "t", "a", "C", "b", "u", "reply"]);
check("release moves only its topic once, not the intervening entries or card", moves, ["t"]);
check("release drops override", [page.W.held("t"), page.W.placement(t3)], [null, 500]);

// A card can be the visible destination landmark: region top is not the slot.
start(); a = node("a"); b = node("b"); u = node("u");
card = page.W.open("k", { name: "C" }, 450); geo(card.el, -100); geo(a, 20);
update([topic("t", 400), a, b, u, reply()]);
check("visible rise holds even with an in-view destination below a card", [page.W.held("t").at, names(page.board)], [100, ["TOOLBAR", "PINS", "C", "a", "b", "t", "u", "reply"]]);

// Both candidates rise past one another's old visible slot. Neither moving
// node may be mistaken for the nonmoving destination landmark.
start(); a = node("a"); b = node("b");
update([topic("t", 500), topic("u", 400), a, b, reply()]);
check("two simultaneous rises both hold by their original times", [page.W.held("t").at, page.W.held("u").at, names(page.board)], [100, 50, ["TOOLBAR", "PINS", "a", "b", "t", "u", "reply"]]);
moves = []; put = page.board.insertBefore;
page.board.insertBefore = function (n, ref) { moves.push(label(n)); return put.call(this, n, ref); };
unhold(["t", "u"]);
check("batch release restores both server slots", names(page.board), ["TOOLBAR", "PINS", "t", "u", "a", "b", "reply"]);
check("each released topic gets one put and no stable topic moves", moves.sort(), ["t", "u"]);

[false, true].forEach(function (wide) {
  start({ wide: wide }); a = node("a"); b = node("b"); u = node("u");
  var t = node("t"); clickPin(t);
  now++; var pinnedCard = page.W.open("k", { name: "PC" }, 600); pinnedCard.pin(true);
  update([topic("t", 500), a, b, u, reply()]);
  check("pinned topic never holds, layout wide=" + wide, [page.W.held("t"), pinsOf(), page.W.pinList().parentNode === page.col], [null, ["t", "PC"], wide]);
  geo(b, 20);
  update([topic("u", 600), a, b, topic("t", 500), reply()]);
  check("unpinned rise holds below pins, layout wide=" + wide, [page.W.held("u").at, names(page.board)], [50, ["TOOLBAR"].concat(wide ? [] : ["PINS"], ["a", "b", "u", "reply"])]);
});

start(); a = node("a"); b = node("b"); u = node("u");
var t = node("t"); page.W.move(t, { pin: false, after: a, before: b }); geo(t, 100);
var hand = page.W.placement(t);
check("hand placement differs from bar time", hand > 200 && hand < 300, true);
update([topic("t", 500), a, b, u, reply()]);
check("own update lapses hand move but holds at hand place", [page.W.held("t").at, names(page.board)], [hand, ["TOOLBAR", "PINS", "a", "t", "b", "u", "reply"]]);
check("hold is not a persisted hand-move record", page.store.cards, undefined);
unhold(["t"]);
check("after release a lapsed hand move does not return", [page.W.placement(node("t")), names(page.board)], [500, ["TOOLBAR", "PINS", "t", "a", "b", "u", "reply"]]);

start(); a = node("a"); b = node("b"); u = node("u");
update([topic("t", 400), a, b, u, reply()]);
check("ordinary holds are never persisted", page.store.cards, undefined);
var store = page.store;
boot(store, function () { return [topic("t", 400), topic("a", 300), topic("b", 200), reply()]; });
check("reload drops ephemeral holds", [page.W.held("t"), names(page.board)], [null, ["TOOLBAR", "PINS", "t", "a", "b", "reply"]]);
start(); a = node("a"); b = node("b"); u = node("u");
update([topic("t", 400), a, b, u, reply()]);
update([a, b, u, reply()]);
check("deleted topic loses hold and node", [page.W.held("t"), node("t"), names(page.board)], [null, null, ["TOOLBAR", "PINS", "a", "b", "u", "reply"]]);
process.stdout.write(bad.join("\n"));`)
}

func TestBoardHoldStartDecisionTableUnderNode(t *testing.T) {
	runNode(t, "board hold start table", holdNodeSource(t)+`
var cases = [
  { name: "visible rise to offscreen slot", hold: true },
  { name: "fully out of view", y: 310, hold: false },
  { name: "47px overlap is visible", y: 253, hold: true },
  { name: "one pixel overlap is visible", y: 299, hold: true },
  { name: "at bottom is out", y: 300, hold: false },
  { name: "sticky-covered is out", y: 0, h: 40, sticky: 40, hold: false },
  { name: "one pixel below sticky is visible", y: 0, h: 41, sticky: 40, hold: true },
  { name: "48px is enough", y: 252, hold: true },
  { name: "short section wholly visible", y: 280, h: 20, hold: true },
  { name: "short section partly visible", y: 281, h: 20, hold: true },
  { name: "zero height", h: 0, hold: false },
  { name: "destination visible", dest: 10, hold: true },
  { name: "destination at viewport top", dest: 0, hold: true },
  { name: "destination at viewport bottom is out", dest: 300, hold: true },
  { name: "column hidden", column: false, hold: false },
  { name: "maximized", max: true, hold: false },
  { name: "hidden tab", hidden: true, hold: false },
  { name: "hidden shell frame", shell: true, hold: false },
  { name: "pinned atop", pin: true, hold: false },
  { name: "pinned column", pin: true, wide: true, hold: false },
  { name: "in-place update", still: true, hold: false },
  { name: "visible removal below anchor holds", down: true, hold: true }
];
cases.forEach(function (c) {
  start({ wide: !!c.wide });
  var a = node("a"), b = node("b"), t = node("t"), u = node("u");
  geo(t, c.y === undefined ? 100 : c.y, c.h === undefined ? 80 : c.h);
  if (c.dest !== undefined) geo(a, c.dest);
  if (c.sticky) stickyHeads = [{ sticky: true, getBoundingClientRect: function () { return rect(0, c.sticky); } }];
  if (c.pin) clickPin(t);
  columnVisible = c.column !== false; maximized = !!c.max; doc.hidden = !!c.hidden; shHidden = !!c.shell;
  var t2 = topic("t", c.down ? 25 : 400);
  update(c.still ? [a, b, t2, u, reply()] : c.down ? [a, b, u, t2, reply()] : [t2, a, b, u, reply()]);
  check(c.name, !!page.W.held("t"), c.hold);
});

start();
var a = node("a"), b = node("b"), t = node("t"), u = node("u");
geo(a, 10); geo(b, 100); geo(t, 500); geo(u, 200);
update([a, topic("t", 250), b, u, reply()]);
check("offscreen insertion between visible cards below anchor holds", !!page.W.held("t"), true);
start();
a = node("a"); b = node("b"); t = node("t"); u = node("u");
geo(a, 10); geo(b, 100);
update([topic("new", 500), a, b, t, u, reply()]);
check("new head insertion has no hidden insertion hold", page.W.held("new"), null);

// Motion supplies pre-morph rects. Still/reduced-motion swaps have no spots
// and must synchronously read the same geometry, never wbHistory.seen.
[false, true].forEach(function (spots) {
  start(); var t = node("t"), reads = 0;
  t.getBoundingClientRect = function () { reads++; return rect(100, 80); };
  var old = rect(100, 80), snap = spots ? { "t:t": { rect: old } } : null;
  var view = boardHoldView(page.board, snap);
  check("rect source, spots=" + spots, [reads, view.entries.filter(function (e) { return e.name === "t"; })[0].rect === old], [spots ? 0 : 1, spots]);
  var p = page.W.weave([topic("t", 400), node("a"), node("b"), node("u"), reply()], function (natural, holds) { boardHoldStart(view, natural, holds); });
  check("holds with or without motion rects", page.W.held("t").at, 100);
});
process.stdout.write(bad.join("\n"));`)
}

// Extract release orchestration as a block, including the real queue state and
// selection/focus event registration. Tests drive the shared watch callbacks,
// not a second observer or a test-owned release predicate.
func TestBoardHoldReleaseUnderNode(t *testing.T) {
	js := mustAsset(t, "dashboard.js")
	release := regexp.MustCompile(`(?s)\n  var boardReleaseTimer = null;.*?\n  doc.addEventListener\("focusout", queueBoardRelease\);`).FindString(js)
	if release == "" {
		t.Fatal("dashboard.js holds no release block")
	}
	runNode(t, "board hold release", `
var bad = [];
function check(what, got, want) { if (JSON.stringify(got) !== JSON.stringify(want)) bad.push(what + ": got " + JSON.stringify(got) + ", want " + JSON.stringify(want)); }
var timers = [], watches = [], events = {}, hidden = false, shown = true, max = false, edit = false, drag = false, overview = false, reduced = false, selection = null;
var calls = [], holds = new Map(), kept;
function setTimeout(fn) { timers.push(fn); return timers.length; }
function flush() { var all = timers; timers = []; all.forEach(function (fn) { fn(); }); }
function pageHidden() { return hidden; }
function visible() { return shown; }
function $() { return { getBoundingClientRect: function () { return { top: 0, bottom: 300 }; } }; }
function getComputedStyle() { return { position: "static" }; }
var boardReturning = false, scrolling = false, afterScroll = 0;
function boardScrolling() { return scrolling; }
function boardAfterScroll() { afterScroll++; }
function paintBoardHolds() {}
function editing() { return edit; }
var doc = { querySelector: function () { return max ? {} : null; }, addEventListener: function (name, fn) { events[name] = fn; } };
function N(name) { return { name: name, nodeType: 1, focus: false, hover: false, frames: [], listeners: {},
  getBoundingClientRect: function () { return { top: this.y, bottom: this.y + 80, height: 80 }; },
  hasAttribute: function (k) { return k === "data-card" && !!this.card; },
  getAttribute: function () { return this.name; },
  matches: function (s) { return s === "section.topic[data-topic]" ? !this.card : s === ":focus-within, :hover" ? this.focus || this.hover : false; },
  addEventListener: function (name, fn) { this.listeners[name] = fn; } }; }
var a = N("a"), b = N("b"), stable = N("stable"), el = { nodeType: 1, matches: function () { return false; }, kids: [a, b, stable], getBoundingClientRect: function () { return { top: 10 }; } };
function q(sel, root) { return sel === "iframe.doc-frame" ? root.frames : sel === ".board-toolbar, .tophead, .bc-hd" ? [] : root.kids; }
function region() { return el; }
function topicKey(n) { return n.card ? null : n.name; }
var window = { WsOverview: { holding: function () { return overview; } }, getSelection: function () { return selection; }, wbHistory: { watch: function (n, opt) { watches.push({ node: n, opt: opt }); return { node: n }; } }, WsCards: {
  maximized: function () { return max; }, dragging: function () { return drag; }, held: function (name) { return holds.get(name) || null; },
  release: function (names) { calls.push(["release", names]); names.forEach(function (n) { holds.delete(n); }); return { board: el.kids }; },
  settle: function () { calls.push(["settle"]); }
} };
function reducedMotion() { return reduced; }
function boardSpots() { calls.push(["spots"]); return {}; }
function frameHeights() {}
function boardRead() { calls.push(["heights"]); return { frame: "125px" }; }
function boardKeep() {
  calls.push(["keep"]);
  kept = { view: [a, b, stable].map(function (n) { return { n: n }; }), h: { apply: function () { calls.push(["apply"]); } } };
  return kept;
}
function boardKeepSettle(k) { calls.push(["anchor", k.view.map(function (c) { return c.n.name; })]); }
function setFrameHeights(n, h) { calls.push(["frame", n.name, h.frame]); }
function slideBoard() { calls.push(["slide"]); return []; }
function startMotion() { calls.push(["motion"]); }
`+whiteboardBridgeFunctions(t, js, "boardBounds", "watchBoard")+release+`
function reset() {
  calls = []; timers = []; boardReleaseTimer = null; holds = new Map([["a", {}], ["b", {}]]);
  a.wbHoldReport = b.wbHoldReport = null; a.focus = a.hover = b.focus = b.hover = stable.focus = stable.hover = false; a.frames = b.frames = stable.frames = [];
  a.y = b.y = stable.y = -100; stable.card = false; el.kids = [a, b, stable];
  boardReturning = scrolling = false; afterScroll = 0;
  hidden = false; shown = true; max = edit = drag = overview = reduced = false; selection = null;
}
function report(n, ratio) { watches.filter(function (w) { return w.node === n; })[0].opt.onChange({ node: n, ratio: ratio }); }
function batches() { return calls.filter(function (c) { return c[0] === "release"; }); }
watchBoard(el); watchBoard(el);
check("one shared watch per section", watches.map(function (w) { return w.node.name; }), ["a", "b", "stable"]);
reset(); report(a, 0); report(b, 0);
check("reports coalesce before any layout or settle", [timers.length, calls], [1, []]);
flush();
check("two reports produce one release batch", batches(), [["release", ["a", "b"]]]);
check("one compensation, released nodes excluded from anchor, frame heights restored", calls.filter(function (c) { return ["keep", "anchor", "apply", "frame"].indexOf(c[0]) >= 0; }), [["keep"], ["anchor", ["stable"]], ["apply"], ["frame", "a", "125px"], ["frame", "b", "125px"]]);
check("one release slide", calls.filter(function (c) { return c[0] === "slide"; }).length, 1);

reset(); report(a, 1); report(b, 0.01); flush();
check("partial visibility never releases", batches(), []);
reset(); queueBoardRelease(); flush();
check("no report never releases", batches(), []);
reset(); report(a, 0); report(a, 1); flush();
check("latest report wins before batch drains", batches(), []);

["hidden", "column", "max", "editing", "drag", "overview"].forEach(function (gate) {
  reset(); hidden = gate === "hidden"; shown = gate !== "column"; max = gate === "max"; edit = gate === "editing"; drag = gate === "drag"; overview = gate === "overview";
  report(a, 0); flush();
  check(gate + " defers without measuring or releasing", calls, []);
  hidden = false; shown = true; max = edit = drag = overview = false;
  queueBoardRelease(); flush();
  if (gate === "hidden") {
    check("hidden report cannot release on return", batches(), []);
    report(a, 0); flush();
  }
  check(gate + " releases when allowed (fresh report after hidden)", batches(), [["release", ["a"]]]);
});

["focus", "hover", "selection", "frame"].forEach(function (busy) {
  reset(); a.focus = busy === "focus"; a.hover = busy === "hover";
  if (busy === "selection") selection = { isCollapsed: false, rangeCount: 1, getRangeAt: function () { return { intersectsNode: function (n) { return n === a; } }; } };
  if (busy === "frame") a.frames = [{ wbHoldSelection: true }];
  report(a, 0); report(b, 0); flush();
  check(busy + " defers only its topic", batches(), [["release", ["b"]]]);
  a.focus = a.hover = false; selection = null; a.frames = [];
  if (busy === "hover") a.listeners.pointerleave();
  else if (busy === "focus") events.focusout();
  else events.selectionchange();
  flush();
  check(busy + " ends and releases pending topic", batches(), [["release", ["b"]], ["release", ["a"]]]);
});
reset(); selection = { isCollapsed: true, rangeCount: 1 }; report(a, 0); flush();
check("collapsed selection does not defer", batches(), [["release", ["a"]]]);
reset(); selection = { isCollapsed: false, rangeCount: 1, getRangeAt: function () { return { intersectsNode: function () { return false; } }; } }; report(a, 0); flush();
check("selection elsewhere does not defer", batches(), [["release", ["a"]]]);
// Every stable destination/shifted card must be out and idle too. A fresh
// replacement with the same identity participates without a stale node ref.
[false, true].forEach(function (card) {
  reset(); stable.card = card; holds.get("a").involved = [(card ? "c:" : "t:") + "stable"];
  stable.y = 299; report(a, 0); flush();
  check("partial destination blocks release card=" + card, batches(), []);
  stable.y = -100; stable.hover = true; queueBoardRelease(); flush();
  check("busy destination blocks release card=" + card, batches(), []);
  var replacement = N("stable"); replacement.card = card; replacement.y = 299;
  el.kids = [a, b, replacement]; queueBoardRelease(); flush();
  check("replacement identity remains involved card=" + card, batches(), []);
  replacement.y = -100; queueBoardRelease(); flush();
  check("all involved out releases once card=" + card, batches(), [["release", ["a"]]]);
});
["focus", "selection", "frame"].forEach(function (busy) {
  reset(); holds.get("a").involved = ["t:stable"];
  stable.focus = busy === "focus";
  if (busy === "frame") stable.frames = [{ wbHoldSelection: true }];
  if (busy === "selection") selection = { isCollapsed: false, rangeCount: 1, getRangeAt: function () { return { intersectsNode: function (n) { return n === stable; } }; } };
  report(a, 0); flush(); check("involved " + busy + " blocks release", batches(), []);
  stable.focus = false; stable.frames = []; selection = null; events.selectionchange(); flush();
  check("involved " + busy + " retries", batches(), [["release", ["a"]]]);
});
reset(); scrolling = true; report(a, 0); flush();
check("momentum queues release without layout", [calls, afterScroll], [[], 1]);
scrolling = false; queueBoardRelease(); flush(); check("quiet releases once", batches(), [["release", ["a"]]]);
reset(); boardReturning = true; report(a, 0); flush(); check("returning suppresses release", calls, []);
reset(); reduced = true; report(a, 0); report(b, 0); flush();
check("reduced motion still batches and compensates", [batches(), calls.filter(function (c) { return c[0] === "keep" || c[0] === "apply"; })], [[["release", ["a", "b"]]], [["keep"], ["apply"]]]);
check("reduced motion reads no spots and starts no slide", calls.filter(function (c) { return c[0] === "spots" || c[0] === "slide"; }), []);
process.stdout.write(bad.join("\n"));`)
}

func TestBoardHoldStartWiring(t *testing.T) {
	js := mustAsset(t, "dashboard.js")
	swap := whiteboardBridgeFunctions(t, js, "swap")
	at := 0
	for _, s := range []string{
		"var before = board && !still && !reducedMotion() ? boardSpots(el) : null;",
		"var holdView = board ? boardHoldView(el, before) : null;",
		"ins = morphBoard(el, html, holdView, history);",
	} {
		i := strings.Index(swap[at:], s)
		if i < 0 {
			t.Fatalf("swap lacks %q after offset %d", s, at)
		}
		at += i + len(s)
	}
	if !strings.Contains(js, "window.WsCards.weave(want, holdView && function (natural, holds) { boardHoldStart(holdView, natural, holds); })") {
		t.Fatal("hold starts must enter the natural weave, before held placement and settle")
	}
}
