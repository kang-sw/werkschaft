import assert from "node:assert/strict";
import test from "node:test";
import type { ConversationView, RemoteChatBroker } from "./broker.ts";
import type { PushPreviewMode } from "./types.ts";
import { all, contact, documentFixture, drain, find, fixture, room, visible } from "./ui-fixture.test.ts";
import type { FixtureNode } from "./ui-fixture.test.ts";
import { createChat, createConversationList } from "./ui-chat.ts";
import { createPushPreviewSelector } from "./ui-push-preview.ts";
import { pushStrings } from "./ui-strings-push.ts";
import { translator } from "./ui-strings.ts";

const hosts = [{ host_id: "pc", host_name: "Office PC", relay_url: "", is_local: false, status: "paired" as const, last_seq: 0, updated_at: "" }];
const data = { contacts: [contact], hosts };
const dm = (extra: Partial<ConversationView> = {}): ConversationView => ({ ...room, read_only: false, section: "active", ...extra });
const group = (extra: Partial<ConversationView> = {}): ConversationView => dm({ conv_id: "g", conv_kind: "group", room_title: "Team",
  members: [{ host_id: "pc", session_reply_id: "agent" }, { host_id: "lab", session_reply_id: "peer" }], ...extra });

function mountChat(locale: string) {
  const f = documentFixture(); const pushed: [string, boolean][] = []; const forwarded: [string, boolean][] = []; let synced = 0;
  const broker = { getRoomFanoutEligibility: () => ({ eligible: false }), getAdapter: () => undefined,
    setPushMuted: async (id: string, muted: boolean) => { pushed.push([id, muted]); }, syncPushPrefs: async () => { synced++; },
    setMuted: async (id: string, muted: boolean) => { forwarded.push([id, muted]); } } as unknown as RemoteChatBroker;
  const chat = createChat(f.doc, broker, translator({ locale }), { back() {}, add() {}, run(task) { void task(); } });
  const root = chat.element as unknown as FixtureNode;
  const byLabel = (label: string) => all(root).find((n) => n.localName === "button" && n.getAttribute("aria-label") === label);
  return { ...f, chat, root, pushed, forwarded, synced: () => synced, byLabel };
}

for (const [name, make] of [["1:1", dm], ["group", group]] as const) {
  test(`${name} room header has a notification mute toggle distinct from forwarding mute`, async () => {
    const m = mountChat("ko");
    m.chat.update(make(), [], data);
    const push = m.byLabel("알림 음소거")!; const forward = m.byLabel("음소거")!;
    assert.ok(push && forward && push !== forward);
    assert.ok(visible(push)); assert.equal(push.title, "알림 음소거");
    assert.equal(push.getAttribute("aria-pressed"), "false");
    assert.equal(forward.getAttribute("aria-pressed"), "false");
    push.click(); await new Promise<void>((resolve) => setImmediate(resolve));
    assert.deepEqual(m.pushed, [[make().conv_id, true]]); assert.equal(m.synced(), 1); assert.deepEqual(m.forwarded, []);
    m.chat.update(make({ push_muted: true }), [], data);
    const restored = m.byLabel("알림 음소거 해제")!;
    assert.equal(restored, push); assert.equal(restored.getAttribute("aria-pressed"), "true");
    assert.equal(m.byLabel("음소거")!.getAttribute("aria-pressed"), "false");
    restored.click(); await new Promise<void>((resolve) => setImmediate(resolve));
    assert.deepEqual(m.pushed.at(-1), [make().conv_id, false]);
  });
}

test("toggle labels are localized for English", () => {
  const m = mountChat("en");
  m.chat.update(dm(), [], data);
  assert.ok(m.byLabel("Mute notifications"));
  m.chat.update(dm({ push_muted: true }), [], data);
  assert.equal(m.byLabel("Unmute notifications")?.getAttribute("aria-pressed"), "true");
});

test("conversation list marks push-muted rooms with a labeled glyph and leaves others unmarked", () => {
  const f = documentFixture();
  const broker = { listContacts: () => [contact], getUnreadCount: () => 0 } as unknown as RemoteChatBroker;
  const list = createConversationList(f.doc, broker, translator({ locale: "en" }), () => {});
  const root = list.element as unknown as FixtureNode;
  list.update([dm({ push_muted: true }), group()], undefined, data, new Map());
  const marks = root.querySelectorAll(".rc-conv-muted");
  assert.equal(marks.length, 2);
  const shown = marks.filter(visible);
  assert.equal(shown.length, 1);
  assert.equal(shown[0]!.getAttribute("aria-label"), "Notifications muted");
  assert.equal(shown[0]!.getAttribute("role"), "img");
  list.update([dm(), group()], undefined, data, new Map());
  assert.equal(root.querySelectorAll(".rc-conv-muted").filter(visible).length, 0);
});

test("preview selector starts from stored prefs and persists a change through setPushPreviewMode", async () => {
  const f = documentFixture(); const saved: PushPreviewMode[] = []; let synced = 0;
  const broker = { getPushPrefs: async () => ({ preview_mode: "sender_only" as PushPreviewMode }),
    putPushPrefs: async (prefs: { preview_mode: PushPreviewMode }) => { saved.push(prefs.preview_mode); },
    syncPushPrefs: async () => { synced++; } } as unknown as RemoteChatBroker;
  const selector = createPushPreviewSelector(f.doc, broker, translator({ locale: "en" }), (task) => { void task(); });
  const root = selector.element as unknown as FixtureNode;
  await new Promise<void>((resolve) => setImmediate(resolve));
  const checked = () => root.querySelectorAll("button").filter((n) => n.getAttribute("aria-checked") === "true").map((n) => n.dataset.mode);
  assert.deepEqual(checked(), ["sender_only"]);
  assert.equal(root.getAttribute("role"), "radiogroup");
  assert.deepEqual(root.querySelectorAll("button").map((n) => n.querySelector("strong")!.textContent), ["Full preview", "Sender only", "Hidden"]);
  assert.ok(root.querySelectorAll(".rc-push-option-desc").every((n) => n.textContent.length > 10));
  find(root, 'button[data-mode="generic"]').click();
  await new Promise<void>((resolve) => setImmediate(resolve));
  assert.deepEqual(saved, ["generic"]); assert.equal(synced, 1); assert.deepEqual(checked(), ["generic"]);
});

test("a failed save restores the stored mode and reports the error", async () => {
  const f = documentFixture(); const errors: unknown[] = [];
  const broker = { getPushPrefs: async () => ({ preview_mode: "full" as PushPreviewMode }),
    putPushPrefs: async () => { throw new Error("disk full"); }, syncPushPrefs: async () => {} } as unknown as RemoteChatBroker;
  const selector = createPushPreviewSelector(f.doc, broker, translator({ locale: "en" }), (task) => { void task().catch((e) => errors.push(e)); });
  const root = selector.element as unknown as FixtureNode;
  await new Promise<void>((resolve) => setImmediate(resolve));
  find(root, 'button[data-mode="generic"]').click();
  await new Promise<void>((resolve) => setImmediate(resolve));
  assert.equal(errors.length, 1);
  assert.equal(find(root, 'button[aria-checked="true"]').dataset.mode, "full");
});

test("a connected sync failure after persist keeps the persisted mode and surfaces the error in UI paths", async () => {
  const f = documentFixture(); const errors: unknown[] = []; let stored: PushPreviewMode = "full";
  const broker = { getPushPrefs: async () => ({ preview_mode: stored }),
    putPushPrefs: async (prefs: { preview_mode: PushPreviewMode }) => { stored = prefs.preview_mode; },
    syncPushPrefs: async () => { throw new Error("offline"); } } as unknown as RemoteChatBroker;
  const selector = createPushPreviewSelector(f.doc, broker, translator({ locale: "en" }), (task) => { void task().catch((e) => errors.push(e)); });
  const root = selector.element as unknown as FixtureNode;
  await new Promise<void>((resolve) => setImmediate(resolve));
  find(root, 'button[data-mode="generic"]').click();
  await new Promise<void>((resolve) => setImmediate(resolve));
  assert.equal(stored, "generic");
  assert.equal(errors.length, 1);
  assert.equal(find(root, 'button[aria-checked="true"]').dataset.mode, "generic");

  const chatErrors: unknown[] = [];
  const chatBroker = { getRoomFanoutEligibility: () => ({ eligible: false }), getAdapter: () => undefined,
    setPushMuted: async () => {}, syncPushPrefs: async () => { throw new Error("offline"); } } as unknown as RemoteChatBroker;
  const chat = createChat(f.doc, chatBroker, translator({ locale: "en" }), {
    back() {}, add() {}, run(task) { void task().catch((e) => chatErrors.push(e)); },
  });
  chat.update(dm(), [], data);
  all(chat.element as unknown as FixtureNode).find((n) => n.localName === "button" && n.getAttribute("aria-label") === "Mute notifications")!.click();
  await new Promise<void>((resolve) => setImmediate(resolve));
  assert.equal(chatErrors.length, 1);
});

test("mobile Settings push card shows the selector defaulting to full and saving to the store", async (t) => {
  const f = await fixture(t, "mobile", false, { locale: "en" });
  f.view.openTab("settings");
  const selector = find(f.element, ".rc-push-preview");
  assert.ok(visible(selector));
  assert.equal(find(selector, 'button[aria-checked="true"]').dataset.mode, "full");
  find(selector, 'button[data-mode="sender_only"]').click();
  await drain(f.broker);
  assert.equal((await f.broker.getPushPrefs()).preview_mode, "sender_only");
  assert.equal(find(selector, 'button[aria-checked="true"]').dataset.mode, "sender_only");
});

test("every push string exists for all 11 locales without Korean leakage or English copies", () => {
  const locales = ["ko", "en", "de", "es", "fr", "it", "ja", "pt-br", "ru", "zh-hans", "zh-hant"];
  assert.deepEqual(Object.keys(pushStrings).sort(), [...locales].sort());
  const keys = pushStrings.ko!;
  for (const locale of locales) {
    const values = pushStrings[locale]!; const t = translator({ locale });
    assert.equal(values.length, keys.length, locale);
    keys.forEach((key, i) => {
      assert.ok(values[i]!.trim(), `${locale}: ${key}`);
      assert.equal(t(key), values[i], `${locale}: ${key}`);
      if (locale !== "ko") assert.doesNotMatch(values[i]!, /[가-힯]/u, `${locale}: ${key}`);
      if (locale !== "ko" && locale !== "en") assert.notEqual(values[i], pushStrings.en![i], `${locale} is an English copy: ${key}`);
    });
  }
});
