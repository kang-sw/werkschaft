import { dataFrames } from "./adapters-room-fixture.test.ts";
import assert from "node:assert/strict";
import test from "node:test";
import { LocalDaemonHostAdapter, RemoteRelayHostAdapter } from "./adapters.ts";
import { deriveDirectionalKeys, encodeBase64URL, generateX25519KeyPair, openEnvelope, sealEnvelope } from "./crypto.ts";
import { FakeTimers, sockets } from "./recovery-fixtures.test.ts";
import type { HostRecord } from "./types.ts";

function fixture() {
  const device = generateX25519KeyPair(new Uint8Array(32).fill(10)), host = generateX25519KeyPair(new Uint8Array(32).fill(11));
  const record: HostRecord = { host_id: "host-one", host_name: "PC", relay_url: "https://old.example", status: "paired", is_local: false,
    host_public_key: encodeBase64URL(host.publicKey), device_private_key: encodeBase64URL(device.privateKey),
    device_public_key: encodeBase64URL(device.publicKey), slot_id: "dev-slot", slot_token: encodeBase64URL(new Uint8Array(32).fill(12)), last_seq: 17, updated_at: "old" };
  return { host, device, record };
}
test("relay_moved persists new URL and zero cursor, ACKs old relay and reconnects; empty delta stays a no-op", async () => {
  const f = fixture(), ws = sockets(), timers = new FakeTimers(), saved: HostRecord[] = [], received: unknown[] = [];
  let reconnected!: () => void;
  const connected = new Promise<void>(resolve => { reconnected = resolve; });
  const adapter = new RemoteRelayHostAdapter(f.record, { timers, persistHost: async host => { saved.push(host); },
    socketFactory: (url, protocols) => { const socket = ws.factory(url, protocols); if (ws.all.length === 2) reconnected(); return socket; } });
  adapter.subscribe(event => { if (event.type === "directory_delta") received.push(event); });
  adapter.connect(); ws.all[0]!.open();
  const keys = await deriveDirectionalKeys(f.host.privateKey, f.device.publicKey, f.record.host_id, f.record.slot_id!);
  const envelope = { v: 1, type: "directory_delta", upsert: [], remove: [], ts: "now", relay_moved: { relay_url: "https://new.example" } };
  const ciphertext = sealEnvelope(keys.h2d, f.record.host_id, f.record.slot_id!, "h2d", "move-id", new TextEncoder().encode(JSON.stringify(envelope)));
  ws.all[0]!.message({ type: "envelope", seq: 18, envelope_id: "move-id", ciphertext });
  await connected;
  assert.equal(saved[0]!.relay_url, "https://new.example"); assert.equal(saved[0]!.last_seq, 0);
  assert.equal(adapter.hostRecord.last_seq, 0);
  assert.equal(new URL(ws.urls[1]!).origin, "wss://new.example"); assert.equal(new URL(ws.urls[1]!).searchParams.get("after_seq"), "0");
  assert.deepEqual(await dataFrames(ws.all[0]!, f.record), [{ type: "ack", up_to_seq: 18 }]);
  const capability = ws.all[0]!.json().find(frame => frame.type === "send")!;
  assert.deepEqual(JSON.parse(new TextDecoder().decode(openEnvelope(keys.d2h, f.record.host_id, f.record.slot_id!,
    "d2h", String(capability.envelope_id), String(capability.ciphertext)))),
  { v: 1, type: "device_capabilities", features: ["room_sync", "attachments"] });
  assert.equal(received.length, 1); assert.equal(ws.all[0]!.readyState, 3);
  adapter.disconnect(); assert.equal(timers.pending.size, 0);
});

test("invalid move URL cannot change the host or acknowledge the notice", async () => {
  const f = fixture(), ws = sockets(), timers = new FakeTimers();
  const adapter = new RemoteRelayHostAdapter(f.record, { timers, socketFactory: ws.factory });
  adapter.connect(); ws.all[0]!.open();
  const keys = await deriveDirectionalKeys(f.host.privateKey, f.device.publicKey, f.record.host_id, f.record.slot_id!);
  const ciphertext = sealEnvelope(keys.h2d, f.record.host_id, f.record.slot_id!, "h2d", "bad-move", new TextEncoder().encode(JSON.stringify({
    v: 1, type: "directory_delta", upsert: [], remove: [], ts: "now", relay_moved: { relay_url: "javascript:alert(1)" },
  })));
  ws.all[0]!.message({ type: "envelope", seq: 18, envelope_id: "bad-move", ciphertext });
  await ws.all[0]!.closed.promise;
  assert.equal(adapter.hostRecord.relay_url, f.record.relay_url); assert.equal(adapter.hostRecord.last_seq, 17);
  assert.deepEqual(await dataFrames(ws.all[0]!, f.record), []); adapter.disconnect();
});

test("unchanged legacy hostEnvelope parser accepts the additive move notice as a directory delta", async () => {
  const ws = sockets(), adapter = new LocalDaemonHostAdapter("host-one", { socketFactory: ws.factory, timers: new FakeTimers() });
  let delivered!: (value: unknown) => void;
  const done = new Promise<unknown>(resolve => { delivered = resolve; });
  adapter.subscribe(event => { if (event.type === "directory_delta") delivered(event); });
  adapter.connect(); ws.all[0]!.open();
  const envelope = { v: 1, type: "directory_delta", upsert: [], remove: [], ts: "now", relay_moved: { relay_url: "https://new.example" } };
  ws.all[0]!.message(envelope);
  assert.deepEqual(await done, envelope); adapter.disconnect();
});
