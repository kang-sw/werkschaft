'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const identity = require('../electron/identity.cjs');
const { createCrashBreadcrumbs } = require('../electron/crash-breadcrumbs.cjs');
const { FakeClock } = require('./e1-fakes.cjs');

function fixture(t) {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'ws-crumbs-'));
  const paths = identity.paths(root);
  const clock = new FakeClock();
  const logs = [];
  const ring = createCrashBreadcrumbs({ paths, log: line => logs.push(line), now: clock.now });
  t.after(async () => {
    await ring.whenIdle();
    fs.rmSync(root, { recursive: true, force: true });
  });
  function records() {
    return fs.readdirSync(paths.logs).filter(name => /^crash-breadcrumbs-\d+\.json$/.test(name))
      .map(name => JSON.parse(fs.readFileSync(path.join(paths.logs, name), 'utf8')));
  }
  return { ring, clock, paths, logs, records };
}

function entry(seq, message = 'load') {
  return { seq, t: 1700000000000, kind: 'lifecycle', message };
}

test('the main sink validates the entire flat IPC batch before advancing its sequence', t => {
  const { ring } = fixture(t);
  const first = entry(1);
  const bad = [
    null, {}, { entries: [] }, { entries: [first], fatal: 1 }, { entries: [first], extra: 'x' },
    { entries: [first, first] }, { entries: [entry(2), first] }, { entries: [first, null] },
    { entries: new Array(2) }, { entries: Array.from({ length: 33 }, (_, i) => entry(i + 1)) },
    { entries: [{ seq: 1, t: 1, kind: 'error' }] },
    { entries: [{ ...first, get message() { throw new Error('must not access'); } }] },
  ];
  for (const change of [
    { kind: 'log' }, { seq: 0 }, { seq: 1.5 }, { seq: 2 ** 53 }, { t: -1 }, { t: '123' },
    { t: 8640000000000001 }, { message: {} }, { source: [] }, { tab: null },
    { stack: 'no' }, { data: { token: 'no' } }, { message: 'é'.repeat(1025) },
    { source: 'é'.repeat(257) }, { session: 'é'.repeat(65) }, { tab: 'é'.repeat(65) },
  ]) bad.push({ entries: [{ ...first, ...change }] });
  for (const batch of bad) assert.equal(ring.accept(batch), false);
  assert.deepEqual(ring.snapshot(), []);
  const valid = { ...entry(1, 'é'.repeat(1024)), source: 'é'.repeat(256), session: 'é'.repeat(64), tab: 'é'.repeat(64) };
  assert.equal(ring.accept({ entries: [valid, entry(3, '')] }), true);
  assert.equal(ring.accept({ entries: [entry(3), entry(4)] }), false);
  assert.deepEqual(ring.snapshot(), [valid, entry(3, '')]);
});

test('the IPC byte limit includes UTF-8, JSON quoting and the fatal flag before scrubbing', t => {
  const { ring } = fixture(t);
  const entries = Array.from({ length: 32 }, (_, i) => entry(i + 1, 'é'.repeat(1024)));
  const batch = { entries, fatal: true };
  // Spread the padding over two entries so neither field exceeds its own cap.
  entries[30].message = 'token="secret"';
  entries[31].message = '';
  const padding = 65536 - Buffer.byteLength(JSON.stringify(batch));
  entries[30].message += 'x'.repeat(Math.floor(padding / 2));
  entries[31].message = 'x'.repeat(Math.ceil(padding / 2));
  assert.equal(Buffer.byteLength(JSON.stringify(batch)), 65536);
  entries[31].message += 'x';
  assert.equal(ring.accept(batch), false);
  entries[31].message = entries[31].message.slice(1);
  assert.equal(ring.accept(batch), true);
  assert.equal(ring.snapshot().length, 32);
});

test('normal mirroring keeps the newest 500 shell and session entries in RAM without touching disk', async t => {
  const { ring, paths, logs } = fixture(t);
  const events = Array.from({ length: 1030 }, (_, i) =>
    i % 2 ? entry(i + 1) : { ...entry(i + 1), session: 'session-a', tab: 'terminal' });
  const expected = structuredClone(events.slice(-500));
  const io = ['mkdirSync', 'openSync', 'writeFileSync', 'appendFileSync', 'readdirSync', 'statSync']
    .map(method => t.mock.method(fs, method));
  for (const method of ['mkdir', 'readdir', 'stat', 'writeFile']) io.push(t.mock.method(fs.promises, method));
  try {
    for (let i = 0; i < events.length; i += 32) {
      assert.equal(ring.accept({ entries: events.slice(i, i + 32) }), true);
    }
    assert.equal(ring.flush({ event: 'responsive' }), undefined);
    assert.equal(ring.flush({ event: 'did-fail-load' }), undefined);
    await ring.whenIdle();
    for (const fn of io) assert.equal(fn.mock.callCount(), 0, fn.name);
  } finally {
    t.mock.restoreAll();
  }
  assert.equal(fs.existsSync(paths.logs), false);
  assert.deepEqual(logs, []);
  events.at(-1).message = 'mutated input';
  const copy = ring.snapshot();
  copy[0].message = 'mutated output';
  copy.pop();
  assert.deepEqual(ring.snapshot(), expected);
  ring.reset();
  assert.deepEqual(ring.snapshot(), []);
  assert.equal(ring.accept({ entries: [entry(1)] }), true);
});

test('direct IPC submissions and crash context are masked in RAM and in standalone crash files', async t => {
  const { ring, paths, records, clock } = fixture(t);
  fs.mkdirSync(paths.crashDumps);
  fs.writeFileSync(path.join(paths.crashDumps, 'latest.dmp'), 'opaque dump');
  const messages = [
    'request https://privateUser:privateValue@example.test/a',
    'fetch /bundle?x=privateValue#privateFragment', '/asset#privateValue',
    'Bearer privateValue', 'Authorization: Basic privateValue',
    'Cookie: one=privateValue; two=privateValue', 'Set-Cookie: a=privateValue',
    '{"nested":{"session_key":"privateValue"}}', 'api-key=privateValue',
    'code_challenge=privateValue', 'device_code=privateValue', 'verifier=privateValue',
    'state=privateValue', 'otp=privateValue', 'ws_dashboard_localhost=privateValue',
    'eyJprivateValue.abcdefgh.privateValue', '0123456789abcdef0123456789abcdef',
    '<input type="password" value="privateValue">', '<script>privateValue</script>',
    'ws_dashboard_screenshot_render=privateValue',
    'Basic ajph; trailing',
    ...['sk-', 'ghp_', 'AIza'].map(prefix => 'failed ' + prefix + 'z'.repeat(36)),
  ];
  const entries = messages.map((message, i) => entry(i + 1, message));
  entries.push({ ...entry(entries.length + 1), source: '/a?x=privateValue', session: 'secret=privateValue', tab: 'otp=privateValue' });
  assert.equal(ring.accept({ entries }), true);
  const snapshot = ring.snapshot();
  assert.deepEqual(snapshot.slice(-4, -1).map(e => e.message), Array(3).fill('failed [redacted]'));
  const { dump, completion } = ring.flush({
    event: 'render-process-gone', view: 'secondary', id: 8, reason: 'Cookie: x=privateValue', exitCode: -9,
    url: 'https://privateUser:privateValue@example.test/session?x=privateValue#privateFragment',
  });
  assert.ok(dump instanceof Promise && completion instanceof Promise);
  const timestamp = clock.now();
  ring.reset();
  clock.advance(1);
  assert.equal(await dump, 'latest.dmp');
  await completion;
  const rows = records();
  assert.equal(snapshot.length, entries.length);
  assert.equal(snapshot.at(-1).message, 'load');
  assert.deepEqual(rows, [{
    event: 'render-process-gone', view: 'secondary', id: 8, reason: rows[0].reason, exitCode: -9,
    url: 'https://example.test/session', timestamp, processType: 'renderer',
    latestDump: 'latest.dmp', entries: snapshot,
  }]);
  assert.doesNotMatch(JSON.stringify(rows), /privateUser|privateValue|privateFragment|0123456789abcdef|ajph/);
});

test('fatal flushes are limited across resets without throttling renderer incidents', async t => {
  const { ring, clock, records } = fixture(t);
  const fatal = () => ring.flush({ event: 'fatal' });
  const first = fatal();
  ring.reset();
  clock.advance(9999);
  assert.equal(fatal(), undefined);
  const incident = ring.flush({ event: 'unresponsive' });
  await Promise.all([first.completion, incident.completion]);
  assert.deepEqual(records().map(row => row.event).sort(), ['fatal', 'unresponsive']);
  clock.advance(1);
  await fatal().completion;
  assert.equal(records().filter(row => row.event === 'fatal').length, 2);
});

test('same-millisecond incidents across hosts retain ten newest files without reading old diagnostics', async t => {
  const { ring, clock, paths, records, logs } = fixture(t);
  const replacement = createCrashBreadcrumbs({ paths, log: line => logs.push(line), now: clock.now });
  fs.mkdirSync(paths.logs);
  const other = path.join(paths.logs, 'shell.log');
  fs.writeFileSync(other, 'keep');
  const syncRead = t.mock.method(fs, 'readFileSync');
  const read = t.mock.method(fs.promises, 'readFile');
  const write = t.mock.method(fs.promises, 'writeFile');
  for (let id = 1; id <= 12; id++) {
    const host = id <= 6 ? ring : replacement;
    host.flush({ event: 'render-process-gone', id });
  }
  await ring.whenIdle();
  assert.equal(syncRead.mock.callCount(), 0);
  assert.equal(read.mock.callCount(), 0);
  assert.equal(write.mock.callCount(), 12);
  for (const call of write.mock.calls) assert.equal(call.arguments[2].flag, 'wx');
  t.mock.restoreAll();
  assert.deepEqual(logs, []);
  assert.equal(fs.readFileSync(other, 'utf8'), 'keep');
  assert.deepEqual(records().map(row => row.id).sort((a, b) => a - b), [3, 4, 5, 6, 7, 8, 9, 10, 11, 12]);
});
