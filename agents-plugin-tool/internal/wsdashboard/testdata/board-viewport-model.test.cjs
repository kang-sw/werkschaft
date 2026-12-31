'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource: asset } = require('./asset-source.cjs');

const read = name => asset('wsdashboard', name);
const SCROLLED = 4, SIZES = 2;

function loadModel() {
  const ctx = vm.createContext({
    Math, Map, Set, WeakMap, Array, Object, Number, isFinite, isNaN,
    VP_CARD_GAP: 16, VP_FALLBACK_H: 320, VP_RESIZE_EPS: 0.5, VP_BOT_PAD: 16,
    VP_DIRTY: { order: 1, sizes: 2, scroll: 4, viewport: 8, nav: 16, geometry: 32 },
    window: {}
  });
  vm.runInContext(read('dashboard-board-scroll.js'), ctx);
  return ctx;
}

// The input object flush() hands to vpComputeFrame for a bounded free board.
function frameInput(overrides) {
  return Object.assign({
    flags: 0, reading: null, top: 0, viewH: 0, inset: 0, padTop: 0, pending: new Map(), gen: 1,
    heightCache: new Map(), jump: null, ended: false, fix: null, fresh: false, gesturing: false,
    deferred: false, nextFree: true, isFree: true, mountStart: 0, mountEnd: -1, nodes: [], mounted: new Set()
  }, overrides);
}

function makeLiveDumpHeights() {
  // 37 topics matching the live-dump coordinates:
  // prefix[23] = 53727, prefix[27] = 55789, prefix[31] = 57950.
  const h = new Array(37).fill(500);
  // Sum of 0..22 with 23 gaps of 16px: 23*16 = 368 => sum(h[0..22]) = 53727 - 368 = 53359.
  const base23 = Math.floor(53359 / 23); // 2319
  for (let i = 0; i < 23; i++) h[i] = base23;
  h[0] += 53359 - base23 * 23; // exact 53727
  // 23..26: span = 55789 - 53727 = 2062; 4 gaps = 64 => sum(h[23..26]) = 1998.
  h[23] = 500; h[24] = 500; h[25] = 500; h[26] = 498;
  // 27..30: span = 57950 - 55789 = 2161; 4 gaps = 64 => sum(h[27..30]) = 2097.
  h[27] = 524; h[28] = 524; h[29] = 524; h[30] = 525;
  // 31..36
  for (let i = 31; i < 37; i++) h[i] = 540;
  return h;
}

// The real controller (gesture.js + scroll.js) over a fake bounded column whose
// cards report the given heights. The DOM adapter is a recorder: these tests
// pin the controller's state machine, not the adapter's DOM output.
function loadController(heights, opts = {}) {
  const rafs = [], timers = [], stored = [];
  const viewH = opts.viewH || 700;
  const docEl = { attributes: {}, hasAttribute(k) { return k in this.attributes; } };
  const col = {
    clientWidth: 900, clientHeight: viewH, scrollTop: 0, scrollHeight: 0, style: {},
    addEventListener() {}, removeEventListener() {}, querySelector() { return null; }, contains() { return false; }
  };
  const board = { style: {}, querySelector() { return null; } };
  const cards = heights.map((h, i) => ({
    isConnected: true, offsetHeight: h, style: {}, attributes: { 'data-topic': 'topic-' + i },
    hasAttribute(k) { return k in this.attributes; }, getAttribute(k) { return this.attributes[k] ?? null; },
    getBoundingClientRect() { return { top: 0, height: h }; }
  }));
  const ctx = vm.createContext({
    Math, Map, Set, WeakMap, WeakSet, Array, Object, Number, Date, isFinite, isNaN, parseFloat,
    setTimeout(fn) { timers.push(fn); return timers.length; }, clearTimeout() {},
    queueMicrotask(fn) { rafs.push(fn); },
    requestAnimationFrame(fn) { rafs.push(fn); return fn; },
    cancelAnimationFrame(fn) { const i = rafs.indexOf(fn); if (i >= 0) rafs.splice(i, 1); },
    getComputedStyle() { return { overflowY: 'auto', paddingTop: '0px' }; },
    location: { pathname: '/s/a/', search: '' },
    ANCHOR_STORE: '', anchorUserScroll: 0,
    anchorSized: { w: 0, h: 0, bar: 0, reply: 0, padTop: 0, inset: opts.inset || 0, bounded: false },
    doc: { hidden: false, documentElement: docEl, body: {}, activeElement: null },
    window: { sessionStorage: { setItem(k, v) { stored.push([k, v]); }, getItem() { return null; } } },
    anchorStoreKey() { return 'store:' + ctx.location.pathname; },
    region(name) { return name === 'board' ? board : null; },
    anchorId(n) { return n.getAttribute('data-topic'); },
    anchorCards() { return cards; },
    anchorToolbarFace() { return null; },
    anchorTakeOrderChange() { return false; },
    anchorDiscardMutations() {},
    anchorApplySizes() {},
    anchorMark() {},
    boardReadingCapture() { return null; },
    boardReadingResolve() { return null; },
    virtualReconcile() {},
    virtualReset() {},
    BoardViewportDOM: {
      origin() { return 0; },
      scroll(c, t) { c.scrollTop = t; },
      measureLayout(b, o, t, m) { return { boardOriginY: m.boardOriginY, topPadding: m.topPadding, more: null, moreHeight: 0 }; },
      measureMounted() {}, applyFree() {}, applyFlow() {}, reset() {}, release() {}
    }
  });
  Object.assign(ctx.window, { requestAnimationFrame: ctx.requestAnimationFrame, cancelAnimationFrame: ctx.cancelAnimationFrame });
  vm.runInContext(read('wb/layout-phase.js') + read('dashboard-board-gesture.js') + '\n' + read('dashboard-board-scroll.js'), ctx);
  return { ctx, vp: ctx.BoardViewport, col, cards, rafs, stored };
}

test('prefix-sum model computes exact coordinates, gaps, moreY, maxScroll, and nonzero boardOriginY', () => {
  const ctx = loadModel();
  const m = ctx.createBoardViewportModel({ gap: 16, botPad: 16, fallbackH: 320 });
  m.setLayout({ boardOriginY: 90, topPadding: 44, bottomPadding: 16, moreHeight: 36, moreVisible: true, railInset: 58, viewH: 800 });
  m.setItems(['a', 'b', 'c'], k => ({ a: 200, b: 350, c: 150 })[k]);

  assert.equal(m.prefix[0], 0);
  assert.equal(m.prefix[1], 216);
  assert.equal(m.prefix[2], 582);
  assert.equal(m.prefix[3], 732);
  assert.equal(m.cardY(0), 90 + 44 + 0);
  assert.equal(m.cardY(1), 90 + 44 + 216);
  assert.equal(m.cardBottom(1), 90 + 44 + 216 + 350);
  assert.equal(m.totalCardsH(), 732);
  assert.equal(m.moreY(), 90 + 44 + 732 + 16);
  assert.equal(m.boardHeight(), 44 + 732 + 16 + 36 + 16);
  assert.equal(m.extent(), 90 + m.boardHeight());
  assert.equal(m.maxScroll(), Math.max(0, m.extent() - 800));
  assert.equal(m.clampScroll(-40), 0);
  assert.equal(m.clampScroll(99999), m.maxScroll());
});

test('binary-search visibleRange, 1.5*viewH bandRange, and 0.5*viewH mountRange hysteresis', () => {
  const ctx = loadModel();
  const m = ctx.createBoardViewportModel({ gap: 16, botPad: 16 });
  const keys = Array.from({ length: 100 }, (_, i) => 't' + i);
  m.setItems(keys, () => 200); // 216px stride
  m.setLayout({ boardOriginY: 0, topPadding: 0, bottomPadding: 16, railInset: 50, viewH: 600 });

  const scrollTop = 5000;
  const vis = m.visibleRange(scrollTop, 600, 50);
  assert.ok(m.cardBottom(vis.start) > scrollTop + 50);
  assert.ok(m.cardY(vis.end) < scrollTop + 600);
  assert.ok(vis.start > 0 && m.cardBottom(vis.start - 1) <= scrollTop + 50);
  assert.ok(m.cardY(vis.end + 1) >= scrollTop + 600);

  const band = m.bandRange(scrollTop, 600);
  assert.ok(band.start < vis.start && band.end > vis.end);
  assert.ok(m.cardBottom(band.start) > scrollTop - 900);
  assert.ok(m.cardY(band.end) < scrollTop + 600 + 900);

  // Hysteresis keeps previously mounted cards within +0.5*viewH (300px) outside band.
  const kept = m.mountRange(scrollTop + 150, 600, band.start, band.end);
  assert.equal(kept.start, band.start, 'card inside 0.5*viewH hysteresis margin stays mounted');
  assert.ok(kept.end >= band.end);

  // Moving far past 0.5*viewH evicts the old top edge.
  const moved = m.mountRange(scrollTop + 2000, 600, band.start, band.end);
  assert.ok(moved.start > band.start, 'cards beyond band + hysteresis unmount cleanly');
});

test('live-dump 37-topic geometry: a scroll frame holding stale reading [23] still mounts and reads [27..31]', () => {
  const ctx = loadModel();
  const heights = makeLiveDumpHeights();
  const keys = heights.map((_, i) => 'topic-' + i);
  const m = ctx.createBoardViewportModel({ gap: 16, botPad: 16 });
  m.setItems(keys, (_, i) => heights[i]);
  m.setLayout({ boardOriginY: 0, topPadding: 0, bottomPadding: 16, railInset: 58, viewH: 900 });

  assert.equal(m.prefix[23], 53727);
  assert.equal(m.prefix[27], 55789);
  assert.equal(m.prefix[31], 57950);

  const scrollTop = 55721.2;
  const vis = m.visibleRange(scrollTop, 900, 58);
  const band = m.bandRange(scrollTop, 900);
  assert.equal(m.readingIndex(scrollTop, 900, 58), 27, 'topmost visible topic below 58px inset is 27, never stale 23');
  assert.ok(vis.start <= 27 && vis.end >= 28, 'visibleRange covers active viewport');
  assert.ok(band.start <= 27 && band.end >= 31, 'bandRange covers [27..31]');

  // The frame the controller computes when the user scrolled away from a stale
  // reading of [23] with the previous mount window still at [20..24].
  const nodes = keys.map(k => ({ id: k }));
  const frame = ctx.vpComputeFrame(m, frameInput({
    flags: SCROLLED, reading: { key: 'topic-23', cardOffset: 0 }, top: scrollTop, viewH: 900, inset: 58,
    mountStart: 20, mountEnd: 24, nodes, mounted: new Set(nodes.slice(20, 25))
  }));
  assert.equal(frame.write, false, 'a user scroll frame never writes scrollTop');
  assert.equal(frame.topVisible, 27);
  assert.ok(frame.mount.start <= 27 && frame.mount.end >= 31);
  assert.equal(frame.mountedSet.has(nodes[27]), true);
  assert.equal(frame.mountedSet.has(nodes[31]), true);
  assert.equal(frame.leaving.has(nodes[20]), true, 'the stale window above the band leaves');
});

test('controller facade: a stale selection [23] never pulls the mount window or reading off [27..31]', () => {
  const heights = makeLiveDumpHeights();
  const { ctx, vp, col } = loadController(heights, { viewH: 900, inset: 58 });
  vp.bind(col);
  vp.flush();
  assert.equal(vp.ready(), true);
  assert.equal(vp.free(), true);
  assert.equal(vp.model().prefix[27], 55789);

  // Select [23] in place (no navigation), then the user scrolls to [27].
  assert.equal(vp.select('topic-23', { still: true }), true);
  assert.equal(vp.selectedKey(), 'topic-23');
  col.scrollTop = 55721.2;
  vp.flush();

  assert.equal(col.scrollTop, 55721.2, 'the user scroll position is never rewritten');
  assert.equal(vp.reading().key, 'topic-27');
  assert.equal(vp.selectedKey(), 'topic-27', 'a user scroll moves the selection to the reading card');
  const info = vp.windowInfo();
  assert.equal(info.anchorIdx, 27);
  assert.ok(info.visStart <= 27 && info.visEnd >= 28);
  assert.ok(info.start <= 27 && info.end >= 31, 'mount window covers [27..31]');
  assert.equal(ctx.BoardScroll.state(), 'READING');
});

test('the center anchor holds its card: delta = its model move plus its own move inside the card, also during GESTURING', () => {
  const ctx = loadModel();
  const m = ctx.createBoardViewportModel({ gap: 16, botPad: 16 });
  const keys = Array.from({ length: 12 }, (_, i) => 'k' + i);
  m.setItems(keys, () => 300);
  m.setLayout({ boardOriginY: 0, topPadding: 0, bottomPadding: 16, railInset: 40, viewH: 600 });

  // The model only re-sums: cards above the held card (6, cardY 1896) move it, cards at or below do not.
  const res = m.applyHeightUpdates([{ key: 'k2', height: 420 }, { key: 'k5', height: 250 }, { key: 'k6', height: 500 }, { key: 'k8', height: 600 }]);
  assert.equal(res.changed, true);
  assert.equal(res.minIdx, 2);
  assert.equal(m.cardY(6), 1896 + 70);

  // A size frame during an active user gesture still holds the anchor.
  const nodes = keys.map(k => ({ id: k }));
  const before = m.cardY(6), seen = before - 40;
  const input = over => frameInput(Object.assign({
    flags: SCROLLED | SIZES, gesturing: true, top: seen, viewH: 600, inset: 40,
    mountStart: 0, mountEnd: 11, nodes, mounted: new Set(nodes)
  }, over));
  const grown = ctx.vpComputeFrame(m, input({ pending: new Map([['k3', { height: 400, gen: 1 }]]), hold: { index: 6, cardY: before, shift: 0 } }));
  assert.equal(grown.write, true, 'the anchor hold is never suppressed during gesturing');
  assert.equal(grown.top, seen + 100, 'scrollTop shifts by exact +100 so k6 stays visually pinned');
  const inner = ctx.vpComputeFrame(m, input({ hold: { index: 6, cardY: m.cardY(6), shift: -37 } }));
  assert.equal(inner.top, seen - 37,'growth inside the held card above the anchor node shifts by the node\'s own move');
  const below = ctx.vpComputeFrame(m, input({ pending: new Map([['k9', { height: 900, gen: 1 }]]), hold: { index: 6, cardY: m.cardY(6), shift: 0 } }));
  assert.equal(below.write, false, 'growth below the anchor writes nothing');
});

test('a glide whose key target moves under late layout retargets smoothly instead of snapping at its end', () => {
  const ctx = loadModel(), m = ctx.createBoardViewportModel({ gap: 16, botPad: 16 });
  const keys = Array.from({ length: 12 }, (_, i) => 'k' + i), nodes = keys.map(k => ({ id: k }));
  m.setItems(keys, () => 300);
  m.setLayout({ boardOriginY: 0, topPadding: 0, bottomPadding: 16, railInset: 40, viewH: 600 });
  const jump = { key: 'k8', smooth: true, alignTop: true, why: 'jump' };
  const input = over => frameInput(Object.assign({ top: 0, viewH: 600, inset: 40, jump, mountStart: 0, mountEnd: 11, nodes, mounted: new Set(nodes) }, over));
  const first = ctx.vpComputeFrame(m, input({ flags: 16 }));
  assert.equal(first.behavior, 'smooth'); assert.ok(first.armJump);
  const still = ctx.vpComputeFrame(m, input({ flags: SCROLLED, top: 900 }));
  assert.equal(still.write, false, 'an unchanged target lets the glide run');
  const moved = ctx.vpComputeFrame(m, input({ flags: SIZES, top: 900, pending: new Map([['k3', { height: 700, gen: 1 }]]) }));
  assert.equal(moved.write, true); assert.equal(moved.behavior, 'smooth', 'retarget glides, never snaps'); assert.equal(moved.armJump, true, 'retarget restarts the safety timer');
  assert.equal(moved.top, first.top + 400); assert.equal(jump.targetTop, moved.top); assert.equal(moved.clearJump, false);
});

test('fractional card observations hold the reading position through footer growth and removal', () => {
  const { ctx, vp, col, cards } = loadController([230, 300, 300, 300, 300, 300]);
  ctx.boardReadingCapture = () => ({ key: 'topic-2' });
  const writes = [];
  ctx.BoardViewportDOM.scroll = (column, top) => {
    writes.push(top);
    column.scrollTop = Math.round(top);
  };
  vp.bind(col); vp.flush();
  col.scrollTop = 400;
  vp.flush();
  const y = vp.model().cardY(2) - col.scrollTop;

  // The first measurement used offsetHeight. The observer also sees the fractional part of the same content.
  for (const height of [266, 230]) {
    cards[0].offsetHeight = height;
    vp.recordCardSizes([{ target: cards[0], borderBoxSize: [{ blockSize: height + 0.21875 }] }], vp.generation());
    vp.flush();
    assert.equal(vp.model().cardY(2) - col.scrollTop, y);
    assert.equal(vp.model().heights[0], height);
  }
  assert.deepEqual(writes, [436, 400]);
});

test('a stub or virtual card resize never overwrites its measured height', () => {
  const { vp, col, rafs, cards } = loadController(Array.from({ length: 6 }, () => 300));
  vp.bind(col); vp.flush();
  const gen = vp.generation(), before = rafs.length;
  cards[1].attributes['data-wb-stub'] = ''; cards[2].attributes['data-wb-virtual'] = '1';
  vp.recordCardSizes([1, 2].map(i => ({ target: cards[i], borderBoxSize: [{ blockSize: 32 }] })), gen);
  assert.equal(rafs.length, before, 'a placeholder resize schedules nothing');
  vp.flush();
  assert.deepEqual([vp.model().heights[1], vp.model().heights[2]], [300, 300], 'the 32px placeholders keep the real heights');
  delete cards[1].attributes['data-wb-stub'];
  vp.recordCardSizes([{ target: cards[1], borderBoxSize: [{ blockSize: 450 }] }], gen);
  vp.flush();
  assert.equal(vp.model().heights[1], 450, 'the hydrated card is measured again');
});

test('generation staleness drops old RO and rAF callbacks across reset(), and bind() rebinds the stores', () => {
  const heights = Array.from({ length: 10 }, () => 300);
  const { vp, col, rafs, stored, ctx } = loadController(heights);
  vp.bind(col);
  vp.flush();
  const gen1 = vp.generation();
  assert.equal(vp.ready(), true);
  assert.equal(vp.model().heights[0], 300);
  assert.equal(ctx.ANCHOR_STORE, 'store:/s/a/');

  // A stale-generation RO callback schedules nothing.
  vp.recordCardSizes([{ target: ctx.anchorCards()[0], borderBoxSize: [{ blockSize: 777 }] }], gen1 - 1);
  assert.equal(rafs.length, 0, 'stale generation RO callback schedules nothing');

  // A valid RO resize for gen1, then reset() before its rAF runs.
  vp.recordCardSizes([{ target: ctx.anchorCards()[0], borderBoxSize: [{ blockSize: 650 }] }], gen1);
  assert.equal(rafs.length, 1);
  vp.reset();
  assert.equal(vp.generation(), gen1 + 1);
  assert.equal(vp.ready(), false);

  // The queued gen1 rAF is a no-op against the new generation.
  rafs.shift()();
  assert.equal(vp.ready(), false, 'stale rAF callback after reset() never mutates new generation');
  assert.equal(vp.model().count, 0);

  // The next session binds after the URL changed: the anchor store follows it.
  ctx.location.pathname = '/s/b/';
  vp.bind(col);
  vp.flush();
  assert.equal(vp.ready(), true);
  assert.equal(ctx.ANCHOR_STORE, 'store:/s/b/');
  vp.select('topic-4', { still: true });
  assert.deepEqual(stored.at(-1), ['store:/s/b/', 'topic-4']);
});

test('storeKey shares the selection store cache: a saved reading key never strands a later select', () => {
  const { vp, col, stored } = loadController(Array.from({ length: 10 }, () => 300));
  vp.bind(col); vp.flush();
  vp.select('topic-4', { still: true });
  const writes = stored.length;
  vp.storeKey('topic-4');
  assert.equal(stored.length, writes, 'the stored key is not written twice');
  vp.storeKey('topic-2'); // boardOffsetSave stores the reading card, not the selection
  assert.deepEqual(stored.at(-1), ['store:/s/a/', 'topic-2']);
  assert.equal(vp.selectedKey(), 'topic-4', 'storing the reading key leaves the selection alone');
  vp.select('topic-4', { still: true });
  assert.deepEqual(stored.at(-1), ['store:/s/a/', 'topic-4'], 're-selecting the previous card stores it again');
});

test('bind-before-history and session reset contracts hold in dashboard-lifecycle.js and dashboard-session-reset.js', () => {
  const lifecycle = read('dashboard-lifecycle.js');
  const reset = read('dashboard-session-reset.js');

  const initIdx = lifecycle.indexOf('boardGestureInit($("bcol"))');
  const formIdx = lifecycle.indexOf('window.wbForm()');
  const restoreIdx = lifecycle.indexOf('boardRestoreReload()');
  assert.ok(initIdx >= 0 && formIdx >= 0 && restoreIdx >= 0, 'lifecycle boot hooks exist');
  assert.ok(initIdx < formIdx, 'boardGestureInit($("bcol")) binds BEFORE window.wbForm() history adoption');
  assert.ok(formIdx < restoreIdx, 'window.wbForm() runs BEFORE boardRestoreReload()');

  assert.ok(reset.includes('BoardViewport.reset()'), 'resetSession() resets BoardViewport');
});
