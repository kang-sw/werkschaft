import assert from "node:assert/strict";
import test from "node:test";
import { LocalDaemonHostAdapter, RemoteRelayHostAdapter } from "./adapters.ts";
import type { AdapterEvent } from "./adapters.ts";
import { RemoteChatBroker } from "./broker.ts";
import { decodeBase64URL, deriveDirectionalKeys, encodeBase64URL, generateX25519KeyPair, openEnvelope, sealEnvelope } from "./crypto.ts";
import { entry, FakeClock } from "./broker-fixture.test.ts";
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

test("I5: Stop while relay socket is disconnected is retained durably and resent with stable IDs on reconnect", async t => {
  const store = new MemoryStore();
  const f = await relay(async host => { await store.putHost(host); });
  await store.putHost(f.host);
  const clock = new FakeClock();
  let ids = 0;
  const broker = new RemoteChatBroker({ store, clock, newId: () => "ctrl-" + ++ids });
  await broker.addAdapter(f.adapter);
  t.after(() => { broker.close(); f.adapter.disconnect(); });
  f.adapter.connect();
  const first = f.ws.all[0]!; first.open();
  await first.waitForSend(raw => raw.includes('"type":"send"'));
  first.message(f.incoming({
    v: 1, type: "directory_snapshot", daemon_room_fanout: true,
    entries: [entry("alpha", { binding_mode: "remote_bound" }), entry("beta", { binding_mode: "remote_bound" })], ts,
  }, 1));
  await first.waitForSend(raw => raw === '{"type":"ack","up_to_seq":1}');
  const room = await broker.createConversation([
    { host_id: f.host.host_id, session_reply_id: "alpha" },
    { host_id: f.host.host_id, session_reply_id: "beta" },
  ], "Live Room");
  assert.equal(room.fanout_mode, "daemon");
  assert.equal(room.manifest_rev, 1);
  const waitPendingCount = (expected: number) => new Promise<void>(resolve => {
    const check = (count: number) => { if (count === expected) { off(); resolve(); } };
    const off = broker.subscribe(change => {
      if (change.type === "conversation" && change.conversation.conv_id === room.conv_id) {
        check(change.conversation.pending_room_sync?.length ?? 0);
      }
    });
    check(broker.getConversation(room.conv_id)?.pending_room_sync?.length ?? 0);
  });
  await first.waitForSend(() => first.json().filter(frame => frame.type === "send").length === 2);
  const initialFrame = first.json().filter(frame => frame.type === "send")[1]!;
  assert.equal(f.plain(initialFrame).type, "room_manifest_upsert");
  const initialCleared = waitPendingCount(0);
  first.message({ type: "accepted", envelope_id: initialFrame.envelope_id, seq: 1 });
  await initialCleared;
  assert.equal((await store.getConversation(room.conv_id))!.pending_room_sync, undefined);

  // Drop relay socket; Stop commits locally and retains pending room_control durably.
  first.serverClose(1006);
  const sendCountBeforeStop = first.json().length;
  await broker.setForwardingStopped(room.conv_id, true);
  const stopped = broker.getConversation(room.conv_id)!;
  assert.equal(stopped.forwarding_stopped, true);
  assert.equal(stopped.manifest_rev, 2);
  assert.equal(first.json().length, sendCountBeforeStop, "nothing sent while disconnected");
  const pending = (await store.getConversation(room.conv_id))!.pending_room_sync!;
  assert.equal(pending.length, 1);
  assert.equal(pending[0]!.envelope.type, "room_control");
  const controlId = pending[0]!.envelope.type === "room_control" ? pending[0]!.envelope.control_id : "";
  assert.ok(controlId);

  // Also queue a rename manifest upsert while still disconnected; both flush in FIFO order on reconnect.
  const renamed = await broker.renameConversation(room.conv_id, "Paused Room");
  assert.equal(renamed.manifest_rev, 3);
  assert.equal((await store.getConversation(room.conv_id))!.pending_room_sync!.length, 2);

  // Reconnect writes only the first FIFO entry (pause), then drops BEFORE relay sends "accepted":
  // serial per-host delivery holds rename behind pause, and unaccepted writes remain durable.
  f.timers.advance(1000);
  const second = f.ws.all[1]!; second.open();
  await second.waitForSend(() => second.json().filter(frame => frame.type === "send").length === 2);
  await broker.idle();
  const attempt1 = second.json().filter(frame => frame.type === "send").map(frame => ({ id: frame.envelope_id, body: f.plain(frame) }));
  assert.equal(attempt1.length, 2, "later queued manifest stays blocked until pause is accepted");
  assert.equal(attempt1[0]!.body.type, "device_capabilities");
  assert.equal(attempt1[1]!.body.type, "room_control");
  assert.equal(attempt1[1]!.body.action, "pause");
  assert.equal(attempt1[1]!.body.control_id, controlId);
  assert.equal((attempt1[1]!.body.manifest as Record<string, unknown>).manifest_rev, 2);
  assert.equal((attempt1[1]!.body.manifest as Record<string, unknown>).paused, true);
  assert.equal((await store.getConversation(room.conv_id))!.pending_room_sync!.length, 2, "unaccepted writes remain pending");

  // Reconnect again: exact same control_id, manifest_rev, and wire envelope_id resend;
  // relay "accepted" on pause immediately flushes rename next in FIFO order.
  second.serverClose(1006);
  f.timers.advance(2000);
  const third = f.ws.all[2]!; third.open();
  await third.waitForSend(() => third.json().filter(frame => frame.type === "send").length === 2);
  await broker.idle();
  const pauseResend = third.json().filter(frame => frame.type === "send").map(frame => ({ id: frame.envelope_id, body: f.plain(frame) }));
  assert.equal(pauseResend.length, 2);
  assert.equal(pauseResend[1]!.id, attempt1[1]!.id);
  assert.equal(pauseResend[1]!.body.control_id, controlId);
  const oneLeft = waitPendingCount(1);
  third.message({ type: "accepted", envelope_id: pauseResend[1]!.id, seq: 2 });
  await oneLeft;
  await third.waitForSend(() => third.json().filter(frame => frame.type === "send").length === 3);
  await broker.idle();
  const renameSend = third.json().filter(frame => frame.type === "send")[2]!;
  const renameBody = f.plain(renameSend);
  assert.equal(renameBody.type, "room_manifest_upsert");
  assert.equal((renameBody.manifest as Record<string, unknown>).manifest_rev, 3);
  assert.equal((renameBody.manifest as Record<string, unknown>).title, "Paused Room");
  assert.equal((await store.getConversation(room.conv_id))!.pending_room_sync!.length, 1);
  const allCleared = waitPendingCount(0);
  third.message({ type: "accepted", envelope_id: renameSend.envelope_id, seq: 3 });
  await allCleared;
  assert.equal((await store.getConversation(room.conv_id))!.pending_room_sync, undefined);

  // Subsequent reconnect after relay acceptance does not resend cleared controls or manifests.
  third.serverClose(1006);
  f.timers.advance(4000);
  const fourth = f.ws.all[3]!; fourth.open();
  await fourth.waitForSend(raw => raw.includes('"type":"send"'));
  await broker.idle();
  assert.deepEqual(fourth.json().filter(frame => frame.type === "send").map(frame => f.plain(frame).type), ["device_capabilities"]);
});

test("I5: relay error clears in-flight state for retry and ACK timeout forces reconnect without stalling", async t => {
  const store = new MemoryStore();
  const f = await relay(async host => { await store.putHost(host); });
  await store.putHost(f.host);
  const clock = new FakeClock();
  let ids = 0;
  const broker = new RemoteChatBroker({ store, clock, newId: () => "ack-" + ++ids });
  await broker.addAdapter(f.adapter);
  t.after(() => { broker.close(); f.adapter.disconnect(); });
  f.adapter.connect();
  const first = f.ws.all[0]!; first.open();
  await first.waitForSend(raw => raw.includes('"type":"send"'));
  first.message(f.incoming({
    v: 1, type: "directory_snapshot", daemon_room_fanout: true,
    entries: [entry("alpha", { binding_mode: "remote_bound" }), entry("beta", { binding_mode: "remote_bound" })], ts,
  }, 1));
  await first.waitForSend(raw => raw === '{"type":"ack","up_to_seq":1}');
  const room = await broker.createConversation([
    { host_id: f.host.host_id, session_reply_id: "alpha" },
    { host_id: f.host.host_id, session_reply_id: "beta" },
  ], "ACK Room");
  await first.waitForSend(() => first.json().filter(frame => frame.type === "send").length === 2);
  const initFrame = first.json().filter(frame => frame.type === "send")[1]!;
  first.message({ type: "accepted", envelope_id: initFrame.envelope_id, seq: 1 });
  await new Promise<void>(resolve => {
    const off = broker.subscribe(c => {
      if (c.type === "conversation" && c.conversation.conv_id === room.conv_id && !c.conversation.pending_room_sync?.length) {
        off(); resolve();
      }
    });
    if (!broker.getConversation(room.conv_id)?.pending_room_sync?.length) { off(); resolve(); }
  });

  // Queue a pause while disconnected, then reconnect.
  first.serverClose(1006);
  await broker.setForwardingStopped(room.conv_id, true);
  f.timers.advance(1000);
  const second = f.ws.all[1]!; second.open();
  await second.waitForSend(() => second.json().filter(frame => frame.type === "send").length === 2);
  const sent1 = second.json().filter(frame => frame.type === "send")[1]!;
  const body1 = f.plain(sent1);
  assert.equal(body1.type, "room_control");
  assert.equal(body1.action, "pause");

  // Relay error on the open socket clears inFlight and schedules retry without stalling.
  const errorSeen = new Promise<void>(resolve => {
    const off = broker.subscribe(c => { if (c.type === "adapter" && c.event.type === "error") { off(); resolve(); } });
  });
  second.message({ type: "error", code: "rate_limited" });
  await errorSeen;
  await clock.advance(5000, broker);
  await second.waitForSend(() => second.json().filter(frame => frame.type === "send").length === 3);
  const sent2 = second.json().filter(frame => frame.type === "send")[2]!;
  assert.equal(sent2.envelope_id, sent1.envelope_id);
  assert.equal(f.plain(sent2).control_id, body1.control_id);

  // If no accepted/error arrives within 10s ACK timeout, broker triggers reconnectNow() and resends.
  await clock.advance(10000, broker);
  assert.equal(f.ws.all.length, 3, "ACK timeout opens a fresh socket via reconnectNow");
  const third = f.ws.all[2]!; third.open();
  await third.waitForSend(() => third.json().filter(frame => frame.type === "send").length === 2);
  const sent3 = third.json().filter(frame => frame.type === "send")[1]!;
  assert.equal(sent3.envelope_id, sent1.envelope_id);
  assert.equal(f.plain(sent3).control_id, body1.control_id);
  const cleared = new Promise<void>(resolve => {
    const off = broker.subscribe(c => {
      if (c.type === "conversation" && c.conversation.conv_id === room.conv_id && !c.conversation.pending_room_sync?.length) {
        off(); resolve();
      }
    });
  });
  third.message({ type: "accepted", envelope_id: sent3.envelope_id, seq: 2 });
  await cleared;
  assert.equal((await store.getConversation(room.conv_id))!.pending_room_sync, undefined);
});

test("I5/Upgrade: account-tagged daemon room reconciles stable manifest without rev bump or cross-account leak", async t => {
  const store = new MemoryStore();
  const f = await relay(async host => { await store.putHost(host); });
  await store.putHost(f.host);
  await store.putHost({ ...f.host, host_id: "host_acct2", account_id: "account-two" });
  // Retained daemon room has historical account provenance but no pending queue.
  await store.putConversation({
    conv_id: "legacy-daemon-room", conv_kind: "group", room_title: "Legacy Wiped Room",
    members: [
      { host_id: f.host.host_id, session_reply_id: "alpha", label: "Alpha", muted: false },
      { host_id: f.host.host_id, session_reply_id: "beta", label: "Beta", muted: true },
    ],
    fanout_mode: "daemon", manifest_rev: 4, updated_by_device: "device-other",
    daemon_account_id: "account-one",
    hop_count: 0, hop_budget: 12, hop_paused: false, forwarding_stopped: false,
    muted: false, auto_flush: false, pending_flush_event_ids: [],
    created_at: ts, updated_at: ts,
  });
  // Historical room owned by Account B must NEVER be reconstructed onto Account A host.
  await store.putConversation({
    conv_id: "other-account-room", conv_kind: "group", room_title: "Account B Room",
    members: [
      { host_id: f.host.host_id, session_reply_id: "alpha", label: "Alpha", muted: false },
      { host_id: f.host.host_id, session_reply_id: "beta", label: "Beta", muted: false },
    ],
    fanout_mode: "daemon", manifest_rev: 9, updated_by_device: "device-one",
    daemon_account_id: "account-two",
    hop_count: 0, hop_budget: 12, hop_paused: false, forwarding_stopped: false,
    muted: false, auto_flush: false, pending_flush_event_ids: [],
    created_at: ts, updated_at: ts,
  });
  // Pre-upgrade legacy room spanning two accounts must NEVER be reconstructed either.
  await store.putConversation({
    conv_id: "mixed-legacy-room", conv_kind: "group", room_title: "Mixed Legacy Room",
    members: [
      { host_id: f.host.host_id, session_reply_id: "alpha", label: "Alpha", muted: false },
      { host_id: "host_acct2", session_reply_id: "gamma", label: "Gamma", muted: false },
    ],
    fanout_mode: "daemon", manifest_rev: 3, updated_by_device: "device-one",
    hop_count: 0, hop_budget: 12, hop_paused: false, forwarding_stopped: false,
    muted: false, auto_flush: false, pending_flush_event_ids: [],
    created_at: ts, updated_at: ts,
  });
  // Room with an already-queued pause control (carries manifest) keeps exact pending edits/order.
  const pendingManifest = {
    conv_id: "pending-edit-room", manifest_rev: 8, updated_by_device: "device-one",
    title: "Pending Edit", fanout_mode: "daemon" as const,
    members: [
      { host_id: f.host.host_id, session_reply_id: "alpha", label: "Alpha", muted: false },
      { host_id: f.host.host_id, session_reply_id: "beta", label: "Beta", muted: false },
    ],
    hop_budget: 12, paused: true,
  };
  await store.putConversation({
    conv_id: "pending-edit-room", conv_kind: "group", room_title: "Pending Edit",
    members: pendingManifest.members,
    fanout_mode: "daemon", manifest_rev: 8, updated_by_device: "device-one",
    daemon_account_id: "account-one",
    pending_room_sync: [{
      id: "ctrl-pause-8", hosts: [f.host.host_id], account_id: "account-one", slot_id: "device-one",
      envelope: { v: 1, type: "room_control", conv_id: "pending-edit-room", action: "pause", control_id: "ctrl-pause-8", manifest: pendingManifest, ts },
    }],
    hop_count: 0, hop_budget: 12, hop_paused: false, forwarding_stopped: true,
    muted: false, auto_flush: false, pending_flush_event_ids: [],
    created_at: ts, updated_at: ts,
  });
  // Room with a queued manifest-less reset_hops (behind pending-edit-room's in-flight pause) gets
  // its reconciled manifest prepended BEFORE reset_hops so daemon restores the room before resetting hops.
  await store.putConversation({
    conv_id: "pending-reset-room", conv_kind: "group", room_title: "Reset Room",
    members: [
      { host_id: f.host.host_id, session_reply_id: "alpha", label: "Alpha", muted: false },
      { host_id: f.host.host_id, session_reply_id: "beta", label: "Beta", muted: false },
    ],
    fanout_mode: "daemon", manifest_rev: 7, updated_by_device: "device-one",
    daemon_account_id: "account-one",
    pending_room_sync: [{
      id: "ctrl-reset-1", hosts: [f.host.host_id], account_id: "account-one", slot_id: "device-one",
      envelope: { v: 1, type: "room_control", conv_id: "pending-reset-room", action: "reset_hops", control_id: "ctrl-reset-1", ts },
    }],
    hop_count: 0, hop_budget: 12, hop_paused: false, forwarding_stopped: false,
    muted: false, auto_flush: false, pending_flush_event_ids: [],
    created_at: ts, updated_at: ts,
  });

  const broker = new RemoteChatBroker({ store, clock: new FakeClock(), newId: () => "unused-id" });
  await broker.addAdapter(f.adapter);
  t.after(() => { broker.close(); f.adapter.disconnect(); });
  f.adapter.connect();
  const socket = f.ws.all[0]!; socket.open();
  await socket.waitForSend(raw => raw.includes('"type":"send"'));
  socket.message(f.incoming({
    v: 1, type: "directory_snapshot", daemon_room_fanout: true,
    entries: [entry("alpha", { binding_mode: "remote_bound" }), entry("beta", { binding_mode: "remote_bound" })], ts,
  }, 1));
  await socket.waitForSend(raw => raw === '{"type":"ack","up_to_seq":1}');
  await broker.idle();

  // Reconciliation preserves the recorded account, revision, and update timestamp.
  const legacy = (await store.getConversation("legacy-daemon-room"))!;
  assert.equal(legacy.manifest_rev, 4);
  assert.equal(legacy.updated_by_device, "device-other");
  assert.equal(legacy.updated_at, ts);
  assert.equal(legacy.daemon_account_id, "account-one");
  assert.equal(legacy.pending_room_sync?.length, 1);
  // Account B room and mixed-account legacy room must have zero pending reconciliation.
  assert.equal((await store.getConversation("other-account-room"))!.pending_room_sync, undefined);
  assert.equal((await store.getConversation("mixed-legacy-room"))!.pending_room_sync, undefined);
  // pending-edit-room already had a manifest-bearing control -> untouched.
  assert.deepEqual((await store.getConversation("pending-edit-room"))!.pending_room_sync!.map(e => e.id), ["ctrl-pause-8"]);
  // pending-reset-room must have reconciled rev 7 manifest prepended BEFORE reset_hops.
  const resetRoom = (await store.getConversation("pending-reset-room"))!;
  assert.equal(resetRoom.manifest_rev, 7);
  assert.deepEqual(resetRoom.pending_room_sync!.map(e => e.envelope.type), ["room_manifest_upsert", "room_control"]);

  // Drain all 4 serialized room frames (pause, legacy manifest, resetRoom manifest, reset_hops).
  const delivered: Array<Record<string, unknown>> = [];
  for (let i = 0; i < 4; i++) {
    await socket.waitForSend(() => socket.json().filter(frame => frame.type === "send").length >= i + 2);
    const frame = socket.json().filter(frame => frame.type === "send")[i + 1]!;
    delivered.push(f.plain(frame));
    socket.message({ type: "accepted", envelope_id: frame.envelope_id, seq: i + 1 });
    await broker.idle();
  }
  await new Promise<void>(resolve => {
    const check = async () => {
      const rooms = await Promise.all([
        store.getConversation("legacy-daemon-room"),
        store.getConversation("pending-edit-room"),
        store.getConversation("pending-reset-room"),
      ]);
      if (rooms.every(r => !r?.pending_room_sync?.length)) { off(); resolve(); }
    };
    const off = broker.subscribe(() => { void check(); });
    void check();
  });
  const legacySend = delivered.find(d => d.type === "room_manifest_upsert" && (d.manifest as Record<string, unknown>).conv_id === "legacy-daemon-room");
  assert.ok(legacySend, "legacy room manifest reconciled");
  assert.equal((legacySend!.manifest as Record<string, unknown>).manifest_rev, 4);
  assert.equal((legacySend!.manifest as Record<string, unknown>).updated_by_device, "device-other");
  assert.equal(delivered.some(d => ["other-account-room", "mixed-legacy-room"].includes(String((d.manifest as Record<string, unknown> | undefined)?.conv_id ?? d.conv_id))), false,
    "cross-account rooms never reconstructed onto Account A host");
  const resetFrames = delivered.filter(d => ((d.manifest as Record<string, unknown> | undefined)?.conv_id ?? d.conv_id) === "pending-reset-room");
  assert.deepEqual(resetFrames.map(d => d.type), ["room_manifest_upsert", "room_control"]);
  assert.equal((resetFrames[0]!.manifest as Record<string, unknown>).manifest_rev, 7);
});


test("I1/Upgrade: untagged single-host legacy room never republishes after the host rebinds A to B", async t => {
  const store = new MemoryStore();
  const f = await relay();
  await store.putHost(f.host);
  const legacy = {
    conv_id: "untagged-account-a-room", conv_kind: "group" as const, room_title: "Private account A title",
    members: [
      { host_id: f.host.host_id, session_reply_id: "alpha", label: "A Alpha", muted: false },
      { host_id: f.host.host_id, session_reply_id: "beta", label: "A Beta", muted: false },
    ],
    fanout_mode: "daemon" as const, manifest_rev: 4, updated_by_device: "device-one",
    hop_count: 0, hop_budget: 12, hop_paused: false, forwarding_stopped: false,
    muted: false, auto_flush: false, pending_flush_event_ids: [], created_at: ts, updated_at: ts,
  };
  await store.putConversation(legacy);
  // Host and device IDs survive account changes. Every current member now
  // resolves to B, which supplies no evidence about the retained room's owner.
  const rebound = { ...f.host, account_id: "account-two" };
  await store.putHost(rebound);
  const adapter = new RemoteRelayHostAdapter(rebound, {
    socketFactory: f.ws.factory, timers: f.timers, persistHost: host => store.putHost(host),
  });
  const broker = new RemoteChatBroker({ store, clock: new FakeClock(), newId: () => "unused-id" });
  t.after(() => { broker.close(); adapter.disconnect(); });
  await broker.addAdapter(adapter);
  adapter.connect();
  const socket = f.ws.all[0]!;
  socket.open();
  await socket.waitForSend(raw => raw.includes('"type":"send"'));
  socket.message(f.incoming({
    v: 1, type: "directory_snapshot", daemon_room_fanout: true,
    entries: [entry("alpha", { binding_mode: "remote_bound" }), entry("beta", { binding_mode: "remote_bound" })], ts,
  }, 1));
  await socket.waitForSend(raw => raw === '{"type":"ack","up_to_seq":1}');
  await broker.idle();
  assert.equal((await store.getHost(f.host.host_id))!.account_id, "account-two");
  const retained = (await store.getConversation(legacy.conv_id))!;
  assert.equal(retained.pending_room_sync, undefined);
  assert.equal(retained.daemon_account_id, undefined);
  assert.deepEqual(retained, legacy, "ambiguous room stays local until explicit recovery");
  const sent = socket.json().filter(frame => frame.type === "send").map(f.plain);
  assert.deepEqual(sent.map(envelope => envelope.type), ["device_capabilities"], "no account A manifest/control is sent to B");
});
