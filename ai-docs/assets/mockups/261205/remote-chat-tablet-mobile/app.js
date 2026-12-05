/**
 * Companion Remote Chat — Interactive Mockup Application
 *
 * Strictly decoupled from fixture storage (mock-api.js).
 * Implements exactly TWO visual layouts ("tablet" and "mobile") plus
 * orthogonal hostCapabilities injection ({ serve, railDragDrop, closeDrawer, pwaOriginOverride }).
 */

import {
  DEFAULT_PWA_ORIGIN,
  HARNESS_META,
  VIEW_PRESETS,
  createMockRemoteChatAPI,
} from "./mock-api.js";

/* --------------------------------------------------------------------------
   Inline SVG Icons (zero external CDN dependencies)
   -------------------------------------------------------------------------- */
const ICONS = {
  chat: `<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M21 12a8.5 8.5 0 0 1-12.5 7.5L3 21l1.5-5.2A8.5 8.5 0 1 1 21 12Z"/></svg>`,
  chatSm: `<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M21 12a8.5 8.5 0 0 1-12.5 7.5L3 21l1.5-5.2A8.5 8.5 0 1 1 21 12Z"/></svg>`,
  contacts: `<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2"/><circle cx="9" cy="7" r="4"/><path d="M22 21v-2a4 4 0 0 0-3-3.87"/><path d="M16 3.13a4 4 0 0 1 0 7.75"/></svg>`,
  serve: `<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="2.5"/><path d="M16.24 7.76a6 6 0 0 1 0 8.48"/><path d="M7.76 16.24a6 6 0 0 1 0-8.48"/><path d="M19.07 4.93a10 10 0 0 1 0 14.14"/><path d="M4.93 19.07a10 10 0 0 1 0-14.14"/></svg>`,
  addPc: `<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="3" y="4" width="18" height="12" rx="2"/><path d="M8 20h8"/><path d="M12 16v4"/><path d="M12 7v6"/><path d="M9 10h6"/></svg>`,
  settings: `<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 0 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 0 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 0 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9c.26.6.85 1 1.51 1H21a2 2 0 0 1 0 4h-.09c-.66 0-1.25.4-1.51 1Z"/></svg>`,
  plus: `<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" aria-hidden="true"><path d="M12 5v14M5 12h14"/></svg>`,
  close: `<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true"><path d="M18 6 6 18M6 6l12 12"/></svg>`,
  back: `<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m15 18-6-6 6-6"/></svg>`,
  send: `<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M22 2 11 13"/><path d="M22 2 15 22l-4-9-9-4Z"/></svg>`,
  userPlus: `<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M16 21v-2a4 4 0 0 0-4-4H5a4 4 0 0 0-4 4v2"/><circle cx="8.5" cy="7" r="4"/><path d="M20 8v6M23 11h-6"/></svg>`,
  bell: `<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M18 8A6 6 0 0 0 6 8c0 7-3 9-3 9h18s-3-2-3-9"/><path d="M13.73 21a2 2 0 0 1-3.46 0"/></svg>`,
  bellOff: `<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M13.73 21a2 2 0 0 1-3.46 0"/><path d="M18.63 13A17.9 17.9 0 0 1 18 8"/><path d="M6.26 6.26A5.86 5.86 0 0 0 6 8c0 7-3 9-3 9h14"/><path d="M18 8a6 6 0 0 0-9.33-5"/><path d="m2 2 20 20"/></svg>`,
  bolt: `<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polygon points="13 2 3 14 12 14 11 22 21 10 12 10 13 2"/></svg>`,
  more: `<svg width="17" height="17" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><circle cx="5" cy="12" r="1.8"/><circle cx="12" cy="12" r="1.8"/><circle cx="19" cy="12" r="1.8"/></svg>`,
  copy: `<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="9" y="9" width="13" height="13" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg>`,
  refresh: `<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M21 12a9 9 0 1 1-2.64-6.36L21 8"/><path d="M21 3v5h-5"/></svg>`,
  revert: `<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3 7v6h6"/><path d="M21 17a9 9 0 0 0-9-9 9 9 0 0 0-6 2.3L3 13"/></svg>`,
  backup: `<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><polyline points="7 10 12 15 17 10"/><line x1="12" y1="15" x2="12" y2="3"/></svg>`,
  warn: `<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m10.29 3.86-8.47 14.7A2 2 0 0 0 3.53 21.5h16.94a2 2 0 0 0 1.71-2.94l-8.47-14.7a2 2 0 0 0-3.42 0Z"/><line x1="12" y1="9" x2="12" y2="13"/><line x1="12" y1="17" x2="12.01" y2="17"/></svg>`,
  grip: `<svg width="12" height="12" viewBox="0 0 16 16" fill="currentColor" aria-hidden="true"><circle cx="5.5" cy="4" r="1.2"/><circle cx="10.5" cy="4" r="1.2"/><circle cx="5.5" cy="8" r="1.2"/><circle cx="10.5" cy="8" r="1.2"/><circle cx="5.5" cy="12" r="1.2"/><circle cx="10.5" cy="12" r="1.2"/></svg>`,
  branch: `<svg width="11" height="11" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="4" cy="3.5" r="1.5"/><circle cx="4" cy="12.5" r="1.5"/><circle cx="12" cy="5.5" r="1.5"/><path d="M4 5v6M12 7c0 3-8 1.5-8 4"/></svg>`,
  wifi: `<svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" aria-hidden="true"><path d="M5 12.55a11 11 0 0 1 14.08 0"/><path d="M8.53 16.11a6 6 0 0 1 6.95 0"/><circle cx="12" cy="19.5" r="1" fill="currentColor"/></svg>`,
  battery: `<svg width="18" height="12" viewBox="0 0 26 14" fill="none" aria-hidden="true"><rect x="1" y="2" width="21" height="10" rx="2.5" stroke="currentColor" stroke-width="1.6"/><rect x="3" y="4" width="15" height="6" rx="1" fill="currentColor"/><path d="M24 5v4" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"/></svg>`,
};

/* --------------------------------------------------------------------------
   Helpers
   -------------------------------------------------------------------------- */
function esc(value) {
  return String(value ?? "")
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;");
}

function formatTime(iso) {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  return `${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`;
}

function formatCountdown(expiresAt) {
  const sec = Math.max(0, Math.ceil((Date.parse(expiresAt) - Date.now()) / 1000));
  return `${String(Math.floor(sec / 60)).padStart(2, "0")}:${String(sec % 60).padStart(2, "0")}`;
}

function harnessShort(harness) {
  return HARNESS_META[harness]?.short || String(harness || "WS").slice(0, 3).toUpperCase();
}

function receiptLabel(msg, api) {
  if (!msg.receipts || !msg.receipts.length) return null;
  const statuses = msg.receipts.map((r) => {
    const contact = api.findContact(r.host_id, r.session_reply_id);
    if (r.status === "rejected") return { text: "전달 거부됨", tone: "pending" };
    if (contact?.delivery_mode === "manual-poll") {
      return r.status === "consumed_by_cli"
        ? { text: "CLI 수신 확인", tone: "ok" }
        : { text: "대기열 보관 · 미수신", tone: "pending" };
    }
    return { text: "전달됨", tone: "ok" };
  });
  return statuses[0];
}

function avatarChar(title) {
  const clean = String(title || "채").trim();
  return clean.slice(0, 1);
}

/* --------------------------------------------------------------------------
   Main Controller
   -------------------------------------------------------------------------- */
export function bootMockup() {
  const api = createMockRemoteChatAPI();

  const ui = {
    viewport: "desktop-drawer", // "desktop-drawer" | "tablet-pwa" | "mobile-pwa"
    theme: "dark", // "dark" | "light"
    drawerOpen: true,
    activeStageSessionId: "sess-art",

    // Remote Chat shared UI state
    tabletTab: "chats", // "chats" | "addressbook" | "serve"
    mobileTab: "chats", // "chats" | "addressbook" | "settings"
    mobilePane: "list", // "list" | "chat"
    selectedConvId: null,
    selectedContactKey: null,

    // Drag-from-rail state (Desktop capability)
    dragPayload: null,
    dropTargetKind: null, // "new" | "conv" | "pane"
    dropTargetConvId: null,

    // Drafts & Serve URL editor state
    drafts: new Map(),
    pwaOriginDraft: DEFAULT_PWA_ORIGIN,

    // Modal & Toast
    modal: null, // { type: "new-group" | "add-member" | "pair-pc" | "backup" | "mobile-chat-options", convId? }
    toastText: "",
    toastTimer: null,
  };

  // Initialize default selection
  const initialConvs = api.listConversations();
  if (initialConvs.length) {
    ui.selectedConvId = initialConvs[0].conv_id;
  }

  const stageEl = document.getElementById("preview-stage");
  const toolbarEl = document.getElementById("preview-bar");

  function currentPreset() {
    return VIEW_PRESETS[ui.viewport];
  }

  function showToast(text) {
    ui.toastText = text;
    if (ui.toastTimer) clearTimeout(ui.toastTimer);
    ui.toastTimer = setTimeout(() => {
      ui.toastText = "";
      updateToastDOM();
    }, 2400);
    updateToastDOM();
  }

  function updateToastDOM() {
    const existing = document.querySelector(".rc-toast");
    if (!ui.toastText) {
      if (existing) existing.hidden = true;
      return;
    }
    if (existing) {
      existing.textContent = ui.toastText;
      existing.hidden = false;
    }
  }

  function setTheme(nextTheme) {
    ui.theme = nextTheme === "light" ? "light" : "dark";
    document.documentElement.dataset.theme = ui.theme;
    syncToolbar();
    if (ui.viewport === "mobile-pwa" && ui.mobileTab === "settings") {
      render();
    }
  }

  function setViewport(nextViewport) {
    if (!VIEW_PRESETS[nextViewport]) return;
    ui.viewport = nextViewport;
    ui.modal = null;
    ui.dragPayload = null;
    ui.dropTargetKind = null;
    ui.dropTargetConvId = null;

    const preset = currentPreset();
    if (preset.layout === "tablet" && !preset.capabilities.serve && ui.tabletTab === "serve") {
      ui.tabletTab = "chats";
    }
    if (nextViewport === "desktop-drawer") {
      ui.drawerOpen = true;
    }
    if (nextViewport === "mobile-pwa") {
      // If active preset has conversations and user is coming from active view, keep list first so push/pop is super clear
      ui.mobilePane = "list";
    }
    syncToolbar();
    render();
  }

  function setDataPreset(presetName) {
    api.applyDataPreset(presetName);
    const convs = api.listConversations();
    ui.selectedConvId = convs.length ? convs[0].conv_id : null;
    ui.selectedContactKey = null;
    ui.mobilePane = "list";
    ui.modal = null;
    if (presetName === "empty") {
      ui.tabletTab = "chats";
      ui.mobileTab = "chats";
    }
    syncToolbar();
    render();
  }

  function syncToolbar() {
    toolbarEl.querySelectorAll("[data-set-viewport]").forEach((btn) => {
      btn.setAttribute("aria-pressed", String(btn.dataset.setViewport === ui.viewport));
    });
    toolbarEl.querySelectorAll("[data-set-preset]").forEach((btn) => {
      btn.setAttribute("aria-pressed", String(btn.dataset.setPreset === api.getDataPreset()));
    });
    toolbarEl.querySelectorAll("[data-set-theme]").forEach((btn) => {
      btn.setAttribute("aria-pressed", String(btn.dataset.setTheme === ui.theme));
    });
  }

  function openConversation(convId, opts = {}) {
    ui.selectedConvId = convId;
    api.markRead(convId);
    const preset = currentPreset();
    if (preset.layout === "mobile") {
      ui.mobilePane = "chat";
    } else if (opts.switchTabToChats) {
      ui.tabletTab = "chats";
    }
    render({ focusComposer: Boolean(opts.focusComposer), scrollMessagesBottom: true });
  }

  async function openContactDM(hostId, sessionReplyId, keepAddressBookTab = false) {
    const conv = await api.openOrCreateDM({ host_id: hostId, session_reply_id: sessionReplyId });
    ui.selectedContactKey = `${hostId}::${sessionReplyId}`;
    ui.selectedConvId = conv.conv_id;
    const preset = currentPreset();
    if (preset.layout === "mobile") {
      ui.mobilePane = "chat";
    } else if (!keepAddressBookTab) {
      ui.tabletTab = "chats";
    }
    render({ focusComposer: true, scrollMessagesBottom: true });
  }

  async function submitMessage(convId, rawText) {
    const text = String(rawText || "").trim();
    if (!text) return;
    ui.drafts.delete(convId);
    await api.sendHumanMessage(convId, text);
    render({ focusComposer: true, scrollMessagesBottom: true });
  }

  /* ------------------------------------------------------------------------
     Shared Component Templates (HTML strings for crisp full-state renders)
     ------------------------------------------------------------------------ */

  function renderConversationRow(conv, isSelected, capabilities) {
    const title = api.roomTitle(conv);
    const previewMsg = api.getLastMessagePreview(conv.conv_id);
    const previewText = previewMsg ? previewMsg.text : "대화를 시작해 보세요";
    const timeText = previewMsg ? formatTime(previewMsg.ts) : formatTime(conv.updated_at);
    const isGroup = conv.conv_kind === "group";
    const firstMember = conv.members[0];
    const firstContact = firstMember && api.findContact(firstMember.host_id, firstMember.session_reply_id);
    const isDropHover =
      capabilities.railDragDrop &&
      ui.dragPayload &&
      ui.dropTargetKind === "conv" &&
      ui.dropTargetConvId === conv.conv_id;

    return `
      <button type="button"
        class="rc-conv-item ${isDropHover ? "is-drop-hover" : ""}"
        data-open-conv="${esc(conv.conv_id)}"
        data-drop-conv="${esc(conv.conv_id)}"
        aria-current="${isSelected ? "true" : "false"}">
        <span class="rc-avatar ${isGroup ? "is-group" : ""}">
          ${esc(isGroup ? `${conv.members.length}` : avatarChar(title))}
          ${!isGroup && firstContact ? `<span class="rc-avatar-status ${firstContact.turn_state === "busy" ? "busy" : ""}"></span>` : ""}
        </span>
        <span class="rc-conv-body">
          <span class="rc-conv-top">
            <span class="rc-conv-name">${esc(title)}</span>
            <span class="rc-conv-time">${esc(timeText)}</span>
          </span>
          <span class="rc-conv-meta-row">
            <span class="rc-conv-preview">${esc(previewText)}</span>
            ${
              conv.unread_count && !conv.muted
                ? `<span class="rc-unread-badge">${conv.unread_count}</span>`
                : conv.muted
                ? `<span class="rc-badge">음소거</span>`
                : firstContact?.delivery_mode === "manual-poll"
                ? `<span class="rc-badge">CLI</span>`
                : ""
            }
          </span>
          <span class="rc-conv-drop-hint">+ 놓아서 이 채팅방에 참여시키기</span>
        </span>
      </button>
    `;
  }

  function renderAddressBookList(isMobile) {
    const hosts = api.listHosts();
    const contacts = api.listContacts();
    return hosts
      .map((host) => {
        const entries = contacts.filter((c) => c.host_id === host.host_id);
        return `
          <section class="rc-ab-section">
            <div class="rc-ab-host-hd">
              <span>${esc(host.is_local ? `이 PC · ${host.host_name}` : host.host_name)}</span>
              <span class="rc-badge">${entries.length}</span>
            </div>
            ${entries
              .map((c) => {
                const key = `${c.host_id}::${c.session_reply_id}`;
                const isSelected = !isMobile && ui.selectedContactKey === key;
                return `
                  <button type="button"
                    class="rc-ab-row ${isSelected ? "is-selected" : ""}"
                    data-open-contact-host="${esc(c.host_id)}"
                    data-open-contact-id="${esc(c.session_reply_id)}">
                    <span class="rc-hb" data-harness="${esc(c.harness)}" title="${esc(HARNESS_META[c.harness]?.label || c.harness)}">
                      ${esc(harnessShort(c.harness))}
                      ${c.binding_mode === "remote_bound" ? `<span class="rc-remote-dot" title="원격 노출 중"></span>` : ""}
                    </span>
                    <span class="rc-ab-info">
                      <span class="rc-ab-line1">
                        <span class="rc-ab-name">${esc(c.session_label)}</span>
                        ${c.delivery_mode === "manual-poll" ? `<span class="rc-badge">CLI</span>` : ""}
                        ${host.is_local && c.binding_mode === "local_only" ? `<span class="rc-badge">로컬</span>` : ""}
                      </span>
                      <span class="rc-ab-line2">${esc(c.dir_name)} · ${esc(c.branch_name)}</span>
                    </span>
                  </button>
                `;
              })
              .join("")}
          </section>
        `;
      })
      .join("");
  }

  function renderServeSidebar() {
    const snap = api.getServeSnapshot();
    const localContacts = api.listContacts().filter((c) => c.host_id === "host-local");

    return `
      <section class="rc-serve-side-group">
        <div class="rc-serve-side-title">
          <span>페어링된 기기</span>
          <span class="rc-badge">${snap.devices.length}</span>
        </div>
        ${
          snap.devices.length
            ? snap.devices
                .map(
                  (d) => `
                <div class="rc-device-row">
                  <div class="rc-device-top">
                    <span class="rc-device-name">${esc(d.label)}</span>
                    <span class="rc-badge">${d.online ? "온라인" : "오프라인"}</span>
                  </div>
                  <div class="rc-device-meta">${esc(d.kind)} · Push ${d.push_enabled ? "ON" : "OFF"} · ${esc(d.last_seen_at)}</div>
                  <div class="rc-btn-row" style="margin-top:2px">
                    <button type="button" class="rc-pill-btn danger" style="padding:3px 8px;font-size:10.5px" data-revoke-device="${esc(d.device_id)}">연결 해제</button>
                  </div>
                </div>
              `
                )
                .join("")
            : `<div class="rc-device-meta">페어링된 기기가 없습니다.</div>`
        }
      </section>

      <section class="rc-serve-side-group">
        <div class="rc-serve-side-title">
          <span>이 PC 세션 원격 노출</span>
          <span class="rc-badge">${localContacts.filter((c) => c.binding_mode === "remote_bound").length}/${localContacts.length}</span>
        </div>
        ${localContacts
          .map((c) => {
            const on = c.binding_mode === "remote_bound";
            return `
              <div class="rc-switch-row">
                <div class="rc-switch-meta">
                  <span class="rc-switch-label">
                    <span class="rc-hb" data-harness="${esc(c.harness)}">${esc(harnessShort(c.harness))}</span>
                    <span>${esc(c.session_label)}</span>
                  </span>
                  <span class="rc-switch-sub">${esc(c.dir_name)} · ${esc(c.branch_name)}</span>
                </div>
                <button type="button"
                  class="rc-switch"
                  role="switch"
                  aria-checked="${on ? "true" : "false"}"
                  aria-label="${esc(c.session_label)} 원격 노출"
                  data-toggle-binding="${esc(c.session_reply_id)}"></button>
              </div>
            `;
          })
          .join("")}
      </section>
    `;
  }

  function renderServeMainPane(capabilities) {
    const snap = api.getServeSnapshot();
    const connected = snap.serveStatus.connection_state === "connected";
    const steps = ["preflight", "oauth", "deploy", "secret", "verify", "connect"];

    return `
      <header class="rc-serve-header">
        <div class="rc-serve-title-wrap">
          <h3>원격 연결 (Serve)</h3>
          <span class="rc-status-pill ${connected ? "" : "off"}">
            <span class="dot"></span>
            ${connected ? "연결됨 · Cloudflare Worker" : "일시 중단됨 (로컬 전용)"}
          </span>
        </div>
      </header>

      <div class="rc-serve-scroll">
        <section class="rc-serve-card">
          <div class="rc-serve-card-hd">
            <h4>1회용 기기 페어링 (Scan-to-Open)</h4>
            <span class="rc-badge tabular" data-serve-countdown="${esc(snap.pairing.expires_at)}">${esc(formatCountdown(snap.pairing.expires_at))}</span>
          </div>

          <div class="rc-qr-grid">
            <div class="rc-qr-box" title="카메라로 스캔해 Werkschaft Remote PWA 바로 열기">
              ${snap.pairing.qr_svg}
            </div>
            <div class="rc-qr-details">
              <div class="rc-qr-caption">
                스마트폰이나 태블릿 카메라로 스캔하면 HTTPS <code>#pair=…</code> 프래그먼트로 PWA가 즉시 열리고 페어링이 완료됩니다.
              </div>
              <div class="rc-url-well" title="${esc(snap.pairing.pair_uri)}">${esc(snap.pairing.pair_uri)}</div>
              <div class="rc-btn-row">
                <button type="button" class="rc-pill-btn solid" data-copy-pair-url>
                  ${ICONS.copy}<span>URL 복사</span>
                </button>
                <button type="button" class="rc-pill-btn" data-reissue-qr>
                  ${ICONS.refresh}<span>새 QR 발급</span>
                </button>
              </div>
            </div>
          </div>

          ${
            capabilities.pwaOriginOverride
              ? `
            <div class="rc-field-block">
              <div class="rc-field-label">
                <span>PWA Host URL (Scan-to-Open 대상 호스트)</span>
                ${
                  !snap.isDefaultPwaOrigin
                    ? `<button type="button" class="rc-pill-btn" style="padding:2px 7px;font-size:10.5px" data-reset-pwa-origin title="기본값으로 복원">${ICONS.revert}<span>기본값 복원</span></button>`
                    : `<span class="rc-badge">기본 호스트</span>`
                }
              </div>
              <form class="rc-input-row" data-pwa-origin-form>
                <input type="url"
                  class="rc-text-input"
                  name="pwaOrigin"
                  value="${esc(ui.pwaOriginDraft)}"
                  placeholder="${esc(DEFAULT_PWA_ORIGIN)}"
                  aria-label="PWA Host URL" />
                <button type="submit" class="rc-pill-btn primary">적용</button>
              </form>
            </div>
          `
              : ""
          }
        </section>

        <section class="rc-serve-card">
          <div class="rc-serve-card-hd">
            <h4>Cloudflare Worker 릴레이</h4>
            <span class="rc-badge">${esc(snap.serveStatus.worker_name || "worker")}</span>
          </div>

          <div class="rc-worker-meta">
            <div class="rc-worker-url-pill">${esc(snap.serveStatus.relay_url)}</div>
            <div class="rc-worker-steps">
              ${steps
                .map(
                  (st) =>
                    `<span class="rc-step-tag ${connected ? "done" : ""}">${esc(st)}</span>`
                )
                .join("<span>→</span>")}
            </div>
            <div class="rc-probe-line">${esc(snap.cfDeployStatus.last_probe_detail || "")}</div>
          </div>

          <div class="rc-btn-row">
            <button type="button" class="rc-pill-btn primary" data-serve-verify>
              ${ICONS.refresh}<span>연결 검증</span>
            </button>
            ${
              connected
                ? `<button type="button" class="rc-pill-btn" data-serve-disconnect>원격 연결 끊기 (Worker 유지)</button>`
                : `<button type="button" class="rc-pill-btn solid" data-serve-reconnect>다시 연결</button>`
            }
          </div>
        </section>
      </div>
    `;
  }

  function renderEmptyRightPane(capabilities) {
    return `
      <div class="rc-empty-wrap">
        <div class="rc-empty-card">
          <div class="rc-empty-emblem">${ICONS.chat}</div>
          <h3>에이전트와 대화를 시작해 보세요</h3>
          <p>
            현재 열려 있는 채팅방이 없습니다. 아래 빠른 시작으로 세션을 바로 열거나
            주소록에서 원하는 에이전트를 선택할 수 있습니다.
          </p>
          <div class="rc-empty-actions">
            <button type="button" class="rc-pill-btn solid" data-quick-start-art>
              ${ICONS.chatSm}<span>아트와 대화 시작</span>
            </button>
            ${
              capabilities.serve
                ? `<button type="button" class="rc-pill-btn primary" data-quick-open-serve>${ICONS.serve}<span>모바일 연결 (Serve)</span></button>`
                : ""
            }
            <button type="button" class="rc-pill-btn" data-quick-open-contacts>
              ${ICONS.contacts}<span>주소록에서 세션 선택</span>
            </button>
          </div>
          ${
            capabilities.railDragDrop
              ? `<div class="rc-empty-footnote">팁: 왼쪽 대시보드 세션 레일에서 세션을 여기로 끌어와 바로 대화를 열 수 있습니다.</div>`
              : ""
          }
        </div>
      </div>
    `;
  }

  function renderRetentionGapBanner(convId) {
    return `
      <div class="rc-gap-banner" role="status">
        <span class="rc-gap-icon">${ICONS.warn}</span>
        <div class="rc-gap-text">
          <strong>이력 누락 (Retention Gap)</strong> — 릴레이 보관 기간(24시간)이 지나 오프라인 구간 메시지 일부가 동기화되지 않았을 수 있습니다.
        </div>
        <div class="rc-gap-actions">
          <button type="button" class="rc-pill-btn" style="padding:3px 8px;font-size:10.5px" data-open-backup>백업</button>
          <button type="button" class="rc-ibtn" style="width:24px;height:24px" data-dismiss-gap="${esc(convId)}" title="배너 닫기" aria-label="이력 누락 배너 닫기">${ICONS.close}</button>
        </div>
      </div>
    `;
  }

  function renderMessageTimeline(conv) {
    const messages = api.listMessages(conv.conv_id);
    const typing = api.getTypingLabel(conv.conv_id);

    const rows = messages
      .map((msg) => {
        if (msg.role === "system") {
          return `
            <div class="rc-msg is-system">
              <div class="rc-msg-bubble">${esc(msg.text)}</div>
            </div>
          `;
        }
        const isHuman = msg.role === "human";
        const senderContact =
          !isHuman && msg.host_id && msg.session_reply_id
            ? api.findContact(msg.host_id, msg.session_reply_id)
            : null;
        const senderName = isHuman ? "나" : senderContact?.session_label || "에이전트";
        const receipt = isHuman ? receiptLabel(msg, api) : null;

        return `
          <article class="rc-msg ${isHuman ? "is-human" : "is-agent"}">
            <div class="rc-msg-meta">
              ${
                senderContact
                  ? `<span class="rc-hb" data-harness="${esc(senderContact.harness)}">${esc(harnessShort(senderContact.harness))}</span>`
                  : ""
              }
              <span>${esc(senderName)}</span>
              <span>·</span>
              <span class="tabular">${esc(formatTime(msg.ts))}</span>
            </div>
            <div class="rc-msg-bubble">${esc(msg.text)}</div>
            ${
              receipt
                ? `<div class="rc-msg-receipt ${receipt.tone}">${esc(receipt.text)}</div>`
                : ""
            }
          </article>
        `;
      })
      .join("");

    return `
      <div class="rc-messages" data-message-scroller role="log" aria-live="polite">
        ${rows}
        ${typing ? `<div class="rc-typing">${esc(typing)}</div>` : ""}
      </div>
    `;
  }

  function renderComposer(conv) {
    const draft = ui.drafts.get(conv.conv_id) || "";
    return `
      <form class="rc-composer" data-composer-form="${esc(conv.conv_id)}">
        <div class="rc-composer-well">
          <textarea class="rc-composer-input"
            rows="1"
            name="message"
            placeholder="메시지를 입력하세요 (Enter 전송 · Shift+Enter 줄바꿈)"
            aria-label="메시지 입력"
            data-composer-input="${esc(conv.conv_id)}"
            ${conv.read_only ? "disabled" : ""}>${esc(draft)}</textarea>
          <button type="submit" class="rc-send-btn" title="전송" aria-label="전송" ${conv.read_only ? "disabled" : ""}>
            ${ICONS.send}
          </button>
        </div>
      </form>
    `;
  }

  function renderTabletChatPane(conv) {
    const title = api.roomTitle(conv);
    const isGroup = conv.conv_kind === "group";
    const firstMember = conv.members[0];
    const firstContact = firstMember && api.findContact(firstMember.host_id, firstMember.session_reply_id);
    const subtitle = isGroup
      ? `${conv.members.length}개 세션 참여 중 · Auto-Flush ${conv.auto_flush ? "ON" : "OFF"}`
      : firstContact
      ? `${firstContact.dir_name} · ${firstContact.branch_name}${firstContact.delivery_mode === "manual-poll" ? " · CLI 폴링" : ""}`
      : "";

    return `
      <header class="rc-chat-header">
        <div class="rc-chat-hd-row">
          <span class="rc-avatar sm ${isGroup ? "is-group" : ""}">
            ${esc(isGroup ? `${conv.members.length}` : avatarChar(title))}
            ${!isGroup && firstContact ? `<span class="rc-avatar-status ${firstContact.turn_state === "busy" ? "busy" : ""}"></span>` : ""}
          </span>
          <div class="rc-chat-hd-info">
            <h3 class="rc-chat-title">
              <span>${esc(title)}</span>
              ${isGroup ? `<span class="rc-badge">${conv.members.length}명</span>` : ""}
            </h3>
            <div class="rc-chat-sub">${esc(subtitle)}</div>
          </div>
          <div class="rc-chat-hd-actions">
            ${
              isGroup
                ? `<button type="button" class="rc-ibtn" data-toggle-autoflush="${esc(conv.conv_id)}" aria-pressed="${conv.auto_flush ? "true" : "false"}" title="Auto-Flush: ${conv.auto_flush ? "ON" : "OFF"}">${ICONS.bolt}</button>`
                : ""
            }
            <button type="button" class="rc-ibtn" data-toggle-mute="${esc(conv.conv_id)}" aria-pressed="${conv.muted ? "true" : "false"}" title="${conv.muted ? "음소거 해제" : "음소거"}">
              ${conv.muted ? ICONS.bellOff : ICONS.bell}
            </button>
            <button type="button" class="rc-ibtn" data-open-add-member="${esc(conv.conv_id)}" title="멤버 추가">
              ${ICONS.userPlus}
            </button>
          </div>
        </div>

        ${
          isGroup
            ? `
          <div class="rc-member-bar">
            ${conv.members
              .map((m) => {
                const c = api.findContact(m.host_id, m.session_reply_id);
                return `
                  <span class="rc-member-pill" title="${esc(c ? `${c.dir_name} · ${c.branch_name}` : "")}">
                    <span class="rc-hb" data-harness="${esc(c?.harness || "cli")}">${esc(harnessShort(c?.harness))}</span>
                    <span>${esc(c?.session_label || m.session_reply_id)}</span>
                    ${
                      conv.members.length > 1
                        ? `<button type="button" class="rc-member-remove" data-remove-member="${esc(conv.conv_id)}|${esc(m.host_id)}|${esc(m.session_reply_id)}" aria-label="${esc(c?.session_label || "")} 제외">×</button>`
                        : ""
                    }
                  </span>
                `;
              })
              .join("")}
          </div>
        `
            : ""
        }
      </header>

      ${conv.retention_gap ? renderRetentionGapBanner(conv.conv_id) : ""}
      ${renderMessageTimeline(conv)}
      ${renderComposer(conv)}
    `;
  }

  /* ------------------------------------------------------------------------
     LAYOUT 1: TABLET (Shared by Desktop Daemon Drawer & Tablet PWA)
     ------------------------------------------------------------------------ */
  function renderTabletLayout(capabilities) {
    const convs = api.listConversations();
    const totalUnread = api.getTotalUnreadCount();
    const serveSnap = api.getServeSnapshot();
    const serveConnected = serveSnap.serveStatus.connection_state === "connected";
    const activeConv = convs.find((c) => c.conv_id === ui.selectedConvId) || null;
    const isServeActive = capabilities.serve && ui.tabletTab === "serve";

    const midTitle =
      ui.tabletTab === "chats" ? "채팅" : ui.tabletTab === "addressbook" ? "주소록" : "Serve";

    let midActions = "";
    if (ui.tabletTab === "chats") {
      midActions = `<button type="button" class="rc-ibtn" data-open-new-group title="새 단톡방 만들기" aria-label="새 단톡방 만들기">${ICONS.plus}</button>`;
    } else if (ui.tabletTab === "addressbook") {
      midActions = `
        <button type="button" class="rc-ibtn" data-open-backup title="백업 / 가져오기" aria-label="백업 / 가져오기">${ICONS.backup}</button>
        <button type="button" class="rc-ibtn" data-open-pair-pc title="PC 추가" aria-label="PC 추가">${ICONS.plus}</button>
      `;
    } else {
      midActions = `<button type="button" class="rc-ibtn" data-serve-verify title="상태 새로고침" aria-label="상태 새로고침">${ICONS.refresh}</button>`;
    }

    let midContent = "";
    if (ui.tabletTab === "chats") {
      const dropBanner =
        capabilities.railDragDrop && ui.dragPayload
          ? `
            <div class="rc-dropzone-banner ${ui.dropTargetKind === "new" ? "is-hover" : ""}" data-drop-new="true">
              <strong>+ 여기에 놓아 ${esc(ui.dragPayload.label)} 대화 열기</strong>
              <span>1:1 대화 시작 또는 기존 방으로 이동</span>
            </div>
          `
          : "";

      if (convs.length) {
        midContent =
          dropBanner +
          convs
            .map((c) => renderConversationRow(c, c.conv_id === activeConv?.conv_id, capabilities))
            .join("");
      } else {
        midContent = `
          ${dropBanner}
          <div class="rc-list-empty">
            <span class="rc-list-empty-icon">${ICONS.chatSm}</span>
            <strong>진행 중인 대화가 없습니다</strong>
            <p>${capabilities.railDragDrop ? "왼쪽 레일에서 세션을 끌어오거나 주소록에서 세션을 선택하세요." : "주소록에서 세션을 선택하거나 + 버튼으로 새 대화를 시작하세요."}</p>
          </div>
        `;
      }
    } else if (ui.tabletTab === "addressbook") {
      midContent = renderAddressBookList(false);
    } else if (isServeActive) {
      midContent = renderServeSidebar();
    }

    const rightDropHover =
      capabilities.railDragDrop && ui.dragPayload && ui.dropTargetKind === "pane";
    const rightDropTitle = activeConv
      ? `+ ${ui.dragPayload?.label || "세션"}을(를) "${api.roomTitle(activeConv)}"에 추가`
      : `+ ${ui.dragPayload?.label || "세션"}과 새 대화 시작`;
    const rightDropSub = activeConv
      ? activeConv.conv_kind === "dm"
        ? "놓으면 기존 1:1 대화가 단톡방으로 확장됩니다"
        : "놓으면 현재 단톡방 멤버로 합류합니다"
      : "놓으면 즉시 1:1 채팅방이 열립니다";

    return `
      <div class="rc-root" data-layout="tablet" data-has-close="${capabilities.closeDrawer ? "true" : "false"}">
        ${
          capabilities.closeDrawer
            ? `<button type="button" class="rc-drawer-close" data-close-drawer title="Remote Chat 닫기 (Esc)" aria-label="Remote Chat 닫기">${ICONS.close}</button>`
            : ""
        }
        <div class="rc-tablet-shell">
          <nav class="rc-rail" aria-label="Remote Chat 탐색">
            <div class="rc-rail-group">
              <button type="button" class="rc-rail-btn" data-tablet-tab="chats" aria-pressed="${ui.tabletTab === "chats" ? "true" : "false"}" title="채팅">
                ${ICONS.chat}
                <span>채팅</span>
                ${totalUnread ? `<span class="rc-rail-unread">${totalUnread}</span>` : ""}
              </button>
              <button type="button" class="rc-rail-btn" data-tablet-tab="addressbook" aria-pressed="${ui.tabletTab === "addressbook" ? "true" : "false"}" title="주소록">
                ${ICONS.contacts}
                <span>주소록</span>
              </button>
            </div>
            <div class="rc-rail-group">
              <button type="button" class="rc-rail-btn" data-open-pair-pc title="PC 추가">
                ${ICONS.addPc}
                <span>PC 추가</span>
              </button>
              ${
                capabilities.serve
                  ? `
                <button type="button" class="rc-rail-btn" data-tablet-tab="serve" aria-pressed="${ui.tabletTab === "serve" ? "true" : "false"}" title="Serve 원격 연결">
                  ${ICONS.serve}
                  <span>Serve</span>
                  <span class="rc-rail-serve-dot ${serveConnected ? "" : "off"}" title="${serveConnected ? "연결됨" : "연결 끊김"}"></span>
                </button>
              `
                  : ""
              }
            </div>
          </nav>

          <section class="rc-mid-col" aria-label="${esc(midTitle)}">
            <header class="rc-mid-header">
              <h2 class="rc-mid-title">${esc(midTitle)}</h2>
              <div class="rc-mid-actions">${midActions}</div>
            </header>
            <div class="rc-mid-scroll" data-drop-list-area="true">
              ${midContent}
            </div>
          </section>

          <section class="rc-right-pane ${rightDropHover ? "is-drop-hover" : ""}" data-drop-pane="${activeConv ? esc(activeConv.conv_id) : "new"}">
            ${
              capabilities.railDragDrop
                ? `
              <div class="rc-right-drop-overlay" aria-hidden="true">
                <strong>${esc(rightDropTitle)}</strong>
                <span>${esc(rightDropSub)}</span>
              </div>
            `
                : ""
            }
            ${
              isServeActive
                ? renderServeMainPane(capabilities)
                : activeConv
                ? renderTabletChatPane(activeConv)
                : renderEmptyRightPane(capabilities)
            }
          </section>
        </div>
        ${renderModal()}
        <div class="rc-toast" role="status" ${ui.toastText ? "" : "hidden"}>${esc(ui.toastText)}</div>
      </div>
    `;
  }

  /* ------------------------------------------------------------------------
     LAYOUT 2: MOBILE PWA (Classic 3-tier vertical push/pop messenger)
     ------------------------------------------------------------------------ */
  function renderMobileSettings() {
    const push = api.getPushDiagnostics();
    const hosts = api.listHosts();

    return `
      <section class="rc-settings-group">
        <div class="rc-settings-heading">화면 테마</div>
        <div class="rc-setting-row">
          <div class="rc-setting-text">
            <strong>다크 / 라이트 모드</strong>
            <span>현재: ${ui.theme === "dark" ? "다크 (기본)" : "라이트"} · 기기에 저장됨</span>
          </div>
          <div class="seg-group" style="background:var(--wb-surface-2)">
            <button type="button" class="seg-btn" data-set-theme="dark" aria-pressed="${ui.theme === "dark" ? "true" : "false"}">다크</button>
            <button type="button" class="seg-btn" data-set-theme="light" aria-pressed="${ui.theme === "light" ? "true" : "false"}">라이트</button>
          </div>
        </div>
      </section>

      <section class="rc-settings-group">
        <div class="rc-settings-heading">Web Push &amp; Service Worker 진단</div>
        <div class="rc-setting-row">
          <div class="rc-setting-text">
            <strong>백그라운드 푸시 알림</strong>
            <span>${push.enabled ? `활성 · 최근 동기화 ${push.lastSync}` : "꺼짐 · 탭해서 다시 구독"}</span>
          </div>
          <button type="button"
            class="rc-switch"
            role="switch"
            aria-checked="${push.enabled ? "true" : "false"}"
            aria-label="Web Push 알림 토글"
            data-toggle-push></button>
        </div>
        <div class="rc-diag-badges">
          <span class="rc-diag-chip ok">SW ${esc(push.swState)} (${esc(push.swVersion)})</span>
          <span class="rc-diag-chip ${push.enabled ? "ok" : "warn"}">Push ${push.enabled ? "구독됨" : "중지됨"}</span>
          <span class="rc-diag-chip">권한: ${esc(push.permission)}</span>
        </div>
      </section>

      <section class="rc-settings-group">
        <div class="rc-setting-row">
          <div class="rc-settings-heading">페어링된 PC (${hosts.length})</div>
          <button type="button" class="rc-pill-btn primary" style="padding:4px 9px;font-size:11px" data-open-pair-pc>+ PC 추가</button>
        </div>
        ${hosts
          .map(
            (h) => `
          <div class="rc-switch-row">
            <div class="rc-switch-meta">
              <span class="rc-switch-label">${esc(h.host_name)}</span>
              <span class="rc-switch-sub">${esc(h.relay_url.replace(/^https?:\/\//, ""))}</span>
            </div>
            <span class="rc-status-pill" style="height:20px;padding:0 7px;font-size:10px">
              <span class="dot"></span>연결됨
            </span>
          </div>
        `
          )
          .join("")}
      </section>

      <section class="rc-settings-group">
        <div class="rc-settings-heading">데이터 백업 (Zero-Secret)</div>
        <div class="rc-setting-row">
          <div class="rc-setting-text">
            <strong>대화 이력 백업 및 가져오기</strong>
            <span>비밀키 제외 JSON 포맷으로 안전하게 이전</span>
          </div>
          <button type="button" class="rc-pill-btn" data-open-backup>${ICONS.backup}<span>열기</span></button>
        </div>
      </section>
    `;
  }

  function renderMobileLayout(capabilities) {
    const convs = api.listConversations();
    const totalUnread = api.getTotalUnreadCount();
    const activeConv = convs.find((c) => c.conv_id === ui.selectedConvId) || convs[0] || null;
    const pane = ui.mobilePane === "chat" && activeConv ? "chat" : "list";

    const listTitle =
      ui.mobileTab === "chats" ? "채팅" : ui.mobileTab === "addressbook" ? "주소록" : "설정";

    let listAction = "";
    if (ui.mobileTab === "chats") {
      listAction = `<button type="button" class="rc-ibtn" data-open-new-group title="새 단톡방" aria-label="새 단톡방">${ICONS.plus}</button>`;
    } else if (ui.mobileTab === "addressbook") {
      listAction = `<button type="button" class="rc-ibtn" data-open-pair-pc title="PC 추가" aria-label="PC 추가">${ICONS.plus}</button>`;
    }

    let listBody = "";
    if (ui.mobileTab === "chats") {
      if (convs.length) {
        listBody = convs
          .map((c) => renderConversationRow(c, false, capabilities))
          .join("");
      } else {
        listBody = `
          <div class="rc-empty-wrap" style="padding:14px">
            <div class="rc-empty-card" style="padding:22px 18px">
              <div class="rc-empty-emblem">${ICONS.chat}</div>
              <h3>아직 대화가 없습니다</h3>
              <p>주소록에서 에이전트를 탭하거나 빠른 시작으로 첫 대화를 열어 보세요.</p>
              <div class="rc-empty-actions">
                <button type="button" class="rc-pill-btn solid" data-quick-start-art>${ICONS.chatSm}<span>아트와 대화 시작</span></button>
                <button type="button" class="rc-pill-btn" data-mobile-tab="addressbook">${ICONS.contacts}<span>주소록 보기</span></button>
              </div>
            </div>
          </div>
        `;
      }
    } else if (ui.mobileTab === "addressbook") {
      listBody = renderAddressBookList(true);
    } else {
      listBody = renderMobileSettings();
    }

    // Active Chat Screen (pushed over list)
    let chatScreen = "";
    if (activeConv) {
      const title = api.roomTitle(activeConv);
      const isGroup = activeConv.conv_kind === "group";
      const firstMember = activeConv.members[0];
      const firstContact = firstMember && api.findContact(firstMember.host_id, firstMember.session_reply_id);
      const statusText = isGroup
        ? `${activeConv.members.length}명 참여 중`
        : firstContact
        ? `${firstContact.dir_name} · ${firstContact.branch_name}`
        : "온라인";

      chatScreen = `
        <header class="rc-mob-header chat-hd">
          <button type="button" class="rc-ibtn" data-mobile-back title="목록으로 돌아가기" aria-label="뒤로 가기">
            ${ICONS.back}
          </button>
          <div class="rc-mob-chat-meta">
            <span class="rc-avatar sm ${isGroup ? "is-group" : ""}">
              ${esc(isGroup ? `${activeConv.members.length}` : avatarChar(title))}
              ${!isGroup && firstContact ? `<span class="rc-avatar-status ${firstContact.turn_state === "busy" ? "busy" : ""}"></span>` : ""}
            </span>
            <div class="rc-mob-chat-titles">
              <div class="rc-mob-chat-name">${esc(title)}</div>
              <div class="rc-mob-chat-sub">${esc(statusText)}</div>
            </div>
          </div>
          <button type="button" class="rc-ibtn" data-open-mobile-chat-options="${esc(activeConv.conv_id)}" title="대화 옵션" aria-label="대화 옵션">
            ${ICONS.more}
          </button>
        </header>
        ${activeConv.retention_gap ? renderRetentionGapBanner(activeConv.conv_id) : ""}
        ${renderMessageTimeline(activeConv)}
        ${renderComposer(activeConv)}
      `;
    }

    return `
      <div class="rc-root" data-layout="mobile" data-has-close="false">
        <div class="rc-mobile-shell" data-pane="${pane}">
          <section class="rc-mob-screen rc-mob-list-screen" aria-label="${esc(listTitle)}">
            <header class="rc-mob-header">
              <h2 class="rc-mob-title">${esc(listTitle)}</h2>
              <div>${listAction}</div>
            </header>
            <div class="rc-mob-body">${listBody}</div>
            <nav class="rc-mob-tabbar" aria-label="하단 탭">
              <button type="button" class="rc-mob-tab" data-mobile-tab="chats" aria-pressed="${ui.mobileTab === "chats" ? "true" : "false"}">
                ${ICONS.chat}
                <span>채팅</span>
                ${totalUnread ? `<span class="rc-mob-tab-badge">${totalUnread}</span>` : ""}
              </button>
              <button type="button" class="rc-mob-tab" data-mobile-tab="addressbook" aria-pressed="${ui.mobileTab === "addressbook" ? "true" : "false"}">
                ${ICONS.contacts}
                <span>주소록</span>
              </button>
              <button type="button" class="rc-mob-tab" data-mobile-tab="settings" aria-pressed="${ui.mobileTab === "settings" ? "true" : "false"}">
                ${ICONS.settings}
                <span>설정</span>
              </button>
            </nav>
          </section>

          <section class="rc-mob-screen rc-mob-chat-screen" aria-label="채팅 화면">
            ${chatScreen}
          </section>
        </div>
        ${renderModal()}
        <div class="rc-toast" role="status" ${ui.toastText ? "" : "hidden"}>${esc(ui.toastText)}</div>
      </div>
    `;
  }

  /* ------------------------------------------------------------------------
     Modals (New Group, Add Member, Pair PC, Backup/Import, Mobile Chat Options)
     ------------------------------------------------------------------------ */
  function renderModal() {
    if (!ui.modal) return "";
    const m = ui.modal;

    if (m.type === "new-group" || m.type === "add-member") {
      const contacts = api.listContacts();
      const targetConv =
        m.type === "add-member"
          ? api.listConversations().find((c) => c.conv_id === m.convId)
          : null;
      const existingKeys = new Set(
        (targetConv?.members || []).map((x) => `${x.host_id}::${x.session_reply_id}`)
      );
      const candidates = contacts.filter(
        (c) => !existingKeys.has(`${c.host_id}::${c.session_reply_id}`)
      );

      return `
        <div class="rc-modal-backdrop" data-modal-backdrop>
          <section class="rc-modal-card" role="dialog" aria-modal="true" aria-label="${m.type === "new-group" ? "새 단톡방 만들기" : "대화 멤버 추가"}">
            <div class="rc-modal-hd">
              <h4>${m.type === "new-group" ? "새 단톡방 만들기" : "세션 멤버 추가"}</h4>
              <button type="button" class="rc-ibtn" data-close-modal aria-label="닫기">${ICONS.close}</button>
            </div>
            <form data-member-modal-form="${esc(m.type)}" data-conv-id="${esc(m.convId || "")}" style="display:flex;flex-direction:column;gap:10px">
              ${
                m.type === "new-group"
                  ? `<input type="text" class="rc-text-input sans" name="roomTitle" placeholder="채팅방 이름 (선택 · 비우면 참여자 이름 조합)" />`
                  : ""
              }
              <div class="rc-pick-list">
                ${
                  candidates.length
                    ? candidates
                        .map(
                          (c) => `
                      <label class="rc-pick-row">
                        <input type="checkbox" name="member" value="${esc(c.host_id)}|${esc(c.session_reply_id)}" />
                        <span class="rc-hb" data-harness="${esc(c.harness)}">${esc(harnessShort(c.harness))}</span>
                        <span style="flex:1;font-size:12.5px;font-weight:700">${esc(c.session_label)}</span>
                        <span style="font-size:10.5px;color:var(--wb-muted-fg);font-family:var(--wb-mono)">${esc(c.dir_name)}</span>
                      </label>
                    `
                        )
                        .join("")
                    : `<div style="font-size:12px;color:var(--wb-muted-fg);padding:8px">추가할 수 있는 세션이 모두 참여 중입니다.</div>`
                }
              </div>
              <div class="rc-modal-actions">
                <button type="button" class="rc-pill-btn" data-close-modal>취소</button>
                <button type="submit" class="rc-pill-btn solid" ${candidates.length ? "" : "disabled"}>
                  ${m.type === "new-group" ? "채팅방 만들기" : "추가하기"}
                </button>
              </div>
            </form>
          </section>
        </div>
      `;
    }

    if (m.type === "pair-pc") {
      return `
        <div class="rc-modal-backdrop" data-modal-backdrop>
          <section class="rc-modal-card" role="dialog" aria-modal="true" aria-label="PC 추가">
            <div class="rc-modal-hd">
              <h4>새 PC 페어링</h4>
              <button type="button" class="rc-ibtn" data-close-modal aria-label="닫기">${ICONS.close}</button>
            </div>
            <p style="margin:0;font-size:12px;color:var(--wb-muted-fg)">
              다른 PC의 Serve 탭에서 발급한 <code>#pair=…</code> URL을 붙여넣어 연결합니다.
            </p>
            <form data-pair-pc-form style="display:flex;flex-direction:column;gap:10px">
              <input type="text" class="rc-text-input" name="pairUri" placeholder="https://kang-sw.github.io/werkschaft/remote/#pair=v=1&..." />
              <div class="rc-modal-actions" style="justify-content:space-between">
                <button type="button" class="rc-pill-btn" data-fill-sample-pair>샘플 URI 채우기</button>
                <div style="display:flex;gap:6px">
                  <button type="button" class="rc-pill-btn" data-close-modal>취소</button>
                  <button type="submit" class="rc-pill-btn solid">연결</button>
                </div>
              </div>
            </form>
          </section>
        </div>
      `;
    }

    if (m.type === "backup") {
      const json = api.exportBackupJson();
      return `
        <div class="rc-modal-backdrop" data-modal-backdrop>
          <section class="rc-modal-card" role="dialog" aria-modal="true" aria-label="백업 및 가져오기">
            <div class="rc-modal-hd">
              <h4>Zero-Secret 백업 / 가져오기</h4>
              <button type="button" class="rc-ibtn" data-close-modal aria-label="닫기">${ICONS.close}</button>
            </div>
            <p style="margin:0;font-size:12px;color:var(--wb-muted-fg)">
              HOST_TOKEN과 암호화 개인키를 제외한 대화·주소록 스냅샷입니다.
            </p>
            <div class="rc-url-well" style="max-height:140px">${esc(json)}</div>
            <div class="rc-modal-actions">
              <button type="button" class="rc-pill-btn" data-copy-backup>${ICONS.copy}<span>JSON 복사</span></button>
              <button type="button" class="rc-pill-btn solid" data-close-modal>완료</button>
            </div>
          </section>
        </div>
      `;
    }

    if (m.type === "mobile-chat-options") {
      const conv = api.listConversations().find((c) => c.conv_id === m.convId);
      if (!conv) return "";
      const isGroup = conv.conv_kind === "group";
      return `
        <div class="rc-modal-backdrop" data-modal-backdrop>
          <section class="rc-modal-card" role="dialog" aria-modal="true" aria-label="대화 옵션">
            <div class="rc-modal-hd">
              <h4>${esc(api.roomTitle(conv))} 옵션</h4>
              <button type="button" class="rc-ibtn" data-close-modal aria-label="닫기">${ICONS.close}</button>
            </div>
            <div class="rc-switch-row">
              <div class="rc-switch-meta">
                <span class="rc-switch-label">알림 음소거</span>
                <span class="rc-switch-sub">새 메시지 배지와 푸시를 조용히 유지</span>
              </div>
              <button type="button" class="rc-switch" role="switch" aria-checked="${conv.muted ? "true" : "false"}" data-toggle-mute="${esc(conv.conv_id)}"></button>
            </div>
            ${
              isGroup
                ? `
              <div class="rc-switch-row">
                <div class="rc-switch-meta">
                  <span class="rc-switch-label">Auto-Flush</span>
                  <span class="rc-switch-sub">단톡방 에이전트 응답을 확인 없이 자동 전달</span>
                </div>
                <button type="button" class="rc-switch" role="switch" aria-checked="${conv.auto_flush ? "true" : "false"}" data-toggle-autoflush="${esc(conv.conv_id)}"></button>
              </div>
            `
                : ""
            }
            <button type="button" class="rc-pill-btn primary" data-open-add-member="${esc(conv.conv_id)}">
              ${ICONS.userPlus}<span>이 대화에 세션 추가</span>
            </button>
          </section>
        </div>
      `;
    }

    return "";
  }

  /* ------------------------------------------------------------------------
     Viewport Wrappers (Desktop Dashboard Shell, Tablet Frame, Phone Frame)
     ------------------------------------------------------------------------ */
  function renderDesktopViewport(preset) {
    const localContacts = api.listContacts().filter((c) => c.host_id === "host-local");
    const activeStageContact =
      localContacts.find((c) => c.session_reply_id === ui.activeStageSessionId) || localContacts[0];
    const totalUnread = api.getTotalUnreadCount();

    return `
      <div class="desk-shell ${ui.drawerOpen ? "drawer-open" : ""}" data-desk-shell>
        <header class="desk-topbar">
          <div class="desk-top-left">
            <span class="desk-logo"><span class="desk-logo-mark">W</span>Werkschaft</span>
            <span class="desk-top-pill"><span class="dot"></span>${esc(activeStageContact?.session_label || "아트")} · ${esc(activeStageContact?.branch_name || "develop")}</span>
          </div>
          <div class="desk-top-right">
            <span class="desk-hint-chip">레일 세션을 드로어로 드래그해 대화 열기 / 단톡방 추가</span>
          </div>
        </header>

        <aside class="desk-rail" aria-label="세션 레일">
          <div class="desk-rail-hd">
            <span>Sessions</span>
            <span class="desk-rail-count tabular">${localContacts.length}</span>
          </div>
          <div class="desk-rail-list">
            <div class="desk-ws-bar">
              <span>devenv</span>
              <span class="desk-ws-path">~/devenv</span>
              <span class="desk-ws-ct tabular">${localContacts.length}</span>
            </div>
            <div class="desk-branch-hd">
              ${ICONS.branch}<span>develop · worktrees</span>
            </div>
            ${localContacts
              .map((c) => {
                const isActive = c.session_reply_id === ui.activeStageSessionId;
                const isDragging =
                  ui.dragPayload && ui.dragPayload.sessionIds.includes(c.session_reply_id);
                return `
                  <div class="desk-session-row ${isActive ? "is-active" : ""} ${isDragging ? "is-dragging" : ""}"
                    draggable="true"
                    data-rail-session-id="${esc(c.session_reply_id)}"
                    data-rail-session-label="${esc(c.session_label)}"
                    title="클릭: 작업 세션 전환 · 드래그: Remote Chat으로 끌어와 대화 시작/추가">
                    <span class="desk-row-grip">${ICONS.grip}</span>
                    <span class="rc-hb" data-harness="${esc(c.harness)}">
                      ${esc(harnessShort(c.harness))}
                      ${c.binding_mode === "remote_bound" ? `<span class="rc-remote-dot" title="원격 노출 중"></span>` : ""}
                    </span>
                    <div class="desk-row-main">
                      <div class="desk-row-top">
                        <span class="desk-row-name">${esc(c.session_label)}</span>
                        ${c.turn_state === "busy" ? `<span class="rc-badge">응답 중</span>` : ""}
                      </div>
                      <div class="desk-row-sub">${esc(c.dir_name)} · ${esc(c.branch_name)}</div>
                    </div>
                  </div>
                `;
              })
              .join("")}
            <div class="desk-rail-tip">
              <strong>왼쪽 세션 레일 항상 노출</strong><br/>
              드로어가 열려도 레일이 가려지지 않으며, 세션을 채팅 목록이나 대화창에 드롭해 즉시 1:1·단톡방을 만들 수 있습니다.
            </div>
          </div>
        </aside>

        <main class="desk-stage" aria-label="대시보드 작업 영역">
          <div class="desk-stage-hd">
            <div class="desk-stage-title">
              <span>${esc(activeStageContact?.session_label || "아트")}</span>
              <span class="desk-phase-pill">Working · ${esc(activeStageContact?.branch_name || "develop")}</span>
            </div>
          </div>
          <div class="desk-stage-cards">
            <div class="desk-mock-card">
              <h4>Session Timeline · ${esc(activeStageContact?.dir_name || "devenv")}</h4>
              <div class="desk-mock-line"></div>
              <div class="desk-mock-line mid"></div>
              <div class="desk-mock-line short"></div>
            </div>
            <div class="desk-mock-card">
              <h4>Active Diff &amp; Checks</h4>
              <div class="desk-mock-line mid"></div>
              <div class="desk-mock-line"></div>
              <div class="desk-mock-line short"></div>
            </div>
          </div>
          <div class="desk-stage-cta">
            <span>드로어 바깥 영역을 클릭하거나 <kbd>Esc</kbd>를 누르면 닫히고, 하단 말풍선 버튼으로 다시 열 수 있습니다.</span>
          </div>
        </main>

        <div class="desk-stage-scrim" data-close-drawer title="바깥 클릭으로 드로어 닫기"></div>

        <aside class="desk-drawer" role="region" aria-label="Companion Remote Chat 드로어" aria-hidden="${ui.drawerOpen ? "false" : "true"}">
          ${renderTabletLayout(preset.capabilities)}
        </aside>

        <footer class="desk-bottombar">
          <div class="desk-bot-left">
            <span class="desk-bot-item">홈</span>
            <span class="desk-bot-item">Werkschaft 설정</span>
            <span class="desk-bot-item">UI 설정</span>
          </div>
          <div class="desk-bot-right">
            <span class="desk-bot-item tabular">Daemon v0.55.0</span>
            <button type="button"
              class="desk-rc-trigger"
              data-toggle-drawer
              aria-expanded="${ui.drawerOpen ? "true" : "false"}"
              title="Companion Remote Chat 열기/닫기 (Alt+R)">
              ${ICONS.chatSm}
              <span>Remote Chat</span>
              ${totalUnread ? `<span class="desk-rc-badge">${totalUnread}</span>` : ""}
            </button>
          </div>
        </footer>
      </div>
    `;
  }

  function renderTabletPwaViewport(preset) {
    return `
      <div class="tablet-frame" aria-label="태블릿 PWA 프레임">
        <div class="tablet-screen">
          <div class="tablet-statusbar">
            <span>09:16 · Werkschaft Remote PWA</span>
            <span class="phone-status-icons">${ICONS.wifi}<span>100%</span>${ICONS.battery}</span>
          </div>
          <div class="tablet-app-host">
            ${renderTabletLayout(preset.capabilities)}
          </div>
        </div>
      </div>
    `;
  }

  function renderMobilePwaViewport(preset) {
    return `
      <div class="phone-frame" aria-label="모바일 PWA 프레임 (390×844)">
        <div class="phone-screen">
          <div class="phone-statusbar">
            <span>9:16</span>
            <span class="phone-island" aria-hidden="true"></span>
            <span class="phone-status-icons">${ICONS.wifi}${ICONS.battery}</span>
          </div>
          <div class="phone-app-host">
            ${renderMobileLayout(preset.capabilities)}
          </div>
          <div class="phone-home-indicator" aria-hidden="true">
            <span class="phone-home-bar"></span>
          </div>
        </div>
      </div>
    `;
  }

  /* ------------------------------------------------------------------------
     Render & Event Delegation
     ------------------------------------------------------------------------ */
  function render(opts = {}) {
    const preset = currentPreset();
    stageEl.dataset.viewport = ui.viewport;

    if (ui.viewport === "desktop-drawer") {
      stageEl.innerHTML = renderDesktopViewport(preset);
    } else if (ui.viewport === "tablet-pwa") {
      stageEl.innerHTML = renderTabletPwaViewport(preset);
    } else {
      stageEl.innerHTML = renderMobilePwaViewport(preset);
    }

    if (opts.scrollMessagesBottom) {
      const scroller = stageEl.querySelector("[data-message-scroller]");
      if (scroller) scroller.scrollTop = scroller.scrollHeight;
    }

    if (opts.focusComposer) {
      const input = stageEl.querySelector("[data-composer-input]");
      if (input && !input.disabled) {
        input.focus();
        const len = input.value.length;
        input.setSelectionRange(len, len);
      }
    }
  }

  // Preview Toolbar clicks
  toolbarEl.addEventListener("click", (event) => {
    const vpBtn = event.target.closest("[data-set-viewport]");
    if (vpBtn) {
      setViewport(vpBtn.dataset.setViewport);
      return;
    }
    const presetBtn = event.target.closest("[data-set-preset]");
    if (presetBtn) {
      setDataPreset(presetBtn.dataset.setPreset);
      return;
    }
    const themeBtn = event.target.closest("[data-set-theme]");
    if (themeBtn) {
      setTheme(themeBtn.dataset.setTheme);
    }
  });

  // Delegated Stage clicks
  stageEl.addEventListener("click", (event) => {
    const target = event.target;

    // Theme toggle inside mobile settings
    const themeBtn = target.closest("[data-set-theme]");
    if (themeBtn) {
      setTheme(themeBtn.dataset.setTheme);
      return;
    }

    // Desktop drawer open/close
    if (target.closest("[data-toggle-drawer]")) {
      ui.drawerOpen = !ui.drawerOpen;
      const shell = stageEl.querySelector("[data-desk-shell]");
      const trigger = stageEl.querySelector("[data-toggle-drawer]");
      const drawer = stageEl.querySelector(".desk-drawer");
      if (shell) shell.classList.toggle("drawer-open", ui.drawerOpen);
      if (trigger) trigger.setAttribute("aria-expanded", String(ui.drawerOpen));
      if (drawer) drawer.setAttribute("aria-hidden", String(!ui.drawerOpen));
      return;
    }

    if (target.closest("[data-close-drawer]")) {
      ui.drawerOpen = false;
      const shell = stageEl.querySelector("[data-desk-shell]");
      const trigger = stageEl.querySelector("[data-toggle-drawer]");
      const drawer = stageEl.querySelector(".desk-drawer");
      if (shell) shell.classList.toggle("drawer-open", false);
      if (trigger) trigger.setAttribute("aria-expanded", "false");
      if (drawer) drawer.setAttribute("aria-hidden", "true");
      return;
    }

    // Desktop left Session Rail click -> switches active workspace stage session
    const railRow = target.closest("[data-rail-session-id]");
    if (railRow) {
      ui.activeStageSessionId = railRow.dataset.railSessionId;
      render();
      return;
    }

    // Close modal
    if (target.closest("[data-close-modal]") || target.matches("[data-modal-backdrop]")) {
      ui.modal = null;
      render();
      return;
    }

    // Tablet rail tab switch
    const tabletTabBtn = target.closest("[data-tablet-tab]");
    if (tabletTabBtn) {
      ui.tabletTab = tabletTabBtn.dataset.tabletTab;
      render();
      return;
    }

    // Mobile tab switch
    const mobileTabBtn = target.closest("[data-mobile-tab]");
    if (mobileTabBtn) {
      ui.mobileTab = mobileTabBtn.dataset.mobileTab;
      ui.mobilePane = "list";
      render();
      return;
    }

    // Mobile back button (pop chat screen -> list)
    if (target.closest("[data-mobile-back]")) {
      ui.mobilePane = "list";
      const shell = stageEl.querySelector(".rc-mobile-shell");
      if (shell) shell.dataset.pane = "list";
      return;
    }

    // Open conversation
    const convBtn = target.closest("[data-open-conv]");
    if (convBtn) {
      openConversation(convBtn.dataset.openConv);
      return;
    }

    // Address book contact click -> immediately opens/focuses 1:1 DM!
    const contactBtn = target.closest("[data-open-contact-id]");
    if (contactBtn) {
      void openContactDM(
        contactBtn.dataset.openContactHost,
        contactBtn.dataset.openContactId,
        currentPreset().layout === "tablet"
      );
      return;
    }

    // Empty state quick actions
    if (target.closest("[data-quick-start-art]")) {
      void openContactDM("host-local", "sess-art", false);
      return;
    }
    if (target.closest("[data-quick-open-serve]")) {
      ui.tabletTab = "serve";
      render();
      return;
    }
    if (target.closest("[data-quick-open-contacts]")) {
      ui.tabletTab = "addressbook";
      render();
      return;
    }

    // Chat header controls
    const muteBtn = target.closest("[data-toggle-mute]");
    if (muteBtn) {
      const convId = muteBtn.dataset.toggleMute;
      const conv = api.listConversations().find((c) => c.conv_id === convId);
      if (conv) {
        void api.setMuted(convId, !conv.muted).then(() => {
          showToast(conv.muted ? "음소거를 해제했습니다" : "대화를 음소거했습니다");
          render();
        });
      }
      return;
    }

    const flushBtn = target.closest("[data-toggle-autoflush]");
    if (flushBtn) {
      const convId = flushBtn.dataset.toggleAutoflush;
      const conv = api.listConversations().find((c) => c.conv_id === convId);
      if (conv) {
        void api.setAutoFlush(convId, !conv.auto_flush).then(() => {
          showToast(`Auto-Flush: ${conv.auto_flush ? "OFF" : "ON"}`);
          render();
        });
      }
      return;
    }

    const removeMemberBtn = target.closest("[data-remove-member]");
    if (removeMemberBtn) {
      const [convId, hostId, sessionReplyId] = removeMemberBtn.dataset.removeMember.split("|");
      void api
        .removeMemberFromConversation(convId, { host_id: hostId, session_reply_id: sessionReplyId })
        .then(() => {
          showToast("멤버를 대화에서 제외했습니다");
          render();
        });
      return;
    }

    const dismissGapBtn = target.closest("[data-dismiss-gap]");
    if (dismissGapBtn) {
      api.dismissRetentionGap(dismissGapBtn.dataset.dismissGap);
      showToast("이력 누락 배너를 닫았습니다");
      render();
      return;
    }

    // Modals open triggers
    if (target.closest("[data-open-new-group]")) {
      ui.modal = { type: "new-group" };
      render();
      return;
    }

    const addMemBtn = target.closest("[data-open-add-member]");
    if (addMemBtn) {
      ui.modal = { type: "add-member", convId: addMemBtn.dataset.openAddMember };
      render();
      return;
    }

    if (target.closest("[data-open-pair-pc]")) {
      ui.modal = { type: "pair-pc" };
      render();
      return;
    }

    if (target.closest("[data-open-backup]")) {
      ui.modal = { type: "backup" };
      render();
      return;
    }

    const mobOptBtn = target.closest("[data-open-mobile-chat-options]");
    if (mobOptBtn) {
      ui.modal = { type: "mobile-chat-options", convId: mobOptBtn.dataset.openMobileChatOptions };
      render();
      return;
    }

    // Pair PC sample helper
    if (target.closest("[data-fill-sample-pair]")) {
      const input = stageEl.querySelector('[data-pair-pc-form] input[name="pairUri"]');
      if (input) {
        input.value = `${DEFAULT_PWA_ORIGIN}#pair=v=1&code=WS7781M2&relay=https%3A%2F%2Fws-remote-lab.workers.dev&host=Linux+%EC%84%9C%EB%B2%84+%C2%B7+%EC%97%B0%EA%B5%AC%EC%8B%A4`;
        input.focus();
      }
      return;
    }

    // Backup copy
    if (target.closest("[data-copy-backup]")) {
      const text = api.exportBackupJson();
      navigator.clipboard?.writeText(text).catch(() => {});
      showToast("백업 JSON을 클립보드에 복사했습니다");
      return;
    }

    // Serve actions
    if (target.closest("[data-copy-pair-url]")) {
      const snap = api.getServeSnapshot();
      navigator.clipboard?.writeText(snap.pairing.pair_uri).catch(() => {});
      showToast("Scan-to-Open 페어링 URL을 복사했습니다");
      return;
    }

    if (target.closest("[data-reissue-qr]")) {
      void api.createPairing().then(() => {
        showToast("새 1회용 페어링 QR을 발급했습니다");
        render();
      });
      return;
    }

    if (target.closest("[data-reset-pwa-origin]")) {
      void api.resetPwaOrigin().then((snap) => {
        ui.pwaOriginDraft = snap.pwaOrigin;
        showToast("PWA Host URL을 기본값으로 복원했습니다");
        render();
      });
      return;
    }

    if (target.closest("[data-serve-verify]")) {
      void api.verifyServe().then(() => {
        showToast("Cloudflare Worker 연결 검증 완료 (200 OK)");
        render();
      });
      return;
    }

    if (target.closest("[data-serve-disconnect]")) {
      void api.disconnectRemote().then(() => {
        showToast("원격 연결을 일시 중단했습니다 (Worker 유지)");
        render();
      });
      return;
    }

    if (target.closest("[data-serve-reconnect]")) {
      void api.reconnectRemote().then(() => {
        showToast("Cloudflare Worker에 다시 연결했습니다");
        render();
      });
      return;
    }

    const bindBtn = target.closest("[data-toggle-binding]");
    if (bindBtn) {
      void api.toggleSessionBinding(bindBtn.dataset.toggleBinding).then((entry) => {
        if (entry) {
          showToast(
            `${entry.session_label}: ${entry.binding_mode === "remote_bound" ? "원격 노출 켜짐" : "로컬 전용으로 전환"}`
          );
          render();
        }
      });
      return;
    }

    const revokeBtn = target.closest("[data-revoke-device]");
    if (revokeBtn) {
      void api.revokeDevice(revokeBtn.dataset.revokeDevice).then(() => {
        showToast("기기 연결을 해제했습니다");
        render();
      });
      return;
    }

    // Mobile Web Push toggle
    if (target.closest("[data-toggle-push]")) {
      void api.togglePush().then((push) => {
        showToast(push.enabled ? "Web Push 알림을 활성화했습니다" : "Web Push 알림을 껐습니다");
        render();
      });
    }
  });

  // Form submissions (composer, PWA origin override, modals)
  stageEl.addEventListener("submit", (event) => {
    const form = event.target;

    if (form.matches("[data-composer-form]")) {
      event.preventDefault();
      const convId = form.dataset.composerForm;
      const input = form.querySelector("[data-composer-input]");
      if (input) void submitMessage(convId, input.value);
      return;
    }

    if (form.matches("[data-pwa-origin-form]")) {
      event.preventDefault();
      const input = form.querySelector('input[name="pwaOrigin"]');
      const raw = input ? input.value : "";
      void api
        .setPwaOrigin(raw)
        .then((snap) => {
          ui.pwaOriginDraft = snap.pwaOrigin;
          showToast("PWA Host URL 변경 · 새 QR에 반영되었습니다");
          render();
        })
        .catch((err) => showToast(err.message || "유효한 URL을 입력하세요"));
      return;
    }

    if (form.matches("[data-member-modal-form]")) {
      event.preventDefault();
      const kind = form.dataset.memberModalForm;
      const convId = form.dataset.convId;
      const checked = [...form.querySelectorAll('input[name="member"]:checked')].map((el) => {
        const [host_id, session_reply_id] = el.value.split("|");
        return { host_id, session_reply_id };
      });
      if (!checked.length) {
        showToast("세션을 1개 이상 선택하세요");
        return;
      }
      if (kind === "new-group") {
        const titleInput = form.querySelector('input[name="roomTitle"]');
        const title = titleInput ? titleInput.value : "";
        void api.createGroup(checked, title).then((conv) => {
          ui.modal = null;
          showToast("새 채팅방을 만들었습니다");
          openConversation(conv.conv_id, { switchTabToChats: true, focusComposer: true });
        });
      } else {
        void api.addMembersToConversation(convId, checked).then((res) => {
          ui.modal = null;
          if (res?.addedLabels?.length) {
            showToast(`${res.addedLabels.join(", ")} 세션을 추가했습니다`);
          }
          render({ scrollMessagesBottom: true });
        });
      }
      return;
    }

    if (form.matches("[data-pair-pc-form]")) {
      event.preventDefault();
      const input = form.querySelector('input[name="pairUri"]');
      void api
        .pairHostFromUri(input?.value || "")
        .then((host) => {
          ui.modal = null;
          showToast(`${host.host_name} 페어링 완료`);
          render();
        })
        .catch((err) => showToast(err.message || "페어링 실패"));
    }
  });

  // Input listeners (auto-growing composer + draft persistence + PWA URL draft)
  stageEl.addEventListener("input", (event) => {
    const input = event.target;
    if (input.matches("[data-composer-input]")) {
      ui.drafts.set(input.dataset.composerInput, input.value);
      input.style.height = "auto";
      input.style.height = `${Math.min(108, Math.max(24, input.scrollHeight))}px`;
      return;
    }
    if (input.matches('[data-pwa-origin-form] input[name="pwaOrigin"]')) {
      ui.pwaOriginDraft = input.value;
    }
  });

  stageEl.addEventListener("keydown", (event) => {
    if (event.target.matches("[data-composer-input]")) {
      if (event.key === "Enter" && !event.shiftKey && !event.isComposing) {
        event.preventDefault();
        void submitMessage(event.target.dataset.composerInput, event.target.value);
      }
    }
  });

  /* ------------------------------------------------------------------------
     Real Interactive Drag-from-Rail (Desktop Daemon Drawer)
     ------------------------------------------------------------------------ */
  function updateDragVisualsOnly() {
    const newZone = stageEl.querySelector("[data-drop-new]");
    if (newZone) newZone.classList.toggle("is-hover", ui.dropTargetKind === "new");

    stageEl.querySelectorAll("[data-drop-conv]").forEach((row) => {
      const hover = ui.dropTargetKind === "conv" && ui.dropTargetConvId === row.dataset.dropConv;
      row.classList.toggle("is-drop-hover", hover);
    });

    const rightPane = stageEl.querySelector("[data-drop-pane]");
    if (rightPane) rightPane.classList.toggle("is-drop-hover", ui.dropTargetKind === "pane");
  }

  stageEl.addEventListener("dragstart", (event) => {
    const row = event.target.closest("[data-rail-session-id]");
    if (!row || !currentPreset().capabilities.railDragDrop) return;
    const sessionId = row.dataset.railSessionId;
    const label = row.dataset.railSessionLabel;
    ui.dragPayload = { kind: "session", sessionIds: [sessionId], label };
    if (event.dataTransfer) {
      event.dataTransfer.effectAllowed = "copy";
      event.dataTransfer.setData("text/plain", JSON.stringify(ui.dragPayload));
    }
    // Ensure drawer is open & chat list is visible when dragging
    if (!ui.drawerOpen) ui.drawerOpen = true;
    if (ui.tabletTab !== "chats") ui.tabletTab = "chats";
    // Defer render by one frame so browser captures the drag ghost cleanly
    requestAnimationFrame(() => render());
  });

  stageEl.addEventListener("dragover", (event) => {
    if (!ui.dragPayload || !currentPreset().capabilities.railDragDrop) return;
    const dropNew = event.target.closest("[data-drop-new]");
    const dropConv = event.target.closest("[data-drop-conv]");
    const dropListArea = event.target.closest("[data-drop-list-area]");
    const dropPane = event.target.closest("[data-drop-pane]");

    if (!dropNew && !dropConv && !dropListArea && !dropPane) return;
    event.preventDefault();
    if (event.dataTransfer) event.dataTransfer.dropEffect = "copy";

    let nextKind = null;
    let nextConvId = null;
    if (dropNew) {
      nextKind = "new";
    } else if (dropConv) {
      nextKind = "conv";
      nextConvId = dropConv.dataset.dropConv;
    } else if (dropListArea) {
      nextKind = "new";
    } else if (dropPane) {
      nextKind = "pane";
      nextConvId = dropPane.dataset.dropPane === "new" ? null : dropPane.dataset.dropPane;
    }

    if (nextKind !== ui.dropTargetKind || nextConvId !== ui.dropTargetConvId) {
      ui.dropTargetKind = nextKind;
      ui.dropTargetConvId = nextConvId;
      updateDragVisualsOnly();
    }
  });

  stageEl.addEventListener("drop", (event) => {
    if (!ui.dragPayload || !currentPreset().capabilities.railDragDrop) return;
    const dropNew = event.target.closest("[data-drop-new]");
    const dropConv = event.target.closest("[data-drop-conv]");
    const dropListArea = event.target.closest("[data-drop-list-area]");
    const dropPane = event.target.closest("[data-drop-pane]");
    if (!dropNew && !dropConv && !dropListArea && !dropPane) return;

    event.preventDefault();
    const payload = ui.dragPayload;
    let targetConvId = null;
    if (dropConv) {
      targetConvId = dropConv.dataset.dropConv;
    } else if (dropPane && dropPane.dataset.dropPane !== "new") {
      targetConvId = dropPane.dataset.dropPane;
    }

    ui.dragPayload = null;
    ui.dropTargetKind = null;
    ui.dropTargetConvId = null;

    void api.handleRailDrop(payload, targetConvId).then((result) => {
      if (!result) return;
      if (result.action === "added") {
        showToast(`${result.addedLabels.join(", ")} 세션을 대화에 추가했습니다`);
      } else if (result.action === "already_member") {
        showToast(`${payload.label} 세션은 이미 참여 중입니다`);
      } else {
        showToast(`${payload.label} 세션과 대화를 열었습니다`);
      }
      openConversation(result.conv.conv_id, { switchTabToChats: true, focusComposer: true });
    });
  });

  stageEl.addEventListener("dragend", () => {
    if (!ui.dragPayload) return;
    ui.dragPayload = null;
    ui.dropTargetKind = null;
    ui.dropTargetConvId = null;
    render();
  });

  // Global keyboard shortcuts (Escape dismisses modal first, then Desktop drawer)
  document.addEventListener("keydown", (event) => {
    if (event.key !== "Escape") return;
    if (ui.modal) {
      ui.modal = null;
      render();
      return;
    }
    if (ui.viewport === "desktop-drawer" && ui.drawerOpen) {
      ui.drawerOpen = false;
      const shell = stageEl.querySelector("[data-desk-shell]");
      const trigger = stageEl.querySelector("[data-toggle-drawer]");
      const drawer = stageEl.querySelector(".desk-drawer");
      if (shell) shell.classList.toggle("drawer-open", false);
      if (trigger) trigger.setAttribute("aria-expanded", "false");
      if (drawer) drawer.setAttribute("aria-hidden", "true");
    }
  });

  // Subscribe to async API events (simulated replies & typing indicator)
  api.subscribe((change) => {
    if (change.type === "message" || change.type === "typing") {
      const shouldFocus = document.activeElement?.matches("[data-composer-input]");
      render({ focusComposer: Boolean(shouldFocus), scrollMessagesBottom: true });
    }
  });

  // Live 1s countdown ticker for Serve QR without re-rendering inputs
  setInterval(() => {
    const badge = stageEl.querySelector("[data-serve-countdown]");
    if (badge) {
      badge.textContent = formatCountdown(badge.dataset.serveCountdown);
    }
  }, 1000);

  // Initial mount
  document.documentElement.dataset.theme = ui.theme;
  syncToolbar();
  render({ scrollMessagesBottom: true });
}

if (document.readyState === "loading") {
  document.addEventListener("DOMContentLoaded", bootMockup, { once: true });
} else {
  bootMockup();
}
