'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const source = fs.readFileSync(path.join(__dirname, '../assets/dashboard-shell-bridge.js'), 'utf8').replace(/\r\n/g, '\n');
const init = source.match(/\n  function shFrameInit\(\) \{[\s\S]*?\n  \}\n  \/\/ shShellInit/)[0];
const c = vm.createContext({console});
vm.runInContext(`
var reads = [], writes = [], posts = [], frames = new Map(), seq = 0, observers = [], listeners = {}, attrs = {};
var backdrops = [], menus = [], dialogs = [], overlays = [], overlaySelectors = [], toastNodes = [], scenery = [], shHidden = false, shTrackerRev = null;
var toastRoot = {querySelectorAll: function (sel) { return sel === ".wstoast" ? toastNodes : []; }};
var header = {innerHTML: "head", offsetHeight: 40};
Object.defineProperty(header, "offsetHeight", {get: function () { reads.push("height"); return 40; }});
var root = {
  hasAttribute: function (k) { return k in attrs; },
  setAttribute: function (k) { writes.push(k); attrs[k] = ""; },
  removeAttribute: function (k) { writes.push(k); delete attrs[k]; }
};
Object.defineProperty(root, "clientWidth", {get: function () { reads.push("width"); return 1180; }});
function getComputedStyle() { reads.push("style"); return {paddingRight: "12px", backgroundColor: "rgba(0,0,0,.5)"}; }
function requestAnimationFrame(fn) { var id = ++seq; frames.set(id, fn); return id; }
function cancelAnimationFrame(id) { frames.delete(id); }
function flush() { var batch = Array.from(frames.values()); frames.clear(); batch.forEach(function (fn) { fn(); }); }
function MutationObserver(fn) { this.fn = fn; this.nodes = []; this.observe = function (n, options) { this.nodes.push([n, options]); }; observers.push(this); }
function ResizeObserver(fn) { this.observe = function () {}; }
var window = {innerWidth: 1200, MutationObserver: MutationObserver, ResizeObserver: ResizeObserver, scrollY: 0,
  WsShell: {alpha: function () { return .5; }}, addEventListener: function (k, fn) { listeners[k] = fn; }};
var doc = {body: {}, title: "title", getElementById: function (id) { return id === "wstoasts" ? toastRoot : null; }, querySelector: function () { return header; }, addEventListener: function () {}};
var location = {origin: "http://localhost", hash: ""}, history = {};
function region() { return header; }
function $() { return null; }
function q(sel) {
  if (sel === ".ssu-back") return backdrops;
  if (sel === "dialog[open]") return dialogs;
  if (sel === ".rpop:not([hidden]), .wcam-layer, .lmenu, .tk-drawer[open], #ec-add-popover:not([hidden]), dialog.ec-dialog[open], .bgpop:not([hidden]), .xpeek:not([hidden]), .bpc-pop:not([hidden]), .icapsule-pop:not([hidden])") return menus;
  if (sel === ".gal-plus[data-scenery]") return scenery;
  overlaySelectors.push(sel);
  return sel.includes(".ssu-back.open") ? overlays.concat(backdrops.filter(el => el.classList.contains("open"))) : overlays;
}
function shPost(kind, m) { posts.push([kind, m]); }
window.requestAnimationFrame = requestAnimationFrame; window.cancelAnimationFrame = cancelAnimationFrame;
` + require('./scheduler-source.cjs')() + '\n;\n' + init + '\nshFrameInit(); flush();', c);
function run(code) { return vm.runInContext(code, c); }
assert.deepEqual(Array.from(c.reads), ['style', 'width', 'height']);
assert.equal(run('posts[posts.length - 1][1].toastOverlap'), false, 'initial layout has no toast overlap');
run('reads = []; writes = [];');
const rootObserver = c.observers.find(o => o.nodes.some(([n]) => n === c.root));
for (let i = 0; i < 54; i++) rootObserver.fn([]);
assert.equal(c.frames.size, 1, 'root mutation burst schedules one frame');
run('flush();');
assert.deepEqual(Array.from(c.reads), [], 'no header or overlay layout reads for ordinary board/root mutations');
assert.deepEqual(Array.from(c.writes), [], 'unchanged closed overlay state does not write attributes');
run(`menus = [{getClientRects: function () { reads.push("popover"); return [{}]; }}];`);
rootObserver.fn([]); run('flush();');
assert.deepEqual(Array.from(c.reads), ['popover']);
assert.equal(run('attrs["data-lifted"]'), '');
assert.equal(run('posts[posts.length - 1][1].popover'), true);
run('reads = []; menus = [];'); rootObserver.fn([]); run('flush();');
assert.deepEqual(Array.from(c.reads), []);
assert.equal(run('root.hasAttribute("data-lifted")'), false);
// #tkdrawer[open] triggers the existing body attributeFilter:["open","hidden"] observer (no "class" watch) and lifts/lowers cleanly.
const bodyAttrObserver = c.observers.find(o => o.nodes.some(([n, opts]) => n === c.doc.body && opts && opts.attributeFilter));
assert.ok(bodyAttrObserver, 'body attribute observer exists');
assert.deepEqual(Array.from(bodyAttrObserver.nodes.find(([n, opts]) => n === c.doc.body && opts && opts.attributeFilter)[1].attributeFilter), ['open', 'hidden']);

// Toast additions/removals use their own child-list observer. An absent or
// empty toast root must not read any layout geometry.
const toastObserver = c.observers.find(o => o.nodes.some(([n, opts]) => n === c.toastRoot && opts && opts.childList));
assert.ok(toastObserver, 'toast child-list observer exists');
const toastObserverOptions = toastObserver.nodes.find(([n]) => n === c.toastRoot)[1];
assert.equal(toastObserverOptions.childList, true);
assert.equal(toastObserverOptions.subtree, true);
run('toastNodes = []; scenery = []; reads = [];');
toastObserver.fn([{addedNodes: [], removedNodes: []}]); run('flush();');
assert.deepEqual(Array.from(c.reads), [], 'empty toast root has no layout reads');
assert.equal(run('posts[posts.length - 1][1].toastOverlap'), false);
run(`toastNodes = [{getClientRects: function () { reads.push("toast"); return [{left: 100, top: 100, right: 200, bottom: 200}]; }}];
  scenery = [{getClientRects: function () { reads.push("gal"); return [{left: 150, top: 150, right: 250, bottom: 250}]; }}]; reads = [];`);
toastObserver.fn([{addedNodes: [c.toastNodes[0]], removedNodes: []}]); run('flush();');
assert.deepEqual(Array.from(c.reads), ['toast', 'gal'], 'visible toast and Scenery launcher are measured once');
assert.equal(run('posts[posts.length - 1][1].toastOverlap'), true, 'overlapping visible toast lifts portal');
run(`toastNodes = [{getClientRects: function () { reads.push("toast"); return [{left: 100, top: 100, right: 200, bottom: 200}]; }}];
  scenery = [{getClientRects: function () { reads.push("gal"); return [{left: 300, top: 100, right: 400, bottom: 200}]; }}]; reads = [];`);
toastObserver.fn([{addedNodes: [], removedNodes: [c.toastNodes[0]]}]); run('flush();');
assert.deepEqual(Array.from(c.reads), ['toast', 'gal']);
assert.equal(run('posts[posts.length - 1][1].toastOverlap'), false, 'non-overlapping visible toast clears the overlap');
run(`toastNodes = [{getClientRects: function () { reads.push("toast"); return []; }}]; scenery = [{getClientRects: function () { reads.push("gal"); return [{left: 100, top: 100, right: 200, bottom: 200}]; }}]; reads = [];`);
toastObserver.fn([]); run('flush();');
assert.deepEqual(Array.from(c.reads), ['toast'], 'hidden toast skips Scenery layout reads');
assert.equal(run('posts[posts.length - 1][1].toastOverlap'), false);
run('toastNodes = []; scenery = []; reads = [];');

// Toast.js creates its root lazily. A body child-list event must bind the
// dedicated observer to the new root so later toast changes still re-layout.
const bodyChildObserver = c.observers.find(o => o.nodes.some(([n, opts]) => n === c.doc.body && opts && opts.childList));
assert.ok(bodyChildObserver, 'body child-list observer exists for late toast roots');
run('toastRoot = {querySelectorAll: function (sel) { return sel === ".wstoast" ? toastNodes : []; }}; toastNodes = []; scenery = []; reads = [];');
bodyChildObserver.fn([{addedNodes: [c.toastRoot], removedNodes: []}]); run('flush();');
const lateToastObserver = c.observers.find(o => o.nodes.some(([n, opts]) => n === c.toastRoot && opts && opts.childList));
assert.ok(lateToastObserver, 'late-created toast root gets a dedicated observer');
run(`toastNodes = [{getClientRects: function () { reads.push("late-toast"); return [{left: 100, top: 100, right: 200, bottom: 200}]; }}];
  scenery = [{getClientRects: function () { reads.push("late-gal"); return [{left: 150, top: 150, right: 250, bottom: 250}]; }}]; reads = [];`);
lateToastObserver.fn([{addedNodes: [c.toastNodes[0]], removedNodes: []}]); run('flush();');
assert.deepEqual(Array.from(c.reads), ['late-toast', 'late-gal'], 'late toast additions trigger layout');
assert.equal(run('posts[posts.length - 1][1].toastOverlap'), true, 'late toast overlap is reported');
run('toastNodes = []; scenery = []; reads = [];');
run(`menus = [{id: "tkdrawer", getClientRects: function () { reads.push("tkdrawer"); return [{}]; }}]; reads = [];`);
bodyAttrObserver.fn([]); run('flush();');
assert.deepEqual(Array.from(c.reads), ['tkdrawer']);
assert.equal(run('attrs["data-lifted"]'), '');
assert.equal(run('posts[posts.length - 1][1].popover'), true);
run('reads = []; menus = [];'); bodyAttrObserver.fn([]); run('flush();');
assert.deepEqual(Array.from(c.reads), []);
assert.equal(run('root.hasAttribute("data-lifted")'), false);
assert.equal(run('posts[posts.length - 1][1].popover'), false);
run(`dialogs = [{matches: function () { return true; }}]; reads = [];`);
rootObserver.fn([]); run('flush();');
assert.deepEqual(Array.from(c.reads), ['style'], 'only an open modal needs its backdrop style');
assert.equal(run('posts[posts.length - 1][1].dim'), .5);
// Each new extension surface lifts through the same coalesced body observer.
for (const surface of ['ecdrawer', 'ec-add-popover', 'ec-dialog', 'bgpop', 'xpeek', 'bpc-pop', 'icapsule-pop']) {
  run('dialogs = []; menus = [{getClientRects: function () { reads.push("extension"); return [{}]; }}]; reads = [];');
  bodyAttrObserver.fn([]); run('flush();');
  assert.deepEqual(Array.from(c.reads), ['extension'], surface);
  assert.equal(run('root.hasAttribute("data-lifted")'), true, surface);
  run('menus = []; reads = [];'); bodyAttrObserver.fn([]); run('flush();');
  assert.equal(run('root.hasAttribute("data-lifted")'), false, surface);
}
run('dialogs = []; reads = []; listeners.resize(); flush();');
assert.deepEqual(Array.from(c.reads), ['style', 'width', 'height'], 'resize refreshes mirrored header geometry');
run(`overlaySelectors = []; overlays = [{getClientRects: function () { reads.push("wsv-fullscreen"); return [{}]; }}]; reads = [];`);
bodyAttrObserver.fn([]); run('flush();');
assert.ok(c.overlaySelectors.some(s => s.includes('.wsv-fullscreen')), 'dim() overlay selector includes .wsv-fullscreen');
assert.equal(run('posts[posts.length - 1][1].dim'), .5);
run('overlays = []; reads = [];'); bodyAttrObserver.fn([]); run('flush();');
assert.equal(run('posts[posts.length - 1][1].dim'), 0);
const headerObserver = c.observers.find(o => o.nodes.some(([n]) => n === c.header));
run('reads = []; header.innerHTML = "new header";'); headerObserver.fn([]); run('flush();');
assert.equal(run('posts.filter(function (p) { return p[0] === "head"; }).slice(-1)[0][1].html'), 'new header');

// Home retains an empty head-region node. Its observer must publish the
// existing nullable-head contract so the shell selects its sh-own layout.
for (const empty of ['', ' \n\t ']) {
  c.emptyHead = empty;
  run('posts = []; header.innerHTML = emptyHead;');
  headerObserver.fn([]);
  assert.equal(c.frames.size, 1, 'empty head mutation schedules one frame');
  assert.equal(c.posts.length, 0, 'empty head waits for the queued read phase');
  run('flush();');
  const heads = Array.from(c.posts).filter(p => p[0] === 'head');
  assert.equal(heads.length, 1, 'empty head emits one updated head message');
  assert.equal(heads[0][1].html, null, 'empty or whitespace-only region selects shell-owned header');

  // A later session header must leave the fallback and preserve its markup.
  run('posts = []; header.innerHTML = "  <span>Restored head</span>  ";');
  headerObserver.fn([]); run('flush();');
  const restored = Array.from(c.posts).find(p => p[0] === 'head');
  assert.ok(restored, 'restoring content emits a head message');
  assert.equal(restored[1].html, '  <span>Restored head</span>  ', 'nonempty markup is forwarded unchanged');
}

// Regression: shFrameInit must support compact absent, false, and true without ReferenceError.
for (const mode of ['absent', false, true]) {
  const ctx = vm.createContext({ console });
  const decl = mode === 'absent' ? '' : `var compact = ${JSON.stringify(mode)};`;
  vm.runInContext(`
    ${decl}
    var posts = [], frames = new Map(), seq = 0, observers = [], winListeners = {}, attrs = {};
    var shHidden = false, shTrackerRev = null, ideFrameQueueHead = null, companionRelay = null, relayStarts = 0;
    var header = { innerHTML: "head", offsetHeight: 40 };
    var root = { clientWidth: 1180, hasAttribute: function (k) { return k in attrs; }, setAttribute: function (k) { attrs[k] = ""; }, removeAttribute: function (k) { delete attrs[k]; } };
    function getComputedStyle() { return { paddingRight: "12px", backgroundColor: "rgba(0,0,0,.5)" }; }
    function requestAnimationFrame(fn) { var id = ++seq; frames.set(id, fn); return id; }
    function cancelAnimationFrame(id) { frames.delete(id); }
    function flush() { var batch = Array.from(frames.values()); frames.clear(); batch.forEach(function (fn) { fn(); }); }
    function MutationObserver(fn) { this.fn = fn; this.nodes = []; this.observe = function (n, options) { this.nodes.push([n, options]); }; observers.push(this); }
    function ResizeObserver() { this.observe = function () {}; }
    var window = { innerWidth: 1200, MutationObserver: MutationObserver, ResizeObserver: ResizeObserver, scrollY: 0, parent: {},
      WsShell: { alpha: function () { return .5; }, message: function (d) { return d; } },
      addEventListener: function (k, fn) { (winListeners[k] = winListeners[k] || []).push(fn); } };
    var doc = { body: {}, title: "title", querySelector: function () { return header; }, addEventListener: function () {} };
    var location = { origin: "http://localhost", hash: "" }, history = {};
    function region() { return header; }
    function $() { return null; }
    function q() { return []; }
    function shFrameEscape() {}
    function shCompactHostClosed() { return false; }
    function syncPageVisibility() {}
    function shUnstage() {}
    function showRegions() {}
    function mountFramesPaced() {}
    function pauseDocFrames() {}
    function tickTimes() {}
    function companionRelayGate(on) { if (on) startCompanionRelay(); }
    function startCompanionRelay() { relayStarts++; return { dispose: function () {} }; }
    function shPost(kind, m) { posts.push([kind, m]); }
    window.requestAnimationFrame = requestAnimationFrame; window.cancelAnimationFrame = cancelAnimationFrame;
  ` + require('./scheduler-source.cjs')() + '\n;\n' + init + '\nshFrameInit(); flush();', ctx);
  if (mode === true) {
    assert.deepEqual(Array.from(ctx.posts, p => p[0]), [], 'compact=true skips initial shell frame posts');
    assert.equal(ctx.observers.length, 0, 'compact=true skips layout/header observers');
    assert.equal(ctx.ideFrameQueueHead, null, 'compact=true does not bind ideFrameQueueHead');
    vm.runInContext(`
      winListeners.message.forEach(function (fn) { fn({ source: window.parent, origin: location.origin, data: { wsShell: "companion-gate", active: true } }); });
      winListeners.message.forEach(function (fn) { fn({ source: window.parent, origin: location.origin, data: { wsShell: "shown", shown: true } }); });
      flush();
    `, ctx);
    assert.equal(ctx.relayStarts, 0, 'compact=true ignores companion-gate');
    assert.deepEqual(Array.from(ctx.posts, p => p[0]), [], 'compact=true skips head/layout posts on shown');
  } else {
    assert.ok(ctx.posts.some(p => p[0] === 'ready') && ctx.posts.some(p => p[0] === 'head') && ctx.posts.some(p => p[0] === 'layout'),
      `compact=${String(mode)} posts initial ready/head/layout`);
    // A frame's original ready can precede the shell's listener. Its sync
    // handshake must recover capabilities, including the in-place swap flag.
    vm.runInContext(`
      window.wsCanSwapSession = function () { return true; };
      posts = [];
      winListeners.message.forEach(function (fn) { fn({ source: window.parent, origin: location.origin, data: { wsShell: "sync" } }); });
    `, ctx);
    const ready = ctx.posts.find(p => p[0] === 'ready');
    assert.ok(ready, 'sync recovers an early ready announcement');
    assert.equal(ready[1].swap, 1, 'sync recovers in-place swap capability');
    assert.equal(ready[1].hideAck, true, 'sync recovers hide acknowledgement capability');
    assert.ok(ctx.observers.length > 0, `compact=${String(mode)} attaches observers`);
    assert.equal(typeof ctx.ideFrameQueueHead, 'function', `compact=${String(mode)} sets ideFrameQueueHead`);
    vm.runInContext(`
      winListeners.message.forEach(function (fn) { fn({ source: window.parent, origin: location.origin, data: { wsShell: "companion-gate", active: true } }); });
    `, ctx);
    assert.equal(ctx.relayStarts, 1, `compact=${String(mode)} honors companion-gate`);
    const entry = float => vm.runInContext(`
      winListeners.message.forEach(function (fn) { fn({ source: window.parent, origin: location.origin, data: { wsShell: "companion-entry", float: ${float} } }); });
      root.hasAttribute("data-companion-entry-float");
    `, ctx);
    assert.equal(entry(true), false, `compact=${String(mode)}: obsolete companion-entry message leaves composer geometry untouched`);
    assert.equal(entry(true), false, 'a repeated obsolete message has no effect');
    assert.equal(entry(false), false, 'float false clears it');
  }
}

// Route class mutations through the registered filters, including any
// subtree watches. A second open reuses the same node without appending it.
{
  const body = c.doc.body;
  const row = {nodeType: 1, parentNode: body, matches: () => false};
  const classes = new Set(['ssu-back']);
  const back = {
    nodeType: 1, parentNode: body, matches: s => s === '.ssu-back',
    classList: {contains: name => classes.has(name)},
    getClientRects() { c.reads.push('backdrop'); return [{}]; },
  };
  const child = {parentNode: back};
  function changeClass(target) {
    for (const observer of c.observers) {
      if (observer.nodes.some(([node, opts]) => {
        if (!opts.attributes || (opts.attributeFilter && !opts.attributeFilter.includes('class'))) return false;
        for (let el = target; el; el = opts.subtree && el.parentNode) if (el === node) return true;
        return false;
      })) observer.fn([{type: 'attributes', target, attributeName: 'class'}]);
    }
  }
  c.backdrops.push(back);
  bodyChildObserver.fn([{addedNodes: [row, back], removedNodes: []}]);
  run('flush(); posts = []; reads = []; overlaySelectors = [];');
  function churn() {
    for (let i = 0; i < 50; i++) {
      changeClass(row);
      changeClass(child);
      if (i % 2) classes.delete('unrelated');
      else classes.add('unrelated');
      changeClass(back);
    }
    assert.equal(c.frames.size, 0, 'unrelated classes schedule no layout');
    run('flush();');
    assert.equal(c.overlaySelectors.length, 0, 'no dim query');
    assert.equal(c.reads.length, 0, 'no geometry or style reads');
    assert.equal(c.posts.length, 0, 'no shell messages');
  }
  churn();
  for (const open of [true, false, true, false]) {
    if (open) classes.add('open');
    else classes.delete('open');
    changeClass(back);
    changeClass(back);
    assert.equal(c.frames.size, 1, 'backdrop changes coalesce');
    run('flush();');
    assert.deepEqual(Array.from(c.posts, ([kind, data]) => [kind, data.dim]), [['layout', open ? .5 : 0]]);
    assert.deepEqual(Array.from(c.reads), open ? ['backdrop', 'style'] : [], 'only an open backdrop needs measurement');
    run('posts = []; reads = []; overlaySelectors = [];');
    churn();
  }
}

console.log('shell post layout: cached header, closed-overlay fast path, frame coalescing, telemetry and unrelated class churn passed');
