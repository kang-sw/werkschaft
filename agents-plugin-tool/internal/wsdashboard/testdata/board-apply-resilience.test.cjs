'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { createWorld } = require('./board-scroll-update-harness.cjs');
const { readAssetSource } = require('./asset-source.cjs');

function boardWorld() {
  const w = createWorld(4), { c, board } = w;
  const errors = [], warnings = [], attempts = [];
  c.console = { error: (...args) => errors.push(args), warn: (...args) => warnings.push(args) };
  c.boardQ = () => [];
  c.boardGuards = holds => {
    holds.t1 = 'edit';
    holds.t2 = 'selection';
  };
  const prepare = c.prepareSwap;
  c.prepareSwap = (...args) => {
    if (args[0] === 'board') attempts.push(args[1]);
    return prepare(...args);
  };
  const revision = key => board.querySelector('[data-topic="' + key + '"] p').getAttribute('data-revision');
  const next = (rev = 'r2', keys = ['t0', 't1', 't2', 't3']) =>
    w.input(Object.fromEntries(keys.map(key => [key, w.createCard(key, false, rev)])));
  const stream = (html, hash = 'b2', forced = false) => c.applyRegions([
    { name: 'board', hash, html, forced }, { name: 'aux', hash, html: '<p></p>' }
  ]);
  return { ...w, attempts, next, revision, stream, errors, warnings };
}

for (const phase of ['prepare', 'morph', 'hash write', 'dispose']) {
  test('stream recovers once after ' + phase + ' and keeps edit and selection while reading stays live', () => {
    const w = boardWorld(), { c } = w;
    const events = [], prepare = c.prepareSwap, settle = c.WsCards.settle, read = c.readAnswers, index = c.indexFrames;
    let armed = true;
    function fail(at) {
      if (phase !== at || !armed) return;
      armed = false;
      throw Error('private topic body');
    }
    c.prepareSwap = (...args) => {
      events.push(args[0]);
      const apply = prepare(...args);
      if (args[0] === 'board') {
        const dispose = apply.dispose;
        apply.dispose = () => { dispose(); events.push('disposed'); fail('dispose'); };
      }
      return apply;
    };
    c.readAnswers = (...args) => { fail('prepare'); return read(...args); };
    c.WsCards.settle = (...args) => { fail('morph'); return settle(...args); };
    c.indexFrames = (...args) => { fail('hash write'); return index(...args); };
    w.stream(w.next());
    assert.deepEqual(w.attempts, ['b2', 'b2']);
    assert.deepEqual(events.slice(0, 2), ['board', 'aux']);
    if (phase !== 'prepare') assert.equal(events[2], 'disposed');
    assert.equal(w.aux.getAttribute('data-h'), 'b2');
    assert.equal(w.board.getAttribute('data-h'), 'b2');
    assert.deepEqual({ ...c.boardPending }, { t1: 'edit', t2: 'selection' });
    assert.equal(c.wbPill.pending, undefined);
    assert.equal(w.revision('t3'), 'r2');
    assert.equal(c.boardSeen['t:t3'], 'r2');
    assert.equal(w.revision('t0'), 'r2');
    assert.equal(w.errors.length, 1);
    assert.equal(w.errors[0][0], 'Dashboard region apply failed');
    assert.equal(w.errors[0][2], 'Error');
    assert.match(w.errors[0][3], /\d+:\d+/);
    assert.doesNotMatch(JSON.stringify(w.errors), /private/);
    assert.deepEqual(w.warnings, []);
    assert.equal(c.wbPill.apply, undefined);
    assert.equal(w.revision('t1'), 'r1');
    assert.equal(w.revision('t2'), 'r1');
    assert.equal(c.wbPill.pending, undefined);
    assert.deepEqual(w.warnings, []);
  });
}

test('explicit recovery outside flush repairs a stamped but incomplete graft in place', () => {
  const w = boardWorld(), { c } = w;
  const old = w.nodes[0], seen = [], prepare = c.prepareSwap;
  c.prepareSwap = (...args) => {
    seen.push([c.boardSeen['t:t0'], old.getAttribute('data-th'), old.querySelector('p').getAttribute('data-revision')]);
    return prepare(...args);
  };
  c.frameGraftable = (old, n) => ({ old, n, oc: [], nc: [] });
  c.frameGrafts = (_el, _woven, grafts) => grafts;
  c.frameGraft = g => {
    g.old.setAttribute('data-th', 'r2');
    c.frameGraftable = () => null;
    throw Error('private entry');
  };
  c.boardSwapIsolated('b2', w.next('r2', ['t0']), true, true);
  assert.deepEqual(w.attempts, ['b2', 'b2']);
  assert.equal(w.errors.length, 1);
  assert.deepEqual(w.errors[0].slice(0, 2), ['Board apply failed', 'apply']);
  assert.deepEqual(seen, [['r1', 'r1', 'r1'], [undefined, 'r2', 'r1']], 'retry distrusts the incomplete stamp');
  assert.ok(old.isConnected && w.board.querySelector('[data-topic="t0"]') === old);
  assert.equal(old.getAttribute('data-th'), 'r2');
  assert.equal(old.querySelector('p').getAttribute('data-revision'), 'r2');
  assert.equal(c.boardSeen['t:t0'], 'r2');
  assert.equal(w.revision('t0'), 'r2');
  assert.equal(c.wbPill.pending, undefined);
});

for (const idle of [false, true]) {
  test('double failure retries once on ' + (idle ? 'idle snapshot' : 'next event') + ' and never loops', () => {
    const w = boardWorld(), { c } = w;
    const snapshots = [];
    c.connect = fresh => snapshots.push(fresh);
    const original = c.readAnswers;
    c.readAnswers = () => { throw Error('private body'); };
    const bad = w.next('r2', ['t3']);
    w.stream(bad);
    assert.deepEqual(w.attempts, ['b2', 'b2']);
    assert.equal(w.aux.getAttribute('data-h'), 'b2');
    assert.equal(w.board.getAttribute('data-h'), 'initial');
    assert.equal(c.boardPending.t3, 'failed');
    assert.equal(c.boardFailed.topics.get('t3').spent, false);
    assert.equal(c.wbPill.beforeNavigate(), true);
    if (idle) w.drain();
    w.stream(bad);
    w.drain();
    assert.equal(c.boardFailed.topics.get('t3').spent, true);
    w.stream(bad);
    w.drain();
    assert.deepEqual(w.attempts, ['b2', 'b2', 'b2']);
    assert.deepEqual(snapshots, idle ? [true] : []);
    assert.equal(w.errors.length, 3);
    assert.doesNotMatch(JSON.stringify(w.errors), /private/);
    c.readAnswers = original;
    w.stream(w.input({ t3: bad.topics.t3, t0: w.createCard('t0', false, 'r3') }), 'b3');
    assert.equal(w.revision('t3'), 'r1');
    assert.equal(w.revision('t0'), 'r3');
    assert.equal(c.boardPending.t3, 'failed');
    const sibling = w.input({ t1: w.createCard('t1', false, 'r3') });
    w.stream(sibling, 'b3-edit');
    assert.equal(c.boardPending.t1, 'edit');
    c.boardGuards = () => {};
    w.fire('wb:note-change', { detail: { topic: 't1', reason: 'clear' } });
    w.drain();
    assert.equal(w.revision('t1'), 'r3');
    assert.equal(w.revision('t3'), 'r1');
    assert.deepEqual({ ...c.boardPending }, { t3: 'failed' });
    w.stream(w.next('r4', ['t3']), 'b4');
    assert.equal(c.boardFailed, null);
    assert.equal(w.revision('t3'), 'r4');
    assert.deepEqual(Object.keys(c.boardPending), []);
  });
}

test('duplicate JSON delivery preserves failure until the current revision commits', () => {
  const w = boardWorld(), { c } = w;
  vm.runInContext(readAssetSource('wsdashboard', 'dashboard-board-json.js'), c);
  const topic = { th: 'r2', after: '' };
  c.boardJsonCtrl = {
    applySnapshot: () => ({ ok: true, topics: ['t0'] }), shell: () => ({ ref: 's' }),
    order: () => ['t0'], rev: () => 'b2', topic: () => topic, applied: () => null, captureTopic: () => () => '', assembleShell: () => '',
  };
  const receive = () => c.boardJsonReceive({}, true);
  const first = receive();
  const attempts = [];
  c.boardJsonPrepare = (_hash, input) => {
    attempts.push(input.rev);
    throw Error('broken patch');
  };
  w.stream(first);
  assert.equal(c.boardFailed.topics.get('t0').spent, false);
  const duplicate = receive();
  assert.equal(c.boardFailed.topics.get('t0').spent, false);
  w.stream(first);
  assert.equal(attempts.length, 2, 'stale input cannot spend a retry');
  w.stream(duplicate);
  assert.equal(c.boardFailed.topics.get('t0').spent, true);
  w.stream(receive());
  w.drain();
  assert.equal(attempts.length, 3);
  assert.equal(c.boardJsonStats.slow, 0);
  assert.equal(w.log.includes('morph'), false);
  assert.equal(c.boardPending.t0, 'failed');
});

for (const prior of [false, true]) {
  for (const phase of ['prepare', 'morph']) {
    test('failed stream ' + phase + ' resync retains diagnostics until next event, prior pending=' + prior, () => {
      const w = boardWorld(), { c } = w;
      if (prior) w.stream(w.next('r2', ['t1']), 'b2');
      assert.equal(c.wbPill.pending, undefined);
      w.attempts.length = 0;
      const input = w.next('r3', ['t3']);
      const owner = phase === 'prepare' ? c : c.WsCards;
      const key = phase === 'prepare' ? 'readAnswers' : 'weave';
      const original = owner[key], faults = [];
      owner[key] = () => {
        faults.push([c.boardRendered.topics.t3.getAttribute('data-th'), c.boardSeen['t:t3'], w.revision('t3')]);
        throw Error('SECRET entry');
      };
      w.stream(input, 'b3');
      assert.deepEqual(faults, Array(2).fill(['r3', phase === 'prepare' ? 'r1' : 'r3', 'r1']));
      assert.deepEqual(w.attempts, ['b3', 'b3']);
      assert.equal(w.aux.getAttribute('data-h'), 'b3');
      assert.equal(w.board.getAttribute('data-h'), prior ? 'b2' : 'initial');
      assert.equal(c.boardRendered.topics.t3.getAttribute('data-th'), 'r1');
      assert.notEqual(c.boardSeen['t:t3'], 'r3');
      assert.deepEqual({ ...c.boardPending }, prior ? { t1: 'edit', t3: 'failed' } : { t3: 'failed' });
      assert.equal(c.wbPill.pending, undefined);
      assert.equal(c.boardFailed.topics.get('t3').rev, 'r3');
      assert.deepEqual(w.errors.map(line => line[0]), ['Dashboard region apply failed', 'Board apply failed']);
      assert.doesNotMatch(JSON.stringify(w.errors), /SECRET/);
      assert.deepEqual(w.warnings, []);
      owner[key] = original;
      w.stream(input, 'b3');
      assert.deepEqual(w.attempts.slice(2), ['b3']);
      assert.equal(w.revision('t3'), 'r3');
      assert.equal(w.revision('t1'), 'r1');
      assert.equal(c.boardSeen['t:t3'], 'r3');
      assert.equal(w.board.getAttribute('data-h'), 'b3');
      assert.equal(c.wbPill.pending, undefined);
      assert.equal(c.boardFailed, null);
    });
  }
}

test('early stream prepare failure uses the offered update before boardLatest changes', () => {
  const w = boardWorld(), { c } = w;
  const resolve = c.streamInputResolve, input = w.next('r3', ['t3']);
  const offered = [];
  c.streamInputResolve = (...args) => {
    if (args[0] === 'board') {
      offered.push([args[1], args[2] === input, c.boardLatest.hash]);
      if (offered.length === 1) throw Error('early');
    }
    return resolve(...args);
  };
  w.stream(input, 'b3');
  assert.deepEqual(offered, Array(2).fill(['b3', true, 'initial']));
  assert.equal(w.revision('t3'), 'r3');
  assert.equal(w.aux.getAttribute('data-h'), 'b3');
  assert.equal(w.errors.length, 1);
  assert.equal(c.wbPill.pending, undefined);
});

test('post-hash failure restores the old data-h before resync even with no pending keys', () => {
  const w = boardWorld(), { c } = w;
  const prepare = c.prepareSwap, index = c.indexFrames, hashes = [];
  c.prepareSwap = (...args) => {
    if (args[0] === 'board') hashes.push(w.board.getAttribute('data-h'));
    return prepare(...args);
  };
  c.indexFrames = () => {
    hashes.push(w.board.getAttribute('data-h'));
    c.indexFrames = index;
    throw Error('after write');
  };
  w.stream(w.next('r3', ['t3']), 'b3');
  assert.deepEqual(hashes, ['initial', 'b3', 'initial']);
  assert.equal(w.board.getAttribute('data-h'), 'b3');
  assert.equal(w.revision('t3'), 'r3');
  assert.equal(c.boardSeen['t:t3'], 'r3');
  assert.equal(w.errors.length, 1);
  assert.equal(c.wbPill.pending, undefined);
  assert.equal(c.boardFailed, null);
});

for (const reason of ['generation', 'drag']) {
  test(reason + ' leaves the last committed bytes in place without user warnings', () => {
    const w = boardWorld(), { c } = w;
    w.stream(w.next('r2', ['t0']));
    if (reason === 'drag') c.WsCards.dragging = () => true;
    else {
      const prepare = c.prepareSwap;
      c.prepareSwap = (...args) => {
        const apply = prepare(...args);
        if (args[0] === 'board') c.BoardScroll.dispose();
        return apply;
      };
    }
    w.stream(w.next('r3', ['t0']), 'b3');
    if (reason === 'drag') assert.equal(c.boardDragHeld.hash, 'b3');
    else assert.equal(c.boardFailed.hash, 'b3');
    assert.deepEqual(w.warnings, []);
    assert.equal(w.revision('t0'), 'r2');
    assert.deepEqual(w.errors, []);
  });
}

function keyedWorld(w) {
  const { c } = w;
  vm.runInContext(readAssetSource('wsdashboard', 'dashboard-board-json.js'), c);
  c.boardJsonActive = true;
  c.boardJsonModule = require('../../../frontend/src/board-json.ts');
  c.boardJsonCtrl = {
    applied: name => c.boardRendered.projections?.[name],
    topic: name => c.boardJsonInput.projections[name],
    adopt: () => false,
    patchTopic(section, name) {
      const th = c.boardJsonInput.hashes[name];
      section.setAttribute('data-th', th);
      section.querySelector('p').setAttribute('data-revision', th);
      return { status: 'patched', mutations: 1, inserted: [] };
    },
  };
  return rev => {
    c.boardJsonDirty.add('t0');
    const next = w.next(rev, ['t0']);
    const hashes = Object.fromEntries(next.order.map(name => [name, next.topics[name].getAttribute('data-th')]));
    const projections = Object.fromEntries(next.order.map(name => [name, {
      name, th: hashes[name], nodes: {}, entries_order: [], items_order: [], items: {}, settled_items: [],
    }]));
    return { ...next, boardJson: true, rev, hashes, projections, shellHTML: '' };
  };
}

test('stale explicit JSON pull uses current revision and stream coalescing is quiet', () => {
  const w = boardWorld(), { c } = w;
  const json = keyedWorld(w);
  const stale = json('r2');
  c.boardJsonInput = json('r3');
  c.boardLatest = { hash: stale.rev, html: stale };
  c.boardPending.t0 = 'edit';
  w.stream(stale, stale.rev);
  assert.deepEqual(w.warnings, []);
  c.boardSwapIsolated(c.boardLatest.hash, c.boardLatest.html, true, true);
  assert.deepEqual(w.attempts, ['r2', 'r3']);
  assert.equal(c.boardJsonStats.slowReasons.coalesced, 1);
  assert.equal(c.wbPill.pending, undefined);
  assert.equal(c.boardLatest.hash, 'r3');
  assert.equal(w.board.getAttribute('data-h'), 'r3');
  assert.equal(w.revision('t0'), 'r3');
  assert.deepEqual(w.warnings, [['Board apply skipped', 'coalesced']]);
  assert.deepEqual(w.errors, []);
});

test('explicit JSON resync follows a revision that arrives during a failed keyed patch', () => {
  const w = boardWorld(), { c } = w;
  w.stream(w.next('r2', ['t0']), 'b2');
  const json = keyedWorld(w);
  c.boardJsonInput = json('r3');
  const patch = c.boardJsonCtrl.patchTopic;
  c.boardJsonCtrl.patchTopic = () => {
    c.boardJsonCtrl.patchTopic = patch;
    c.boardJsonInput = json('r4');
    throw Error('private topic');
  };
  c.boardSwapIsolated(c.boardLatest.hash, c.boardLatest.html, true, true);
  assert.deepEqual(w.attempts, ['b2', 'r3', 'r4']);
  assert.equal(w.errors.length, 1);
  assert.equal(c.wbPill.pending, undefined);
  assert.ok(c.boardLatest.html === c.boardJsonInput);
  assert.equal(w.board.getAttribute('data-h'), 'r4');
  assert.equal(w.revision('t0'), 'r4');
});

test('close admission restores only its consumed timer, including after two failures', () => {
  const w = boardWorld(), { c } = w;
  c.forgetOpen = () => {};
  c.boardIncarnation = 'session';
  for (const topic of ['t0', 't3']) {
    const attempt = {};
    for (const phase of ['start', 'confirmed']) {
      w.fire('wb-topic-close-admission', { detail: { phase, topic, rid: c.rid, incarnation: 'session', attempt } });
    }
  }
  const untouched = c.boardUserCloses.get('t3').timer;
  const consumed = c.boardUserCloses.get('t0').timer;
  const input = w.next('r2', ['t0']);
  input.topics.t0.classList.add('closed');
  const read = c.readAnswers;
  c.readAnswers = () => { throw Error(); };
  w.stream(input);
  assert.equal(c.boardUserCloses.size, 2);
  assert.equal(w.timers.has(consumed), false);
  assert.equal(c.boardUserCloses.get('t3').timer, untouched);
  const restored = c.boardUserCloses.get('t0').timer;
  assert.equal(w.timers.has(restored), true);
  assert.equal([...w.timers.values()].filter(t => t.at === w.now + 60000).length, 2);
  c.readAnswers = read;
  w.stream(input);
  assert.equal(c.boardUserCloses.size, 1);
  assert.equal(w.timers.has(restored), false);
  assert.equal(c.boardUserCloses.get('t3').timer, untouched);
  assert.equal([...w.timers.values()].filter(t => t.at === w.now + 60000).length, 1);
  w.advance(60000);
  assert.equal(c.boardUserCloses.size, 0);
  assert.equal(w.revision('t0'), 'r2');
  assert.equal(c.wbPill.pending, undefined);
});

for (const origin of ['forced', 'own', 'close']) {
  test(origin + ' admission survives failed staging without releasing another hard hold', () => {
    const w = boardWorld(), { c } = w;
    const input = w.next('r2', ['t0', 't1']);
    if (origin === 'forced') input.forced = true;
    else if (origin === 'own') {
      c.boardOwn.t0 = true;
      const section = input.topics.t0 = c.boardRendered.topics.t0.cloneNode(true);
      section.setAttribute('data-th', 'r2');
      section.appendChild(w.el('p', { cls: ['wb-entry', 'owner'], attrs: { id: 'e2' } }));
    } else {
      c.forgetOpen = () => {};
      c.boardIncarnation = 'session';
      const attempt = {};
      for (const phase of ['start', 'confirmed']) {
        w.fire('wb-topic-close-admission', { detail: { phase, topic: 't0', rid: c.rid, incarnation: 'session', attempt } });
      }
      input.topics.t0.classList.add('closed');
    }
    const read = c.readAnswers;
    c.readAnswers = () => { c.readAnswers = read; throw Error('after staging'); };
    w.stream(input);
    assert.deepEqual(w.attempts, ['b2', 'b2']);
    if (origin === 'own') assert.ok(w.board.querySelector('[data-topic="t0"] #e2.owner'));
    else assert.equal(w.revision('t0'), 'r2');
    assert.equal(c.boardUserCloses.size, 0);
    assert.equal(w.revision('t1'), 'r1');
    assert.deepEqual({ ...c.boardPending }, { t1: 'edit' });
    assert.equal(w.errors.length, 1);
    assert.equal(c.boardOwn.t0, undefined);
    assert.equal(!!input.forced, false);
  });
}

test('automatic HTML release rechecks focus and composition and commits only the latest revision', () => {
  const w = createWorld(2), { c } = w;
  const editor = w.el('textarea');
  editor.defaultValue = '';
  w.nodes[0].appendChild(editor);
  c.doc.activeElement = editor;
  c.virtualComposing = new WeakRef(editor);
  w.swap(w.input({ t0: w.createCard('t0', false, 'r2') }));
  assert.equal(c.boardPending.t0, 'edit');
  c.doc.activeElement = null;
  w.fire('focusout', {}, editor);
  w.drain();
  assert.equal(c.boardPending.t0, 'edit');
  w.swap(w.input({ t0: w.createCard('t0', false, 'r3') }));
  c.virtualComposing = null;
  w.fire('compositionend', {}, editor);
  w.drain();
  assert.deepEqual(Object.keys(c.boardPending), []);
  assert.equal(w.board.querySelector('[data-topic="t0"]').getAttribute('data-th'), 'r3');
  assert.equal(c.wbPill.pending, undefined);
});

test('JSON rejection resync keeps the rendered projection and incarnation change alone resets membership', () => {
  const w = boardWorld(), { c, board, nodes } = w;
  const json = keyedWorld(w);
  const calls = [];
  c.streamBaselines = { board: {} };
  c.root.setAttribute('data-board-incarnation', 'first');
  c.boardJsonModule = { ...c.boardJsonModule, patchBoardShell: () => true };
  c.boardJsonCtrl.rev = () => c.boardJsonInput.rev;
  c.boardJsonCtrl.forgetApplied = name => calls.push('forget:' + name);
  c.boardJsonCtrl.adopt = section => section.getAttribute('data-th') === 'r4';
  c.boardJsonCtrl.assembleTopic = name => {
    calls.push('mount:' + name);
    return '<section class="topic" data-topic="' + name + '" data-th="r4"></section>';
  };
  c.wbHistory.reset = () => calls.push('reset');
  c.wbHistory.restore = () => assert.fail('old incarnation history leaked');
  c.shell = false;
  const frag = c.frag;
  c.frag = html => {
    const fragment = frag(html);
    if (!fragment.firstElementChild) fragment.firstElementChild = fragment.children[0];
    return fragment;
  };
  const deliver = (rev, incarnation) => {
    const input = json(rev);
    input.shellHTML = '<template data-history-images="' + rev + '" data-board-incarnation="' + incarnation + '"></template>';
    c.boardJsonInput = input;
    c.boardJsonOrderDirty = true;
    w.stream(input, rev);
    assert.deepEqual(w.errors, []);
  };
  deliver('r2', 'first');
  const latest = c.boardLatest;
  c.boardJsonReject();
  assert.equal(c.boardJsonActive, true);
  assert.equal(c.boardJsonInput, latest.html);
  assert.equal(c.boardJsonQuery(false), '&board_json_v1=1');
  deliver('r3', 'first');
  assert.equal(board.querySelector('[data-topic="t0"]'), nodes[0]);
  assert.deepEqual(calls, []);
  deliver('r4', 'second');
  assert.equal(c.root.getAttribute('data-board-incarnation'), 'second');
  assert.equal(calls[0], 'reset');
  assert.equal(calls.filter(call => call.startsWith('mount:')).length, 4);
  assert.notEqual(board.querySelector('[data-topic="t0"]'), nodes[0]);
  assert.equal(w.log.includes('morph'), false);
});

test('history selection diagnostics never overwrite failed topics or change the retry queue', () => {
  const w = boardWorld(), { c } = w;
  const src = readAssetSource('wsdashboard', 'dashboard-lifecycle.js');
  vm.runInContext(src.slice(src.indexOf('  window.WsBoardState ='), src.indexOf('  syncSpinnerPhases(doc);', src.indexOf('  window.WsBoardState ='))), c);
  c.boardPending = { t0: 'failed', t1: 'edit' };
  c.hostSelectionHeld = false;
  let retries = 0;
  c.wbHistory.deferredEntries = () => ['t0', 't2'];
  c.wbHistory.retryEntries = () => retries++;
  assert.deepEqual(Object.fromEntries(c.WsBoardState().pending.map(({ key, reason }) => [key, reason])),
    { t0: 'failed', t1: 'edit', t2: 'selection' });
  assert.deepEqual(c.boardPending, { t0: 'failed', t1: 'edit' });
  c.boardSelectionReleased(w.frame(w.nodes[2]));
  assert.equal(retries, 1);
});
