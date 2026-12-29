const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { performance } = require('node:perf_hooks');
const { readAssetSource } = require('./asset-source.cjs');

const convSrc = readAssetSource('wsdashboard', 'dashboard-wbupdate-state.js') + readAssetSource('wsdashboard', 'dashboard-wbupdate-cards.js');
const boardSrc = [
  'dashboard-board.js',
  'dashboard-board-mount.js',
  'dashboard-board-export.js',
  'dashboard-board-staging.js', 'dashboard-board-sheetkeep.js',
].map(f => readAssetSource('wsdashboard', f)).join('');
const dashSrc = readAssetSource('wsdashboard', 'dashboard.js');
const deliverySrc = readAssetSource('wsdashboard', 'dashboard-composer-delivery.js');
const auditSrc = readAssetSource('wsdashboard', 'dashboard-audit.js');
const anchorSrc = [
  'dashboard-board-virtual.js',
  'dashboard-board-free-canvas.js',
  'dashboard-board-scroll.js',
  'dashboard-board-anchor.js',
].map(f => readAssetSource('wsdashboard', f)).join('');
const streamSrc = readAssetSource('wswhiteboard', 'stream-view.js');

function extractFn(source, name) {
  const esc = name.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  const m = source.match(new RegExp('(?:^|\\n)( +)function ' + esc + '\\('));
  assert.ok(m, 'missing function ' + name);
  const indent = m[1];
  const tail = source.slice(m.index + (m[0].startsWith('\n') ? 1 : 0));
  const oneLine = tail.match(new RegExp('^' + indent + 'function ' + esc + '\\([^\\n]*\\{[^\\n]*\\}(?=\\r?\\n|$)'));
  if (oneLine) return '\n' + oneLine[0] + '\n';
  const endM = tail.match(new RegExp('\\n' + indent + '\\}(?=\\r?\\n|$)'));
  assert.ok(endM, 'unterminated function ' + name);
  return '\n' + tail.slice(0, endM.index + indent.length + 2) + '\n';
}

function makeDom() {
  function parseSingle(part) {
    part = part.trim();
    const notAttr = [];
    part = part.replace(/:not\(\[([^\]]+)\]\)/g, (_, a) => {
      notAttr.push(a);
      return '';
    });
    let id = null;
    part = part.replace(/#([a-zA-Z0-9_-]+)/g, (_, v) => {
      id = v;
      return '';
    });
    const tagM = part.match(/^[a-zA-Z0-9_-]+/);
    const tag = tagM ? tagM[0].toUpperCase() : null;
    if (tagM) part = part.slice(tagM[0].length);
    const attrs = [];
    const attrRe = /\[([a-zA-Z0-9_-]+)(?:="([^"]*)")?\]/g;
    let am;
    while ((am = attrRe.exec(part))) {
      attrs.push([am[1], am[2]]);
    }
    part = part.replace(/\[[^\]]+\]/g, '');
    const classes = [];
    const clsRe = /\.([a-zA-Z0-9_-]+)/g;
    let cm;
    while ((cm = clsRe.exec(part))) classes.push(cm[1]);
    return { tag, id, attrs, classes, notAttr };
  }

  function matchSingle(el, s) {
    if (!el || el.nodeType !== 1) return false;
    if (s.tag && el.tagName !== s.tag) return false;
    if (s.id && el.getAttribute('id') !== s.id) return false;
    for (const c of s.classes) if (!el.classList.contains(c)) return false;
    for (const a of s.notAttr) if (el.hasAttribute(a)) return false;
    for (const [k, v] of s.attrs) {
      if (!el.hasAttribute(k)) return false;
      if (v !== undefined && el.getAttribute(k) !== v) return false;
    }
    return true;
  }

  function matchCompound(el, compound) {
    const parts = compound.trim().split(/\s+/).filter(Boolean).map(parseSingle);
    if (!parts.length || !matchSingle(el, parts[parts.length - 1])) return false;
    let cur = el.parentNode;
    for (let i = parts.length - 2; i >= 0; i--) {
      let ok = false;
      while (cur) {
        if (matchSingle(cur, parts[i])) {
          ok = true;
          cur = cur.parentNode;
          break;
        }
        cur = cur.parentNode;
      }
      if (!ok) return false;
    }
    return true;
  }

  function matches(el, sel) {
    return String(sel).split(',').some(s => matchCompound(el, s));
  }

  function makeEl(tag, opts = {}) {
    const attrs = Object.assign({}, opts.attrs || {});
    const classes = new Set(String(opts.className || '').split(/\s+/).filter(Boolean));
    let rectCalls = 0;
    let offsetCalls = 0;
    const node = {
      nodeType: 1,
      tagName: String(tag || 'DIV').toUpperCase(),
      attrs,
      children: [],
      childNodes: [],
      parentNode: null,
      textContent: opts.text || '',
      value: opts.value || '',
      checked: !!opts.checked,
      hidden: !!opts.hidden,
      style: {},
      queryCalls: 0,
      queryAllCalls: 0,
      matchCalls: 0,
      get id() { return attrs.id || ''; },
      set id(v) { attrs.id = String(v); },
      get className() { return Array.from(classes).join(' '); },
      set className(v) {
        classes.clear();
        for (const c of String(v || '').split(/\s+/).filter(Boolean)) classes.add(c);
      },
      classList: {
        contains: c => classes.has(c),
        add: (...cs) => cs.forEach(c => classes.add(c)),
        remove: (...cs) => cs.forEach(c => classes.delete(c)),
        toggle: (c, force) => {
          const on = force === undefined ? !classes.has(c) : !!force;
          if (on) classes.add(c);
          else classes.delete(c);
          return on;
        },
      },
      getAttribute: k => (Object.prototype.hasOwnProperty.call(attrs, k) ? attrs[k] : null),
      setAttribute: (k, v) => { attrs[k] = String(v); },
      removeAttribute: k => { delete attrs[k]; },
      hasAttribute: k => Object.prototype.hasOwnProperty.call(attrs, k),
      get attributes() {
        return Object.keys(attrs).map(name => ({ name, value: attrs[name] }));
      },
      appendChild(c) {
        if (c.parentNode) c.parentNode.removeChild(c);
        c.parentNode = node;
        node.children.push(c);
        node.childNodes = node.children;
        return c;
      },
      insertBefore(c, ref) {
        if (c.parentNode) c.parentNode.removeChild(c);
        c.parentNode = node;
        const i = ref ? node.children.indexOf(ref) : -1;
        if (i < 0) node.children.push(c);
        else node.children.splice(i, 0, c);
        node.childNodes = node.children;
        return c;
      },
      removeChild(c) {
        const i = node.children.indexOf(c);
        if (i >= 0) {
          node.children.splice(i, 1);
          node.childNodes = node.children;
          c.parentNode = null;
        }
        return c;
      },
      matches(sel) {
        node.matchCalls++;
        return matches(node, sel);
      },
      closest(sel) {
        for (let cur = node; cur; cur = cur.parentNode) {
          if (matches(cur, sel)) return cur;
        }
        return null;
      },
      contains(n) {
        for (let cur = n; cur; cur = cur.parentNode) if (cur === node) return true;
        return false;
      },
      querySelector(sel) {
        node.queryCalls++;
        return walkFind(node, sel);
      },
      querySelectorAll(sel) {
        node.queryAllCalls++;
        const out = [];
        walkAll(node, sel, out);
        return out;
      },
      getClientRects() {
        rectCalls++;
        return [{ width: 100, height: 100 }];
      },
      getBoundingClientRect() {
        rectCalls++;
        return { top: 0, left: 0, width: 100, height: node._height || 100, bottom: node._height || 100 };
      },
      get offsetHeight() {
        offsetCalls++;
        return node._height || 100;
      },
      _height: opts.height || 0,
      get _rectCalls() { return rectCalls; },
      get _offsetCalls() { return offsetCalls; },
      resetCounters() {
        rectCalls = 0;
        offsetCalls = 0;
        node.queryCalls = 0;
        node.queryAllCalls = 0;
        node.matchCalls = 0;
      },
    };
    Object.defineProperty(node, 'firstChild', { get() { return node.children[0] || null; } });
    Object.defineProperty(node, 'firstElementChild', { get() { return node.children[0] || null; } });
    Object.defineProperty(node, 'isConnected', { get() { return !!node._connected; } });
    for (const c of opts.children || []) node.appendChild(c);
    return node;
  }

  function walkFind(root, sel) {
    for (const c of root.children) {
      if (matches(c, sel)) return c;
      const hit = walkFind(c, sel);
      if (hit) return hit;
    }
    return null;
  }

  function walkAll(root, sel, out) {
    for (const c of root.children) {
      if (matches(c, sel)) out.push(c);
      walkAll(c, sel, out);
    }
  }

  return { makeEl };
}

function makeTimerHarness() {
  let rafId = 0, timerId = 0;
  const rafs = new Map(), timers = new Map();
  return {
    requestAnimationFrame(fn) {
      const id = ++rafId;
      rafs.set(id, fn);
      return id;
    },
    cancelAnimationFrame(id) {
      rafs.delete(id);
    },
    setTimeout(fn, ms) {
      const id = ++timerId;
      timers.set(id, { fn, ms });
      return id;
    },
    clearTimeout(id) {
      timers.delete(id);
    },
    get rafCount() { return rafs.size; },
    get timerCount() { return timers.size; },
    flushRaf() {
      const entries = [...rafs.entries()];
      rafs.clear();
      for (const [, fn] of entries) fn(16);
    },
    flushTimers() {
      const entries = [...timers.entries()];
      timers.clear();
      for (const [, t] of entries) t.fn();
    },
  };
}

test('P0-1: wbUpdateQueryBoard uses O(1) live + per-topic virtualStore index and invalidates on virtual updates', () => {
  const { makeEl } = makeDom();
  const board = makeEl('div', { attrs: { id: 'r-board' } });
  const entries = makeEl('div', { attrs: { id: 'r-entries' } });
  const virtualStore = new Map();

  let forEachCalls = 0;
  const rawForEach = virtualStore.forEach.bind(virtualStore);
  virtualStore.forEach = function (cb) {
    forEachCalls++;
    return rawForEach(cb);
  };

  function makeCard(cls, attrs, titleText) {
    return makeEl('div', {
      className: cls,
      attrs,
      children: [makeEl('div', { className: 'head', children: [makeEl('div', { className: 'title', text: titleText })] })],
    });
  }

  // Populate 60 virtualized topics: mix of children arrays and stashed elements,
  // covering open cards (.card.policy, .arow, .ckrow), ask history, and settled rows.
  for (let t = 1; t <= 60; t++) {
    const idStr = String(t);
    const padStr = t < 10 ? '0' + idStr : idStr;
    if (t <= 20) {
      const openCard = makeCard('card policy', { 'data-id': padStr, 'data-class': 'policy' }, 'Policy ' + idStr);
      const askHist = makeEl('div', {
        className: 'wb-hitem original-question policy',
        attrs: { 'data-item': idStr, 'data-state': 'ask' },
      });
      virtualStore.set('topic-' + t, { children: [openCard, askHist], stashed: null });
    } else if (t <= 40) {
      const stashed = makeEl('section', {
        className: 'topic',
        attrs: { 'data-topic': 'topic-' + t },
        children: [
          makeEl('div', {
            className: 'wb-hitem answered',
            attrs: { 'data-item': idStr, 'data-state': 'settled', 'data-class': 'technical' },
            children: [
              makeEl('div', { className: 'wb-hmain', children: [makeEl('b', { text: 'Settled ' + idStr })] }),
              makeEl('div', { className: 'wb-hstatus', text: 'Done' }),
            ],
          }),
        ],
      });
      // Include stale open card in children that must be ignored while rec.stashed is set.
      const staleOpen = makeCard('arow', { 'data-id': padStr }, 'Stale ' + idStr);
      virtualStore.set('topic-' + t, { children: [staleOpen], stashed });
    } else {
      const ck = makeCard('ckrow', { 'data-item': idStr, 'data-id': padStr, 'data-assumed': '1' }, 'Assumed ' + idStr);
      virtualStore.set('topic-' + t, { children: [ck], stashed: null });
    }
  }

  // Live DOM item 15 overrides virtual topic-15 settled/open state.
  board.appendChild(makeCard('arow sent-held', { 'data-id': '15' }, 'Live Overriding 15'));

  // Build 120 chips in #r-entries (2 copies per ID).
  const grp = makeEl('div', { className: 'wbupdate-items' });
  for (let rep = 0; rep < 2; rep++) {
    for (let t = 1; t <= 60; t++) {
      grp.appendChild(makeEl('span', {
        className: 'wbupdate-item-id',
        attrs: { 'data-wb-item-id': String(t) },
        text: '(' + t + ')',
      }));
    }
  }
  entries.appendChild(grp);

  const src = [
    'wbUpdateNormID', 'wbUpdateItemID', 'wbUpdateFlattenMemo', 'wbUpdateIsHeld',
    'wbUpdateClassFromEl', 'wbUpdateTitleFromEl', 'wbUpdateSettledSummary',
    'wbUpdateQueryBoard', 'wbUpdateOnBoard', 'wbUpdateStagedChip', 'wbUpdateReadOpenPickMemo', 'readBoardQuestionState', 'hydrateWbUpdateChip',
    'wbUpdateHeld', 'wbUpdateGroupHeld', 'hydrateWbUpdateGroup', 'hydrateWbUpdateItems', 'syncWbUpdateItems',
    'wbUpdateInvalidateVirtual', 'wbUpdateBeginBatch', 'wbUpdateEndBatch',
  ].map(n => extractFn(convSrc, n)).join('\n');

  const ctx = vm.createContext({
    Map, WeakMap, Set, Object, Array, String, RegExp, Math, Promise,
    WB_QCAP_CLASSES: {
      policy: 'js.wbupdate.cls.policy',
      technical: 'js.wbupdate.cls.technical',
      announced: 'js.wbupdate.cls.announced',
      check: 'js.wbupdate.cls.check',
    },
    wsT: (k, a) => (a === undefined ? k : k + ':' + a),
    doc: {
      createElement: t => makeEl(t),
      querySelectorAll: s => entries.querySelectorAll(s),
    },
    region: name => (name === 'board' ? board : null),
    entriesBox: () => entries,
    q: (s, r) => (r || entries).querySelectorAll(s),
    virtualStore,
    window: { wbPill: { isHeld: () => false } },
  });
  vm.runInContext(src, ctx);

  board.resetCounters();
  forEachCalls = 0;

  const t0 = performance.now();
  ctx.syncWbUpdateItems();
  const elapsed = performance.now() - t0;

  assert.ok(elapsed < 200, '120 chips over 60 virtualized topics must hydrate fast, got ' + elapsed + 'ms');
  assert.equal(forEachCalls, 1, 'single pass must scan virtualStore once, not per chip');
  assert.equal(board.queryCalls, 0, 'indexed pass must not run per-chip board.querySelector');
  assert.equal(board.queryAllCalls, 1, 'indexed pass must scan live board in a single querySelectorAll');

  // Verify semantic correctness across live override, stashed override, children, and assumed ckrow.
  const state15 = ctx.readBoardQuestionState('15');
  assert.equal(state15.state, 'sent');
  assert.equal(state15.title, 'Live Overriding 15');

  const state5 = ctx.readBoardQuestionState('05');
  assert.equal(state5.state, 'open');
  assert.equal(state5.title, 'Policy 5');

  const state25 = ctx.readBoardQuestionState('25');
  assert.equal(state25.state, 'settled', 'stashed tree must win over stale rec.children');
  assert.equal(state25.title, 'Settled 25');

  const state45 = ctx.readBoardQuestionState('45');
  assert.equal(state45.state, 'settled', 'ckrow with data-assumed must resolve as settled, never open');

  // Repeat sync with unchanged virtualStore must do ZERO virtualStore.forEach scans.
  forEachCalls = 0;
  ctx.syncWbUpdateItems();
  assert.equal(forEachCalls, 0, 'cached virtualStore index must avoid rescanning when virtualStore is unchanged');

  // Mutating a single virtualized topic via virtualStore.set + wbUpdateInvalidateVirtual invalidates cache.
  const topic25 = virtualStore.get('topic-25');
  topic25.stashed = makeEl('section', {
    className: 'topic',
    children: [makeCard('arow sent-sent', { 'data-id': '25' }, 'Sent 25')],
  });
  virtualStore.set('topic-25', topic25);
  ctx.wbUpdateInvalidateVirtual('topic-25');
  assert.equal(ctx.readBoardQuestionState('25').state, 'sent', 'invalidated topic must reflect updated stashed card');
  assert.ok(forEachCalls >= 1, 'virtualStore cache must rebuild once after invalidation');

  // Direct wbUpdateInvalidateVirtual without virtualStore.set (in-place DOM mutation inside stashed).
  const rec30 = virtualStore.get('topic-30');
  rec30.stashed.children[0] = makeCard('arow', { 'data-id': '30' }, 'Open 30');
  ctx.wbUpdateInvalidateVirtual('topic-30');
  assert.equal(ctx.readBoardQuestionState('30').state, 'open', 'explicit invalidation for key clears rec cache');
});

test('P0-2: wbUpdateBeginBatch/EndBatch and swap("board") coalesce syncWbUpdateItems to one pass', () => {
  const { makeEl } = makeDom();
  const entries = makeEl('div', { attrs: { id: 'r-entries' } });
  const board = makeEl('div', { attrs: { id: 'r-board' } });
  const grp = makeEl('div', { className: 'wbupdate-items' });
  grp.appendChild(makeEl('span', { className: 'wbupdate-item-id', attrs: { 'data-wb-item-id': '1' }, text: '(1)' }));
  entries.appendChild(grp);

  let boardScanCount = 0;
  const origQSA = board.querySelectorAll.bind(board);
  board.querySelectorAll = function (s) {
    boardScanCount++;
    return origQSA(s);
  };

  const convFns = [
    'wbUpdateNormID', 'wbUpdateItemID', 'wbUpdateFlattenMemo', 'wbUpdateIsHeld',
    'wbUpdateClassFromEl', 'wbUpdateTitleFromEl', 'wbUpdateSettledSummary',
    'wbUpdateQueryBoard', 'wbUpdateOnBoard', 'wbUpdateStagedChip', 'wbUpdateReadOpenPickMemo', 'readBoardQuestionState', 'hydrateWbUpdateChip',
    'wbUpdateHeld', 'wbUpdateGroupHeld', 'hydrateWbUpdateGroup', 'hydrateWbUpdateItems', 'syncWbUpdateItems',
    'wbUpdateInvalidateVirtual', 'wbUpdateBeginBatch', 'wbUpdateEndBatch',
  ].map(n => extractFn(convSrc, n)).join('\n');

  const swapFn = [extractFn(boardSrc, 'topicKey'), extractFn(dashSrc, 'boardCanonicalItem'),
    extractFn(dashSrc, 'boardChoiceResets'), extractFn(boardSrc, 'prepareSwap'), extractFn(boardSrc, 'swap')].join('\n');
  const t0 = makeEl('section', { className: 'topic' });
  const t1 = makeEl('section', { className: 'topic' });
  const timers = makeTimerHarness();

  const ctx = vm.createContext({
    Map, WeakMap, Set, Object, Array, String, RegExp, Math, Promise,
    WB_QCAP_CLASSES: { policy: 'p', technical: 't', announced: 'a', check: 'c' },
    wsT: k => k,
    live: true,
    TAB: { board: 'board', entries: 'convo', convlive: 'convo' },
    grid: { getAttribute: () => 'board' },
    ctext: null,
    mpend: null,
    convoSwapping: 0,
    deferred: null,
    boardReturnTimer: 0,
    boardRelease: false,
    boardRendered: null,
    boardLatest: null,
    boardPending: {},
    boardOverviewHeld: null,
    boardDragHeld: null,
    window: { wbPill: { isHeld: () => false }, wbHistory: null, WsCards: null, WsPanelCard: null, wbForm: null },
    doc: {
      hidden: false,
      activeElement: null,
      contains: () => true,
      createElement: t => makeEl(t),
      querySelectorAll: s => entries.querySelectorAll(s),
    },
    region: name => (name === 'board' ? board : null),
    entriesBox: () => entries,
    q: (s, r) => (r || entries).querySelectorAll(s),
    requestAnimationFrame: timers.requestAnimationFrame,
    setTimeout: timers.setTimeout,
    clearTimeout: timers.clearTimeout,
    swapDotFrame: 0,
    swapDotTimer: 0,
    swapDotPending: Object.create(null),
    queueSwapDot() {},
    pinned: () => false,
    scrollState: () => null,
    boardRead: fn => fn(),
    readAnswers: () => ({}),
    frameHeights: () => ({}),
    captureBoardHistory: () => ({}),
    anchorCards: () => [],
    boardKeep: () => null,
    boardInputFull: h => h,
    boardStageInput: h => h,
    morphBoard: () => [t0, t1],
    bandBoard() {},
    watchBoard() {},
    restoreOpen() {},
    fmtTimes() {},
    sweepOutImgs() {},
    setFrameHeights() {},
    mountFrames() {},
    writeAnswers() { ctx.syncWbUpdateItems(); },
    syncChips() { ctx.syncWbUpdateItems(); },
    applySent() { ctx.syncWbUpdateItems(); },
    indexFrames() {},
    bindCapsuleNotes() {},
    mermaid() {}, math() {},
    outboxSync() {},
    syncSpinnerPhases() {},
    restoreScroll() {},
    ConvoScroll: { captureAnchor: () => ({}), restoreAnchor() {} },
    anchorSettle() {},
    TL_REGIONS: {},
    tlHeld: {},
    tlCount() {},
    syncBadge() {},
    convMotionSync() {},
    syncChead() {},
    boardRecordPending() {},
    boardPendingBadge() {},
    boardHoldIndicators() {},
    boardReturnApply() {},
    boardApplied() {},
  });
  vm.runInContext(readAssetSource('wsdashboard', 'dashboard-stream-input.js') + '\n' + convFns + '\n' + swapFn, ctx);

  // Outside batch: synchronous calls run immediately.
  ctx.syncWbUpdateItems();
  assert.equal(boardScanCount, 1, 'direct syncWbUpdateItems outside batch must execute immediately');

  // Manual batch: nested calls accumulate and run once on outer end.
  boardScanCount = 0;
  ctx.wbUpdateBeginBatch();
  ctx.wbUpdateBeginBatch();
  ctx.syncWbUpdateItems(['1']);
  ctx.syncWbUpdateItems();
  assert.equal(boardScanCount, 0, 'calls inside batch must be suppressed');
  ctx.wbUpdateEndBatch();
  assert.equal(boardScanCount, 0, 'inner endBatch must wait for outer endBatch');
  ctx.wbUpdateEndBatch();
  assert.equal(boardScanCount, 1, 'outer endBatch must flush once');

  // Inside real swap("board"): 2 writeAnswers + syncChips + applySent + end-of-swap = 5 triggers -> 1 flush!
  boardScanCount = 0;
  ctx.swap('board', 'h2', '<div></div>', false);
  assert.equal(boardScanCount, 1, 'swap("board") must coalesce all writeAnswers/syncChips/applySent/tail syncs to 1 pass');
});

test('P0-3: outboxAcked defers boardFlushViewed onto rAF or hidden setTimeout and prevents double-flush', () => {
  const deliverySection = deliverySrc.match(/\n  \/\/ --- outbox [^]*?\n  function outboxSync\([^]*?\n  \}\n/)[0];
  const flushFn = extractFn(boardSrc, 'boardScheduleFlushViewed') + extractFn(boardSrc, 'boardFlushViewed');
  const timers = makeTimerHarness();

  function runCase({ hidden }) {
    const flushes = [];
    const { makeEl } = makeDom();
    const live = makeEl('div', { className: 'clive' });
    const ctx = vm.createContext({
      doc: { hidden, createElement: t => makeEl(t), querySelector: s => (s === '#r-convlive .clive' ? live : null) },
      q: () => [],
      ctext: { value: '', closest: () => null },
      imgs: [],
      textFiles: [],
      binFiles: [],
      imgTrash: {},
      imgSeq: 0,
      Date, Math,
      setTimeout: timers.setTimeout,
      clearTimeout: timers.clearTimeout,
      requestAnimationFrame: timers.requestAnimationFrame,
      cancelAnimationFrame: timers.cancelAnimationFrame,
      release() {},
      saveDraft: () => Promise.resolve(true),
      followConvo() {},
      lastUserEntry: () => 'u1',
      outboxUnrow() {},
      outboxBubble: () => makeEl('div'),
      outboxUnsent: () => false,
      chipList: () => [],
      topicNotes: () => [],
      wsT: x => x,
      boardOwn: {},
      boardPending: { t1: true },
      boardLatest: { hash: 'h1', html: '<div></div>' },
      boardRelease: false,
      boardReleaseFrame: 0,
      boardReleaseTimer: 0,
      pageHidden: () => hidden,
      boardPendingBadge() {},
      boardFailed: null, boardDragHeld: null,
      boardSwapIsolated: (...args) => flushes.push(args),
      draftDetached: false,
      noteWarn() {},
      window: {},
    });
    vm.runInContext(flushFn + '\n' + deliverySection, ctx);
    function msg(u) { return { body: {}, pics: [], own: [], user: u, back: { text: u }, row: makeEl('div') }; }
    return { ctx, flushes, msg };
  }

  // Visible case: defers to rAF, coalesced across multiple ACKs.
  const vis = runCase({ hidden: false });
  const m1 = vis.msg('u1'), m2 = vis.msg('u1');
  vis.ctx.outbox.push(m1, m2);
  vis.ctx.outboxAcked(m1, 'e1');
  vis.ctx.outboxAcked(m2, 'e2');
  assert.equal(vis.flushes.length, 0, 'outboxAcked must not synchronously flush board during send ACK');
  assert.equal(timers.rafCount, 1, 'multiple ACKs must coalesce into 1 rAF');
  assert.equal(timers.timerCount, 0);
  timers.flushRaf();
  assert.equal(vis.flushes.length, 1, 'rAF callback must flush once');
  assert.equal(vis.flushes[0][2], true, 'deferred flush lands still');

  // Explicit flush before scheduled rAF cancels the rAF (no double-flush).
  const cancelCase = runCase({ hidden: false });
  const mc = cancelCase.msg('u1');
  cancelCase.ctx.outbox.push(mc);
  cancelCase.ctx.outboxAcked(mc, 'e1');
  assert.equal(timers.rafCount, 1);
  cancelCase.ctx.boardFlushViewed(true);
  assert.equal(timers.rafCount, 0, 'explicit flush must cancel pending boardReleaseFrame');
  assert.equal(cancelCase.flushes.length, 1);
  timers.flushRaf();
  assert.equal(cancelCase.flushes.length, 1, 'no double flush after explicit flush');

  // Hidden case: uses setTimeout(..., 0) fallback instead of stalled rAF.
  const hid = runCase({ hidden: true });
  const mh = hid.msg('u1');
  hid.ctx.outbox.push(mh);
  hid.ctx.outboxAcked(mh, 'e1');
  assert.equal(hid.flushes.length, 0);
  assert.equal(timers.rafCount, 0, 'hidden frame must fall back to timer instead of stalled rAF');
  assert.equal(timers.timerCount, 1);
  timers.flushTimers();
  assert.equal(hid.flushes.length, 1);
});

test('P1-4: swap() runs zero synchronous getClientRects() and defers unread dot update using paneVisible', () => {
  const { makeEl } = makeDom();
  const timers = makeTimerHarness();

  const bcol = makeEl('div', { attrs: { id: 'bcol' } });
  const board = makeEl('div', { attrs: { id: 'r-board' } });
  const convo = makeEl('div', { attrs: { id: 'convo' } });
  const entries = makeEl('div', { attrs: { id: 'r-entries' } });
  const fpane = makeEl('div', { attrs: { id: 'files' } });
  const grid = makeEl('div', {});
  const bDot = makeEl('span', { className: 'tdot' });
  const cDot = makeEl('span', { className: 'tdot' });

  const allNodes = [bcol, board, convo, entries, fpane, grid, bDot, cDot];
  const byId = { bcol, 'r-board': board, convo, 'r-entries': entries, files: fpane };
  let pageZeroOff = false;

  const paneShownFn = extractFn(dashSrc, 'paneShown');
  const tabShownFn = extractFn(dashSrc, 'tabShown');
  const convoVisFn = extractFn(readAssetSource('wsdashboard', 'dashboard-convo-scroll.js'), 'convoVisible');
  const queueDotFns = boardSrc.match(/\n  var swapDotFrame[\s\S]*?\n  function queueSwapDot\([\s\S]*?\n  \}\n/)[0];
  const swapFn = extractFn(boardSrc, 'prepareSwap') + '\n' + extractFn(boardSrc, 'swap');

  const ctx = vm.createContext({
    Object, Array, String,
    $: id => byId[id] || null,
    doc: {
      hidden: false,
      activeElement: null,
      contains: () => true,
      querySelector: () => null,
    },
    region: name => (name === 'board' ? board : name === 'entries' ? entries : null),
    visible: el => {
      if (!el) return false;
      el.getClientRects();
      return true;
    },
    paneObserver: {},
    cvOff: id => id === 'convo' && pageZeroOff,
    paneVisible: { bcol: false, convo: false, files: true },
    PANE: { board: 'bcol', convo: 'convo' },
    TAB: { board: 'board', entries: 'convo' },
    convo,
    fpane,
    grid,
    live: true,
    ctext: null,
    mpend: null,
    convoSwapping: 0,
    deferred: null,
    boardReturnTimer: 0,
    boardRelease: false,
    boardRendered: null,
    boardLatest: null,
    boardPending: {},
    boardOverviewHeld: null,
    boardDragHeld: null,
    entryRendered: null,
    requestAnimationFrame: timers.requestAnimationFrame,
    setTimeout: timers.setTimeout,
    clearTimeout: timers.clearTimeout,
    pageHidden: () => false,
    tabDot: t => (t === 'board' ? bDot : null),
    ctabDot: () => cDot,
    window: {},
    pinned: () => false,
    scrollState: () => null,
    boardRead: () => null,
    readAnswers: () => ({}),
    frameHeights: () => ({}),
    captureBoardHistory: () => null,
    anchorCards: () => [],
    boardKeep: () => null,
    boardInputFull: h => h,
    boardStageInput: h => h,
    morphBoard: () => [],
    bandBoard() {},
    entryInputFull: h => h,
    mergeEntriesRegion() {},
    outboxSync() {},
    syncSpinnerPhases() {},
    restoreScroll() {},
    ConvoScroll: { captureAnchor: () => ({}), restoreAnchor() {}, shown: () => !!ctx.paneVisible.convo },
    anchorSettle() {},
    TL_REGIONS: {},
    tlHeld: {},
    tlCount() {},
    syncBadge() {},
    convMotionSync() {},
    syncChead() {},
    boardRecordPending() {},
    boardPendingBadge() {},
    boardHoldIndicators() {},
    boardReturnApply() {},
    boardApplied() {},
    indexFrames() {},
    bindCapsuleNotes() {},
    mermaid() {}, math() {},
    syncChips() {},
    applySent() {},
    queuePinConvo() {},
    TL_REGIONS: {},
    tlHeld: {},
    tlCount() {},
    syncBadge() {},
    convMotionSync() {},
    syncChead() {},
  });
  vm.runInContext([readAssetSource('wsdashboard', 'dashboard-stream-input.js'), paneShownFn, tabShownFn, convoVisFn, queueDotFns, swapFn].join('\n'), ctx);

  allNodes.forEach(n => n.resetCounters());
  ctx.swap('board', 'hb1', '<div></div>', false);
  ctx.swap('entries', 'he1', '<div></div>', false);

  const syncRects = allNodes.reduce((sum, n) => sum + n._rectCalls, 0);
  assert.equal(syncRects, 0, 'swap() must trigger zero synchronous getClientRects() calls');
  assert.equal(timers.rafCount, 1, 'multiple swaps in same frame coalesce into 1 dot check rAF');

  timers.flushRaf();
  assert.ok(bDot.classList.contains('on'), 'hidden board tab lights up tdot via cached paneVisible');
  assert.ok(cDot.classList.contains('on'), 'the main dot lights while Page 0 is out of view');
  const totalRects = allNodes.reduce((sum, n) => sum + n._rectCalls, 0);
  assert.equal(totalRects, 0, 'cached paneVisible avoids getClientRects() inside flushSwapDots too');

  // Page 0 hidden behind a user tab keeps #convo's geometry: cvOff decides.
  ctx.paneVisible.convo = true;
  ctx.paneVisible.files = false;
  assert.equal(ctx.paneShown('convo'), true);
  pageZeroOff = true;
  assert.equal(ctx.paneShown('convo'), false, 'a hidden Page 0 is not shown whatever its geometry');
  assert.equal(ctx.tabShown('convo'), false);
});

test('P1-5: dashboard-audit MutationObserver coalesces onto rAF and filters to unhydrated rows', () => {
  const { makeEl } = makeDom();
  const timers = makeTimerHarness();
  const convo = makeEl('div', { attrs: { id: 'convo' } });

  // Pre-existing hydrated row in history + new unhydrated streaming row.
  const oldRow = makeEl('div', { className: 'au-row', attrs: { 'data-call': 'c-old', 'data-au-hydrated': '1' } });
  const oldTok = makeEl('span', { className: 'au-tok', text: '' });
  oldRow.appendChild(oldTok);
  const newRow = makeEl('div', { className: 'au-row', attrs: { 'data-call': 'c-new' } });
  const newTok = makeEl('span', { className: 'au-tok', text: '' });
  newRow.appendChild(newTok);
  convo.appendChild(oldRow);
  convo.appendChild(newRow);

  const observerFn = auditSrc.match(/\n  if \(window\.MutationObserver && \$\("convo"\)\) \{[\s\S]*?\n  \}\n/)[0];
  const fns = ['auCallElements', 'auSyncSelectedMarks', 'auFormatEstLabel', 'auApplyHydration', 'auHasUnhydratedRows', 'auScheduleHydration']
    .map(n => extractFn(auditSrc, n)).join('\n');

  let observerCb = null;
  const querySelectors = [];
  const origQSA = convo.querySelectorAll.bind(convo);
  convo.querySelectorAll = s => {
    querySelectors.push(s);
    return origQSA(s);
  };

  const docObj = {
    hidden: false,
    documentElement: makeEl('html'),
    querySelectorAll: s => convo.querySelectorAll(s),
  };

  function FakeMutationObserver(cb) {
    observerCb = cb;
    return { observe() {} };
  }

  const ctx = vm.createContext({
    Object, Array, isFinite,
    MutationObserver: FakeMutationObserver,
    window: { MutationObserver: FakeMutationObserver },
    doc: docObj,
    $: id => (id === 'convo' ? convo : null),
    q: (s, r) => (r || docObj).querySelectorAll(s),
    requestAnimationFrame: timers.requestAnimationFrame,
    setTimeout: timers.setTimeout,
    auWindows: [],
    auFocusedWin: null,
    auHydrateTimer: null,
    auHydratedSessions: {
      s1: {
        events: [
          { call_id: 'c-old', kind: 'tool_call', seq: 1, in_bytes: 999 },
          { call_id: 'c-new', kind: 'tool_call', seq: 2, in_bytes: 4000 },
        ],
      },
    },
    auSessionRid: () => 's1',
    auHydrateCalls() {},
    auEstContextText: (i, o) => (i + o) + 'B',
    auEstContextTitle: () => 'ctx',
    auFmtSpan: n => String(n),
    auUpdateNavButtons() {},
  });
  vm.runInContext(fns + '\n' + observerFn, ctx);
  assert.ok(observerCb, 'MutationObserver registered on #convo');

  // Burst 20 mutations synchronously.
  for (let i = 0; i < 20; i++) {
    observerCb([{ addedNodes: [newRow] }]);
  }
  assert.equal(timers.rafCount, 1, '20 burst mutations coalesce into 1 rAF');
  assert.equal(newRow.hasAttribute('data-au-hydrated'), false, 'no synchronous hydration inside microtask');
  assert.equal(querySelectors.length, 0, 'no synchronous full #convo scan during mutation callback');

  timers.flushRaf();
  assert.equal(newRow.getAttribute('data-au-hydrated'), '1', 'coalesced rAF hydrates unhydrated row');
  assert.equal(newTok.textContent, '~4000B');
  assert.equal(oldTok.textContent, '', 'already-hydrated row was NOT rescanned/rewritten during incremental pass');
  assert.ok(
    querySelectors.some(s => s.includes('.au-row[data-call]:not([data-au-hydrated])')),
    'incremental pass uses :not([data-au-hydrated]) selector'
  );
  assert.equal(
    querySelectors.filter(s => s.includes('.au-hid[data-event-id]')).length,
    0,
    'empty auWindows skips scanning all audit rows inside auSyncSelectedMarks'
  );

  // Hidden page falls back to setTimeout(0).
  docObj.hidden = true;
  const newRow2 = makeEl('div', { className: 'au-row', attrs: { 'data-call': 'c-new2' } });
  newRow2.appendChild(makeEl('span', { className: 'au-tok', text: '' }));
  convo.appendChild(newRow2);
  observerCb([{ addedNodes: [newRow2] }]);
  assert.equal(timers.rafCount, 0);
  assert.equal(timers.timerCount, 1, 'hidden page falls back to timer for observer flush');
});

test('P1-6: hidden ?frame=1 and doc.hidden gate BoardViewport measurements, anchorVisibleCards, and stream reading()', () => {
  const { makeEl } = makeDom();

  // Part A: BoardViewport + dashboard-board-anchor.js
  const docEl = makeEl('html');
  const col = makeEl('div', { attrs: { id: 'bcol' } });
  const board = makeEl('div', { attrs: { id: 'r-board' } });
  const card = makeEl('section', { className: 'topic', attrs: { 'data-topic': 't1' }, height: 320 });
  col._connected = true; board._connected = true; card._connected = true;
  col.clientWidth = 800; col.clientHeight = 600; col.scrollTop = 0;
  col.style = { setProperty() {}, removeProperty() {}, getPropertyValue: () => '' };
  col.appendChild(board); board.appendChild(card);

  const anchorCtx = vm.createContext({
    Map, WeakMap, Set, Object, Array, Math, Date, Infinity, isNaN, parseFloat,
    location: { pathname: '/s/test/', search: '' },
    shHidden: true,
    doc: { hidden: false, elementsFromPoint: () => [], documentElement: docEl, body: makeEl('body'), createElement: t => makeEl(t) },
    $: id => (id === 'bcol' ? col : id === 'r-board' ? board : null),
    region: name => (name === 'board' ? board : null),
    topicKey: n => (n && n.getAttribute ? n.getAttribute('data-topic') : null),
    getComputedStyle: () => ({ overflowY: 'auto', paddingTop: '0px' }),
  });
  anchorCtx.window = anchorCtx;
  vm.runInContext(readAssetSource('wswhiteboard', 'layout-phase.js'), anchorCtx);
  for (const f of ['dashboard-board-virtual.js', 'dashboard-board-gesture.js', 'dashboard-board-free-canvas.js', 'dashboard-board-scroll.js', 'dashboard-board-anchor.js']) {
    vm.runInContext(readAssetSource('wsdashboard', f), anchorCtx);
  }
  anchorCtx.BoardViewport.bind(col);

  card.resetCounters();
  anchorCtx.BoardViewport.flush();
  assert.equal(card._offsetCalls, 0, 'no offsetHeight read while shHidden');
  assert.equal(card._rectCalls, 0, 'no getBoundingClientRect read while shHidden');
  assert.equal(anchorCtx.anchorVisibleCards().length, 0, 'anchorVisibleCards returns empty while shHidden');

  // Verify doc.hidden and data-animation-paused also gate cleanly, then re-enables when visible.
  anchorCtx.shHidden = false;
  anchorCtx.doc.hidden = true;
  anchorCtx.BoardViewport.flush();
  assert.equal(card._offsetCalls, 0, 'no offsetHeight read while doc.hidden');
  assert.equal(anchorCtx.anchorVisibleCards().length, 0);

  anchorCtx.doc.hidden = false;
  docEl.setAttribute('data-animation-paused', '');
  anchorCtx.BoardViewport.flush();
  assert.equal(anchorCtx.anchorVisibleCards().length, 0);

  docEl.removeAttribute('data-animation-paused');
  card.resetCounters();
  anchorCtx.BoardViewport.invalidate(41, true);
  assert.equal(anchorCtx.anchorVisibleCards().length, 1, 'visible card returned by anchorVisibleCards');

  // Part B: wswhiteboard/assets/stream-view.js reading(scroller)
  const scroller = makeEl('div', { attrs: { id: 'bcol' } });
  let efpCalls = 0, qsaCalls = 0;
  scroller.querySelectorAll = () => { qsaCalls++; return []; };

  const readSrc = extractFn(streamSrc, 'reading');
  const readDocEl = makeEl('html');
  const readDoc = {
    hidden: true,
    elementsFromPoint: () => [], documentElement: readDocEl,
    elementFromPoint() { efpCalls++; return null; },
  };
  const readCtx = vm.createContext({
    doc: readDoc,
    docScroller: () => scroller,
    viewport: () => ({ left: 0, top: 0, width: 800, height: 600 }),
  });
  vm.runInContext(readSrc, readCtx);
  assert.equal(readCtx.reading(scroller), null, 'reading returns null when doc.hidden');
  assert.equal(efpCalls, 0);
  assert.equal(qsaCalls, 0);

  readDoc.hidden = false;
  readDocEl.setAttribute('data-animation-paused', '');
  assert.equal(readCtx.reading(scroller), null, 'reading returns null when data-animation-paused is set');
});

test('board JSON negotiation falls back for a cached module missing either projection hook', async () => {
  const current = require('../../../frontend/src/board-json.ts');
  // Supply only the dynamic import result. Run the actual initialization,
  // controller creation, capability checks and query selection in the adapter.
  const src = readAssetSource('wsdashboard', 'dashboard-board-json.js').replace('import(url)', 'Promise.resolve(cached)');
  for (const missing of [null, 'historyOrderChanged', 'appliedItemsChanged', 'resetProjection']) {
    const cached = { ...current };
    if (missing === 'resetProjection') {
      cached.createBoardJson = opts => {
        const ctrl = current.createBoardJson(opts);
        delete ctrl.resetProjection;
        return ctrl;
      };
    } else if (missing) delete cached[missing];
    const ctx = vm.createContext({
      cached, root: { dataset: { boardJsonModule: 'board-json.mjs' } },
      window: {}, doc: new EventTarget(), onSessionReset() {}, wsT: key => key,
      localStorage: { getItem: () => null }, shell: false, worktree: false, mode: 'session',
      setTimeout, clearTimeout,
    });
    vm.runInContext(src, ctx);
    await ctx.boardJsonStart();
    assert.equal(ctx.boardJsonReady, true);
    assert.equal(ctx.boardJsonQuery(false), missing ? '' : '&board_json_v1=1', missing || 'current');
    if (missing) {
      assert.equal(ctx.boardJsonCtrl, null);
      assert.equal(ctx.boardJsonComposition, null);
      assert.equal(ctx.boardJsonModule, null);
    }
  }
});

test('JSON retries require outstanding work and zero-mutation applies skip global reconciliation', () => {
  const listeners = {}, calls = {}, section = {
    getAttribute: name => name === 'data-topic' ? 'alpha' : 'th',
    hasAttribute: () => false,
    closest: sel => sel === 'section.topic[data-topic]' ? section : null,
  }, other = {
    getAttribute: name => name === 'data-topic' ? 'beta' : 'th',
    hasAttribute: () => false,
    closest: sel => sel === 'section.topic[data-topic]' ? other : null,
  };
  const count = name => () => { calls[name] = (calls[name] || 0) + 1; };
  const el = { getAttribute: () => 'rev', setAttribute: count('attribute') };
  const ctx = vm.createContext({
    window: { wbForm: count('form'), wbBindBoard: count('bind'), WsBoardSelection: { activeIn: () => false } },
    doc: { addEventListener: (name, fn) => { listeners[name] = fn; } },
    // Mirrors dashboard-board-virtual.js vpBindSec (bundled ahead of board-json).
    vpBindSec: s => { if (ctx.window.wbBindBoard) ctx.window.wbBindBoard(s); else if (ctx.window.wbForm) ctx.window.wbForm(); },
    onSessionReset: fn => { listeners.reset = fn; },
    inBoard: target => target === section || target === other,
    pageHidden: () => false, queueRegionApply: count('queue'),
    boardPending: {}, boardRendered: null, boardLatest: null,
    boardAdmitUserCloses() {}, boardSeen: {},
    anchorNode: () => section, region: () => el,
    indexFrames: count('frames'), bindCapsuleNotes: count('notes'),
    applySent: count('sent'), syncChips: count('chips'), syncWbUpdateItems: count('updates'),
    boardPendingNames: () => Object.keys(ctx.boardPending),
    boardRecordPending: count('record'), boardPendingBadge: count('badge'),
    boardHoldIndicators: count('hold'), boardApplied: count('applied'),
  });
  vm.runInContext(readAssetSource('wsdashboard', 'dashboard-board-json.js'), ctx);
  const input = { boardJson: true, order: ['alpha'], hashes: { alpha: 'th' }, topics: { alpha: section }, rev: 'rev', shellHTML: '' };
  ctx.boardJsonActive = true;
  ctx.boardJsonInput = input;
  ctx.boardJsonSlow = false;
  ctx.boardJsonModule = { ...require('../../../frontend/src/board-json.ts'), patchBoardShell: () => true };
  const topic = { th: 'th', entries_order: [], items_order: [], items: {}, settled_items: [] };
  ctx.boardJsonCtrl = {
    resetProjection: count('reset'),
    applied: () => topic, topic: () => topic, adopt: () => false,
    patchTopic: () => ({ status: 'patched', mutations: 0, inserted: [] }),
  };
  for (const name of ['compositionend', 'focusout', 'wb:note-change']) listeners[name]({ type: name, target: section });
  assert.equal(calls.queue || 0, 0);
  assert.equal(ctx.boardJsonRetryPending, false);
  ctx.boardPending.alpha = [section];
  listeners.compositionend({ type: 'compositionend', target: section });
  listeners.focusout({ type: 'focusout', target: section });
  assert.equal(calls.queue, 1, 'outstanding work queues one coalesced retry');
  ctx.boardJsonRetryPending = false;
  listeners.focusout({ type: 'focusout', target: other });
  assert.equal(calls.queue, 1, 'an unrelated topic target cannot retry');
  listeners['wb:note-change']({ type: 'wb:note-change', target: ctx.doc, detail: { reason: 'input' } });
  listeners['wb:note-change']({ type: 'wb:note-change', target: ctx.doc, detail: { topic: 'beta' } });
  assert.equal(calls.queue, 1, 'input and unrelated note changes do not retry');
  listeners['wb:note-change']({ type: 'wb:note-change', target: ctx.doc, detail: { topic: 'alpha' } });
  assert.equal(calls.queue, 2, 'the pending topic note completion retries');
  ctx.boardJsonRetryPending = false;
  ctx.boardJsonPrepare('rev', input)();
  assert.equal(ctx.boardJsonRetryPending, false);
  assert.equal(Object.keys(ctx.boardPending).length, 0);
  for (const name of ['frames', 'form', 'notes', 'sent', 'chips', 'updates']) assert.equal(calls[name] || 0, 0, name);
  for (const name of ['record', 'badge', 'hold', 'applied']) assert.equal(calls[name], 1, name);
  listeners['wb:note-change']({ type: 'wb:note-change', target: ctx.doc, detail: { topic: 'alpha' } });
  assert.equal(calls.queue, 2, 'successful apply clears outstanding work');
  ctx.boardJsonCtrl.patchTopic = () => ({ status: 'deferred', mutations: 0, inserted: [] });
  ctx.boardJsonPrepare('rev', input)();
  assert.equal(ctx.boardPending.alpha, 'edit', 'deferred work remains classified');
  listeners['wb:note-change']({ type: 'wb:note-change', target: ctx.doc, detail: { topic: 'beta' } });
  assert.equal(calls.queue, 2, 'unrelated note completion leaves deferred work untouched');
  listeners['wb:note-change']({ type: 'wb:note-change', target: ctx.doc, detail: { topic: 'alpha' } });
  assert.equal(calls.queue, 3, 'zero-mutation deferred patch still retries');
  ctx.boardJsonRetryPending = false;
  ctx.window.WsBoardSelection.activeIn = target => target === section;
  ctx.boardJsonPrepare('rev', input)();
  assert.equal(ctx.boardPending.alpha, 'selection', 'active selection classifies deferred work');
  ctx.window.WsBoardSelection.activeIn = () => false;
  // Model a newly inserted control. Metadata-only mutations skip form binding.
  const item = { nodeType: 1, isConnected: true, matches: sel => sel.includes('.card.policy[data-id]') };
  const applied = { ...topic, items_order: ['item-1'], items: { 'item-1': { node: 'item-1', class: 'policy', status: 'open' } } };
  ctx.boardJsonCtrl.patchTopic = () => {
    ctx.boardJsonCtrl.applied = () => applied;
    return { status: 'patched', mutations: 1, inserted: [item] };
  };
  ctx.boardJsonPrepare('rev', input)();
  assert.equal(calls.form, 1, 'real mutations still reconcile forms');
  assert.equal(calls.bind, 1, 'real mutations bind the patched section');
  assert.equal(Object.keys(ctx.boardPending).length, 0);
  ctx.boardJsonModule = null;
  listeners.reset();
  assert.equal(calls.reset, 1);
  listeners.compositionend();
  assert.equal(calls.queue, 3, 'session reset cancels retries');
});

test('writeAnswers restores only changed controls and scopes note reconciliation', () => {
  const { makeEl } = makeDom();
  const root = makeEl('div'), item = makeEl('div', { className: 'card', attrs: { 'data-id': '1' } });
  const opt = makeEl('button', { className: 'opt', attrs: { 'data-opt': 'a', 'aria-pressed': 'false' } });
  root.appendChild(item); item.appendChild(opt);
  const head = makeEl('div', { className: 'tophead' }), actions = makeEl('span');
  const trigger = makeEl('button', { className: 'tnote-toggle', attrs: { 'data-topic': 'alpha' } });
  root.appendChild(head); head.appendChild(actions); actions.appendChild(trigger);
  const writes = [], scopes = [], updates = [], store = {};
  let attrs = 0;
  const setAttr = opt.setAttribute.bind(opt);
  opt.setAttribute = (...args) => { attrs++; setAttr(...args); };
  const ctx = vm.createContext({
    window: { WsBoardNotes: {
      get: k => store[k],
      set: (k, value) => { writes.push(k); store[k] = value; },
      syncPills: scope => scopes.push(scope),
    } },
    q: (s, el) => el.querySelectorAll(s),
    syncWbUpdateItems: ids => updates.push(Array.from(ids)),
  });
  vm.runInContext(['pickKey', 'triggerTopic', 'setCheckNo', 'writeAnswers'].map(n => extractFn(dashSrc, n)).join('\n'), ctx);
  const saved = { '1': { pick: 'a|', note: 'draft' } };
  ctx.writeAnswers(root, saved);
  assert.equal(attrs, 1); assert.equal(writes.length, 1); assert.equal(updates.length, 1);
  ctx.writeAnswers(root, saved);
  assert.equal(attrs, 1, 'identical selection writes no attributes');
  assert.equal(writes.length, 1, 'identical note does not emit another store update');
  assert.equal(updates.length, 1, 'identical answers do not reconcile update cards');
  assert(scopes.length > 0);
  assert(scopes.every(scope => scope === item), 'note scans stay within affected items');
  scopes.length = 0;
  ctx.writeAnswers(root, {});
  assert.equal(scopes.length, 0, 'no saved notes means no pill scans');
  ctx.writeAnswers(root, { 't:alpha': { note: 'topic draft' } });
  assert.equal(scopes.at(-1), head, 'topic reconciliation includes the sibling pill slot in the header');
});


test('writeAnswers restores real pills on fresh item, topic and panel markup with an unchanged store', () => {
  const { makeEl } = makeDom();
  const doc = { createElement: tag => makeEl(tag) };
  const ctx = vm.createContext({window:{document:doc}, q:(s,el)=>el.querySelectorAll(s), syncWbUpdateItems() {}});
  vm.runInContext(readAssetSource('wswhiteboard','board-popup-composer.js'),ctx);
  vm.runInContext(['pickKey','triggerTopic','setCheckNo','writeAnswers'].map(n=>extractFn(dashSrc,n)).join('\n'),ctx);
  const notes=ctx.window.WsBoardNotes, scopes=[], writes=[];
  const sync=notes.syncPills, set=notes.set;
  notes.syncPills=scope=>{scopes.push(scope);sync(scope);};
  notes.set=(key,value)=>{writes.push(key);set(key,value);};
  function mount() {
    const root=makeEl('section',{className:'topic',attrs:{'data-topic':'alpha'}});
    const item=makeEl('div',{className:'card',attrs:{'data-id':'1'}});
    const head=makeEl('header',{className:'tophead'});
    const panel=makeEl('article',{className:'wb-entry',attrs:{'data-panel':'p1'}});
    root.appendChild(item); root.appendChild(head); root.appendChild(panel);
    const triggers=[], slots=[];
    for(const [scope,key,cls] of [[item,'item:1','note-toggle'],[head,'topic:alpha','tnote-toggle'],[panel,'panel:alpha:p1','pfmention']]) {
      const trigger=makeEl('button',{className:cls,attrs:{'data-bpc-key':key,'data-bpc-trigger':''}});
      const slot=makeEl('span',{className:'bpc-pill-slot',attrs:{'data-bpc-key':key}});
      scope.appendChild(trigger);scope.appendChild(slot);triggers.push(trigger);slots.push(slot);
      scope.ownerDocument=doc;
    }
    return {root,item,head,panel,triggers,slots};
  }
  const saved={'1':{note:'item draft'},'t:alpha':{note:'topic draft'},'panel:alpha:p1':{note:'panel draft'}};
  function check(view) {
    assert(scopes.length > 0,'restoration must scan pill scopes');
    assert.deepEqual(scopes,[view.item,view.head,view.panel]);
    assert.deepEqual(view.slots.map(s=>s.firstElementChild?.getAttribute('title')),['item draft','topic draft','panel draft']);
    assert.deepEqual(view.triggers.map(t=>t.getAttribute('data-bpc-has-note')),['1','1','1']);
  }
  const first=mount(); ctx.writeAnswers(first.root,saved);check(first);
  assert.equal(writes.length,3);
  const pills=first.slots.map(s=>s.firstElementChild);
  scopes.length=0;ctx.writeAnswers(first.root,saved);check(first);
  assert.deepEqual(first.slots.map(s=>s.firstElementChild),pills,'existing pills are reused');
  assert.equal(writes.length,3,'unchanged store emits no writes');
  const fresh=mount();scopes.length=0;ctx.writeAnswers(fresh.root,saved);check(fresh);
  assert.equal(writes.length,3,'fresh markup restores pills without rewriting notes');
});


test('setCheckNo reports exactly its state changes', () => {
  const {makeEl}=makeDom(), ctx=vm.createContext({});
  vm.runInContext(extractFn(dashSrc,'setCheckNo'),ctx);
  const item=makeEl('div'), button=makeEl('button',{className:'no-toggle',attrs:{'aria-pressed':'false'}});
  assert.equal(ctx.setCheckNo(item,true),false,'missing toggle changes nothing');
  item.appendChild(button);
  assert.equal(ctx.setCheckNo(item,true),true);
  assert.equal(ctx.setCheckNo(item,true),false);
  assert.equal(item.hasAttribute('data-no'),true);
  assert.equal(ctx.setCheckNo(item,false),true);
  assert.equal(ctx.setCheckNo(item,false),false);
  assert.equal(item.hasAttribute('data-no'),false);
  item.setAttribute('data-no','');
  assert.equal(ctx.setCheckNo(item,false),true,'row-only change is reported');
  button.setAttribute('aria-pressed','true');
  assert.equal(ctx.setCheckNo(item,false),true,'button-only change is reported');
});

test('JSON retry listeners admit board, dock, popup and reply targets, with direct conflict and delivery retries', () => {
  const { makeEl } = makeDom(), listeners = {}, queued = [];
  const board = makeEl('div'), dock = makeEl('div'), popup = makeEl('div'), reply = makeEl('div');
  const targets = [board, dock, popup, reply].map(root => root.appendChild(makeEl('textarea')));
  const composer = makeEl('textarea');
  const ctx = vm.createContext({
    wsT: key => key,
    window: { BoardPopupComposer: { shared: () => ({ getElement: () => popup }) }, WsTopicReply: { activeBar: () => reply } },
    doc: { addEventListener: (name, fn) => { listeners[name] = fn; } },
    onSessionReset() {}, inBoard: target => board.contains(target) || dock.contains(target),
    pageHidden: () => false, queueRegionApply: event => queued.push(event), boardPending: { alpha: true },
  });
  vm.runInContext(readAssetSource('wsdashboard', 'dashboard-board-json.js'), ctx);
  ctx.boardJsonActive = true; ctx.boardJsonInput = { rev: 'incoming' };
  for (const type of ['compositionend', 'focusout']) {
    listeners[type]({ type, target: composer });
    assert.equal(ctx.boardJsonRetryPending, false);
    for (const target of targets) {
      const before = queued.length;
      listeners[type]({ type, target }); listeners[type]({ type, target });
      assert.equal(queued.length, before + 1, 'owned targets coalesce');
      assert.equal(queued.at(-1).hash, 'incoming');
      ctx.boardJsonRetryPending = false;
    }
  }
  listeners['wb:note-change']({ type: 'wb:note-change', target: ctx.doc });
  assert.equal(ctx.boardJsonRetryPending, true);
  ctx.boardJsonRetryPending = false;
  let options;
  ctx.boardJsonComposition = { isComposing: () => false };
  ctx.boardJsonModule = { createBoardJson: value => { options = value; return {}; } };
  ctx.boardJsonCreate(); ctx.boardPending = {};
  options.onConflictDismissed('alpha', 'item', { status: 'patched', mutations: 1, inserted: [] });
  assert.equal(ctx.boardJsonRetryPending, true, 'conflict dismissal retries from dirty work without an event');
  ctx.boardJsonRetryPending = false;
  // Execute the delivery handoff from the real function, stopping before outbox I/O.
  const handoff = deliverySrc.slice(deliverySrc.indexOf('    notes.forEach(function (n) { clearTopicNote('), deliverySrc.indexOf('    clearTrash();'));
  assert.ok(handoff.includes('boardJsonRetry()'));
  Object.assign(ctx, { notes: [{ topic: 'alpha' }], clearTopicNote() {}, closeTopicNotes() { ctx.boardPending.alpha = true; } });
  ctx.boardJsonReconcileDirty = false;
  vm.runInContext(handoff, ctx);
  assert.equal(ctx.boardJsonRetryPending, true, 'delivery releases notes before direct retry');
  ctx.boardJsonRetryPending = false; ctx.pageHidden = () => true;
  ctx.boardJsonRetry(); assert.equal(ctx.boardJsonRetryPending, false);
});

function lazyStageHarness() {
  const { makeEl } = makeDom(), reads = {}, writes = {};
  const ctx = vm.createContext({ window: { WsCards: { docked: () => [] } }, doc: { activeElement: null },
    boardPending: {}, boardImmediate: {}, boardOwn: {}, boardPaged: {}, boardLone: Object.create(null), boardRelease: false,
    boardAdmitUserCloses() {}, boardGuards: () => [], boardRenderBlockers: () => [],
    boardExposed: () => true, editing: () => false, boardSeen: {},
    topicSeen: n => n.getAttribute('data-th'), topicKey: n => n.getAttribute('data-topic'),
  });
  vm.runInContext(['boardStageSnap'].map(n => extractFn(boardSrc, n)).join('\n') + extractFn(boardSrc, 'boardNodes'), ctx);
  ctx.boardWithSnap = fn => fn();
  const node = (key, hash) => {
    const n = makeEl('section', { className: 'topic', attrs: { 'data-topic': key, 'data-th': hash } });
    n.cloneNode = () => node(key, hash); return n;
  };
  function input(keys = ['owner', 'held', 'dock', 'cold', 'changed']) {
    const topics = {}, hashes = {};
    for (const key of keys) {
      let value = node(key, 'new'); hashes[key] = 'new';
      Object.defineProperty(topics, key, { enumerable: true, configurable: true,
        get() { reads[key] = (reads[key] || 0) + 1; return value; },
        set(n) { writes[key] = (writes[key] || 0) + 1; value = n; } });
    }
    return { topics, hashes, order: keys, before: [], after: [] };
  }
  return { ctx, node, input, reads, writes, makeEl };
}

test('staging preserves lazy descriptors, displayed override hashes and canonical input through full node projection', () => {
  const {ctx, node, input, reads, writes} = lazyStageHarness(), canonical = input();
  const old = Object.fromEntries(canonical.order.map(k => [k, node(k, k === 'cold' ? 'new' : 'old')]));
  ctx.anchorNode = key => old[key.slice(2)];
  ctx.boardRendered = { topics: old, hashes: Object.fromEntries(canonical.order.map(k => [k, k === 'cold' ? 'new' : 'old'])) };
  ctx.boardOwn = { owner: true }; ctx.boardOwnerSnapshot = () => ({ source: old.owner, external: true });
  ctx.boardGuards = () => ['held']; ctx.boardRenderBlockers = live => [live];
  ctx.window.WsCards.docked = () => [old.dock];
  const staged = ctx.boardStageSnap(canonical);
  assert.equal(staged.staged, true);
  for (const key of ['owner', 'held', 'dock']) {
    assert.equal(Object.getOwnPropertyDescriptor(staged.topics, key).value, old[key]);
    assert.equal(staged.hashes[key], 'old');
    assert.equal(canonical.topics[key].getAttribute('data-th'), 'new');
    assert.ok(ctx.boardPending[key]);
  }
  assert.deepEqual(writes, {});
  assert.equal(reads.cold, undefined); assert.equal(reads.changed, undefined);
  assert.equal(Object.getOwnPropertyDescriptor(staged.topics, 'cold').get, Object.getOwnPropertyDescriptor(canonical.topics, 'cold').get);
  const live = Object.fromEntries(canonical.order.map(k => ['t:' + k, old[k]]));
  for (const key of canonical.order) ctx.boardSeen['t:' + key] = old[key].getAttribute('data-th');
  const projected = ctx.boardNodes(staged, live);
  assert.equal(reads.cold, undefined, 'full projection reuses by hash before lazy access');
  assert.equal(reads.changed, 1, 'changed topic alone materializes');
  assert.equal(projected[3], old.cold);
  ctx.boardRelease = true;
  const released = ctx.boardStageSnap(canonical);
  assert.equal(Object.keys(ctx.boardPending).length, 0);
  assert.equal(released.topics.held, canonical.topics.held, 'release admits the retained incoming revision');
  assert.equal(released.hashes.held, 'new');
});

test('keyed held staging ignores inherited incoming hashes and legacy inputs fall back to node hashes', () => {
  const {ctx, node, input} = lazyStageHarness(), canonical = input(['held']);
  const displayed = node('held', 'old');
  ctx.boardRendered = Object.assign(Object.create(canonical), { topics: {held: displayed} });
  ctx.boardGuards = () => ['held']; ctx.anchorNode = () => displayed;
  ctx.boardRenderBlockers = () => [displayed];
  const staged = ctx.boardStageSnap(canonical);
  assert.equal(staged.hashes.held, 'old');
  assert.equal(staged.topics.held, displayed);
  ctx.boardSeen['t:held'] = 'old';
  const legacy = { topics: {held: displayed}, order: ['held'], before: [], after: [] };
  assert.equal(ctx.boardNodes(legacy, {'t:held': displayed})[0], displayed);
  legacy.topics.held = node('held', 'new');
  assert.notEqual(ctx.boardNodes(legacy, {'t:held': displayed})[0], displayed);
});

test('forced sent marks use one four-class scan, first board match, replacement nodes and clear hints', () => {
  const {makeEl} = makeDom(), selectors = [], updates = [];
  const boxes = [makeEl('div'), makeEl('div')];
  function item(cls, id, box = boxes[0]) {
    const n = makeEl('div', {className: cls, attrs: {'data-id': id}, children: [makeEl('div', {className: cls === 'srow' ? 'stext' : 'head'})]});
    box.appendChild(n); return n;
  }
  const items = ['card','arow','ckrow','srow'].map((cls,i) => item(cls,String(i+1)));
  const duplicate = item('card','1',boxes[1]);
  const index = new Map(items.map((_,i) => [String(i+1), [{state:i%2 ? 'held':'sent',answer:'a',note:'n'}]]));
  const ctx = vm.createContext({sentIndex:index, sentIndexRefresh() {}, sentSig:null,
    region: () => boxes[0], doc:{createElement: tag => makeEl(tag)}, wsT:k=>k,
    boardItem: () => { throw Error('per-ID board lookup'); },
    boardQ: selector => {selectors.push(selector); return boxes.flatMap(b=>b.querySelectorAll(selector));},
    syncWbUpdateItems: (ids,hints) => updates.push({ids:Array.from(ids),hints}),
  });
  vm.runInContext(extractFn(readAssetSource('wsdashboard','dashboard-composer-status.js'),'applySent'),ctx);
  const bulk = '.card[data-id], .arow[data-id], .ckrow[data-id], .srow[data-id]';
  ctx.applySent(true);
  assert.equal(selectors.filter(s=>s===bulk).length,1);
  assert(items.every(n=>n.querySelectorAll('.sentmark').length===1));
  assert.equal(duplicate.querySelectorAll('.sentmark').length,0,'first container match wins');
  assert.deepEqual(updates.at(-1).ids,['1','2','3','4']);
  for (const n of items) assert.equal(updates.at(-1).hints[n.getAttribute('data-id')].openEl,n);
  selectors.length=0; ctx.applySent(false); assert.equal(selectors.length,0,'same signature skips work');
  boxes[0].removeChild(items[1]); const replacement=item('arow','2');
  selectors.length=0;ctx.applySent(true);
  assert.equal(selectors.filter(s=>s===bulk).length,1);
  assert.equal(replacement.querySelectorAll('.sentmark').length,1,'force reapplies unchanged records to replaced DOM');
  index.clear();selectors.length=0;ctx.applySent(true);
  assert.equal(selectors.filter(s=>s===bulk).length,1,'clears share the same map');
  assert.equal(boxes.flatMap(b=>b.querySelectorAll('.sentmark, .sent-sent, .sent-held')).length,0);
  assert.deepEqual(updates.at(-1).ids.sort(),['1','2','3','4']);
  for (const id of updates.at(-1).ids) assert.equal(updates.at(-1).hints[id].skipVirtual,true);
});

test('Overview preview detaches canonical lazy accessors and updates its displayed staged hash', () => {
  const {ctx, node, input, writes} = lazyStageHarness(), canonical = input(['held']);
  const older = Object.assign({}, canonical, {topics:Object.defineProperties({},Object.getOwnPropertyDescriptors(canonical.topics))});
  const incoming = node('held','preview'), live = node('held','old'); live._connected = true;
  ctx.window.WsOverview = {previewNode: () => live};
  ctx.holdEcho = () => true; // Keyed editor hold avoids unrelated frame hydration.
  ctx.boardRendered = canonical; ctx.boardSeen['t:held'] = 'old';
  vm.runInContext(extractFn(boardSrc,'patchOverviewPreview'),ctx);
  ctx.patchOverviewPreview({topics:{held:incoming}},canonical);
  assert.notEqual(ctx.boardRendered,canonical);
  assert.equal(ctx.boardRendered.staged,true);
  assert.equal(ctx.boardRendered.hashes.held,'preview');
  assert.equal(ctx.boardRendered.topics.held.getAttribute('data-th'),'preview');
  assert.equal(canonical.topics.held.getAttribute('data-th'),'new');
  assert.equal(older.topics.held,canonical.topics.held);
  assert.equal(canonical.hashes.held,'new'); assert.deepEqual(writes,{});
  const staged = ctx.boardRendered;
  ctx.patchOverviewPreview({topics:{held:node('held','preview2')}},canonical);
  assert.equal(ctx.boardRendered,staged);
  assert.equal(staged.hashes.held,'preview2'); assert.deepEqual(writes,{});
});

test('one-argument staged Overview preview compares prior items before skipping stale choice restoration', () => {
  const {ctx, node, makeEl} = lazyStageHarness();
  function topic(hash, itemHTML) {
    const section = node('held', hash);
    const item = makeEl('article', { className: 'card', attrs: { 'data-id': 'item-1' } });
    item.outerHTML = itemHTML;
    section.appendChild(item);
    return section;
  }
  const previous = topic('old', '<article data-id="item-1">old</article>');
  const incoming = topic('new', '<article data-id="item-1">new</article>');
  const live = topic('old', '<article data-id="item-1">old</article>');
  live._connected = true;
  const parent = { replaceChild(next, old) { assert.equal(old, live); next.parentNode = parent; } };
  live.parentNode = parent;
  const incomingClone = topic('new', '<article data-id="item-1">new</article>');
  incoming.cloneNode = () => incomingClone;
  ctx.window.WsOverview = {
    previewNode: () => live,
    replacePreviewNode() {},
    syncPlaceholder() {},
  };
  ctx.boardRendered = { staged: true, topics: { held: previous }, hashes: { held: 'old' } };
  ctx.boardSeen['t:held'] = 'old';
  ctx.boardPending = { held: 'read' };
  let heldArgs, resetArgs, writeArgs;
  ctx.holdEcho = (old, prev, next) => { heldArgs = { old, prev, next }; return false; };
  ctx.readAnswers = () => ({ 'item-1': { pick: 'kind|stale' } });
  vm.runInContext(extractFn(dashSrc, 'boardCanonicalItem') + extractFn(dashSrc, 'boardChoiceResets'), ctx);
  const choiceResets = ctx.boardChoiceResets;
  ctx.boardChoiceResets = (prev, next, saved) => {
    resetArgs = { prev, next, saved };
    return choiceResets(prev, next, saved);
  };
  ctx.writeAnswers = (target, saved, resets) => { writeArgs = { target, saved, resets }; };
  Object.assign(ctx, {
    capturePreviewFocus: () => null, frameHeights: () => null, frameGraftable: () => null,
    frameKeep: () => null, frameKept() {}, frameGraft() {}, bandBoard() {}, watchBoard() {},
    restoreOpen() {}, fmtTimes() {}, sweepOutImgs() {}, setFrameHeights() {}, mountFrames() {},
    indexFrames() {}, mermaid() {}, math() {}, applySent() {}, restorePreviewFocus() {},
    q: () => [],
  });
  ctx.window.wbHistory = { capture: () => null, init() {}, restore() {} };
  vm.runInContext(extractFn(boardSrc, 'patchOverviewPreview'), ctx);
  ctx.patchOverviewPreview({ topics: { held: incoming } });
  assert.equal(heldArgs.prev, previous, 'holdEcho receives the staged topic before its slot is replaced');
  assert.equal(heldArgs.next, incoming);
  assert.equal(resetArgs.prev, previous, 'choice comparison uses the staged topic, not the overwritten slot');
  assert.equal(resetArgs.next, incoming);
  assert.equal(resetArgs.saved['item-1'].pick, 'kind|stale');
  assert.equal(writeArgs.resets['item-1'], true, 'changed item skips stale pressed-answer restoration');
  assert.equal(ctx.boardRendered.hashes.held, 'new');
  assert.equal(ctx.boardRendered.topics.held, incomingClone);
  assert.equal(previous.querySelector('[data-id="item-1"]').outerHTML, '<article data-id="item-1">old</article>');
});

function extractOnPreview(source) {
  const marker = '      onPreview: function (node) {';
  const start = source.indexOf(marker);
  const end = source.indexOf('\n      }\n      });', start);
  assert.ok(start >= 0 && end >= 0, 'missing Overview onPreview callback');
  return '\nfunction onPreview(node) {' + source.slice(start + marker.length, end) + '\n}\n';
}

test('one-argument Quick Look keeps real edit and selection topics displayed', () => {
  for (const reason of ['edit', 'selection']) {
    const {ctx, node} = lazyStageHarness();
    const live = node('held', 'old');
    let patches = 0, mounts = 0;
    ctx.window.WsOverview = { previewNode: () => live };
    ctx.boardPending = { held: reason };
    ctx.boardLatest = { html: { topics: { held: node('held', 'remote') } } };
    ctx.patchOverviewPreview = () => { patches++; };
    ctx.mountFrames = () => { mounts++; };
    ctx.postDoc = () => {};
    ctx.q = () => [];
    vm.runInContext(extractOnPreview(boardSrc), ctx);
    ctx.onPreview(live);
    assert.equal(patches, 0, reason + ' does not apply remote preview bytes');
    assert.equal(mounts, 1, reason + ' still opens and mounts Quick Look');
  }
});

test('full morph of staged unchanged topics reuses live sections without evaluating lazy getters', () => {
  const {ctx, node, input, reads} = lazyStageHarness(), canonical = input(['main','docked','cold']);
  const {makeEl} = makeDom(), board = makeEl('div');
  const live = canonical.order.map(k=>node(k,'new'));
  board.appendChild(live[0]); board.appendChild(live[2]);
  ctx.window.WsCards = {
    docked: () => [live[1]], isDocked: n => n === live[1],
    weave: nodes => ({board:nodes.filter(n=>n!==live[1]),pins:[live[1]]}),
    settle: (el,plan) => { assert.deepEqual(Array.from(plan.board),[live[0],live[2]]); },
  };
  ctx.boardRendered = {topics:{},hashes:{main:'new',docked:'new',cold:'new'}};
  for (const k of canonical.order) ctx.boardSeen['t:'+k]='new';
  Object.assign(ctx,{boardSwapGen:0, frameKeep:()=>null, frameKept() {}, frameGrafts:()=>[], keepTopicHead() {}});
  vm.runInContext(extractFn(boardSrc,'morphBoard'),ctx);
  const staged = ctx.boardStageSnap(canonical);
  const inserted = ctx.morphBoard(board,staged,canonical);
  assert.equal(inserted.length,0); assert.deepEqual(reads,{});
  assert.equal(board.children[0],live[0]); assert.equal(board.children[1],live[2]);
});
