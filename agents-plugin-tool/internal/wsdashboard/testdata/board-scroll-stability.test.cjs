// Offline contracts for main-window whiteboard scroll stability (causes A-D): the
// shipped virtual/gesture/free-canvas/scroll/anchor sources run whole in node:vm over
// a minimal fake DOM with manual timers and rAF.
const { test: nodeTest } = require('node:test');
const test = require.main === module ? nodeTest : () => {};
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

const anchorSrc = [
  'dashboard-board-geometry.js', 'dashboard-board-dom.js', 'dashboard-board-viewport.js', 'dashboard-board-virtual.js',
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
    value: '', textContent: '', clientTop: 0, clientHeight: opts.clientHeight || 0, scrollHeight: 0,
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
    contains(o) { for (let p = o; p; p = p.parentNode) if (p === el) return true; return false; },
    addEventListener(t, fn) { if (!listeners.has(t)) listeners.set(t, []); listeners.get(t).push(fn); },
    removeEventListener(t, fn) { const l = listeners.get(t), i = l ? l.indexOf(fn) : -1; if (i >= 0) l.splice(i, 1); },
    scrollTo(o) { if (o && typeof o.top === 'number') el.scrollTop = o.top; },
    getBoundingClientRect() {
      const y = parseFloat(el.style.top) || 0, h = el.offsetHeight || el.clientHeight || 0;
      return { top: y - (el.isCard ? el.parentNode.parentNode.scrollTop : 0), bottom: y + h, left: 0, right: 800, width: h ? 800 : 0, height: h };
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

function world(count, viewH = 800) {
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
  let minH = '';
  Object.defineProperty(board.style, 'minHeight', {
    get: () => minH,
    set: v => { minH = v; board.runway = parseFloat(v); if (bcol.scrollTop > Math.max(0, board.runway - viewH)) bcol.scrollTop = Math.max(0, board.runway - viewH); },
  });
  let nextTimer = 1;
  const timers = new Map(), rafs = [];
  class FakeRO { constructor(cb) { this.cb = cb; this.observed = new Set(); } observe(n) { this.observed.add(n); } unobserve(n) { this.observed.delete(n); } disconnect() {} }
  const ctx = {
    window: null, location: { pathname: '/s/x/', search: '' },
    doc: { activeElement: null, documentElement: html, body, querySelector: () => null, querySelectorAll: () => [], addEventListener() {} },
    $: id => (id === 'bcol' ? bcol : id === 'r-board' ? board : null),
    region: name => (name === 'board' ? board : null),
    topicKey: n => (n && n.getAttribute ? n.getAttribute('data-topic') : null),
    reducedMotion: () => true, boardPending: {}, boardGuards: () => [], boardFlushViewed() {}, boardSnap: null, dialScrubbing: false,
    ResizeObserver: FakeRO, MutationObserver: null,
    sessionStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    setTimeout(fn, ms) { const id = nextTimer++; timers.set(id, { fn, ms }); return id; },
    clearTimeout(id) { timers.delete(id); },
    requestAnimationFrame(fn) { rafs.push(fn); return rafs.length; }, cancelAnimationFrame() {},
    getComputedStyle: n => ({ overflowY: n.overflowY || 'visible', paddingTop: '0px' }),
    unmountFrames() {}, mountFrames() {}, mountFramesPaced() {}, readAnswers: () => ({}), writeAnswers() {}, frameHeights: () => ({}),
    setFrameHeights() {}, restoreOpen() {}, watchBoard() {}, bandBoard() {}, fmtTimes() {}, sweepOutImgs() {}, indexFrames() {},
    mermaid() {}, applySent() {}, wbBindBoard() {}, bindCapsuleNotes() {},
    WsCards: { toolbar: () => null, isDocked: () => false, decorate() {} },
    wbHistory: { capture: () => [], init() {}, restore() {} },
    Date, Math, Set, Map, Array, Object, String, Number, Infinity, isNaN, parseFloat,
  };
  ctx.window = ctx;
  ctx.innerHeight = viewH;
  vm.createContext(ctx);
  vm.runInContext(anchorSrc, ctx);
  ctx.anchorInit();
  const fire = (type, e) => (bcol.listeners.get(type) || []).slice().forEach(fn => fn(Object.assign({ type, target: bcol }, e)));
  const fireMs = ms => Array.from(timers.entries()).filter(([, t]) => t.ms === ms).forEach(([id, t]) => { timers.delete(id); t.fn(); });
  return { ctx, bcol, board, nodes, timers, rafs, fire, fireMs, flushRaf() { while (rafs.length) rafs.shift()(); } };
}

// Free-canvas world landed on card i, scroller parked, no pin.
function landed(count, i) {
  const w = world(count);
  w.ctx.WsBoardAnchor.select(w.nodes[i], { smooth: false });
  w.ctx.freeReleasePin();
  return w;
}

test('A: revealPanes restores the board only on a hidden->shown transition, never on a plain resize', () => {
  assert.match(dashboardSrc, /if \(el && el\.wbScrollOwner && window\.WsBoardAnchor\) \{ if \(shown && !was && !phased\) window\.WsBoardAnchor\.restore\(\); \}/);
  assert.doesNotMatch(dashboardSrc, /if \(shown && el\.wbScrollOwner && window\.WsBoardAnchor\)/);
});

test('A: restore() keeps the reader offset inside the card, with no pin, recenter or scrollTop write', () => {
  const w = landed(20, 10);
  const { ctx, bcol, nodes } = w;
  const y = ctx.freePos.get(nodes[10]);
  bcol.scrollTop = y + 90; // reading 90px into the card, not at the landing line
  bcol.scrollWrites.length = 0;
  ctx.WsBoardAnchor.restore();
  assert.equal(bcol.scrollTop, y + 90);
  assert.deepEqual(bcol.scrollWrites, [], 'no programmatic scrollTop write');
  assert.equal(ctx.WsBoardAnchor.pinning(), false);
  assert.equal(w.timers.size, 0, 'no pin timer');
});

test('A: restore() after a hide reset returns to the last known offset', () => {
  const w = landed(20, 10);
  const { ctx, bcol, nodes } = w;
  const y = ctx.freePos.get(nodes[10]);
  ctx.freeLastScrollTop = y + 40;
  bcol.scrollTop = 0; // display:none reset
  ctx.WsBoardAnchor.restore();
  assert.equal(bcol.scrollTop, y + 40);
  assert.equal(ctx.WsBoardAnchor.pinning(), false);
});

// Top-boundary drift: window starts at card 0 and its y0 sits off the top pad.
function driftedTop(delta) {
  const w = landed(8, 3);
  const { ctx, nodes, bcol, board } = w;
  assert.equal(ctx.freeWinStart, 0);
  const pad = ctx.freeTopPad(board);
  const off = pad + delta - ctx.freePos.get(nodes[0]);
  for (let i = 0; i <= ctx.freeWinEnd; i++) ctx.freePos.set(nodes[i], ctx.freePos.get(nodes[i]) + off);
  bcol.scrollWrites.length = 0;
  return w;
}

test('B: idle recenter waits across a >150ms scroll burst and flushes once when the gesture settles', () => {
  const w = driftedTop(-50);
  const { ctx, bcol } = w;
  const before = bcol.scrollTop;
  w.fire('wheel', { deltaY: 40, deltaX: 0 });
  w.fire('scroll');
  assert.equal(ctx.boardGestureActive(), true);
  w.fireMs(150); // momentum pause: looks idle
  w.fire('scroll');
  w.fireMs(150);
  assert.equal(bcol.scrollTop, before);
  assert.deepEqual(bcol.scrollWrites, [], 'no scrollTop write mid-gesture');
  w.fireMs(280); // quiet period elapsed
  assert.equal(ctx.boardGestureActive(), false);
  assert.ok(bcol.scrollWrites.length >= 1, 'deferred rebase flushed on settle');
  assert.equal(bcol.scrollTop, before + 50, 'rebase shift applied once');
});

test('B: scrollend settles the gesture immediately; dispose removes listeners and drops queued work', () => {
  const w = driftedTop(-50);
  const { ctx, bcol } = w;
  w.fire('wheel', { deltaY: 40, deltaX: 0 });
  w.fire('scroll');
  w.fireMs(150);
  assert.deepEqual(bcol.scrollWrites, []);
  w.fire('scrollend'); w.flushRaf();
  assert.equal(ctx.boardGestureActive(), false);
  assert.ok(bcol.scrollWrites.length >= 1, 'flushed by scrollend');
  const wheels = bcol.listeners.get('wheel').length;
  w.fire('touchstart');
  assert.equal(ctx.boardGestureActive(), true);
  ctx.WsBoardAnchor.disposeGesture();
  assert.equal(ctx.boardGestureActive(), false);
  assert.equal(bcol.listeners.get('wheel').length, wheels - 1);
  assert.equal(Array.from(w.timers.values()).some(t => t.ms === 280), false, 'quiet timer cleared');
});

test('B: a positive top-rebase shift from a card resize is deferred while a gesture is live, then applied', () => {
  const w = driftedTop(-30);
  const { ctx, bcol, nodes, board } = w;
  const entry = { target: nodes[5], borderBoxSize: [{ blockSize: nodes[5].offsetHeight + 60 }] };
  w.fire('wheel', { deltaY: 40, deltaX: 0 });
  const before = bcol.scrollTop;
  ctx.freeOnCardResize([entry]);
  assert.deepEqual(bcol.scrollWrites, [], 'gesture owns scrollTop');
  assert.equal(ctx.freeTopRebasePending, true);
  w.fire('scrollend'); w.flushRaf();
  w.fireMs(150); // the idle pass the deferral scheduled
  assert.ok(Math.abs(ctx.freePos.get(nodes[0]) - ctx.freeTopPad(board)) < 1, 'rebase completed after settle');
  assert.equal(bcol.scrollTop, before + 30);
});

test('B: without a live gesture the same positive rebase shifts scrollTop immediately', () => {
  const w = driftedTop(-30);
  const { ctx, bcol, nodes } = w;
  const before = bcol.scrollTop;
  ctx.freeOnCardResize([{ target: nodes[5], borderBoxSize: [{ blockSize: nodes[5].offsetHeight + 60 }] }]);
  assert.equal(bcol.scrollTop, before + 30);
});

test('B: a scroll-tick layout defers a top rebase while a gesture is live, and applies it otherwise', () => {
  const tick = w => {
    const list = w.ctx.anchorCards(), a = w.ctx.freeAnchorIdx;
    w.ctx.freeLayout({ anchorIdx: a, anchorY: w.ctx.freePos.get(list[a]), list, scrollTick: true, scrollTop: w.bcol.scrollTop });
  };
  const live = driftedTop(-30);
  live.fire('wheel', { deltaY: 40, deltaX: 0 });
  tick(live);
  assert.deepEqual(live.bcol.scrollWrites, []);
  assert.equal(live.ctx.freeTopRebasePending, true);
  const calm = driftedTop(-30), before = calm.bcol.scrollTop;
  tick(calm);
  assert.equal(calm.bcol.scrollTop, before + 30);
});

test('C: a jump reads scrollTop before the runway shrinks, and shrinks only after landing', () => {
  const w = landed(20, 10);
  const { ctx, bcol, board, nodes } = w;
  bcol.scrollTop = ctx.freePos.get(nodes[10]); // deep in the old runway
  const from = bcol.scrollTop, runwayBefore = board.runway;
  const seen = [], orig = ctx.freeLand;
  ctx.freeLand = function (col) { seen.push({ top: col.scrollTop, minH: board.style.minHeight }); return orig.apply(this, arguments); };
  ctx.WsBoardAnchor.select(nodes[19], { smooth: false });
  assert.equal(seen.length, 1);
  assert.equal(seen[0].top, from, 'freeLand sees the unclamped scrollTop');
  assert.ok(runwayBefore > board.runway, 'runway shrank after landing');
  assert.ok(bcol.scrollTop <= board.runway, 'landed inside the new runway');
  assert.equal(ctx.freeStagePending, false);
});

test('D: pinned top-boundary rebase compensates scrollTop inside the ResizeObserver callback', () => {
  const w = world(8);
  const { ctx, bcol, nodes } = w;
  ctx.WsBoardAnchor.select(nodes[2], { smooth: false });
  assert.equal(ctx.WsBoardAnchor.pinning(), true);
  assert.equal(ctx.freeWinStart, 0);
  const before = bcol.scrollTop;
  ctx.freeOnCardResize([{ target: nodes[0], borderBoxSize: [{ blockSize: nodes[0].offsetHeight + 100 }] }]);
  assert.equal(bcol.scrollTop, before + 100, 'no frame between the shift and its compensation');
  assert.equal(ctx.WsBoardAnchor.pinning(), true);
  w.flushRaf();
  assert.equal(bcol.scrollTop, before + 100, 'rAF settle pass is a no-op');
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
    'pinConvo', 'nearTop', 'tabDot', 'tabShown', 'PANE', 'ctabDot', 'fpane', 'filesSeen', 'filesTab', 'grid', 'doc',
    'var swapBoot = false, bootingPanes = false;\n' + m[0].replace(/\n  function setLayout$/, '') + '\nreturn revealPanes;');
  const visible = el => el === bcol ? shown : false;
  const revealPanes = run(id => els[id], visible, ['bcol', 'r-tree', 'convo'], {}, {}, els.convo, { revealed() {} }, { WsBoardAnchor: anchor, WsTerm: null },
    () => {}, () => {}, () => {}, () => null, () => false, {}, () => null, null, false, null, null, { body: {} });
  const y = ctx.freePos.get(nodes[10]);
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
  assert.equal(ctx.WsBoardAnchor.pinning(), false);
});

module.exports = { world, landed, driftedTop, makeEl };
