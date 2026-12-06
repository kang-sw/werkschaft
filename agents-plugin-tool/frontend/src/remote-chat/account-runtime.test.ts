import assert from "node:assert/strict";
import test from "node:test";
import { RemoteChatBroker } from "./broker.ts";
import { RemoteRelayHostAdapter } from "./adapters.ts";
import { watchAccountDiscovery } from "./account-runtime.ts";
import { accountFixture } from "./account-service-fixture.test.ts";
import { sockets } from "./recovery-fixtures.test.ts";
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
  doc.visibilityState = "hidden"; doc.dispatchEvent(new Event("visibilitychange")); assert.equal(calls, 1);
  doc.visibilityState = "visible"; doc.dispatchEvent(new Event("visibilitychange")); assert.equal(calls, 2);
  stop(); doc.dispatchEvent(new Event("visibilitychange")); assert.equal(calls, 2);
  assert.deepEqual(errors, []);
});
