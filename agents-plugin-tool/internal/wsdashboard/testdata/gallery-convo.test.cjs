const test = require('node:test');
const assert = require('node:assert/strict');
const G = require('../assets/gallery.js');
const L = G.leaf;
const S = (axis, a, b, ratio = 0.5) => ({ axis, ratio, a, b });
const rec = id => ({ id, kind: 'terminal', data: { tid: id, cwd: '' } });
const raw = (tabs, cards = [], activeTabId = 'main', rev = 0) => ({ v: 2, tabs, cards, activeTabId, rev });
const tab = (id, ref) => ({ id, root: L(ref) });
const ids = m => m.tabs.map(t => t.id);
const roots = m => m.tabs.slice(1).map(t => G.leaves(t.root));
const model = (...refs) => refs.reduce((m, ref) => G.cvAddTab(m, ref), G.cvEmpty());
function freeze(value) {
  if (value && typeof value === 'object' && !Object.isFrozen(value)) {
    Object.freeze(value);
    Object.values(value).forEach(freeze);
  }
  return value;
}

test('conversation API exports the permanent empty main tab', () => {
  for (const name of ['cvEmpty', 'cvRecord', 'cvLoad', 'cvRefs', 'cvTabOf',
    'cvTabIndex', 'cvAddTab', 'cvPlace', 'cvRemove', 'cvCloseTab', 'cvMoveTab',
    'cvActivate', 'cvStep', 'cvSetRatio', 'cvReconcileTopics', 'cvMigrateCterm', 'stripOrder']) {
    assert.equal(typeof G[name], 'function', name);
  }
  assert.equal(G.CV_MAIN, 'main');
  assert.deepEqual(G.cvEmpty(), { active: 'main', tabs: [{ id: 'main', main: true }], rev: 0 });
  const a = G.cvEmpty(), b = G.cvEmpty();
  assert.notEqual(a.tabs, b.tabs);
  assert.deepEqual(G.cvRefs(a), []);
  assert.equal(G.cvTabOf(a, 'c:missing'), null);
  assert.equal(G.cvTabIndex(a, 'main'), 0);
  assert.equal(G.cvTabIndex(a, 'missing'), -1);
});

test('cvLoad rejects garbage and versions other than 2', () => {
  for (const input of [null, undefined, false, 1, 'bad', [], {}, { v: 1 },
    { v: '2', cards: [rec('x')] }, { v: 3, tabs: [tab('x', 'c:x')] }]) {
    assert.deepEqual(G.cvLoad(input), { m: G.cvEmpty(), cards: [] });
  }
  assert.deepEqual(G.cvLoad({ v: 2, tabs: {}, cards: 'bad', rev: Infinity }),
    { m: G.cvEmpty(), cards: [] });
});

test('cvLoad forces main first and unique, drops bad/duplicate tab ids and normalizes trees', () => {
  const input = freeze(raw([
    { id: 'a', main: true, root: S('row', L('t:one'), L('t:two'), 4) },
    { id: 'main', root: L('t:main-is-not-a-pane') },
    { id: 'main', main: true },
    tab('a', 't:duplicate-id'), tab('', 't:empty-id'),
    { id: 3, root: L('t:bad-id') }, null,
    { id: 'b', root: S('col', L('t:one'), S('row', {}, L('t:three'))) },
    tab('empty', 'c:missing')
  ], [], 'b', 7.8));
  const { m } = G.cvLoad(input);
  assert.deepEqual(ids(m), ['main', 'a', 'b']);
  assert.deepEqual(m.tabs[0], { id: 'main', main: true });
  assert.deepEqual(m.tabs[1], { id: 'a', root: S('row', L('t:one'), L('t:two'), 0.9) });
  assert.deepEqual(m.tabs[2].root, L('t:three'));
  assert.deepEqual(G.cvRefs(m), ['t:one', 't:two', 't:three']);
  assert.equal(m.active, 'b');
  assert.equal(m.rev, 7);
});

test('cvLoad honors legacy ownership, validates cards, rescues every unreferenced record', () => {
  const input = freeze(raw([
    { id: 'mix', root: S('row', L('c:legacy'), S('col', L('t:legacy'), L('c:keep'))) },
    tab('dupe', 'c:keep'), tab('missing', 'c:missing'), tab('rejected', 'c:reject')
  ], [
    rec('legacy'), rec('keep'), { ...rec('keep'), data: { tid: 'duplicate' } },
    rec('orphan'), rec('reject'), null, { id: '', kind: 'terminal' }, { id: 9 },
    { ...rec('orphan2'), pinned: 4 }
  ], 'absent', -3));
  const { m, cards } = G.cvLoad(input, {
    legacyRefs: { 'c:legacy': true, 't:legacy': true },
    cardOk: c => c.kind === 'terminal' && c.id !== 'reject'
  });
  assert.deepEqual(cards, [rec('keep'), rec('orphan'), rec('orphan2')]);
  assert.deepEqual(roots(m), [['c:keep'], ['c:orphan'], ['c:orphan2']]);
  assert.equal(m.active, 'main');
  assert.equal(G.cvTabOf(m, 'c:keep'), 'mix');
  assert.equal(G.cvTabIndex(m, 'mix'), 1);
  assert.equal(G.cvTabOf(m, 'c:missing'), null);
  assert.equal(new Set(ids(m)).size, m.tabs.length);
  assert.ok(m.rev >= 0);
});

test('cvLoad handles ordinary object-key names and generated-id collisions', () => {
  const { m, cards } = G.cvLoad(raw([
    tab('__proto__', 'c:__proto__'), tab('cv1', 't:one')
  ], [rec('__proto__'), rec('constructor'), rec('orphan')], '__proto__'));
  assert.equal(m.active, '__proto__');
  assert.deepEqual(cards.map(c => c.id), ['__proto__', 'constructor', 'orphan']);
  assert.equal(new Set(ids(m)).size, 5);
  assert.deepEqual(G.cvRefs(m), ['c:__proto__', 't:one', 'c:constructor', 'c:orphan']);
});

test('cvAddTab clamps user indices, moves existing refs, activates and never mutates input', () => {
  const original = freeze(model('c:a', 't:b'));
  const [a, b] = ids(original).slice(1);
  const left = G.cvAddTab(original, 'c:c', -100);
  assert.deepEqual(roots(left), [['c:c'], ['c:a'], ['t:b']]);
  assert.equal(left.active, ids(left)[1]);
  const right = G.cvAddTab(original, 'c:c', 100);
  assert.deepEqual(roots(right), [['c:a'], ['t:b'], ['c:c']]);
  assert.deepEqual(roots(G.cvAddTab(original, 'c:c', 1)), [['c:a'], ['c:c'], ['t:b']]);
  const moved = G.cvAddTab(original, 'c:a', 100);
  assert.deepEqual(roots(moved), [['t:b'], ['c:a']]);
  assert.equal(G.cvTabIndex(moved, a), -1);
  assert.equal(G.cvTabOf(moved, 't:b'), b);
  assert.equal(moved.active, G.cvTabOf(moved, 'c:a'));
  assert.ok(moved.rev > original.rev);
  assert.deepEqual(roots(original), [['c:a'], ['t:b']]);
  const split = freeze(G.cvPlace(original, 'c:c', a, 'c:a', 'right'));
  const out = G.cvAddTab(split, 'c:a', 0);
  assert.deepEqual(roots(out), [['c:a'], ['c:c'], ['t:b']]);
  assert.equal(G.cvTabOf(out, 'c:c'), a);
});

test('cvPlace splits at all edges, swaps within/across tabs and refuses main or invalid targets', () => {
  const original = freeze(model('c:a', 'c:b'));
  const [a, b] = ids(original).slice(1);
  for (const [zone, axis, before] of [
    ['left', 'row', true], ['right', 'row', false],
    ['top', 'col', true], ['bottom', 'col', false]
  ]) {
    const m = G.cvPlace(original, 't:new', a, 'c:a', zone);
    assert.deepEqual(m.tabs[1].root, S(axis, L(before ? 't:new' : 'c:a'), L(before ? 'c:a' : 't:new')));
    assert.equal(m.active, a);
  }
  const moved = G.cvPlace(original, 'c:b', a, 'c:a', 'right');
  assert.deepEqual(ids(moved), ['main', a]);
  assert.deepEqual(roots(moved), [['c:a', 'c:b']]);
  const swapped = G.cvPlace(original, 'c:b', a, 'c:a', 'center');
  assert.deepEqual(roots(swapped), [['c:b'], ['c:a']]);
  assert.equal(swapped.active, a);
  const local = G.cvPlace(freeze(moved), 'c:b', a, 'c:a', 'center');
  assert.deepEqual(roots(local), [['c:b', 'c:a']]);
  for (const args of [
    ['c:b', 'main', 'c:a', 'left'], ['c:b', b, 'c:a', 'right'],
    ['c:b', 'missing', 'c:a', 'right'], ['c:a', a, 'c:a', 'left'],
    ['t:external', a, 'c:a', 'center'], ['c:b', a, 'missing', 'left'],
    ['c:b', a, 'c:a', 'diagonal']
  ]) assert.equal(G.cvPlace(original, ...args), original);
});

test('cvRemove collapses trees, removes empty tabs and uses the left neighbor else main', () => {
  let m = model('c:a', 'c:b', 'c:c');
  const [a, b, c] = ids(m).slice(1);
  m = G.cvPlace(m, 't:x', b, 'c:b', 'bottom');
  const original = freeze(m);
  const collapsed = G.cvRemove(original, 't:x');
  assert.deepEqual(collapsed.tabs[2].root, L('c:b'));
  assert.equal(collapsed.active, b);
  const removed = G.cvRemove(freeze(collapsed), 'c:b');
  assert.deepEqual(ids(removed), ['main', a, c]);
  assert.equal(removed.active, a);
  const first = G.cvRemove(freeze(G.cvActivate(m, a)), 'c:a');
  assert.equal(first.active, 'main');
  assert.deepEqual(ids(first), ['main', b, c]);
  const inactive = G.cvRemove(freeze(G.cvActivate(m, c)), 'c:a');
  assert.equal(inactive.active, c);
  assert.equal(G.cvRemove(original, 'c:missing'), original);
  assert.deepEqual(G.cvRemove(freeze(model('c:only')), 'c:only').tabs, G.cvEmpty().tabs);
});

test('cvCloseTab refuses main and returns exactly the departing depth-first refs', () => {
  let m = model('c:a', 'c:b', 'c:c');
  const [a, b, c] = ids(m).slice(1);
  m = freeze(G.cvPlace(m, 't:x', b, 'c:b', 'top'));
  for (const id of ['main', 'missing']) assert.deepEqual(G.cvCloseTab(m, id), { m, refs: [] });
  const closed = G.cvCloseTab(m, b);
  assert.deepEqual(closed.refs, ['t:x', 'c:b']);
  assert.deepEqual(ids(closed.m), ['main', a, c]);
  assert.equal(closed.m.active, a);
  assert.equal(G.cvCloseTab(freeze(G.cvActivate(m, a)), a).m.active, 'main');
  assert.equal(G.cvCloseTab(freeze(G.cvActivate(m, c)), a).m.active, c);
});

test('cvMoveTab clamps user indices and fixes main in place without changing active', () => {
  const m = freeze(model('c:a', 'c:b', 'c:c'));
  const [a, b, c] = ids(m).slice(1);
  assert.deepEqual(ids(G.cvMoveTab(m, a, 100)), ['main', b, c, a]);
  assert.deepEqual(ids(G.cvMoveTab(m, c, -100)), ['main', c, a, b]);
  const next = G.cvMoveTab(m, a, 1);
  assert.deepEqual(ids(next), ['main', b, a, c]);
  assert.equal(next.active, c);
  for (const [id, idx] of [['main', 2], ['missing', 1], [b, 1]]) {
    assert.equal(G.cvMoveTab(m, id, idx), m);
  }
});

test('cvActivate and cvStep clamp without wrapping and leave topology/revision intact', () => {
  const m = freeze(model('c:a', 'c:b'));
  const [a, b] = ids(m).slice(1);
  assert.equal(G.cvActivate(m, 'missing'), m);
  assert.equal(G.cvActivate(m, b), m);
  assert.equal(G.cvStep(m, 1), m);
  const left = G.cvStep(m, -1);
  assert.equal(left.active, a);
  assert.equal(left.tabs, m.tabs);
  assert.equal(left.rev, m.rev);
  const main = freeze(G.cvStep(left, -1));
  assert.equal(main.active, 'main');
  assert.equal(G.cvStep(main, -1), main);
  assert.equal(G.cvStep(main, 0), main);
  assert.equal(G.cvStep(main, 1).active, a);
});

test('the Conversation launcher is transient selection, never an empty persisted user tab', () => {
  const m = freeze(model('c:a', 'c:b'));
  const plus = G.cvActivate(m, G.PLUS);
  assert.equal(plus.active, G.PLUS);
  assert.equal(plus.tabs, m.tabs);
  assert.equal(plus.rev, m.rev);
  const stored = G.cvRecord(plus, [rec('a'), rec('b')]);
  assert.equal(stored.activeTabId, 'main');
  assert.deepEqual(stored.tabs, G.cvRecord(m).tabs);
  assert.equal(G.cvLoad(stored).m.active, 'main');
  assert.equal(G.cvStep(plus, -1).active, m.tabs.at(-1).id);
  assert.equal(G.cvStep(plus, 1), plus);
});

test('whole Conversation tab transfers preserve nested split geometry and leave each leaf owned once', () => {
  const root = S('row', L('c:a'), S('col', L('t:b'), L('c:c'), 0.72), 0.31);
  const original = freeze(G.cvAddTabTree(model('t:target', 'c:a'), root, 0));
  assert.deepEqual(original.tabs[1].root, root);
  assert.equal(G.cvRefs(original).filter(r => r === 'c:a').length, 1);
  const target = G.cvTabOf(original, 't:target');
  const moved = G.cvPlaceTree(original, root, target, 't:target', 'right');
  assert.deepEqual(roots(moved), [['t:target', 'c:a', 't:b', 'c:c']]);
  assert.deepEqual(moved.tabs[1].root.b, root, 'nested ratios survive docking beside another tab');
  assert.deepEqual(original.tabs[1].root, root, 'source model remains immutable');
  assert.equal(G.cvPlaceTree(original, root, 'main', 't:target', 'left'), original);
  assert.equal(G.cvPlaceTree(original, root, target, 't:target', 'diagonal'), original);
});

test('cvSetRatio changes only the selected split, clamps and refuses main/invalid paths', () => {
  let m = model('c:a');
  const a = ids(m)[1];
  m = G.cvPlace(m, 'c:b', a, 'c:a', 'right');
  m = freeze(G.cvPlace(m, 't:c', a, 'c:b', 'bottom'));
  const changed = G.cvSetRatio(m, a, 'b', 99);
  assert.equal(changed.tabs[1].root.b.ratio, 0.9);
  assert.equal(changed.tabs[1].root.ratio, 0.5);
  assert.equal(G.cvSetRatio(m, a, '', -2).tabs[1].root.ratio, 0.1);
  assert.equal(G.cvSetRatio(m, a, 'b', NaN).tabs[1].root.b.ratio, 0.5);
  assert.equal(m.tabs[1].root.b.ratio, 0.5);
  for (const [id, path] of [['main', ''], ['missing', ''], [a, 'a'], [a, 'bb'], [a, 'x']]) {
    assert.equal(G.cvSetRatio(m, id, path, 0.4), m);
  }
});

test('cvReconcileTopics keeps live and pending topics, removes stale topics only', () => {
  let m = model('t:live', 't:pending', 't:stale', 'c:card');
  const pending = G.cvTabOf(m, 't:pending');
  m = freeze(G.cvActivate(m, G.cvTabOf(m, 't:stale')));
  const next = G.cvReconcileTopics(m, new Set(['live']), new Set(['pending']));
  assert.deepEqual(G.cvRefs(next), ['t:live', 't:pending', 'c:card']);
  assert.equal(next.active, pending);
  assert.equal(G.cvReconcileTopics(freeze(next), { live: true }, { pending: true }), next);
  assert.deepEqual(G.cvRefs(G.cvReconcileTopics(m)), ['c:card']);
  assert.deepEqual(G.cvRefs(m), ['t:live', 't:pending', 't:stale', 'c:card']);
});

test('cvMigrateCterm sorts valid terminals by num, returns user tabs and preserves source', () => {
  const source = freeze([
    { id: 'third', num: 3 }, null, { id: 'first', num: 1 }, { id: '', num: 2 },
    { id: 3, num: 2 }, { id: 'bad', num: Infinity }, { id: 'bad', num: '2' },
    { id: 'bad', num: 0 }, { id: 'bad', num: -1 }, { id: 'bad', num: 1.5 },
    { id: 'second', num: 2 }
  ]);
  const before = JSON.stringify(source);
  let n = 0;
  const migration = G.cvMigrateCterm(source, () => 'card' + ++n);
  assert.deepEqual(migration.cards, ['first', 'second', 'third'].map((tid, i) => ({
    id: 'card' + (i + 1), kind: 'terminal', data: { tid, cwd: '' }
  })));
  assert.equal(n, 3);
  assert.equal(migration.tabs.some(t => t.id === 'main'), false);
  assert.deepEqual(migration.tabs.map(t => G.leaves(t.root)), [['c:card1'], ['c:card2'], ['c:card3']]);
  assert.equal(new Set(migration.tabs.map(t => t.id)).size, 3);
  assert.equal(JSON.stringify(source), before);
  assert.deepEqual(G.cvMigrateCterm(null, () => assert.fail('no IDs for garbage')), { tabs: [], cards: [] });
});

test('cvRecord/cvLoad round trip split trees, full card records and active/rev without legacy fields', () => {
  let m = model('c:a', 't:topic');
  const a = G.cvTabOf(m, 'c:a');
  m = G.cvPlace(m, 'c:b', a, 'c:a', 'bottom');
  m = freeze(G.cvSetRatio(m, a, '', 0.37));
  const cards = freeze([
    { ...rec('a'), at: 'topic', rank: 3, fold: true, h: 230, pinned: 9, convo: true },
    { ...rec('b'), at: null, rank: 0, fold: false, h: 0 }
  ]);
  const stored = G.cvRecord(m, cards);
  assert.deepEqual(Object.keys(stored), ['v', 'activeTabId', 'tabs', 'cards', 'rev']);
  assert.equal(stored.v, 2);
  assert.equal('pinned' in stored.cards[0], false);
  assert.equal('convo' in stored.cards[0], false);
  assert.equal(stored.cards[0].h, 230);
  assert.equal(stored.cards[1].fold, false);
  assert.deepEqual(G.cvLoad(freeze(JSON.parse(JSON.stringify(stored)))),
    { m, cards: cards.map(({ pinned, convo, ...c }) => c) });
});

test('stripOrder lists main/users, board-home/pages/globals/sys with original bgal positions', () => {
  const cv = freeze(model('c:a', 't:b'));
  const gal = freeze(G.dock(G.dock(G.empty(), 'c:x'), 't:y'));
  const convo = ids(cv).map(id => ({ zone: 'convo', id }));
  assert.deepEqual(G.stripOrder({ cv, gal, globalCount: 2 }),
    [...convo, ...[-1, 0, 1, 3, 4, 5, 6, 7].map(pos => ({ zone: 'board', pos }))]);
  assert.deepEqual(G.stripOrder({ cv, gal, globalCount: 1, sys: ['git', 'workpanel'] }),
    [...convo, ...[-1, 0, 1, 3, 6, 4].map(pos => ({ zone: 'board', pos }))]);
  assert.deepEqual(G.stripOrder({ cv, gal, sys: [] }),
    [...convo, ...[-1, 0, 1].map(pos => ({ zone: 'board', pos }))]);
  assert.deepEqual(G.stripOrder(), [
    { zone: 'convo', id: 'main' }, { zone: 'board', pos: -1 },
    { zone: 'board', pos: 1 }, { zone: 'board', pos: 2 }, { zone: 'board', pos: 3 }
  ]);
});
