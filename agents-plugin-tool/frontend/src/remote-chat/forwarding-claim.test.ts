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
