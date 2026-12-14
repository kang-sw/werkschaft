'use strict';
// The shared fakes' own contract: autoClock's quiet-loop countdown and its
// hold on pending fakeChild work, and fakeChild's handling of a behave that
// fails after its child was killed.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { once } = require('node:events');
const { HOPS, tmp, autoClock, fakeChild } = require('./runtime-harness.cjs');

const STDIO = { stdio: ['pipe', 'pipe', 'pipe'] };
const DEADLINE_MS = 740000;

function gate() {
  let resolve;
  const promise = new Promise(r => { resolve = r; });
  return { promise, resolve };
}

const turns = async (n) => { for (let i = 0; i < n; i++) await new Promise(resolve => setImmediate(resolve)); };

// Collects unhandled rejections for one test in place of the runner's own
// listeners, which are restored afterwards.
function captureRejections(t) {
  const saved = process.listeners('unhandledRejection');
  const seen = [];
  const listener = reason => seen.push(reason);
  process.removeAllListeners('unhandledRejection');
  process.on('unhandledRejection', listener);
  t.after(() => {
    process.removeListener('unhandledRejection', listener);
    for (const restore of saved) process.on('unhandledRejection', restore);
  });
  return seen;
}

// Spawns a child the way the starter does: the deadline is armed at spawn and
// kills the child; close clears it.
async function guarded(clock, behave) {
  const child = fakeChild('ws-mcp', ['daemon-start'], STDIO, behave, 101);
  let fired = false;
  const deadline = clock.timers.setTimeout(() => { fired = true; child.kill(); }, DEADLINE_MS);
  child.stdin.end('null');
  let stdout = '';
  child.stdout.on('data', chunk => { stdout += chunk; });
  child.stderr.resume();
  const [code, signal] = await once(child, 'close');
  clock.timers.clearTimeout(deadline);
  return { child, fired, code, signal, stdout };
}

test('a deadline armed at spawn does not fire while behave does real I/O', async t => {
  const clock = autoClock();
  const start = clock.now();
  const dir = tmp(t, 'harness-io-');
  const result = await guarded(clock, async () => {
    // Real thread-pool I/O plus a real timer: far longer than HOPS immediates.
    for (let i = 0; i < 8; i++) {
      const file = path.join(dir, `file-${i}`);
      await fs.promises.writeFile(file, 'x'.repeat(4096));
      await fs.promises.readFile(file);
      await fs.promises.rm(file);
    }
    // testwait:allow deliberate real-time timer fixture exercising autoClock holding across thread-pool I/O + timer
    await new Promise(resolve => setTimeout(resolve, 20));
    return { code: 0, stdout: 'started\n' };
  });
  assert.equal(result.fired, false, 'the fake deadline fired before behave answered');
  assert.equal(result.code, 0);
  assert.equal(result.signal, null);
  assert.equal(result.stdout, 'started\n');
  assert.equal(clock.now(), start, 'no fake time passed');
});

test('a pending behave holds the clock until it settles', async () => {
  const clock = autoClock();
  const entered = gate(), answer = gate();
  const child = fakeChild('ws-mcp', ['runtime'], STDIO, async () => { entered.resolve(); await answer.promise; return { code: 0 }; }, 102);
  child.stdout.resume();
  child.stderr.resume();
  let fired = false;
  clock.timers.setTimeout(() => { fired = true; }, 1000);
  await entered.promise;
  // behave is known to be pending; several full countdowns elapse unfired.
  await turns(4 * HOPS);
  assert.equal(fired, false);
  answer.resolve();
  await once(child, 'close');
  assert.equal(fired, false, 'close comes before the held timer');
  for (let turn = 0; turn < 4 * HOPS && !fired; turn++) await turns(1);
  assert.equal(fired, true, 'the held timer fires once behave settled');
});

test('a hanging child is still killed by its deadline', async () => {
  const clock = autoClock();
  const start = clock.now();
  const result = await guarded(clock, () => ({ hang: true }));
  assert.equal(result.fired, true);
  assert.equal(result.child.killed, true);
  assert.equal(result.code, null);
  assert.equal(result.signal, 'SIGTERM');
  assert.equal(clock.now() - start, DEADLINE_MS);
});

test('a timer armed mid-countdown gets a full HOPS countdown', async () => {
  const clock = autoClock();
  const start = clock.now();
  const fired = [];
  let turn = 0, armedAt = null;
  const done = gate();
  clock.timers.setTimeout(() => { fired.push(['first', turn]); done.resolve(); }, 1000);
  const tick = () => {
    turn++;
    if (fired.length < 2) setImmediate(tick);
    // Half of the first timer's countdown has elapsed.
    if (turn === HOPS / 2) {
      armedAt = turn;
      clock.timers.setTimeout(() => { fired.push(['second', turn]); }, 10);
    }
  };
  setImmediate(tick);
  await done.promise;
  assert.deepEqual(fired.map(([name]) => name), ['second', 'first']);
  const waited = fired[0][1] - armedAt;
  assert.ok(waited >= HOPS, `the mid-countdown timer fired after ${waited} turns, fewer than ${HOPS}`);
  assert.equal(clock.now(), start + 1000);
});

test('a behave rejection after kill is dropped and stops holding the clock', async t => {
  const seen = captureRejections(t);
  const clock = autoClock();
  const start = clock.now();
  const entered = gate(), teardown = gate();
  let threw = false;
  const child = fakeChild('ws-mcp', ['runtime'], STDIO, async () => {
    entered.resolve();
    await teardown.promise;
    threw = true;
    throw Object.assign(new Error('ENOENT: ws-mcp.metadata.json'), { code: 'ENOENT' });
  }, 103);
  await entered.promise;
  child.kill();
  const [code, signal] = await once(child, 'close');
  assert.equal(code, null);
  assert.equal(signal, 'SIGTERM');
  // The orphaned behave is still pending, yet a closed child holds no timer.
  await new Promise(resolve => clock.timers.setTimeout(resolve, 5000));
  assert.equal(clock.now() - start, 5000);
  teardown.resolve();
  await turns(3);
  assert.equal(threw, true);
  assert.deepEqual(seen, []);
});

test('a behave rejection on a live child still surfaces', async t => {
  const seen = captureRejections(t);
  const failed = gate();
  const error = new Error('behave broke');
  fakeChild('ws-mcp', ['runtime'], STDIO, async () => { failed.resolve(); throw error; }, 104);
  await failed.promise;
  await turns(3);
  assert.deepEqual(seen, [error]);
});
