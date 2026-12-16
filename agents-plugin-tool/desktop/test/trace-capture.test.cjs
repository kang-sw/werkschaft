'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { createTraceCapture } = require('../electron/trace-capture.cjs');
const { Reservations } = require('../electron/downloads.cjs');
const { FakeClock } = require('./e1-fakes.cjs');
const MAX = 96 * 1024 * 1024;
const deferred = () => { let resolve; const promise = new Promise(r => { resolve = r; }); return { promise, resolve }; };

function setup(t, { size = 32, stop, start, clipboardFails = false, factory = createTraceCapture } = {}) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'trace-'));
  const copied = [], configs = [], statuses = [], reservations = new Reservations();
  let stops = 0;
  const controller = factory({
    app: { getPath: () => dir }, reservations,
    clipboard: { writeText(p) { if (clipboardFails) throw Error('denied'); copied.push(p); } },
    contentTracing: {
      async startRecording(config) { configs.push(config); if (start) await start(); },
      async stopRecording(output) {
        stops++;
        if (stop) await stop(output);
        else { fs.writeFileSync(output, ''); fs.truncateSync(output, size); }
      },
    },
    onStatus: s => statuses.push(s),
  });
  t.after(() => { controller.dispose(); fs.rmSync(dir, { recursive: true, force: true }); });
  return { controller, dir, copied, configs, statuses, reservations,
    stops: () => stops, saved: () => fs.readdirSync(dir).filter(n => n.endsWith('.pftrace')) };
}

test('manual rolling capture survives elapsed time and saturation, serializes toggles and saves once', async t => {
  const gate = deferred(), entered = deferred(), clock = new FakeClock();
  const module = { exports: {} };
  require('node:vm').runInNewContext(fs.readFileSync(require.resolve('../electron/trace-capture.cjs'), 'utf8'), {
    require, module, process, setTimeout: clock.setTimeout, clearTimeout: clock.clearTimeout,
    setInterval: () => assert.fail('capture must not schedule automatic saturation/timeout stops'),
  });
  const s = setup(t, { factory: module.exports.createTraceCapture, start: () => { entered.resolve(); return gate.promise; } });
  const starting = s.controller.toggle();
  await entered.promise;
  assert.equal((await s.controller.toggle()).phase, 'starting');
  gate.resolve(); await starting;
  assert.deepEqual(JSON.parse(JSON.stringify(s.configs)), [{
    record_mode: 'record-continuously', trace_buffer_size_in_kb: 65536,
    included_categories: ['toplevel', 'blink', 'renderer.scheduler', 'cc', 'gpu', 'viz', 'benchmark'],
    excluded_categories: ['*'],
  }]);
  assert.equal(clock.pending, 0, 'recording schedules no automatic stop');
  clock.advance(24 * 60 * 60 * 1000);
  // Chromium owns rotation; a full buffer is not a stop request.
  for (let bytes = 0; bytes <= 2 * 64 * 1024 * 1024; bytes += 64 * 1024 * 1024)
    assert.equal(s.controller.status().phase, 'recording');
  assert.equal(s.stops(), 0);
  const stopping = s.controller.toggle();
  assert.equal((await s.controller.toggle()).phase, 'stopping');
  assert.equal((await stopping).outcome, 'saved');
  assert.equal(s.stops(), 1);
  assert.equal(s.saved().length, 1);
  assert.equal(s.copied[0], path.join(s.dir, s.saved()[0]));
  assert.equal(s.reservations.held.size, 0);
  assert.deepEqual(s.statuses.map(s => s.phase), ['starting', 'recording', 'stopping', 'idle']);
  assert.deepEqual(s.statuses.map(s => s.revision), [1, 2, 3, 4]);
});

for (const size of [MAX, MAX + 1, 0]) test('export byte boundary ' + size, async t => {
  const s = setup(t, { size });
  await s.controller.toggle();
  const result = await s.controller.toggle();
  const valid = size === MAX;
  assert.equal(result.outcome, valid ? 'saved' : 'failed');
  assert.equal(s.saved().length, valid ? 1 : 0);
  assert.equal(s.copied.length, valid ? 1 : 0);
  if (valid) assert.equal(fs.statSync(s.copied[0]).size, MAX);
  assert.deepEqual(fs.readdirSync(path.join(s.dir, '.werkschaft-perfetto')), []);
  assert.equal(s.reservations.held.size, 0);
});

test('dispose during pending stop suppresses late publication and clipboard and cleans private output', async t => {
  const entered = deferred(), release = deferred();
  const s = setup(t, { stop: async output => {
    entered.resolve(); await release.promise;
    fs.mkdirSync(path.dirname(output), { recursive: true });
    fs.writeFileSync(output, 'late');
  } });
  await s.controller.toggle();
  const saving = s.controller.toggle(); await entered.promise;
  s.controller.dispose();
  release.resolve(); await saving;
  assert.equal(s.stops(), 1);
  assert.deepEqual(s.saved(), []);
  assert.deepEqual(s.copied, []);
  assert.deepEqual(fs.readdirSync(path.join(s.dir, '.werkschaft-perfetto')), []);
  assert.equal((await s.controller.toggle()).phase, 'idle');
});

test('dispose at asynchronous stat boundary prevents publication after validated stop', async t => {
  const s = setup(t), entered = deferred(), release = deferred();
  await s.controller.toggle();
  const original = fs.promises.lstat;
  t.after(() => { fs.promises.lstat = original; });
  fs.promises.lstat = async function(file, ...args) {
    const result = await original.call(this, file, ...args);
    if (path.basename(file) === 'capture.pftrace') { entered.resolve(); await release.promise; }
    return result;
  };
  const saving = s.controller.toggle(); await entered.promise;
  s.controller.dispose(); release.resolve(); await saving;
  assert.deepEqual(s.saved(), []);
  assert.deepEqual(s.copied, []);
});

test('stop rejection keeps ownership and indicator until manual retry', async t => {
  let fail = true;
  const s = setup(t, { stop: output => {
    if (fail) { fail = false; throw Error('stop refused'); }
    fs.writeFileSync(output, 'trace');
  } });
  await s.controller.toggle();
  assert.equal((await s.controller.toggle()).phase, 'recording');
  assert.equal(s.controller.status().outcome, 'failed');
  const other = setup(t);
  assert.equal((await other.controller.toggle()).phase, 'idle');
  assert.equal((await s.controller.toggle()).outcome, 'saved');
  assert.equal((await other.controller.toggle()).phase, 'recording');
  await other.controller.toggle();
});

test('copy failure retains saved artifact and reports failure honestly', async t => {
  const s = setup(t, { clipboardFails: true });
  await s.controller.toggle();
  assert.equal((await s.controller.toggle()).outcome, 'copy-failed');
  assert.equal(s.saved().length, 1);
  assert.equal(s.reservations.held.size, 0);
});

test('startup removes only dead-PID private output and preserves foreign or live files', async t => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'trace-recover-'));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  const root = path.join(dir, '.werkschaft-perfetto');
  const dead = 2147483647;
  assert.throws(() => process.kill(dead, 0), { code: 'ESRCH' });
  for (const name of ['capture-' + dead + '-Ab1234', 'capture-' + process.pid + '-Ab1234', 'foreign']) {
    fs.mkdirSync(path.join(root, name), { recursive: true });
    fs.writeFileSync(path.join(root, name, 'capture.pftrace'), 'keep unless dead');
  }
  fs.writeFileSync(path.join(root, 'foreign.txt'), 'foreign');
  const controller = createTraceCapture({ app: { getPath: () => dir }, reservations: new Reservations(),
    clipboard: { writeText() {} }, contentTracing: { async startRecording() {}, async stopRecording(p) { fs.writeFileSync(p, 'x'); } } });
  t.after(() => controller.dispose());
  await controller.toggle(); // Start joins the startup recovery barrier.
  assert.equal(fs.existsSync(path.join(root, 'capture-' + dead + '-Ab1234')), false);
  assert.equal(fs.readFileSync(path.join(root, 'foreign.txt'), 'utf8'), 'foreign');
  for (const name of ['foreign', 'capture-' + process.pid + '-Ab1234'])
    assert.equal(fs.readFileSync(path.join(root, name, 'capture.pftrace'), 'utf8'), 'keep unless dead');
  await controller.toggle();
});

test('publication collision preserves existing file and retries a non-overwriting reservation', async t => {
  const s = setup(t);
  const taken = path.join(s.dir, 'existing.pftrace');
  fs.writeFileSync(taken, 'foreign');
  const begin = s.reservations.begin.bind(s.reservations);
  let calls = 0;
  s.reservations.begin = (...args) => ++calls === 1 ? taken : begin(...args);
  await s.controller.toggle();
  assert.equal((await s.controller.toggle()).outcome, 'saved');
  assert.equal(fs.readFileSync(taken, 'utf8'), 'foreign');
  assert.notEqual(s.copied[0], taken);
  assert.equal(s.reservations.held.size, 0);
});

test('failed start releases the process mutex and private staging directory', async t => {
  const s = setup(t, { start: () => { throw Error('unavailable'); } });
  assert.equal((await s.controller.toggle()).outcome, 'failed');
  assert.equal(s.stops(), 0);
  assert.deepEqual(fs.readdirSync(path.join(s.dir, '.werkschaft-perfetto')), []);
  const next = setup(t);
  assert.equal((await next.controller.toggle()).phase, 'recording');
  await next.controller.toggle();
});

test('dispose while start is pending waits for start then discards exactly once', async t => {
  const entered = deferred(), release = deferred();
  const s = setup(t, { start: () => { entered.resolve(); return release.promise; } });
  const starting = s.controller.toggle(); await entered.promise;
  s.controller.dispose();
  release.resolve(); await starting;
  assert.equal(s.stops(), 1);
  assert.deepEqual(s.saved(), []);
  assert.deepEqual(s.copied, []);
  assert.deepEqual(fs.readdirSync(path.join(s.dir, '.werkschaft-perfetto')), []);
});
