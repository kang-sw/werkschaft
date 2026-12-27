import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createCardOpen, parseCardOpen, HELD_LIMIT, SEEN_LIMIT } from './card-open.ts';

// page is a session page: its card APIs record each call.
function page(mounted = true) {
  const calls: unknown[][] = [];
  const state = { mounted, fail: '' };
  const cards = createCardOpen(() => ({
    WsCards: { bound: () => state.mounted },
    WsPreview: { open: (path, options) => {
      if (path === state.fail) throw new Error('cannot open');
      calls.push(['preview', path, options]);
      return null;
    } },
    WsFiles: { open: (location, options) => { calls.push(['explorer', location, options]); return null; } },
  }));
  return { ...cards, calls, state, paths: () => calls.map((call) => call[1]) };
}
const preview = (id: string, path = `${id}.txt`, more = {}) => ({ request_id: id, kind: 'preview', path, focus: true, ...more });

test('a preview opens as a kept, quiet card with its line and focus', () => {
  const p = page();
  p.receive('s', preview('1', 'sub/a.txt', { line: 7, focus: false }), false);
  p.receive('s', preview('2', 'b.txt'), false);
  assert.deepEqual(p.calls, [
    ['preview', 'sub/a.txt', { keep: true, quiet: true, show: false, line: 7 }],
    ['preview', 'b.txt', { keep: true, quiet: true, show: true }],
  ]);
});

test('an explorer reuses the card at its folder; an empty dir is the session root', () => {
  const p = page();
  p.receive('s', { request_id: '1', kind: 'explorer', dir: '', focus: true }, false);
  p.receive('s', { request_id: '2', kind: 'explorer', dir: 'sub/deep', focus: false }, false);
  assert.deepEqual(p.calls, [
    ['explorer', { dir: '' }, { reuse: true, show: true }],
    ['explorer', { dir: 'sub/deep' }, { reuse: true, show: false }],
  ]);
});

test('a request ID counts once, in a bounded memory', () => {
  const p = page();
  p.receive('s', preview('1'), false);
  p.receive('s', preview('1'), false);
  assert.equal(p.calls.length, 1);
  for (let n = 2; n <= SEEN_LIMIT; n++) p.receive('s', preview(String(n)), false);
  p.receive('s', preview('1'), false);
  assert.equal(p.calls.length, SEEN_LIMIT, 'the first ID is still remembered at the limit');
  p.receive('s', preview('new'), false);
  p.receive('s', preview('1'), false);
  assert.equal(p.calls.length, SEEN_LIMIT + 2, 'the oldest ID is forgotten past the limit');
});

test('requests wait for the card framework and then open once, in order', () => {
  const p = page(false);
  p.receive('s', preview('1'), false);
  p.receive('s', preview('2'), false);
  p.receive('s', preview('1'), false);
  p.flush('s', false);
  assert.deepEqual(p.calls, []);
  p.state.mounted = true;
  p.flush('s', false);
  p.flush('s', false);
  assert.deepEqual(p.paths(), ['1.txt', '2.txt']);
});

test('a waiting request opens only in its own session', () => {
  const p = page(false);
  p.receive('a', preview('1'), false);
  p.state.mounted = true;
  p.receive('b', preview('2'), false);
  assert.deepEqual(p.paths(), ['2.txt']);
  p.flush('a', false);
  assert.deepEqual(p.paths(), ['2.txt', '1.txt']);
});

test('nothing opens while the page waits to reload for new assets', () => {
  const p = page();
  p.receive('s', preview('1'), true);
  p.flush('s', true);
  assert.deepEqual(p.calls, []);
  p.flush('s', false);
  assert.deepEqual(p.paths(), ['1.txt']);
});

test('the waiting list is bounded and keeps the newest', () => {
  const p = page(false);
  for (let n = 0; n <= HELD_LIMIT; n++) p.receive('s', preview(String(n)), false);
  p.state.mounted = true;
  p.flush('s', false);
  assert.equal(p.calls.length, HELD_LIMIT);
  assert.equal(p.paths()[0], '1.txt');
});

test('a card that fails to open does not stop the next one', (t) => {
  const log = t.mock.method(console, 'error', () => {});
  const p = page(false);
  p.state.fail = 'bad.txt';
  p.receive('s', preview('1', 'bad.txt'), false);
  p.receive('s', preview('2'), false);
  p.state.mounted = true;
  p.flush('s', false);
  assert.deepEqual(p.paths(), ['2.txt']);
  assert.equal(log.mock.callCount(), 1);
});

test('a malformed event is ignored and does not use up its request ID', () => {
  const p = page();
  const good = preview('1', 'a.txt', { line: 3 });
  const explorer = { request_id: '1', kind: 'explorer', dir: 'sub', focus: true };
  for (const bad of [
    undefined, null, 'card', 7, [], {},
    { ...good, request_id: '' }, { ...good, request_id: 1 },
    { ...good, kind: 'url' }, { ...good, kind: undefined },
    { ...good, path: '' }, { ...good, path: 7 }, { ...good, path: undefined },
    { ...good, path: '/etc/passwd' }, { ...good, path: 'a/../../b' },
    { ...good, line: 0 }, { ...good, line: -1 }, { ...good, line: 1.5 }, { ...good, line: '3' }, { ...good, line: null },
    { ...good, focus: undefined }, { ...good, focus: 'false' },
    { ...explorer, dir: undefined }, { ...explorer, dir: '/etc' }, { ...explorer, dir: '..' },
  ]) {
    assert.equal(parseCardOpen(bad), null, JSON.stringify(bad));
    p.receive('s', bad, false);
  }
  assert.deepEqual(p.calls, []);
  p.receive('s', good, false);
  assert.equal(p.calls.length, 1);
  assert.ok(parseCardOpen({ ...good, path: 'a..b/..c' }), 'dots inside a name are no parent folder');
});
