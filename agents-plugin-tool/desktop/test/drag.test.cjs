'use strict';
// drag.rs tests ported to electron/drag.cjs.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { parseDragRequest, checkedPaths, DragSlot, createDragger, MAX_DRAG_MS, MAX_PATHS } = require('../electron/drag.cjs');

const TICKET = '0123456789abcdef0123456789abcdef';

function tmp(t) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ws-drag-'));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  return dir;
}

test('only a 32-hex ticket is accepted, bare or in a bounded request', () => {
  assert.deepEqual(parseDragRequest(TICKET), { ticket: TICKET });
  assert.deepEqual(parseDragRequest({ ticket: TICKET }), { ticket: TICKET });
  assert.deepEqual(parseDragRequest({ ticket: TICKET, id: 4 }), { ticket: TICKET, id: 4 });
  for (const bad of [TICKET.toUpperCase(), TICKET.slice(1), TICKET + '0', ' ' + TICKET, '', '../../etc/passwd']) {
    assert.deepEqual(parseDragRequest(bad), { error: 'bad_ticket' }, bad);
  }
  assert.deepEqual(parseDragRequest({ ticket: 'zz' }), { error: 'bad_ticket' });
  for (const bad of [null, 5, [TICKET], { ticket: TICKET, path: '/etc' }, { ticket: TICKET, id: 0 }, { ticket: TICKET, id: 'x'.repeat(200) }]) {
    assert.deepEqual(parseDragRequest(bad), { error: 'bad_request' }, JSON.stringify(bad));
  }
});

test('paths must be absolute, existing, NUL-free and bounded', (t) => {
  const dir = tmp(t);
  const file = path.join(dir, 'a.txt');
  fs.writeFileSync(file, 'x');
  assert.deepEqual(checkedPaths([file, dir]), [file, dir]);
  for (const bad of [[], 'x', [path.join(dir, 'missing')], ['relative.txt'], [file + '\0'], [file, 3], new Array(MAX_PATHS + 1).fill(file)]) {
    assert.equal(checkedPaths(bad), null);
  }
  assert.equal(checkedPaths([file], { fs: { existsSync: () => { throw new Error('denied'); } } }), null);
});

test('the slot is single; a stale or earlier-epoch holder is taken over; a stale release frees nothing', () => {
  let now = 0;
  const slot = new DragSlot(() => now);
  const first = slot.tryAcquire(0);
  assert.ok(first);
  assert.equal(slot.tryAcquire(0), null);
  now = MAX_DRAG_MS;
  const second = slot.tryAcquire(0);
  assert.ok(second && second !== first);
  slot.release(first);
  assert.equal(slot.tryAcquire(0), null, 'the old token released nothing');
  const third = slot.tryAcquire(1);
  assert.ok(third, 'a new page generation takes over');
  slot.release(third);
  assert.ok(slot.tryAcquire(1));
});

test('a drag redeems its ticket, checks the paths and starts an OS drag', async (t) => {
  const dir = tmp(t);
  const file = path.join(dir, 'board.zip');
  fs.writeFileSync(file, 'x');
  const icon = { isEmpty: () => false };
  const redeemed = [];
  const runtime = { redeemDrag: async (ticket) => { redeemed.push(ticket); return [file]; } };
  const app = { getFileIcon: async () => icon };
  const dragger = createDragger({ runtime, app });
  const started = [];
  const contents = { startDrag: (item) => started.push(item), isDestroyed: () => false };
  assert.deepEqual(await dragger.start(contents, { ticket: TICKET }), { ok: true });
  assert.deepEqual(redeemed, [TICKET]);
  assert.equal(started.length, 1);
  assert.deepEqual(started[0].files, [file]);
  assert.equal(started[0].icon, icon);
  assert.equal(dragger.slot.held, null, 'the slot is released after the drag');

  assert.deepEqual(await dragger.start(contents, 'nope'), { ok: false, error: 'bad_ticket' });
  const refusing = createDragger({ runtime: { redeemDrag: async () => { throw new Error('refused'); } }, app });
  assert.deepEqual(await refusing.start(contents, TICKET), { ok: false, error: 'ticket_refused' });
  const outside = createDragger({ runtime: { redeemDrag: async () => ['relative/path'] }, app });
  assert.deepEqual(await outside.start(contents, TICKET), { ok: false, error: 'ticket_refused' });
  assert.deepEqual(await createDragger({ app }).start(contents, TICKET), { ok: false, error: 'drag_unavailable' });
  assert.equal(started.length, 1);
});

test('the app icon stands in when the file has none; no icon at all is unavailable', async (t) => {
  const dir = tmp(t);
  const file = path.join(dir, 'a');
  fs.writeFileSync(file, 'x');
  const runtime = { redeemDrag: async () => [file] };
  const fallback = { isEmpty: () => false, resize: () => fallback };
  const nativeImage = { createFromPath: (p) => { nativeImage.path = p; return fallback; } };
  const app = { getFileIcon: async () => ({ isEmpty: () => true }) };
  const started = [];
  const contents = { startDrag: (item) => started.push(item) };
  assert.deepEqual(await createDragger({ runtime, app, nativeImage, iconPath: '/icons/icon.png' }).start(contents, TICKET), { ok: true });
  assert.equal(started[0].icon, fallback);
  assert.equal(nativeImage.path, '/icons/icon.png');
  const empty = { createFromPath: () => ({ isEmpty: () => true }) };
  assert.deepEqual(await createDragger({ runtime, app, nativeImage: empty }).start(contents, TICKET), { ok: false, error: 'drag_unavailable' });
});

test('a second drag while one runs is busy', async (t) => {
  const dir = tmp(t);
  const file = path.join(dir, 'a');
  fs.writeFileSync(file, 'x');
  let release;
  const runtime = { redeemDrag: () => new Promise((resolve) => { release = () => resolve([file]); }) };
  const dragger = createDragger({ runtime, app: { getFileIcon: async () => ({ isEmpty: () => false }) } });
  const contents = { startDrag() {} };
  const first = dragger.start(contents, TICKET, 0);
  assert.deepEqual(await dragger.start(contents, TICKET, 0), { ok: false, error: 'busy' });
  release();
  assert.deepEqual(await first, { ok: true });
});
