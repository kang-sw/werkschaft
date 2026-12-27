const { test, fs, assert, vm, path, readAssetSource, wbDir, prelude, defaultStreamBundle, createHarness, rowHtml, gapHtml, topicHtml, makeRowsRange } = require('./frontend-loaf-phase2-harness.cjs');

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
            `<div class="timeline-row" data-row="r2" data-h="20"><article class="wb-entry panel" id="e2"><div class="entry-panel" data-open><div class="entry-body"><div class="doc-frame" id="f-${name}"></div></div></div></article></div>` +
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
    const early = h.watches.filter(w => !w.unwatched);
    assert.equal(early.length, 2, 'only the live topic has arm + fillLater watches before rolling');
    assert.ok(early.every(w => w.node === liveSec), 'no premature descendant watch');
    h.stepFrame();
  }
  // Sweep once more to confirm all 19 disconnected topics were unwatched.
  h.window.wbHistory.sweep();
  const liveWatches = h.watches.filter(w => !w.unwatched);
  // Offscreen IO alone does not display-lock the history body.
  assert.equal(liveWatches.length, 3);
  assert.equal(liveWatches.filter(w => w.node === liveSec).length, 2, 'arm + fillLater stay on the topic');
  assert.equal(liveWatches.filter(w => w.node === liveSec.querySelector('.timeline-row')).length, 1,
    'rolling tracks the one mounted row');
  assert.ok(liveWatches.every(w => w.node.isConnected && liveSec.contains(w.node)));
  assert.equal(h.requests.length, 0, 'offscreen accounting never starts hydration');

  // Now reset(): proves activeWatches itself was pruned (not holding the 19 old topics).
  h.resetUnwatchCount();
  h.window.wbHistory.reset();
  assert.equal(h.unwatchCount, 3, 'reset() only tears down the three live handles');
  assert.ok(h.watches.every(w => w.unwatched));
});

test('Minor 2: real BoardViewport controller integration with inside-topic placeholder growth, hydration, and reset', async () => {
  // Load real BoardViewport Option B controller + real wbHistory in one VM.
  const boardSources = [
    'wb/layout-phase.js',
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
    setTimeout, clearTimeout, queueMicrotask,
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

  // Feed borderBoxSize into the real observer; corrections land in a microtask before paint.
  cardROCb([{ target: topics[0], borderBoxSize: [{ blockSize: grownH }], contentRect: { height: grownH } }]);
  assert.equal(bcol.scrollTop, beforeTop, 'observer callback does not write scrollTop');
  await h.drainMicrotasks();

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

