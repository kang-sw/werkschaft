//go:build browser

package wsdashboard

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestIdeShellPhase2BottomBarJS verifies botFit, live botWatch resizing
// (every BOT_STAGES step from the full handle down to the .bu mini trigger) and
// upward viewport-clamped popover placement for #shell-bottom anchors.
func TestIdeShellPhase2BottomBarJS(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	railJS, _ := json.Marshal(mustAsset(t, "rail.js"))
	popJS, _ := json.Marshal(mustAsset(t, "dashboard-rail-popovers.js"))
	runNode(t, "phase 2 bottom bar fit and upward popover placement", "var RAIL_JS = "+string(railJS)+", POP_JS = "+string(popJS)+";\n"+`
var bad = [];
function check(what, got, want) {
  if (JSON.stringify(got) !== JSON.stringify(want)) {
    bad.push(what + ": got " + JSON.stringify(got) + ", want " + JSON.stringify(want));
  }
}

// 1. WsRail.botFit toggles .bu when .usage-toggle overflows #slot-bot-right and clears when wide.
var rw = {};
new Function("window", "module", RAIL_JS)(rw, undefined);
var R = rw.WsRail;
check("WsRail exports botFit/botWatch", [typeof R.botFit, typeof R.botWatch], ["function", "function"]);

function makeBar(rightClientW, rightScrollW, btnRect, rightRect) {
  var classes = new Set();
  var btn = { getBoundingClientRect: function () { return btnRect; } };
  var right = {
    clientWidth: rightClientW,
    scrollWidth: rightScrollW,
    getBoundingClientRect: function () { return rightRect; },
    querySelector: function (sel) { return sel === ".usage-toggle" ? btn : null; }
  };
  return {
    classes: classes,
    classList: {
      add: function (c) { classes.add(c); },
      remove: function (c) { classes.delete(c); },
      contains: function (c) { return classes.has(c); }
    },
    querySelector: function (sel) { return sel.indexOf("bot-right") >= 0 ? right : null; }
  };
}

var wideBar = makeBar(400, 260, { left: 1000, right: 1260, width: 260 }, { left: 860, right: 1260, width: 400 });
check("botFit keeps full usage when right cell has room", [R.botFit(wideBar), wideBar.classList.contains("bu")], [0, false]);

var tightBar = makeBar(120, 260, { left: 1000, right: 1260, width: 260 }, { left: 1140, right: 1260, width: 120 });
check("botFit adds .bu when right cell overflows", [R.botFit(tightBar), tightBar.classList.contains("bu")], [1, true]);

// 1px rounding slack between scrollWidth and clientWidth must not collapse a pill that fits.
var roundBar = makeBar(400, 401, { left: 1000, right: 1260, width: 260 }, { left: 860, right: 1260, width: 400 });
check("botFit ignores 1px scroll/client rounding noise", [R.botFit(roundBar), roundBar.classList.contains("bu")], [0, false]);
var overBar = makeBar(400, 402, { left: 1000, right: 1260, width: 260 }, { left: 860, right: 1260, width: 400 });
check("botFit still collapses on a real 2px scroll overflow", [R.botFit(overBar), overBar.classList.contains("bu")], [1, true]);
var STAGES = ["bu-compact", "bu-icons", "bu-percent", "bu", "bu-nokbd"];
function stagesOf(bar) { return STAGES.filter(function (c) { return bar.classList.contains(c); }); }
check("botFit collapse keeps the classes of every earlier stage", [stagesOf(tightBar), stagesOf(wideBar)], [STAGES, []]);

// The stages in order: compact pill, folded left labels (more room in the right
// cell), percentages instead of meters, .bu, then the hidden camera shortcut (more
// room again). It returns 1 once .bu is on.
function makeStageBar(fullW, compactW, labelW, percentW, keysW) {
  var classes = new Set(), rightW = 0;
  var btn = { getBoundingClientRect: function () {
    var w = classes.has("bu") ? 24 : classes.has("bu-percent") ? percentW : classes.has("bu-compact") ? compactW : fullW;
    return { left: 1260 - w, right: 1260, width: w };
  } };
  function room() { return rightW + (classes.has("bu-icons") ? labelW : 0) + (classes.has("bu-nokbd") ? keysW : 0); }
  var right = {
    get clientWidth() { return room(); },
    get scrollWidth() { return room(); },
    getBoundingClientRect: function () { return { left: 1260 - room(), right: 1260, width: room() }; },
    querySelector: function (sel) { return sel === ".usage-toggle" ? btn : null; }
  };
  return {
    resize: function (w) { rightW = w; return this; },
    classList: {
      add: function (c) { classes.add(c); },
      remove: function (c) { classes.delete(c); },
      contains: function (c) { return classes.has(c); }
    },
    querySelector: function (sel) { return sel.indexOf("bot-right") >= 0 ? right : null; }
  };
}
function stageFit(bar) { return [R.botFit(bar), stagesOf(bar)]; }
var stageBar = makeStageBar(300, 200, 40, 150, 30);
check("botFit keeps the full pill when it fits", stageFit(stageBar.resize(300)), [0, []]);
check("botFit compacts the pill first", stageFit(stageBar.resize(299)), [0, STAGES.slice(0, 1)]);
check("botFit keeps the labels while the compact pill fits", stageFit(stageBar.resize(200)), [0, STAGES.slice(0, 1)]);
check("botFit folds the labels next", stageFit(stageBar.resize(199)), [0, STAGES.slice(0, 2)]);
check("botFit keeps the pill while the folded labels make room", stageFit(stageBar.resize(160)), [0, STAGES.slice(0, 2)]);
check("botFit swaps the meters for percentages next", stageFit(stageBar.resize(159)), [0, STAGES.slice(0, 3)]);
check("botFit keeps the percentages while they fit", stageFit(stageBar.resize(110)), [0, STAGES.slice(0, 3)]);
check("botFit collapses to .bu next", stageFit(stageBar.resize(109)), [1, STAGES.slice(0, 4)]);
check("botFit keeps the shortcut while the mini trigger fits", stageFit(makeStageBar(300, 200, 10, 150, 30).resize(14)), [1, STAGES.slice(0, 4)]);
check("botFit hides the shortcut last", stageFit(makeStageBar(300, 200, 10, 150, 30).resize(13)), [1, STAGES]);
check("botFit passes over percentages wider than the meters", stageFit(makeStageBar(300, 200, 40, 210, 30).resize(159)), [1, STAGES.slice(0, 4)]);
check("botFit restores the full pill after widening", stageFit(stageBar.resize(400)), [0, []]);

// 1b. botWatch on a fake bar whose box widths follow from its classes, driven by a
// fake ResizeObserver. In px, with an 8px gap on each side of the middle track:
//   right cell  handle 270 full, 186 compact, 154 as percentages, 24 mini; plus 6 + 30 locks
//   left cell   Home 68 (icon 22), Memo 88 (icon and count 42), armed camera 101 (24 without
//               its shortcut), 2 between them: 261, 169 as icons, 92 without the shortcut
// States are the first letters of the stages: Compact, Icons, Percent, Mini, Keys.
function makeWatch(camera) {
  var state = { width: 1000, alert: 0, locks: 30, floor: false }, classes = new Set(), observer, room;
  function on(c) { return classes.has(c); }
  function el(cls, width, children) {
    var node = { children: children || [], width: width };
    node.classList = { contains: function (c) { return cls.split(" ").indexOf(c) >= 0; } };
    // Enough of a selector engine: the last class of each comma part.
    node.querySelectorAll = function (sel) {
      var want = sel.split(",").map(function (part) { return (part.trim().match(/\.([\w-]+)$/) || [])[1]; }), out = [];
      (function visit(n) {
        n.children.forEach(function (c) {
          if (want.some(function (w) { return w && c.classList.contains(w); })) out.push(c);
          visit(c);
        });
      })(node);
      return out;
    };
    node.querySelector = function (sel) { return node.querySelectorAll(sel)[0] || null; };
    return node;
  }
  function fixed(w) { return function () { return w; }; }
  function label(w) { return el("bot-lbl", function () { return state.floor ? 0 : w; }); }
  function icons() { return state.floor || on("bu-icons"); }
  var cells = [
    el("bot-btn rail-home", function () { return icons() ? 22 : 68; }, [el("i", fixed(12)), label(40)]),
    el("bot-btn memo-count", function () { return icons() ? 42 : 88; }, [el("i", fixed(12)), label(40), el("memo-badge", fixed(16))])
  ];
  if (camera) cells.push(el("bot-btn camera-toggle", function () { return on("bu-nokbd") ? 24 : 101; }, [el("i", fixed(12)), el("wcam-kbd", fixed(72))]));
  function leftW() { return cells.reduce(function (sum, c) { return sum + c.width(); }, 2 * (cells.length - 1)); }
  // The third track: what the left cell leaves, or beside a centred alert at most half of what the alert leaves.
  function rightW() {
    var inner = state.width - 16, left = leftW();
    if (!state.alert) return Math.max(0, inner - left);
    var sides = inner - Math.max(0, Math.min(state.alert, inner - left));
    return Math.max(0, Math.min(sides / 2, sides - left));
  }
  var meters = [0, 1].map(function () { return el("usage-meter", null, [el("qm", null), el("usage-pct", fixed(20))]); });
  var harness = el("usage-harness", function () {
    return 100 + 2 * (on("bu-percent") ? 20 : on("bu-compact") ? 36 : 56) + (on("bu-compact") ? 0 : 44);
  }, meters.concat(el("usage-column", fixed(40))));
  var toggle = el("usage-toggle", null, [el("usage-mini", null), harness]);
  var bar = el("shell-bottom", function () { return state.width; }, [
    el("bot-left", leftW, cells), el("bot-right", rightW, [toggle, el("locks", function () { return state.locks; })])
  ]);
  bar.classList = {
    contains: on,
    toggle: function (c, want) { if (want) classes.add(c); else classes.delete(c); }
  };
  bar.appendChild = function (node) { room = node; };
  bar.ownerDocument = { createElement: function () { return el("bot-usage-room", rightW); } };
  function FakeMutations() {}
  FakeMutations.prototype = { observe: function () {}, disconnect: function () {} };
  function FakeResize(fn) { this.fn = fn; this.seen = new Map(); observer = this; }
  FakeResize.prototype = {
    observe: function (node) { this.seen.set(node, null); },
    disconnect: function () { this.seen.clear(); },
    // Reports the boxes that changed since the last report, like one frame. False when none did.
    deliver: function () {
      var seen = this.seen, entries = [];
      seen.forEach(function (was, node) {
        var w = node.width();
        if (w === was) return;
        seen.set(node, w);
        // Only a removed label has no box at all; a squeezed track still has its height.
        var size = [{ inlineSize: w, blockSize: state.floor && node.classList.contains("bot-lbl") ? 0 : 20 }];
        entries.push(node === bar ? { target: node, contentBoxSize: size } : { target: node, borderBoxSize: size });
      });
      if (entries.length) this.fn(entries);
      return entries.length > 0;
    }
  };
  var tokens = { "--qm-w": "56px", "--qm-w-compact": "36px" };
  R.botWatch(bar, {
    ResizeObserver: FakeResize, MutationObserver: FakeMutations, addEventListener: function () {},
    document: { body: {}, querySelector: function () { return null; } },
    getComputedStyle: function (node) {
      return node === room ? { gridColumnStart: state.alert ? "3" : "2" } : { getPropertyValue: function (name) { return tokens[name]; } };
    }
  });
  return function (change) {
    Object.assign(state, change);
    for (var i = 0; i < 10; i++) {
      if (!observer.deliver()) return STAGES.map(function (c, n) { return on(c) ? "CIPMK"[n] : ""; }).join("");
    }
    return "never settles";
  };
}
function states(bar, widths) { return widths.map(function (w) { return bar({ width: w }); }); }
var plain = makeWatch(true);
check("botWatch steps down on each side of every limit",
  states(plain, [583, 582, 499, 498, 407, 406, 375, 374, 245, 244, 100]),
  ["", "C", "C", "CI", "CI", "CIP", "CIP", "CIPM", "CIPM", "CIPMK", "CIPMK"]);
check("botWatch steps up at the same limits, the labels 16px later",
  states(plain, [244, 245, 374, 375, 406, 407, 499, 514, 515, 582, 583]),
  ["CIPMK", "CIPM", "CIPM", "CIP", "CIP", "CI", "CI", "CI", "C", "C", ""]);
check("botWatch keeps shown labels inside the margin", states(plain, [514, 499]), ["C", "C"]);
check("botWatch keeps shown labels while a neighbour moves inside the margin",
  [plain({ width: 507 }), plain({ locks: 36 }), plain({ locks: 26 }), plain({ locks: 30 })], ["C", "C", "C", "C"]);
check("botWatch keeps folded labels while a neighbour moves inside the margin",
  [plain({ width: 498 }), plain({ width: 507 }), plain({ locks: 36 }), plain({ locks: 26 }), plain({ locks: 30 })], ["CI", "CI", "CI", "CI", "CI"]);
check("botWatch jumps from the last state to the first and back", states(plain, [100, 1000, 100]), ["CIPMK", "", "CIPMK"]);
check("botWatch keeps icons and the compact handle where CSS folds the labels",
  [plain({ width: 1000, floor: true }), plain({ width: 400 }), plain({ width: 1000, floor: false })], ["CI", "CIP", ""]);

// A centred 300px alert. The left cell of 158 is narrower than half of what the alert
// leaves, so that half is the cap: the labels stay and the handle alone steps down.
var capped = makeWatch(false);
check("botWatch keeps the labels where the alert caps the right cell",
  [capped({ width: 927, alert: 300 })].concat(states(capped, [926, 759, 758, 695, 694, 758, 759, 927])),
  ["", "C", "C", "CP", "CP", "CPM", "CP", "C", ""]);
// The left cell of 261 is the wider side: folding it does give the handle room.
var wide = makeWatch(true);
check("botWatch folds the labels where the left cell squeezes the handle beside an alert",
  [wide({ width: 927, alert: 300 })].concat(states(wide, [926, 799, 798, 814, 815])),
  ["", "C", "C", "CI", "CI", "C"]);
check("botWatch folds the labels that leave the alert itself no room",
  [wide({ width: 1000, alert: 0 }), wide({ width: 870, alert: 600 }), wide({ width: 1000, alert: 0 })], ["", "CIPM", ""]);

// 2. Extract and run railPopPlace for bottom-bar anchors (upward clamped) vs non-bottom-bar anchors.
var m = POP_JS.match(/function railPopPlace\(phased\) \{[\s\S]*?\n  \}/);
var box = POP_JS.match(/function railPopBox\(el, constraints, phased, place\) \{[\s\S]*?\n  \}/);
if (!box) throw new Error("missing railPopBox");
if (!m) { bad.push("missing railPopPlace in dashboard-rail-popovers.js"); }
else {
  function runPlace(opts) {
    var el = { style: {}, offsetWidth: opts.w, offsetHeight: opts.h };
    var btn = { getBoundingClientRect: function () { return opts.anchor; } };
    var rp = { kind: opts.kind, P: { el: el } };
    var botBarEl = opts.inBar ? { contains: function (x) { return x === btn; } } : null;
    var root = { clientWidth: opts.vw, clientHeight: opts.vh };
    var place = new Function(
      "railPopBtn", "rp", "root", "window", "botBarEl", "railEl", "WsRail",
      box[0] + "\n" + m[0] + "\nrailPopPlace();"
    );
    place(
      function () { return btn; }, rp, root, { innerWidth: opts.vw, innerHeight: opts.vh },
      botBarEl, { getBoundingClientRect: function () { return { left: 0, right: 280, width: 280 }; } }, R
    );
    return el.style;
  }

  // Settings (#gear) in bottom-left opens upward, left-aligned to anchor.
  var st1 = runPlace({ kind: "settings", inBar: true, vw: 1200, vh: 800, w: 280, h: 320, anchor: { top: 777, bottom: 797, left: 118, right: 140 } });
  check("settings upward bottom-left placement", [st1.top, st1.left, st1.maxHeight], ["451px", "118px", "763px"]);

  // Usage (.usage-toggle) in bottom-right opens upward, right-aligned to anchor.
  var st2 = runPlace({ kind: "usage", inBar: true, vw: 1200, vh: 800, w: 360, h: 400, anchor: { top: 777, bottom: 797, left: 1020, right: 1192 } });
  check("usage upward bottom-right placement", [st2.top, st2.left, st2.maxHeight], ["371px", "832px", "763px"]);

  // Tall popover in short viewport clamps top to 8px and caps maxHeight to a.top - 14.
  var st3 = runPlace({ kind: "usage", inBar: true, vw: 400, vh: 300, w: 390, h: 500, anchor: { top: 277, bottom: 297, left: 360, right: 392 } });
  check("short narrow viewport clamps top, left, and maxHeight", [st3.top, st3.left, st3.maxHeight], ["8px", "8px", "263px"]);

  // Unframed/non-bottom-bar anchor opens downward via WsRail.popPlace. The plan-usage
  // popover clamps its maxHeight to the larger viewport side (800 - 36 - 4 - 8 = 752);
  // every other kind still clears it.
  var st4 = runPlace({ kind: "usage", inBar: false, vw: 1200, vh: 800, w: 300, h: 200, anchor: { top: 0, bottom: 36, left: 500, right: 700 } });
  check("unframed usage anchor clamps maxHeight to viewport space and opens downward", [st4.maxHeight, parseInt(st4.top, 10) >= 36], ["752px", true]);
  var st5 = runPlace({ kind: "settings", inBar: false, vw: 1200, vh: 800, w: 300, h: 200, anchor: { top: 0, bottom: 36, left: 500, right: 700 } });
  check("unframed non-usage anchor clears maxHeight and opens downward", [st5.maxHeight, parseInt(st5.top, 10) >= 36], ["", true]);
}

process.stdout.write(bad.join("\n"));
`)
	t.Run("botWatch", func(t *testing.T) {
		wstestutil.RequirePlaywright(t)
		runNode(t, "bottom bar usage label fit", `
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
const {applyDefaultTimeouts} = require('../wstestutil/js/testwait.cjs');
const {readAssetSource} = require('./testdata/asset-source.cjs');
(async () => {
  const browser = await chromium.launch({headless: true,
    ...(process.env.WS_CHROMIUM_EXECUTABLE ? {executablePath: process.env.WS_CHROMIUM_EXECUTABLE} : {})});
  try {
    const page = await browser.newPage({viewport: {width: 340, height: 400}});
    applyDefaultTimeouts(page);
    await page.setContent('<!doctype html><div class="shell-bottom">' +
      '<div class="bot-left"><span style="width:160px">Settings</span></div><div class="bot-center"></div>' +
      '<div id="slot-bot-right" class="bot-right"><span>Locks</span><button class="usage-toggle">' +
      '<span class="usage-mini">%</span><span class="usage-harness">Monthly plan usage and remaining balance</span>' +
      '</button></div></div>');
    for (const file of ['dashboard-ide-shell.css', 'usage.css']) {
      await page.addStyleTag({content: readAssetSource('wsdashboard', file)});
    }
    await page.addScriptTag({content: readAssetSource('wswhiteboard', 'layout-phase.js')});
    await page.addScriptTag({content: readAssetSource('wsdashboard', 'rail.js')});
    await page.evaluate(() => window.WsRail.botWatch(document.querySelector('.shell-bottom'), window));
    const fits = compact => page.waitForFunction(expected => {
      const bar = document.querySelector('.shell-bottom');
      const button = bar.querySelector('.usage-toggle');
      const mini = button.querySelector('.usage-mini');
      const label = button.querySelector('.usage-harness');
      const right = button.parentElement.getBoundingClientRect();
      const pill = button.getBoundingClientRect();
      const visible = (expected ? mini : label).getBoundingClientRect();
      return bar.classList.contains('bu') === expected &&
        (getComputedStyle(mini).display !== 'none') === expected &&
        (getComputedStyle(label).visibility === 'visible') !== expected &&
        visible.width > 0 && visible.left >= pill.left - 0.5 && visible.right <= pill.right + 0.5 &&
        pill.left >= right.left - 0.5 && pill.right <= right.right + 0.5;
    }, compact);
    await fits(true);
    await page.setViewportSize({width: 900, height: 400});
    await fits(false);
    await page.setViewportSize({width: 340, height: 400});
    await fits(true);
    // drawFooter replaces the label nodes even while the compact trigger is visible.
    await page.evaluate(() => {
      const label = document.querySelector('.usage-harness');
      const next = label.cloneNode(false);
      next.textContent = '20%';
      label.replaceWith(next);
    });
    await fits(false);
    await page.evaluate(() => { document.querySelector('.usage-harness').textContent = 'Usage '.repeat(12); });
    await fits(true);
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
`)
	})
	t.Run("botWatchStages", func(t *testing.T) {
		wstestutil.RequirePlaywright(t)
		runNode(t, "bottom bar stage order and boundaries", `
require('./testdata/bottom-bar-stages.browser.cjs').run()
  .catch(error => { console.error(error); process.exitCode = 1; });
`)
	})
	t.Run("botWatchCompact", func(t *testing.T) {
		wstestutil.RequirePlaywright(t)
		runNode(t, "bottom bar compact meters across redraws and resizes", `
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
const {applyDefaultTimeouts} = require('../wstestutil/js/testwait.cjs');
const {readAssetSource} = require('./testdata/asset-source.cjs');
// Static meters in the drawFooter DOM contract (geometry vars for both widths).
const meter = (kind, tag, w, wc) => '<span class="usage-meter" data-kind="' + kind + '"><span class="usage-wtag">' + tag + '</span>' +
  '<span class="qm"><i class="qm-track"><i class="qm-fill" style="--w:' + w + 'px;--wc:' + wc + 'px"></i></i>' +
  '<i class="qm-burn over" style="--x:40px;--w:16px;--xc:26px;--wc:10px"></i></span><span class="usage-pct" aria-hidden="true">46%</span></span>';
const group = () => '<span class="usage-harness"><span class="usage-mark">C</span>' +
  meter('five_hour', '5h', 11, 7) + meter('seven_day', 'wk', 22, 14) + '</span>';
(async () => {
  const browser = await chromium.launch({headless: true,
    ...(process.env.WS_CHROMIUM_EXECUTABLE ? {executablePath: process.env.WS_CHROMIUM_EXECUTABLE} : {})});
  try {
    const page = await browser.newPage({viewport: {width: 1400, height: 400}});
    applyDefaultTimeouts(page);
    await page.setContent('<!doctype html><div class="shell-bottom">' +
      '<div class="bot-left"><span>Settings</span></div><div class="bot-center"></div>' +
      '<div id="slot-bot-right" class="bot-right"><span>Locks</span><button class="usage-toggle">' +
      '<span class="usage-mini">%</span>' + group() + group() + '</button></div></div>');
    for (const file of ['dashboard-ide-shell.css', 'usage.css']) {
      await page.addStyleTag({content: readAssetSource('wsdashboard', file)});
    }
    await page.addScriptTag({content: readAssetSource('wswhiteboard', 'layout-phase.js')});
    await page.addScriptTag({content: readAssetSource('wsdashboard', 'rail.js')});
    await page.evaluate(() => window.WsRail.botWatch(document.querySelector('.shell-bottom'), window));
    // Stage (.bu-compact, .bu): meters at the token width, unclipped on one line until .bu.
    const stage = (narrow, mini) => page.waitForFunction(([narrow, mini]) => {
      const bar = document.querySelector('.shell-bottom');
      const button = bar.querySelector('.usage-toggle');
      const right = button.parentElement;
      const rbox = right.getBoundingClientRect(), pill = button.getBoundingClientRect();
      const boxes = [...button.querySelectorAll('.qm')];
      const want = parseFloat(getComputedStyle(button).getPropertyValue(narrow ? '--qm-w-compact' : '--qm-w'));
      const inside = el => { const b = el.getBoundingClientRect(); return b.width > 0 && b.left >= pill.left - 0.5 && b.right <= pill.right + 0.5; };
      const fills = [...button.querySelectorAll('.qm-fill')].map(el => el.getBoundingClientRect().width);
      const lineOk = mini || (boxes.every(inside) && new Set(boxes.map(el => Math.round(el.getBoundingClientRect().top))).size === 1);
      return bar.classList.contains('bu-compact') === narrow && bar.classList.contains('bu') === mini &&
        boxes.length === 4 && boxes.every(el => Math.abs(el.getBoundingClientRect().width - want) < 0.5) &&
        fills.join() === (narrow ? '7,14,7,14' : '11,22,11,22') && lineOk &&
        pill.height <= 20.5 && right.scrollWidth <= right.clientWidth + 1 &&
        pill.left >= rbox.left - 0.5 && pill.right <= rbox.right + 0.5;
    }, [narrow, mini]);
    // The room box grows 1:1 with the viewport while the left cell keeps its
    // max-content width; re-measure in case a media query moved it.
    const roomTo = async target => {
      for (let i = 0; i < 3; i++) {
        const {room, vw} = await page.evaluate(() => ({
          room: document.querySelector('.bot-usage-room').getBoundingClientRect().width,
          vw: window.innerWidth,
        }));
        if (Math.abs(room - target) <= 1) return;
        await page.setViewportSize({width: Math.round(vw + target - room), height: 400});
      }
    };
    // The compact stage must not oscillate: count class flips across rendered frames
    // (a causal frame barrier, not a sleep). redraw replaces a label node as
    // drawFooter does, once the observer is watching.
    const steady = async (label, redraw = false) => {
      const flips = await page.evaluate(redraw => new Promise(resolve => {
        const bar = document.querySelector('.shell-bottom');
        const seen = [];
        const mo = new MutationObserver(recs => recs.forEach(rec => seen.push(rec.oldValue + ' -> ' + bar.className)));
        mo.observe(bar, {attributes: true, attributeFilter: ['class'], attributeOldValue: true});
        if (redraw) {
          const label = bar.querySelector('.usage-harness');
          label.replaceWith(label.cloneNode(true));
        }
        let frames = 0;
        const tick = () => {
          if (++frames < 12) { requestAnimationFrame(tick); return; }
          mo.disconnect();
          resolve(seen);
        };
        requestAnimationFrame(tick);
      }), redraw);
      if (flips.length) throw new Error(label + ' oscillated: ' + JSON.stringify(flips));
    };
    await stage(false, false);
    const need = await page.evaluate(() => {
      const button = document.querySelector('.usage-toggle');
      const style = getComputedStyle(button);
      const locks = button.parentElement.firstElementChild.getBoundingClientRect().width;
      const n = button.querySelectorAll('.qm').length;
      const shrink = n * (parseFloat(style.getPropertyValue('--qm-w')) - parseFloat(style.getPropertyValue('--qm-w-compact')));
      const full = button.getBoundingClientRect().width + 6 + locks;
      return {full, compact: full - shrink, shrink};
    });
    if (need.shrink !== 80) throw new Error('four meters must shrink by 4 x 20px: ' + JSON.stringify(need));
    const mid = (need.full + need.compact) / 2;
    await roomTo(mid);
    await stage(true, false);
    await steady('stage 1');
    // While .bu-compact is on, the natural width is rebuilt from the compact
    // measurement: just under the full pill stays compact, just over restores it.
    await roomTo(need.full - 4);
    await stage(true, false);
    await steady('stage 1 near the full width');
    await roomTo(need.full + 4);
    await stage(false, false);
    await roomTo(mid);
    await stage(true, false);
    // drawFooter rebuilds the label nodes in stage 1: the rebind measures compact
    // meters and keeps stage 1 without a detour through stage 0.
    await steady('stage 1 across a redraw', true);
    await stage(true, false);
    await roomTo(need.compact - 120); // past the percentages too
    await stage(true, true);
    await steady('mini trigger');
    await roomTo(mid);
    await stage(true, false);
    await page.setViewportSize({width: 1400, height: 400});
    await stage(false, false);
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
`)
	})
}

// TestIdeShellRailSplitterAndSync runs dashboard-ide-shell.js and shell.js
// under node to verify clamping (220px-360px, default 280px), RAF-throttled
// pointer drag (zero storage writes during drag, one write on pointerup),
// keyboard resize, double-click reset, collapse/expand, and shell-to-frame
// rail-layout message validation and application.
func TestIdeShellRailSplitterAndSync(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	ideJS, _ := json.Marshal(mustAsset(t, "dashboard-ide-shell.js"))
	shellJS, _ := json.Marshal(mustAsset(t, "shell.js"))
	runNode(t, "ide shell splitter and rail-layout sync", "var IDE_JS = "+string(ideJS)+", SHELL_JS = "+string(shellJS)+";\n"+`
var bad = [];
function check(what, got, want) {
  if (JSON.stringify(got) !== JSON.stringify(want)) {
    bad.push(what + ": got " + JSON.stringify(got) + ", want " + JSON.stringify(want));
  }
}

// 1. WsShell.message validates rail-layout messages.
var sw = {};
new Function("window", "module", SHELL_JS)(sw, undefined);
var S = sw.WsShell;
check("rail-layout valid", S.message({ wsShell: "rail-layout", width: 220, collapsed: false }), { wsShell: "rail-layout", width: 220, collapsed: false });
check("rail-layout accepts numeric width and bool collapsed", S.message({ wsShell: "rail-layout", width: 360, collapsed: true }), { wsShell: "rail-layout", width: 360, collapsed: true });
check("rail-layout rejects invalid width", S.message({ wsShell: "rail-layout", width: "abc", collapsed: false }), null);

// 2. Shell mode: hydration, RAF drag, persistence, keyboard, collapse, frame broadcast.
var store = { "ws.dashboard.railWidth": "312" }, writes = [];
var attrs = {}, props = {}, splitterAttrs = {}, btnAttrs = {};
var listeners = {}, winListeners = {}, rafQueue = [], sent = [];
var splitter = {
  setAttribute: function (k, v) { splitterAttrs[k] = String(v); },
  addEventListener: function (ev, fn) { (listeners[ev] = listeners[ev] || []).push(fn); },
  setPointerCapture: function () {},
  hasPointerCapture: function () { return true; },
  releasePointerCapture: function () {}
};
var railBtn = { setAttribute: function (k, v) { btnAttrs[k] = String(v); } };
var root = {
  style: {
    setProperty: function (k, v) { props[k] = String(v); },
    getPropertyValue: function (k) { return props[k] || ""; }
  },
  setAttribute: function (k, v) { attrs[k] = String(v); },
  getAttribute: function (k) { return k in attrs ? attrs[k] : null; },
  removeAttribute: function (k) { delete attrs[k]; }
};
var win = {
  addEventListener: function (ev, fn) { (winListeners[ev] = winListeners[ev] || []).push(fn); }
};
var frames = [{ id: "f1" }, { id: "f2" }];
var fn = new Function(
  "window", "root", "shell", "framed", "railBtn", "railWide", "load", "save", "$",
  "shSend", "shFrames", "shOn", "requestAnimationFrame", "cancelAnimationFrame",
  IDE_JS + "\nreturn { ideRailApplyFromShell: ideRailApplyFromShell };"
);
fn(
  win, root, true, false, railBtn, function () { return true; },
  function (k) { return k in store ? store[k] : null; },
  function (k, v) { writes.push([k, v]); if (v === null) delete store[k]; else store[k] = String(v); return true; },
  function (id) { return id === "rail-splitter" ? splitter : null; },
  function (ent, kind, body) { sent.push({ id: ent.id, kind: kind, body: body }); },
  frames, frames[0],
  function (cb) { rafQueue.push(cb); return rafQueue.length; },
  function () { rafQueue = []; }
);

check("hydrated width from localStorage", [props["--rail-w"], splitterAttrs["aria-valuenow"], btnAttrs["aria-expanded"]], ["312px", "312", "true"]);

// Pointer drag: two rapid pointermoves coalesce into 1 rAF and 0 localStorage writes until pointerup.
listeners.pointerdown[0]({ button: 0, pointerId: 7, clientX: 312, preventDefault: function () {} });
check("resizing attribute set on pointerdown", "data-rail-resizing" in attrs, true);
winListeners.pointermove[0]({ pointerId: 7, clientX: 250 });
winListeners.pointermove[0]({ pointerId: 7, clientX: 180 }); // clamps to 220
check("no storage writes during drag", writes.length, 0);
check("single rAF queued for coalesced moves", rafQueue.length, 1);
rafQueue.shift()();
check("drag flush applies clamped 220px and notifies active frame", [props["--rail-w"], sent.length, sent[0]], ["220px", 1, { id: "f1", kind: "rail-layout", body: { width: 220, collapsed: false } }]);
winListeners.pointerup[0]({ pointerId: 7 });
check("pointerup clears resizing, persists once, broadcasts to all frames", [
  "data-rail-resizing" in attrs,
  writes,
  sent.slice(1)
], [
  false,
  [["ws.dashboard.railWidth", "220"]],
  [
    { id: "f1", kind: "rail-layout", body: { width: 220, collapsed: false } },
    { id: "f2", kind: "rail-layout", body: { width: 220, collapsed: false } }
  ]
]);

// Keyboard End -> 360px, dblclick -> 280px, collapse toggle -> data-rail-collapsed.
writes = []; sent = [];
listeners.keydown[0]({ key: "End", preventDefault: function () {} });
check("End key jumps to 360px", [props["--rail-w"], writes[0]], ["360px", ["ws.dashboard.railWidth", "360"]]);
listeners.dblclick[0]({ preventDefault: function () {} });
check("dblclick resets to 280px", props["--rail-w"], "280px");
win.WsIdeShell.toggleCollapse();
check("toggleCollapse sets attribute and aria-expanded=false", [attrs["data-rail-collapsed"], btnAttrs["aria-expanded"], store["ws.dashboard.railCollapsed"]], ["true", "false", "1"]);
win.WsIdeShell.toggleCollapse();
check("toggleCollapse restores expanded state", ["data-rail-collapsed" in attrs, btnAttrs["aria-expanded"], "ws.dashboard.railCollapsed" in store], [false, "true", false]);

// 3. Framed page receives rail-layout and triggers WsCards.relayout + queueGallery + ideFrameQueueHead.
var fAttrs = {}, fProps = {}, relayouts = 0, galleries = 0, heads = 0;
var fRoot = {
  style: {
    setProperty: function (k, v) { fProps[k] = String(v); },
    getPropertyValue: function (k) { return fProps[k] || ""; }
  },
  setAttribute: function (k, v) { fAttrs[k] = String(v); },
  getAttribute: function (k) { return k in fAttrs ? fAttrs[k] : null; },
  removeAttribute: function (k) { delete fAttrs[k]; }
};
var fWin = { WsCards: { relayout: function () { relayouts++; } } };
var fApi = new Function(
  "window", "root", "shell", "framed", "railBtn", "railWide", "load", "save", "$",
  "queueGallery", "onHead",
  IDE_JS + "\nideFrameQueueHead = onHead;\nreturn { apply: ideRailApplyFromShell };"
)(
  fWin, fRoot, false, true, null, function () { return true; },
  function () { return null; }, function () { return false; }, function () { return null; },
  function () { galleries++; },
  function () { heads++; }
);
fApi.apply(220, false);
check("framed page applies 220px and relayouts", [fProps["--rail-w"], relayouts, galleries, heads], ["220px", 1, 1, 1]);
fApi.apply(220, false);
check("duplicate rail-layout is a no-op", [relayouts, galleries, heads], [1, 1, 1]);
fApi.apply(360, true);
check("framed page applies 360px + collapsed", [fProps["--rail-w"], fAttrs["data-rail-collapsed"], relayouts, galleries, heads], ["360px", "true", 2, 2, 2]);
fApi.apply(999, false);
check("framed page clamps out-of-range width to 360px", fProps["--rail-w"], "360px");
fApi.apply(50, false);
check("framed page clamps low width to 220px", fProps["--rail-w"], "220px");

process.stdout.write(bad.join("\n"));
`)
}

// TestIdeShellPhase3AssetsAndTopbarJS pins the Phase 3 3-column 36px IDE topbar
// CSS/markup, Top-Right click-through, centered search pill, .worktree-branch
// conditional telemetry, Phase 2 minor polishes (#memo-pad clearance and #talert
// narrow cap), and WsRail.topOver support for .top-left.
func TestIdeShellPhase3AssetsAndTopbarJS(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	css := mustAsset(t, "dashboard-ide-shell.css") + mustAsset(t, "dashboard-ide-shell-handles.css")
	for _, want := range []string{
		"grid-template-columns: minmax(0, 1fr) auto minmax(0, 1fr) var(--tb-caption-w);",
		":root[data-shell] .top-left {",
		":root[data-shell] .dwrap > .top > .top-center {",
		":root[data-shell] .top-right {",
		"pointer-events: none;",
		":root[data-shell] .dwrap > .top.tmeas .tph-id {",
		"max-width: min(100%, 44vw);",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("dashboard-ide-shell.css lacks Phase 3 rule %q", want)
		}
	}

	memoCSS := mustAsset(t, "memo.css")
	if !strings.Contains(memoCSS, ":root[data-shell] .memo-pad { bottom: calc(var(--botbar-h, 26px) + 12px); }") {
		t.Errorf("memo.css lacks shell bottom-bar clearance for .memo-pad")
	}

	tmpl := mustAsset(t, "dashboard.tmpl")
	for _, want := range []string{
		`<div class="top-left" id="slot-top-left">`,
		`<div class="top-center" id="slot-top-center">`,
		`<div class="top-right" id="slot-top-right"><div id="rc-trigger-wrap"`,
		`class="rc-trigger-btn" id="rc-trigger-btn" aria-haspopup="dialog" aria-controls="rc-drawer"`,
		`class="qsslot" id="qsslot" data-shell-qs="1"`,
		`id="tkqs-kbd"`,
		`class="tph tph-branch"`,
		`class="worktree-branch"`,
		// The alarm-history bell sits after the search pill (and the hiring
		// badge, e4cad58b19) inside .top-center, hidden until its first
		// history load.
		`<div class="top-center" id="slot-top-center">{{template "shellqs"}}<button type="button" id="d-hire-badge" class="d-hire-badge" hidden data-hire-open=""></button><button type="button" class="ah-btn" id="ah-btn" data-state="none" hidden aria-haspopup="dialog" aria-controls="ah-pop" aria-expanded="false"`,
		`{{if .Assets.AlertHistoryFile}} data-alert-history-module="/s/{{.Assets.AlertHistoryFile}}"{{end}}`,
	} {
		if !strings.Contains(tmpl, want) {
			t.Errorf("dashboard.tmpl lacks Phase 3 markup %q", want)
		}
	}
	ahCSS := mustAsset(t, "dashboard-alert-history.css")
	for _, want := range []string{
		":root[data-shell] .top-center .ah-btn {",
		":root[data-shell] .top-center .ah-btn[hidden] { display: none; }",
		// The user-opened popover stacks above the user-alert banner stack
		// (.d-ualert-stack sits at --z-modal + 6).
		"z-index: calc(var(--z-modal, 70) + 7);",
	} {
		if !strings.Contains(ahCSS, want) {
			t.Errorf("dashboard-alert-history.css lacks %q", want)
		}
	}
	if strings.Contains(ahCSS, "infinite") || strings.Contains(ahCSS, "no-drag") {
		t.Error("dashboard-alert-history.css must hold no infinite animation and no no-drag rule")
	}

	// Verify git-backed vs non-git session header rendering: .worktree-branch
	// appears only when Git.Branch is non-empty, and never on non-session index.
	gitView := SessionView{
		Lang:    "en",
		ReplyID: "gitsess",
		Label:   "Git Lead",
		Git:     &GitBadge{State: gitOK, Repo: wslive.Repo{Branch: "impl/develop/test"}},
		Harness: "claude",
		Adapter: true,
	}
	gitRegions, err := renderSessionRegions(gitView, nil)
	if err != nil {
		t.Fatal(err)
	}
	if head := string(gitRegions[regionHead].HTML); !strings.Contains(head, `class="worktree-branch"`) || !strings.Contains(head, `impl/develop/test`) {
		t.Errorf("git-backed session header must render .worktree-branch with branch name, got: %s", head)
	}

	nonGitView := SessionView{
		Lang:    "en",
		ReplyID: "plainsess",
		Label:   "Plain Lead",
		Harness: "claude",
		Adapter: true,
	}
	nonGitRegions, err := renderSessionRegions(nonGitView, nil)
	if err != nil {
		t.Fatal(err)
	}
	if head := string(nonGitRegions[regionHead].HTML); strings.Contains(head, `class="worktree-branch"`) {
		t.Errorf("non-git session header must omit .worktree-branch, got: %s", head)
	}

	// Verify WsRail.topOver measures the nested .top-left control group.
	railJS, _ := json.Marshal(mustAsset(t, "rail.js"))
	runNode(t, "phase 3 topOver measures top-left", "var RAIL_JS = "+string(railJS)+";\n"+`
var bad = [];
function check(what, got, want) {
  if (JSON.stringify(got) !== JSON.stringify(want)) {
    bad.push(what + ": got " + JSON.stringify(got) + ", want " + JSON.stringify(want));
  }
}
var rw = {};
new Function("window", "module", RAIL_JS)(rw, undefined);
var R = rw.WsRail;

function makeTop(leftW, scrollW, childRight) {
  var classes = new Set();
  var left = {
    clientWidth: leftW,
    scrollWidth: scrollW,
    getBoundingClientRect: function () { return { left: 0, right: leftW, width: leftW }; },
    querySelectorAll: function () { return [{ getBoundingClientRect: function () { return { left: 0, right: childRight, width: childRight }; } }]; }
  };
  return {
    classes: classes,
    classList: {
      add: function () { Array.prototype.forEach.call(arguments, function (c) { classes.add(c); }); },
      remove: function () { Array.prototype.forEach.call(arguments, function (c) { classes.delete(c); }); },
      contains: function (c) { return classes.has(c); }
    },
    querySelector: function (sel) { return sel === ".top-left" ? left : null; }
  };
}

var fitsTop = makeTop(400, 260, 260);
check("topFit keeps level 0 when top-left fits", [R.topFit(fitsTop, {}), fitsTop.classList.contains("tch")], [0, false]);

var tightTop = makeTop(200, 320, 320);
check("topFit steps to level 2 (.tch) when top-left overflows", [R.topFit(tightTop, {}), tightTop.classList.contains("tch")], [2, true]);

process.stdout.write(bad.join("\n"));
`)
}
