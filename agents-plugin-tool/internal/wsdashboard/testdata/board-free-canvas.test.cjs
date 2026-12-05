// Offline unit tests for the Designated-Y free-canvas virtual scroll engine
// and its cross-module integrations (stream-view.js, rail.js, pill.js,
// overview.js, cards.js, dashboard-conversation.js).
const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

const anchorSrc = [
  'dashboard-board-virtual.js',
  'dashboard-board-gesture.js',
  'dashboard-board-free-canvas.js',
  'dashboard-board-scroll.js',
  'dashboard-board-anchor.js',
].map(f => readAssetSource('wsdashboard', f)).join('');
const boardCssSrc = readAssetSource('wsdashboard', 'dashboard-board.css');
const selectionsSrc = readAssetSource('wsdashboard', 'dashboard-composer-selections.js');
const overviewSrc = readAssetSource('wsdashboard', 'overview.js');
const convSrc = readAssetSource('wsdashboard', 'dashboard-conv-navigation.js');
const cardsSrc = readAssetSource('wsdashboard', 'cards.js');
const layoutPhaseSrc = readAssetSource('wsdashboard', 'dashboard-layout-phase.js');
const streamViewSrc = readAssetSource('wswhiteboard', 'stream-view.js');
const railSrc = readAssetSource('wswhiteboard', 'rail.js');
const pillSrc = readAssetSource('wswhiteboard', 'pill.js');

function makeEl(tag, opts = {}) {
  const attrs = new Map(Object.entries(opts.attrs || {}));
  const props = new Map();
  const cls = new Set(opts.cls || []);
  const listeners = new Map();
  const el = {
    nodeType: 1,
    tagName: tag.toUpperCase(),
    childNodes: [],
    parentNode: null,
    hidden: !!opts.hidden,
    inert: false,
    open: !!opts.open,
    value: opts.value || '',
    textContent: opts.text || '',
    _innerHTML: '',
    get innerHTML() { return el._innerHTML; },
    set innerHTML(html) {
      el._innerHTML = String(html || '');
      while (el.childNodes.length) el.removeChild(el.childNodes[0]);
      const re = /<([a-z0-9]+)(?:\s+class="([^"]*)")?[^>]*>([^<]*)<\/\1>/gi;
      let m;
      while ((m = re.exec(el._innerHTML))) {
        el.appendChild(makeEl(m[1], {
          cls: m[2] ? m[2].split(/\s+/).filter(Boolean) : [],
          text: m[3] || '',
        }));
      }
    },
    scrollTop: opts.scrollTop || 0,
    scrollLeft: 0,
    clientTop: 0,
    clientHeight: opts.clientHeight || 0,
    scrollHeight: opts.scrollHeight || 0,
    offsetHeight: opts.offsetHeight || 0,
    offsetTop: opts.offsetTop || 0,
    overflowY: opts.overflowY || 'visible',
    listeners,
    style: {
      top: '',
      minHeight: '',
      cssText: '',
      setProperty(k, v) { props.set(k, String(v)); },
      removeProperty(k) { props.delete(k); },
      getPropertyValue(k) { return props.get(k) || ''; },
    },
    get id() { return attrs.get('id') || ''; },
    set id(v) { attrs.set('id', String(v)); },
    get parentElement() { return el.parentNode; },
    get className() { return Array.from(cls).join(' '); },
    set className(v) {
      cls.clear();
      String(v || '').split(/\s+/).filter(Boolean).forEach(c => cls.add(c));
    },
    get isConnected() {
      let p = el;
      while (p.parentNode) p = p.parentNode;
      return p.tagName === 'ROOT' || p.tagName === 'HTML';
    },
    get children() { return el.childNodes.filter(c => c.nodeType === 1); },
    get firstChild() { return el.childNodes[0] || null; },
    get firstElementChild() { return el.children[0] || null; },
    get nextSibling() {
      if (!el.parentNode) return null;
      const i = el.parentNode.childNodes.indexOf(el);
      return i >= 0 ? el.parentNode.childNodes[i + 1] || null : null;
    },
    get attributes() {
      const out = [];
      for (const [name, value] of attrs.entries()) out.push({ name, value: String(value) });
      return out;
    },
    classList: {
      contains: c => cls.has(c),
      add: (...cs) => cs.forEach(c => cls.add(c)),
      remove: (...cs) => cs.forEach(c => cls.delete(c)),
      toggle: (c, force) => {
        const on = force === undefined ? !cls.has(c) : !!force;
        if (on) cls.add(c); else cls.delete(c);
        return on;
      },
    },
    hasAttribute: k => attrs.has(k),
    getAttribute: k => attrs.has(k) ? String(attrs.get(k)) : null,
    setAttribute(k, v) {
      attrs.set(k, String(v));
      if (k === 'class') el.className = String(v);
      if (k === 'inert') el.inert = true;
    },
    removeAttribute(k) {
      attrs.delete(k);
      if (k === 'inert') el.inert = false;
    },
    appendChild(ch) {
      if (ch.parentNode) ch.parentNode.removeChild(ch);
      ch.parentNode = el;
      el.childNodes.push(ch);
      return ch;
    },
    insertBefore(ch, ref) {
      if (ch.parentNode) ch.parentNode.removeChild(ch);
      ch.parentNode = el;
      const i = ref ? el.childNodes.indexOf(ref) : -1;
      if (i < 0) el.childNodes.push(ch); else el.childNodes.splice(i, 0, ch);
      return ch;
    },
    removeChild(ch) {
      const i = el.childNodes.indexOf(ch);
      if (i >= 0) el.childNodes.splice(i, 1);
      ch.parentNode = null;
      return ch;
    },
    remove() {
      if (el.parentNode) el.parentNode.removeChild(el);
    },
    replaceChild(next, old) {
      if (next.parentNode) next.parentNode.removeChild(next);
      const i = el.childNodes.indexOf(old);
      if (i >= 0) {
        el.childNodes[i] = next;
        next.parentNode = el;
        old.parentNode = null;
      }
      return old;
    },
    contains(other) {
      for (let p = other; p; p = p.parentNode) if (p === el) return true;
      return false;
    },
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    removeEventListener(type, fn) {
      const list = listeners.get(type);
      if (!list) return;
      const i = list.indexOf(fn);
      if (i >= 0) list.splice(i, 1);
    },
    scrollTo(o) {
      if (o && typeof o.top === 'number') el.scrollTop = o.top;
    },
    getBoundingClientRect() {
      if (opts.rect) return opts.rect(el);
      // Client y: own top or flowed siblings, less ancestor scroll.
      let y = 0;
      for (let n = el, p; n; n = p) {
        p = n.parentNode;
        if (n.style && n.style.top !== '') y += parseFloat(n.style.top) || 0;
        else if (p) for (const s of p.children) { if (s === n) break; if (s.style.top === '' && s.getAttribute('data-wb-offwindow') !== 'hidden') y += s.offsetHeight || 0; }
        if (p) y -= p.scrollTop || 0;
      }
      const h = el.getAttribute('data-wb-offwindow') === 'hidden' ? 0 : (el.offsetHeight || el.clientHeight || 0);
      return { top: y, bottom: y + h, left: 0, right: 800, width: h ? 800 : 0, height: h };
    },
    getClientRects() { const r = el.getBoundingClientRect(); return r.height ? [r] : []; },
    matches(sel) {
      return sel.split(',').some(part => {
        part = part.trim();
        if (!part) return false;
        if (part.includes('section.topic[data-topic]') || part === 'section.topic') {
          return el.tagName === 'SECTION' && cls.has('topic') && attrs.has('data-topic');
        }
        if (part.startsWith('button.closed-more')) {
          if (el.tagName !== 'BUTTON' || !cls.has('closed-more')) return false;
          if (part.includes('[data-closed-next]') && !attrs.has('data-closed-next')) return false;
          if (part.includes(':not([hidden])') && el.hidden) return false;
          if (part.includes(':not([data-state-filtered])') && attrs.has('data-state-filtered')) return false;
          return true;
        }
        if (/[\s>+~:]/.test(part)) return false;
        const m = part.match(/^([a-z0-9]*)((?:[.#][\w-]+|\[[\w-]+(?:="[^"]*")?\])*)$/i);
        if (!m) return false;
        if (m[1] && el.tagName !== m[1].toUpperCase()) return false;
        const tokens = m[2].match(/[.#][\w-]+|\[[\w-]+(?:="[^"]*")?\]/g) || [];
        return tokens.every(t => {
          if (t[0] === '.') return cls.has(t.slice(1));
          if (t[0] === '#') return attrs.get('id') === t.slice(1);
          const eq = t.indexOf('=');
          if (eq > 0) return attrs.get(t.slice(1, eq)) === t.slice(eq + 2, -2);
          return attrs.has(t.slice(1, -1));
        });
      });
    },
    closest(sel) {
      for (let p = el; p && p.nodeType === 1; p = p.parentNode) {
        if (p.matches && p.matches(sel)) return p;
      }
      return null;
    },
    querySelector(sel) {
      if (sel.startsWith(':scope > ')) {
        const rest = sel.slice(9).trim();
        if (!/[\s>+~]/.test(rest)) return el.children.find(c => c.matches(rest)) || null;
        return null;
      }
      return el.querySelectorAll(sel)[0] || null;
    },
    querySelectorAll(sel) {
      const out = [];
      (function walk(node) {
        for (const c of node.children) {
          let hit = false;
          if (sel === '.xterm, .tm-host') hit = c.classList.contains('xterm') || c.classList.contains('tm-host');
          else if (sel === 'details') hit = c.tagName === 'DETAILS';
          else if (sel === '[data-max]') hit = c.hasAttribute('data-max');
          else if (sel === 'iframe.doc-frame') hit = c.tagName === 'IFRAME' && c.classList.contains('doc-frame');
          else if (sel.includes('textarea')) hit = c.tagName === 'TEXTAREA' || c.tagName === 'INPUT';
          else if (sel.includes('.card.policy')) hit = c.classList.contains('policy') && c.id.startsWith('item-');
          else if (sel.startsWith('#')) hit = c.id === sel.slice(1);
          else hit = c.matches(sel);
          if (hit) out.push(c);
          walk(c);
        }
      })(el);
      return out;
    },
  };
  return el;
}

function makeTopic(name, opts = {}) {
  const sec = makeEl('section', {
    cls: ['topic'],
    attrs: { id: 'topic-' + name, 'data-topic': name, 'data-th': opts.rev || 'v1' },
    offsetHeight: opts.height || 300,
  });
  const head = makeEl('div', { cls: ['tophead'], offsetHeight: 36 });
  const body = makeEl('div', { cls: ['tdoc'] });
  const stream = makeEl('div', { cls: ['topic-stream'] });
  sec.appendChild(head);
  sec.appendChild(body);
  sec.appendChild(stream);
  if (opts.withTerm) sec.appendChild(makeEl('div', { cls: ['xterm'] }));
  if (opts.withDraft) {
    const ta = makeEl('textarea', { cls: ['note'], value: 'unsaved draft' });
    sec.appendChild(ta);
  }
  return sec;
}

function makeBcard(id, opts = {}) {
  const c = makeEl('div', {
    cls: ['bcard'],
    attrs: { 'data-card': id, ...(opts.rail ? { 'data-rail': '' } : {}) },
    offsetHeight: opts.height || 360,
  });
  const inner = makeEl('div', { cls: ['bc-in'] });
  const hd = makeEl('div', { cls: ['bc-hd'], offsetHeight: 32 });
  const body = makeEl('div', { cls: ['bc-body'], offsetHeight: (opts.height || 360) - 32 });
  inner.appendChild(hd);
  inner.appendChild(body);
  c.appendChild(inner);
  return c;
}

function makeFreeCanvasWorld(spec, opts = {}) {
  const root = makeEl('root');
  const html = makeEl('html');
  const body = makeEl('body');
  const bcol = makeEl('div', {
    attrs: { id: 'bcol' },
    overflowY: 'auto',
    clientHeight: opts.viewH || 800,
  });
  const board = makeEl('div', { attrs: { id: 'r-board' } });
  let toolbar = null;
  if (opts.toolbarH) {
    toolbar = makeEl('div', { cls: ['board-toolbar'], offsetHeight: opts.toolbarH });
    board.appendChild(toolbar);
  }
  const nodes = [];
  for (const s of spec) {
    const n = s.card ? makeBcard(s.card, s) : makeTopic(s.topic, s);
    board.appendChild(n);
    nodes.push(n);
  }
  let moreBtn = null;
  if (opts.closedMore) {
    moreBtn = makeEl('button', {
      cls: ['closed-more'],
      attrs: { 'data-closed-next': '20' },
      offsetHeight: opts.closedMoreH || 40,
    });
    board.appendChild(moreBtn);
  }
  bcol.appendChild(board);
  body.appendChild(bcol);
  html.appendChild(body);
  root.appendChild(html);

  // Track ResizeObserver instances created by dashboard-board-anchor.js.
  const ros = [];
  class FakeRO {
    constructor(cb) {
      this.cb = cb;
      this.observed = new Set();
      ros.push(this);
    }
    observe(n) { this.observed.add(n); }
    unobserve(n) { this.observed.delete(n); }
    disconnect() { this.observed.clear(); }
    fire(entries) { this.cb(entries); }
  }

  let nextTimer = 1;
  const timers = new Map();
  const rafs = [];
  const flushes = [];
  const store = new Map(Object.entries(opts.store || {}));

  const ctx = {
    window: null,
    location: { pathname: '/s/free/', search: '' },
    doc: {
      activeElement: null,
      elementsFromPoint: () => [], documentElement: html,
      body,
      createElement: tag => makeEl(tag),
      querySelector: () => null,
      querySelectorAll: () => [],
      addEventListener: () => {},
      dispatchEvent: () => {},
    },
    $: id => (id === 'bcol' ? bcol : id === 'r-board' ? board : null),
    region: name => (name === 'board' ? board : null),
    topicKey: n => (n && n.nodeType === 1 && n.tagName === 'SECTION' && n.classList.contains('topic') ? n.getAttribute('data-topic') : null),
    reducedMotion: () => true,
    boardPending: {},
    boardGuards: () => ctx.anchorVisibleCards().map(c => ctx.topicKey(c)).filter(Boolean),
    boardFlushViewed: force => { flushes.push(!!force); },
    boardSnap: null,
    dialScrubbing: false,
    ResizeObserver: FakeRO,
    MutationObserver: null,
    sessionStorage: {
      getItem: k => (store.has(k) ? store.get(k) : null),
      setItem: (k, v) => store.set(k, String(v)),
      removeItem: k => store.delete(k),
    },
    setTimeout(fn, ms) {
      const id = nextTimer++;
      timers.set(id, { fn, ms });
      return id;
    },
    clearTimeout(id) { timers.delete(id); },
    requestAnimationFrame(fn) { rafs.push(fn); return rafs.length; },
    cancelAnimationFrame() {},
    getComputedStyle: n => ({ overflowY: n.overflowY || 'visible', paddingTop: '0px' }),
    unmountFrames: () => {},
    mountFrames: () => {},
    mountFramesPaced: () => {},
    readAnswers: () => ({}),
    writeAnswers: () => {},
    frameHeights: () => ({}),
    setFrameHeights: () => {},
    restoreOpen: () => {},
    watchBoard: () => {},
    bandBoard: () => {},
    fmtTimes: () => {},
    sweepOutImgs: () => {},
    indexFrames: () => {},
    mermaid: () => {},
    applySent: () => {},
    wbBindBoard: () => {},
    bindCapsuleNotes: () => {},
    WsCards: {
      toolbar: () => toolbar,
      isDocked: () => false,
      decorate: () => {},
    },
    wbHistory: { capture: () => [], init: () => {}, restore: () => {} },
    Date, Math, Set, Map, Array, Object, String, Number, Infinity, isNaN, parseFloat,
  };
  Object.assign(ctx, opts.extra || {});
  ctx.window = ctx;
  ctx.innerHeight = opts.viewH || 800;
  vm.createContext(ctx);
  vm.runInContext(anchorSrc, ctx);
  if (opts.beforeInit) opts.beforeInit(ctx);
  ctx.anchorInit();

  const cardRO = () => ros.find(r => r.observed.size && Array.from(r.observed).some(n => n.classList && (n.classList.contains('topic') || n.classList.contains('bcard')))) || ros[ros.length - 1];
  return {
    ctx, bcol, board, html, nodes, moreBtn, ros, cardRO, timers, rafs, flushes,
    fireIdle() {
      const entries = Array.from(timers.entries());
      timers.clear();
      for (const [, t] of entries) t.fn();
    },
    flushRaf() {
      while (rafs.length) rafs.shift()();
    },
  };
}

test('releasing a composer mention lets the next scroll evict its parked topic', () => {
  const spec = Array.from({ length: 30 }, (_, i) => ({ topic: `t${i}`, height: 450 }));
  const { ctx, nodes, bcol } = makeFreeCanvasWorld(spec);
  vm.runInContext(selectionsSrc.match(/^  function hideMention\(keep\) \{[\s\S]*?^  \}/m)[0], ctx);
  const source = nodes[4];
  const frame = makeEl('iframe', { cls: ['doc-frame'] });
  ctx.WsBoardAnchor.select(source, { smooth: false });
  source.querySelector('.tdoc').appendChild(frame);
  let popupOpen = true;
  Object.assign(ctx, {
    mpend: { frame }, mnote: null, mimgs: null, mbtn: null, cimgs: null, mcomposing: false,
    boardPopup: { isOpen: () => popupOpen, currentTarget: () => ({ kind: 'selection' }), reset: () => { popupOpen = false; } },
  });
  ctx.WsBoardAnchor.select(nodes[16], { smooth: false });
  assert.equal(source.getAttribute('data-wb-offwindow'), 'parked');
  ctx.hideMention();
  assert.equal(popupOpen, false, 'releasing the selection resets its popup');
  bcol.scrollTop += 12;
  ctx.BoardViewport.invalidate(4, true);
  assert.equal(source.getAttribute('data-wb-offwindow'), 'hidden');
  assert.equal(source.contains(frame), false);
});

test('1. Prefix-sum placement and rAF ResizeObserver 0px viewport shift on k < ref vs k >= ref', () => {
  const spec = Array.from({ length: 20 }, (_, i) => ({ topic: `t${i}`, height: 300 + (i % 3) * 80 }));
  const w = makeFreeCanvasWorld(spec, { viewH: 800, toolbarH: 40 });
  const { ctx, nodes, bcol } = w;

  ctx.WsBoardAnchor.select(nodes[10], { smooth: false });
  const info = ctx.WsBoardAnchor.windowInfo();
  assert.equal(info.active, true);
  assert.ok(info.start <= 10 && info.end >= 10);
  for (let i = info.start; i < info.end; i++) {
    assert.equal(info.posOf(nodes[i + 1]) - (info.posOf(nodes[i]) + info.heightOf(nodes[i])), 16);
  }
  const ro = w.cardRO();
  assert.ok(ro, 'free-canvas ResizeObserver created');
  for (let i = 0; i < nodes.length; i++) {
    const inWin = i >= info.start && i <= info.end;
    assert.equal(ro.observed.has(nodes[i]), inWin, `RO observed[${i}] === ${inWin}`);
  }
  const visualBefore = info.posOf(nodes[10]) - bcol.scrollTop;
  const stBefore = bcol.scrollTop;
  nodes[8].offsetHeight += 120;
  ro.fire([{ target: nodes[8], borderBoxSize: [{ blockSize: nodes[8].offsetHeight }], contentRect: { height: nodes[8].offsetHeight } }]);
  assert.equal(bcol.scrollTop, stBefore + 120, 'above-ref growth shifts scrollTop +120 in the RO');
  w.flushRaf();
  const afterUp = ctx.WsBoardAnchor.windowInfo();
  assert.equal(bcol.scrollTop, stBefore + 120, 'the next animation frame adds nothing');
  assert.equal(afterUp.posOf(nodes[10]) - bcol.scrollTop, visualBefore, '0px visual shift on reading card');

  const stAfterUp = bcol.scrollTop;
  nodes[12].offsetHeight += 90;
  ro.fire([{ target: nodes[12], borderBoxSize: [{ blockSize: nodes[12].offsetHeight }], contentRect: { height: nodes[12].offsetHeight } }]);
  w.flushRaf();
  assert.equal(bcol.scrollTop, stAfterUp, 'below-ref growth leaves scrollTop unchanged');
});

test('2. Top boundary (prefix[0] = topPad) and bottom boundary (closed-more, exact prefix minHeight, no 100k runway)', () => {
  const spec = Array.from({ length: 16 }, (_, i) => ({ topic: `t${i}`, height: 420 }));
  const w = makeFreeCanvasWorld(spec, { viewH: 800, toolbarH: 40, closedMore: true, closedMoreH: 44 });
  const { ctx, nodes, board, moreBtn } = w;
  const info = ctx.WsBoardAnchor.windowInfo();
  assert.equal(info.start, 0);
  assert.equal(info.posOf(nodes[0]), 56, 'y_0 starts at toolbarH + gap');
  const m = ctx.BoardViewport.model();
  assert.equal(parseFloat(board.style.minHeight), Math.ceil(m.boardHeight()), 'minHeight equals exact prefix boardHeight');
  assert.ok(m.boardHeight() < 20000, 'no 100k runway');

  ctx.WsBoardAnchor.select(nodes[15], { smooth: false });
  assert.equal(moreBtn.hasAttribute('data-wb-offwindow'), false, 'closed-more visible at bottom');
  assert.equal(moreBtn.style.top, Math.round(m.moreY()) + 'px');
});

test('3. Synchronous jump centering (short centered vs tall top-aligned)', () => {
  const spec = Array.from({ length: 24 }, (_, i) => ({
    topic: `t${i}`,
    height: i === 12 ? 220 : i === 14 ? 1100 : 400,
  }));
  const w = makeFreeCanvasWorld(spec, { viewH: 800 });
  const { ctx, nodes, bcol } = w;

  ctx.WsBoardAnchor.select(nodes[12], { smooth: false });
  const y12 = ctx.WsBoardAnchor.windowInfo().posOf(nodes[12]);
  assert.ok(bcol.scrollTop < y12, 'short card vertically centered in usable viewport');

  ctx.WsBoardAnchor.select(nodes[14], { smooth: false });
  const y14 = ctx.WsBoardAnchor.windowInfo().posOf(nodes[14]);
  assert.equal(bcol.scrollTop, y14, 'tall card top-aligned');
});

test('4. Split data-wb-offwindow hidden vs parked+inert, VIRTUAL_KEEP_ATTRS, Overview suspend/resume, releaseNode, empty board, and loadClosed settlement', () => {
  const spec = [
    { topic: 't0', height: 400 },
    { card: 'term1', height: 400 }, // exempt .bcard widget
    { topic: 't2', height: 400, withTerm: true }, // exempt topic (.xterm)
    { topic: 't3', height: 400, withDraft: true }, // exempt topic (draft textarea)
    ...Array.from({ length: 12 }, (_, i) => ({ topic: `t${i + 4}`, height: 400 })),
  ];
  const w = makeFreeCanvasWorld(spec, { viewH: 800 });
  const { ctx, nodes, bcol, board } = w;

  // Jump to last topic so indices 0..3 are off-window.
  ctx.WsBoardAnchor.select(nodes[15], { smooth: false });
  assert.equal(nodes[0].getAttribute('data-wb-offwindow'), 'hidden', 'ordinary off-window topic is hidden');
  assert.equal(nodes[0].hasAttribute('data-wb-virtual'), true, 'ordinary off-window topic body evicted');
  assert.equal(nodes[0].inert, false, 'hidden topic does not set inert');

  for (const idx of [1, 2, 3]) {
    assert.equal(nodes[idx].getAttribute('data-wb-offwindow'), 'parked', `exempt node[${idx}] is parked (never hidden)`);
    assert.equal(nodes[idx].inert, true, `parked node[${idx}] has inert`);
    assert.equal(nodes[idx].hasAttribute('data-wb-virtual'), false, `exempt node[${idx}] body preserved`);
    assert.equal(w.cardRO().observed.has(nodes[idx]), false, `parked node[${idx}] unobserved by ResizeObserver`);
  }

  // VIRTUAL_KEEP_ATTRS keeps offwindow across SSE header sync.
  assert.equal(ctx.VIRTUAL_KEEP_ATTRS['data-wb-offwindow'], true);

  // releaseNode strips offwindow, inert, style.top (#bgal dock, [data-max]).
  ctx.WsBoardAnchor.releaseNode(nodes[1]);
  assert.equal(nodes[1].hasAttribute('data-wb-offwindow'), false);
  assert.equal(nodes[1].inert, false);
  assert.equal(nodes[1].style.top, '');

  // Re-entering window clears parked + inert and hydrates hidden topic.
  ctx.WsBoardAnchor.select(nodes[0], { smooth: false });
  assert.equal(nodes[0].hasAttribute('data-wb-offwindow'), false);
  assert.equal(nodes[0].hasAttribute('data-wb-virtual'), false);
  assert.equal(nodes[2].hasAttribute('data-wb-offwindow'), false);
  assert.equal(nodes[2].inert, false);

  // Overview is a translucent overlay: suspendForOverview/resumeFromOverview are retired,
  // data-overview leaves READY(free) untouched, and a keyed [data-overview-placeholder]
  // holds the exact cached slot height and prefix-sum top with 0px geometry shift.
  assert.equal(ctx.WsBoardAnchor.suspendForOverview, undefined);
  assert.equal(ctx.WsBoardAnchor.resumeFromOverview, undefined);
  ctx.WsBoardAnchor.select(nodes[8], { smooth: false });
  const beforeTop8 = nodes[8].style.top;
  const beforeH8 = ctx.WsBoardAnchor.windowInfo().heightOf(nodes[8]);
  ctx.doc.documentElement.setAttribute('data-overview', '');
  const ph8 = makeEl('section', {
    cls: ['overview-placeholder', 'overview-previewing', 'topic'],
    attrs: { 'data-overview-placeholder': '', 'data-overview-target-topic': 't8', inert: '', 'aria-hidden': 'true' },
    offsetHeight: 999,
  });
  board.insertBefore(ph8, nodes[8]);
  ctx.WsBoardAnchor.releaseNode(nodes[8], { keepCoords: true });
  nodes[8].remove();
  ctx.WsBoardAnchor.settle({ skipVirtual: true });
  assert.equal(bcol.hasAttribute('data-board-free'), true);
  assert.equal(ctx.WsBoardAnchor.windowInfo().active, true);
  assert.equal(ph8.style.top, beforeTop8, 'placeholder preserves exact prefix-sum top');
  assert.equal(ctx.WsBoardAnchor.windowInfo().heightOf(ph8), beforeH8, 'placeholder height stays locked to cached height');
  board.insertBefore(nodes[8], ph8);
  ph8.remove();
  ctx.doc.documentElement.removeAttribute('data-overview');
  ctx.WsBoardAnchor.settle();
  assert.equal(nodes[8].style.top, beforeTop8, 'restored live node returns to exact same prefix-sum top');

  // Empty board suspends free-canvas so .empty renders normally.
  while (board.children.length) board.removeChild(board.children[0]);
  ctx.WsBoardAnchor.settle();
  assert.equal(bcol.hasAttribute('data-board-free'), false);
  assert.equal(ctx.WsBoardAnchor.windowInfo().active, false);

  // Cross-module call-site contracts in overview.js, cards.js, dashboard-conversation.js.
  assert.doesNotMatch(overviewSrc, /suspendForOverview/);
  assert.doesNotMatch(overviewSrc, /resumeFromOverview/);
  assert.match(overviewSrc, /WsBoardAnchor\.releaseNode/);
  assert.match(cardsSrc, /WsBoardAnchor\.releaseNode/);
  assert.match(convSrc, /kept\.h\.apply\(\);[\s\S]{0,160}WsBoardAnchor\.settle\(\)[\s\S]{0,120}boardDialSync\(\)/);
});

test('5a. stream-view.js wbHistory.keep skips compensation for above-anchor buffer cards (k < anchor) and preserves tall anchor card (k === anchor) & #bgal', () => {
  const root = makeEl('root');
  const html = makeEl('html');
  const bcol = makeEl('div', { attrs: { id: 'bcol', 'data-board-free': '' }, overflowY: 'auto', scrollTop: 50000, clientHeight: 800, scrollHeight: 100000 });
  const bgal = makeEl('div', { attrs: { id: 'bgal' }, overflowY: 'auto', scrollTop: 300, clientHeight: 800, scrollHeight: 2000 });
  const board = makeEl('div', { attrs: { id: 'r-board' } });
  const cardAbove = makeTopic('above', { height: 400 });
  const cardAnchor = makeTopic('anchor', { height: 1200 });
  const cardGal = makeTopic('docked', { height: 1000 });
  const itemAbove = makeEl('article', { cls: ['wb-entry'], attrs: { id: 'e-above' }, offsetHeight: 100 });
  const itemAnchor = makeEl('article', { cls: ['wb-entry'], attrs: { id: 'e-anchor' }, offsetHeight: 100 });
  const itemGal = makeEl('article', { cls: ['wb-entry'], attrs: { id: 'e-gal' }, offsetHeight: 100 });
  cardAbove.appendChild(itemAbove);
  cardAnchor.appendChild(itemAnchor);
  cardGal.appendChild(itemGal);
  board.appendChild(cardAbove);
  board.appendChild(cardAnchor);
  bcol.appendChild(board);
  bgal.appendChild(cardGal);
  html.appendChild(bcol);
  html.appendChild(bgal);
  root.appendChild(html);

  let anchorShift = 0;
  let galShift = 0;
  itemAbove.getBoundingClientRect = () => ({ top: -200, bottom: -100, height: 100, left: 0, right: 600, width: 600 });
  itemAnchor.getBoundingClientRect = () => ({ top: 200 + anchorShift, bottom: 300 + anchorShift, height: 100, left: 0, right: 600, width: 600 });
  itemGal.getBoundingClientRect = () => ({ top: 200 + galShift, bottom: 300 + galShift, height: 100, left: 0, right: 600, width: 600 });
  bcol.getBoundingClientRect = () => ({ top: 0, bottom: 800, height: 800, left: 0, right: 800, width: 800 });
  bgal.getBoundingClientRect = () => ({ top: 0, bottom: 800, height: 800, left: 0, right: 800, width: 800 });

  const ctx = {
    window: null,
    document: {
      elementsFromPoint: () => [], documentElement: html,
      body: html,
      scrollingElement: html,
      getElementById: id => (id === 'e-anchor' ? itemAnchor : id === 'e-gal' ? itemGal : id === 'e-above' ? itemAbove : null),
      querySelectorAll: () => [],
      addEventListener: () => {},
    },
    getComputedStyle: n => ({ overflowY: n.overflowY || 'visible', display: 'block', visibility: 'visible' }),
    requestAnimationFrame: fn => { fn(); return 1; },
    cancelAnimationFrame: () => {},
    addEventListener: () => {},
    Date, Math, Set, Map, WeakMap, Array, Object,
    WsBoardAnchor: {
      windowInfo: () => ({
        active: true,
        anchorIdx: 1,
        indexOf: n => (n === cardAbove ? 0 : n === cardAnchor ? 1 : -1),
      }),
      owner: n => (cardAbove.contains(n) ? cardAbove : cardAnchor.contains(n) ? cardAnchor : null),
    },
  };
  ctx.window = ctx;
  ctx.innerHeight = 800;
  vm.createContext(ctx);
  vm.runInContext(streamViewSrc, ctx);
  const kit = ctx.viewKit(ctx);

  // Above-anchor buffer card (k=0 < anchor=1): keep is a no-op.
  const hAbove = kit.keep(itemAbove, { scroller: bcol, offset: 100 });
  hAbove.apply();
  hAbove.end();
  assert.equal(bcol.scrollTop, 50000, 'above-anchor buffer card skips wbHistory.keep compensation');

  // Anchor card (k=1 === anchor=1): keep compensates a +150px shift.
  const hAnchor = kit.keep(itemAnchor, { scroller: bcol, offset: 200 });
  anchorShift = 150;
  hAnchor.apply();
  hAnchor.end();
  assert.equal(bcol.scrollTop, 50150, 'tall anchor card retains wbHistory.keep scroll compensation');

  // Docked card in #bgal: unchanged normal compensation.
  const hGal = kit.keep(itemGal, { scroller: bgal, offset: 200 });
  galShift = 90;
  hGal.apply();
  hGal.end();
  assert.equal(bgal.scrollTop, 390, '#bgal keeps normal scroll compensation');
});

test('5a2. stream-view.js wbHistory.keep on the free canvas reads its reference unit only inside the anchor card', () => {
  const root = makeEl('root');
  const html = makeEl('html');
  const bcol = makeEl('div', { attrs: { id: 'bcol', 'data-board-free': '' }, overflowY: 'auto', scrollTop: 50000, clientHeight: 800, scrollHeight: 100000 });
  const board = makeEl('div', { attrs: { id: 'r-board' } });
  const cardAnchor = makeTopic('anchor', { height: 1200 });
  const cardBelow = makeTopic('below', { height: 1200 });
  const frameAnchor = makeEl('div', { cls: ['doc-frame'], attrs: { 'data-doc-key': 'entry:e1' } });
  const frameBelow = makeEl('div', { cls: ['doc-frame'], attrs: { 'data-doc-key': 'entry:e2' } });
  cardAnchor.appendChild(frameAnchor);
  cardBelow.appendChild(frameBelow);
  board.appendChild(cardAnchor);
  board.appendChild(cardBelow);
  bcol.appendChild(board);
  html.appendChild(bcol);
  root.appendChild(html);
  // The below card's unit sits nearer the reading line than the anchor's, as
  // when the anchor's head is near the top and its frame starts lower: the
  // unscoped rule picks it.
  let anchorTop = 300, belowTop = 100;
  frameAnchor.getBoundingClientRect = () => ({ top: anchorTop, bottom: anchorTop + 100, height: 100, left: 0, right: 600, width: 600 });
  frameBelow.getBoundingClientRect = () => ({ top: belowTop, bottom: belowTop + 100, height: 100, left: 0, right: 600, width: 600 });
  bcol.getBoundingClientRect = () => ({ top: 0, bottom: 800, height: 800, left: 0, right: 800, width: 800 });
  bcol.clientWidth = 800;
  const ctx = {
    window: null,
    innerWidth: 1000,
    document: { elementsFromPoint: () => [], documentElement: html, body: html, scrollingElement: html, getElementById: () => null, querySelectorAll: () => [], addEventListener: () => {} },
    getComputedStyle: n => ({ overflowY: n.overflowY || 'visible', display: 'block', visibility: 'visible' }),
    requestAnimationFrame: fn => { fn(); return 1; },
    cancelAnimationFrame: () => {},
    addEventListener: () => {},
    Date, Math, Set, Map, WeakMap, Array, Object,
    WsBoardAnchor: {
      windowInfo: () => ({ active: true, anchorIdx: 0, list: [cardAnchor, cardBelow], indexOf: n => (n === cardAnchor ? 0 : n === cardBelow ? 1 : -1) }),
      owner: n => (cardAnchor.contains(n) ? cardAnchor : cardBelow.contains(n) ? cardBelow : null),
    },
  };
  ctx.window = ctx;
  ctx.innerHeight = 800;
  vm.createContext(ctx);
  vm.runInContext(streamViewSrc, ctx);
  const kit = ctx.viewKit(ctx);

  // A relayout moves the below card 600px up while the anchor card stays: no scroll.
  let h = kit.keep(cardAnchor.firstElementChild, { scroller: bcol });
  belowTop -= 600;
  h.apply();
  assert.equal(bcol.scrollTop, 50000, 'another card moving never scrolls the free canvas');

  // Content above the reading line inside the anchor card still keeps its place.
  belowTop = 100;
  h = kit.keep(cardAnchor.firstElementChild, { scroller: bcol });
  anchorTop += 150;
  h.apply();
  assert.equal(bcol.scrollTop, 50150, 'the anchor card unit keeps its compensation');

  // No anchor unit in view: no reference, so a moving neighbour is ignored.
  anchorTop = -500;
  h = kit.keep(cardAnchor.firstElementChild, { scroller: bcol });
  belowTop -= 600;
  h.apply();
  assert.equal(bcol.scrollTop, 50150, 'without an anchor unit in view nothing is compensated');
});

test('5b. rail.js free-canvas reads rects ONLY for mounted window cards, draws the current window topic sticky head without capsules, and kicks on #r-board height resize', () => {
  const root = makeEl('root');
  const html = makeEl('html');
  const bcol = makeEl('div', {
    attrs: { id: 'bcol', 'data-board-free': '' },
    overflowY: 'auto',
    scrollTop: 50000,
    clientHeight: 800,
    scrollHeight: 100000,
  });
  const board = makeEl('div', { attrs: { id: 'r-board' } });
  bcol.appendChild(board);
  html.appendChild(bcol);
  root.appendChild(html);

  const rectReads = new Map();
  const topics = [];
  for (let i = 0; i < 20; i++) {
    const t = makeTopic(`t${i}`, { height: 400 });
    t.children[0].appendChild(makeEl('span', { cls: ['tname'], text: `Topic ${i}` }));
    const idx = i;
    t.getBoundingClientRect = () => {
      rectReads.set(idx, (rectReads.get(idx) || 0) + 1);
      // Window [7..13]: t7, t8 above; t9 spans the top; t10 visible; t11..t13 below.
      const top = (idx - 9) * 420 - 40;
      return { top, bottom: top + 400, height: 400, left: 0, right: 800, width: 800 };
    };
    board.appendChild(t);
    topics.push(t);
  }
  bcol.getBoundingClientRect = () => ({ top: 0, bottom: 800, height: 800, left: 0, right: 800, width: 800 });

  const railROs = [];
  class RailRO {
    constructor(cb) { this.cb = cb; railROs.push(this); }
    observe() {}
    unobserve() {}
    disconnect() {}
  }
  const rafs = [];
  const docEl = {
    elementsFromPoint: () => [], documentElement: html,
    body: html,
    scrollingElement: html,
    getElementById: id => (id === 'bcol' ? bcol : id === 'r-board' ? board : null),
    createElement: tag => makeEl(tag),
    querySelector: () => null,
    querySelectorAll: () => [],
    addEventListener: () => {},
  };
  const ctx = {
    window: null,
    document: docEl,
    ResizeObserver: RailRO,
    MutationObserver: class { observe() {} disconnect() {} },
    requestAnimationFrame: fn => { rafs.push(fn); return rafs.length; },
    cancelAnimationFrame: () => {},
    getComputedStyle: n => ({ overflowY: n.overflowY || 'visible', paddingTop: '0px', paddingBottom: '0px', fontSize: '13px', color: '#000', backgroundColor: '#fff', borderRadius: '8px', getPropertyValue: () => '' }),
    matchMedia: () => ({ matches: true }),
    addEventListener: () => {},
    Math, Set, Map, Array, Object, String, Number, parseFloat,
    WsBoardAnchor: {
      windowInfo: () => ({
        active: true,
        start: 7,
        end: 13,
        anchorIdx: 9,
        list: topics,
        railList: topics,
        railBefore: topics.map((_, i) => i),
        railTotal: topics.length,
      }),
    },
  };
  ctx.window = ctx;
  ctx.innerHeight = 800;
  vm.createContext(ctx);
  vm.runInContext(railSrc, ctx);
  while (rafs.length) rafs.shift()();

  // Only window cards [7..13] are read.
  for (let i = 0; i < 20; i++) {
    const reads = rectReads.get(i) || 0;
    if (i >= 7 && i <= 13) assert.ok(reads > 0, `mounted topic ${i} measured`);
    else assert.equal(reads, 0, `off-window topic ${i} must have 0 rect reads`);
  }

  // The rail mounts no capsule wrappers; only the current window topic's sticky head is drawn.
  assert.equal(bcol.children.some(c => c.classList.contains('wb-rail-wrap')), false, 'no capsule wrappers mounted');
  const stuckHeads = topics.map(t => t.children[0]).filter(h => h.classList.contains('wb-stuck'));
  assert.deepEqual(stuckHeads, [topics[9].children[0]], 'only topic 9 (current, spanning the stick line) wears the stuck shadow');
  assert.equal(topics[9].children[0].style.getPropertyValue('--wb-rail-top'), '0px', 'mounted window head sticks at the rail line');
  assert.equal(topics[2].children[0].style.getPropertyValue('--wb-rail-top'), '', 'off-window head gets no offset');

  // A #r-board height-only RO change kicks.
  const ro = railROs[0];
  assert.ok(ro, 'rail ResizeObserver registered');
  const rafBefore = rafs.length;
  ro.cb([{ target: board, contentRect: { width: 800, height: 100000 } }]);
  assert.ok(rafs.length > rafBefore, '#r-board resize schedules kick()');
  assert.match(railSrc, /if \(onlyBoardHeight\) \{ kick\(\); return; \}/);
});

test('5c. pill.js classifies open asks inside data-wb-offwindow topics via WsBoardAnchor window indices instead of dropping 0x0 rects', () => {
  const root = makeEl('root');
  const html = makeEl('html');
  const bcol = makeEl('div', {
    attrs: { id: 'bcol', 'data-board-free': '' },
    overflowY: 'auto',
    scrollTop: 50000,
    clientHeight: 800,
    rect: () => ({ top: 0, bottom: 800, height: 800, left: 0, right: 800, width: 800 }),
  });
  const board = makeEl('div', { attrs: { id: 'r-board' } });
  bcol.appendChild(board);
  html.appendChild(bcol);
  root.appendChild(html);

  // Build 4 topics: t0 (offwindow above), t1 (offwindow above, filtered -> skip),
  // t2 (mounted visible), t3 (offwindow parked below).
  const t0 = makeTopic('t0'); t0.setAttribute('data-wb-offwindow', 'hidden');
  const t1 = makeTopic('t1'); t1.setAttribute('data-wb-offwindow', 'hidden'); t1.setAttribute('data-state-filtered', '');
  const t2 = makeTopic('t2');
  t2.getBoundingClientRect = () => ({ top: 100, bottom: 500, height: 400, left: 0, right: 800, width: 800 });
  const t3 = makeTopic('t3'); t3.setAttribute('data-wb-offwindow', 'parked');

  const ask = (i, r) => makeEl('div', { cls: ['card', 'policy'], attrs: { id: 'item-' + i, 'data-state': 'open' }, rect: () => r || ({ top: 0, bottom: 0, height: 0, width: 0 }) });
  const ask0 = ask(0), ask1 = ask(1), ask2 = ask(2, { top: 200, bottom: 300, height: 100, width: 600 }), ask3 = ask(3);
  t0.appendChild(ask0); t1.appendChild(ask1); t2.appendChild(ask2); t3.appendChild(ask3);
  [t0, t1, t2, t3].forEach(t => board.appendChild(t));

  const rafs = [];
  const idxMap = new Map([[t0, 0], [t2, 2], [t3, 3]]);
  const docEl = {
    elementsFromPoint: () => [], documentElement: html,
    body: html,
    scrollingElement: html,
    getElementById: id => (id === 'bcol' ? bcol : id === 'r-board' ? board : null),
    createElement: tag => makeEl(tag),
    querySelector: sel => (sel === '.topic' ? t0 : null),
    querySelectorAll: sel => (sel.includes('.card.policy') ? [ask0, ask1, ask2, ask3] : []),
    addEventListener: () => {},
    removeEventListener: () => {},
  };
  const ctx = {
    window: null,
    document: docEl,
    location: { pathname: '/s/free/' },
    localStorage: { getItem: () => null, setItem: () => {}, removeItem: () => {} },
    IntersectionObserver: class { observe() {} disconnect() {} },
    ResizeObserver: class { observe() {} disconnect() {} },
    requestAnimationFrame: fn => { rafs.push(fn); return rafs.length; },
    cancelAnimationFrame: () => {},
    getComputedStyle: n => ({ overflowY: n.overflowY || 'visible' }),
    addEventListener: () => {},
    removeEventListener: () => {},
    wsT: s => s,
    Math, Set, Map, Array, Object, String, Number, JSON,
    WsBoardAnchor: {
      windowInfo: () => ({
        active: true,
        start: 2,
        end: 2,
        indexOf: n => (idxMap.has(n) ? idxMap.get(n) : -1),
      }),
    },
  };
  ctx.window = ctx;
  ctx.innerHeight = 800;
  vm.createContext(ctx);
  vm.runInContext(pillSrc, ctx);
  while (rafs.length) rafs.shift()();

  // Inspect actual top and bottom pills produced by shipped pill.js!
  const topWrap = bcol.children.find(c => c.classList.contains('wb-oq-top'));
  const botWrap = bcol.children.find(c => c.classList.contains('wb-oq-bot'));
  assert.ok(topWrap && botWrap, 'top and bottom .oq-wrap created by pill.js');
  const topOpenBtn = topWrap.querySelectorAll('.oq-seg').find(b => b.getAttribute('data-k') === 'open');
  const botOpenBtn = botWrap.querySelectorAll('.oq-seg').find(b => b.getAttribute('data-k') === 'open');
  assert.ok(topOpenBtn && !topOpenBtn.hidden, 'top open segment visible for off-window ask above window');
  assert.equal(topOpenBtn.querySelector('.n').textContent.trim(), '1', 'filtered t1 skipped; 1 open ask above window');
  assert.ok(botOpenBtn && !botOpenBtn.hidden, 'bottom open segment visible for off-window parked ask below window');
  assert.equal(botOpenBtn.querySelector('.n').textContent.trim(), '1', '1 open ask below window');
});

test('6. Smooth select (mounted vs off-window) and post-scrub deferred collapse', () => {
  const scrollToCalls = [];
  const spec25 = Array.from({ length: 25 }, (_, i) => ({ topic: `t${i}`, height: 400 }));
  const h = makeFreeCanvasWorld(spec25, { viewH: 800, toolbarH: 40 });

  h.ctx.reducedMotion = () => false;
  const origScrollTo = h.bcol.scrollTo.bind(h.bcol);
  h.bcol.scrollTo = arg => {
    scrollToCalls.push(arg);
    if (arg && typeof arg === 'object' && arg.behavior === 'smooth') return;
    origScrollTo(arg);
  };

  const y1Before = h.ctx.WsBoardAnchor.windowInfo().posOf(h.nodes[1]);
  assert.ok(y1Before < 2000, 'Card 1 starts near topPad');
  h.ctx.WsBoardAnchor.select(h.nodes[1], { smooth: true });
  assert.equal(h.ctx.WsBoardAnchor.windowInfo().posOf(h.nodes[1]), y1Before);
  assert.equal(scrollToCalls.length, 1);
  assert.equal(scrollToCalls[0].behavior, 'smooth');

  h.ctx.WsBoardAnchor.select(h.nodes[0], { smooth: false });
  assert.equal(h.nodes[0].hasAttribute('data-wb-virtual'), false, 'Card 0 starts hydrated');
  h.ctx.dialScrubbing = true;
  h.ctx.WsBoardAnchor.select(h.nodes[15], { smooth: false });
  assert.equal(h.nodes[0].getAttribute('data-wb-offwindow'), 'hidden', 'Card 0 marked hidden during scrub');
  assert.equal(h.nodes[0].hasAttribute('data-wb-virtual'), false, 'Card 0 body collapse deferred while dialScrubbing=true');
  h.ctx.dialScrubbing = false;
  h.ctx.WsBoardAnchor.settle();
  assert.equal(h.nodes[0].hasAttribute('data-wb-virtual'), true, 'deferred Card 0 collapses once dialScrubbing ends');
  assert.equal(h.nodes[15].hasAttribute('data-wb-virtual'), false, 'target Card 15 is hydrated once dialScrubbing ends');
});

test('8. WsBoardAnchor.keepFrame protects active mounted window cards and CSS disables overflow-anchor under data-board-free', () => {
  const spec = Array.from({ length: 16 }, (_, i) => ({ topic: `k${i}`, height: 320 }));
  const w = makeFreeCanvasWorld(spec, { viewH: 800, toolbarH: 40 });
  const { ctx, nodes } = w;

  ctx.WsBoardAnchor.select(nodes[8], { smooth: false });
  const info = ctx.WsBoardAnchor.windowInfo();
  for (let i = 0; i < nodes.length; i++) {
    const inWin = i >= info.start && i <= info.end;
    assert.equal(ctx.WsBoardAnchor.keepFrame(nodes[i]), inWin, `keepFrame(node[${i}]) === ${inWin}`);
  }
  assert.match(boardCssSrc, /\.dgrid:is\(\.live,\s*\.history,\s*\.worktree\)\s*>\s*#bcol\[data-board-free\]\s*\{\s*overflow-anchor:\s*none;\s*\}/);
});

test('evicted-frame reload: shell-held card heights seed the model and the saved reading offset lands once', () => {
  const spec = Array.from({ length: 16 }, (_, i) => ({ topic: `t${i}`, height: 300 + i * 20 }));
  const shared = new Map([['t:t9', 777]]);
  const taken = [];
  const w = makeFreeCanvasWorld(spec, {
    viewH: 800,
    store: { 'ws.dashboard.board-card./s/free/': 't:t6' },
    extra: { boardHeightCache: () => shared, boardOffsetTake: key => { taken.push(key); return 130; } },
  });
  const { ctx, nodes, bcol } = w;
  assert.deepEqual(taken, ['t:t6'], 'offset is taken once, for the restored card');
  const y6 = ctx.WsBoardAnchor.windowInfo().posOf(nodes[6]);
  assert.ok(Math.abs(bcol.scrollTop - (y6 - 130)) <= 1, 'restored card lands at its saved reading line, not centered');
  assert.equal(shared.get('t:t6'), 420, 'measured heights write through to the shell table');
  ctx.WsBoardAnchor.select(nodes[12], { smooth: false });
  assert.deepEqual(taken, ['t:t6']);
});

test('9. Uncached card entering via scroll reconciles real height without overlap via rAF RO', () => {
  const spec = Array.from({ length: 24 }, (_, i) => ({ topic: `t${i}`, height: 320 }));
  const w = makeFreeCanvasWorld(spec, { viewH: 800, toolbarH: 40 });
  const { ctx, nodes, bcol } = w;

  nodes[12].offsetHeight = 900;
  for (let step = 0; step < 30; step++) {
    const info = ctx.WsBoardAnchor.windowInfo();
    if (info.end >= 14 && info.start <= 12) break;
    bcol.scrollTop += 400;
    ctx.BoardViewport.invalidate(4, true);
  }
  const info = ctx.WsBoardAnchor.windowInfo();
  assert.ok(info.start <= 12 && info.end >= 14, `cards 12..14 in window: ${info.start}..${info.end}`);
  assert.ok(info.anchorIdx < 12, `reading card (${info.anchorIdx}) stays above card 12`);

  const pos12Before = info.posOf(nodes[12]);
  const pos13Before = info.posOf(nodes[13]);
  const pos14Before = info.posOf(nodes[14]);
  const dh = 900 - info.heightOf(nodes[12]);

  w.cardRO().fire([
    { target: nodes[12], borderBoxSize: [{ blockSize: 900 }], contentRect: { height: 900 } },
    { target: nodes[13], borderBoxSize: [{ blockSize: 320 }], contentRect: { height: 320 } },
  ]);
  w.flushRaf();

  const infoAfter = ctx.WsBoardAnchor.windowInfo();
  assert.equal(infoAfter.heightOf(nodes[12]), 900);
  assert.equal(infoAfter.posOf(nodes[12]), pos12Before, 'below-ref card 12 keeps its top');
  assert.equal(infoAfter.posOf(nodes[13]), pos13Before + dh, 'sibling card 13 shifts by exact delta');
  assert.equal(parseFloat(nodes[13].style.top), pos13Before + dh, 'card 13 is positioned in place');
  assert.equal(infoAfter.posOf(nodes[14]), pos14Before + dh, 'sibling card 14 shifts by exact delta');
  for (let i = infoAfter.start; i < infoAfter.end; i++) {
    const gap = infoAfter.posOf(nodes[i + 1]) - (infoAfter.posOf(nodes[i]) + infoAfter.heightOf(nodes[i]));
    assert.ok(gap >= 16, `zero overlap between mounted cards ${i} and ${i + 1}: gap=${gap}`);
  }
});

test('10. Multi-entry RO batch, tall straddling reading card, duplicate batch entry', () => {
  const spec = Array.from({ length: 24 }, (_, i) => ({ topic: `m${i}`, height: 320 }));
  const w = makeFreeCanvasWorld(spec, { viewH: 800, toolbarH: 40 });
  const { ctx, nodes, bcol } = w;

  ctx.WsBoardAnchor.select(nodes[12], { smooth: false });
  const info = ctx.WsBoardAnchor.windowInfo();
  assert.ok(info.start <= 11 && info.end >= 14);
  const y12Before = info.posOf(nodes[12]);
  bcol.scrollTop = y12Before + 120;
  ctx.BoardViewport.invalidate(4, true);
  // The 50% line lies in card 13, the anchor.
  const visBefore = info.posOf(nodes[13]) - bcol.scrollTop;
  assert.equal(ctx.boardReadingCapture(bcol).key, 't:m13');

  nodes[11].offsetHeight = 900;
  nodes[12].offsetHeight = 700;
  nodes[13].offsetHeight = 800;

  w.cardRO().fire([
    { target: nodes[11], borderBoxSize: [{ blockSize: 900 }], contentRect: { height: 900 } },
    { target: nodes[12], borderBoxSize: [{ blockSize: 700 }], contentRect: { height: 700 } },
    { target: nodes[13], borderBoxSize: [{ blockSize: 800 }], contentRect: { height: 800 } },
    { target: nodes[12], borderBoxSize: [{ blockSize: 700 }], contentRect: { height: 700 } },
  ]);
  w.flushRaf();

  const afterBatch = ctx.WsBoardAnchor.windowInfo();
  assert.equal(afterBatch.posOf(nodes[13]) - bcol.scrollTop, visBefore, 'line card keeps exact visual offset');
  assert.equal(afterBatch.posOf(nodes[11]) + 900 + 16, afterBatch.posOf(nodes[12]));
  assert.equal(afterBatch.posOf(nodes[12]) + 700 + 16, afterBatch.posOf(nodes[13]));
  assert.equal(afterBatch.posOf(nodes[13]) + 800 + 16, afterBatch.posOf(nodes[14]));
});

test('11. releaseNode({ keepCoords: true }) preserves prefix heights across [data-max] maximize/restore', () => {
  const spec = Array.from({ length: 20 }, (_, i) => ({
    topic: `mx${i}`,
    height: i === 10 ? 2200 : 400,
  }));
  const w = makeFreeCanvasWorld(spec, { viewH: 800 });
  const { ctx, nodes } = w;

  ctx.WsBoardAnchor.select(nodes[10], { smooth: false });
  const y10 = ctx.WsBoardAnchor.windowInfo().posOf(nodes[10]);
  assert.equal(ctx.WsBoardAnchor.windowInfo().heightOf(nodes[10]), 2200);

  ctx.WsBoardAnchor.releaseNode(nodes[10], { keepCoords: true });
  nodes[10].setAttribute('data-max', '');
  nodes[10].offsetHeight = 736;
  assert.equal(nodes[10].style.top, '', 'inline style.top cleared for position: fixed');
  assert.equal(w.cardRO().observed.has(nodes[10]), false, 'ResizeObserver unobserved while maximized');
  assert.equal(ctx.WsBoardAnchor.windowInfo().posOf(nodes[10]), y10, 'prefix pos preserved across maximize');
  assert.equal(ctx.WsBoardAnchor.windowInfo().heightOf(nodes[10]), 2200, 'prefix height preserved across maximize');

  ctx.WsBoardAnchor.settle();
  assert.equal(ctx.WsBoardAnchor.windowInfo().heightOf(nodes[10]), 2200, 'height not polluted by fixed viewport height');

  nodes[10].removeAttribute('data-max');
  nodes[10].offsetHeight = 2200;
  ctx.WsBoardAnchor.settle();
  assert.equal(ctx.WsBoardAnchor.windowInfo().posOf(nodes[10]), y10, 'restore keeps exact prefix Y');
  assert.equal(parseFloat(nodes[10].style.top), y10, 'in-place card top restored');
  assert.equal(w.cardRO().observed.has(nodes[10]), true, 'ResizeObserver re-observed after restore');
});

test('12. BoardViewport.reset releases cards, drops stale board content, zeroes scroll, keeps the toolbar', () => {
  const spec = Array.from({ length: 10 }, (_, i) => ({ topic: `r${i}`, height: 350 }));
  const w = makeFreeCanvasWorld(spec, { viewH: 800, toolbarH: 40 });
  const { ctx, bcol, board, nodes } = w, bar = ctx.WsCards.toolbar();
  assert.equal(bcol.hasAttribute('data-board-free'), true);
  assert.ok(nodes.some(n => n.style.top !== ''), 'mounted cards carry an in-place top');
  bcol.scrollTop = 900;
  for (const pass of [1, 2]) { // repeated reset is idempotent
    ctx.BoardViewport.reset();
    assert.equal(bcol.hasAttribute('data-board-free'), false);
    assert.equal(bcol.scrollTop, 0, 'native scroll returns to 0 synchronously ' + pass);
    assert.ok(nodes.every(n => n.style.top === '' && !n.parentNode && !n.hasAttribute('data-wb-offwindow')));
    assert.equal(board.style.minHeight, '');
    assert.ok(board.children.length === 1 && board.firstChild === bar && bar.parentNode === board, 'only the toolbar stays');
  }
});
