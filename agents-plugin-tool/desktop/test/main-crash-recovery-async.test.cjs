'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { LOCAL_CHANNELS, isConnectUrl } = require('../electron/local-pages.cjs');
const { senderEvent } = require('./e1-fakes.cjs');
const { PIN, startApp, crashWindow, crashFiles, sendBreadcrumb } = require('./main-harness.cjs');

// Hold only the first matching operation. Other scans and persistence still
// use the real filesystem, including a later scan of the same directory.
function holdNext(t, method, target) {
  const original = fs.promises[method];
  let enter, release, count = 0;
  const entered = new Promise(resolve => { enter = resolve; });
  const held = new Promise(resolve => { release = resolve; });
  t.mock.method(fs.promises, method, async (file, ...args) => {
    if (file === target && ++count === 1) {
      enter();
      await held;
    }
    return original(file, ...args);
  });
  return { entered, release, count: () => count };
}

async function beforeEscalation(t) {
  const s = await startApp(t);
  crashWindow(s.main);
  crashWindow(s.main);
  await s.ring.whenIdle();
  assert.deepEqual(s.main.reloads, ['force', 'force']);
  return s;
}

async function retry(s) {
  s.ipcMain.deliver(LOCAL_CHANNELS.ACTION, senderEvent(s.contents), 'retry');
  await s.hooks.waitForConnection();
  assert.equal(s.contents.getURL(), PIN + '/');
  assert.equal(s.pages.failure(), null);
}

test('a healthy pin reloads immediately while Crashpad readdir stalls', async t => {
  const s = await startApp(t);
  const dir = s.app.getPath('crashDumps');
  const blocked = holdNext(t, 'readdir', dir);
  const sync = t.mock.method(fs, 'readdirSync');
  const timestamp = s.clock.now();
  sendBreadcrumb(s, 1, { message: 'failed ghp_' + 'z'.repeat(36) });
  try {
    crashWindow(s.main);
    assert.deepEqual(s.main.reloads, ['force']);
    assert.equal(s.pages.failure(), null);
    assert.equal(sync.mock.callCount(), 0);
    await blocked.entered;
    s.clock.advance(1);
    s.contents.emit('did-navigate', {}, PIN + '/');
    sendBreadcrumb(s, 1, { message: 'replacement' });
  } finally {
    blocked.release();
  }
  const rows = await crashFiles(s);
  assert.equal(blocked.count(), 1);
  assert.equal(rows.length, 1);
  assert.equal(rows[0].timestamp, timestamp);
  assert.deepEqual(rows[0].entries.map(e => e.message), ['failed [redacted]']);
  assert.equal(rows[0].latestDump, null);
});

test('escalation shows the card before stat and shares one scan even when a dump disappears', async t => {
  const s = await beforeEscalation(t);
  const dir = s.app.getPath('crashDumps');
  const moving = path.join(dir, 'moving.dmp');
  const kept = path.join(dir, 'kept.dmp');
  fs.writeFileSync(kept, '');
  fs.utimesSync(kept, 100, 100);
  fs.writeFileSync(moving, '');
  const scans = t.mock.method(fs.promises, 'readdir');
  const sync = t.mock.method(fs, 'statSync');
  const blocked = holdNext(t, 'stat', moving);
  const loads = s.main.loaded.length;
  try {
    crashWindow(s.main, { reason: 'oom', exitCode: 137 });
    assert.equal(s.main.loaded.length, loads + 1);
    assert.ok(isConnectUrl(s.contents.getURL()));
    s.contents.emit('did-finish-load');
    const card = s.contents.sentOn(LOCAL_CHANNELS.RECOVERY).at(-1);
    assert.equal(card.kind, 'renderer-crash-loop');
    assert.equal(card.reason, 'oom');
    assert.equal(card.latestDump, null);
    assert.equal(sync.mock.callCount(), 0);
    await blocked.entered;
    fs.unlinkSync(moving);
  } finally {
    blocked.release();
  }
  const rows = await crashFiles(s);
  assert.equal(scans.mock.calls.filter(call => call.arguments[0] === dir).length, 1);
  assert.equal(blocked.count(), 1);
  assert.equal(rows.length, 3);
  assert.equal(rows.find(row => row.reason === 'oom').latestDump, 'kept.dmp');
  const cards = s.contents.sentOn(LOCAL_CHANNELS.RECOVERY).filter(card => card?.kind === 'renderer-crash-loop');
  assert.deepEqual(cards.map(card => card.latestDump), [null, 'kept.dmp']);
  assert.equal(s.main.loaded.length, loads + 1, 'dump metadata must not reload the page');
});

test('a newer escalation after Retry wins even when the older lookup finishes last', async t => {
  const s = await beforeEscalation(t);
  const dir = s.app.getPath('crashDumps');
  const old = path.join(dir, 'old.dmp');
  fs.writeFileSync(old, '');
  fs.utimesSync(old, 100, 100);
  const blocked = holdNext(t, 'stat', old);
  const flush = t.mock.method(s.ring, 'flush');
  let current;
  try {
    crashWindow(s.main, { reason: 'old', exitCode: 1 });
    await blocked.entered;
    await retry(s);
    fs.writeFileSync(path.join(dir, 'new.dmp'), '');
    crashWindow(s.main);
    crashWindow(s.main);
    crashWindow(s.main, { reason: 'new', exitCode: 2 });
    s.contents.emit('did-finish-load');
    // Writes are serialized behind the old incident. The new card must
    // receive its dump independently of that writer queue.
    assert.equal(await flush.mock.calls.at(-1).result.dump, 'new.dmp');
    current = s.pages.failure();
    assert.equal(current.reason, 'new');
    assert.equal(current.latestDump, 'new.dmp');
  } finally {
    blocked.release();
  }
  const rows = await crashFiles(s);
  assert.equal(rows.find(row => row.reason === 'old').latestDump, 'old.dmp');
  assert.equal(rows.find(row => row.reason === 'new').latestDump, 'new.dmp');
  assert.equal(s.pages.failure(), current);
  assert.equal(s.contents.sentOn(LOCAL_CHANNELS.RECOVERY).at(-1), current);
});

for (const boundary of ['Retry', 'card replacement', 'window close', 'finalization']) {
  test('a late dump cannot revive a crash card after ' + boundary, async t => {
    const s = await beforeEscalation(t);
    const file = path.join(s.app.getPath('crashDumps'), 'late.dmp');
    fs.writeFileSync(file, '');
    const blocked = holdNext(t, 'stat', file);
    let expected = null, pushes;
    try {
      crashWindow(s.main);
      await blocked.entered;
      assert.equal(s.pages.failure().latestDump, null);
      if (boundary === 'Retry') await retry(s);
      if (boundary === 'card replacement') expected = s.pages.showRecovery({ reason: 'connection failed' });
      if (boundary === 'window close') s.main.emit('closed');
      if (boundary === 'finalization') s.hooks.finalize();
      assert.equal(s.pages.failure(), expected);
      pushes = s.contents.sentOn(LOCAL_CHANNELS.RECOVERY).length;
    } finally {
      blocked.release();
    }
    const rows = await crashFiles(s);
    assert.equal(rows.filter(row => row.latestDump === 'late.dmp').length, 1);
    assert.equal(s.pages.failure(), expected);
    assert.equal(s.contents.sentOn(LOCAL_CHANNELS.RECOVERY).length, pushes);
  });
}
