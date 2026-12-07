import assert from "node:assert/strict";
import test from "node:test";
import { indexedDBFixture } from "./account-idb-fixture.test.ts";
import { RemoteChatBroker } from "./broker.ts";
import type { BrokerChange } from "./broker.ts";
import { FakeClock, MockAdapter, entry } from "./broker-fixture.test.ts";
import { IndexedDBStore, MemoryStore } from "./storage.ts";
import type { RemoteChatStore } from "./storage.ts";
import type { ConversationRecord } from "./types.ts";

const ts = "2026-01-01T00:00:00.000Z";

async function twoTabs(t: test.TestContext, idb: boolean, pending = false) {
  const factory = indexedDBFixture().factory;
  const shared = new MemoryStore();
  const stores: RemoteChatStore[] = idb
    ? [new IndexedDBStore("room-writes", factory), new IndexedDBStore("room-writes", factory)]
    : [shared, shared];
  const members = ["a", "b"].map(session_reply_id => ({ host_id: "host_one", session_reply_id }));
  await stores[0]!.putHost({ host_id: "host_one", host_name: "PC", relay_url: "https://relay.example",
    account_id: "account", slot_id: "device", last_seq: 0, is_local: false, status: "paired", updated_at: ts });
  const initial: ConversationRecord = { conv_id: "room", conv_kind: "group", room_title: "Shared", members,
    fanout_mode: "pwa", manifest_rev: 3, updated_by_device: "prior-device",
    hop_count: 2, hop_budget: 12, hop_paused: false, muted: false, auto_flush: false,
    pending_flush_event_ids: pending ? ["source"] : [], forward_pending_event_ids: pending ? ["source"] : [],
    created_at: ts, updated_at: ts };
  await stores[0]!.putConversation(initial);
  if (pending) await stores[0]!.putMessage({ event_id: "source", conv_id: "room", role: "agent",
    host_id: "host_one", session_reply_id: "a", text: "reply", ts, updated_at: ts, receipts: [] });
  const clocks = [new FakeClock(), new FakeClock()];
  const brokers = stores.map((store, i) => {
    let ids = 0;
    return new RemoteChatBroker({ store, clock: clocks[i]!, newId: () => "tab-" + i + "-" + ++ids });
  });
  const adapters = brokers.map(() => new MockAdapter("host_one", false));
  const changes: BrokerChange[][] = [[], []];
  t.after(() => { brokers.forEach(b => b.close()); stores.forEach(s => s.close()); });
  for (let i = 0; i < 2; i++) {
    await brokers[i]!.addAdapter(adapters[i]!);
    await adapters[i]!.emit({ v: 1, type: "directory_snapshot", daemon_room_fanout: true,
      entries: ["a", "b", "c"].map(id => entry(id, { binding_mode: "remote_bound" })), ts });
    brokers[i]!.subscribe(change => changes[i]!.push(change));
  }
  return { stores, brokers, adapters, clocks, changes, initial,
    notice: () => brokers[1]!.receive("host_one", { v: 1, type: "system_notice", event_id: "notice",
      conv_id: "room", session_reply_id: "a", text: "notice", ts }),
    async assertConverged() {
      const current = (await stores[0]!.getConversation("room"))!;
      assert.deepEqual(brokers[1]!.getConversation("room"), current);
      const published = changes[1]!.filter(c => c.type === "conversation").at(-1);
      assert.equal(published?.type, "conversation");
      if (published?.type === "conversation") assert.deepEqual(published.conversation, current);
      return current;
    },
    async drain() {
      await brokers[1]!.retryForwarding();
      await clocks[1]!.advance(30000, brokers[1]!);
    },
  };
}

for (const idb of [false, true]) {
  const name = idb ? "IndexedDB" : "Memory";
  for (const write of ["auto-flush", "notice", "both"]) {
    test(name + " stale " + write + " preserves daemon authority and publishes the committed room", async t => {
      const f = await twoTabs(t, idb, true);
      const authored = await f.brokers[0]!.setRoomFanoutMode("room", "daemon");
      assert.equal(authored.manifest_rev, 4);
      assert.equal(f.brokers[1]!.getConversation("room")!.fanout_mode, "pwa");
      assert.equal(f.brokers[1]!.getConversation("room")!.manifest_rev, 3);
      if (write !== "notice") await f.brokers[1]!.setAutoFlush("room", true);
      if (write !== "auto-flush") await f.notice();
      const current = await f.assertConverged();
      assert.equal(current.fanout_mode, "daemon");
      assert.equal(current.manifest_rev, authored.manifest_rev);
      assert.equal(current.updated_by_device, authored.updated_by_device);
      assert.equal(current.auto_flush, false, "daemon guard must use persisted mode");
      assert.equal(current.hop_count, 2);
      assert.deepEqual(current.forward_pending_event_ids, []);
      assert.deepEqual(current.pending_flush_event_ids, []);
      await f.drain();
      assert.deepEqual(await f.stores[0]!.listForwardDeliveries(), []);
      assert.equal((await f.stores[0]!.listMessages()).filter(m => m.role === "forward").length, 0);
      assert.equal(f.adapters.flatMap(a => a.messages()).length, 0);
      assert.equal(f.adapters[1]!.sent.length, 0, "ordinary stale writes must not author a fallback");
      if (write !== "auto-flush") assert.equal((await f.stores[0]!.getMessage("notice"))!.role, "system");
    });

    test(name + " stale " + write + " cannot resurrect claimed IDs or reduce HOP", async t => {
      const f = await twoTabs(t, idb, true);
      await f.clocks[0]!.advance(1500, f.brokers[0]!);
      assert.equal((await f.stores[0]!.getConversation("room"))!.hop_count, 3);
      assert.equal(f.adapters[0]!.messages().length, 1);
      // Complete the first delivery so any later delivery would prove a new claim.
      for (const row of await f.stores[0]!.listForwardDeliveries()) {
        await f.brokers[0]!.receive("host_one", { v: 1, type: "receipt", event_id: "ack-" + row.id,
          orig_event_id: row.envelope.event_id, conv_id: "room", session_reply_id: row.member.session_reply_id,
          status: "delivered_to_mailbox", reason: "", ts });
      }
      assert.equal(f.brokers[1]!.getConversation("room")!.hop_count, 2);
      assert.deepEqual(f.brokers[1]!.getConversation("room")!.forward_pending_event_ids, ["source"]);
      if (write !== "notice") await f.brokers[1]!.setAutoFlush("room", true);
      if (write !== "auto-flush") await f.notice();
      const current = await f.assertConverged();
      assert.equal(current.hop_count, 3);
      assert.deepEqual(current.forward_pending_event_ids, []);
      assert.deepEqual(current.pending_flush_event_ids, []);
      await f.drain();
      assert.equal((await f.stores[0]!.getConversation("room"))!.hop_count, 3);
      const waves = (await f.stores[0]!.listMessages()).filter(m => m.role === "forward");
      assert.equal(waves.length, 1);
      assert.deepEqual(waves[0]!.forwarded_event_ids, ["source"]);
      assert.deepEqual(await f.stores[0]!.listForwardDeliveries(), []);
      assert.equal(f.adapters[1]!.messages().length, 0);
    });
  }

  test(name + " atomic push mute preserves current room edits", async t => {
    const f = await twoTabs(t, idb);
    await f.brokers[0]!.renameConversation("room", "Fresh title");
    await f.brokers[1]!.setPushMuted("room", true);
    let current = await f.assertConverged();
    assert.equal(current.push_muted, true);
    assert.equal(current.room_title, "Fresh title");
    await f.brokers[0]!.renameConversation("room", "Another title");
    await f.brokers[1]!.setPushMuted("room", false);
    current = await f.assertConverged();
    assert.equal(Object.hasOwn(current, "push_muted"), false);
    assert.equal(current.room_title, "Another title");
  });

  test(name + " stale manifest author merges current members and increments the persisted revision", async t => {
    const f = await twoTabs(t, idb);
    const authored = await f.brokers[0]!.setRoomFanoutMode("room", "daemon");
    await f.brokers[0]!.addMembersToConversation("room", [{ host_id: "host_one", session_reply_id: "c" }]);
    const before = (await f.stores[0]!.getConversation("room"))!;
    assert.equal(f.brokers[1]!.getConversation("room")!.manifest_rev, 3);
    const renamed = await f.brokers[1]!.renameConversation("room", "From stale tab");
    assert.equal(renamed.manifest_rev, before.manifest_rev! + 1);
    assert.ok(renamed.manifest_rev! > authored.manifest_rev!);
    assert.deepEqual(renamed.members, before.members);
    assert.equal(renamed.fanout_mode, "daemon");
    assert.equal(renamed.hop_count, before.hop_count);
    await f.assertConverged();
    const sent = f.adapters[1]!.sent.at(-1);
    assert.equal(sent?.type, "room_manifest_upsert");
    if (sent?.type === "room_manifest_upsert") assert.equal(sent.manifest.manifest_rev, renamed.manifest_rev);
    const revisions = await Promise.all([
      f.brokers[0]!.renameConversation("room", "A"),
      f.brokers[1]!.renameConversation("room", "B"),
    ]);
    assert.deepEqual(revisions.map(r => r.manifest_rev).sort(), [renamed.manifest_rev! + 1, renamed.manifest_rev! + 2]);
  });

  for (const write of ["mute", "stop", "unlimited", "continue", "human", "skip"]) {
    test(name + " stale " + write + " changes only intended persisted room fields", async t => {
      const f = await twoTabs(t, idb);
      const authored = await f.brokers[0]!.setRoomFanoutMode("room", "daemon");
      if (write === "mute") await f.brokers[1]!.setMuted("room", true);
      if (write === "stop") await f.brokers[1]!.setForwardingStopped("room", true);
      if (write === "unlimited") await f.brokers[1]!.setUnlimitedHops("room", true);
      if (write === "continue") await f.brokers[1]!.continueHops("room");
      if (write === "human") await f.brokers[1]!.sendHumanMessage("room", "hello");
      if (write === "skip") await f.brokers[1]!.skipPendingGroupReplies("room");
      const current = await f.assertConverged();
      assert.equal(current.fanout_mode, "daemon");
      assert.equal(current.manifest_rev, authored.manifest_rev! + (write === "stop" || write === "unlimited" ? 1 : 0));
      assert.equal(current.updated_by_device, authored.updated_by_device);
      assert.equal(current.hop_count, write === "continue" || write === "human" ? 0 : 2);
      assert.equal(current.hop_budget, write === "unlimited" ? 0 : 12);
      assert.deepEqual(current.forward_pending_event_ids, []);
      assert.deepEqual(current.pending_flush_event_ids, []);
      if (write === "mute") assert.equal(current.muted, true);
      if (write === "stop") assert.equal(current.forwarding_stopped, true);
      if (write === "unlimited") assert.equal(current.hop_unlimited, true);
      if (write === "continue") assert.equal(f.adapters[1]!.sent.at(-1)?.type, "room_control");
    });
  }
}
