import assert from 'node:assert/strict';
import test from 'node:test';
import { layoutSchedulerFor, type WsLayoutSchedulerGlobal } from './layout-scheduler.ts';

test('absent and inaccessible hosts have no scheduler', () => {
  assert.equal(layoutSchedulerFor(null), null);
  assert.equal(layoutSchedulerFor(undefined), null);
  assert.equal(layoutSchedulerFor({}), null);
  assert.equal(layoutSchedulerFor({ get wsLayoutScheduler(): never { throw new Error('cross origin'); } }), null);
});

test('adapter preserves receiver, callback, job and ticket identity', () => {
  const calls: unknown[][] = [];
  const ticket = { queued: true, cancel() {} };
  const raw: WsLayoutSchedulerGlobal = {
    version: 1,
    readPhase(fn, job) { assert.equal(this, raw); calls.push(['read', fn, job]); return ticket; },
    writePhase(fn, job) { assert.equal(this, raw); calls.push(['write', fn, job]); return ticket; },
    cancelOwner(owner) { assert.equal(this, raw); calls.push(['cancel', owner]); },
    phase() { assert.equal(this, raw); return 'write'; },
    flush() {},
  };
  const adapter = layoutSchedulerFor({ wsLayoutScheduler: raw })!;
  const fn = () => {}, job = { owner: 'owner', key: 'key', gen: 3 };
  assert.equal(adapter.readPhase(fn, job), ticket);
  assert.equal(adapter.writePhase(fn, job), ticket);
  adapter.cancelOwner('owner');
  assert.equal(adapter.phase(), 'write');
  assert.deepEqual(calls, [['read', fn, job], ['write', fn, job], ['cancel', 'owner']]);
});
