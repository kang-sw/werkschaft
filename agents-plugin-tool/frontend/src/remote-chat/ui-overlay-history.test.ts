import assert from "node:assert/strict";
import test from "node:test";
import { getEventListeners } from "node:events";
import { bootstrapMobileRemoteChat } from "../remote-chat.ts";
import { createOverlayHistory } from "./ui-overlay-history.ts";
import { MemoryStore } from "./storage.ts";
import { mounted, orderedHistory, localServe } from "./overlay-invalidation-fixture.test.ts";
import { documentFixture, contact, room, find, labeled, drain } from "./ui-fixture.test.ts";

for (const wide of [false, true]) {
  test(`mounted ${wide ? "tablet" : "phone"} Back closes all three surfaces in LIFO order`, async t => {
    const local = localServe(t);
    const f = await mounted(t, "mobile", wide, { capabilities: { serve: true }, localAdapter: local.adapter });
    f.view.focusConversation("room");
    find(f.element, ".rc-room-trigger").click();
    const info = find(f.element, ".rc-room-panel-backdrop"); assert.equal(info.hidden, false);
    labeled(f.element, "PC 추가").click();
    const shared = find(f.element, ".rc-modal-card");
    labeled(f.element, "Cloudflare Worker 삭제").click();
    const worker = f.element.querySelectorAll(".rc-modal-card").at(-1)!;
    assert.equal(worker.getAttribute("aria-label"), "Cloudflare Worker 삭제");
    assert.equal(f.history.active().length, wide ? 4 : 5);
    f.history.history.back();
    assert.equal(worker.isConnected, true, "back is asynchronous");
    await f.history.settle();
    assert.equal(worker.isConnected, false); assert.equal(shared.isConnected, true); assert.equal(info.hidden, false);
    assert.equal(find(f.element, ".rc-shell").dataset.pane, "chat");
    f.history.history.back(); await f.history.settle();
    assert.equal(shared.isConnected, false); assert.equal(info.hidden, false);
    f.history.history.back(); await f.history.settle();
    assert.equal(info.hidden, true); assert.equal(find(f.element, ".rc-shell").dataset.pane, "chat");
    if (!wide) {
      f.history.history.back(); await f.history.settle();
      assert.equal(find(f.element, ".rc-shell").dataset.pane, "list");
    } else assert.deepEqual(f.history.active(), [{ rcView: "list" }], "tablet overlays do not create pane history");
  });
}

test("desktop mounted overlays remain usable without history registrations or pane entries", async t => {
  const local = localServe(t), f = await mounted(t, "desktop", false, { localAdapter: local.adapter });
  f.view.focusConversation("room"); find(f.element, ".rc-room-trigger").click();
  labeled(f.element, "PC 추가").click(); labeled(f.element, "Cloudflare Worker 삭제").click();
  assert.equal(f.element.querySelectorAll(".rc-modal-card").length, 2);
  assert.equal(getEventListeners(f.raw.defaultView, "popstate").length, 0);
  assert.equal(f.history.backs, 0); assert.deepEqual(f.history.entries, [{ rcView: "list" }]);
  f.view.destroy(); assert.equal(f.history.backs, 0);
});

test("mounted UI close, rapid reopen and multiple closes reconcile stacked asynchronous pops", async t => {
  const f = await mounted(t); f.view.focusConversation("room");
  find(f.element, ".rc-room-trigger").click(); labeled(f.element, "PC 추가").click();
  labeled(find(f.element, ".rc-modal-card"), "닫기").click();
  assert.equal(f.history.pending, 1);
  labeled(f.element, "PC 추가").click();
  const reopened = find(f.element, ".rc-modal-card");
  labeled(find(f.element, ".rc-room-panel"), "닫기").click();
  assert.equal(find(f.element, ".rc-room-panel-backdrop").hidden, true);
  assert.equal(reopened.isConnected, true);
  await f.history.settle();
  assert.equal(reopened.isConnected, true); assert.equal(f.history.active().length, 3);
  f.history.history.back(); await f.history.settle();
  assert.equal(reopened.isConnected, false);
  assert.deepEqual(f.history.active(), [{ rcView: "list" }, { rcView: "chat", roomId: "room" }]);
  f.history.history.back(); await f.history.settle();
  assert.equal(find(f.element, ".rc-shell").dataset.pane, "list");
});

test("mounted picker close then create/select finishes on [list, chat] before Back", async t => {
  const f = await mounted(t);
  labeled(f.element, "+ 새 단톡방").click();
  let card = find(f.element, ".rc-modal-card");
  labeled(card, "닫기").click(); await f.history.settle();
  assert.deepEqual(f.history.active(), [{ rcView: "list" }]);
  labeled(f.element, "+ 새 단톡방").click(); card = find(f.element, ".rc-modal-card");
  const pick = find(card, ".rc-modal-pick").querySelector("input")!; pick.checked = true;
  labeled(card, "단톡방 생성").click(); await drain(f.broker);
  assert.equal(card.isConnected, false); assert.equal(f.history.pending, 1);
  await f.history.settle();
  const selected = f.broker.listConversations().find(c => c.conv_id !== "room" && c.conv_id !== "other")!;
  assert.ok(selected);
  assert.deepEqual(f.history.active(), [{ rcView: "list" }, { rcView: "chat", roomId: selected.conv_id }]);
  assert.equal(find(f.element, ".rc-shell").dataset.pane, "chat");
  f.history.history.back(); await f.history.settle();
  assert.equal(find(f.element, ".rc-shell").dataset.pane, "list");
});

test("select during multiple UI closes replaces the selected chat only after overlay traversals", async t => {
  const f = await mounted(t); f.view.focusConversation("room");
  find(f.element, ".rc-room-trigger").click(); labeled(f.element, "PC 추가").click();
  labeled(find(f.element, ".rc-modal-card"), "닫기").click();
  labeled(find(f.element, ".rc-room-panel"), "닫기").click();
  f.view.focusConversation("other");
  assert.equal(f.history.pending, 1);
  await f.history.settle();
  assert.deepEqual(f.history.active(), [{ rcView: "list" }, { rcView: "chat", roomId: "other" }]);
  f.history.history.back(); await f.history.settle();
  assert.equal(find(f.element, ".rc-shell").dataset.pane, "list");
});

test("mounted notification routing closes overlays and retains approvals above the selected chat", async t => {
  const dom = documentFixture(), h = orderedHistory(dom.doc.defaultView!), store = new MemoryStore();
  await store.putHost({ host_id: "pc", host_name: "PC", relay_url: "", is_local: false, status: "unpaired", last_seq: 0, updated_at: "" });
  await store.putContact(contact);
  for (const id of ["room", "other"]) await store.putConversation({ ...room, conv_id: id, room_title: id });
  const sw = new EventTarget(); Object.assign(dom.raw.defaultView.navigator, { serviceWorker: sw });
  const element = dom.raw.createElement("main"); dom.raw.body.append(element);
  const view = await bootstrapMobileRemoteChat(element as unknown as HTMLElement, { store,
    pushController: { isEnabled: () => false, enable: async () => {}, disable: async () => {} } });
  t.after(() => view.destroy()); await drain(view.broker);
  view.focusConversation("room"); labeled(element, "PC 추가").click();
  const message = (approvals: boolean) => sw.dispatchEvent(Object.assign(new Event("message"),
    { data: { type: "remote_focus_latest", conv_id: "other", approvals } }));
  message(false); await drain(view.broker); await h.settle();
  assert.equal(element.querySelector(".rc-modal-card"), null);
  assert.deepEqual(h.active(), [{ rcView: "list" }, { rcView: "chat", roomId: "other" }]);
  view.focusConversation("room"); view.openApprovals();
  const panel = find(element, ".rc-apv-panel");
  message(false); await drain(view.broker); await h.settle();
  assert.equal(panel.isConnected, true);
  assert.equal((h.history.state as { roomId: string }).roomId, "other");
  h.history.back(); await h.settle();
  assert.equal(element.querySelector(".rc-apv-panel"), null);
  assert.equal(find(element, ".rc-shell").dataset.pane, "chat");
  assert.deepEqual(h.active(), [{ rcView: "list" }, { rcView: "chat", roomId: "other" }]);
  h.history.back(); await h.settle();
  assert.equal(find(element, ".rc-shell").dataset.pane, "list");
  view.destroy(); assert.equal(getEventListeners(sw, "message").length, 0);
});

test("stale Forward cannot reopen a disposed modal or consume the following chat Back", async t => {
  const f = await mounted(t); f.view.focusConversation("room"); labeled(f.element, "PC 추가").click();
  f.history.history.back(); await f.history.settle();
  f.history.history.forward(); await f.history.settle();
  assert.equal(f.element.querySelector(".rc-modal-card"), null);
  assert.equal(f.history.index, 1);
  f.history.history.back(); await f.history.settle();
  assert.equal(find(f.element, ".rc-shell").dataset.pane, "list");
});

for (const startWide of [false, true]) {
  test(`resize across phone breakpoint under open overlay, starting wide=${startWide}`, async t => {
    const f = await mounted(t, "mobile", startWide); f.view.focusConversation("room");
    labeled(f.element, "PC 추가").click();
    const card = find(f.element, ".rc-modal-card");
    f.media.change(!startWide);
    assert.equal(card.isConnected, true);
    f.history.history.back(); await f.history.settle();
    assert.equal(card.isConnected, false); assert.equal(find(f.element, ".rc-shell").dataset.pane, "chat");
    f.view.focusConversation("other"); await f.history.settle();
    assert.equal(f.history.active().length, 2);
    if (startWide) {
      f.history.history.back(); await f.history.settle();
      assert.equal(find(f.element, ".rc-shell").dataset.pane, "list");
    }
  });
}

test("destroy with stacked open overlays and pending pop removes listeners and never navigates", async t => {
  const f = await mounted(t); f.view.focusConversation("room");
  find(f.element, ".rc-room-trigger").click(); labeled(f.element, "PC 추가").click();
  labeled(find(f.element, ".rc-modal-card"), "닫기").click();
  labeled(f.element, "PC 추가").click();
  assert.equal(getEventListeners(f.raw.defaultView, "popstate").length, 1);
  assert.equal(getEventListeners(f.doc, "keydown").length, 1);
  const backs = f.history.backs;
  f.view.destroy(); f.view.destroy();
  assert.equal(f.history.backs, backs);
  for (const [target, event] of [[f.raw.defaultView, "popstate"], [f.doc, "keydown"], [f.media, "change"]] as const)
    assert.equal(getEventListeners(target, event).length, 0, event);
  await f.history.settle();
  assert.equal(f.element.children.length, 0); assert.equal(f.history.backs, backs);
});

test("denied history traversal retires history once and preserves direct navigation", () => {
  const dom = documentFixture(); let state: unknown = null, calls = 0;
  const panes: (string | undefined)[] = [];
  Object.assign(dom.raw.defaultView, { history: {
    get state() { return state; },
    pushState(next: unknown) { state = next; }, replaceState(next: unknown) { state = next; },
    back() {
      if (++calls === 4) state = null; // Finite guard makes the old synchronous spin observable.
      throw new DOMException("denied", "SecurityError");
    },
  } });
  const controller = createOverlayHistory(dom.doc.defaultView, { enabled: true, paneEnabled: () => true, onPane: id => panes.push(id) });
  controller.select("room"); const release = controller.register(() => {}); release();
  assert.equal(calls, 1);
  controller.select("other"); controller.back();
  assert.deepEqual(panes, [undefined]); assert.equal(calls, 1);
  let closed = false; controller.register(() => { closed = true; }); controller.back();
  assert.equal(closed, true); controller.destroy();
  assert.equal(getEventListeners(dom.raw.defaultView, "popstate").length, 0);
});
