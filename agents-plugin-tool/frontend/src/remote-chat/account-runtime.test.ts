import assert from "node:assert/strict";
import test from "node:test";
import { RemoteChatBroker } from "./broker.ts";
import { RemoteRelayHostAdapter } from "./adapters.ts";
import { createAccountDiscovery, DISCOVERY_BURST_DELAYS_MS, DISCOVERY_REFRESH_MIN_MS, watchAccountDiscovery } from "./account-runtime.ts";
import { accountFixture } from "./account-service-fixture.test.ts";
import { FakeTimers, sockets } from "./recovery-fixtures.test.ts";
import { sign } from "./account-records.ts";

test("discovery starts and refreshes real broker adapters and disconnects a revoked account host", async t => {
  const f = await accountFixture(), ws = sockets(), savedWebSocket = globalThis.WebSocket;
  globalThis.WebSocket = class {
    constructor(url: string, protocols?: string[]) { return ws.factory(url, protocols); }
  } as unknown as typeof WebSocket;
  const broker = new RemoteChatBroker({ store: f.hosts, accountStore: f.accounts, accountFetch: f.fetch });
  t.after(() => { broker.close(); globalThis.WebSocket = savedWebSocket; });
  await broker.ready; await broker.accounts.acceptPairing(f.candidate);
  f.setGrants([await f.grant(1)]); await broker.accounts.sync();
  assert.ok(broker.getAdapter("host-one") instanceof RemoteRelayHostAdapter);
  assert.equal(ws.all.length, 1); assert.equal(broker.listHosts().length, 1);
  f.setGrants([await f.grant(2)]); await broker.accounts.sync();
  assert.equal(ws.all.length, 2); assert.equal(ws.all[0]!.readyState, 3);
  assert.equal(broker.listHosts().length, 1);
  await f.roster.append(await sign(f.rootSeed, { v: 1, type: "revoke", account_id: f.account_id, subject_ed25519_pub: f.hostEd,
    mode: "retire", since_log_seq: 0, since_hash: "0".repeat(64), issuer: "root:" + f.root }));
  await broker.accounts.sync();
  assert.equal(ws.all.length, 2); assert.equal(ws.all[1]!.readyState, 3);
  assert.equal(broker.listHosts()[0]!.status, "revoked");
});

test("account lifecycle syncs at start and visible foreground, and removes the listener on teardown", async () => {
  const doc = Object.assign(new EventTarget(), { visibilityState: "visible" });
  let calls = 0;
  const broker = { accounts: { sync: async () => { calls++; } } } as unknown as RemoteChatBroker;
  const errors: unknown[] = [];
  const stop = watchAccountDiscovery(broker, doc as unknown as Document, error => errors.push(error));
  assert.equal(calls, 1);
  // Each sync settles before the next trigger; a trigger during an in-flight sync shares it.
  await new Promise<void>((resolve) => setImmediate(resolve));
  doc.visibilityState = "hidden"; doc.dispatchEvent(new Event("visibilitychange")); assert.equal(calls, 1);
  doc.visibilityState = "visible"; doc.dispatchEvent(new Event("visibilitychange")); assert.equal(calls, 2);
  await new Promise<void>((resolve) => setImmediate(resolve));
  stop(); doc.dispatchEvent(new Event("visibilitychange")); assert.equal(calls, 2);
  assert.deepEqual(errors, []);
});

function discoveryFixture() {
  const doc = Object.assign(new EventTarget(), { visibilityState: "visible" });
  const calls: (string | undefined)[] = []; const errors: unknown[] = [];
  let release: (() => void) | undefined; let hold = false; let fail = false;
  const broker = { accounts: { sync: (id?: string) => {
    calls.push(id);
    if (fail) return Promise.reject(new Error("relay down"));
    return hold ? new Promise<void>((resolve) => { release = resolve; }) : Promise.resolve();
  } } } as unknown as RemoteChatBroker;
  const timers = new FakeTimers();
  const discovery = createAccountDiscovery(broker, doc as unknown as Document, error => errors.push(error), { timers, now: () => timers.now });
  const settle = () => new Promise<void>((resolve) => setImmediate(resolve));
  return { discovery, timers, calls, errors, settle, hold: (on: boolean) => { hold = on; }, fail: (on: boolean) => { fail = on; }, release: () => release?.() };
}

test("post-enrollment burst syncs now, retries on the finite schedule within 30 s, then stops", async () => {
  const f = discoveryFixture(); f.calls.length = 0;
  assert.ok(DISCOVERY_BURST_DELAYS_MS.reduce((sum, ms) => sum + ms, 0) <= 30000);
  await f.discovery.burst("acct");
  assert.deepEqual(f.calls, ["acct"]);
  for (const [step, delay] of DISCOVERY_BURST_DELAYS_MS.entries()) {
    await f.timers.scheduled(delay);
    f.timers.advance(delay); await f.settle();
    assert.equal(f.calls.length, step + 2);
  }
  assert.equal(f.timers.pending.size, 0, "no retry after the last step");
  assert.deepEqual(new Set(f.calls), new Set(["acct"]));
  f.discovery.stop();
});

test("burst retries swallow late-grant failures, a new burst replaces the old one, and pause/stop cancel pending retries", async () => {
  const f = discoveryFixture(); f.calls.length = 0;
  await f.discovery.burst("acct");
  f.fail(true); f.timers.advance(DISCOVERY_BURST_DELAYS_MS[0]!); await f.settle();
  assert.equal(f.calls.length, 2); assert.deepEqual(f.errors, [], "retry failures are not reported");
  await f.timers.scheduled(DISCOVERY_BURST_DELAYS_MS[1]!); f.fail(false);
  await f.discovery.burst("other");
  assert.equal(f.timers.pending.size, 1, "the replaced burst left no retry behind");
  f.discovery.pause(); assert.equal(f.timers.pending.size, 0);
  f.timers.advance(60000); await f.settle();
  assert.deepEqual(f.calls, ["acct", "acct", "other"]);
  await f.discovery.burst("acct"); assert.equal(f.timers.pending.size, 1);
  f.discovery.stop(); assert.equal(f.timers.pending.size, 0);
  await f.discovery.burst("acct");
  assert.equal(f.calls.length, 4, "a stopped discovery never syncs again");
});

test("immediate burst failure rejects to the caller and still schedules retries", async () => {
  const f = discoveryFixture(); f.calls.length = 0;
  f.fail(true);
  await assert.rejects(f.discovery.burst("acct"), /relay down/);
  assert.equal(f.timers.pending.size, 1);
  f.discovery.stop();
});

test("drawer-open refresh is throttled and shares one in-flight sync", async () => {
  const f = discoveryFixture();
  assert.deepEqual(f.calls, [undefined], "mount sync");
  await f.settle();
  f.discovery.refresh(); assert.equal(f.calls.length, 1, "within the throttle window");
  f.timers.advance(DISCOVERY_REFRESH_MIN_MS);
  f.hold(true); f.discovery.refresh(); assert.equal(f.calls.length, 2);
  f.timers.advance(DISCOVERY_REFRESH_MIN_MS); f.discovery.refresh();
  assert.equal(f.calls.length, 2, "an in-flight sync is shared");
  f.release(); await f.settle();
  f.hold(false); f.discovery.refresh(); assert.equal(f.calls.length, 3); await f.settle();
  f.fail(true); f.timers.advance(DISCOVERY_REFRESH_MIN_MS); f.discovery.refresh(); await f.settle();
  assert.equal(f.errors.length, 1, "refresh failures are reported");
  f.discovery.stop();
  f.timers.advance(DISCOVERY_REFRESH_MIN_MS); f.discovery.refresh(); assert.equal(f.calls.length, 4);
});
