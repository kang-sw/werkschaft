import assert from "node:assert/strict";
import test from "node:test";
import { indexedDBFixture } from "./account-idb-fixture.test.ts";
import { IndexedDBStore, exportZeroSecretBackup, importZeroSecretBackup } from "./storage.ts";
import { manifest, syncEvent, ts } from "./room-fixture.test.ts";
import type { ChatMessage, ConversationRecord } from "./types.ts";

test("IndexedDB v1 persists room fields and zero-secret backup/import round-trips all display metadata", async t => {
  const f = indexedDBFixture();
  const versions: (number | undefined)[] = [];
  const factory = { open(name: string, version?: number) {
    versions.push(version); return f.factory.open(name, version);
  } } as unknown as IDBFactory;
  const source = new IndexedDBStore("rooms", factory); t.after(() => source.close());
  const m = manifest();
  const conversation: ConversationRecord = { conv_id: m.conv_id, conv_kind: "group", room_title: m.title, members: m.members,
    fanout_mode: m.fanout_mode, manifest_rev: m.manifest_rev, updated_by_device: m.updated_by_device,
    hop_count: 2, hop_budget: 12, hop_paused: false, muted: false, auto_flush: false,
    pending_flush_event_ids: [], created_at: ts, updated_at: ts };
  const event = syncEvent();
  const message: ChatMessage = { event_id: event.origin_event_id, conv_id: m.conv_id, role: "agent",
    text: event.text, ts, updated_at: ts, host_id: event.origin_host_id, session_reply_id: event.session_reply_id,
    origin_event_id: event.origin_event_id, display_only: true, sender_label: "Host / Alpha",
    forwarding_stopped: true, stop_reason: "hop_limit", skipped_hosts: ["Host Two"], receipts: [] };
  const gap: ChatMessage = { event_id: "gap", conv_id: m.conv_id, role: "system", text: "", ts,
    updated_at: ts, marker: "gap", display_only: true, receipts: [] };
  await source.putConversation(conversation);
  await source.putMessage(message); await source.putMessage(gap); await source.markSeen(message.origin_event_id!);
  const backup = await exportZeroSecretBackup(source);
  assert.deepEqual(backup.conversations, [conversation]);
  assert.deepEqual(JSON.parse(JSON.stringify(backup.messages)), [gap, message]);
  const targetFixture = indexedDBFixture();
  const target = new IndexedDBStore("imported", targetFixture.factory); t.after(() => target.close());
  await importZeroSecretBackup(target, JSON.parse(JSON.stringify(backup)));
  assert.deepEqual(await target.getConversation(m.conv_id), { ...conversation, hop_paused: true });
  assert.deepEqual(await target.listMessages(), JSON.parse(JSON.stringify(backup.messages)));
  assert.equal(await target.hasSeen(message.origin_event_id!), true);
  source.close();
  const reopened = new IndexedDBStore("rooms", factory); t.after(() => reopened.close());
  assert.deepEqual(await reopened.getConversation(m.conv_id), conversation);
  assert.deepEqual(await reopened.getMessage(message.event_id), message);
  assert.deepEqual(versions, [1, 1]);
});

test("atomic manifest event commits keep the greatest revision across independent IndexedDB connections", async t => {
  const f = indexedDBFixture();
  const a = new IndexedDBStore("concurrent", f.factory), b = new IndexedDBStore("concurrent", f.factory);
  t.after(() => { a.close(); b.close(); });
  const room: ConversationRecord = { conv_id: "room", conv_kind: "group", room_title: "Z", members: [],
    fanout_mode: "daemon", manifest_rev: 8, updated_by_device: "device-z",
    hop_count: 0, hop_budget: 12, hop_paused: false, muted: false, auto_flush: false,
    pending_flush_event_ids: [], created_at: ts, updated_at: ts };
  await Promise.all([
    a.commitEvent("z", { conversation: room, room_manifest: true }),
    b.commitEvent("a", { conversation: { ...room, room_title: "A", updated_by_device: "device-a" }, room_manifest: true }),
  ]);
  assert.deepEqual(await a.getConversation(room.conv_id), room);
  await a.commitEvent("reply", { append_reply: true, message: { event_id: "reply", conv_id: room.conv_id,
    role: "agent", text: "stray", ts, updated_at: ts, receipts: [] }, conversation: { ...room, fanout_mode: "pwa", pending_flush_event_ids: ["reply"] } });
  assert.deepEqual((await b.getConversation(room.conv_id))!.pending_flush_event_ids, []);
  assert.equal((await b.getConversation(room.conv_id))!.fanout_mode, "daemon");
});
