import assert from "node:assert/strict";
import test from "node:test";
import type { TestContext } from "node:test";
import { bootstrapMobileRemoteChat } from "../remote-chat.ts";
import { MemoryStore } from "./storage.ts";
import { request } from "./attachments-fixture.test.ts";
import { transferRecordID } from "./transfer-approvals.ts";
import { contact, room, documentFixture, fixture, find, drain } from "./ui-fixture.test.ts";

function notificationAPIs(t: TestContext) {
  const queries: string[] = [], closed: string[] = [];
  const previous = Object.getOwnPropertyDescriptor(globalThis, "navigator");
  const serviceWorker = { ready: Promise.resolve({ async getNotifications(options: GetNotificationOptions) {
    queries.push(options.tag!); return [{ close() { closed.push(options.tag!); } }];
  } }) };
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: { serviceWorker } });
  t.after(() => {
    if (previous) Object.defineProperty(globalThis, "navigator", previous);
    else Reflect.deleteProperty(globalThis, "navigator");
  });
  return { queries, closed };
}
async function bootstrap(t: TestContext, query: string, initial: string[], approval = false) {
  const notifications = notificationAPIs(t), dom = documentFixture(), store = new MemoryStore();
  // Persisted contacts remain listable without opening a network connection.
  await store.putHost({ host_id: "pc", host_name: "PC", relay_url: "", is_local: false, status: "unpaired", last_seq: 0, updated_at: "" });
  const put = async (id: string) => {
    await store.putContact({ ...contact, session_reply_id: id, session_label: id });
    await store.putConversation({ ...room, conv_id: id, members: [{ host_id: "pc", session_reply_id: id }] });
  };
  for (const id of initial) await put(id);
  if (approval) {
    const envelope = request({ conv_id: "target", expires_at: new Date(Date.now() + 86_400_000).toISOString() });
    await store.putTransferApproval({ id: transferRecordID("pc", envelope.transfer_id), host_id: "pc", transfer_id: envelope.transfer_id,
      request: envelope, status: "pending_approval", decided_by: "", reason: "", skipped: [], updated_at: envelope.ts });
  }
  dom.raw.location.href += query;
  const serviceWorker = new EventTarget();
  Object.assign(dom.raw.defaultView.navigator, { serviceWorker });
  const element = dom.raw.createElement("main"); dom.raw.body.append(element);
  const view = await bootstrapMobileRemoteChat(element as unknown as HTMLElement, {
    store, locale: "en", pushController: { isEnabled: () => false, enable: async () => {}, disable: async () => {} },
  });
  t.after(() => view.destroy()); await drain(view.broker);
  function message(data: unknown) {
    serviceWorker.dispatchEvent(Object.assign(new Event("message"), { data }));
  }
  const title = () => find(element, ".rc-chat-title").textContent;
  return { ...notifications, ...dom, store, view, element, put, message, title };
}

test("focusConversation returns false for unknown rooms and selects listed rooms through the read path", async t => {
  const f = await fixture(t, "mobile");
  assert.equal(f.view.focusConversation("unknown"), false);
  assert.equal(find(f.element, ".rc-shell").dataset.pane, "list");
  await f.broker.receive("pc", { v: 1, type: "reply", event_id: "reply", conv_id: room.conv_id,
    session_reply_id: "agent", handle: "", text: "hello", ts: "2026-12-01T00:00:00Z" });
  assert.equal(f.broker.getUnreadCount(room.conv_id), 1);
  assert.equal(f.view.focusConversation(room.conv_id), true);
  assert.equal(f.broker.getUnreadCount(room.conv_id), 0);
  assert.equal(find(f.element, ".rc-shell").dataset.pane, "chat");
});

test("window focus and visible regain dismiss the active conversation even at zero unread; destroy removes listeners", async t => {
  const n = notificationAPIs(t), f = await fixture(t, "mobile");
  f.view.focusConversation(room.conv_id); await drain(f.broker);
  f.raw.defaultView.dispatchEvent(new Event("focus")); await drain(f.broker);
  assert.deepEqual(n.closed, ["ws-conv:room"]);
  f.raw.hidden = true; f.doc.dispatchEvent(new Event("visibilitychange")); await drain(f.broker);
  assert.deepEqual(n.closed, ["ws-conv:room"]);
  f.raw.hidden = false; f.doc.dispatchEvent(new Event("visibilitychange")); await drain(f.broker);
  assert.deepEqual(n.closed, ["ws-conv:room", "ws-conv:room"]);
  f.view.setVisible(false); f.raw.defaultView.dispatchEvent(new Event("focus")); await drain(f.broker);
  assert.equal(n.closed.length, 2);
  f.view.destroy();
  f.doc.dispatchEvent(new Event("visibilitychange")); f.raw.defaultView.dispatchEvent(new Event("focus"));
  await drain(f.broker); assert.equal(n.closed.length, 2);
});

test("?conv= decodes and selects its target, taking precedence over focus=latest", async t => {
  const target = "room /?#한";
  const f = await bootstrap(t, "?focus=latest&conv=" + encodeURIComponent(target), ["a", target]);
  assert.equal(f.title(), target);
  assert.ok(f.closed.includes("ws-conv:" + target));
});

test("?conv= waits for a nonempty listing before routing", async t => {
  const f = await bootstrap(t, "?conv=target", []);
  assert.deepEqual(f.queries, []);
  await f.put("target"); await f.view.broker.reloadFromStore(); await drain(f.view.broker);
  assert.equal(f.title(), "target");
});

test("?conv= falls back once without stealing a later selection", async t => {
  const g = await bootstrap(t, "?conv=missing", []);
  await g.put("fallback"); await g.view.broker.reloadFromStore(); await drain(g.view.broker);
  assert.equal(g.title(), "fallback");
  await g.put("missing"); await g.view.broker.reloadFromStore(); await drain(g.view.broker);
  assert.equal(g.title(), "fallback");
});

test("legacy focus messages retain latest-unread routing; additive conv_id routes and dismisses its target", async t => {
  const f = await bootstrap(t, "", ["a", "target"]);
  const reply = (id: string, convId: string) => f.view.broker.receive("pc", { v: 1, type: "reply", event_id: id,
    conv_id: convId, session_reply_id: convId, handle: "", text: "hello", ts: "2026-12-01T00:00:00Z" });
  await reply("first", "target");
  f.message({ type: "remote_focus_latest" }); await drain(f.view.broker);
  assert.equal(f.title(), "target"); assert.equal(f.view.broker.getUnreadCount("target"), 0);
  await reply("second", "a");
  f.message({ type: "remote_focus_latest", conv_id: "target" }); await drain(f.view.broker);
  assert.equal(f.title(), "target"); assert.equal(f.view.broker.getUnreadCount("a"), 1);
  assert.ok(f.closed.includes("ws-conv:target"));
  for (const conv_id of ["", 12, null]) {
    f.message({ type: "remote_focus_latest", conv_id }); await drain(f.view.broker);
    assert.equal(f.title(), "a");
  }
});

test("a conversation message remains pending until rooms are listed and cleanup stops routing", async t => {
  const f = await bootstrap(t, "", []);
  f.message({ type: "remote_focus_latest", conv_id: "target" });
  await f.put("target"); await f.view.broker.reloadFromStore(); await drain(f.view.broker);
  assert.equal(f.title(), "target");
  f.view.destroy();
  const queried = f.queries.length;
  f.message({ type: "remote_focus_latest", conv_id: "other" });
  await new Promise<void>(resolve => setImmediate(resolve)); assert.equal(f.queries.length, queried);
});

test("approval URL focuses its conversation and opens pending approval cards", async t => {
  const f = await bootstrap(t, "?conv=target&approvals=1", ["a", "target"], true);
  await f.view.broker.approvals.ready;
  assert.equal(f.title(), "target");
  assert.ok(f.closed.includes("ws-conv:target"));
  assert.equal(find(f.element, ".rc-apv-card").dataset.status, "pending_approval");
  assert.equal(find(f.element, ".rc-apv-approve").disabled, false);
  assert.match(find(f.element, ".rc-apv-file").textContent, /sample\.bin/);
});

test("approval SW message focuses its conversation and reveals pending cards; ordinary messages keep the panel closed", async t => {
  const f = await bootstrap(t, "", ["a", "target"], true);
  assert.equal(f.element.querySelector(".rc-apv-panel"), null);
  f.message({ type: "remote_focus_latest", conv_id: "a" }); await drain(f.view.broker);
  assert.equal(f.title(), "a"); assert.equal(f.element.querySelector(".rc-apv-panel"), null);
  f.message({ type: "remote_focus_latest", conv_id: "target", approvals: true }); await drain(f.view.broker);
  assert.equal(f.title(), "target");
  assert.equal(find(f.element, ".rc-apv-card").dataset.status, "pending_approval");
  assert.equal(find(f.element, ".rc-apv-deny").disabled, false);
});

test("approvals open without a conversation and remain live while replay fills pending cards", async t => {
  for (const viaURL of [true, false]) {
    const f = await bootstrap(t, viaURL ? "?approvals=1" : "", []);
    if (!viaURL) f.message({ type: "remote_focus_latest", approvals: true });
    assert.ok(f.element.querySelector(".rc-apv-panel"));
    assert.equal(f.element.querySelector(".rc-apv-card"), null);
    const envelope = request({ conv_id: "target", expires_at: new Date(Date.now() + 86_400_000).toISOString() });
    await f.view.broker.approvals.receive("pc", envelope);
    assert.equal(find(f.element, ".rc-apv-card").dataset.status, "pending_approval");
    await f.put("target"); await f.view.broker.reloadFromStore(); await drain(f.view.broker);
    assert.equal(f.title(), "target");
    assert.ok(f.element.querySelector(".rc-apv-panel"));
    f.view.destroy(); f.view.openApprovals();
    assert.equal(f.element.querySelector(".rc-apv-panel"), null);
  }
});
