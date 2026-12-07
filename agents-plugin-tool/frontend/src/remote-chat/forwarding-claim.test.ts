import assert from "node:assert/strict";
import test from "node:test";
import { RemoteChatBroker } from "./broker.ts";
import { FakeClock, MockAdapter, entry } from "./broker-fixture.test.ts";
import { IndexedDBStore } from "./storage.ts";
import { indexedDBFixture } from "./account-idb-fixture.test.ts";
import { claimForwardWave } from "./forwarding-claim.ts";

for (const locks of [false, true]) test("concurrent restored brokers claim one wave, locks=" + locks, async t => {
  const descriptor = Object.getOwnPropertyDescriptor(navigator, "locks");
  Object.defineProperty(navigator, "locks", { configurable: true, value: locks ? {
    request() { throw new Error("Atomic storage must not depend on Web Locks"); },
  } : undefined });
  t.after(() => { if (descriptor) Object.defineProperty(navigator, "locks", descriptor); else Reflect.deleteProperty(navigator, "locks"); });
  const factory = indexedDBFixture().factory;
  const stores = [new IndexedDBStore("shared", factory), new IndexedDBStore("shared", factory)];
  const clock = new FakeClock();
  const setup = new RemoteChatBroker({ store: stores[0]!, clock });
  const adapter = new MockAdapter("pc", false);
  await stores[0]!.putHost({ host_id: "pc", host_name: "PC", relay_url: "", last_seq: 0, is_local: false, status: "paired", updated_at: "" });
  await setup.addAdapter(adapter);
  const entries = [entry("a", { binding_mode: "remote_bound" }), entry("b", { binding_mode: "remote_bound" })];
  await adapter.emit({ v: 1, type: "directory_snapshot", entries, ts: "" });
  const room = await setup.createConversation(entries.map(e => ({ host_id: "pc", session_reply_id: e.session_reply_id })), "Shared");
  await setup.setUnlimitedHops(room.conv_id, true);
  await adapter.emit({ v: 1, type: "reply", event_id: "source", conv_id: room.conv_id, session_reply_id: "a", handle: "", text: "reply", ts: "" });
  setup.close();
  const clocks = [new FakeClock(), new FakeClock()];
  const brokers = stores.map((store, i) => new RemoteChatBroker({ store, clock: clocks[i]! }));
  const adapters = brokers.map(() => new MockAdapter("pc", false));
  t.after(() => { brokers.forEach(b => b.close()); stores.forEach(s => s.close()); });
  await Promise.all(brokers.map((broker, i) => broker.addAdapter(adapters[i]!)));
  await Promise.all(brokers.map((broker, i) => clocks[i]!.advance(1500, broker)));
  assert.equal(adapters.flatMap(a => a.messages()).length, 1);
  assert.equal((await stores[0]!.getConversation(room.conv_id))!.hop_count, 1);
  assert.equal((await stores[0]!.listMessages()).filter(m => m.role === "forward").length, 1);

  // Different source IDs racing on one room must each add one hop.
  const current = (await stores[0]!.getConversation(room.conv_id))!;
  current.forward_pending_event_ids = ["next-a", "next-b"];
  await stores[0]!.putConversation(current);
  const source = (await stores[0]!.getMessage("source"))!;
  await Promise.all(stores.map((store, i) => claimForwardWave(store, room.conv_id,
    [{ ...source, event_id: i ? "next-b" : "next-a" }], "", () => "wave-" + i, () => true, () => "peer")));
  assert.equal((await stores[0]!.getConversation(room.conv_id))!.hop_count, 3);
  assert.deepEqual((await stores[0]!.getConversation(room.conv_id))!.forward_pending_event_ids, []);
});

async function twoTabs(t: test.TestContext, budget = 4) {
  const factory = indexedDBFixture().factory;
  const stores = [new IndexedDBStore("tabs", factory), new IndexedDBStore("tabs", factory)];
  await stores[0]!.putHost({ host_id: "pc", host_name: "PC", relay_url: "", last_seq: 0, is_local: false, status: "paired", updated_at: "" });
  const entries = [entry("a", { binding_mode: "remote_bound" }), entry("b", { binding_mode: "remote_bound" })];
  await stores[0]!.putConversation({ conv_id: "room", conv_kind: "group", room_title: "Shared",
    members: entries.map(e => ({ host_id: "pc", session_reply_id: e.session_reply_id })),
    hop_count: 0, hop_budget: budget, hop_paused: false, muted: false, auto_flush: false,
    pending_flush_event_ids: [], created_at: "", updated_at: "" });
  const clocks = [new FakeClock(), new FakeClock()];
  const brokers = stores.map((store, i) => new RemoteChatBroker({ store, clock: clocks[i]! }));
  const adapters = brokers.map(() => new MockAdapter("pc", false));
  t.after(() => { brokers.forEach(b => b.close()); stores.forEach(s => s.close()); });
  for (let i = 0; i < 2; i++) {
    await brokers[i]!.addAdapter(adapters[i]!);
    await adapters[i]!.emit({ v: 1, type: "directory_snapshot", entries, ts: "" });
  }
  return { stores, brokers, clocks, adapters,
    reply: (i: number) => brokers[i]!.receive("pc", { v: 1, type: "reply", event_id: "source-" + i,
      conv_id: "room", session_reply_id: "a", handle: "", text: "reply-" + i, ts: "" }),
    flush: (i: number) => clocks[i]!.advance(1500, brokers[i]!),
    ack: async () => {
      for (const row of await stores[0]!.listForwardDeliveries()) {
        await brokers[0]!.receive("pc", { v: 1, type: "receipt", event_id: "ack-" + row.id,
          orig_event_id: row.envelope.event_id, conv_id: "room", session_reply_id: row.member.session_reply_id,
          status: "delivered_to_mailbox", reason: "", ts: "" });
      }
    },
  };
}

for (const interleaved of [false, true]) test("real tab ingestion preserves pending sources and hops, interleaved=" + interleaved, async t => {
  const f = await twoTabs(t);
  await f.reply(0);
  if (interleaved) { await f.flush(0); await f.ack(); }
  await f.reply(1);
  if (!interleaved) {
    assert.deepEqual((await f.stores[0]!.getConversation("room"))!.forward_pending_event_ids, ["source-0", "source-1"]);
    await f.flush(0); await f.ack();
  }
  await f.flush(1);
  const room = (await f.stores[0]!.getConversation("room"))!;
  assert.equal(room.hop_count, 2);
  assert.deepEqual(room.forward_pending_event_ids, []);
  const waves = (await f.stores[0]!.listMessages()).filter(m => m.role === "forward");
  assert.deepEqual(waves.flatMap(m => m.forwarded_event_ids).sort(), ["source-0", "source-1"]);
  assert.equal(f.adapters.flatMap(a => a.messages()).length, 2);
});

for (const unlimited of [false, true]) test("cross-tab exhausted wave resumes via " + (unlimited ? "unlimited" : "Continue"), async t => {
  const f = await twoTabs(t, 1);
  await f.reply(0); await f.reply(1);
  await f.flush(0); await f.ack();
  await f.flush(1);
  assert.equal(f.brokers[1]!.getConversation("room")!.hop_paused, true);
  assert.deepEqual((await f.stores[0]!.getConversation("room"))!.forward_pending_event_ids, ["source-1"]);
  if (unlimited) { await f.brokers[1]!.setUnlimitedHops("room", true); await f.flush(1); }
  else await f.brokers[1]!.continueHops("room", 1);
  const room = (await f.stores[0]!.getConversation("room"))!;
  assert.equal(room.hop_count, 2);
  assert.deepEqual(room.forward_pending_event_ids, []);
  assert.equal(f.adapters.flatMap(a => a.messages()).length, 2);
});
