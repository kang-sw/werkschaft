'use strict';
// Ports of desktop/src/browser/{msg,batch,pool}.rs tests.
const test = require('node:test');
const assert = require('node:assert/strict');
const { parseRequest, MAX_ID, MAX_MESSAGE, PAGE_ZOOM } = require('../electron/browser-msg.cjs');
const { MAX_URL } = require('../electron/browser-guard.cjs');
const { coalesce, visibilityChange, Pool, Slot, MAX_LIVE } = require('../electron/browser-batch.cjs');

const B = () => ({ x: 10.5, y: 20, w: 640, h: 480 });
const parse = (msg) => parseRequest(msg && msg.op, msg).request || null;

test('every operation parses', () => {
  assert.deepEqual(parse({ op: 'open', id: 'c1', url: 'https://example.com/', bounds: B() }), {
    op: 'open', id: 'c1', url: 'https://example.com/', bounds: { x: 10.5, y: 20, w: 640, h: 480 }, visible: true,
  });
  assert.equal(parse({ op: 'open', id: 'c1', url: 'https://a.test/', bounds: B(), visible: false }).visible, false);
  for (const msg of [
    { op: 'navigate', id: 'a_b-9', url: 'https://x.test/' },
    { op: 'setBounds', id: 'c1', bounds: B() },
    { op: 'setVisible', id: 'c1', visible: false },
    { op: 'goBack', id: 'c1' }, { op: 'goForward', id: 'c1' }, { op: 'reload', id: 'c1' }, { op: 'close', id: 'c1' },
  ]) {
    const r = parse(msg);
    assert.ok(r, msg.op);
    assert.equal(r.op, msg.op);
    assert.ok(Object.isFrozen(r));
  }
  // The op may come apart from the fields (main passes msg.op, msg).
  assert.equal(parseRequest('close', { id: 'c1' }).request.id, 'c1');
});

test('malformed, unknown or oversized messages are dropped', () => {
  const longId = 'a'.repeat(MAX_ID + 1);
  const longUrl = `https://example.com/${'a'.repeat(MAX_URL)}`;
  for (const bad of [
    { op: 'open', id: 'c1' },
    { op: 'evaluate', id: 'c1', script: '1' },
    { op: 'close', id: 'c1', extra: true },
    { op: 'close' },
    { op: 'close', id: '' },
    { op: 'close', id: 'has space' },
    { op: 'close', id: 'a/b' },
    { op: 'close', id: longId },
    { op: 'close', id: 5 },
    { op: 'setVisible', id: 'c1', visible: 'yes' },
    { op: 'setVisible', id: 'c1' },
    { op: 'navigate', id: 'c1', url: longUrl },
    { op: 'navigate', id: 'c1', url: 5 },
    { op: 'setBounds', id: 'c1', bounds: { x: 0, y: 0, w: -1, h: 5 } },
    { op: 'setBounds', id: 'c1', bounds: { x: 1e9, y: 0, w: 5, h: 5 } },
    { op: 'setBounds', id: 'c1', bounds: { x: 0, y: 0, w: 99999, h: 5 } },
    { op: 'setBounds', id: 'c1', bounds: { x: 0, y: 0, w: 5, h: 5, z: 1 } },
    { op: 'setBounds', id: 'c1', bounds: { x: 0, y: 0, w: null, h: 5 } },
    { op: 'setBounds', id: 'c1', bounds: { x: NaN, y: 0, w: 5, h: 5 } },
    { op: 'setBounds', id: 'c1', bounds: { x: 0, y: 0, w: Infinity, h: 5 } },
    { op: 'setBounds', id: 'c1', bounds: { x: '1', y: 0, w: 5, h: 5 } },
    { op: 'setBounds', id: 'c1', bounds: [0, 0, 5, 5] },
    { op: 'setBounds', id: 'c1' },
    { op: 'close', id: 'c1', pad: ' '.repeat(MAX_MESSAGE) },
    { op: '__proto__', id: 'c1' },
    { op: 'toString', id: 'c1' },
  ]) {
    assert.equal(parse(bad), null, JSON.stringify(bad).slice(0, 90));
  }
  assert.equal(parseRequest('close', { op: 'reload', id: 'c1' }).request, undefined, 'op mismatch');
  for (const weird of [null, 7, 'close', [], new Date()]) {
    assert.equal(parseRequest('close', weird).request, undefined);
  }
  const cyclic = { id: 'c1' };
  cyclic.self = cyclic;
  assert.equal(parseRequest('close', cyclic).reason, 'shape');
  const hostile = Object.defineProperty({ id: 'c1' }, 'boom', { enumerable: true, get() { throw new Error('x'); } });
  assert.equal(parseRequest('close', hostile).request, undefined, 'never throws');
});

test('browser.v2 operations parse to exactly their declared fields', () => {
  const open = { op: 'open', id: 'c1', url: 'https://example.com/', bounds: B(), visible: true };
  const cardKey = 'k'.repeat(MAX_ID);
  for (const msg of [
    { ...open, cardKey },
    { ...open, cardKey, covered: true },
    { op: 'setCover', id: 'c1', covered: false },
    { op: 'snapshotReady', id: 'c1', gen: 1 },
    { op: 'snapshotReady', id: 'c1', gen: Number.MAX_SAFE_INTEGER },
    ...PAGE_ZOOM.map((zoomPercent) => ({ op: 'setPageZoom', id: 'c1', zoomPercent })),
    { op: 'resetPageZoom', id: 'c1' }, { op: 'stop', id: 'c1' }, { op: 'hardReload', id: 'c1' },
    ...['copy', 'cut', 'paste', 'focus'].map((action) => ({ op: 'edit', id: 'c1', action })),
    { op: 'openExternal', id: 'c1', url: 'https://example.com/' },
    { op: 'discard', cardKey },
  ]) {
    const r = parse(msg);
    assert.deepEqual(r, msg);
    assert.ok(Object.isFrozen(r), msg.op);
  }
});

test('malformed browser.v2 messages are dropped', () => {
  const open = { op: 'open', id: 'c1', url: 'https://example.com/', bounds: B() };
  const longKey = 'k'.repeat(MAX_ID + 1);
  const longUrl = `https://example.com/${'a'.repeat(MAX_URL)}`;
  for (const [msg, reason] of [
    [{ ...open, covered: false }, 'covered'],
    [{ ...open, cardKey: 'k', covered: 1 }, 'covered'],
    [{ ...open, cardKey: '' }, 'cardKey'],
    [{ ...open, cardKey: longKey }, 'cardKey'],
    [{ ...open, cardKey: 'a:b' }, 'cardKey'],
    [{ ...open, cardKey: undefined }, 'cardKey'],
    [{ op: 'navigate', id: 'c1', url: 'https://example.com/', cardKey: 'k' }, 'field'],
    [{ op: 'setCover', id: 'c1' }, 'missing'],
    [{ op: 'setCover', id: 'c1', covered: 'yes' }, 'covered'],
    [{ op: 'snapshotReady', id: 'c1' }, 'missing'],
    ...[0, -1, 1.5, '1', null, NaN, Infinity, Number.MAX_SAFE_INTEGER + 1]
      .map((gen) => [{ op: 'snapshotReady', id: 'c1', gen }, 'gen']),
    ...[0, 24, 101, 501, '100', null].map((zoomPercent) => [{ op: 'setPageZoom', id: 'c1', zoomPercent }, 'zoomPercent']),
    [{ op: 'resetPageZoom', id: 'c1', zoomPercent: 100 }, 'field'],
    [{ op: 'stop', id: 'a b' }, 'id'],
    [{ op: 'hardReload' }, 'missing'],
    [{ op: 'edit', id: 'c1', action: 'selectAll' }, 'action'],
    [{ op: 'edit', id: 'c1' }, 'missing'],
    [{ op: 'openExternal', id: 'c1' }, 'missing'],
    [{ op: 'openExternal', id: 'c1', url: longUrl }, 'url'],
    [{ op: 'openExternal', id: 'c1', url: 5 }, 'url'],
    [{ op: 'discard' }, 'missing'],
    [{ op: 'discard', cardKey: 'k', id: 'c1' }, 'field'],
    [{ op: 'discard', cardKey: longKey }, 'cardKey'],
  ]) {
    assert.deepEqual(parseRequest(msg.op, msg), { reason }, JSON.stringify(msg).slice(0, 90));
  }
});

// --- batch.rs -------------------------------------------------------------

const J = {
  B: (id, n) => ({ t: 'B', id, n }), V: (id, on) => ({ t: 'V', id, on }), Nav: (id) => ({ t: 'Nav', id }),
  All: () => ({ t: 'All' }), Seen: (id) => ({ t: 'Seen', id }),
};
const slot = (j) => ({
  B: () => Slot.bounds(j.id), V: () => Slot.visible(j.id, j.on), Nav: () => Slot.fence(j.id), All: () => Slot.all(), Seen: () => Slot.free(),
}[j.t]());
const run = (jobs) => coalesce(jobs, slot);

test('a burst of rectangles applies only the latest', () => {
  const jobs = Array.from({ length: 60 }, (_, n) => J.B('a', n));
  assert.deepEqual(run(jobs), [J.B('a', 59)]);
  assert.deepEqual(run([J.V('a', false), J.V('a', true), J.V('a', false)]), [J.V('a', false)]);
  assert.deepEqual(run([]), []);
  assert.deepEqual(run([J.B('a', 1)]), [J.B('a', 1)]);
});

test('each child keeps its own latest placement', () => {
  const got = run([J.B('a', 1), J.B('b', 1), J.B('a', 2), J.V('b', false), J.B('b', 2)]);
  assert.deepEqual(got, [J.B('a', 2), J.V('b', false), J.B('b', 2)]);
});

test('a show follows its bounds and a hide comes before them', () => {
  assert.deepEqual(run([J.V('a', true), J.B('a', 2)]), [J.B('a', 2), J.V('a', true)]);
  assert.deepEqual(run([J.V('a', false), J.B('a', 2), J.V('a', true)]), [J.B('a', 2), J.V('a', true)]);
  assert.deepEqual(run([J.B('a', 2), J.V('a', false)]), [J.V('a', false), J.B('a', 2)]);
  assert.deepEqual(run([J.V('a', false), J.B('a', 3)]), [J.V('a', false), J.B('a', 3)]);
});

test('no placement crosses a structural job', () => {
  assert.deepEqual(run([J.B('a', 1), J.V('a', true), J.Nav('a'), J.B('a', 2), J.B('a', 3)]),
    [J.B('a', 1), J.V('a', true), J.Nav('a'), J.B('a', 3)]);
  assert.deepEqual(run([J.B('a', 1), J.B('b', 1), J.All(), J.B('a', 2), J.B('b', 2)]),
    [J.B('a', 1), J.B('b', 1), J.All(), J.B('a', 2), J.B('b', 2)]);
  assert.deepEqual(run([J.B('a', 1), J.Nav('b'), J.B('a', 2)]), [J.Nav('b'), J.B('a', 2)]);
});

test("a global fence keeps every child's placement before it", () => {
  assert.deepEqual(run([J.V('a', true), J.All(), J.B('a', 1)]), [J.V('a', true), J.All(), J.B('a', 1)]);
  assert.deepEqual(run([J.B('a', 1), J.V('a', true), J.All(), J.B('a', 2), J.V('a', true)]),
    [J.B('a', 1), J.V('a', true), J.All(), J.B('a', 2), J.V('a', true)]);
});

test("the engine's reports keep their place and fence nothing", () => {
  assert.deepEqual(run([J.B('a', 1), J.Seen('a'), J.B('a', 2), J.Seen('b')]), [J.Seen('a'), J.B('a', 2), J.Seen('b')]);
});

test('a visibility already applied is not applied again', () => {
  assert.equal(visibilityChange(null, true), true, 'the first apply always runs');
  assert.equal(visibilityChange(null, false), false);
  assert.equal(visibilityChange(true, true), null);
  assert.equal(visibilityChange(false, false), null);
  assert.equal(visibilityChange(true, false), false);
  assert.equal(visibilityChange(false, true), true);
});

// --- pool.rs --------------------------------------------------------------

test('the cap is three and a fourth child evicts the least recently used', () => {
  assert.equal(MAX_LIVE, 3);
  const pool = new Pool();
  for (const [id, v] of [['a', 1], ['b', 2], ['c', 3]]) assert.equal(pool.insert(id, v), undefined);
  assert.equal(pool.size, 3);
  assert.deepEqual(pool.insert('d', 4), ['a', 1]);
  assert.deepEqual(pool.ids(), ['b', 'c', 'd']);
});

test("use refreshes a child's place; peek does not", () => {
  const pool = new Pool();
  for (const [id, v] of [['a', 1], ['b', 2], ['c', 3]]) pool.insert(id, v);
  assert.equal(pool.touch('a'), 1);
  assert.deepEqual(pool.insert('d', 4), ['b', 2]);
  assert.deepEqual(pool.ids(), ['c', 'a', 'd']);
  assert.equal(pool.touch('missing'), undefined);
  assert.equal(pool.peek('c'), 3);
  assert.deepEqual(pool.ids(), ['c', 'a', 'd']);
});

test('inserting a known id replaces it; remove and drain empty the pool', () => {
  const pool = new Pool();
  pool.insert('a', 1);
  pool.insert('b', 2);
  assert.deepEqual(pool.insert('a', 9), ['a', 1]);
  assert.deepEqual(pool.ids(), ['b', 'a']);
  assert.equal(pool.remove('a'), 9);
  assert.equal(pool.remove('a'), undefined);
  assert.ok(!pool.contains('a'));
  assert.deepEqual(pool.drain(), [['b', 2]]);
  assert.equal(pool.size, 0);
});
