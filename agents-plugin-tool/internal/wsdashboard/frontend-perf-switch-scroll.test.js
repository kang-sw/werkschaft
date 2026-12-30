// Focused regression tests for session-switch cold-boot latency and #bcol
// free-canvas virtual-scroll performance (Part A & Part B).
const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource } = require('./testdata/asset-source.cjs');

const dashSrc = readAssetSource('wsdashboard', 'dashboard.js');
const virtualSrc = readAssetSource('wsdashboard', 'dashboard-board-virtual.js');
const anchorSrc = [
  'dashboard-board-virtual.js',
  'dashboard-board-gesture.js',
  'dashboard-board-free-canvas.js',
  'dashboard-board-scroll.js',
  'dashboard-board-anchor.js',
].map(f => readAssetSource('wsdashboard', f)).join('');
const scrollSrc = readAssetSource('wsdashboard', 'dashboard-board-scroll.js');
const gestureSrc = readAssetSource('wsdashboard', 'dashboard-board-gesture.js');
const vpDirtySrc = gestureSrc.match(/^var VP_DIRTY = [^;]+;$/m)[0];
const framesSrc = readAssetSource('wsdashboard', 'dashboard-frames.js');
const cardsSrc = readAssetSource('wsdashboard', 'cards.js');
const streamViewSrc = readAssetSource('wswhiteboard', 'stream-view.js');
const panelDiffSrc = readAssetSource('wswhiteboard', 'panel-diff.js');
const termSrc = readAssetSource('wsdashboard', 'terminal.js');
const trackerSrc = readAssetSource('wsdashboard', 'tracker-render.js');
const wsAdmSrc = readAssetSource('wsdashboard', 'dashboard-workspace-admission.js');
const railSrc = readAssetSource('wsdashboard', 'rail.js');
const dashRailSrc = readAssetSource('wsdashboard', 'dashboard-rail.js');
const shellSrc = readAssetSource('wsdashboard', 'shell.js');
const capsSrc = readAssetSource('wsdashboard', 'dashboard-desktop-caps.js');
const revealSrc = readAssetSource('wsdashboard', 'dashboard-board-reveal.js');

function extractFunc(source, name) {
  const re = new RegExp('\\n  function\\*? ' + name + '\\([^\\n]*\\{[^\\n]*\\}\\n|\\n  function\\*? ' + name + '\\([\\s\\S]*?\\n  \\}\\n');
  const m = source.match(re);
  assert.ok(m, 'missing function ' + name);
  return m[0];
}

function extractVar(source, name) {
  const re = new RegExp('\\n  var ' + name + '\\b[^\\n]*\\n');
  const m = source.match(re);
  assert.ok(m, 'missing var ' + name);
  return m[0];
}

function makeEl(tag, opts = {}) {
  const attrs = new Map(Object.entries(opts.attrs || {}));
  const props = new Map();
  const cls = new Set(opts.cls || []);
  const listeners = new Map();
  let _scrollTop = opts.scrollTop || 0;
  let _offsetHeight = opts.offsetHeight || 0;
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
    scrollLeft: 0,
    clientTop: 0,
    clientHeight: opts.clientHeight || 0,
    scrollHeight: opts.scrollHeight || 0,
    overflowY: opts.overflowY || 'visible',
    listeners,
    style: {
      top: '',
      minHeight: '',
      height: '',
      setProperty(k, v) { props.set(k, String(v)); },
      removeProperty(k) { props.delete(k); },
      getPropertyValue(k) { return props.get(k) || ''; },
    },
    get scrollTop() {
      if (opts.onReadScrollTop) opts.onReadScrollTop(el);
      return _scrollTop;
    },
    set scrollTop(v) {
      if (opts.onWriteScrollTop) opts.onWriteScrollTop(el, v);
      _scrollTop = v;
    },
    get offsetHeight() {
      if (opts.onReadOffsetHeight) opts.onReadOffsetHeight(el);
      return _offsetHeight;
    },
    set offsetHeight(v) { _offsetHeight = v; },
    get id() { return attrs.get('id') || ''; },
    set id(v) { attrs.set('id', String(v)); },
    get parentElement() { return el.parentNode; },
    get isConnected() {
      let p = el;
      while (p.parentNode) p = p.parentNode;
      return p.tagName === 'ROOT' || p.tagName === 'HTML';
    },
    get children() { return el.childNodes.filter(c => c.nodeType === 1); },
    get firstChild() { return el.childNodes[0] || null; },
    get firstElementChild() { return el.children[0] || null; },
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
      if (opts.onSetAttribute) opts.onSetAttribute(el, k, v);
      attrs.set(k, String(v));
      if (k === 'inert') el.inert = true;
    },
    removeAttribute(k) {
      if (opts.onRemoveAttribute) opts.onRemoveAttribute(el, k);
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
      if (opts.onRemoveChild) opts.onRemoveChild(el, ch);
      const i = el.childNodes.indexOf(ch);
      if (i >= 0) {
        el.childNodes.splice(i, 1);
        ch.parentNode = null;
      }
      return ch;
    },
    matches(sel) {
      return sel.split(',').some(part => {
        part = part.trim();
        if (part.startsWith(':scope > ')) part = part.slice(9).trim();
        const tagM = part.match(/^([a-z0-9]+)/i);
        if (tagM && el.tagName !== tagM[1].toUpperCase()) return false;
        const clsMs = [...part.matchAll(/\.([a-z0-9_-]+)/gi)];
        for (const m of clsMs) if (!cls.has(m[1])) return false;
        const attrMs = [...part.matchAll(/\[([a-z0-9_-]+)(?:="([^"]*)")?\]/gi)];
        for (const m of attrMs) {
          if (!attrs.has(m[1])) return false;
          if (m[2] !== undefined && String(attrs.get(m[1])) !== m[2]) return false;
        }
        return true;
      });
    },
    closest(sel) {
      let p = el;
      while (p) {
        if (p.matches && p.matches(sel)) return p;
        p = p.parentNode;
      }
      return null;
    },
    contains(other) {
      let p = other;
      while (p) {
        if (p === el) return true;
        p = p.parentNode;
      }
      return false;
    },
    querySelector(sel) {
      if (sel.startsWith(':scope > ')) {
        const sub = sel.slice(9).trim();
        return el.children.find(c => c.matches(sub)) || null;
      }
      const stack = [...el.children];
      while (stack.length) {
        const n = stack.shift();
        if (n.matches(sel)) return n;
        stack.unshift(...n.children);
      }
      return null;
    },
    querySelectorAll(sel) {
      const out = [];
      const walk = n => {
        for (const c of n.children) {
          if (c.matches(sel)) out.push(c);
          walk(c);
        }
      };
      walk(el);
      return out;
    },
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    removeEventListener(type, fn) {
      const arr = listeners.get(type);
      if (!arr) return;
      const i = arr.indexOf(fn);
      if (i >= 0) arr.splice(i, 1);
    },
    dispatch(type, ev = {}) {
      ev.target = ev.target || el;
      ev.currentTarget = el;
      for (const fn of (listeners.get(type) || []).slice()) fn(ev);
    },
    getBoundingClientRect() {
      const y = parseFloat(el.style.top) || 0;
      return { top: y, bottom: y + _offsetHeight, left: 0, right: 800, height: _offsetHeight, width: 800 };
    },
  };
  return el;
}

// -------------------------------------------------------------------
// 1. Batched off-window virtualization: read-before-write & cold-load skip
// ---------------------------------------------------------------------------
test('virtualBatchCollapse and virtualCollapse batch all reads before writes and skip scrollTop on cold load', () => {
  const ops = [];
  const root = makeEl('html');
  const makeTopic = (id) => {
    const sec = makeEl('section', {
      cls: ['topic'],
      attrs: { 'data-topic': id, 'data-rail': '1' },
      scrollTop: 42,
      onReadScrollTop: () => ops.push('read:scrollTop:' + id),
      onSetAttribute: (_, k, v) => {
        if (k === 'data-wb-offwindow' || k === 'data-wb-virtual') ops.push('write:' + k + '=' + v + ':' + id);
      },
      onRemoveChild: () => ops.push('write:removeChild:' + id),
    });
    sec.appendChild(makeEl('div', { cls: ['tophead'] }));
    const body = makeEl('div', { cls: ['tbody'], text: 'body-' + id });
    body.outerHTML = '<div class="tbody">body-' + id + '</div>';
    sec.appendChild(body);
    root.appendChild(sec);
    return sec;
  };

  const ctx = {
    Map, Set, WeakSet, Object, Array, Math,
    doc: { activeElement: null, createElement: tag => makeEl(tag) },
    location: { pathname: '/s/test', search: '' },
    window: {},
    vpSlice: Array.prototype.slice,
    vpInvVirtual() {},
    BoardViewport: { model: () => ({ indexByKey: new Map(), measured: [], heights: [] }) },
    topicKey: n => n && n.getAttribute ? n.getAttribute('data-topic') : null,
    anchorId: n => n && n.getAttribute ? 't:' + n.getAttribute('data-topic') : null,
    unmountFrames: sec => ops.push('write:unmountFrames:' + sec.getAttribute('data-topic')),
    readAnswers: sec => { ops.push('read:answers:' + sec.getAttribute('data-topic')); return {}; },
    frameHeights: sec => { ops.push('read:frameH:' + sec.getAttribute('data-topic')); return {}; },
  };
  vm.createContext(ctx);
  vm.runInContext(virtualSrc, ctx);

  // Warm multi-card batch: every read must precede every write.
  const warmNodes = ['1', '2', '3', '4', '5'].map(makeTopic);
  ctx.virtualBatchCollapse(warmNodes, false);
  const firstWrite = ops.findIndex(o => o.startsWith('write:'));
  const lastRead = ops.map((o, i) => o.startsWith('read:') ? i : -1).reduce((a, b) => Math.max(a, b), -1);
  assert.ok(firstWrite > 0 && lastRead >= 0, 'both reads and writes should occur: ' + JSON.stringify(ops));
  assert.ok(lastRead < firstWrite, 'all reads must finish before any write begins: ' + JSON.stringify(ops));
  assert.equal(warmNodes.every(n => n.getAttribute('data-wb-virtual') === '1'), true);

  // Standalone virtualCollapse runs in PUBLISH: it stores the scrollTop the
  // MEASURE phase handed it and never reads layout after the frame's writes.
  ops.length = 0;
  const solo = makeTopic('solo');
  ctx.virtualCollapse(solo, null, { preScrollTop: 17 });
  assert.equal(ops.includes('read:scrollTop:solo'), false, 'standalone virtualCollapse performs no scrollTop read');
  assert.ok(ops.includes('write:unmountFrames:solo'), 'standalone virtualCollapse unmounts frames');
  assert.equal(ctx.virtualStore.get('solo').scrollTop, 17, 'the measured scrollTop is stored');

  // Cold-load batch: zero scrollTop reads!
  ops.length = 0;
  const coldNodes = ['c1', 'c2', 'c3'].map(makeTopic);
  ctx.virtualBatchCollapse(coldNodes, true);
  assert.deepEqual(ops.filter(o => o.startsWith('read:scrollTop')), [], 'cold load skips sec.scrollTop reads');
  assert.equal(coldNodes.every(n => n.getAttribute('data-wb-virtual') === '1'), true);
});

// -------------------------------------------------------------------
// 2. #bcol free-canvas active scroll: cached heights, single scrollTop read,
//    rAF scrollend, hysteresis deferral & idle flush
// -------------------------------------------------------------------
test('free-canvas scroll tick uses cached heights, single scrollTop read, rAF scrollend, and scroll hysteresis', () => {
  const root = makeEl('html');
  const bcol = makeEl('div', { attrs: { id: 'bcol' }, overflowY: 'auto', clientHeight: 600 });
  const board = makeEl('div', { attrs: { id: 'r-board' } });
  bcol.appendChild(board);
  root.appendChild(bcol);

  let colScrollTopReads = 0;
  let offsetHeightReads = 0;
  const unmounted = [];
  const dialValues = [];
  let idleEvents = 0;

  let bcolST = 0;
  Object.defineProperty(bcol, 'scrollTop', {
    get() { colScrollTopReads++; return bcolST; },
    set(v) { bcolST = v; },
    configurable: true,
  });

  // This board serializes plain topic bodies and rehydrates them through
  // a template when the mounted window moves.
  function body(text) {
    const node = makeEl('div', { cls: ['tbody'], text });
    node.outerHTML = '<div class="tbody">' + text + '</div>';
    return node;
  }
  const topics = [];
  for (let i = 0; i < 24; i++) {
    const sec = makeEl('section', {
      cls: ['topic'],
      attrs: { 'data-topic': String(i), 'data-rail': '1' },
      offsetHeight: 320,
      onReadOffsetHeight: () => { offsetHeightReads++; },
    });
    sec.appendChild(makeEl('div', { cls: ['tophead'] }));
    sec.appendChild(body('body-' + i));
    board.appendChild(sec);
    topics.push(sec);
  }

  let rafId = 0, timerId = 0;
  const rafs = new Map();
  const timers = new Map();
  const flushRaf = () => {
    const pending = Array.from(rafs.entries());
    rafs.clear();
    for (const [, fn] of pending) fn();
  };
  const flushTimers = () => {
    const pending = Array.from(timers.entries());
    timers.clear();
    for (const [, fn] of pending) fn();
  };

  const docListeners = new Map();
  const ctx = {
    Map, Set, WeakMap, WeakSet, Object, Array, Math, Date,
    CustomEvent: function CustomEvent(type, init) { this.type = type; this.detail = init && init.detail; },
    requestAnimationFrame: fn => { const id = ++rafId; rafs.set(id, fn); return id; },
    cancelAnimationFrame: id => rafs.delete(id),
    setTimeout: (fn) => { const id = ++timerId; timers.set(id, fn); return id; },
    clearTimeout: id => timers.delete(id),
    location: { pathname: '/s/test', search: '' },
    window: { innerHeight: 600, parent: null },
    doc: {
      activeElement: null,
      scrollingElement: root,
      documentElement: root,
      elementsFromPoint: () => [],
      createElement(tag) {
        if (tag !== 'template') return makeEl(tag);
        return { set innerHTML(html) {
          this.content = makeEl('fragment');
          this.content.appendChild(body(html.match(/>(body-\d+)</)[1]));
        } };
      },
      addEventListener(type, fn) { (docListeners.get(type) || docListeners.set(type, []).get(type)).push(fn); },
      dispatchEvent(ev) { for (const fn of (docListeners.get(ev.type) || [])) fn(ev); },
    },
    $: id => id === 'bcol' ? bcol : null,
    region: name => name === 'board' ? board : null,
    boardRendered: null,
    topicKey: n => n && n.getAttribute ? n.getAttribute('data-topic') : null,
    getComputedStyle: () => ({ overflowY: 'auto', paddingTop: '0px', paddingBottom: '0px' }),
    load: () => null,
    save: () => {},
    reducedMotion: () => false,
    unmountFrames: sec => unmounted.push(sec.getAttribute('data-topic')),
    mountFramesPaced: () => {},
    boardDialScroll: v => dialValues.push(v),
    boardDialInit: () => {},
    boardDialSync: () => {},
    readAnswers: () => ({}),
    frameHeights: () => ({}),
    writeAnswers: () => {},
    bindCapsuleNotes: () => {},
    fmtTimes: () => {},
  };
  ctx.window.parent = ctx.window;
  ctx.doc.addEventListener('ws-board-scroll-idle', () => idleEvents++);

  vm.createContext(ctx);
  Object.assign(ctx.window, { requestAnimationFrame: ctx.requestAnimationFrame, cancelAnimationFrame: ctx.cancelAnimationFrame });
  vm.runInContext(readAssetSource('wswhiteboard', 'layout-phase.js') + anchorSrc + '\nanchorInit();', ctx);

  // Jump cleanly to card 10 so cards are in the middle of the board.
  ctx.WsBoardAnchor = ctx.window.WsBoardAnchor;
  ctx.WsBoardAnchor.select(topics[10], { keep: true, smooth: false });
  flushRaf();

  // Reset counters before simulating an active user scroll forward by 1 card.
  colScrollTopReads = 0;
  offsetHeightReads = 0;
  unmounted.length = 0;
  dialValues.length = 0;

  const y11 = ctx.WsBoardAnchor.windowInfo().posOf(topics[11]);
  bcolST = y11 + 10;
  bcol.dispatch('scroll');
  // onScr must perform ZERO col.scrollTop reads during scroll event.
  assert.equal(colScrollTopReads, 0, 'scroll event handler reads scrollTop 0 times');
  assert.equal(ctx.WsBoardAnchor.scrolling(), true, 'WsBoardAnchor.scrolling() is true while rAF/idle active');

  // Execute the rAF scroll tick.
  flushRaf();
  assert.equal(colScrollTopReads, 1, 'scroll frame reads bcol.scrollTop at most once');
  assert.equal(offsetHeightReads, 0, 'scroll frame uses cached heights with zero sync offsetHeight reads');
  assert.equal(dialValues.length, 1, 'boardDialScroll updates using prefix model without re-reading scrollTop');

  // Mounted window covers viewport band; far card stays collapsed.
  const winAfter = ctx.WsBoardAnchor.windowInfo();
  assert.equal(ctx.WsBoardAnchor.keepFrame(topics[11]), true, 'keepFrame protects mounted near card');
  assert.equal(topics[0].getAttribute('data-wb-virtual'), '1', 'far card remains collapsed');

  // scrollend on #bcol schedules via rAF instead of running synchronously.
  const readsBeforeEnd = colScrollTopReads;
  bcol.dispatch('scrollend', { target: bcol });
  assert.equal(colScrollTopReads, readsBeforeEnd, 'scrollend schedules rAF instead of synchronous scrollTop read');
  assert.equal(rafs.size, 1, 'scrollend queued one rAF');
  flushRaf();

  // Idle timer fires: notifies scroll-idle without reading col.scrollTop.
  bcol.dispatch('scroll');
  flushRaf();
  colScrollTopReads = 0;
  flushTimers();
  assert.equal(colScrollTopReads, 0, 'idle timer callback does not read col.scrollTop');
  assert.equal(ctx.WsBoardAnchor.scrolling(), false, 'scrolling() clears once idle timer completes');
  assert.equal(idleEvents >= 1, true, 'ws-board-scroll-idle dispatched on scroll idle');
});

// -------------------------------------------------------------------
// 3. cards.js:floatToolbar skips #bcol scroll events when !overviewOn
// -------------------------------------------------------------------
test('cards.js floatToolbar ignores #bcol scroll events outside Overview and updates when overview toggles', () => {
  const root = makeEl('html');
  const convo = makeEl('div', { attrs: { id: 'convo' } });
  const bcol = makeEl('div', { attrs: { id: 'bcol' } });
  bcol.wbScrollOwner = true;
  const board = makeEl('div', { attrs: { id: 'r-board' } });
  const toolbar = makeEl('div', { attrs: { id: 'btoolbar' } });
  toolbar.toggleAttribute = (k, on) => { if (on) toolbar.setAttribute(k, ''); else toolbar.removeAttribute(k); };
  const face = makeEl('div', { cls: ['board-toolbar-face'] });
  const row = makeEl('div', { cls: ['board-toolbar-actions'] });
  const btn = makeEl('button');
  row.appendChild(btn);
  face.appendChild(row);
  toolbar.appendChild(face);
  bcol.appendChild(toolbar);
  bcol.appendChild(board);
  root.appendChild(convo);
  root.appendChild(bcol);

  let rectReads = 0;
  let scrollerLookups = 0;
  face.getBoundingClientRect = () => { rectReads++; return { top: 20, bottom: 52, height: 32, width: 600 }; };
  btn.getBoundingClientRect = () => { rectReads++; return { top: 24, bottom: 48, height: 24, width: 80 }; };
  bcol.getBoundingClientRect = () => { rectReads++; return { top: 0, bottom: 700, height: 700, width: 800 }; };
  board.getBoundingClientRect = () => { rectReads++; return { top: -100, bottom: 900, height: 1000, width: 800 }; };
  convo.getBoundingClientRect = () => { rectReads++; return { top: 0, bottom: 600, height: 600, width: 800 }; };

  const rafs = [];
  const docListeners = new Map();
  const winListeners = new Map();
  const resizeCallbacks = [];
  const ctx = {
    Map, Set, WeakSet, Object, Array, Math, Date,
    requestAnimationFrame: fn => { rafs.push(fn); return rafs.length; },
    cancelAnimationFrame: () => {},
    window: {
      innerHeight: 700,
      innerWidth: 1200,
      ResizeObserver: function (cb) { resizeCallbacks.push(cb); this.observe = () => {}; },
      addEventListener(type, fn) { (winListeners.get(type) || winListeners.set(type, []).get(type)).push(fn); },
      getComputedStyle: () => ({ overflowY: 'auto', paddingTop: '0px', paddingBottom: '0px', gap: '8px' }),
    },
    document: {
      documentElement: root,
      body: makeEl('body'),
      scrollingElement: root,
      getElementById: id => ({ bcol, 'r-board': board, btoolbar: toolbar }[id] || null),
      querySelector: () => null,
      querySelectorAll: () => [],
      addEventListener(type, fn) { (docListeners.get(type) || docListeners.set(type, []).get(type)).push(fn); },
    },
    $: id => ({ bcol, 'r-board': board, btoolbar: toolbar }[id] || null),
    region: () => board,
    scroller: () => { scrollerLookups++; return bcol; },
    maxed: null,
    wsT: k => k,
  };
  ctx.doc = ctx.document;
  Object.assign(ctx.window, { requestAnimationFrame: ctx.requestAnimationFrame, cancelAnimationFrame: ctx.cancelAnimationFrame });
  vm.createContext(ctx);
  const snippet = [
    'var opt = {}, overviewOn = false, floatQueue = null, toolbar = $("btoolbar"), col = $("bcol"), board = region("board"), root = document.documentElement;',
    extractFunc(cardsSrc, 'floatToolbar'),
    'floatToolbar();',
    'var triggerOverview = function (on) { overviewOn = !!on; if (floatQueue) floatQueue(); };',
  ].join('\n');
  vm.runInContext(readAssetSource('wswhiteboard', 'layout-phase.js') + '\n' + snippet, ctx);

  // Drain boot rAF.
  while (rafs.length) rafs.shift()();
  rectReads = 0;
  scrollerLookups = 0;

  // Scroll #convo in either mode -> zero rAFs, geometry reads, or scroller lookups.
  const scrollHandlers = docListeners.get('scroll') || [];
  assert.equal(scrollHandlers.length, 1, 'floatToolbar registered scroll handler');
  for (const fn of scrollHandlers) fn({ target: convo });
  assert.equal(rafs.length, 0, 'floatToolbar must not queue rAF on #convo scroll outside Overview');
  assert.equal(rectReads, 0, 'floatToolbar performs zero layout reads on #convo scroll outside Overview');
  assert.equal(scrollerLookups, 0, 'floatToolbar must not resolve a scroller for #convo scroll outside Overview');

  // Scroll #bcol while overviewOn === false -> zero rAFs, zero rect reads!
  for (let i = 0; i < 5; i++) {
    for (const fn of scrollHandlers) fn({ target: bcol });
  }
  assert.equal(rafs.length, 0, 'floatToolbar must not queue rAF on #bcol scroll when !overviewOn');
  assert.equal(rectReads, 0, 'floatToolbar performs zero layout reads on #bcol scroll when !overviewOn');

  // Turning Overview on queues floatQueue and re-enables #bcol scroll handling.
  ctx.triggerOverview(true);
  assert.equal(rafs.length, 1, 'WsCards.overview(true) triggers floatQueue');
  rafs.shift()();
  assert.ok(rectReads > 0, 'floatToolbar measures when overview is active');

  rectReads = 0;
  scrollerLookups = 0;
  for (const fn of scrollHandlers) fn({ target: convo });
  assert.equal(rafs.length, 0, 'floatToolbar must not queue rAF on #convo scroll in Overview');
  assert.equal(rectReads, 0, 'floatToolbar performs zero layout reads on #convo scroll in Overview');
  assert.equal(scrollerLookups, 0, 'floatToolbar must not resolve a scroller for #convo scroll in Overview');

  // Board, document, and both resize paths remain active and measured.
  const measureAfter = (label, trigger) => {
    rectReads = 0;
    scrollerLookups = 0;
    trigger();
    assert.equal(rafs.length, 1, label + ' queues one rAF');
    rafs.shift()();
    assert.ok(rectReads > 0, label + ' measures geometry');
  };
  measureAfter('board scroll', () => {
    for (const fn of scrollHandlers) fn({ target: board });
  });
  measureAfter('document scroll', () => {
    for (const fn of scrollHandlers) fn({ target: root });
  });
  measureAfter('window resize', () => {
    for (const fn of (winListeners.get('resize') || [])) fn();
  });
  assert.equal(resizeCallbacks.length, 1, 'floatToolbar registered ResizeObserver');
  measureAfter('ResizeObserver resize', () => {
    for (const fn of resizeCallbacks) fn([{ target: face }]);
  });
});

// -------------------------------------------------------------------
// 4. stream-view.js: owner() scroll listener zero reads in user-scrolling &
//    scrollerOf() #bcol fast-path
// -------------------------------------------------------------------
test('stream-view owner() scroll listener skips scrollTop reads during user-scrolling and scrollerOf fast-paths #bcol', () => {
  let now = 1000;
  let scrollTopReads = 0;
  let styleReads = 0;
  const root = makeEl('html');
  const body = makeEl('body');
  const bcol = makeEl('div', { attrs: { id: 'bcol' }, overflowY: 'auto', clientHeight: 600, scrollHeight: 2000 });
  bcol.wbScrollOwner = true;
  const board = makeEl('div', { attrs: { id: 'r-board' } });
  const item = makeEl('div', { cls: ['wb-entry'] });
  board.appendChild(item);
  bcol.appendChild(board);
  body.appendChild(bcol);
  root.appendChild(body);

  let st = 100;
  Object.defineProperty(bcol, 'scrollTop', {
    get() { scrollTopReads++; return st; },
    set(v) { st = v; },
    configurable: true,
  });

  const win = {
    performance: { now: () => now },
    innerHeight: 600,
    innerWidth: 800,
    document: {
      documentElement: root,
      body,
      scrollingElement: root,
      activeElement: null,
      addEventListener() {},
    },
    addEventListener() {},
    getComputedStyle(el) {
      styleReads++;
      return { overflowY: el === bcol ? 'auto' : 'visible', transform: 'none', scrollPaddingTop: '0px', display: 'block', visibility: 'visible' };
    },
  };
  const ctx = { Map, Set, WeakSet, Object, Array, Math, Date, window: win };
  vm.createContext(ctx);
  vm.runInContext(streamViewSrc + '\nvar kit = viewKit(window);', ctx);

  // Initialize owner + test scrollerOf #bcol fast-path across 10 calls.
  styleReads = 0;
  for (let i = 0; i < 10; i++) {
    const h = ctx.kit.keep(item, { capture: false });
    h.end();
  }
  assert.ok(styleReads <= 2, 'scrollerOf caches/fast-paths #bcol with minimal getComputedStyle calls: ' + styleReads);

  // Enter active user-scrolling via wheel, then fire 10 scroll events within 200ms.
  bcol.dispatch('wheel');
  scrollTopReads = 0;
  for (let i = 0; i < 10; i++) {
    now += 16;
    st += 40;
    bcol.dispatch('scroll');
  }
  assert.equal(scrollTopReads, 0, 'owner() scroll listener performs zero scrollTop reads while user-scrolling');

  // Once 200ms cooldown expires, a scroll event reads scrollTop at most once.
  now += 250;
  st += 50;
  bcol.dispatch('scroll');
  assert.equal(scrollTopReads, 1, 'owner() scroll listener reads scrollTop at most once when waking from idle');
});

// -------------------------------------------------------------------
// 5. Part A & Item 10: shShow reveal, rgb(), layout(), measure(), admission, railGate
// -------------------------------------------------------------------
test('shell reveals frame early on ready+head without waiting for iframe load and stays idempotent on load', () => {
  const sentToA = [], sentToB = [], swaps = [];
  const makeFrame = (rid, sent, initialClass) => {
    const cls = new Set((initialClass || 'sframe').split(/\s+/).filter(Boolean));
    const listeners = {};
    const f = {
      _src: '/s/' + rid + '?frame=1',
      get src() { return this._src; },
      set src(v) { this._src = v; },
      get className() { return Array.from(cls).join(' '); },
      set className(v) { cls.clear(); String(v || '').split(/\s+/).filter(Boolean).forEach(c => cls.add(c)); },
      inert: false,
      style: {},
      classList: {
        add(c) { cls.add(c); },
        remove(c) { cls.delete(c); },
        contains(c) { return cls.has(c); },
        toggle(c, force) {
          const on = force === undefined ? !cls.has(c) : !!force;
          if (on) cls.add(c); else cls.delete(c);
          return on;
        },
      },
      contentDocument: { readyState: 'loading', activeElement: null },
      contentWindow: {
        location: { href: 'http://h:1/s/' + rid + '?frame=1', hash: '', reload() {} },
        postMessage(m) { sent.push(m); },
        focus() {},
        wsCanCacheSession() { return true; },
      },
      addEventListener(t, fn) { (listeners[t] ||= []).push(fn); },
      dispatch(t) { for (const fn of (listeners[t] || []).slice()) fn(); },
      focus() {},
      blur() {},
      remove() {},
      getBoundingClientRect() { return { top: 0, left: 0, width: 800, height: 600 }; },
    };
    return f;
  };
  const frameA = makeFrame('a', sentToA, 'sframe on');
  frameA.contentDocument.readyState = 'complete';
  const frameB = makeFrame('b', sentToB, 'sframe');

  const winListeners = {};
  const framesBox = { children: [frameA], appendChild(el) { this.children.push(el); return el; } };
  const topEl = makeEl('div', { cls: ['top'] });
  const rootEl = makeEl('html');
  const timers = new Map();
  let nextTimer = 1;
  const doc = {
    title: 'old',
    activeElement: null,
    documentElement: rootEl,
    body: makeEl('body'),
    createElement(tag) { return tag === 'iframe' ? frameB : makeEl(tag); },
    getElementById: id => ({ frames: framesBox }[id] || null),
    querySelector: sel => {
      if (sel === '.dwrap > .top') return topEl;
      if (sel === '#frames > iframe') return frameA;
      return null;
    },
    querySelectorAll: () => [],
    addEventListener() {},
    dispatchEvent() {},
  };
  const loc = { origin: 'http://h:1', href: 'http://h:1/s/a', pathname: '/s/a', search: '', hash: '' };
  const hist = {
    state: { wsShellIndex: 0 },
    pushState(s, _t, u) {
      this.state = s;
      const parsed = new URL(u, loc.origin);
      loc.href = parsed.href; loc.pathname = parsed.pathname; loc.search = parsed.search; loc.hash = parsed.hash;
    },
    replaceState(s, _t, u) {
      this.state = s;
      const parsed = new URL(u, loc.origin);
      loc.href = parsed.href; loc.pathname = parsed.pathname; loc.search = parsed.search; loc.hash = parsed.hash;
    },
  };
  const win = {
    location: loc,
    history: hist,
    addEventListener(t, fn) { (winListeners[t] ||= []).push(fn); },
  };
  const ctx = {
    Map, Set, URL, URLSearchParams, Object, Array, Math, Date, JSON, Promise, Number,
    CustomEvent: function CustomEvent(type, init) { this.type = type; this.detail = init && init.detail; },
    window: win, doc, location: loc, history: hist,
    root: rootEl,
    shell: true, framed: false, compact: false, rid: 'a',
    layoutMode: 'split', inputMode: 'enter', headHeld: null,
    $: id => doc.getElementById(id),
    q: () => [],
    region: () => null,
    railMarks() {}, railOpen() {}, railShown: () => false, railPopClose() {}, railSettingsMark() {},
    railBtn: null, hdNavigated() {}, shCompanionTarget() {},
    labelEditing: () => false, labelEnd() {},
    setTheme() {},
    swap(name, hash, html) { swaps.push({ name, hash, html }); },
    setTimeout(fn, ms) { const id = nextTimer++; timers.set(id, { fn, ms }); return id; },
    clearTimeout(id) { timers.delete(id); },
  };
  vm.createContext(ctx);
  vm.runInContext(capsSrc + shellSrc, ctx);
  assert.equal(ctx.window.WsShell.cacheLimit, 1, 'production cacheLimit is 1');
  assert.ok(ctx.window.WsShell.message({ wsShell: 'ready' }), 'shell.js accepts T0 ready message');
  ctx.window.WsShell.cacheLimit = 5;

  const shellGlueMatch = dashSrc.match(/\n  var shFrames = \[\][\s\S]*?\n  \/\/ shFrameInit wires/);
  const shellInitMatch = dashSrc.match(/\n  function shShellInit\(\) \{[\s\S]*?\n  \}\n/);
  assert.ok(shellGlueMatch && shellInitMatch, 'shell glue and shShellInit present');
  vm.runInContext(shellGlueMatch[0] + '\n' + shellInitMatch[0] + '\nshShellInit();\n', ctx);
  assert.equal(ctx.shOn.el, frameA, 'initial loaded frame A is active');

  // Open /s/b: B staged as shWant while A stays visible.
  ctx.shOpen('/s/b', true);
  assert.equal(ctx.shWant.el, frameB, 'frame B becomes pending destination');
  assert.equal(ctx.shOn.el, frameA, 'frame A stays visible while frame B boots');
  assert.equal(frameB.classList.contains('on'), false, 'frame B is hidden before ready+head');
  assert.equal(sentToB.length, 0, 'no messages posted to frame B before ready');

  const dispatchMsg = (source, data) => {
    for (const fn of (winListeners.message || [])) fn({ origin: loc.origin, source, data });
  };

  // B posts ready before head: settings sent once, headTimer waits.
  dispatchMsg(frameB.contentWindow, { wsShell: 'ready' });
  assert.equal(ctx.shWant.ready, true, 'ready message marks entry ready');
  assert.equal(ctx.shWant.loaded, false, 'iframe load has not fired yet');
  assert.equal(sentToB.filter(m => m.wsShell === 'settings').length, 1, 'settings sent once on ready');
  assert.equal(sentToB.filter(m => m.wsShell === 'shown').length, 0, 'shown not sent before head');
  assert.equal(frameB.classList.contains('on'), false, 'frame B stays hidden until head arrives');
  assert.equal(timers.size, 1, 'head wait fallback timer armed');

  // B posts head before load: shShow reveals B immediately.
  dispatchMsg(frameB.contentWindow, { wsShell: 'head', html: '<b>B</b>', qs: '', pad: 0, top: 44 });
  assert.equal(timers.size, 0, 'head wait timer cleared on reveal');
  assert.equal(ctx.shOn.el, frameB, 'frame B revealed early on ready+head before iframe load');
  assert.equal(ctx.shWant, null, 'pending destination cleared after reveal');
  assert.equal(ctx.shOn.loaded, false, 'frame B is revealed while iframe load is still pending');
  assert.equal(frameB.classList.contains('on'), true, 'frame B has .on class');
  assert.equal(frameA.classList.contains('on'), false, 'frame A loses .on class');
  assert.equal(frameB.inert, false, 'frame B is interactive');
  assert.equal(ctx.rid, 'b', 'shell updates active rid');
  assert.deepEqual(JSON.parse(JSON.stringify(sentToB.filter(m => m.wsShell === 'shown'))), [{ wsShell: 'shown', shown: true }], 'frame B receives shown:true once');
  assert.equal(sentToA.filter(m => m.wsShell === 'shown').at(-1).shown, false, 'frame A receives shown:false');
  assert.ok(swaps.some(s => s.name === 'head' && s.html === '<b>B</b>'), 'shell mirrors frame B header');

  // Late load after early reveal stays idempotent.
  frameB.dispatch('load');
  assert.equal(ctx.shOn.loaded, true, 'load marks entry loaded');
  assert.equal(sentToB.filter(m => m.wsShell === 'settings').length, 1, 'late load does not re-send settings');
  assert.equal(sentToB.filter(m => m.wsShell === 'shown').length, 1, 'late load does not re-send shown');
  assert.equal(ctx.shOn.el, frameB, 'late load keeps frame B active');

  // Real shStaged/shUnstage + mountFramesPaced.
  const stageBlock = dashSrc.match(/\n  var shStaged = framed[\s\S]*?\n  \}\n/);
  assert.ok(stageBlock, 'dashboard.js shStaged/shUnstage block present');
  const frameFuncs = ['frameShown', 'frameUnband', 'mountFrame', 'mountFrames', 'mountFramesPaced', 'mountSlice']
    .map(n => extractFunc(framesSrc, n)).join('\n');

  const htmlRoot = makeEl('html');
  const bodyEl = makeEl('body');
  const boardEl = makeEl('div', { attrs: { id: 'r-board' } });
  const placeholder = makeEl('div', {
    cls: ['doc-frame'],
    attrs: { class: 'doc-frame', 'data-srcdoc': '<p>hello</p>', 'data-sandbox': 'allow-scripts' },
  });
  Object.defineProperty(placeholder, 'attributes', {
    get() {
      return ['class', 'data-srcdoc', 'data-sandbox']
        .filter(k => placeholder.hasAttribute(k))
        .map(k => ({ name: k, value: placeholder.getAttribute(k) }));
    },
  });
  boardEl.replaceChild = (next, old) => {
    const i = boardEl.childNodes.indexOf(old);
    if (i >= 0) {
      boardEl.childNodes[i] = next;
      next.parentNode = boardEl;
      old.parentNode = null;
    }
    return old;
  };
  boardEl.appendChild(placeholder);
  bodyEl.appendChild(boardEl);
  htmlRoot.appendChild(bodyEl);

  let createdIframes = 0;
  let stagedCallbacksRan = 0;
  const fCtx = {
    Array, WeakMap,
    framed: true, compact: false, shHidden: false,
    mountList: [], mountTask: false, mountTimer: 0,
    frameWins: new WeakMap(),
    performance: { now: () => 0 },
    setTimeout: () => 1,
    doc: {
      createElement(tag) {
        if (tag === 'iframe') createdIframes++;
        return makeEl(tag);
      },
    },
    q: (sel, el) => (el || htmlRoot).querySelectorAll(sel),
    convoFramesSync() {}, convoFrameSwap() {},
    frameNear: () => true,
    frameCapCanMount: () => true, frameCapMount() {},
    frameMeasureClock: 0, window: {},
    boardLandingMounted() {}, boardLandingRetire() {},
  };
  vm.createContext(fCtx);
  vm.runInContext(stageBlock[0] + '\n' + frameFuncs, fCtx);

  assert.equal(fCtx.shHolding(), true, 'framed page starts staged');
  fCtx.shStage(() => { stagedCallbacksRan++; });
  assert.equal(stagedCallbacksRan, 0, 'shStage defers callbacks while staged');
  assert.equal(fCtx.mountFrame(placeholder), placeholder, 'mountFrame defers while shStaged');
  fCtx.mountFrames(boardEl);
  fCtx.mountFramesPaced(boardEl);
  assert.equal(createdIframes, 0, 'zero doc-frame iframes created while shStaged');
  assert.equal(boardEl.children[0].tagName, 'DIV', 'placeholder remains unmounted while shStaged');

  fCtx.shUnstage();
  assert.equal(fCtx.shHolding(), false, 'shUnstage clears staged state');
  assert.equal(stagedCallbacksRan, 1, 'shUnstage flushes deferred callbacks');
  fCtx.mountFramesPaced(boardEl);
  assert.equal(createdIframes, 1, 'mountFramesPaced mounts doc-frame iframe after unstage');
  assert.equal(boardEl.children[0].tagName, 'IFRAME', 'placeholder replaced with iframe');
  assert.equal(boardEl.children[0].getAttribute('srcdoc'), '<p>hello</p>', 'mounted iframe carries srcdoc');
  assert.equal(boardEl.children[0].getAttribute('sandbox'), 'allow-scripts', 'mounted iframe carries sandbox');
});

test('terminal rgb() avoids DOM probe for hex/rgb colors, panel-diff layout() and tracker measure() batch read-before-write', () => {
  // 5b. terminal.js rgb()
  const rgbMatch = termSrc.match(/  var rgbCache = Object\.create\(null\);[\s\S]*?  function rgb\(color\) \{[\s\S]*?\n  \}\n/);
  assert.ok(rgbMatch, 'terminal.js rgbCache + rgb() present');
  const tCtx = {
    Object, Math, parseInt, parseFloat,
    doc: { createElement() { throw new Error('DOM probe should not run for hex/rgb colors'); } },
  };
  vm.runInNewContext(rgbMatch[0] + '; globalThis.out = [rgb("#abc"), rgb("#112233"), rgb("rgb(10, 20, 30)"), rgb("rgba(10, 20, 30, 0.5)")];', tCtx);
  assert.deepEqual(JSON.parse(JSON.stringify(tCtx.out)), [[170, 187, 204], [17, 34, 51], [10, 20, 30], [10, 20, 30]]);

  // 5c. panel-diff.js layout() read-before-write
  const pdLayoutMatch = extractFunc(panelDiffSrc, 'layout');
  assert.ok(pdLayoutMatch, 'panel-diff.js layout() present');
  const anchorMatch = extractFunc(panelDiffSrc, 'resolveVisibleAnchor');
  assert.ok(anchorMatch, 'panel-diff.js resolveVisibleAnchor() present');
  const pdPhaseFns = ['paused', 'attached', 'stop', 'queueLayout', 'measure']
    .map(n => extractFunc(panelDiffSrc, n)).join('\n');
  const pdOps = [];
  const makeItem = (i) => ({
    change: { k: 'edit' },
    gone: [],
    block: {
      isConnected: true,
      getBoundingClientRect() { pdOps.push('read:block:' + i); return { top: i * 40, width: 500, height: 30, bottom: i * 40 + 30 }; },
      querySelector() { return null; },
    },
    hit: {
      classList: { toggle(c) { pdOps.push('write:cls:' + c + ':' + i); } },
      style: {
        set left(v) { pdOps.push('write:left:' + i); },
        set top(v) { pdOps.push('write:top:' + i); },
        set height(v) { pdOps.push('write:height:' + i); },
      },
    },
  });
  const pdState = {
    body: {
      isConnected: true,
      getBoundingClientRect() { pdOps.push('read:bodyRect'); return { left: 10, top: 0, width: 500, bottom: 400 }; },
    },
    layer: {
      isConnected: true,
      getBoundingClientRect() { pdOps.push('read:layerRect'); return { left: 10, top: 0 }; },
      contains() { return false; },
    },
    items: [makeItem(0), makeItem(1), makeItem(2), makeItem(3)],
  };
  pdState.body.wbPanelDiff = pdState;
  const pdRafs = new Map();
  let pdRafId = 0;
  const pdCtx = {
    Math, Date,
    d: { hidden: false, documentElement: { hasAttribute: () => false } },
    framed: false, active: null, place() {}, isWsViewScript: () => false, state: pdState,
    states: new Set(),
    window: {
      requestAnimationFrame(fn) { const id = ++pdRafId; pdRafs.set(id, fn); return id; },
      cancelAnimationFrame(id) { pdRafs.delete(id); },
    },
  };
  vm.createContext(pdCtx);
  vm.runInContext(readAssetSource('wswhiteboard', 'layout-phase.js') + '\n' + anchorMatch + pdPhaseFns + pdLayoutMatch + '\nlayout(state);', pdCtx);
  while (pdRafs.size) {
    const [id, fn] = pdRafs.entries().next().value;
    pdRafs.delete(id);
    fn();
  }
  const pdFirstWrite = pdOps.findIndex(o => o.startsWith('write:'));
  const pdLastRead = pdOps.map((o, i) => o.startsWith('read:') ? i : -1).reduce((a, b) => Math.max(a, b), -1);
  assert.ok(pdFirstWrite > 0 && pdLastRead < pdFirstWrite, 'panel-diff layout reads all geometry before writing styles: ' + JSON.stringify(pdOps));

  // 5d. tracker-render.js measure() read-before-write + cache skip
  const mMatch = [extractVar(trackerSrc, 'lastTkhw'), extractFunc(trackerSrc, 'measure')];
  assert.ok(mMatch[0] && mMatch[1], 'tracker-render.js measure() present');
  const trOps = [];
  const trStyle = { setProperty(k, v) { trOps.push('write:' + k + '=' + v); } };
  const trDrawerStyle = { setProperty(k, v) { trOps.push('write:' + k + '=' + v); } };
  const trRafs = new Map();
  let trRafId = 0;
  const trCtx = {
    Math, Date,
    window: {
      requestAnimationFrame(fn) { const id = ++trRafId; trRafs.set(id, fn); return id; },
      cancelAnimationFrame(id) { trRafs.delete(id); },
    },
    $: id => id === 'tkhandles'
      ? { getBoundingClientRect() { trOps.push('read:tkhandles'); return { width: 120.4 }; } }
      : (id === 'tkdrawer' ? { style: trDrawerStyle } : null),
    O: { header: { getBoundingClientRect() { trOps.push('read:header'); return { bottom: 48.2 }; } } },
    document: { documentElement: { style: trStyle } },
  };
  const flushTrackerFrame = () => {
    if (!trRafs.size) return false;
    const [id, fn] = trRafs.entries().next().value;
    trRafs.delete(id);
    fn();
    return true;
  };
  vm.createContext(trCtx);
  vm.runInContext(readAssetSource('wswhiteboard', 'layout-phase.js') + '\n' + mMatch.join('\n') + '; measure();', trCtx);
  flushTrackerFrame();
  const trFirstWrite = trOps.findIndex(o => o.startsWith('write:'));
  const trLastRead = trOps.map((o, i) => o.startsWith('read:') ? i : -1).reduce((a, b) => Math.max(a, b), -1);
  assert.ok(trLastRead < trFirstWrite, 'tracker measure reads #tkhandles and header before writing CSS vars: ' + JSON.stringify(trOps));
  trOps.length = 0;
  vm.runInContext('measure();', trCtx);
  while (flushTrackerFrame()) {}
  assert.deepEqual(trOps.filter(o => o.startsWith('write:')), [], 'unchanged tracker measure skips CSS var writes');

  // 5e. dashboard-workspace-admission.js skips scrollTop write when .rws-unreg is closed
  let unregWrites = 0;
  const details = makeEl('details', { cls: ['rws-unreg'], open: false });
  const unregList = makeEl('div', {
    cls: ['unreg-list'],
    scrollTop: 0,
    onWriteScrollTop: () => { unregWrites++; },
  });
  details.appendChild(unregList);
  const railBox = makeEl('div');
  railBox.appendChild(details);
  const admCtx = {
    Object, Array, Set, JSON,
    railEl: null,
    region: () => railBox,
    q: (sel, r) => (r || railBox).querySelectorAll(sel),
    load: () => null, save: () => {}, doc: { activeElement: null, addEventListener() {} },
    wsT: k => k,
    admissionSync() {},
  };
  vm.createContext(admCtx);
  vm.runInContext(wsAdmSrc + '\nwsUnregScroll = 80; wsAdmissionSync();', admCtx);
  assert.equal(unregWrites, 0, 'wsAdmissionSync skips scrollTop write while .rws-unreg is closed');
  details.open = true;
  vm.runInContext('wsAdmissionSync();', admCtx);
  assert.equal(unregWrites, 1, 'wsAdmissionSync restores scrollTop once .rws-unreg is open');

  // 5f. rail.js rowInputAttentionRows + dashboard-rail.js railGate scroll deferral
  const rCtx = {
    window: { addEventListener() {}, MutationObserver: class { observe() {} } },
    document: { addEventListener() {}, createElement: t => makeEl(t), body: makeEl('body') },
    Object, Array, Set, Map, JSON,
  };
  vm.createContext(rCtx);
  vm.runInContext(railSrc, rCtx);
  const att = rCtx.window.WsRail.attention();
  const baseInput = {
    shell: ['<div>', '', '</div>'],
    order: ['s1', 's2'],
    rows: {
      s1: { html: '<div class="rs" data-rid="s1" data-asks=""></div>', asks: '' },
      s2: { html: '<div class="rs" data-rid="s2" data-asks="a1"></div>', asks: 'a1' },
    },
  };
  const rows0 = rCtx.window.WsRail.rowInputAttentionRows(baseInput);
  att.observe(rows0, 's1', true);
  const nextInput = {
    shell: baseInput.shell,
    order: ['s1', 's2'],
    rows: {
      s1: baseInput.rows.s1,
      s2: { html: '<div class="rs" data-rid="s2" data-asks="a1 a2"></div>', asks: 'a1 a2' },
    },
  };
  att.observe(rCtx.window.WsRail.rowInputAttentionRows(nextInput), 's1', false);
  const domRow = makeEl('div', { cls: ['rs'], attrs: { 'data-rid': 's2', 'data-asks': 'a1 a2' } });
  att.mark([domRow], 's1', 'needs attention');
  assert.equal(domRow.classList.contains('attn'), true, 'rowInputAttentionRows triggers attention without reparsing HTML');

  // Execute real dashboard-rail.js boardScrolling(), railGate, railRelease(), and ws-board-scroll-idle wiring.
  const railGateBlock = dashRailSrc.match(/\n  var rdrag = null, railRootKey = null, railSaving = 0, railMinGen = 0;[\s\S]*?\n  var railGate = [^\n]+\n/);
  const railReleaseBlock = dashRailSrc.match(/\n  function railRelease\(\) \{[\s\S]*?\n  function railEditing\(\) \{[^\n]+\}\n/);
  assert.ok(railGateBlock && railReleaseBlock, 'dashboard-rail.js boardScrolling/railGate/railRelease blocks present');

  let directScrolling = false;
  let framedScrolling = false;
  const railSwaps = [];
  const railDoc = makeEl('document');
  const railWin = {
    addEventListener() {},
    MutationObserver: class { observe() {} },
    WsBoardAnchor: { scrolling: () => directScrolling },
  };
  const gateCtx = {
    window: railWin,
    document: railDoc,
    doc: railDoc,
    Object, Array, Set, Map, JSON,
    railEl: null,
    shell: true,
    shOn: { el: { contentWindow: { WsBoardAnchor: { scrolling: () => framedScrolling } } } },
    swap(name, hash, html) { railSwaps.push({ name, hash, html }); },
  };
  vm.createContext(gateCtx);
  vm.runInContext(railSrc + '\nvar WsRail = window.WsRail;\n' + railGateBlock[0] + '\n' + railReleaseBlock[0], gateCtx);

  // Direct board scroll holds rail swaps and flushes the latest held swap on ws-board-scroll-idle.
  directScrolling = true;
  assert.equal(gateCtx.boardScrolling(), true, 'boardScrolling() reports true during direct board scroll');
  assert.equal(gateCtx.railGate.offer({ hash: 'h1', html: '<div>rail-1</div>' }), true, 'railGate holds swap during active scroll');
  assert.equal(gateCtx.railGate.offer({ hash: 'h2', html: '<div>rail-2</div>' }), true, 'railGate coalesces later swap while held');
  railDoc.dispatch('ws-board-scroll-idle');
  assert.equal(railSwaps.length, 0, 'railRelease does not flush while scroll is still active');

  directScrolling = false;
  railDoc.dispatch('ws-board-scroll-idle');
  assert.deepEqual(railSwaps, [{ name: 'rail', hash: 'h2', html: '<div>rail-2</div>' }], 'ws-board-scroll-idle flushes latest held rail swap');
  railDoc.dispatch('ws-board-scroll-idle');
  assert.equal(railSwaps.length, 1, 'subsequent ws-board-scroll-idle with nothing held is a no-op');
  assert.equal(gateCtx.railGate.offer({ hash: 'h-idle', html: '<div>idle</div>' }), false, 'railGate does not hold once scrolling is idle');

  // Shell-framed board scroll holds rail swaps via shOn.el.contentWindow.WsBoardAnchor and flushes via window.wsBoardScrollIdle.
  framedScrolling = true;
  assert.equal(gateCtx.boardScrolling(), true, 'boardScrolling() detects scrolling in active shell frame');
  assert.equal(gateCtx.railGate.offer({ hash: 'h3', html: '<div>rail-3</div>' }), true, 'railGate holds swap while shell frame is scrolling');
  railWin.wsBoardScrollIdle();
  assert.equal(railSwaps.length, 1, 'window.wsBoardScrollIdle does not flush while frame is still scrolling');

  framedScrolling = false;
  railWin.wsBoardScrollIdle();
  assert.deepEqual(railSwaps, [
    { name: 'rail', hash: 'h2', html: '<div>rail-2</div>' },
    { name: 'rail', hash: 'h3', html: '<div>rail-3</div>' },
  ], 'window.wsBoardScrollIdle flushes held rail swap once shell frame scroll settles');
});

// Bug: a frame loaded or kept hidden lays #bcol out at 0px, and nothing re-measured or settled
// the free-canvas windows when it became visible, leaving the middle viewport blank.
function makeRevealCtx(over = {}) {
  const rafs = [], docH = {}, winH = {};
  const calls = { invalidate: [], woke: 0, cancelled: [] };
  const col = { clientHeight: 700, clientWidth: 900 };
  const ctx = {
    calls, rafs, docH, winH, col,
    doc: { hidden: false, documentElement: { hasAttribute: () => false }, addEventListener: (t, f) => { (docH[t] ||= []).push(f); } },
    shHidden: false,
    free: true,
    $: id => (id === 'bcol' ? col : null),
    q: () => [{ wbNear: true }, { wbNear: false }],
    wakeFrames: () => { calls.woke++; },
    BoardViewport: { invalidate: (fl, sync) => { calls.invalidate.push([fl, sync]); }, free: () => ctx.free },
    requestAnimationFrame: fn => { rafs.push(fn); return rafs.length; },
    cancelAnimationFrame: id => { calls.cancelled.push(id); rafs[id - 1] = null; },
    flush() { for (let i = 0; i < 10 && rafs.some(Boolean); i++) rafs.splice(0).forEach(f => f && f()); },
    ...over,
  };
  ctx.window = { addEventListener: (t, f) => { winH[t] = f; } };
  vm.createContext(ctx);
  vm.runInContext(vpDirtySrc + revealSrc + '\nboardRevealInit();', ctx);
  return ctx;
}

test('every hidden-to-visible edge invalidates BoardViewport and wakes near frames with no _skippedHidden gate', () => {
  const ctx = makeRevealCtx();
  ctx.shHidden = true;
  docEmit(ctx, 'ws-page-visibility');
  assert.equal(ctx.calls.invalidate.length, 0, 'hiding never invalidates');
  ctx.shHidden = false;
  docEmit(ctx, 'ws-page-visibility');
  assert.equal(ctx.calls.invalidate.length, 0, 'the edge itself settles nothing synchronously');
  assert.equal(ctx.rafs.filter(Boolean).length, 1, 'the visible edge queues one coalesced reveal');
  ctx.flush();
  assert.deepEqual(ctx.calls.invalidate, [[41, true]], 'visible edge invalidates BoardViewport with layout+viewport+reveal flags');
  assert.equal(ctx.calls.woke, 1, 'visible edge wakes only near frames');
});

test('boardRevealSchedule coalesces repeated calls to one rAF pass and cancels superseded frames', () => {
  const ctx = makeRevealCtx();
  vm.runInContext('boardRevealSchedule(); boardRevealSchedule(); boardRevealSchedule();', ctx);
  assert.equal(ctx.rafs.filter(Boolean).length, 1, 'only the latest scheduled frame stays pending');
  assert.equal(ctx.calls.cancelled.length, 2);
  ctx.flush();
  assert.equal(ctx.calls.invalidate.length, 1, 'three requests invalidate exactly once; cancelled passes never fire');
  assert.equal(ctx.rafs.filter(Boolean).length, 0, 'idle again: no frames scheduled');
});

test('visibilitychange, pageshow, and filter/tab transitions schedule a reveal; free-only gates on BoardViewport.free()', () => {
  const ctx = makeRevealCtx();
  ctx.doc.hidden = true;
  docEmit(ctx, 'visibilitychange');
  assert.equal(ctx.rafs.length, 0, 'becoming hidden does not schedule');
  ctx.doc.hidden = false;
  docEmit(ctx, 'visibilitychange');
  ctx.flush();
  assert.equal(ctx.calls.invalidate.length, 1);
  ctx.winH.pageshow();
  ctx.flush();
  assert.equal(ctx.calls.invalidate.length, 2);
  ctx.free = false;
  vm.runInContext('boardRevealSchedule(true);', ctx);
  assert.equal(ctx.rafs.length, 0, 'filter/tab/view transitions skip boards outside free presentation');
  ctx.free = true;
  vm.runInContext('boardRevealSchedule(true);', ctx);
  ctx.flush();
  assert.equal(ctx.calls.invalidate.length, 3);
  ctx.shHidden = true;
  vm.runInContext('boardRevealSchedule();', ctx);
  ctx.flush();
  assert.equal(ctx.calls.invalidate.length, 3, 'a pass that lands while hidden is dropped');
});

test('vpAttachColObserver only marks the viewport for re-measure: #bcol sizes are never forwarded (col.clientHeight is the one viewH source)', () => {
  const col = { querySelector: () => null };
  const recorded = [];
  let roCb = null;
  const ctx = {
    Set, Map,
    window: {},
    ResizeObserver: function (cb) { roCb = cb; this.observe = () => {}; this.disconnect = () => {}; },
    BoardViewport: { generation: () => 1, recordViewportSizes: p => recorded.push(p) },
    anchorToolbarFace: () => null,
  };
  vm.createContext(ctx);
  vm.runInContext(scrollSrc + '\nvpAttachColObserver(col);', Object.assign(ctx, { col }));
  const rep = (w, h) => [{ target: col, contentBoxSize: [{ inlineSize: w, blockSize: h }], contentRect: { width: w, height: h } }];
  // MEASURE reads col.clientHeight itself and skips a 0-height (hidden) column,
  // so a transient 0x0 report and a real box both just request a re-measure.
  roCb(rep(0, 0));
  roCb(rep(800, 420));
  assert.deepEqual(JSON.parse(JSON.stringify(recorded)), [{}, {}], 'column reports carry no width/height');
  assert.match(gestureSrc, /viewH = bounded \? col\.clientHeight : 0;/, 'MEASURE derives viewH from col.clientHeight');
});

test('session switch (shown:true) schedules a coalesced reveal after showRegions and mountFramesPaced; anchor no longer gates on _skippedHidden', () => {
  // The shown:true handler: hidden flag, native-browser relay, then page visibility.
  const shownAt = dashSrc.indexOf('shHidden = false;\n        if (window.WsWebNative) window.WsWebNative.frameHidden(false);\n        syncPageVisibility();');
  assert.notEqual(shownAt, -1, 'shown:true handler anchor (shHidden -> frameHidden(false) -> syncPageVisibility) must exist');
  const shown = dashSrc.slice(shownAt);
  const iShow = shown.indexOf('showRegions();'), iMount = shown.indexOf('mountFramesPaced(doc);'), iReveal = shown.indexOf('boardRevealSchedule()');
  assert.ok(iShow > 0 && iMount > iShow && iReveal > iMount && iReveal < shown.indexOf('queue();'), 'reveal is scheduled once the held board swap and frames were applied');
  assert.ok(!anchorSrc.includes('freeHeightCache._skippedHidden) {'), 'ws-page-visibility handler is no longer gated on _skippedHidden');
  assert.ok(anchorSrc.includes('boardRevealInit()'));
});

function docEmit(ctx, type) { (ctx.docH[type] || []).forEach(f => f()); }
