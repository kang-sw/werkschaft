'use strict';
// daemon-starter.cjs phased launch deadline: the caller's budget bounds
// the initial window, Go's cutover stages (emitted as
// {stage:'cutover'|'cutover-recovered', seq:0, total:0}) arm their own
// distinct windows, and a progressing post-floor in-process daemon is
// never killed when a deadline expires.
const test = require('node:test');
const assert = require('node:assert/strict');
const { EventEmitter } = require('node:events');
const { PassThrough } = require('node:stream');
const starter = require('../electron/daemon-starter.cjs');
const launch = require('../electron/daemon-launch.cjs');
const { manualClock } = require('./runtime-harness.cjs');

const turns = async (n = 4) => { for (let i = 0; i < n; i++) await new Promise(resolve => setImmediate(resolve)); };

function fakeStarterChild() {
  const child = new EventEmitter();
  child.pid = 4242;
  child.exitCode = null;
  child.stdin = new PassThrough();
  child.stdout = new PassThrough();
  child.stderr = new PassThrough();
  child.killed = false;
  child.kill = () => { child.killed = true; return true; };
  child.unref = () => {};
  return child;
}

function start(child, clock, options = {}) {
  const progress = [];
  const pending = starter.runStarter({
    spawn: () => child, binary: 'ws-mcp', args: ['daemon-start'], input: 'null',
    timers: clock.timers, timeoutMs: 1000, drainMs: 10,
    emptyLaunch: launch.emptyLaunch, tailCollector: launch.tailCollector,
    onProgress: p => progress.push(p), ...options,
  });
  return { pending, progress };
}

const progressLine = p => JSON.stringify({ startup_progress: p }) + '\n';

test('cutover progress with seq 0 is forwarded verbatim and arms the separate 180s phase', async () => {
  const clock = manualClock();
  const child = fakeStarterChild();
  const { pending, progress } = start(child, clock);
  child.stdout.write(progressLine({ stage: 'cutover', seq: 0, total: 0 }));
  await turns();
  assert.deepEqual(progress, [{ stage: 'cutover', seq: 0, total: 0 }], 'seq:0/total:0 is never malformed or dropped');
  const armed = clock.pending();
  assert.equal(armed.length, 1);
  assert.equal(armed[0].ms, starter.CUTOVER_PHASE_MS);
  assert.equal(armed[0].at, clock.now() + 180000, 'cutover budget is measured from the cutover observation');
  // A repeated cutover stage never extends the armed phase.
  child.stdout.write(progressLine({ stage: 'cutover', seq: 0, total: 0 }));
  await turns();
  assert.equal(clock.pending()[0].at, armed[0].at);
  await clock.fireNext();
  const result = await pending;
  assert.equal(child.killed, false, 'the progressing in-process daemon is not killed');
  assert.deepEqual(
    { spawned: result.spawned, started: result.started, exitCode: result.exitCode, progressing: result.progressing },
    { spawned: true, started: false, exitCode: null, progressing: true });
});

test('cutover-recovered arms its own readiness window and also defers without killing', async () => {
  const clock = manualClock();
  const child = fakeStarterChild();
  const { pending, progress } = start(child, clock);
  child.stdout.write(progressLine({ stage: 'cutover', seq: 0, total: 0 }));
  await turns();
  child.stdout.write(progressLine({ stage: 'cutover-recovered', seq: 0, total: 0 }));
  await turns();
  assert.deepEqual(progress.map(p => p.stage), ['cutover', 'cutover-recovered']);
  assert.deepEqual(progress[1], { stage: 'cutover-recovered', seq: 0, total: 0 });
  const armed = clock.pending();
  assert.equal(armed.length, 1);
  assert.equal(armed[0].ms, starter.CUTOVER_RECOVERED_PHASE_MS, 'readiness gets a distinct window after recovery');
  await clock.fireNext();
  const result = await pending;
  assert.equal(child.killed, false);
  assert.equal(result.progressing, true);
  assert.equal(result.started, false);
});

test('without cutover progress the initial deadline still kills a hung starter', async () => {
  const clock = manualClock();
  const child = fakeStarterChild();
  const { pending } = start(child, clock);
  child.stdout.write(progressLine({ stage: 'lock', seq: 1, total: 7 }));
  await turns();
  const armed = clock.pending();
  assert.equal(armed[0].ms, 1000, 'ordinary stages do not re-arm the deadline');
  await clock.fireNext();
  const result = await pending;
  assert.equal(child.killed, true);
  assert.equal(result.started, false);
  assert.equal(result.progressing, undefined);
});

test('an outcome after cutover progress finishes normally (competitor and started alike)', async () => {
  for (const outcome of ['started', 'running']) {
    const clock = manualClock();
    const child = fakeStarterChild();
    const { pending } = start(child, clock);
    child.stdout.write(progressLine({ stage: 'cutover', seq: 0, total: 0 }));
    await turns();
    child.stdout.write(JSON.stringify({ outcome, pid: 4242, port: 4600, version: '0.56.0' }) + '\n');
    const result = await pending;
    assert.equal(result.started, true, outcome);
    assert.equal(child.killed, false, outcome);
    assert.equal(clock.pending().length, 0, 'the deadline is cleared on outcome');
  }
});

test('the launched starter env drops a job-owned GOTMPDIR and keeps a user value', async () => {
  const candidate = { root: '/stage/daemon', binary: '/stage/daemon/ws-mcp', configManifests: [] };
  for (const [value, expected] of [['/tmp/ws-gotmp-0123456789ab/exec_a', undefined], ['/tmp/custom-gotmp', '/tmp/custom-gotmp']]) {
    const clock = manualClock();
    const child = fakeStarterChild();
    const environments = [];
    const env = { GOTMPDIR: value, KEEP: '1' };
    const pending = launch.launchCandidate({ candidate, cache: '/cache', platform: 'darwin', env, timers: clock.timers, now: clock.now,
      spawn: (binary, args, options) => { environments.push(options.env); return child; } });
    await turns();
    child.stdout.write(JSON.stringify({ outcome: 'started', pid: 4242, port: 4600, version: '0.56.0' }) + '\n');
    assert.equal((await pending).started, true);
    assert.equal(environments.length, 1);
    assert.equal(environments[0].GOTMPDIR, expected);
    assert.equal(environments[0].KEEP, '1');
    assert.equal(env.GOTMPDIR, value, 'the caller env is not mutated');
  }
});

test('phased constants are coherent with the Go budgets', () => {
  assert.equal(starter.CUTOVER_PHASE_MS, 180000, 'Go CutoverPhaseWait = SuccessorLockWait');
  assert.equal(launch.CUTOVER_PHASE_WAIT_MS, starter.CUTOVER_PHASE_MS);
  assert.equal(launch.GO_OBSERVER_BUDGET_MS, 1095000);
  assert.equal(launch.STARTER_TIMEOUT_MS, launch.GO_OBSERVER_BUDGET_MS + 5000);
});
