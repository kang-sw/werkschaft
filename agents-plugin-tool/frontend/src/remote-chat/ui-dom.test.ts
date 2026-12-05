import assert from "node:assert/strict";
import test from "node:test";
import { icon } from "./ui-icons.ts";
import { reconcileKeyedChildren } from "./ui-dom.ts";
import { createChat, createTimeline, receiptText } from "./ui-chat.ts";
import type { ConversationView, RemoteChatBroker } from "./broker.ts";
import { memberContext, metadata, roomTitle, translator } from "./ui-strings.ts";
import type { ChatMessage, ContactSession, ConversationRecord, HostRecord } from "./types.ts";

class StubNode {
  children: StubNode[] = [];
  parent: StubNode | null = null;
  className = "";
  textContent = "";
  dataset: Record<string, string> = {};
  attributes: Record<string, string> = {};
  updates = 0;
  removals = 0;
  moves = 0;
  listeners = new Map<string, ((event: unknown) => void)[]>();
  hidden = false;
  disabled = false;
  type = "";
  value = "";
  title = "";
  rows = 0;
  placeholder = "";
  get firstChild(): StubNode | null { return this.children[0] ?? null; }
  get nextSibling(): StubNode | null { return this.parent?.children[this.parent.children.indexOf(this) + 1] ?? null; }
  append(...nodes: (StubNode | string)[]): void {
    for (const node of nodes) if (typeof node !== "string") this.insertBefore(node, null);
  }
  addEventListener(event: string, listener: (e: unknown) => void): void {
    const list = this.listeners.get(event) ?? [];
    list.push(listener);
    this.listeners.set(event, list);
  }
  click(): void {
    for (const listener of this.listeners.get("click") ?? []) listener({});
  }
  insertBefore(node: StubNode, cursor: StubNode | null): void {
    if (node === cursor) return;
    if (node.parent) { const old = node.parent.children; old.splice(old.indexOf(node), 1); this.moves++; }
    const index = cursor ? this.children.indexOf(cursor) : this.children.length;
    assert.ok(index >= 0); this.children.splice(index, 0, node); node.parent = this;
  }
  removeChild(node: StubNode): void {
    const index = this.children.indexOf(node); assert.ok(index >= 0); this.children.splice(index, 1); node.parent = null; this.removals++;
  }
  setAttribute(name: string, value: string): void { this.attributes[name] = value; this.updates++; }
}
function asNode(node: StubNode): Node { return node as unknown as Node; }
function patch(parent: StubNode, records: { id: string; text: string }[], updates: string[]) {
  reconcileKeyedChildren(asNode(parent), records, (r) => r.id, () => asNode(new StubNode()), (node, record) => {
    node.textContent = record.text; updates.push(record.id);
  });
}

test("keyed cards reorder and remove without replacing retained nodes or updating unchanged records", () => {
  const parent = new StubNode(); const updates: string[] = [];
  const records = ["a", "b", "c"].map((id) => ({ id, text: id }));
  patch(parent, records, updates); const [a, b, c] = parent.children;
  updates.length = 0;
  patch(parent, [records[2]!, records[0]!], updates);
  assert.deepEqual(parent.children, [c, a]); assert.equal(parent.children[0], c); assert.equal(parent.children[1], a);
  assert.equal(b?.parent, null); assert.equal(parent.removals, 1); assert.deepEqual(updates, []);
  assert.throws(() => patch(parent, [records[0]!, records[0]!], updates), /Duplicate DOM key/);
  assert.equal(parent.removals, 1);
});

const t = translator({ locale: "ko" });
const contact: ContactSession = { host_id: "desk", session_reply_id: "a", session_label: "Display name unrelated to metadata", dir_name: "explicit-dir", branch_name: "explicit-branch",
  harness: "codex", hosted: true, binding_mode: "local_only", delivery_mode: "manual-poll", turn_state: "idle", status: "active", updated_at: "2026-01-01" };
const host: HostRecord = { host_id: "desk", host_name: "Office", is_local: true, status: "local", last_seq: 0, relay_url: "", updated_at: "2026-01-01" };
const room: ConversationRecord = { conv_id: "room", conv_kind: "dm", room_title: "", members: [{ host_id: "desk", session_reply_id: "a" }], hop_count: 0, hop_budget: 4,
  hop_paused: false, muted: false, auto_flush: false, pending_flush_event_ids: [], created_at: "", updated_at: "" };
function message(index: number): ChatMessage {
  return { event_id: `event-${index}`, conv_id: "room", role: "human", text: `<img src=x onerror=alert(1)> ${index}`, ts: `${index}`, updated_at: "1",
    receipts: [{ host_id: "desk", session_reply_id: "a", status: "queued", updated_at: "1" }] };
}

test("real timeline appending one message creates exactly one element, removes zero and preserves all 50 identities; a receipt patches only its row", () => {
  let created = 0;
  const doc = { createElement() { created++; return new StubNode(); } } as unknown as Document;
  const timeline = createTimeline(doc, t); const container = timeline.element as unknown as StubNode;
  const records = Array.from({ length: 50 }, (_, index) => message(index));
  const data = { contacts: [contact], hosts: [host] };
  timeline.update(records, room, data); const nodes = [...container.children]; const before = created;
  nodes.forEach((node) => { node.updates = 0; });
  records.push(message(50)); timeline.update(records, room, data);
  assert.equal(created - before, 1); assert.equal(container.removals, 0); assert.equal(container.moves, 0);
  nodes.forEach((node, index) => { assert.equal(container.children[index], node); assert.equal(node.updates, 0); });
  assert.equal(nodes[0]?.textContent, records[0]?.text);
  container.children.forEach((node) => { node.updates = 0; });
  const receipt = records[23]!.receipts[0]!; receipt.status = "consumed_by_cli"; receipt.updated_at = "2"; records[23]!.updated_at = "2";
  timeline.update(records, room, data);
  assert.equal(created - before, 1); assert.equal(container.removals, 0);
  container.children.forEach((node, index) => assert.equal(node.updates, index === 23 ? 1 : 0));
  assert.equal(container.children[23]?.dataset.receipt, "CLI 수신 확인");
});

test("explicit directory fields drive jargon-free local, remote, group and message metadata", () => {
  const member = room.members[0]!; const remote = { ...host, is_local: false };
  const outputs = [metadata(contact), memberContext(member, [contact], [host]), memberContext(member, [contact], [remote]),
    memberContext(member, [contact], [remote], true), roomTitle(room, [contact], t), roomTitle({ ...room, conv_kind: "group", room_title: "Release" }, [contact], t)];
  assert.equal(outputs[0], "explicit-dir · explicit-branch");
  assert.equal(outputs[2], "Office · explicit-dir / explicit-branch"); assert.equal(outputs[3], "Office · explicit-dir");
  for (const value of outputs) for (const banned of ["1:1", "1:N", "로컬", "Host #0", "(Hosted)", "(수동 폴링)"]) assert.equal(value.includes(banned), false);
  assert.equal(translator({ locale: "en" })("응답 없이 작업이 완료되었습니다"), "The turn completed without a reply");
  assert.equal(translator({ strings: { "채팅": "Rooms" } })("채팅"), "Rooms");
});

test("manual-poll receipts distinguish pending, CLI-consumed, and rejected delivery", () => {
  const m = message(0); assert.equal(receiptText(m, [contact], t), "대기열 보관 · 미수신");
  m.receipts[0]!.status = "delivered_to_mailbox"; assert.equal(receiptText(m, [contact], t), "대기열 보관 · 미수신");
  m.receipts[0]!.status = "consumed_by_cli"; assert.equal(receiptText(m, [contact], t), "CLI 수신 확인");
  m.receipts[0]!.status = "rejected"; assert.equal(receiptText(m, [contact], t), "전달 거부됨");
});

test("neutral turn-end notices remain absent in group timelines", () => {
  const doc = { createElement() { return new StubNode(); } } as unknown as Document;
  const timeline = createTimeline(doc, t);
  const divider = { ...message(0), role: "divider" as const, text: "turn_ended_no_reply" };
  timeline.update([divider], { ...room, conv_kind: "group" }, { contacts: [contact], hosts: [host] });
  assert.equal((timeline.element as unknown as StubNode).children.length, 0);
  timeline.update([divider], room, { contacts: [contact], hosts: [host] });
  assert.equal((timeline.element as unknown as StubNode).children[0]?.textContent, "응답 없이 작업이 완료되었습니다");
});


test("timeline headers show local HH:MM, retain the exact timestamp tooltip and fall back for invalid dates", () => {
  const doc = { createElement() { return new StubNode(); } } as unknown as Document;
  const timeline = createTimeline(doc, t);
  const iso = "2026-12-02T20:26:33.719685Z", date = new Date(iso);
  const expected = `${String(date.getHours()).padStart(2, "0")}:${String(date.getMinutes()).padStart(2, "0")}`;
  const valid = { ...message(0), ts: iso }, invalid = { ...message(1), ts: "unparseable timestamp" };
  timeline.update([valid, invalid], room, { contacts: [contact], hosts: [host] });
  const rows = timeline.element.children;
  assert.equal((rows[0] as HTMLElement).dataset.meta, `나 · ${expected}`);
  assert.equal((rows[0] as HTMLElement).title, iso);
  assert.equal((rows[1] as HTMLElement).dataset.meta, "나 · unparseable timestamp");
});

test("switching between groups that share a member removes from the currently selected group", () => {
  const doc = { createElement() { return new StubNode(); } } as unknown as Document;
  const removed: { convId: string; member: string }[] = [];
  const broker = {
    removeMemberFromConversation: async (convId: string, member: { host_id: string; session_reply_id: string }) => {
      removed.push({ convId, member: `${member.host_id}::${member.session_reply_id}` });
    },
  } as unknown as RemoteChatBroker;
  const chat = createChat(doc, broker, t, {
    back() {},
    add() {},
    run(task) { void task(); },
  });
  const secondContact: ContactSession = { ...contact, session_reply_id: "b", session_label: "Peer B" };
  const shared = { host_id: "desk", session_reply_id: "a" };
  const other = { host_id: "desk", session_reply_id: "b" };
  const groupA: ConversationView = { ...room, conv_id: "group-a", conv_kind: "group", room_title: "Group A", members: [shared, other], read_only: false, section: "active" };
  const groupB: ConversationView = { ...room, conv_id: "group-b", conv_kind: "group", room_title: "Group B", members: [shared, other], read_only: false, section: "active" };
  const data = { contacts: [contact, secondContact], hosts: [host] };

  chat.update(groupA, [], data);
  chat.update(groupB, [], data);

  const findAll = (node: StubNode, cls: string): StubNode[] => [
    ...(node.className.split(" ").includes(cls) ? [node] : []),
    ...node.children.flatMap((child) => findAll(child, cls)),
  ];
  const removeButtons = findAll(chat.element as unknown as StubNode, "rc-member-remove");
  assert.equal(removeButtons.length, 2);
  removeButtons[0]!.click();
  assert.deepEqual(removed, [{ convId: "group-b", member: "desk::a" }]);
});

test("SVG icon fallback works without SVG, classList, style or other optional DOM methods", () => {
  let tag = "";
  const doc = { createElement(value: string) { tag = value; return new StubNode(); } } as unknown as Document;
  const fallback = icon(doc, "chat") as unknown as StubNode;
  assert.equal(tag, "span"); assert.equal(fallback.className, "rc-icon-fallback");
  assert.equal(fallback.attributes["aria-hidden"], "true");
  assert.equal(fallback.children.length, 0);
});
