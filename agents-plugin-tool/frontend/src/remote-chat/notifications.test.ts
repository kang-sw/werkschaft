import assert from "node:assert/strict";
import test from "node:test";
import type { TestContext } from "node:test";
import { RemoteChatBroker } from "./broker.ts";
import { entry, MockAdapter } from "./broker-fixture.test.ts";
import { request, status } from "./attachments-fixture.test.ts";
import { MemoryStore } from "./storage.ts";
import type { ConversationRecord } from "./types.ts";
import { dismissConversationNotifications, sweepReadNotifications, syncAppBadge, watchNotifications } from "./notifications.ts";
import type { NotificationEnvironment } from "./notifications.ts";

const drain = () => new Promise<void>(resolve => setImmediate(resolve));
function notifications() {
  const displayed = new Set(["read-a", "unread-a", "read-b", "group", "local-a"]);
  const queried: string[] = [], closed: string[] = [], badges: number[] = [];
  const registration = { async getNotifications(options?: GetNotificationOptions) {
    const id = options!.tag!.slice("ws-conv:".length); queried.push(id);
    return displayed.has(id) ? [{ close() { displayed.delete(id); closed.push(id); } }] : [];
  } };
  const env: NotificationEnvironment = { registration: async () => registration,
    navigator: { setAppBadge: n => { badges.push(n); }, clearAppBadge: () => { badges.push(0); } } };
  return { env, registration, displayed, queried, closed, badges };
}
async function fixture(t: TestContext) {
  const store = new MemoryStore();
  const members = (ids: string[]) => ids.map(host_id => ({ host_id, session_reply_id: host_id }));
  for (const id of ["a", "b", "local"]) {
    await store.putHost({ host_id: id, host_name: id, relay_url: "", is_local: id === "local",
      status: id === "local" ? "local" : "paired", last_seq: 0, updated_at: "" });
    await store.putContact({ ...entry(id), host_id: id });
  }
  for (const [id, hosts] of [["read-a", ["a"]], ["unread-a", ["a"]], ["read-b", ["b"]], ["group", ["a", "b"]], ["local-a", ["local", "a"]]] as const) {
    const room: ConversationRecord = { conv_id: id, conv_kind: hosts.length === 1 ? "dm" : "group", room_title: id,
      members: members([...hosts]), hop_count: 0, hop_budget: 4, hop_paused: false, muted: false,
      auto_flush: false, pending_flush_event_ids: [], created_at: "", updated_at: "" };
    await store.putConversation(room);
  }
  const broker = new RemoteChatBroker({ store }); await broker.ready;
  const a = new MockAdapter("a", false), b = new MockAdapter("b", false), local = new MockAdapter("local", true);
  for (const adapter of [a, b, local]) await broker.addAdapter(adapter);
  t.after(() => broker.close());
  let seq = 0;
  const reply = async (id: string, host = "a") => broker.receive(host, { v: 1, type: "reply", conv_id: id, event_id: "reply-" + ++seq,
    session_reply_id: host, handle: "", text: "hello", ts: new Date().toISOString(), fromFlush: true });
  const n = notifications(); const stop = watchNotifications(broker, n.env); t.after(stop);
  return { broker, a, b, local, reply, stop, ...n };
}

test("markConversationRead dismisses only its tagged notifications, including already read conversations", async t => {
  const f = await fixture(t);
  await f.reply("unread-a"); assert.equal(f.broker.getUnreadCount("unread-a"), 1);
  f.broker.markConversationRead("unread-a"); await drain();
  assert.deepEqual(f.closed, ["unread-a"]); assert.equal(f.displayed.has("read-a"), true);
  f.broker.markConversationRead("read-a"); await drain();
  assert.deepEqual(f.closed, ["unread-a", "read-a"]); assert.deepEqual(f.badges, []);
});

test("cold start leaves notifications and badge untouched until remote replay completes", async t => {
  const f = await fixture(t);
  await f.a.emit({ type: "state", state: "connected" });
  await f.b.emit({ type: "state", state: "connected" });
  await f.reply("unread-a");
  await f.local.emit({ type: "flush_complete", headSeq: 0 }); await drain();
  assert.deepEqual(f.queried, []); assert.deepEqual(f.badges, []);
  await f.a.emit({ type: "flush_complete", headSeq: 1 }); await drain();
  assert.deepEqual(f.closed.sort(), ["local-a", "read-a"]);
  assert.equal(f.displayed.has("unread-a"), true); assert.equal(f.displayed.has("read-b"), true);
  assert.equal(f.displayed.has("group"), true); assert.deepEqual(f.badges, []);
  await f.b.emit({ type: "flush_complete", headSeq: 0 }); await drain();
  assert.deepEqual(f.closed.sort(), ["group", "local-a", "read-a", "read-b"]);
  assert.deepEqual(f.badges, [1]);
});

test("badge counts conversations, clears on read, and suspends updates throughout reconnect replay", async t => {
  const f = await fixture(t);
  await f.a.emit({ type: "state", state: "connected" });
  await f.a.emit({ type: "flush_complete", headSeq: 0 }); await drain();
  assert.deepEqual(f.badges, [0]);
  await f.reply("unread-a"); await f.reply("unread-a");
  assert.deepEqual(f.badges, [0, 1, 1]);
  await f.a.emit({ type: "state", state: "connected" });
  await f.reply("read-a"); f.broker.markConversationRead("unread-a"); await drain();
  assert.deepEqual(f.badges, [0, 1, 1]);
  await f.a.emit({ type: "flush_complete", headSeq: 2 }); await drain();
  assert.deepEqual(f.badges, [0, 1, 1, 1]);
  f.broker.markConversationRead("read-a"); await drain();
  assert.deepEqual(f.badges, [0, 1, 1, 1, 0]);
  f.stop(); await f.reply("read-a"); await drain();
  assert.deepEqual(f.badges, [0, 1, 1, 1, 0]);
});

test("a disconnected member stops blocking a later host sweep", async t => {
  const f = await fixture(t);
  await f.a.emit({ type: "state", state: "connected" });
  await f.b.emit({ type: "state", state: "connected" });
  await f.b.emit({ type: "state", state: "disconnected" });
  await f.a.emit({ type: "flush_complete", headSeq: 0 }); await drain();
  assert.ok(f.closed.includes("group")); assert.deepEqual(f.badges, [0]);
});

test("sweep rechecks read and replay eligibility after asynchronous registration readiness", async () => {
  const f = notifications(); let ready!: (reg: typeof f.registration) => void;
  const registration = new Promise<typeof f.registration>(resolve => { ready = resolve; });
  let read = true;
  const sweep = sweepReadNotifications(["read-a"], () => read, { registration: () => registration });
  read = false; ready(f.registration); await sweep;
  assert.deepEqual(f.closed, []);
});

test("missing, denied and throwing browser APIs are silent; badge zero falls back to setAppBadge", async () => {
  await dismissConversationNotifications("read-a", {});
  await syncAppBadge(1, {}); await syncAppBadge(0, {});
  await sweepReadNotifications(["read-a"], () => true, {});
  const calls: number[] = [];
  await syncAppBadge(0, { navigator: { setAppBadge: n => { calls.push(n); } } });
  assert.deepEqual(calls, [0]);
  for (const registration of [
    async () => undefined,
    async () => { throw Error("denied"); },
    async () => ({ getNotifications: async () => { throw Error("denied"); } }),
    async () => ({ getNotifications: async () => [{ close() { throw Error("denied"); } }] }),
  ]) await dismissConversationNotifications("read-a", { registration });
  for (const navigator of [
    { setAppBadge() { throw Error("denied"); }, clearAppBadge() { throw Error("denied"); } },
    { setAppBadge: async () => { throw Error("denied"); }, clearAppBadge: async () => { throw Error("denied"); } },
  ]) { await syncAppBadge(1, { navigator }); await syncAppBadge(0, { navigator }); }
});

test("approval status closes only resolved approval tags and clears the badge", async t => {
  const f = await fixture(t);
  const notices = new Map<string, { tag: string; close(): void }>();
  let badge = 0;
  const env: NotificationEnvironment = {
    registration: async () => ({ getNotifications: async options => [...notices.values()].filter(n => !options?.tag || n.tag === options.tag) }),
    navigator: { setAppBadge: n => { badge = n; }, clearAppBadge: () => { badge = 0; } },
  };
  const ts = new Date().toISOString(), expires_at = new Date(Date.now() + 86400000).toISOString();
  const stop = watchNotifications(f.broker, env); t.after(stop);
  const add = (tag: string) => { notices.set(tag, { tag, close() { notices.delete(tag); } }); };
  await f.broker.approvals.receive("a", request({ conv_id: "read-a", ts, expires_at }));
  add("ws-approval:read-a"); badge = 1;
  // A second pending transfer in the same conversation protects its shared tag.
  const second = "d".repeat(32);
  await f.broker.approvals.receive("a", request({ conv_id: "read-a", transfer_id: second, ts, expires_at }));
  await f.broker.approvals.receive("a", status({ ts }));
  await drain();
  assert.equal(notices.has("ws-approval:read-a"), true); assert.equal(badge, 1);
  await f.broker.approvals.receive("a", status({ transfer_id: second, ts }));
  await drain();
  assert.equal(notices.size, 0); assert.equal(badge, 0);
  // Reconnection/restoration also removes an old approval notice.
  stop(); add("ws-approval:read-a"); badge = 1;
  const restored = watchNotifications(f.broker, env); t.after(restored);
  await drain();
  assert.equal(notices.size, 0); assert.equal(badge, 0);
});
