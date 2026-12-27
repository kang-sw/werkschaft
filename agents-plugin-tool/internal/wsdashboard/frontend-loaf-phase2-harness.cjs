// Pure Node: LoAF Phase 2 counting & BoardViewport regression tests for
// wswhiteboard stream history (stream.js, stream-navigation.js, stream-panels.js,
// page-stream.css) and session reset wiring (dashboard-session-reset.js).
const { test } = require('node:test');
const fs = require('node:fs');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const path = require('node:path');
const { readAssetSource } = require('./testdata/asset-source.cjs');

const wbDir = path.join(__dirname, '../wswhiteboard');
const prelude = fs.readFileSync(path.join(wbDir, 'check_form_test.go'), 'utf8')
  .split('const formPrelude = `')[1].split('`')[0];

function defaultStreamBundle() {
  return readAssetSource('wswhiteboard', 'stream.js')
    .replace('var kit = viewKit(window);', 'var kit = window.historyKit;');
}

// Build a deterministic fake-DOM + fake-layout + controllable-slice harness
// around the real stream.js / stream-navigation.js / stream-panels.js bundle.
function createHarness(bundleSource) {
  const ctx = {
    console,
    Map,
    Set,
    WeakMap,
    WeakSet,
    Promise,
    Date,
    Math,
    Number,
    String,
    Array,
    Object,
    RegExp,
    Error,
    encodeURIComponent,
    decodeURIComponent,
    parseFloat,
    parseInt,
    isFinite,
    isNaN,
    BOARD: '',
    BODY_CLASS: '',
    CustomEvent: function CustomEvent(type, init) {
      this.type = type;
      this.bubbles = !!(init && init.bubbles);
      this.detail = init && init.detail;
    },
  };
  vm.createContext(ctx);
  vm.runInContext(prelude, ctx);
  // Browser sibling navigation is used by deferred history host resolution.
  vm.runInContext(`Object.defineProperty(E.prototype, 'previousElementSibling', {
    get: function () {
      if (!this.parentElement) return null;
      var kids = this.parentElement.children;
      return kids[kids.indexOf(this) - 1] || null;
    }
  });`, ctx);

  const stat = {
    dirty: false,
    forcedLayouts: 0,
    reads: 0,
    task: 'sync',
    readTasks: {},
    writes: 0,
    parses: 0,
    sliceParses: [],
    currentSliceParses: 0,
    keepCount: 0,
    keepApplies: 0,
    ownCalls: [],
    scrollJumps: [],
  };

  function markWrite() {
    stat.writes++;
    stat.dirty = true;
  }
  function markRead() {
    stat.reads++;
    stat.readTasks[stat.task] = (stat.readTasks[stat.task] || 0) + 1;
    if (stat.dirty) {
      stat.forcedLayouts++;
      stat.dirty = false;
    }
  }

  function wrapStyle(raw) {
    const base = raw && typeof raw === 'object' ? raw : {};
    return new Proxy(base, {
      set(target, prop, val) {
        markWrite();
        target[prop] = val;
        return true;
      },
      get(target, prop) { return target[prop] || ''; },
    });
  }

  // Extend formPrelude's E prototype (same contract as stream_lazy_target_test.go)
  // plus fake-layout write/read tracking.
  const E = vm.runInContext('E', ctx);
  const one = vm.runInContext('one', ctx);
  const proto = E.prototype;

  Object.defineProperties(proto, {
    id: { get() { return this.attrs.id || ''; }, configurable: true },
    className: {
      get() { return this.getAttribute('class') || ''; },
      set(v) { this.setAttribute('class', v); },
      configurable: true,
    },
    tagName: { get() { return (this.tag || '').toUpperCase(); }, configurable: true },
    nodeType: { get() { return this.tag === '#fragment' ? 11 : 1; }, configurable: true },
    parentElement: { get() { return this.parent && this.parent.nodeType === 1 ? this.parent : null; }, configurable: true },
    parentNode: { get() { return this.parent; }, configurable: true },
    firstChild: { get() { return this.children[0] || null; }, configurable: true },
    nextElementSibling: {
      get() {
        if (!this.parent) return null;
        const idx = this.parent.children.indexOf(this);
        return idx >= 0 ? this.parent.children[idx + 1] || null : null;
      },
      configurable: true,
    },
    isConnected: {
      get() { return !!(ctx.root && ctx.root.contains(this)); },
      configurable: true,
    },
    open: {
      get() { return this.hasAttribute('open'); },
      set(v) {
        if (v) this.setAttribute('open', '');
        else this.removeAttribute('open');
      },
      configurable: true,
    },
  });

  proto.matches = function (s) {
    return s.split(',').some(p => one(this, p.trim()));
  };
  const origQueryAll = proto.querySelectorAll;
  proto.querySelectorAll = function (s) {
    if (s === '*') return ctx.desc(this, []);
    // The prelude's sel anchors a leading ">" at the queried element, which is
    // what ":scope >" means, so drop ":scope" from each alternative.
    return origQueryAll.call(this, s.split(',').map(p => p.trim().replace(/^:scope\s*>\s*/, '> ')).join(','));
  };
  proto.querySelector = function (s) { return this.querySelectorAll(s)[0] || null; };
  const origClosest = proto.closest;
  proto.closest = function (s) {
    return origClosest.call(this, s[0] === '#' ? '[id="' + s.slice(1) + '"]' : s);
  };
  proto.remove = function () {
    if (this.parent) {
      markWrite();
      const idx = this.parent.children.indexOf(this);
      if (idx >= 0) this.parent.children.splice(idx, 1);
      this.parent = null;
    }
  };
  proto.removeChild = function (child) {
    if (child && child.parent === this) child.remove();
    return child;
  };
  proto.insertBefore = function (n, b) {
    markWrite();
    const nodes = n.tag === '#fragment' ? n.children.slice() : [n];
    nodes.forEach(c => c.remove());
    const i = b ? this.children.indexOf(b) : this.children.length;
    this.children.splice(i < 0 ? this.children.length : i, 0, ...nodes);
    nodes.forEach(c => { c.parent = this; });
    return n;
  };
  proto.appendChild = function (n) {
    this.insertBefore(n, null);
    return n;
  };
  const origSetAttribute = proto.setAttribute;
  proto.setAttribute = function (k, v) {
    markWrite();
    return origSetAttribute.call(this, k, v);
  };
  const origRemoveAttribute = proto.removeAttribute;
  proto.removeAttribute = function (k) {
    markWrite();
    return origRemoveAttribute.call(this, k);
  };
  proto.cloneNode = function (deep) {
    const n = new E(this.tag, Object.assign({}, this.attrs));
    n.style = wrapStyle(n.style);
    if (deep) this.children.forEach(c => n.appendChild(c.cloneNode(true)));
    if (this.content) {
      n.content = this.content.cloneNode(deep);
    } else if (this.tag === 'template') {
      n.content = new E('#fragment');
    }
    return n;
  };
  proto.getBoundingClientRect = function () {
    markRead();
    if (typeof this._rectHeight === 'number') {
      return { top: this._rectTop || 0, bottom: (this._rectTop || 0) + this._rectHeight, left: 0, right: 300, width: 300, height: this._rectHeight };
    }
    if (this.matches && this.matches('.timeline-row')) {
      const h = +(this.getAttribute('data-h') || 20);
      return { top: 0, bottom: h, left: 0, right: 300, width: 300, height: h };
    }
    if (this.matches && this.matches('.history-live')) {
      const rows = this.children.filter(c => c.matches && c.matches('.timeline-row'));
      const sum = rows.reduce((s, r) => s + (+(r.getAttribute('data-h') || 20)), 0);
      const minH = parseFloat((this.style && this.style.minHeight) || 0) || 0;
      const h = Math.max(sum, minH, this._baseHeight || 0);
      return { top: 0, bottom: h, left: 0, right: 300, width: 300, height: h };
    }
    return { top: 0, bottom: 100, left: 0, right: 300, width: 300, height: 100 };
  };
  proto.getClientRects = function () {
    markRead();
    return [this.getBoundingClientRect()];
  };
  proto.dispatchEvent = function () { return true; };

  function templates(n) {
    n.querySelectorAll('template').reverse().forEach(t => {
      t.content = new E('#fragment');
      t.children.slice().forEach(c => t.content.appendChild(c));
    });
    (function attachStyle(node) {
      if (!node) return;
      node.style = wrapStyle(node.style);
      (node.children || []).forEach(attachStyle);
      if (node.content) attachStyle(node.content);
    })(n);
    return n;
  }

  const origParse = ctx.parse;
  ctx.parse = function (html) {
    return templates(origParse(html));
  };

  const docListeners = {};
  ctx.document = {
    hidden: false,
    documentElement: new E('html'),
    body: new E('body'),
    addEventListener(type, fn) {
      (docListeners[type] = docListeners[type] || []).push(fn);
    },
    createElement(tag) {
      const n = new E(String(tag).toLowerCase());
      n.style = wrapStyle(n.style);
      if (n.tag === 'template') {
        n.content = new E('#fragment');
        Object.defineProperty(n, 'innerHTML', {
          set(html) {
            stat.parses++;
            stat.currentSliceParses++;
            n.content = ctx.parse(html);
            n.content.tag = '#fragment';
          },
          get() { return ''; },
          configurable: true,
        });
      }
      return n;
    },
    importNode(node, deep) {
      return node.cloneNode(!!deep);
    },
    querySelectorAll(s) { return ctx.root ? ctx.root.querySelectorAll(s) : []; },
    querySelector(s) { return ctx.root ? ctx.root.querySelector(s) : null; },
  };
  ctx.document.documentElement.style = wrapStyle(ctx.document.documentElement.style);
  ctx.document.body.style = wrapStyle(ctx.document.body.style);

  // Controllable slice queues (requestIdleCallback, requestAnimationFrame, setTimeout).
  let nextId = 1;
  const idleQueue = new Map();
  const rafQueue = new Map();
  const timerQueue = new Map();
  const cancelledIds = new Set();

  function requestIdleCallback(fn) {
    const id = nextId++;
    idleQueue.set(id, fn);
    return id;
  }
  function cancelIdleCallback(id) {
    cancelledIds.add(id);
    idleQueue.delete(id);
  }
  function requestAnimationFrame(fn) {
    const id = nextId++;
    rafQueue.set(id, fn);
    return id;
  }
  function cancelAnimationFrame(id) {
    cancelledIds.add(id);
    rafQueue.delete(id);
  }
  function setTimeoutFake(fn) {
    const id = nextId++;
    timerQueue.set(id, fn);
    return id;
  }
  function clearTimeoutFake(id) {
    cancelledIds.add(id);
    timerQueue.delete(id);
  }

  // Controllable visibility + watch + keep kit.
  const watches = [];
  const seenMap = new WeakMap();
  const visibleMap = new WeakMap();
  const scrollerMap = new WeakMap();
  const defaultScroller = new E('div', { id: 'bcol' });
  defaultScroller.scrollTop = 120;
  defaultScroller._rectHeight = 600;
  const keepEvents = [];

  const ownedScrollers = new WeakSet();
  let unwatchCount = 0;
  const historyKit = {
    watch(node, opt) {
      const w = { node, opt: opt || {}, unwatched: false };
      watches.push(w);
      return {
        node,
        unwatch() {
          unwatchCount++;
          w.unwatched = true;
        },
      };
    },
    unwatch(handle) {
      if (handle && handle.unwatch) handle.unwatch();
    },
    seen(node, margin) {
      const s = seenMap.get(node);
      if (!s) return null;
      return typeof s === 'object' && 'visible' in s ? s : (margin ? s[margin] || null : s.default || null);
    },
    rendered(node) {
      if (!node || node.hidden) return false;
      if (node.hasAttribute && (node.hasAttribute('data-wb-virtual') || node.hasAttribute('data-state-filtered'))) return false;
      const off = node.getAttribute && node.getAttribute('data-wb-offwindow');
      if (off === 'hidden' || off === 'parked') return false;
      return true;
    },
    own(list) {
      stat.ownCalls.push(list.slice());
      list.forEach(s => {
        if (s && !ownedScrollers.has(s)) {
          ownedScrollers.add(s);
          if (s.style) { markWrite(); s.style.overflowAnchor = 'none'; }
        }
      });
    },
    snapshot() {
      return {
        scroller(node) { return scrollerMap.get(node) || defaultScroller; },
        visible(node) {
          if (!historyKit.rendered(node)) return false;
          if (visibleMap.has(node)) return !!visibleMap.get(node);
          const s = seenMap.get(node);
          if (s && typeof s.visible === 'boolean') return s.visible;
          return true;
        },
        rendered(node) { return historyKit.rendered(node); },
      };
    },
    keep(node, opt) {
      const scroller = (opt && opt.scroller) || scrollerMap.get(node) || defaultScroller;
      if (opt && opt.capture === false) {
        return { scroller, visible: historyKit.snapshot().visible, apply() {}, end() {} };
      }
      stat.keepCount++;
      const live = node && node.querySelector && node.querySelector('.history-live');
      const beforeH = live ? live.getBoundingClientRect().height : 0;
      keepEvents.push({ type: 'start', node, beforeH });
      return {
        scroller,
        apply() {
          stat.keepApplies++;
          const afterH = live ? live.getBoundingClientRect().height : 0;
          const rowsNow = live ? live.children.filter(c => c.matches && c.matches('.timeline-row')).length : 0;
          const phNow = !!(node && node.querySelector && node.querySelector('[data-wb-history-placeholder]'));
          const minHNow = live && live.style ? live.style.minHeight : '';
          keepEvents.push({ type: 'apply', node, beforeH, afterH, rowsNow, phNow, minHNow });
          if (beforeH > 0 && afterH < beforeH) stat.scrollJumps.push({ beforeH, afterH });
        },
        end() {},
      };
    },
    pin() { return { apply() {}, end() {} }; },
    idle() { return true; },
    jump() { return { apply() {}, end() {} }; },
    place() { return { apply() {}, end() {} }; },
    sweep() {},
  };

  const requests = [];
  ctx.window = {
    document: ctx.document,
    innerHeight: defaultScroller._rectHeight,
    performance: {now: () => 0},
    historyKit,
    wbHistoryFetch(query) {
      return new Promise((resolve, reject) => {
        requests.push({ query, resolve, reject });
      });
    },
    requestIdleCallback,
    cancelIdleCallback,
    requestAnimationFrame,
    cancelAnimationFrame,
    setTimeout: setTimeoutFake,
    clearTimeout: clearTimeoutFake,
    addEventListener() {},
    removeEventListener() {},
  };
  ctx.self = ctx.window;
  ctx.requestIdleCallback = requestIdleCallback;
  ctx.cancelIdleCallback = cancelIdleCallback;
  ctx.requestAnimationFrame = requestAnimationFrame;
  ctx.cancelAnimationFrame = cancelAnimationFrame;
  // layout-phase.js reports caught job failures through a zero-delay global
  // timer. Surface them at the flush even when tests never advance watchdogs.
  // Stream timers use window.setTimeout and stay under the test's control.
  ctx.setTimeout = (fn, delay) => {
    if (!delay && ctx.window.wsLayoutScheduler?.phase()) return fn();
    return setTimeoutFake(fn);
  };
  ctx.clearTimeout = clearTimeoutFake;

  vm.runInContext(fs.readFileSync(path.join(wbDir, 'assets/layout-phase.js'), 'utf8'), ctx);
  vm.runInContext(bundleSource || defaultStreamBundle(), ctx);

  async function drainMicrotasks(turns = 12) {
    stat.currentSliceParses = 0;
    stat.task = 'promise';
    for (let i = 0; i < turns; i++) await Promise.resolve();
    stat.task = 'sync';
    if (stat.currentSliceParses > 0) {
      stat.sliceParses.push(stat.currentSliceParses);
      stat.currentSliceParses = 0;
    }
  }

  async function stepOneIdleSlice(advanceFrame = true) {
    if (advanceFrame && rafQueue.size) { const b = Array.from(rafQueue.entries()); rafQueue.clear(); stat.task = 'frame'; for (const [, r] of b) r(); stat.task = 'sync'; }
    const first = idleQueue.entries().next();
    if (first.done) return false;
    const [id, fn] = first.value;
    idleQueue.delete(id);
    stat.currentSliceParses = 0;
    stat.task = 'slice';
    fn({ didTimeout: false, timeRemaining: () => 10 });
    stat.task = 'promise';
    for (let i = 0; i < 8; i++) await Promise.resolve();
    stat.task = 'sync';
    if (stat.currentSliceParses > 0) {
      stat.sliceParses.push(stat.currentSliceParses);
      stat.currentSliceParses = 0;
    }
    return true;
  }

  function mount(html) {
    const tree = ctx.parse(html);
    ctx.root = tree;
    return tree;
  }

  function resetCounters() {
    stat.dirty = false;
    stat.forcedLayouts = 0;
    stat.reads = 0;
    stat.readTasks = {};
    stat.writes = 0;
  }

  return {
    ctx,
    window: ctx.window,
    document: ctx.document,
    stat,
    watches,
    requests,
    seenMap,
    visibleMap,
    scrollerMap,
    defaultScroller,
    keepEvents,
    idleQueue,
    rafQueue,
    timerQueue,
    cancelledIds,
    docListeners,
    mount,
    setDocument: mount,
    parse: html => ctx.parse(html),
    stepFrame() {
      const list = Array.from(rafQueue.values()); rafQueue.clear();
      stat.task = 'frame';
      list.forEach(fn => fn());
      stat.task = 'sync';
    },
    stepIdle: stepOneIdleSlice,
    dispatchDoc(type, event) {
      (docListeners[type] || []).slice().forEach(fn => fn(event || { type }));
    },
    get unwatchCount() { return unwatchCount; },
    resetUnwatchCount() { unwatchCount = 0; },
    setResizeObserver(RO) {
      ctx.ResizeObserver = RO;
      ctx.window.ResizeObserver = RO;
    },
    resetCounters,
    drainMicrotasks,
    stepOneIdleSlice,
  };
}

function rowHtml(n, h = 20) {
  return `<div class="timeline-row" data-row="e${n}" data-count="1" data-from="e${n}" data-to="e${n}" data-h="${h}"><article class="wb-entry" id="e${n}" data-entry="e${n}"></article></div>`;
}

function gapHtml(lazy, rowsHtml, count) {
  const n = count || 1;
  return `<div class="history-gap" data-count="${n}" data-from="e1" data-to="e${n}"${lazy ? ' data-lazy="1"' : ''}><button data-load="up"></button><button data-load="down" hidden></button><span class="gap-info"><span class="gap-label"></span><span class="gap-sep"></span><span class="gap-range"></span></span><template data-history-gap>${rowsHtml || ''}</template></div>`;
}

function topicHtml(name, opts = {}) {
  const attrs = [`class="topic"`, `data-topic="${name}"`];
  if (opts.th) attrs.push(`data-th="${opts.th}"`);
  if (opts.offwindow) attrs.push(`data-wb-offwindow="${opts.offwindow}"`);
  if (opts.virtual) attrs.push(`data-wb-virtual="1"`);
  if (opts.stateFiltered) attrs.push(`data-state-filtered="1"`);
  const anchor = opts.anchor || 100;
  const rows = opts.gapRows != null ? opts.gapRows : '';
  const gap = opts.noGap ? '' : gapHtml(!!opts.lazy, rows, opts.gapCount || 1);
  return `<section ${attrs.join(' ')}><div class="wb-history" data-history="${name}"><div class="history-live">${gap}${rowHtml(anchor, opts.anchorH || 20)}</div></div></section>`;
}

function makeRowsRange(from, to, h = 20) {
  let out = '';
  for (let i = from; i <= to; i++) out += rowHtml(i, h);
  return out;
}


module.exports = { test, fs, assert, vm, path, readAssetSource, wbDir, prelude, defaultStreamBundle, createHarness, rowHtml, gapHtml, topicHtml, makeRowsRange };
