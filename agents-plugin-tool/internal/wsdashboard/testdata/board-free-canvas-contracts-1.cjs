const { test, assert, vm, readAssetSource, anchorSrc, boardCssSrc, selectionsSrc, overviewSrc, convSrc, cardsSrc, layoutPhaseSrc, streamViewSrc, railSrc, pillSrc, makeEl, makeTopic, makeBcard, makeFreeCanvasWorld } = require('./board-free-canvas-harness.cjs');

// Deliver selectionchange as the board's document listener does. The handler
// queues a topic count refresh through the layout scheduler, which this harness
// does not load; that refresh is out of scope here, so it is dropped without
// leaving a scheduler stub behind for the code under test.
function selectionChanged(ctx) {
  const had = Object.prototype.hasOwnProperty.call(ctx, 'wsWritePhase'), prev = ctx.wsWritePhase;
  ctx.wsWritePhase = () => {};
  try { ctx.virtualSelectionChanged(); } finally { if (had) ctx.wsWritePhase = prev; else delete ctx.wsWritePhase; }
}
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

test('13. 500-card applyFree full pass resolves selection/edit snapshot once with zero per-card virtualHasSelection/virtualSyncLeases/countDomNodes', () => {
  const spec = Array.from({ length: 500 }, (_, i) => (i === 100 ? { card: 'b100', height: 320 } : { topic: `t${i}`, height: 320 }));
  let countDomNodesCalls = 0;
  const w = makeFreeCanvasWorld(spec, {
    viewH: 800,
    extra: {
      wsResidencyLedger: {
        createByteCache: () => new Map(),
        countDomNodes: () => { countDomNodesCalls++; return 5; },
        syncOwnerLeases: () => {},
        setSurfaceItemNodes: () => {},
        disposeOwner: () => {},
        deleteSurfaceItemNodes: () => {},
        onExhaustionChange: () => {},
        canAutoExpand: () => true,
        beginTransition: () => {},
        endTransition: () => {},
      },
    },
  });
  const { ctx, bcol, board, nodes } = w;
  // Mark off-window special cases: selection, activeElement, docked, maximized, overview placeholder.
  // Append directly to off-window topic sections (not in virtualExemptSet) so parking proves snapshot resolution.
  const selNode = makeEl('span', { text: 'selected text' });
  nodes[20].appendChild(selNode);
  ctx.getSelection = () => ({ isCollapsed: false, anchorNode: selNode, focusNode: selNode });
  // A browser delivers selectionchange with every new selection, and the board's
  // selection read caches between those events. This harness document dispatches
  // no events, so deliver it the way the listener would.
  selectionChanged(ctx);

  const inputEl = makeEl('textarea', { value: 'typing' });
  nodes[40].appendChild(inputEl);
  ctx.doc.activeElement = inputEl;

  nodes[60].setAttribute('data-test-docked', '1');
  ctx.WsCards.isDocked = n => n.hasAttribute && n.hasAttribute('data-test-docked');

  nodes[80].setAttribute('data-has-panel-max', '1');

  const ph = makeEl('section', {
    cls: ['topic', 'overview-placeholder'],
    attrs: { 'data-overview-placeholder': '', 'data-topic': 'ph' },
    offsetHeight: 320,
  });
  board.appendChild(ph);
  nodes.push(ph);

  let hasSelCalls = 0, hasEditCalls = 0, syncLeaseCalls = 0;
  const origSel = ctx.virtualHasSelection, origEdit = ctx.virtualHasActiveEdit, origSync = ctx.virtualSyncLeases;
  ctx.virtualHasSelection = s => { hasSelCalls++; return origSel(s); };
  ctx.virtualHasActiveEdit = s => { hasEditCalls++; return origEdit(s); };
  ctx.virtualSyncLeases = (n, d, l) => { syncLeaseCalls++; return origSync(n, d, l); };

  ctx.WsBoardVirtual.resetStats();
  countDomNodesCalls = 0;
  const model = ctx.BoardViewport.model();
  model.setItems(nodes.map((n, i) => ctx.anchorId(n) || 'i:' + i), () => 320);
  ctx.BoardViewportDOM.applyFree(bcol, board, nodes, { start: 0, end: 4 }, model, { boardOriginY: 0, topPadding: 0, more: null }, 0, 4, true);

  assert.equal(hasSelCalls, 0, 'zero virtualHasSelection calls inside 500-card applyFree loop');
  assert.equal(hasEditCalls, 0, 'zero virtualHasActiveEdit calls inside 500-card applyFree loop');
  assert.equal(syncLeaseCalls, 0, 'zero virtualSyncLeases calls inside 500-card applyFree loop');
  assert.equal(countDomNodesCalls, 0, 'zero countDomNodes calls inside 500-card applyFree loop');
  assert.equal(ctx.WsBoardVirtual.stats().describes, 0, 'zero virtualDescribeFlags/Node calls inside 500-card applyFree loop');

  assert.equal(nodes[20].getAttribute('data-wb-offwindow'), 'parked', 'selected topic parks');
  assert.equal(nodes[40].getAttribute('data-wb-offwindow'), 'parked', 'activeElement topic parks');
  assert.equal(nodes[60].getAttribute('data-wb-offwindow'), 'parked', 'docked topic parks');
  assert.equal(nodes[100].getAttribute('data-wb-offwindow'), 'parked', 'non-topic bcard parks');
  assert.equal(nodes[150].getAttribute('data-wb-offwindow'), 'hidden', 'ordinary off-window topic hides');
  assert.equal(ph.getAttribute('data-wb-offwindow'), 'hidden', 'inert overview placeholder hides');
});

test('applyFree snapshots a backward drag across a closed page before writing any card', () => {
  const { ctx, board, bcol, nodes } = makeFreeCanvasWorld(Array.from({ length: 48 }, (_, i) => ({ topic: 't' + i })));
  const page = board.appendChild(makeEl('div', { cls: ['closed-page'] }));
  nodes.slice(21).forEach(n => page.appendChild(n));
  const start = nodes[20].appendChild(makeEl('span')), end = nodes[22].appendChild(makeEl('span'));
  let writing = false, reads = 0, ranges = 0, intersections = 0;
  const selection = {
    isCollapsed: false, anchorNode: end, focusNode: start, rangeCount: 1,
    getRangeAt(i) {
      assert.equal(writing, false);
      assert.equal(i, 0);
      ranges++;
      return {
        startContainer: start, endContainer: end, collapsed: false,
        intersectsNode(n) {
          assert.equal(writing, false);
          assert.ok(n === board, 'only the board needs an intersection check');
          intersections++;
          return true;
        },
      };
    },
  };
  ctx.getSelection = () => { assert.equal(writing, false); reads++; return selection; };
  selectionChanged(ctx);
  reads = 0;
  ctx.virtualHasSelection = () => assert.fail('per-card selection probe');
  const model = ctx.BoardViewport.model();
  model.setItems(nodes.map(n => ctx.anchorId(n)), () => 300);
  const place = ctx.BoardViewportDOM.place;
  ctx.BoardViewportDOM.place = (...args) => { writing = true; place(...args); };
  ctx.BoardViewportDOM.applyFree(bcol, board, nodes, { start: 0, end: 4 }, model, { boardOriginY: 0, topPadding: 0 }, 0, 4, true);
  assert.equal(reads, 1);
  assert.equal(ranges, 1);
  assert.ok(intersections <= 1);
  assert.deepEqual(nodes.slice(19, 24).map(n => n.getAttribute('data-wb-offwindow')),
    ['hidden', 'parked', 'parked', 'parked', 'hidden']);
});

test('canvas snapshot clips disjoint ranges at board offsets even when both selection endpoints share a topic', () => {
  const { ctx, board, nodes } = makeFreeCanvasWorld(Array.from({ length: 36 }, (_, i) => ({ topic: 't' + i })));
  const leaf = nodes[29].appendChild(makeEl('span'));
  const ranges = [
    { startContainer: board, startOffset: 20, endContainer: board, endOffset: 22 },
    { startContainer: leaf, endContainer: leaf },
  ];
  const seen = [];
  ctx.getSelection = () => ({
    isCollapsed: false, anchorNode: leaf, focusNode: leaf, rangeCount: ranges.length,
    getRangeAt(i) {
      seen.push(i);
      return { ...ranges[i], collapsed: false, intersectsNode: n => n === board };
    },
  });
  selectionChanged(ctx);
  const snap = ctx.virtualExemptSnapshot();
  assert.deepEqual(seen, [0, 1]);
  assert.deepEqual([19, 20, 21, 22, 28, 29, 30].map(i => snap.isParked(nodes[i])),
    [false, true, true, false, false, true, false]);
  assert.deepEqual(seen, [0, 1]);
});

test('canvas snapshot resolves one topic and live frames without range reads and releases them on the next pass', () => {
  const { ctx, board, nodes } = makeFreeCanvasWorld(Array.from({ length: 36 }, (_, i) => ({ topic: 't' + i })));
  Object.assign(ctx, {
    cchips: null, ctext: null, frameCapSchedule() {}, boardSelectionReleased() {},
    hasWindowCapture: () => false, returnedWindowCaptureSlots: () => [],
  });
  vm.runInContext(selectionsSrc, ctx);
  const frames = [23, 24, 25].map(i => nodes[i].appendChild(makeEl('iframe', { cls: ['doc-frame'] })));
  const owner = ctx.WsBoardSelection;
  frames.forEach(f => owner.report(f, 'selected'));
  frames[2].remove();
  const leaf = nodes[20].appendChild(makeEl('span'));
  ctx.getSelection = () => ({
    isCollapsed: false, anchorNode: leaf, focusNode: leaf, rangeCount: 1,
    getRangeAt() { assert.fail('single topic requested a range'); },
  });
  selectionChanged(ctx);
  ctx.anchorCards = () => assert.fail('selection enumerated the board');
  Object.defineProperty(board, 'childNodes', { get() { assert.fail('selection walked board children'); } });
  owner.frameIn = () => assert.fail('per-card frame probe');
  const collect = owner.collectFrameTopics;
  let collections = 0;
  owner.collectFrameTopics = topics => { collections++; collect(topics); };
  const snap = ctx.virtualExemptSnapshot();
  assert.equal(collections, 1);
  owner.report(frames[0], '');
  ctx.getSelection = () => ({ isCollapsed: true });
  selectionChanged(ctx);
  assert.deepEqual([20, 21, 23, 24, 25].map(i => snap.isParked(nodes[i])), [true, false, true, true, false]);
  assert.equal(collections, 1);
  const frameOnly = ctx.virtualExemptSnapshot();
  assert.deepEqual([20, 23, 24].map(i => frameOnly.isParked(nodes[i])), [false, false, true]);
  assert.equal(collections, 2);
  owner.dispose(frames[1]);
  assert.equal(ctx.virtualExemptSnapshot().isParked(nodes[24]), false);
});
