import assert from "node:assert/strict";
import test from "node:test";
import { indexedDBFixture } from "./account-idb-fixture.test.ts";
import { IndexedDBStore, MemoryStore, exportZeroSecretBackup, importZeroSecretBackup } from "./storage.ts";
import type { ConversationRecord } from "./types.ts";

const room: ConversationRecord = { conv_id: "room", conv_kind: "group", room_title: "Current",
  members: [{ host_id: "host_one", session_reply_id: "a" }], fanout_mode: "daemon", manifest_rev: 8,
  updated_by_device: "device-z", hop_count: 3, hop_budget: 12, hop_paused: true, muted: false, auto_flush: false,
  pending_flush_event_ids: [], forward_pending_event_ids: [], created_at: "", updated_at: "" };

for (const idb of [false, true]) {
  const name = idb ? "IndexedDB" : "Memory";
  test(name + " conversation mutations serialize, isolate returned records and reject without writing", async t => {
    const f = indexedDBFixture();
    const store = idb ? new IndexedDBStore("atomic-edit", f.factory) : new MemoryStore();
    t.after(() => store.close());
    const created = await store.updateConversation("room", current => { assert.equal(current, undefined); return room; });
    created!.members[0]!.muted = true;
    assert.deepEqual(await store.getConversation("room"), room);
    const updates = await Promise.all([1, 2].map(() => store.updateConversation("room", current => ({
      ...current!, hop_count: current!.hop_count + 1,
    }))));
    assert.deepEqual(updates.map(r => r!.hop_count), [4, 5]);
    const before = (await store.getConversation("room"))!;
    assert.equal(before.hop_count, 5);
    assert.equal(before.manifest_rev, 8);
    await assert.rejects(store.updateConversation("room", current => {
      current!.fanout_mode = "pwa";
      throw new Error("guard refused");
    }), /guard refused/);
    assert.deepEqual(await store.getConversation("room"), before);
    const unchanged = await store.updateConversation("room", current => {
      current!.manifest_rev = 0;
      return undefined;
    });
    assert.deepEqual(unchanged, before);
    assert.deepEqual(await store.getConversation("room"), before);
    if (idb) {
      f.failNextPut("conversations");
      await assert.rejects(store.updateConversation("room", current => ({ ...current!, muted: true })), /Injected/);
      assert.deepEqual(await store.getConversation("room"), before);
    }
  });

  test(name + " imported room creation cannot overwrite a concurrently created live room", async t => {
    const source = new MemoryStore();
    await source.putConversation({ ...room, fanout_mode: "pwa", manifest_rev: 1 });
    const backup = await exportZeroSecretBackup(source);
    const f = indexedDBFixture();
    const target = idb ? new IndexedDBStore("import-race", f.factory) : new MemoryStore();
    t.after(() => target.close());
    // Gate exactly at import's room transaction, after all its earlier reads.
    const update = target.updateConversation.bind(target);
    target.updateConversation = async (id, mutate) => {
      await update(id, current => current ?? room);
      return update(id, mutate);
    };
    await importZeroSecretBackup(target, backup);
    assert.deepEqual(await target.getConversation("room"), room);
  });

  test(name + " incoming manifests preserve concurrently committed local hop accounting and preferences", async t => {
    const f = indexedDBFixture();
    const store = idb ? new IndexedDBStore("manifest-merge", f.factory) : new MemoryStore();
    t.after(() => store.close());
    await store.putConversation(room);
    const staleManifest = { ...room, manifest_rev: 9, room_title: "Authored", hop_count: 0, muted: false, auto_flush: false };
    await store.updateConversation("room", current => ({ ...current!, hop_count: 5, muted: true, auto_flush: true }));
    await store.commitEvent("manifest", { room_manifest: true, conversation: staleManifest });
    const result = (await store.getConversation("room"))!;
    assert.equal(result.manifest_rev, 9);
    assert.equal(result.room_title, "Authored");
    assert.equal(result.hop_count, 5);
    assert.equal(result.muted, true);
    assert.equal(result.auto_flush, true);
  });
}
