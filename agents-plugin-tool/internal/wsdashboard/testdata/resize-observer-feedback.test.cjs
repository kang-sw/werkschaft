// Unit tests for ResizeObserver feedback-loop elimination across rail.js,
// dashboard-settings-tiers.js (dockObserver), dashboard-frames.js (topicResized),
// wswhiteboard/assets/chg.js (wbWatchChanges), dashboard-composer-input.js, and
// dashboard.js (paneObserver).
const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

function extractFunc(src, name) {
  const m = src.match(new RegExp('^(  +)function ' + name + '\\([^\\n]*\\{[\\s\\S]*?^\\1\\}', 'm'));
  assert.ok(m, 'missing function ' + name);
  return m[0];
}

test('rail.js suppresses unchanged-delta entries and treats non-free #r-board height-only changes as kick(), not reflow()', () => {
  const layoutPhaseSrc = readAssetSource('wswhiteboard', 'layout-phase.js');
  const railSrc = readAssetSource('wswhiteboard', 'rail.js');

  let roCb = null, seq = 0, insetReads = 0;
  const frames = new Map();
  const makeEl = (tag, opts = {}) => {
    const cls = new Set(opts.cls || []);
    const attrs = new Map(Object.entries(opts.attrs || {}));
    const el = {
      nodeType: 1, tagName: tag.toUpperCase(), id: opts.id || '', children: [],
      isConnected: true, hidden: false,
      scrollTop: 0, scrollHeight: 2400, clientHeight: 800, offsetHeight: opts.h || 40,
      classList: { contains: c => cls.has(c), add: c => cls.add(c), remove: c => cls.delete(c), toggle: (c, f) => (f ? cls.add(c) : cls.delete(c)) },
      hasAttribute: k => attrs.has(k), getAttribute: k => attrs.get(k) || null, setAttribute: (k, v) => attrs.set(k, String(v)),
      addEventListener() {}, removeEventListener() {},
      style: { setProperty() {}, removeProperty() {}, getPropertyValue: () => '' },
      getBoundingClientRect: () => ({ top: 0, bottom: opts.h || 40, height: opts.h || 40, width: 600 }),
      querySelector: () => null,
      querySelectorAll(sel) {
        return el._qsa ? el._qsa(sel) : [];
      },
      contains: () => true,
    };
    return el;
  };

  // Non-free board: host does NOT have data-board-free.
  const host = makeEl('div', { id: 'bcol', h: 800 });
  const board = makeEl('div', { id: 'r-board', cls: ['r-board'], h: 1600 });
  const topic = makeEl('section', { cls: ['topic'], attrs: { 'data-topic': 't1' }, h: 500 });
  const head = makeEl('div', { cls: ['tophead'], h: 36 });
  topic.children = [head];
  topic.querySelector = sel => (sel === ':scope > .tophead' ? head : null);
  board.children = [topic];
  host.children = [board];
  host.querySelector = sel => (sel === '#r-board, .r-board' ? board : null);
  host._qsa = sel => {
    if (sel === 'section.topic[data-topic], div.bcard[data-rail]') return [topic];
    if (sel === '.entry-panel, .tophead') return [head];
    return [];
  };

  const document = {
    body: makeEl('body'),
    getElementById: id => (id === 'bcol' ? host : null),
    querySelector: () => null,
    createElement: t => makeEl(t),
  };
  const win = {
    document,
    innerHeight: 800,
    performance: { now: () => 0 },
    addEventListener() {}, removeEventListener() {},
    getComputedStyle: e => {
      if (e === host) insetReads++;
      return { overflowY: e === host ? 'auto' : 'visible', paddingTop: '0px', getPropertyValue: () => '' };
    },
    requestAnimationFrame(fn) { const id = ++seq; frames.set(id, fn); return id; },
    cancelAnimationFrame(id) { frames.delete(id); },
    ResizeObserver: class {
      constructor(cb) { roCb = cb; }
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  };
  win.window = win;
  const ctx = { ...win, window: win, document };
  vm.createContext(ctx);
  vm.runInContext(layoutPhaseSrc, ctx);
  let readSchedules = 0;
  const origRead = ctx.window.wsReadPhase;
  ctx.window.wsReadPhase = function (...args) { readSchedules++; return origRead.apply(this, args); };
  vm.runInContext(railSrc, ctx);
  const flush = () => { const list = [...frames.values()]; frames.clear(); list.forEach(fn => fn()); };
  flush();
  assert.ok(roCb, 'rail ResizeObserver registered');

  // 1. First #r-board observation on a NON-FREE board kicks without reflowing.
  readSchedules = 0; insetReads = 0;
  roCb([{ target: board, borderBoxSize: [{ inlineSize: 600, blockSize: 1600 }] }]);
  assert.equal(readSchedules, 1, 'initial #r-board delivery kicks once');
  flush();
  assert.equal(insetReads, 0, 'height-only/initial #r-board does not trigger reflow');

  // 2. Identical / subpixel (<1px) #r-board delivery is suppressed completely.
  readSchedules = 0;
  roCb([{ target: board, borderBoxSize: [{ inlineSize: 600.3, blockSize: 1599.7 }] }]);
  assert.equal(readSchedules, 0, 'unchanged rounded {w,h} calls neither reflow nor kick');

  // 3. Height-only change on NON-FREE #r-board calls kick(), not reflow().
  readSchedules = 0; insetReads = 0;
  roCb([{ target: board, borderBoxSize: [{ inlineSize: 600, blockSize: 1950 }] }]);
  assert.equal(readSchedules, 1, 'non-free #r-board height change calls kick()');
  flush();
  assert.equal(insetReads, 0, 'non-free #r-board height-only change skips reflow()');

  // 4. Width change on #r-board triggers reflow().
  readSchedules = 0; insetReads = 0;
  roCb([{ target: board, borderBoxSize: [{ inlineSize: 720, blockSize: 1950 }] }]);
  assert.equal(readSchedules, 1);
  flush();
  assert.ok(insetReads > 0, '#r-board width change triggers reflow()');

  // 5. Child .tophead unchanged-delta delivery is suppressed; real change triggers reflow().
  readSchedules = 0; insetReads = 0;
  roCb([{ target: head, contentRect: { width: 580, height: 36 } }]);
  flush();
  assert.ok(insetReads > 0, 'first .tophead observation reflows');
  readSchedules = 0; insetReads = 0;
  roCb([{ target: head, contentRect: { width: 580.2, height: 35.8 } }]);
  assert.equal(readSchedules, 0, 'unchanged .tophead delta calls neither reflow nor kick');
  roCb([{ target: head, contentRect: { width: 580, height: 54 } }]);
  assert.equal(readSchedules, 1);
  flush();
  assert.ok(insetReads > 0, 'changed .tophead height triggers reflow()');
});

test('dockObserver uses borderBoxSize, delta guard, wsWritePhase, and microtask fallback when wsWritePhase is absent', async () => {
  const src = readAssetSource('wsdashboard', 'dashboard-settings-tiers.js');
  const m = src.match(/    var dockWriteHandle = null;\n    if \(typeof ResizeObserver === "function"\) \{[\s\S]*?\n    \}/);
  assert.ok(m, 'found dockObserver block');

  for (const hasScheduler of [true, false]) {
    let roCb = null, writeCalls = 0, propWrites = [];
    const writes = [];
    const card = {
      isConnected: true,
      style: { setProperty(k, v) { propWrites.push([k, v]); } },
    };
    const dock = {
      get offsetHeight() { throw new Error('forced offsetHeight read inside dockObserver'); },
    };
    const win = {};
    if (hasScheduler) {
      win.wsWritePhase = fn => {
        writeCalls++;
        writes.push(fn);
        return { cancel() {} };
      };
    }
    const ctx = {
      window: win,
      card,
      dock,
      dockObserver: null,
      ResizeObserver: class {
        constructor(cb) { roCb = cb; }
        observe() {}
        disconnect() {}
      },
    };
    vm.createContext(ctx);
    vm.runInContext(m[0], ctx);
    assert.ok(roCb, 'dockObserver created');

    // First delivery: no synchronous style write and no offsetHeight read.
    roCb([{ target: dock, borderBoxSize: [{ blockSize: 52.4 }] }]);
    assert.deepEqual(propWrites, [], 'no sync style write inside RO (hasScheduler=' + hasScheduler + ')');
    if (hasScheduler) {
      assert.equal(writeCalls, 1);
      writes.shift()();
    } else {
      await Promise.resolve();
    }
    assert.deepEqual(propWrites, [['--dock-h', '52px']]);

    // Subpixel / unchanged delivery is suppressed.
    propWrites = [];
    roCb([{ target: dock, borderBoxSize: [{ blockSize: 51.8 }] }]);
    if (hasScheduler) assert.equal(writeCalls, 1, 'unchanged rounded height skips wsWritePhase');
    else await Promise.resolve();
    assert.deepEqual(propWrites, [], 'unchanged rounded height writes nothing');

    // Fallback to contentRect.height + disconnected card guard.
    card.isConnected = false;
    roCb([{ target: dock, contentRect: { height: 74.2 } }]);
    if (hasScheduler) {
      assert.equal(writeCalls, 2);
      writes.shift()();
    } else {
      await Promise.resolve();
    }
    assert.deepEqual(propWrites, [], 'disconnected card skips deferred --dock-h write');
  }
});

test('topicResized performs zero synchronous layout reads/writes inside RO and batches via wsReadPhase/wsWritePhase', () => {
  const src = readAssetSource('wsdashboard', 'dashboard-frames.js');
  const code = extractFunc(src, 'topicResized') + '\n' + extractFunc(src, 'topicSettling') + '\n' + extractFunc(src, 'topicScroller');

  let inRO = false, syncLayoutReads = 0, syncScrollWrites = 0, readPhaseReads = 0, writePhaseWrites = 0;
  const readQueue = [], writeQueue = [];
  const scroller = {
    isConnected: true,
    _scrollTop: 1000,
    get scrollTop() { if (inRO) syncLayoutReads++; return this._scrollTop; },
    set scrollTop(v) { if (inRO) syncScrollWrites++; else writePhaseWrites++; this._scrollTop = v; },
    get scrollHeight() { if (inRO) syncLayoutReads++; return 5000; },
    get clientHeight() { if (inRO) syncLayoutReads++; return 800; },
    get clientTop() { if (inRO) syncLayoutReads++; else readPhaseReads++; return 0; },
    contains: t => t === topic,
    getBoundingClientRect() { if (inRO) syncLayoutReads++; else readPhaseReads++; return { top: 50 }; },
  };
  const topic = {
    isConnected: true,
    wbSize: 300,
    frames: [{ wbLanded: true }],
    hasAttribute: () => false,
    getBoundingClientRect() {
      if (inRO) syncLayoutReads++; else readPhaseReads++;
      return { top: -850, bottom: -350, height: 500 };
    },
  };
  const win = {
    wbHistory: { keeping: () => null },
    getComputedStyle: () => { if (inRO) syncLayoutReads++; return { overflowY: 'auto' }; },
  };
  const ctx = {
    window: win,
    doc: { scrollingElement: {} },
    shHidden: false,
    topicRO: { unobserve() {} },
    inBoard: () => false,
    region: () => null,
    $: id => (id === 'bcol' ? scroller : null),
    q: (_sel, t) => t.frames || [],
    wsReadPhase: fn => readQueue.push(fn),
    wsWritePhase: fn => writeQueue.push(fn),
  };
  vm.createContext(ctx);
  vm.runInContext(code, ctx);

  inRO = true;
  ctx.topicResized([{ target: topic, borderBoxSize: [{ blockSize: 500 }] }]);
  inRO = false;

  assert.equal(syncLayoutReads, 0, 'zero synchronous layout reads inside topicResized');
  assert.equal(syncScrollWrites, 0, 'zero synchronous scrollTop writes inside topicResized');
  assert.equal(scroller._scrollTop, 1000, 'scrollTop untouched before phases run');
  assert.equal(readQueue.length, 1, 'read job queued');
  assert.equal(writeQueue.length, 0, 'write job waits for read phase');

  readQueue.shift()();
  assert.ok(readPhaseReads > 0, 'geometry reads execute inside wsReadPhase');
  assert.equal(writePhaseWrites, 0, 'no scrollTop write during wsReadPhase');
  assert.equal(writeQueue.length, 1, 'write job queued from read phase');

  writeQueue.shift()();
  assert.equal(writePhaseWrites, 1);
  assert.equal(scroller._scrollTop, 1200, 'scrollTop compensated by +200 in wsWritePhase');
});

test('wbWatchChanges in chg.js delta-guards RO and schedules read/write phases (plus microtask fallback) with zero sync RO layout reads', async () => {
  const chgSrc = readAssetSource('wswhiteboard', 'chg.js');

  for (const hasScheduler of [true, false]) {
    let roCb = null, inRO = false, inWrite = false, syncReads = 0, syncWrites = 0, writePhaseReads = 0;
    const reads = [], writes = [];
    const makeNode = (cls = '') => {
      const n = {
        className: cls,
        classList: { contains: c => n.className.split(/\s+/).includes(c) },
        style: { _op: '', get opacity() { return this._op; }, set opacity(v) { if (inRO) syncWrites++; this._op = v; } },
        children: [],
        _text: '',
        get textContent() { return this._text; },
        set textContent(v) { if (inRO) syncWrites++; this._text = v; this.children = []; },
        appendChild(c) { if (inRO) syncWrites++; this.children.push(c); return c; },
        addEventListener() {},
        querySelector: () => null,
        getBoundingClientRect() {
          if (inRO) syncReads++;
          if (inWrite) writePhaseReads++;
          return n._rect;
        },
        _rect: { left: 20, top: 0, bottom: 200, width: 300, height: 200 },
      };
      return n;
    };
    const itemEl = makeNode();
    itemEl._rect = { left: 30, top: 10, bottom: 50, width: 260, height: 40 };
    const marks = [{ data: 'wbchg:new', nextElementSibling: itemEl }];
    const body = makeNode('doc-body');
    body.isConnected = true;
    body.nextElementSibling = null;
    body.parentNode = {
      insertBefore(node) { if (inRO) syncWrites++; body.nextElementSibling = node; return node; },
    };
    const doc = {
      body: makeNode('body'),
      createElement: () => makeNode(),
      createTreeWalker: () => { let i = 0; return { nextNode: () => marks[i++] || null }; },
    };
    const win = {
      document: doc,
      innerWidth: 400, innerHeight: 400,
      addEventListener() {},
      getComputedStyle() { if (inRO) syncReads++; if (inWrite) writePhaseReads++; return { paddingLeft: '14px' }; },
      ResizeObserver: class { constructor(cb) { roCb = cb; } observe() {} },
    };
    if (hasScheduler) {
      win.wsReadPhase = fn => reads.push(fn);
      win.wsWritePhase = fn => writes.push(fn);
    }
    win.window = win;
    const ctx = { ...win, window: win, document: doc, NodeFilter: { SHOW_COMMENT: 128 } };
    vm.createContext(ctx);
    vm.runInContext(chgSrc, ctx);

    ctx.wbWatchChanges(body);
    assert.ok(roCb && body.nextElementSibling, 'initial bars mounted and RO attached');

    // Unchanged rounded {w,h} matching initial 300x200 is suppressed.
    inRO = true;
    roCb([{ target: body, borderBoxSize: [{ inlineSize: 300.2, blockSize: 199.8 }] }]);
    inRO = false;
    assert.equal(syncReads, 0);
    assert.equal(syncWrites, 0);
    assert.equal(reads.length, 0, 'unchanged delta schedules nothing');

    // Changed size schedules asynchronously with zero sync reads/writes inside RO.
    body._rect = { left: 20, top: 0, bottom: 260, width: 340, height: 260 };
    inRO = true;
    roCb([{ target: body, borderBoxSize: [{ inlineSize: 340, blockSize: 260 }] }]);
    inRO = false;
    assert.equal(syncReads, 0, 'zero sync layout reads inside chg RO');
    assert.equal(syncWrites, 0, 'zero sync DOM writes inside chg RO');

    if (hasScheduler) {
      assert.equal(reads.length, 1);
      reads.shift()();
      assert.equal(writes.length, 1);
      inWrite = true;
      writes.shift()();
      inWrite = false;
      assert.equal(writePhaseReads, 0, 'zero geometry reads inside chg wsWritePhase');
    } else {
      await Promise.resolve();
    }
    assert.equal(body.nextElementSibling.children.length, 1, 'bars redrawn after resize');
  }
});

test('wbWatchChanges in chg.js creates missing layer in wsWritePhase and defers measurement to next read phase', () => {
  const chgSrc = readAssetSource('wswhiteboard', 'chg.js');
  let roCb = null, inWrite = false, writePhaseReads = 0;
  const reads = [], writes = [];
  const makeNode = (cls = '') => {
    const n = {
      className: cls,
      classList: { contains: c => n.className.split(/\s+/).includes(c) },
      style: { opacity: '' },
      children: [],
      _text: '',
      get textContent() { return this._text; },
      set textContent(v) { this._text = v; this.children = []; },
      appendChild(c) { this.children.push(c); return c; },
      addEventListener() {},
      querySelector: () => null,
      getBoundingClientRect() { if (inWrite) writePhaseReads++; return n._rect; },
      _rect: { left: 20, top: 0, bottom: 200, width: 300, height: 200 },
    };
    return n;
  };
  const itemEl = makeNode();
  itemEl._rect = { left: 30, top: 10, bottom: 50, width: 260, height: 40 };
  const marks = [{ data: 'wbchg:new', nextElementSibling: itemEl }];
  const body = makeNode('doc-body');
  body.isConnected = true;
  body.nextElementSibling = null;
  body.parentNode = { insertBefore(node) { body.nextElementSibling = node; return node; } };
  const doc = {
    body: makeNode('body'),
    createElement: () => makeNode(),
    createTreeWalker: () => { let i = 0; return { nextNode: () => marks[i++] || null }; },
  };
  const win = {
    document: doc,
    innerWidth: 400, innerHeight: 400,
    addEventListener() {},
    getComputedStyle() { if (inWrite) writePhaseReads++; return { paddingLeft: '14px' }; },
    ResizeObserver: class { constructor(cb) { roCb = cb; } observe() {} },
    wsReadPhase: fn => reads.push(fn),
    wsWritePhase: fn => writes.push(fn),
  };
  win.window = win;
  const ctx = { ...win, window: win, document: doc, NodeFilter: { SHOW_COMMENT: 128 } };
  vm.createContext(ctx);
  vm.runInContext(chgSrc, ctx);

  ctx.wbWatchChanges(body);
  assert.ok(roCb && body.nextElementSibling, 'initial layer mounted');

  // Remove layer so next read phase returns { needsLayer: true }.
  body.nextElementSibling = null;
  body._rect = { left: 20, top: 0, bottom: 240, width: 320, height: 240 };
  roCb([{ target: body, borderBoxSize: [{ inlineSize: 320, blockSize: 240 }] }]);
  assert.equal(reads.length, 1);
  reads.shift()();
  assert.equal(writes.length, 1);

  inWrite = true;
  writes.shift()();
  inWrite = false;
  assert.equal(writePhaseReads, 0, 'zero getBoundingClientRect/getComputedStyle reads inside wsWritePhase when creating layer');
  assert.equal(body.nextElementSibling && body.nextElementSibling.className, 'wb-chg-layer', 'layer created in wsWritePhase');
  assert.equal(reads.length, 1, 'follow-up wsReadPhase scheduled to measure bars');

  reads.shift()();
  assert.equal(writes.length, 1);
  inWrite = true;
  writes.shift()();
  inWrite = false;
  assert.equal(writePhaseReads, 0, 'zero geometry reads inside follow-up wsWritePhase');
  assert.equal(body.nextElementSibling.children.length, 1, 'bar rendered cleanly on follow-up frame');
});

test('dashboard-composer-input.js RO reads borderBoxSize/contentRect instead of offsetWidth and delta-guards on rounded width', () => {
  const src = readAssetSource('wsdashboard', 'dashboard-composer-input.js');
  const m = src.match(/  if \(ctext && !ctext\.wsc && !ctextFieldSizing\) \{[\s\S]*?\n  \}/);
  assert.ok(m, 'found composer ResizeObserver block');

  let roCb = null, grows = 0;
  const ctext = {
    wsc: false,
    get offsetWidth() { throw new Error('forced offsetWidth read inside composer RO'); },
  };
  const ctx = {
    ctext,
    ctextFieldSizing: false,
    doc: {},
    grow() { grows++; },
    growCtext() { grows++; },
    window: {
      ResizeObserver: class { constructor(cb) { roCb = cb; } observe() {} },
    },
  };
  ctx.ResizeObserver = ctx.window.ResizeObserver;
  vm.createContext(ctx);
  vm.runInContext(m[0], ctx);
  assert.ok(roCb);
  grows = 0; // ignore initial growCtext()

  roCb([{ target: ctext, borderBoxSize: [{ inlineSize: 320.4 }] }]);
  assert.equal(grows, 1, 'first width triggers grow()');

  roCb([{ target: ctext, borderBoxSize: [{ inlineSize: 319.7 }] }]);
  assert.equal(grows, 1, 'subpixel delta rounding to same width skips grow()');

  roCb([{ target: ctext, contentRect: { width: 410 } }]);
  assert.equal(grows, 2, 'contentRect width change triggers grow()');
});

test('paneObserver in dashboard.js performs zero synchronous scrollTop reads and schedules wsReadPhase(notePanes, PANE_JOB)', () => {
  const src = readAssetSource('wsdashboard', 'dashboard.js');
  const start = src.indexOf('  var paneScroll = {}, paneMoved = {}');
  const end = src.indexOf('\n  PANES.forEach(', start);
  assert.ok(start >= 0 && end > start, 'found paneObserver + notePanes block');

  let roCb = null, inRO = false, syncScrollReads = 0;
  const readCalls = [];
  const convo = {
    id: 'convo',
    wbScrollOwner: false,
    get scrollTop() { if (inRO) syncScrollReads++; return 245; },
  };
  const bcol = {
    id: 'bcol',
    wbScrollOwner: true,
    get scrollTop() { throw new Error('bcol scrollTop must not be read by paneObserver'); },
  };
  const ctx = {
    PANES: ['bcol', 'r-tree', 'convo'],
    cvOff: () => false,
    visible: () => true,
    $: id => (id === 'convo' ? convo : id === 'bcol' ? bcol : null),
    wsReadPhase(fn, job) { readCalls.push([fn, job]); },
    window: {
      ResizeObserver: class { constructor(cb) { roCb = cb; } observe() {} },
    },
  };
  ctx.ResizeObserver = ctx.window.ResizeObserver;
  vm.createContext(ctx);
  vm.runInContext(src.slice(start, end), ctx);
  assert.ok(roCb, 'paneObserver created');

  // Visible non-owner pane: zero sync scrollTop reads, queues wsReadPhase(notePanes, PANE_JOB).
  inRO = true;
  roCb([{ target: convo, borderBoxSize: [{ inlineSize: 400, blockSize: 600 }] }]);
  inRO = false;
  assert.equal(syncScrollReads, 0, 'zero synchronous scrollTop reads inside paneObserver');
  assert.equal(ctx.paneVisible.convo, true);
  assert.equal(ctx.paneMoved.convo, true);
  assert.equal(readCalls.length, 1);
  assert.equal(readCalls[0][0], ctx.notePanes);
  assert.deepEqual(readCalls[0][1], ctx.PANE_JOB);

  // Flushing wsReadPhase records scrollTop.
  readCalls.shift()[0]();
  assert.equal(ctx.paneScroll.convo, 245);

  // Owner pane (bcol) and hidden (0x0) pane do not schedule notePanes.
  roCb([
    { target: bcol, borderBoxSize: [{ inlineSize: 500, blockSize: 800 }] },
    { target: convo, borderBoxSize: [{ inlineSize: 0, blockSize: 0 }] },
  ]);
  assert.equal(ctx.paneVisible.bcol, true);
  assert.equal(ctx.paneVisible.convo, false);
  assert.equal(readCalls.length, 0, 'owner pane and hidden pane do not schedule notePanes');
});

test('unmountFrames in dashboard-frames.js unbands div.doc-frame[data-srcdoc] placeholders and retires landing watches', () => {
  const src = readAssetSource('wsdashboard', 'dashboard-frames.js');
  const fnUnband = extractFunc(src, 'frameUnband');
  const fnUnmount = extractFunc(src, 'unmountFrames');
  const unwatched = [], retired = [], unmounted = [];
  const placeholderWatched = {
    wbFrameNear: false,
    wbFrameBand: { unwatch() { unwatched.push(placeholderWatched); } },
  };
  const placeholderPlain = { wbFrameBand: null };
  const liveIframe = { wbNext: false, wbOut: false };
  const topic = {};
  const ctx = {
    doc: { activeElement: null },
    mpend: null,
    window: {},
    q(sel, root) {
      assert.equal(root, topic);
      if (sel.includes('iframe.doc-frame')) return [liveIframe];
      if (sel === 'div.doc-frame[data-srcdoc]') return [placeholderWatched, placeholderPlain];
      return [];
    },
    unmountFrame(f) { unmounted.push(f); },
    boardLandingRetire(f) { retired.push(f); },
  };
  vm.createContext(ctx);
  vm.runInContext(fnUnband + '\n' + fnUnmount, ctx);
  ctx.unmountFrames(topic);
  assert.deepEqual(unmounted, [liveIframe], 'mounted iframes still unmount');
  assert.deepEqual(unwatched, [placeholderWatched], 'watched div.doc-frame[data-srcdoc] placeholders are unbanded');
  assert.equal(placeholderWatched.wbFrameBand, null, 'wbFrameBand reference cleared');
  assert.equal(placeholderWatched.wbFrameNear, undefined, 'wbFrameNear deleted');
  assert.deepEqual(retired, [placeholderWatched], 'boardLandingRetire called for unbanded placeholder');
});

test('rail.js unobserves and prunes detached layout targets when topics collapse', () => {
  const layoutPhaseSrc = readAssetSource('wswhiteboard', 'layout-phase.js');
  const railSrc = readAssetSource('wswhiteboard', 'rail.js');

  let roCb = null, seq = 0;
  const frames = new Map();
  const observed = new Set(), unobserved = [];
  const makeEl = (tag, opts = {}) => {
    const cls = new Set(opts.cls || []);
    const attrs = new Map(Object.entries(opts.attrs || {}));
    const el = {
      nodeType: 1, tagName: tag.toUpperCase(), id: opts.id || '', children: [],
      isConnected: true, hidden: false,
      scrollTop: 0, scrollHeight: 2400, clientHeight: 800, offsetHeight: opts.h || 40,
      classList: { contains: c => cls.has(c), add: c => cls.add(c), remove: c => cls.delete(c), toggle: (c, f) => (f ? cls.add(c) : cls.delete(c)) },
      hasAttribute: k => attrs.has(k), getAttribute: k => attrs.get(k) || null, setAttribute: (k, v) => attrs.set(k, String(v)),
      addEventListener() {}, removeEventListener() {},
      style: { setProperty() {}, removeProperty() {}, getPropertyValue: () => '' },
      getBoundingClientRect: () => ({ top: 0, bottom: opts.h || 40, height: opts.h || 40, width: 600 }),
      querySelector: () => null,
      querySelectorAll(sel) { return el._qsa ? el._qsa(sel) : []; },
      contains(n) { return !!n && n.isConnected !== false; },
    };
    return el;
  };
  const host = makeEl('div', { id: 'bcol', h: 800 });
  const board = makeEl('div', { id: 'r-board', cls: ['r-board'], h: 1600 });
  const topic = makeEl('section', { cls: ['topic'], attrs: { 'data-topic': 't1' }, h: 500 });
  const head = makeEl('div', { cls: ['tophead'], h: 36 });
  const panel = makeEl('div', { cls: ['entry-panel'], h: 200 });
  let livePanels = [head, panel];
  topic.children = [head, panel];
  topic.querySelector = sel => (sel === ':scope > .tophead' ? head : null);
  board.children = [topic];
  host.children = [board];
  host.querySelector = sel => (sel === '#r-board, .r-board' ? board : null);
  host._qsa = sel => {
    if (sel === 'section.topic[data-topic], div.bcard[data-rail]') return [topic];
    if (sel === '.entry-panel, .tophead') return livePanels.slice();
    return [];
  };
  const document = {
    body: makeEl('body'),
    getElementById: id => (id === 'bcol' ? host : null),
    querySelector: () => null,
    createElement: t => makeEl(t),
  };
  const win = {
    document, innerHeight: 800, performance: { now: () => 0 },
    addEventListener() {}, removeEventListener() {},
    getComputedStyle: e => ({ overflowY: e === host ? 'auto' : 'visible', paddingTop: '0px', getPropertyValue: () => '' }),
    requestAnimationFrame(fn) { const id = ++seq; frames.set(id, fn); return id; },
    cancelAnimationFrame(id) { frames.delete(id); },
    ResizeObserver: class {
      constructor(cb) { roCb = cb; }
      observe(t) { observed.add(t); }
      unobserve(t) { observed.delete(t); unobserved.push(t); }
      disconnect() { observed.clear(); }
    },
  };
  win.window = win;
  const ctx = { ...win, window: win, document };
  vm.createContext(ctx);
  vm.runInContext(layoutPhaseSrc, ctx);
  vm.runInContext(railSrc, ctx);
  const flush = () => { const list = [...frames.values()]; frames.clear(); list.forEach(fn => fn()); };
  flush();
  assert.ok(observed.has(panel), 'panel observed initially');

  // Collapse topic: panel detaches and RO delivers stale notification for detached panel.
  panel.isConnected = false;
  livePanels = [head];
  roCb([{ target: panel, borderBoxSize: [{ inlineSize: 0, blockSize: 0 }] }]);
  assert.equal(observed.has(panel), false, 'detached panel immediately unobserved inside RO callback');
  assert.ok(unobserved.includes(panel));
});

test('rail.js skips pruneDisconnectedTargets on steady-state scroll frames and cleans detached targets on wbRail.prune()', () => {
  const layoutPhaseSrc = readAssetSource('wswhiteboard', 'layout-phase.js');
  const railSrc = readAssetSource('wswhiteboard', 'rail.js');

  let seq = 0, containsCalls = 0;
  const frames = new Map(), scrollListeners = [];
  const observed = new Set(), unobserved = [];
  const makeEl = (tag, opts = {}) => {
    const cls = new Set(opts.cls || []);
    const attrs = new Map(Object.entries(opts.attrs || {}));
    const el = {
      nodeType: 1, tagName: tag.toUpperCase(), id: opts.id || '', children: [],
      isConnected: true, hidden: false,
      scrollTop: 0, scrollHeight: 2400, clientHeight: 800, offsetHeight: opts.h || 40,
      classList: { contains: c => cls.has(c), add: c => cls.add(c), remove: c => cls.delete(c), toggle: (c, f) => (f ? cls.add(c) : cls.delete(c)) },
      hasAttribute: k => attrs.has(k), getAttribute: k => attrs.get(k) || null, setAttribute: (k, v) => attrs.set(k, String(v)),
      addEventListener(t, fn) { if (t === 'scroll') scrollListeners.push(fn); },
      removeEventListener() {},
      style: { setProperty() {}, removeProperty() {}, getPropertyValue: () => '' },
      getBoundingClientRect: () => ({ top: 0, bottom: opts.h || 40, height: opts.h || 40, width: 600 }),
      querySelector: () => null,
      querySelectorAll(sel) { return el._qsa ? el._qsa(sel) : []; },
      contains(n) { containsCalls++; return !!n && n.isConnected !== false; },
    };
    return el;
  };
  const host = makeEl('div', { id: 'bcol', h: 800 });
  const board = makeEl('div', { id: 'r-board', cls: ['r-board'], h: 1600 });
  const topic = makeEl('section', { cls: ['topic'], attrs: { 'data-topic': 't1' }, h: 500 });
  const head = makeEl('div', { cls: ['tophead'], h: 36 });
  const panel = makeEl('div', { cls: ['entry-panel'], h: 200 });
  let livePanels = [head, panel];
  topic.children = [head, panel];
  topic.querySelector = sel => (sel === ':scope > .tophead' ? head : null);
  board.children = [topic];
  host.children = [board];
  host.querySelector = sel => (sel === '#r-board, .r-board' ? board : null);
  host._qsa = sel => {
    if (sel === 'section.topic[data-topic], div.bcard[data-rail]') return [topic];
    if (sel === '.entry-panel, .tophead') return livePanels.slice();
    return [];
  };
  const document = {
    body: makeEl('body'),
    getElementById: id => (id === 'bcol' ? host : null),
    querySelector: () => null,
    createElement: t => makeEl(t),
  };
  const win = {
    document, innerHeight: 800, performance: { now: () => 0 },
    addEventListener() {}, removeEventListener() {},
    getComputedStyle: e => ({ overflowY: e === host ? 'auto' : 'visible', paddingTop: '0px', getPropertyValue: () => '' }),
    requestAnimationFrame(fn) { const id = ++seq; frames.set(id, fn); return id; },
    cancelAnimationFrame(id) { frames.delete(id); },
    ResizeObserver: class {
      observe(t) { observed.add(t); }
      unobserve(t) { observed.delete(t); unobserved.push(t); }
      disconnect() { observed.clear(); }
    },
  };
  win.window = win;
  const ctx = { ...win, window: win, document };
  vm.createContext(ctx);
  vm.runInContext(layoutPhaseSrc, ctx);
  vm.runInContext(railSrc, ctx);
  const flush = () => { const list = [...frames.values()]; frames.clear(); list.forEach(fn => fn()); };
  flush();
  assert.ok(observed.has(panel), 'panel observed initially');
  assert.equal(typeof ctx.window.wbRail.prune, 'function', 'wbRail.prune exposed');

  // Steady-state scroll frame (panelDirty === false, probing.size === 0) performs zero host.contains prune sweeps.
  containsCalls = 0;
  host.scrollTop = 120;
  scrollListeners.forEach(fn => fn());
  flush();
  assert.equal(containsCalls, 0, 'steady-state scroll frame runs zero host.contains prune sweeps');

  // Collapse detaches panel; calling wbRail.prune() immediately unobserves it.
  panel.isConnected = false;
  livePanels = [head];
  ctx.window.wbRail.prune();
  assert.equal(observed.has(panel), false, 'wbRail.prune removes detached panel');
  assert.ok(unobserved.includes(panel));
});
