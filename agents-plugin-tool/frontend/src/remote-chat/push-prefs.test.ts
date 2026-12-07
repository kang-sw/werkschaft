import assert from "node:assert/strict";
import test from "node:test";
import { indexedDBFixture } from "./account-idb-fixture.test.ts";
import { fixture, MockAdapter } from "./broker-fixture.test.ts";
import { IndexedDBStore, MemoryStore, exportZeroSecretBackup, importZeroSecretBackup } from "./storage.ts";
import { pushPrefsEnvelope, sendPushPrefs, setPushPreviewMode, setConversationPushMuted, watchPushPrefs } from "./push-prefs.ts";
import type { ConversationRecord, PushPreviewMode } from "./types.ts";

const room: ConversationRecord = { conv_id: "room", conv_kind: "group", room_title: "", members: [],
  hop_count: 0, hop_budget: 4, hop_paused: false, muted: false, auto_flush: false,
  pending_flush_event_ids: [], created_at: "", updated_at: "" };

test("envelope defaults, sorted unique UTF-8 bounded ids and cap", async () => {
  const store = new MemoryStore();
  const ids = ["z", "a", "a", "", "é".repeat(129), ...Array.from({ length: 1030 }, (_, i) => "id-" + i)];
  store.listConversations = async () => ids.map(conv_id => ({ ...room, conv_id, push_muted: true }));
  const envelope = await pushPrefsEnvelope(store, "now");
  assert.deepEqual(envelope, { v: 1, type: "push_prefs_upsert", preview_mode: "full",
    muted_conv_ids: [...new Set(ids.filter(id => id && new TextEncoder().encode(id).length <= 256))].sort().slice(0, 1024), ts: "now" });
  assert.equal(envelope.muted_conv_ids.length, 1024);
  await store.putConversation({ ...room, push_muted: false });
  store.listConversations = MemoryStore.prototype.listConversations.bind(store);
  assert.deepEqual((await pushPrefsEnvelope(store, "")).muted_conv_ids, []);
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

test("allSettled continues past an adapter failure", async () => {
  const bad = new MockAdapter("bad", false); bad.fail = true;
  const good = new MockAdapter("good", false);
  const local = new MockAdapter("local", true);
  await sendPushPrefs(new MemoryStore(), [bad, good, local], "now");
  assert.equal(good.sent.length, 1);
  assert.equal(local.sent.length, 0);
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
