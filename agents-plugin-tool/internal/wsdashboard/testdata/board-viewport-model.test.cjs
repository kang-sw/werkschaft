'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource: asset } = require('./asset-source.cjs');

const read = name => asset('wsdashboard', name);

function loadModel() {
  const ctx = vm.createContext({
    Math, Map, Set, WeakMap, Array, Object, Number, isFinite, isNaN,
    VP_CARD_GAP: 16, VP_FALLBACK_H: 320, VP_RESIZE_EPS: 0.5, VP_BOT_PAD: 16,
    window: {}
  });
  vm.runInContext(read('dashboard-board-scroll.js'), ctx);
  return ctx;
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

test('live-dump 37-topic geometry: stale selection [23] never pulls mounted window or readingIndex off [27..31]', () => {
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
  const rdg = m.readingIndex(scrollTop, 900, 58);

  assert.equal(rdg, 27, 'topmost visible topic below 58px inset is 27, never stale 23');
  assert.ok(vis.start <= 27 && vis.end >= 28, 'visibleRange covers active viewport');
  assert.ok(band.start <= 27 && band.end >= 31, 'bandRange covers [27..31]');

  // Pure frame compute with stale reading key on scroll (fl & 4) recomputes tVis=27 and covers [27..31].
  const ns = keys.map(k => ({ id: k }));
  const cp = ctx.vpComputeFrame(m, {
    fl: 4, rdg: { key: 'topic-23', cardOffset: 0 }, sTop: scrollTop, vh: 900, ins: 58,
    pH: new Map(), g: 1, hCache: new Map(), jmp: null, pinS: null, pTopR: null,
    keepS: null, kTop: null, orig: 0, nPres: 'free', pres: 'free', mS: 20, mE: 24, ns, mSet: new Set()
  });
  assert.equal(cp.tVis, 27);
  assert.ok(cp.mnt.start <= 27 && cp.mnt.end >= 31);
  assert.equal(cp.nSet.has(ns[27]), true);
  assert.equal(cp.nSet.has(ns[31]), true);
});

test('above-reference resize compensation returns exact deltaY for i < refIdx, 0 for i >= refIdx, and runs during GESTURING', () => {
  const ctx = loadModel();
  const m = ctx.createBoardViewportModel({ gap: 16, botPad: 16 });
  const keys = Array.from({ length: 12 }, (_, i) => 'k' + i);
  m.setItems(keys, () => 300);
  m.setLayout({ boardOriginY: 0, topPadding: 0, bottomPadding: 16, railInset: 40, viewH: 600 });

  // Reference card is index 6 (cardY = 6 * 316 = 1896).
  const res = m.applyHeightUpdates([
    { key: 'k2', height: 420 }, // +120 above ref => compensated
    { key: 'k5', height: 250 }, // -50 above ref => compensated
    { key: 'k6', height: 500 }, // at ref => 0
    { key: 'k8', height: 600 }  // below ref => 0
  ], 6);
  assert.equal(res.changed, true);
  assert.equal(res.deltaY, 70);
  assert.equal(m.cardY(6), 1896 + 70);

  // Even during an active user scroll (fl & 4), vpComputeFrame still applies prefix compensation.
  const ns = keys.map(k => ({ id: k }));
  const pH = new Map([['k3', { height: 400, gen: 1 }]]); // +100 above ref 6
  const cp = ctx.vpComputeFrame(m, {
    fl: 6, rdg: { key: 'k6', cardOffset: 0 }, sTop: m.cardY(6) - 40, vh: 600, ins: 40,
    pH, g: 1, hCache: new Map(), jmp: null, pinS: null, pTopR: null,
    keepS: null, kTop: null, orig: 0, nPres: 'free', pres: 'free', mS: 0, mE: 11, ns, mSet: new Set(ns)
  });
  assert.equal(cp.doW, true, 'prefix compensation is never suppressed during gesturing');
  assert.equal(cp.nTop, m.cardY(6) - 40, 'scrollTop shifts by exact +100 so k6 stays visually pinned');
});

test('generation/intent staleness drops old RO callbacks and rAF callbacks across BoardViewport.reset()', () => {
  const rafs = [];
  const docEl = { attributes: {}, hasAttribute(k) { return k in this.attributes; } };
  const col = {
    clientWidth: 900, clientHeight: 700, scrollTop: 0, scrollHeight: 4000, style: {},
    attributes: {}, setAttribute(k, v) { this.attributes[k] = String(v); }, removeAttribute(k) { delete this.attributes[k]; },
    hasAttribute(k) { return k in this.attributes; }, getBoundingClientRect() { return { top: 0, height: 700 }; },
    addEventListener() {}, removeEventListener() {}, querySelector() { return null; }, contains() { return false; }
  };
  const board = { style: {}, children: [], getBoundingClientRect() { return { top: 0 }; }, querySelector() { return null; } };
  const cards = Array.from({ length: 10 }, (_, i) => ({
    id: 'c' + i, isConnected: true, offsetHeight: 300, style: {},
    attributes: { 'data-topic': 'c' + i },
    hasAttribute(k) { return k in this.attributes; }, getAttribute(k) { return this.attributes[k] || null; },
    setAttribute(k, v) { this.attributes[k] = String(v); }, removeAttribute(k) { delete this.attributes[k]; },
    getBoundingClientRect() { return { top: i * 316, height: 300 }; },
    parentElement: board, classList: { contains() { return false; } }
  }));
  const ctx = vm.createContext({
    Math, Map, Set, WeakMap, Array, Object, Number, Date, isFinite, isNaN, parseFloat,
    setTimeout, clearTimeout,
    requestAnimationFrame(fn) { rafs.push(fn); return rafs.length; },
    cancelAnimationFrame() {},
    getComputedStyle() { return { overflowY: 'auto', paddingTop: '0px' }; },
    VP_CARD_GAP: 16, VP_FALLBACK_H: 320, VP_RESIZE_EPS: 0.5, VP_BOT_PAD: 16,
    ANCHOR_STORE: 'test',
    anchorSized: { w: 0, h: 0, bar: 0, reply: 0, padTop: 0, inset: 0, bounded: false },
    doc: { hidden: false, documentElement: docEl, body: {}, activeElement: null },
    window: { sessionStorage: { setItem() {}, getItem() { return null; } }, addEventListener() {}, removeEventListener() {} },
    region(name) { return name === 'board' ? board : null; },
    anchorId(n) { return n.getAttribute('data-topic'); },
    anchorCards() { return cards; },
    anchorToolbarFace() { return null; },
    anchorApplySizes() {},
    anchorMark() {},
    boardHeightCache() { return new Map(); },
    BoardViewportDOM: {
      origin() { return 0; },
      scroll(c, t) { c.scrollTop = t; return true; },
      measureLayout() { return { bY: 0, tPad: 0, mH: 0, more: null }; },
      applyFree() {},
      applyFlow() {},
      reset() {},
      unwrapSlot() {},
      clearOffwindow() {},
      isSlotHost() { return false; }
    }
  });
  vm.runInContext(read('dashboard-board-gesture.js') + '\n' + read('dashboard-board-scroll.js'), ctx);

  const vp = ctx.BoardViewport;
  vp.bind(col);
  vp.flush();
  const gen1 = vp.generation();
  assert.equal(vp.ready(), true);
  assert.equal(vp.model().heights[0], 300);

  // Queue a stale RO resize with gen1 - 1 => ignored.
  vp.recordCardSizes([{ target: cards[0], borderBoxSize: [{ blockSize: 777 }] }], gen1 - 1);
  assert.equal(rafs.length, 0, 'stale generation RO callback schedules nothing');

  // Queue a valid RO resize for gen1, then reset() before its rAF runs.
  vp.recordCardSizes([{ target: cards[0], borderBoxSize: [{ blockSize: 650 }] }], gen1);
  assert.equal(rafs.length, 1);
  vp.reset();
  assert.equal(vp.generation(), gen1 + 1);
  assert.equal(vp.lifecycle(), 'RESET');

  // Fire the queued rAF from gen1 => must be a no-op after reset().
  rafs.shift()();
  assert.equal(vp.lifecycle(), 'RESET', 'stale rAF callback after reset() never mutates new generation');
  assert.equal(vp.model().count, 0);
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
