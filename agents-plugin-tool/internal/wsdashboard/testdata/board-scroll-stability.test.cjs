// Offline contracts for main-window whiteboard scroll stability (causes A-D): the
// shipped virtual/gesture/free-canvas/scroll/anchor sources run whole in node:vm over
// a minimal fake DOM with manual timers and rAF.
const { test: nodeTest } = require('node:test');
const test = require.main === module ? nodeTest : () => {};
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

const anchorSrc = [
  'wb/layout-phase.js',
  'dashboard-board-virtual.js',
  'dashboard-board-gesture.js',
  'dashboard-board-free-canvas.js',
  'dashboard-board-scroll.js',
  'dashboard-board-anchor.js',
].map(f => readAssetSource('wsdashboard', f)).join('');
const dashboardSrc = readAssetSource('wsdashboard', 'dashboard.js');

function makeEl(tag, opts = {}) {
  const attrs = new Map(Object.entries(opts.attrs || {}));
  const props = new Map();
  const cls = new Set(opts.cls || []);
  const listeners = new Map();
  let top = opts.scrollTop || 0;
  const el = {
    nodeType: 1, tagName: tag.toUpperCase(), childNodes: [], parentNode: null, hidden: false, inert: false, open: false,
    value: '', textContent: '', clientTop: 0, clientWidth: 800, clientHeight: opts.clientHeight || 0, scrollHeight: 0,
    offsetHeight: opts.offsetHeight || 0, overflowY: opts.overflowY || 'visible', listeners, scrollWrites: [],
    get scrollTop() { return top; },
    set scrollTop(v) { el.scrollWrites.push(v); top = Math.max(0, v); },
    style: {
      top: '', minHeight: '',
      setProperty(k, v) { props.set(k, String(v)); },
      removeProperty(k) { props.delete(k); },
      getPropertyValue(k) { return props.get(k) || ''; },
    },
    get id() { return attrs.get('id') || ''; },
    get parentElement() { return el.parentNode; },
    get className() { return Array.from(cls).join(' '); },
    set className(v) { cls.clear(); String(v || '').split(/\s+/).filter(Boolean).forEach(c => cls.add(c)); },
    get isConnected() { let p = el; while (p.parentNode) p = p.parentNode; return p.tagName === 'ROOT'; },
    get children() { return el.childNodes.filter(c => c.nodeType === 1); },
    get firstChild() { return el.childNodes[0] || null; },
    get firstElementChild() { return el.children[0] || null; },
    get nextSibling() { const i = el.parentNode ? el.parentNode.childNodes.indexOf(el) : -1; return i >= 0 ? el.parentNode.childNodes[i + 1] || null : null; },
    get attributes() { return Array.from(attrs.entries(), ([name, value]) => ({ name, value: String(value) })); },
    classList: {
      contains: c => cls.has(c),
      add: (...cs) => cs.forEach(c => cls.add(c)),
      remove: (...cs) => cs.forEach(c => cls.delete(c)),
      toggle: (c, force) => { const on = force === undefined ? !cls.has(c) : !!force; if (on) cls.add(c); else cls.delete(c); return on; },
    },
    hasAttribute: k => attrs.has(k),
    getAttribute: k => attrs.has(k) ? String(attrs.get(k)) : null,
    setAttribute(k, v) { attrs.set(k, String(v)); },
    removeAttribute(k) { attrs.delete(k); },
    appendChild(ch) { if (ch.parentNode) ch.parentNode.removeChild(ch); ch.parentNode = el; el.childNodes.push(ch); return ch; },
    insertBefore(ch, ref) {
      if (ch.parentNode) ch.parentNode.removeChild(ch);
      ch.parentNode = el;
      const i = ref ? el.childNodes.indexOf(ref) : -1;
      if (i < 0) el.childNodes.push(ch); else el.childNodes.splice(i, 0, ch);
      return ch;
    },
    removeChild(ch) { const i = el.childNodes.indexOf(ch); if (i >= 0) el.childNodes.splice(i, 1); ch.parentNode = null; return ch; },
    remove() { if (el.parentNode) el.parentNode.removeChild(el); },
    contains(o) { for (let p = o; p; p = p.parentNode) if (p === el) return true; return false; },
    addEventListener(t, fn) { if (!listeners.has(t)) listeners.set(t, []); listeners.get(t).push(fn); },
    removeEventListener(t, fn) { const l = listeners.get(t), i = l ? l.indexOf(fn) : -1; if (i >= 0) l.splice(i, 1); },
    scrollTo(o) { if (o && typeof o.top === 'number') el.scrollTop = o.top; },
    getBoundingClientRect() {
      const y = parseFloat(el.style.top) || 0, h = el.offsetHeight || el.clientHeight || 0;
      const st = el.isCard ? el.parentNode.parentNode.scrollTop : 0;
      return { top: y - st, bottom: y + h - st, left: 0, right: 800, width: h ? 800 : 0, height: h };
    },
    matches(sel) {
      return sel.split(',').some(part => {
        part = part.trim();
        if (part.includes('section.topic[data-topic]') || part === 'section.topic') return el.tagName === 'SECTION' && cls.has('topic') && attrs.has('data-topic');
        if (part.startsWith('button.closed-more')) return false;
        if (/[\s>+~:]/.test(part)) return false;
        const m = part.match(/^([a-z0-9]*)((?:[.#][\w-]+|\[[\w-]+(?:="[^"]*")?\])*)$/i);
        if (!m || (m[1] && el.tagName !== m[1].toUpperCase())) return false;
        return (m[2].match(/[.#][\w-]+|\[[\w-]+(?:="[^"]*")?\]/g) || []).every(t => {
          if (t[0] === '.') return cls.has(t.slice(1));
          if (t[0] === '#') return attrs.get('id') === t.slice(1);
          const eq = t.indexOf('=');
          return eq > 0 ? attrs.get(t.slice(1, eq)) === t.slice(eq + 2, -2) : attrs.has(t.slice(1, -1));
        });
      });
    },
    closest(sel) { for (let p = el; p && p.nodeType === 1; p = p.parentNode) if (p.matches(sel)) return p; return null; },
    querySelector(sel) { return el.querySelectorAll(sel)[0] || null; },
    querySelectorAll(sel) {
      const out = [];
      (function walk(n) {
        for (const c of n.children) {
          if (sel.startsWith('#') ? c.id === sel.slice(1) : sel === '[data-max]' ? c.hasAttribute('data-max') : c.matches(sel)) out.push(c);
          walk(c);
        }
      })(el);
      return out;
    },
  };
  return el;
}

// Every world runs on this clock: the scheduler's 8ms read budget and the scroll
// echo windows see only time a test adds. now moves by step on each read.
function fakeClock(step = 0) {
  const clock = { now: 0, step, reads: 0 };
  clock.Date = { now() { clock.reads++; return clock.now += clock.step; } };
  return clock;
}

function world(count, viewH = 800, clock = fakeClock()) {
  const root = makeEl('root'), html = makeEl('html'), body = makeEl('body');
  const bcol = makeEl('div', { attrs: { id: 'bcol' }, overflowY: 'auto', clientHeight: viewH });
  const board = makeEl('div', { attrs: { id: 'r-board' } });
  const nodes = Array.from({ length: count }, (_, i) => {
    const n = makeEl('section', { cls: ['topic'], attrs: { id: 'topic-t' + i, 'data-topic': 't' + i }, offsetHeight: 300 + (i % 3) * 80 });
    n.isCard = true;
    board.appendChild(n);
    return n;
  });
  bcol.appendChild(board); body.appendChild(bcol); html.appendChild(body); root.appendChild(html);
  // The browser clamps scrollTop whenever the board stage shrinks under it.
  let stageH = '';
  Object.defineProperty(board.style, 'minHeight', {
    get: () => stageH,
    set: v => { stageH = v; board.stageH = parseFloat(v) || 0; bcol.scrollHeight = board.stageH; if (board.stageH > 0 && bcol.scrollTop > Math.max(0, board.stageH - viewH)) bcol.scrollTop = Math.max(0, board.stageH - viewH); },
  });
  let nextTimer = 1;
  const timers = new Map(), rafs = [], microtasks = [], ros = [];
  class FakeRO { constructor(cb) { this.cb = cb; this.observed = new Set(); ros.push(this); } observe(n) { this.observed.add(n); } unobserve(n) { this.observed.delete(n); } disconnect() { this.observed.clear(); } }
  const ctx = {
    window: null, location: { pathname: '/s/x/', search: '' },
    doc: { activeElement: null, elementsFromPoint: () => [], documentElement: html, body, createElement: tag => makeEl(tag), querySelector: () => null, querySelectorAll: () => [], addEventListener() {}, dispatchEvent() {} },
    $: id => (id === 'bcol' ? bcol : id === 'r-board' ? board : null),
    region: name => (name === 'board' ? board : null),
    topicKey: n => (n && n.getAttribute ? n.getAttribute('data-topic') : null),
    reducedMotion: () => true, boardPending: {}, boardGuards: () => [], boardFlushViewed() {}, boardSnap: null, dialScrubbing: false,
    ResizeObserver: FakeRO, MutationObserver: null,
    sessionStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    setTimeout(fn, ms) { const id = nextTimer++; timers.set(id, { fn, ms }); return id; },
    clearTimeout(id) { timers.delete(id); },
    queueMicrotask(fn) { microtasks.push(fn); },
    requestAnimationFrame(fn) { rafs.push(fn); return fn; },
    cancelAnimationFrame(fn) { const i = rafs.indexOf(fn); if (i >= 0) rafs.splice(i, 1); },
    getComputedStyle: n => ({ overflowY: n.overflowY || 'visible', paddingTop: '0px' }),
    unmountFrames() {}, mountFrames() {}, mountFramesPaced() {}, readAnswers: () => ({}), writeAnswers() {}, frameHeights: () => ({}),
    setFrameHeights() {}, restoreOpen() {}, watchBoard() {}, bandBoard() {}, fmtTimes() {}, sweepOutImgs() {}, indexFrames() {},
    mermaid() {}, applySent() {}, wbBindBoard() {}, bindCapsuleNotes() {},
    WsCards: { toolbar: () => null, isDocked: () => false, decorate() {} },
    wbHistory: { capture: () => [], init() {}, restore() {} },
    Date: clock.Date, Math, Set, Map, Array, Object, String, Number, Infinity, isNaN, parseFloat,
  };
  ctx.window = ctx;
  ctx.innerHeight = viewH;
  vm.createContext(ctx);
  vm.runInContext(anchorSrc, ctx);
  ctx.anchorInit();
  const fire = (type, e) => (bcol.listeners.get(type) || []).slice().forEach(fn => fn(Object.assign({ type, target: bcol }, e)));
  const fireMs = ms => Array.from(timers.entries()).filter(([, t]) => t.ms === ms).forEach(([id, t]) => { timers.delete(id); t.fn(); });
  const fireCardResize = (node, h) => {
    node.offsetHeight = h;
    const ro = ros.find(r => r.observed.has(node));
    assert.ok(ro, 'card observed by cardRO');
    ro.cb([{ target: node, borderBoxSize: [{ blockSize: h }] }]);
  };
  return { ctx, clock, bcol, board, nodes, timers, rafs, ros, fire, fireMs, fireCardResize, flushMicrotasks() { while (microtasks.length) microtasks.shift()(); }, flushRaf() { while (microtasks.length) microtasks.shift()(); while (rafs.length) rafs.shift()(); } };
}

// Free-canvas world landed on card i, scroller parked.
function landed(count, i) {
  const w = world(count);
  w.ctx.WsBoardAnchor.select(w.nodes[i], { smooth: false });
  return w;
}

test('A: revealPanes restores the board only on a hidden->shown transition, never on a plain resize', () => {
  assert.match(dashboardSrc, /if \(el && el\.wbScrollOwner && window\.WsBoardAnchor\) \{ if \(shown && !was && !phased\) window\.WsBoardAnchor\.restore\(\); \}/);
  assert.doesNotMatch(dashboardSrc, /if \(shown && el\.wbScrollOwner && window\.WsBoardAnchor\)/);
});

test('A: restore() keeps the reader offset inside the card, with no pin, recenter or scrollTop write', () => {
  const w = landed(20, 10);
  const { ctx, bcol, nodes } = w;
  const y = ctx.WsBoardAnchor.windowInfo().posOf(nodes[10]);
  bcol.scrollTop = y + 90; // reading 90px into the card, not at the landing line
  bcol.scrollWrites.length = 0;
  ctx.WsBoardAnchor.restore();
  assert.equal(bcol.scrollTop, y + 90);
  assert.deepEqual(bcol.scrollWrites, [], 'no programmatic scrollTop write');
  assert.equal(w.timers.size, 0, 'no pin timer');
});

test('A: restore() after a hide reset returns to the last known offset', () => {
  const w = landed(20, 10);
  const { ctx, bcol, nodes } = w;
  const y = ctx.WsBoardAnchor.windowInfo().posOf(nodes[10]);
  bcol.scrollTop = y + 40;
  w.fire('scroll'); w.flushRaf();
  bcol.scrollTop = 0; // display:none reset
  ctx.WsBoardAnchor.restore();
  assert.equal(bcol.scrollTop, y + 40);
});

test('B: a gesture stays GESTURING across a >150ms scroll burst and settles once the quiet period elapses', () => {
  const w = landed(8, 3);
  const { ctx } = w;
  const gesturing = () => ctx.BoardScroll.state() === 'GESTURING';
  w.fire('wheel', { deltaY: 40, deltaX: 0 });
  assert.equal(gesturing(), true);
  w.fire('scroll'); w.flushRaf();
  w.fireMs(150); // momentum pause: looks idle
  w.fire('scroll'); w.flushRaf();
  w.fireMs(150);
  assert.equal(gesturing(), true, 'a momentum pause does not end the gesture');
  w.fireMs(280); // quiet period elapsed
  assert.equal(ctx.BoardScroll.state(), 'READING');
});

test('B: scrollend settles the gesture immediately; dispose removes listeners and drops queued work', () => {
  const w = landed(8, 3);
  const { ctx, bcol } = w;
  const gesturing = () => ctx.BoardScroll.state() === 'GESTURING';
  w.fire('wheel', { deltaY: 40, deltaX: 0 });
  w.fire('scroll'); w.flushRaf();
  assert.equal(gesturing(), true);
  w.fire('scrollend'); w.flushRaf();
  assert.equal(ctx.BoardScroll.state(), 'READING', 'settled by scrollend');
  const wheels = bcol.listeners.get('wheel').length;
  w.fire('touchstart');
  assert.equal(gesturing(), true);
  ctx.WsBoardAnchor.disposeGesture();
  assert.equal(gesturing(), false);
  assert.equal(bcol.listeners.get('wheel').length, wheels - 1);
  assert.equal(Array.from(w.timers.values()).some(t => t.ms === 280), false, 'quiet timer cleared');
});

test('B: above-anchor resize compensation lands after the RO delivery, before paint, even during a live gesture (never suppressed)', () => {
  const w = landed(10, 4);
  const { ctx, bcol, nodes } = w;
  w.fire('wheel', { deltaY: 40, deltaX: 0 });
  bcol.scrollWrites.length = 0;
  const before = bcol.scrollTop;
  w.fireCardResize(nodes[2], nodes[2].offsetHeight + 60);
  assert.equal(bcol.scrollTop, before, 'observer callback leaves scrollTop unchanged');
  assert.equal(bcol.scrollWrites.length, 0, 'no scroll write inside observer');
  w.flushMicrotasks();
  assert.equal(bcol.scrollTop, before + 60, 'prefix compensation applied before paint during a live gesture');
  assert.equal(bcol.scrollWrites.length, 1, 'one scrollTop write');
  w.flushRaf();
  assert.equal(bcol.scrollTop, before + 60);
});

test('C: prefix-sum stage height matches exact model height (no 100k runway) and tail jump lands inside extent', () => {
  const w = landed(20, 10);
  const { ctx, bcol, board, nodes } = w;
  const m = ctx.BoardViewport.model();
  assert.equal(parseFloat(board.style.minHeight), Math.ceil(m.boardHeight()), 'stage height is exact prefix sum');
  assert.ok(m.boardHeight() < 20000, 'no 50k/100k artificial runway');
  ctx.WsBoardAnchor.select(nodes[19], { smooth: false });
  assert.ok(bcol.scrollTop <= m.maxScroll() + 1, 'landed inside model extent');
  assert.ok(ctx.WsBoardAnchor.windowInfo().posOf(nodes[19]) >= bcol.scrollTop, 'target card visible');
});

test('D: an RO delivery compensates only cards above the center anchor, before paint', () => {
  const w = landed(10, 4);
  const { ctx, bcol, nodes } = w;
  bcol.scrollWrites.length = 0;
  const before = bcol.scrollTop;
  w.fireCardResize(nodes[1], nodes[1].offsetHeight + 100);
  w.fireCardResize(nodes[6], nodes[6].offsetHeight + 150);
  assert.equal(bcol.scrollWrites.length, 0, 'observer deliveries do not write scrollTop');
  w.flushMicrotasks();
  assert.equal(bcol.scrollWrites.length, 1, 'one write: the above-anchor growth; the growth below writes nothing');
  w.flushRaf();
  assert.equal(bcol.scrollTop, before + 100, 'only above-anchor growth compensated');
  bcol.scrollWrites.length = 0;
  w.flushRaf();
  assert.deepEqual(bcol.scrollWrites, [], 'subsequent rAF is a no-op');
});

test('A: the shipped revealPanes restores #bcol only on hide->show, never on a resize while shown', () => {
  const m = dashboardSrc.match(/  function revealPanes\(\) \{[\s\S]*?\n  \}\n  function setLayout/);
  assert.ok(m, 'revealPanes source found');
  const w = landed(20, 10);
  const { ctx, bcol, nodes } = w;
  bcol.wbScrollOwner = true;
  let shown = true, restores = 0;
  const real = ctx.WsBoardAnchor.restore;
  const anchor = { restore() { restores++; return real(); } };
  const els = { bcol, 'r-tree': { id: 'r-tree' }, convo: { id: 'convo' } };
  const run = new Function('$', 'visible', 'PANES', 'paneVisible', 'paneScroll', 'convo', 'ConvoScroll', 'window', 'syncFilePreview',
    'pinConvo', 'nearTop', 'tabDot', 'tabShown', 'PANE', 'ctabDot', 'fpane', 'filesSeen', 'filesTab', 'grid', 'doc', 'cvOff',
    'var swapBoot = false, bootingPanes = false;\n' + m[0].replace(/\n  function setLayout$/, '') + '\nreturn revealPanes;');
  const visible = el => el === bcol ? shown : false;
  const revealPanes = run(id => els[id], visible, ['bcol', 'r-tree', 'convo'], {}, {}, els.convo, { revealed() {} }, { WsBoardAnchor: anchor, WsTerm: null },
    () => {}, () => {}, () => {}, () => null, () => false, {}, () => null, null, false, null, null, { body: {} }, () => false);
  const y = ctx.WsBoardAnchor.windowInfo().posOf(nodes[10]);
  bcol.scrollTop = y + 90;
  w.fire('scroll'); w.flushRaf(); // the reader's own scroll is tracked
  bcol.scrollWrites.length = 0;
  revealPanes(); // first pass records the pane as shown (unseen -> shown counts as a reveal)
  restores = 0; bcol.scrollWrites.length = 0;
  revealPanes(); revealPanes(); // resizes while shown
  assert.equal(restores, 0, 'resize never restores');
  assert.deepEqual(bcol.scrollWrites, [], 'resize never writes scrollTop');
  assert.equal(bcol.scrollTop, y + 90);
  shown = false; revealPanes();
  bcol.scrollTop = 0; // display:none resets the scroller
  bcol.scrollWrites.length = 0;
  revealPanes(); // still hidden
  assert.equal(restores, 0);
  shown = true; revealPanes();
  assert.equal(restores, 1, 'hide->show restores once');
  assert.equal(bcol.scrollTop, y + 90, 'the reading offset is back');
});

module.exports = { world, landed, makeEl, fakeClock };
