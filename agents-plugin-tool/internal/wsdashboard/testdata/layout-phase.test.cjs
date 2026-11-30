// dashboard-layout-phase.js: reads queued for a frame all run before any
// write queued for it, in one frame; a write that queues a read gets it in
// a future frame; a failing step never stops the rest; an explicit flush
// applies one read/write batch without forcing a second layout.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const test = require('node:test');

const src = fs.readFileSync(path.join(__dirname, '..', 'assets', 'dashboard-layout-phase.js'), 'utf8');

function load() {
  const frames = [], thrown = [], resets = [];
  const window = {
    requestAnimationFrame(fn) { frames.push(fn); return frames.length; },
    cancelAnimationFrame(id) { frames[id - 1] = null; }
  };
  const ctx = vm.createContext({ window, requestAnimationFrame: window.requestAnimationFrame, cancelAnimationFrame: window.cancelAnimationFrame, setTimeout: fn => { try { fn(); } catch (e) { thrown.push(e); } }, onSessionReset: fn => resets.push(fn) });
  vm.runInContext(src + '\nthis.api = { wsReadPhase, wsWritePhase, wsLayoutFlush };', ctx);
  const tick = () => { const live = frames.splice(0).filter(Boolean); live.forEach(fn => fn()); return live.length; };
  return { api: ctx.api, frames, tick, thrown, window, reset: () => resets.forEach(fn => fn()) };
}

test('a session reset drops the bundle\'s queued steps and keeps the outer scripts\'', () => {
  const { api, frames, tick, window, reset } = load(), log = [];
  api.wsReadPhase(() => log.push('r-old'));
  api.wsWritePhase(() => log.push('w-old'));
  window.wsReadPhase(() => log.push('r-outer'));
  window.wsWritePhase(() => log.push('w-outer'));
  reset();
  api.wsReadPhase(() => log.push('r-new'));
  tick();
  assert.deepEqual(log, ['r-outer', 'r-new', 'w-outer'], 'the ended session\'s steps never run');
  assert.equal(tick(), 0);
  api.wsWritePhase(() => log.push('w-old2'));
  reset();
  assert.equal(frames.filter(Boolean).length, 0, 'a reset that empties the queues drops their frame');
  api.wsWritePhase(() => log.push('w-next'));
  tick();
  assert.deepEqual(log.slice(3), ['w-next'], 'the next queue schedules a frame of its own');
});

test('reads run before writes, in one frame', () => {
  const { api, frames, tick } = load(), log = [];
  api.wsWritePhase(() => log.push('w1'));
  api.wsReadPhase(() => log.push('r1'));
  api.wsWritePhase(() => log.push('w2'));
  api.wsReadPhase(() => log.push('r2'));
  assert.equal(frames.length, 1, 'one frame for the batch');
  assert.deepEqual(log, [], 'nothing runs before the frame');
  tick();
  assert.deepEqual(log, ['r1', 'r2', 'w1', 'w2']);
  assert.equal(tick(), 0, 'no frame left over');
});

test('a write that queues a read defers it to the next frame', () => {
  const { api, tick } = load(), log = [];
  api.wsReadPhase(() => { log.push('r1'); api.wsWritePhase(() => { log.push('w1'); api.wsReadPhase(() => log.push('r2')); }); });
  api.wsWritePhase(() => log.push('w0'));
  tick();
  assert.deepEqual(log, ['r1', 'w0', 'w1']);
  tick();
  assert.deepEqual(log, ['r1', 'w0', 'w1', 'r2']);
  assert.equal(tick(), 0);
});

test('a failing step is reported and never stops the rest', () => {
  const { api, tick, thrown } = load(), log = [];
  api.wsReadPhase(() => { throw new Error('boom'); });
  api.wsReadPhase(() => log.push('r'));
  api.wsWritePhase(() => log.push('w'));
  tick();
  assert.deepEqual(log, ['r', 'w']);
  assert.equal(thrown.length, 1);
  assert.equal(thrown[0].message, 'boom');
});

test('wsLayoutFlush settles the queues now and drops the frame', () => {
  const { api, frames, tick } = load(), log = [];
  api.wsWritePhase(() => log.push('w'));
  api.wsReadPhase(() => log.push('r'));
  api.wsLayoutFlush();
  assert.deepEqual(log, ['r', 'w']);
  assert.equal(frames.filter(Boolean).length, 0, 'the scheduled frame is cancelled');
  assert.equal(tick(), 0);
  api.wsLayoutFlush();
  assert.deepEqual(log, ['r', 'w'], 'an empty flush runs nothing');
});

test('a step that queues itself forever yields to the next frame', () => {
  const { api, tick } = load();
  let n = 0;
  const again = () => { n++; api.wsReadPhase(again); };
  api.wsReadPhase(again);
  tick();
  assert.equal(n, 8, 'eight rounds a flush');
  tick();
  assert.equal(n, 16, 'the rest goes on next frame');
});

test('non-functions are ignored', () => {
  const { api, frames } = load();
  api.wsReadPhase(null);
  api.wsWritePhase('x');
  assert.equal(frames.length, 0);
});

test('nested reads and their writes share one flush with no read after a write', () => {
  const { api, tick } = load(), log = [];
  let dirty = true, flushes = 0;
  const read = name => { if (dirty) { flushes++; dirty = false; } log.push(name); };
  const write = name => { dirty = true; log.push(name); };
  api.wsWritePhase(() => write('apply-existing'));
  api.wsReadPhase(() => {
    read('read-parent');
    api.wsWritePhase(() => {
      write('apply-computed');
      api.wsReadPhase(() => read('read-next-frame'));
    });
    api.wsReadPhase(() => read('read-nested'));
  });
  api.wsLayoutFlush();
  assert.deepEqual(log, ['read-parent', 'read-nested', 'apply-existing', 'apply-computed']);
  assert.equal(flushes, 1);
  tick();
  assert.equal(log.at(-1), 'read-next-frame');
  assert.equal(flushes, 2, 'only the future frame can measure the writes');
});

test('a reentrant flush cannot read through a final write', () => {
  const { api, tick } = load(), log = [];
  api.wsWritePhase(() => {
    log.push('write');
    api.wsReadPhase(() => log.push('read-later'));
    api.wsLayoutFlush();
  });
  api.wsLayoutFlush();
  assert.deepEqual(log, ['write']);
  tick();
  assert.deepEqual(log, ['write', 'read-later']);
});
