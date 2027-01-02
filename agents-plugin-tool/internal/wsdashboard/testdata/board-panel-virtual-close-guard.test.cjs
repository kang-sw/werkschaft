'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { makeEl, makeTopic, loadVirtualWorld } = require('./board-virtualize-harness.cjs');
const { readAssetSource } = require('./asset-source.cjs');

const ASSETS = path.join(__dirname, '../assets');

function extractFn(src, name) {
  const re = new RegExp(`function ${name}\\s*\\(`);
  const m = re.exec(src);
  assert.ok(m, `missing function ${name}`);
  const start = m.index;
  let i = src.indexOf('{', start);
  assert.ok(i >= 0, `missing body for ${name}`);
  let depth = 0;
  for (; i < src.length; i++) {
    const ch = src[i];
    if (ch === '{') depth++;
    else if (ch === '}') {
      depth--;
      if (depth === 0) return src.slice(start, i + 1);
    }
  }
  throw new Error(`unterminated function ${name}`);
}

function makePanel(key, opts = {}) {
  const attrs = { class: 'entry-panel', 'data-key': key };
  if (opts.id) attrs.id = opts.id;
  if (opts.open) attrs['data-open'] = '';
  const body = makeEl('div', { class: 'entry-body' });
  body.hidden = !opts.open;
  const p = makeEl('div', attrs, [body]);
  p.toggleAttribute = function (name, force) {
    const on = force === undefined ? !p.hasAttribute(name) : !!force;
    if (on) p.setAttribute(name, '');
    else p.removeAttribute(name);
    return on;
  };
  return p;
}

function makeDetails(key, cls, open = false, id = '') {
  const attrs = { class: cls, 'data-key': key };
  if (id) attrs.id = id;
  if (open) attrs.open = '';
  const d = makeEl('details', attrs);
  d.open = !!open;
  return d;
}

function enhanceSelectorSupport(root) {
  function matchesOne(el, sel) {
    sel = sel.trim();
    if (!el || el.nodeType !== 1) return false;
    if (sel === '.entry-panel[data-open]') return el.classList.contains('entry-panel') && el.hasAttribute('data-open');
    if (sel === 'details[data-key]') return el.tagName === 'DETAILS' && el.hasAttribute('data-key');
    if (sel === 'div.entry-panel[data-key]') return el.tagName === 'DIV' && el.classList.contains('entry-panel') && el.hasAttribute('data-key');
    if (sel === 'details') return el.tagName === 'DETAILS';
    if (sel === '.timeline-row') return el.classList.contains('timeline-row');
    if (sel === '.wb-history-spacer') return el.classList.contains('wb-history-spacer');
    if (sel === '.history-gap') return el.classList.contains('history-gap');
    if (sel === '.history-live') return el.classList.contains('history-live');
    if (sel === '.wb-history') return el.classList.contains('wb-history');
    if (sel === '.topic') return el.classList.contains('topic');
    if (sel === 'section.topic[data-wb-virtual]') return el.tagName === 'SECTION' && el.classList.contains('topic') && el.hasAttribute('data-wb-virtual');
    if (sel === '[data-entry]') return el.hasAttribute('data-entry');
    if (sel === '[id]') return !!el.id;
    if (sel === '.entry-body[data-loading]') return el.classList.contains('entry-body') && el.hasAttribute('data-loading');
    if (sel === '.system-run') return el.classList.contains('system-run');
    if (sel === 'summary') return el.tagName === 'SUMMARY';
    if (/^\.[\w-]+$/.test(sel)) return el.classList.contains(sel.slice(1));
    if (sel === ':scope > .entry-body') return false;
    if (sel === ':scope > .tophead') return false;
    return false;
  }
  function attach(el) {
    if (!el || el.nodeType !== 1 || el._enhanced) return el;
    el._enhanced = true;
    const origMatches = el.matches.bind(el);
    el.matches = sel => {
      if (sel.includes(',')) return sel.split(',').some(s => el.matches(s.trim()));
      return matchesOne(el, sel) || origMatches(sel);
    };
    el.closest = sel => {
      for (let p = el; p; p = p.parentNode) {
        if (p.nodeType === 1 && p.matches && p.matches(sel)) return p;
      }
      return null;
    };
    el.querySelector = sel => {
      if (sel === ':scope > .tophead') return el.children.find(c => c.classList.contains('tophead')) || null;
      if (sel === ':scope > .entry-body') return el.children.find(c => c.classList.contains('entry-body')) || null;
      return el.querySelectorAll(sel)[0] || null;
    };
    el.querySelectorAll = sel => {
      if (sel === ':scope > .entry-panel-head, :scope > .entry-panel-tools > .pchev') return [];
      const out = [];
      (function walk(node) {
        for (const c of node.children || []) {
          if (sel.split(',').some(s => matchesOne(c, s))) out.push(c);
          walk(c);
        }
      })(el);
      return out;
    };
    if (!el.addEventListener) el.addEventListener = () => {};
    if (!el.removeEventListener) el.removeEventListener = () => {};
    if (!el.dispatchEvent) el.dispatchEvent = () => {};
    if (!el.toggleAttribute) {
      el.toggleAttribute = (name, force) => {
        const on = force === undefined ? !el.hasAttribute(name) : !!force;
        if (on) el.setAttribute(name, '');
        else el.removeAttribute(name);
        return on;
      };
    }
    if (!el.dataset) el.dataset = {};
    for (const c of el.children || []) attach(c);
    const origAppend = el.appendChild.bind(el);
    el.appendChild = child => { attach(child); return origAppend(child); };
    const origInsert = el.insertBefore.bind(el);
    el.insertBefore = (child, before) => { attach(child); return origInsert(child, before); };
    return el;
  }
  return attach(root);
}

function makeStreamWorld(opts = {}) {
  const reads = [];
  const writes = [];
  const listeners = new Map();
  const scroller = {
    scrollTop: 0,
    style: { overflowAnchor: '' },
    parentElement: null,
    getBoundingClientRect: () => ({ top: 0, bottom: 400, left: 0, right: 800, width: 800, height: 400 }),
  };
  const docEl = enhanceSelectorSupport(makeEl('html'));
  const body = enhanceSelectorSupport(makeEl('body'));
  const doc = {
    hidden: !!opts.hidden,
    activeElement: null,
    scrollingElement: scroller,
    documentElement: docEl,
    body,
    createElement: tag => enhanceSelectorSupport(makeEl(tag)),
    createDocumentFragment: () => enhanceSelectorSupport(makeEl('fragment')),
    querySelector: sel => body.querySelector(sel),
    querySelectorAll: sel => body.querySelectorAll(sel),
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    removeEventListener() {},
  };
  function makeJob(fn) {
    let active = true;
    const step = { fn, active: true, cancel() { active = false; step.active = false; } };
    return step;
  }
  const kit = {
    snapshot: () => ({ scroller: () => scroller }),
    watch: () => ({ node: null }),
    unwatch() {},
    sweep() {},
  };
  const ctx = {
    window: null,
    document: doc,
    innerHeight: 400,
    innerWidth: 800,
    getComputedStyle: () => ({ overflowY: 'visible', display: 'block', visibility: 'visible' }),
    getSelection: () => ({ isCollapsed: true, rangeCount: 0 }),
    addEventListener() {},
    removeEventListener() {},
    Event: class { constructor(t) { this.type = t; } },
    CustomEvent: class { constructor(t) { this.type = t; } },
    MutationObserver: class { observe() {} disconnect() {} takeRecords() { return []; } },
    Set, Map, WeakMap, WeakSet, Array, Object, String, Number, Math, Date, Infinity, isNaN, parseFloat, JSON,
    wsReadPhase(fn) { const s = makeJob(fn); reads.push(s); return s; },
    wsWritePhase(fn) { const s = makeJob(fn); writes.push(s); return s; },
    wsLayoutScheduler: { cancelOwner() {}, phase: () => '' },
    historyKit: kit,
    setTimeout: () => { throw new Error('unexpected setTimeout in unit test'); },
    clearTimeout() {},
  };
  ctx.window = ctx;
  vm.createContext(ctx);
  const src = readAssetSource('wswhiteboard', 'stream.js')
    .replace('var kit = viewKit(window);', 'var kit = window.historyKit;');
  vm.runInContext(src, ctx);
  function flush() {
    let guard = 0;
    while (reads.length || writes.length) {
      assert.ok(++guard < 50, 'stream phase flush converges');
      const rBatch = reads.splice(0);
      for (const s of rBatch) if (s.active) s.fn();
      const wBatch = writes.splice(0);
      for (const s of wBatch) if (s.active) s.fn();
    }
  }
  return { ctx, doc, body, scroller, flush };
}

function buildRollingTopic(body, opts = {}) {
  const topicAttrs = { class: 'topic', 'data-topic': opts.name || 't1' };
  if (opts.offwindow) topicAttrs['data-wb-offwindow'] = '1';
  const topic = enhanceSelectorSupport(makeEl('section', topicAttrs));
  const hist = enhanceSelectorSupport(makeEl('div', { class: 'wb-history', 'data-history': opts.name || 't1' }));
  const live = enhanceSelectorSupport(makeEl('div', { class: 'history-live' }));
  if (opts.skipped) live.checkVisibility = () => false;
  else live.checkVisibility = () => true;
  hist.appendChild(live);
  topic.appendChild(hist);
  body.appendChild(topic);

  function addRow(id, rect, child) {
    const rowAttrs = { class: 'timeline-row', 'data-row': id };
    if (opts.directOpenPanelId === id) {
      rowAttrs.class = 'timeline-row entry-panel';
      rowAttrs['data-open'] = '';
    }
    const row = enhanceSelectorSupport(makeEl('article', rowAttrs));
    if (child) row.appendChild(child);
    row.getBoundingClientRect = () => rect;
    live.appendChild(row);
    return row;
  }

  return { topic, hist, live, addRow };
}

test('rollingRead protects viewport-visible open .entry-panel[data-open] under offscreenTopic+force while evicting offscreen/skipped/hidden/offwindow rows', () => {
  // Visible open panel survives; offscreen open panel and visible closed panel evict.
  {
    const w = makeStreamWorld();
    const t = buildRollingTopic(w.body, { name: 'vis', directOpenPanelId: 'r-direct' });
    const visOpenRow = t.addRow('r-vis-open', { top: 100, bottom: 260, height: 160 }, makePanel('entry:e1', { open: true }));
    const directOpenRow = t.addRow('r-direct', { top: 270, bottom: 320, height: 50 });
    const visClosedRow = t.addRow('r-vis-closed', { top: 150, bottom: 220, height: 70 }, makePanel('entry:e2', { open: false }));
    const offOpenRow = t.addRow('r-off-open', { top: 500, bottom: 650, height: 150 }, makePanel('entry:e3', { open: true }));
    const zeroHeightOpenRow = t.addRow('r-zero-open', { top: 150, bottom: 150, height: 0 }, makePanel('entry:e4', { open: true }));

    w.ctx.wbHistory.evictOffscreen(t.topic, { offscreenTopic: true, force: true });
    w.flush();

    const remaining = t.live.children.filter(c => c.matches('.timeline-row')).map(c => c.getAttribute('data-row'));
    assert.deepEqual(remaining, ['r-vis-open', 'r-direct']);
    assert.ok(visOpenRow.isConnected);
    assert.ok(directOpenRow.isConnected);
    assert.ok(t.live.children.some(c => c.matches('.wb-history-spacer')), 'evicted rows leave spacers');
    assert.ok(!remaining.includes(visClosedRow.getAttribute('data-row')));
    assert.ok(!remaining.includes(offOpenRow.getAttribute('data-row')));
    assert.ok(!remaining.includes(zeroHeightOpenRow.getAttribute('data-row')));
  }

  // rec.skipped allows eviction even when rect overlaps viewport.
  {
    const w = makeStreamWorld();
    const t = buildRollingTopic(w.body, { name: 'skip', skipped: true });
    t.addRow('r-vis-open', { top: 50, bottom: 250, height: 200 }, makePanel('entry:e1', { open: true }));
    w.ctx.wbHistory.evictOffscreen(t.topic, { offscreenTopic: true, force: true });
    w.flush();
    assert.equal(t.live.children.filter(c => c.matches('.timeline-row')).length, 0);
  }

  // document.hidden allows eviction even when rect overlaps viewport.
  {
    const w = makeStreamWorld({ hidden: true });
    const t = buildRollingTopic(w.body, { name: 'hid' });
    t.addRow('r-vis-open', { top: 50, bottom: 250, height: 200 }, makePanel('entry:e1', { open: true }));
    w.ctx.wbHistory.evictOffscreen(t.topic, { offscreenTopic: true, force: true });
    w.flush();
    assert.equal(t.live.children.filter(c => c.matches('.timeline-row')).length, 0);
  }

  // topic[data-wb-offwindow] allows eviction even when rect overlaps viewport.
  {
    const w = makeStreamWorld();
    const t = buildRollingTopic(w.body, { name: 'offwin', offwindow: true });
    t.addRow('r-vis-open', { top: 50, bottom: 250, height: 200 }, makePanel('entry:e1', { open: true }));
    w.ctx.wbHistory.evictOffscreen(t.topic, { offscreenTopic: true, force: true });
    w.flush();
    assert.equal(t.live.children.filter(c => c.matches('.timeline-row')).length, 0);
  }
});

test('non-free virtualReconcile merges viewport-intersecting cards beyond virtualNearSlots via wsReadPhase without reading layout in write phase', () => {
  const nodes = Array.from({ length: 6 }, (_, i) => makeTopic(`t${i}`));
  let phase = '';
  let rectReads = 0;
  let rectReadsInWrite = 0;
  let flushCalls = 0;
  const reads = [];
  const cancelledOwners = [];
  const docListeners = new Map();
  const w = loadVirtualWorld(nodes, false, {
    doc: {
      hidden: false,
      addEventListener(type, fn) {
        if (!docListeners.has(type)) docListeners.set(type, []);
        docListeners.get(type).push(fn);
      },
    },
    ctx: {
      wsLayoutScheduler: {
        version: 1,
        phase: () => phase,
        readPhase(fn, meta) {
          const s = { fn, meta, active: true, cancel() { s.active = false; } };
          reads.push(s);
          return s;
        },
        writePhase(fn) { return { fn, active: true, cancel() {} }; },
        flush() {
          flushCalls++;
          const prev = phase;
          phase = 'read';
          const batch = reads.splice(0);
          try {
            for (const s of batch) if (s.active) s.fn();
          } finally {
            phase = prev;
          }
        },
        cancelOwner(owner) { cancelledOwners.push(owner); },
      },
      wsReadPhase(fn, meta) {
        const s = { fn, meta, active: true, cancel() { s.active = false; } };
        reads.push(s);
        return s;
      },
    },
  });
  const { ctx, bcol } = w;
  bcol.clientLeft = 0; bcol.clientTop = 0; bcol.clientWidth = 800; bcol.clientHeight = 600;
  bcol.getBoundingClientRect = () => ({ top: 0, bottom: 600, left: 0, right: 800, width: 800, height: 600 });
  ctx.anchorBand = () => ({ top: 0, bot: 600 });

  // Place t4 (beyond virtualNearSlots = 2 from t0) overlapping [400, 650].
  nodes.forEach((n, idx) => {
    n.getBoundingClientRect = () => {
      rectReads++;
      if (phase === 'write') rectReadsInWrite++;
      if (idx === 4) return { top: 400, bottom: 650, left: 0, right: 800, width: 800, height: 250 };
      if (idx === 5) return { top: 900, bottom: 1100, left: 0, right: 800, width: 800, height: 200 };
      return { top: idx * 100, bottom: idx * 100 + 80, left: 0, right: 800, width: 800, height: 80 };
    };
  });

  // Idle phase triggers wsReadPhase capture via boardFlushCapture.
  ctx.WsBoardVirtual.reconcile({ full: false });
  assert.ok(rectReads > 0, 'non-free reconcile measures card rects during read phase');
  assert.equal(rectReadsInWrite, 0);
  assert.equal(nodes[4].hasAttribute('data-wb-virtual'), false, 't4 intersecting boardReadingBand is protected');
  assert.equal(nodes[5].hasAttribute('data-wb-virtual'), true, 't5 offscreen collapses');

  // Re-hydrate t4 and t5, then run reconcile during write phase: zero rect reads, cached t4 stays protected.
  ctx.virtualHydrate(nodes[4]);
  ctx.virtualHydrate(nodes[5]);
  const readsBeforeWrite = rectReads;
  phase = 'write';
  ctx.WsBoardVirtual.reconcile({ full: true });
  assert.equal(rectReads, readsBeforeWrite, 'write phase never calls getBoundingClientRect');
  assert.equal(rectReadsInWrite, 0);
  assert.equal(nodes[4].hasAttribute('data-wb-virtual'), false, 'cached visible t4 stays protected in write phase');
  assert.equal(nodes[5].hasAttribute('data-wb-virtual'), true, 'uncached t5 collapses in write phase');

  // M7: virtualCaptureNonFreeVisible returns cached connected nodes in write phase without rect reads,
  // and captures fresh visible nodes via single read flush in idle phase.
  const writeSnap = ctx.virtualCaptureNonFreeVisible();
  assert.ok(writeSnap instanceof Set && writeSnap.has(nodes[4]), 'write-phase capture reuses cached visible set');
  assert.equal(rectReads, readsBeforeWrite, 'write-phase virtualCaptureNonFreeVisible does zero rect reads');

  phase = '';
  const flushesBeforeCap = flushCalls;
  const idleSnap = ctx.virtualCaptureNonFreeVisible();
  assert.ok(idleSnap instanceof Set && idleSnap.has(nodes[4]) && !idleSnap.has(nodes[5]));
  assert.equal(flushCalls, flushesBeforeCap + 1, 'idle virtualCaptureNonFreeVisible runs one read-phase flush');

  // M7: resumable reconcile reuses cached virtualNonFreeVisible without flushing or sync rect reads.
  ctx.virtualHydrate(nodes[5]);
  const readsBeforeResumable = rectReads;
  const flushesBeforeResumable = flushCalls;
  const steps = ctx.WsBoardVirtual.reconcile({ full: true, resumable: true });
  while (!steps.next().done) {}
  assert.equal(flushCalls, flushesBeforeResumable, 'resumable reconcile never forces a flush');
  assert.equal(rectReads, readsBeforeResumable, 'resumable reconcile reuses cached visibility without rect reads');
  assert.equal(nodes[4].hasAttribute('data-wb-virtual'), false, 'resumable reconcile keeps cached visible t4 hydrated');
  assert.equal(nodes[5].hasAttribute('data-wb-virtual'), true, 'resumable reconcile collapses offscreen t5');

  // o.visibleSet short-circuits layout reads directly.
  ctx.virtualHydrate(nodes[5]);
  phase = '';
  const readsBeforeOverride = rectReads;
  ctx.WsBoardVirtual.reconcile({ full: false, visibleSet: new Set([nodes[5]]) });
  assert.equal(rectReads, readsBeforeOverride, 'explicit visibleSet skips layout reads');
  assert.equal(nodes[5].hasAttribute('data-wb-virtual'), false, 'explicit visibleSet protects t5');

  // M1: virtualPruneSteps prunes detached elements from virtualNonFreeVisible.
  nodes[5].isConnected = false;
  ctx.WsBoardVirtual.prune();
  nodes[5].isConnected = true;
  phase = 'write';
  assert.equal(ctx.virtualCaptureNonFreeVisible().has(nodes[5]), false, 'virtualPrune drops detached section from virtualNonFreeVisible');

  // M1: visibilitychange when doc.hidden === true clears virtualNonFreeVisible.
  phase = '';
  ctx.virtualCaptureNonFreeVisible();
  ctx.doc.hidden = true;
  for (const fn of docListeners.get('visibilitychange') || []) fn();
  ctx.doc.hidden = false;
  phase = 'write';
  assert.equal(ctx.virtualCaptureNonFreeVisible().size, 0, 'doc.hidden visibilitychange clears virtualNonFreeVisible');

  // M7: resumable reconcile with empty cache schedules an async board-virtual read instead of flushing.
  phase = '';
  reads.length = 0;
  const flushesBeforeEmptyResumable = flushCalls;
  const stepsEmpty = ctx.WsBoardVirtual.reconcile({ full: true, resumable: true });
  while (!stepsEmpty.next().done) {}
  assert.equal(flushCalls, flushesBeforeEmptyResumable, 'resumable reconcile with empty cache does not flush');
  assert.ok(reads.some(r => r.meta && r.meta.owner === 'board-virtual' && r.meta.key === 'non-free-visible'),
    'resumable reconcile with empty cache schedules async board-virtual read');

  // M1: virtualReset clears cached virtualNonFreeVisible and cancels both board-counts and board-virtual.
  ctx.virtualCaptureNonFreeVisible();
  cancelledOwners.length = 0;
  ctx.virtualReset();
  assert.ok(cancelledOwners.includes('board-counts'), 'virtualReset cancels board-counts');
  assert.ok(cancelledOwners.includes('board-virtual'), 'virtualReset cancels board-virtual');
  ctx.virtualHydrate(nodes[4]);
  phase = 'write';
  const readsAfterReset = rectReads;
  ctx.WsBoardVirtual.reconcile({ full: false });
  assert.equal(rectReads, readsAfterReset);
  assert.equal(nodes[4].hasAttribute('data-wb-virtual'), true, 'cleared cache no longer pins t4 in write phase');
});

test('virtualCaptureOpen records panel flag and virtualRestoreOpen restores .entry-panel and .system-run under stashed:true with full precedence', () => {
  const openState = {};
  const shutSet = new Set();
  const discMap = new Map();
  const w = loadVirtualWorld([], false, {
    ctx: {
      openState,
      rid: 'sess-1',
      openKey: d => {
        if (d.classList.contains('entry-panel') && /^p[1-9][0-9]*$/.test(d.id || '')) return 'k:panel:' + d.id;
        return d.hasAttribute('data-key') ? 'k:' + d.getAttribute('data-key') : null;
      },
      isPanel: d => d.classList.contains('entry-panel') && d.hasAttribute('data-key'),
      shutId: d => 'sess-1/' + (/^p[1-9][0-9]*$/.test(d.id || '') ? 'panel:' + d.id : d.getAttribute('data-key')),
      shutHas: id => shutSet.has(id),
      wbPanelApi: () => ({
        isOpen: d => d.hasAttribute('data-open'),
        setOpen: (d, v) => { d.toggleAttribute('data-open', !!v); d.children[0].hidden = !v; },
      }),
    },
  });
  const { ctx } = w;
  ctx.doc.documentElement.setAttribute('data-rid', 'sess-1');
  ctx.wbHistory.disclosure = {
    keyOf: d => {
      const id = /^p[1-9][0-9]*$/.test(d.id || '') ? 'panel:' + d.id : d.getAttribute('data-key');
      return id ? 'sess-1/' + id : null;
    },
    get: k => discMap.has(k) ? discMap.get(k) : undefined,
  };

  // Capture records panel boolean accurately.
  const srcTopic = makeTopic('cap');
  const pCap = makePanel('entry:e1', { id: 'p1', open: true });
  const dCap = makeDetails('sys:1', 'system-run', true);
  srcTopic.appendChild(pCap);
  srcTopic.appendChild(dCap);
  const captured = ctx.virtualCaptureOpen(srcTopic);
  const pEntry = captured.find(x => x.key === 'entry:e1');
  const dEntry = captured.find(x => x.key === 'sys:1');
  assert.equal(pEntry.panel, true);
  assert.equal(pEntry.id, 'p1');
  assert.equal(pEntry.open, true);
  assert.equal(dEntry.panel, false);
  assert.equal(dEntry.open, true);

  // Restore under stashed:true tests every precedence tier.
  const target = makeTopic('res');
  const pOpenWins = makePanel('entry:e10', { id: 'p10', open: false });
  const pShutWins = makePanel('entry:e11', { id: 'p11', open: true });
  const pDiscWins = makePanel('entry:e12', { id: 'p12', open: false });
  const pSavedFallback = makePanel('entry:e13', { id: 'p13', open: false });
  const pIdFallback = makePanel('entry:e14-new', { id: 'p14', open: false });
  const pStaleClosed = makePanel('entry:e15', { id: 'p15', open: true });
  const sysDisc = makeDetails('sys:10', 'system-run', false);
  const sysSaved = makeDetails('sys:11', 'system-run', false);
  [pOpenWins, pShutWins, pDiscWins, pSavedFallback, pIdFallback, pStaleClosed, sysDisc, sysSaved].forEach(el => target.appendChild(el));

  openState['k:panel:p10'] = true;
  shutSet.add('sess-1/panel:p10');
  discMap.set('sess-1/panel:p10', false);

  shutSet.add('sess-1/panel:p11');
  discMap.set('sess-1/panel:p11', true);

  discMap.set('sess-1/panel:p12', true);

  discMap.set('sess-1/sys:10', true);

  const saved = [
    { key: 'entry:e10', id: 'p10', idx: 0, open: false, panel: true },
    { key: 'entry:e11', id: 'p11', idx: 1, open: true, panel: true },
    { key: 'entry:e12', id: 'p12', idx: 2, open: false, panel: true },
    { key: 'entry:e13', id: 'p13', idx: 3, open: true, panel: true },
    { key: 'entry:e14-old', id: 'p14', idx: 4, open: true, panel: true },
    { key: 'entry:e15', id: 'p15', idx: 5, open: false, panel: true },
    { key: 'sys:10', id: '', idx: 6, open: false, panel: false },
    { key: 'sys:11', id: '', idx: 7, open: true, panel: false },
  ];
  ctx.virtualRestoreOpen(target, saved, { stashed: true });

  assert.equal(pOpenWins.hasAttribute('data-open'), true, 'openState beats shutHas, disclosure, and saved');
  assert.equal(pShutWins.hasAttribute('data-open'), false, 'shutHas beats disclosure and saved');
  assert.equal(pDiscWins.hasAttribute('data-open'), true, 'disclosure beats saved');
  assert.equal(pSavedFallback.hasAttribute('data-open'), true, 'saved by key restores panel under stashed:true');
  assert.equal(pIdFallback.hasAttribute('data-open'), true, 'saved by id restores republished panel under stashed:true');
  assert.equal(pStaleClosed.hasAttribute('data-open'), true, 'stale unattributed false does not collapse server-open panel under stashed:true');
  assert.equal(sysDisc.open, true, 'disclosure beats saved for .system-run');
  assert.equal(sysSaved.open, false, 'unattributed saved state does not overwrite server .system-run under stashed:true');
});

test('newlyClosed protects session-opened .entry-panel across forgetOpen, morphBoard, virtualStashUpdate, boardOrderClose, and boardOrderFinish', () => {
  const dashSrc = fs.readFileSync(path.join(ASSETS, 'dashboard.js'), 'utf8');
  const boardSrc = fs.readFileSync(path.join(ASSETS, 'dashboard-board.js'), 'utf8');
  const stagingKeepSrc = fs.readFileSync(path.join(ASSETS, 'dashboard-board-staging-keep.js'), 'utf8');
  const virtualSrc = fs.readFileSync(path.join(ASSETS, 'dashboard-board-virtual.js'), 'utf8');

  const openState = {
    'k:doc:A': true,
    'k:item:A-1': true,
    'k:panel:p1': true,
    'k:entry:e-sess': true,
  };
  const discMap = new Map([['sess-a/entry:e-disc', true]]);
  const deleteManyCalls = [];
  const deleteCalls = [];
  const forgotNodes = [];
  const doc = {
    documentElement: makeEl('html', { 'data-rid': 'sess-a' }),
    createElement: tag => makeEl(tag),
  };
  const virtualStore = new Map();
  const virtualEvictedMeta = new Map();
  const boardBodyCache = { set() {}, get() { return null; } };
  const ctx = {
    window: null,
    doc,
    rid: 'sess-a',
    openState,
    boardSwapGen: 0,
    boardSeen: {},
    boardLone: {},
    boardPending: {},
    boardImmediate: {},
    anchorSized: { bounded: true },
    virtualStore,
    virtualEvictedMeta,
    VIRTUAL_KEEP_ATTRS: {},
    boardBodyCache,
    wbHistory: {
      disclosure: {
        keyOf: d => {
          const id = /^p[1-9][0-9]*$/.test(d.id || '') ? 'panel:' + d.id : d.getAttribute('data-key');
          return id ? 'sess-a/' + id : null;
        },
        get: k => discMap.has(k) ? discMap.get(k) : undefined,
        delete: k => { deleteCalls.push(k); return discMap.delete(k); },
        deleteMany: keys => {
          deleteManyCalls.push(Array.from(keys));
          let changed = false;
          for (const k of keys) if (discMap.delete(k)) changed = true;
          return changed;
        },
      },
    },
    virtualGeneration: () => 1,
    fmtTimes() {},
    WsCards: {
      weave: w => ({ pins: [], board: w }),
      settle: (el, p) => { el.childNodes = p.board.slice(); },
      docked: () => [],
      isDocked: () => false,
      wrap() {},
      decorate() {},
    },
    q: (sel, el) => el && el.querySelectorAll ? Array.from(el.querySelectorAll(sel)) : [],
    vpSlice: Array.prototype.slice,
    vpBindSec() {},
    vpInvVirtual() {},
    virtualDrainTransition() {},
    virtualScalarMeta: (k, _, rec) => rec,
    virtualRefreshTopic() {},
    virtualHasAskItem: () => false,
    virtualStorePut: (k, rec) => virtualStore.set(k, rec),
    virtualIsNearNode: () => false,
    boardNodes: input => input,
    topicKey: n => n && n.tagName === 'SECTION' && n.classList.contains('topic') ? n.getAttribute('data-topic') : null,
    topicSeen: n => n.outerHTML,
    holdEcho: () => false,
    frameGraftable: () => null,
    frameKeep: () => [],
    frameGrafts: () => [],
    frameKept() {},
    keepTopicHead() {},
    boardSheetGraftable: () => null,
    boardOrderClose() {},
    boardOrderFreeze() {},
    boardOrderWatch() {},
    boardJsonSection: () => null,
    virtualCaptureOpen: () => [],
    virtualRestoreOpen() {},
    setFoldOpen: (d, v) => { if (d.tagName === 'DETAILS') d.open = v; else d.toggleAttribute('data-open', !!v); },
    openKey: d => {
      if (d.classList.contains('entry-panel') && /^p[1-9][0-9]*$/.test(d.id || '')) return 'k:panel:' + d.id;
      return d.hasAttribute('data-key') ? 'k:' + d.getAttribute('data-key') : null;
    },
    Set, Map, Array, Object, String, Number, RegExp, Math,
  };
  ctx.window = ctx;

  // Provide matching querySelectorAll for details[data-key] and div.entry-panel[data-key].
  function attachQsa(el) {
    enhanceSelectorSupport(el);
    return el;
  }

  vm.createContext(ctx);
  vm.runInContext([
    extractFn(dashSrc, 'forgetOpen'),
    extractFn(virtualSrc, 'virtualDisclosureScope'),
    extractFn(virtualSrc, 'virtualIsPanelRecord'),
    extractFn(virtualSrc, 'virtualIsSessionOpenedPanel'),
    extractFn(virtualSrc, 'virtualForgetClosedMeta'),
    extractFn(virtualSrc, 'virtualFilterClosedRecord'),
    extractFn(virtualSrc, 'virtualSyncAttrs'),
    extractFn(virtualSrc, 'virtualStashHeader'),
    extractFn(virtualSrc, 'virtualStashUpdate'),
    extractFn(stagingKeepSrc, 'boardOrderClose'),
    extractFn(stagingKeepSrc, 'boardOrderFinish'),
    extractFn(boardSrc, 'morphBoard'),
  ].join('\n'), ctx);

  // 1. forgetOpen only deletes details[data-key], never div.entry-panel[data-key].
  const tForget = attachQsa(makeEl('section', { class: 'topic', 'data-topic': 'A' }, [
    makeDetails('doc:A', 'tdoc', true),
    makeDetails('item:A-1', 'sx', true),
    makePanel('entry:e1', { id: 'p1', open: true }),
    makePanel('entry:e-sess', { open: true }),
  ]));
  ctx.forgetOpen(tForget);
  assert.equal('k:doc:A' in openState, false, 'tdoc details key dropped');
  assert.equal('k:item:A-1' in openState, false, 'sx details key dropped');
  assert.equal(openState['k:panel:p1'], true, 'session-opened p1 panel preserved');
  assert.equal(openState['k:entry:e-sess'], true, 'session-opened entry panel preserved');

  // 2. virtualStashUpdate on closed keeps session-opened panels in rec.openDetails.
  openState['k:doc:S'] = true;
  const liveS = attachQsa(makeEl('section', { class: 'topic', 'data-topic': 'S', 'data-wb-virtual': '1' }, [
    makeEl('div', { class: 'tophead' }),
  ]));
  const incS = attachQsa(makeEl('section', { class: 'topic closed', 'data-topic': 'S' }, [
    makeEl('div', { class: 'tophead' }),
    makeDetails('doc:S', 'tdoc', true),
  ]));
  virtualStore.set('S', {
    children: null,
    stashed: attachQsa(makeEl('section', {}, [makeDetails('doc:S', 'tdoc', true)])),
    openDetails: [
      { key: 'doc:S', id: '', idx: 0, open: true, panel: false },
      { key: 'entry:e-default', id: '', idx: 1, open: true, panel: true },
      { key: 'entry:e-sess', id: '', idx: 2, open: true, panel: true },
      { key: 'entry:e-disc', id: '', idx: 3, open: true, panel: true },
      { key: 'entry:e-closed', id: 'p1', idx: 4, open: false, panel: true },
    ],
  });
  ctx.virtualStashUpdate(liveS, incS);
  assert.equal('k:doc:S' in openState, false, 'virtualStashUpdate drops non-panel details key');
  assert.deepEqual(
    virtualStore.get('S').openDetails.map(x => x.key),
    ['entry:e-sess', 'entry:e-disc'],
    'virtualStashUpdate retains only open session-opened panels'
  );

  // 3. morphBoard taken: view.folds.has(k) prevents wipe; !view.folds.has(k) filters to session-opened panels.
  const origForget = ctx.forgetOpen;
  ctx.forgetOpen = el => { forgotNodes.push(el); origForget(el); };
  ctx.virtualStashUpdate = () => false;

  const heldTaken = {
    openDetails: [{ key: 'doc:H', id: '', idx: 0, open: true, panel: false }, { key: 'entry:e-default', id: '', idx: 1, open: true, panel: true }],
    stashed: attachQsa(makeEl('section', {}, [makeDetails('doc:H', 'tdoc', true)])),
  };
  const closeTaken = {
    openDetails: [
      { key: 'doc:C', id: '', idx: 0, open: true, panel: false },
      { key: 'entry:e-default', id: '', idx: 1, open: true, panel: true },
      { key: 'entry:e-sess', id: '', idx: 2, open: true, panel: true },
      { key: 'entry:e-disc', id: '', idx: 3, open: true, panel: true },
    ],
    stashed: attachQsa(makeEl('section', {}, [makeDetails('doc:C', 'tdoc', true)])),
  };
  openState['k:doc:H'] = true;
  openState['k:doc:C'] = true;
  ctx.virtualTakeCollapsed = k => (k === 'H' ? heldTaken : k === 'C' ? closeTaken : null);
  const board = attachQsa(makeEl('div', {}, [
    attachQsa(makeEl('section', { class: 'topic', 'data-topic': 'H', 'data-wb-virtual': '1' })),
    attachQsa(makeEl('section', { class: 'topic', 'data-topic': 'C', 'data-wb-virtual': '1' })),
  ]));
  const incH = attachQsa(makeEl('section', { class: 'topic closed', 'data-topic': 'H' }));
  const incC = attachQsa(makeEl('section', { class: 'topic closed', 'data-topic': 'C' }));
  const view = { folds: new Set(['H']), holds: {}, visible: new Map(), saved: new Map(), watch: new Set(), paged: new Set() };
  ctx.boardSeen = { 't:H': 'old-h', 't:C': 'old-c' };
  const htmlWithView = [incH, incC];
  htmlWithView.view = view;
  ctx.morphBoard(board, htmlWithView);

  assert.equal(heldTaken.openDetails.length, 2, 'view.folds protects held topic taken.openDetails');
  assert.equal(openState['k:doc:H'], true, 'view.folds skips forgetOpen on held topic');
  assert.deepEqual(closeTaken.openDetails.map(x => x.key), ['entry:e-sess', 'entry:e-disc'], 'closed taken filters to session-opened panels');
  assert.equal('k:doc:C' in openState, false, 'closed taken forgets non-panel details key');

  // Verify morphBoard works even without virtualIsSessionOpenedPanel (isolated dashboardFuncs harness).
  const savedHelper = ctx.virtualIsSessionOpenedPanel;
  delete ctx.virtualIsSessionOpenedPanel;
  const isoTaken = {
    openDetails: [
      { key: 'entry:e-default', id: '', idx: 0, open: true, panel: true },
      { key: 'entry:e-sess', id: '', idx: 1, open: true, panel: true },
    ],
    stashed: attachQsa(makeEl('section')),
  };
  ctx.virtualTakeCollapsed = () => isoTaken;
  const isoBoard = attachQsa(makeEl('div', {}, [attachQsa(makeEl('section', { class: 'topic', 'data-topic': 'ISO', 'data-wb-virtual': '1' }))]));
  const isoInc = attachQsa(makeEl('section', { class: 'topic closed', 'data-topic': 'ISO' }));
  ctx.boardSeen = { 't:ISO': 'old-iso' };
  ctx.morphBoard(isoBoard, [isoInc]);
  assert.deepEqual(isoTaken.openDetails.map(x => x.key), ['entry:e-sess']);
  ctx.virtualIsSessionOpenedPanel = savedHelper;
  ctx.forgetOpen = origForget;

  // 4. boardOrderClose preserves session-opened panels and forgets non-panel details
  //    from openState + disclosure via batched deleteMany on virtualized topics.
  deleteManyCalls.length = 0;
  deleteCalls.length = 0;
  openState['k:doc:ORD'] = true;
  discMap.set('sess-a/doc:ORD', true);
  discMap.set('sess-a/settlement:ORD', true);
  const ordNode = attachQsa(makeEl('section', { class: 'topic', 'data-topic': 'ORD', 'data-wb-virtual': '1' }));
  const ordDetails = [
    { key: 'doc:ORD', id: '', open: true, panel: false },
    { key: 'entry:e-default', id: '', open: true, panel: true },
    { key: 'entry:e-sess', id: '', open: true, panel: true },
    { key: 'entry:e-disc', id: '', open: true, panel: true },
    { key: 'settlement:ORD', id: '', open: true, panel: false },
  ];
  virtualStore.set('ORD', { openDetails: ordDetails });
  const ordView = { visible: new Map(), folds: new Set(), saved: new Map(), watch: new Set() };
  ctx.boardOrderClose(ordView, 'ORD', ordNode, true, () => false);
  assert.equal(ordDetails[0].open, false);
  assert.equal(ordDetails[1].open, false);
  assert.equal(ordDetails[2].open, true);
  assert.equal(ordDetails[3].open, true);
  assert.equal(ordDetails[4].open, false);
  assert.equal('k:doc:ORD' in openState, false, 'boardOrderClose drops virtualized non-panel openState');
  assert.deepEqual(deleteManyCalls, [['sess-a/doc:ORD', 'sess-a/settlement:ORD']], 'M6: virtualForgetClosedMeta batches non-panel keys into deleteMany');
  assert.deepEqual(deleteCalls, [], 'M6: deleteMany avoids per-key delete fallback');
  assert.equal(discMap.has('sess-a/doc:ORD'), false, 'boardOrderClose drops virtualized tdoc from disclosure');
  assert.equal(discMap.has('sess-a/settlement:ORD'), false, 'boardOrderClose drops virtualized sx from disclosure');
  assert.equal(discMap.get('sess-a/entry:e-disc'), true, 'boardOrderClose preserves session-opened panel in disclosure');

  // 4b. virtualStashHeader (headerOnly close) forgets virtualized non-panel details via deleteMany and keeps session-opened panels.
  deleteManyCalls.length = 0;
  deleteCalls.length = 0;
  openState['k:system:H1'] = true;
  discMap.set('sess-a/system:H1', true);
  const hdrHeadLive = makeEl('div', { class: 'tophead' });
  hdrHeadLive.replaceChildren = function () {};
  const hdrHeadInc = makeEl('div', { class: 'tophead' });
  const liveHdr = attachQsa(makeEl('section', { class: 'topic', 'data-topic': 'HDR', 'data-wb-virtual': '1', 'data-th': 'rev1' }, [hdrHeadLive]));
  const incHdr = attachQsa(makeEl('section', { class: 'topic closed', 'data-topic': 'HDR', 'data-th': 'rev2' }, [hdrHeadInc]));
  virtualStore.set('HDR', {
    revision: 'rev1',
    generation: 1,
    openDetails: [
      { key: 'system:H1', id: '', open: true, panel: false },
      { key: 'entry:e-disc', id: '', open: true, panel: true },
    ],
  });
  assert.equal(ctx.virtualStashHeader(liveHdr, incHdr), true);
  assert.equal('k:system:H1' in openState, false, 'virtualStashHeader drops non-panel openState');
  assert.deepEqual(deleteManyCalls, [['sess-a/system:H1']], 'M6: virtualStashHeader uses batched deleteMany');
  assert.deepEqual(deleteCalls, []);
  assert.equal(discMap.has('sess-a/system:H1'), false, 'virtualStashHeader drops non-panel disclosure');
  assert.equal(discMap.get('sess-a/entry:e-disc'), true, 'virtualStashHeader preserves session-opened panel in disclosure');
  assert.deepEqual(virtualStore.get('HDR').openDetails.map(x => x.key), ['entry:e-disc']);

  // 5. boardOrderFinish (!saved) preserves session-opened .entry-panel while folding default panels and <details>.
  const finTdoc = makeDetails('doc:FIN', 'tdoc', true);
  const finDefaultPanel = makePanel('entry:e-default', { open: true });
  const finSessPanel = makePanel('entry:e-sess', { open: true });
  const finDiscPanel = makePanel('entry:e-disc', { open: true });
  const finSec = attachQsa(makeEl('section', { class: 'topic closed', 'data-topic': 'FIN' }, [
    finTdoc, finDefaultPanel, finSessPanel, finDiscPanel,
  ]));
  ctx.boardJsonSection = k => (k === 'FIN' ? finSec : null);
  const finView = { visible: new Map(), folds: new Set(), saved: new Map([['FIN', null]]), watch: new Set() };
  ctx.boardOrderFinish(finView, {});
  assert.equal(finTdoc.open, false, 'non-panel tdoc folds');
  assert.equal(finDefaultPanel.hasAttribute('data-open'), false, 'default offscreen panel folds');
  assert.equal(finSessPanel.hasAttribute('data-open'), true, 'openState session panel stays open');
  assert.equal(finDiscPanel.hasAttribute('data-open'), true, 'disclosure session panel stays open');
});

test('swapBoot defers non-free virtual reconciliation until post-boot read/write without flushing or reading layout', () => {
  function makeSwapBootWorld(opts = {}) {
    const nodes = Array.from({ length: 6 }, (_, i) => makeTopic(`t${i}`));
    let phase = '';
    let rectReads = 0;
    let rectReadsInWrite = 0;
    let flushCalls = 0;
    const reads = [];
    const writes = [];
    const cancelledOwners = [];
    const allReads = [];
    const allWrites = [];
    let genOverride = null;

    function upsert(list, fn, meta) {
      const key = meta && meta.owner && meta.key ? `${meta.owner}:${meta.key}` : '';
      const existing = key ? list.find(s => s.active && s.slotKey === key) : null;
      if (existing) {
        existing.fn = fn;
        existing.meta = meta;
        return existing;
      }
      const s = { fn, meta, slotKey: key, active: true, cancel() { s.active = false; } };
      list.push(s);
      return s;
    }

    const scheduler = {
      version: 1,
      phase: () => phase,
      readPhase(fn, meta) {
        const s = upsert(reads, fn, meta);
        allReads.push(s);
        return s;
      },
      writePhase(fn, meta) {
        const s = upsert(writes, fn, meta);
        allWrites.push(s);
        return s;
      },
      flush() {
        flushCalls++;
        const prev = phase;
        try {
          phase = 'read';
          const rBatch = reads.splice(0);
          for (const s of rBatch) if (s.active) { s.active = false; s.fn(); }
          phase = 'write';
          const wBatch = writes.splice(0);
          for (const s of wBatch) if (s.active) { s.active = false; s.fn(); }
        } finally {
          phase = prev;
        }
      },
      cancelOwner(owner) {
        cancelledOwners.push(owner);
        for (const s of reads) if (s.meta && s.meta.owner === owner) s.active = false;
        for (const s of writes) if (s.meta && s.meta.owner === owner) s.active = false;
      },
    };

    const w = loadVirtualWorld(nodes, false, {
      doc: { hidden: false },
      ctx: {
        swapBoot: opts.swapBoot !== false,
        dialScrubbing: false,
        wsLayoutScheduler: scheduler,
        wsReadPhase: (fn, meta) => scheduler.readPhase(fn, meta),
        wsWritePhase: (fn, meta) => scheduler.writePhase(fn, meta),
      },
    });
    const { ctx, bcol } = w;
    bcol.clientLeft = 0; bcol.clientTop = 0; bcol.clientWidth = 800; bcol.clientHeight = 600;
    bcol.getBoundingClientRect = () => {
      rectReads++;
      if (phase === 'write') rectReadsInWrite++;
      return { top: 0, bottom: 600, left: 0, right: 800, width: 800, height: 600 };
    };
    ctx.anchorBand = () => ({ top: 0, bot: 600 });
    nodes.forEach((n, idx) => {
      n.getBoundingClientRect = () => {
        rectReads++;
        if (phase === 'write') rectReadsInWrite++;
        // t4 intersects [400, 650] beyond virtualNearSlots = 2 from t0; t5 is offscreen.
        if (idx === 4) return { top: 400, bottom: 650, left: 0, right: 800, width: 800, height: 250 };
        if (idx === 5) return { top: 900, bottom: 1100, left: 0, right: 800, width: 800, height: 200 };
        return { top: idx * 100, bottom: idx * 100 + 80, left: 0, right: 800, width: 800, height: 80 };
      };
    });
    const origGen = ctx.BoardViewport.generation;
    ctx.BoardViewport.generation = () => (genOverride !== null ? genOverride : origGen());
    return {
      ctx, nodes, reads, writes, allReads, allWrites, cancelledOwners, scheduler,
      rectReads: () => rectReads,
      rectReadsInWrite: () => rectReadsInWrite,
      flushCalls: () => flushCalls,
      resetCounters() { rectReads = 0; rectReadsInWrite = 0; flushCalls = 0; },
      bumpGen() { genOverride = (genOverride !== null ? genOverride : origGen()) + 1; },
      setPhase(p) { phase = p; },
    };
  }

  // (a) + (b): During swapBoot, reconcile/resumable/capture/measure do zero flush,
  // zero geometry reads, keep all topics hydrated, and re-queue if an unrelated flush fires mid-boot.
  {
    const w = makeSwapBootWorld({ swapBoot: true });
    const { ctx, nodes } = w;
    ctx.WsBoardVirtual.resetStats();

    assert.equal(ctx.WsBoardVirtual.reconcile({ full: true }), false);
    assert.equal(ctx.WsBoardVirtual.reconcile({ full: false, prune: true }), false);
    assert.equal(ctx.WsBoardVirtual.reconcile({ full: false, force: true }), false);
    const steps = ctx.WsBoardVirtual.reconcile({ full: true, resumable: true });
    while (!steps.next().done) {}
    assert.equal(ctx.virtualCaptureNonFreeVisible(), null);
    assert.equal(ctx.virtualMeasureNonFreeVisible(nodes, nodes[0], w.scheduler, ''), null);

    // Defense-in-depth: direct virtualMergeNonFreeVisible during swapBoot does zero reads/flushes.
    const near = new Set([nodes[0]]);
    ctx.virtualMergeNonFreeVisible(nodes, near, nodes[0], { full: false });

    assert.equal(w.flushCalls(), 0, 'swapBoot never calls boardFlushCapture/scheduler.flush');
    assert.equal(w.rectReads(), 0, 'swapBoot performs zero getBoundingClientRect reads');
    assert.equal(w.rectReadsInWrite(), 0);
    assert.ok(nodes.every(n => !n.hasAttribute('data-wb-virtual')), 'all topics stay hydrated during swapBoot');
    assert.equal(w.reads.filter(s => s.active && s.meta?.owner === 'board-virtual' && s.meta?.key === 'swap-boot-reconcile').length, 1,
      'deferred swapBoot read job is coalesced by owner/key');

    // An unrelated flush while swapBoot is still true must perform zero geometry reads
    // and re-queue the deferred read via write phase for the next frame/flush.
    w.scheduler.flush();
    assert.equal(w.rectReads(), 0, 'mid-swapBoot unrelated flush performs zero geometry reads');
    assert.equal(w.rectReadsInWrite(), 0);
    assert.ok(nodes.every(n => !n.hasAttribute('data-wb-virtual')), 'topics stay hydrated after mid-swapBoot flush');
    assert.equal(w.reads.filter(s => s.active && s.meta?.owner === 'board-virtual' && s.meta?.key === 'swap-boot-reconcile').length, 1,
      'mid-swapBoot read re-queues via write phase for post-boot flush');

    // (c): Post-boot flush runs read -> write with zero rect reads in write phase,
    // preserves visible t4 beyond virtualNearSlots, collapses offscreen t5, and honors coalesced flags.
    ctx.dialScrubbing = true;
    ctx.swapBoot = false;
    w.scheduler.flush();
    assert.ok(w.rectReads() > 0, 'post-boot read phase measures fresh visibility');
    assert.equal(w.rectReadsInWrite(), 0, 'post-boot write phase performs zero geometry reads');
    assert.equal(nodes[4].hasAttribute('data-wb-virtual'), false, 'visible t4 stays hydrated after post-boot reconcile');
    assert.equal(nodes[5].hasAttribute('data-wb-virtual'), true, 'offscreen t5 collapses after post-boot reconcile');
    const stats = ctx.WsBoardVirtual.stats();
    assert.equal(stats.fullReconciles, 1, 'coalesced full:true survives subsequent full:false calls');
    assert.equal(stats.prunes, 1, 'coalesced prune:true survives subsequent calls');

    // Explicit visibleSet bypasses swapBoot deferral without flushing or reading layout.
    ctx.dialScrubbing = false;
    ctx.virtualHydrate(nodes[5]);
    ctx.swapBoot = true;
    w.resetCounters();
    ctx.WsBoardVirtual.reconcile({ full: false, visibleSet: new Set([nodes[5]]) });
    assert.equal(w.flushCalls(), 0, 'explicit visibleSet does not flush during swapBoot');
    assert.equal(w.rectReads(), 0, 'explicit visibleSet does not read layout during swapBoot');
    assert.equal(nodes[5].hasAttribute('data-wb-virtual'), false, 'explicit visibleSet protects t5 during swapBoot');
    assert.equal(nodes[4].hasAttribute('data-wb-virtual'), true, 'explicit visibleSet bypasses deferral and collapses omitted t4');
  }

  // (d1): virtualReset cancels board-virtual and ignores stale deferred read callbacks even if invoked directly.
  {
    const w = makeSwapBootWorld({ swapBoot: true });
    w.ctx.WsBoardVirtual.reconcile({ full: true });
    const staleRead = w.allReads[w.allReads.length - 1];
    assert.ok(staleRead && staleRead.meta?.key === 'swap-boot-reconcile');
    w.cancelledOwners.length = 0;
    w.ctx.virtualReset();
    assert.ok(w.cancelledOwners.includes('board-virtual'), 'virtualReset cancels board-virtual');
    w.ctx.swapBoot = false;
    staleRead.fn();
    w.scheduler.flush();
    assert.equal(w.rectReads(), 0, 'stale deferred read after virtualReset performs zero geometry reads');
    assert.ok(w.nodes.every(n => !n.hasAttribute('data-wb-virtual')), 'stale deferred read after virtualReset does not collapse topics');
  }

  // (d2): Generation advance ignores stale deferred read callbacks without requiring virtualReset.
  {
    const w = makeSwapBootWorld({ swapBoot: true });
    w.ctx.WsBoardVirtual.reconcile({ full: true });
    const staleRead = w.allReads[w.allReads.length - 1];
    w.bumpGen();
    w.ctx.swapBoot = false;
    staleRead.fn();
    w.scheduler.flush();
    assert.equal(w.rectReads(), 0, 'stale deferred read after generation advance performs zero geometry reads');
    assert.ok(w.nodes.every(n => !n.hasAttribute('data-wb-virtual')), 'stale deferred read after generation advance does not collapse topics');
  }

  // (d3): virtualReset / generation advance between read and write ignores stale deferred write callbacks.
  {
    const w = makeSwapBootWorld({ swapBoot: true });
    w.ctx.WsBoardVirtual.reconcile({ full: true });
    const queuedRead = w.allReads[w.allReads.length - 1];
    w.ctx.swapBoot = false;
    w.setPhase('read');
    queuedRead.fn();
    w.setPhase('');
    const staleWrite = w.allWrites[w.allWrites.length - 1];
    assert.ok(staleWrite && staleWrite.meta?.key === 'swap-boot-reconcile');
    w.bumpGen();
    w.setPhase('write');
    staleWrite.fn();
    w.setPhase('');
    assert.equal(w.rectReadsInWrite(), 0);
    assert.ok(w.nodes.every(n => !n.hasAttribute('data-wb-virtual')), 'stale deferred write after generation advance does not collapse topics');
  }
});
