package wsdashboard

import "testing"

// TestBoardDeferredHeightsAndLifetime uses the actual height gate and board
// keep lifetime, not a test-owned substitute for their cancellation predicate.
func TestBoardDeferredHeightsAndLifetime(t *testing.T) {
	runNode(t, "board deferred heights and lifetime", `
var bad = [];
function check(what, got, want) { if (JSON.stringify(got) !== JSON.stringify(want)) bad.push(what + ": got " + JSON.stringify(got) + ", want " + JSON.stringify(want)); }
var now = 0, timers = [], raf = [], endCallback, keeps = 0, applies = 0, hidden = false, overview = false, max = false;
function setTimeout(fn, ms) { var t = { fn: fn, at: now + ms }; timers.push(t); return t; }
function clearTimeout(t) { timers = timers.filter(function (x) { return x !== t; }); }
function advance(ms) { now += ms; var ready = timers.filter(function (t) { return t.at <= now; }); timers = timers.filter(function (t) { return t.at > now; }); ready.forEach(function (t) { t.fn(); }); }
function requestAnimationFrame(fn) { raf.push(fn); return raf.length; }
var performance = { now: function () { return now; } }, boardScrollTimes = new Map(), boardQuietTimer = 0, boardScrollHeld = null, boardReturning = false;
var sc = { scrollTop: 0 }, board = { contains: function () { return true; } };
function region() { return board; }
function topicScroller() { return sc; }
function $() { return sc; }
function pageHidden() { return hidden; }
function visible() { return true; }
function boardView() { return [{ n: board, y: 0 }]; }
var doc = { scrollingElement: sc };
var active = null;
var window = { WsOverview: { holding: function () { return overview; } }, WsCards: { maximized: function () { return max; } }, wbHistory: {
  keeping: function () { return active; },
  keep: function (n, opt) { keeps++; endCallback = opt.onEnd; active = { scroller: sc, apply: function () { applies++; } }; return active; }
} };
var released = 0, swapped = [];
function releaseBoardHolds() { released++; }
function swap(name, hash, html, still) { swapped.push([name, hash, html, still]); }
function postTheme() {}
var frameSizes = new Map(), frameSizeFrame = 0;
`+dashboardFuncs(t, "boardScrolling", "boardAfterScroll", "boardKeep", "boardKept", "queueFrameHeight", "applyFrameHeights")+`
var life = { cancelled: false }, k = boardKeep(board, life);
check("at top keep still starts", [keeps, k.life === life, k.h.wbBoardLife === life], [1, true, true]);
endCallback("user"); active = null;
check("user end cancels originating lifetime", life.cancelled, true);
var f = { wbKeep: life, wbFirst: true, style: { height: "100px" } };
queueFrameHeight(f, 200); raf.shift()();
check("cancelled frame height lands without restarting keep", [keeps, applies, f.style.height, f.wbKeep === life], [1, 0, "200px", true]);
// Quiet/cap expiry, unlike a user scroll, permits a late-height restart.
life = { cancelled: false }; boardKeep(board, life); endCallback("quiet"); active = null;
check("quiet does not cancel lifetime", life.cancelled, false);
f.wbKeep = life; queueFrameHeight(f, 250); raf.shift()();
check("quiet-ended late height starts one keep", [keeps, applies, f.style.height], [3, 1, "250px"]);
active = null;
// Both the board scroller and a distinct frame scroller gate the batch.
["board", "frame", "hidden", "overview"].forEach(function (gate) {
  var other = {}, previousScroller = topicScroller;
  topicScroller = function (n) { return n === f && gate === "frame" ? other : sc; };
  if (gate === "board") boardScrollTimes.set(sc, now + 120);
  if (gate === "frame") boardScrollTimes.set(other, now + 120);
  hidden = gate === "hidden"; overview = gate === "overview";
  var before = f.style.height, count = keeps; f.wbKeep = { cancelled: false };
  queueFrameHeight(f, parseFloat(before) + 10); raf.shift()();
  check(gate + " defers height and keep together", [f.style.height, keeps, frameSizes.size, frameSizeFrame], [before, count, 1, 0]);
  advance(119); check(gate + " never busy-loops rAF during quiet wait", raf.length, 0);
  hidden = overview = false; advance(1);
  check(gate + " quiet schedules one height batch", raf.length, 1);
  raf.shift()(); active = null; topicScroller = previousScroller;
});
boardReturning = true; f.wbKeep = { cancelled: false }; var count = keeps;
queueFrameHeight(f, 400); raf.shift()();
check("returning lands height but starts no keep", [f.style.height, keeps, boardKept()], ["400px", count, null]);
boardReturning = false; max = true; f.wbKeep = { cancelled: false };
queueFrameHeight(f, 450); raf.shift()(); check("maximize prevents late keep", keeps, count); max = false;
boardScrollHeld = { hash: "new", html: "markup", still: true }; boardScrollTimes.set(sc, now + 120); boardAfterScroll();
advance(119); check("deferred swap never lands before quiet", swapped, []);
advance(1); check("quiet drains latest swap once", swapped, [["board", "new", "markup", true]]);
process.stdout.write(bad.join("\n"));`)
}

func TestBoardSwapMomentumGate(t *testing.T) {
	runNode(t, "board swap momentum gate", `
var bad = [], scrolling = true, boardReturning = false, overview = false, retries = 0, boardScrollHeld = null, boardOverviewHeld = null;
var window = { WsOverview: { holding: function () { return overview; } } };
function region() { return { getAttribute: function () { return "old"; } }; }
function boardScrolling() { return scrolling; }
function boardAfterScroll() { retries++; }
function editing() { throw new Error("deferred swap reached DOM/edit work"); }
`+dashboardFuncs(t, "swap")+`
swap("board", "one", "first", false); swap("board", "two", "latest", true);
if (JSON.stringify(boardScrollHeld) !== JSON.stringify({ hash: "two", html: "latest", still: true }) || retries !== 2) bad.push("momentum must retain latest whole swap");
scrolling = false; boardReturning = true; swap("board", "three", "returning", false);
if (boardScrollHeld.hash !== "three" || retries !== 3) bad.push("returning must defer whole swap");
overview = true; swap("board", "four", "overview", true);
if (boardOverviewHeld.hash !== "four" || boardScrollHeld.hash !== "three") bad.push("overview retains independent deferred swap");
process.stdout.write(bad.join("\n"));`)
}

func TestBoardBadgePendingAndExplicitRelease(t *testing.T) {
	runNode(t, "board badge pending and explicit release", `
var bad = [];
function check(what, got, want) { if (JSON.stringify(got) !== JSON.stringify(want)) bad.push(what + ": got " + JSON.stringify(got) + ", want " + JSON.stringify(want)); }
var hidden = false, shown = true, overview = false, max = false, boardReturning = false, boardPending = new Set(), label = {}, pendingClass = false;
var boardBadge = { style: {}, querySelector: function () { return label; }, classList: { toggle: function (c, yes) { pendingClass = yes; } } };
var sc = { scrollTop: 100, getBoundingClientRect: function () { return { top: 30 }; }, scrollTo: function (opt) { target = opt; } }, target, raf = [], timers = [];
var board = {}, frames = [{ wbKeep: { cancelled: false } }], topics = [{ name: "a" }, { name: "b" }], calls = [];
var doc = { scrollingElement: {} };
function $() { return { getBoundingClientRect: function () { return { left: 100, width: 400 }; } }; }
function region() { return board; }
function topicScroller() { return sc; }
function visible() { return shown; }
function pageHidden() { return hidden; }
function wsT(key) { return key; }
var window = { WsOverview: { holding: function () { return overview; } }, WsCards: {
  maximized: function () { return max; }, held: function () { return {}; },
  release: function (names) { calls.push(["release", names]); return {}; }, settle: function () { calls.push(["settle"]); }
}, wbHistory: { keeping: function () { return { end: function () { calls.push(["end"]); } }; } } };
function flashBoard(names, onlyVisible) { calls.push(["flash", Array.from(names).sort(), onlyVisible]); }
function boardQ(sel) { return sel === ".doc-frame" ? frames : topics; }
function topicKey(n) { return n.name; }
function boardReleaseDeferred() { return hidden || overview; }
function boardRead() { return {}; }
function frameHeights() {}
function boardBoxes() { return [board]; }
function setFrameHeights() { calls.push(["heights"]); }
function paintBoardHolds() {}
function reducedMotion() { return true; }
function setTimeout(fn) { timers.push(fn); return timers.length; }
function clearTimeout() {}
function requestAnimationFrame(fn) { raf.push(fn); }
function boardAfterScroll() { calls.push(["after"]); }
`+dashboardFuncs(t, "paintBoardBadge", "clearBoardPending", "boardToTop")+`
paintBoardBadge(); check("idle badge down", [boardBadge.hidden, pendingClass], [false, false]);
sc.scrollTop = 4; paintBoardBadge(); check("badge threshold only", boardBadge.hidden, true); sc.scrollTop = 100;
boardPending.add("a"); paintBoardBadge(); check("one update has no count suffix", [pendingClass, label.textContent], [true, "js.board.hold.pill"]);
boardPending.add("b"); boardPending.add("a"); paintBoardBadge(); check("distinct topics supply count", label.textContent, "js.board.hold.pill · 2");
["hidden", "column", "overview", "max", "returning"].forEach(function (gate) {
  hidden = gate === "hidden"; shown = gate !== "column"; overview = gate === "overview"; max = gate === "max"; boardReturning = gate === "returning";
  paintBoardBadge(); check(gate + " hides badge", boardBadge.hidden, true);
});
hidden = overview = max = boardReturning = false; shown = true;
clearBoardPending(true); check("hand-top clear flashes only visible and never releases", [boardPending.size, calls], [0, [["flash", ["a", "b"], true]]]);
boardPending.add("a"); boardPending.add("b"); calls = []; overview = true; boardToTop(); check("overview blocks explicit release", calls, []); overview = false;
boardToTop(); check("click ends keep before one release/settle and restores heights", calls.slice(0, 5), [["end"], ["flash", ["a", "b"], false], ["release", ["a", "b"]], ["settle"], ["heights"]]);
check("click cancels late-height life and suppresses badge until arrival", [frames[0].wbKeep.cancelled, boardReturning, boardBadge.hidden, target], [true, true, true, { top: 0, behavior: "instant" }]);
sc.scrollTop = 0; raf.shift()(); check("arrival clears returning without starting keep", [boardReturning, boardPending.size, boardBadge.hidden], [false, 0, true]);
process.stdout.write(bad.join("\n"));`)
}
