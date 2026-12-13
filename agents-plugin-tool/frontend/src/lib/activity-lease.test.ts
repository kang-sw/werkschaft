import assert from 'node:assert/strict';
import test from 'node:test';
import {
  SHARED_LEASE_OWNERS,
  activityLeaseFor,
  clampWakeDelta,
  type ActivityLeaseHandle,
  type ActivityLeaseSnapshot,
  type WsActivityLeaseGlobal,
} from './activity-lease.ts';

test('absent and inaccessible hosts have no activity-lease registry', () => {
  assert.equal(activityLeaseFor(null), null);
  assert.equal(activityLeaseFor(undefined), null);
  assert.equal(activityLeaseFor({}), null);
  assert.equal(activityLeaseFor({ get wsActivityLease(): never { throw new Error('cross origin'); } }), null);
});

test('adapter preserves receiver, lease handle, and diagnostic snapshot identity', () => {
  const calls: unknown[][] = [];
  const handle = { id: 'lease-1', owner: SHARED_LEASE_OWNERS.openAsk } as unknown as ActivityLeaseHandle;
  const snap: ActivityLeaseSnapshot = {
    version: 1,
    documentActive: true,
    visibilityState: 'visible',
    totals: { leases: 1, activeLeases: 1, raf: 0, timers: 0, observers: 1, listeners: 1 },
    owners: {},
  };
  const raw: WsActivityLeaseGlobal = {
    version: 1,
    register(spec) { assert.equal(this, raw); calls.push(['register', spec]); return handle; },
    releaseOwner(owner, reason) { assert.equal(this, raw); calls.push(['releaseOwner', owner, reason]); return 1; },
    setDocumentActive(active, reason) { assert.equal(this, raw); calls.push(['setDocumentActive', active, reason]); return active; },
    isDocumentActive() { assert.equal(this, raw); return true; },
    syncVisibility(reason) { assert.equal(this, raw); calls.push(['syncVisibility', reason]); return true; },
    resetSession(reason) { assert.equal(this, raw); calls.push(['resetSession', reason]); },
    snapshot() { assert.equal(this, raw); return snap; },
    diagnostics() { assert.equal(this, raw); return snap; },
  };
  const adapter = activityLeaseFor({ wsActivityLease: raw })!;
  const spec = { owner: SHARED_LEASE_OWNERS.openAsk, releaseCondition: 'closed | hidden' };
  assert.equal(adapter.version, 1);
  assert.equal(adapter.register(spec), handle);
  assert.equal(adapter.releaseOwner(SHARED_LEASE_OWNERS.openAsk, 'evict'), 1);
  assert.equal(adapter.setDocumentActive(false, 'hide'), false);
  assert.equal(adapter.isDocumentActive(), true);
  assert.equal(adapter.syncVisibility('visibilitychange'), true);
  adapter.resetSession('swap');
  assert.equal(adapter.snapshot(), snap);
  assert.equal(adapter.diagnostics(), snap);
  assert.deepEqual(calls, [
    ['register', spec],
    ['releaseOwner', 'open-ask', 'evict'],
    ['setDocumentActive', false, 'hide'],
    ['syncVisibility', 'visibilitychange'],
    ['resetSession', 'swap'],
  ]);
});

test('clampWakeDelta bounds resumed animation steps without bursts', () => {
  assert.equal(clampWakeDelta(12_000, 50), 50);
  assert.equal(clampWakeDelta(16, 50), 16);
  assert.equal(clampWakeDelta(-10, 50), 0);
  assert.equal(clampWakeDelta(Number.NaN, 50), 0);
  assert.equal(clampWakeDelta(25, 0), 0);
});
