const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const asset = name => fs.readFileSync(path.join(__dirname, '../assets', name), 'utf8');
test('first hydrate uses slice scheduler, never a microtask parse', () => {
  const src = asset('stream.js').split('function enqueueHydrate(')[1].split('function hydrateTopic(')[0];
  assert.doesNotMatch(src, /'micro'|Promise.resolve\(\).then/);
  assert.match(src, /scheduleSlice\(runHydrateSlice\)/);
});
test('overdue idle slices share a frame gate and cancellation survives deferral', () => {
  const src = asset('stream-navigation.js');
  const code = src.slice(src.indexOf('  var sliceFrameBusy'), src.indexOf('  function flushPausedSlices'));
  let idle = [], frames = [], count = 0;
  const ctx = { historyEpoch: 0, sliceHandles: new Set(), pausedSlices: [], pagePaused: () => false,
    window: { requestIdleCallback: f => (idle.push(f), idle.length), requestAnimationFrame: f => (frames.push(f), frames.length) } };
  vm.createContext(ctx); vm.runInContext(code, ctx);
  const first = ctx.scheduleSlice(() => count++);
  const second = ctx.scheduleSlice(() => count++);
  idle.splice(0).forEach(f => f({ didTimeout: true }));
  assert.equal(count, 1);
  frames.splice(0).forEach(f => f());
  assert.equal(count, 2);
  assert.equal(first.done && second.done, true);
  const cancelled = ctx.scheduleSlice(() => count++);
  idle.splice(0).forEach(f => f({ didTimeout: true }));
  cancelled.done = true;
  frames.splice(0).forEach(f => f());
  assert.equal(count, 2);
});
