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
  const defaultScroller = { id: 'bcol', scrollTop: 120, style: {} };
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
        return { scroller, visible: visibleMap.has(node) ? !!visibleMap.get(node) : true, apply() {}, end() {} };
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
  ctx.setTimeout = setTimeoutFake;
  ctx.clearTimeout = clearTimeoutFake;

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

  async function stepOneIdleSlice() {
    if (rafQueue.size) { const b = Array.from(rafQueue.entries()); rafQueue.clear(); stat.task = 'frame'; for (const [, r] of b) r(); stat.task = 'sync'; }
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

test('progressBatch skips offscreen topics with zero speculative rows and forces at most one layout per round', async () => {
  const h = createHarness();
  const gapRows20 = makeRowsRange(1, 20, 30); // 20 * 30 = 600px (< 1000px)
  const board = h.mount(
    `<div id="bcol"><div id="r-board">` +
      topicHtml('vis1', { gapRows: gapRows20, gapCount: 20, anchor: 21 }) +
      topicHtml('vis2', { gapRows: gapRows20, gapCount: 20, anchor: 21 }) +
      topicHtml('vis3', { gapRows: gapRows20, gapCount: 20, anchor: 21 }) +
      topicHtml('off-hidden', { gapRows: gapRows20, gapCount: 20, anchor: 21, offwindow: 'hidden' }) +
      topicHtml('off-virtual', { gapRows: gapRows20, gapCount: 20, anchor: 21, virtual: true }) +
      topicHtml('off-parked', { gapRows: gapRows20, gapCount: 20, anchor: 21, offwindow: 'parked' }) +
      topicHtml('off-seen', { gapRows: gapRows20, gapCount: 20, anchor: 21 }) +
      `<details><summary>Collapsed</summary>${topicHtml('off-details', { gapRows: gapRows20, gapCount: 20, anchor: 21 })}</details>` +
    `</div></div>`
  );

  const byName = name => board.querySelectorAll('section.topic').find(s => s.getAttribute('data-topic') === name);
  ['vis1', 'vis2', 'vis3'].forEach(n => {
    h.seenMap.set(byName(n), { visible: true });
    h.visibleMap.set(byName(n), true);
  });
  h.seenMap.set(byName('off-seen'), { visible: false });
  h.visibleMap.set(byName('off-seen'), false);

  h.resetCounters();
  h.window.wbHistory.init(board);
  h.stepFrame();

  // Offscreen topics must have ZERO speculative rows inserted (only their 1 initial anchor row).
  for (const off of ['off-hidden', 'off-virtual', 'off-parked', 'off-seen', 'off-details']) {
    const live = byName(off).querySelector('.history-live');
    const liveRows = live.children.filter(c => c.matches('.timeline-row'));
    assert.equal(liveRows.length, 1, `offscreen topic ${off} must insert zero speculative rows`);
  }

  // Revealed topics all admitted their 20 gap rows + 1 anchor row = 21 rows.
  for (const vis of ['vis1', 'vis2', 'vis3']) {
    const live = byName(vis).querySelector('.history-live');
    const liveRows = live.children.filter(c => c.matches('.timeline-row'));
    assert.equal(liveRows.length, 21, `revealed topic ${vis} should admit its rows`);
  }

  // Offscreen topic deferred via fillLater 800px watch; revealing admits its rows in 1 batched round.
  const offSeenTopic = byName('off-seen');
  const offSeenWatch = h.watches.find(w => w.node === offSeenTopic && w.opt.margin === '800px' && !w.unwatched);
  assert.ok(offSeenWatch, 'offscreen topic deferred via fillLater 800px watch');

  h.seenMap.set(offSeenTopic, { visible: true });
  h.visibleMap.set(offSeenTopic, true);
  h.resetCounters();
  offSeenWatch.opt.onChange({ visible: true });
  h.stepFrame();
  // 1 flush for readyHeight read after take() writes (+ at most 1 for keep.apply); never 1 per row!
  assert.ok(h.stat.forcedLayouts <= 2, `revealed round forcedLayouts=${h.stat.forcedLayouts} (expected <= 2)`);
  const admittedNow = offSeenTopic.querySelector('.history-live').children.filter(c => c.matches('.timeline-row'));
  assert.equal(admittedNow.length, 21, 'revealing off-seen admits all 20 rows');
});

test('multi-topic reveal parses hydrateWith templates in separate slices (at most 1 topic parse per slice)', async () => {
  const h = createHarness();
  const names = ['t1', 't2', 't3', 't4'];
  const board = h.mount(
    `<div id="bcol"><div id="r-board">` +
      names.map(n => topicHtml(n, { lazy: true, gapCount: 3, anchor: 10 })).join('') +
    `</div></div>`
  );
  const topicOf = name => board.querySelectorAll('section.topic').find(s => s.getAttribute('data-topic') === name);
  names.forEach(n => {
    h.seenMap.set(topicOf(n), { visible: false });
    h.visibleMap.set(topicOf(n), false);
  });

  h.window.wbHistory.init(board);
  h.stepFrame();
  const nearWatches = h.watches.filter(w => w.opt.margin === '800px');
  assert.equal(nearWatches.length, 4, 'all 4 lazy topics armed with 800px fillLater watch');

  // Reveal all 4 topics in ONE frame.
  nearWatches.forEach(w => {
    h.seenMap.set(w.node, { visible: true });
    h.visibleMap.set(w.node, true);
    w.opt.onChange({ visible: true });
  });

  for (const n of names) {
    assert.equal(topicOf(n).querySelector('.history-gap').getAttribute('data-loading'), '1');
    assert.ok(topicOf(n).querySelector('.wb-history > .wb-history-placeholder > .wb-history-spin'), `spinner mounted inside ${n}`);
    const blocks = topicOf(n).querySelector('.gap-info .ws-spin-blocks');
    assert.ok(blocks, 'horizontal history text gets its own block strip');
    assert.equal(blocks.children.length, 3);
    assert.equal(blocks.getAttribute('aria-hidden'), 'true');
  }

  await h.drainMicrotasks();
  assert.equal(h.requests.length, 1, '4 revealed topics coalesce into 1 batched fetch');
  assert.equal(h.requests[0].query, 'name=t1&name=t2&name=t3&name=t4');

  const fullPayload = names.map(n => ({
    name: n,
    html: topicHtml(n, { lazy: false, gapRows: makeRowsRange(7, 9, 20), gapCount: 3, anchor: 10 }),
  }));
  h.requests[0].resolve(fullPayload);

  // First hydrate uses slice scheduler (not microtask).
  await h.drainMicrotasks();
  assert.equal(h.stat.parses, 0);
  assert.equal(h.idleQueue.size, 1);
  assert.equal(await h.stepOneIdleSlice(), true);
  assert.equal(h.stat.parses, 1, 'slice 0 parses at most 1 topic');
  assert.deepEqual(h.stat.sliceParses, [1]);
  assert.equal(!!topicOf('t1').querySelector('.history-gap[data-loading]'), false);
  assert.equal(!!topicOf('t1').querySelector('.history-gap[data-lazy]'), false);
  assert.equal(topicOf('t2').querySelector('.history-gap').getAttribute('data-loading'), '1');
  assert.equal(h.idleQueue.size, 1);

  // Step through remaining 3 slices: strictly 1 topic parse per slice.
  for (let i = 1; i < names.length; i++) {
    const stepped = await h.stepOneIdleSlice();
    assert.equal(stepped, true, `slice ${i} runs`);
    assert.equal(h.stat.parses, i + 1, `cumulative parses after slice ${i}`);
  }
  assert.deepEqual(h.stat.sliceParses, [1, 1, 1, 1], 'every slice parsed strictly 1 topic');
  assert.equal(Math.max(...h.stat.sliceParses), 1, 'max parses per slice === 1');

  h.stepFrame();
  for (const n of names) {
    assert.equal(!!topicOf(n).querySelector('.history-gap[data-lazy]'), false, `${n} hydrated`);
    assert.equal(!!topicOf(n).querySelector('[data-wb-history-placeholder]'), false, `${n} placeholder cleared after live rows landed`);
    const rows = topicOf(n).querySelector('.history-live').children.filter(c => c.matches('.timeline-row'));
    assert.equal(rows.length, 4, `${n} admitted 3 history rows + 1 anchor row`);
  }
});

test('WINDOW_PX fill spreads rounds over slices without loading beyond WINDOW_PX and preserves chronological order & cursor', async () => {
  const h = createHarness();
  // 100 gap rows x 20px = 2000px (> WINDOW_PX = 1000px), plus anchor e101 (20px).
  const board = h.mount(
    `<div id="bcol"><div id="r-board">` +
      topicHtml('long', { gapRows: makeRowsRange(1, 100, 20), gapCount: 100, anchor: 101, anchorH: 20 }) +
    `</div></div>`
  );
  const topic = board.querySelector('section.topic');
  h.seenMap.set(topic, { visible: true });
  h.visibleMap.set(topic, true);

  h.window.wbHistory.init(board);
  h.stepFrame();

  // Round 1 (in init): anchor e101 (20px) + first 32 rows (e69..e100 = 640px) = 660px < 1000px.
  const live = topic.querySelector('.history-live');
  const round1Rows = live.children.filter(c => c.matches('.timeline-row'));
  assert.equal(round1Rows.length, 33, 'Round 1 admits 32 gap rows + 1 anchor row');
  assert.equal(round1Rows[0].getAttribute('data-row'), 'e69');
  assert.equal(round1Rows[round1Rows.length - 1].getAttribute('data-row'), 'e101');
  assert.equal(h.idleQueue.size, 1, 'Round 2 yielded to next session-scoped slice');

  // Round 2 (slice 2): admits 17 more rows (e52..e68 = 340px -> total 1000px === WINDOW_PX) and stops!
  h.resetCounters();
  const ran2 = await h.stepOneIdleSlice();
  assert.equal(ran2, true, 'Round 2 slice executed');
  assert.ok(h.stat.forcedLayouts <= 2, `Round 2 forced at most 1 layout (+ keep.apply): got ${h.stat.forcedLayouts}`);
  assert.equal(h.idleQueue.size, 0, 'fill stops once WINDOW_PX (1000px) reached');

  const round2Rows = live.children.filter(c => c.matches('.timeline-row'));
  assert.equal(round2Rows.length, 50, 'exactly 50 rows (50 x 20px = 1000px === WINDOW_PX), never loads beyond WINDOW_PX');
  const ids = Array.from(round2Rows, r => r.getAttribute('data-row'));
  const expected = [];
  for (let i = 52; i <= 101; i++) expected.push('e' + i);
  assert.deepEqual(ids, expected, 'exact chronological message order preserved');

  // Inert history cursor intact: e1..e51 remain inside template[data-history-gap].
  const gap = live.querySelector('.history-gap');
  assert.ok(gap, 'remaining history gap stays present');
  assert.equal(gap.getAttribute('data-count'), '51', '51 earlier rows remain inert in gap');
  const inertRows = gap.querySelector('template[data-history-gap]').content.children;
  assert.equal(inertRows.length, 51);
  assert.equal(inertRows[0].getAttribute('data-row'), 'e1');
  assert.equal(inertRows[inertRows.length - 1].getAttribute('data-row'), 'e51');
});

test('wbHistory.reset cancels queued hydrate slices, fill slices, and active watches; dashboard-session-reset wires it', async () => {
  const h = createHarness();
  const board = h.mount(
    `<div id="bcol"><div id="r-board">` +
      topicHtml('long', { gapRows: makeRowsRange(1, 100, 10), gapCount: 100, anchor: 101 }) +
      topicHtml('lazy1', { lazy: true, gapCount: 2, anchor: 10 }) +
      topicHtml('lazy2', { lazy: true, gapCount: 2, anchor: 10 }) +
      topicHtml('lazy3', { lazy: true, gapCount: 2, anchor: 10 }) +
      `<button class="closed-more" data-closed-next="1">More</button>` +
      `<template data-history-topic="closed-a" data-lazy="1"></template>` +
    `</div></div>`
  );
  const topicOf = name => board.querySelectorAll('section.topic').find(s => s.getAttribute('data-topic') === name);
  h.seenMap.set(topicOf('long'), { visible: true });
  h.visibleMap.set(topicOf('long'), true);
  ['lazy1', 'lazy2', 'lazy3'].forEach(n => {
    h.seenMap.set(topicOf(n), { visible: false });
    h.visibleMap.set(topicOf(n), false);
  });

  h.window.wbHistory.init(board);
  h.stepFrame();
  assert.equal(h.idleQueue.size, 1, 'long topic Round 2 queued');

  const p = h.window.wbHistory.hydrateAll(board);
  await h.drainMicrotasks();
  assert.equal(h.requests.length, 1);
  h.requests[0].resolve([
    { name: 'lazy1', html: topicHtml('lazy1', { lazy: false, gapRows: makeRowsRange(8, 9), gapCount: 2, anchor: 10 }) },
    { name: 'lazy2', html: topicHtml('lazy2', { lazy: false, gapRows: makeRowsRange(8, 9), gapCount: 2, anchor: 10 }) },
    { name: 'lazy3', html: topicHtml('lazy3', { lazy: false, gapRows: makeRowsRange(8, 9), gapCount: 2, anchor: 10 }) },
  ]);
  await h.drainMicrotasks();
  assert.equal(h.stat.parses, 0);
  await h.stepOneIdleSlice(); // long Round 2 -> queues Round 3
  assert.equal(await h.stepOneIdleSlice(), true); // lazy1 -> queues lazy2..3
  assert.equal(h.stat.parses, 1);

  const liveBeforeReset = topicOf('long').querySelector('.history-live').children.filter(c => c.matches('.timeline-row')).length;

  // Reset mid-queue (simulating session switch).
  h.window.wbHistory.reset();

  const res = await p;
  assert.equal(typeof res, 'number', 'hydrateAll promise settles after reset');
  assert.equal(h.idleQueue.size, 0, 'all pending idle slices cancelled');
  assert.ok(h.watches.every(w => w.unwatched), 'all active fillLater & watchDeferred watches unwatched');
  assert.equal(h.stat.parses, 1, 'lazy2 & lazy3 never parsed after reset');
  assert.equal(topicOf('long').querySelector('.history-live').children.filter(c => c.matches('.timeline-row')).length, liveBeforeReset, 'no rows inserted after reset');

  const resetSrc = readAssetSource('wsdashboard', 'dashboard-session-reset.js');
  assert.match(resetSrc, /window\.wbHistory\s*&&\s*window\.wbHistory\.reset/, 'dashboard-session-reset.js calls window.wbHistory.reset()');
});

test('trailing lazy topic template hydrates once on bottom-reach band of its existing rendered host, never inserting sibling hosts', async () => {
  const h = createHarness();
  const board = h.mount(
    `<div id="bcol"><div id="r-board">` +
      topicHtml('open1', { noGap: true, anchor: 5 }) +
      `<button class="closed-more" data-closed-next="1">Load older</button>` +
      `<template data-history-topic="closed-1" data-lazy="1"></template>` +
      `<template data-history-topic="closed-2" data-lazy="1"></template>` +
      `<details><summary>Older archive</summary><template data-history-topic="closed-3" data-lazy="1"></template></details>` +
    `</div></div>`
  );
  const rBoard = board.querySelector('[id="r-board"]');
  const initialDirectChildren = rBoard.children.slice();
  const moreBtn = board.querySelector('button.closed-more');
  const summary = board.querySelector('summary');

  h.window.wbHistory.init(board);
  h.stepFrame();

  // ZERO sibling placeholder or wrapper divs inserted into #r-board!
  assert.deepEqual(rBoard.children, initialDirectChildren, '#r-board direct children strictly unchanged');

  // Watches attach ONLY to existing rendered hosts (button.closed-more and summary), NEVER to <template>.
  const deferredWatches = h.watches.filter(w => w.opt.margin === '800px');
  assert.ok(deferredWatches.some(w => w.node === moreBtn), 'trailing templates after button.closed-more watch button.closed-more');
  assert.ok(deferredWatches.some(w => w.node === summary), 'template inside closed <details> watches its <summary>');
  assert.equal(deferredWatches.some(w => w.node.tagName === 'TEMPLATE'), false, 'never watches <template> directly');

  // While host is offscreen, ZERO requests.
  const moreWatch = deferredWatches.find(w => w.node === moreBtn);
  moreWatch.opt.onChange({ visible: false });
  await h.drainMicrotasks();
  assert.equal(h.requests.length, 0, 'offscreen host triggers zero fetches');

  // Host enters 800px band: ONE batched fetch for closed-1 & closed-2.
  moreWatch.opt.onChange({ visible: true });
  await h.drainMicrotasks();
  assert.equal(h.requests.length, 1, 'entering 800px band fetches trailing lazy topics once');
  assert.equal(h.requests[0].query, 'name=closed-1&name=closed-2');

  h.requests[0].resolve([
    { name: 'closed-1', html: topicHtml('closed-1', { lazy: false, gapRows: makeRowsRange(1, 2), gapCount: 2, anchor: 3 }) },
    { name: 'closed-2', html: topicHtml('closed-2', { lazy: false, gapRows: makeRowsRange(1, 2), gapCount: 2, anchor: 3 }) },
  ]);
  await h.drainMicrotasks();
  assert.equal(h.stat.parses, 0);
  await h.stepOneIdleSlice();
  assert.equal(h.stat.parses, 1, 'slice 0 parses only closed-1');
  await h.stepOneIdleSlice();
  assert.equal(h.stat.parses, 2, 'slice 1 parses closed-2 in separate slice');

  // Both templates hydrated in place (still inert <template>, no premature unwrapping or sibling nodes).
  const tpls = board.querySelectorAll('template[data-history-topic]');
  assert.equal(tpls[0].hasAttribute('data-lazy'), false, 'closed-1 no longer lazy');
  assert.ok(tpls[0].content.querySelector('section.topic[data-topic="closed-1"]'), 'closed-1 hydrated into template.content');
  assert.equal(tpls[1].hasAttribute('data-lazy'), false, 'closed-2 no longer lazy');
  assert.ok(tpls[1].content.querySelector('section.topic[data-topic="closed-2"]'), 'closed-2 hydrated into template.content');
  assert.deepEqual(rBoard.children, initialDirectChildren, '#r-board direct children still unchanged after hydration');

  // Re-triggering or re-init does NOT fetch closed-1 or closed-2 a second time.
  moreWatch.opt.onChange({ visible: true });
  h.window.wbHistory.init(board);
  h.stepFrame();
  await h.drainMicrotasks();
  assert.equal(h.requests.length, 1, 'hydrates strictly once');
});

test('data-board-free / BoardViewport regression (b2e233c3a guardrails): zero non-topic direct children under #r-board, zero orphan .spin on offscreen/collapsed cards, atomic height-preserving refresh', async () => {
  const h = createHarness();
  let trailing = '';
  for (let i = 0; i < 20; i++) trailing += `<template data-history-topic="closed-${i}" data-lazy="1"></template>`;

  const board = h.mount(
    `<div id="bcol" data-board-free="1"><div id="r-board">` +
      topicHtml('live-a', { lazy: false, gapRows: makeRowsRange(1, 20, 20), gapCount: 20, anchor: 21, anchorH: 20 }) +
      topicHtml('off-virtual', { lazy: true, gapCount: 5, anchor: 10, offwindow: 'hidden', virtual: true }) +
      topicHtml('off-parked', { lazy: true, gapCount: 5, anchor: 10, offwindow: 'parked' }) +
      `<button class="closed-more" data-closed-next="1">Older topics</button>` +
      trailing +
    `</div></div>`
  );
  const rBoard = board.querySelector('[id="r-board"]');
  const topicOf = name => board.querySelectorAll('section.topic').find(s => s.getAttribute('data-topic') === name);
  h.seenMap.set(topicOf('live-a'), { visible: true });
  h.visibleMap.set(topicOf('live-a'), true);

  h.window.wbHistory.init(board);
  h.stepFrame();

  // 1. ZERO non-section.topic / non-button.closed-more / non-template placeholder direct children under #r-board!
  const illegalDirect = rBoard.children.filter(c =>
    !(c.matches('section.topic[data-topic]') || c.matches('button.closed-more') || c.matches('template[data-history-topic]'))
  );
  assert.equal(illegalDirect.length, 0, 'ZERO placeholder divs or non-topic direct children under #r-board');
  assert.equal(board.querySelectorAll('.wb-topic-placeholder').length, 0, 'legacy .wb-topic-placeholder never created');

  // 2. ZERO orphan .spin / .wb-history-placeholder on offscreen/virtual/parked cards,
  // even if a stale IO onChange({visible:true}) fires while blocked!
  const offVirtualWatch = h.watches.find(w => w.node === topicOf('off-virtual'));
  const offParkedWatch = h.watches.find(w => w.node === topicOf('off-parked'));
  assert.ok(offVirtualWatch && offParkedWatch);
  offVirtualWatch.opt.onChange({ visible: true });
  offParkedWatch.opt.onChange({ visible: true });
  await h.drainMicrotasks();
  assert.equal(topicOf('off-virtual').querySelectorAll('.wb-history-spin, .spin, .wb-history-placeholder').length, 0, 'zero orphan spinners on virtualized offwindow card');
  assert.equal(topicOf('off-parked').querySelectorAll('.wb-history-spin, .spin, .wb-history-placeholder').length, 0, 'zero orphan spinners on parked card');
  assert.equal(h.requests.length, 0, 'blocked offscreen cards do not trigger fetches');

  // 3. Topic refresh (↻ / swap): capture records live-a height (21 * 20 = 420px).
  const snap = h.window.wbHistory.capture(board);
  assert.equal(snap.find(s => s.key === 'live-a').rows.length, 21);

  // Replace live-a with a fresh lazy shell (as a refresh/swap delivers) and restore().
  const freshBoard = h.mount(
    `<div id="bcol" data-board-free="1"><div id="r-board">` +
      topicHtml('live-a', { lazy: true, gapCount: 20, anchor: 21, anchorH: 20 }) +
      `<button class="closed-more" data-closed-next="1">Older topics</button>` +
      trailing +
    `</div></div>`
  );
  const freshRBoard = freshBoard.querySelector('[id="r-board"]');
  const freshA = freshBoard.querySelector('section.topic[data-topic="live-a"]');
  h.seenMap.set(freshA, { visible: true });
  h.visibleMap.set(freshA, true);

  h.keepEvents.length = 0;
  h.stat.scrollJumps.length = 0;
  h.window.wbHistory.restore(freshBoard, snap);

  // While rehydrate fetch is in flight:
  // - Placeholder mounts STRICTLY inside section.topic[data-topic="live-a"] > .wb-history
  // - Reserved minHeight holds the 420px height continuously (no collapse!)
  // - ZERO direct-child placeholders in #r-board
  const ph = freshA.querySelector('.wb-history > .wb-history-placeholder');
  assert.ok(ph, 'reserved-height placeholder mounted strictly inside section.topic > .wb-history');
  assert.ok(ph.querySelector('.wb-history-spin'), 'spinner inside placeholder');
  assert.equal(ph.closest('section.topic'), freshA, 'placeholder belongs to section.topic');
  assert.equal(freshRBoard.children.some(c => c.matches('.wb-history-placeholder, .wb-topic-placeholder, .wb-history-spin, .spin')), false, 'zero placeholder direct children in #r-board');

  const liveA = freshA.querySelector('.history-live');
  assert.equal(liveA.style.minHeight, '420px', 'reserved minHeight holds last-known 420px height across refresh');
  assert.equal(liveA.getAttribute('data-wb-reserved-h'), '420');
  assert.equal(liveA.getBoundingClientRect().height, 420, 'history box height stays 420px during refresh fetch (no collapse/header bounce)');

  await h.drainMicrotasks();
  assert.equal(h.requests.length, 1);
  assert.equal(h.requests[0].query, 'name=live-a');

  // Resolve refresh fetch: rows replace placeholder atomically in one kit.keep(liveH).
  h.keepEvents.length = 0;
  h.requests[0].resolve([{
    name: 'live-a',
    html: topicHtml('live-a', { lazy: false, gapRows: makeRowsRange(1, 20, 20), gapCount: 20, anchor: 21, anchorH: 20 }),
  }]);
  await h.drainMicrotasks();
  while (await h.stepIdle()) await h.drainMicrotasks();

  // Real 21 rows present, minHeight/placeholder cleared, final height stays 420px.
  const finalRows = liveA.children.filter(c => c.matches('.timeline-row'));
  assert.equal(finalRows.length, 21, 'all 21 history rows restored into live DOM');
  assert.equal(liveA.style.minHeight, '', 'minHeight cleared once real rows replaced placeholder');
  assert.equal(liveA.hasAttribute('data-wb-reserved-h'), false);
  assert.equal(freshA.querySelector('[data-wb-history-placeholder]'), null, 'placeholder removed once live rows landed');
  assert.equal(liveA.getBoundingClientRect().height, 420, 'final height matches reserved 420px with zero collapse/jump');
  assert.equal(h.stat.scrollJumps.length, 0, 'zero scroll/height collapse events during refresh');

  const lastApply = h.keepEvents.filter(e => e.type === 'apply').at(-1);
  assert.ok(lastApply, 'atomic kit.keep apply ran on rehydrate completion');
  assert.equal(lastApply.beforeH, 420);
  assert.equal(lastApply.afterH, 420);
  assert.equal(lastApply.rowsNow, 21);
  assert.equal(lastApply.phNow, false);
  assert.equal(lastApply.minHNow, '');
});

test('page-stream.css invariants hold', () => {
  const css = readAssetSource('wswhiteboard', 'page-stream.css');
  assert.match(css, /\.wb-history-placeholder\s*\{/, 'inside-topic placeholder rule defined');
  assert.match(css, /\.wb-history-placeholder\s*>\s*\.wb-history-spin\s*\{/, 'placeholder spinner rule defined');
  assert.match(css, /\.topic\[data-wb-offwindow\]\s+\.wb-history-placeholder,\s*\.topic\[data-wb-virtual\]\s+\.wb-history-placeholder\s*\{\s*display:\s*none;\s*\}/, 'placeholder hidden on offwindow/virtual topics');
  assert.match(css, /:root\[data-animation-paused\][\s\S]*?\.wb-history-placeholder\s*>\s*\.wb-history-spin[\s\S]*?animation-play-state:\s*paused/, 'animation paused under :root[data-animation-paused]');
  assert.match(css, /@media\s*\(prefers-reduced-motion:\s*reduce\)[\s\S]*?\.wb-history-placeholder\s*>\s*\.wb-history-spin[\s\S]*?animation-play-state:\s*paused/, 'animation paused under prefers-reduced-motion');
  assert.equal(/\.wb-history-placeholder[^\n]*:has\(/.test(css), false, 'no :has() selectors introduced for placeholder rules');
});

test('Important 1: ws-page-visibility resumes slices parked under data-animation-paused without visibilitychange', async () => {
  const h = createHarness();
  const board = h.setDocument(
    '<div id="r-board">' +
      topicHtml('vis-pause', { lazy: true, gapRows: '', gapCount: 10, anchor: 11, anchorH: 20 }) +
      '<template data-history-topic="def-pause" data-lazy></template>' +
    '</div>'
  );
  const sec = board.querySelector('section.topic[data-topic="vis-pause"]');
  h.seenMap.set(sec, { visible: true });
  h.visibleMap.set(sec, true);

  // Shell hides frame via data-animation-paused while browser tab stays visible (document.hidden === false).
  h.document.hidden = false;
  h.document.documentElement.setAttribute('data-animation-paused', '');

  const p = h.window.wbHistory.hydrateAll(board);
  await h.drainMicrotasks();
  assert.equal(h.requests.length, 1);
  h.requests[0].resolve([
    { name: 'vis-pause', html: topicHtml('vis-pause', { lazy: false, gapRows: makeRowsRange(1, 10, 20), gapCount: 10, anchor: 11, anchorH: 20 }) },
    { name: 'def-pause', html: topicHtml('def-pause', { lazy: false, gapRows: '', gapCount: 0, anchor: 1, anchorH: 20 }) },
  ]);
  await h.drainMicrotasks();
  // Hydrate slices are parked while data-animation-paused is set.
  assert.equal(h.idleQueue.size, 0);
  assert.equal(board.querySelector('template[data-history-topic="def-pause"]').hasAttribute('data-lazy'), true);

  // Shell shows frame again via data-animation-paused removal + ws-page-visibility (NO visibilitychange).
  h.document.documentElement.removeAttribute('data-animation-paused');
  h.dispatchDoc('ws-page-visibility');
  assert.ok(h.idleQueue.size > 0, 'ws-page-visibility reschedules parked hydration slice');

  while (await h.stepIdle()) await h.drainMicrotasks();
  await p;
  assert.equal(board.querySelector('template[data-history-topic="def-pause"]').hasAttribute('data-lazy'), false, 'parked hydration completes after ws-page-visibility');

  // Host visibility predicate wsTopVisible overrides document.hidden when framed in native shell.
  h.document.hidden = true;
  h.window.wsTopVisible = () => true;
  const board2 = h.setDocument('<div id="r-board">' + topicHtml('top-vis', { lazy: false, gapRows: makeRowsRange(1, 40, 20), gapCount: 40, anchor: 41, anchorH: 20 }) + '</div>');
  const sec2 = board2.querySelector('section.topic');
  h.seenMap.set(sec2, { visible: true });
  h.visibleMap.set(sec2, true);
  h.window.wbHistory.init(board2);
  h.stepFrame();
  assert.ok(h.idleQueue.size > 0, 'wsTopVisible()===true allows slice scheduling even when document.hidden is true');
  while (await h.stepIdle()) await h.drainMicrotasks();
  assert.ok(sec2.querySelectorAll('.timeline-row').length > 33, 'sliced fill completes under wsTopVisible');
});

test('Important 2 & Minor 1: two consecutive lazy refreshes before fetch 1 resolves preserve 420px reserved height with zero collapse', async () => {
  const h = createHarness();
  const initialBoard = h.setDocument(
    '<div id="r-board">' +
      topicHtml('live-double', { lazy: false, gapRows: makeRowsRange(1, 20, 20), gapCount: 20, anchor: 21, anchorH: 20 }) +
    '</div>'
  );
  const sec0 = initialBoard.querySelector('section.topic[data-topic="live-double"]');
  h.seenMap.set(sec0, { visible: true });
  h.visibleMap.set(sec0, true);
  h.window.wbHistory.init(initialBoard);
  h.stepFrame();
  assert.equal(sec0.querySelector('.history-live').getBoundingClientRect().height, 420, 'initial filled height is 420px');

  // Refresh 1 arrives (lazy shell, live height 20px) -> capture + morph + restore.
  const snap1 = h.window.wbHistory.capture(initialBoard);
  const rBoard = h.setDocument(
    '<div id="r-board">' +
      topicHtml('live-double', { lazy: true, gapRows: '', gapCount: 20, anchor: 21, anchorH: 20 }) +
    '</div>'
  );
  const sec1 = rBoard.querySelector('section.topic[data-topic="live-double"]');
  h.seenMap.set(sec1, { visible: true });
  h.visibleMap.set(sec1, true);
  h.stat.scrollJumps.length = 0;
  h.keepEvents.length = 0;
  h.window.wbHistory.restore(rBoard, snap1);

  const live1 = sec1.querySelector('.history-live');
  assert.equal(live1.style.minHeight, '420px', 'refresh 1 reserves 420px');
  assert.equal(live1.getAttribute('data-wb-reserved-h'), '420');
  assert.equal(live1.getBoundingClientRect().height, 420, 'refresh 1 keeps 420px height');
  await h.drainMicrotasks();
  assert.equal(h.requests.length, 1, 'fetch 1 in flight');

  // Refresh 2 arrives BEFORE fetch 1 resolves (second lazy shell, live height 20px).
  const snap2 = h.window.wbHistory.capture(rBoard);
  const sec2 = h.parse(topicHtml('live-double', { lazy: true, gapRows: '', gapCount: 20, anchor: 21, anchorH: 20 })).querySelector('section.topic');
  const boardContainer = rBoard.querySelector('[id="r-board"]');
  sec1.remove();
  boardContainer.appendChild(sec2);
  h.seenMap.set(sec2, { visible: true });
  h.visibleMap.set(sec2, true);
  h.window.wbHistory.restore(boardContainer, snap2);

  const live2 = sec2.querySelector('.history-live');
  assert.equal(live2.style.minHeight, '420px', 'refresh 2 preserves 420px (not overwritten by refresh 1 short 20px shell)');
  assert.equal(live2.getAttribute('data-wb-reserved-h'), '420');
  assert.equal(live2.getBoundingClientRect().height, 420, 'refresh 2 holds 420px continuously');
  assert.ok(sec2.querySelector('.wb-history > .wb-history-placeholder > .wb-history-spin'), 'placeholder mounted strictly inside sec2');
  assert.equal(boardContainer.children.some(c => c.matches('.wb-history-placeholder, .wb-topic-placeholder, .wb-history-spin, .spin')), false, 'zero direct-child placeholders in #r-board');

  // Resolve fetch 1 -> hydrates & restores into sec2 atomically without any height drop.
  h.requests[0].resolve([{
    name: 'live-double',
    html: topicHtml('live-double', { lazy: false, gapRows: makeRowsRange(1, 20, 20), gapCount: 20, anchor: 21, anchorH: 20 }),
  }]);
  await h.drainMicrotasks();
  while (await h.stepIdle()) await h.drainMicrotasks();

  assert.equal(live2.children.filter(c => c.matches('.timeline-row')).length, 21, 'all 21 rows restored into sec2');
  assert.equal(live2.style.minHeight, '', 'minHeight cleared after real rows land');
  assert.equal(sec2.querySelector('[data-wb-history-placeholder]'), null, 'placeholder removed after live rows land');
  assert.equal(live2.getBoundingClientRect().height, 420, 'final height remains 420px');
  assert.equal(h.stat.scrollJumps.length, 0, 'zero height collapses across both refreshes and every slice');
  assert.ok(h.keepEvents.filter(e => e.type === 'apply').every(e => e.afterH >= e.beforeH), 'no kit.keep apply ever drops height');
});

test('Important 3: stale session-A resume rAF does not clear session-B pending resumes and reset cancels pending rAF', async () => {
  const h = createHarness();
  const roCallbacks = [];
  class FakeRO {
    constructor(cb) { this.cb = cb; roCallbacks.push(this); }
    observe() {}
    disconnect() { this.disconnected = true; }
  }
  h.setResizeObserver(FakeRO);

  // Session A: row with unsized open doc-frame pauses fill -> RO triggers resume(A).
  const lateTopic = name => (
    `<section class="topic" data-topic="${name}">` +
      `<div class="wb-history" data-history="${name}"><div class="history-live">` +
        `<div class="history-gap" data-count="2" data-from="" data-to=""><span class="gap-label"></span><span class="gap-range"></span><span class="gap-actions"><button type="button" data-load="up">Up</button><button type="button" data-load="down" hidden>Down</button></span>` +
          `<template data-history-gap>` +
            `<div class="timeline-row" data-row="r1" data-h="20"><article class="wb-entry" id="e1"></article></div>` +
            `<div class="timeline-row" data-row="r2" data-h="20"><article class="wb-entry panel" id="e2"><details class="entry-panel" open><div class="doc-frame" id="f-${name}"></div></details></article></div>` +
          `</template>` +
        `</div>` +
        `<div class="timeline-row" data-row="r3" data-h="20"><article class="wb-entry" id="e3"></article></div>` +
      `</div></div>` +
    `</section>`
  );

  const boardA = h.setDocument('<div id="r-board">' + lateTopic('sess-a') + '</div>');
  const secA = boardA.querySelector('section.topic');
  h.seenMap.set(secA, { visible: true });
  h.visibleMap.set(secA, true);
  h.window.wbHistory.init(boardA);
  h.stepFrame();
  // r2 is pending unknown frame height; clear admitted()'s wbhistoryload rAF,
  // then trigger RO on A to schedule resume(A).
  h.rafQueue.clear();
  roCallbacks[0].cb();
  assert.equal(h.rafQueue.size, 1, 'resume(A) queued 1 rAF');
  const [[rafIdA, staleRafA]] = Array.from(h.rafQueue.entries());

  // Session swap: reset() cancels A's pending rAF handle.
  h.window.wbHistory.reset();
  assert.ok(h.cancelledIds.has(rafIdA), 'reset() calls cancelAnimationFrame on pending resume rAF handle');

  // Session B: queue resume(B) with its own pending frame.
  const boardB = h.setDocument('<div id="r-board">' + lateTopic('sess-b') + '</div>');
  const secB = boardB.querySelector('section.topic');
  h.seenMap.set(secB, { visible: true });
  h.visibleMap.set(secB, true);
  h.window.wbHistory.init(boardB);
  h.stepFrame();
  const frameB = secB.querySelector('[id="f-sess-b"]');
  assert.ok(frameB, 'session B admitted pending row waiting on frame height');
  frameB.style.height = '120px';
  h.rafQueue.clear();
  roCallbacks[1].cb();
  assert.equal(h.rafQueue.size, 1, 'resume(B) queued 1 rAF');
  const [[, rafB]] = Array.from(h.rafQueue.entries());
  h.rafQueue.clear();

  // Deliver A's stale rAF callback BEFORE B's rAF (simulating an uncancelled frame race).
  staleRafA();
  // Now deliver B's rAF: must NOT have been wiped by A's stale callback!
  rafB();
  while (await h.stepIdle()) await h.drainMicrotasks();

  assert.equal(secB.querySelectorAll('.timeline-row').length, 3, 'session B pending resume ran and admitted remaining row r1');
});

test('Important 4: morphBoard incremental init(node)/restore(node) on trailing button/template arms bottom-reach watch and hydrates', async () => {
  const h = createHarness();
  const root = h.setDocument(
    '<div id="r-board">' +
      topicHtml('open-1', { lazy: false, gapRows: '', gapCount: 0, anchor: 1, anchorH: 20 }) +
    '</div>'
  );
  const rBoard = root.querySelector('[id="r-board"]');
  h.window.wbHistory.init(rBoard);
  h.stepFrame();

  // Simulate morphBoard appending individual trailing nodes (button.closed-more + 2 lazy <template>s)
  // and calling wbHistory.init(n) + wbHistory.restore(n, history) on EACH individual node.
  const frag = h.parse(
    '<button type="button" class="closed-more" data-closed-next="1">More</button>' +
    '<template data-history-topic="inc-1" data-lazy></template>' +
    '<template data-history-topic="inc-2" data-lazy></template>'
  );
  const inserted = frag.children.slice();
  inserted.forEach(n => rBoard.appendChild(n));
  inserted.forEach(n => {
    h.window.wbHistory.init(n);
  h.stepFrame();
    h.window.wbHistory.restore(n, []);
  });

  const btn = rBoard.querySelector('button.closed-more');
  const watch = h.watches.find(w => !w.unwatched && w.node === btn && w.opt.margin === '800px');
  assert.ok(watch, 'bottom-reach watch armed on button.closed-more after incremental init(node)/restore(node)');

  // Trigger bottom-reach visibility on button.closed-more.
  h.seenMap.set(btn, { visible: true });
  watch.opt.onChange({ node: btn, visible: true, ratio: 1 });
  await h.drainMicrotasks();
  assert.equal(h.requests.length, 1, 'batch fetch started for trailing templates');
  assert.match(h.requests[0].query, /name=inc-1/);
  assert.match(h.requests[0].query, /name=inc-2/);

  h.requests[0].resolve([
    { name: 'inc-1', html: topicHtml('inc-1', { lazy: false, gapRows: '', gapCount: 0, anchor: 1, anchorH: 20 }) },
    { name: 'inc-2', html: topicHtml('inc-2', { lazy: false, gapRows: '', gapCount: 0, anchor: 1, anchorH: 20 }) },
  ]);
  await h.drainMicrotasks();
  while (await h.stepIdle()) await h.drainMicrotasks();

  assert.equal(rBoard.querySelector('template[data-history-topic="inc-1"]').hasAttribute('data-lazy'), false, 'inc-1 hydrated');
  assert.equal(rBoard.querySelector('template[data-history-topic="inc-2"]').hasAttribute('data-lazy'), false, 'inc-2 hydrated');
  assert.ok(rBoard.querySelector('template[data-history-topic="inc-1"]').content.querySelector('section.topic'));
  assert.ok(rBoard.querySelector('template[data-history-topic="inc-2"]').content.querySelector('section.topic'));

  // Also verify root-self restore(tpl, [saved]) on a standalone lazy template node itself.
  const tpl3 = h.parse('<template data-history-topic="inc-3" data-lazy></template>').children[0];
  rBoard.appendChild(tpl3);
  h.window.wbHistory.restore(tpl3, [{ key: 'inc-3', shown: true, rows: ['r1'], entries: [], loaded: [], folds: [], pending: [] }]);
  await h.drainMicrotasks();
  const req3 = h.requests.find(r => r.query.includes('name=inc-3'));
  assert.ok(req3, 'restore(tplNode, saved) recognized root template itself');
  req3.resolve([{ name: 'inc-3', html: topicHtml('inc-3', { lazy: false, gapRows: '', gapCount: 0, anchor: 1, anchorH: 20 }) }]);
  await h.drainMicrotasks();
  while (await h.stepIdle()) await h.drainMicrotasks();
  assert.equal(tpl3.isConnected, false, 'root-self template rehydrate materialized & replaced template');
  assert.ok(rBoard.querySelector('section.topic[data-topic="inc-3"]'), 'inc-3 materialized into board');
});

test('Important 5: opening closed <details> without a new IO report triggers deferred template hydration', async () => {
  const h = createHarness();
  const root = h.setDocument(
    '<div id="r-board">' +
      '<details id="closed-group"><summary>Closed topics</summary>' +
        '<template data-history-topic="det-1" data-lazy></template>' +
      '</details>' +
    '</div>'
  );
  const details = root.querySelector('[id="closed-group"]');
  const summary = details.querySelector('summary');
  h.window.wbHistory.init(root);
  h.stepFrame();

  const watch = h.watches.find(w => !w.unwatched && w.node === summary && w.opt.margin === '800px');
  assert.ok(watch, 'closed details deferred template watches summary');

  // Initial IO report arrives while <details> is closed: blocked, zero fetches.
  h.seenMap.set(summary, { visible: true });
  watch.opt.onChange({ node: summary, visible: true, ratio: 1 });
  await h.drainMicrotasks();
  assert.equal(h.requests.length, 0, 'closed details does not fetch while closed');

  // User opens <details> WITHOUT any new IO notification.
  details.open = true;
  h.dispatchDoc('toggle', { target: details });
  await h.drainMicrotasks();

  assert.equal(h.requests.length, 1, 'opening <details> triggers fetch without a new IO report');
  assert.equal(h.requests[0].query, 'name=det-1');
  h.requests[0].resolve([{ name: 'det-1', html: topicHtml('det-1', { lazy: false, gapRows: '', gapCount: 0, anchor: 1, anchorH: 20 }) }]);
  await h.drainMicrotasks();
  while (await h.stepIdle()) await h.drainMicrotasks();

  const tpl = details.querySelector('template[data-history-topic="det-1"]');
  assert.equal(tpl.hasAttribute('data-lazy'), false, 'deferred template inside opened details hydrated');
  assert.ok(tpl.content.querySelector('section.topic[data-topic="det-1"]'));
});

test('Important 6: wbHistory.sweep prunes disconnected handles from activeWatches across repeated live replacements', () => {
  const h = createHarness();
  const root = h.setDocument('<div id="r-board"></div>');
  const rBoard = root.querySelector('[id="r-board"]');

  let liveSec = null;
  for (let i = 0; i < 20; i++) {
    if (liveSec) liveSec.remove();
    liveSec = h.parse(topicHtml('churn-' + i, { lazy: true, gapRows: '', gapCount: 4, anchor: 5, anchorH: 20 })).querySelector('section.topic');
    rBoard.appendChild(liveSec);
    h.seenMap.set(liveSec, { visible: false });
    h.visibleMap.set(liveSec, false);
    h.window.wbHistory.sweep();
    h.window.wbHistory.init(liveSec);
  h.stepFrame();
  }
  // Sweep once more to confirm all 19 disconnected topics were unwatched.
  h.window.wbHistory.sweep();
  const liveWatches = h.watches.filter(w => !w.unwatched);
  assert.equal(liveWatches.length, 2, 'only the single live topic retains arm + fillLater watches');
  assert.ok(liveWatches.every(w => w.node === liveSec), 'every surviving watch belongs to liveSec');

  // Now reset(): proves activeWatches itself was pruned (not holding the 19 old topics).
  h.resetUnwatchCount();
  h.window.wbHistory.reset();
  assert.equal(h.unwatchCount, 2, 'reset() only tears down the 2 live handles remaining in activeWatches (zero leaked handles)');
});

test('Minor 2: real BoardViewport controller integration with inside-topic placeholder growth, hydration, and reset', async () => {
  // Load real BoardViewport Option B controller + real wbHistory in one VM.
  const boardSources = [
    'dashboard-board-virtual.js',
    'dashboard-board-gesture.js',
    'dashboard-board-free-canvas.js',
    'dashboard-board-scroll.js',
    'dashboard-board-anchor.js',
  ].map(f => readAssetSource('wsdashboard', f)).join('\n');
  const streamSource = defaultStreamBundle();

  let cardROCb = null;
  const observedCards = new Set();
  class MockRO {
    constructor(cb) { this.cb = cb; }
    observe(n) {
      if (n && n.matches && n.matches('section.topic')) {
        cardROCb = this.cb;
        observedCards.add(n);
      }
    }
    unobserve(n) { observedCards.delete(n); }
    disconnect() { observedCards.clear(); }
  }

  const h = createHarness(streamSource);
  // Build a minimal real DOM + BoardViewport host sharing the exact controller scripts.
  const boardRoot = h.setDocument(
    '<div id="bcol"><div id="r-board" data-region="board">' +
      topicHtml('vp-0', { lazy: true, gapRows: '', gapCount: 10, anchor: 11, anchorH: 20 }) +
      topicHtml('vp-1', { lazy: false, gapRows: '', gapCount: 0, anchor: 1, anchorH: 20 }) +
      topicHtml('vp-2', { lazy: false, gapRows: '', gapCount: 0, anchor: 1, anchorH: 20 }) +
      topicHtml('vp-3', { lazy: false, gapRows: '', gapCount: 0, anchor: 1, anchorH: 20 }) +
      topicHtml('vp-4', { lazy: false, gapRows: '', gapCount: 0, anchor: 1, anchorH: 20 }) +
    '</div></div>'
  );
  const bcol = boardRoot.querySelector('[id="bcol"]');
  const rBoard = boardRoot.querySelector('[id="r-board"]');
  bcol.clientHeight = 200;
  bcol.clientWidth = 800;
  bcol.clientTop = 0;
  bcol.scrollTop = 0;
  bcol.scrollHeight = 1200;
  bcol.scrollTo = ({ top }) => { bcol.scrollTop = top; };
  const bcolProps = new Map();
  bcol.style = Object.assign(Object.create(null), {
    overflowAnchor: '',
    getPropertyValue(k) { return bcolProps.get(k) || ''; },
    setProperty(k, v) { bcolProps.set(k, String(v)); },
    removeProperty(k) { bcolProps.delete(k); },
  });
  bcol.addEventListener = () => {};
  bcol.removeEventListener = () => {};
  const topics = Array.from(rBoard.querySelectorAll('section.topic'));
  topics.forEach((sec, idx) => {
    const origQsa = sec.querySelectorAll.bind(sec);
    const origQs = sec.querySelector.bind(sec);
    sec.querySelectorAll = s => { try { return origQsa(s); } catch { return []; } };
    sec.querySelector = s => { try { return origQs(s); } catch { return null; } };
    sec._baseCardH = 120;
    Object.defineProperty(sec, 'offsetHeight', {
      get() {
        const live = sec.querySelector('.history-live');
        return live ? Math.max(sec._baseCardH, live.getBoundingClientRect().height + 40) : sec._baseCardH;
      },
      configurable: true,
    });
    sec.getBoundingClientRect = () => {
      const topPx = parseFloat(sec.style.top || '0') || idx * 140;
      const hh = sec.offsetHeight;
      return { top: topPx - bcol.scrollTop, bottom: topPx - bcol.scrollTop + hh, left: 0, right: 600, width: 600, height: hh };
    };
  });
  bcol.getBoundingClientRect = () => ({ top: 0, bottom: 600, left: 0, right: 800, width: 800, height: 600 });
  rBoard.getBoundingClientRect = () => ({ top: -bcol.scrollTop, bottom: 1600 - bcol.scrollTop, left: 0, right: 800, width: 800, height: 1600 });

  const vpCtx = {
    console, Map, Set, WeakMap, WeakSet, Math, Number, String, Array, Object, Date, RegExp, Promise, isFinite, isNaN, parseFloat, parseInt,
    ResizeObserver: MockRO,
    getComputedStyle(el) { return el === bcol ? { overflowY: 'auto', paddingTop: '0px' } : { overflowY: 'visible', paddingTop: '0px' }; },
    setTimeout, clearTimeout,
    doc: {
      hidden: false,
      activeElement: null,
      elementsFromPoint() { return []; },
      documentElement: h.document.documentElement,
      body: h.document.body,
      addEventListener() {},
      removeEventListener() {},
      dispatchEvent() {},
      querySelector(s) { return boardRoot.querySelector(s); },
      querySelectorAll(s) { return boardRoot.querySelectorAll(s); },
    },
    location: { pathname: '/s/vp-test', search: '' },
    region(name) { return name === 'board' ? rBoard : null; },
    $(id) { return id === 'bcol' ? bcol : null; },
    topicKey(n) { return n && n.getAttribute ? n.getAttribute('data-topic') : null; },
    anchorToolbarFace() { return null; },
    boardReadingResolve() { return null; },
    boardReadingRebase() { return null; },
    freeFlushScrolledOutHeld() {},
    boardPending: {},
    WsCards: { isDocked: () => false, toolbar: () => null },
    wbHistory: h.window.wbHistory,
  };
  vpCtx.window = vpCtx;
  vpCtx.sessionStorage = { getItem: () => null, setItem() {} };
  vm.createContext(vpCtx);
  vm.runInContext(boardSources, vpCtx);

  vpCtx.BoardViewport.bind(bcol);
  vpCtx.BoardViewport.invalidate(vpCtx.VP_DIRTY.order | vpCtx.VP_DIRTY.viewport | vpCtx.VP_DIRTY.geometry, true);
  assert.equal(vpCtx.BoardViewport.free(), true, 'real BoardViewport entered free-canvas mode');
  assert.equal(bcol.hasAttribute('data-board-free'), true);
  assert.ok(cardROCb, 'real BoardViewport registered card ResizeObserver');

  // Scroll to vp-1 so vp-0 is ABOVE the reading card.
  vpCtx.BoardViewport.select('t:vp-1', { alignTop: true });
  const beforeSnap = vpCtx.BoardViewport.snapshot();
  assert.equal(beforeSnap.key, 't:vp-1', 'reading card is vp-1 below vp-0');
  const beforeTop = bcol.scrollTop;

  // Trigger reveal + placeholder mount + hydration on vp-0 (strictly inside section.topic).
  h.seenMap.set(topics[0], { visible: true });
  h.visibleMap.set(topics[0], true);
  h.window.wbHistory.init(rBoard);
  h.stepFrame();
  const w0 = h.watches.find(w => !w.unwatched && w.node === topics[0] && w.opt.margin === '800px');
  assert.ok(w0, 'fillLater armed on vp-0');
  w0.opt.onChange({ node: topics[0], visible: true, ratio: 1 });
  await h.drainMicrotasks();
  assert.equal(rBoard.children.every(c => c.matches('section.topic[data-topic]')), true, 'ZERO non-topic direct children in #r-board under real BoardViewport');
  assert.ok(topics[0].querySelector('.wb-history > .wb-history-placeholder > .wb-history-spin'), 'placeholder mounted strictly inside vp-0');

  // Hydrate vp-0 so its height grows from 120px to 260px and report via real ResizeObserver borderBoxSize.
  h.requests[0].resolve([{
    name: 'vp-0',
    html: topicHtml('vp-0', { lazy: false, gapRows: makeRowsRange(1, 10, 20), gapCount: 10, anchor: 11, anchorH: 20 }),
  }]);
  await h.drainMicrotasks();
  while (await h.stepIdle()) await h.drainMicrotasks();
  assert.equal(topics[0].querySelector('[data-wb-history-placeholder]'), null, 'placeholder cleared once vp-0 hydrated');
  const grownH = topics[0].offsetHeight;
  assert.ok(grownH > 120, 'vp-0 grew after hydration');

  // Feed borderBoxSize into BoardViewport's real ResizeObserver callback and flush synchronously.
  cardROCb([{ target: topics[0], borderBoxSize: [{ blockSize: grownH }], contentRect: { height: grownH } }]);
  vpCtx.BoardViewport.flush();

  const afterSnap = vpCtx.BoardViewport.snapshot();
  assert.equal(afterSnap.key, 't:vp-1', 'BoardViewport preserved reading card vp-1 after vp-0 grew above it');
  assert.equal(bcol.scrollTop - beforeTop, grownH - 120, 'BoardViewport compensated scrollTop by exact borderBoxSize delta');

  // Session reset tears down both BoardViewport and wbHistory cleanly.
  vpCtx.BoardViewport.reset();
  h.window.wbHistory.reset();
  assert.equal(bcol.hasAttribute('data-board-free'), false, 'BoardViewport reset exited free-canvas mode');
  assert.equal(observedCards.size, 0, 'BoardViewport disconnected card ResizeObserver on reset');
  assert.equal(h.watches.filter(w => !w.unwatched).length, 0, 'wbHistory reset dropped all watches');
});

test('Delta Important 1: pagePaused() prioritizes window.top.wsTopVisible over local window.wsTopVisible when framed', async () => {
  const h = createHarness();
  const board = h.setDocument(
    '<div id="r-board">' +
      topicHtml('vis-top', { lazy: true, gapRows: '', gapCount: 6, anchor: 7, anchorH: 20 }) +
      '<template data-history-topic="def-top" data-lazy></template>' +
    '</div>'
  );
  const sec = board.querySelector('section.topic[data-topic="vis-top"]');
  h.seenMap.set(sec, { visible: true });
  h.visibleMap.set(sec, true);

  // Conflicting predicates (top hidden, local claims visible) while document.hidden === true:
  // top.wsTopVisible must take precedence and keep slices parked.
  h.document.hidden = true;
  h.document.documentElement.removeAttribute('data-animation-paused');
  h.window.wsTopVisible = () => true;
  h.window.top = { wsTopVisible: () => false };

  const p = h.window.wbHistory.hydrateAll(board);
  await h.drainMicrotasks();
  assert.equal(h.requests.length, 1);
  h.requests[0].resolve([
    { name: 'vis-top', html: topicHtml('vis-top', { lazy: false, gapRows: makeRowsRange(1, 6, 20), gapCount: 6, anchor: 7, anchorH: 20 }) },
    { name: 'def-top', html: topicHtml('def-top', { lazy: false, gapRows: '', gapCount: 0, anchor: 1, anchorH: 20 }) },
  ]);
  await h.drainMicrotasks();
  assert.equal(h.idleQueue.size, 0, 'top.wsTopVisible()===false parks second slice even when local wsTopVisible()===true');
  assert.equal(board.querySelector('template[data-history-topic="def-top"]').hasAttribute('data-lazy'), true, 'def-top stays parked while top frame is hidden');

  // Flip to WKWebView stale-hidden case: document.hidden === true, local wsTopVisible() === false,
  // window.top.wsTopVisible() === true, root unpaused -> ws-page-visibility must flush parked slices.
  h.window.wsTopVisible = () => false;
  h.window.top = { wsTopVisible: () => true };
  h.dispatchDoc('ws-page-visibility');
  assert.ok(h.idleQueue.size > 0, 'window.top.wsTopVisible()===true overrides local wsTopVisible()===false and flushes parked slice on ws-page-visibility');

  while (await h.stepIdle()) await h.drainMicrotasks();
  await p;
  assert.equal(board.querySelector('template[data-history-topic="def-top"]').hasAttribute('data-lazy'), false, 'parked hydration completes once top frame is visible');

  // Explicit :root[data-animation-paused] gate still takes priority over window.top.wsTopVisible()===true.
  h.document.documentElement.setAttribute('data-animation-paused', '');
  const board2 = h.setDocument(
    '<div id="r-board">' +
      topicHtml('explicit-gate', { lazy: false, gapRows: makeRowsRange(1, 40, 20), gapCount: 40, anchor: 41, anchorH: 20 }) +
    '</div>'
  );
  const sec2 = board2.querySelector('section.topic');
  h.seenMap.set(sec2, { visible: true });
  h.visibleMap.set(sec2, true);
  h.window.wbHistory.init(board2);
  h.stepFrame();
  assert.equal(h.idleQueue.size, 0, ':root[data-animation-paused] still pauses slices even when window.top.wsTopVisible()===true');
  h.document.documentElement.removeAttribute('data-animation-paused');
  h.dispatchDoc('ws-page-visibility');
  h.stepFrame();
  assert.ok(h.idleQueue.size > 0, 'removing data-animation-paused + ws-page-visibility resumes under top.wsTopVisible()===true');
  while (await h.stepIdle()) await h.drainMicrotasks();
  assert.ok(sec2.querySelectorAll('.timeline-row').length > 33, 'sliced fill completes after explicit pause clears');
});

test('Delta Important 2: rehydrate retains identity-guarded unfilled snapshot while parse is queued behind another topic', async () => {
  const h = createHarness();
  const row1WithFold =
    '<div class="timeline-row" data-row="e1" data-count="1" data-from="e1" data-to="e1" data-h="100">' +
      '<article class="wb-entry" id="e1" data-entry="e1"><details data-key="fold-e1"></details></article>' +
    '</div>';
  const fullGapRows = row1WithFold + makeRowsRange(2, 15, 100);
  const targetFullHtml = topicHtml('target', { lazy: false, gapRows: fullGapRows, gapCount: 15, anchor: 16, anchorH: 100 });
  const targetLazyHtml = topicHtml('target', { lazy: true, gapRows: '', gapCount: 15, anchor: 16, anchorH: 100 });

  // Initial board: target has e1..e15 (1500px > 1000px WINDOW_PX) plus anchor e16, and reader had
  // owner-loaded e1 (outside bottom 1000px window) and opened fold-e1.
  const board0 = h.setDocument('<div id="r-board">' + targetFullHtml + '</div>');
  const sec0 = board0.querySelector('section.topic[data-topic="target"]');
  h.seenMap.set(sec0, { visible: true });
  h.visibleMap.set(sec0, true);
  h.window.wbHistory.restore(board0, [{
    key: 'target',
    shown: true,
    rows: ['e1', 'e16'],
    entries: ['e1', 'e16'],
    loaded: ['e1'],
    folds: [['fold-e1', true]],
    pending: [],
  }]);
  while (await h.stepIdle()) await h.drainMicrotasks();
  assert.ok(sec0.querySelector('.history-live > [data-row="e1"]'), 'initial board has owner-loaded e1 in live DOM');
  assert.equal(sec0.querySelector('details[data-key="fold-e1"]').open, true, 'initial board has fold-e1 open');

  const snap1 = h.window.wbHistory.capture(board0);
  assert.ok(snap1[0].entries.includes('e1'), 'snap1 captured owner-loaded e1');
  assert.ok(snap1[0].loaded.includes('e1'), 'snap1 recorded e1 as owner-loaded');

  // Refresh 1 delivers lazy target shell alongside blocker templates that will occupy hydrateQueue.
  const board1 = h.setDocument(
    '<div id="r-board">' +
      '<div id="target-wrap">' + targetLazyHtml + '</div>' +
      '<div id="blocker-wrap">' +
        '<template data-history-topic="blocker-1" data-lazy="1"></template>' +
        '<template data-history-topic="blocker-2" data-lazy="1"></template>' +
      '</div>' +
    '</div>'
  );
  const targetWrap = board1.querySelector('[id="target-wrap"]');
  const blockerWrap = board1.querySelector('[id="blocker-wrap"]');
  const sec1 = targetWrap.querySelector('section.topic[data-topic="target"]');
  h.seenMap.set(sec1, { visible: true });
  h.visibleMap.set(sec1, true);

  // Restore snap1 onto lazy target shell -> starts rehydrate fetch for target.
  h.window.wbHistory.restore(targetWrap, snap1);
  await h.drainMicrotasks();
  assert.equal(h.requests.length, 1, 'target rehydrate fetch in flight');
  assert.equal(h.requests[0].query, 'name=target');
  const reqTarget1 = h.requests[0];

  // Occupy hydrateQueue with blocker-1 + blocker-2 so hydrateScheduled === 'slice' with blocker-2 queued.
  const blockerDone = h.window.wbHistory.hydrateAll(blockerWrap);
  await h.drainMicrotasks();
  assert.equal(h.requests.length, 2, 'blocker batch fetch in flight');
  h.requests[1].resolve([
    { name: 'blocker-1', html: topicHtml('blocker-1', { lazy: false, gapRows: '', gapCount: 0, anchor: 1, anchorH: 20 }) },
    { name: 'blocker-2', html: topicHtml('blocker-2', { lazy: false, gapRows: '', gapCount: 0, anchor: 1, anchorH: 20 }) },
  ]);
  await h.drainMicrotasks();
  assert.equal(h.idleQueue.size, 1, 'blocker-2 holds hydrateQueue on an idle slice');

  // Resolve target fetch 1 and drain microtasks WITHOUT draining idle slices:
  // target's response has resolved, but its hydrate+restore parse job is still queued behind blocker-2.
  reqTarget1.resolve([{ name: 'target', html: targetFullHtml }]);
  await h.drainMicrotasks();
  assert.ok(sec1.querySelector('.history-gap[data-lazy]'), 'target shell is still lazy while parse is queued behind blocker-2');

  // Refresh 2 captures target shell while target's parse job is queued:
  // carried() MUST still find snap1 in unfilled and preserve e1 + fold-e1!
  const snap2 = h.window.wbHistory.capture(targetWrap);
  assert.ok(snap2[0].entries.includes('e1'), 'snap2 preserved owner-loaded e1 while target parse was queued');
  assert.ok(snap2[0].rows.includes('e1'), 'snap2 preserved row e1 while target parse was queued');
  assert.ok(snap2[0].loaded.includes('e1'), 'snap2 preserved loaded e1 while target parse was queued');
  assert.deepEqual(snap2[0].folds.find(f => f[0] === 'fold-e1'), ['fold-e1', true], 'snap2 preserved open fold-e1');

  // Replace sec1 with refresh 2's lazy shell (sec2) and restore snap2 -> overwrites unfilled with snap2.
  const sec2 = h.parse(targetLazyHtml).querySelector('section.topic');
  sec1.remove();
  targetWrap.appendChild(sec2);
  h.seenMap.set(sec2, { visible: true });
  h.visibleMap.set(sec2, true);
  h.window.wbHistory.restore(targetWrap, snap2);
  await h.drainMicrotasks();
  assert.equal(h.requests.length, 3, 'refresh 2 started its own target rehydrate fetch');
  const reqTarget2 = h.requests[2];

  // Drain idle slices so blocker-2 and stale parse job from refresh 1 complete while reqTarget2 is still in flight.
  while (await h.stepIdle()) await h.drainMicrotasks();
  await blockerDone;
  // Identity guard check: stale refresh 1 completion must NOT have deleted refresh 2's unfilled entry.
  const snap2b = h.window.wbHistory.capture(targetWrap);
  assert.ok(snap2b[0].entries.includes('e1'), 'stale refresh-1 completion did not clear refresh-2 unfilled entry');

  // Resolve refresh 2's fetch and drain idle slices -> e1 and fold-e1 are restored into live DOM!
  reqTarget2.resolve([{ name: 'target', html: targetFullHtml }]);
  await h.drainMicrotasks();
  while (await h.stepIdle()) await h.drainMicrotasks();
  assert.ok(sec2.querySelector('.history-live > [data-row="e1"]'), 'owner-loaded e1 survived into restored live DOM');
  assert.ok(sec2.querySelector('[id="e1"]'), 'entry e1 present in restored live DOM');
  assert.equal(sec2.querySelector('details[data-key="fold-e1"]').open, true, 'fold-e1 open state survived into restored live DOM');
});

test('269 deferred templates resolve in one linear pass; template init never scans siblings', () => {
  const h = createHarness();
  const board = h.setDocument('<div id="r-board"><button class="closed-more"></button>' +
    Array.from({length: 269}, (_, i) => '<template data-history-topic="t' + i + '" data-lazy></template>').join('') + '</div>').querySelector('[id="r-board"]');
  const templates = board.querySelectorAll('template');
  let steps = 0, scans = 0;
  templates.forEach((tpl, i) => Object.defineProperty(tpl, 'previousElementSibling', {
    get() { steps++; return i ? templates[i - 1] : board.children[0]; }
  }));
  const query = board.querySelectorAll.bind(board);
  board.querySelectorAll = sel => { scans++; return query(sel); };
  h.window.wbHistory.init(board);
  h.stepFrame();
  assert.ok(steps <= 271, 'one sibling read per template, plus first host resolution: ' + steps);
  steps = 0; scans = 0;
  h.window.wbHistory.init(templates[0]);
  h.stepFrame();
  assert.equal(scans, 0, 'template-only init must not query parent');
  assert.ok(steps <= 2);
  const watch = h.watches.find(w => w.node === board.children[0] && !w.unwatched);
  assert.ok(watch);
  assert.equal(board.children[0]._wbDeferredTpls.size, 269);
});

test('morphBoard retains all 269 identical lazy templates and replaces changed attributes', () => {
  const source = readAssetSource('wsdashboard', 'dashboard-board.js');
  const fn = source.slice(source.indexOf('  function morphBoard('), source.indexOf('  // --- incremental board inputs'));
  function template(i, rev = '1') {
    const attrs = { 'data-history-topic': 't' + i, 'data-lazy': rev };
    return { nodeType: 1, tagName: 'TEMPLATE', attributes: Object.entries(attrs).map(([name,value]) => ({name,value})),
      getAttribute: k => attrs[k] ?? null, hasAttribute: k => k in attrs,
      classList: { contains: () => false }, matches: () => false };
  }
  const old = Array.from({length:269}, (_,i) => template(i));
  let incoming = Array.from({length:269}, (_,i) => template(i)), wanted;
  const c = vm.createContext({ Map, Array, Object, boardSeen: {}, topicKey: () => null,
    boardNodes: () => incoming, frameKeep: () => [], frameGrafts: () => [], frameKept() {},
    window: { WsCards: { docked: () => [], weave: want => ({board: want, pins: []}), settle: (_,p) => { wanted = p.board; } } } });
  vm.runInContext(fn, c);
  assert.equal(c.morphBoard({children: old}, {}).length, 0);
  old.forEach((n,i) => assert.equal(wanted[i], n));
  incoming[135] = template(135, '2');
  assert.equal(c.morphBoard({children: old}, {}).length, 1);
  assert.equal(wanted[135], incoming[135]);
});

test('WebSocket state messages leave pending region applies on their scheduled frame', () => {
  const source = readAssetSource('wsdashboard', 'dashboard-stream.js');
  const fn = source.slice(source.indexOf('  function openStream('), source.indexOf('  // Immutable tree inputs'));
  let socket, flushes = 0, handled = 0;
  function WS() { socket = this; }
  WS.OPEN = 1;
  const c = vm.createContext({ WebSocket: WS, location: {protocol: 'http:', host: 'localhost'}, pageHidden: () => false,
    flushRegionApplies: () => flushes++, doc: {addEventListener() {}, removeEventListener() {}},
    JSON, encodeURIComponent });
  vm.runInContext(fn, c);
  const state = ['tracker','execjobs','usercmd','board-audit','memos','ephemeral-calls','companion','daemon-grant-state'];
  const dom = ['conv-reveal','account-changed','openai-consent','wb-items'];
  assert.match(fn, /\^\(conv-reveal\|account-changed\|openai-consent\|wb-items\)\$/);
  const events = Object.fromEntries([...state,...dom].map(e => [e, () => handled++]));
  c.openStream('/events', {events});
  state.forEach(event => socket.onmessage({data: JSON.stringify({event})}));
  assert.equal(handled, state.length);
  assert.equal(flushes, 0);
  dom.forEach(event => socket.onmessage({data: JSON.stringify({event})}));
  assert.equal(flushes, dom.length);
  assert.match(readAssetSource('wsdashboard', 'dashboard-board-stub.js'), /STUB_BATCH = 64[,;]/);
});

test('inserted section init re-arms retained trailing lazy templates on its new host', () => {
  const h = createHarness();
  const board = h.setDocument('<div id="r-board"><template data-history-topic="older" data-lazy></template></div>').querySelector('[id="r-board"]');
  const sec = h.parse(topicHtml('inserted', { noGap: true, anchor: 1 })).querySelector('section.topic');
  board.insertBefore(sec, board.children[0]);
  h.window.wbHistory.init(sec);
  h.stepFrame();
  assert.ok(h.watches.some(w => !w.unwatched && w.node === sec && w.opt.margin === '800px'));
  assert.equal(sec._wbDeferredTpls.size, 1);
});

test('inserted inert templates skip all board decoration and restoration passes', () => {
  const source = readAssetSource('wsdashboard', 'dashboard-board.js');
  const start = source.indexOf('ins.forEach(function (n) {', source.indexOf('ins = morphBoard'));
  const end = source.indexOf('// The morph retains unchanged', start);
  const calls = [];
  const c = vm.createContext({ ins: [], stageJank: null, window: { wbHistory: { init: n => calls.push(n) } } });
  const lazy = {tagName: 'TEMPLATE', hasAttribute: () => true};
  const inert = {tagName: 'TEMPLATE', hasAttribute: () => false};
  c.ins = [lazy, inert];
  // All later passes are deliberately absent: reaching one fails this test.
  vm.runInContext(source.slice(start, end), c);
  assert.deepEqual(calls, [lazy]);
});

test('offscreen restore rehydrate clears loading overlay after reveal', async () => {
  const h = createHarness();
  const board = h.setDocument('<div>' + topicHtml('restore-spinner', {lazy: true, gapCount: 2, anchor: 3}) + '</div>');
  const sec = board.querySelector('section.topic'), history = sec.querySelector('.wb-history');
  h.visibleMap.set(sec, false); h.seenMap.set(sec, {visible: false});
  h.window.wbHistory.restore(board, [{key: 'restore-spinner', shown: true, rows: ['e1','e2','e3'], loaded: [], pending: []}]);
  await h.drainMicrotasks();
  assert.ok(history.querySelector('[data-wb-history-placeholder]'));
  h.requests[0].resolve([{name: 'restore-spinner', html: topicHtml('restore-spinner', {gapRows: makeRowsRange(1,2), gapCount: 2, anchor: 3})}]);
  await h.drainMicrotasks();
  while (await h.stepIdle()) await h.drainMicrotasks();
  h.visibleMap.set(sec, true); h.seenMap.set(sec, {visible: true});
  const watch = h.watches.find(w => !w.unwatched && w.node === sec && w.opt.margin === '800px');
  assert.ok(watch);
  watch.opt.onChange({visible: true});
  while (await h.stepIdle()) await h.drainMicrotasks();
  assert.equal(history.querySelector('.history-gap[data-lazy]'), null);
  assert.equal(history.querySelector('[data-wb-history-placeholder]'), null);
  assert.equal(history.hasAttribute('data-loading'), false);
  assert.equal(history._wbHistoryFilling, false);
});

for (const mockup of [true, false]) test('hydrated frame readiness clears overlay, mockup=' + mockup, () => {
  const h = createHarness();
  const board = h.setDocument('<div>' + topicHtml('frame-spinner', {noGap: true}) + '</div>');
  const sec = board.querySelector('section.topic'), history = sec.querySelector('.wb-history');
  const row = history.querySelector('.timeline-row');
  row.appendChild(h.parse('<details class="entry-panel" open><iframe class="doc-frame' + (mockup ? ' mockup-frame' : '') + '"></iframe></details>').querySelector('details'));
  history.setAttribute('data-loading', '1');
  history.appendChild(h.parse('<div data-wb-history-placeholder="1"></div>').querySelector('div'));
  const live = history.querySelector('.history-live');
  live.style.minHeight = '500px'; live.setAttribute('data-wb-reserved-h', '500');
  h.visibleMap.set(sec, true); h.seenMap.set(sec, {visible: true});
  h.window.wbHistory.init(board);
  h.stepFrame();
  assert.equal(history.querySelector('[data-wb-history-placeholder]'), null);
  assert.equal(history.hasAttribute('data-loading'), false);
  assert.equal(history._wbHistoryFilling, !mockup, 'ordinary document keeps resize-driven sizing');
  if (!mockup) assert.equal(live.style.minHeight, '500px', 'reservation stays until frame sizing');
});

test('restored owner-loaded pending operation finishes initial fill and clears overlay', async () => {
  const h = createHarness();
  const board = h.setDocument('<div>' + topicHtml('loaded-spinner', {gapRows: makeRowsRange(1,2), gapCount: 2, anchor: 3}) + '</div>');
  const sec = board.querySelector('section.topic'), history = sec.querySelector('.wb-history');
  h.visibleMap.set(sec, false); h.seenMap.set(sec, {visible: false});
  history.setAttribute('data-loading', '1');
  history.appendChild(h.parse('<div data-wb-history-placeholder="1"></div>').querySelector('div'));
  h.window.wbHistory.restore(board, [{key: 'loaded-spinner', rows: ['e3'], loaded: [], pending: [{row: 'e3', next: 'e2', direction: 'up', height: 0, loaded: true}]}]);
  await h.drainMicrotasks();
  assert.equal(history._wbHistoryPending.length, 0);
  assert.equal(history._wbHistoryFilling, false);
  assert.equal(history.querySelector('[data-wb-history-placeholder]'), null);
  assert.equal(history.hasAttribute('data-loading'), false);
});

test('empty rehydrate response releases overlay and pending marker for retry', async () => {
  const h = createHarness();
  const board = h.setDocument('<div>' + topicHtml('retry-spinner', {lazy: true, anchor: 3}) + '</div>');
  const sec = board.querySelector('section.topic'), history = sec.querySelector('.wb-history');
  h.visibleMap.set(sec, false); h.seenMap.set(sec, {visible: false});
  h.window.wbHistory.restore(board, [{key: 'retry-spinner', shown: true, rows: ['e1','e3'], loaded: [], pending: []}]);
  await h.drainMicrotasks();
  assert.ok(history.querySelector('[data-wb-history-placeholder]'));
  h.requests[0].resolve([]);
  await h.drainMicrotasks();
  h.stepFrame();
  assert.equal(history._wbFillPending, false);
  assert.equal(history.querySelector('[data-wb-history-placeholder]'), null);
  assert.equal(history.hasAttribute('data-loading'), false);
  assert.ok(history.querySelector('.history-gap[data-lazy]'), 'lazy content remains eligible for retry');
});

test('restore indexes changed subtrees once and retains materialized history for repeated saved keys', () => {
  const h = createHarness();
  const board = h.mount('<div>' + topicHtml('live', { noGap: true }) +
    '<template data-history-topic="deferred">' + topicHtml('deferred', { noGap: true }) + '</template></div>');
  h.window.wbHistory.init(board);
  h.stepFrame();
  const original = board.querySelectorAll;
  const scans = new Map();
  board.querySelectorAll = function (selector) {
    scans.set(selector, (scans.get(selector) || 0) + 1);
    return original.call(this, selector);
  };
  const saved = Array.from({ length: 80 }, (_, i) => ({ key: 'missing' + i }));
  saved.push({ key: 'live' }, { key: 'deferred' }, { key: 'deferred' });
  const keeps = h.stat.keepCount;
  h.window.wbHistory.restore(board, saved);
  assert.equal(scans.get('.wb-history'), 2, 'init and restore each enumerate histories once');
  assert.equal(scans.get('template[data-history-topic]'), 1, 'missing saved keys share one template scan');
  assert.equal(h.stat.keepCount - keeps, 4, 'live restore, materialized init, and both deferred restores');
  assert.equal(board.querySelectorAll('section.topic').length, 2);
});

test('capture reuses one row enumeration for membership and owner-loaded rows', () => {
  const h = createHarness();
  const board = h.mount(topicHtml('rows', { noGap: true }));
  const history = board.querySelector('.wb-history'), original = history.querySelectorAll;
  let scans = 0;
  history.querySelectorAll = function (selector) {
    if (selector === '.timeline-row') scans++;
    return original.call(this, selector);
  };
  const saved = h.window.wbHistory.capture(board);
  assert.equal(scans, 1);
  assert.deepEqual(Array.from(saved[0].rows), ['e100']);
});

test('init and IO reveals defer fill to one shared later frame with one read round', () => {
  const h = createHarness();
  const board = h.mount('<div>' + ['a','b','c'].map(name => topicHtml(name, {
    gapRows: makeRowsRange(1,20), gapCount: 20, anchor: 21
  })).join('') + '</div>');
  const topics = Array.from(board.querySelectorAll('section.topic'));
  topics.forEach(topic => h.seenMap.set(topic, {visible:false}));
  h.window.wbHistory.init(board);
  assert.ok(topics.every(t => t.querySelectorAll('.timeline-row').length === 1));
  // Scroller adoption is a separate one-time write/read before admission.
  h.window.historyKit.own([h.defaultScroller]);
  h.resetCounters();
  h.watches.filter(w => w.opt.margin === '800px').forEach(w => w.opt.onChange({visible:true}));
  assert.equal(h.stat.reads, 0, 'IO callbacks perform no geometry reads');
  assert.equal(h.rafQueue.size, 1, 'all revealed histories share one resume frame');
  h.stepFrame();
  assert.ok(topics.every(t => t.querySelectorAll('.timeline-row').length === 21));
  assert.ok(h.stat.forcedLayouts <= 2, 'one admission read phase plus refresh/keep phase for the batch');

  const fresh = h.mount(topicHtml('swap', {gapRows: makeRowsRange(1,20), gapCount:20, anchor:21}));
  h.window.wbHistory.init(fresh);
  assert.equal(fresh.querySelectorAll('.timeline-row').length, 1, 'swap init admits nothing in its own frame');
  h.stepFrame();
  assert.equal(fresh.querySelectorAll('.timeline-row').length, 21, 'next frame fills the initial window');
});

for (const mode of ['reveal','owner','restore','target']) for (const cancel of [false,true]) {
  test('lazy ' + mode + ' promise reads zero geometry; frame continuation cancelled=' + cancel, async () => {
    const h = createHarness();
    const board = h.mount(topicHtml('lazy', {lazy:true, anchor:21, gapCount:20}));
    const topic = board.querySelector('section.topic'), history = topic.querySelector('.wb-history');
    h.seenMap.set(topic, {visible:false});
    h.window.wbHistory.init(board);
    let waiting;
    if (mode === 'restore') {
      h.window.wbHistory.restore(board, [{key:'lazy',shown:true,rows:['e1','e21']}]);
    } else if (mode === 'target') {
      h.window.wbHistory.loadTarget(board, 'e1');
      waiting = h.window.wbHistory.loading('e1');
    } else if (mode === 'owner') {
      const button = history.querySelector('[data-load="up"]');
      history.on.click[0]({target:button});
    } else {
      h.watches.find(w => w.opt.margin === '800px').opt.onChange({visible:true});
    }
    await h.drainMicrotasks();
    assert.equal(h.requests.length,1);
    h.resetCounters();
    h.requests[0].resolve([{name:'lazy',html:topicHtml('lazy',{
      gapRows:makeRowsRange(1,20),gapCount:20,anchor:21
    })}]);
    await h.drainMicrotasks();
    assert.equal(h.stat.reads,0,'fetch response only queues parsing');
    await h.stepOneIdleSlice();
    assert.equal(h.stat.readTasks.promise || 0,0,'post-parse promise continuations read no geometry');
    assert.equal(history.querySelectorAll('.timeline-row').length,1,'hydrated payload remains inert until frame');
    assert.ok(h.rafQueue.size > 0);
    h.resetCounters();
    if (cancel) {
      h.window.wbHistory.reset();
      h.stepFrame();
      await h.drainMicrotasks();
      if (waiting) assert.equal(await waiting,null,'reset settles a navigation waiter');
      assert.equal(h.stat.reads,0,'reset cancels the geometric continuation');
      assert.equal(history.querySelectorAll('.timeline-row').length,1);
    } else {
      h.stepFrame();
      await h.drainMicrotasks();
      if (waiting) assert.equal(await waiting,true);
      assert.ok(h.stat.readTasks.frame > 0,'frame owns geometry');
      assert.equal(h.stat.readTasks.promise || 0,0);
      assert.ok(history.querySelectorAll('.timeline-row').length > 1,'frame admits rows');
    }
  });
}

test('paused resume frames perform no geometry and restart only on page visibility', () => {
  const h = createHarness();
  const board = h.mount(topicHtml('paused', {gapRows:makeRowsRange(1,20),gapCount:20,anchor:21}));
  h.window.wbHistory.init(board);
  h.document.documentElement.setAttribute('data-animation-paused','');
  h.resetCounters(); h.stepFrame();
  assert.equal(h.stat.reads,0);
  assert.equal(board.querySelectorAll('.timeline-row').length,1);
  h.document.documentElement.removeAttribute('data-animation-paused');
  h.dispatchDoc('ws-page-visibility'); h.stepFrame();
  assert.equal(board.querySelectorAll('.timeline-row').length,21);
});

for (const [file, name, call] of [
  ['dashboard-rail.js','admissionToast','admissionToast({approve:1},true)'],
  ['dashboard-workspace-admission.js','wsAdmissionToast','wsAdmissionToast("saved",true)']
]) test(name + ' measures anchor placement before toast writes and preserves animation restart', () => {
  const source = readAssetSource('wsdashboard', file);
  const start = source.indexOf('  function ' + name + '(');
  const body = source.slice(start,source.indexOf('\n  }',start)+4);
  const order = [];
  const anchor = {hidden:false,get offsetHeight(){order.push('read:anchor');return 20;},
    getBoundingClientRect(){order.push('read:bounds');return {top:80};}};
  const rail = {querySelector(){return anchor;},appendChild(n){order.push('write:append');n.parentNode=this;},
    getBoundingClientRect(){order.push('read:bounds');return {bottom:120};}};
  let toast;
  const c = {railEl:rail,rtoastEl:null,rtoastTimer:0,region:()=>rail,wsT:()=> 'saved',
    mk(){toast={style:{},setAttribute(){order.push('write:attr');},
      set textContent(x){order.push('write:text');},set className(x){order.push('write:class');},
      get offsetWidth(){order.push('read:animation');return 100;},
      classList:{add(){order.push('write:show');},remove(){}}};return toast;},
    Math,setTimeout(){return 1;},clearTimeout(){}};
  vm.runInNewContext(body + '\n' + call,c);
  const writes = order.findIndex(x => x.startsWith('write:'));
  assert.ok(order.indexOf('read:anchor') < writes);
  assert.ok(order.lastIndexOf('read:bounds') < writes);
  assert.equal(toast.style.bottom,'48px');
  assert.ok(order.indexOf('read:animation') > writes,'intentional CSS transition restart retained');
  assert.equal(order.at(-1),'write:show');
});
