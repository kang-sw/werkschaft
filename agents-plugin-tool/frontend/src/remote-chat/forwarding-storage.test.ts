import assert from "node:assert/strict";
import test from "node:test";
import { IndexedDBStore, MemoryStore, exportZeroSecretBackup, importZeroSecretBackup } from "./storage.ts";
import { indexedDBFixture } from "./account-idb-fixture.test.ts";
import { forwardDeliveryId } from "./forwarding.ts";
import type { ForwardDelivery } from "./forwarding.ts";
import type { ChatMessage, ConversationRecord } from "./types.ts";

const room: ConversationRecord = { conv_id: "room", conv_kind: "group", room_title: "Group",
  members: [{ host_id: "pc", session_reply_id: "a" }, { host_id: "pc", session_reply_id: "b" }],
  hop_unlimited: true, forwarding_stopped: false, forward_pending_event_ids: ["source"],
  hop_count: 1, hop_budget: 4, hop_paused: false, muted: false, auto_flush: true,
  pending_flush_event_ids: [], created_at: "", updated_at: "" };
const message: ChatMessage = { event_id: "wave", conv_id: "room", role: "forward", text: "", ts: "", updated_at: "", receipts: [] };
const job: ForwardDelivery = { id: forwardDeliveryId("wave", room.members[1]!), conv_id: "room", member: room.members[1]!,
  state: "pending", envelope: { v: 1, type: "message", event_id: "wave", conv_id: "room", conv_kind: "group",
    session_reply_id: "b", room_title: "Group", sender: "A", members: "A, B", text: "digest", ts: "" } };

for (const idb of [false, true]) test((idb ? "IndexedDB" : "Memory") + " commits recipient jobs and completion atomically with replay markers", async () => {
  const f = indexedDBFixture();
  const store = idb ? new IndexedDBStore("atomic", f.factory) : new MemoryStore();
  const patch = { conversation: room, message, forward_deliveries: [job] };
  if (idb) {
    f.failNextPut("vapid");
    await assert.rejects(store.commitEvent("wave", patch), /Injected/);
    assert.equal(await store.hasSeen("wave"), false); assert.equal(await store.getMessage("wave"), undefined);
    assert.equal(await store.getConversation("room"), undefined); assert.deepEqual(await store.listForwardDeliveries(), []);
  }
  assert.equal(await store.commitEvent("wave", patch), true);
  assert.equal(await store.commitEvent("wave", patch), false);
  const jobs = await store.listForwardDeliveries(); assert.deepEqual(jobs, [job]); jobs[0]!.envelope.text = "mutated";
  assert.equal((await store.listForwardDeliveries())[0]!.envelope.text, "digest");
  if (idb) {
    f.failNextPut("messages");
    await assert.rejects(store.commitEvent("receipt", { message, completed_forward_ids: [job.id] }), /Injected/);
    assert.equal(await store.hasSeen("receipt"), false); assert.equal((await store.listForwardDeliveries()).length, 1);
  }
  await store.commitEvent("receipt", { message, completed_forward_ids: [job.id] });
  assert.deepEqual(await store.listForwardDeliveries(), []); assert.equal(await store.hasSeen("receipt"), true);
  store.close();
});

test("queue rows and colors preserve the VAPID key and v1 open contract through reopen", async () => {
  const f = indexedDBFixture(), versions: Array<number | undefined> = [];
  const factory = { open(name: string, version?: number) { versions.push(version); return f.factory.open(name, version); } } as IDBFactory;
  const first = new IndexedDBStore("v1", factory);
  const vapid = { id: "device" as const, vapid_public_key: "PUBLIC", vapid_private_jwk: { kty: "EC" as const, crv: "P-256" as const, x: "X", y: "Y", d: "SECRET" }, created_at: "" };
  await first.putVapidKey(vapid); await first.putHostColors({ pc: "#abcdef" }); await first.putForwardDelivery(job);
  first.close();
  const second = new IndexedDBStore("v1", factory);
  assert.deepEqual(await second.getVapidKey(), vapid); assert.deepEqual(await second.getHostColors(), { pc: "#abcdef" });
  assert.deepEqual(await second.listForwardDeliveries(), [job]);
  await second.putVapidKey({ ...vapid, created_at: "updated by old device-key writer" });
  assert.deepEqual(await second.listForwardDeliveries(), [job]); assert.deepEqual(versions, [1, 1]); second.close();
});

test("backup retains unlimited and Stop preferences but excludes actionable queue and debounce state", async () => {
  const store = new MemoryStore(); await store.putConversation({ ...room, forwarding_stopped: true });
  await store.putForwardDelivery(job);
  const backup = await exportZeroSecretBackup(store);
  assert.equal(backup.conversations[0]!.hop_unlimited, true);
  assert.equal(backup.conversations[0]!.forwarding_stopped, true);
  assert.equal(backup.conversations[0]!.forward_pending_event_ids, undefined);
  assert.equal(JSON.stringify(backup).includes("digest"), false);
  const target = new MemoryStore(); await importZeroSecretBackup(target, backup);
  const restored = (await target.getConversation("room"))!;
  assert.equal(restored.hop_unlimited, true); assert.equal(restored.hop_paused, true);
  assert.equal(restored.forwarding_stopped, true); assert.deepEqual(await target.listForwardDeliveries(), []);
});
