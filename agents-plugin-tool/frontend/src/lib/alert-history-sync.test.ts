import assert from "node:assert/strict";
import { test } from "node:test";
import { createHistorySync, type LoadResult } from "./alert-history-sync.ts";

type Pending = { resolve: (r: LoadResult) => void };

function harness() {
  const pending: Pending[] = [];
  const applied: number[] = [];
  const failed: number[] = [];
  let loads = 0;
  const sync = createHistorySync({
    load: () => {
      loads++;
      return new Promise<LoadResult>((resolve) => pending.push({ resolve }));
    },
    apply: (p) => applied.push(p.rev),
    fail: (s) => failed.push(s),
  });
  const answer = async (rev: number, ok = true): Promise<void> => {
    const p = pending.shift();
    assert.ok(p, "a load is pending");
    p.resolve(ok ? { ok: true, status: 200, body: { rev, entries: [] } } : { ok: false, status: 503, body: null });
    // let the sync loop observe the answer
    for (let i = 0; i < 5; i++) await Promise.resolve();
  };
  return { sync, pending, applied, failed, answer, loads: () => loads };
}

test("a wake at the applied revision does not refetch", async () => {
  const h = harness();
  const first = h.sync.wake(3);
  await h.answer(3);
  await first;
  assert.deepEqual(h.applied, [3]);
  await h.sync.wake(3);
  assert.equal(h.loads(), 1);
  assert.equal(h.sync.applied(), 3);
});

test("a burst during a fetch coalesces into one follow-up", async () => {
  const h = harness();
  const done = h.sync.wake(1);
  void h.sync.wake(2);
  void h.sync.wake(3);
  void h.sync.wake(4);
  assert.equal(h.loads(), 1);
  await h.answer(1);
  assert.equal(h.loads(), 2);
  await h.answer(4);
  await done;
  assert.deepEqual(h.applied, [1, 4]);
  assert.equal(h.loads(), 2);
});

test("no follow-up when the in-flight answer already reached the wanted revision", async () => {
  const h = harness();
  const done = h.sync.wake(1);
  void h.sync.wake(2);
  await h.answer(2);
  await done;
  assert.equal(h.loads(), 1);
  assert.deepEqual(h.applied, [2]);
});

test("a wake without a revision always refetches", async () => {
  const h = harness();
  const a = h.sync.wake(5);
  await h.answer(5);
  await a;
  const b = h.sync.wake();
  assert.equal(h.loads(), 2);
  await h.answer(5);
  await b;
  const c = h.sync.wake(6);
  void h.sync.wake();
  await h.answer(6);
  assert.equal(h.loads(), 4);
  await h.answer(6);
  await c;
});

test("a failed load reports and stops until the next wake", async () => {
  const h = harness();
  const a = h.sync.wake(1);
  await h.answer(0, false);
  await a;
  assert.deepEqual(h.failed, [503]);
  assert.deepEqual(h.applied, []);
  assert.equal(h.pending.length, 0);
  const b = h.sync.wake(1);
  await h.answer(1);
  await b;
  assert.deepEqual(h.applied, [1]);
});

test("a thrown load is a failure with status 0; stop discards late answers", async () => {
  const failed: number[] = [];
  const s = createHistorySync({ load: () => Promise.reject(new Error("net")), apply: () => assert.fail("no apply"), fail: (n) => failed.push(n) });
  await s.wake(1);
  assert.deepEqual(failed, [0]);

  const h = harness();
  const p = h.sync.wake(2);
  h.sync.stop();
  await h.answer(2);
  await p;
  assert.deepEqual(h.applied, []);
  await h.sync.wake(3);
  assert.equal(h.loads(), 1);
});


test("startup binding wakes recover a 503 already in flight", async () => {
  const h = harness();
  const done = h.sync.wake(0);
  void h.sync.wake(1); // history was bound while the unavailable GET settled
  await h.answer(0, false);
  assert.equal(h.loads(), 2);
  void h.sync.wake(2); // recovered alarms bound during the second GET
  await h.answer(1);
  assert.equal(h.loads(), 3);
  await h.answer(2);
  await done;
  assert.deepEqual(h.failed, [503]);
  assert.deepEqual(h.applied, [1, 2]);
  await h.sync.wake(2);
  assert.equal(h.loads(), 3);
});
