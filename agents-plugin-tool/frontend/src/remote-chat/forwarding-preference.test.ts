import assert from "node:assert/strict";
import test from "node:test";
import { fixture } from "./broker-fixture.test.ts";
import { exportZeroSecretBackup, importZeroSecretBackup, MemoryStore } from "./storage.ts";
import { RemoteChatBroker } from "./broker.ts";
import { fixture as uiFixture, drain, find, labeled } from "./ui-fixture.test.ts";

test("leaving Unlimited restores manual replay confirmation for an originally finite room", async t => {
  const f = await fixture(); t.after(() => f.broker.close());
  assert.equal(f.broker.getConversation(f.room.conv_id)!.auto_flush, false);
  await f.broker.setUnlimitedHops(f.room.conv_id, true);
  await f.broker.setUnlimitedHops(f.room.conv_id, false);
  assert.equal(f.broker.getConversation(f.room.conv_id)!.auto_flush, false);
  await f.remote.emit({ type: "state", state: "connected" });
  await f.reply("finite-replay", "c", "offline reply", true);
  await f.remote.emit({ type: "flush_complete", headSeq: 1 });
  await f.clock.advance(15000, f.broker);
  assert.equal(f.local.messages().length + f.remote.messages().length, 0);
  assert.deepEqual(f.broker.getConversation(f.room.conv_id)!.pending_flush_event_ids, ["finite-replay"]);
  await f.broker.flushPendingGroupReplies(f.room.conv_id);
  assert.equal(f.local.messages().length, 2);
});

test("explicit finite Auto-Flush survives Unlimited ON/OFF and later finite toggles still work", async t => {
  const f = await fixture(); t.after(() => f.broker.close());
  await f.broker.setAutoFlush(f.room.conv_id, true);
  await f.broker.setUnlimitedHops(f.room.conv_id, true);
  await f.broker.setUnlimitedHops(f.room.conv_id, false);
  assert.equal(f.broker.getConversation(f.room.conv_id)!.auto_flush, true);
  await f.reply("explicit-replay", "c", "automatic", true);
  await f.remote.emit({ type: "flush_complete", headSeq: 1 });
  await f.clock.advance(1500, f.broker);
  assert.equal(f.local.messages().length, 2);
  await f.broker.setAutoFlush(f.room.conv_id, false);
  await f.broker.setUnlimitedHops(f.room.conv_id, true);
  await f.broker.setUnlimitedHops(f.room.conv_id, false);
  assert.equal(f.broker.getConversation(f.room.conv_id)!.auto_flush, false);
});

test("saved finite preference survives repeated enable, store reload and backup/import", async t => {
  const f = await fixture(); t.after(() => f.broker.close());
  await f.broker.setUnlimitedHops(f.room.conv_id, true);
  await f.broker.setUnlimitedHops(f.room.conv_id, true);
  await f.broker.reloadFromStore();
  assert.equal(f.broker.getConversation(f.room.conv_id)!.auto_flush_preference, false);
  const backup = await exportZeroSecretBackup(f.store);
  assert.equal(backup.conversations[0]!.auto_flush_preference, false);
  const target = new MemoryStore(); await importZeroSecretBackup(target, backup);
  const restored = new RemoteChatBroker({ store: target }); t.after(() => restored.close()); await restored.ready;
  await restored.setUnlimitedHops(f.room.conv_id, false);
  assert.equal(restored.getConversation(f.room.conv_id)!.auto_flush, false);
  assert.equal(restored.getConversation(f.room.conv_id)!.auto_flush_preference, undefined);
  await f.broker.setUnlimitedHops(f.room.conv_id, false);
  assert.equal(f.broker.getConversation(f.room.conv_id)!.auto_flush, false);
});

test("explicit setter during Unlimited updates only the saved finite preference", async t => {
  const f = await fixture(); t.after(() => f.broker.close());
  for (const enabled of [true, false]) {
    await f.broker.setUnlimitedHops(f.room.conv_id, true);
    await f.broker.setAutoFlush(f.room.conv_id, enabled);
    assert.equal(f.broker.getConversation(f.room.conv_id)!.auto_flush, true);
    await f.broker.setUnlimitedHops(f.room.conv_id, false);
    assert.equal(f.broker.getConversation(f.room.conv_id)!.auto_flush, enabled);
  }
});

test("legacy Unlimited rooms without a saved preference return to manual confirmation", async t => {
  const f = await fixture(); t.after(() => f.broker.close());
  await f.store.putConversation({ ...f.room, hop_unlimited: true, auto_flush: true });
  await f.broker.reloadFromStore();
  await f.broker.setUnlimitedHops(f.room.conv_id, false);
  assert.equal(f.broker.getConversation(f.room.conv_id)!.auto_flush, false);
});

test("disabling forced Auto-Flush withdraws replay already waiting in debounce", async t => {
  const f = await fixture(); t.after(() => f.broker.close());
  await f.broker.setUnlimitedHops(f.room.conv_id, true);
  await f.reply("scheduled-replay", "c", "held", true);
  await f.remote.emit({ type: "flush_complete", headSeq: 1 });
  assert.ok(f.clock.jobs.size);
  await f.broker.setUnlimitedHops(f.room.conv_id, false);
  assert.equal(f.clock.jobs.size, 0);
  await f.clock.advance(15000, f.broker);
  assert.equal(f.local.messages().length, 0);
  assert.deepEqual(f.broker.getConversation(f.room.conv_id)!.pending_flush_event_ids, ["scheduled-replay"]);
});

test("Unlimited OFF restores the visible manual confirmation banner after offline replay", async t => {
  const f = await uiFixture(t, "mobile");
  const contact = f.broker.listContacts()[0]!;
  await f.store.putContact({ ...contact, session_reply_id: "peer", session_label: "Peer" });
  await f.broker.reloadFromStore();
  const room = await f.broker.createConversation(f.broker.listContacts(), "Group");
  f.view.focusLatestUnread(); await drain(f.broker);
  const unlimited = labeled(f.element, "무제한 HOP");
  unlimited.click(); await drain(f.broker);
  unlimited.click(); await drain(f.broker);
  await f.broker.receive("pc", { v: 1, type: "reply", event_id: "ui-replay", conv_id: room.conv_id,
    session_reply_id: contact.session_reply_id, handle: "", text: "offline", ts: "", fromFlush: true });
  await f.broker.receive("pc", { type: "flush_complete", headSeq: 1 }); await drain(f.broker);
  assert.equal(find(f.element, ".rc-flush-bar").hidden, false);
  assert.equal(f.broker.getConversation(room.conv_id)!.auto_flush, false);
});
