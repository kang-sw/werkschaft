import { installZoomGuard } from "./ui-zoom-guard.ts";
import { dismissConversationNotifications } from "./notifications.ts";
import { createAccountEnrollment } from "./ui-account-enroll.ts";
import { RemoteRelayHostAdapter } from "./adapters.ts";
import { createAccountApprover } from "./ui-account-approver.ts";
import { createMeshNotices } from "./ui-mesh-controls.ts";
import { createAttachmentMount, createAttachmentUI } from "./ui-attachments-mount.ts";
import type { AttachmentMount } from "./ui-attachments-mount.ts";
import { createChat, createConversationList } from "./ui-chat.ts";
import { createDirectory } from "./ui-directory.ts";
import { button, el, reconcileKeyedChildren, setText } from "./ui-dom.ts";
import { icon, iconButton } from "./ui-icons.ts";
import type { RemoteIcon } from "./ui-icons.ts";
import { createModals } from "./ui-modals.ts";
import { createPushPreviewSelector } from "./ui-push-preview.ts";
import { createServe } from "./ui-serve.ts";
import { injectRemoteChatStyles } from "./ui-styles.ts";
import { formatRemoteError, translator } from "./ui-strings.ts";
import type { ChatMessage, DragPayload, MountedRemoteChat, MountOptions, RemoteHostCapabilities, RemoteLayoutMode } from "./types.ts";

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

/** Touch devices must not get the on-screen keyboard just from opening a room. */
export function shouldAutoFocusComposer(mode: MountedRemoteChat["mode"], win: Pick<Window, "matchMedia"> | null | undefined): boolean {
  if (mode === "mobile") return false;
  try { return !win?.matchMedia?.("(pointer: coarse)")?.matches; } catch { return true; }
}

export function mountRemoteChat(element: HTMLElement, options: MountOptions, mode: MountedRemoteChat["mode"], attachments?: AttachmentMount): MountedRemoteChat {
  const doc = element.ownerDocument; const broker = options.broker; const t = translator(options);
  attachments ??= createAttachmentMount(broker);
  try {
  const capabilities: RemoteHostCapabilities = {
    serve: mode === "desktop", railDragDrop: mode === "desktop", closeDrawer: mode === "desktop",
    pwaOriginOverride: mode === "desktop", pushNotifications: mode === "mobile", themeToggle: mode === "mobile",
    localDaemon: mode === "desktop", deviceKind: mode === "desktop" ? "desktop" : "pwa", ...options.capabilities,
  };
  const media = mode === "mobile" && !options.layout ? doc.defaultView?.matchMedia?.("(min-width: 768px)") : undefined;
  let layout: RemoteLayoutMode = mode === "desktop" ? "tablet" : options.layout ?? (media?.matches ? "tablet" : "mobile");
  const resolvedOptions = { ...options, capabilities };
  injectRemoteChatStyles(doc);
  const stopZoomGuard = capabilities.deviceKind === "pwa" ? installZoomGuard(doc) : () => {};
  const root = el(doc, "div", "rc-root"); root.dataset.mode = mode;
  const shell = el(doc, "div", "rc-shell"); shell.dataset.pane = "list";
  const rail = el(doc, "nav", "rc-icon-rail"); rail.setAttribute("aria-label", t("채팅"));
  const railTop = el(doc, "div", "rc-rail-group"); const railBottom = el(doc, "div", "rc-rail-group"); rail.append(railTop, railBottom);
  const middle = el(doc, "section", "rc-mid-col");
  const heading = el(doc, "header", "rc-mid-header"); const title = el(doc, "h2", "rc-mid-title"); const controls = el(doc, "div", "rc-row"); heading.append(title, controls);
  const scroller = el(doc, "div", "rc-mid-scroll");
  const tabs = el(doc, "nav", "rc-mob-tabbar"); tabs.setAttribute("aria-label", t("하단 탭"));
  middle.append(heading, scroller, tabs);
  let tab: "chats" | "addressbook" | "serve" | "settings" = "chats";
  let visible = !element.closest("[hidden]");
  let selected: string | undefined; let destroyed = false; let renderQueued = false;
  let drag: DragPayload | null = null; let dragging = false; let hover: HTMLElement | undefined;
  const messages = new Map<string, ChatMessage>();
  const gaps = new Map<string, number>();
  const notice = el(doc, "div", "rc-toast"); notice.hidden = true; notice.setAttribute("role", "status");
  const noticeText = el(doc, "span"); notice.append(noticeText, iconButton(doc, "close", t("닫기"), () => { notice.hidden = true; }));
  const meshNotices = createMeshNotices({ doc, t });
  function report(cause: unknown) { if (!destroyed) { setText(noticeText, formatRemoteError(cause, t)); notice.hidden = false; } }
  function run(task: () => Promise<unknown>) { void task().catch(report); }
  function activeConversation() {
    return visible && !doc.hidden && selected && tab !== "serve" && (layout === "tablet" || shell.dataset.pane === "chat") ? selected : undefined;
  }
  function syncActive() {
    root.dataset.motionPaused = String(!visible || doc.hidden);
    broker.setActiveConversation(activeConversation());
  }
  function showList() { shell.dataset.pane = "list"; syncActive(); }
  function readHistory(): History | undefined {
    try { return doc.defaultView?.history; } catch { return undefined; }
  }
  const history = readHistory();
  function popstate(event: PopStateEvent) {
    if (layout !== "mobile") return;
    if (event.state?.rcView === "chat" && broker.getConversation(event.state.roomId)) {
      selected = event.state.roomId; shell.dataset.pane = "chat"; syncActive(); render();
    } else showList();
  }
  doc.defaultView?.addEventListener?.("popstate", popstate);
  function select(id: string, keepAddressBook = false) {
    if (layout === "mobile") {
      try { const state = { rcView: "chat", roomId: id }; if (history?.state?.rcView === "chat") history.replaceState(state, ""); else history?.pushState(state, ""); } catch { /* Restricted history keeps direct navigation. */ }
    }
    selected = id; shell.dataset.pane = "chat";
    if (!(keepAddressBook && layout === "tablet")) openTab("chats", false);
    syncActive(); render(); chat.scrollToBottom();
    if (shouldAutoFocusComposer(mode, doc.defaultView) && !chat.input.disabled) chat.input.focus();
  }
  const modals = createModals(root, resolvedOptions, mode, t, select);
  const attachmentUI = createAttachmentUI(doc, t, broker, modals, undefined, attachments);
  const chat = createChat(doc, broker, t, {
    attachments: attachmentUI.chat, locale: options.locale ?? "ko",
    back() {
      try { if (layout === "mobile" && history?.state?.rcView === "chat") { history.back(); return; } } catch { /* Fall back to the list. */ }
      showList();
    },
    add(id) { modals.picker(id); }, run, capabilities,
    pair() { modals.pair(); }, addressbook() { openTab("addressbook"); }, serve() { openTab("serve"); },
    options(id, roomInfo) { modals.chatOptions(id, roomInfo); },
    dismissGap() {
      const room = broker.getConversation(selected ?? "");
      for (const member of room?.members ?? []) gaps.delete(member.host_id);
      render();
    },
    syncGap() { run(async () => {
      const room = broker.getConversation(selected ?? "");
      for (const hostId of new Set(room?.members.filter((m) => gaps.has(m.host_id)).map((m) => m.host_id))) {
        const adapter = broker.getAdapter(hostId); if (adapter && !adapter.isLocal) adapter.disconnect();
      }
      await broker.connect();
    }); },
  });
  const viewport = mode === "mobile" ? doc.defaultView?.visualViewport : undefined;
  let viewportFrame: number | undefined;
  const syncViewport = () => {
    if (viewportFrame !== undefined || !viewport) return;
    const stick = chat.nearBottom();
    viewportFrame = doc.defaultView!.requestAnimationFrame(() => {
      viewportFrame = undefined;
      if (viewport.scale && Math.abs(viewport.scale - 1) > 0.01) return;
      Object.assign(element.style, { top: viewport.offsetTop + "px", left: viewport.offsetLeft + "px", width: viewport.width + "px", height: viewport.height + "px" });
      if (stick) chat.scrollToBottom();
    });
  };
  if (viewport) { viewport.addEventListener("resize", syncViewport); viewport.addEventListener("scroll", syncViewport); syncViewport(); }
  chat.element.className += " rc-mob-chat-screen";
  const listPane = el(doc, "div", "rc-list-pane");
  const drop = el(doc, "div", "rc-new-room-dropzone"); drop.dataset.dropNew = "true"; drop.hidden = true;
  const dropLabel = el(doc, "strong", "", t("+ 여기에 놓아 새 채팅방 만들기")); const dropSub = el(doc, "span", "rc-drop-sub"); drop.append(dropLabel, dropSub);
  const list = createConversationList(doc, broker, t, select, capabilities.railDragDrop);
  const listEmpty = el(doc, "div", "rc-list-empty");
  listEmpty.append(icon(doc, "chat"), el(doc, "strong", "", t("진행 중인 대화가 없습니다")),
    el(doc, "p", "", t("주소록에서 세션을 선택하거나 PC를 추가하세요.")),
    button(doc, t("PC 추가"), () => modals.pair(), "rc-primary"),
    button(doc, t("주소록"), () => openTab("addressbook")));
  listPane.append(attachmentUI.listBanner, drop, list.element, listEmpty);
  const directory = createDirectory(doc, layout, t, (contact) => run(async () => { const room = await broker.openOrCreateDM(contact); select(room.conv_id, true); }), { get: () => broker.getHostColors(), save: (id, color) => run(() => broker.setHostColor(id, color)) });
  const serveDot = el(doc, "span", "rc-serve-dot"); serveDot.hidden = true;
  const serve = capabilities.serve ? createServe(root, resolvedOptions, t, run, (status) => { serveDot.hidden = status.connection_state !== "connected"; }, id => attachmentUI.viewer.purgeHostMemory(id)) : undefined;
  const settings = el(doc, "div", "rc-settings");
  const enroll = createAccountEnrollment({ doc, t, broker, report, visible, local: capabilities.deviceKind === "desktop" ? options.localAdapter : undefined });
  scroller.append(listPane, enroll.element, directory.element, settings); if (serve) scroller.append(serve.sidebarElement);
  const navButtons = new Map<string, HTMLButtonElement>();
  const mobileNav = new Map<string, HTMLButtonElement>();
  function nav(label: string, glyph: RemoteIcon, group: HTMLElement, action: () => void) {
    const btn = button(doc, "", action, "rc-rail-btn"); btn.title = t(label); btn.setAttribute("aria-label", t(label));
    btn.append(icon(doc, glyph), el(doc, "span", "rc-rail-label", t(label))); group.append(btn); return btn;
  }
  const chatsButton = nav("채팅", "chat", railTop, () => openTab("chats")); navButtons.set("chats", chatsButton);
  const unread = el(doc, "span", "rc-unread-pill"); unread.hidden = true; chatsButton.append(unread);
  navButtons.set("addressbook", nav("주소록", "addressbook", railTop, () => openTab("addressbook")));
  nav("PC 추가", "addPc", railBottom, () => modals.pair());
  if (serve) { const btn = nav("Serve", "serve", railTop, () => openTab("serve")); btn.dataset.rcTab = "serve"; btn.append(serveDot); navButtons.set("serve", btn); }
  for (const [key, label, glyph] of [["chats", t("채팅"), "chat"], ["addressbook", t("주소록"), "addressbook"], ["settings", t("설정"), "settings"]] as const) {
    const btn = nav(label, glyph, tabs, () => openTab(key)); btn.dataset.rcTab = key; mobileNav.set(key, btn);
  }
  const mobileUnread = el(doc, "span", "rc-unread-pill"); mobileUnread.hidden = true; mobileNav.get("chats")!.append(mobileUnread);
  const newRoom = iconButton(doc, "plus", t("+ 새 단톡방"), () => modals.picker());
  const backup = iconButton(doc, "backup", t("백업/가져오기"), () => modals.backup());
  const addPC = iconButton(doc, "addPc", t("PC 추가"), () => modals.pair());
  const refresh = iconButton(doc, "refresh", t("상태 새로고침"), () => run(async () => { await serve?.refresh(); }));
  controls.append(newRoom, backup, addPC, refresh);

  function settingsCard(label: string) {
    const card = el(doc, "section", "rc-settings-group"); card.append(el(doc, "h3", "rc-settings-heading", label)); settings.append(card); return card;
  }
  let themeName = "dark";
  const themeButtons = new Map<string, HTMLButtonElement>();
  let themeUtility: HTMLButtonElement | undefined;
  function setTheme(next: string, persist = true) {
    themeName = next === "light" ? "light" : "dark";
    doc.documentElement.dataset.theme = themeName;
    if (persist) { try { doc.defaultView?.localStorage.setItem("theme", themeName); } catch { /* Theme remains usable when browser storage is denied. */ } }
    const metas = [...doc.querySelectorAll<HTMLMetaElement>('meta[name="theme-color"]')];
    const meta = metas.shift() ?? doc.createElement("meta");
    meta.setAttribute("name", "theme-color"); meta.setAttribute("content", themeName === "light" ? "#e7e7e2" : "#111216");
    meta.removeAttribute("media"); for (const extra of metas) extra.remove();
    if (!meta.parentNode) doc.head.append(meta);
    themeButtons.forEach((btn, key) => btn.setAttribute("aria-pressed", String(key === themeName)));
    themeUtility?.setAttribute("aria-pressed", String(themeName === "light"));
  }
  if (capabilities.themeToggle) {
    themeName = doc.documentElement.dataset.theme ?? "dark";
    try { themeName = doc.defaultView?.localStorage.getItem("theme") || themeName; } catch { /* Restricted storage falls back to the current document theme. */ }
    const themeCard = settingsCard(t("화면 테마")); const segment = el(doc, "div", "rc-settings-theme");
    for (const [key, label] of [["dark", t("다크")], ["light", t("라이트")]] as const) {
      const btn = button(doc, t(label), () => setTheme(key)); themeButtons.set(key, btn); segment.append(btn);
    }
    themeCard.append(segment);
    themeUtility = nav("테마", "sun", railBottom, () => setTheme(themeName === "dark" ? "light" : "dark"));
    setTheme(themeName, false);
  }
  let pushEnabled = false; const pushControls: HTMLButtonElement[] = [];
  const diagnostics = el(doc, "p", "rc-diag"); const pushState = el(doc, "span", "rc-diag");
  function togglePush() { run(async () => {
    if (!options.pushController || options.swRegistrationError) return;
    pushControls.forEach((btn) => { btn.disabled = true; });
    try { if (await options.pushController.isEnabled()) await options.pushController.disable(); else await options.pushController.enable(); await refreshPush(); }
    finally { pushControls.forEach((btn) => { btn.disabled = !options.pushController || !!options.swRegistrationError; }); }
  }); }
  async function refreshPush() {
    if (!capabilities.pushNotifications) return;
    if (options.pushController && !options.swRegistrationError) pushEnabled = await options.pushController.isEnabled();
    if (destroyed) return;
    pushControls.forEach((btn) => { btn.setAttribute("aria-pressed", String(pushEnabled)); });
    setText(pushState, t(pushEnabled ? "알림 켜짐" : "알림 꺼짐"));
  }
  const swNoticeText = t("이 브라우저 환경에서는 오프라인 캐시와 Web Push를 사용할 수 없습니다. 설치된 앱 또는 보안 연결에서 다시 시도하세요.");
  if (capabilities.pushNotifications) {
    const pushCard = settingsCard(t("Web Push 및 Service Worker 진단"));
    const push = button(doc, t("알림"), togglePush); push.disabled = !options.pushController || !!options.swRegistrationError;
    const utility = nav("알림", "bell", railBottom, togglePush); utility.disabled = push.disabled;
    pushControls.push(push, utility); pushCard.append(push, pushState, diagnostics);
    pushCard.append(el(doc, "h4", "rc-settings-subheading", t("알림 미리보기")), createPushPreviewSelector(doc, broker, t, run).element);
    const permission = doc.defaultView?.Notification?.permission ?? t("사용할 수 없음");
    setText(diagnostics, "Service Worker: " + t(options.swRegistrationError ? "등록 실패" : options.pushController ? "준비됨" : "사용할 수 없음") + " · " + t("권한") + ": " + permission);
    if (options.swRegistrationError) {
      const warning = el(doc, "p", "rc-sw-notice", swNoticeText); pushCard.append(warning);
      nav("Service Worker 알림", "warning", railBottom, () => modals.notice(t("Service Worker 알림"), swNoticeText));
    }
  }
  const pairedCard = settingsCard(t("페어링된 PC"));
  const pairedPCs = el(doc, "div", "rc-paired-pcs");
  pairedCard.append(pairedPCs, button(doc, t("PC 추가"), () => modals.pair(), "rc-primary"));
  const backupCard = settingsCard(t("데이터 백업 (Zero-Secret)"));
  backupCard.append(el(doc, "p", "rc-diag", t("비밀키와 토큰은 백업에 포함되지 않습니다. 새 기기에서는 PC를 다시 페어링하세요.")),
    button(doc, t("백업/가져오기"), () => modals.backup()));
  if (capabilities.deviceKind === "pwa") nav("백업/가져오기", "backup", railBottom, () => modals.backup());
  // Account approval lives in Settings (mobile) and behind a rail button (tablet and Desktop hide Settings); both hide until an account is pinned.
  const approverCard = settingsCard(t("계정 · 서버와 기기 관리")); approverCard.hidden = true;
  const approverRail = nav("계정 · 서버와 기기 관리", "lock", railBottom, () => {
    const panel = createAccountApprover({ doc, t, accounts: broker.accounts, run });
    modals.panel(t("계정 · 서버와 기기 관리"), panel.element, () => panel.destroy()); run(panel.refresh);
  }); approverRail.hidden = true;
  const approver = createAccountApprover({ doc, t, accounts: broker.accounts, run, onAccounts: (count) => { approverCard.hidden = approverRail.hidden = !count; } });
  approverCard.append(approver.element); run(approver.refresh);
  if (options.swRegistrationError && capabilities.deviceKind === "pwa") {
    const inline = el(doc, "div", "rc-sw-notice rc-tablet-sw-notice");
    inline.append(el(doc, "span", "", swNoticeText), iconButton(doc, "close", t("닫기"), () => { inline.hidden = true; }));
    root.append(inline);
  }
  const close = button(doc, "×", () => { broker.setActiveConversation(); modals.close(); serve?.setVisible(false); options.onClose?.(); }, "rc-drawer-close");
  close.title = t("닫기"); close.setAttribute("aria-label", close.title);
  shell.append(rail, middle, chat.element); if (serve) shell.append(serve.element);
  root.append(shell, notice, meshNotices.element); if (capabilities.closeDrawer) root.append(close);
  element.append(root); element.dataset.remoteChatMode = mode;
  root.dataset.hasClose = element.dataset.hasClose = capabilities.closeDrawer ? "true" : "false";
  function openTab(next: typeof tab, resetPane = true) {
    if (destroyed) return;
    const changed = tab !== next;
    tab = next === "serve" && !capabilities.serve || next === "settings" && layout === "tablet" ? "chats" : next;
    if (layout === "mobile" && resetPane) shell.dataset.pane = "list";
    setText(title, t(tab === "chats" ? "채팅" : tab === "addressbook" ? "주소록" : tab === "settings" ? "설정" : "Serve"));
    newRoom.hidden = tab !== "chats"; backup.hidden = tab !== "addressbook"; addPC.hidden = tab !== "addressbook"; refresh.hidden = tab !== "serve";
    listPane.hidden = tab !== "chats"; directory.element.hidden = tab !== "addressbook"; enroll.setActive(tab === "addressbook"); settings.hidden = tab !== "settings";
    chat.element.hidden = tab === "serve";
    if (serve) {
      serve.element.hidden = serve.sidebarElement.hidden = tab !== "serve"; serve.setVisible(visible && tab === "serve");
      if (changed && tab === "serve") run(serve.refresh);
    }
    if (changed && tab === "settings") run(approver.refresh);
    navButtons.forEach((btn, key) => btn.setAttribute("aria-pressed", String(key === tab)));
    mobileNav.forEach((btn, key) => btn.setAttribute("aria-pressed", String(key === tab)));
    syncActive();
  }
  function render() {
    if (destroyed) return;
    const rooms = broker.listConversations();
    const previousSelection = selected;
    if (selected && !rooms.some((c) => c.conv_id === selected)) { selected = undefined; shell.dataset.pane = "list"; }
    if (!selected && layout === "tablet") selected = rooms[0]?.conv_id;
    const data = { contacts: broker.listContacts(), hosts: broker.listHosts(), colors: broker.getHostColors() };
    const previews = new Map<string, string>(); const timeline: ChatMessage[] = [];
    for (const message of [...messages.values()].sort((a, b) => a.ts.localeCompare(b.ts) || a.event_id.localeCompare(b.event_id))) {
      if (message.role === "forward") continue;
      if (message.role !== "divider") previews.set(message.conv_id, message.text);
      if (message.conv_id === selected) timeline.push(message);
    }
    list.update(rooms, selected, data, previews); listEmpty.hidden = !!rooms.length; directory.update(data.hosts, data.contacts);
    const room = rooms.find((item) => item.conv_id === selected);
    chat.update(room, timeline, data); chat.setGap(!!room?.members.some((m) => gaps.has(m.host_id)));
    if (tab === "serve") serve?.updateSessions();
    reconcileKeyedChildren(pairedPCs, data.hosts.filter((h) => !h.is_local), (h) => h.host_id, () => el(doc, "div", "rc-paired-pc"),
      (row, host) => setText(row, host.host_name + " · " + (host.status === "paired" ? t("페어링됨") : t("재페어링 필요"))));
    if (selected !== previousSelection) syncActive();
    const count = broker.getTotalUnreadCount();
    for (const badge of [unread, mobileUnread]) { setText(badge, String(count)); badge.hidden = !count; }
  }
  function applyLayout(next: RemoteLayoutMode) {
    if (destroyed) return;
    layout = next;
    root.dataset.layout = element.dataset.remoteChatLayout = layout;
    shell.className = layout === "mobile" ? "rc-shell rc-mobile-shell" : "rc-shell";
    directory.setLayout(layout); chat.setLayout(layout);
    if (layout === "tablet" && tab === "settings") tab = "chats";
    shell.dataset.pane = selected ? "chat" : "list";
    openTab(tab, false); render(); syncActive();
  }
  function queueRender() {
    if (renderQueued || destroyed) return; renderQueued = true;
    queueMicrotask(() => { renderQueued = false; render(); });
  }
  async function loadMessages(replace = false) {
    const loaded = await broker.store.listMessages(); if (destroyed) return;
    if (replace) messages.clear();
    for (const message of loaded) {
      const current = messages.get(message.event_id);
      if (!current || current.updated_at < message.updated_at) messages.set(message.event_id, message);
    }
    render(); if (!replace) chat.scrollToBottom();
  }
  const stop = broker.subscribe((change) => {
    if (change.type === "message") messages.set(change.message.event_id, change.message);
    if (change.type === "mesh_notice") meshNotices.show(change.notice);
    if (change.type === "unread") options.onUnreadChange?.(change.total);
    if (change.type === "directory" && change.hostId === options.localAdapter?.hostId) options.onLocalDirectoryChange?.(change.contacts.filter((c) => c.host_id === change.hostId));
    if (change.type === "adapter" && change.event.type === "gap_detected") {
      const adapter = broker.getAdapter(change.hostId);
      const after = adapter instanceof RemoteRelayHostAdapter ? adapter.hostRecord.last_seq : broker.listHosts().find((h) => h.host_id === change.hostId)?.last_seq ?? 0;
      if (after > 0 && change.event.earliestSeq > after + 1) gaps.set(change.hostId, change.event.earliestSeq);
    }
    // flush_complete ends retained replay; it cannot recover evicted messages.
    if (change.type === "adapter" && change.event.type === "state" && change.event.state === "connected"
      && !broker.getAdapter(change.hostId)?.isLocal && capabilities.pushNotifications && options.pushController && !options.swRegistrationError) {
      run(async () => { if (await options.pushController!.isEnabled()) await options.pushController!.sync?.(); });
    }
    if (change.type === "host" && change.host.last_seq === 0) gaps.delete(change.host.host_id);
    // The first account host reveals the approver entry points without a reload.
    if (change.type === "host" && change.host.account_id && !approver.count()) run(approver.refresh);
    if (change.type === "reload") run(() => loadMessages(true));
    if (change.type === "error") report(change.error);
    if (change.type === "adapter" && change.event.type === "error") report(change.event.message ?? change.event.code);
    queueRender();
  });
  const retryForwarding = () => run(() => broker.retryForwarding());
  const resumeForwarding = () => { if (!doc.hidden) retryForwarding(); };
  doc.addEventListener("visibilitychange", resumeForwarding);
  for (const event of ["online", "pageshow", "focus"]) doc.defaultView?.addEventListener(event, retryForwarding);
  const listeners = new AbortController(); const signal = listeners.signal;
  function setRailDragState(payload: DragPayload | null) {
    drag = capabilities.railDragDrop && payload ? parseDragPayload(JSON.stringify(payload)) : null; dragging = !!drag;
    drop.hidden = !dragging || !capabilities.railDragDrop;
    setText(dropSub, drag ? `${drag.label ?? ""} · ${drag.sessionIds.length}${t("개 세션")}` : "");
    if (!dragging) { hover?.classList.remove("rc-drop-hover"); hover = undefined; }
  }
  function pointerTarget(x: number, y: number) {
    const hit = doc.elementFromPoint(x, y);
    return hit && root.contains(hit) ? hit : null;
  }
  function moveRailPointer(x: number, y: number) {
    if (!capabilities.railDragDrop) return false;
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
    if (!capabilities.railDragDrop || (!drag && !event.dataTransfer?.types.includes("application/x-ws-drag"))) return;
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
    if (!capabilities.railDragDrop) return;
    const payload = parseDragPayload(event.dataTransfer?.getData("application/x-ws-drag") ?? "") ?? drag;
    const target = (event.target as Element).closest<HTMLElement>("[data-drop-new],[data-drop-conv]");
    setRailDragState(null);
    if (!payload || !target) return;
    event.preventDefault(); event.stopPropagation();
    run(async () => { const room = await broker.handleRailDrop(payload, target.dataset.dropConv); select(room.conv_id); });
  }, { signal });
  doc.addEventListener("dragend", () => setRailDragState(null), { signal });
  function resumeActive() {
    syncActive();
    const active = activeConversation();
    if (active) void dismissConversationNotifications(active);
  }
  doc.addEventListener("visibilitychange", resumeActive, { signal });
  doc.defaultView?.addEventListener("focus", resumeActive, { signal });
  const onResize = (event: MediaQueryListEvent) => applyLayout(event.matches ? "tablet" : "mobile");
  media?.addEventListener("change", onResize);
  applyLayout(layout);
  if (options.initialPairPayload != null) modals.confirmPair(options.initialPairPayload);
  run(async () => { await broker.ready; await loadMessages(); syncActive(); options.onUnreadChange?.(broker.getTotalUnreadCount()); await refreshPush(); await serve?.refresh(); });
  return { mode, get layout() { return layout; }, element, broker, setRailDragState, moveRailPointer, dropRailPointer, openTab,
    setVisible(value: boolean) {
      visible = value; serve?.setVisible(visible && tab === "serve"); enroll.setVisible(value); syncActive();
    },
    refreshServe: async () => { await serve?.refresh(); },
    openApprovals() { if (!destroyed) attachmentUI.approvals.open(); },
    focusConversation(convId: string) {
      if (!broker.listConversations().some(room => room.conv_id === convId)) return false;
      select(convId); return true;
    },
    focusLatestUnread() {
      const rooms = broker.listConversations(); const room = rooms.find((c) => broker.getUnreadCount(c.conv_id) > 0) ?? rooms[0];
      if (room) select(room.conv_id);
    },
    destroy() {
      if (destroyed) return; destroyed = true;
      stopZoomGuard();
      viewport?.removeEventListener("resize", syncViewport); viewport?.removeEventListener("scroll", syncViewport);
      if (viewportFrame !== undefined) doc.defaultView?.cancelAnimationFrame(viewportFrame);
      doc.defaultView?.removeEventListener?.("popstate", popstate);
      chat.destroy();
      doc.removeEventListener("visibilitychange", resumeForwarding);
      for (const event of ["online", "pageshow", "focus"]) doc.defaultView?.removeEventListener(event, retryForwarding);
      enroll.destroy(); stop(); listeners.abort(); media?.removeEventListener("change", onResize);
      modals.close(); attachmentUI.destroy(); serve?.destroy(); approver.destroy(); broker.setActiveConversation(); root.remove();
      delete element.dataset.remoteChatMode; delete element.dataset.remoteChatLayout; delete element.dataset.hasClose;
    },
  };
  } catch (error) { attachments.destroy(); throw error; }
}
