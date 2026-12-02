import type { ConversationView, RemoteChatBroker } from "./broker.ts";
import type { ChatMessage, ContactSession, ConversationRecord, HostRecord, MemberRef } from "./types.ts";
import { button, el, reconcileKeyedChildren, setText } from "./ui-dom.ts";
import { harnessShort, memberContact, memberContext, memberKey, roomTitle } from "./ui-strings.ts";
import type { Translate } from "./ui-strings.ts";

export interface ChatData { contacts: ContactSession[]; hosts: HostRecord[]; }
export function receiptText(message: ChatMessage, contacts: ContactSession[], t: Translate): string {
  return message.receipts.flatMap((r) => {
    if (r.status === "rejected") return [t("전달 거부됨")];
    if (memberContact(r, contacts)?.delivery_mode !== "manual-poll") return [];
    return [t(r.status === "consumed_by_cli" ? "CLI 수신 확인" : "대기열 보관 · 미수신")];
  }).filter((v, i, a) => a.indexOf(v) === i).join(" · ");
}

/** Both bulk hydration and single receipt changes use this same keyed patch path. */
export function createTimeline(doc: Document, t: Translate) {
  const element = el(doc, "div", "rc-messages");
  element.setAttribute("role", "log"); element.setAttribute("aria-live", "polite");
  return { element,
    update(messages: ChatMessage[], room: ConversationRecord, data: ChatData) {
      const items = messages.filter((m) => m.role !== "divider" || room.conv_kind === "dm").map((message) => ({ message,
        sender: message.role === "human" ? t("나") : message.host_id && message.session_reply_id
          ? [memberContact({ host_id: message.host_id, session_reply_id: message.session_reply_id }, data.contacts)?.session_label,
            memberContext({ host_id: message.host_id, session_reply_id: message.session_reply_id }, data.contacts, data.hosts)].filter(Boolean).join(" · ") : t("에이전트"),
        receipt: receiptText(message, data.contacts, t),
      }));
      reconcileKeyedChildren(element, items, ({ message }) => message.event_id, () => {
        return el(doc, "article", "rc-msg-row");
      }, (row, { message, sender, receipt }) => {
        row.className = `rc-msg-row rc-msg-${message.role}`; row.dataset.eventId = message.event_id;
        const date = new Date(message.ts);
        const time = Number.isNaN(date.getTime()) ? message.ts : `${String(date.getHours()).padStart(2, "0")}:${String(date.getMinutes()).padStart(2, "0")}`;
        row.dataset.meta = message.role === "divider" ? "" : `${sender} · ${time}`;
        row.title = message.ts;
        setText(row, message.role === "divider" ? t("응답 없이 작업이 완료되었습니다") : message.text);
        row.dataset.receipt = receipt;
        row.setAttribute("aria-label", `${row.dataset.meta}\n${row.textContent}\n${receipt}`);
      });
    },
  };
}

export function createConversationList(doc: Document, broker: RemoteChatBroker, t: Translate, select: (id: string) => void) {
  const element = el(doc, "div", "rc-stack");
  const active = el(doc, "div", "rc-stack"); const archived = el(doc, "div", "rc-stack");
  const label = el(doc, "div", "rc-section-label", t("종료됨 (읽기 전용)")); element.append(active, label, archived);
  const views = new WeakMap<HTMLElement, { title: HTMLElement; context: HTMLElement; badge: HTMLElement; preview: HTMLElement }>();
  function create(room: ConversationView) {
    const row = button(doc, "", () => select(room.conv_id), "rc-conv-item");
    const top = el(doc, "span", "rc-conv-top"); const title = el(doc, "span", "rc-conv-name"); const badge = el(doc, "span", "rc-badge");
    const context = el(doc, "span", "rc-conv-context"); const preview = el(doc, "span", "rc-conv-preview");
    top.append(title, badge); row.append(top, context, preview, el(doc, "span", "rc-conv-drop-cue", t("이 채팅방에 추가")));
    views.set(row, { title, context, badge, preview }); return row;
  }
  return { element, update(rooms: ConversationView[], selected: string | undefined, data: ChatData, previews: Map<string, string>) {
    const items = rooms.map((room) => ({ room, selected: selected === room.conv_id, unread: broker.getUnreadCount(room.conv_id),
      title: roomTitle(room, data.contacts, t), context: room.conv_kind === "dm" && room.members[0]
        ? memberContext(room.members[0], data.contacts, data.hosts) : room.members.map((m) => memberContext(m, data.contacts, data.hosts, true)).join(", "),
      preview: previews.get(room.conv_id) ?? "", count: room.conv_kind === "group" ? `${room.members.length}${t("명")}`
        : memberContact(room.members[0], data.contacts)?.delivery_mode === "manual-poll" ? "CLI" : "",
    }));
    function update(row: HTMLButtonElement, item: typeof items[number]) {
      const v = views.get(row)!;
      setText(v.title, item.title); setText(v.context, item.context); setText(v.preview, item.preview);
      setText(v.badge, [item.count, item.unread ? String(item.unread) : "", item.room.muted ? t("음소거") : ""].filter(Boolean).join(" · "));
      v.badge.hidden = !v.badge.textContent;
      row.setAttribute("aria-current", String(item.selected)); row.classList.toggle("rc-stopped", item.room.read_only);
      if (!item.room.read_only) row.dataset.dropConv = item.room.conv_id; else delete row.dataset.dropConv;
    }
    reconcileKeyedChildren(active, items.filter((x) => !x.room.read_only), (x) => x.room.conv_id, (x) => create(x.room), update);
    reconcileKeyedChildren(archived, items.filter((x) => x.room.read_only), (x) => x.room.conv_id, (x) => create(x.room), update);
    label.hidden = !archived.childNodes.length;
  } };
}

export function createChat(doc: Document, broker: RemoteChatBroker, t: Translate, actions: {
  back(): void; add(id: string): void; run(task: () => Promise<unknown>): void;
}) {
  const element = el(doc, "section", "rc-chat-col"); element.setAttribute("aria-label", t("채팅"));
  const header = el(doc, "header", "rc-chat-header"); const titleBox = el(doc, "div", "rc-chat-heading");
  const title = el(doc, "h3", "rc-chat-title"); const subtitle = el(doc, "div", "rc-chat-subtitle"); titleBox.append(title, subtitle);
  const pills = el(doc, "div", "rc-member-bar");
  let current: ConversationView | undefined;
  const mute = button(doc, t("음소거"), () => { if (current) actions.run(() => broker.setMuted(current!.conv_id, !current!.muted)); });
  const auto = button(doc, "Auto-Flush: OFF", () => { if (current) actions.run(() => broker.setAutoFlush(current!.conv_id, !current!.auto_flush)); });
  const add = button(doc, t("+ 멤버 추가"), () => { if (current) actions.add(current.conv_id); });
  header.append(button(doc, t("← 목록"), actions.back, "rc-chip-btn rc-mobile-back"), titleBox, mute, auto, add, pills);
  const flush = el(doc, "div", "rc-flush-bar"); const flushText = el(doc, "span");
  flush.append(flushText, button(doc, t("전달하기"), () => { if (current) actions.run(() => broker.flushPendingGroupReplies(current!.conv_id)); }, "rc-primary"),
    button(doc, t("건너뛰기"), () => { if (current) actions.run(() => broker.skipPendingGroupReplies(current!.conv_id)); }));
  const loop = el(doc, "div", "rc-loop-banner");
  loop.append(el(doc, "span", "rc-loop-title", t("연속 응답 일시정지")), button(doc, t("+4 hops 계속"), () => { if (current) actions.run(() => broker.continueHops(current!.conv_id)); }),
    button(doc, t("음소거"), () => { if (current) actions.run(() => broker.setMuted(current!.conv_id, true)); }));
  const timeline = createTimeline(doc, t);
  const composer = el(doc, "form", "rc-composer"); const input = el(doc, "textarea", "rc-input rc-composer-input");
  input.rows = 1; input.placeholder = t("메시지를 입력하세요"); input.setAttribute("aria-label", input.placeholder);
  const drafts = new Map<string, string>();
  const send = button(doc, t("전송"), () => submit(), "rc-send-btn");
  let sending = false;
  function submit() {
    if (!current || current.read_only || !input.value.trim() || sending) return;
    const id = current.conv_id; const text = input.value;
    sending = true; send.disabled = true;
    actions.run(async () => {
      try {
        await broker.sendHumanMessage(id, text);
        if (drafts.get(id) === text) drafts.delete(id);
        if (current?.conv_id === id && input.value === text) input.value = "";
      } finally { sending = false; send.disabled = !current || current.read_only; }
    });
  }
  input.addEventListener("input", () => { if (current) drafts.set(current.conv_id, input.value); });
  input.addEventListener("keydown", (event) => { if (event.key === "Enter" && !event.shiftKey && !event.isComposing) { event.preventDefault(); submit(); } });
  composer.addEventListener("submit", (event) => { event.preventDefault(); submit(); }); composer.append(input, send);
  const empty = el(doc, "div", "rc-empty", t("표시할 대화가 없습니다"));
  element.append(header, flush, loop, empty, timeline.element, composer);
  const pillViews = new WeakMap<HTMLElement, { badge: HTMLElement; label: HTMLElement; remove: HTMLButtonElement }>();
  return { element, input, update(room: ConversationView | undefined, messages: ChatMessage[], data: ChatData) {
    if (current?.conv_id !== room?.conv_id) { if (current) drafts.set(current.conv_id, input.value); input.value = room ? drafts.get(room.conv_id) ?? "" : ""; }
    current = room;
    header.hidden = !room; composer.hidden = !room; timeline.element.hidden = !room; empty.hidden = !!room;
    flush.hidden = !room?.pending_flush_event_ids.length; loop.hidden = !room || room.conv_kind !== "group" || !room.hop_paused;
    if (!room) { delete element.dataset.dropConv; return; }
    if (!room.read_only) element.dataset.dropConv = room.conv_id; else delete element.dataset.dropConv;
    setText(title, `${roomTitle(room, data.contacts, t)}${room.conv_kind === "group" ? ` · ${room.members.length}${t("명")}` : ""}`);
    setText(subtitle, room.read_only ? t("종료됨 (읽기 전용)") : room.conv_kind === "dm" && room.members[0] ? memberContext(room.members[0], data.contacts, data.hosts) : "");
    setText(mute, t(room.muted ? "음소거 해제" : "음소거")); mute.setAttribute("aria-pressed", String(room.muted));
    auto.hidden = room.conv_kind !== "group"; setText(auto, `Auto-Flush: ${room.auto_flush ? "ON" : "OFF"}`); auto.setAttribute("aria-pressed", String(room.auto_flush));
    add.disabled = room.read_only; pills.hidden = room.conv_kind !== "group";
    const members = room.conv_kind === "group" ? room.members.map((member) => ({ member,
      label: [memberContact(member, data.contacts)?.session_label, memberContext(member, data.contacts, data.hosts, true)].filter(Boolean).join(" · "),
      harness: memberContact(member, data.contacts)?.harness ?? "",
      tooltip: [memberContact(member, data.contacts)?.session_label, memberContext(member, data.contacts, data.hosts)].filter(Boolean).join(" · "), readOnly: room.read_only, convId: room.conv_id })) : [];
    reconcileKeyedChildren(pills, members, (x) => `${x.convId}::${memberKey(x.member)}`, (item) => {
      const pill = el(doc, "span", "rc-member-pill"); const label = el(doc, "span", "rc-member-text"); const badge = el(doc, "span", "rc-hb");
      const member: MemberRef = item.member;
      const remove = button(doc, "×", () => { if (current) actions.run(() => broker.removeMemberFromConversation(current!.conv_id, member)); }, "rc-member-remove");
      pill.append(badge, label, remove); pillViews.set(pill, { badge, label, remove }); return pill;
    }, (pill, item) => { const v = pillViews.get(pill)!; setText(v.badge, harnessShort(item.harness)); setText(v.label, item.label); pill.title = item.tooltip; v.remove.disabled = item.readOnly; v.remove.setAttribute("aria-label", `${item.label} ${t("제외")}`); });
    setText(flushText, `${room.pending_flush_event_ids.length}${t("건의 응답 전달 확인")}`);
    input.disabled = room.read_only; send.disabled = room.read_only || sending;
    timeline.update(messages, room, data);
  } };
}
