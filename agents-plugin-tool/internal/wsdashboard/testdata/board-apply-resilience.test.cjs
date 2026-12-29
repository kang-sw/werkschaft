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
  const old = w.nodes[0];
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
    if (action === 'new stream') w.stream(w.next('r3', ['t3']), 'b3');
    assert.equal(c.wbPill.apply(), true);
    assert.equal(c.boardFailed, null);
    assert.equal(w.revision('t3'), action === 'click' ? 'r2' : 'r3');
    assert.equal(c.wbPill.pending, 0);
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
  c.boardJsonAdoptAll = () => {};
  w.stream(stale, stale.rev);
  assert.deepEqual(w.warnings, []);
  assert.equal(c.wbPill.apply(), true);
  assert.equal(w.board.getAttribute('data-h'), 'r3');
  assert.equal(w.revision('t0'), 'r3');
  assert.deepEqual(w.warnings, [['Board apply skipped', 'coalesced']]);
  assert.deepEqual(w.errors, []);
});

test('close admission restores only its consumed timer, including after two failures', () => {
  const w = boardWorld(), { c } = w;
  c.forgetOpen = () => {};
  c.boardIncarnation = 'session';
  for (const topic of ['t0', 't3']) {
    w.fire('wb-topic-close-admission', { detail: { phase: 'start', topic, rid: c.rid, incarnation: 'session' } });
  }
  const input = w.next('r2', ['t0']);
  input.topics.t0.classList.add('closed');
  const read = c.readAnswers;
  c.readAnswers = () => { throw Error(); };
  w.stream(input);
  assert.equal(c.boardUserCloses.size, 2);
  assert.equal([...w.timers.values()].filter(t => t.at === w.now + 60000).length, 2);
  c.readAnswers = read;
  w.stream(input);
  assert.equal(c.boardUserCloses.size, 1);
  assert.equal([...w.timers.values()].filter(t => t.at === w.now + 60000).length, 1);
  assert.equal(w.revision('t0'), 'r2');
  assert.equal(c.wbPill.pending, 0);
});

for (const origin of ['forced', 'own']) {
  test(origin + ' admission survives failed staging without releasing another hard hold', () => {
    const w = boardWorld(), { c } = w;
    const input = w.next('r2', ['t0', 't1']);
    if (origin === 'forced') input.forced = true;
    else {
      c.boardOwn.t0 = true;
      c.boardOwnerSnapshot = (_old, next) => ({ source: next, external: false });
    }
    const read = c.readAnswers;
    c.readAnswers = () => { c.readAnswers = read; throw Error('after staging'); };
    w.stream(input);
    assert.equal(w.revision('t0'), 'r2');
    assert.equal(w.revision('t1'), 'r1');
    assert.deepEqual({ ...c.boardPending }, { t1: 'edit' });
    assert.equal(w.errors.length, 1);
    assert.equal(c.boardOwn.t0, undefined);
    assert.equal(!!input.forced, false);
  });
}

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
