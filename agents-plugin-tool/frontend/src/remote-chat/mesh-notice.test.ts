import assert from "node:assert/strict";
import test from "node:test";
import { LocalDaemonHostAdapter, RemoteRelayHostAdapter } from "./adapters.ts";
import type { AdapterEvent } from "./adapters.ts";
import { RemoteChatBroker } from "./broker.ts";
import type { BrokerChange } from "./broker.ts";
import { parseMeshNotice } from "./mesh-notice.ts";
import { MemoryStore } from "./storage.ts";
import { deriveDirectionalKeys, encodeBase64URL, generateX25519KeyPair, sealEnvelope } from "./crypto.ts";
import { FakeTimers, sockets } from "./recovery-fixtures.test.ts";
import type { HostRecord } from "./types.ts";

const notice = { kind: "loop_breaker" as const, local_session: "Local", peer: "Office / Remote", until: "2026-12-06T12:00:00Z" };
const delta = { v: 1 as const, type: "directory_delta" as const, upsert: [], remove: [], ts: "2026-12-06T11:50:00Z" };
test("mesh notice parser accepts additive fields and ignores malformed notices", () => {
  assert.deepEqual(parseMeshNotice({ ...notice, future: true }), notice);
  for (const value of [null, [], "notice", {}, { ...notice, kind: "future" }, { ...notice, local_session: 1 }, { ...notice, peer: "" },
    ...["", "tomorrow", "2026-02-30T12:00:00Z", "2026-12-06T24:00:00Z", "2026-12-06T12:00:00"].map(until => ({ ...notice, until }))]) {
    assert.equal(parseMeshNotice(value), undefined);
  }
});
test("local host envelope parser preserves legacy deltas and removes malformed notice members", async t => {
  const ws = sockets(), adapter = new LocalDaemonHostAdapter("local", { socketFactory: ws.factory, timers: new FakeTimers() });
  t.after(() => adapter.disconnect());
  adapter.connect(); ws.all[0]!.open();
  for (const [input, expected] of [[delta, delta], [{ ...delta, mesh_notice: notice }, { ...delta, mesh_notice: notice }],
    [{ ...delta, mesh_notice: { ...notice, until: "invalid" } }, delta],
    [{ ...delta, remove: ["removed"], mesh_notice: notice }, { ...delta, remove: ["removed"] }]] as const) {
    let deliver!: (event: AdapterEvent) => void;
    const done = new Promise<AdapterEvent>(resolve => { deliver = resolve; });
    const stop = adapter.subscribe(event => { if (event.type === "directory_delta") deliver(event); });
    ws.all[0]!.message(input); assert.deepEqual(await done, expected); stop();
  }
});
test("broker emits a typed advisory without storing a conversation message or changing legacy behavior", async t => {
  const store = new MemoryStore(), broker = new RemoteChatBroker({ store }); t.after(() => broker.close());
  await broker.ready;
  const changes: BrokerChange[] = []; broker.subscribe(change => changes.push(change));
  await broker.receive("host-one", { ...delta, mesh_notice: notice });
  assert.deepEqual(changes, [{ type: "directory", hostId: "host-one", contacts: [] }, { type: "mesh_notice", hostId: "host-one", notice }]);
  assert.deepEqual(await store.listConversations(), []);
  changes.length = 0;
  await broker.receive("host-one", { ...delta, mesh_notice: { ...notice, peer: "" } });
  assert.deepEqual(changes, [{ type: "directory", hostId: "host-one", contacts: [] }]);
});
test("encrypted remote notices reach broker subscribers before durable cursor/ACK; malformed notices still ACK", async t => {
  const device = generateX25519KeyPair(new Uint8Array(32).fill(10)), host = generateX25519KeyPair(new Uint8Array(32).fill(11));
  const record: HostRecord = { host_id: "host-one", host_name: "PC", relay_url: "https://relay.example", status: "paired", is_local: false,
    host_public_key: encodeBase64URL(host.publicKey), device_private_key: encodeBase64URL(device.privateKey),
    device_public_key: encodeBase64URL(device.publicKey), slot_id: "dev-slot", slot_token: encodeBase64URL(new Uint8Array(32).fill(12)), last_seq: 0, updated_at: "old" };
  const store = new MemoryStore(); await store.putHost(record);
  const broker = new RemoteChatBroker({ store }), changes: BrokerChange[] = [], ws = sockets(), saved: HostRecord[] = [];
  t.after(() => broker.close());
  broker.subscribe(change => { if (change.type === "mesh_notice") { assert.equal(saved.length, 0); changes.push(change); } });
  const adapter = new RemoteRelayHostAdapter(record, { socketFactory: ws.factory, timers: new FakeTimers(), persistHost: async host => { saved.push(host); } });
  await broker.addAdapter(adapter); adapter.connect(); ws.all[0]!.open();
  const keys = await deriveDirectionalKeys(host.privateKey, device.publicKey, record.host_id, record.slot_id!);
  for (const seq of [1, 2]) {
    const envelope_id = "notice-" + seq;
    const ciphertext = sealEnvelope(keys.h2d, record.host_id, record.slot_id!, "h2d", envelope_id, new TextEncoder().encode(JSON.stringify({ ...delta,
      mesh_notice: seq === 1 ? notice : { ...notice, until: "invalid" } })));
    ws.all[0]!.message({ type: "envelope", seq, envelope_id, ciphertext });
    await ws.all[0]!.waitForSend(raw => raw === JSON.stringify({ type: "ack", up_to_seq: seq }));
    assert.equal(adapter.hostRecord.last_seq, seq);
  }
  assert.deepEqual(changes, [{ type: "mesh_notice", hostId: record.host_id, notice }]);
  assert.deepEqual(saved.map(h => h.last_seq), [1, 2]);
});
