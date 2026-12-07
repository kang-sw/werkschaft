import assert from "node:assert/strict";
import test from "node:test";
import { LocalDaemonHostAdapter, RemoteRelayHostAdapter } from "./adapters.ts";
import type { AdapterEvent } from "./adapters.ts";
import { RemoteChatBroker } from "./broker.ts";
import { decodeBase64URL, deriveDirectionalKeys, encodeBase64URL, generateX25519KeyPair, openEnvelope, sealEnvelope } from "./crypto.ts";
import { FakeClock } from "./broker-fixture.test.ts";
import { FakeTimers, sockets } from "./recovery-fixtures.test.ts";
import { manifest, syncEvent, ts } from "./room-fixture.test.ts";
import { MemoryStore } from "./storage.ts";
import type { HostEnvelope, HostRecord } from "./types.ts";

async function relay(persistHost?: (host: HostRecord) => Promise<void>) {
  const device = generateX25519KeyPair(), hostKeys = generateX25519KeyPair();
  const host: HostRecord = { host_id: "host_one", host_name: "Host", relay_url: "https://relay.example",
    status: "paired", is_local: false, account_id: "account-one", slot_id: "device-one", slot_token: "token",
    device_private_key: encodeBase64URL(device.privateKey), host_public_key: encodeBase64URL(hostKeys.publicKey),
    last_seq: 0, updated_at: ts };
  const keys = await deriveDirectionalKeys(decodeBase64URL(host.device_private_key!, 32), hostKeys.publicKey, host.host_id, host.slot_id!);
  const ws = sockets(), timers = new FakeTimers();
  const saved: number[] = [], events: AdapterEvent[] = [];
  const adapter = new RemoteRelayHostAdapter(host, { socketFactory: ws.factory, timers,
    persistHost: async h => { saved.push(h.last_seq); await persistHost?.(h); } });
  adapter.subscribe(event => { if (event.type !== "state") events.push(event); });
  const plain = (frame: Record<string, unknown>) => JSON.parse(new TextDecoder().decode(
    openEnvelope(keys.d2h, host.host_id, host.slot_id!, "d2h", String(frame.envelope_id), String(frame.ciphertext)))) as Record<string, unknown>;
  function incoming(value: unknown, seq = 1) {
    const envelope_id = "wire-" + seq;
    const ciphertext = sealEnvelope(keys.h2d, host.host_id, host.slot_id!, "h2d", envelope_id,
      new TextEncoder().encode(typeof value === "string" ? value : JSON.stringify(value)));
    return { type: "envelope", envelope_id, ciphertext, seq };
  }
  return { ws, timers, adapter, saved, events, plain, incoming, host };
}

test("every relay connect and reconnect advertises room_sync and attachments; local drawer never advertises", async t => {
  const f = await relay(); t.after(() => f.adapter.disconnect());
  f.adapter.connect(); f.ws.all[0]!.open();
  await f.ws.all[0]!.waitForSend(raw => raw.includes('"type":"send"'));
  assert.deepEqual(f.plain(f.ws.all[0]!.json()[0]!), { v: 1, type: "device_capabilities", features: ["room_sync", "attachments"] });
  f.ws.all[0]!.serverClose(1006); f.timers.advance(1000); f.ws.all[1]!.open();
  await f.ws.all[1]!.waitForSend(raw => raw.includes('"type":"send"'));
  assert.deepEqual(f.plain(f.ws.all[1]!.json()[0]!), { v: 1, type: "device_capabilities", features: ["room_sync", "attachments"] });
  const ws = sockets(), timers = new FakeTimers();
  const local = new LocalDaemonHostAdapter("host_local", { socketFactory: ws.factory, timers });
  t.after(() => local.disconnect()); local.connect(); ws.all[0]!.open();
  assert.deepEqual(ws.all[0]!.sent, []);
  await assert.rejects(local.send({ v: 1, type: "device_capabilities", features: ["room_sync"] }), /requires a message/);
});

test("encrypted room manifests/events and directory capability updates reach persistence before ACK", async t => {
  const f = await relay(); t.after(() => f.adapter.disconnect());
  f.adapter.connect(); const socket = f.ws.all[0]!; socket.open();
  const frames = [
    syncEvent(),
    { v: 1, type: "room_sync_manifest", event_id: "manifest-wire", manifest: manifest(), ts },
    { v: 1, type: "directory_snapshot", entries: [], daemon_room_fanout: true, ts },
    { v: 1, type: "directory_delta", upsert: [], remove: [], daemon_room_fanout: false, ts },
  ];
  for (const [i, frame] of frames.entries()) socket.message(f.incoming(frame, i + 1));
  await socket.waitForSend(raw => raw === '{"type":"ack","up_to_seq":4}');
  assert.deepEqual(f.saved, [1, 2, 3, 4]);
  assert.deepEqual(f.events.map(e => { const { fromFlush, relaySeq, ...event } = e as HostEnvelope & { fromFlush?: boolean; relaySeq?: number }; return event; }), frames);
});

test("event-first room replay advances the broker cursor and later manifest retains the message", async t => {
  const store = new MemoryStore();
  const f = await relay(async host => { await store.putHost(host); });
  await store.putHost(f.host);
  const broker = new RemoteChatBroker({ store, clock: new FakeClock(), newId: (() => { let id = 0; return () => "broker-" + ++id; })() });
  await broker.addAdapter(f.adapter);
  t.after(() => { broker.close(); f.adapter.disconnect(); });
  f.adapter.connect(); const socket = f.ws.all[0]!; socket.open();
  socket.message(f.incoming(syncEvent({ origin_event_id: "early", text: "arrived first" }), 1));
  socket.message(f.incoming({ v: 1, type: "room_sync_manifest", event_id: "manifest-late", manifest: manifest(), ts }, 2));
  await socket.waitForSend(raw => raw === '{"type":"ack","up_to_seq":2}');
  await broker.idle();
  assert.equal((await store.getHost(f.host.host_id))?.last_seq, 2);
  const placeholder = broker.getConversation("remote-room")!;
  assert.equal(placeholder.manifest_rev, 1);
  assert.equal(placeholder.room_title, "Remote room");
  assert.deepEqual((await broker.getTimeline("remote-room")).map(message => message.event_id), ["early"]);
});

test("malformed room envelopes reject unknown, duplicate, missing and invalid nested fields without cursor advance", async t => {
  const m = { v: 1, type: "room_sync_manifest", event_id: "manifest", manifest: manifest(), ts };
  const event = syncEvent();
  const nested = (patch: Record<string, unknown>) => ({ ...m, manifest: { ...m.manifest, ...patch } });
  const member = (patch: Record<string, unknown>) => nested({ members: [{ ...m.manifest.members[0], ...patch }] });
  const raw = JSON.stringify(m);
  const invalid: unknown[] = [
    { ...m, extra: true }, { ...m, manifest: null }, { ...m, ts: "yesterday" },
    nested({ manifest_rev: 0 }), nested({ manifest_rev: 2 ** 53 }), nested({ fanout_mode: ["daemon"] }),
    nested({ title: "😀".repeat(65) }), nested({ title: "\ud800" }), nested({ conv_id: "bad room" }),
    nested({ updated_by_device: "bad slot" }), nested({ members: [] }), nested({ members: [m.manifest.members[0], m.manifest.members[0]] }),
    nested({ hop_budget: -1 }), nested({ hop_budget: 10001 }), nested({ paused: null }), nested({ extra: 0 }),
    member({ host_id: "short" }), member({ session_reply_id: "bad-id" }), member({ label: "" }), member({ muted: null }), member({ extra: true }),
    raw.replace(',"paused":false', ""), raw.replace('"muted":false', '"muted":false,"muted":false'),
    raw.replace('"manifest_rev":1', '"manifest_rev":1,"manifest_rev":2'),
    raw.replace('"type":"room_sync_manifest"', '"type":"room_sync_manifest","type":"room_sync_manifest"'),
    { ...event, display_only: false }, { ...event, hop: 0 }, { ...event, role: "system" }, { ...event, role: ["agent"] },
    { ...event, role: "human", hop: 0 }, { ...event, forwarding_stopped: 1 }, { ...event, stop_reason: "unknown" },
    { ...event, skipped_hosts: "Host" }, { ...event, skipped_hosts: [null] }, { ...event, text: null },
    { ...event, manifest_rev: 1.5 }, { ...event, extra: 0 }, { ...event, sender_label: "" },
    JSON.stringify(event).replace(',"skipped_hosts":[]', ""),
    JSON.stringify(event).replace('"display_only":true', '"display_only":true,"display_only":true'),
  ];
  for (const [i, frame] of invalid.entries()) {
    const f = await relay(); t.after(() => f.adapter.disconnect());
    f.adapter.connect(); const socket = f.ws.all[0]!; socket.open();
    socket.message(f.incoming(frame));
    assert.equal(await socket.closed.promise, 1011, "case " + i);
    assert.deepEqual(f.events, [], "case " + i);
    assert.deepEqual(f.saved, [], "case " + i);
    assert.equal(socket.json().some(frame => frame.type === "ack"), false, "case " + i);
    f.adapter.disconnect();
  }
});
