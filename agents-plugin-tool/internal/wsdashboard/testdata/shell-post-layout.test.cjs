'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');
const source = readAssetSource('wsdashboard', 'dashboard-shell-bridge.js');
const init = source.match(/\n  function shFrameInit\(\) \{[\s\S]*?\n  \}\n  \/\/ shShellInit/)[0];
const c = vm.createContext({console});
vm.runInContext(`
var reads = [], writes = [], posts = [], frames = new Map(), seq = 0, observers = [], resizeObservers = [], listeners = {}, docListeners = [], attrs = {};
var queries = [], docNodes = [], shHidden = false, shTrackerRev = null, sessionResetHooks = [], lastLayoutState = null;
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
function MutationObserver(fn) {
  this.fn = fn; this.nodes = []; this.disconnected = false;
  this.observe = function (n, options) { if (!this.disconnected) this.nodes.push([n, options]); };
  this.disconnect = function () { this.disconnected = true; };
  observers.push(this);
}
function ResizeObserver(fn) {
  this.fn = fn; this.nodes = []; this.disconnected = false;
  this.observe = function (n) { if (!this.disconnected) this.nodes.push(n); };
  this.disconnect = function () { this.disconnected = true; };
  resizeObservers.push(this);
}
function onSessionReset(fn) { if (typeof fn === "function") sessionResetHooks.push(fn); }
function matchesSimple(el, part) {
  part = part.trim();
  if (!part) return false;
  if (part === ":modal") return !!el._modal;
  var neg = part.match(/:not\\(\\[([^\\]]+)\\]\\)/);
  if (neg) {
    if (el.hasAttribute(neg[1])) return false;
    part = part.replace(neg[0], "");
  }
  var attrRe = /\\[([^\\]]+)\\]/g, m;
  while ((m = attrRe.exec(part))) if (!el.hasAttribute(m[1])) return false;
  part = part.replace(/\\[[^\\]]+\\]/g, "");
  var tag = part.match(/^[a-zA-Z][a-zA-Z0-9-]*/);
  if (tag) {
    if (String(el.tagName || "").toLowerCase() !== tag[0].toLowerCase()) return false;
    part = part.slice(tag[0].length);
  }
  var ids = part.match(/#[a-zA-Z0-9_-]+/g) || [];
  for (var ii = 0; ii < ids.length; ii++) if (el.id !== ids[ii].slice(1)) return false;
  var cls = part.match(/\\.[a-zA-Z0-9_-]+/g) || [];
  for (var ci = 0; ci < cls.length; ci++) if (!el.classList.contains(cls[ci].slice(1))) return false;
  return true;
}
function matchesSelector(el, sel) {
  return String(sel).split(",").some(function (part) { return matchesSimple(el, part); });
}
function makeEl(tag, classes, attrMap) {
  var cls = new Set(classes || []);
  var a = Object.create(null);
  if (attrMap) Object.keys(attrMap).forEach(function (k) { a[k] = attrMap[k]; });
  var el = {
    nodeType: 1,
    tagName: String(tag || "div").toUpperCase(),
    id: (attrMap && attrMap.id) || "",
    parentNode: null,
    isConnected: true,
    _children: [],
    _rects: [],
    _read: "",
    classList: {
      contains: function (name) { return cls.has(name); },
      add: function (name) { cls.add(name); },
      remove: function (name) { cls.delete(name); },
      toggle: function (name, on) { if (on === undefined ? !cls.has(name) : !!on) cls.add(name); else cls.delete(name); }
    },
    hasAttribute: function (k) { return k in a; },
    getAttribute: function (k) { return k in a ? a[k] : null; },
    setAttribute: function (k, v) { a[k] = String(v); if (k === "id") el.id = String(v); },
    removeAttribute: function (k) { delete a[k]; },
    matches: function (sel) { return matchesSelector(el, sel); },
    closest: function (sel) {
      for (var cur = el; cur; cur = cur.parentNode) {
        if (cur.matches && cur.matches(sel)) return cur;
      }
      return null;
    },
    querySelector: function (sel) { return el.querySelectorAll(sel)[0] || null; },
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
    getClientRects: function () { if (el._read) reads.push(el._read); return el._rects; }
  };
  return el;
}
function appendChild(parent, child) { parent._children.push(child); child.parentNode = parent; return child; }
function mount(el) {
  docNodes.push(el);
  (function walk(n) {
    for (var i = 0; i < n._children.length; i++) { docNodes.push(n._children[i]); walk(n._children[i]); }
  })(el);
  return el;
}
function setAttr(el, name, value) {
  if (value === null) el.removeAttribute(name); else el.setAttribute(name, value);
  fireAttr(el, name);
}
function setClass(el, name, on) { if (on) el.classList.add(name); else el.classList.remove(name); fireAttr(el, "class"); }
function fireAttr(el, name) {
  observers.slice().forEach(function (o) {
    if (o.disconnected) return;
    if (o.nodes.some(function (pair) {
      var opts = pair[1];
      return pair[0] === el && opts && opts.attributes && (!opts.attributeFilter || opts.attributeFilter.indexOf(name) >= 0);
    })) o.fn([{type: "attributes", target: el, attributeName: name}]);
  });
}
var window = {innerWidth: 1200, MutationObserver: MutationObserver, ResizeObserver: ResizeObserver, scrollY: 0,
  WsShell: {alpha: function () { return .5; }}, addEventListener: function (k, fn) { (listeners[k] = listeners[k] || []).push(fn); }};
var doc = {
  body: {}, title: "title",
  querySelector: function () { return header; },
  querySelectorAll: function (sel) { return q(sel); },
  addEventListener: function (k, fn, opts) { docListeners.push({type: k, fn: fn, opts: opts, capture: opts === true || !!(opts && opts.capture)}); },
  removeEventListener: function (k, fn, opts) {
    var cap = opts === true || !!(opts && opts.capture);
    docListeners = docListeners.filter(function (l) { return !(l.type === k && l.fn === fn && l.capture === cap); });
  }
};
var location = {origin: "http://localhost", hash: ""}, history = {};
function region() { return header; }
function $() { return null; }
function q(sel) {
  queries.push(sel);
  var out = [];
  for (var i = 0; i < docNodes.length; i++) if (docNodes[i].matches(sel)) out.push(docNodes[i]);
  return out;
}
function shPost(kind, m) { posts.push([kind, m]); if (kind === "layout") lastLayoutState = m; }
window.requestAnimationFrame = requestAnimationFrame; window.cancelAnimationFrame = cancelAnimationFrame;
` + require('./scheduler-source.cjs')() + '\n;\n' + init + '\nshFrameInit(); flush();', c);
function run(code) { return vm.runInContext(code, c); }
function call(code, ...args) {
  args.forEach((v, i) => { c['__a' + i] = v; });
  return run(code);
}
function vmake(tag, classes, attrs) {
  return run(`makeEl(${JSON.stringify(tag)}, ${JSON.stringify(classes || [])}, ${JSON.stringify(attrs || {})})`);
}
function childOf(parent, el) { el.parentNode = parent; parent._children.push(el); return el; }

assert.deepEqual(Array.from(c.reads), ['style', 'width', 'height']);
assert.deepEqual(Object.keys(c.lastLayoutState).sort(), ['dim', 'pincol', 'popover']);
const seededQueries = Array.from(c.queries);
assert.equal(seededQueries.length, 1, 'seed performs one combined owner query');
for (const owner of ['dialog', '.tk-iwin-back', '.wsv-fullscreen', '.ssu-back', '.rpop', '.tk-drawer', '#ec-add-popover', '.icapsule-pop']) {
  assert.ok(seededQueries[0].includes(owner), 'combined owner seed includes ' + owner);
}
assert.equal((c.listeners.resize || []).length, 1, 'one resize listener');
run('reads = []; writes = []; queries = [];');
const rootObserver = c.observers.find(o => o.nodes.some(([n]) => n === c.root));
for (let i = 0; i < 54; i++) rootObserver.fn([]);
assert.equal(c.frames.size, 1, 'root mutation burst schedules one frame');
run('flush();');
assert.deepEqual(Array.from(c.reads), [], 'no header or overlay layout reads for ordinary board/root mutations');
assert.deepEqual(Array.from(c.writes), [], 'unchanged closed overlay state does not write attributes');
assert.deepEqual(Array.from(c.queries), [], 'cached post performs zero document queries');

// No body subtree attribute observer remains: board open/hidden churn cannot
// queue post/dim, and the body child-list watch inspects only added subtrees.
const bodyObservers = c.observers.filter(o => o.nodes.some(([n]) => n === c.doc.body));
assert.ok(bodyObservers.length > 0, 'body child-list observer exists');
assert.ok(bodyObservers.every(o => o.nodes.every(([n, opts]) => !(n === c.doc.body && (opts.subtree || opts.attributes)))), 'body observer has no subtree attribute watch');
const bodyChildObserver = c.observers.find(o => o.nodes.some(([n, opts]) => n === c.doc.body && opts && opts.childList));
assert.ok(bodyChildObserver, 'body child-list observer exists');
{
  const details = vmake('details', [], {open: ''});
  const boardWrap = vmake('section', ['topic']);
  childOf(boardWrap, details);
  call('mount(__a0)', boardWrap);
  run('reads = []; posts = []; queries = [];');
  for (let i = 0; i < 50; i++) {
    call('setAttr(__a0, "open", null); setAttr(__a0, "open", ""); setAttr(__a0, "hidden", ""); setAttr(__a0, "hidden", null);', details);
  }
  assert.equal(c.frames.size, 0, 'board details open/hidden churn schedules no frame');
  run('flush();');
  assert.deepEqual(Array.from(c.posts), [], 'board details churn emits no post');
  assert.deepEqual(Array.from(c.reads), [], 'board details churn reads no geometry or style');
  assert.deepEqual(Array.from(c.queries), [], 'board details churn performs zero sweeps');
}
{
  const unrelated = vmake('section', ['unrelated']);
  call('mount(__a0)', unrelated);
  run('reads = []; posts = []; queries = [];');
  bodyChildObserver.fn([{addedNodes: [unrelated], removedNodes: []}]);
  assert.equal(c.frames.size, 0, 'unrelated body addition schedules no frame');
  run('flush();');
  assert.deepEqual(Array.from(c.posts), [], 'unrelated body addition emits no post');
  assert.deepEqual(Array.from(c.queries), [], 'unrelated body addition performs zero sweeps');
}

// Header mirror semantics remain unchanged (including the nullable empty-head fallback).
const headerObserver = c.observers.find(o => o.nodes.some(([n, opts]) => n === c.header && opts && opts.subtree));
run('reads = []; header.innerHTML = "new header";');
headerObserver.fn([]); run('flush();');
assert.equal(run('posts.filter(function (p) { return p[0] === "head"; }).slice(-1)[0][1].html'), 'new header');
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
  run('posts = []; header.innerHTML = "  <span>Restored head</span>  ";');
  headerObserver.fn([]); run('flush();');
  const restored = Array.from(c.posts).find(p => p[0] === 'head');
  assert.ok(restored, 'restoring content emits a head message');
  assert.equal(restored[1].html, '  <span>Restored head</span>  ', 'nonempty markup is forwarded unchanged');
}

// Overlay parity for every selector family through cached candidates and scoped
// observers, including nested owners added inside a direct-body wrapper.
{
  for (const cls of ['tk-iwin-back', 'gwin-back', 'wbv', 'bc-scrim', 'd-tm-back', 'au-scrim']) {
    const el = vmake('div', [cls], {hidden: ''});
    el._read = 'overlay';
    el._rects = [{left: 0, top: 0, right: 10, bottom: 10}];
    const wrapper = vmake('div', ['dim-wrap']);
    childOf(wrapper, el);
    run('reads = []; posts = []; queries = [];');
    bodyChildObserver.fn([{addedNodes: [wrapper], removedNodes: []}]); run('flush();');
    assert.equal(run('lastLayoutState.dim'), 0, `${cls}: hidden overlay contributes no dim`);
    assert.deepEqual(Array.from(c.reads), [], `${cls}: hidden overlay reads no geometry`);
    run('reads = [];');
    call('setAttr(__a0, "hidden", null)', el); run('flush();');
    assert.equal(run('lastLayoutState.dim'), .5, `${cls}: visible overlay dims`);
    assert.deepEqual(Array.from(c.reads), ['overlay', 'style'], `${cls}: visible overlay reads geometry then style`);
    run('reads = [];');
    call('setAttr(__a0, "hidden", "")', el); run('flush();');
    assert.equal(run('lastLayoutState.dim'), 0, `${cls}: hidden overlay clears dim`);
    assert.deepEqual(Array.from(c.reads), [], `${cls}: hiding skips geometry`);
    assert.deepEqual(Array.from(c.queries), [], `${cls}: cached overlay toggles perform zero sweeps`);
    bodyChildObserver.fn([{addedNodes: [], removedNodes: [wrapper]}]); run('flush();');
  }
  {
    const el = vmake('div', ['wsv-fullscreen']);
    el._read = 'overlay';
    el._rects = [{left: 0, top: 0, right: 10, bottom: 10}];
    const wrapper = vmake('div', ['dim-wrap']);
    childOf(wrapper, el);
    run('reads = []; posts = []; queries = [];');
    bodyChildObserver.fn([{addedNodes: [wrapper], removedNodes: []}]); run('flush();');
    assert.equal(run('lastLayoutState.dim'), .5, '.wsv-fullscreen contributes dim');
    assert.deepEqual(Array.from(c.reads), ['overlay', 'style']);
    assert.deepEqual(Array.from(c.queries), [], '.wsv-fullscreen uses cached candidates');
    bodyChildObserver.fn([{addedNodes: [], removedNodes: [wrapper]}]); run('flush();');
  }
  // Telemetry backdrop .ssu-back.open and unrelated class churn.
  {
    const back = vmake('div', ['ssu-back']);
    back._read = 'backdrop';
    back._rects = [{left: 0, top: 0, right: 10, bottom: 10}];
    const row = vmake('div', ['row']);
    const child = vmake('div', ['child']);
    childOf(back, child);
    const wrapper = vmake('div', ['back-wrap']);
    childOf(wrapper, back);
    childOf(wrapper, row);
    run('reads = []; posts = []; queries = [];');
    bodyChildObserver.fn([{addedNodes: [wrapper], removedNodes: []}]); run('flush(); posts = []; reads = []; queries = [];');
    function churn() {
      for (let i = 0; i < 50; i++) {
        call('fireAttr(__a0, "class"); fireAttr(__a1, "class")', back, child);
        call('fireAttr(__a0, "class")', row);
        if (i % 2) back.classList.remove('unrelated'); else back.classList.add('unrelated');
        call('fireAttr(__a0, "class")', back);
      }
      assert.equal(c.frames.size, 0, 'unrelated classes schedule no layout');
      run('flush();');
      assert.deepEqual(Array.from(c.reads), [], 'no geometry or style reads');
      assert.deepEqual(Array.from(c.posts), [], 'no shell messages');
      assert.deepEqual(Array.from(c.queries), [], 'no dim query');
    }
    churn();
    for (const open of [true, false, true, false]) {
      if (open) back.classList.add('open'); else back.classList.remove('open');
      call('fireAttr(__a0, "class"); fireAttr(__a0, "class")', back);
      assert.equal(c.frames.size, 1, 'backdrop changes coalesce');
      run('flush();');
      assert.deepEqual(Array.from(c.posts, ([kind, data]) => [kind, data.dim]), [['layout', open ? .5 : 0]]);
      assert.deepEqual(Array.from(c.reads), open ? ['backdrop', 'style'] : [], 'only an open backdrop needs measurement');
      run('posts = []; reads = []; queries = [];');
      churn();
    }
    bodyChildObserver.fn([{addedNodes: [], removedNodes: [wrapper]}]); run('flush();');
  }
  // Modal dialog dim and dialog open/close observer (closed dialog seeded via base dialog).
  {
    const dialog = vmake('dialog', [], {});
    dialog._modal = true;
    dialog._read = 'dialog';
    const wrapper = vmake('div', ['dialog-wrap']);
    childOf(wrapper, dialog);
    run('reads = []; posts = []; queries = [];');
    bodyChildObserver.fn([{addedNodes: [wrapper], removedNodes: []}]); run('flush();');
    assert.equal(run('lastLayoutState.dim'), 0, 'closed dialog contributes no dim');
    run('reads = [];');
    call('setAttr(__a0, "open", "")', dialog); run('flush();');
    assert.equal(run('lastLayoutState.dim'), .5, 'open modal dialog contributes dim');
    assert.deepEqual(Array.from(c.reads), ['style'], 'only an open modal needs its backdrop style');
    run('reads = [];');
    call('setAttr(__a0, "open", null)', dialog); run('flush();');
    assert.equal(run('lastLayoutState.dim'), 0, 'closed dialog clears dim');
    assert.deepEqual(Array.from(c.queries), [], 'dialog toggles use cached candidates');
    bodyChildObserver.fn([{addedNodes: [], removedNodes: [wrapper]}]); run('flush();');
  }
  // Popover family parity.
  const popovers = [
    ['div', ['rpop'], {hidden: ''}, 'hidden', 'rpop'],
    ['div', ['wcam-layer'], {}, 'class', 'wcam-layer'],
    ['div', ['lmenu'], {}, 'class', 'lmenu'],
    ['div', ['tk-drawer'], {open: ''}, 'open', 'tk-drawer'],
    ['div', ['ec-pop'], {id: 'ec-add-popover', hidden: ''}, 'hidden', 'ec-add-popover'],
    ['dialog', ['ec-dialog'], {open: ''}, 'open', 'ec-dialog'],
    ['div', ['bgpop'], {hidden: ''}, 'hidden', 'bgpop'],
    ['div', ['xpeek'], {hidden: ''}, 'hidden', 'xpeek'],
    ['div', ['bpc-pop'], {hidden: ''}, 'hidden', 'bpc-pop'],
    ['div', ['icapsule-pop'], {hidden: ''}, 'hidden', 'icapsule-pop']
  ];
  for (const [tag, classes, attrs, toggle, label] of popovers) {
    const el = vmake(tag, classes, attrs);
    el._read = label;
    el._rects = [{left: 0, top: 0, right: 10, bottom: 10}];
    const wrapper = vmake('div', ['pop-wrap']);
    childOf(wrapper, el);
    run('reads = []; posts = []; queries = [];');
    bodyChildObserver.fn([{addedNodes: [wrapper], removedNodes: []}]); run('flush();');
    if (toggle === 'hidden' && Object.prototype.hasOwnProperty.call(attrs, 'hidden')) {
      assert.equal(run('lastLayoutState.popover'), false, `${label}: hidden popover does not lift`);
      assert.deepEqual(Array.from(c.reads), [], `${label}: hidden popover reads no geometry`);
      run('reads = [];');
      call('setAttr(__a0, "hidden", null)', el); run('flush();');
    }
    assert.equal(run('lastLayoutState.popover'), true, `${label}: popover lifts`);
    assert.equal(run('root.hasAttribute("data-lifted")'), true, `${label}: data-lifted set`);
    assert.deepEqual(Array.from(c.reads), [label], `${label}: only visible popover geometry read`);
    run('reads = []; posts = [];');
    if (toggle === 'hidden') call('setAttr(__a0, "hidden", "")', el);
    else if (toggle === 'open') call('setAttr(__a0, "open", null)', el);
    else call('setClass(__a0, __a1, false)', el, label);
    run('flush();');
    assert.equal(run('lastLayoutState.popover'), false, `${label}: toggled off lowers`);
    assert.equal(run('root.hasAttribute("data-lifted")'), false, `${label}: data-lifted cleared`);
    assert.deepEqual(Array.from(c.reads), [], `${label}: off popover skips geometry`);
    assert.deepEqual(Array.from(c.queries), [], `${label}: cached toggle performs zero sweeps`);
    bodyChildObserver.fn([{addedNodes: [], removedNodes: [wrapper]}]); run('flush();');
  }
  // Small layers opened as modal dialogs lift the frame without a dim, so
  // scenery keeps playing under them.
  for (const cls of ['wcam-layer', 'rpop']) {
    const el = vmake('dialog', [cls], {open: ''});
    el._modal = true;
    el._rects = [{left: 0, top: 0, right: 10, bottom: 10}];
    bodyChildObserver.fn([{addedNodes: [el], removedNodes: []}]); run('flush();');
    assert.equal(run('lastLayoutState.dim'), 0, `modal dialog.${cls} contributes no dim`);
    assert.equal(run('lastLayoutState.popover'), true, `modal dialog.${cls} lifts`);
    bodyChildObserver.fn([{addedNodes: [], removedNodes: [el]}]); run('flush();');
  }
  // Toasts are not overlay owners: nothing is measured or posted for them.
  {
    const toasts = vmake('div', [], {id: 'wstoasts'});
    const toast = vmake('div', ['wstoast']);
    toast._read = 'toast';
    toast._rects = [{left: 0, top: 0, right: 10, bottom: 10}];
    childOf(toasts, toast);
    run('reads = []; posts = [];');
    bodyChildObserver.fn([{addedNodes: [toasts], removedNodes: []}]);
    assert.equal(c.frames.size, 0, 'a toast schedules no layout');
    run('flush();');
    assert.deepEqual(Array.from(c.posts), []);
    assert.deepEqual(Array.from(c.reads), []);
  }
  // .shp tooltip rpop never lifts and is never measured.
  {
    const shp = vmake('div', ['rpop', 'shp']);
    shp._read = 'shp';
    shp._rects = [{left: 0, top: 0, right: 10, bottom: 10}];
    const wrapper = vmake('div', ['shp-wrap']);
    childOf(wrapper, shp);
    run('reads = []; posts = []; queries = [];');
    bodyChildObserver.fn([{addedNodes: [wrapper], removedNodes: []}]); run('flush();');
    assert.equal(run('lastLayoutState.popover'), false, '.shp hover card never lifts');
    assert.deepEqual(Array.from(c.reads), [], '.shp hover card is not measured');
    bodyChildObserver.fn([{addedNodes: [], removedNodes: [wrapper]}]); run('flush();');
  }
}

// Lazy nested owners beneath retained hosts are discovered through direct
// host child-list observers, without body-subtree observation or fresh
// document queries. Production sites: #composer's exec peek, .rpop's modal
// picker, dialog's reparented .wbv and nested dialogs.
{
  function hostObserverFor(el) {
    return c.observers.find(o => !o.disconnected && o.nodes.some(([n, opts]) => n === el && opts && opts.childList && !opts.subtree));
  }
  const composer = vmake('div', ['composer'], {id: 'composer'});
  const rpop = vmake('div', ['rpop'], {hidden: ''});
  rpop._read = 'rpop';
  rpop._rects = [{left: 0, top: 0, right: 10, bottom: 10}];
  call('mount(__a0); mount(__a1);', composer, rpop);
  run('reads = []; posts = []; queries = [];');
  bodyChildObserver.fn([{addedNodes: [composer, rpop], removedNodes: []}]); run('flush();');
  const composerHostObserver = hostObserverFor(composer);
  const rpopHostObserver = hostObserverFor(rpop);
  assert.ok(composerHostObserver, 'composer gets a direct child-list host observer');
  assert.ok(rpopHostObserver, 'rpop gets a direct child-list host observer');
  assert.ok(composerHostObserver.nodes.every(([, opts]) => opts.childList && !opts.subtree), 'composer host watch is direct child-list only');
  assert.ok(rpopHostObserver.nodes.every(([, opts]) => opts.childList && !opts.subtree), 'rpop host watch is direct child-list only');

  // Board churn with hosts active still performs zero queries, frames or posts.
  const boardChurn = vmake('section', ['topic']);
  const boardDetails = vmake('details', [], {open: ''});
  childOf(boardChurn, boardDetails);
  call('mount(__a0)', boardChurn);
  bodyChildObserver.fn([{addedNodes: [boardChurn], removedNodes: []}]); run('flush();');
  run('reads = []; posts = []; queries = [];');
  for (let i = 0; i < 20; i++) call('setAttr(__a0, "open", null); setAttr(__a0, "open", ""); setAttr(__a0, "hidden", ""); setAttr(__a0, "hidden", null);', boardDetails);
  assert.equal(c.frames.size, 0, 'host watches add no board-churn frames');
  run('flush();');
  assert.deepEqual(Array.from(c.posts), [], 'host watches add no board-churn posts');
  assert.deepEqual(Array.from(c.reads), [], 'host watches add no board-churn reads');
  assert.deepEqual(Array.from(c.queries), [], 'host watches add no board-churn queries');

  // Exec peek: composer is connected first, then the hidden peek is appended
  // beneath it and opened/closed through the owner attribute notifications.
  const xpeek = vmake('div', ['xpeek'], {hidden: ''});
  xpeek._read = 'xpeek';
  xpeek._rects = [{left: 0, top: 0, right: 10, bottom: 10}];
  childOf(composer, xpeek);
  run('reads = []; posts = []; queries = [];');
  composerHostObserver.fn([{addedNodes: [xpeek], removedNodes: []}]); run('flush();');
  assert.equal(run('lastLayoutState.popover'), false, 'hidden exec peek does not lift');
  assert.deepEqual(Array.from(c.reads), [], 'hidden exec peek reads no geometry');
  assert.deepEqual(Array.from(c.queries), [], 'nested exec peek discovery performs zero document queries');
  run('reads = [];');
  call('setAttr(__a0, "hidden", null)', xpeek); run('flush();');
  assert.equal(run('lastLayoutState.popover'), true, 'open exec peek lifts the frame');
  assert.equal(run('root.hasAttribute("data-lifted")'), true, 'open exec peek sets data-lifted');
  assert.deepEqual(Array.from(c.reads), ['xpeek'], 'open exec peek reads only its own geometry');
  run('reads = [];');
  call('setAttr(__a0, "hidden", "")', xpeek); run('flush();');
  assert.equal(run('lastLayoutState.popover'), false, 'closing exec peek lowers the frame');
  assert.equal(run('root.hasAttribute("data-lifted")'), false, 'closing exec peek clears data-lifted');
  assert.deepEqual(Array.from(c.reads), [], 'closing exec peek reads no geometry');
  const xpeekObserver = c.observers.find(o => !o.disconnected && o.nodes.some(([n, opts]) => n === xpeek && opts && opts.attributes));
  assert.ok(xpeekObserver, 'nested exec peek gets a scoped attribute observer');
  run('reads = []; posts = []; queries = [];');
  composerHostObserver.fn([{addedNodes: [], removedNodes: [xpeek]}]); run('flush();');
  assert.equal(xpeekObserver.disconnected, true, 'removing exec peek disconnects its observer');
  assert.deepEqual(Array.from(c.queries), [], 'exec peek removal performs zero document queries');
  assert.deepEqual(Array.from(c.reads), [], 'exec peek removal reads no geometry');

  // Native workspace picker: the rail popover is connected first, then the
  // picker dialog is appended inside it, opened with showModal semantics,
  // closed, and removed without any direct-body addition.
  call('setAttr(__a0, "hidden", null)', rpop); run('flush();');
  assert.equal(run('lastLayoutState.popover'), true, 'visible rail popover lifts the frame');
  assert.equal(run('root.hasAttribute("data-lifted")'), true, 'visible rail popover sets data-lifted');
  const picker = vmake('dialog', ['fworkspace-picker'], {});
  picker._modal = true;
  picker._read = 'picker';
  childOf(rpop, picker);
  run('reads = []; posts = []; queries = [];');
  rpopHostObserver.fn([{addedNodes: [picker], removedNodes: []}]); run('flush();');
  assert.equal(run('lastLayoutState.dim'), 0, 'closed picker contributes no dim');
  assert.deepEqual(Array.from(c.reads), ['rpop'], 'closed picker leaves only the visible popover measured');
  assert.deepEqual(Array.from(c.queries), [], 'nested picker discovery performs zero document queries');
  run('reads = [];');
  call('setAttr(__a0, "open", "")', picker); run('flush();');
  assert.equal(run('lastLayoutState.dim'), .5, 'open modal picker dims the shell chrome');
  assert.equal(run('lastLayoutState.popover'), true, 'open modal picker keeps the popover lift');
  assert.deepEqual(Array.from(c.reads), ['rpop', 'style'], 'open picker reads its backdrop style only');
  run('reads = [];');
  call('setAttr(__a0, "open", null)', picker); run('flush();');
  assert.equal(run('lastLayoutState.dim'), 0, 'closing picker clears the dim');
  assert.deepEqual(Array.from(c.reads), ['rpop'], 'closed picker skips backdrop style');
  const pickerObserver = c.observers.find(o => !o.disconnected && o.nodes.some(([n, opts]) => n === picker && opts && opts.attributes));
  assert.ok(pickerObserver, 'nested picker gets a scoped attribute observer');
  run('reads = []; posts = []; queries = [];');
  rpopHostObserver.fn([{addedNodes: [], removedNodes: [picker]}]); run('flush();');
  assert.equal(pickerObserver.disconnected, true, 'removing picker disconnects its observer');
  assert.equal(run('lastLayoutState.dim'), 0, 'removed picker leaves no dim');
  assert.deepEqual(Array.from(c.reads), ['rpop'], 'removed picker leaves only the visible popover measured');
  assert.deepEqual(Array.from(c.queries), [], 'picker removal performs zero document queries');
  call('setAttr(__a0, "hidden", "")', rpop); run('flush();');
  assert.equal(run('lastLayoutState.popover'), false, 'hidden rail popover lowers the frame');
  assert.equal(run('root.hasAttribute("data-lifted")'), false, 'hidden rail popover clears data-lifted');

  // Viewer .wbv built directly in body then reparented into an existing modal
  // dialog is re-registered by the dialog host watch, not by body observation.
  const hostDialog = vmake('dialog', [], {});
  hostDialog._modal = true;
  hostDialog._read = 'host-dialog';
  const hostWrap = vmake('div', ['dialog-host-wrap']);
  childOf(hostWrap, hostDialog);
  bodyChildObserver.fn([{addedNodes: [hostWrap], removedNodes: []}]); run('flush();');
  const dialogHostObserver = hostObserverFor(hostDialog);
  assert.ok(dialogHostObserver, 'dialog gets a direct child-list host observer');
  const wbv = vmake('div', ['wbv'], {hidden: ''});
  wbv._read = 'wbv';
  wbv._rects = [{left: 0, top: 0, right: 10, bottom: 10}];
  call('mount(__a0)', wbv);
  bodyChildObserver.fn([{addedNodes: [wbv], removedNodes: []}]); run('flush();');
  const wbvObserver = c.observers.find(o => !o.disconnected && o.nodes.some(([n, opts]) => n === wbv && opts && opts.attributes));
  assert.ok(wbvObserver, 'body-added viewer gets a scoped attribute observer');
  run('reads = []; posts = []; queries = [];');
  bodyChildObserver.fn([{addedNodes: [], removedNodes: [wbv]}]);
  dialogHostObserver.fn([{addedNodes: [wbv], removedNodes: []}]); run('flush();');
  assert.equal(wbvObserver.disconnected, true, 'reparenting drops the old body-owned observer');
  const movedWbvObserver = c.observers.find(o => !o.disconnected && o.nodes.some(([n, opts]) => n === wbv && opts && opts.attributes));
  assert.ok(movedWbvObserver, 'reparented viewer is re-registered by the dialog host');
  run('reads = [];');
  call('setAttr(__a0, "hidden", null)', wbv); run('flush();');
  assert.equal(run('lastLayoutState.dim'), .5, 'visible reparented viewer dims the shell chrome');
  assert.deepEqual(Array.from(c.reads), ['wbv', 'style'], 'reparented viewer reads geometry then style');
  assert.deepEqual(Array.from(c.queries), [], 'reparented viewer toggle performs zero document queries');
  run('reads = []; posts = []; queries = [];');
  dialogHostObserver.fn([{addedNodes: [], removedNodes: [wbv]}]); run('flush();');
  assert.equal(movedWbvObserver.disconnected, true, 'removing reparented viewer disconnects its observer');
  assert.equal(run('lastLayoutState.dim'), 0, 'removed reparented viewer clears dim');
  assert.deepEqual(Array.from(c.queries), [], 'reparented viewer removal performs zero document queries');
  bodyChildObserver.fn([{addedNodes: [], removedNodes: [hostWrap]}]); run('flush();');
  assert.equal(dialogHostObserver.disconnected, true, 'removing dialog disconnects its host watch');
}

// Registration/removal and session reset cleanup.
{
  const oldOwner = vmake('div', ['lmenu']);
  oldOwner._read = 'old-owner';
  oldOwner._rects = [{left: 0, top: 0, right: 10, bottom: 10}];
  const wrapper = vmake('div', ['remove-wrap']);
  childOf(wrapper, oldOwner);
  run('reads = []; posts = []; queries = [];');
  bodyChildObserver.fn([{addedNodes: [wrapper], removedNodes: []}]); run('flush();');
  assert.equal(run('lastLayoutState.popover'), true, 'nested owner registers');
  const oldObserver = c.observers.find(o => !o.disconnected && o.nodes.some(([n, opts]) => n === oldOwner && opts && opts.attributes));
  assert.ok(oldObserver, 'nested owner has a scoped attribute observer');
  assert.deepEqual(Array.from(oldObserver.nodes.find(([n]) => n === oldOwner)[1].attributeFilter), ['class', 'hidden', 'open'], 'popover observer filter is narrow');
  run('reads = []; posts = []; queries = [];');
  bodyChildObserver.fn([{addedNodes: [], removedNodes: [wrapper]}]); run('flush();');
  assert.equal(oldObserver.disconnected, true, 'removal disconnects the scoped observer');
  rootObserver.fn([]); run('flush();');
  assert.deepEqual(Array.from(c.reads), [], 'removed owner is not measured');
  assert.equal(run('lastLayoutState.popover'), false, 'removed owner clears popover');
  assert.deepEqual(Array.from(c.queries), [], 'removal and post perform zero sweeps');

  // Session reset clears old registrations/observers and re-seeds the current document.
  const oldResetOwner = vmake('div', ['lmenu']);
  oldResetOwner._read = 'old-reset';
  oldResetOwner._rects = [{left: 0, top: 0, right: 10, bottom: 10}];
  const oldWrap = vmake('div', ['old-reset-wrap']);
  childOf(oldWrap, oldResetOwner);
  bodyChildObserver.fn([{addedNodes: [oldWrap], removedNodes: []}]); run('flush();');
  const resetOldObserver = c.observers.find(o => !o.disconnected && o.nodes.some(([n, opts]) => n === oldResetOwner && opts && opts.attributes));
  assert.ok(resetOldObserver, 'old owner observed before reset');
  const newOwner = vmake('div', ['rpop']);
  newOwner._read = 'new-reset';
  newOwner._rects = [{left: 0, top: 0, right: 10, bottom: 10}];
  run('docNodes = [];');
  call('mount(__a0)', newOwner);
  oldResetOwner.isConnected = false;
  run('queries = []; posts = []; reads = [];');
  call('sessionResetHooks.forEach(function (fn) { fn(); })');
  assert.equal(resetOldObserver.disconnected, true, 'session reset disconnects stale owner observer');
  assert.ok(c.queries.length > 0, 'session reset re-seeds the current document once');
  const resetNewObserver = c.observers.find(o => !o.disconnected && o.nodes.some(([n, opts]) => n === newOwner && opts && opts.attributes));
  assert.ok(resetNewObserver, 'session reset registers the current document owner');
  run('reads = []; posts = []; queries = [];');
  call('fireAttr(__a0, "class")', oldResetOwner);
  assert.equal(c.frames.size, 0, 'stale owner mutations no longer schedule');
  rootObserver.fn([]); run('flush();');
  assert.equal(run('lastLayoutState.popover'), true, 'new session owner is active');
  assert.deepEqual(Array.from(c.reads), ['new-reset'], 'new session owner is measured, stale owner is not');
  run('reads = [];');
  call('setAttr(__a0, "hidden", "")', newOwner); run('flush();');
  assert.equal(run('lastLayoutState.popover'), false, 'new session owner toggles through its scoped observer');
  assert.deepEqual(Array.from(c.queries), [], 'post-reset toggles perform zero sweeps');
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
    var doc = { body: {}, title: "title", querySelector: function () { return header; }, querySelectorAll: q, addEventListener: function () {} };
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
    const bootDocId = ctx.posts.find(p => p[0] === 'ready')[1].docId;
    assert.ok(typeof bootDocId === 'string' && bootDocId, 'ready names its document');
    vm.runInContext(`
      window.wsCanSwapSession = function () { return true; };
      posts = [];
      winListeners.message.forEach(function (fn) { fn({ source: window.parent, origin: location.origin, data: { wsShell: "sync" } }); });
    `, ctx);
    const ready = ctx.posts.find(p => p[0] === 'ready');
    assert.ok(ready, 'sync recovers an early ready announcement');
    assert.equal(ready[1].docId, bootDocId, 'a repeated ready keeps the document identity');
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

// The frame stays lifted while any visible popover is open.
{
  const bpc = vmake('div', ['bpc-pop'], {hidden: ''});
  bpc._read = 'bpc';
  bpc._rects = [{left: 40, top: 120, right: 420, bottom: 340}];
  bodyChildObserver.fn([{addedNodes: [bpc], removedNodes: []}]); run('flush();');

  run('reads = []; posts = [];');
  call('setAttr(__a0, "hidden", null)', bpc); run('flush();');
  assert.equal(run('lastLayoutState.popover'), true, '.bpc-pop keeps popover:true');
  assert.equal(run('root.hasAttribute("data-lifted")'), true, 'data-lifted remains set');
  const pop2 = vmake('div', ['icapsule-pop'], {hidden: ''});
  pop2._read = 'pop2';
  pop2._rects = [{left: 650, top: 150, right: 820, bottom: 260}];
  bodyChildObserver.fn([{addedNodes: [pop2], removedNodes: []}]); run('flush();');
  call('setAttr(__a0, "hidden", null)', pop2); run('flush();');
  assert.equal(run('lastLayoutState.popover'), true);
  call('setAttr(__a0, "hidden", "")', pop2); run('flush();');
  assert.equal(run('lastLayoutState.popover'), true, 'first popover still keeps popover:true');
  bodyChildObserver.fn([{addedNodes: [], removedNodes: [pop2]}]); run('flush();');

  call('setAttr(__a0, "hidden", "")', bpc); run('flush();');
  assert.equal(run('lastLayoutState.popover'), false);
  bodyChildObserver.fn([{addedNodes: [], removedNodes: [bpc]}]); run('flush();');

  // (d) Zero-area rects, multi-fragment rects, hidden ancestors, and .shp exclusion.
  const zeroPop = vmake('div', ['rpop'], {});
  zeroPop._read = 'zero';
  zeroPop._rects = [{left: 650, top: 150, right: 650, bottom: 260}, {left: 650, top: 150, right: 800, bottom: 150}];
  bodyChildObserver.fn([{addedNodes: [zeroPop], removedNodes: []}]); run('flush();');
  assert.equal(run('lastLayoutState.popover'), false, 'zero-area rects do not count as visible popover');
  zeroPop._rects = [{left: 10, top: 10, right: 100, bottom: 80}, {left: 620, top: 120, right: 700, bottom: 200}];
  rootObserver.fn([]); run('flush();');
  assert.equal(run('lastLayoutState.popover'), true);
  bodyChildObserver.fn([{addedNodes: [], removedNodes: [zeroPop]}]); run('flush();');

  // Production .tk-drawer (#tkdrawer / #ecdrawer) uses a 0-height fixed wrapper with visible
  // .tk-dr-clip panel. Opening lifts immediately at the start of its height transition.
  const tkDrawer = vmake('div', ['tk', 'tk-drawer'], {id: 'tkdrawer'});
  tkDrawer._read = 'tk-drawer-wrap';
  tkDrawer._rects = [{left: 0, top: 0, right: 1280, bottom: 0}];
  const tkIn = vmake('div', ['tk-dr-in']);
  const tkClip = vmake('div', ['tk-dr-clip'], {id: 'tkclip'});
  tkClip._read = 'tk-dr-clip';
  tkClip._rects = [{left: 16, top: 48, right: 1264, bottom: 48}]; // t=0 height transition
  childOf(tkIn, tkClip);
  childOf(tkDrawer, tkIn);
  run('reads = []; posts = [];');
  bodyChildObserver.fn([{addedNodes: [tkDrawer], removedNodes: []}]); run('flush();');
  assert.equal(run('lastLayoutState.popover'), false, 'closed .tk-drawer does not lift');
  assert.deepEqual(Array.from(c.reads), [], 'closed .tk-drawer performs zero rect reads');
  call('setAttr(__a0, "open", "")', tkDrawer); run('flush();');
  assert.equal(run('lastLayoutState.popover'), true, 'open 0-height .tk-drawer wrapper lifts immediately');
  assert.equal(run('root.hasAttribute("data-lifted")'), true, 'open .tk-drawer sets data-lifted');
  call('setAttr(__a0, "open", null)', tkDrawer); run('flush();');
  assert.equal(run('lastLayoutState.popover'), false, 'closing .tk-drawer lowers frame');
  assert.equal(run('root.hasAttribute("data-lifted")'), false);
  // Open .tk-drawer under hidden ancestor is ignored with zero rect reads.
  const hiddenDrawerHost = vmake('div', ['hidden-drawer'], {hidden: ''});
  call('setAttr(__a0, "open", "")', tkDrawer);
  bodyChildObserver.fn([{addedNodes: [], removedNodes: [tkDrawer]}]); run('flush();');
  childOf(hiddenDrawerHost, tkDrawer);
  run('reads = [];');
  bodyChildObserver.fn([{addedNodes: [hiddenDrawerHost], removedNodes: []}]); run('flush();');
  assert.equal(run('lastLayoutState.popover'), false, 'hidden ancestor suppresses open .tk-drawer');
  assert.deepEqual(Array.from(c.reads), [], 'hidden open .tk-drawer reads neither wrapper nor clip');
  bodyChildObserver.fn([{addedNodes: [], removedNodes: [hiddenDrawerHost]}]); run('flush();');

  // Hidden ancestor on popover is ignored with zero rect reads.
  const hiddenHost = vmake('div', ['hidden-ancestor'], {hidden: ''});
  const nestedPop = vmake('div', ['rpop'], {});
  nestedPop._read = 'hidden-pop';
  nestedPop._rects = [{left: 650, top: 150, right: 800, bottom: 260}];
  childOf(hiddenHost, nestedPop);
  run('reads = [];');
  bodyChildObserver.fn([{addedNodes: [hiddenHost], removedNodes: []}]); run('flush();');
  assert.equal(run('lastLayoutState.popover'), false, 'popover under hidden ancestor is ignored');
  assert.deepEqual(Array.from(c.reads), [], 'popover under hidden ancestor is never measured');
  bodyChildObserver.fn([{addedNodes: [], removedNodes: [hiddenHost]}]); run('flush();');

  // .rpop.shp hover card positioned over scenery is excluded and never measured.
  const shpOver = vmake('div', ['rpop', 'shp'], {});
  shpOver._read = 'shp-over';
  shpOver._rects = [{left: 650, top: 150, right: 800, bottom: 260}];
  run('reads = [];');
  bodyChildObserver.fn([{addedNodes: [shpOver], removedNodes: []}]); run('flush();');
  assert.equal(run('lastLayoutState.popover'), false, '.rpop.shp over scenery never lifts');
  assert.deepEqual(Array.from(c.reads), [], '.rpop.shp over scenery is never measured');
  bodyChildObserver.fn([{addedNodes: [], removedNodes: [shpOver]}]); run('flush();');

  // Fixed .lmenu-tooltip inside an open .lmenu ((7205))
  // toggling hidden queues a fresh layout post; late insertion directly into .lmenu
  // is discovered via .lmenu in SH_HOST_SEL with zero document queries.
  const lmenu = vmake('div', ['lmenu'], {});
  lmenu._read = 'lmenu';
  lmenu._rects = [{left: 40, top: 80, right: 260, bottom: 300}];
  const tipWrap = vmake('span', ['lmenu-tip'], {});
  const tip = vmake('span', ['lmenu-tooltip'], {hidden: ''});
  tip._read = 'lmenu-tip';
  tip._rects = [{left: 580, top: 110, right: 816, bottom: 180}];
  childOf(tipWrap, tip);
  childOf(lmenu, tipWrap);
  run('posts = []; queries = [];');
  bodyChildObserver.fn([{addedNodes: [lmenu], removedNodes: []}]); run('flush();');
  assert.equal(run('lastLayoutState.popover'), true);
  run('posts = []; queries = [];');
  call('setAttr(__a0, "hidden", null)', tip);
  assert.equal(c.frames.size, 1, 'unhiding .lmenu-tooltip schedules a layout pass');
  run('flush();');
  assert.deepEqual(Array.from(c.queries), [], 'toggling .lmenu-tooltip performs zero document sweeps');
  call('setAttr(__a0, "hidden", "")', tip); run('flush();');
  // Late-inserted .lmenu-tooltip appended to the already-open .lmenu via host observer.
  const lmenuHostObserver = c.observers.find(o => !o.disconnected && o.nodes.some(([n, opts]) => n === lmenu && opts && opts.childList && !opts.subtree));
  assert.ok(lmenuHostObserver, '.lmenu gets a direct child-list host observer');
  const lateTip = vmake('span', ['lmenu-tooltip'], {});
  lateTip._read = 'late-tip';
  lateTip._rects = [{left: 620, top: 120, right: 840, bottom: 190}];
  childOf(lmenu, lateTip);
  run('posts = []; queries = [];');
  lmenuHostObserver.fn([{addedNodes: [lateTip], removedNodes: []}]); run('flush();');
  assert.deepEqual(Array.from(c.queries), [], 'late .lmenu-tooltip discovery performs zero document sweeps');
  lmenuHostObserver.fn([{addedNodes: [], removedNodes: [lateTip]}]); run('flush();');
  const dlg = vmake('dialog', [], {open: ''});
  dlg._modal = true;
  bodyChildObserver.fn([{addedNodes: [dlg], removedNodes: []}]); run('flush();');
  assert.equal(run('lastLayoutState.dim'), 0.5, 'modal dialog reports dim:0.5 alongside a popover');
  bodyChildObserver.fn([{addedNodes: [], removedNodes: [dlg]}]); run('flush();');
}

// Host layout dispatch preserves the frame lift and dim.
{
  const layoutCase = source.match(/case "layout":[^\n]+/);
  assert.ok(layoutCase, 'host layout message handler present in dashboard-shell-bridge.js');
  const seen = [];
  const runCase = (m) => {
    const ent = {};
    const ctx = vm.createContext({ ent, m, on: true, shLayout: (e) => seen.push({ ...e }) });
    vm.runInContext(`switch ("layout") { ${layoutCase[0]} }`, ctx);
    return ent;
  };
  const open = { pincol: false, dim: 0.5, popover: true };
  assert.deepEqual(runCase(open), open);
  assert.equal(runCase({ pincol: false, dim: 0 }).popover, false);
  assert.equal(seen.length, 2);
}

console.log('shell post layout: cached header, cached overlay candidates, scoped wrappers, session reset and churn passed');
