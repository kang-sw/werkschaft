'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { world, makeEl } = require('./board-scroll-stability.test.cjs');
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

test('only explicit bottom jumps use Y + H - B for both card sizes, after updates and before clamping', () => {
  const c = loadModel(), m = c.createBoardViewportModel({ gap: 16 });
  m.setLayout({ viewH: 800, railInset: 50, viewPad: 10, boardOriginY: 35, topPadding: 45, bottomPadding: 48 });
  const keys = ['first', 'tall', 'short', 'last'];
  m.setItems(keys, (_, i) => [100, 1200, 220, 660][i]);
  const opts = { alignBottom: true, bandBottom: 720 };
  const land = (i, extra) => m.targetTopForIndex(i, { ...opts, ...extra });
  assert.equal(land(0), 0);
  assert.equal(land(1), 196 + 1200 - 720);
  assert.equal(land(2), 1412 + 220 - 720);
  assert.ok(m.cardY(2) - land(2) >= 60);
  assert.equal(land(3), m.maxScroll());
  assert.equal(m.bottomPadding, 48);
  assert.equal(land(1, { alignTop: true }), 196 - 60);
  assert.equal(land(2, { alignTop: true, jumpOffset: 0 }), 1412);
  assert.equal(land(2, { jumpOffset: -55 }), 1467);
  assert.equal(m.targetTopForIndex(1), 196 - 60);
  assert.equal(m.targetTopForIndex(2), 1412 - 60 - (734 - 220) / 2);
  assert.equal(land(2, { alignBottom: 1 }), m.targetTopForIndex(2));
  const frame = c.vpComputeFrame(m, frameInput({
    jump: { key: 'short', ...opts }, nodes: keys, viewH: 800, inset: 50,
    pending: new Map([['short', { height: 960, gen: 1 }]])
  }));
  assert.equal(frame.top, 1412 + 960 - 720);
  assert.equal(frame.clearJump, true);
});

test('bottom selection uses the destination band in scrollport coordinates and leaves pager reserves alone', () => {
  const w = world(12), { ctx: c, bcol, nodes } = w;
  const vp = c.BoardViewport, m = vp.model();
  c.innerHeight = 1000;
  bcol.getBoundingClientRect = () => ({ top: 37, bottom: 837, left: 0, right: 800 });
  w.board.getBoundingClientRect = () => ({ top: 37 - bcol.scrollTop });
  vp.recordViewportSizes({ reply: 60, dock: 36 });
  w.flushRaf();
  assert.equal(c.boardReadingBand(bcol).bot, 837 - 80 - 36);
  for (const card of nodes) {
    const rect = card.getBoundingClientRect;
    card.getBoundingClientRect = () => {
      assert.notEqual(c.wsLayoutScheduler.phase(), 'write');
      const r = rect();
      return { ...r, top: r.top + 37, bottom: r.bottom + 37 };
    };
  }
  bcol.scrollWrites.length = 0;
  assert.ok(c.WsBoardAnchor.select(nodes[4], { alignBottom: true }));
  const landing = m.cardBottom(4) - 720;
  assert.equal(bcol.scrollTop, landing);
  assert.equal(m.bottomPadding, 108);
  assert.equal(c.anchorBotReserve(), 116);
  vp.recordViewportSizes({ dock: 0 });
  w.flushRaf();
  assert.deepEqual(bcol.scrollWrites, [landing]);
  assert.equal(c.anchorBotReserve(), 80);
  vp.select('t:t4', { alignBottom: true, alignTop: true });
  assert.equal(bcol.scrollTop, m.cardY(4));
  vp.select(nodes[4], { alignBottom: true, jumpOffset: 111 });
  assert.equal(bcol.scrollTop, m.cardY(4) - 111);
  vp.select(nodes[4]);
  assert.equal(bcol.scrollTop, m.targetTopForIndex(4));
});

test('the admission read measures newly mounted siblings before their first resize delivery', () => {
  const w = world(20), { ctx: c, nodes, bcol } = w;
  const vp = c.BoardViewport, m = vp.model(), before = nodes[16];
  assert.equal(vp.mountedSet().has(before), false);
  vp.select(nodes[17], { alignBottom: true });
  assert.equal(vp.mountedSet().has(before), true);
  vp.recordViewportSizes({ dock: 0 });
  w.flushMicrotasks();
  const top = bcol.scrollTop;
  before.offsetHeight += 135;
  w.flushRaf();
  assert.equal(bcol.scrollTop, top + 135);
  assert.equal(bcol.scrollTop, m.cardBottom(17) - 794);
  bcol.scrollWrites.length = 0;
  w.fireCardResize(before, before.offsetHeight);
  w.flushRaf();
  assert.deepEqual(bcol.scrollWrites, []);
});

test('bottom admission follows visible sibling mounts through the last prefix change', () => {
  const w = world(12), { ctx: c, nodes, bcol } = w;
  const vp = c.BoardViewport, m = vp.model(), card = nodes[5], before = nodes[4], earlier = nodes[3];
  card.offsetHeight = 260;
  for (const n of [before, earlier]) n.setAttribute('data-wb-pending-frame', '1');
  c.doc.elementsFromPoint = () => [before];
  vp.select(card, { alignBottom: true });
  w.fireCardResize(card, 260);
  w.fireCardResize(before, 540);
  w.flushRaf();
  assert.equal(vp.windowInfo().visStart, 4);
  assert.equal(bcol.scrollTop, m.cardBottom(5) - 794);
  bcol.scrollWrites.length = 0;

  // Replacing a frame placeholder shrinks its card before the frame
  // supplies a height. The next predecessor then enters the visible band.
  w.fireCardResize(before, 32);
  w.flushMicrotasks();
  assert.equal(bcol.scrollTop, m.cardBottom(5) - 794);
  w.flushRaf();
  assert.ok(vp.windowInfo().visStart <= 3);
  before.removeAttribute('data-wb-pending-frame');
  w.fireCardResize(before, 77);
  w.flushRaf();
  assert.equal(bcol.scrollTop, m.cardBottom(5) - 794);
  const frames = vp.beginUpdate('frames');
  earlier.removeAttribute('data-wb-pending-frame');
  earlier.offsetHeight += 135;
  vp.commitUpdate(frames);
  w.flushRaf();
  assert.equal(m.heights[5], 260);
  assert.equal(bcol.scrollTop, m.cardBottom(5) - 794);
  assert.equal(bcol.scrollWrites.length, 3);
  const final = bcol.scrollTop;
  w.fireCardResize(card, 440);
  w.flushRaf();
  assert.equal(bcol.scrollTop, final, 'later growth belongs to the center anchor');
  assert.equal(w.timers.size, 0);
  assert.equal(w.rafs.length, 0);
});

test('late target observation lands once and hands the real center anchor back to the reader', () => {
  const w = world(12), { ctx: c, bcol, nodes } = w;
  const vp = c.BoardViewport, m = vp.model(), card = nodes[4];
  const child = card.appendChild(makeEl('div', { attrs: { id: 'e20' }, offsetHeight: 100 }));
  let rel = 940;
  child.getBoundingClientRect = () => ({ top: card.getBoundingClientRect().top + rel, height: 100 });
  c.doc.elementsFromPoint = () => [child];
  assert.ok(c.BoardScroll.select('t:t4', { alignBottom: true }));
  w.fireCardResize(card, 1400);
  w.flushRaf();
  const landed = m.cardY(4) + 1400 - 794;
  assert.equal(bcol.scrollTop, landed);
  assert.equal(vp.destination(), null);
  w.fireCardResize(card, 1600);
  w.flushRaf();
  assert.equal(bcol.scrollTop, landed, 'growth below the center stays below it');
  const token = vp.beginUpdate('board');
  rel += 43;
  card.offsetHeight += 140;
  vp.commitUpdate(token);
  w.flushRaf();
  assert.equal(bcol.scrollTop, landed + 43, 'only the center node shift moves the reader');
  assert.equal(w.timers.size, 0);
});

test('virtual stub awaits the real body and known lazy height without following later growth', () => {
  const w = world(12), { ctx: c, nodes, bcol } = w;
  const vp = c.BoardViewport, card = nodes[4];
  c.virtualReconcile = () => {}; // Deliver the stub and body in separate transactions below.
  card.setAttribute('data-wb-stub', '1');
  card.setAttribute('data-wb-virtual', '1');
  card.offsetHeight = 32;
  w.fire('pointerdown', { pointerId: 1 });
  w.fire('pointerup', { pointerId: 1 });
  vp.select(card, { alignBottom: true });
  w.fire('scroll'); // The navigation's own echo after a click.
  w.flushRaf();
  const top = bcol.scrollTop;
  card.removeAttribute('data-wb-stub');
  w.fireCardResize(card, 54);
  w.flushRaf();
  assert.equal(bcol.scrollTop, top);
  const hydrate = vp.beginUpdate('stub-settle');
  card.removeAttribute('data-wb-virtual');
  c.virtualPostPending.add(card);
  card.offsetHeight = 1090;
  vp.commitUpdate(hydrate);
  assert.equal(bcol.scrollTop, vp.model().cardY(4) + 1090 - 794);
  c.virtualPostPending.delete(card);
  const history = card.appendChild(makeEl('div', { cls: ['wb-history'], attrs: { 'data-loading': '1' } }));
  card.offsetHeight += 40;
  w.flushRaf();
  assert.equal(bcol.scrollTop, vp.model().cardY(4) + 1130 - 794);
  history.removeAttribute('data-loading');
  w.fireCardResize(card, 1480);
  w.flushRaf();
  const final = vp.model().cardY(4) + 1480 - 794;
  assert.equal(bcol.scrollTop, final);
  w.fireCardResize(card, 1700);
  w.flushRaf();
  assert.equal(bcol.scrollTop, final);
  assert.equal(w.rafs.length, 0);
});

test('unfold remeasures in the next read pass and a pending image finishes once', () => {
  const w = world(12), { ctx: c, bcol, nodes } = w;
  const vp = c.BoardViewport, card = nodes[4];
  const image = card.appendChild(makeEl('img', { attrs: { src: '/photo' } }));
  image.complete = false;
  c.wsWritePhase(() => vp.select(card, { alignBottom: true }));
  c.wsLayoutScheduler.flush();
  card.offsetHeight = 960;
  w.flushRaf();
  assert.equal(bcol.scrollTop, vp.model().cardY(4) + 960 - 794);
  image.complete = true;
  w.fireCardResize(card, 1150);
  w.flushRaf();
  const top = vp.model().cardY(4) + 1150 - 794;
  assert.equal(bcol.scrollTop, top);
  w.fireCardResize(card, 1360);
  w.flushRaf();
  assert.equal(bcol.scrollTop, top);
});

function mountNestedDocFrame(card, tag = 'iframe', opts = {}) {
  const stream = makeEl('div', { cls: ['topic-stream'] });
  const hist = makeEl('div', { cls: ['wb-history'] });
  const panel = makeEl('div', { cls: ['entry-panel'], attrs: { 'data-open': '' } });
  const body = makeEl('div', { cls: ['entry-body'] });
  const frame = makeEl(tag, { cls: ['doc-frame', ...(opts.cls || [])], attrs: { 'data-srcdoc': '<p>doc</p>', ...(opts.attrs || {}) } });
  frame.getClientRects = opts.getClientRects || (() => [{ width: 400, height: 45 }]);
  body.appendChild(frame); panel.appendChild(body); hist.appendChild(panel); stream.appendChild(hist); card.appendChild(stream);
  if (opts.setup) opts.setup({ stream, hist, panel, body, frame });
  return { stream, hist, panel, body, frame };
}

test('unsized visible entry-panel doc-frame keeps bottomSettle armed until height arrives and bounds non-reporting frames', () => {
  // (a) Target card with unsized iframe inside nested .entry-panel stays armed across intermediate resize.
  {
    const w = world(12), { ctx: c, bcol, nodes } = w;
    const vp = c.BoardViewport, m = vp.model(), card = nodes[4];
    card.offsetHeight = 914;
    const { frame } = mountNestedDocFrame(card, 'iframe');
    vp.select(card, { alignBottom: true });
    w.flushRaf();
    const initial = bcol.scrollTop;
    assert.equal(initial, m.cardY(4) + 914 - 794);
    // Intermediate resize before wbDoc:height arrives does not clear bottomSettle or jump early.
    w.fireCardResize(card, 920);
    w.flushRaf();
    assert.equal(bcol.scrollTop, initial);
    // Initial wbDoc:height arrives: style.height is set, card grows by 45px, bottom re-pins once.
    frame.style.height = '45px';
    w.fireCardResize(card, 959);
    w.flushRaf();
    const pinned = m.cardY(4) + 959 - 794;
    assert.equal(bcol.scrollTop, pinned);
    // Later growth after settle belongs to the center anchor.
    w.fireCardResize(card, 1200);
    w.flushRaf();
    assert.equal(bcol.scrollTop, pinned);
  }
  // (b) Predecessor card with unsized visible .entry-panel doc-frame keeps bottomMountPending armed.
  {
    const w = world(12), { ctx: c, bcol, nodes } = w;
    const vp = c.BoardViewport, m = vp.model(), card = nodes[5], before = nodes[4];
    card.offsetHeight = 260;
    const { frame } = mountNestedDocFrame(before, 'div');
    vp.select(card, { alignBottom: true });
    w.flushRaf();
    assert.equal(bcol.scrollTop, m.cardBottom(5) - 794);
    // Target growth while predecessor frame is still unsized is re-pinned because bottomSettle stayed armed.
    w.fireCardResize(card, 320);
    w.flushRaf();
    assert.equal(bcol.scrollTop, m.cardBottom(5) - 794);
    // Sizing the predecessor frame clears bottomSettle on the next check pass.
    frame.style.height = '45px';
    before.offsetHeight += 45;
    w.fireCardResize(before, before.offsetHeight);
    w.flushRaf();
    const pinned = m.cardBottom(5) - 794;
    assert.equal(bcol.scrollTop, pinned);
    // Once cleared, subsequent target growth does not move scrollTop.
    w.fireCardResize(card, 500);
    w.flushRaf();
    assert.equal(bcol.scrollTop, pinned);
  }
  // (c) Permanently non-reporting unsized doc-frame cannot pin bottomSettle past BOTTOM_MOUNT_LIMIT.
  {
    const w = world(12), { ctx: c, bcol, nodes } = w;
    const vp = c.BoardViewport, m = vp.model(), card = nodes[4];
    card.offsetHeight = 914;
    const { frame } = mountNestedDocFrame(card, 'iframe');
    vp.select(card, { alignBottom: true });
    w.flushRaf(); // state.check -> false
    const pinned = bcol.scrollTop;
    for (let i = 1; i <= 32; i++) {
      w.fireCardResize(card, 914 + i);
      w.flushRaf();
    }
    assert.equal(bcol.scrollTop, pinned, 'holds while capped');
    // Even if height finally arrives after the cap, bottomSettle is already gone.
    frame.style.height = '45px';
    w.fireCardResize(card, 1400);
    w.flushRaf();
    assert.equal(bcol.scrollTop, pinned, 'bottomSettle cleared at BOTTOM_MOUNT_LIMIT');
  }
  // (d) Consumed keydown (e.g. Space activating a wref chip) does not cancel bottomSettle, while unconsumed Space still does.
  {
    const w = world(12), { ctx: c, bcol, nodes } = w;
    const winListeners = new Map();
    c.window.addEventListener = (t, fn) => { if (!winListeners.has(t)) winListeners.set(t, []); winListeners.get(t).push(fn); };
    c.window.removeEventListener = (t, fn) => { const l = winListeners.get(t), i = l ? l.indexOf(fn) : -1; if (i >= 0) l.splice(i, 1); };
    const vp = c.BoardViewport, m = vp.model(), card = nodes[4];
    vp.reset();
    nodes.forEach(n => w.board.appendChild(n));
    vp.bind(bcol);
    vp.flush();
    card.offsetHeight = 914;
    const { frame } = mountNestedDocFrame(card, 'iframe');
    vp.select(card, { alignBottom: true });
    c.doc.activeElement = card;
    const fireKey = e => (winListeners.get('keydown') || []).slice().forEach(fn => fn(e));
    // Consumed Space (defaultPrevented) must leave bottomSettle armed.
    fireKey({ type: 'keydown', key: ' ', target: card, defaultPrevented: true });
    w.flushRaf();
    frame.style.height = '45px';
    w.fireCardResize(card, 959);
    w.flushRaf();
    const pinned = m.cardY(4) + 959 - 794;
    assert.equal(bcol.scrollTop, pinned, 'defaultPrevented Space does not cancel bottomSettle');
    // Unconsumed Space still cancels bottomSettle.
    frame.style.height = '';
    vp.select(card, { alignBottom: true });
    w.flushRaf();
    fireKey({ type: 'keydown', key: ' ', target: card, defaultPrevented: false });
    frame.style.height = '45px';
    w.fireCardResize(card, 1200);
    w.flushRaf();
    assert.equal(bcol.scrollTop, pinned, 'unconsumed Space still cancels bottomSettle');
  }
});

test('excluded, hidden, capped, paused, and retired doc-frames do not stall bottomSettle', () => {
  const cases = [
    ['doc-frame-next', 'iframe', { cls: ['doc-frame-next'] }],
    ['mockup-frame', 'iframe', { cls: ['mockup-frame'] }],
    ['data-mockup-src', 'iframe', { attrs: { 'data-mockup-src': '/m.html' } }],
    ['residency-paused on frame', 'iframe', { attrs: { 'data-wb-residency-paused': '1' } }],
    ['residency-paused on ancestor', 'iframe', { setup: ({ body }) => body.setAttribute('data-wb-residency-paused', '1') }],
    ['wbCapBlocked', 'div', { setup: ({ frame }) => { frame.wbCapBlocked = true; } }],
    ['wbFrameNear false on div', 'div', { setup: ({ frame }) => { frame.wbFrameNear = false; } }],
    ['retired iframe', 'iframe', { setup: ({ frame }) => { frame.wbMeasureGen = 2; frame.wbRetired = 2; } }],
    ['measured iframe', 'iframe', { setup: ({ frame }) => { frame.wbMeasureGen = 3; frame.wbMeasured = 3; } }],
    ['hidden prop on body', 'iframe', { setup: ({ body }) => { body.hidden = true; } }],
    ['hidden attr on frame', 'iframe', { attrs: { hidden: '' } }],
    ['closed details ancestor', 'iframe', { setup: ({ panel, body }) => {
      const det = makeEl('details');
      det.open = false;
      det.appendChild(body);
      panel.appendChild(det);
    } }],
    ['empty client rects', 'iframe', { getClientRects: () => [] }],
    ['display none ancestor', 'iframe', { setup: ({ body }) => { body.style.display = 'none'; } }],
    ['visibility hidden frame', 'iframe', { setup: ({ frame }) => { frame.style.visibility = 'hidden'; } }],
  ];
  for (const [name, tag, opts] of cases) {
    const w = world(12), { ctx: c, bcol, nodes } = w;
    const origGCS = c.getComputedStyle;
    c.getComputedStyle = el => ({
      ...origGCS(el),
      display: el.style?.display || 'block',
      visibility: el.style?.visibility || 'visible',
    });
    const vp = c.BoardViewport, m = vp.model(), card = nodes[4];
    card.offsetHeight = 914;
    const { frame } = mountNestedDocFrame(card, tag, opts);
    vp.select(card, { alignBottom: true });
    w.flushRaf(); // Clears bottomSettle immediately when no live pending frame exists.
    const landed = bcol.scrollTop;
    assert.equal(landed, m.cardY(4) + 914 - 794, name + ': initial landing');
    // Setting style.height before resizing distinguishes immediate clear from a held bottomSettle.
    frame.style.height = '45px';
    w.fireCardResize(card, 1100);
    w.flushRaf();
    assert.equal(bcol.scrollTop, landed, name + ': does not stall bottomSettle');
  }
});

for (const reason of ['wheel', 'native scroll', 'selection', 'jump', 'board', 'generation']) {
  test('pending bottom correction yields to ' + reason, () => {
    const w = world(12), { ctx: c, nodes, bcol, board } = w;
    const vp = c.BoardViewport, card = nodes[4], gen = vp.generation();
    vp.select(card, { alignBottom: true });
    if (reason === 'wheel') w.fire('wheel', { deltaY: -1 });
    if (reason === 'native scroll') { bcol.scrollTop -= 70; w.fire('scroll'); }
    if (reason === 'selection') vp.select(nodes[2], { alignTop: true });
    if (reason === 'jump') c.BoardScroll.jump(bcol.scrollTop);
    if (reason === 'generation') {
      vp.reset();
      nodes.forEach(n => board.appendChild(n));
      vp.bind(bcol);
      vp.flush();
      vp.recordCardSizes([{ target: card, contentRect: { height: 1590 } }], gen);
    }
    const top = bcol.scrollTop;
    if (reason === 'board') {
      const patch = vp.beginUpdate('board');
      card.offsetHeight = 1200;
      vp.commitUpdate(patch);
    } else {
      w.fireCardResize(card, 1200);
    }
    w.flushRaf();
    assert.equal(bcol.scrollTop, top);
    assert.equal(vp.model().heights[4], 1200);
  });
}

function flowWorld(main) {
  const w = world(10), { ctx: c, nodes, bcol, board } = w;
  c.BoardViewport.reset();
  nodes.forEach(n => board.appendChild(n));
  if (main) bcol.parentElement.className = 'dgrid board';
  bcol.overflowY = 'visible';
  bcol.scrollHeight = 3200;
  c.BoardViewport.bind(bcol);
  return w;
}

test('unbounded column uses live card bottom and native scroll extent even on the first frame', () => {
  const w = flowWorld(false), { ctx: c, bcol, nodes } = w;
  let height = 1200;
  bcol.scrollTop = 100;
  nodes[4].getBoundingClientRect = () => {
    const top = 1100 - bcol.scrollTop;
    return { top, height, bottom: top + height };
  };
  c.BoardViewport.select('t:t4', { alignBottom: true });
  w.flushRaf();
  assert.equal(bcol.scrollTop, 1100 + 1200 - 794);
  height = 2900;
  c.BoardViewport.select(nodes[4], { alignBottom: true });
  w.flushRaf();
  assert.equal(bcol.scrollTop, 2400);
  c.BoardViewport.select(nodes[4], { alignBottom: true, jumpOffset: 75 });
  assert.equal(bcol.scrollTop, 1025);
});

test('document board delegates exactly one jump and supplies the current client band above the reply', () => {
  const w = flowWorld(true), { ctx: c, bcol, board, nodes } = w;
  const calls = [], reply = makeEl('div');
  let top = 730;
  c.doc.scrollingElement = makeEl('html');
  c.wbHistory.jump = (node, opts) => calls.push({ node, opts });
  c.anchorSized.dock = 36;
  board.querySelector = s => s === ':scope > .reply' ? reply : null;
  reply.getClientRects = () => [1];
  reply.getBoundingClientRect = () => ({ top });
  bcol.scrollWrites.length = 0;
  c.BoardViewport.select('t:t4', { alignBottom: true, smooth: true });
  w.flushRaf();
  assert.equal(calls.length, 1);
  const { node, opts } = calls[0];
  assert.equal(node, nodes[4]);
  assert.equal(opts.scroller, c.doc.scrollingElement);
  assert.equal(opts.alignBottom, true);
  assert.equal(opts.behavior, 'instant');
  assert.equal(opts.bandBottom(), 730);
  top = 688;
  assert.equal(opts.bandBottom(), 688);
  assert.equal(c.boardReadingBand(opts.scroller).bot, 652);
  assert.deepEqual(bcol.scrollWrites, []);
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
