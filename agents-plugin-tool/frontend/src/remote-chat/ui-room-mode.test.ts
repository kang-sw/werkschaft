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
import { css } from "./ui-styles.ts";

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
  assert.ok(!visible(control));
  find(m.root, ".rc-room-trigger").click();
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
  find(unsupported.root, ".rc-room-status").click();
  assert.ok(visible(find(unsupported.root, ".rc-room-mode-note")));
  const account = mount("en", { eligible: false, reason: "not_account_host", hosts: ["pc"] });
  account.chat.update(group({ fanout_mode: "pwa" }), [], data);
  assert.match(find(account.root, ".rc-room-mode-note").textContent, /^Every host must be paired through the account .*Office PC$/);
  assert.ok(!visible(find(account.root, ".rc-room-mode-toggle")));
});

test("a daemon room that lost eligibility still lets the user switch back and shows the reason", () => {
  const m = mount("en", { eligible: false, reason: "host_unsupported", hosts: ["lab"] });
  m.chat.update(group({ fanout_mode: "daemon" }), [], data);
  find(m.root, ".rc-room-status").click();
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
  find(m.root, ".rc-room-trigger").click();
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

test("group agent bubbles show the full session path above the sender line, including display-only room sync", () => {
  const m = mount("en", { eligible: true });
  const local: HostRecord = { host_id: "me", host_name: "MacBook", relay_url: "", is_local: true, status: "local", last_seq: 0, updated_at: "" };
  const wt = { ...contact, host_id: "me", session_reply_id: "wt", session_label: "Worker", workspace_name: "devenv", dir_name: "agent-zesty", branch_name: "impl/x", is_root: false };
  const d = { contacts: [contact, peer, wt], hosts: [...hosts, local] };
  const msgs = [
    message({ event_id: "r", display_only: true, sender_label: "메인", host_id: "pc", session_reply_id: "agent", ts: "2026-12-08T01:00:00Z" }),
    message({ event_id: "l", display_only: true, sender_label: "메인", host_id: "me", session_reply_id: "wt", ts: "2026-12-08T01:00:01Z" }),
    message({ event_id: "x", display_only: true, sender_label: "Ghost", host_id: "lab", session_reply_id: "gone", ts: "2026-12-08T01:00:02Z" }),
    message({ event_id: "n", display_only: true, sender_label: "Nobody", ts: "2026-12-08T01:00:03Z" }),
    message({ event_id: "h", role: "human", ts: "2026-12-08T01:00:04Z" }),
  ];
  m.chat.update(group({ fanout_mode: "daemon" }), msgs, d);
  const rows = m.root.querySelectorAll(".rc-msg-row");
  const path = (i: number) => rows[i]!.querySelector(".rc-msg-path");
  assert.equal(path(0)?.textContent, "Office PC / project / develop");
  assert.equal(rows[0]!.dataset.path, "Office PC / project / develop");
  assert.match(rows[0]!.dataset.meta!, /^Research · /);
  assert.equal(path(1)?.textContent, "MacBook / devenv / impl/x (agent-zesty)");
  assert.match(rows[1]!.dataset.meta!, /^Worker · /);
  assert.equal(path(2)?.textContent, "Lab Box");
  assert.match(rows[2]!.dataset.meta!, /^Ghost · /);
  assert.ok(path(3)!.hidden); assert.equal(rows[3]!.dataset.path, "");
  assert.ok(path(4)!.hidden); assert.match(rows[4]!.dataset.meta!, /^나|^Me|^You/);
  assert.ok(!rows[0]!.getAttribute("aria-label")!.startsWith("\n"));
  assert.match(rows[0]!.getAttribute("aria-label")!, /^Office PC \/ project \/ develop\nResearch · /);
  m.chat.update(group({ fanout_mode: "daemon" }), msgs, d);
  assert.equal(m.root.querySelectorAll(".rc-msg-path").filter((n) => !n.hidden).length, 3);
});

test("message body text stays in the bubble apart from head and receipt, and the head/receipt are unselectable", () => {
  const m = mount("en", { eligible: true });
  const d = { contacts: [contact, peer], hosts };
  m.chat.update(group({ fanout_mode: "daemon" }), [message({ event_id: "b", host_id: "pc", session_reply_id: "agent", text: "plain body" })], d);
  const row = find(m.root, ".rc-msg-row");
  assert.equal(find(row, ".rc-msg-bubble").textContent, "plain body");
  assert.equal(find(row, ".rc-msg-path").textContent, "Office PC / project / develop");
  assert.ok(find(row, ".rc-msg-head").getAttribute("aria-hidden") === "true" && find(row, ".rc-msg-receipt").getAttribute("aria-hidden") === "true");
  assert.ok(!find(row, ".rc-msg-bubble").textContent.includes("Office PC"));
  const none = (selector: string) => new RegExp(`${selector.replace(/\./g, "\\.")}\\s*(?:,[^{]*)?\\{[^}]*user-select:none`).test(css);
  assert.ok(none(".rc-msg-head")); assert.ok(none(".rc-msg-receipt"));
});

test("keyed re-render of one event id moves across text, markdown, badges and path presence", () => {
  const m = mount("en", { eligible: true });
  const base = { event_id: "k", host_id: "pc", session_reply_id: "agent", display_only: true, sender_label: "메인" };
  const render = (extra: Partial<ChatMessage>, d = data) => { m.chat.update(group({ fanout_mode: "daemon" }), [message({ ...base, ...extra })], d); return find(m.root, ".rc-msg-row"); };
  let row = render({ text: "plain" }, { contacts: [], hosts });
  const first = row;
  assert.equal(find(row, ".rc-msg-bubble").textContent, "plain"); assert.equal(find(row, ".rc-msg-path").textContent, "Office PC");
  row = render({ text: "**bold** md", stop_reason: "hop_limit", forwarding_stopped: true }, data);
  assert.equal(row, first);
  assert.equal(find(row, ".rc-msg-path").textContent, "Office PC / project / develop");
  assert.equal(row.querySelectorAll(".rc-msg-badge").length, 1);
  assert.ok(!find(row, ".rc-msg-path").hidden);
  row = render({ text: "plain again" }, { contacts: [], hosts: [] });
  assert.equal(find(row, ".rc-msg-bubble").textContent, "plain again");
  assert.equal(row.querySelectorAll(".rc-msg-badge").length, 0);
  assert.ok(find(row, ".rc-msg-path").hidden); assert.equal(row.dataset.path, "");
  assert.equal(m.root.querySelectorAll(".rc-msg-row").length, 1);
});

test("1:1 DM bubbles render no session path line", () => {
  const m = mount("en", { eligible: true });
  m.chat.update({ ...room, read_only: false, section: "active" }, [message({ conv_id: "room", host_id: "pc", session_reply_id: "agent" }), message({ event_id: "h", role: "human" })], data);
  assert.equal(m.root.querySelectorAll(".rc-msg-path").filter((n) => !n.hidden).length, 0);
  assert.equal(find(m.root, ".rc-msg-row").dataset.path, "");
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

test("slim group panel starts collapsed, prioritizes status, dismisses and isolates DMs", () => {
  const m = mount("en", { eligible: false, reason: "not_account_host", hosts: ["pc"] });
  const panel = find(m.root, ".rc-room-panel-backdrop");
  const trigger = find(m.root, ".rc-room-trigger"), status = find(m.root, ".rc-room-status");
  m.chat.update(group(), [], data);
  for (const selector of [".rc-member-bar", ".rc-room-mode-note", ".rc-forward-controls"]) assert.ok(!visible(find(m.root, selector)));
  assert.equal(panel.hidden, true);
  assert.equal(status.dataset.state, "pwa"); assert.equal(status.dataset.warning, "true");
  for (const [extra, expected] of [
    [{ fanout_mode: "daemon" }, "daemon"],
    [{ fanout_mode: "daemon", hop_unlimited: true }, "unlimited"],
    [{ forwarding_stopped: true, hop_unlimited: true }, "stopped"],
  ] as const) {
    m.chat.update(group(extra), [], data); assert.equal(status.dataset.state, expected);
  }
  status.click(); assert.ok(visible(panel)); assert.equal(trigger.getAttribute("aria-expanded"), "true");
  trigger.click(); assert.ok(!visible(panel));
  trigger.click();
  m.chat.input.focus();
  m.doc.dispatchEvent(Object.assign(new Event("keydown"), { key: "Escape" }));
  assert.ok(!visible(panel));
  status.click(); panel.click(); assert.ok(!visible(panel));
  m.chat.update(group({ pending_flush_event_ids: ["one"], auto_flush: true }), [], data);
  assert.ok(!visible(find(m.root, ".rc-flush-bar")));
  m.chat.update(group({ fanout_mode: "daemon", pending_flush_event_ids: ["one"] }), [], data);
  assert.ok(!visible(find(m.root, ".rc-flush-bar")));
  status.click();
  m.chat.update({ ...room, read_only: false, section: "active" }, [], data);
  assert.ok(!visible(panel)); assert.ok(!visible(status)); assert.ok(!visible(trigger));
  m.chat.destroy();
});

test("unified panel dispatches member, HOP, stop/resume and add actions", () => {
  const f = documentFixture(); const calls: unknown[][] = [];
  const broker = {
    getRoomFanoutEligibility: () => ({ eligible: true }), getAdapter: () => undefined,
    removeMemberFromConversation: async (...args: unknown[]) => { calls.push(["remove", ...args]); },
    setUnlimitedHops: async (...args: unknown[]) => { calls.push(["unlimited", ...args]); },
    setForwardingStopped: async (...args: unknown[]) => { calls.push(["stop", ...args]); },
  } as unknown as RemoteChatBroker;
  const chat = createChat(f.doc, broker, translator({ locale: "en" }), {
    back() {}, add(id) { calls.push(["add", id]); }, run(task) { void task(); },
  });
  const root = chat.element as unknown as FixtureNode;
  chat.update(group(), [], data); find(root, ".rc-room-trigger").click();
  const panel = find(root, ".rc-room-panel");
  find(panel, ".rc-member-remove").click();
  find(panel, ".rc-chip-btn").click();
  find(root, ".rc-room-trigger").click();
  assert.ok(visible(panel));
  find(panel, ".rc-forward-controls").querySelectorAll("button")[0]!.click();
  find(panel, ".rc-forward-stop").click();
  assert.deepEqual(calls[0], ["remove", "g", group().members[0]]);
  assert.deepEqual(calls.slice(1), [["add", "g"], ["unlimited", "g", true], ["stop", "g", true]]);
  chat.update(group({ forwarding_stopped: true, hop_unlimited: true }), [], data);
  assert.ok(visible(panel));
  find(panel, ".rc-forward-stop").click();
  find(panel, ".rc-forward-controls").querySelectorAll("button")[0]!.click();
  assert.deepEqual(calls.slice(-2), [["stop", "g", false], ["unlimited", "g", false]]);
  chat.destroy();
});

test("panel document Escape listener is scoped to open lifetime and cleaned on switch/destroy", (t) => {
  const m = mount("en", { eligible: true });
  const add = t.mock.method(m.doc, "addEventListener");
  const remove = t.mock.method(m.doc, "removeEventListener");
  m.chat.update(group(), [], data);
  const trigger = find(m.root, ".rc-room-trigger");
  assert.equal(add.mock.callCount(), 0);
  const removed = () => {
    assert.equal(remove.mock.calls.at(-1)!.arguments[1], add.mock.calls.at(-1)!.arguments[1]);
    assert.ok(!visible(find(m.root, ".rc-room-panel")));
  };
  trigger.click();
  assert.equal(add.mock.callCount(), 1);
  const before = remove.mock.callCount();
  m.chat.input.focus();
  m.doc.dispatchEvent(Object.assign(new Event("keydown"), { key: "Escape" }));
  assert.equal(remove.mock.callCount(), before + 1); removed();
  trigger.click();
  m.chat.update(group({ conv_id: "other" }), [], data); removed();
  trigger.click();
  m.chat.destroy(); removed();
  assert.equal(add.mock.calls.filter(c => c.arguments[0] === "keydown").length, 3);
});


test("Room Info close restores More focus once and DM refreshes preserve composer focus", () => {
  const f = documentFixture();
  const broker = { getRoomFanoutEligibility: () => ({ eligible: true }), getAdapter: () => undefined } as unknown as RemoteChatBroker;
  let openRoomInfo: (() => void) | undefined;
  const chat = createChat(f.doc, broker, translator({ locale: "en" }), {
    back() {}, add() {}, run(task) { void task(); },
    options(_id, roomInfo) { openRoomInfo = roomInfo; },
  });
  f.doc.body.append(chat.element);
  const root = chat.element as unknown as FixtureNode;
  chat.update(group(), [], data);
  const more = find(root, ".rc-chat-more");
  more.focus(); more.click();
  assert.ok(openRoomInfo);
  // The options modal restores focus to More before invoking Room Info.
  openRoomInfo();
  assert.equal(f.raw.activeElement, find(root, ".rc-room-panel"));
  const close = find(root, ".rc-room-close");
  close.click();
  assert.equal(f.raw.activeElement, more);
  chat.input.focus();
  close.click();
  assert.equal(f.doc.activeElement, chat.input);
  const dm = { ...room, read_only: false, section: "active" as const };
  chat.update(dm, [], data);
  assert.equal(f.doc.activeElement, chat.input);
  chat.input.value = "draft in progress";
  for (let i = 0; i < 3; i++) {
    chat.update(dm, [], data);
    assert.equal(f.doc.activeElement, chat.input);
    assert.equal(chat.input.value, "draft in progress");
  }
  chat.destroy();
  assert.equal(f.doc.activeElement, chat.input);
});

test("automatic and unlimited rooms hide stale manual flush confirmations", () => {
  const m = mount("en", { eligible: true });
  for (const flags of [{ auto_flush: true }, { hop_unlimited: true }, { auto_flush: true, hop_unlimited: true }]) {
    m.chat.update(group({ fanout_mode: "pwa", pending_flush_event_ids: ["stale"], ...flags }), [], data);
    assert.ok(!visible(find(m.root, ".rc-flush-bar")));
  }
  m.chat.update(group({ fanout_mode: "pwa", auto_flush: false, hop_unlimited: false, pending_flush_event_ids: ["stale"] }), [], data);
  assert.ok(visible(find(m.root, ".rc-flush-bar")));
});
