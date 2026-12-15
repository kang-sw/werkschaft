const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const {
  makeEl, makeTopic, retainedTopic, savedCardsFilter, observedBoard, loadStream,
  appendHistory, observeWalks,
} = require('./board-virtualize-harness.cjs');

function boundedColumn({ ctx, bcol }) {
  bcol.clientHeight = 600;
  bcol.clientWidth = 400;
  bcol.getBoundingClientRect = () => ({ top: 0, bottom: 600, height: 600, left: 0, right: 400 });
  ctx.getComputedStyle = n => ({ overflowY: n === bcol ? 'auto' : 'visible', paddingTop: '0' });
}

function attribute(target, attributeName) {
  return { type: 'attributes', target, attributeName };
}

// Sample every transition even when the first count is wrong. Derive expected
// values from the live DOM and the uninstrumented walker, never a ledger subtotal.
function accounting({ ledger }) {
  const count = ledger.countDomNodes, errors = [];
  function expect(phase, name, actual, expected) {
    if (actual !== expected) errors.push(phase + ' ' + name + ' got ' + actual + ', want ' + expected);
  }
  function check(phase, topics, protectedTopics, history) {
    const { connectedNodes: connected, protectedResidency: protectedNow } = ledger.snapshot();
    // Before the first stream write, the board can cover the whole list or
    // seed its host entry early. Only a complete, disjoint partition is valid.
    const rows = history && (history.published || connected.whiteboard) ? count(history.live.children) : 0;
    const total = count(topics);
    expect(phase, 'connected', connected.total, total);
    expect(phase, 'board', connected.board, total - rows);
    expect(phase, 'whiteboard', connected.whiteboard, rows);
    expect(phase, 'protected', protectedNow.nodes, count(protectedTopics));
    expect(phase, 'leases', protectedNow.leaseCount, protectedTopics.length);
    for (const n of protectedTopics) {
      const owner = 'topic:' + n.getAttribute('data-topic');
      const lease = protectedNow.leases.find(l => l.owner === owner);
      expect(phase, owner + ' lease', lease?.nodes, count(n));
    }
    if (history) {
      expect(phase, 'host', ledger.surfaceItemNodes('whiteboard', history.host._wbRollingOwner), rows);
    }
    for (const topic of topics) {
      const key = topic.getAttribute('data-topic');
      const share = history && topic.contains(history.host) ? rows : 0;
      expect(phase, key, ledger.surfaceItemNodes('board', key), count(topic) - share);
    }
  }
  function gate(phase, topics) {
    const total = count(topics), previous = ledger.limits().connectedNodes;
    ledger.configure({ connectedNodes: total });
    expect(phase, 'one more node at limit', ledger.canAutoExpand('board', 1), false);
    ledger.configure({ connectedNodes: total - 1 });
    expect(phase, 'already over limit', ledger.canAutoExpand('board'), false);
    ledger.configure({ connectedNodes: previous });
  }
  function pendingGate(phase, topics) {
    const estimate = ledger.limits().connectedNodes - count(topics) + 1;
    expect(phase, 'unsafe expansion', ledger.canAutoExpand('board', estimate), false);
  }
  function finish() {
    if (errors.length) assert.fail(errors.slice(0, 32).join('\n'));
  }
  return { check, gate, pendingGate, finish };
}

// Record executed jobs, so a queued but filtered read cannot masquerade as
// a stream publication (even if admission already seeded the host subtotal).
function rollingJobs(ctx) {
  const events = [];
  for (const method of ['wsReadPhase', 'wsWritePhase']) {
    const queue = ctx[method];
    ctx[method] = function (fn, job, ...args) {
      if (job?.key !== 'rolling-read' && job?.key !== 'rolling-write') return queue.call(this, fn, job, ...args);
      return queue.call(this, function (...values) {
        events.push([job.owner, job.key]);
        return fn.apply(this, values);
      }, job, ...args);
    };
  }
  return events;
}

for (const exchange of [false, true]) {
  test('saved Cards filter owns rows until first publication ' + (exchange ? 'with a spacer exchange' : 'without a DOM change'), () => {
    const world = observedBoard([]);
    const { ctx, board, ledger, virtual, deliver, drain } = world;
    const { check, gate, finish } = accounting(world);
    const jobs = rollingJobs(ctx);
    ledger.configure({ whiteboardRows: exchange ? 9 : 10 });
    for (const mount of ['cold', 'remount']) {
      const topic = board.appendChild(makeTopic('history', { withAsk: true }));
      topic.getBoundingClientRect = () => ({ top: 0, bottom: 100, height: 100, left: 0, right: 400 });
      topic.setAttribute('data-open-asks', 'true');
      const history = appendHistory(topic, 10);
      const { live, host } = history;
      jobs.length = 0;
      const originalRows = live.children;
      const select = savedCardsFilter(board);
      assert.ok(topic.hasAttribute('data-state-filtered'));
      if (mount === 'cold') loadStream(ctx); // stream.js runs init(document)
      else ctx.wbHistory.init(board);
      assert.ok(host._wbHistoryBound && host._wbRollingOwner);
      boundedColumn(world);
      ctx.anchorInit();
      check(mount + ' admission', [topic], [topic], history);
      drain();
      assert.equal(ctx.anchorCards(true).length, 0);
      assert.deepEqual(jobs, [[host._wbRollingOwner, 'rolling-read']]);
      assert.ok(topic.contains(live) && topic.querySelector('.wb-asks'));
      assert.ok(ledger.hasLease('topic:history', 'open-ask'));
      check(mount + ' filtered', [topic], [topic], history);
      gate(mount + ' filtered', [topic]);
      drain();

      // Keep an open ask on the second pass to check that its lease follows
      // the published row subtotal even if rolling replaces the first row.
      const held = mount === 'cold' ? [] : [topic];
      if (!held.length) {
        const ask = topic.querySelector('.wb-asks');
        ask.remove();
        topic.removeAttribute('data-open-asks');
        deliver([{ target: topic, removedNodes: [ask] }, attribute(topic, 'data-open-asks')]);
        drain();
        assert.equal(ledger.hasLease('topic:history', 'open-ask'), false);
        check('ask closed', [topic], [], history);
        gate('ask closed', [topic]);
        drain();
      }
      virtual.reconcile({ full: true, cold: true, nearSet: new Set() });
      drain();
      check(mount + ' readmitted', [topic], held, history);

      select('all');
      assert.equal(topic.hasAttribute('data-state-filtered'), false);
      deliver([attribute(topic, 'data-state-filtered')]);
      drain();
      assert.equal(ctx.anchorCards(true).length, 1);
      assert.ok(topic.contains(live));
      check(mount + ' visible before publication', [topic], held, history);

      // Drain filter/update work first. Nothing should refresh the topic
      // incidentally after publication when the stream leaves the DOM alone.
      assert.ok(jobs.every(([, key]) => key === 'rolling-read'));
      jobs.length = 0;
      ctx.wbHistory.init(topic);
      assert.equal(jobs.length, 0);
      ctx.wsLayoutScheduler.flush();
      assert.deepEqual(jobs, [[host._wbRollingOwner, 'rolling-read'], [host._wbRollingOwner, 'rolling-write']]);
      assert.equal(ledger.surfaceItemNodes('whiteboard', host._wbRollingOwner),
        ledger.countDomNodes(live.children), 'rolling write publishes the direct rows');
      history.published = true;
      assert.equal(ledger.snapshot().connectedNodes.total, ledger.countDomNodes(topic),
        'first write accounts for each connected node once before observer delivery');
      assert.equal(live.children.length, originalRows.length);
      if (exchange) {
        const spacer = live.firstElementChild;
        spacer.getBoundingClientRect = () => ({ top: -10, bottom: 0, height: 10 });
        assert.ok(spacer.matches('.wb-history-spacer'));
        assert.equal(spacer.getAttribute('data-row'), 'e1');
        assert.equal(originalRows[0].parentNode, null);
        deliver([{ target: live, addedNodes: [spacer] }, { target: live, removedNodes: [originalRows[0]] }]);
      } else {
        assert.ok(originalRows.every((row, i) => live.children[i] === row));
        check(mount + ' publication write', [topic], held, history);
      }
      drain();
      check(mount + ' published', [topic], held, history);
      gate(mount + ' published', [topic]);
      drain();

      if (mount === 'cold') {
        topic.remove();
        topic.isConnected = host.isConnected = false;
        ctx.wbHistory.sweep();
        virtual.prune();
        drain();
        check('removed', [], []);
        assert.equal(ledger.surfaceItemNodes('board', 'history'), 0);
      }
      ctx.wbHistory.reset();
      ctx.BoardViewport.reset();
      drain();
      check(mount + ' reset', [], []);
      assert.equal(ledger.surfaceItemNodes('whiteboard', host._wbRollingOwner), 0);
      assert.equal(ledger.surfaceItemNodes('board', 'history'), 0);
    }
    finish();
  });
}

for (const entry of ['anchorInit', 'cold full reconcile']) {
  test('500 filtered topics bound both full-body walkers on boot and remount via ' + entry, () => {
    const world = observedBoard([]);
    const { ctx, board, ledger, virtual, drain } = world;
    const { check, gate, pendingGate, finish } = accounting(world);
    const takeWalks = observeWalks(ctx);
    const samples = [];
    const query = board.querySelector;
    for (const mount of ['cold', 'remount']) {
      const topics = Array.from({ length: 500 }, (_, i) =>
        board.appendChild(retainedTopic('t' + i, i === 490 || i === 491)));
      // As in the unfiltered fixture, keep LRU lookups independent of VM DOM cost.
      const byName = new Map(topics.map(n => [ctx.topicKey(n), n]));
      board.querySelector = sel => {
        const match = /^section\.topic\[data-topic="([^"]+)"\]$/.exec(sel);
        return match ? byName.get(match[1]) || null : query(sel);
      };
      const docked = topics[50], ask = topics[300];
      docked.setAttribute('data-test-docked', '1');
      ask.setAttribute('data-open-asks', 'true');
      const stack = ask.appendChild(makeEl('div', { class: 'wb-asks' }, [makeEl('button')]));
      const protectedBodies = [docked, ask].map(n => n.querySelector('.tdoc'));
      // Mix a structural walk into the ordinary ledger walks on remount.
      const history = mount === 'remount' ? appendHistory(ask, 10) : null;
      savedCardsFilter(board);
      assert.ok(topics.every(n => n.hasAttribute('data-state-filtered')));
      const nearSet = new Set(ctx.anchorCards(true));
      assert.equal(nearSet.size, 0);
      takeWalks();
      if (mount === 'cold') loadStream(ctx);
      else ctx.wbHistory.init(board);
      if (history) assert.ok(history.host._wbHistoryBound && history.host._wbRollingOwner);
      boundedColumn(world);
      if (entry === 'anchorInit') ctx.anchorInit();
      else virtual.reconcile({ full: true, cold: true, nearSet });
      pendingGate(mount + ' admission', topics);
      drain(frame => pendingGate(mount + ' frame ' + frame, topics));
      const { sections } = takeWalks();
      samples.push({ mount, sections, limit: nearSet.size + 2 });
      assert.equal(board.children.length, 500);
      assert.ok(topics.every(n => board.contains(n) && n.firstElementChild.matches('.tophead')));
      assert.ok([docked, ask].every((n, i) => !n.hasAttribute('data-wb-virtual') && n.contains(protectedBodies[i])));
      assert.ok(ask.contains(stack) && (!history || ask.contains(history.live)));
      assert.ok(ledger.hasLease('topic:t50', 'docked'));
      assert.ok(ledger.hasLease('topic:t300', 'open-ask'));
      check(mount, topics, [docked, ask], history);
      gate(mount, topics);
      drain();
      check(mount + ' after recovery', topics, [docked, ask], history);
      ctx.wbHistory.reset();
      ctx.BoardViewport.reset();
      for (const topic of topics) {
        topic.remove();
        topic.isConnected = false;
      }
      drain();
      check(mount + ' reset', [], []);
    }
    assert.ok(samples.every(s => s.sections <= s.limit), JSON.stringify(samples));
    finish();
  });
}

for (const crossing of [false, true]) {
  test('49 nested controls in 500 stub heads settle in bounded slices ' + (crossing ? 'across the ceiling' : 'below the ceiling'), () => {
    const topics = Array.from({ length: 500 }, (_, i) => retainedTopic('stub' + i, true));
    const world = observedBoard(topics);
    const { ctx, ledger, virtual, deliver, drain } = world;
    const { check, finish } = accounting(world);
    const count = ledger.countDomNodes;
    virtual.reconcile({ full: true, nearSet: new Set() });
    drain();
    check('before burst', topics, []);
    const initial = count(topics);
    assert.equal(initial, 4000);
    // One slice adds 48 nodes. The next 33 controls cross the real limit.
    if (crossing) ledger.configure({ connectedNodes: initial + 100 });
    drain();
    assert.ok(ledger.canAutoExpand('board'));
    const records = topics.slice(0, 49).map(topic => {
      const target = topic.firstElementChild;
      const button = makeEl('button', {}, [makeEl('svg', {}, [makeEl('path')])]);
      target.appendChild(button);
      return { target, addedNodes: [button] };
    });
    assert.equal(count(topics), initial + 147);
    const samples = [], visited = new Set();
    for (const topic of topics) {
      const head = topic.firstElementChild, children = head.childNodes;
      Object.defineProperty(head, 'childNodes', { get() { visited.add(head); return children; } });
    }
    function sample() {
      const { describes, slotVisits, fullReconciles } = virtual.stats();
      samples.push({ describes, heads: visited.size, slotVisits, fullReconciles, allowed: ledger.canAutoExpand('board') });
      visited.clear();
      virtual.resetStats();
    }
    virtual.resetStats();
    deliver(records);
    ctx.wsLayoutScheduler.flush();
    sample();
    drain(sample);
    check('settled', topics, []);
    finish();
    assert.equal(ledger.canAutoExpand('board'), !crossing);
    if (crossing) assert.ok(samples.every(s => !s.allowed), JSON.stringify(samples));
    assert.ok(samples.every(s => s.describes <= 16 && s.heads <= 16 && !s.fullReconciles && s.slotVisits <= 16),
      'per-frame work through quiescence ' + JSON.stringify(samples));
  });
}

// Capture actual attribute setter calls, including a same-value setAttribute.
// Deliver only after the whole synchronous decorate pass, as a browser would.
function recordPressed(button, records) {
  const set = button.setAttribute;
  button.setAttribute = function (name, value) {
    const oldValue = this.getAttribute(name);
    set.call(this, name, value);
    if (name === 'aria-pressed') records.push({ ...attribute(this, name), oldValue });
  };
}

function panelDecorator({ ctx, board }, pane, isPinned) {
  const source = ['cards.js', 'cards-toolbar.js', 'cards-convo.js', 'cards-unit.js']
    .map(f => fs.readFileSync(path.join(__dirname, '../assets', f), 'utf8')).join('');
  return vm.runInNewContext(source + `
    board = root; galEl = pane;
    pane.children.forEach((el, i) => topics[topicName(el)] = { el, pinned: i + 1 });
    function viewRestoreBody() {}
    function syncUnheldAsks() {}
    return decorate;
  })();`, {
    root: board, pane, window: { WsPanelCard: { isPinned } },
    document: ctx.doc, wsT: key => key,
  });
}

test('unchanged panel pins during decorate do not requeue 100 docked owners against 100 drafts', () => {
  const world = observedBoard([]);
  const { ctx, ledger, virtual, deliver, drain } = world;
  const { check, finish } = accounting(world);
  const pane = ctx.doc.body.appendChild(makeEl('div', { class: 'gal-pane' }));
  const records = [], pins = [], visited = new Set();
  let queries = 0;
  const topics = Array.from({ length: 100 }, (_, i) => {
    const topic = pane.appendChild(makeTopic('dock' + i));
    topic.firstElementChild.appendChild(makeEl('div', { class: 'tbar' }));
    const pin = makeEl('button', { class: 'ppin', 'aria-pressed': 'false' });
    pins.push(pin);
    recordPressed(pin, records);
    const summary = makeEl('summary', {}, [pin, makeEl('button', { class: 'd-max' })]);
    const details = makeEl('details', { class: 'entry-panel' }, [summary]);
    topic.appendChild(makeEl('article', { class: 'wb-entry panel', 'data-panel': 'p' + i }, [details]));
    const query = topic.querySelector;
    topic.querySelector = selector => {
      if (selector.startsWith('[data-id=')) queries++;
      return query(selector);
    };
    return topic;
  });
  ctx.WsCards.docked = () => pane.children;
  ctx.WsCards.isDocked = n => pane.contains(n);
  const drafts = topics.map((_, i) => ({ id: String(i + 1), topic: 'other', text: 'draft' }));
  ctx.WsBoardNotes = { has: () => false, entries: prefix => prefix === 'item:' ? drafts : [] };
  const decorate = panelDecorator(world, pane, id => { visited.add(id); return true; });
  decorate(null, true);
  assert.equal(records.length, 100, 'each current panel changed pin state on the initial pass');
  assert.ok(pins.every(pin => pin.getAttribute('aria-pressed') === 'true'));
  records.length = 0;
  virtual.prune();
  drain();
  assert.equal(queries, topics.length * drafts.length, 'draft lookup counter sees every unrelated item on admission');
  assert.ok(topics.every(n => ledger.hasLease('topic:' + ctx.topicKey(n), 'docked')));
  check('docked', topics, topics);

  queries = 0;
  visited.clear();
  virtual.resetStats();
  decorate(null, true);
  assert.equal(visited.size, 100, 'production decorator reached every current panel');
  assert.ok(records.every(r => r.oldValue === r.target.getAttribute(r.attributeName)));
  deliver(records);
  virtual.prune();
  drain();
  check('unchanged', topics, topics);
  finish();
  assert.deepEqual({ describes: virtual.stats().describes, queries }, { describes: 0, queries: 0 });
});

test('real option aria-pressed transitions still refresh and release the active edit lease', () => {
  const topic = makeTopic('choice');
  const option = topic.appendChild(makeEl('button', { class: 'opt', 'data-opt': 'A', 'aria-pressed': 'false' }));
  const { virtual, ledger, deliver, drain } = observedBoard([topic]);
  const records = [];
  recordPressed(option, records);
  virtual.reconcile({ full: true, nearSet: new Set([topic]) });
  drain();
  assert.equal(ledger.hasLease('topic:choice', 'focus-ime'), false);
  for (const pressed of [true, false]) {
    virtual.resetStats();
    option.setAttribute('aria-pressed', String(pressed));
    deliver(records.splice(0));
    drain();
    assert.equal(virtual.stats().describes, 1);
    assert.equal(ledger.hasLease('topic:choice', 'focus-ime'), pressed);
    assert.equal(ledger.snapshot().protectedResidency.nodes, pressed ? ledger.countDomNodes(topic) : 0);
  }
});

test('selection moving between owners refreshes just previous and current endpoints through release', () => {
  const a = makeTopic('a'), b = makeTopic('b'), other = makeTopic('other');
  const topics = [a, b, other];
  const world = observedBoard(topics);
  const { ctx, ledger, virtual, fire, drain } = world;
  const { check, finish } = accounting(world);
  let selection = { isCollapsed: true };
  ctx.getSelection = () => selection;
  virtual.reconcile({ full: true, nearSet: new Set(topics) });
  drain();
  const sync = ledger.syncOwnerLeases, refreshed = [];
  ledger.syncOwnerLeases = function (owner, ...args) {
    refreshed.push(owner);
    return sync.call(this, owner, ...args);
  };
  function move(anchor, focus, expected) {
    selection = { isCollapsed: !anchor, anchorNode: anchor?.firstElementChild, focusNode: focus?.children[1] };
    const held = anchor ? [...new Set([anchor, focus])] : [];
    virtual.resetStats();
    fire('selectionchange');
    drain();
    assert.deepEqual(refreshed.splice(0).sort(), expected);
    assert.equal(virtual.stats().describes, expected.length);
    for (const n of topics) assert.equal(ledger.hasLease('topic:' + ctx.topicKey(n), 'selection'), held.includes(n));
    check('selection ' + held.map(ctx.topicKey), topics, held);
  }
  move(a, a, ['topic:a']);
  move(b, b, ['topic:a', 'topic:b']);
  move(a, b, ['topic:a', 'topic:b']);
  move(b, b, ['topic:a', 'topic:b']);
  move(null, null, ['topic:b']);
  move(null, null, []);
  finish();
});
