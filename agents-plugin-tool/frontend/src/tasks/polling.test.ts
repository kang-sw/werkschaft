import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import { activityLeaseFor, type ActivityLeaseHandle, type WsActivityLeaseGlobal } from "../lib/activity-lease.ts";
import type { Snapshot } from "./contract.ts";
import { POLL_INTERVAL_MS, REQUEST_TIMEOUT_MS, TaskPoller } from "./polling.ts";

const PATH = "/api/tasks/snapshot";
// The registry that the dashboard installs, so timers and suspension are real.
const LEASE_SOURCE = readFileSync(
  new URL("../../../internal/wswhiteboard/assets/activity-lease.js", import.meta.url), "utf8");

const snapshot = (ts: number): Snapshot => ({ host: { ts } }) as unknown as Snapshot;
const flush = (): Promise<void> => new Promise(resolve => setImmediate(resolve));

class FakeWindow {
  time = 1_000;
  /** How far the poller's clock runs behind the timers. */
  lag = 0;
  wsActivityLease: WsActivityLeaseGlobal | null = null;
  readonly performance = { now: (): number => this.time };
  private readonly timers = new Map<number, { at: number; fn: () => void }>();
  private id = 0;

  readonly setTimeout = (fn: () => void, delay = 0): number => {
    this.timers.set(++this.id, { at: this.time + delay, fn });
    return this.id;
  };
  readonly clearTimeout = (id: number): void => { this.timers.delete(id); };

  get pending(): number { return this.timers.size; }

  async advance(ms: number): Promise<void> {
    const end = this.time + ms;
    for (;;) {
      const next = [...this.timers].filter(([, timer]) => timer.at <= end).sort((a, b) => a[1].at - b[1].at)[0];
      if (!next) break;
      this.timers.delete(next[0]);
      this.time = Math.max(this.time, next[1].at);
      next[1].fn();
      await flush();
    }
    this.time = end;
    await flush();
  }
}

interface Call {
  url: string;
  at: number;
  init: RequestInit;
  respond(status: number, body?: unknown): Promise<void>;
  fail(): Promise<void>;
}

function setup({ honorAbort = true, onSample = (): void => {} } = {}) {
  const win = new FakeWindow();
  new Function("window", LEASE_SOURCE)(win);
  const registry = activityLeaseFor(win)!;
  const calls: Call[] = [];
  const events: (number | string)[] = [];
  const poller = new TaskPoller({
    clock: () => win.time - win.lag,
    onSample: sample => { events.push(sample.host.ts); onSample(); },
    onError: reason => { events.push(reason); },
    fetch: (url, init) => new Promise((resolve, reject) => {
      if (honorAbort) init.signal!.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError")));
      calls.push({
        url, init, at: win.time,
        respond: (status, body = {}) => { resolve(new Response(JSON.stringify(body), { status })); return flush(); },
        fail: () => { reject(new TypeError("network")); return flush(); },
      });
    }),
  });
  const lease = (): ActivityLeaseHandle =>
    registry.register({ owner: "tasks", releaseCondition: "suspended", active: true });
  const last = (): Call => calls.at(-1)!;
  const answer = (): Promise<void> => last().respond(200, snapshot(win.time));
  return { win, registry, calls, events, poller, lease, last, answer };
}

test("hydrates first, then alternates host-only and process pulls every 2s", async () => {
  const t = setup();
  t.poller.resume(t.lease());
  assert.equal(t.calls.length, 0);
  await t.win.advance(0);
  for (let i = 0; i < 4; i++) {
    await t.answer();
    await t.win.advance(POLL_INTERVAL_MS - 1);
    assert.equal(t.calls.length, i + 1);
    await t.win.advance(1);
  }
  assert.deepEqual(t.calls.map(call => call.url),
    [`${PATH}?history=1`, `${PATH}?processes=0`, PATH, `${PATH}?processes=0`, PATH]);
  assert.deepEqual(t.calls.map(call => call.at), [1_000, 3_000, 5_000, 7_000, 9_000]);
  assert.deepEqual(t.events, [1_000, 3_000, 5_000, 7_000]);
  const { credentials, cache } = t.last().init;
  assert.deepEqual({ credentials, cache }, { credentials: "same-origin", cache: "no-store" });
});

test("never overlaps a slow request and holds one managed timer", async () => {
  const t = setup();
  t.poller.resume(t.lease());
  await t.win.advance(5_000);
  assert.equal(t.calls.length, 1);
  assert.equal(t.registry.snapshot().totals.timers, 1);
  await t.answer();
  assert.equal(t.registry.snapshot().totals.timers, 1);
  await t.win.advance(0);
  assert.deepEqual(t.calls.map(call => call.at), [1_000, 6_000]);
  assert.equal(t.registry.snapshot().totals.timers, 1);
  assert.equal(t.win.pending, 1);
});

test("cleanup aborts silently, and resume on another lease keeps the spacing", async () => {
  const t = setup();
  const first = t.lease();
  const pause = t.poller.resume(first);
  await t.win.advance(500);
  pause();
  pause();
  first.release();
  await flush();
  assert.equal(t.last().init.signal!.aborted, true);
  assert.equal(t.win.pending, 0);
  assert.deepEqual(t.events, []);

  t.poller.resume(t.lease());
  await t.win.advance(1_499);
  assert.equal(t.calls.length, 1);
  await t.win.advance(1);
  assert.deepEqual(t.calls.map(call => call.at), [1_000, 3_000]);
  assert.equal(t.last().url, `${PATH}?history=1`);
});

test("rapid transitions start no extra request", async () => {
  const t = setup();
  const lease = t.lease();
  let pause = t.poller.resume(lease);
  await t.win.advance(0);
  for (let i = 0; i < 10; i++) {
    pause();
    pause = t.poller.resume(lease);
    await t.win.advance(100);
  }
  assert.equal(t.calls.length, 1);
  assert.equal(t.win.pending, 1);
  await t.win.advance(1_000);
  assert.deepEqual(t.calls.map(call => call.at), [1_000, 3_000]);
});

test("each resumed interval restarts with history and the process tree", async () => {
  const t = setup();
  const lease = t.lease();
  const pause = t.poller.resume(lease);
  await t.win.advance(0);
  await t.answer();
  await t.win.advance(POLL_INTERVAL_MS);
  await t.answer();
  pause();
  assert.equal(t.win.pending, 0);
  await t.win.advance(30_000);
  assert.equal(t.calls.length, 2);
  t.poller.resume(lease);
  await t.win.advance(0);
  assert.equal(t.last().url, `${PATH}?history=1`);
  await t.answer();
  await t.win.advance(POLL_INTERVAL_MS);
  assert.equal(t.last().url, `${PATH}?processes=0`);
});

test("a new resume replaces the old interval, whose cleanup is then inert", async () => {
  const t = setup();
  const old = t.poller.resume(t.lease());
  await t.win.advance(0);
  const next = t.poller.resume(t.lease());
  assert.equal(t.last().init.signal!.aborted, true);
  old();
  await t.win.advance(POLL_INTERVAL_MS);
  assert.equal(t.calls.length, 2);
  await t.answer();
  assert.deepEqual(t.events, [3_000]);
  next();
  assert.equal(t.win.pending, 0);
});

test("ignores a late response of an earlier interval, even a denied one", async () => {
  const t = setup({ honorAbort: false });
  const lease = t.lease();
  t.poller.resume(lease)();
  const pause = t.poller.resume(lease);
  await t.win.advance(0);
  pause();
  t.poller.resume(lease);
  await t.win.advance(POLL_INTERVAL_MS);
  assert.equal(t.calls.length, 2);
  await t.calls[0]!.respond(403);
  assert.deepEqual(t.events, []);
  await t.answer();
  assert.deepEqual(t.events, [3_000]);
});

for (const [status, reason] of [[401, "denied"], [403, "denied"], [404, "unsupported"]] as const) {
  test(`${status} stops the poller for good`, async () => {
    const t = setup();
    const lease = t.lease();
    const pause = t.poller.resume(lease);
    await t.win.advance(0);
    await t.last().respond(status);
    assert.deepEqual(t.events, [reason]);
    assert.equal(t.win.pending, 0);
    pause();
    t.poller.resume(lease);
    t.poller.resume(t.lease());
    await t.win.advance(60_000);
    assert.equal(t.calls.length, 1);
    assert.deepEqual(t.events, [reason]);
  });
}

test("transient failures keep the normal cadence and queries", async () => {
  const t = setup();
  t.poller.resume(t.lease());
  await t.win.advance(0);
  await t.last().respond(503);
  await t.win.advance(POLL_INTERVAL_MS);
  await t.last().fail();
  await t.win.advance(POLL_INTERVAL_MS);
  await t.last().respond(200, null);
  await t.win.advance(POLL_INTERVAL_MS);
  await t.answer();
  await t.win.advance(POLL_INTERVAL_MS);
  assert.deepEqual(t.events, ["transient", "transient", "transient", 7_000]);
  assert.deepEqual(t.calls.map(call => call.at), [1_000, 3_000, 5_000, 7_000, 9_000]);
  assert.deepEqual(t.calls.map(call => call.url), [
    `${PATH}?history=1`, `${PATH}?processes=0`, PATH, `${PATH}?processes=0`, PATH,
  ]);
});

test("a request that hangs times out once, and its late response is ignored", async () => {
  const t = setup({ honorAbort: false });
  t.poller.resume(t.lease());
  await t.win.advance(REQUEST_TIMEOUT_MS - 1);
  assert.deepEqual(t.events, []);
  await t.win.advance(1);
  assert.deepEqual(t.events, ["transient"]);
  assert.equal(t.calls[0]!.init.signal!.aborted, true);
  await t.calls[0]!.respond(200, snapshot(1));
  assert.deepEqual(t.events, ["transient"]);
  await t.win.advance(0);
  assert.deepEqual(t.calls.map(call => call.at), [1_000, 11_000]);
  assert.equal(t.last().url, `${PATH}?processes=0`);
});

test("a hidden document gets no sample and leaves no timer without cleanup", async () => {
  const t = setup();
  const lease = t.lease();
  const pause = t.poller.resume(lease);
  await t.win.advance(0);
  t.registry.setDocumentActive(false);
  await t.answer();
  await t.win.advance(60_000);
  assert.deepEqual(t.events, []);
  assert.equal(t.calls.length, 1);
  assert.equal(t.win.pending, 0);
  pause();
  t.registry.setDocumentActive(true);
  t.poller.resume(lease);
  await t.win.advance(0);
  assert.equal(t.last().url, `${PATH}?history=1`);
});

test("the sample callback can stop polling", async () => {
  let pause = (): void => {};
  const t = setup({ onSample: () => pause() });
  pause = t.poller.resume(t.lease());
  await t.win.advance(0);
  await t.answer();
  assert.equal(t.win.pending, 0);
  await t.win.advance(60_000);
  assert.equal(t.calls.length, 1);
});

test("a timer that fires early waits for the rest of the interval", async () => {
  const t = setup();
  t.poller.resume(t.lease());
  await t.win.advance(0);
  await t.answer();
  t.win.lag = 0.4;
  await t.win.advance(POLL_INTERVAL_MS);
  assert.equal(t.calls.length, 1);
  assert.equal(t.win.pending, 1);
  await t.win.advance(1);
  assert.deepEqual(t.calls.map(call => call.at), [1_000, 3_001]);
});
