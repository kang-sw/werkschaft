import assert from "node:assert/strict";
import test from "node:test";
import { fixture, entry, MockAdapter, FakeClock } from "./broker-fixture.test.ts";
import { RemoteChatBroker } from "./broker.ts";
import { IndexedDBStore } from "./storage.ts";
import { indexedDBFixture } from "./account-idb-fixture.test.ts";
import { forwardDeliveryId } from "./forwarding.ts";
import type { RemoteChatStore } from "./storage.ts";

async function ackAll(broker: RemoteChatBroker, store: RemoteChatStore) {
  for (const job of await store.listForwardDeliveries()) {
    await broker.receive(job.member.host_id, { v: 1, type: "receipt", event_id: crypto.randomUUID(), conv_id: job.conv_id,
      orig_event_id: job.envelope.event_id, session_reply_id: job.member.session_reply_id,
      status: "delivered_to_mailbox", reason: "", ts: "" });
  }
}

test("unlimited HOP survives six waves and human messages, automatically enabling replay flush", async t => {
  const f = await fixture(); t.after(() => f.broker.close());
  await f.broker.setUnlimitedHops(f.room.conv_id, true);
  await f.broker.setAutoFlush(f.room.conv_id, false);
  for (let i = 0; i < 6; i++) {
    await f.reply("unlimited-" + i, "a"); await f.clock.advance(1500, f.broker); await ackAll(f.broker, f.store);
  }
  let room = f.broker.getConversation(f.room.conv_id)!;
  assert.equal(room.hop_count, 6); assert.equal(room.hop_paused, false); assert.equal(room.auto_flush, true);
  await f.broker.sendHumanMessage(room.conv_id, "new direction");
  room = f.broker.getConversation(room.conv_id)!;
  assert.equal(room.hop_unlimited, true); assert.equal(room.hop_count, 0); assert.equal(room.auto_flush, true);
  await f.broker.setUnlimitedHops(room.conv_id, false);
  assert.equal(f.broker.getConversation(room.conv_id)!.hop_unlimited, false);
});

test("retries retain stable recipient IDs and stop retrying acknowledged recipients", async t => {
  const f = await fixture(); t.after(() => f.broker.close());
  f.remote.fail = true;
  const send = f.local.send.bind(f.local);
  f.local.send = async envelope => {
    if (envelope.type === "message") assert.equal((await f.store.listForwardDeliveries()).length, 2, "persist the entire wave before first send");
    await send(envelope);
  };
  await f.reply("source", "a"); await f.clock.advance(1500, f.broker);
  const jobs = await f.store.listForwardDeliveries(); assert.equal(jobs.length, 2);
  const remoteJob = jobs.find(job => job.member.host_id === "remote")!;
  const localJob = jobs.find(job => job.member.host_id === "local")!;
  await f.broker.receive("local", { v: 1, type: "receipt", event_id: "local-ack", conv_id: f.room.conv_id,
    orig_event_id: localJob.envelope.event_id, session_reply_id: "b", status: "consumed_by_cli", reason: "", ts: "" });
  f.local.send = send;
  await f.clock.advance(5000, f.broker);
  assert.equal(f.local.messages().length, 1); assert.equal(f.remote.messages().length, 0);
  f.remote.fail = false; await f.remote.emit({ type: "state", state: "connected" });
  await f.broker.retryForwarding();
  assert.equal(f.remote.messages().length, 2, "unacknowledged socket writes are retried");
  assert.deepEqual(new Set(f.remote.messages().map(m => JSON.stringify([m.event_id, m.session_reply_id]))),
    new Set([JSON.stringify([remoteJob.envelope.event_id, "c"])]));
  assert.equal(remoteJob.id, forwardDeliveryId(remoteJob.envelope.event_id, remoteJob.member));
  await ackAll(f.broker, f.store); await f.clock.advance(30000, f.broker);
  assert.equal(f.remote.messages().length, 2); assert.equal(f.clock.jobs.size, 0);
});

test("Stop cancels debounce and queued retries, persists across reload, Resume releases buffered replies", async t => {
  const f = await fixture(); t.after(() => f.broker.close());
  await f.broker.setUnlimitedHops(f.room.conv_id, true);
  await f.reply("before-stop", "a");
  await f.broker.setForwardingStopped(f.room.conv_id, true);
  assert.equal(f.clock.jobs.size, 0);
  await f.clock.advance(30000, f.broker);
  assert.equal(f.local.messages().length + f.remote.messages().length, 0);
  await f.broker.sendHumanMessage(f.room.conv_id, "human remains available");
  assert.equal(f.broker.getConversation(f.room.conv_id)!.forwarding_stopped, true);
  await f.broker.reloadFromStore();
  assert.equal(f.broker.getConversation(f.room.conv_id)!.forwarding_stopped, true);
  await f.broker.setForwardingStopped(f.room.conv_id, false);
  await f.clock.advance(1500, f.broker);
  assert.equal(f.remote.messages().filter(m => m.sender !== "Human").length, 1);
  assert.ok((await f.store.listForwardDeliveries()).length);
  await f.broker.setForwardingStopped(f.room.conv_id, true);
  assert.deepEqual(await f.store.listForwardDeliveries(), []);
  assert.equal(f.clock.jobs.size, 0);
  const before = f.remote.messages().length;
  await f.clock.advance(30000, f.broker); assert.equal(f.remote.messages().length, before);
});

test("Stop immediately fences remaining recipients of an in-flight fanout", async t => {
  const f = await fixture(); t.after(() => f.broker.close());
  let entered!: () => void, release!: () => void;
  const started = new Promise<void>(resolve => { entered = resolve; });
  const held = new Promise<void>(resolve => { release = resolve; });
  const send = f.local.send.bind(f.local);
  f.local.send = async envelope => { entered(); await held; await send(envelope); };
  await f.reply("held-wave", "a");
  const advancing = f.clock.advance(1500, f.broker); await started;
  const stopping = f.broker.setForwardingStopped(f.room.conv_id, true);
  release(); await advancing; await stopping;
  assert.equal(f.local.messages().length, 1); assert.equal(f.remote.messages().length, 0);
  assert.equal((await f.store.listForwardDeliveries()).length, 0); assert.equal(f.clock.jobs.size, 0);
});

test("muting or losing member eligibility cancels only its pending deliveries", async t => {
  const f = await fixture(); t.after(() => f.broker.close()); f.remote.fail = true;
  await f.reply("eligibility", "a"); await f.clock.advance(1500, f.broker);
  await f.remote.emit({ v: 1, type: "directory_delta", upsert: [entry("c", { binding_mode: "remote_bound", delivery_mode: "ineligible" })], remove: [], ts: "" });
  assert.ok((await f.store.listForwardDeliveries()).every(job => job.member.host_id !== "remote"));
  await f.broker.setMuted(f.room.conv_id, true);
  assert.deepEqual(await f.store.listForwardDeliveries(), []); assert.equal(f.clock.jobs.size, 0);
  f.remote.fail = false; await f.remote.emit({ type: "state", state: "connected" });
  assert.equal(f.remote.messages().length, 0);
});

test("unlimited replay auto-flush is scoped; normal rooms keep their confirmation buffer", async t => {
  const f = await fixture(); t.after(() => f.broker.close());
  const normal = await f.broker.createConversation(f.room.members, "Normal");
  await f.broker.setUnlimitedHops(f.room.conv_id, true);
  await f.remote.emit({ type: "state", state: "connected" });
  await f.reply("unlimited-replay", "c", "old reply", true);
  await f.remote.emit({ v: 1, type: "reply", event_id: "normal-replay", conv_id: normal.conv_id, session_reply_id: "c", handle: "", text: "normal", ts: "", fromFlush: true });
  await f.clock.advance(2000, f.broker); assert.equal(f.local.messages().length, 0);
  await f.remote.emit({ type: "flush_complete", headSeq: 2 }); await f.clock.advance(1500, f.broker);
  assert.ok(f.local.messages().length > 0);
  assert.ok(f.local.messages().every(m => m.conv_id === f.room.conv_id));
  assert.deepEqual(f.broker.getConversation(normal.conv_id)!.pending_flush_event_ids, ["normal-replay"]);
  assert.equal(f.broker.getConversation(normal.conv_id)!.auto_flush, false);
});

test("IndexedDB reload restores debounce work and failed recipient jobs with identical envelope IDs", async t => {
  const factory = indexedDBFixture().factory, clock = new FakeClock();
  let store = new IndexedDBStore("retry", factory);
  await store.putHost({ host_id: "pc", host_name: "PC", relay_url: "", last_seq: 0, is_local: false, status: "paired", updated_at: "" });
  let broker = new RemoteChatBroker({ store, clock }), adapter = new MockAdapter("pc", false);
  t.after(() => { broker.close(); store.close(); });
  await broker.addAdapter(adapter);
  const entries = [entry("a", { binding_mode: "remote_bound" }), entry("b", { binding_mode: "remote_bound" })];
  await adapter.emit({ v: 1, type: "directory_snapshot", entries, ts: "" });
  const room = await broker.createConversation(entries.map(e => ({ host_id: "pc", session_reply_id: e.session_reply_id })), "Durable");
  await broker.setUnlimitedHops(room.conv_id, true);
  await adapter.emit({ v: 1, type: "reply", event_id: "durable-source", conv_id: room.conv_id, session_reply_id: "a", handle: "", text: "buffered before reload", ts: "" });
  broker.close(); store.close();
  store = new IndexedDBStore("retry", factory); broker = new RemoteChatBroker({ store, clock }); adapter = new MockAdapter("pc", false); adapter.fail = true;
  await broker.addAdapter(adapter); await clock.advance(1500, broker);
  const job = (await store.listForwardDeliveries())[0]!; assert.ok(job); assert.equal(job.state, "pending");
  assert.equal(broker.getConversation(room.conv_id)!.hop_count, 1); assert.equal(broker.getConversation(room.conv_id)!.hop_unlimited, true);
  broker.close(); store.close();
  store = new IndexedDBStore("retry", factory); broker = new RemoteChatBroker({ store, clock }); adapter = new MockAdapter("pc", false);
  await broker.addAdapter(adapter);
  assert.equal(adapter.messages().length, 1); assert.deepEqual(adapter.messages()[0], job.envelope);
  await ackAll(broker, store); await clock.advance(10000, broker);
  assert.equal(adapter.messages().length, 1); assert.deepEqual(await store.listForwardDeliveries(), []);
});

test("restored local recipient waits for its fresh snapshot instead of dropping the durable job", async t => {
  const f = await fixture(); await f.reply("before-restart", "a"); await f.clock.advance(1500, f.broker);
  const jobs = await f.store.listForwardDeliveries(); f.broker.close();
  const restored = new RemoteChatBroker({ store: f.store, clock: f.clock }); t.after(() => restored.close());
  await restored.addAdapter(f.local); assert.equal((await f.store.listForwardDeliveries()).length, jobs.length);
  const before = f.local.messages().length;
  await f.local.emit({ v: 1, type: "directory_snapshot", entries: [entry("a"), entry("b")], ts: "" });
  assert.equal(f.local.messages().length, before + 1);
});

test("restored debounce forwards to ready peers while unknown local recipients await a snapshot", async t => {
  const f = await fixture(); await f.reply("buffered-restart", "a"); f.broker.close();
  const restored = new RemoteChatBroker({ store: f.store, clock: f.clock }); t.after(() => restored.close());
  await restored.addAdapter(f.remote); await restored.addAdapter(f.local);
  await f.clock.advance(1500, restored);
  assert.equal(f.remote.messages().length, 1);
  assert.equal(f.local.messages().length, 0);
  assert.ok((await f.store.listForwardDeliveries()).some(job => job.member.session_reply_id === "b"));
  await f.local.emit({ v: 1, type: "directory_snapshot", entries: [entry("a"), entry("b")], ts: "" });
  assert.equal(f.local.messages().length, 1);
});
