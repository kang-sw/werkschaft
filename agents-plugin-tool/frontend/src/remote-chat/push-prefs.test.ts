import assert from "node:assert/strict";
import test from "node:test";
import { indexedDBFixture } from "./account-idb-fixture.test.ts";
import { RemoteRelayHostAdapter } from "./adapters.ts";
import { fixture, MockAdapter } from "./broker-fixture.test.ts";
import {
  MAX_ENCODED_ENVELOPE_BYTES, deriveDirectionalKeys, encodeBase64URL, generateX25519KeyPair, openEnvelope, sealEnvelope,
} from "./crypto.ts";
import {
  MAX_MUTED_CONV_IDS, MAX_MUTED_CONV_ID_BYTES, MAX_PUSH_PREFS_JSON_BYTES,
  pushPrefsEnvelope, sendPushPrefs, setConversationPushMuted, setPushPreviewMode, watchPushPrefs,
} from "./push-prefs.ts";
import { FakeTimers, sockets } from "./recovery-fixtures.test.ts";
import { IndexedDBStore, MemoryStore, exportZeroSecretBackup, importZeroSecretBackup } from "./storage.ts";
import type { ConversationRecord, HostRecord, PushPreviewMode } from "./types.ts";

const encoder = new TextEncoder();
const decoder = new TextDecoder("utf-8", { fatal: true });
const room: ConversationRecord = { conv_id: "room", conv_kind: "group", room_title: "", members: [],
  hop_count: 0, hop_budget: 4, hop_paused: false, muted: false, auto_flush: false,
  pending_flush_event_ids: [], created_at: "", updated_at: "" };

function budgetedIds(targetJsonBytes: number, previewMode: PushPreviewMode = "full", ts = "2026-01-01T00:00:00.000Z"): string[] {
  const ids: string[] = [];
  for (let i = 0; ; i++) {
    const baseBytes = encoder.encode(JSON.stringify({ v: 1, type: "push_prefs_upsert", preview_mode: previewMode, muted_conv_ids: ids, ts })).length;
    const remaining = targetJsonBytes - baseBytes;
    if (remaining <= MAX_MUTED_CONV_ID_BYTES + 3) {
      assert.ok(remaining >= 4, `unexpected remaining ${remaining}`);
      // Adding one entry after an existing item adds `,"<id>"` (3 bytes + id.length).
      ids.push("z".repeat(remaining - 3));
      return ids;
    }
    ids.push(`conv-${String(i).padStart(3, "0")}-${"x".repeat(200)}`);
  }
}

test("envelope builds sorted unique ids up to cap and throws on oversized or invalid stores without truncation", async () => {
  const store = new MemoryStore();
  const maxByteId = "é".repeat(128);
  assert.equal(encoder.encode(maxByteId).length, MAX_MUTED_CONV_ID_BYTES);
  const validIds = ["z", "a", "a", maxByteId, ...Array.from({ length: MAX_MUTED_CONV_IDS - 3 }, (_, i) => `id-${i}`)];
  store.listConversations = async () => validIds.map(conv_id => ({ ...room, conv_id, push_muted: true }));
  const envelope = await pushPrefsEnvelope(store, "now");
  assert.deepEqual(envelope, { v: 1, type: "push_prefs_upsert", preview_mode: "full",
    muted_conv_ids: [...new Set(validIds)].sort(), ts: "now" });
  assert.equal(envelope.muted_conv_ids.length, MAX_MUTED_CONV_IDS);

  store.listConversations = async () => Array.from({ length: MAX_MUTED_CONV_IDS + 1 }, (_, i) => ({ ...room, conv_id: `id-${i}`, push_muted: true }));
  await assert.rejects(pushPrefsEnvelope(store, "now"), /Too many muted conversations/);

  for (const badId of ["", "é".repeat(129), "a".repeat(MAX_MUTED_CONV_ID_BYTES + 1)]) {
    store.listConversations = async () => [{ ...room, conv_id: badId, push_muted: true }];
    await assert.rejects(pushPrefsEnvelope(store, "now"), /Conversation ID exceeds/);
  }

  store.listConversations = async () => Array.from({ length: 200 }, (_, i) => ({
    ...room, conv_id: `id-${String(i).padStart(3, "0")}-${"a".repeat(200)}`, push_muted: true,
  }));
  await assert.rejects(pushPrefsEnvelope(store, "now"), /32768-byte envelope budget/);

  await store.putConversation({ ...room, push_muted: false });
  store.listConversations = MemoryStore.prototype.listConversations.bind(store);
  assert.deepEqual((await pushPrefsEnvelope(store, "")).muted_conv_ids, []);
});

test("32768-byte JSON budget satisfies ceil((32768+24+16)*4/3)=43744 sealEnvelope cap and real RemoteRelayHostAdapter sealing", async () => {
  assert.equal(MAX_PUSH_PREFS_JSON_BYTES, 32768);
  assert.equal(Math.ceil((MAX_PUSH_PREFS_JSON_BYTES + 24 + 16) * 4 / 3), 43744);
  assert.ok(43744 <= MAX_ENCODED_ENVELOPE_BYTES);

  const ts = "2026-01-01T00:00:00.000Z";
  const exactIds = budgetedIds(MAX_PUSH_PREFS_JSON_BYTES, "full", ts);
  const store = new MemoryStore();
  for (const conv_id of exactIds) await store.putConversation({ ...room, conv_id, push_muted: true });
  const envelope = await pushPrefsEnvelope(store, ts);
  const plaintext = encoder.encode(JSON.stringify(envelope));
  assert.equal(plaintext.length, MAX_PUSH_PREFS_JSON_BYTES);

  const hostKP = generateX25519KeyPair();
  const devKP = generateX25519KeyPair();
  const hostId = "host-seal";
  const slotId = "slot-seal";
  const keys = await deriveDirectionalKeys(devKP.privateKey, hostKP.publicKey, hostId, slotId);
  const ciphertext = sealEnvelope(keys.d2h, hostId, slotId, "d2h", "env-1", plaintext);
  assert.equal(ciphertext.length, 43744);
  assert.deepEqual(JSON.parse(decoder.decode(openEnvelope(keys.d2h, hostId, slotId, "d2h", "env-1", ciphertext))), envelope);

  // Without the 32768 budget, 1024 valid 256-byte IDs would exceed MAX_ENCODED_ENVELOPE_BYTES in sealEnvelope.
  const huge = encoder.encode(JSON.stringify({ v: 1, type: "push_prefs_upsert", preview_mode: "full",
    muted_conv_ids: Array.from({ length: 256 }, (_, i) => `h-${i}-${"b".repeat(200)}`), ts }));
  assert.throws(() => sealEnvelope(keys.d2h, hostId, slotId, "d2h", "env-huge", huge), /Invalid or oversized encrypted payload/);

  // Real RemoteRelayHostAdapter send path encrypts and transmits the 32768-byte envelope at 43744 encoded chars.
  const ws = sockets(), timers = new FakeTimers();
  const hostRecord: HostRecord = {
    host_id: hostId, host_name: "Desktop", relay_url: "https://relay.example",
    host_public_key: encodeBase64URL(hostKP.publicKey), device_private_key: encodeBase64URL(devKP.privateKey),
    device_public_key: encodeBase64URL(devKP.publicKey), slot_id: slotId, slot_token: encodeBase64URL(new Uint8Array(32).fill(7)),
    last_seq: 0, status: "paired", is_local: false, updated_at: ts,
  };
  const adapter = new RemoteRelayHostAdapter(hostRecord, { socketFactory: ws.factory, timers });
  adapter.connect();
  ws.all[0]!.open();
  await sendPushPrefs(store, [adapter], ts);
  const sentFrame = ws.all[0]!.json().at(-1) as { type: string; envelope_id: string; ciphertext: string };
  assert.equal(sentFrame.type, "send");
  assert.equal(sentFrame.ciphertext.length, 43744);
  assert.deepEqual(JSON.parse(decoder.decode(openEnvelope(keys.d2h, hostId, slotId, "d2h", sentFrame.envelope_id, sentFrame.ciphertext))), envelope);
  adapter.disconnect();

  // One byte over the 32768 budget throws in pushPrefsEnvelope.
  const overIds = budgetedIds(MAX_PUSH_PREFS_JSON_BYTES + 1, "full", ts);
  const overStore = new MemoryStore();
  for (const conv_id of overIds) await overStore.putConversation({ ...room, conv_id, push_muted: true });
  await assert.rejects(pushPrefsEnvelope(overStore, ts), /32768-byte envelope budget/);
});

test("IndexedDB v1 preview round-trip and preference rows are not keys or deliveries", async () => {
  const factory = indexedDBFixture().factory;
  const store = new IndexedDBStore("push", factory);
  assert.deepEqual(await store.getPushPrefs(), { preview_mode: "full" });
  for (const preview_mode of ["sender_only", "generic", "full"] as const) {
    await store.putPushPrefs({ preview_mode });
    const reopened = new IndexedDBStore("push", factory);
    assert.deepEqual(await reopened.getPushPrefs(), { preview_mode });
    reopened.close();
  }
  await store.putPushPrefs({ preview_mode: "future" as PushPreviewMode });
  assert.deepEqual(await store.getPushPrefs(), { preview_mode: "full" });
  assert.equal(await store.getVapidKey(), undefined);
  assert.deepEqual(await store.listForwardDeliveries(), []);
  store.close();
});

test("setters refuse oversized mutes and budget overflows before persisting; unmute still shrinks", async t => {
  const f = await fixture();
  t.after(() => f.broker.close());
  f.remote.sent = [];

  // Per-ID limit refused before persist.
  const tooLongId = "é".repeat(129);
  await f.store.putConversation({ ...room, conv_id: tooLongId });
  await assert.rejects(setConversationPushMuted(f.broker, tooLongId, true), /push mute limit/);
  assert.equal((await f.store.getConversation(tooLongId))?.push_muted, undefined);
  assert.equal(f.remote.sent.length, 0);

  // 1024-count limit refused before persist.
  for (let i = 0; i < MAX_MUTED_CONV_IDS; i++) await f.store.putConversation({ ...room, conv_id: `m-${i}`, push_muted: true });
  await assert.rejects(setConversationPushMuted(f.broker, f.room.conv_id, true), /Too many muted conversations/);
  assert.equal((await f.store.getConversation(f.room.conv_id))?.push_muted, undefined);
  assert.equal(f.remote.sent.length, 0);

  // Unmute shrinks back under cap and succeeds.
  await setConversationPushMuted(f.broker, "m-0", false);
  assert.equal((await f.store.getConversation("m-0"))?.push_muted, undefined);
  assert.equal(f.remote.sent.length, 1);

  // 32768-byte JSON budget refused before persist for mute and preview mode expansion.
  const f2 = await fixture();
  t.after(() => f2.broker.close());
  const exactIds = budgetedIds(MAX_PUSH_PREFS_JSON_BYTES, "full", new Date(f2.clock.now()).toISOString());
  for (const conv_id of exactIds) await f2.store.putConversation({ ...room, conv_id, push_muted: true });
  f2.remote.sent = [];
  const beforeChanges = f2.changes.length;
  await assert.rejects(setConversationPushMuted(f2.broker, f2.room.conv_id, true), /32768-byte envelope budget/);
  assert.equal((await f2.store.getConversation(f2.room.conv_id))?.push_muted, undefined);
  assert.equal(f2.changes.length, beforeChanges);
  assert.equal(f2.remote.sent.length, 0);

  await assert.rejects(setPushPreviewMode(f2.broker, "sender_only"), /32768-byte envelope budget/);
  assert.equal((await f2.store.getPushPrefs()).preview_mode, "full");
  assert.equal(f2.remote.sent.length, 0);
});

test("connect, reconnect and toggles send immediately to remote adapters only; unsubscribe stops watching", async t => {
  const f = await fixture();
  t.after(() => f.broker.close());
  const unwatch = watchPushPrefs(f.broker);
  f.local.sent = []; f.remote.sent = [];
  await f.local.emit({ type: "state", state: "connected" });
  await f.broker.idle();
  assert.equal(f.remote.sent.length, 0);
  for (let i = 0; i < 2; i++) {
    await f.remote.emit({ type: "state", state: "connected" });
    await f.broker.idle();
    assert.equal(f.remote.sent.filter(e => e.type === "push_prefs_upsert").length, i + 1);
    await f.remote.emit({ type: "state", state: "disconnected" });
  }
  await setPushPreviewMode(f.broker, "generic");
  await setConversationPushMuted(f.broker, f.room.conv_id, true);
  assert.deepEqual(f.remote.sent.at(-1), { v: 1, type: "push_prefs_upsert", preview_mode: "generic",
    muted_conv_ids: [f.room.conv_id], ts: new Date(f.clock.now()).toISOString() });
  assert.equal(f.broker.getConversation(f.room.conv_id)?.push_muted, true);
  assert.equal(f.changes.filter(c => c.type === "conversation").at(-1)?.type, "conversation");
  await setConversationPushMuted(f.broker, f.room.conv_id, false);
  assert.equal(Object.hasOwn((await f.store.getConversation(f.room.conv_id))!, "push_muted"), false);
  assert.equal(f.local.sent.length, 0);
  unwatch();
  const count = f.remote.sent.length;
  await f.remote.emit({ type: "state", state: "connected" });
  await f.broker.idle();
  assert.equal(f.remote.sent.length, count);
});

test("connected nonlocal failures reject setters after persist, disconnected ignored, and watch reconnect catches", async t => {
  const bad = new MockAdapter("bad", false) as MockAdapter & { connectionState?: "disconnected" | "connecting" | "reconnecting" | "connected" };
  bad.fail = true;
  const good = new MockAdapter("good", false) as MockAdapter & { connectionState?: "disconnected" | "connecting" | "reconnecting" | "connected" };
  const local = new MockAdapter("local", true);
  await assert.rejects(sendPushPrefs(new MemoryStore(), [bad, good, local], "now"), /offline/);
  assert.equal(good.sent.length, 1);
  assert.equal(local.sent.length, 0);

  for (const state of ["disconnected", "connecting", "reconnecting"] as const) {
    bad.connectionState = state;
    good.sent = [];
    await sendPushPrefs(new MemoryStore(), [bad, good, local], "now");
    assert.equal(good.sent.length, 1);
    assert.equal(bad.sent.length, 0);
  }

  const f = await fixture();
  t.after(() => f.broker.close());
  const extraGood = new MockAdapter("good-remote", false) as MockAdapter & { connectionState?: "disconnected" | "connected" };
  extraGood.connectionState = "connected";
  await f.broker.addAdapter(extraGood);

  // Disconnected remote adapter failure is ignored while prefs still persist.
  const remoteWithState = f.remote as MockAdapter & { connectionState?: "disconnected" | "connected" };
  remoteWithState.connectionState = "disconnected";
  remoteWithState.fail = true;
  await setPushPreviewMode(f.broker, "sender_only");
  assert.equal((await f.store.getPushPrefs()).preview_mode, "sender_only");
  assert.equal(extraGood.sent.at(-1)?.type, "push_prefs_upsert");

  // Connected remote adapter failure rejects setters after persisting and still reaches healthy connected adapters.
  remoteWithState.connectionState = "connected";
  await assert.rejects(setPushPreviewMode(f.broker, "generic"), /offline/);
  assert.equal((await f.store.getPushPrefs()).preview_mode, "generic");
  assert.equal((extraGood.sent.at(-1) as { preview_mode?: string })?.preview_mode, "generic");

  await assert.rejects(setConversationPushMuted(f.broker, f.room.conv_id, true), /offline/);
  assert.equal((await f.store.getConversation(f.room.conv_id))?.push_muted, true);
  assert.deepEqual((extraGood.sent.at(-1) as { muted_conv_ids?: string[] })?.muted_conv_ids, [f.room.conv_id]);

  // watchPushPrefs catches sync failure on reconnect without unhandled rejection, and succeeds once healthy.
  const rejections: unknown[] = [];
  const onUnhandled = (reason: unknown) => { rejections.push(reason); };
  process.on("unhandledRejection", onUnhandled);
  t.after(() => process.off("unhandledRejection", onUnhandled));
  const unwatch = watchPushPrefs(f.broker);
  t.after(unwatch);
  await f.remote.emit({ type: "state", state: "connected" });
  await f.broker.idle();
  await new Promise<void>(resolve => setImmediate(resolve));
  assert.deepEqual(rejections, []);

  remoteWithState.fail = false;
  await f.remote.emit({ type: "state", state: "connected" });
  await f.broker.idle();
  assert.deepEqual(f.remote.sent.at(-1), { v: 1, type: "push_prefs_upsert", preview_mode: "generic",
    muted_conv_ids: [f.room.conv_id], ts: new Date(f.clock.now()).toISOString() });
});

for (const idb of [false, true]) test((idb ? "IndexedDB" : "memory") + " push mute survives replies, manifests and backup", async () => {
  const store = idb ? new IndexedDBStore("merge", indexedDBFixture().factory) : new MemoryStore();
  await store.putConversation({ ...room, push_muted: true });
  await store.commitEvent("manifest", { room_manifest: true, conversation: { ...room, manifest_rev: 2, room_title: "new" } });
  await store.commitEvent("reply", { append_reply: true, conversation: room,
    message: { event_id: "reply", conv_id: room.conv_id, role: "agent", text: "", ts: "", updated_at: "", receipts: [] } });
  assert.equal((await store.getConversation("room"))?.push_muted, true);
  const restored = new MemoryStore();
  await importZeroSecretBackup(restored, await exportZeroSecretBackup(store));
  assert.equal((await restored.getConversation("room"))?.push_muted, true);
  store.close();
});
