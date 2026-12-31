const test = require('node:test');
const assert = require('node:assert/strict');
const {
  makeEl, makeTopic, makeCard, loadVirtualWorld, retainedTopic, savedCardsFilter,
  observedBoard, loadStream, appendHistory, observeWalks,
} = require('./board-virtualize-harness.cjs');

function boardSelection() {
  const frames = new Set();
  let env = null;
  function selectedFrame(f) {
    for (const ref of frames) {
      const current = ref.deref();
      if (!current || current.isConnected === false) frames.delete(ref);
      else if (f === current) return ref;
    }
    return null;
  }
  function frameIn(root) {
    for (const ref of frames) {
      const current = ref.deref();
      if (!current || current.isConnected === false) frames.delete(ref);
      else if (root.contains(current)) return true;
    }
    return false;
  }
  return {
    bind(context) { env = context; },
    frameActive(f) { return !!selectedFrame(f); },
    frameIn,
    activeIn(root) { return frameIn(root); },
    report(f, text) {
      const previous = selectedFrame(f);
      if (!!previous === !!text) return;
      if (previous) frames.delete(previous);
      else frames.add(new WeakRef(f));
      if (env && env.WsBoardVirtual) env.WsBoardVirtual.markExemptDirty(f);
      if (env && env.frameCapSchedule) env.frameCapSchedule();
      if (previous && env && env.boardSelectionReleased) env.boardSelectionReleased(f);
    },
    dispose(f) {
      const ref = selectedFrame(f);
      if (ref) frames.delete(ref);
    },
  };
}

test('BoardViewport model computes visibleRange and mountRange from scrollTop and viewH without selection input', () => {
  const { ctx } = loadVirtualWorld();
  const m = ctx.createBoardViewportModel();
  const keys = Array.from({ length: 12 }, (_, i) => `t:t${i}`);
  m.setItems(keys, () => 300);
  m.setLayout({ boardOriginY: 0, topPadding: 0, bottomPadding: 48, moreHeight: 0, moreVisible: false, railInset: 0, viewH: 600 });

  const v0 = m.visibleRange(0, 600, 0);
  assert.equal(v0.start, 0);
  assert.ok(v0.end >= 1 && v0.end <= 2);
  const m0 = m.mountRange(0, 600, 0, -1);
  assert.equal(m0.start, 0);
  assert.ok(m0.end >= v0.end && m0.end < 11, 'mounted range covers viewport + overscan band without mounting all 12');

  const top6 = m.cardY(6);
  const v6 = m.visibleRange(top6, 600, 0);
  assert.equal(v6.start, 6);
  const m6 = m.mountRange(top6, 600, m0.start, m0.end);
  assert.ok(m6.start <= 6 && m6.end >= 7, 'mounted range shifts to cover scrolled viewport');
  assert.ok(m6.start > 0, 'far above slots leave mounted range');
});

test('WsBoardVirtual.reconcile strictly exempts bcards, docked, overview-live, maximized, terminals, active edits, and held selections', () => {
  let selectedFrame = null;
  const nodes = [
    makeTopic('active'),
    makeTopic('near1'),
    makeTopic('near2'),
    makeCard('term-1', 'terminal'),
    (() => { const n = makeTopic('docked'); n.setAttribute('data-test-docked', '1'); return n; })(),
    (() => { const n = makeTopic('ov'); n.setAttribute('data-overview-live', '1'); return n; })(),
    (() => { const n = makeTopic('max'); n.setAttribute('data-max', '1'); return n; })(),
    makeTopic('pty', { withTerm: true }),
    (() => { const n = makeTopic('edit'); const ta = makeEl('textarea'); ta.value = 'draft'; n.appendChild(ta); return n; })(),
    (() => { const n = makeTopic('sel'); const f = makeEl('iframe', { class: 'doc-frame' }); selectedFrame = f; n.appendChild(f); return n; })(),
    makeTopic('far-normal'),
  ];
  const selection = boardSelection();
  const { ctx } = loadVirtualWorld(nodes, false, { ctx: { WsBoardSelection: selection } });
  selection.bind(ctx);
  selection.report(selectedFrame, 'selected');
  ctx.WsBoardVirtual.reconcile({ nearSet: new Set(nodes.slice(0, 3)), full: true });
  for (let i = 0; i < 10; i++) assert.equal(nodes[i].hasAttribute('data-wb-virtual'), false, `exempt or near slot ${i} stays hydrated`);
  assert.equal(nodes[10].hasAttribute('data-wb-virtual'), true, 'far normal topic collapses');
  assert.equal(selection.frameActive(selectedFrame), true);
  assert.equal(selection.activeIn(nodes[9]), true);
  selection.report(selectedFrame, '');
  ctx.WsBoardVirtual.reconcile({ nearSet: new Set(nodes.slice(0, 3)), full: true });
  assert.equal(nodes[9].hasAttribute('data-wb-virtual'), true, 'released selection lets the offscreen topic collapse');
});

test('WsBoardVirtual.reconcile defers during scrubbing and hydrates all when unbounded', () => {
  const nodes = Array.from({ length: 6 }, (_, i) => makeTopic(`t${i}`));
  const { ctx } = loadVirtualWorld(nodes);
  ctx.WsBoardVirtual.reconcile({ nearSet: new Set(nodes.slice(0, 2)), full: true });
  assert.equal(nodes[5].hasAttribute('data-wb-virtual'), true);

  ctx.dialScrubbing = true;
  assert.equal(ctx.WsBoardVirtual.reconcile({ nearSet: new Set(nodes.slice(4, 6)), full: true }), false);
  assert.equal(nodes[5].hasAttribute('data-wb-virtual'), true, 'reconcile deferred while dialScrubbing');
  ctx.dialScrubbing = false;

  ctx.anchorSized.bounded = false;
  ctx.WsBoardVirtual.reconcile({ full: true });
  for (const n of nodes) assert.equal(n.hasAttribute('data-wb-virtual'), false, 'unbounded hydrates all topics');
});

test('virtualCollapse, virtualStashUpdate, and virtualHydrate preserve details[open], history, scrollTop, and reconcile stashed revisions', () => {
  const nodes = [
    makeCard('term-1', 'terminal'),
    ...Array.from({ length: 8 }, (_, i) => makeTopic(`t${i}`, { detailOpen: i === 6 })),
  ];
  const { ctx, calls } = loadVirtualWorld(nodes);
  const near = idx => new Set(nodes.slice(Math.max(0, idx - 2), Math.min(nodes.length, idx + 3)));
  ctx.anchorMark(nodes[0]);
  ctx.WsBoardVirtual.reconcile({ nearSet: near(0), full: true }); // slots 0..2 near, slots 3..8 far

  // .bcard at slot 0 is never collapsed; topics t0, t1 (slots 1, 2) stay hydrated; t2..t7 (slots 3..8) collapse.
  assert.equal(nodes[0].hasAttribute('data-wb-virtual'), false);
  assert.equal(nodes[1].hasAttribute('data-wb-virtual'), false);
  assert.equal(nodes[2].hasAttribute('data-wb-virtual'), false);
  assert.equal(nodes[3].hasAttribute('data-wb-virtual'), true);
  assert.equal(nodes[7].hasAttribute('data-wb-virtual'), true); // t6
  assert.equal(nodes[7].children.length, 1, 'collapsed far topic keeps only .tophead');
  assert.equal(nodes[7].children[0].className, 'tophead');

  // Stash an incoming server revision v2 for collapsed far topic t6.
  const incomingV2 = makeTopic('t6', { rev: 'v2', detailOpen: false });
  const stashed = ctx.virtualStashUpdate(nodes[7], incomingV2);
  assert.equal(stashed, true);
  assert.equal(ctx.WsBoardVirtual.hasStashed('t6'), true);
  assert.equal(nodes[7].children.length, 1, 'stashed update does not mount body while collapsed');
  assert.equal(nodes[7].children[0].getAttribute('data-rev'), 'v2', '.tophead updated in place');
  assert.equal(nodes[7].getAttribute('data-th'), 'v2', 'data-th updated in place');

  // Re-entering window (t6) hydrates stashed revision v2 and restores details[open] + history + answers.
  ctx.anchorMark(nodes[7]);
  ctx.WsBoardVirtual.reconcile({ nearSet: near(7), leaving: near(0) });
  assert.equal(nodes[7].hasAttribute('data-wb-virtual'), false);
  assert.equal(ctx.WsBoardVirtual.hasStashed('t6'), false);
  assert.equal(nodes[7].children.length, 2, 'body mounted on hydrate');
  assert.equal(nodes[7].children[1].getAttribute('data-rev'), 'v2', 'hydrated body is latest stashed revision v2');
  const det = nodes[7].querySelector('details');
  assert.equal(det.open, true, 'details[open] preserved across collapse -> stashed revision -> hydrate');
  assert.ok(calls.restoredHistory.some(x => x.topic === 't6' && x.hist[0].rows.length === 2), 'wbHistory.restore called with captured rows');
  assert.ok(calls.answersWritten.some(x => x.topic === 't6' && x.answers['ans-t6'] === 'draft-1'), 'answers restored');

  // Now t0 and t1 (slots 1, 2) are far from slot 7 and should be collapsed, while .bcard at slot 0 remains exempt!
  assert.equal(nodes[0].hasAttribute('data-wb-virtual'), false, '.bcard remains strictly exempt when far');
  assert.equal(nodes[1].hasAttribute('data-wb-virtual'), true, 'far topic t0 collapsed after moving to t6');
  assert.equal(nodes[2].hasAttribute('data-wb-virtual'), true, 'far topic t1 collapsed after moving to t6');
});

test('virtualCollapse releases only removed children before storing and tolerates older history hosts', () => {
  for (const hook of ['present', 'missing-method', 'missing-host']) {
    const sec = makeTopic('pending', { withAsk: true });
    const { ctx } = loadVirtualWorld([sec]);
    const [head, body, ask] = sec.children;
    const released = [];
    if (hook === 'present') ctx.wbHistory.releasePending = child => {
      assert.equal(child.parentNode, null, 'hook sees the removed child');
      assert.equal(ctx.virtualStore.has('pending'), false, 'cleanup precedes storage');
      released.push(child);
    };
    if (hook === 'missing-host') delete ctx.wbHistory;
    assert.equal(ctx.virtualCollapse(sec), true);
    assert.deepEqual(sec.children, [head, ask], 'ask-item child stays attached');
    assert.deepEqual(released, hook === 'present' ? [body] : []);
    assert.equal(ctx.virtualStore.get('pending').children, null);
    assert.equal(ctx.virtualStore.get('pending').stashed, null);
    assert.equal(ctx.virtualHydrate(sec), true);
    assert.equal(body.parentNode, null, 'removed DOM is discarded');
    assert.equal(sec.children[1].className, 'tdoc');
    assert.equal(sec.children[2], ask, 'kept ask stays in exact order');
  }
});

// Server order of an open topic, with the pager's client-only bar added per case.
function pagedTopic() {
  const sec = makeTopic('paged', { withAsk: true });
  sec.insertBefore(makeEl('div', { class: 'topic-stream' }), sec.querySelector('.wb-asks'));
  sec.appendChild(makeEl('div', { class: 'wb-treply' }));
  return sec;
}
const pagerBar = () => makeEl('div', { class: 'wb-pg-bar wb-pg-ui' });
const classOrder = sec => sec.children.map(n => n.className);

test('a pager bar inserted while a topic is collapsed keeps the composer below the open asks on hydrate', () => {
  for (const bars of [1, 2]) {
    const sec = pagedTopic();
    const { ctx } = loadVirtualWorld([sec]);
    assert.equal(ctx.virtualCollapse(sec), true);
    const asks = sec.querySelector('.wb-asks');
    const added = Array.from({ length: bars }, () => sec.insertBefore(pagerBar(), asks));
    assert.equal(ctx.virtualHydrate(sec), true);
    assert.deepEqual(classOrder(sec), [
      'tophead', 'tdoc', 'topic-stream', ...added.map(n => n.className), 'tbody wb-asks', 'wb-treply',
    ], `${bars} bar(s)`);
    assert.equal(asks.previousSibling, added[bars - 1], 'the bar stays adjacent to the asks');
  }
});

test('a pager bar present at collapse stays unserialized and hydrates in order when kept, removed or shifted', () => {
  const body = ['tdoc', 'topic-stream'];
  for (const [change, want] of [
    ['kept', ['tophead', ...body, 'wb-pg-bar wb-pg-ui', 'tbody wb-asks', 'wb-treply']],
    ['removed', ['tophead', ...body, 'tbody wb-asks', 'wb-treply']],
    ['shifted', ['tophead', ...body, 'tbody wb-asks', 'wb-pg-bar wb-pg-ui', 'wb-treply']],
  ]) {
    const sec = pagedTopic();
    const bar = sec.insertBefore(pagerBar(), sec.querySelector('.wb-asks'));
    const { ctx } = loadVirtualWorld([sec]);
    assert.equal(ctx.virtualCollapse(sec), true);
    assert.equal(bar.parentNode, sec, 'the client-only bar is retained');
    if (change === 'removed') bar.remove();
    if (change === 'shifted') sec.appendChild(bar);
    assert.equal(ctx.virtualHydrate(sec), true);
    assert.deepEqual(classOrder(sec), want, change);
    assert.equal(sec.querySelectorAll('.wb-pg-ui').length, change === 'removed' ? 0 : 1, 'no orphan clone');
  }
});

function latestFooter(sec) {
  const bar = sec.appendChild(pagerBar());
  const end = sec.appendChild(makeEl('div', { class: 'wb-pg-end wb-pg-ui' }));
  return { bar, end };
}

test('hydration inserts all trailing segments before the live footer without a kept successor', () => {
  const sec = makeTopic('latest');
  sec.setAttribute('data-latest-message-entry', 'e8');
  sec.appendChild(makeEl('div', { class: 'topic-stream' }, [makeEl('article', { id: 'e8' })]));
  const { bar, end } = latestFooter(sec);
  const { ctx } = loadVirtualWorld([sec]);
  assert.equal(ctx.virtualCollapse(sec), true);
  assert.deepEqual(classOrder(sec), ['tophead', bar.className, end.className]);
  const { segments } = ctx.boardBodyCache.get('latest');
  assert.equal(segments.length, 2);
  for (const segment of segments) assert.doesNotMatch(segment.html, /wb-pg-ui/);

  // Inspect immediately, before any observer can reposition the footer.
  assert.equal(ctx.virtualHydrate(sec), true);
  assert.deepEqual(classOrder(sec), ['tophead', 'tdoc', 'topic-stream', bar.className, end.className]);
  assert.equal(sec.children[3], bar);
  assert.equal(sec.children[4], end);
  assert.equal(sec.getAttribute('data-latest-message-entry'), 'e8');
});

test('full stashes replace and clear the latest target without restoring client footer copies', () => {
  for (const target of ['e9', null]) {
    const sec = makeTopic('latest');
    sec.setAttribute('data-latest-message-entry', 'e8');
    const { bar, end } = latestFooter(sec);
    const { ctx } = loadVirtualWorld([sec]);
    ctx.virtualIsNearNode = () => false;
    assert.equal(ctx.virtualCollapse(sec), true);
    const incoming = makeTopic('latest', { rev: 'v2' });
    if (target) incoming.setAttribute('data-latest-message-entry', target);
    assert.equal(ctx.virtualStashUpdate(sec, incoming), true);
    assert.equal(sec.getAttribute('data-latest-message-entry'), target);
    assert.equal(bar.parentNode, null);
    assert.equal(end.parentNode, null);
    const cached = ctx.boardBodyCache.get('latest');
    assert.equal(cached.isFullSection, true);
    assert.doesNotMatch(cached.html, /wb-pg-ui/);
    assert.equal(ctx.virtualHydrate(sec), true);
    assert.equal(sec.getAttribute('data-latest-message-entry'), target);
    assert.equal(sec.querySelector('.tdoc').getAttribute('data-rev'), 'v2');
    assert.equal(sec.querySelectorAll('.wb-pg-ui').length, 0);
  }
});

test('virtualStore LRU evicts scalar state, routes stubs and restores through the install path', () => {
  const nodes = Array.from({length: 23}, (_, i) => makeTopic('lru' + i));
  const {ctx, calls} = loadVirtualWorld(nodes);
  ctx.virtualIsNearNode = () => false; // This test exercises the idle LRU only.
  for (let i=0; i<20; i++) ctx.virtualCollapse(nodes[i], null, {preScrollTop: 77});
  // Refresh the oldest record with a stream stash.
  ctx.virtualStashUpdate(nodes[0], makeTopic('lru0'));
  const old = ctx.virtualStore.get('lru1');
  old.history = [{node: nodes[1]}];
  ctx.virtualCollapse(nodes[20]);
  assert.equal(ctx.virtualStore.size, 20);
  assert.equal(ctx.virtualStore.has('lru1'), false);
  const meta = ctx.virtualEvictedMeta.get('lru1');
  assert.equal(meta.scrollTop, 77);
  assert.equal(meta.hash, 'v1');
  assert.equal(meta.history, null, 'node-bearing history is discarded');
  assert.equal(old.children, null);
  assert.equal(old.stashed, null);
  assert.equal(nodes[1].childNodes.length, 1);
  let wanted = null;
  ctx.boardStubWant = s => { wanted = s; };
  ctx.virtualHydrate(nodes[1]);
  assert.equal(wanted, nodes[1]);
  ctx.virtualInstallStub('lru1', makeTopic('lru1'));
  assert.equal(ctx.virtualEvictedMeta.has('lru1'), false);
  const rec = ctx.virtualStore.get('lru1');
  for (const key of ['answers','scrollTop','openDetails','frameH']) assert.deepEqual(rec[key], meta[key]);
  ctx.virtualHydrate(nodes[1], {immediate:true});
  assert.equal(nodes[1].scrollTop, 77);
  assert.ok(calls.answersWritten.some(x => x.topic === 'lru1'));
  ctx.virtualReset();
  assert.equal(ctx.virtualStore.size, 0);
  assert.equal(ctx.virtualEvictedMeta.size, 0);
});

test('virtualStore LRU preserves ask and item-exempt records, including protected overflow', () => {
  const nodes = Array.from({length: 22}, (_, i) => makeTopic('safe' + i, {withAsk: i === 0}));
  const {ctx} = loadVirtualWorld(nodes);
  for (const n of nodes) ctx.virtualCollapse(n);
  assert.ok(ctx.virtualStore.has('safe0'));
  nodes[1].setAttribute('data-test-docked', '1');
  // Install records as protected to exercise the soft cap.
  for (const n of nodes) {
    n.setAttribute('data-test-docked', '1');
    ctx.virtualInstallStub(n.getAttribute('data-topic'), makeTopic(n.getAttribute('data-topic')));
  }
  assert.equal(ctx.virtualStore.size, 22);
  assert.ok(ctx.virtualStore.has('safe1'));
});

test('target holds protect only the selected record and release idempotently', () => {
  const nodes = Array.from({length: 24}, (_, i) => makeTopic('search' + i, {withAsk: i === 0}));
  const {ctx} = loadVirtualWorld(nodes);
  ctx.virtualIsNearNode = () => false;
  const release = ctx.WsBoardVirtual.holdTarget('search2');
  nodes[1].setAttribute('data-test-docked', '1');
  for (const n of nodes) ctx.virtualCollapse(n);
  assert.equal(nodes[2].hasAttribute('data-wb-virtual'), false, 'selected target remains mounted during pressure');
  assert.ok(ctx.virtualEvictedMeta.has('search3'), 'unrelated oldest record is reclaimed during navigation');
  release(); release();
  assert.ok(ctx.virtualStore.has('search0'), 'ask-held body survives');
  assert.equal(nodes[1].hasAttribute('data-wb-virtual'), false, 'docked body remains live');
  for (const n of nodes) {
    n.setAttribute('data-test-docked', '1');
    ctx.virtualInstallStub(n.getAttribute('data-topic'), makeTopic(n.getAttribute('data-topic')));
  }
  assert.equal(ctx.virtualStore.size, 24, 'protected overflow survives');
});


test('idle LRU excludes protected, wanted, hydrating, mounted and newly inserted records', () => {
  const nodes = Array.from({length: 48}, (_, i) => makeTopic('protected' + i, {withAsk: i < 21}));
  const {ctx} = loadVirtualWorld(nodes);
  ctx.virtualIsNearNode = () => false;
  for (const n of nodes.slice(0, 21)) ctx.virtualCollapse(n);
  // A wanted topic can fill despite more protected bodies than the old cap.
  const wanted = nodes[21], key = 'protected21';
  wanted.setAttribute('data-wb-virtual', '1');
  ctx.stubState = {want: new Set([key]), mount: []};
  ctx.virtualInstallStub(key, makeTopic(key));
  assert.equal(ctx.virtualStore.has(key), true);
  assert.equal(ctx.virtualHydrate(wanted), true);
  assert.equal(wanted.hasAttribute('data-wb-virtual'), false);
  assert.equal(wanted.children.length, 2);
  assert.equal(ctx.stubState.want.has(key), false);
  for (const n of nodes.slice(22, 45)) ctx.virtualCollapse(n);
  // Keep older bodies via each independent working-set owner.
  ctx.stubState.want.add('protected25');
  ctx.stubState.mount.push(nodes[26]);
  ctx.virtualHydrating = nodes[27];
  ctx.virtualIsNearNode = n => n === nodes[28];
  // A retained record must also survive when its section is already mounted.
  nodes[29].removeAttribute('data-wb-virtual');
  ctx.virtualCollapse(nodes[45]);
  ctx.virtualCollapse(nodes[46]);
  ctx.virtualCollapse(nodes[47]);
  for (const i of [25, 26, 27, 28, 29, 47]) assert.ok(ctx.virtualStore.has('protected' + i), 'protected record ' + i);
  for (let i = 0; i < 21; i++) assert.ok(ctx.virtualStore.has('protected' + i));
  assert.ok(ctx.virtualEvictedMeta.size > 0, 'idle bodies still reclaim');
});

test('historical answer rows do not protect idle bodies forever; live ask stacks and metadata do', () => {
  const nodes = Array.from({length: 25}, (_, i) => makeTopic('history' + i));
  nodes[0].appendChild(makeEl('div', {class:'card policy', id:'item-100'}));
  nodes[1].setAttribute('data-open-asks', 'true');
  nodes[2].appendChild(makeEl('div', {class:'wb-asks'}));
  const {ctx} = loadVirtualWorld(nodes);
  ctx.virtualIsNearNode = () => false;
  for (const n of nodes) ctx.virtualCollapse(n);
  assert.equal(ctx.virtualEvictedMeta.has('history0'), true, 'history-only body is evictable');
  assert.equal(ctx.virtualStore.has('history1'), true, 'open ask metadata protects even an empty stack');
  assert.equal(ctx.virtualStore.has('history2'), true, 'live controls protect their detached body');
  assert.equal(ctx.virtualStore.size, 22);
});

test('typing inside a focus-ime leased topic skips lease rescans; focus moves still refresh', () => {
  const ta = makeEl('textarea');
  const edit = makeTopic('edit');
  edit.appendChild(ta);
  const nodes = [makeTopic('near'), edit, makeTopic('pty', { withTerm: true }), makeTopic('far')];
  const listeners = {};
  const { ctx } = loadVirtualWorld(nodes, true, {
    ctx: { wsWritePhase: fn => fn() },
    doc: { addEventListener(type, fn) { (listeners[type] = listeners[type] || []).push(fn); } },
  });
  const fire = (type, target) => (listeners[type] || []).forEach(fn => fn({ type, target }));
  ctx.doc.activeElement = ta;
  ctx.WsBoardVirtual.reconcile({ nearSet: new Set([nodes[0]]), full: true });
  assert.equal(edit.hasAttribute('data-wb-virtual'), false, 'focused topic stays exempt');
  const ledger = ctx.wsResidencyLedger;
  const sync = ledger.syncOwnerLeases;
  const synced = [];
  ledger.syncOwnerLeases = (owner, surface, specs) => { synced.push(owner); return sync(owner, surface, specs); };

  for (let i = 0; i < 3; i++) {
    fire('input', ta);
    fire('selectionchange', ctx.doc);
  }
  assert.deepEqual(synced, [], 'keystrokes in the leased editor rescan nothing');

  fire('compositionstart', ta);
  assert.deepEqual(synced, ['topic:edit'], 'composition boundaries still refresh');
  fire('compositionend', ta);
  synced.length = 0;

  ctx.doc.activeElement = null;
  fire('focusout', ta);
  assert.ok(synced.includes('topic:edit'), 'leaving the editor refreshes the lease');
  synced.length = 0;
  fire('selectionchange', ctx.doc);
  assert.ok(synced.length > 0, 'unfocused selection changes rescan exempt topics again');
});

test('500-topic full reconcile counts retained heads and protected bodies with bounded full traversals', () => {
  const nodes = Array.from({ length: 500 }, (_, i) => retainedTopic(`t${i}`, i === 490 || i === 491));
  nodes[50].setAttribute('data-test-docked', '1');
  nodes[300].setAttribute('data-test-docked', '1');
  const { ctx, board } = loadVirtualWorld(nodes, true);
  // Keep the fixture's repeated LRU lookups independent of fake DOM traversal cost.
  const byName = new Map(nodes.map(n => [ctx.topicKey(n), n]));
  const query = board.querySelector;
  board.querySelector = sel => {
    const match = /^section\.topic\[data-topic="([^"]+)"\]$/.exec(sel);
    return match ? byName.get(match[1]) || null : query(sel);
  };
  const ledger = ctx.wsResidencyLedger;
  const origCount = ledger.countDomNodes;
  let countCalls = 0;
  ledger.countDomNodes = n => { countCalls++; return origCount(n); };

  const nearSet = new Set(nodes.slice(0, 3));
  ctx.WsBoardVirtual.reconcile({ nearSet, full: true, cold: true });

  assert.ok(countCalls <= nearSet.size + 2, `countDomNodes bounded during 500-topic reconcile, got ${countCalls}`);
  assert.equal(nodes[0].hasAttribute('data-wb-virtual'), false, 'near topic stays hydrated');
  assert.equal(nodes[10].hasAttribute('data-wb-virtual'), true, 'ordinary off-screen topic collapses');
  assert.equal(nodes[499].hasAttribute('data-wb-virtual'), true, 'far off-screen topic collapses');
  assert.equal(nodes[50].hasAttribute('data-wb-virtual'), false, 'docked off-screen topic stays hydrated');
  assert.equal(nodes[300].hasAttribute('data-wb-virtual'), false, 'second docked off-screen topic stays hydrated');
  assert.equal(ledger.hasLease('topic:t50', 'docked'), true, 'docked off-screen topic holds ledger lease');
  assert.equal(ledger.hasLease('topic:t300', 'docked'), true, 'second docked off-screen topic holds ledger lease');

  assert.equal(origCount(nodes[10]), 8, 'retained text and template children count, the fragment does not');
  assert.equal(origCount(nodes[50]), 10, 'protected body adds the document and details');
  for (const n of nodes) {
    const key = ctx.topicKey(n);
    assert.equal(ledger.surfaceItemNodes('board', key), origCount(n), key);
  }
  for (const i of [490, 491]) assert.equal(nodes[i].hasAttribute('data-wb-stub'), true);
  const snapshot = ledger.snapshot();
  assert.equal(snapshot.connectedNodes.board, origCount(nodes));
  assert.equal(snapshot.protectedResidency.nodes, origCount([nodes[50], nodes[300]]));
  assert.equal(snapshot.protectedResidency.leases.find(l => l.owner === 'topic:t50').nodes, origCount(nodes[50]));

  // Delta reconcile must not unconditionally invalidate memoized counts on hydrated near cards.
  ctx.virtualDescribeNode(nodes[2]);
  const afterNearDescribe = countCalls;
  ctx.WsBoardVirtual.reconcile({ nearSet: new Set(nodes.slice(1, 4)), leaving: new Set([nodes[0]]) });
  ctx.WsBoardVirtual.reconcile({ nearSet: new Set(nodes.slice(2, 5)), leaving: new Set([nodes[1]]) });
  const beforeMemoCheck = countCalls;
  ctx.virtualDescribeNode(nodes[2]);
  assert.equal(countCalls, beforeMemoCheck, 'delta reconcile preserves the keyed count for a hydrated near card');
  assert.ok(afterNearDescribe >= 1);

  assert.equal(ledger.canAutoExpand('board'), true);
  ledger.configure({ connectedNodes: origCount(nodes) - 1 });
  assert.equal(ledger.canAutoExpand('board'), false, 'retained heads exhaust the connected node budget');
});

test('prune and reset release server stubs even when no body ever entered the store', () => {
  const removed = retainedTopic('removed', true), kept = retainedTopic('kept', true);
  for (const n of [removed, kept]) n.setAttribute('data-open-asks', 'true');
  const { ctx, board } = loadVirtualWorld([removed, kept], true);
  const ledger = ctx.wsResidencyLedger;
  ctx.WsBoardVirtual.reconcile({ nearSet: new Set(), full: true });
  assert.equal(ctx.virtualStore.size, 0);
  assert.equal(ctx.virtualEvictedMeta.size, 0);
  for (const n of [removed, kept]) {
    assert.equal(ledger.surfaceItemNodes('board', ctx.topicKey(n)), ledger.countDomNodes(n));
    assert.equal(ledger.hasLease('topic:' + ctx.topicKey(n), 'open-ask'), true);
  }

  board.removeChild(removed);
  removed.isConnected = false;
  ctx.WsBoardVirtual.prune();
  assert.equal(ledger.surfaceItemNodes('board', 'removed'), 0);
  assert.equal(ledger.hasLease('topic:removed', 'open-ask'), false);
  assert.equal(ledger.snapshot().connectedNodes.board, ledger.countDomNodes(kept));
  assert.equal(ledger.hasLease('topic:kept', 'open-ask'), true);
  ctx.virtualReset();
  assert.equal(ledger.snapshot().connectedNodes.board, 0);
  assert.equal(ledger.snapshot().protectedResidency.leaseCount, 0);
});

test('full reconcile counts newly inserted stubs and same-key replacements at the same revision', () => {
  const original = retainedTopic('one', true);
  const { ctx, board } = loadVirtualWorld([original], true);
  const ledger = ctx.wsResidencyLedger;
  const reconcile = () => ctx.WsBoardVirtual.reconcile({ nearSet: new Set(), full: true });
  reconcile();
  assert.equal(ledger.surfaceItemNodes('board', 'one'), ledger.countDomNodes(original));
  const replacement = retainedTopic('one', true), inserted = retainedTopic('two', true);
  replacement.firstElementChild.appendChild(makeEl('i'));
  board.replaceChild(replacement, original);
  original.isConnected = false;
  board.appendChild(inserted);
  reconcile();
  assert.equal(ledger.surfaceItemNodes('board', 'one'), ledger.countDomNodes(replacement));
  assert.equal(ledger.surfaceItemNodes('board', 'two'), ledger.countDomNodes(inserted));
  assert.equal(ledger.snapshot().connectedNodes.board, ledger.countDomNodes([replacement, inserted]));
});

test('prune keeps a counted topic and its lease after it moves into a docked pane', () => {
  const topic = retainedTopic('moved');
  const { ctx, board } = loadVirtualWorld([topic], true);
  const ledger = ctx.wsResidencyLedger;
  ctx.WsBoardVirtual.reconcile({ nearSet: new Set([topic]), full: true });
  const nodes = ledger.countDomNodes(topic);
  assert.equal(ledger.surfaceItemNodes('board', 'moved'), nodes);
  const pane = ctx.doc.body.appendChild(makeEl('div', { class: 'gal-pane' }));
  pane.appendChild(topic);
  assert.equal(board.contains(topic), false);
  ctx.WsCards.isDocked = n => pane.contains(n);
  ctx.WsCards.docked = () => pane.children;
  ctx.virtualDescribeNode(topic);
  assert.equal(ledger.hasLease('topic:moved', 'docked'), true);
  ctx.WsBoardVirtual.prune();
  assert.equal(ledger.surfaceItemNodes('board', 'moved'), nodes);
  assert.equal(ledger.hasLease('topic:moved', 'docked'), true);
  assert.equal(ledger.snapshot().protectedResidency.nodes, nodes);
});

test('stashing and removing a live ask updates counts and leases while the topic stays collapsed', () => {
  const nodes = Array.from({ length: 20 }, (_, i) => makeTopic('t' + i));
  const { ctx } = loadVirtualWorld(nodes, true);
  const ledger = ctx.wsResidencyLedger, topic = nodes[15];
  const nearSet = new Set(nodes.slice(0, 3));
  const reconcile = () => ctx.WsBoardVirtual.reconcile({ nearSet, full: true });
  function check(asked) {
    assert.equal(topic.hasAttribute('data-wb-virtual'), true);
    assert.equal(ctx.virtualHasAskItem(topic), asked);
    assert.equal(ledger.hasLease('topic:t15', 'open-ask'), asked);
    const count = ledger.countDomNodes(topic);
    assert.equal(count, asked ? 5 : 2);
    assert.equal(ledger.surfaceItemNodes('board', 't15'), count);
    assert.equal(ledger.snapshot().protectedResidency.nodes, asked ? count : 0);
  }
  reconcile();
  check(false);
  const incoming = makeTopic('t15', { rev: 'v2', withAsk: true });
  incoming.querySelector('.wb-asks').firstElementChild.appendChild(makeEl('button'));
  assert.equal(ctx.virtualStashUpdate(topic, incoming), true);
  check(true);
  reconcile();
  check(true);
  assert.equal(ctx.virtualStashUpdate(topic, makeTopic('t15', { rev: 'v3' })), true);
  check(false);
  reconcile();
  check(false);
});

test('retained subtree mutations coalesce into one recount and pending writes cannot outlive reset', async () => {
  const observed = new Map(), writes = [];
  class MutationObserver {
    constructor(callback) { this.callback = callback; }
    observe(node, options) { observed.set(node, { callback: this.callback, options }); }
    takeRecords() { return []; }
    disconnect() { observed.clear(); }
  }
  const topic = retainedTopic('late', true);
  const { ctx } = loadVirtualWorld([topic], true, {
    ctx: { MutationObserver, wsWritePhase: fn => writes.push(fn) },
  });
  const ledger = ctx.wsResidencyLedger, retained = ctx.virtualRetainedNodes;
  let counts = 0;
  ctx.virtualRetainedNodes = n => {
    if (n === topic) counts++;
    return retained(n);
  };
  ctx.WsBoardVirtual.reconcile({ nearSet: new Set(), full: true });
  ctx.WsBoardVirtual.reconcile({ nearSet: new Set(), full: true });
  assert.equal(counts, 1, 'unchanged heads reuse the cached count');
  const initial = ledger.countDomNodes(topic);
  const { callback, options } = observed.get(topic);
  assert.ok(options.subtree && options.childList);
  const button = topic.firstElementChild.firstElementChild;
  async function decorate() {
    const added = button.appendChild(makeEl('i'));
    await Promise.resolve();
    callback([{ type: 'childList', target: button, addedNodes: [added], removedNodes: [] }]);
  }
  await decorate();
  await decorate();
  assert.equal(writes.length, 1);
  assert.equal(ledger.surfaceItemNodes('board', 'late'), initial, 'observer defers ledger writes');
  writes.shift()();
  assert.equal(counts, 2, 'two deliveries require one recount');
  assert.equal(ledger.surfaceItemNodes('board', 'late'), initial + 2);

  await decorate();
  assert.equal(writes.length, 1);
  ctx.virtualReset();
  assert.equal(observed.has(topic), false);
  writes.shift()();
  assert.equal(counts, 2, 'stale write does not traverse the old subtree');
  assert.equal(ledger.snapshot().connectedNodes.board, 0);
});

for (const entry of ['anchorInit', 'full without prune', 'full with prune']) {
  test(`saved Cards filter counts hidden stubs and open asks on ${entry}`, () => {
    const { ctx, board, bcol } = loadVirtualWorld([], true, { doc: { addEventListener() {} } });
    bcol.clientHeight = 600;
    const ledger = ctx.wsResidencyLedger, virtual = ctx.WsBoardVirtual;
    ledger.configure({ connectedNodes: 10 });
    for (const mount of ['cold', 'remount']) {
      const stub = board.appendChild(retainedTopic('stub', true));
      const ask = board.appendChild(makeTopic('ask', { withAsk: true }));
      ask.setAttribute('data-open-asks', 'true');
      const select = savedCardsFilter(board);
      assert.ok([stub, ask].every(n => n.hasAttribute('data-state-filtered')));
      assert.equal(ctx.anchorCards(true).length, 0);
      let requests = 0;
      ctx.boardStubWant = () => { requests++; };
      if (entry === 'anchorInit') ctx.anchorInit();
      else virtual.reconcile({ full: true, prune: entry === 'full with prune', nearSet: new Set() });

      function check(phase) {
        const snap = ledger.snapshot();
        assert.equal(ledger.surfaceItemNodes('board', 'stub'), ledger.countDomNodes(stub), phase + ' stub');
        assert.equal(ledger.surfaceItemNodes('board', 'ask'), ledger.countDomNodes(ask), phase + ' ask');
        assert.equal(snap.connectedNodes.board, ledger.countDomNodes([stub, ask]));
        assert.equal(ledger.hasLease('topic:ask', 'open-ask'), true);
        assert.equal(snap.protectedResidency.nodes, ledger.countDomNodes(ask));
        assert.equal(ledger.canAutoExpand('board'), false);
      }
      assert.equal(requests, 0, 'filtered stub never requested');
      assert.ok(stub.hasAttribute('data-wb-stub') && !ask.hasAttribute('data-wb-virtual'));
      check(mount);
      if (mount === 'cold') {
        select('all');
        assert.equal(ctx.anchorCards(true).length, 2);
        virtual.reconcile({ full: true, nearSet: new Set([ask]) });
        check('visible');
      } else {
        board.removeChild(ask);
        ask.isConnected = false;
        virtual.prune();
        assert.equal(ledger.hasLease('topic:ask', 'open-ask'), false);
        assert.equal(ledger.snapshot().connectedNodes.board, ledger.countDomNodes(stub));
      }
      ctx.BoardViewport.reset();
      assert.equal(ledger.snapshot().connectedNodes.board, 0);
      assert.equal(ledger.snapshot().protectedResidency.leaseCount, 0);
    }
  });
}

test('retained header burst blocks expansion from the first write through bounded convergence and reset', () => {
  const topics = Array.from({ length: 49 }, (_, i) => retainedTopic('burst' + i, true));
  const { ctx, ledger, virtual, deliver, drain } = observedBoard(topics);
  virtual.reconcile({ full: true, nearSet: new Set() });
  drain();
  // Count distinct heads traversed, including retained-only walks that bypass countDomNodes.
  const visited = new Set();
  for (const topic of topics) {
    const head = topic.firstElementChild, children = head.childNodes;
    Object.defineProperty(head, 'childNodes', { get() { visited.add(head); return children; } });
  }
  function burst() {
    const initial = ledger.countDomNodes(topics);
    assert.equal(ledger.snapshot().connectedNodes.board, initial);
    ledger.configure({ connectedNodes: initial + 40 });
    drain();
    assert.equal(ledger.canAutoExpand('board'), true);
    const records = topics.map(topic => {
      const target = topic.firstElementChild;
      return { target, addedNodes: [target.appendChild(makeEl('i'))] };
    });
    visited.clear();
    virtual.resetStats();
    deliver(records);
  }
  function checkSlice() {
    assert.ok(visited.size <= 16, `walked ${visited.size} heads in one slice`);
    assert.ok(virtual.stats().describes <= 16, 'bounded topic descriptions per slice');
    visited.clear();
    virtual.resetStats();
  }
  burst();
  ctx.wsLayoutScheduler.flush();
  checkSlice();
  const allowed = [ledger.canAutoExpand('board')];
  drain(() => { checkSlice(); allowed.push(ledger.canAutoExpand('board')); });
  assert.equal(ledger.snapshot().connectedNodes.total, ledger.countDomNodes(topics));
  for (const n of topics) assert.equal(ledger.surfaceItemNodes('board', ctx.topicKey(n)), ledger.countDomNodes(n));

  burst();
  ctx.wsLayoutScheduler.flush();
  checkSlice();
  ctx.BoardViewport.reset();
  assert.equal(ledger.snapshot().connectedNodes.total, 0, 'reset releases any pending reservation');
  assert.equal(ledger.canAutoExpand('board'), true);
  drain();
  assert.equal(ledger.snapshot().connectedNodes.total, 0);
  assert.equal(ledger.canAutoExpand('board'), true);
  assert.ok(!allowed.includes(true), `canAutoExpand after each write: ${allowed}`);
});

test('prune skips unchanged docked bodies and refreshes the one changed owner among 100 drafts', () => {
  const topics = Array.from({ length: 100 }, (_, i) => makeTopic('dock' + i));
  const { ctx, ledger, virtual, deliver, drain } = observedBoard([topics[0]]);
  virtual.reconcile({ full: true, nearSet: new Set([topics[0]]) });
  const pane = ctx.doc.body.appendChild(makeEl('div', { class: 'gal-pane' }, topics));
  ctx.WsCards.docked = () => pane.children;
  ctx.WsCards.isDocked = n => pane.contains(n);
  const drafts = topics.map((_, i) => ({ id: String(i + 1), topic: 'other', text: 'draft' }));
  ctx.WsBoardNotes = { has: () => false, entries: prefix => prefix === 'item:' ? drafts : [] };
  const changed = topics[42];
  let queries = 0, unrelated = 0;
  for (const n of topics) {
    const query = n.querySelector;
    n.querySelector = selector => {
      if (selector.startsWith('[data-id=')) {
        queries++;
        if (n !== changed) unrelated++;
      }
      return query(selector);
    };
  }
  virtual.prune();
  drain();
  for (const n of topics) assert.ok(ledger.hasLease('topic:' + ctx.topicKey(n), 'docked'));
  assert.equal(ledger.snapshot().connectedNodes.board, ledger.countDomNodes(topics));

  function measure(update) {
    virtual.resetStats();
    queries = unrelated = 0;
    if (update) update();
    virtual.prune();
    drain();
    return { describes: virtual.stats().describes, queries, unrelated };
  }
  const before = measure();
  const reconciled = [false, true].map(prune =>
    measure(() => virtual.reconcile({ full: true, prune, nearSet: new Set() })));
  const during = measure(() => {
    const ask = changed.appendChild(makeEl('div', { class: 'wb-asks' }));
    deliver([{ target: changed, addedNodes: [ask] }]);
  });
  assert.equal(ledger.hasLease('topic:dock42', 'open-ask'), true);
  assert.equal(ledger.surfaceItemNodes('board', 'dock42'), ledger.countDomNodes(changed));
  assert.equal(ledger.snapshot().protectedResidency.nodes, ledger.countDomNodes(topics));
  const after = measure();
  assert.ok(during.describes <= 2 && during.queries <= 2 * drafts.length && !during.unrelated,
    `single update: ${JSON.stringify(during)}`);
  for (const sample of [before, ...reconciled, after]) {
    assert.deepEqual(sample, { describes: 0, queries: 0, unrelated: 0 });
  }
});

test('rolling history exchanges one of 80 rows without recounting the topic or untouched rows', () => {
  const { ctx, board, virtual, ledger, deliver, drain } = observedBoard([]);
  loadStream(ctx);
  const topic = board.appendChild(makeTopic('rolling'));
  topic.setAttribute('data-test-docked', '1');
  const { host, live } = appendHistory(topic, 80);
  const count = ledger.countDomNodes;
  function roll(cap) {
    ledger.configure({ whiteboardRows: cap });
    ctx.wbHistory.evictOffscreen(topic);
    ctx.wsLayoutScheduler.flush();
    assert.ok(host._wbRollingOwner);
    assert.equal(ledger.surfaceItemNodes('whiteboard', host._wbRollingOwner), count(live.children),
      'the history owner publishes the new row total in its write');
  }
  function check() {
    const snap = ledger.snapshot(), total = count(topic);
    assert.equal(snap.connectedNodes.total, total);
    assert.equal(snap.connectedNodes.whiteboard, count(live.children.filter(n => n.matches('.timeline-row, .wb-history-spacer'))));
    assert.equal(ledger.surfaceItemNodes('board', 'rolling'), total - snap.connectedNodes.whiteboard);
    assert.equal(ledger.hasLease('topic:rolling', 'docked'), true);
    assert.equal(snap.protectedResidency.nodes, total);
  }
  roll(80);
  virtual.reconcile({ full: true, nearSet: new Set([topic]) });
  drain();
  check();

  const takeWalks = observeWalks(ctx);
  ledger.countDomNodes(topic);
  assert.deepEqual(takeWalks(), { sections: 1, rows: 0 }, 'ledger counter is live');
  const samples = [];
  for (const cap of [79, 80]) {
    const old = live.firstElementChild;
    roll(cap);
    const current = live.firstElementChild;
    assert.notEqual(current, old);
    assert.equal(current.getAttribute('data-row'), 'e1');
    assert.equal(current.matches('.wb-history-spacer'), cap === 79);
    assert.equal(live.querySelectorAll('.timeline-row').length, cap);
    current.getBoundingClientRect = () => ({ top: 0, bottom: 10 });
    deliver([{ target: live, addedNodes: [current] }, { target: live, removedNodes: [old] }]);
    drain();
    check();
    samples.push({ cap, ...takeWalks() });
  }

  // A gap and its controls belong to the board even inside the tracked live list.
  const gap = live.appendChild(makeEl('div', { class: 'history-gap' }, [makeEl('button')]));
  deliver([{ target: live, addedNodes: [gap] }]);
  drain();
  check();
  assert.deepEqual(takeWalks(), { sections: 1, rows: 80 }, 'structural gap recount reaches the section and every direct row');
  for (const sample of samples) assert.ok(!sample.sections && sample.rows <= 2, JSON.stringify(samples));
});
