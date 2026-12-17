import test from 'node:test';
import assert from 'node:assert/strict';
import { InitCancelled, runInitAsync, yieldInitTask } from './init-tasks.ts';

test('default initialization yield crosses a task boundary so paint can precede work', async () => {
  let completed = false;
  const task = yieldInitTask().then(() => { completed = true; });
  await Promise.resolve(); await Promise.resolve();
  assert.equal(completed, false);
  await task; assert.equal(completed, true);
});

test('initialization yield uses a zero-delay timer when MessageChannel is unavailable', async (t) => {
  const original = Object.getOwnPropertyDescriptor(globalThis, 'MessageChannel')!;
  Object.defineProperty(globalThis, 'MessageChannel', { configurable: true, value: undefined });
  t.after(() => Object.defineProperty(globalThis, 'MessageChannel', original));
  const timers: (() => void)[] = [];
  t.mock.method(globalThis, 'setTimeout', ((fn: () => void, ms: number) => {
    assert.equal(ms, 0); timers.push(fn);
    return 1;
  }) as unknown as typeof setTimeout);
  let completed = false;
  const task = yieldInitTask().then(() => { completed = true; });
  await Promise.resolve(); assert.equal(completed, false); assert.equal(timers.length, 1);
  timers.shift()!(); await task; assert.equal(completed, true);
});

for (const at of ['yield', 'resume']) {
  test(`abort closes the suspended builder synchronously during an unresolved ${at} wait`, async () => {
    const controller = new AbortController();
    let closed = 0, suspended = false;
    let entered!: () => void;
    const waiting = new Promise<void>(resolve => { entered = resolve; });
    const block = () => new Promise<void>(() => entered());
    function* build() {
      try {
        suspended = true;
        yield 'allocated';
        assert.fail('cancelled builder resumed');
      } finally { closed++; }
    }
    const result = runInitAsync(build(), {
      signal: controller.signal,
      yieldTask: () => suspended && at === 'yield' ? block() : Promise.resolve(),
      waitUntilResumed: () => suspended && at === 'resume' ? block() : null,
    });
    await waiting;
    controller.abort();
    assert.equal(closed, 1, 'cleanup must precede context release');
    await assert.rejects(result, InitCancelled);
    assert.equal(closed, 1);
  });
}
