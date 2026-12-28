//go:build browser

package wsdashboard

import (
	"regexp"
	"testing"
)

// TestHiddenFrameHoldsItsUpdatesUntilShown pins a framed page's side of the
// shell's visibility message (dashboard.js shFrameInit, connect,
// pageHidden, showRegions, tickTimes): browser-hidden tabs hold the newest
// regions while retaining light tracker events; a cached frame stops its
// stream and clock, suspends author frames, and ignores late socket events.
// Showing it drains held regions, reconnects once and catches the clock up.
// A message from any window but
// its parent is ignored. The cases execute under node when it is installed.
func TestHiddenFrameHoldsItsUpdatesUntilShown(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	js := mustAsset(t, "dashboard.js")
	block := func(what, pattern string) string {
		t.Helper()
		got := regexp.MustCompile(pattern).FindString(js)
		if got == "" {
			t.Fatalf("dashboard.js holds no %s", what)
		}
		return got
	}
	open := block("openStream", `(?s)\n  function openStream\(path, on\) \{.*?\n  \}\n`)
	connect := block("connected ... connect", `(?s)\n  var sseOn = true;\n.*?\n  // showRegions applies`)
	show := block("showRegions", `(?s)\n  function showRegions\(\) \{.*?\n  \}\n`)
	tick := block("tickTimes", `(?s)\n  function tickTimes\(\) \{.*?\n  \}\n`)
	frame := block("shFrameInit", `(?s)\n  function shFrameInit\(\) \{.*?\n  \}\n  // shShellInit`)
	hostGuard := block("compact host guard", `(?s)
  function shCompactHostClosed\(\) \{.*?
  \}
`)
	post := block("shPost", `(?s)\n  function shPost\(kind, m\) \{.*?\n  \}\n`)
	search := block("tkSearch", `(?s)\n  function tkSearch\(\) \{.*?\n  \}\n`)

	runNode(t, "hidden frame", "(function () {\n"+animationFrameHarness+streamPageHarness(t)+hostGuard+`
// Production bundles install the shared layout scheduler; it frames on the
// harness queue, so flushAnimationFrames drives its read and write phases.
window.requestAnimationFrame = requestAnimationFrame; window.cancelAnimationFrame = cancelAnimationFrame;
eval(require('./testdata/asset-source.cjs').readAssetSource('wswhiteboard', 'layout-phase.js'));
framed = true;
var parentWin = { got: [], hashes: [], layouts: [], postMessage: function (m, o) { parentWin.got.push([m.wsShell, o]); if (m.wsShell === "hash") parentWin.hashes.push(m.hash); if (m.wsShell === "layout") parentWin.layouts.push(m); } }, otherWin = {};
var listeners = {};
window.addEventListener = function (t, fn) { (listeners[t] = listeners[t] || []).push(fn); };
window.parent = parentWin;
window.scrollY = 0;
window.innerWidth = 1200;
location.origin = "http://localhost:1234";
location.hash = "";
var history = { pushState: function (s, t, u) { location.hash = u; }, replaceState: function (s, t, u) { location.hash = u; } };
doc.querySelector = function () { return null; };
doc.title = "sess - Werkschaft (alpha)";
var rootAttrs = {}, observers = [];
doc.body = {};
var MutationObserver = window.MutationObserver = function (fn) {
  this.fn = fn; this.nodes = []; this.disconnected = false;
  this.observe = function (node, opts) { if (!this.disconnected) this.nodes.push([node, opts]); observers.push(this); };
  this.disconnect = function () { this.disconnected = true; };
};
function matchesSimple(el, part) {
  part = part.trim();
  if (!part) return false;
  if (part === ":modal") return !!el._modal;
  var neg = part.match(/:not\(\[([^\]]+)\]\)/);
  if (neg) { if (el.hasAttribute(neg[1])) return false; part = part.replace(neg[0], ""); }
  var attrRe = /\[([^\]]+)\]/g, m;
  while ((m = attrRe.exec(part))) if (!el.hasAttribute(m[1])) return false;
  part = part.replace(/\[[^\]]+\]/g, "");
  var tag = part.match(/^[a-zA-Z][a-zA-Z0-9-]*/);
  if (tag) { if (String(el.tagName || "").toLowerCase() !== tag[0].toLowerCase()) return false; part = part.slice(tag[0].length); }
  var ids = part.match(/#[a-zA-Z0-9_-]+/g) || [];
  for (var ii = 0; ii < ids.length; ii++) if (el.id !== ids[ii].slice(1)) return false;
  var cls = part.match(/\.[a-zA-Z0-9_-]+/g) || [];
  for (var ci = 0; ci < cls.length; ci++) if (!el.classList.contains(cls[ci].slice(1))) return false;
  return true;
}
function matchesSelector(el, sel) { return String(sel).split(",").some(function (part) { return matchesSimple(el, part); }); }
function makeEl(tag, classes, attrs) {
  var cls = new Set(classes || []);
  var a = Object.create(null);
  if (attrs) Object.keys(attrs).forEach(function (k) { a[k] = String(attrs[k]); });
  var el = {
    nodeType: 1, tagName: String(tag || "div").toUpperCase(), id: (attrs && attrs.id) || "",
    parentNode: null, isConnected: true, _children: [], _rects: [],
    classList: {
      contains: function (c) { return cls.has(c); },
      add: function (c) { cls.add(c); },
      remove: function (c) { cls.delete(c); }
    },
    hasAttribute: function (k) { return k in a; },
    getAttribute: function (k) { return k in a ? a[k] : null; },
    setAttribute: function (k, v) { a[k] = String(v); if (k === "id") el.id = String(v); },
    removeAttribute: function (k) { delete a[k]; },
    matches: function (sel) { return matchesSelector(el, sel); },
    closest: function (sel) {
      for (var node = el; node; node = node.parentNode) if (node.matches(sel)) return node;
      return null;
    },
    querySelectorAll: function (sel) {
      var out = [];
      (function walk(nodes) {
        for (var i = 0; i < nodes.length; i++) {
          if (nodes[i].matches(sel)) out.push(nodes[i]);
          walk(nodes[i]._children);
        }
      })(el._children);
      return out;
    },
    getClientRects: function () { return el._rects; }
  };
  return el;
}
function childOf(parent, el) { el.parentNode = parent; parent._children.push(el); return el; }
var box = { left: 0, top: 0, right: 10, bottom: 10 };
function fireAttr(el, name) {
  observers.slice().forEach(function (o) {
    if (o.disconnected) return;
    if (o.nodes.some(function (pair) {
      var opts = pair[1];
      return pair[0] === el && opts && opts.attributes && (!opts.attributeFilter || opts.attributeFilter.indexOf(name) >= 0);
    })) o.fn([{ type: "attributes", target: el, attributeName: name }]);
  });
}
function setOwnerAttr(el, name, value) {
  if (value === null) el.removeAttribute(name); else el.setAttribute(name, value);
  fireAttr(el, name);
}
function fireBodyChild(added, removed) {
  observers.filter(function (o) {
    return !o.disconnected && o.nodes.some(function (pair) { return pair[0] === doc.body && pair[1] && pair[1].childList; });
  }).forEach(function (o) { o.fn([{ addedNodes: added || [], removedNodes: removed || [] }]); });
}
function addOwner(el) { var wrapper = makeEl("div"); childOf(wrapper, el); fireBodyChild([wrapper], []); return wrapper; }
function removeOwner(wrapper) { fireBodyChild([], [wrapper]); }
var root = { toggleAttribute: function (k, on) { if (on) rootAttrs[k] = true; else delete rootAttrs[k]; }, setAttribute: function (k) { rootAttrs[k] = true; }, removeAttribute: function (k) { delete rootAttrs[k]; }, hasAttribute: function (k) { return !!rootAttrs[k]; }, clientWidth: 1200 };
function CustomEvent(type) { this.type = type; }
var pauses = [], mounted = 0;
function pauseDocFrames(paused) { pauses.push(paused); }
function mountFramesPaced() { mounted++; }
var unstaged = 0;
function shUnstage() { unstaged++; }
function region() { return null; }
function $() { return null; }
var searchOpens = 0; window.WsCommandModalOwner = {trigger:function(){searchOpens++;}};
var mode = "session", rid = "rid1", worktree = "", hiddenRegions = {}, modeHash = "", liveMode = false, tlHeld = {};
function held() { return ""; }
function boardInputFull() { return null; }
function trackerLost() {}
function trackerNudge(rev) { log.push("nudge:" + rev); }
function swap(name, hash, html) { log.push("swap:" + name + "." + hash); }
// The board's shell-return window is pinned by testdata/board-home-ack.test.cjs.
function boardReturnShown() {}
function boardReturnEnd() {}
function tlHold(name) { log.push("hold:" + name); }
function tlCount() {}
function tlShown() {}
function modeChanged() {}
function syncBadge() {}
function banner() {}
function apScan() {}
function frag() {}
function railKey() {}
function railPopOpen() {}
function setTheme() {}
var settings = [];
function setLayout(v) { settings.push(["layout", v]); }
function setInput(v) { settings.push(["input", v]); }
var times = 0, tickLast = 0, tickSets = { times: new Map([[{}, 0]]), paces: new Set() };
function fmtTime() { times++; }
function pace() {}
Date.now = function () { return 0; };
q = function (sel) {
  if (/time\[data-ms\]/.test(sel)) return [{}];
  if (sel === "#sse") return [indicator];
  return [];
};
doc.querySelectorAll = q;
`+mustAsset(t, "shell.js")+dashboardFuncs(t, "docHidden", "syncPageVisibility")+open+connect+show+tick+post+search+frame+`
connect();
shFrameInit();
flushAnimationFrames();
var s = sockets[0];
var bodyObservers = observers.filter(function (o) { return o.nodes.some(function (p) { return p[0] === doc.body; }); });
check("the body child-list watch registers appended owner subtrees without a body subtree attribute watch",
  [bodyObservers.some(function (o) { return o.nodes.some(function (p) { return p[0] === doc.body && p[1] && p[1].childList && !p[1].subtree; }); }),
   bodyObservers.every(function (o) { return o.nodes.every(function (p) { return !(p[0] === doc.body && (p[1].subtree || p[1].attributes)); }); })], [true, true]);
check("a framed session page opts into topic and tree rows without the rail", s.url, "ws://localhost:1234/s/rid1/events?h=&frame=1&topics=1&itemstates=1&treerows=1&entryrows=1&panelrows=1&rowdelta=2&display=1");
s.onopen({});
function fromShell(m, src) { m.wsShell = m.wsShell || "shown"; listeners.message.forEach(function (fn) { fn({ source: src || parentWin, origin: location.origin, data: m }); }); flushAnimationFrames(); }
fromShell({ wsShell: "settings", layout: "tabs", input: "mod" }, otherWin);
check("another window cannot change settings", settings, []);
fromShell({ wsShell: "settings", layout: "tabs", input: "mod" });
check("shell settings apply without consulting storage", settings, [["layout", "tabs"], ["input", "mod"]]);
fromShell({ wsShell: "search" }, otherWin);
check("another window cannot open search", searchOpens, 0);
fromShell({ wsShell: "search" });
check("the shell opens the palette without a hidden header trigger", searchOpens, 1);
s.msg("region", { name: "board", hash: "1", html: "" });
tickTimes();
check("a shown frame applies regions and ticks the clock", [log, times], [["swap:board.1"], 1]);
log = [];
fromShell({ shown: false }, otherWin);
s.msg("region", { name: "board", hash: "2", html: "" });
check("a message from another window is ignored", log, ["swap:board.2"]);
log = [];
doc.hidden = true; syncPageVisibility();
s.msg("region", { name: "board", hash: "3", html: "" });
s.msg("region", { name: "convlive", hash: "4", html: "" });
s.msg("region", { name: "board", hash: "5", html: "" });
s.msg("tracker", { rev: 7 });
s.msg("tracker", { rev: 8 });
tickTimes();
check("a browser-hidden frame holds regions and skips the clock while light tracker events act",
  [log, Object.keys(hiddenRegions), hiddenRegions.board.hash, times],
  [["hold:board", "hold:convlive", "hold:board", "nudge:7", "nudge:8"], ["convlive", "board"], "5", 1]);
doc.hidden = false;
log = [];
fromShell({ shown: false });
check("caching closes the stream and pauses, never unmounts, the doc frames", [s.closed, pauses.join(), root.hasAttribute("data-animation-paused")], [true, "true", true]);
s.msg("region", { name: "board", hash: "late", html: "" });
s.msg("tracker", { rev: 99 });
s.fail(); advance(10000); tickTimes();
check("cached frames ignore late events and never retry or tick", [log, sockets.length, times, hiddenRegions.board.hash], [[], 1, 1, "5"]);
fromShell({ shown: true });
check("shown, it applies each held region once in arrival order and resumes rendering",
  [log, Object.keys(hiddenRegions), shTrackerRev, times, mounted, sockets.length, root.hasAttribute("data-animation-paused"), pauses.join()],
  [["swap:convlive.4", "swap:board.5"], [], null, 2, 1, 2, false, "true,false"]);
check("resumed stream requests display work", sockets[1].url, s.url);
check("a shown message releases the staged loads, a hidden or foreign one does not", unstaged, 1);
log = [];
s = sockets[1]; s.onopen({});
s.msg("region", { name: "board", hash: "6", html: "" });
s.msg("tracker", { rev: 9 });
check("and then acts on updates as they come", log, ["swap:board.6", "nudge:9"]);
history.pushState(null, "", "#/store");
check("the frame posted its ready, title, deferred layout, and hash route to its parent only", parentWin.got.map(function (x) { return x.join(" "); }), ["ready http://localhost:1234", "title http://localhost:1234", "layout http://localhost:1234", "hash http://localhost:1234"]);
history.replaceState(null, "", "#/store/item");
location.hash = "#/back";
listeners.popstate.forEach(function (fn) { fn({}); });
location.hash = "#/typed";
listeners.hashchange.forEach(function (fn) { fn({}); });
check("each way a hash route moves posts its hash", parentWin.hashes, ["#/store", "#/store/item", "#/back", "#/typed"]);
function popover() { fromShell({ wsShell: "sync" }); return parentWin.layouts[parentWin.layouts.length - 1].popover; }
var linkMenu = makeEl("div", ["lmenu"]);
linkMenu._rects = [box];
var linkWrap = addOwner(linkMenu);
check("a visible link menu lifts its frame above the shell header", popover(), true);
check("a lifted page drops its background so the shell header and rail show beneath", "data-lifted" in rootAttrs, true);
linkMenu._rects = [];
setOwnerAttr(linkMenu, "hidden", "");
check("a menu with no layout does not lift the frame", popover(), false);
linkMenu._rects = [box];
setOwnerAttr(linkMenu, "hidden", null);
var railPop = makeEl("div", ["rpop"]);
railPop._rects = [box];
var railWrap = addOwner(railPop);
check("a link menu and rail popover share the frame layer", popover(), true);
linkMenu._rects = [];
setOwnerAttr(linkMenu, "hidden", "");
check("closing the link menu preserves another visible popover", popover(), true);
setOwnerAttr(railPop, "hidden", "");
check("closing the last popover restores the shell layer", popover(), false);
check("closing the last popover restores the page background", "data-lifted" in rootAttrs, false);
var hoverCard = makeEl("div", ["rpop", "shp"]);
hoverCard._rects = [box];
var hoverWrap = addOwner(hoverCard);
check("a visible read-only hover card does not lift the frame over the shell header and rail", popover(), false);
check("a hover card keeps the page background", "data-lifted" in rootAttrs, false);
setOwnerAttr(railPop, "hidden", null);
check("an interactive popover beside a hover card still lifts the frame", popover(), true);
setOwnerAttr(railPop, "hidden", "");
removeOwner(railWrap);
removeOwner(hoverWrap);
var drawer = makeEl("div", ["tk-drawer"], {open: ""});
drawer._rects = [box];
var drawerWrap = addOwner(drawer);
check("an open tracker drawer lifts its frame above the shell rail and header", popover(), true);
check("an open tracker drawer drops the page background while lifted", "data-lifted" in rootAttrs, true);
drawer._rects = [];
setOwnerAttr(drawer, "hidden", "");
check("a display-none tracker drawer (paged mode) does not lift the frame", popover(), false);
setOwnerAttr(drawer, "open", null);
removeOwner(drawerWrap);
check("closing the tracker drawer restores the shell layer", popover(), false);
check("closing the tracker drawer restores the page background", "data-lifted" in rootAttrs, false);
process.stdout.write(bad.join("\n"));
})();
`)
}

// TestShellSwitchesFramesThroughItsGlue pins the shell's side of the frames
// (dashboard.js's shell block): it takes the frame it loaded with by its
// address's path and hash (a query such as a LAN token is not the page's),
// trusts a message only from one of its frames on its own origin, shows a
// page once its fresh frame loaded (pushState on a pick, none on popstate),
// saves drafts before a destructive swap, retains the current page on
// cancellation, and ignores removed frames. The same cases run directly with
// node --test, without a daemon or a Go-built fixture.
func TestShellSwitchesFramesThroughItsGlue(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNode(t, "shell lifecycle", `require("./testdata/shell-lifecycle.test.cjs")().then(() => {}, error => { throw error; });`)
}

// TestShellHotkeyForwarderLeavesSearchKeysToTerminals exercises the compiled
// command owner through shell and frame transports: approved chords toggle once,
// bare slash opens, editors retain slash, and terminals keep their native keys.
func TestShellHotkeyForwarderLeavesSearchKeysToTerminals(t *testing.T) {
	if testing.Short() {
		t.Skip("Node transport fixture")
	}
	raw, err := commandShortcutScript()
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) == 0 {
		t.Skip("frontend build required")
	}
	runNodeTestSuite(t, "testdata/companion-shortcut.test.cjs")
}
