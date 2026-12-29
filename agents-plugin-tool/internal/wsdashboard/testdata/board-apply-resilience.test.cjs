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
    return c.boardRelease ? ['t1', 't2'] : ['t0', 't1', 't2'];
  };
  c.boardRenderBlockers = () => [true];
  const prepare = c.prepareSwap;
  c.prepareSwap = (...args) => {
    if (args[0] === 'board') attempts.push([args[1], c.boardRelease]);
    return prepare(...args);
  };
  c.boardPendingBadge();
  const revision = key => board.querySelector('[data-topic="' + key + '"] p').getAttribute('data-revision');
  const next = (rev = 'r2', keys = ['t0', 't1', 't2', 't3']) =>
    w.input(Object.fromEntries(keys.map(key => [key, w.createCard(key, false, rev)])));
  const stream = (html, hash = 'b2', forced = false) => c.applyRegions([
    { name: 'board', hash, html, forced }, { name: 'aux', hash, html: '<p></p>' }
  ]);
  return { ...w, attempts, next, revision, stream, errors, warnings };
}

for (const phase of ['prepare', 'morph', 'hash write', 'dispose']) {
  test('stream recovers once after ' + phase + ' and keeps read, edit and selection until released', () => {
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
    assert.deepEqual(w.attempts, [['b2', false], ['b2', false]]);
    assert.deepEqual(events.slice(0, 2), ['board', 'aux']);
    if (phase !== 'prepare') assert.equal(events[2], 'disposed');
    assert.equal(w.aux.getAttribute('data-h'), 'b2');
    assert.equal(w.board.getAttribute('data-h'), 'b2');
    assert.deepEqual({ ...c.boardPending }, { t0: 'read', t1: 'edit', t2: 'selection' });
    assert.equal(c.wbPill.pending, 3);
    assert.equal(w.revision('t3'), 'r2');
    assert.equal(c.boardSeen['t:t3'], 'r2');
    assert.equal(w.revision('t0'), 'r1');
    assert.equal(w.errors.length, 1);
    assert.equal(w.errors[0][0], 'Dashboard region apply failed');
    assert.equal(w.errors[0][2], 'Error');
    assert.match(w.errors[0][3], /\d+:\d+/);
    assert.doesNotMatch(JSON.stringify(w.errors), /private/);
    assert.deepEqual(w.warnings, []);
    assert.equal(c.wbPill.apply(), false);
    assert.equal(w.revision('t0'), 'r2');
    assert.equal(w.revision('t1'), 'r1');
    assert.equal(w.revision('t2'), 'r1');
    assert.equal(c.wbPill.pending, 2);
    assert.deepEqual(w.warnings.map(line => line[1]), ['edit', 'selection']);
  });
}

test('explicit recovery outside flush discards a stamped but incomplete graft', () => {
  const w = boardWorld(), { c } = w;
  const old = w.nodes[0], seen = [], prepare = c.prepareSwap;
  c.prepareSwap = (...args) => {
    seen.push(c.boardSeen['t:t0']);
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
  assert.deepEqual(w.attempts, [['b2', true], ['b2', true]]);
  assert.equal(w.errors.length, 1);
  assert.deepEqual(w.errors[0].slice(0, 2), ['Board apply failed', 'apply']);
  assert.equal(old.getAttribute('data-th'), 'r2');
  assert.equal(old.querySelector('p').getAttribute('data-revision'), 'r1');
  assert.deepEqual(seen, ['r1', undefined]);
  assert.equal(c.boardSeen['t:t0'], 'r2');
  assert.equal(w.revision('t0'), 'r2');
  assert.equal(c.boardRelease, false);
  assert.equal(c.wbPill.pending, 0);
});

for (const action of ['click', 'new stream']) {
  test('double failure before boardLatest changes retains one retry until ' + action, () => {
    const w = boardWorld(), { c } = w;
    const prepare = c.prepareSwap;
    c.prepareSwap = (...args) => {
      if (args[0] === 'board') {
        w.attempts.push(args[1]);
        throw Error('private content');
      }
      return prepare(...args);
    };
    const bad = w.next('r2', ['t3']);
    w.stream(bad);
    assert.deepEqual(w.attempts, ['b2', 'b2']);
    assert.equal(w.aux.getAttribute('data-h'), 'b2');
    assert.equal(w.board.getAttribute('data-h'), 'initial');
    assert.equal(c.wbPill.pending, 1);
    assert.equal(c.boardFailed.html, bad);
    assert.equal(w.errors.length, 2);
    assert.doesNotMatch(JSON.stringify(w.errors), /private/);
    c.prepareSwap = prepare;
    if (action === 'new stream') {
      w.stream(w.next('r3', ['t3']), 'b3');
      assert.equal(c.boardFailed, null);
      assert.equal(w.revision('t3'), 'r3');
      assert.equal(c.wbPill.pending, 0);
    }
    assert.equal(c.wbPill.apply(), true);
    assert.equal(c.boardFailed, null);
    assert.equal(w.revision('t3'), action === 'click' ? 'r2' : 'r3');
    assert.equal(c.wbPill.pending, 0);
  });
}

for (const prior of [false, true]) {
  for (const phase of ['prepare', 'morph']) {
    test('failed stream ' + phase + ' resync retains failed bytes for a later pull, prior pending=' + prior, () => {
      const w = boardWorld(), { c } = w;
      if (prior) w.stream(w.next('r2', ['t0']), 'b2');
      assert.equal(c.wbPill.pending, prior ? 1 : 0);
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
      assert.deepEqual(w.attempts, [['b3', false], ['b3', false]]);
      assert.equal(w.aux.getAttribute('data-h'), 'b3');
      assert.equal(w.board.getAttribute('data-h'), prior ? 'b2' : 'initial');
      assert.equal(c.boardRendered.topics.t3.getAttribute('data-th'), 'r1');
      assert.notEqual(c.boardSeen['t:t3'], 'r3');
      assert.deepEqual({ ...c.boardPending }, prior ? { t0: 'read', t3: true } : { t3: true });
      assert.equal(c.wbPill.pending, prior ? 2 : 1);
      assert.ok(c.boardFailed.html === input);
      assert.deepEqual(w.errors.map(line => line[0]), ['Dashboard region apply failed', 'Board apply failed']);
      assert.doesNotMatch(JSON.stringify(w.errors), /SECRET/);
      assert.deepEqual(w.warnings, []);
      owner[key] = original;
      assert.equal(c.wbPill.apply(), true);
      assert.deepEqual(w.attempts.slice(2), [['b3', true]]);
      assert.equal(w.revision('t3'), 'r3');
      assert.equal(w.revision('t0'), prior ? 'r2' : 'r1');
      assert.equal(c.boardSeen['t:t3'], 'r3');
      assert.equal(w.board.getAttribute('data-h'), 'b3');
      assert.equal(c.wbPill.pending, 0);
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
  assert.equal(c.wbPill.pending, 0);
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
  assert.equal(c.wbPill.pending, 0);
  assert.equal(c.boardFailed, null);
});

for (const reason of ['generation', 'drag']) {
  test(reason + ' and a retained read hold log only on explicit pulls', () => {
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
    assert.equal(c.wbPill.apply(null, { lifecycle: true }), false);
    assert.deepEqual(w.warnings, []);
    assert.equal(c.wbPill.apply(), false);
    assert.deepEqual(w.warnings.map(line => line[1]).sort(), [reason, 'read'].sort());
    assert.ok(w.warnings.every(line => line[0] === 'Board apply skipped' && line.length === 2));
    assert.equal(w.revision('t0'), 'r1');
    assert.equal(c.wbPill.pending, 1);
    assert.deepEqual(w.errors, []);
  });
}

test('resync no-op keeps the pending badge and lets navigation continue', () => {
  const w = boardWorld(), { c } = w;
  w.stream(w.next('r2', ['t0']));
  const prepare = c.prepareSwap;
  let count = 0;
  c.prepareSwap = () => { if (++count === 1) throw Error(); };
  assert.equal(c.wbPill.beforeNavigate(), true);
  assert.equal(count, 2);
  assert.equal(c.wbPill.pending, 1);
  c.prepareSwap = prepare;
  assert.equal(c.wbPill.apply(), true);
  assert.equal(w.revision('t0'), 'r2');
});

test('stale explicit JSON pull uses current revision and stream coalescing is quiet', () => {
  const w = boardWorld(), { c } = w;
  vm.runInContext(readAssetSource('wsdashboard', 'dashboard-board-json.js'), c);
  c.boardJsonActive = true;
  const json = rev => ({ ...w.next(rev, ['t0']), boardJson: true, rev, hashes: {}, shellHTML: '' });
  const stale = json('r2');
  c.boardJsonInput = json('r3');
  c.boardLatest = { hash: stale.rev, html: stale };
  c.boardPending.t0 = 'read';
  c.boardRecordPending();
  c.boardPendingBadge();
  w.stream(stale, stale.rev);
  assert.deepEqual(w.warnings, []);
  assert.equal(c.wbPill.apply(), true);
  assert.deepEqual(w.attempts, [['r2', false], ['r3', true]]);
  assert.equal(c.boardJsonStats.slowReasons.coalesced, 1);
  assert.equal(c.wbPill.pending, 0);
  assert.equal(c.boardLatest.hash, 'r3');
  assert.equal(w.board.getAttribute('data-h'), 'r3');
  assert.equal(w.revision('t0'), 'r3');
  assert.deepEqual(w.warnings, [['Board apply skipped', 'coalesced']]);
  assert.deepEqual(w.errors, []);
});

test('explicit JSON resync follows a revision that arrives during failed staging', () => {
  const w = boardWorld(), { c } = w;
  w.stream(w.next('r2', ['t0']), 'b2');
  vm.runInContext(readAssetSource('wsdashboard', 'dashboard-board-json.js'), c);
  c.boardJsonActive = true;
  const json = rev => ({ ...w.next(rev, ['t0']), boardJson: true, rev, hashes: {}, shellHTML: '' });
  c.boardJsonInput = json('r3');
  const read = c.readAnswers;
  c.readAnswers = () => {
    c.readAnswers = read;
    c.boardJsonInput = json('r4');
    throw Error('private topic');
  };
  assert.equal(c.wbPill.apply(), true);
  assert.deepEqual(w.attempts, [['b2', false], ['r3', true], ['r4', true]]);
  assert.equal(w.errors.length, 1);
  assert.equal(c.wbPill.pending, 0);
  assert.ok(c.boardLatest.html === c.boardJsonInput);
  assert.equal(w.board.getAttribute('data-h'), 'r4');
  assert.equal(w.revision('t0'), 'r4');
});

test('close admission restores only its consumed timer, including after two failures', () => {
  const w = boardWorld(), { c } = w;
  c.forgetOpen = () => {};
  c.boardIncarnation = 'session';
  for (const topic of ['t0', 't3']) {
    w.fire('wb-topic-close-admission', { detail: { phase: 'start', topic, rid: c.rid, incarnation: 'session' } });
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
  assert.equal(c.wbPill.pending, 0);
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
      w.fire('wb-topic-close-admission', { detail: { phase: 'start', topic: 't0', rid: c.rid, incarnation: 'session' } });
      input.topics.t0.classList.add('closed');
    }
    const read = c.readAnswers;
    c.readAnswers = () => { c.readAnswers = read; throw Error('after staging'); };
    w.stream(input);
    assert.deepEqual(w.attempts, [['b2', false], ['b2', false]]);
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

test('owner receipt and simultaneous edit, selection and external changes survive a failed pull', () => {
  const w = boardWorld(), { c } = w;
  function history(section) {
    const h = w.el('div', { cls: ['wb-history'], attrs: { 'data-history': 'thread' } });
    section.appendChild(h);
    return h.appendChild(w.el('div', { cls: ['history-live'] }));
  }
  history(w.nodes[0]);
  c.boardSeed();
  const input = w.next();
  history(input.topics.t0).appendChild(w.el('article', { cls: ['wb-entry', 'owner'], attrs: { id: 'e2' } }));
  w.stream(input);
  assert.deepEqual({ ...c.boardPending }, { t0: 'read', t1: 'edit', t2: 'selection' });
  c.boardOwn.t0 = true;
  const read = c.readAnswers;
  c.readAnswers = () => { c.readAnswers = read; throw Error('after owner staging'); };
  assert.equal(c.wbPill.apply(), false);
  assert.deepEqual({ ...c.boardPending }, { t0: true, t1: 'edit', t2: 'selection' });
  assert.equal(c.wbPill.pending, 3);
  assert.equal(w.board.querySelectorAll('#e2.owner').length, 1);
  assert.equal(w.revision('t0'), 'r1');
  assert.equal(w.errors.length, 1);
  assert.deepEqual(w.warnings.map(line => line[1]).sort(), ['edit', 'pending', 'selection']);
  assert.equal(c.wbPill.apply(), false);
  assert.equal(w.revision('t0'), 'r2');
  assert.equal(w.board.querySelectorAll('#e2.owner').length, 1);
  assert.deepEqual({ ...c.boardPending }, { t1: 'edit', t2: 'selection' });
  assert.equal(c.wbPill.pending, 2);
});

test('a remaining owner hold fails an explicit pull and logs only the reason', () => {
  const w = boardWorld(), { c } = w;
  w.stream(w.next('r2', ['t0']));
  c.boardOwn.t0 = true;
  c.boardOwnerSnapshot = old => ({ source: old, external: true });
  assert.equal(c.wbPill.apply(), false);
  assert.equal(c.boardPending.t0, true);
  assert.equal(c.wbPill.pending, 1);
  assert.deepEqual(w.warnings, [['Board apply skipped', 'pending']]);
});

test('badge redraw failure cannot prevent navigation or discard the retry', () => {
  const w = boardWorld(), { c } = w;
  w.stream(w.next('r2', ['t0']));
  c.wbPill.update = () => { throw Error('private content'); };
  assert.equal(c.wbPill.beforeNavigate(), true);
  assert.equal(c.wbPill.pending, 1);
  assert.equal(w.attempts.length, 3);
  assert.equal(c.boardRelease, false);
  delete c.wbPill.update;
  assert.equal(c.wbPill.apply(), true);
  assert.equal(c.wbPill.pending, 0);
});
