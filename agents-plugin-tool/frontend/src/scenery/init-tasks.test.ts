import test from 'node:test';
import assert from 'node:assert/strict';
import { yieldInitTask } from './init-tasks.ts';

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
