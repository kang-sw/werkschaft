const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource: source } = require('./asset-source.cjs');
const read = name => source('wsdashboard', name);
function func(name) {
  const match = read('dashboard-frames.js').match(new RegExp('\\n  function ' + name + '\\([^\\n]*\\{[^\\n]*\\}\\n|\\n  function ' + name + '\\([\\s\\S]*?\\n  \\}\\n'));
  assert.ok(match, name);
  return match[0];
}
function harness(noIO = false) {
  const listeners = {}, boots = [], raf = [], observers = [], mutations = [], lifecycle = [];
  class El {
    constructor(tag, attrs = {}) { this.tagName = tag.toUpperCase(); this.attrs = { ...attrs }; this.nodeType = 1; this.children = []; this.style = {}; this.open = true; this.contentWindow = {}; }
    getBoundingClientRect() { return this.rect || { width: 100, height: 100, left: 0, right: 100, top: 2000, bottom: 2100 }; }
    get isConnected() { return this === body || !!this.parentNode?.isConnected; }
    get attributes() { return Object.entries(this.attrs).map(([name, value]) => ({ name, value })); }
    setAttribute(k, v) { this.attrs[k] = String(v); }
    getAttribute(k) { return this.attrs[k] ?? null; }
    hasAttribute(k) { return Object.hasOwn(this.attrs, k); }
    removeAttribute(k) { delete this.attrs[k]; }
    get classList() { return { contains: c => (this.attrs.class || '').split(' ').includes(c) }; }
    matches(sel) { return sel.split(',').some(s => { s = s.trim(); const tag = s.match(/^\w+/); return (!tag || tag[0].toUpperCase() === this.tagName) && [...s.matchAll(/\.([\w-]+)/g)].every(m => this.classList.contains(m[1])) && [...s.matchAll(/\[([\w-]+)(?:="([^"]*)")?\]/g)].every(m => this.hasAttribute(m[1]) && (m[2] === undefined || this.getAttribute(m[1]) === m[2])); }); }
    closest(sel) { for (let n = this; n; n = n.parentNode) if (n.matches(sel)) return n; return null; }
    contains(n) { return n === this || this.children.some(c => c.contains(n)); }
    appendChild(n) { n.parentNode = this; this.children.push(n); return n; }
    replaceChild(n, old) { this.children[this.children.indexOf(old)] = n; n.parentNode = this; old.parentNode = null; }
    querySelectorAll(sel) { return this.children.flatMap(n => [...(n.matches(sel) ? [n] : []), ...n.querySelectorAll(sel)]); }
  }
  const body = new El('body');
  const box = body.appendChild(new El('div')), scroller = body;
  scroller.clientHeight = 200;
  const doc = { body, activeElement: null, createElement: t => new El(t), addEventListener: (n, fn) => (listeners[n] ||= []).push(fn) };
  class IO {
    constructor(fn, options = {}) { this.fn = fn; this.options = options; this.nodes = new Set(); observers.push(this); }
    observe(n) { this.nodes.add(n); }
    unobserve(n) { this.nodes.delete(n); }
    disconnect() { this.nodes.clear(); }
    report(n, visible) { this.fn([{ target: n, isIntersecting: visible }]); }
  }
  class MO { constructor(fn) { this.fn = fn; mutations.push(this); } observe() {} disconnect() {} }
  const c = { console, doc, document: doc, IntersectionObserver: noIO ? null : IO, MutationObserver: MO,
    requestAnimationFrame: fn => { raf.push(fn); return raf.length; }, onSessionBoot: fn => boots.push(fn),
    addEventListener: doc.addEventListener, innerHeight: 800, innerWidth: 1000,
    q: (s, n = body) => n.querySelectorAll(s), $: id => id === 'convo' ? scroller : null,
    entriesBox: () => box, swapBoot: false, shHidden: false, frameWins: new Map(), frameSizes: new Map(),
    ConvoScroll: { captureAnchor: () => ({}), restoreAnchor() {} }, setTimeout, clearTimeout,
    WsPanelCard: { frameLifecycle(f, unmount) { lifecycle.push([f, unmount]); } },
    isMockupFrame: f => f.hasAttribute('data-mockup-src'), mockupObserver: null,
    trackMockup() {}, wakeFrames() {}, frameNear: () => true, mountFramesPaced: n => n.querySelectorAll('div.doc-frame').forEach(c.mountFrame),
  };
  c.window = c;
  vm.createContext(c);
  vm.runInContext(read('dashboard-frame-cap.js') + read('dashboard-conversation-frames.js') + ['frameShown', 'mountFrame', 'unmountFrame'].map(func).join(''), c);
  function flush() { let left = 100; while (raf.length) { assert.ok(left--, 'no recurring idle frame'); raf.shift()(); } }
  function frame(parent = body) { return c.mountFrame(parent.appendChild(new El('div', { class: 'doc-frame', 'data-srcdoc': '<p>hello</p>', 'data-doc': 'd', 'data-sandbox': '' }))); }
  const viewport = observers[0];
  return { c, body, box, frame, flush, viewport, lifecycle, mutations, observers, boots,
    event: name => (listeners[name] || []).forEach(fn => fn()),
    report(f, visible) { viewport.report(f, visible); flush(); },
    mounted: () => body.querySelectorAll('iframe.doc-frame'),
    group(attrs) { return body.appendChild(new El('section', attrs)); },
  };
}

test('cap evicts least recently visible across board and conversation through the real lifecycle', () => {
  const h = harness(), frames = Array.from({ length: 15 }, (_, i) => h.frame(i % 2 ? h.box : h.body));
  frames.forEach(f => h.viewport.report(f, false));
  h.viewport.report(frames[0], true); h.viewport.report(frames[0], false);
  h.c.frameSizes.set(frames[1], 321.2);
  h.flush();
  assert.equal(h.mounted().length, 12);
  assert.deepEqual(h.lifecycle.filter(x => x[1]).map(x => frames.indexOf(x[0])), [1, 2, 3]);
  const p = [...h.c.frameCapParked][0];
  assert.equal(p.style.height, '322px');
  assert.equal(p.wbUnmounted, true);
  assert.equal(h.c.frameWins.has(frames[1].contentWindow), false);
  assert.equal(h.c.mountFrame(p), p, 'ordinary paced scans cannot undo a cap eviction');
  h.report(p, false);
  assert.equal(h.mounted().length, 12, 'initial replacement observer report does not remount');
  h.report(p, true);
  assert.equal(h.mounted().length, 12, 'viewport entry remounts and reclaims another old frame');
  assert.equal(h.lifecycle.filter(x => !x[1]).length, 16);
});

for (const kind of ['viewport', 'focus', 'input', 'active', 'docked', 'overview', 'preview', 'max', 'panel-max', 'pinned', 'graft']) {
  test('protected overflow and transition reclaim: ' + kind, () => {
    const h = harness(), attrs = { active: { class: 'bcard', 'data-active': '' }, docked: { 'data-docked': '' }, overview: { 'data-overview-live': '' }, preview: { class: 'overview-preview-stage' }, max: { 'data-max': '' }, 'panel-max': { 'data-has-panel-max': '' }, pinned: { class: 'bcard', 'data-kind': 'panel' } };
    const group = h.group(attrs[kind] || {}), fs = Array.from({ length: 13 }, () => h.frame(group));
    if (kind === 'pinned') h.c.WsCards = { list: () => [{ el: group, pinned: 1 }] };
    // Focus is unique; the other twelve remain viewport-protected.
    fs.forEach((f, i) => h.viewport.report(f, kind === 'viewport' || kind === 'focus' && i > 0));
    if (kind === 'focus') h.c.doc.activeElement = fs[0];
    if (kind === 'input') fs.forEach(f => f.wbHoldSelection = true);
    if (kind === 'graft') fs.forEach(f => f.wbNext = {});
    h.flush();
    assert.equal(h.mounted().length, 13);
    assert.equal(h.lifecycle.filter(x => x[1]).length, 0);
    if (kind === 'viewport') h.viewport.report(fs[0], false);
    else if (kind === 'focus') { h.c.doc.activeElement = null; h.event('focusout'); }
    else if (kind === 'input') { fs[0].wbHoldSelection = false; h.event('selectionchange'); }
    else if (kind === 'graft') { fs[0].wbNext = null; h.event('pointerup'); }
    else {
      group.attrs = {}; if (kind === 'pinned') h.c.WsCards = { list: () => [] };
      h.boots[0](); h.mutations[0].fn([{ type: 'attributes', target: group }]);
    }
    h.flush();
    assert.equal(h.mounted().length, 12);
    assert.equal(h.lifecycle.filter(x => x[1]).length, 1);
  });
}

test('near re-observation keeps eviction blocked until a real band transition', () => {
  const h = harness(); h.c.convoFramesSync();
  const fs = Array.from({ length: 13 }, () => h.frame(h.box));
  const near = h.observers.find(o => o.options.rootMargin === '200px 0px');
  fs.forEach(f => { h.c.convoBandWatch(f, true); h.viewport.report(f, false); });
  h.flush();
  const p = [...h.c.frameCapParked][0];
  assert.equal(h.c.convoBand.nodes.get(p).near, true, 'swap carries near state');
  near.report(p, true); h.flush();
  assert.equal(h.mounted().length, 12);
  near.report(p, false); near.report(p, true); h.flush();
  assert.equal(h.lifecycle.filter(x => !x[1]).length, 14, 'genuine re-entry mounts through the existing band path');
});

test('conversation FAR is three scroller heights and NEAR and board FAR stay unchanged', () => {
  const h = harness(); h.c.convoFramesSync();
  const f = h.frame(h.box); h.c.convoBandWatch(f, true);
  const near = h.observers.find(o => o.options.rootMargin === '200px 0px');
  const far = h.observers.find(o => o.options.rootMargin === '600px 0px');
  assert.ok(near); assert.ok(far);
  // A box 601px beyond the scroller bottom is outside 3h, inside the old 8h.
  const gap = 601, margin = parseInt(far.options.rootMargin);
  far.report(f, gap <= margin);
  assert.equal(h.mounted().length, 0);
  assert.equal(h.lifecycle.filter(x => x[1]).length, 1);
  assert.match(read('dashboard.js'), /FAR = "300% 0px"/);
});

test('server/graft insertions are counted and removed frames release observation', () => {
  const h = harness(); h.boots[0]();
  const f = h.frame(); h.c.frameCapUnmount(f);
  h.mutations[0].fn([{ type: 'childList', addedNodes: [f], removedNodes: [] }]);
  assert.equal(h.c.frameCap.size, 1);
  f.parentNode.children = []; f.parentNode = null;
  h.mutations[0].fn([{ type: 'childList', addedNodes: [], removedNodes: [f] }]);
  h.flush();
  assert.equal(h.c.frameCap.size, 0);
  assert.equal(h.viewport.nodes.size, 0);
});

test('session boots reuse the page observer', () => {
  const h = harness();
  h.boots[0](); h.boots[0]();
  assert.equal(h.mutations.length, 1);
});

test('without IO, a real viewport entry remounts while ordinary scans stay blocked', () => {
  const h = harness(true);
  Array.from({ length: 13 }, () => h.frame());
  h.flush();
  assert.equal(h.mounted().length, 12);
  const p = [...h.c.frameCapParked][0];
  assert.equal(h.c.mountFrame(p), p);
  p.rect = { width: 100, height: 100, left: 0, right: 100, top: 10, bottom: 110 };
  h.event('scroll'); h.flush();
  assert.equal(h.lifecycle.filter(x => !x[1]).length, 14);
  assert.equal(h.mounted().length, 12);
});
