import { createChat, createConversationList } from "./ui-chat.ts";
import { createDirectory } from "./ui-directory.ts";
import { button, el, setText } from "./ui-dom.ts";
import { createModals } from "./ui-modals.ts";
import { createServe } from "./ui-serve.ts";
import { injectRemoteChatStyles } from "./ui-styles.ts";
import { translator } from "./ui-strings.ts";
import type { ChatMessage, DragPayload, MountedRemoteChat, MountOptions } from "./types.ts";

export function parseDragPayload(raw: string): DragPayload | null {
  try {
    const value: unknown = JSON.parse(raw);
    if (!value || typeof value !== "object") return null;
    const p = value as Record<string, unknown>;
    if (!["session", "branch", "workspace"].includes(String(p.kind)) || !Array.isArray(p.sessionIds)
      || !p.sessionIds.length || p.sessionIds.some((id) => typeof id !== "string" || !id)) return null;
    return { kind: p.kind as DragPayload["kind"], sessionIds: [...new Set(p.sessionIds as string[])], label: typeof p.label === "string" ? p.label : undefined };
  } catch { return null; }
}

export function mountRemoteChat(element: HTMLElement, options: MountOptions, mode: MountedRemoteChat["mode"]): MountedRemoteChat {
  const doc = element.ownerDocument; const broker = options.broker; const t = translator(options);
  injectRemoteChatStyles(doc);
  const root = el(doc, "div", "rc-root"); root.dataset.mode = mode;
  const shell = el(doc, "div", "rc-shell"); shell.dataset.pane = "list";
  const rail = el(doc, "nav", "rc-icon-rail"); rail.setAttribute("aria-label", t("채팅"));
  const railTop = el(doc, "div", "rc-rail-group"); const railBottom = el(doc, "div", "rc-rail-group"); rail.append(railTop, railBottom);
  const middle = el(doc, "section", "rc-mid-col");
  const heading = el(doc, "header", "rc-mid-header"); const title = el(doc, "h2", "rc-mid-title"); const controls = el(doc, "div", "rc-row"); heading.append(title, controls);
  const scroller = el(doc, "div", "rc-mid-scroll"); middle.append(heading, scroller);
  let tab: "chats" | "addressbook" | "serve" = "chats";
  let visible = !element.closest("[hidden]");
  let selected: string | undefined; let destroyed = false; let renderQueued = false;
  let drag: DragPayload | null = null; let dragging = false; let hover: HTMLElement | undefined;
  const messages = new Map<string, ChatMessage>();
  const notice = el(doc, "div", "rc-toast"); notice.hidden = true; notice.setAttribute("role", "status");
  const noticeText = el(doc, "span"); notice.append(noticeText, button(doc, "×", () => { notice.hidden = true; }));
  function report(cause: unknown) { if (!destroyed) { setText(noticeText, cause instanceof Error ? cause.message : String(cause)); notice.hidden = false; } }
  function run(task: () => Promise<unknown>) { void task().catch(report); }
  function select(id: string) {
    selected = id; shell.dataset.pane = "chat";
    if (visible && !doc.hidden) broker.setActiveConversation(id);
    openTab("chats", false); render(); chat.input.focus();
  }
  const modals = createModals(root, options, mode, t, select);
  const chat = createChat(doc, broker, t, {
    back() { shell.dataset.pane = "list"; broker.setActiveConversation(); },
    add(id) { modals.picker(id); }, run,
  });
  const listPane = el(doc, "div", "rc-list-pane");
  const drop = el(doc, "div", "rc-new-room-dropzone"); drop.dataset.dropNew = "true"; drop.hidden = true;
  const dropLabel = el(doc, "strong", "", t("+ 여기에 놓아 새 채팅방 만들기")); const dropSub = el(doc, "span", "rc-drop-sub"); drop.append(dropLabel, dropSub);
  const list = createConversationList(doc, broker, t, select); listPane.append(drop, list.element);
  const directory = createDirectory(doc, mode, t, (contact) => run(async () => { const room = await broker.openOrCreateDM(contact); select(room.conv_id); }));
  const serveDot = el(doc, "span", "rc-serve-dot"); serveDot.hidden = true;
  const serve = mode === "desktop" ? createServe(root, options, t, run, (status) => { serveDot.hidden = status.connection_state !== "connected"; }) : undefined;
  scroller.append(listPane, directory.element); if (serve) scroller.append(serve.element);
  const navButtons = new Map<string, HTMLButtonElement>();
  function nav(label: string, glyph: string, group: HTMLElement, action: () => void) {
    const btn = button(doc, "", action, "rc-rail-btn"); btn.title = t(label); btn.setAttribute("aria-label", t(label));
    btn.append(el(doc, "span", "rc-rail-glyph", glyph), el(doc, "span", "rc-rail-label", t(label))); group.append(btn); return btn;
  }
  const chatsButton = nav("채팅", "☷", railTop, () => openTab("chats")); navButtons.set("chats", chatsButton);
  const unread = el(doc, "span", "rc-unread-pill"); unread.hidden = true; chatsButton.append(unread);
  navButtons.set("addressbook", nav("주소록", "▤", railTop, () => openTab("addressbook")));
  nav("PC 추가", "+", railBottom, () => modals.pair());
  if (serve) { const btn = nav("Serve", "◉", railBottom, () => openTab("serve")); btn.dataset.rcTab = "serve"; btn.append(serveDot); navButtons.set("serve", btn); }
  const newRoom = button(doc, t("+ 새 단톡방"), () => modals.picker(), "rc-primary");
  const backup = button(doc, t("백업/가져오기"), () => modals.backup());
  const push = button(doc, t("알림"), () => run(async () => {
    const controller = options.pushController; if (!controller) return;
    push.disabled = true;
    try { if (await controller.isEnabled()) await controller.disable(); else await controller.enable(); await refreshPush(); }
    finally { push.disabled = false; }
  }));
  async function refreshPush() { if (options.pushController) push.setAttribute("aria-pressed", String(await options.pushController.isEnabled())); }
  push.hidden = mode !== "mobile" || !options.pushController;
  const theme = button(doc, t("테마"), () => {
    const current = root.dataset.theme ?? doc.documentElement.dataset.theme ?? "dark";
    root.dataset.theme = current === "light" ? "dark" : "light";
    theme.setAttribute("aria-pressed", String(root.dataset.theme === "light"));
  }); theme.hidden = mode !== "mobile";
  const close = button(doc, t("닫기"), () => { broker.setActiveConversation(); modals.close(); serve?.setVisible(false); options.onClose?.(); }); close.hidden = !options.onClose;
  controls.append(newRoom, backup, push, theme, close);
  shell.append(rail, middle, chat.element); root.append(shell, notice); element.append(root); element.dataset.remoteChatMode = mode;
  function openTab(next: typeof tab, resetPane = true) {
    if (destroyed) return;
    const changed = tab !== next;
    tab = next === "serve" && mode === "mobile" ? "chats" : next;
    if (mode === "mobile" && resetPane) { shell.dataset.pane = "list"; broker.setActiveConversation(); }
    setText(title, t(tab === "chats" ? "채팅" : tab === "addressbook" ? "주소록" : "Serve"));
    newRoom.hidden = tab !== "chats"; backup.hidden = tab !== "addressbook";
    listPane.hidden = tab !== "chats"; directory.element.hidden = tab !== "addressbook";
    if (serve) { serve.element.hidden = tab !== "serve"; serve.setVisible(visible && tab === "serve"); if (changed && tab === "serve") run(serve.refresh); }
    navButtons.forEach((btn, key) => btn.setAttribute("aria-pressed", String(key === tab)));
  }
  function render() {
    if (destroyed) return;
    const rooms = broker.listConversations();
    if (selected && !rooms.some((c) => c.conv_id === selected)) { selected = undefined; broker.setActiveConversation(); }
    if (!selected && mode === "desktop") {
      selected = rooms[0]?.conv_id;
      if (visible && selected && !doc.hidden) broker.setActiveConversation(selected);
    }
    const data = { contacts: broker.listContacts(), hosts: broker.listHosts() };
    const previews = new Map<string, string>();
    const timeline: ChatMessage[] = [];
    for (const message of [...messages.values()].sort((a, b) => a.ts.localeCompare(b.ts) || a.event_id.localeCompare(b.event_id))) {
      if (message.role === "forward") continue;
      if (message.role !== "divider") previews.set(message.conv_id, message.text);
      if (message.conv_id === selected) timeline.push(message);
    }
    list.update(rooms, selected, data, previews); directory.update(data.hosts, data.contacts);
    chat.update(rooms.find((room) => room.conv_id === selected), timeline, data);
    if (tab === "serve") serve?.updateSessions();
    const count = broker.getTotalUnreadCount(); setText(unread, String(count)); unread.hidden = !count;
  }
  function queueRender() {
    if (renderQueued || destroyed) return; renderQueued = true;
    queueMicrotask(() => { renderQueued = false; render(); });
  }
  async function loadMessages() {
    const loaded = await broker.store.listMessages(); if (destroyed) return;
    for (const message of loaded) {
      const current = messages.get(message.event_id);
      if (!current || current.updated_at < message.updated_at) messages.set(message.event_id, message);
    }
    render();
  }
  const stop = broker.subscribe((change) => {
    if (change.type === "message") messages.set(change.message.event_id, change.message);
    if (change.type === "unread") options.onUnreadChange?.(change.total);
    if (change.type === "directory" && change.hostId === options.localAdapter?.hostId) options.onLocalDirectoryChange?.(change.contacts.filter((c) => c.host_id === change.hostId));
    if (change.type === "adapter" && change.event.type === "state" && change.event.state === "connected"
      && !broker.getAdapter(change.hostId)?.isLocal && options.pushController) {
      run(async () => { if (await options.pushController!.isEnabled()) await options.pushController!.sync?.(); });
    }
    if (change.type === "reload") run(loadMessages);
    if (change.type === "error") report(change.error);
    if (change.type === "adapter" && change.event.type === "error") report(change.event.message ?? change.event.code);
    queueRender();
  });
  const listeners = new AbortController(); const signal = listeners.signal;
  function setRailDragState(payload: DragPayload | null) {
    drag = payload ? parseDragPayload(JSON.stringify(payload)) : null; dragging = !!drag;
    drop.hidden = !dragging || mode !== "desktop";
    setText(dropSub, drag ? `${drag.label ?? ""} · ${drag.sessionIds.length}${t("개 세션")}` : "");
    if (!dragging) { hover?.classList.remove("rc-drop-hover"); hover = undefined; }
  }
  function pointerTarget(x: number, y: number) {
    const hit = doc.elementFromPoint(x, y);
    return hit && root.contains(hit) ? hit : null;
  }
  function moveRailPointer(x: number, y: number) {
    const hit = pointerTarget(x, y);
    if (hit && drag) openTab("chats", false);
    const target = hit?.closest<HTMLElement>("[data-drop-new],[data-drop-conv]");
    if (target !== hover) { hover?.classList.remove("rc-drop-hover"); hover = target ?? undefined; hover?.classList.add("rc-drop-hover"); }
    return !!hit;
  }
  function dropRailPointer(x: number, y: number) {
    moveRailPointer(x, y);
    const payload = drag, target = hover;
    if (!payload || !target) return false;
    setRailDragState(null);
    run(async () => { const room = await broker.handleRailDrop(payload, target.dataset.dropConv); select(room.conv_id); });
    return true;
  }
  root.addEventListener("dragover", (event) => {
    if (mode !== "desktop" || (!drag && !event.dataTransfer?.types.includes("application/x-ws-drag"))) return;
    event.preventDefault();
    if (event.dataTransfer) event.dataTransfer.dropEffect = "copy";
    const parsed = parseDragPayload(event.dataTransfer?.getData("application/x-ws-drag") ?? "");
    if (parsed) setRailDragState(parsed);
    else { dragging = true; drop.hidden = false; }
    openTab("chats", false);
    const target = (event.target as Element).closest<HTMLElement>("[data-drop-new],[data-drop-conv]");
    if (target !== hover) { hover?.classList.remove("rc-drop-hover"); hover = target ?? undefined; hover?.classList.add("rc-drop-hover"); }
  }, { signal });
  root.addEventListener("dragleave", (event) => {
    if (!(event.relatedTarget instanceof Node) || !root.contains(event.relatedTarget)) { hover?.classList.remove("rc-drop-hover"); hover = undefined; }
  }, { signal });
  root.addEventListener("drop", (event) => {
    if (mode !== "desktop") return;
    const payload = parseDragPayload(event.dataTransfer?.getData("application/x-ws-drag") ?? "") ?? drag;
    const target = (event.target as Element).closest<HTMLElement>("[data-drop-new],[data-drop-conv]");
    setRailDragState(null);
    if (!payload || !target) return;
    event.preventDefault(); event.stopPropagation();
    run(async () => { const room = await broker.handleRailDrop(payload, target.dataset.dropConv); select(room.conv_id); });
  }, { signal });
  doc.addEventListener("dragend", () => setRailDragState(null), { signal });
  doc.addEventListener("visibilitychange", () => {
    broker.setActiveConversation(visible && !doc.hidden && selected && (mode === "desktop" || shell.dataset.pane === "chat") ? selected : undefined);
  }, { signal });
  openTab("chats"); render();
  run(async () => { await broker.ready; await loadMessages(); options.onUnreadChange?.(broker.getTotalUnreadCount()); await refreshPush(); await serve?.refresh(); });
  return { mode, element, broker, setRailDragState, moveRailPointer, dropRailPointer, openTab,
    setVisible(value: boolean) {
      visible = value;
      serve?.setVisible(visible && tab === "serve");
      broker.setActiveConversation(visible && !doc.hidden && selected ? selected : undefined);
    },
    refreshServe: async () => { await serve?.refresh(); },
    focusLatestUnread() {
      const rooms = broker.listConversations(); const room = rooms.find((c) => broker.getUnreadCount(c.conv_id) > 0) ?? rooms[0];
      if (room) select(room.conv_id);
    },
    destroy() { if (destroyed) return; destroyed = true; stop(); listeners.abort(); modals.close(); serve?.destroy(); broker.setActiveConversation(); root.remove(); delete element.dataset.remoteChatMode; },
  };
}
