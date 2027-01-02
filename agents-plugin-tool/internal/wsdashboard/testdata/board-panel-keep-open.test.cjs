'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

const boardJsonSrc = readAssetSource('wsdashboard', 'dashboard-board-json.js');

function matchSingle(el, part) {
  let s = part.trim();
  if (!s) return false;
  const tagM = s.match(/^[a-zA-Z0-9_-]+/);
  if (tagM) {
    if (el.tagName !== tagM[0].toUpperCase()) return false;
    s = s.slice(tagM[0].length);
  }
  for (const m of s.matchAll(/([.#])([\w-]+)|\[([\w-]+)(?:="([^"]*)")?\]/g)) {
    if (m[1] === '.' && !el.classList.contains(m[2])) return false;
    if (m[1] === '#' && el.id !== m[2]) return false;
    if (m[3]) {
      if (!el.hasAttribute(m[3])) return false;
      if (m[4] !== undefined && el.getAttribute(m[3]) !== m[4]) return false;
    }
  }
  return true;
}

function makeEl(tag, opts = {}) {
  const attrs = Object.assign({}, opts.attrs || {});
  const classes = new Set(opts.cls || []);
  let rectCalls = 0;
  let queryAllCalls = 0;
  const node = {
    nodeType: 1,
    tagName: tag.toUpperCase(),
    attrs,
    children: [],
    childNodes: [],
    parentNode: null,
    parentElement: null,
    isConnected: opts.connected !== false,
    hidden: !!opts.hidden,
    style: {},
    dataset: {},
    _rect: opts.rect || { top: 0, bottom: 0, left: 0, right: 0, height: 0 },
    get id() { return attrs.id || ''; },
    set id(v) { attrs.id = String(v); },
    get className() { return Array.from(classes).join(' '); },
    classList: {
      contains: c => classes.has(c),
      add: (...cs) => cs.forEach(c => classes.add(c)),
      remove: (...cs) => cs.forEach(c => classes.delete(c)),
    },
    hasAttribute: k => Object.prototype.hasOwnProperty.call(attrs, k),
    getAttribute: k => Object.prototype.hasOwnProperty.call(attrs, k) ? attrs[k] : null,
    setAttribute: (k, v) => { attrs[k] = String(v); },
    removeAttribute: k => { delete attrs[k]; },
    appendChild(child) {
      if (child.parentNode) child.parentNode.removeChild(child);
      child.parentNode = node;
      child.parentElement = node;
      node.children.push(child);
      node.childNodes = node.children;
      return child;
    },
    removeChild(child) {
      const i = node.children.indexOf(child);
      if (i >= 0) {
        node.children.splice(i, 1);
        node.childNodes = node.children;
        child.parentNode = null;
        child.parentElement = null;
      }
      return child;
    },
    contains(target) {
      for (let cur = target; cur; cur = cur.parentNode) if (cur === node) return true;
      return false;
    },
    matches(sel) {
      return sel.split(',').some(part => matchSingle(node, part));
    },
    closest(sel) {
      for (let cur = node; cur; cur = cur.parentNode) {
        if (cur.matches && cur.matches(sel)) return cur;
      }
      return null;
    },
    querySelectorAll(sel) {
      queryAllCalls++;
      const s = sel.trim();
      if (s.startsWith(':scope >')) {
        const sub = s.slice(':scope >'.length).trim();
        return node.children.filter(ch => matchSingle(ch, sub));
      }
      const out = [];
      const walk = cur => {
        for (const ch of cur.children) {
          if (matchSingle(ch, s)) out.push(ch);
          walk(ch);
        }
      };
      walk(node);
      return out;
    },
    querySelector(sel) {
      return node.querySelectorAll(sel)[0] || null;
    },
    getBoundingClientRect() {
      rectCalls++;
      if (opts.onRect) opts.onRect(node);
      return node._rect;
    },
    get _rectCalls() { return rectCalls; },
    get _queryAllCalls() { return queryAllCalls; },
    resetCounts() { rectCalls = 0; queryAllCalls = 0; },
  };
  for (const ch of opts.children || []) node.appendChild(ch);
  return node;
}

function createHarness(overrides = {}) {
  const bcol = makeEl('div', { attrs: { id: 'bcol' } });
  const board = makeEl('div', { attrs: { id: 'r-board', 'data-h': 'h1' } });
  bcol.appendChild(board);
  const sections = new Map();
  const rectPhases = [];
  const bandCalls = [];
  let phase = '';
  let flushCalls = 0;
  const readQueue = [];
  let ctrlOpts = null;
  const openState = {};
  const disclosureMap = new Map();
  const disclosureCalls = { get: 0, set: [] };
  const loadEntryCalls = [];
  const hydrateCalls = [];
  const boardMotionArgs = { reset: 0 };

  const scheduler = {
    phase: () => phase,
    flush() {
      flushCalls++;
      const batch = readQueue.splice(0);
      if (!batch.length) return;
      const prev = phase;
      phase = 'read';
      try {
        for (const item of batch) if (!item.cancelled) item.fn();
      } finally {
        phase = prev;
      }
    },
  };

  const doc = {
    hidden: false,
    documentElement: makeEl('html'),
    scrollingElement: null,
    activeElement: null,
    addEventListener() {},
    getElementById: () => null,
    createElement: tag => makeEl(tag),
  };

  const win = {
    wsLayoutScheduler: scheduler,
    WsOverview: null,
    WsCards: {
      docked: () => [],
      toolbar: () => null,
      weave: slots => ({ board: slots }),
      settle() {},
      decorate() {},
      syncTopicCounts() {},
      isDocked: () => false,
    },
    wbHistory: {
      disclosure: {
        keyOf: el => {
          const id = el.getAttribute('id');
          if (/^p[1-9][0-9]*$/.test(id || '')) return 'panel:' + id;
          return el.getAttribute('data-key') || null;
        },
        get: key => { disclosureCalls.get++; return disclosureMap.get(key); },
        set: (key, val) => { disclosureCalls.set.push([key, val]); disclosureMap.set(key, val); },
      },
      loadEntry: body => { loadEntryCalls.push(body); return true; },
      init() {},
      refreshEntries() {},
      retryEntries() {},
      sweep() {},
      refreshImages() {},
    },
    matchMedia: () => ({ matches: false, addEventListener() {} }),
  };

  const ctx = vm.createContext({
    Map, WeakMap, WeakSet, Set, Object, Array, String, Number, Math, Promise, Date, Error,
    window: win,
    doc,
    root: makeEl('div', { attrs: { id: 'root' } }),
    $: id => (id === 'bcol' ? bcol : null),
    region: name => (name === 'board' ? board : null),
    q: (sel, el) => (el || doc.documentElement).querySelectorAll(sel),
    frag: () => makeEl('div'),
    wsT: k => k,
    pageHidden: () => !!doc.hidden,
    inBoard: el => board.contains(el),
    editing: () => false,
    topicKey: el => el && el.getAttribute('data-topic'),
    anchorNode: key => key.startsWith('t:') ? sections.get(key.slice(2)) || null : null,
    virtualFindTopic: () => null,
    virtualDropCollapsed() {},
    virtualReset() {},
    virtualPrune() {},
    virtualRefreshTopic() {},
    onSessionReset() {},
    queueRegionApply() {},
    queueDraft() {},
    bandBoard() {},
    vpBindSec() {},
    restoreOpen() {},
    fmtTimes() {},
    sweepOutImgs() {},
    mermaid() { hydrateCalls.push('mermaid'); },
    math() {},
    mountFrames() {},
    indexFrames() {},
    bindCapsuleNotes() {},
    applySent() {},
    syncChips() {},
    syncWbUpdateItems() {},
    boardAdmitUserCloses() {},
    boardApplied() {},
    boardPresentation: () => null,
    boardScheduleFlushViewed() {},
    boardChoiceResetNotice() {},
    boardSheetCancel() {},
    boardSheetFrame() {},
    boardOrderFreeze() {},
    boardOrderPages() {},
    boardOrderRetain: () => false,
    boardOrderClose() {},
    boardOrderFinish() {},
    anchorRelayout() {},
    anchorSized: { bounded: false },
    boardReadingBand: box => {
      bandCalls.push({ box, phase });
      return overrides.band ? overrides.band(box) : { top: 100, bot: 500, left: 0, right: 800 };
    },
    wsReadPhase: fn => {
      const item = { fn, cancelled: false, cancel() { this.cancelled = true; } };
      readQueue.push(item);
      return item;
    },
    boardFlushCapture: (read, captured) => {
      try {
        scheduler.flush();
        if (!captured()) scheduler.flush();
      } finally { read.cancel(); }
    },
    BoardViewport: {
      free: () => false,
      isNear: () => true,
    },
    BoardScroll: {
      generation: () => 1,
      beginUpdate: () => ({ gen: 1 }),
      commitUpdate() {},
    },
    boardPending: {},
    boardImmediate: {},
    boardOwn: {},
    boardSeen: {},
    boardPaged: Object.create(null),
    boardLone: Object.create(null),
    boardSwapGen: 0,
    boardLatest: null,
    boardRendered: null,
    openState,
    openKey: d => {
      if (d.classList.contains('entry-panel') && /^p[1-9][0-9]*$/.test(d.getAttribute('id') || '')) {
        return 'k:panel:' + d.getAttribute('id');
      }
      if (d.hasAttribute('data-key')) return 'k:' + d.getAttribute('data-key');
      return null;
    },
    ...overrides.ctx,
  });

  vm.runInContext(boardJsonSrc, ctx);
  ctx.boardJsonModule = {
    createBoardJson: opts => {
      ctrlOpts = opts;
      return {
        applySnapshot: () => ({ ok: true, topics: [], orderChanged: false, removedTopics: [], changedTopics: [] }),
        applyDelta: () => ({ ok: true, topics: [], orderChanged: false, removedTopics: [], changedTopics: [] }),
        topic: () => ({ th: 'r2', nodes: {}, entries_order: [], items_order: [] }),
        applied: () => ({ th: 'r1', nodes: {}, entries_order: [], items_order: [] }),
        adopt: () => false,
        patchTopic: () => ({ status: 'patched', mutations: 0, inserted: [] }),
        forgetApplied() {},
        resetProjection() {},
        stats: () => ({}),
      };
    },
    createCompositionTracker: () => ({ isComposing: () => false, dispose() {} }),
    patchBoardShell: () => true,
    boardUpdateFacts: () => ({ layout: false, arrivals: [] }),
    historyOrderChanged: () => false,
    appliedItemsChanged: () => false,
    defaultIsProtected: () => false,
    patchEntryDerived: () => ({}),
  };
  ctx.boardJsonComposition = ctx.boardJsonModule.createCompositionTracker();
  ctx.boardJsonCreate();
  ctx.boardJsonActive = true;
  ctx.boardJsonAppliedShell = '';

  function addSection(name, panels, opts = {}) {
    const sec = makeEl('section', {
      cls: ['topic', ...(opts.cls || [])],
      attrs: Object.assign({ 'data-topic': name, 'data-th': 'r1' }, opts.attrs),
      hidden: opts.hidden,
      connected: opts.connected,
      children: panels,
    });
    if (opts.docked) {
      const pbody = opts.pbody || makeEl('div', { cls: ['gal-pbody'] });
      for (const p of panels) pbody.appendChild(p);
      sec.appendChild(pbody);
    } else if (opts.parent) {
      opts.parent.appendChild(sec);
    } else {
      board.appendChild(sec);
    }
    sections.set(name, sec);
    return sec;
  }

  function makePanel(id, key, rect, opts = {}) {
    const attrs = Object.assign({ 'data-key': key }, id ? { id } : {}, opts.closed ? {} : { 'data-open': '' }, opts.attrs);
    return makeEl('div', {
      cls: ['entry-panel'],
      attrs,
      rect,
      onRect: () => rectPhases.push(phase),
    });
  }

  function makeInput(names, rev = 'r2', opts = {}) {
    const hashes = Object.create(null);
    const projections = Object.create(null);
    const topics = Object.create(null);
    for (const n of names) {
      hashes[n] = (opts.hashes && opts.hashes[n]) || rev;
      projections[n] = Object.assign(
        { th: hashes[n], nodes: {}, entries_order: [], items_order: [] },
        opts.projections && opts.projections[n] ? opts.projections[n] : {}
      );
      topics[n] = sections.get(n);
    }
    const input = { boardJson: true, order: names.slice(), hashes, projections, topics, rev, shellHTML: opts.shellHTML || '' };
    ctx.boardJsonInput = input;
    return input;
  }

  return {
    ctx, doc, win, bcol, board, sections, rectPhases, bandCalls,
    openState, disclosureMap, disclosureCalls, loadEntryCalls, hydrateCalls,
    boardMotionArgs,
    setPhase: p => { phase = p; },
    getFlushCalls: () => flushCalls,
    resetFlushCalls: () => { flushCalls = 0; },
    getOpts: () => ctrlOpts,
    addSection, makePanel, makeInput,
  };
}

test('pre-write capture runs inside wsReadPhase, detects 1px overlap, skips offscreen and data-max rects', () => {
  const h = createHarness();
  const pTop1px = h.makePanel('p1', 'entry:e1', { top: 100, bottom: 101, height: 1 });
  const pBot1px = h.makePanel('p2', 'entry:e2', { top: 499, bottom: 520, height: 21 });
  const pAbove = h.makePanel('p3', 'entry:e3', { top: 80, bottom: 100, height: 20 });
  const pBelow = h.makePanel('p4', 'entry:e4', { top: 500, bottom: 540, height: 40 });
  const pZeroH = h.makePanel('p5', 'entry:e5', { top: 200, bottom: 200, height: 0 });
  const pMax = h.makePanel('p6', 'entry:e6', { top: 9000, bottom: 9500, height: 500 }, { attrs: { 'data-max': '' } });
  const pClosed = h.makePanel('p7', 'entry:e7', { top: 200, bottom: 300, height: 100 }, { closed: true });
  h.addSection('t1', [pTop1px, pBot1px, pAbove, pBelow, pZeroH, pMax, pClosed]);

  const captured = h.ctx.boardJsonCaptureVisiblePanels(new Set(['t1']), false);
  assert.ok(captured instanceof WeakSet);
  assert.equal(captured.has(pTop1px), true, '1px top edge overlap kept');
  assert.equal(captured.has(pBot1px), true, '1px bottom edge overlap kept');
  assert.equal(captured.has(pAbove), false, 'r.bottom <= b.top rejected');
  assert.equal(captured.has(pBelow), false, 'r.top >= b.bot rejected');
  assert.equal(captured.has(pZeroH), false, 'zero-height panel rejected');
  assert.equal(captured.has(pMax), true, 'data-max panel kept without rect read');
  assert.equal(captured.has(pClosed), false, 'closed panel excluded');
  assert.equal(pMax._rectCalls, 0, 'data-max skips getBoundingClientRect');
  assert.equal(pClosed._rectCalls, 0, 'closed panel skips getBoundingClientRect');
  assert.equal(h.rectPhases.length, 5);
  assert.ok(h.rectPhases.every(p => p === 'read'), 'every rect read happened in wsReadPhase: ' + h.rectPhases);
  assert.equal(h.bandCalls.length, 1, 'boardReadingBand cached per box');
  assert.equal(h.bandCalls[0].phase, 'read');
});

test('pre-write capture fails closed during write phase, doc.hidden, reset, empty changes, and non-visible sections', () => {
  const h = createHarness();
  const p1 = h.makePanel('p1', 'entry:e1', { top: 200, bottom: 300, height: 100 });
  const pFiltered = h.makePanel('p2', 'entry:e2', { top: 200, bottom: 300, height: 100 });
  const pOff = h.makePanel('p3', 'entry:e3', { top: 200, bottom: 300, height: 100 });
  const pVirt = h.makePanel('p4', 'entry:e4', { top: 200, bottom: 300, height: 100 });
  const pCol = h.makePanel('p5', 'entry:e5', { top: 200, bottom: 300, height: 100 });
  const pHidden = h.makePanel('p6', 'entry:e6', { top: 200, bottom: 300, height: 100 });
  const pDisc = h.makePanel('p7', 'entry:e7', { top: 200, bottom: 300, height: 100 });
  h.addSection('t1', [p1]);
  h.addSection('filtered', [pFiltered], { attrs: { 'data-state-filtered': '1' } });
  h.addSection('off', [pOff], { attrs: { 'data-wb-offwindow': 'hidden' } });
  h.addSection('virt', [pVirt], { attrs: { 'data-wb-virtual': '1' } });
  h.addSection('col', [pCol], { cls: ['wb-collapsed'] });
  h.addSection('hid', [pHidden], { hidden: true });
  h.addSection('disc', [pDisc], { connected: false });

  h.setPhase('write');
  assert.equal(h.ctx.boardJsonCaptureVisiblePanels(new Set(['t1']), false), null);
  h.setPhase('');

  h.doc.hidden = true;
  assert.equal(h.ctx.boardJsonCaptureVisiblePanels(new Set(['t1']), false), null);
  h.doc.hidden = false;

  assert.equal(h.ctx.boardJsonCaptureVisiblePanels(new Set(['t1']), true), null);
  assert.equal(h.ctx.boardJsonCaptureVisiblePanels(new Set(), false), null);
  assert.equal(h.ctx.boardJsonCaptureVisiblePanels(null, false), null);

  assert.equal(h.ctx.boardJsonCaptureVisiblePanels(new Set(['filtered', 'off', 'virt', 'col', 'hid', 'disc']), false), null);
  assert.equal(h.rectPhases.length, 0, 'zero layout reads for all skipped cases');
});

test('pre-write capture honors WsOverview.holding() preview restriction and Tier 1 BoardViewport.isNear fast-path', () => {
  const nearCalls = [];
  const h = createHarness({
    ctx: {
      BoardViewport: {
        free: () => true,
        isNear: (sec, slots) => {
          nearCalls.push([sec.getAttribute('data-topic'), slots]);
          return sec.getAttribute('data-topic') === 'near';
        },
      },
    },
  });
  const pNear = h.makePanel('p1', 'entry:e1', { top: 150, bottom: 250, height: 100 });
  const pFar = h.makePanel('p2', 'entry:e2', { top: 150, bottom: 250, height: 100 });
  const pFarMax = h.makePanel('p3', 'entry:e3', { top: 150, bottom: 250, height: 100 });
  const pUntouched = h.makePanel('p4', 'entry:e4', { top: 150, bottom: 250, height: 100 });
  const sNear = h.addSection('near', [pNear]);
  const sFar = h.addSection('far', [pFar]);
  h.addSection('farMax', [pFarMax], { attrs: { 'data-has-panel-max': '' } });
  const sUntouched = h.addSection('untouched', [pUntouched]);

  const set = h.ctx.boardJsonCaptureVisiblePanels(new Set(['near', 'far', 'farMax']), false);
  assert.equal(set.has(pNear), true);
  assert.equal(set.has(pFar), false);
  assert.equal(set.has(pFarMax), true, 'data-has-panel-max bypasses Tier 1');
  assert.equal(sFar._queryAllCalls, 0, 'far section skipped before querySelectorAll');
  assert.equal(pFar._rectCalls, 0, 'far panel skipped before getBoundingClientRect');
  assert.equal(sUntouched._queryAllCalls, 0, 'topics outside changes are never scanned');
  assert.equal(pUntouched._rectCalls, 0);
  assert.deepEqual(nearCalls, [['near', undefined], ['far', undefined]]);

  // Overview holding keeps only the preview section.
  h.win.WsOverview = { holding: () => true, previewNode: () => sNear };
  const ovSet = h.ctx.boardJsonCaptureVisiblePanels(new Set(['near', 'farMax']), false);
  assert.equal(ovSet.has(pNear), true);
  assert.equal(ovSet.has(pFarMax), false);
});

test('boardJsonCaptureVisiblePanels uses :scope > .gal-pbody band for docked sections', () => {
  const h = createHarness({
    band: box => box.classList.contains('gal-pbody')
      ? { top: 50, bot: 150, left: 0, right: 400 }
      : { top: 0, bot: 800, left: 0, right: 800 },
  });
  const pIn = h.makePanel('p1', 'entry:e1', { top: 149, bottom: 220, height: 71 });
  const pOut = h.makePanel('p2', 'entry:e2', { top: 150, bottom: 220, height: 70 });
  const pbody = makeEl('div', { cls: ['gal-pbody'] });
  h.addSection('dock', [pIn, pOut], { docked: true, pbody });

  const set = h.ctx.boardJsonCaptureVisiblePanels(new Set(['dock']), false);
  assert.equal(set.has(pIn), true);
  assert.equal(set.has(pOut), false);
  assert.equal(h.bandCalls.length, 1);
  assert.equal(h.bandCalls[0].box, pbody);
});

test('boardJsonPrepare exposes boardJsonVisiblePanels only during patch() and clears on apply, throw, and dispose', () => {
  const h = createHarness();
  const pVis = h.makePanel('p1', 'entry:e1', { top: 120, bottom: 260, height: 140 });
  const pOff = h.makePanel('p2', 'entry:e2', { top: 700, bottom: 800, height: 100 });
  h.addSection('t1', [pVis, pOff]);

  const seenDuringPatch = [];
  h.ctx.boardJsonCtrl.patchTopic = () => {
    seenDuringPatch.push([
      h.getOpts().keepHistoricalOpen(pVis),
      h.getOpts().keepHistoricalOpen(pOff),
    ]);
    return { status: 'patched', mutations: 0, inserted: [] };
  };

  h.ctx.boardJsonDirty.add('t1');
  const inp = h.makeInput(['t1'], 'r2');
  const apply = h.ctx.boardJsonPrepare('r2', inp);
  assert.equal(h.ctx.boardJsonVisiblePanels, null, 'not leaked before apply() runs');
  assert.equal(apply(), true);
  assert.deepEqual(seenDuringPatch, [[true, false]]);
  assert.equal(h.ctx.boardJsonVisiblePanels, null, 'cleared after apply()');

  // Cleared when apply.dispose() is called without apply().
  h.ctx.boardJsonDirty.add('t1');
  const apply2 = h.ctx.boardJsonPrepare('r3', h.makeInput(['t1'], 'r3'));
  apply2.dispose();
  assert.equal(h.ctx.boardJsonVisiblePanels, null, 'cleared after dispose()');

  // Cleared when patch() throws.
  h.ctx.boardJsonDirty.add('t1');
  h.ctx.boardJsonCtrl.patchTopic = () => {
    assert.equal(h.getOpts().keepHistoricalOpen(pVis), true);
    throw new Error('boom');
  };
  const apply3 = h.ctx.boardJsonPrepare('r4', h.makeInput(['t1'], 'r4'));
  assert.throws(() => apply3(), /boom/);
  assert.equal(h.ctx.boardJsonVisiblePanels, null, 'cleared on patch() error');
});

test('keepHistoricalOpen fails closed on viewport outside boardJsonPrepare while honoring explicit reader opens', () => {
  const h = createHarness();
  const pDefault = h.makePanel('p1', 'entry:e1', { top: 200, bottom: 300, height: 100 });
  const pOpenState = h.makePanel('p2', 'entry:e2', { top: 900, bottom: 1000, height: 100 });
  const pDisclosure = h.makePanel('p3', 'entry:e3', { top: 900, bottom: 1000, height: 100 });
  h.openState['k:panel:p2'] = true;
  h.disclosureMap.set('panel:p3', true);

  assert.equal(h.ctx.boardJsonVisiblePanels, null);
  assert.equal(h.getOpts().keepHistoricalOpen(pDefault), false, 'viewport check fails closed when capture is null');
  assert.equal(pDefault._rectCalls, 0, 'zero getBoundingClientRect calls outside boardJsonPrepare');
  assert.equal(h.getOpts().keepHistoricalOpen(pOpenState), true, 'openState reader open honored');
  assert.equal(h.getOpts().keepHistoricalOpen(pDisclosure), true, 'disclosure.get reader open honored');
  assert.equal(pOpenState._rectCalls, 0);
  assert.equal(pDisclosure._rectCalls, 0);
});

test('onHistoricalOpen records openState + disclosure and conditionally loads only [data-lazy] bodies', async () => {
  const h = createHarness();
  const nonLazyBody = makeEl('div', { cls: ['entry-body'] });
  const nonLazyHist = h.makePanel('', 'entry:e1:history', { top: 0, bottom: 100, height: 100 });
  nonLazyHist.appendChild(nonLazyBody);

  h.getOpts().onHistoricalOpen(nonLazyHist, null);
  assert.equal(h.openState['k:entry:e1:history'], true);
  assert.deepEqual(h.disclosureCalls.set, [['entry:e1:history', true]]);
  assert.equal(h.loadEntryCalls.length, 0, 'non-lazy body must not trigger loadEntry');
  assert.equal(h.hydrateCalls.length, 0, 'non-lazy body must not trigger boardJsonHydrate');

  const lazyBody = makeEl('div', { cls: ['entry-body'], attrs: { 'data-lazy': '' } });
  const lazyHist = h.makePanel('', 'entry:e2:history', { top: 0, bottom: 100, height: 100 });
  lazyHist.appendChild(lazyBody);

  h.getOpts().onHistoricalOpen(lazyHist, null);
  assert.equal(h.openState['k:entry:e2:history'], true);
  assert.deepEqual(h.disclosureCalls.set, [
    ['entry:e1:history', true],
    ['entry:e2:history', true],
  ]);
  assert.deepEqual(h.loadEntryCalls, [lazyBody], 'lazy body invokes window.wbHistory.loadEntry');
  assert.equal(h.hydrateCalls.length, 0);

  // Fallback to boardJsonHydrate (deferred off the patch loop) when window.wbHistory.loadEntry is absent.
  delete h.win.wbHistory.loadEntry;
  h.getOpts().onHistoricalOpen(lazyHist, null);
  assert.equal(h.hydrateCalls.length, 0, 'fallback defers off the synchronous patch loop');
  await Promise.resolve();
  assert.equal(h.hydrateCalls.length, 1, 'fallback calls boardJsonHydrate when loadEntry is absent');
});

test('F1: docked topics under freeCanvas with isNear===false and Quick Look previews outside #r-board are captured', () => {
  const nearCalls = [];
  const stage = makeEl('div', { cls: ['overview-preview-stage'] });
  const pbody = makeEl('div', { cls: ['gal-pbody'] });
  const h = createHarness({
    band: box => {
      if (box === pbody) return { top: 40, bot: 160, left: 0, right: 400 };
      if (box === stage) return { top: 20, bot: 220, left: 0, right: 600 };
      return { top: 0, bot: 800, left: 0, right: 800 };
    },
    ctx: {
      BoardViewport: {
        free: () => true,
        isNear: sec => {
          nearCalls.push(sec.getAttribute('data-topic'));
          return false;
        },
      },
    },
  });

  // (a) Docked card under freeCanvas=true where BoardViewport.isNear(docked) === false.
  const pDockVis = h.makePanel('p1', 'entry:e1', { top: 100, bottom: 180, height: 80 });
  const pDockOff = h.makePanel('p2', 'entry:e2', { top: 170, bottom: 240, height: 70 });
  h.addSection('docked-free', [pDockVis, pDockOff], { docked: true, pbody });

  const dockSet = h.ctx.boardJsonCaptureVisiblePanels(new Set(['docked-free']), false);
  assert.ok(dockSet instanceof WeakSet, 'docked topic captured even when freeCanvas=true and isNear=false');
  assert.equal(dockSet.has(pDockVis), true, 'visible panel in docked card captured');
  assert.equal(dockSet.has(pDockOff), false, 'offscreen panel in docked card rejected');
  assert.deepEqual(nearCalls, [], 'BoardViewport.isNear is not applied to sections outside #r-board');
  assert.equal(h.bandCalls[0].box, pbody, 'docked section resolves :scope > .gal-pbody');

  // (b) Quick Look preview mounted inside .overview-preview-stage outside #r-board (freeCanvas=true + ovHolding=true).
  const pPrevVis = h.makePanel('p3', 'entry:e3', { top: 120, bottom: 200, height: 80 });
  const pPrevOff = h.makePanel('p4', 'entry:e4', { top: 230, bottom: 320, height: 90 });
  const sPrev = h.addSection('preview-ql', [pPrevVis, pPrevOff], { parent: stage, attrs: { 'data-overview-live': '' } });
  h.win.WsOverview = { holding: () => true, previewNode: () => sPrev };
  h.bandCalls.length = 0;

  const prevSet = h.ctx.boardJsonCaptureVisiblePanels(new Set(['preview-ql']), false);
  assert.ok(prevSet instanceof WeakSet, 'Quick Look preview captured outside #r-board');
  assert.equal(prevSet.has(pPrevVis), true, 'visible non-maximized panel in Quick Look preview captured');
  assert.equal(prevSet.has(pPrevOff), false, 'offscreen panel in Quick Look preview rejected');
  assert.deepEqual(nearCalls, [], 'BoardViewport.isNear skipped for Quick Look preview outside #r-board');
  assert.equal(h.bandCalls.length, 1);
  assert.equal(h.bandCalls[0].box, stage, 'Quick Look preview resolves .overview-preview-stage band');

  // Also works when freeCanvas=false and ovHolding=false via data-overview-live attribute.
  h.ctx.BoardViewport.free = () => false;
  h.win.WsOverview = { holding: () => false, previewNode: () => null };
  h.bandCalls.length = 0;
  const prevSetNonFree = h.ctx.boardJsonCaptureVisiblePanels(new Set(['preview-ql']), false);
  assert.equal(prevSetNonFree.has(pPrevVis), true);
  assert.equal(prevSetNonFree.has(pPrevOff), false);
  assert.equal(h.bandCalls[0].box, stage);
});

test('F2 & M7: boardJsonPrepare skips panel geometry on non-transfer SSE updates, ignores historical panels, and runs at most one scheduler flush', () => {
  const beginUpdatePhases = [];
  const presPhases = [];
  const h = createHarness({
    ctx: {
      boardPresentation: () => {
        presPhases.push(h.win.wsLayoutScheduler.phase());
        return { visible: new Map(), watch: new Map(), paged: new Set(), missing: new Set(), folds: new Set(), saved: new Map(), reorder: false };
      },
      BoardScroll: {
        generation: () => 1,
        beginUpdate: reason => {
          const st = h.win.wsLayoutScheduler.phase();
          let captured = false;
          const cap = () => { captured = true; beginUpdatePhases.push(h.win.wsLayoutScheduler.phase()); };
          if (!st && (reason === 'board' || reason === 'keep')) {
            h.ctx.boardFlushCapture(h.ctx.wsReadPhase(cap), () => captured);
          } else if (st !== 'write') {
            cap();
          }
          return { gen: 1 };
        },
        commitUpdate() {},
      },
    },
  });

  const pCurr = h.makePanel('p1', 'entry:e1', { top: 150, bottom: 250, height: 100 });
  const pHist = h.makePanel('', 'entry:e0:history', { top: 150, bottom: 250, height: 100 });
  const sec = h.addSection('t1', [pCurr, pHist]);

  // Direct capture narrows DOM query to div.entry-panel[id][data-open], ignoring open historical panels.
  const direct = h.ctx.boardJsonCaptureVisiblePanels(new Set(['t1']), false);
  assert.equal(direct.has(pCurr), true, 'current panel with id captured');
  assert.equal(direct.has(pHist), false, 'historical panel without id ignored');
  assert.equal(pHist._rectCalls, 0, 'historical panel never measured');

  // Seed previous rendered projection with current panel p1 -> e1.
  const prevEntries = {
    e0: { node: 'e0', kind: 'panel', panel: 'p1', historical: true },
    e1: { node: 'e1', kind: 'panel', panel: 'p1' },
    p1: { node: 'e1', kind: 'panel', panel: 'p1', parent: 'e1' },
  };
  h.ctx.boardRendered = {
    boardJson: true,
    order: ['t1'],
    hashes: { t1: 'r1' },
    projections: { t1: { th: 'r1', nodes: {}, entries_order: ['e0', 'e1'], entries: prevEntries, items_order: [] } },
    shellHTML: '',
  };
  h.ctx.boardLatest = { hash: 'r1', html: h.ctx.boardRendered };
  h.ctx.boardJsonModule.boardUpdateFacts = () => ({ layout: true, arrivals: [] });

  // 1) Routine live SSE update (new log entry e2, panel p1 still at e1): zero panel geometry reads, <= 1 flush.
  pCurr.resetCounts();
  pHist.resetCounts();
  sec.resetCounts();
  h.resetFlushCalls();
  beginUpdatePhases.length = 0;
  h.ctx.boardJsonDirty.add('t1');
  const routineInput = h.makeInput(['t1'], 'r2', {
    projections: {
      t1: {
        entries_order: ['e0', 'e1', 'e2'],
        entries: Object.assign({}, prevEntries, { e2: { node: 'e2', kind: 'log' } }),
      },
    },
  });
  const applyRoutine = h.ctx.boardJsonPrepare('r2', routineInput);
  assert.equal(pCurr._rectCalls, 0, 'routine non-transfer SSE does zero panel getBoundingClientRect reads');
  assert.equal(pHist._rectCalls, 0, 'routine non-transfer SSE does zero historical panel reads');
  assert.equal(sec._queryAllCalls, 0, 'routine non-transfer SSE does zero section panel queries');
  assert.equal(h.getFlushCalls(), 1, 'routine SSE triggers at most one scheduler flush (from BoardScroll.beginUpdate)');
  assert.deepEqual(beginUpdatePhases, ['read']);
  applyRoutine.dispose();

  // 2) Live same-panel transfer (p1 moves e1 -> e3) with needView=false and layout=true:
  //    captures pCurr AND runs BoardScroll.beginUpdate in ONE single scheduler flush!
  pCurr.resetCounts();
  pHist.resetCounts();
  h.resetFlushCalls();
  beginUpdatePhases.length = 0;
  h.ctx.boardJsonDirty.add('t1');
  const transferInput = h.makeInput(['t1'], 'r3', {
    projections: {
      t1: {
        entries_order: ['e0', 'e1', 'e3'],
        entries: {
          e0: { node: 'e0', kind: 'panel', panel: 'p1', historical: true },
          e1: { node: 'e1', kind: 'panel', panel: 'p1', historical: true },
          e3: { node: 'e3', kind: 'panel', panel: 'p1' },
          p1: { node: 'e3', kind: 'panel', panel: 'p1', parent: 'e3' },
        },
      },
    },
  });
  let seenTransferKeep = null;
  h.ctx.boardJsonCtrl.patchTopic = () => {
    seenTransferKeep = h.getOpts().keepHistoricalOpen(pCurr);
    return { status: 'patched', mutations: 0, inserted: [] };
  };
  const applyTransfer = h.ctx.boardJsonPrepare('r3', transferInput);
  assert.equal(h.getFlushCalls(), 1, 'needView=false panel transfer + BoardScroll.beginUpdate uses ONE flush');
  assert.equal(pCurr._rectCalls, 1, 'current panel measured once on panel transfer');
  assert.equal(pHist._rectCalls, 0, 'historical panel still skipped on panel transfer');
  assert.deepEqual(beginUpdatePhases, ['read'], 'BoardScroll.beginUpdate captured inline inside the same read phase');
  assert.equal(applyTransfer(), true);
  assert.equal(seenTransferKeep, true, 'transferred current panel kept open via captured WeakSet');

  // 3) Combined single-flush needView=true path (closing topic + panel transfer + layout=true):
  //    merges boardPresentation(), boardJsonCaptureVisiblePanels(), and BoardScroll.beginUpdate() into ONE flush (M7).
  h.ctx.boardRendered = {
    boardJson: true,
    order: ['t1'],
    hashes: { t1: 'r1' },
    projections: { t1: { th: 'r1', closed: false, nodes: {}, entries_order: ['e0', 'e1'], entries: prevEntries, items_order: [] } },
    shellHTML: '',
  };
  h.ctx.boardLatest = { hash: 'r1', html: h.ctx.boardRendered };
  pCurr.resetCounts();
  h.resetFlushCalls();
  beginUpdatePhases.length = 0;
  presPhases.length = 0;
  h.ctx.boardJsonDirty.add('t1');
  const closingTransferInput = h.makeInput(['t1'], 'r4', {
    projections: {
      t1: {
        closed: true,
        entries_order: ['e0', 'e1', 'e4'],
        entries: {
          e0: { node: 'e0', kind: 'panel', panel: 'p1', historical: true },
          e1: { node: 'e1', kind: 'panel', panel: 'p1', historical: true },
          e4: { node: 'e4', kind: 'panel', panel: 'p1' },
          p1: { node: 'e4', kind: 'panel', panel: 'p1', parent: 'e4' },
        },
      },
    },
  });
  let seenClosingKeep = null;
  h.ctx.boardJsonCtrl.patchTopic = () => {
    seenClosingKeep = h.getOpts().keepHistoricalOpen(pCurr);
    return { status: 'patched', mutations: 0, inserted: [] };
  };
  const applyClosing = h.ctx.boardJsonPrepare('r4', closingTransferInput);
  assert.equal(h.getFlushCalls(), 1, 'needView=true + panel transfer + BoardScroll.beginUpdate uses ONE flush');
  assert.deepEqual(presPhases, ['read'], 'boardPresentation ran inside the shared read phase');
  assert.deepEqual(beginUpdatePhases, ['read'], 'BoardScroll.beginUpdate ran inside the shared read phase');
  assert.equal(pCurr._rectCalls, 1);
  assert.equal(applyClosing(), true);
  assert.equal(seenClosingKeep, true);

  // 4) boardJsonRetryPending still captures even when entries match previous.
  h.ctx.boardRendered = {
    boardJson: true,
    order: ['t1'],
    hashes: { t1: 'r1' },
    projections: { t1: { th: 'r1', nodes: {}, entries_order: ['e0', 'e1'], entries: prevEntries, items_order: [] } },
    shellHTML: '',
  };
  h.ctx.boardLatest = { hash: 'r1', html: h.ctx.boardRendered };
  pCurr.resetCounts();
  h.resetFlushCalls();
  h.ctx.boardJsonRetryPending = true;
  h.ctx.boardJsonDirty.add('t1');
  const retryInput = h.makeInput(['t1'], 'r5', {
    projections: { t1: { entries_order: ['e0', 'e1'], entries: prevEntries } },
  });
  const applyRetry = h.ctx.boardJsonPrepare('r5', retryInput);
  assert.equal(pCurr._rectCalls, 1, 'boardJsonRetryPending forces panel visibility capture');
  assert.equal(h.getFlushCalls(), 1);
  applyRetry.dispose();
  h.ctx.boardJsonRetryPending = false;
});
