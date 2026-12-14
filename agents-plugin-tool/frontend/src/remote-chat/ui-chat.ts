import { applyHostColor } from "./host-colors.ts";
import type { HostColors } from "./host-colors.ts";
import type { ConversationView, RemoteChatBroker } from "./broker.ts";
import type { ChatMessage, ContactSession, ConversationRecord, HostRecord, MemberRef, RemoteLayoutMode, RemoteHostCapabilities } from "./types.ts";
import { createActivityBadges, sumActivityCounts } from "./ui-activity.ts";
import type { AttachmentCards } from "./ui-attachments.ts";
import type { ChatAttachmentHooks } from "./ui-attachments-mount.ts";
import type { ActivityCounts } from "./ui-activity.ts";
import { setConversationPushMuted } from "./push-prefs.ts";
import { icon, iconButton } from "./ui-icons.ts";
import { button, el, markdown, needsMarkdown, reconcileKeyedChildren, setText } from "./ui-dom.ts";
import { createRoomModeControl, isDaemonRoom, messageStatus } from "./ui-room-mode.ts";
import { clearSessionAvatar, renderSessionAvatar } from "./session-avatar.ts";
import { harnessShort, memberContact, memberContext, memberKey, memberSessionPath, roomTitle } from "./ui-strings.ts";
import type { Translate } from "./ui-strings.ts";
import { splitMessageParts } from "./message-parts.ts";
import type { MessagePart } from "./message-parts.ts";
import { createViewFrameHost } from "./view-frame.ts";

export interface ChatData { contacts: ContactSession[]; hosts: HostRecord[]; colors?: HostColors; }
const rejectionLabels: Readonly<Record<string, string>> = {
  "session_not_bound": "세션 미연결",
  "session_stopped": "세션 종료됨",
  "session_ineligible": "지원되지 않는 세션",
  "invalid_request": "잘못된 요청",
  "peer_unavailable": "상대 연결 불가",
  "mesh_paused": "메시 일시정지",
  "mesh_disabled": "메시 비활성화",
  "mesh_loop_breaker": "메시 반복 차단",
  "not_remote_bound": "원격 연결 미설정",
  "unknown_session": "알 수 없는 세션",
  "session_unavailable": "세션 사용 불가",
  "loop_breaker": "반복 차단"
};

export function receiptText(message: ChatMessage, contacts: ContactSession[], t: Translate): string {
  return message.receipts.flatMap((r) => {
    if (r.status === "rejected") {
      if (r.reason === "transport_unavailable") return [`${t("전달 거부됨")} · ${t("연결 끊김")} · ${t("다시 시도")}`];
      const reason = r.reason?.trim();
      const label = reason && Object.hasOwn(rejectionLabels, reason) ? t(rejectionLabels[reason]!) : reason;
      return [label ? `${t("전달 거부됨")} (${label})` : t("전달 거부됨")];
    }
    if (memberContact(r, contacts)?.delivery_mode !== "manual-poll") return [];
    return [t(r.status === "consumed_by_cli" ? "CLI 수신 확인" : "대기열 보관 · 미수신")];
  }).filter((v, i, a) => a.indexOf(v) === i).join(" · ");
}

/**
 * Both bulk hydration and single receipt changes use this same keyed patch path.
 * Agent messages split into prose bubbles and sandboxed <ws:view> slots inside
 * one row (one head, one receipt); human messages stay a single bubble. Parts
 * re-render only when the message text changes, and an unchanged view slot is
 * never detached, so its live iframe does not reload.
 */
export function createTimeline(doc: Document, t: Translate, cards?: AttachmentCards, locale?: string) {
  const element = el(doc, "div", "rc-messages");
  element.setAttribute("role", "log"); element.setAttribute("aria-live", "polite");
  const frames = createViewFrameHost(doc, { root: element, lang: locale });
  let frame: number | undefined;
  const nearBottom = () => element.scrollHeight - element.scrollTop - element.clientHeight < 80;
  function scrollToBottom() {
    if (frame !== undefined) return;
    if (doc.defaultView?.requestAnimationFrame) frame = doc.defaultView.requestAnimationFrame(() => { frame = undefined; element.scrollTop = element.scrollHeight; });
    else element.scrollTop = element.scrollHeight;
  }
  let roomId: string | undefined;
  interface PartNode { node: HTMLElement; view: boolean; text: string }
  interface RowView {
    head: HTMLElement; path: HTMLElement; meta: HTMLElement; receipt: HTMLElement; badge?: HTMLElement;
    /** Rendered parts in row order; `bubbles` is the reusable prose-bubble pool. */
    parts: PartNode[]; bubbles: HTMLElement[]; aux?: HTMLElement; text?: string; agent?: boolean;
  }
  const views = new WeakMap<HTMLElement, RowView>();
  /** View-slot keys per event id, so removed rows and dropped parts release their frames. */
  const slotKeys = new Map<string, string[]>();
  function releaseSlots(eventId: string, keep: readonly string[] = []) {
    for (const key of slotKeys.get(eventId) ?? []) if (!keep.includes(key)) frames.release(key);
    if (keep.length) slotKeys.set(eventId, [...keep]); else slotKeys.delete(eventId);
  }
  function fillBubble(bubble: HTMLElement, text: string) {
    if (needsMarkdown(text)) { bubble.textContent = ""; bubble.append(markdown(doc, text)); bubble.classList?.add("rc-msg-md"); }
    else { bubble.textContent = text; bubble.classList?.remove("rc-msg-md"); }
  }
  /** Places `nodes` between the head and the receipt without moving nodes already in place. */
  function placeParts(row: HTMLElement, view: RowView, nodes: HTMLElement[], previous: HTMLElement[]) {
    const keep = new Set(nodes);
    for (const node of previous) if (!keep.has(node) && node.parentNode === row) row.removeChild(node);
    let cursor = view.head.nextSibling;
    for (const node of nodes) {
      if (node !== cursor) row.insertBefore(node, cursor);
      else cursor = node.nextSibling;
    }
  }
  function renderParts(row: HTMLElement, view: RowView, message: ChatMessage, agent: boolean): void {
    if (view.text === message.text && view.agent === agent) return;
    const split: MessagePart[] = agent ? splitMessageParts(message.text) : [];
    const parts: MessagePart[] = split.length ? split : [{ kind: "prose", text: message.text }];
    let prose = 0;
    const keys: string[] = [];
    const next: PartNode[] = parts.map((part, index) => {
      if (part.kind === "view") {
        const key = `${message.event_id}:${index}`; keys.push(key);
        return { node: frames.slot(key, part.source), view: true, text: "" };
      }
      let bubble = view.bubbles[prose];
      if (!bubble) { bubble = el(doc, "div", "rc-msg-bubble"); view.bubbles.push(bubble); }
      prose++;
      fillBubble(bubble, part.text);
      return { node: bubble, view: false, text: part.text };
    });
    view.bubbles.length = prose;
    const previous = view.parts.map((p) => p.node);
    view.parts = next; view.text = message.text; view.agent = agent;
    placeParts(row, view, next.map((p) => p.node), previous);
    releaseSlots(message.event_id, keys);
  }
  function forgetRow(row: HTMLElement, eventId: string | undefined) {
    if (eventId) releaseSlots(eventId);
    views.delete(row);
  }
  return { element, scrollToBottom, nearBottom,
    destroy() { if (frame !== undefined) doc.defaultView?.cancelAnimationFrame(frame); frames.destroy(); slotKeys.clear(); },
    update(messages: ChatMessage[], room: ConversationRecord, data: ChatData) {
      const stick = nearBottom() || roomId !== room.conv_id;
      roomId = room.conv_id;
      const group = room.conv_kind === "group";
      const items = messages.filter((m) => m.role !== "divider" || room.conv_kind === "dm").map((message) => {
        const member = message.host_id && message.session_reply_id ? { host_id: message.host_id, session_reply_id: message.session_reply_id } : undefined;
        const agent = message.role !== "human" && message.role !== "divider" && message.marker !== "gap";
        let sender: string; let path = "";
        if (message.role === "human") sender = t("나");
        else if (group && agent) {
          sender = memberContact(member, data.contacts)?.session_label || message.sender_label || t("에이전트");
          path = member ? memberSessionPath(member, data.contacts, data.hosts)
            : message.host_id ? data.hosts.find((h) => h.host_id === message.host_id)?.host_name?.trim() ?? "" : "";
        } else if (message.display_only && message.sender_label) sender = message.sender_label;
        else if (member) sender = [memberContact(member, data.contacts)?.session_label, memberContext(member, data.contacts, data.hosts)].filter(Boolean).join(" · ");
        else sender = t("에이전트");
        return { message, status: messageStatus(message, data.hosts, t), sender, path,
          receipt: receiptText(message, data.contacts, t), color: message.host_id ? data.colors?.[message.host_id] : undefined };
      });
      reconcileKeyedChildren(element, items, ({ message }) => message.event_id, () => {
        return el(doc, "article", "rc-msg-row");
      }, (row, { message, sender, path, receipt, status }) => {
        applyHostColor(row, message.host_id, data.colors);
        const gapMarker = message.marker === "gap";
        const baseClass = `rc-msg-row rc-msg-${message.role}${gapMarker ? " rc-msg-gap" : ""}`;
        row.className = baseClass; row.dataset.eventId = message.event_id;
        const date = new Date(message.ts);
        const time = Number.isNaN(date.getTime()) ? message.ts : `${String(date.getHours()).padStart(2, "0")}:${String(date.getMinutes()).padStart(2, "0")}`;
        row.dataset.meta = message.role === "divider" || gapMarker ? "" : `${sender} · ${time}`;
        row.title = message.ts;
        row.dataset.path = path;
        // Dividers and gap notices are bare pills; every other row is head / bubble / receipt in normal flow.
        let view = views.get(row);
        if (message.role === "divider" || gapMarker) {
          if (view) { row.textContent = ""; forgetRow(row, message.event_id); }
          setText(row, message.role === "divider" ? t("응답 없이 작업이 완료되었습니다") : t("이 기기에서 이전 메시지를 볼 수 없습니다")); delete row.dataset.markdown;
          row.dataset.receipt = receipt;
          row.setAttribute("aria-label", `${row.dataset.meta}\n${row.textContent}\n${receipt}`);
          return;
        }
        if (!view) {
          row.textContent = ""; delete row.dataset.markdown;
          view = { head: el(doc, "div", "rc-msg-head"), path: el(doc, "span", "rc-msg-path"), meta: el(doc, "span", "rc-msg-meta"),
            receipt: el(doc, "div", "rc-msg-receipt"), parts: [], bubbles: [] };
          view.head.setAttribute("aria-hidden", "true"); view.head.append(view.path, view.meta);
          view.receipt.setAttribute("aria-hidden", "true");
          row.append(view.head, view.receipt); views.set(row, view);
        }
        setText(view.path, path); view.path.hidden = !path; view.path.title = path;
        setText(view.meta, row.dataset.meta); setText(view.receipt, receipt); view.receipt.hidden = !receipt;
        view.badge?.remove(); view.badge = undefined;
        renderParts(row, view, message, message.role !== "human");
        const proseParts = view.parts.filter((p) => !p.view);
        // Attachment cards and the status badge live in the last prose bubble; a view-only reply gets a trailing aux bubble for them.
        const needsAux = !proseParts.length && (!!message.attachments?.length || !!status);
        if (needsAux && !view.aux) { view.aux = el(doc, "div", "rc-msg-bubble rc-msg-aux"); row.insertBefore(view.aux, view.receipt); }
        else if (!needsAux && view.aux) { view.aux.remove(); view.aux = undefined; }
        const bubble = proseParts.length ? proseParts[proseParts.length - 1]!.node : view.aux;
        if (bubble) cards?.render(row, message, bubble);
        if (status && bubble) { view.badge = el(doc, "span", "rc-msg-badge", status); bubble.append(view.badge); }
        const hasView = view.parts.some((p) => p.view);
        row.className = `${baseClass}${view.parts.length > 1 ? " rc-split-row" : ""}${hasView ? " rc-view-row" : ""}`;
        row.dataset.receipt = receipt;
        const spoken = view.parts.map((p) => p.view ? t("인터랙티브 카드") : p.node.textContent ?? "");
        if (view.aux) spoken.push(view.aux.textContent ?? "");
        row.setAttribute("aria-label", `${path ? `${path}\n` : ""}${row.dataset.meta}\n${spoken.join("\n")}\n${receipt}`);
      });
      cards?.sweep(element);
      const present = new Set(items.map(({ message }) => message.event_id));
      for (const eventId of [...slotKeys.keys()]) if (!present.has(eventId)) releaseSlots(eventId);
      // Slots detached by a re-render are already released by key; sweep only once attached, since an unattached timeline has no connected slots.
      if (element.isConnected) frames.sweep();
      if (stick) scrollToBottom();
    },
  };
}

export function createConversationList(doc: Document, broker: RemoteChatBroker, t: Translate, select: (id: string) => void, railDragDrop = true) {
  const element = el(doc, "div", "rc-stack");
  const active = el(doc, "div", "rc-stack"); const archived = el(doc, "div", "rc-stack");
  const label = el(doc, "div", "rc-section-label", t("종료됨 (읽기 전용)")); element.append(active, label, archived);
  const views = new WeakMap<HTMLElement, { title: HTMLElement; context: HTMLElement; badge: HTMLElement; pushMuted: HTMLElement; activity: (counts: ActivityCounts) => void; preview: HTMLElement; avatar: HTMLElement }>();
  function create(room: ConversationView) {
    const row = button(doc, "", () => select(room.conv_id), "rc-conv-item");
    const top = el(doc, "span", "rc-conv-top"); const title = el(doc, "span", "rc-conv-name");
    const activity = createActivityBadges(doc, t, true); const badge = el(doc, "span", "rc-badge");
    const context = el(doc, "span", "rc-conv-context"); const preview = el(doc, "span", "rc-conv-preview");
    const pushMuted = el(doc, "span", "rc-conv-muted"); pushMuted.setAttribute("role", "img"); pushMuted.hidden = true; pushMuted.append(icon(doc, "bellOff"));
    top.append(title, pushMuted, activity.element, badge); const body = el(doc, "span", "rc-conv-body");
    body.append(top, context, preview);
    if (railDragDrop) body.append(el(doc, "span", "rc-conv-drop-cue", t("이 채팅방에 추가")));
    const avatar = el(doc, "span", room.conv_kind === "group" ? "rc-avatar" : "rc-avatar is-svg", room.conv_kind === "group" ? String(room.members.length) : "");
    row.append(avatar, body);
    views.set(row, { title, context, badge, pushMuted, activity: activity.update, preview, avatar }); return row;
  }
  return { element, update(rooms: ConversationView[], selected: string | undefined, data: ChatData, previews: Map<string, string>) {
    const items = rooms.map((room) => ({ room, colors: data.colors, selected: selected === room.conv_id, unread: broker.getUnreadCount(room.conv_id),
      title: roomTitle(room, data.contacts, t), context: room.conv_kind === "dm" && room.members[0]
        ? memberContext(room.members[0], data.contacts, data.hosts) : room.members.map((m) => memberContext(m, data.contacts, data.hosts, true)).join(", "),
      preview: previews.get(room.conv_id) ?? "", count: room.conv_kind === "group" ? `${room.members.length}${t("명")}`
        : memberContact(room.members[0], data.contacts)?.delivery_mode === "manual-poll" ? "CLI" : "",
      activity: room.read_only ? { subagents: 0, bgTasks: 0 } : sumActivityCounts(room.members, data.contacts),
    }));
    function update(row: HTMLButtonElement, item: typeof items[number]) {
      const v = views.get(row)!;
      const hostId = item.room.conv_kind === "dm" ? item.room.members[0]?.host_id : undefined;
      if (hostId) { const member = item.room.members[0]; renderSessionAvatar(doc, v.avatar, { hostId, sessionReplyId: member?.session_reply_id, convId: item.room.conv_id, colors: data.colors }, 34); }
      else applyHostColor(v.avatar, undefined, data.colors);
      applyHostColor(v.badge, hostId, data.colors);
      setText(v.title, item.title); setText(v.context, item.context); setText(v.preview, item.preview);
      v.activity(item.activity);
      v.pushMuted.hidden = !item.room.push_muted; v.pushMuted.title = t("알림이 음소거됨"); v.pushMuted.setAttribute("aria-label", v.pushMuted.title);
      setText(v.badge, [item.count, item.unread ? String(item.unread) : "", item.room.muted ? t("음소거") : ""].filter(Boolean).join(" · "));
      v.badge.hidden = !v.badge.textContent;
      row.setAttribute("aria-current", String(item.selected)); row.classList?.toggle("rc-stopped", item.room.read_only);
      if (railDragDrop && !item.room.read_only) row.dataset.dropConv = item.room.conv_id; else delete row.dataset.dropConv;
    }
    reconcileKeyedChildren(active, items.filter((x) => !x.room.read_only), (x) => x.room.conv_id, (x) => create(x.room), update);
    reconcileKeyedChildren(archived, items.filter((x) => x.room.read_only), (x) => x.room.conv_id, (x) => create(x.room), update);
    label.hidden = !archived.childNodes.length;
  } };
}

export function createChat(doc: Document, broker: RemoteChatBroker, t: Translate, actions: {
  back(): void; add(id: string): void; run(task: () => Promise<unknown>): void;
  pair?(): void; addressbook?(): void; serve?(): void; options?(id: string, roomInfo?: () => void): void;
  dismissGap?(): void; syncGap?(): void;
  capabilities?: Pick<RemoteHostCapabilities, "serve" | "railDragDrop">;
  attachments?: ChatAttachmentHooks;
  /** UI locale for <ws:view> frame documents (fallback strings); defaults to the host document's lang. */
  locale?: string;
}) {
  const element = el(doc, "section", "rc-chat-col"); element.setAttribute("aria-label", t("채팅"));
  const header = el(doc, "header", "rc-chat-header"); const titleBox = el(doc, "div", "rc-chat-heading");
  const title = el(doc, "h3", "rc-chat-title"); const subtitle = el(doc, "div", "rc-chat-subtitle"); titleBox.append(title, subtitle);
  const connection = el(doc, "span", "rc-connection-dot");
  connection.setAttribute("role", "status"); connection.hidden = true;
  const reconnect = iconButton(doc, "refresh", t("재연결"), () => {
    for (const id of new Set(current?.members.map((m) => m.host_id))) {
      if (broker.listHosts().some((h) => h.host_id === id && !h.is_local && h.status !== "revoked")) broker.getAdapter(id)?.reconnectNow?.();
    }
  });
  reconnect.hidden = true;
  const pills = el(doc, "div", "rc-member-bar");
  let current: ConversationView | undefined;
  const mute = iconButton(doc, "bell", t("음소거"), () => { if (current) actions.run(() => broker.setMuted(current!.conv_id, !current!.muted)); });
  const pushMute = iconButton(doc, "bellOff", t("알림 음소거"), () => {
    if (current) { const id = current.conv_id; const next = !current.push_muted; actions.run(() => setConversationPushMuted(broker, id, next)); }
  });
  const auto = iconButton(doc, "hold", "Auto-Flush: OFF", () => { if (current) actions.run(() => broker.setAutoFlush(current!.conv_id, !current!.auto_flush)); });
  const add = iconButton(doc, "member", t("+ 멤버 추가"), () => { if (current) actions.add(current.conv_id); });
  const back = iconButton(doc, "back", t("← 목록"), actions.back, "rc-ibtn rc-mobile-back");
  const more = iconButton(doc, "more", t("대화 옵션"), () => { if (current) actions.options?.(current.conv_id, current.conv_kind === "group" ? () => setPanel(true) : undefined); }, "rc-ibtn rc-chat-more");
  const headerRow = el(doc, "div", "rc-chat-hd-row");
  const avatar = el(doc, "span", "rc-avatar sm");
  const headerActivity = createActivityBadges(doc, t);
  const headerActions = el(doc, "div", "rc-chat-hd-actions"); headerActions.append(reconnect, mute, pushMute, auto, add);
  headerRow.append(back, avatar, titleBox, headerActivity.element, connection, headerActions, more);
  const forwarding = el(doc, "div", "rc-forward-controls");
  const unlimited = button(doc, t("무제한 HOP"), () => { if (current) actions.run(() => broker.setUnlimitedHops(current!.conv_id, !current!.hop_unlimited)); }, "rc-chip-btn");
  const stopForwarding = button(doc, t("전달 중지"), () => { if (current) actions.run(() => broker.setForwardingStopped(current!.conv_id, !current!.forwarding_stopped)); }, "rc-forward-stop");
  forwarding.append(unlimited, stopForwarding);
  const roomMode = createRoomModeControl(doc, broker, t, actions.run);
  const panel = el(doc, "div", "rc-room-panel-backdrop"); panel.hidden = true;
  const sheet = el(doc, "section", "rc-room-panel");
  sheet.setAttribute("role", "dialog"); sheet.setAttribute("aria-label", t("대화 정보")); sheet.tabIndex = -1;
  const trigger = button(doc, "", () => setPanel(!!panel.hidden), "rc-room-trigger");
  trigger.append(title); titleBox.insertBefore(trigger, subtitle);
  const chevron = el(doc, "span", "rc-room-chevron", "▾"); trigger.append(chevron);
  const status = button(doc, "", () => setPanel(!!panel.hidden), "rc-room-status");
  const busy = el(doc, "span", "rc-member-spinner rc-room-busy"); busy.hidden = true; busy.setAttribute("aria-label", t("작업 중"));
  trigger.append(busy); headerRow.insertBefore(status, connection);
  const panelAdd = button(doc, t("+ 멤버 추가"), () => { if (current) { setPanel(false); actions.add(current.conv_id); } }, "rc-chip-btn");
  function section(label: string, ...nodes: HTMLElement[]) {
    const part = el(doc, "section", "rc-room-section");
    part.append(el(doc, "h4", "", label), ...nodes); sheet.append(part);
  }
  sheet.append(button(doc, t("닫기"), () => setPanel(false), "rc-room-close"));
  section(t("멤버"), pills, panelAdd);
  section(t("응답 전달"), roomMode.element);
  section("HOP", forwarding);
  panel.append(sheet); header.append(headerRow, panel);
  let previousFocus: HTMLElement | null = null;
  function setPanel(open: boolean) {
    if (open && current?.conv_kind !== "group") return;
    const closing = !open && !panel.hidden;
    if (open && panel.hidden) previousFocus = doc.activeElement as HTMLElement | null;
    if (open && panel.hidden) doc.addEventListener("keydown", dismissPanel);
    else if (!open && !panel.hidden) doc.removeEventListener("keydown", dismissPanel);
    panel.hidden = !open;
    trigger.setAttribute("aria-expanded", String(open)); status.setAttribute("aria-expanded", String(open));
    if (open) sheet.focus();
    else if (closing) {
      const restoreFocus = previousFocus;
      previousFocus = null;
      if (restoreFocus?.isConnected) restoreFocus.focus();
    }
  }
  panel.addEventListener("click", (event) => { if (event.target === panel) setPanel(false); });
  function dismissPanel(event: KeyboardEvent) {
    if (event.key === "Escape" && !panel.hidden) { event.preventDefault(); setPanel(false); }
  }
  const gap = el(doc, "div", "rc-gap-banner"); gap.hidden = true; gap.setAttribute("role", "status");
  const gapText = el(doc, "div", "rc-gap-text");
  gapText.append(el(doc, "strong", "", t("이력 누락")), el(doc, "span", "", t("릴레이 보관 기간이 지나 일부 메시지가 만료되었습니다. 다시 동기화하거나 백업을 확인하세요.")));
  const gapActions = el(doc, "div", "rc-gap-actions");
  gapActions.append(iconButton(doc, "refresh", t("다시 동기화"), () => actions.syncGap?.()),
    iconButton(doc, "close", t("이력 누락 배너 닫기"), () => actions.dismissGap?.()));
  gap.append(icon(doc, "warning"), gapText, gapActions);
  const flush = el(doc, "div", "rc-flush-bar"); const flushText = el(doc, "span");
  flush.append(flushText, button(doc, t("전달하기"), () => { if (current) actions.run(() => broker.flushPendingGroupReplies(current!.conv_id)); }, "rc-primary"),
    button(doc, t("건너뛰기"), () => { if (current) actions.run(() => broker.skipPendingGroupReplies(current!.conv_id)); }));
  const loop = el(doc, "div", "rc-loop-banner");
  loop.append(el(doc, "span", "rc-loop-title", t("연속 응답 일시정지")), button(doc, t("+4 hops 계속"), () => { if (current) actions.run(() => broker.continueHops(current!.conv_id)); }),
    button(doc, t("음소거"), () => { if (current) actions.run(() => broker.setMuted(current!.conv_id, true)); }));
  const timeline = createTimeline(doc, t, actions.attachments?.cards, actions.locale);
  const files = actions.attachments?.composer;
  const working = el(doc, "div", "rc-working", "Working");
  working.hidden = true; working.setAttribute("role", "status"); working.setAttribute("aria-live", "polite");
  const dots = el(doc, "span", "rc-working-dots", "•••"); dots.setAttribute("aria-hidden", "true"); working.append(dots);
  const composer = el(doc, "form", "rc-composer"); const input = el(doc, "textarea", "rc-input rc-composer-input");
  input.rows = 1; input.placeholder = t("메시지를 입력하세요"); input.setAttribute("aria-label", input.placeholder); input.title = t("Enter: 줄바꿈 · Ctrl/⌘+Enter: 전송"); input.setAttribute("aria-description", input.title);
  const drafts = new Map<string, string>();
  const send = iconButton(doc, "send", t("전송"), () => submit(), "rc-send-btn");
  let sending = false;
  function submit() {
    const attaching = !!current && !!files?.count(current.conv_id);
    if (!current || current.read_only || (!input.value.trim() && !attaching) || sending) return;
    const id = current.conv_id; const text = input.value;
    sending = true; send.disabled = true;
    actions.run(async () => {
      try {
        if (!attaching) await broker.sendHumanMessage(id, text);
        else if (!await files!.send(id, text)) return;
        if (current?.conv_id === id) timeline.scrollToBottom();
        if (drafts.get(id) === text) drafts.delete(id);
        if (current?.conv_id === id && input.value === text) { input.value = ""; grow(); }
      } finally { sending = false; send.disabled = !current || current.read_only; }
    });
  }
  function grow() {
    if (!input.style) return;
    input.style.height = "auto";
    input.style.height = Math.min(108, Math.max(24, input.scrollHeight)) + "px";
  }
  input.addEventListener("input", () => { if (current) drafts.set(current.conv_id, input.value); grow(); });
  input.addEventListener("keydown", (event) => { if (event.key === "Enter" && (event.ctrlKey || event.metaKey) && !event.isComposing && event.keyCode !== 229) { event.preventDefault(); submit(); } });
  composer.addEventListener("submit", (event) => { event.preventDefault(); submit(); }); const well = el(doc, "div", "rc-composer-well"); well.append(input, send); composer.append(well);
  if (files) { well.insertBefore(files.button, input); composer.insertBefore(files.tray, well); composer.insertBefore(files.picker, well); files.bind(element, input); }
  const empty = el(doc, "div", "rc-empty");
  const emptyCard = el(doc, "div", "rc-empty-card");
  const emblem = el(doc, "div", "rc-empty-emblem"); emblem.append(icon(doc, "chat"));
  const emptyActions = el(doc, "div", "rc-empty-actions");
  emptyActions.append(button(doc, t("PC 추가"), () => actions.pair?.(), "rc-primary"),
    button(doc, t("주소록에서 세션 선택"), () => actions.addressbook?.()));
  if (actions.capabilities?.serve) emptyActions.append(button(doc, t("모바일 연결 (Serve)"), () => actions.serve?.()));
  emptyCard.append(emblem, el(doc, "h3", "", t("에이전트와 대화를 시작해 보세요")),
    el(doc, "p", "", t("PC를 페어링하거나 주소록에서 세션을 선택해 첫 대화를 여세요.")), emptyActions);
  if (actions.capabilities?.railDragDrop) emptyCard.append(el(doc, "p", "rc-empty-footnote", t("왼쪽 세션 레일에서 세션을 끌어와 대화를 열 수 있습니다.")));
  empty.append(emptyCard);
  element.append(header, gap, flush, loop, empty, timeline.element, working, composer);
  if (actions.attachments?.banner) element.insertBefore(actions.attachments.banner, gap);
  const pillViews = new WeakMap<HTMLElement, { badge: HTMLElement; label: HTMLElement; spinner: HTMLElement; remove: HTMLButtonElement }>();
  return { element, input,
    destroy() { setPanel(false); timeline.destroy(); },
    nearBottom: timeline.nearBottom, scrollToBottom: timeline.scrollToBottom,
    setLayout(layout: RemoteLayoutMode) { element.dataset.layout = layout; grow(); },
    setGap(value: boolean) { gap.hidden = !value || !current; },
    update(room: ConversationView | undefined, messages: ChatMessage[], data: ChatData) {
    if (current?.conv_id !== room?.conv_id) { setPanel(false); if (current) drafts.set(current.conv_id, input.value); input.value = room ? drafts.get(room.conv_id) ?? "" : ""; grow(); }
    const stick = timeline.nearBottom();
    current = room; files?.update(room, !!room?.read_only);
    working.hidden = !room || !room.members.some((m) => memberContact(m, data.contacts)?.turn_state === "busy");
    if (!working.hidden && stick) timeline.scrollToBottom();
    header.hidden = !room; composer.hidden = !room; timeline.element.hidden = !room; empty.hidden = !!room;
    flush.hidden = !room?.pending_flush_event_ids.length || !!room?.auto_flush || !!room?.hop_unlimited || (!!room && isDaemonRoom(room)); loop.hidden = !room || room.conv_kind !== "group" || !room.hop_paused;
    if (!room) { headerActivity.update({ subagents: 0, bgTasks: 0 }); gap.hidden = true; delete element.dataset.dropConv; return; }
    if (actions.capabilities?.railDragDrop && !room.read_only) element.dataset.dropConv = room.conv_id; else delete element.dataset.dropConv;
    const adapters = [...new Set(room.members.map((m) => m.host_id))]
      .filter((id) => data.hosts.some((h) => h.host_id === id && !h.is_local && h.status !== "revoked"))
      .map((id) => broker.getAdapter(id));
    connection.hidden = reconnect.hidden = !adapters.length;
    const states = adapters.map((a) => a?.connectionState ?? "disconnected");
    const state = states.every((s) => s === "connected") ? "connected" : states.some((s) => s === "connecting" || s === "reconnecting") ? "reconnecting" : "disconnected";
    connection.dataset.state = state;
    connection.title = t(state === "connected" ? "연결됨" : state === "reconnecting" ? "재연결 중" : "연결 끊김");
    connection.setAttribute("aria-label", connection.title);
    setText(title, `${roomTitle(room, data.contacts, t)}${room.conv_kind === "group" ? ` · ${room.members.length}${t("명")}` : ""}`);
    setText(subtitle, room.read_only ? t("종료됨 (읽기 전용)") : room.conv_kind === "dm" && room.members[0] ? memberContext(room.members[0], data.contacts, data.hosts) : "");
    headerActivity.update(room.read_only ? { subagents: 0, bgTasks: 0 } : sumActivityCounts(room.members, data.contacts));
    const dmHost = room.conv_kind === "dm" ? room.members[0]?.host_id : undefined;
    avatar.classList?.toggle("is-svg", !!dmHost);
    if (dmHost) renderSessionAvatar(doc, avatar, { hostId: dmHost, sessionReplyId: room.members[0]?.session_reply_id, convId: room.conv_id, colors: data.colors }, 28);
    else { clearSessionAvatar(avatar); applyHostColor(avatar, undefined, data.colors); setText(avatar, room.conv_kind === "group" ? String(room.members.length) : roomTitle(room, data.contacts, t).slice(0, 1)); }
    mute.title = t(room.muted ? "음소거 해제" : "음소거"); mute.setAttribute("aria-label", mute.title); mute.setAttribute("aria-pressed", String(room.muted));
    pushMute.title = t(room.push_muted ? "알림 음소거 해제" : "알림 음소거"); pushMute.setAttribute("aria-label", pushMute.title); pushMute.setAttribute("aria-pressed", String(!!room.push_muted));
    const group = room.conv_kind === "group";
    header.dataset.group = String(group);
    if (group) headerActivity.element.hidden = true;
    trigger.hidden = !group; chevron.hidden = !group; status.hidden = !group;
    if (group) trigger.insertBefore(title, chevron); else titleBox.insertBefore(title, trigger);
    if (!group) setPanel(false);
    busy.hidden = !group || working.hidden;
    panelAdd.disabled = room.read_only;
    const relayState = room.forwarding_stopped ? "stopped" : room.hop_unlimited ? "unlimited" : isDaemonRoom(room) ? "daemon" : "pwa";
    status.dataset.state = relayState;
    setText(status, relayState === "stopped" ? t("전달 일시정지됨") : relayState === "unlimited" ? t("무제한 HOP") : "●");
    status.title = t(isDaemonRoom(room) ? "호스트가 응답을 전달합니다" : "이 기기가 응답을 전달합니다");
    status.setAttribute("aria-label", status.textContent === "●" ? status.title : status.textContent!);
    if (group) status.dataset.warning = String(!isDaemonRoom(room) && !broker.getRoomFanoutEligibility(room.conv_id).eligible);
    roomMode.update(room, data.hosts);
    auto.hidden = room.conv_kind !== "group" || isDaemonRoom(room); auto.title = `Auto-Flush: ${room.auto_flush ? "ON" : "OFF"}`; auto.setAttribute("aria-label", auto.title); auto.setAttribute("aria-pressed", String(room.auto_flush));
    forwarding.hidden = room.conv_kind !== "group";
    unlimited.setAttribute("aria-pressed", String(!!room.hop_unlimited)); unlimited.disabled = room.read_only;
    unlimited.title = t(isDaemonRoom(room) ? "호스트가 앱 없이도 계속 전달합니다" : "앱이 열려 있는 동안 자동 재시도");
    setText(stopForwarding, t(room.forwarding_stopped ? "전달 재개" : "전달 중지"));
    stopForwarding.setAttribute("aria-label", stopForwarding.textContent ?? "");
    stopForwarding.setAttribute("aria-pressed", String(!!room.forwarding_stopped)); stopForwarding.disabled = room.read_only;
    auto.disabled = !!room.hop_unlimited;
    add.disabled = room.read_only; pills.hidden = room.conv_kind !== "group";
    const members = room.conv_kind === "group" ? room.members.map((member) => ({ member, color: data.colors?.[member.host_id], busy: memberContact(member, data.contacts)?.turn_state === "busy",
      label: [memberContact(member, data.contacts)?.session_label, memberContext(member, data.contacts, data.hosts, true)].filter(Boolean).join(" · "),
      harness: memberContact(member, data.contacts)?.harness ?? "",
      tooltip: [memberContact(member, data.contacts)?.session_label, memberContext(member, data.contacts, data.hosts)].filter(Boolean).join(" · "), readOnly: room.read_only, convId: room.conv_id })) : [];
    reconcileKeyedChildren(pills, members, (x) => `${x.convId}::${memberKey(x.member)}`, (item) => {
      const pill = el(doc, "span", "rc-member-pill"); const label = el(doc, "span", "rc-member-text"); const badge = el(doc, "span", "rc-hb");
      const member: MemberRef = item.member;
      const remove = button(doc, "×", () => { if (current) actions.run(() => broker.removeMemberFromConversation(current!.conv_id, member)); }, "rc-member-remove");
      const spinner = el(doc, "span", "rc-member-spinner"); spinner.setAttribute("role", "status");
      pill.append(badge, label, spinner, remove); pillViews.set(pill, { badge, label, spinner, remove }); return pill;
    }, (pill, item) => { const v = pillViews.get(pill)!; applyHostColor(pill, item.member.host_id, data.colors);
      v.spinner.hidden = !item.busy; v.spinner.title = `${item.label} · ${t("작업 중")}`; v.spinner.setAttribute("aria-label", v.spinner.title);
      setText(v.badge, harnessShort(item.harness)); setText(v.label, item.label); pill.title = item.tooltip; v.remove.disabled = item.readOnly; v.remove.setAttribute("aria-label", `${item.label} ${t("제외")}`); });
    setText(flushText, `${room.pending_flush_event_ids.length}${t("건의 응답 전달 확인")}`);
    input.disabled = room.read_only; send.disabled = room.read_only || sending;
    timeline.update(messages, room, data);
  } };
}
