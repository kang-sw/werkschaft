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

  const stat = {
    dirty: false,
    forcedLayouts: 0,
    reads: 0,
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
  const historyKit = {
    watch(node, opt) {
      const w = { node, opt: opt || {}, unwatched: false };
      watches.push(w);
      return {
        node,
        unwatch() { w.unwatched = true; },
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
          if (beforeH > 0 && afterH === 0) stat.scrollJumps.push({ beforeH, afterH });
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
    for (let i = 0; i < turns; i++) await Promise.resolve();
    if (stat.currentSliceParses > 0) {
      stat.sliceParses.push(stat.currentSliceParses);
      stat.currentSliceParses = 0;
    }
  }

  async function stepOneIdleSlice() {
    const first = idleQueue.entries().next();
    if (first.done) return false;
    const [id, fn] = first.value;
    idleQueue.delete(id);
    stat.currentSliceParses = 0;
    fn({ didTimeout: false, timeRemaining: () => 10 });
    for (let i = 0; i < 8; i++) await Promise.resolve();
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
  return `<div class="history-gap" data-count="${n}" data-from="e1" data-to="e${n}"${lazy ? ' data-lazy="1"' : ''}><button data-load="up"></button><button data-load="down" hidden></button><span class="gap-label"></span><span class="gap-sep"></span><span class="gap-range"></span><template data-history-gap>${rowsHtml || ''}</template></div>`;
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
    assert.ok(topicOf(n).querySelector('.wb-history > .wb-history-placeholder > .spin'), `spinner mounted inside ${n}`);
  }

  await h.drainMicrotasks();
  assert.equal(h.requests.length, 1, '4 revealed topics coalesce into 1 batched fetch');
  assert.equal(h.requests[0].query, 'name=t1&name=t2&name=t3&name=t4');

  const fullPayload = names.map(n => ({
    name: n,
    html: topicHtml(n, { lazy: false, gapRows: makeRowsRange(7, 9, 20), gapCount: 3, anchor: 10 }),
  }));
  h.requests[0].resolve(fullPayload);

  // Microtask slice 0: parses ONLY 1 topic (t1); t2..t4 remain queued in separate slices!
  await h.drainMicrotasks();
  assert.equal(h.stat.parses, 1, 'slice 0 parses at most 1 topic');
  assert.deepEqual(h.stat.sliceParses, [1]);
  assert.equal(!!topicOf('t1').querySelector('.history-gap[data-loading]'), false, 't1 cleared loading when its slice landed');
  assert.equal(!!topicOf('t1').querySelector('.history-gap[data-lazy]'), false, 't1 hydrated in slice 0');
  assert.equal(topicOf('t2').querySelector('.history-gap').getAttribute('data-loading'), '1', 't2 keeps loading until its own slice lands');
  assert.equal(h.idleQueue.size, 1, 'remaining topics scheduled in next slice');

  // Step through remaining 3 slices one by one: strictly 1 topic parse per slice.
  for (let i = 1; i < names.length; i++) {
    const stepped = await h.stepOneIdleSlice();
    assert.equal(stepped, true, `slice ${i} runs`);
    assert.equal(h.stat.parses, i + 1, `cumulative parses after slice ${i}`);
  }
  assert.deepEqual(h.stat.sliceParses, [1, 1, 1, 1], 'every slice parsed strictly 1 topic');
  assert.equal(Math.max(...h.stat.sliceParses), 1, 'max parses per slice === 1');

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
      topicHtml('long', { gapRows: makeRowsRange(1, 80, 20), gapCount: 80, anchor: 81 }) +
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
  assert.equal(h.idleQueue.size, 1, 'long topic Round 2 queued');

  const p = h.window.wbHistory.hydrateAll(board);
  await h.drainMicrotasks();
  assert.equal(h.requests.length, 1);
  h.requests[0].resolve([
    { name: 'lazy1', html: topicHtml('lazy1', { lazy: false, gapRows: makeRowsRange(8, 9), gapCount: 2, anchor: 10 }) },
    { name: 'lazy2', html: topicHtml('lazy2', { lazy: false, gapRows: makeRowsRange(8, 9), gapCount: 2, anchor: 10 }) },
    { name: 'lazy3', html: topicHtml('lazy3', { lazy: false, gapRows: makeRowsRange(8, 9), gapCount: 2, anchor: 10 }) },
  ]);
  await h.drainMicrotasks(); // slice 0 parses lazy1, queues lazy2 & lazy3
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

  // Host enters the 800px bottom-reach band: triggers ONE batched fetch for closed-1 & closed-2.
  moreWatch.opt.onChange({ visible: true });
  await h.drainMicrotasks();
  assert.equal(h.requests.length, 1, 'entering 800px band fetches trailing lazy topics once');
  assert.equal(h.requests[0].query, 'name=closed-1&name=closed-2');

  h.requests[0].resolve([
    { name: 'closed-1', html: topicHtml('closed-1', { lazy: false, gapRows: makeRowsRange(1, 2), gapCount: 2, anchor: 3 }) },
    { name: 'closed-2', html: topicHtml('closed-2', { lazy: false, gapRows: makeRowsRange(1, 2), gapCount: 2, anchor: 3 }) },
  ]);
  await h.drainMicrotasks();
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
  assert.equal(topicOf('off-virtual').querySelectorAll('.spin, .wb-history-placeholder').length, 0, 'zero orphan spinners on virtualized offwindow card');
  assert.equal(topicOf('off-parked').querySelectorAll('.spin, .wb-history-placeholder').length, 0, 'zero orphan spinners on parked card');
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
  assert.ok(ph.querySelector('.spin'), 'spinner inside placeholder');
  assert.equal(ph.closest('section.topic'), freshA, 'placeholder belongs to section.topic');
  assert.equal(freshRBoard.children.some(c => c.matches('.wb-history-placeholder, .wb-topic-placeholder, .spin')), false, 'zero placeholder direct children in #r-board');

  const liveA = freshA.querySelector('.history-live');
  assert.equal(liveA.style.minHeight, '420px', 'reserved minHeight holds last-known 420px height across refresh');
  assert.equal(liveA.getAttribute('data-wb-reserved-h'), '420');
  assert.equal(liveA.getBoundingClientRect().height, 420, 'history box height stays 420px during refresh fetch (no collapse/header bounce)');

  await h.drainMicrotasks();
  assert.equal(h.requests.length, 1);
  assert.equal(h.requests[0].query, 'name=live-a');

  // Resolve refresh fetch: real rows replace placeholder atomically inside one kit.keep(liveH).
  h.keepEvents.length = 0;
  h.requests[0].resolve([{
    name: 'live-a',
    html: topicHtml('live-a', { lazy: false, gapRows: makeRowsRange(1, 20, 20), gapCount: 20, anchor: 21, anchorH: 20 }),
  }]);
  await h.drainMicrotasks();

  // After hydration lands:
  // - Real 21 rows present in live DOM
  // - Reserved minHeight and placeholder cleanly cleared
  // - Final height still 420px (zero jump from 420 -> 20 -> 420!)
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

test('page-stream.css & BoardViewport Option B supersession invariants hold', () => {
  const css = readAssetSource('wswhiteboard', 'page-stream.css');
  assert.match(css, /\.wb-history-placeholder\s*\{/, 'inside-topic placeholder rule defined');
  assert.match(css, /\.wb-history-placeholder\s*>\s*\.spin\s*\{/, 'placeholder spinner rule defined');
  assert.match(css, /\.topic\[data-wb-offwindow\]\s+\.wb-history-placeholder,\s*\.topic\[data-wb-virtual\]\s+\.wb-history-placeholder\s*\{\s*display:\s*none;\s*\}/, 'placeholder hidden on offwindow/virtual topics');
  assert.match(css, /:root\[data-animation-paused\][\s\S]*?\.wb-history-placeholder\s*>\s*\.spin[\s\S]*?animation-play-state:\s*paused/, 'animation paused under :root[data-animation-paused]');
  assert.match(css, /@media\s*\(prefers-reduced-motion:\s*reduce\)[\s\S]*?\.wb-history-placeholder\s*>\s*\.spin[\s\S]*?animation:\s*none/, 'animation disabled under prefers-reduced-motion');
  assert.equal(/\.wb-history-placeholder[^\n]*:has\(/.test(css), false, 'no :has() selectors introduced for placeholder rules');

  // Confirm BoardViewport Option B (582fba9e1) already enforces read-only RO
  // adapters using borderBoxSize/contentRect (superseding legacy P3 board resize cascades).
  const scrollSrc = readAssetSource('wsdashboard', 'dashboard-board-scroll.js');
  assert.match(scrollSrc, /const vpBox\s*=/, 'BoardViewport Option B vpBox entry reader present');
  assert.match(scrollSrc, /borderBoxSize/, 'BoardViewport RO reads borderBoxSize without post-write DOM reads');
});
