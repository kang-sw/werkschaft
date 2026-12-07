import assert from "node:assert/strict";
import test from "node:test";
import { indexedDBFixture } from "./account-idb-fixture.test.ts";
import { IndexedDBStore, MemoryStore, exportZeroSecretBackup, importZeroSecretBackup } from "./storage.ts";
import { RemoteChatBroker } from "./broker.ts";
import { MockAdapter, entry, FakeClock } from "./broker-fixture.test.ts";
import { blob, host, request, status, ts } from "./attachments-fixture.test.ts";
import { syncEvent } from "./room-fixture.test.ts";
import { TransferApprovals } from "./transfer-approvals.ts";
import type { DeviceEnvelope } from "./types.ts";

test("reply, room-sync and owner echoes retain descriptors after reopening IndexedDB v1; backup strips secrets", async t => {
  const fixture = indexedDBFixture(), store = new IndexedDBStore("attachments", fixture.factory);
  const h = host(); await store.putHost(h);
  const broker = new RemoteChatBroker({ store, clock: new FakeClock() }); t.after(() => broker.close());
  const adapter = new MockAdapter(h.host_id, false); await broker.addAdapter(adapter);
  await adapter.emit({ v: 1, type: "directory_snapshot", entries: [entry("alpha")], attachments: true, ts });
  const room = await broker.createConversation([{ host_id: h.host_id, session_reply_id: "alpha" }]);
  const { descriptor } = await blob();
  await adapter.emit({ v: 1, type: "reply", event_id: "reply", conv_id: room.conv_id, session_reply_id: "alpha", handle: "alpha", text: "answer", attachments: [descriptor], ts });
  await adapter.emit(syncEvent({ attachments: [descriptor] }));
  const human = await broker.sendHumanMessage(room.conv_id, "tag-free", [descriptor]);
  assert.deepEqual(adapter.messages()[0]!.attachments, [descriptor]);
  assert.equal(adapter.messages()[0]!.text, "tag-free");
  broker.close(); store.close();
  const reopened = new IndexedDBStore("attachments", fixture.factory); t.after(() => reopened.close());
  for (const id of ["reply", "origin-event", human.event_id]) assert.deepEqual((await reopened.getMessage(id))!.attachments, [descriptor]);
  assert.equal((await reopened.getHost(h.host_id))!.attachments, true);
  const backup = await exportZeroSecretBackup(reopened);
  const serialized = JSON.stringify(backup);
  assert.equal(serialized.includes("attachments"), false);
  assert.equal(serialized.includes(descriptor.cek), false);
  // Malicious imports do not bypass the zero-secret contract.
  backup.messages[0]!.attachments = [descriptor];
  const restored = new MemoryStore(); await importZeroSecretBackup(restored, backup);
  assert.ok((await restored.listMessages()).every(m => m.attachments === undefined));
});

test("approval requests persist in keyed vapid rows, decide binds stored hash order/recipient set, another device resolves", async t => {
  const fixture = indexedDBFixture(), store = new IndexedDBStore("approvals", fixture.factory);
  const broker = new RemoteChatBroker({ store, clock: new FakeClock() }); t.after(() => broker.close());
  const h = host(); await store.putHost(h);
  const adapter = new MockAdapter(h.host_id, false); await broker.addAdapter(adapter);
  const req = request({ attachments: [...request().attachments, { ...request().attachments[0]!, attach_id: "d".repeat(16), sha256: "e".repeat(64) }] });
  await adapter.emit(req);
  assert.equal(broker.approvals.list(h.host_id)[0]!.status, "pending_approval");
  broker.close(); store.close();
  const reopened = new IndexedDBStore("approvals", fixture.factory); t.after(() => reopened.close());
  const sent: DeviceEnvelope[] = [], approvals = new TransferApprovals({ store: reopened, now: () => Date.parse(ts),
    send: async (_host, e) => { sent.push(e); } }); t.after(() => approvals.destroy()); await approvals.ready;
  const changes: boolean[] = []; approvals.subscribe(() => changes.push(!!approvals.list()[0]?.deciding));
  assert.equal(approvals.list()[0]!.request!.text_preview, req.text_preview);
  assert.equal(approvals.list()[0]!.id, "transfer:host_one:" + req.transfer_id);
  await approvals.decide(h.host_id, req.transfer_id, "approve");
  assert.deepEqual(sent, [{ v: 1, type: "transfer_approval_decision", transfer_id: req.transfer_id, decision: "approve",
    sha256: ["c".repeat(64), "e".repeat(64)], recipients: [{ host_id: "host_two", session_reply_id: "beta" }], ts }]);
  assert.equal(approvals.list()[0]!.deciding, true);
  await approvals.receive(h.host_id, status());
  assert.equal(approvals.list()[0]!.status, "delivered");
  assert.equal(approvals.list()[0]!.deciding, undefined);
  assert.equal(approvals.list()[0]!.decided_by, "other-device");
  assert.deepEqual(changes, [true, false]);
  await approvals.receive(h.host_id, req);
  assert.equal(approvals.list()[0]!.status, "delivered");
  const again = new TransferApprovals({ store: reopened, now: () => Date.parse(ts), send: async () => {} }); await again.ready;
  assert.equal(again.list()[0]!.status, "delivered"); again.destroy();
});

test("unknown statuses create minimal cards; bounded retention prunes old terminal/expired records and failed send clears deciding", async () => {
  const store = new MemoryStore();
  let now = Date.parse(ts);
  const approvals = new TransferApprovals({ store, now: () => now, send: async () => { throw new Error("offline"); } });
  await approvals.ready;
  await approvals.receive("host_one", status());
  assert.equal(approvals.list()[0]!.request, undefined);
  await approvals.receive("host_one", request({ transfer_id: "f".repeat(32) }));
  await assert.rejects(approvals.decide("host_one", "f".repeat(32), "deny"), /offline/);
  assert.equal(approvals.list().find(r => r.transfer_id === "f".repeat(32))!.deciding, undefined);
  now += 10 * 24 * 60 * 60 * 1000;
  await approvals.receive("host_one", status({ transfer_id: "0".repeat(32), ts: new Date(now).toISOString() }));
  assert.equal(approvals.list().length, 1);
  assert.equal((await store.listTransferApprovals()).length, 1);
  approvals.destroy();
});

test("uploads await fresh capability after reload/reconnect; absent deltas preserve it and absent snapshots clear it", async t => {
  const store = new MemoryStore(); await store.putHost(host());
  const broker = new RemoteChatBroker({ store, clock: new FakeClock() }); t.after(() => broker.close());
  const adapter = new MockAdapter("host_one", false); await broker.addAdapter(adapter);
  const room = await broker.createConversation([{ host_id: "host_one", session_reply_id: "alpha" }]);
  assert.equal(broker.attachments.canUpload(room), false);
  await adapter.emit({ v: 1, type: "directory_snapshot", entries: [entry("alpha")], attachments: true, ts });
  assert.equal(broker.attachments.canUpload(room), true);
  await adapter.emit({ v: 1, type: "directory_delta", upsert: [], remove: [], ts });
  assert.equal(broker.attachments.canUpload(room), true);
  await adapter.emit({ type: "state", state: "reconnecting" });
  await adapter.emit({ type: "state", state: "connected" });
  assert.equal(broker.attachments.canUpload(room), false);
  await adapter.emit({ v: 1, type: "directory_delta", upsert: [], remove: [], attachments: true, ts });
  assert.equal(broker.attachments.canUpload(room), true);
  await adapter.emit({ v: 1, type: "directory_snapshot", entries: [entry("alpha")], ts });
  assert.equal(broker.attachments.canUpload(room), false);
  const local = new MockAdapter("host_one", true); await broker.addAdapter(local);
  await local.emit({ v: 1, type: "directory_snapshot", entries: [entry("alpha")], attachments: true, ts });
  assert.equal(broker.attachments.canUpload(room), false);
});
