const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const asset = name => fs.readFileSync(path.join(__dirname, '../assets', name), 'utf8');
test('automatic hydration uses slices while explicit owner hydration uses guarded microtasks', async () => {
  const src = asset('stream-hydrate.js').split('function enqueueHydrate(')[1].split('function hydrateTopic(')[0];
  const calls = [], queue = [];
  const ctx = {window: {setTimeout}, historyEpoch: 1, hydrateQueue: queue, hydrateScheduled: null,
    scheduleSlice: f => {calls.push('slice'); return f;}, runHydrateSlice() {},
    advanceHydrate(job) { const cancelled = job.epoch !== ctx.historyEpoch; if (!cancelled) calls.push('hydrate'); job.onDone(cancelled ? 0 : 1, cancelled); return true; }};
  vm.createContext(ctx);
  vm.runInContext('function enqueueHydrate(' + src, ctx);
  const topics = [{name:'topic',html:'<section></section>'}];
  ctx.enqueueHydrate({}, topics);
  await Promise.resolve();
  assert.deepEqual(calls, ['slice']);
  assert.equal(queue.length, 1);
  assert.equal(await ctx.enqueueHydrate({}, topics, null, null, {immediate:true}), 1);
  assert.deepEqual(calls, ['slice','hydrate']);
  const cancelled = ctx.enqueueHydrate({}, topics, null, null, {immediate:true});
  ctx.historyEpoch++;
  assert.equal(await cancelled, 0);
  assert.deepEqual(calls, ['slice','hydrate'], 'epoch cancellation prevents owner parsing');
});
test('overdue idle slices share a frame gate and cancellation survives deferral', () => {
  const src = asset('stream-navigation.js') + asset('stream-navigation-init.js');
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
