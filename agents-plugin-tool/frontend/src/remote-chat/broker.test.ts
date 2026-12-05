import assert from "node:assert/strict";
import test from "node:test";
import type { AdapterEvent, HostAdapter } from "./adapters.ts";
import { RemoteChatBroker, sanitizeAttribution } from "./broker.ts";
import type { BrokerChange, BrokerClock } from "./broker.ts";
import { generateVapidKeyPair } from "./crypto.ts";
import { MemoryStore } from "./storage.ts";
import type {
  BindingMode, DeviceEnvelope, HostRecord, MemberRef, MessageEnvelope, SessionDirectoryEntry,
} from "./types.ts";

class FakeClock implements BrokerClock {
  time = Date.parse("2026-01-01T00:00:00Z");
  next = 0;
  jobs = new Map<number, { due: number; fn: () => void }>();
  now(): number { return this.time; }
  setTimeout(fn: () => void, ms: number): number {
    const id = ++this.next;
    this.jobs.set(id, { due: this.time + ms, fn });
    return id;
  }
  clearTimeout(id: unknown): void { this.jobs.delete(id as number); }
  async advance(ms: number, broker: RemoteChatBroker): Promise<void> {
    const target = this.time + ms;
    for (;;) {
      const job = [...this.jobs].sort((a, b) => a[1].due - b[1].due || a[0] - b[0])[0];
      if (!job || job[1].due > target) break;
      this.time = job[1].due;
      this.jobs.delete(job[0]);
      job[1].fn();
      await broker.idle();
    }
    this.time = target;
    await broker.idle();
  }
}

function entry(id: string, overrides: Partial<SessionDirectoryEntry> = {}): SessionDirectoryEntry {
  return { session_reply_id: id, session_label: id.toUpperCase(), dir_name: `dir-${id}`, branch_name: `branch-${id}`,
    harness: "codex", hosted: true, binding_mode: "local_only", delivery_mode: "auto-wake", turn_state: "idle",
    status: "active", updated_at: "2026-01-01T00:00:00Z", ...overrides };
}

class MockAdapter implements HostAdapter {
  readonly hostId: string;
  readonly isLocal: boolean;
  owned = new Set<string>();
  sent: DeviceEnvelope[] = [];
  bindings: { id: string; mode: BindingMode }[] = [];
  directory = new Map<string, SessionDirectoryEntry>();
  observers = new Set<(event: AdapterEvent) => Promise<void> | void>();
  fail = false;
  connected = false;
  constructor(hostId: string, local: boolean) { this.hostId = hostId; this.isLocal = local; }
  connect(): void { this.connected = true; }
  disconnect(): void { this.connected = false; }
  async send(envelope: DeviceEnvelope): Promise<void> {
    if (this.fail) throw new Error("offline");
    this.sent.push(structuredClone(envelope));
  }
  subscribe(listener: (event: AdapterEvent) => Promise<void> | void): () => void {
    this.observers.add(listener);
    return () => { this.observers.delete(listener); };
  }
  ownConversation(id: string): void { this.owned.add(id); }
  async ack(_conv: string, _seq: number): Promise<void> {}
  async setSessionBinding(id: string, mode: BindingMode): Promise<SessionDirectoryEntry> {
    this.bindings.push({ id, mode });
    const result = { ...(this.directory.get(id) ?? entry(id)), binding_mode: mode };
    this.directory.set(id, result);
    return result;
  }
  async emit(event: AdapterEvent): Promise<void> { for (const listener of this.observers) await listener(event); }
  messages(): MessageEnvelope[] { return this.sent.filter((m) => m.type === "message"); }
}

async function fixture(localEntries = [entry("a"), entry("b")], remoteEntries = [entry("c", { binding_mode: "remote_bound" })]) {
  const store = new MemoryStore();
  const localHost: HostRecord = { host_id: "local", host_name: "Desk\n[PC]", relay_url: "", is_local: true,
    status: "local", last_seq: 0, updated_at: "2026-01-01T00:00:00Z" };
  await store.putHost(localHost);
  await store.putHost({ ...localHost, host_id: "remote", host_name: "Laptop", relay_url: "https://relay.example", is_local: false, status: "paired" });
  const clock = new FakeClock();
  let ids = 0;
  const broker = new RemoteChatBroker({ store, clock, newId: () => `generated-${++ids}` });
  const local = new MockAdapter("local", true);
  const remote = new MockAdapter("remote", false);
  await broker.addAdapter(local);
  await broker.addAdapter(remote);
  const ts = new Date(clock.now()).toISOString();
  for (const e of localEntries) local.directory.set(e.session_reply_id, e);
  await local.emit({ v: 1, type: "directory_snapshot", entries: localEntries, ts });
  await remote.emit({ v: 1, type: "directory_snapshot", entries: remoteEntries, ts });
  const changes: BrokerChange[] = [];
  broker.subscribe((change) => changes.push(change));
  const members: MemberRef[] = [...localEntries.map((e) => ({ host_id: "local", session_reply_id: e.session_reply_id })),
    ...remoteEntries.map((e) => ({ host_id: "remote", session_reply_id: e.session_reply_id }))];
  const room = await broker.createConversation(members, "Review\n[room]| test");
  async function reply(id: string, session: string, text = id, fromFlush = false, tsOffset = 0): Promise<void> {
    await (session === "c" ? remote : local).emit({ v: 1, type: "reply", event_id: id, conv_id: room.conv_id,
      session_reply_id: session, handle: "id:remote-fixture", text, ts: new Date(clock.now() + tsOffset).toISOString(), fromFlush });
  }
  async function turn(session: string, status: "turn_busy" | "turn_idle" | "turn_ended_no_reply", convId = ""): Promise<void> {
    await (session === "c" ? remote : local).emit({ v: 1, type: "turn_status", event_id: `turn-${++ids}`, conv_id: convId,
      session_reply_id: session, status, ts: new Date(clock.now()).toISOString() });
  }
  return { store, broker, clock, local, remote, room, changes, reply, turn };
}

test("reply deduplication survives restart and renders once before any wave timer", async (t) => {
  const f = await fixture();
  t.after(() => f.broker.close());
  await Promise.all([f.reply("same", "a"), f.reply("same", "a")]);
  assert.equal((await f.broker.getTimeline(f.room.conv_id)).length, 1);
  assert.equal(f.changes.filter((e) => e.type === "message" && e.message.role === "agent").length, 1);
  assert.equal(f.local.sent.length + f.remote.sent.length, 0);
  assert.equal(await f.store.hasSeen("same"), true);
  f.broker.close();
  const restored = new RemoteChatBroker({ store: f.store, clock: f.clock });
  t.after(() => restored.close());
  await restored.addAdapter(f.local);
  assert.equal(f.local.owned.has(f.room.conv_id), true);
  await f.local.emit({ v: 1, type: "reply", event_id: "same", conv_id: f.room.conv_id, session_reply_id: "a",
    text: "duplicate", handle: "", ts: "2026-01-01T00:00:00Z" });
  assert.equal((await restored.getTimeline(f.room.conv_id)).length, 1);
});

test("multi-agent idle barrier plus 1500ms debounce sends one chronological digest per recipient and one hop", async (t) => {
  const f = await fixture();
  t.after(() => f.broker.close());
  await f.turn("b", "turn_busy");
  await f.turn("c", "turn_busy");
  await f.reply("later", "a", "from a", false, 10);
  await f.reply("earlier", "b", "from b");
  assert.deepEqual((await f.broker.getTimeline(f.room.conv_id)).map((m) => m.event_id), ["earlier", "later"]);
  await f.clock.advance(2000, f.broker);
  assert.equal(f.local.sent.length + f.remote.sent.length, 0);
  await f.turn("b", "turn_idle");
  await f.clock.advance(1000, f.broker);
  assert.equal(f.local.sent.length, 0);
  await f.turn("c", "turn_idle");
  await f.clock.advance(1499, f.broker);
  assert.equal(f.local.sent.length + f.remote.sent.length, 0);
  await f.clock.advance(1, f.broker);
  const sends = [...f.local.messages(), ...f.remote.messages()];
  assert.equal(sends.length, 3);
  assert.equal(new Set(sends.map((m) => m.event_id)).size, 1);
  const a = sends.find((m) => m.session_reply_id === "a")!;
  const b = sends.find((m) => m.session_reply_id === "b")!;
  const c = sends.find((m) => m.session_reply_id === "c")!;
  assert.ok(!a.text.includes("from a"));
  assert.ok(!b.text.includes("from b"));
  assert.ok(c.text.indexOf("from b") < c.text.indexOf("from a"));
  assert.match(c.text, /\[Group: Review room test \| From: Desk PC\/B\]/);
  assert.equal(c.room_title, "Review room test");
  assert.ok(c.sender && c.members);
  assert.equal((await f.store.getConversation(f.room.conv_id))?.hop_count, 1);
  assert.equal((await f.broker.getTimeline(f.room.conv_id)).length, 2);
  assert.equal(f.clock.jobs.size, 0);
});

test("manual-poll, stopped, and ineligible peers never stall auto-wake recipients", async (t) => {
  const f = await fixture([entry("a"), entry("b"), entry("manual", { delivery_mode: "manual-poll", turn_state: "busy" }),
    entry("dead", { status: "stopped", delivery_mode: "stopped", turn_state: "stopped" }),
    entry("ineligible", { delivery_mode: "ineligible", turn_state: "busy" })], []);
  t.after(() => f.broker.close());
  await f.reply("reply", "a");
  await f.clock.advance(1500, f.broker);
  assert.deepEqual(f.local.messages().map((m) => m.session_reply_id).sort(), ["b", "manual"]);
  assert.equal((await f.store.getConversation(f.room.conv_id))?.hop_count, 1);
});

test("busy barrier falls back at 15000ms and sibling replies cannot reset the cap", async (t) => {
  const f = await fixture();
  t.after(() => f.broker.close());
  await f.turn("c", "turn_busy");
  await f.reply("first", "a");
  await f.clock.advance(14000, f.broker);
  await f.reply("second", "b");
  await f.clock.advance(999, f.broker);
  assert.equal(f.remote.sent.length, 0);
  await f.clock.advance(1, f.broker);
  assert.equal(f.remote.sent.length, 1);
  assert.match(f.remote.messages()[0]!.text, /first[\s\S]*second/);
  assert.equal((await f.store.getConversation(f.room.conv_id))?.hop_count, 1);
});

test("fresh sibling activity cancels an idle debounce until a new quiet window", async (t) => {
  const f = await fixture();
  t.after(() => f.broker.close());
  await f.reply("one", "a");
  await f.clock.advance(1000, f.broker);
  await f.turn("c", "turn_busy");
  await f.clock.advance(1000, f.broker);
  assert.equal(f.local.sent.length + f.remote.sent.length, 0);
  await f.turn("c", "turn_idle");
  await f.clock.advance(1499, f.broker);
  assert.equal(f.remote.sent.length, 0);
  await f.clock.advance(1, f.broker);
  assert.equal(f.remote.sent.length, 1);
});

test("four wave hops auto-pause, continue adds four, human resets burst, and Mute halts fanout", async (t) => {
  const f = await fixture();
  t.after(() => f.broker.close());
  for (let i = 0; i < 4; i++) { await f.reply(`wave-${i}`, "a"); await f.clock.advance(1500, f.broker); }
  let room = (await f.store.getConversation(f.room.conv_id))!;
  assert.deepEqual([room.hop_count, room.hop_budget, room.hop_paused], [4, 4, true]);
  assert.equal(f.remote.messages().length, 4);
  await f.reply("paused-reply", "a");
  assert.equal((await f.broker.getTimeline(room.conv_id)).length, 5);
  await f.clock.advance(30000, f.broker);
  assert.equal(f.remote.messages().length, 4);
  assert.equal(f.clock.jobs.size, 0);
  await f.broker.continueHops(room.conv_id);
  room = (await f.store.getConversation(room.conv_id))!;
  assert.deepEqual([room.hop_count, room.hop_budget, room.hop_paused], [5, 8, false]);
  assert.equal(f.remote.messages().length, 5);
  const human = await f.broker.sendHumanMessage(room.conv_id, "new direction");
  room = (await f.store.getConversation(room.conv_id))!;
  assert.deepEqual([room.hop_count, room.hop_budget, room.hop_paused], [0, 4, false]);
  assert.equal(human.receipts.length, 3);
  assert.ok(human.receipts.every((r) => r.status === "queued"));
  assert.ok(f.remote.messages().at(-1)?.members);
  await f.broker.setMuted(room.conv_id, true);
  await f.reply("muted-reply", "b");
  const before = f.remote.sent.length;
  await f.clock.advance(30000, f.broker);
  assert.equal(f.remote.sent.length, before);
  assert.equal(f.clock.jobs.size, 0);
  await f.broker.setMuted(room.conv_id, false);
  await f.clock.advance(0, f.broker);
  assert.equal(f.remote.sent.length, before + 1);
});

test("skip reconnect Flush preserves every reply in the timeline without forwarding", async (t) => {
  const f = await fixture();
  t.after(() => f.broker.close());
  await f.reply("old-a", "a", "a", true);
  await f.reply("old-c", "c", "c", true);
  await f.remote.emit({ type: "flush_complete", headSeq: 20 });
  assert.equal((await f.broker.getTimeline(f.room.conv_id)).length, 2);
  assert.deepEqual((await f.store.getConversation(f.room.conv_id))?.pending_flush_event_ids, ["old-a", "old-c"]);
  await f.broker.skipPendingGroupReplies(f.room.conv_id);
  await f.clock.advance(30000, f.broker);
  assert.equal((await f.broker.getTimeline(f.room.conv_id)).length, 2);
  assert.equal(f.local.sent.length + f.remote.sent.length, 0);
  assert.deepEqual((await f.store.getConversation(f.room.conv_id))?.pending_flush_event_ids, []);
});

test("explicit reconnect Flush forwards one combined digest in one hop", async (t) => {
  const f = await fixture();
  t.after(() => f.broker.close());
  await f.reply("old-1", "a", "first", true);
  await f.reply("old-2", "a", "second", true, 1);
  await f.remote.emit({ type: "flush_complete", headSeq: 21 });
  await f.broker.flushPendingGroupReplies(f.room.conv_id);
  const sends = [...f.local.messages(), ...f.remote.messages()];
  assert.equal(sends.length, 2);
  assert.ok(sends.every((m) => /first[\s\S]*second/.test(m.text)));
  assert.equal((await f.store.getConversation(f.room.conv_id))?.hop_count, 1);
  assert.deepEqual((await f.store.getConversation(f.room.conv_id))?.pending_flush_event_ids, []);
  assert.equal((await f.broker.getTimeline(f.room.conv_id)).length, 2);
  await f.broker.flushPendingGroupReplies(f.room.conv_id);
  assert.equal(f.remote.sent.length, 1);
});

test("Auto-Flush waits for flush_complete and coalesces all missed replies", async (t) => {
  const f = await fixture();
  t.after(() => f.broker.close());
  await f.remote.emit({ type: "state", state: "connected" });
  await f.broker.setAutoFlush(f.room.conv_id, true);
  await f.reply("old-1", "c", "first", true);
  await f.reply("old-2", "c", "second", true, 1);
  await f.clock.advance(10000, f.broker);
  assert.equal(f.local.sent.length, 0);
  assert.equal((await f.broker.getTimeline(f.room.conv_id)).length, 2);
  await f.remote.emit({ type: "flush_complete", headSeq: 2 });
  await f.clock.advance(1500, f.broker);
  assert.equal(f.local.messages().length, 2);
  assert.ok(f.local.messages().every((m) => /first[\s\S]*second/.test(m.text)));
  assert.equal((await f.store.getConversation(f.room.conv_id))?.hop_count, 1);
});

test("neutral turn-ended divider is visible in a DM and suppressed in groups", async (t) => {
  const f = await fixture();
  t.after(() => f.broker.close());
  const dm = await f.broker.createConversation([{ host_id: "local", session_reply_id: "a" }]);
  await f.turn("a", "turn_ended_no_reply", f.room.conv_id);
  await f.turn("a", "turn_ended_no_reply", dm.conv_id);
  assert.equal((await f.broker.getTimeline(f.room.conv_id)).length, 0);
  const timeline = await f.broker.getTimeline(dm.conv_id);
  assert.deepEqual(timeline.map((m) => [m.role, m.text]), [["divider", "turn_ended_no_reply"]]);
});

test("Auto-Flush from one host progresses when another member host is offline", async (t) => {
  const f = await fixture();
  t.after(() => f.broker.close());
  const offline = new MockAdapter("offline", false);
  await f.broker.addAdapter(offline);
  await offline.emit({ v: 1, type: "directory_snapshot", entries: [entry("offline-session", { binding_mode: "remote_bound" })], ts: new Date(f.clock.now()).toISOString() });
  const room = await f.broker.createConversation([...f.room.members, { host_id: "offline", session_reply_id: "offline-session" }]);
  await offline.emit({ type: "state", state: "reconnecting" });
  await f.remote.emit({ type: "state", state: "connected" });
  await f.broker.setAutoFlush(room.conv_id, true);
  await f.remote.emit({ v: 1, type: "reply", event_id: "missed", conv_id: room.conv_id, session_reply_id: "c", handle: "",
    text: "missed from online host", ts: new Date(f.clock.now()).toISOString(), fromFlush: true });
  await f.remote.emit({ type: "flush_complete", headSeq: 1 });
  await f.clock.advance(1500, f.broker);
  assert.equal(f.local.messages().length, 2);
  assert.ok(f.local.messages().every((m) => m.text.includes("missed from online host")));
  assert.equal((await f.store.getConversation(room.conv_id))?.hop_count, 1);
});

test("Auto-Flush bounds a partially completed multi-host replay while keeping unfinished replies pending", async (t) => {
  const f = await fixture();
  t.after(() => f.broker.close());
  const slow = new MockAdapter("slow", false);
  await f.broker.addAdapter(slow);
  await slow.emit({ v: 1, type: "directory_snapshot", entries: [entry("slow-session", { binding_mode: "remote_bound", turn_state: "busy" })], ts: new Date(f.clock.now()).toISOString() });
  const room = await f.broker.createConversation([...f.room.members, { host_id: "slow", session_reply_id: "slow-session" }]);
  await f.remote.emit({ type: "state", state: "connected" });
  await slow.emit({ type: "state", state: "connected" });
  await f.broker.setAutoFlush(room.conv_id, true);
  const ts = new Date(f.clock.now()).toISOString();
  await f.remote.emit({ v: 1, type: "reply", event_id: "ready", conv_id: room.conv_id, session_reply_id: "c", handle: "", text: "ready body", ts, fromFlush: true });
  await slow.emit({ v: 1, type: "reply", event_id: "unfinished", conv_id: room.conv_id, session_reply_id: "slow-session", handle: "", text: "unfinished body", ts, fromFlush: true });
  await f.remote.emit({ type: "flush_complete", headSeq: 1 });
  await f.clock.advance(15000, f.broker);
  assert.equal(f.local.messages().length, 2);
  assert.ok(f.local.messages().every((m) => m.text.includes("ready body") && !m.text.includes("unfinished body")));
  assert.deepEqual((await f.store.getConversation(room.conv_id))?.pending_flush_event_ids, ["unfinished"]);
  assert.equal((await f.broker.getTimeline(room.conv_id)).length, 2);
});

test("per-member delivery receipts stay independent and terminal states do not regress", async (t) => {
  const f = await fixture();
  t.after(() => f.broker.close());
  const human = await f.broker.sendHumanMessage(f.room.conv_id, "hello");
  async function receipt(id: string, session: string, status: "delivered_to_mailbox" | "consumed_by_cli" | "rejected"): Promise<void> {
    await (session === "c" ? f.remote : f.local).emit({ v: 1, type: "receipt", event_id: id, orig_event_id: human.event_id,
      conv_id: f.room.conv_id, session_reply_id: session, status, reason: status === "rejected" ? "session_stopped" : "", ts: new Date(f.clock.now()).toISOString() });
  }
  assert.ok((await f.store.getMessage(human.event_id))?.receipts.every((r) => r.status === "queued"));
  await receipt("r1", "a", "delivered_to_mailbox");
  await receipt("r2", "a", "consumed_by_cli");
  await receipt("r3", "b", "rejected");
  await receipt("r4", "a", "delivered_to_mailbox");
  await receipt("r5", "b", "consumed_by_cli");
  const stored = (await f.store.getMessage(human.event_id))!;
  assert.deepEqual(stored.receipts.map((r) => r.status), ["consumed_by_cli", "rejected", "queued"]);
  await receipt("r2", "a", "consumed_by_cli");
  assert.equal(f.changes.filter((e) => e.type === "message" && e.message.event_id === human.event_id).length, 6);
});

test("wave delivery receipts update original agent replies while excluding the recipient's own reply", async (t) => {
  const f = await fixture();
  t.after(() => f.broker.close());
  await f.reply("a-reply", "a");
  await f.reply("b-reply", "b");
  await f.clock.advance(1500, f.broker);
  const waveId = f.local.messages()[0]!.event_id;
  await f.local.emit({ v: 1, type: "receipt", event_id: "receipt", orig_event_id: waveId, conv_id: f.room.conv_id,
    session_reply_id: "a", status: "consumed_by_cli", reason: "", ts: new Date(f.clock.now()).toISOString() });
  assert.deepEqual((await f.store.getMessage("a-reply"))?.receipts, []);
  assert.equal((await f.store.getMessage("b-reply"))?.receipts[0]?.status, "consumed_by_cli");
});

test("workspace, branch, and session drags batch add active local sessions and upgrade DM to group", async (t) => {
  const f = await fixture([entry("a", { binding_mode: "unbound" }), entry("b", { binding_mode: "unbound" }),
    entry("served", { binding_mode: "remote_bound" }), entry("dead", { status: "stopped", turn_state: "stopped" }), entry("no", { delivery_mode: "ineligible" })]);
  t.after(() => f.broker.close());
  const dm = await f.broker.handleRailDrop({ kind: "session", sessionIds: ["a"], label: "A" });
  assert.equal(dm.conv_kind, "dm");
  assert.deepEqual(f.local.bindings, [{ id: "a", mode: "local_only" }]);
  const group = await f.broker.handleRailDrop({ kind: "branch", sessionIds: ["b", "dead", "c", "b", "no"] }, dm.conv_id);
  assert.equal(group.conv_kind, "group");
  assert.deepEqual(group.members.map((m) => m.session_reply_id), ["a", "b"]);
  const workspace = await f.broker.handleRailDrop({ kind: "workspace", sessionIds: ["served", "a", "b", "dead"] }, dm.conv_id);
  assert.equal(workspace.members.length, 3);
  assert.ok(f.local.bindings.every((binding) => binding.mode === "local_only"));
  assert.equal(f.broker.listContacts().find((c) => c.session_reply_id === "served")?.binding_mode, "remote_bound");
  assert.ok(f.broker.listContacts().filter((c) => c.session_reply_id === "a" || c.session_reply_id === "b").every((c) => c.binding_mode === "local_only"));
  assert.equal(f.local.owned.has(dm.conv_id), true);
  assert.equal(f.remote.sent.length, 0);
  await assert.rejects(f.broker.handleRailDrop({ kind: "session", sessionIds: ["dead"] }), /No active/);
});

test("explicit metadata sync hides unbound local DMs immediately and archives bound stopped sessions read-only", async (t) => {
  const f = await fixture();
  t.after(() => f.broker.close());
  const a = await f.broker.createConversation([{ host_id: "local", session_reply_id: "a" }]);
  const b = await f.broker.createConversation([{ host_id: "local", session_reply_id: "b" }]);
  assert.ok(f.broker.listConversations().some((c) => c.conv_id === a.conv_id));
  await f.local.emit({ v: 1, type: "directory_delta", upsert: [entry("a", { binding_mode: "unbound", dir_name: "explicit-dir", branch_name: "explicit-branch" }),
    entry("b", { status: "stopped", turn_state: "stopped" })], remove: [], ts: new Date(f.clock.now()).toISOString() });
  const visible = f.broker.listConversations();
  assert.ok(!visible.some((c) => c.conv_id === a.conv_id));
  assert.equal(visible.at(-1)?.conv_id, b.conv_id);
  assert.equal(visible.at(-1)?.section, "archived_stopped");
  assert.equal(visible.at(-1)?.read_only, true);
  await assert.rejects(f.broker.sendHumanMessage(b.conv_id, "no wake"), /read-only/);
  const contact = f.broker.listContacts().find((c) => c.session_reply_id === "a")!;
  assert.equal(contact.dir_name, "explicit-dir");
  assert.equal(contact.branch_name, "explicit-branch");
  await f.local.emit({ v: 1, type: "directory_delta", upsert: [], remove: ["b"], ts: new Date(f.clock.now()).toISOString() });
  assert.ok(!f.broker.listContacts().some((c) => c.session_reply_id === "b"));
});

test("push sync reuses the device VAPID key and sends credentials only to all remote adapters", async (t) => {
  const f = await fixture();
  t.after(() => f.broker.close());
  const another = new MockAdapter("other", false);
  await f.broker.addAdapter(another);
  const pair = await generateVapidKeyPair();
  await f.store.putVapidKey({ id: "device", vapid_public_key: pair.publicKey, vapid_private_jwk: pair.privateKey, created_at: new Date(f.clock.now()).toISOString() });
  const subscription = { endpoint: "https://push.example/sub", getKey: (name: string) => new Uint8Array(name === "auth" ? 16 : 65).buffer } as PushSubscription;
  await f.broker.syncPushSubscription(subscription);
  await f.broker.syncPushSubscription(subscription);
  for (const remote of [f.remote, another]) {
    assert.equal(remote.sent.length, 2);
    const sent = remote.sent[0]!;
    assert.equal(sent.type, "push_subscribe");
    if (sent.type === "push_subscribe") assert.equal(sent.push.vapid_public_key, pair.publicKey);
  }
  assert.equal(f.local.sent.length, 0);
  await f.broker.unsubscribePush();
  assert.equal(f.remote.sent.at(-1)?.type, "push_unsubscribe");
  assert.equal(another.sent.at(-1)?.type, "push_unsubscribe");
  assert.equal(f.local.sent.length, 0);
});

test("transport failures reject only the affected member and broker shutdown clears every timer", async () => {
  const f = await fixture();
  f.remote.fail = true;
  const human = await f.broker.sendHumanMessage(f.room.conv_id, "test");
  assert.deepEqual((await f.store.getMessage(human.event_id))?.receipts.map((r) => r.status), ["queued", "queued", "rejected"]);
  await f.reply("pending", "a");
  assert.ok(f.clock.jobs.size > 0);
  f.broker.close();
  assert.equal(f.clock.jobs.size, 0);
  assert.equal(f.local.observers.size, 0);
  assert.equal(f.remote.observers.size, 0);
});

test("first push sync persists a supplied device key and refuses replacing it", async (t) => {
  const f = await fixture();
  t.after(() => f.broker.close());
  const pair = await generateVapidKeyPair();
  const key = { id: "device" as const, vapid_public_key: pair.publicKey, vapid_private_jwk: pair.privateKey, created_at: new Date(f.clock.now()).toISOString() };
  const subscription = { endpoint: "https://push.example/sub", getKey: () => new Uint8Array(16).buffer } as unknown as PushSubscription;
  await f.broker.syncPushSubscription(subscription, key);
  assert.deepEqual(await f.store.getVapidKey(), key);
  await assert.rejects(f.broker.syncPushSubscription(subscription, { ...key, vapid_public_key: "another-key" }), /VAPID key mismatch/);
  assert.equal(f.remote.sent.length, 1);
});

test("attribution removes control characters and structural delimiters", () => {
  assert.equal(sanitizeAttribution("[host]\n|\r\u0000name\u2028"), "host name");
  assert.equal(sanitizeAttribution("x".repeat(300)).length, 200);
});

test("attaching a newly paired adapter refreshes imported host trust without restarting the broker", async (t) => {
  const f = await fixture();
  f.broker.close();
  const host = (await f.store.getHost("remote"))!;
  await f.store.putHost({ ...host, status: "unpaired" });
  const broker = new RemoteChatBroker({ store: f.store, clock: f.clock });
  t.after(() => broker.close());
  await broker.ready;
  const room = await broker.createConversation([{ host_id: "remote", session_reply_id: "c" }]);
  await assert.rejects(broker.sendHumanMessage(room.conv_id, "not paired"), /read-only/);
  await f.store.putHost({ ...host, status: "paired" });
  await broker.addAdapter(f.remote);
  await broker.sendHumanMessage(room.conv_id, "paired now");
  assert.equal(f.remote.messages().length, 1);
  assert.equal(f.remote.messages()[0]?.text, "paired now");
});

test("closing during in-flight event persistence cannot create a new wave timer", async () => {
  const f = await fixture();
  let resume!: () => void;
  let entered!: () => void;
  const gate = new Promise<void>((resolve) => { resume = resolve; });
  const writing = new Promise<void>((resolve) => { entered = resolve; });
  const commit = f.store.commitEvent.bind(f.store);
  f.store.commitEvent = async (id, patch) => {
    if (id === "in-flight") { entered(); await gate; }
    return commit(id, patch);
  };
  const receiving = f.reply("in-flight", "a");
  await writing;
  f.broker.close();
  resume();
  await receiving;
  assert.equal(f.clock.jobs.size, 0);
  assert.equal((await f.store.getMessage("in-flight"))?.text, "in-flight");
});

test("UI DM creation and member addition promote unbound sessions only to local_only and refuse the final removal", async (t) => {
  const f = await fixture([entry("a", { binding_mode: "unbound" }), entry("b", { binding_mode: "unbound" })]);
  t.after(() => f.broker.close());
  const a = { host_id: "local", session_reply_id: "a" }; const b = { host_id: "local", session_reply_id: "b" };
  const dm = await f.broker.openOrCreateDM(a);
  assert.equal(dm.conv_kind, "dm"); assert.equal((await f.broker.openOrCreateDM(a)).conv_id, dm.conv_id);
  assert.equal(f.broker.getAdapter("local"), f.local); assert.equal(f.broker.listHosts().length, 2);
  const group = await f.broker.addMembersToConversation(dm.conv_id, [b, a, b]);
  assert.equal(group.conv_kind, "group"); assert.equal(group.members.length, 2);
  assert.deepEqual(f.local.bindings, [{ id: "a", mode: "local_only" }, { id: "b", mode: "local_only" }]);
  const remaining = await f.broker.removeMemberFromConversation(dm.conv_id, a);
  assert.equal(remaining.conv_kind, "dm"); assert.deepEqual(remaining.members, [b]);
  await assert.rejects(f.broker.removeMemberFromConversation(dm.conv_id, b), /last member/);
  assert.deepEqual(f.broker.getConversation(dm.conv_id)?.members, [b]);
  const clone = f.broker.getConversation(dm.conv_id)!; clone.members.length = 0;
  assert.equal(f.broker.getConversation(dm.conv_id)?.members.length, 1);
});

test("accessible group creation opts into local promotion without changing the low-level restore boundary", async (t) => {
  const f = await fixture([entry("a", { binding_mode: "unbound" })]); t.after(() => f.broker.close());
  assert.equal(f.local.bindings.length, 0);
  await f.broker.createConversation([{ host_id: "local", session_reply_id: "a" }], "Group", true);
  assert.deepEqual(f.local.bindings, [{ id: "a", mode: "local_only" }]);
});

test("unread counts increment only on unseen agent replies outside the active conversation and notify observers", async (t) => {
  const f = await fixture(); t.after(() => f.broker.close());
  await f.reply("unread-1", "a"); await f.reply("unread-1", "a");
  assert.equal(f.broker.getUnreadCount(f.room.conv_id), 1); assert.equal(f.broker.getTotalUnreadCount(), 1);
  assert.equal(f.changes.filter((c) => c.type === "unread").length, 1);
  f.broker.setActiveConversation(f.room.conv_id); assert.equal(f.broker.getTotalUnreadCount(), 0);
  await f.reply("active-reply", "a"); assert.equal(f.broker.getUnreadCount(f.room.conv_id), 0);
  f.broker.setActiveConversation(); await f.reply("unread-2", "a");
  assert.equal(f.broker.getTotalUnreadCount(), 1); f.broker.markConversationRead(f.room.conv_id);
  assert.equal(f.broker.getUnreadCount(f.room.conv_id), 0); assert.equal(f.changes.at(-1)?.type, "unread");
});

test("paired host registration persists, attaches, connects and reload exposes additive imported data", async (t) => {
  const f = await fixture(); t.after(() => f.broker.close());
  const host = { ...f.broker.listHosts()[1]!, host_id: "new-host" };
  const adapter = new MockAdapter(host.host_id, false); let connects = 0; adapter.connect = () => { connects++; };
  await f.broker.registerPairedHost(host, adapter);
  assert.equal(connects, 1); assert.equal(f.broker.getAdapter(host.host_id), adapter);
  assert.deepEqual(await f.store.getHost(host.host_id), host);
  const imported = { ...f.room, conv_id: "imported" }; await f.store.putConversation(imported);
  await f.store.putContact({ ...entry("new-session"), host_id: host.host_id });
  assert.equal(f.broker.getConversation("imported"), undefined);
  await f.broker.reloadFromStore();
  assert.deepEqual(f.broker.getConversation("imported"), imported);
  assert.ok(f.broker.listContacts().some((c) => c.session_reply_id === "new-session"));
  assert.equal(f.changes.at(-1)?.type, "reload");
  await assert.rejects(f.broker.registerPairedHost(host, f.local), /Invalid paired host/);
});

test("ensureVapidKey creates and persists one device key before subscription, including concurrent callers", async (t) => {
  const f = await fixture(); t.after(() => f.broker.close()); let writes = 0;
  const put = f.store.putVapidKey.bind(f.store); f.store.putVapidKey = async (key) => { writes++; await put(key); };
  const [first, second] = await Promise.all([f.broker.ensureVapidKey(), f.broker.ensureVapidKey()]);
  assert.deepEqual(first, second); assert.deepEqual(await f.store.getVapidKey(), first); assert.equal(writes, 1);
  const subscription = { endpoint: "https://push.example/sub", getKey: () => new Uint8Array(16).buffer } as unknown as PushSubscription;
  await f.broker.syncPushSubscription(subscription, first); assert.equal(writes, 1);
  const envelope = f.remote.sent.at(-1)!; assert.equal(envelope.type, "push_subscribe");
  if (envelope.type === "push_subscribe") assert.equal(envelope.push.vapid_public_key, first.vapid_public_key);
});


test("bound stopped contacts open read-only archives without changing their binding", async (t) => {
  const f = await fixture();
  t.after(() => f.broker.close());
  await f.local.emit({ v: 1, type: "directory_delta", upsert: [entry("archive", {
    binding_mode: "remote_bound", status: "stopped", turn_state: "stopped", delivery_mode: "stopped",
  })], remove: [], ts: new Date(f.clock.now()).toISOString() });
  const member = { host_id: "local", session_reply_id: "archive" };
  const archive = await f.broker.openOrCreateDM(member);
  assert.equal((await f.broker.openOrCreateDM(member)).conv_id, archive.conv_id);
  assert.equal(f.broker.listConversations().find((room) => room.conv_id === archive.conv_id)?.section, "archived_stopped");
  assert.equal(f.local.bindings.length, 0);
  await assert.rejects(f.broker.sendHumanMessage(archive.conv_id, "cannot wake"), /read-only/);
  await assert.rejects(f.broker.addMembersToConversation(f.room.conv_id, [member]), /unavailable/);
});

test("empty-recipient reconnect Flush clears persisted pending replies and notifies without a hop", async (t) => {
  const f = await fixture([entry("a"), entry("b")], []);
  t.after(() => f.broker.close());
  await f.reply("alone", "a", "retained reply", true);
  assert.deepEqual((await f.store.getConversation(f.room.conv_id))?.pending_flush_event_ids, ["alone"]);
  await f.local.emit({ v: 1, type: "directory_delta", upsert: [entry("b", {
    status: "stopped", turn_state: "stopped", delivery_mode: "stopped",
  })], remove: [], ts: new Date(f.clock.now()).toISOString() });
  f.changes.length = 0;
  await f.broker.flushPendingGroupReplies(f.room.conv_id);
  const stored = (await f.store.getConversation(f.room.conv_id))!;
  assert.deepEqual(stored.pending_flush_event_ids, []);
  assert.equal(stored.hop_count, 0);
  assert.equal(f.changes.at(-1)?.type, "conversation");
  assert.deepEqual(f.broker.getConversation(f.room.conv_id)?.pending_flush_event_ids, []);
  assert.equal(f.clock.jobs.size, 0);
  assert.equal(f.local.sent.length + f.remote.sent.length, 0);
  assert.deepEqual((await f.broker.getTimeline(f.room.conv_id)).map((m) => m.event_id), ["alone"]);
  await f.broker.flushPendingGroupReplies(f.room.conv_id);
  assert.equal(f.local.sent.length + f.remote.sent.length, 0);
});

test("push subscription sync and unsubscribe tolerate disconnected hosts and reach connected hosts", async (t) => {
  const f = await fixture();
  t.after(() => f.broker.close());
  f.remote.fail = true;
  const connected = new MockAdapter("connected", false);
  connected.connect();
  await f.broker.addAdapter(connected);
  const subscription = { endpoint: "https://push.example/sub", getKey: () => new Uint8Array(16).buffer } as unknown as PushSubscription;
  await f.broker.syncPushSubscription(subscription);
  assert.equal(connected.sent.at(-1)?.type, "push_subscribe");
  assert.equal(f.remote.sent.length, 0);
  await f.broker.unsubscribePush();
  assert.equal(connected.sent.at(-1)?.type, "push_unsubscribe");
  assert.equal(f.remote.sent.length, 0);
  assert.equal(f.local.sent.length, 0);
});

test("startup drops stale local contacts while retaining remote offline contacts until their snapshot", async (t) => {
  const f = await fixture();
  f.broker.close();
  const broker = new RemoteChatBroker({ store: f.store, clock: f.clock });
  t.after(() => broker.close());
  await broker.ready;
  assert.deepEqual(broker.listContacts().map((c) => [c.host_id, c.session_reply_id]), [["remote", "c"]]);
  assert.deepEqual((await f.store.listContacts()).map((c) => [c.host_id, c.session_reply_id]), [["remote", "c"]]);
  await broker.addAdapter(f.local);
  await broker.addAdapter(f.remote);
  const ts = new Date(f.clock.now()).toISOString();
  await f.local.emit({ v: 1, type: "directory_snapshot", entries: [entry("fresh")], ts });
  assert.deepEqual(broker.listContacts().filter((c) => c.host_id === "local").map((c) => c.session_reply_id), ["fresh"]);
  await broker.reloadFromStore();
  assert.ok(broker.listContacts().some((c) => c.session_reply_id === "fresh"));
  assert.ok(broker.listContacts().some((c) => c.session_reply_id === "c"));
  await f.remote.emit({ v: 1, type: "directory_snapshot", entries: [], ts });
  assert.equal(broker.listContacts().some((c) => c.host_id === "remote"), false);
  assert.equal((await f.store.listContacts()).some((c) => c.host_id === "remote"), false);
});

test("disconnected send stays terminal after reconnect and timeline reload", async (t) => {
  const f = await fixture(); t.after(() => f.broker.close()); let retries = 0;
  const adapter = Object.assign(f.remote, { connectionState: "disconnected", reconnectNow() { retries++; } });
  const send = f.remote.send.bind(f.remote);
  f.remote.send = async (envelope) => {
    if (adapter.connectionState !== "connected") throw new Error("Host is disconnected");
    await send(envelope);
  };
  const message = await f.broker.sendHumanMessage(f.room.conv_id, "offline");
  assert.equal(retries, 1);
  const { receiptText } = await import("./ui-chat.ts");
  const { translator } = await import("./ui-strings.ts");
  const check = (item: typeof message) => {
    const receipt = item.receipts.find((r) => r.host_id === "remote")!;
    assert.equal(receipt.status, "rejected");
    assert.equal(receipt.reason, "transport_unavailable");
    assert.equal(receiptText(item, [], translator({ locale: "ko" })), "전달 거부됨 · 연결 끊김 · 다시 시도");
    assert.equal(receiptText(item, [], translator({ locale: "en" })), "Delivery rejected · Disconnected · Try again");
  };
  check(message);
  adapter.connectionState = "connected";
  await f.remote.emit({ type: "state", state: "connected" });
  check((await f.broker.getTimeline(f.room.conv_id)).find((m) => m.event_id === message.event_id)!);
  await f.broker.reloadFromStore();
  check((await f.broker.getTimeline(f.room.conv_id)).find((m) => m.event_id === message.event_id)!);
  assert.equal(f.remote.messages().length, 0, "reconnect must not imply the failed message was resent");
});
