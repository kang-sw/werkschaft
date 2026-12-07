import assert from "node:assert/strict";
import test from "node:test";
import type { ConversationView, RemoteChatBroker } from "./broker.ts";
import type { RoomFanoutEligibility } from "./room-sync.ts";
import type { ChatMessage, HostRecord } from "./types.ts";
import { all, contact, documentFixture, find, room, visible } from "./ui-fixture.test.ts";
import type { FixtureNode } from "./ui-fixture.test.ts";
import { createChat } from "./ui-chat.ts";
import { roomStrings } from "./ui-strings-rooms.ts";
import { translator } from "./ui-strings.ts";

const hosts: HostRecord[] = [
  { host_id: "pc", host_name: "Office PC", relay_url: "", is_local: false, status: "paired", last_seq: 0, updated_at: "" },
  { host_id: "lab", host_name: "Lab Box", relay_url: "", is_local: false, status: "paired", last_seq: 0, updated_at: "" },
];
const peer = { ...contact, host_id: "lab", session_reply_id: "peer", session_label: "Peer" };
const data = { contacts: [contact, peer], hosts };
const group = (extra: Partial<ConversationView> = {}): ConversationView => ({ ...room, conv_id: "g", conv_kind: "group", room_title: "Team",
  members: [{ host_id: "pc", session_reply_id: "agent" }, { host_id: "lab", session_reply_id: "peer" }], read_only: false, section: "active", ...extra });
const message = (extra: Partial<ChatMessage>): ChatMessage => ({ event_id: "m1", conv_id: "g", role: "agent", text: "hi", ts: "2026-12-08T01:00:00Z", updated_at: "", receipts: [], ...extra } as ChatMessage);

const autoVisible = (root: FixtureNode) => all(root).some((n) => n.localName === "button" && n.title.startsWith("Auto-Flush") && visible(n));

function mount(locale: string, eligibility: RoomFanoutEligibility) {
  const f = documentFixture(); const calls: [string, string][] = [];
  const state = { eligibility, flushed: 0 };
  const broker = { getRoomFanoutEligibility: () => state.eligibility, getAdapter: () => undefined,
    setRoomFanoutMode: async (id: string, mode: string) => { calls.push([id, mode]); return room; },
    flushPendingGroupReplies: async () => { state.flushed++; } } as unknown as RemoteChatBroker;
  const chat = createChat(f.doc, broker, translator({ locale }), { back() {}, add() {}, run(task) { void task(); } });
  const root = chat.element as unknown as FixtureNode;
  return { ...f, chat, root, calls, state, texts: (selector: string) => root.querySelectorAll(selector).map((n) => n.textContent) };
}

test("pwa room shows browser relay mode and a host-relay toggle only when eligible", () => {
  const m = mount("en", { eligible: true });
  m.chat.update(group({ fanout_mode: "pwa" }), [], data);
  const control = find(m.root, ".rc-room-mode");
  assert.ok(visible(control));
  assert.equal(find(m.root, ".rc-room-mode-label").textContent, "This device relays replies");
  const toggle = find(m.root, ".rc-room-mode-toggle");
  assert.equal(toggle.textContent, "Switch to host relay");
  assert.ok(visible(toggle)); assert.ok(!visible(find(m.root, ".rc-room-mode-note")));
  toggle.click();
  assert.deepEqual(m.calls, [["g", "daemon"]]);
});

test("daemon room shows host relay mode and the toggle switches back to this device", () => {
  const m = mount("en", { eligible: true });
  m.chat.update(group({ fanout_mode: "daemon" }), [], data);
  assert.equal(find(m.root, ".rc-room-mode-label").textContent, "Hosts relay replies");
  assert.equal(find(m.root, ".rc-room-mode").dataset.mode, "daemon");
  const toggle = find(m.root, ".rc-room-mode-toggle");
  assert.equal(toggle.textContent, "Switch to this device");
  toggle.click();
  assert.deepEqual(m.calls, [["g", "pwa"]]);
});

test("ineligible pwa rooms explain each reason with host names and offer no toggle", () => {
  const unsupported = mount("en", { eligible: false, reason: "host_unsupported", hosts: ["lab", "gone"] });
  unsupported.chat.update(group({ fanout_mode: "pwa" }), [], data);
  assert.ok(!visible(find(unsupported.root, ".rc-room-mode-toggle")));
  assert.equal(find(unsupported.root, ".rc-room-mode-note").textContent, "These hosts need agent mesh enabled on an up-to-date daemon: Lab Box, gone");
  assert.ok(visible(find(unsupported.root, ".rc-room-mode-note")));
  const account = mount("en", { eligible: false, reason: "not_account_host", hosts: ["pc"] });
  account.chat.update(group({ fanout_mode: "pwa" }), [], data);
  assert.match(find(account.root, ".rc-room-mode-note").textContent, /^Every host must be paired through the account .*Office PC$/);
  assert.ok(!visible(find(account.root, ".rc-room-mode-toggle")));
});

test("a daemon room that lost eligibility still lets the user switch back and shows the reason", () => {
  const m = mount("en", { eligible: false, reason: "host_unsupported", hosts: ["lab"] });
  m.chat.update(group({ fanout_mode: "daemon" }), [], data);
  assert.ok(visible(find(m.root, ".rc-room-mode-toggle")));
  assert.match(find(m.root, ".rc-room-mode-note").textContent, /Lab Box/);
});

test("read-only rooms disable the toggle and DMs show no mode chrome", () => {
  const m = mount("en", { eligible: true });
  m.chat.update(group({ fanout_mode: "pwa", read_only: true }), [], data);
  assert.ok(find(m.root, ".rc-room-mode-toggle").disabled);
  m.chat.update({ ...room, read_only: false, section: "active" }, [], data);
  assert.ok(!visible(find(m.root, ".rc-room-mode")));
});

test("daemon rooms hide auto-flush and the pending flush prompt while pwa rooms keep them", () => {
  const m = mount("en", { eligible: true });
  const pending = { pending_flush_event_ids: ["e1"] };
  m.chat.update(group({ fanout_mode: "pwa", ...pending }), [], data);
  assert.ok(autoVisible(m.root));
  assert.ok(visible(find(m.root, ".rc-flush-bar")));
  m.chat.update(group({ fanout_mode: "daemon", ...pending }), [], data);
  assert.ok(!autoVisible(m.root));
  assert.ok(!visible(find(m.root, ".rc-flush-bar")));
  const stop = all(m.root).find((n) => n.className === "rc-forward-stop")!;
  assert.ok(visible(stop) && !stop.disabled);
  assert.ok(all(m.root).some((n) => n.className.split(" ").includes("rc-chip-btn") && n.getAttribute("aria-pressed") !== null && visible(n)));
});

test("daemon hop-limit Continue stays visible and calls continueHops", () => {
  const f = documentFixture(); const calls: string[] = [];
  const broker = { getRoomFanoutEligibility: () => ({ eligible: true }), getAdapter: () => undefined, continueHops: async (id: string) => { calls.push(id); } } as unknown as RemoteChatBroker;
  const chat = createChat(f.doc, broker, translator({ locale: "en" }), { back() {}, add() {}, run(task) { void task(); } });
  const root = chat.element as unknown as FixtureNode;
  chat.update(group({ fanout_mode: "daemon", hop_paused: true }), [], data);
  const banner = find(root, ".rc-loop-banner"); assert.ok(visible(banner));
  banner.querySelectorAll("button")[0]!.click();
  assert.deepEqual(calls, ["g"]);
  chat.update(group({ fanout_mode: "daemon", hop_paused: false }), [], data);
  assert.ok(!visible(banner));
});

test("display-only messages show sender attribution and one badge per stop reason", () => {
  const m = mount("en", { eligible: true });
  const cases: [Partial<ChatMessage>, string][] = [
    [{ event_id: "a", stop_reason: "paused", forwarding_stopped: true }, "Forwarding paused"],
    [{ event_id: "b", stop_reason: "hop_limit", forwarding_stopped: true }, "Hop limit reached"],
    [{ event_id: "c", stop_reason: "loop_breaker", forwarding_stopped: true }, "Loop guard stopped forwarding"],
    [{ event_id: "d", stop_reason: "peer_unsupported", skipped_hosts: ["lab", "old"] }, "Not delivered to: lab, old"],
    [{ event_id: "e", stop_reason: "mesh_unavailable", forwarding_stopped: true }, "Agent mesh unavailable"],
    [{ event_id: "f", stop_reason: "", forwarding_stopped: true }, "Forwarding paused"],
    [{ event_id: "g", stop_reason: "" }, ""],
  ];
  const messages = cases.map(([extra], i) => message({ ts: `2026-12-08T01:00:0${i}Z`, display_only: true, sender_label: "Remote Agent", ...extra }));
  m.chat.update(group({ fanout_mode: "daemon" }), messages, data);
  const rows = m.root.querySelectorAll(".rc-msg-row");
  assert.equal(rows.length, cases.length);
  cases.forEach(([, badge], i) => {
    const row = rows[i]!; const found = row.querySelector(".rc-msg-badge");
    assert.equal(found?.textContent ?? "", badge);
    assert.match(row.dataset.meta!, /^Remote Agent · /);
  });
  m.chat.update(group({ fanout_mode: "daemon" }), messages, data);
  assert.equal(m.root.querySelectorAll(".rc-msg-badge").length, 6);
  m.chat.update(group({ fanout_mode: "daemon" }), messages.map((x) => ({ ...x, stop_reason: "" as const, forwarding_stopped: false })), data);
  assert.equal(m.root.querySelectorAll(".rc-msg-badge").length, 0);
});

test("display-only messages without a sender label fall back to the session label", () => {
  const m = mount("en", { eligible: true });
  m.chat.update(group({ fanout_mode: "daemon" }), [message({ display_only: true, host_id: "pc", session_reply_id: "agent" })], data);
  assert.match(find(m.root, ".rc-msg-row").dataset.meta!, /^Research · /);
});

test("gap markers render a localized centered notice with no sender meta", () => {
  for (const [locale, text] of [["en", "Earlier messages are unavailable on this device"], ["ko", "이 기기에서 이전 메시지를 볼 수 없습니다"], ["ja", "このデバイスでは以前のメッセージを表示できません"]] as const) {
    const m = mount(locale, { eligible: true });
    m.chat.update(group({ fanout_mode: "daemon" }), [message({ event_id: "gap", role: "system", marker: "gap", text: "", display_only: true, host_id: "lab" })], data);
    const row = find(m.root, ".rc-msg-gap");
    assert.equal(row.textContent, text);
    assert.equal(row.dataset.meta, "");
    assert.ok(row.className.split(" ").includes("rc-msg-system"));
  }
});

test("every room string exists for all 11 locales with no Korean leaking into non-Korean locales", () => {
  const locales = ["ko", "en", "de", "es", "fr", "it", "ja", "pt-br", "ru", "zh-hans", "zh-hant"];
  assert.deepEqual(Object.keys(roomStrings).sort(), [...locales].sort());
  const keys = roomStrings.ko!;
  for (const locale of locales) {
    const values = roomStrings[locale]!; const t = translator({ locale });
    assert.equal(values.length, keys.length, locale);
    keys.forEach((key, i) => {
      assert.ok(values[i]!.trim(), `${locale}: ${key}`);
      assert.equal(t(key), values[i], `${locale}: ${key}`);
      assert.equal(values[i]!.includes("{0}"), key.includes("{0}"), `${locale} placeholder: ${key}`);
      if (locale !== "ko") assert.doesNotMatch(values[i]!, /[가-힯]/u, `${locale}: ${key}`);
      if (locale !== "ko" && locale !== "en") assert.notEqual(values[i], roomStrings.en![i], `${locale} is an English copy: ${key}`);
    });
  }
});
