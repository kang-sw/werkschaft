'use strict';
// renderer-recovery.cjs: the deduped unresponsive watch and the strip
// recreation failure cap (261224). FakeClock drives every timer.
const test = require('node:test');
const assert = require('node:assert/strict');
const { FakeClock, tick } = require('./e1-fakes.cjs');
const rr = require('../electron/renderer-recovery.cjs');

const { Choice } = rr;

// A watch whose prompts are resolved by hand: harness.prompts[i].resolve(value).
function harness(options = {}) {
  const clock = new FakeClock();
  const prompts = [];
  const choices = [];
  const logs = [];
  const watch = rr.createUnresponsiveWatch({
    setTimeout: clock.setTimeout,
    clearTimeout: clock.clearTimeout,
    prompt: ({ signal, attempt }) => new Promise((resolve, reject) => {
      prompts.push({ signal, attempt, resolve, reject });
    }),
    onChoice: (choice) => choices.push(choice),
    log: (message) => logs.push(message),
    ...options,
  });
  return { clock, prompts, choices, logs, watch };
}

const settle = async (entry, value) => {
  entry.resolve(value);
  await tick();
};

test('constants match the ticket decisions', () => {
  assert.equal(rr.UNRESPONSIVE_THRESHOLD_MS, 10_000);
  assert.equal(rr.MAX_PROMPTS_PER_EPISODE, 2);
  assert.equal(rr.STRIP_RECREATE_LIMIT, 3);
  assert.equal(rr.STRIP_RECREATE_WINDOW_MS, 60_000);
  assert.deepEqual({ ...Choice }, { WAIT: 'wait', FORCE_RELOAD: 'force-reload', REOPEN: 'reopen' });
  assert.ok(Object.isFrozen(Choice));
});

test('responsive before the threshold cancels: no prompt and no pending timers', () => {
  const h = harness();
  assert.equal(h.watch.state, 'idle');
  h.watch.unresponsive();
  assert.equal(h.watch.state, 'armed');
  assert.equal(h.clock.pending, 1);
  h.clock.advance(rr.UNRESPONSIVE_THRESHOLD_MS - 1);
  h.watch.responsive();
  assert.equal(h.watch.state, 'idle');
  assert.equal(h.clock.pending, 0);
  h.clock.advance(rr.UNRESPONSIVE_THRESHOLD_MS * 2);
  assert.equal(h.prompts.length, 0);
});

test('sustained unresponsive prompts exactly once; repeated unresponsive() never stacks', () => {
  const h = harness();
  h.watch.unresponsive();
  h.watch.unresponsive();
  h.clock.advance(1);
  h.watch.unresponsive();
  assert.equal(h.clock.pending, 1, 'one timer per episode');
  h.clock.advance(rr.UNRESPONSIVE_THRESHOLD_MS);
  assert.equal(h.prompts.length, 1);
  assert.equal(h.prompts[0].attempt, 1);
  assert.equal(h.watch.state, 'prompting');
  assert.equal(h.watch.prompts, 1);
  h.watch.unresponsive();
  h.watch.unresponsive();
  assert.equal(h.clock.pending, 0, 'no timer while prompting');
  h.clock.advance(rr.UNRESPONSIVE_THRESHOLD_MS * 3);
  assert.equal(h.prompts.length, 1, 'never more than one prompt open');
});

test('honours a custom thresholdMs', () => {
  const h = harness({ thresholdMs: 500 });
  h.watch.unresponsive();
  h.clock.advance(499);
  assert.equal(h.prompts.length, 0);
  h.clock.advance(1);
  assert.equal(h.prompts.length, 1);
});

for (const choice of [Choice.FORCE_RELOAD, Choice.REOPEN]) {
  test(`${choice} calls onChoice once and ends the episode`, async () => {
    const h = harness();
    h.watch.unresponsive();
    h.clock.advance(rr.UNRESPONSIVE_THRESHOLD_MS);
    await settle(h.prompts[0], choice);
    assert.deepEqual(h.choices, [choice]);
    assert.equal(h.watch.state, 'idle');
    assert.equal(h.clock.pending, 0);
    h.clock.advance(rr.UNRESPONSIVE_THRESHOLD_MS * 3);
    assert.equal(h.prompts.length, 1);
    // A new transition starts a fresh episode.
    h.watch.unresponsive();
    assert.equal(h.watch.prompts, 0);
    h.clock.advance(rr.UNRESPONSIVE_THRESHOLD_MS);
    assert.equal(h.prompts.length, 2);
    assert.equal(h.prompts[1].attempt, 1);
    assert.deepEqual(h.choices, [choice]);
  });
}

test('WAIT re-arms once, the second WAIT goes silent until a new episode', async () => {
  const h = harness();
  h.watch.unresponsive();
  h.clock.advance(rr.UNRESPONSIVE_THRESHOLD_MS);
  await settle(h.prompts[0], Choice.WAIT);
  assert.equal(h.watch.state, 'armed');
  assert.equal(h.clock.pending, 1);
  h.clock.advance(rr.UNRESPONSIVE_THRESHOLD_MS - 1);
  assert.equal(h.prompts.length, 1);
  h.clock.advance(1);
  assert.equal(h.prompts.length, 2);
  assert.equal(h.prompts[1].attempt, 2);
  await settle(h.prompts[1], Choice.WAIT);
  assert.equal(h.watch.state, 'silent');
  assert.equal(h.clock.pending, 0);
  h.watch.unresponsive();
  h.clock.advance(rr.UNRESPONSIVE_THRESHOLD_MS * 5);
  assert.equal(h.prompts.length, 2, 'silent: no more prompts');
  assert.equal(h.clock.pending, 0);
  h.watch.responsive();
  assert.equal(h.watch.state, 'idle');
  h.watch.unresponsive();
  h.clock.advance(rr.UNRESPONSIVE_THRESHOLD_MS);
  assert.equal(h.prompts.length, 3, 'new episode prompts again');
  assert.equal(h.prompts[2].attempt, 1);
  assert.deepEqual(h.choices, []);
});

test('rejected, null and unknown prompt results behave as WAIT', async () => {
  for (const outcome of ['reject', null, undefined, 'bogus', 42]) {
    const h = harness();
    h.watch.unresponsive();
    h.clock.advance(rr.UNRESPONSIVE_THRESHOLD_MS);
    if (outcome === 'reject') {
      h.prompts[0].reject(new Error('dialog gone'));
      await tick();
      assert.match(h.logs.join('\n'), /dialog gone/);
    } else {
      await settle(h.prompts[0], outcome);
    }
    assert.equal(h.watch.state, 'armed', String(outcome));
    h.clock.advance(rr.UNRESPONSIVE_THRESHOLD_MS);
    assert.equal(h.prompts.length, 2, String(outcome));
    await settle(h.prompts[1], outcome === 'reject' ? 'bogus' : outcome);
    assert.equal(h.watch.state, 'silent', String(outcome));
    assert.deepEqual(h.choices, []);
  }
});

test('a synchronously throwing prompt behaves as WAIT', async () => {
  let calls = 0;
  const h = harness({ prompt: () => { calls += 1; throw new Error('no dialog'); } });
  h.watch.unresponsive();
  h.clock.advance(rr.UNRESPONSIVE_THRESHOLD_MS);
  await tick();
  assert.equal(h.watch.state, 'armed');
  h.clock.advance(rr.UNRESPONSIVE_THRESHOLD_MS);
  await tick();
  assert.equal(calls, 2);
  assert.equal(h.watch.state, 'silent');
});

test('responsive() while a prompt is open aborts it and ignores the late result', async () => {
  for (const method of ['responsive', 'cancel']) {
    const h = harness();
    h.watch.unresponsive();
    h.clock.advance(rr.UNRESPONSIVE_THRESHOLD_MS);
    const open = h.prompts[0];
    assert.equal(open.signal.aborted, false);
    h.watch[method]();
    assert.equal(open.signal.aborted, true, method);
    assert.equal(h.watch.state, 'idle');
    await settle(open, Choice.FORCE_RELOAD);
    assert.deepEqual(h.choices, [], method);
    assert.equal(h.watch.state, 'idle');
    assert.equal(h.clock.pending, 0);
    // A late result of an aborted prompt does not disturb the next episode.
    h.watch.unresponsive();
    h.clock.advance(rr.UNRESPONSIVE_THRESHOLD_MS);
    const late = h.prompts[1];
    await settle(open, Choice.REOPEN);
    assert.equal(h.watch.state, 'prompting');
    await settle(late, Choice.REOPEN);
    assert.deepEqual(h.choices, [Choice.REOPEN], method);
  }
});

test('an aborted prompt that rejects is not logged as a failure', async () => {
  const h = harness();
  h.watch.unresponsive();
  h.clock.advance(rr.UNRESPONSIVE_THRESHOLD_MS);
  h.watch.responsive();
  h.prompts[0].reject(new Error('aborted'));
  await tick();
  assert.deepEqual(h.logs, []);
  assert.equal(h.watch.state, 'idle');
});

test('dispose() makes everything inert', async () => {
  const h = harness();
  h.watch.unresponsive();
  h.clock.advance(rr.UNRESPONSIVE_THRESHOLD_MS);
  const open = h.prompts[0];
  h.watch.dispose();
  assert.equal(open.signal.aborted, true);
  assert.equal(h.clock.pending, 0);
  await settle(open, Choice.FORCE_RELOAD);
  h.watch.unresponsive();
  h.watch.responsive();
  h.watch.cancel();
  h.watch.dispose();
  h.watch.unresponsive();
  assert.equal(h.clock.pending, 0);
  h.clock.advance(rr.UNRESPONSIVE_THRESHOLD_MS * 3);
  assert.equal(h.prompts.length, 1);
  assert.deepEqual(h.choices, []);

  // Disposing while armed clears the timer too.
  const armed = harness();
  armed.watch.unresponsive();
  armed.watch.dispose();
  assert.equal(armed.clock.pending, 0);
  armed.clock.advance(rr.UNRESPONSIVE_THRESHOLD_MS);
  assert.equal(armed.prompts.length, 0);
});

test('a throwing onChoice is logged and never propagates', async () => {
  const h = harness({ onChoice: () => { throw new Error('reload failed'); } });
  h.watch.unresponsive();
  h.clock.advance(rr.UNRESPONSIVE_THRESHOLD_MS);
  await settle(h.prompts[0], Choice.FORCE_RELOAD);
  assert.equal(h.watch.state, 'idle');
  assert.match(h.logs.join('\n'), /reload failed/);
});

test('failure cap: limit records per window, refused records are not stored, aged-out entries free slots', () => {
  const clock = new FakeClock();
  const cap = rr.createFailureCap({ now: clock.now });
  assert.equal(cap.count, 0);
  assert.equal(cap.record(), true);
  clock.advance(10_000);
  assert.equal(cap.record(), true);
  clock.advance(10_000);
  assert.equal(cap.record(), true);
  assert.equal(cap.count, 3);
  clock.advance(10_000);
  assert.equal(cap.record(), false, '4th inside the window is refused');
  assert.equal(cap.count, 3, 'refused record is not stored');
  // First stamp (t0) expires exactly at t0 + windowMs.
  clock.advance(rr.STRIP_RECREATE_WINDOW_MS - 30_000 - 1);
  assert.equal(cap.record(), false);
  clock.advance(1);
  assert.equal(cap.count, 2);
  assert.equal(cap.record(), true);
  assert.equal(cap.record(), false);
  cap.reset();
  assert.equal(cap.count, 0);
  assert.equal(cap.record(), true);
});

test('failure cap honours custom limit and windowMs', () => {
  const clock = new FakeClock();
  const cap = rr.createFailureCap({ limit: 1, windowMs: 100, now: clock.now });
  assert.equal(cap.record(), true);
  assert.equal(cap.record(), false);
  clock.advance(99);
  assert.equal(cap.record(), false);
  clock.advance(1);
  assert.equal(cap.record(), true);
});
