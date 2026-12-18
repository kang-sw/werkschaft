const {test, assert, vm, createHarness, rowHtml, topicHtml, makeRowsRange} = require('./frontend-loaf-phase2-harness.cjs');

function instrument(h) {
  const proto = vm.runInContext('E.prototype', h.ctx);
  const trace = [], measured = new Set(), opened = new Set(), inserted = new Set();
  const rect = proto.getBoundingClientRect, set = proto.setAttribute, insert = proto.insertBefore;
  proto.getBoundingClientRect = function () {
    trace.push(['read', this, h.window.wsLayoutScheduler.phase()]);
    if (this.matches('.timeline-row')) {
      measured.add(this);
      const fold = this.querySelector('details.wb-lfold');
      if (fold) {
        const height = fold.open ? 100 : 20;
        return {top: 0, bottom: height, height, width: 300, left: 0, right: 300};
      }
    }
    return rect.call(this);
  };
  proto.setAttribute = function (k, v) {
    if (k === 'open' && this.matches('details.wb-lfold')) {
      opened.add(this.closest('.timeline-row'));
      trace.push(['open', this]);
    }
    return set.call(this, k, v);
  };
  proto.insertBefore = function (n, b) {
    if (this.matches('.history-live') && n.matches('.timeline-row')) {
      inserted.add(n); trace.push(['insert', n]);
    }
    return insert.call(this, n, b);
  };
  const keep = h.window.historyKit.keep;
  h.window.historyKit.keep = function (node, opt) {
    const kept = keep(node, opt);
    if (!opt || opt.capture !== false) trace.push(['capture', node]);
    const apply = kept.apply;
    kept.apply = function () { trace.push(['apply', node]); return apply.call(kept); };
    return kept;
  };
  return {trace, measured, opened, inserted, clear() {
    trace.length = 0; measured.clear(); opened.clear(); inserted.clear();
  }};
}

// The 100-row fixtures exceed the rolling residency cap. Account for its
// two visible edge checks separately from the admission measurement budget.
function flushRollingEdges(h, board, cost) {
  cost.clear();
  h.window.wsLayoutScheduler.flush();
  const edges = Array.from(board.querySelectorAll('.history-live')).flatMap(live =>
    [live.children[0], live.children.at(-1)]);
  const reads = cost.trace.filter(e => e[0] === 'read' && e[1].matches('.timeline-row'));
  assert.equal(reads.length, edges.length);
  assert.ok(reads.every((e, i) => e[1] === edges[i] && e[2] === 'read'));
  assert.equal(cost.opened.size, 0);
}

function foldedRow(n) {
  return rowHtml(n, 20).replace('</article>', '<details class="wb-lfold" data-key="f' + n + '"><summary>Log</summary><div>Expanded</div></details></article>');
}

test('fill never opens or measures closed-fold rows above the lower-bound stop', () => {
  const h = createHarness(), cost = instrument(h);
  const rows = Array.from({length: 100}, (_, i) => foldedRow(i + 1)).join('');
  const board = h.mount('<div id="bcol">' + topicHtml('tail', {noGap: true}).replace(rowHtml(100), rows) + '</div>');
  h.window.wbHistory.init(board);
  flushRollingEdges(h, board, cost);
  const expanded = new Set(), probed = new Set();
  let frames = 0;
  do {
    cost.clear(); h.stepFrame();
    assert.ok(cost.trace.filter(e => e[0] === 'read' && e[1].matches('.timeline-row')).length <= 64);
    cost.opened.forEach(row => expanded.add(row));
    cost.measured.forEach(row => probed.add(row));
    assert.ok(++frames < 20, 'lower-bound discovery and expansion converge');
  } while (h.rafQueue.size);
  const liveRows = board.querySelectorAll('.timeline-row');
  for (const row of liveRows.slice(0, 50)) {
    assert.equal(expanded.has(row), false, row.getAttribute('data-row') + ' above lower-bound cut stays closed');
    assert.equal(probed.has(row), false, 'no geometry read above lower-bound cut');
  }
  assert.equal(expanded.size, 50, 'only the last 1000px of closed lower bounds are probed');
  assert.equal(board.querySelector('.wb-history')._wbHistoryFilling, false);
  assert.ok(liveRows.every(r => !r.querySelector('details').open), 'measurement restores every fold');
});

test('automatic histories share 64 measurement rows per frame and converge to whole-row windows', async () => {
  const h = createHarness(), cost = instrument(h);
  const board = h.mount('<div id="bcol">' + Array.from({length: 5}, (_, i) =>
    topicHtml('budget' + i, {gapRows: makeRowsRange(1, 100, 20), gapCount: 100, anchor: 101})).join('') + '</div>');
  h.window.wbHistory.init(board);
  let frames = 0, deferred = false;
  do {
    cost.clear();
    h.stepFrame();
    while (await h.stepOneIdleSlice(false)) await h.drainMicrotasks();
    const reads = cost.trace.filter(e => e[0] === 'read' && e[1].matches('.timeline-row')).length;
    assert.ok(reads <= 64, 'global automatic measurement reads=' + reads);
    if (frames === 0) deferred = board.querySelectorAll('.wb-history').some(n => n._wbHistoryPending.length);
    assert.ok(++frames < 30, 'automatic work converges');
  } while (h.rafQueue.size || h.idleQueue.size);
  assert.equal(deferred, true, 'budget exhaustion leaves pending histories for later frames');
  for (const history of board.querySelectorAll('.wb-history')) {
    const rows = history.querySelector('.history-live').children.filter(n => n.matches('.timeline-row'));
    assert.deepEqual(Array.from(rows, n => n.getAttribute('data-row')), Array.from({length: 50}, (_, i) => 'e' + (52 + i)));
    assert.equal(history._wbHistoryPending.length, 0);
    assert.equal(history._wbHistoryFilling, false);
  }
});

test('closed-fold fill shares the frame budget and retains expanded-height windows', () => {
  const h = createHarness(), cost = instrument(h);
  const rows = Array.from({length: 100}, (_, i) => foldedRow(i + 1)).join('');
  const board = h.mount('<div id="bcol">' + Array.from({length: 5}, (_, i) =>
    topicHtml('fold-budget' + i, {noGap: true}).replace(rowHtml(100), rows)).join('') + '</div>');
  h.window.wbHistory.init(board);
  flushRollingEdges(h, board, cost);
  let frames = 0;
  do {
    cost.clear(); h.stepFrame();
    assert.ok(cost.trace.filter(e => e[0] === 'read' && e[1].matches('.timeline-row')).length <= 64, 'closed and expanded probes share the cap');
    assert.ok(++frames < 20, 'fold fill converges');
  } while (h.rafQueue.size);
  for (const history of board.querySelectorAll('.wb-history')) {
    assert.equal(history._wbHistoryFilling, false);
    const tail = history.querySelectorAll('.timeline-row').slice(-10);
    assert.equal(tail.reduce((sum, r) => sum + r._wbFullH.h, 0), 1000, 'closed fold counts at its expanded height');
    assert.ok(history.querySelectorAll('details').every(f => !f.open));
  }
});

test('restore captures every anchor before row mutations and batches pending measurement', () => {
  const h = createHarness(), cost = instrument(h);
  const board = h.mount('<div id="bcol">' + ['a', 'b', 'c'].map(name =>
    topicHtml(name, {gapRows: makeRowsRange(1, 100, 20), gapCount: 100, anchor: 101, offwindow: 'hidden'}).replace(rowHtml(101), rowHtml(101).replace('</article>', '<details data-key="restored-fold" open><summary>Fold</summary><div>Body</div></details></article>'))).join('') + '</div>');
  h.window.wbHistory.init(board);
  board.querySelectorAll('.topic').forEach(t => t.removeAttribute('data-wb-offwindow'));
  const saved = ['a', 'b', 'c'].map(key => ({key, rows: ['e60', 'e101'], entries: [],
    loaded: ['e60'], folds: [['restored-fold', false]], systems: [], pending: [{row: 'e101', next: 'e100', direction: 'up', height: 960, loaded: true}]}));
  cost.clear(); h.keepEvents.length = 0;
  h.window.wbHistory.restore(board, saved);
  const firstInsert = cost.trace.findIndex(e => e[0] === 'insert');
  assert.ok(firstInsert >= 0, 'restore materializes saved rows');
  assert.equal(cost.trace.slice(0, firstInsert).filter(e => e[0] === 'capture').length, 3, 'all anchors captured before first row mutation');
  const firstRead = cost.trace.findIndex((e, i) => i > firstInsert && e[0] === 'read');
  const beforeMeasure = cost.trace.slice(firstInsert, firstRead);
  assert.equal(new Set(beforeMeasure.filter(e => e[0] === 'insert').map(e => e[1].closest('.wb-history'))).size, 3, 'all histories mutate before batch measurement');
  assert.ok(cost.trace.filter(e => e[0] === 'read' && e[1].matches('.timeline-row')).length <= 64, 'restored pending work is automatic');
  const firstApply = cost.trace.findIndex(e => e[0] === 'apply');
  assert.ok(firstApply > firstRead, 'anchor restoration follows batch measurement');
  let frames = 0;
  while (h.rafQueue.size) {
    cost.clear(); h.stepFrame();
    assert.ok(cost.trace.filter(e => e[0] === 'read' && e[1].matches('.timeline-row')).length <= 64);
    assert.ok(++frames < 20, 'restored work eventually settles');
  }
  for (const history of board.querySelectorAll('.wb-history')) {
    const ids = Array.from(history.querySelector('.history-live').children.filter(n => n.matches('.timeline-row')), n => n.getAttribute('data-row'));
    assert.deepEqual(ids, ['e60', 'e100', 'e101']);
    assert.equal(history._wbHistoryPending.length, 0);
    assert.equal(history.querySelector('details[data-key="restored-fold"]').open, false, 'saved fold state is restored');
  }
  const captured = h.window.wbHistory.capture(board);
  for (const state of captured) assert.ok(state.loaded.includes('e60'), 'owner-loaded membership survives restore');
  assert.ok(h.keepEvents.filter(e => e.type === 'start').length >= 6, 'restore and pending batches capture anchors');
  assert.equal(h.keepEvents.filter(e => e.type === 'apply').length, h.keepEvents.filter(e => e.type === 'start').length);
  assert.deepEqual(h.stat.scrollJumps, [], 'restoring rows preserves reading reservations');
});


test('mixed pending and filling histories share one resume admission transaction', () => {
  const h = createHarness(), cost = instrument(h);
  const board = h.mount('<div id="bcol">' + ['pending', 'filling'].map(name =>
    topicHtml(name, {gapRows: makeRowsRange(1, 3), gapCount: 3, anchor: 4})).join('') + '</div>');
  h.window.wbHistory.init(board);
  const histories = board.querySelectorAll('.wb-history');
  const a = histories[0], b = histories[1];
  a._wbHistoryPending.push({gap: a.querySelector('.history-gap'), direction: 'up',
    fallback: null, height: 20, row: null});
  assert.equal(b._wbHistoryPending.length, 0);
  assert.equal(b._wbHistoryFilling, true);
  cost.clear(); h.keepEvents.length = 0;
  h.stepFrame();
  for (const history of histories) {
    assert.equal(history.querySelectorAll('.timeline-row').length, 4, 'both histories admit in the same frame');
    assert.equal(history._wbHistoryPending.length, 0);
  }
  const firstInsert = cost.trace.findIndex(e => e[0] === 'insert');
  assert.ok(firstInsert >= 0);
  assert.equal(cost.trace.slice(0, firstInsert).filter(e => e[0] === 'capture').length, 2,
    'one admission transaction captures both anchors before inserting either history');
  const firstRead = cost.trace.findIndex((e, i) => i > firstInsert && e[0] === 'read');
  assert.equal(new Set(cost.trace.slice(firstInsert, firstRead)
    .filter(e => e[0] === 'insert').map(e => e[1].closest('.wb-history'))).size, 2,
    'both histories insert before the shared measurement phase');
  assert.equal(h.keepEvents.filter(e => e.type === 'start').length, 2);
  assert.equal(h.keepEvents.filter(e => e.type === 'apply').length, 2);
});

test('scheduler job failures surface even when the stream watchdog clock is parked', () => {
  const h = createHarness();
  h.window.wsReadPhase(() => { throw Error('rolling sentinel'); });
  assert.throws(() => h.stepFrame(), /rolling sentinel/);
});

test('complete cached history waits for reveal and reserves the new live height on the next lazy restore', () => {
  const h = createHarness(), history = h.window.wbHistory, cost = instrument(h);
  const html = topicHtml('cached', {noGap: true, anchor: 2}).replace(rowHtml(2), makeRowsRange(1, 2, 210));
  const first = h.mount(html);
  h.seenMap.set(first.querySelector('.topic'), {visible: true});
  history.init(first);
  h.stepFrame();
  const saved = history.capture(first);
  assert.equal(first.querySelector('.wb-history')._wbHistoryHeight, 420);

  const board = h.mount(html), topic = board.querySelector('.topic'), host = topic.querySelector('.wb-history');
  const live = host.querySelector('.history-live'), scheduler = h.window.wsLayoutScheduler;
  // Serialized segments carry the pending marker, never the old dimensions.
  host._wbCachedHeightPending = true;
  h.seenMap.set(topic, {visible: false});
  cost.clear();
  history.init(topic);
  history.restore(topic, saved);
  assert.equal(cost.trace.length, 0, 'no nested keep or geometry on insertion');
  assert.equal(scheduler.pending().reads, 1);
  h.stepFrame();
  assert.equal(host._wbHistoryFilling, false);
  assert.equal(host._wbCachedHeightPending, true);
  assert.deepEqual(cost.trace.map(e => e[1].id), ['bcol'], 'only the scroll clip was sampled');
  const watch = h.watches.find(w => !w.unwatched && w.node === topic && w.opt.margin === '800px');
  assert.ok(watch);
  assert.equal(h.rafQueue.size, 0);

  live._rectHeight = 316.25;
  h.seenMap.set(topic, {visible: true});
  cost.clear();
  watch.opt.onChange({visible: true});
  assert.equal(scheduler.pending().reads, 1, 'reveal alone requests the deferred measurement');
  history.init(topic);
  assert.equal(cost.trace.length, 0);
  assert.equal(scheduler.pending().reads, 1, 'reveal and rebinding share a read');
  h.stepFrame();
  assert.deepEqual(cost.trace.filter(e => e[1] === live).map(e => e[2]), ['read']);
  assert.equal(cost.measured.size, 0, 'no row fill for a complete segment');
  assert.equal(host._wbHistoryHeight, 317);
  assert.equal(host._wbCachedHeightPending, false);
  assert.equal(h.requests.length, 0);
  assert.equal(h.rafQueue.size, 0);
  assert.ok(watch.unwatched);

  const lazy = h.mount(topicHtml('cached', {lazy: true, anchor: 2}));
  history.restore(lazy, saved);
  const shell = lazy.querySelector('.history-live');
  assert.equal(shell.style.minHeight, '317px');
  assert.equal(shell.getAttribute('data-wb-reserved-h'), '317');
  history.reset();
});

for (const outcome of ['fill', 'detach', 'reset']) {
  test('skipped cached gap resumes a single folded probe on unskip then ' + outcome, () => {
    const h = createHarness(), history = h.window.wbHistory, cost = instrument(h);
    const topic = h.mount(topicHtml('fold', {gapRows: makeRowsRange(1, 12, 100), gapCount: 12, anchor: 13})
      .replace(rowHtml(13), foldedRow(13))).querySelector('.topic');
    const host = topic.querySelector('.wb-history'), live = host.querySelector('.history-live');
    const row = live.querySelector('.timeline-row'), scheduler = h.window.wsLayoutScheduler;
    let skipped = true;
    live.checkVisibility = opt => !opt.contentVisibilityAuto || !skipped;
    host._wbCachedHeightPending = true;
    history.restore(topic, [{key: 'fold', rows: ['e13']}]);
    h.stepFrame();
    assert.equal(cost.trace.length, 0, 'no geometry under content-visibility lock');
    assert.equal(host._wbHistoryFilling, true);
    assert.equal(host._wbCachedHeightPending, true);
    assert.equal(h.watches.some(w => w.node === row), false);
    assert.equal(h.rafQueue.size, 0, 'no polling for layout');
    const notify = () => h.dispatchDoc('contentvisibilityautostatechange', {target: topic, skipped});
    notify();
    assert.equal(h.rafQueue.size, 0);
    skipped = false;
    notify();
    notify();
    assert.equal(scheduler.pending().reads, 1);
    assert.equal(cost.trace.length, 0, 'unskip queues work without reading');
    h.stepFrame();
    for (const target of [live, row, h.defaultScroller]) {
      assert.deepEqual(cost.trace.filter(e => e[1] === target).map(e => e[2]), ['read']);
    }
    assert.equal(host._wbCachedHeightPending, false);
    assert.ok(h.watches.some(w => w.node === row && !w.unwatched));
    const probe = h.document.body.querySelector('.history-live');
    assert.ok(probe && probe.inert && probe.querySelector('details').open);
    assert.equal(row.querySelector('details').open, false, 'live disclosure stays closed');
    assert.equal(live.querySelectorAll('.timeline-row').length, 1);
    assert.equal(scheduler.pending().reads, 1, 'probe measures in the following frame');
    cost.clear();
    if (outcome === 'detach') { topic.remove(); history.sweep(); }
    if (outcome === 'reset') history.reset();
    if (outcome === 'fill') {
      const copy = probe.querySelector('.timeline-row');
      h.stepFrame();
      assert.deepEqual(cost.trace.filter(e => e[1] === copy).map(e => e[2]), ['read']);
      assert.equal(row._wbFullH.h, 100);
      assert.equal(h.document.body.children.length, 0, 'probe removed in the measurement frame');
      if (host._wbHistoryFilling) h.stepFrame();
      assert.equal(row.querySelector('details').open, false);
      assert.deepEqual(Array.from(live.querySelectorAll('.timeline-row'), n => n.getAttribute('data-row')),
        Array.from({length: 10}, (_, i) => 'e' + (4 + i)), 'expanded height sets the whole-row cut');
      assert.equal(host._wbHistoryFilling, false);
      h.stepFrame();
    } else {
      notify();
      h.stepFrame();
      assert.equal(cost.trace.length, 0);
      assert.ok(h.watches.every(w => w.unwatched));
      assert.equal(live.querySelectorAll('.timeline-row').length, 1);
    }
    assert.equal(h.document.body.children.length, 0);
    assert.equal(scheduler.residency().keys, 0);
    assert.equal(h.rafQueue.size, 0);
  });
}
