'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const { createAudioDuckBridge, parseAudioDuck, AUDIO_DUCK_MAX } = require('../electron/audio-duck-bridge.cjs');
const { FakeClock } = require('./e1-fakes.cjs');

function setup() {
  const clock = new FakeClock();
  const calls = [];
  let nextToken = 0;
  const audioDuck = {
    duck(percent) { calls.push(['duck', percent]); return percent === 100 ? null : ++nextToken; },
    restore(...args) { calls.push(['restore', ...args]); return true; },
  };
  const bridge = createAudioDuckBridge({ audioDuck, timers: clock });
  return { clock, calls, audioDuck, bridge, handle: bridge.handle };
}

test('audio requests are plain, bounded, numeric and restricted to known keys and ops', () => {
  assert.equal(AUDIO_DUCK_MAX, 256);
  for (const bad of [
    null, undefined, 1, 'duck', [], new Date(), Object.create({ op: 'duck', percent: 15 }),
    { op: 'other' }, { op: 'duck' }, { op: 'duck', percent: null },
    { op: 'duck', percent: '15' }, { op: 'duck', percent: NaN }, { op: 'duck', percent: Infinity },
    { op: 'duck', percent: 15, extra: 1 }, { op: 'duck', percent: 15, token: '1' },
    { op: 'duck', percent: 15, ['x'.repeat(256)]: true },
    { op: 'x'.repeat(256), percent: 15 },
    { op: 'heartbeat' }, { op: 'restore' }, { op: 'restore', token: null },
    ...[0, -1, 1.2, '1', Infinity, NaN, 1n].flatMap(token => [{ op: 'heartbeat', token }, { op: 'restore', token }]),
  ]) {
    assert.equal(parseAudioDuck(bad), null);
    assert.deepEqual(setup().handle(bad), { ok: false, error: 'bad_request' });
  }
  for (const [percent, expected] of [[-4, 0], [0, 0], [14.6, 15], [15.4, 15], [101, 100]]) {
    assert.deepEqual(parseAudioDuck({ op: 'duck', percent }), { op: 'duck', percent: expected });
  }
  assert.deepEqual(parseAudioDuck(Object.assign(Object.create(null), { op: 'restore', token: 2 })), { op: 'restore', token: 2 });
});

test('duck rounds/clamps, no-op stays idle, and renderer restore always needs a matching token', () => {
  const s = setup();
  assert.deepEqual(s.handle({ op: 'duck', percent: 200 }), { ok: true, token: null });
  assert.equal(s.clock.pending, 0);
  assert.deepEqual(s.handle({ op: 'heartbeat', token: 1 }), { ok: false, error: 'stale_token' });
  assert.deepEqual(s.handle({ op: 'restore', token: 1 }), { ok: false, error: 'stale_token' });
  assert.deepEqual(s.handle({ op: 'duck', percent: -2 }), { ok: true, token: 1 });
  s.clock.advance(5000);
  assert.deepEqual(s.handle({ op: 'duck', percent: 14.6 }), { ok: true, token: 2 });
  const timers = [...s.clock.timers];
  assert.deepEqual(s.handle({ op: 'restore' }), { ok: false, error: 'bad_request' });
  assert.deepEqual(s.handle({ op: 'restore', token: 1 }), { ok: false, error: 'stale_token' });
  assert.deepEqual(s.handle({ op: 'heartbeat', token: 1 }), { ok: false, error: 'stale_token' });
  assert.deepEqual(s.clock.timers, timers, 'stale commands leave both watchdogs untouched');
  assert.deepEqual(s.handle({ op: 'restore', token: 2 }), { ok: true, restored: true });
  assert.equal(s.clock.pending, 0);
  assert.deepEqual(s.calls, [['duck', 100], ['duck', 0], ['duck', 15], ['restore', 2]]);
  assert.deepEqual(s.handle({ op: 'restore', token: 2 }), { ok: false, error: 'stale_token' });
  s.clock.advance(300000);
  assert.equal(s.calls.length, 4, 'cleared watchdogs cannot restore again');
});

test('15s TTL expires without a heartbeat; no-op ducks and stale heartbeats do not extend it', () => {
  const s = setup();
  s.handle({ op: 'duck', percent: 15 });
  s.clock.advance(14999);
  s.handle({ op: 'duck', percent: 100 });
  s.handle({ op: 'heartbeat', token: 2 });
  assert.equal(s.calls.length, 2);
  s.clock.advance(1);
  assert.deepEqual(s.calls.at(-1), ['restore']);
  assert.equal(s.clock.pending, 0);
  assert.deepEqual(s.handle({ op: 'heartbeat', token: 1 }), { ok: false, error: 'stale_token' });
});

test('matching heartbeat resets only TTL and expiry unconditionally restores', () => {
  const s = setup();
  s.handle({ op: 'duck', percent: 15 });
  s.clock.advance(10000);
  assert.deepEqual(s.handle({ op: 'heartbeat', token: 1 }), { ok: true, token: 1 });
  s.clock.advance(14999);
  assert.equal(s.calls.length, 1);
  s.clock.advance(1);
  assert.deepEqual(s.calls.at(-1), ['restore']);
  assert.equal(s.clock.pending, 0);
});

test('300s ceiling survives nested ducks and 5s heartbeats, then a fresh session gets a new ceiling', () => {
  const s = setup();
  let token = s.handle({ op: 'duck', percent: 15 }).token;
  for (let elapsed = 5000; elapsed < 300000; elapsed += 5000) {
    s.clock.advance(5000);
    if (elapsed % 10000 === 0) token = s.handle({ op: 'duck', percent: 10 }).token;
    assert.deepEqual(s.handle({ op: 'heartbeat', token }), { ok: true, token });
    assert.ok(!s.calls.some(([op]) => op === 'restore'));
  }
  s.clock.advance(4999);
  assert.ok(!s.calls.some(([op]) => op === 'restore'));
  s.clock.advance(1);
  assert.deepEqual(s.calls.at(-1), ['restore']);
  assert.equal(s.clock.pending, 0);
  assert.deepEqual(s.handle({ op: 'restore', token }), { ok: false, error: 'stale_token' });
  token = s.handle({ op: 'duck', percent: 15 }).token;
  assert.equal(s.clock.pending, 2, 'a new session arms its own TTL and ceiling');
  assert.deepEqual(s.handle({ op: 'restore', token }), { ok: true, restored: true });
});

test('force restore and disposal clear ownership and timers even if native restore throws', () => {
  const s = setup();
  s.handle({ op: 'duck', percent: 15 });
  s.bridge.forceRestore('navigation');
  assert.deepEqual(s.calls.at(-1), ['restore']);
  assert.equal(s.clock.pending, 0);
  assert.deepEqual(s.handle({ op: 'restore', token: 1 }), { ok: false, error: 'stale_token' });
  s.handle({ op: 'duck', percent: 15 });
  s.audioDuck.restore = () => { throw new Error('device unplugged'); };
  assert.doesNotThrow(() => s.bridge.dispose());
  assert.equal(s.clock.pending, 0);
  assert.doesNotThrow(() => s.bridge.dispose());
  assert.deepEqual(s.handle({ op: 'duck', percent: 15 }), { ok: false, error: 'audio_duck_unavailable' });
  const missing = createAudioDuckBridge();
  assert.deepEqual(missing.handle({ op: 'duck', percent: 15 }), { ok: false, error: 'audio_duck_unavailable' });
  assert.doesNotThrow(() => missing.dispose());
});

test('native failures and malformed native tokens never create a lease', () => {
  const s = setup();
  for (const token of [null, 0, -1, 1.5, '1', 1n, NaN, Infinity]) {
    s.audioDuck.duck = () => token;
    assert.deepEqual(s.handle({ op: 'duck', percent: 15 }), { ok: true, token: null });
    assert.equal(s.clock.pending, 0);
  }
  s.audioDuck.duck = () => { throw new Error('native failure'); };
  assert.deepEqual(s.handle({ op: 'duck', percent: 15 }), { ok: false, error: 'audio_duck_failed' });
  assert.equal(s.clock.pending, 0);
});

test('watchdogs unref Node timer handles when available', () => {
  const active = new Set();
  let unrefs = 0;
  const bridge = createAudioDuckBridge({
    audioDuck: { duck: () => 1, restore() {} },
    timers: {
      setTimeout(fn, ms) {
        const timer = { fn, ms, unref() { unrefs++; } };
        active.add(timer);
        return timer;
      },
      clearTimeout: timer => active.delete(timer),
    },
  });
  bridge.handle({ op: 'duck', percent: 15 });
  assert.deepEqual([...active].map(timer => timer.ms), [15000, 300000]);
  bridge.handle({ op: 'heartbeat', token: 1 });
  assert.equal(unrefs, 3);
  assert.equal(active.size, 2);
  bridge.dispose();
  assert.equal(active.size, 0);
});
