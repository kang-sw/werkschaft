/* Werkschaft Mail Extension Interactive Prototype v3 Controller
 * Preserves all settled v2 mechanics:
 *  - Unified Multi-Draft Tabbed Composer ((5466)=a) — no separate AI Proposal Tray
 *  - In-Place AI Co-Authoring with Inline Diff & 1-Click Undo ((5467)=a)
 *  - Open-Composer Privacy Boundary ((5468)=a)
 * v3 refinements:
 *  1. Stationary Bottom Draft Tab Strip (spatial idempotency; composer opens directly above strip)
 *  2. Unified Responsive Layout Modes (no 1-pane drilldown; horizontal split strictly >=1280px)
 *  3. Quiet Non-Disruptive Inline Expansion Sticky Header (identical row columns, zero header buttons)
 *  4. Responsive Mail Row Column Geometry (zero overlap across 640px / 900px / 1280px+)
 * Talks exclusively to window.WsMailMockApi; zero external network/storage calls.
 */
(function () {
  'use strict';

  const api = window.WsMailMockApi;
  if (!api) throw new Error('WsMailMockApi not loaded');

  const $ = (id) => document.getElementById(id);
  const dom = {
    simStage: $('simStage'),
    wsShell: $('wsShell'),
    simWidthVal: $('simWidthVal'),
    simBpLabel: $('simBpLabel'),
    simBgAiDraftBtn: $('simBgAiDraftBtn'),
    adapterName: $('adapterName'),
    adapterAccount: $('adapterAccount'),
    dockComposeBtn: $('dockComposeBtn'),
    panelMaximizeBtn: $('panelMaximizeBtn'),

    tabMail: $('tabMail'),
    tabDirectory: $('tabDirectory'),
    tabSearch: $('tabSearch'),

    sidebarScrim: $('sidebarScrim'),
    mailSidebar: $('mailSidebar'),
    composeBtn: $('composeBtn'),
    selfComposeBtn: $('selfComposeBtn'),
    folderListHost: $('folderListHost'),

    mailMain: $('mailMain'),
    sidebarToggleBtn: $('sidebarToggleBtn'),
    folderDropdownBtn: $('folderDropdownBtn'),
    currentFolderTitle: $('currentFolderTitle'),
    folderStats: $('folderStats'),
    markAllReadBtn: $('markAllReadBtn'),
    headerAiBadgeBtn: $('headerAiBadgeBtn'),
    quickSearchInput: $('quickSearchInput'),
    quickSearchClear: $('quickSearchClear'),
    advSearchBtn: $('advSearchBtn'),
    activeFilterBar: $('activeFilterBar'),

    selectAllCheckbox: $('selectAllCheckbox'),
    selectMenuBtn: $('selectMenuBtn'),
    tbDeleteBtn: $('tbDeleteBtn'),
    tbReadToggleBtn: $('tbReadToggleBtn'),
    tbSpamBtn: $('tbSpamBtn'),
    tbReplyBtn: $('tbReplyBtn'),
    tbReplyAllBtn: $('tbReplyAllBtn'),
    tbForwardBtn: $('tbForwardBtn'),
    tbMoveBtn: $('tbMoveBtn'),
    tbStarBtn: $('tbStarBtn'),
    tbMoreBtn: $('tbMoreBtn'),
    tbCollapseAllTreeBtn: $('tbCollapseAllTreeBtn'),
    tbRefreshBtn: $('tbRefreshBtn'),
    layoutSplitRightBtn: $('layoutSplitRightBtn'),

    mailWorkspace: $('mailWorkspace'),
    listPane: $('listPane'),
    listTableHead: $('listTableHead'),
    mailListScroll: $('mailListScroll'),
    listJumpPillBtn: $('listJumpPillBtn'),
    readerPane: $('readerPane'),
    readerTopBar: $('readerTopBar'),
    readerScroll: $('readerScroll'),
    jumpPillBtn: $('jumpPillBtn'),

    dirSearchInput: $('dirSearchInput'),
    dirListHost: $('dirListHost'),
    globalSearchInput: $('globalSearchInput'),
    globalSearchChips: $('globalSearchChips'),
    globalSearchResults: $('globalSearchResults'),

    // Unified Multi-Draft Composer Panel & Stationary Bottom Draft Tab Strip
    draftDockScrim: $('draftDockScrim'),
    draftDock: $('draftDock'),
    draftTabStrip: $('draftTabStrip'),
    draftTabsScroll: $('draftTabsScroll'),
    draftOverflowBtn: $('draftOverflowBtn'),
    draftNewTabBtn: $('draftNewTabBtn'),
    draftExpandToggleBtn: $('draftExpandToggleBtn'),
    draftComposerBody: $('draftComposerBody'),
    compOriginIcon: $('compOriginIcon'),
    compSummaryText: $('compSummaryText'),
    compPrivacyToggleBtn: $('compPrivacyToggleBtn'),
    compManualHandoffBadge: $('compManualHandoffBadge'),
    compUndoBtn: $('compUndoBtn'),
    compSavedHint: $('compSavedHint'),
    compMinimizeBtn: $('compMinimizeBtn'),
    composerForm: $('composerForm'),
    compTo: $('compTo'),
    compCc: $('compCc'),
    compBccRow: $('compBccRow'),
    compBcc: $('compBcc'),
    compSubject: $('compSubject'),
    aiFilledBanner: $('aiFilledBanner'),
    aiFilledUndoBtn: $('aiFilledUndoBtn'),
    aiCoauthorBar: $('aiCoauthorBar'),
    aiDiffCard: $('aiDiffCard'),
    compAttachRow: $('compAttachRow'),
    compBody: $('compBody'),
    compAddAttachBtn: $('compAddAttachBtn'),
    compToggleBccBtn: $('compToggleBccBtn'),
    compDeleteDraftBtn: $('compDeleteDraftBtn'),
    compSaveDraftBtn: $('compSaveDraftBtn'),
    compSendBtn: $('compSendBtn'),

    wsPopover: $('wsPopover'),
    toastHost: $('toastHost')
  };

  // ---- Application State (in-memory only) ----
  const state = {
    preset: 'full',
    prevNonFullPreset: 'dock640',
    bp: 'wide',          // 'compact' (<720) | 'medium' (720..1279) | 'wide' (>=1280)
    rowDensity: 'wide',  // 'compact' (<720) | 'medium' (720..959) | 'wide' (>=960)
    activeTab: 'mail',
    layout: 'split-right',          // active effective layout ('list-only' | 'split-bottom' | 'split-right')
    preferredLayout: 'split-right', // remembered user intent for graceful restore when returning >=1280px
    sidebarCollapsedWide: false,
    sidebarDrawerOpen: false,
    customFoldersExpanded: true,
    addingFolder: false,

    adapter: null,
    folders: [],
    activeFolderId: 'f-inbox',
    filterUnread: false,
    quickQuery: '',
    advanced: { sender: '', subject: '', hasAttachment: false, unreadOnly: false },
    sortBy: 'date',
    sortDir: 'desc',

    threads: [],
    totalThreads: 0,
    unreadThreads: 0,
    hasMore: false,
    loadingMore: false,

    selectedIds: new Set(),
    activeThreadId: 't-1001',
    activeThread: null,
    expandedMsgs: new Map(),      // threadId -> Set<msgId>
    revealedImgMsgs: new Set(),   // msgId
    expandedRcptMsgs: new Set(),  // msgId
    expandedQuotes: new Set(),    // msgId

    // In-Tree Inline Expansion in 목록 전용 mode (works across ALL widths: 640px, 900px, 1280px+)
    expandedListTreeIds: new Set(),
    treeThreadCache: new Map(),   // threadId -> full thread object
    activeListJumpCardId: null,

    // Unified Multi-Draft Tabbed Composer ((5466)=a, (5467)=a, (5468)=a)
    draftTabs: [],
    activeDraftId: null,
    composerExpanded: false,
    syncingComposerInputs: false,

    globalSearch: { query: '', hasAttachment: false, unreadOnly: false, starredOnly: false, aiAllowedOnly: false },
    activePopoverKey: null
  };

  let infiniteObserver = null;

  const ICONS = {
    layers: 'M12 2L2 7l10 5 10-5-10-5z M2 17l10 5 10-5 M2 12l10 5 10-5',
    inbox: 'M22 12h-6l-2 3h-4l-2-3H2 M5.45 5.11L2 12v6a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-6l-3.45-6.89A2 2 0 0 0 16.76 4H7.24a2 2 0 0 0-1.79 1.11z',
    star: 'M12 2l3.09 6.26L22 9.27l-5 4.87 1.18 6.88L12 17.77l-6.18 3.25L7 14.14 2 9.27l6.91-1.01L12 2z',
    paperclip: 'M21.44 11.05l-9.19 9.19a6 6 0 0 1-8.49-8.49l9.19-9.19a4 4 0 0 1 5.66 5.66l-9.2 9.19a2 2 0 0 1-2.83-2.83l8.49-8.48',
    send: 'M22 2L11 13 M22 2l-7 20-4-9-9-4 20-7z',
    'file-edit': 'M11 4H4a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-7 M18.5 2.5a2.12 2.12 0 0 1 3 3L12 15l-4 1 1-4 9.5-9.5z',
    bookmark: 'M19 21l-7-5-7 5V5a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2z',
    'shield-check': 'M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z M9 12l2 2 4-4',
    'shield-alert': 'M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z M12 8v4 M12 16h.01',
    folder: 'M22 19a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5l2 3h9a2 2 0 0 1 2 2z',
    trash: 'M3 6h18 M8 6V4h8v2 M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6',
    lock: 'M7 11V7a5 5 0 0 1 10 0v4 M5 11h14v10H5z',
    sparkle: 'M12 3l1.9 5.1L19 10l-5.1 1.9L12 17l-1.9-5.1L5 10l5.1-1.9z',
    mailOpen: 'M3 8l9 6 9-6 M3 8v11h18V8 M12 2l9 6 M12 2L3 8',
    mailClosed: 'M3 5h18v14H3z M3 5l9 7 9-7',
    reply: 'M9 17l-5-5 5-5 M4 12h11a4 4 0 0 1 4 4v3',
    replyAll: 'M7 17l-5-5 5-5 M12 17l-5-5 5-5 M7 12h10a4 4 0 0 1 4 4v3',
    forward: 'M15 17l5-5-5-5 M20 12H9a4 4 0 0 0-4 4v3',
    archive: 'M21 8v13H3V8 M1 3h22v5H1z M10 12h4',
    chevDown: 'M6 9l6 6 6-6',
    chevUp: 'M18 15l-6-6-6 6',
    chevRight: 'M9 18l6-6-6-6',
    arrowUp: 'M12 19V5 M5 12l7-7 7 7',
    arrowDown: 'M12 5v14 M19 12l-7 7-7-7',
    maximize: 'M15 3h6v6 M9 21H3v-6 M21 3l-7 7 M3 21l7-7',
    restore: 'M4 14h6v6 M20 10h-6V4 M14 10l7-7 M10 14l-7 7',
    plus: 'M12 5v14 M5 12h14',
    image: 'M3 5h18v14H3z M8.5 10a1.5 1.5 0 1 0 0-3 1.5 1.5 0 0 0 0 3z M21 15l-5-5L5 19'
  };

  function iconHtml(name, cls = 'ico') {
    const d = ICONS[name] || ICONS.folder;
    return `<svg class="${cls}" viewBox="0 0 24 24" aria-hidden="true"><path d="${d}"/></svg>`;
  }

  function esc(str) {
    return String(str ?? '')
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;')
      .replace(/'/g, '&#39;');
  }

  const REF_TODAY = new Date('2026-12-21T00:00:00+09:00').getTime();

  function formatListDate(ts, compact = false) {
    const d = new Date(ts);
    const pad = (n) => String(n).padStart(2, '0');
    if (ts >= REF_TODAY) {
      return compact
        ? `${pad(d.getHours())}:${pad(d.getMinutes())}`
        : `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
    }
    if (compact) {
      return `${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
    }
    const yy = String(d.getFullYear()).slice(-2);
    return `${yy}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
  }

  function formatFullDate(ts) {
    const d = new Date(ts);
    const pad = (n) => String(n).padStart(2, '0');
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
  }

  function formatSize(kb) {
    if (kb >= 1024) return `${(kb / 1024).toFixed(1)} MB`;
    return `${Math.max(1, Math.round(kb))} KB`;
  }

  function formatDraftSummary(draft) {
    if (!draft) return '(새 초안)';
    const subj = (draft.subject || '').trim();
    const to = (draft.to || '').trim().split(',')[0].trim();
    if (subj && to) return `${subj} · ${to}`;
    return subj || to || '(새 초안)';
  }

  // ---- Calm Toast (supports optional inline 1-click action button) ----
  function showToast(text, tone = 'info', action = null) {
    const el = document.createElement('div');
    el.className = `toast-item ${tone}`;
    const span = document.createElement('span');
    span.textContent = text;
    el.appendChild(span);
    if (action && action.label && typeof action.onClick === 'function') {
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'toast-action-btn';
      btn.textContent = action.label;
      btn.addEventListener('click', () => {
        el.remove();
        action.onClick();
      });
      el.appendChild(btn);
    }
    dom.toastHost.appendChild(el);
    window.setTimeout(() => {
      if (!el.isConnected) return;
      el.style.opacity = '0';
      el.style.transition = 'opacity .2s';
      window.setTimeout(() => el.remove(), 220);
    }, action ? 4800 : 2700);
  }

  // ---- Simple Line-Level Diff for Inline AI Diff Preview ((5467)=a) ----
  function buildLineDiff(oldText, newText) {
    const a = String(oldText || '').split('\n');
    const b = String(newText || '').split('\n');
    const out = [];
    const oldSet = new Set(a.map(s => s.trim()).filter(Boolean));
    const newSet = new Set(b.map(s => s.trim()).filter(Boolean));

    for (const line of a) {
      if (!line.trim()) continue;
      if (!newSet.has(line.trim())) out.push({ kind: 'del', text: line });
    }
    for (const line of b) {
      if (!line.trim()) continue;
      if (oldSet.has(line.trim())) out.push({ kind: 'ctx', text: line });
      else out.push({ kind: 'add', text: line });
    }
    return out;
  }

  // ---- Unified Responsive Breakpoint Engine (v3 Change 2: No 1-Pane Drilldown; Horizontal Split >=1280px) ----
  function applyPreset(preset) {
    if (preset !== 'full') state.prevNonFullPreset = preset;
    state.preset = preset;
    dom.simStage.dataset.preset = preset;
    document.querySelectorAll('.sim-btn').forEach((btn) => {
      btn.classList.toggle('active', btn.dataset.preset === preset);
    });
    updateMaximizeIcon();
    requestAnimationFrame(updateBreakpointFromWidth);
    window.setTimeout(updateBreakpointFromWidth, 230);
  }

  function toggleMaximize() {
    if (state.preset === 'full') applyPreset(state.prevNonFullPreset || 'dock640');
    else applyPreset('full');
  }

  function updateMaximizeIcon() {
    const isMax = state.preset === 'full';
    dom.panelMaximizeBtn.innerHTML = iconHtml(isMax ? 'restore' : 'maximize');
    dom.panelMaximizeBtn.title = isMax ? '이전 카드 크기(640px/900px)로 복원' : '1280px+ 전체폭으로 확대';
  }

  function applyEffectiveLayout(layout) {
    state.layout = layout;
    dom.mailWorkspace.dataset.layout = layout;
    document.querySelectorAll('.view-seg .ibtn').forEach((b) => {
      b.classList.toggle('active', b.dataset.layout === layout);
    });
  }

  function setLayout(layout, { userInitiated = true } = {}) {
    const allowSplitRight = state.bp === 'wide';
    if (userInitiated) {
      state.preferredLayout = layout;
    }
    const effective = (layout === 'split-right' && !allowSplitRight) ? 'split-bottom' : layout;
    applyEffectiveLayout(effective);
    renderMailList();
    syncCollapseAllTreePill();
    updateListJumpPill();
    if (effective !== 'list-only') requestAnimationFrame(updateJumpPill);
  }

  function updateBreakpointFromWidth() {
    const rect = dom.wsShell.getBoundingClientRect();
    const w = Math.round(rect.width);

    // Unified breakpoints:
    //   compact: <720px  (640px 도킹 카드) -> 목록 전용 + 수직 스플릿
    //   medium:  720..1279px (900px 드로어) -> 목록 전용 + 수직 스플릿
    //   wide:    >=1280px (1280px+ 전체) -> 목록 전용 + 수직 스플릿 + 수평 스플릿
    let bp = 'wide';
    if (w < 720) bp = 'compact';
    else if (w < 1280) bp = 'medium';

    let rowDensity = 'wide';
    if (w < 720) rowDensity = 'compact';
    else if (w < 960) rowDensity = 'medium';

    const bpChanged = bp !== state.bp;
    const densityChanged = rowDensity !== state.rowDensity;
    state.bp = bp;
    state.rowDensity = rowDensity;
    dom.wsShell.dataset.bp = bp;
    dom.wsShell.dataset.rowDensity = rowDensity;

    // Gate Horizontal Split (수평 스플릿 / 좌우 분할) strictly to >=1280px
    const allowSplitRight = bp === 'wide';
    if (dom.layoutSplitRightBtn) {
      dom.layoutSplitRightBtn.hidden = !allowSplitRight;
    }

    let layoutChanged = false;
    if (!allowSplitRight && state.layout === 'split-right') {
      // Auto-fallback cleanly below 1280px while preserving state.preferredLayout
      applyEffectiveLayout('split-bottom');
      layoutChanged = true;
    } else if (allowSplitRight && state.preferredLayout === 'split-right' && state.layout !== 'split-right') {
      // Restore gracefully when returning to >=1280px
      applyEffectiveLayout('split-right');
      layoutChanged = true;
    }

    dom.simWidthVal.textContent = `${w}px`;
    dom.simBpLabel.textContent =
      bp === 'compact' ? '도킹 (<1280px · 목록/상하)' :
      bp === 'medium' ? '드로어 (<1280px · 목록/상하)' :
      '전체 (1280px+ · 3모드)';

    if (bpChanged || densityChanged || layoutChanged) {
      if (bpChanged) {
        state.sidebarDrawerOpen = false;
        syncSidebarVisibility();
      }
      renderMailList();
      renderReaderTopBar();
      syncCollapseAllTreePill();
      if (state.layout !== 'list-only') requestAnimationFrame(updateJumpPill);
    }
    updateDraftTabOverflow();
    updateListJumpPill();
  }

  function syncSidebarVisibility() {
    if (state.bp === 'wide') {
      dom.mailSidebar.classList.toggle('collapsed', state.sidebarCollapsedWide);
      dom.mailSidebar.classList.remove('drawer-closed');
      dom.sidebarScrim.classList.remove('open');
    } else {
      dom.mailSidebar.classList.remove('collapsed');
      dom.mailSidebar.classList.toggle('drawer-closed', !state.sidebarDrawerOpen);
      dom.sidebarScrim.classList.toggle('open', state.sidebarDrawerOpen);
    }
  }

  // ---- Folder Sidebar ----
  async function refreshFolders() {
    state.folders = await api.listFolders();
    renderSidebar();
    renderHeaderFolderMeta();
  }

  function renderFolderRowHtml(f) {
    const active = f.id === state.activeFolderId;
    const aiAllowed = Boolean(f.ai_read_allowed);
    let badgeHtml = '';

    if (f.id === 'f-all') {
      const unreadAll = state.folders.find(x => x.id === 'f-all')?.unreadCount || 0;
      badgeHtml = `<button type="button" class="inline-chip unread-filter${state.filterUnread && active ? ' active' : ''}" data-action="filter-unread-all" title="안읽은 메일만 빠르게 필터">안읽음 ${unreadAll}</button>`;
    } else if (f.adapter_badge) {
      badgeHtml = `<button type="button" class="inline-chip adapter" data-action="adapter-badge" data-folder="${esc(f.id)}" title="어댑터 제공 기능: ${esc(f.adapter_badge)}">${esc(f.adapter_badge)}</button>`;
    } else if (f.can_empty && f.totalCount > 0) {
      badgeHtml = `<button type="button" class="inline-chip empty-btn" data-action="empty-folder" data-folder="${esc(f.id)}" title="${esc(f.name)} 비우기">비우기</button>`;
    }

    const countVal = f.id === 'f-drafts' ? f.totalCount : f.unreadCount;
    const countHtml = countVal > 0 && f.id !== 'f-all'
      ? `<span class="folder-count${f.id === 'f-drafts' ? ' muted' : ''}">${countVal}</span>`
      : '';

    const aiBtnHtml = f.ai_configurable
      ? `<button type="button" class="ai-perm-btn ${aiAllowed ? 'allowed' : 'excluded'}" data-action="ai-perm" data-folder="${esc(f.id)}" title="${aiAllowed ? 'AI 자동 읽기 허용 (클릭하여 변경)' : 'AI 자동 읽기 제외 (클릭하여 변경)'}">${aiAllowed ? 'AI' : iconHtml('lock', 'ico ico-sm')}</button>`
      : '';

    return `
      <div class="folder-row${active ? ' active' : ''}" data-folder-row="${esc(f.id)}">
        <button type="button" class="folder-btn" data-action="select-folder" data-folder="${esc(f.id)}">
          ${iconHtml(f.icon, 'ico ico-sm')}
          <span class="folder-name">${esc(f.name)}</span>
          ${countHtml}
        </button>
        ${badgeHtml}
        ${aiBtnHtml}
      </div>
    `;
  }

  function renderSidebar() {
    const coreVirtual = state.folders.filter(f => f.group === 'virtual' || f.group === 'core');
    const adapterFolders = state.folders.filter(f => f.group === 'adapter');
    const customFolders = state.folders.filter(f => f.group === 'custom');
    const systemFolders = state.folders.filter(f => f.group === 'system');

    let html = coreVirtual.map(renderFolderRowHtml).join('');
    if (adapterFolders.length) {
      html += `<div class="sb-divider"></div><div class="sb-section-head"><span>그룹웨어 연동</span><span style="font-weight:600;opacity:.75">어댑터</span></div>`;
      html += adapterFolders.map(renderFolderRowHtml).join('');
    }
    html += `<div class="sb-divider"></div>`;
    html += `
      <div class="sb-section-head">
        <button type="button" class="sb-section-toggle" data-action="toggle-custom-section">
          ${iconHtml(state.customFoldersExpanded ? 'chevDown' : 'chevRight', 'ico ico-sm')}
          <span>내 메일함</span>
        </button>
        <button type="button" class="ibtn" style="width:20px;height:20px" data-action="toggle-add-folder" title="새 메일함 추가">
          ${iconHtml('plus', 'ico ico-sm')}
        </button>
      </div>
    `;
    if (state.addingFolder) {
      html += `
        <form class="sb-add-folder-form" id="addFolderForm">
          <input type="text" id="newFolderNameInput" placeholder="새 메일함 이름..." maxlength="28" autocomplete="off">
          <button type="submit" class="btn-primary btn-sm">추가</button>
        </form>
      `;
    }
    if (state.customFoldersExpanded) html += customFolders.map(renderFolderRowHtml).join('');
    html += `<div class="sb-divider"></div>` + systemFolders.map(renderFolderRowHtml).join('');

    dom.folderListHost.innerHTML = html;

    if (state.addingFolder) {
      const inp = $('newFolderNameInput');
      if (inp) inp.focus();
      const form = $('addFolderForm');
      if (form) {
        form.addEventListener('submit', async (ev) => {
          ev.preventDefault();
          const val = inp ? inp.value.trim() : '';
          if (!val) return;
          try {
            const created = await api.createFolder({ name: val });
            state.addingFolder = false;
            state.customFoldersExpanded = true;
            await refreshFolders();
            showToast(`"${created.name}" 메일함이 추가되었습니다.`, 'ok');
          } catch (err) {
            showToast(err.message, 'warn');
          }
        });
      }
    }
  }

  function renderHeaderFolderMeta() {
    const f = state.folders.find(x => x.id === state.activeFolderId);
    dom.currentFolderTitle.textContent = f ? f.name : '받은메일함';
    dom.folderStats.innerHTML = `안읽음 <strong>${state.unreadThreads}</strong> / 전체 ${state.totalThreads}`;

    if (f && f.ai_configurable) {
      dom.headerAiBadgeBtn.hidden = false;
      const ok = Boolean(f.ai_read_allowed);
      dom.headerAiBadgeBtn.className = `ai-status-pill ${ok ? 'allowed' : 'excluded'}`;
      dom.headerAiBadgeBtn.innerHTML = ok
        ? `${iconHtml('sparkle', 'ico ico-sm')}<span>AI 읽기 허용</span>`
        : `${iconHtml('lock', 'ico ico-sm')}<span>AI 제외 폴더</span>`;
    } else {
      dom.headerAiBadgeBtn.hidden = true;
    }
  }

  // ---- Mail List + Quiet In-Tree Inline Expansion + Infinite Scroll ----
  async function loadThreads({ reset = true } = {}) {
    if (reset) {
      state.selectedIds.clear();
      dom.selectAllCheckbox.checked = false;
      dom.selectAllCheckbox.indeterminate = false;
    }

    const offset = reset ? 0 : state.threads.length;
    const limit = reset ? 15 : 10;
    const res = await api.listThreads({
      folderId: state.activeFolderId,
      filterUnread: state.filterUnread,
      query: state.quickQuery,
      advanced: state.advanced,
      sortBy: state.sortBy,
      sortDir: state.sortDir,
      offset,
      limit
    });

    state.threads = reset ? res.threads : state.threads.concat(res.threads);
    state.totalThreads = res.total;
    state.unreadThreads = res.unreadCount;
    state.hasMore = res.hasMore;

    renderHeaderFolderMeta();
    renderActiveFilterBar();
    renderMailList();
    syncToolbarState();
    syncCollapseAllTreePill();

    if (reset && state.threads.length && !state.threads.some(t => t.id === state.activeThreadId)) {
      await openThread(state.threads[0].id, { autoMarkRead: false, reopenDraftTab: false });
    } else if (reset && !state.threads.length) {
      state.activeThreadId = null;
      state.activeThread = null;
      renderReader();
    }
  }

  async function loadMoreThreads() {
    if (state.loadingMore || !state.hasMore) return;
    state.loadingMore = true;
    renderListFooter(true);
    await new Promise((r) => window.setTimeout(r, 200));
    await loadThreads({ reset: false });
    state.loadingMore = false;
  }

  function isListOnlyTreeMode() {
    return state.layout === 'list-only';
  }

  function isTabularMode() {
    return state.layout === 'list-only' || state.layout === 'split-bottom';
  }

  function syncCollapseAllTreePill() {
    const show = isListOnlyTreeMode() && state.expandedListTreeIds.size >= 2;
    dom.tbCollapseAllTreeBtn.hidden = !show;
    if (show) {
      dom.tbCollapseAllTreeBtn.innerHTML = `${iconHtml('chevUp', 'ico ico-sm')}<span>모두 접기 (${state.expandedListTreeIds.size})</span>`;
    }
  }

  // Shared tabular row cell renderer — GUARANTEES identical column structure, alignment, and density
  // for BOTH collapsed rows AND expanded sticky row headers (v3 Change 3 & Change 4)!
  function renderTabularRowCellsHtml(t, { isExpandedHead = false } = {}) {
    const checked = state.selectedIds.has(t.id);
    const cntBadge = t.messageCount > 1 ? `<span class="thread-cnt num">${t.messageCount}</span>` : '';
    const receiptChip = t.readReceipt
      ? `<span class="mini-chip receipt num" title="${esc(t.readReceipt.details)}">수신확인 ${t.readReceipt.read}/${t.readReceipt.total}</span>`
      : '';
    const draftChip = t.isDraft
      ? `<span class="mini-chip ${t.draftOrigin === 'ai' ? 'ai-origin' : 'draft'}">${t.draftOrigin === 'ai' ? '✦ AI 초안' : '✎ 임시저장'}${t.draftTabOpen ? ' · 탭 열림' : ''}</span>`
      : '';
    const labelChips = (t.labels || []).map(l => `<span class="mini-chip" title="${esc(l.name)}">${esc(l.name)}</span>`).join('');
    const badgesInner = `${draftChip}${receiptChip}${labelChips}`;
    const badgesHtml = badgesInner ? `<div class="cell-badges">${badgesInner}</div>` : '';

    const statusIconName = isExpandedHead
      ? 'chevUp'
      : (t.unread ? 'mailClosed' : (t.replied ? 'reply' : 'mailOpen'));
    const statusColor = (t.unread || isExpandedHead) ? 'var(--wb-primary)' : 'var(--wb-muted-fg)';
    const statusTitle = isExpandedHead ? '펼쳐짐 (클릭하여 접기)' : (t.unread ? '안읽음' : (t.replied ? '답장함' : '읽음'));
    const compactDate = state.rowDensity === 'compact';

    return `
      <span class="col-chk">
        <input type="checkbox" class="row-chk" data-chk="${esc(t.id)}" ${checked ? 'checked' : ''} aria-label="메일 선택">
      </span>
      <span class="col-star">
        <button type="button" class="star-btn${t.starred ? ' starred' : ''}" data-star-id="${esc(t.id)}" title="중요 별표">${t.starred ? '★' : '☆'}</button>
      </span>
      <span class="col-status" title="${statusTitle}" style="color:${statusColor}">
        ${iconHtml(statusIconName, 'ico ico-sm')}
      </span>
      <span class="col-att" title="${t.hasAttachments ? '첨부파일 있음' : ''}">
        ${t.hasAttachments ? iconHtml('paperclip', 'ico ico-sm') : ''}
      </span>
      <div class="cell-sender col-sender">
        ${t.unread ? '<span class="compact-unread-dot" aria-hidden="true"></span>' : ''}
        <span class="cell-sender-name" title="${esc(t.senderName)}">${esc(t.senderName)}</span>
        ${cntBadge}
      </div>
      <div class="cell-subject col-subject">
        ${badgesHtml}
        <div class="cell-subj-flow" title="${esc(t.subject)}">
          <span class="cell-subj-text">${esc(t.subject)}</span><span class="cell-snippet"> — ${esc(t.snippet)}</span>
        </div>
      </div>
      <div class="date-cell col-date">
        ${t.hasAttachments ? `<span class="compact-att-ico" title="첨부파일 있음">${iconHtml('paperclip', 'ico ico-sm')}</span>` : ''}
        <span>${formatListDate(t.latestTs, compactDate)}</span>
      </div>
      <div class="size-cell col-size">${formatSize(t.sizeKb)}</div>
    `;
  }

  // Render an expanded IN-TREE mail card directly inside .list-scroll (목록 전용 mode)
  // v3 Change 3: Quiet, non-disruptive sticky row header with ZERO action buttons;
  // all actions moved neatly into ONE cohesive quiet bar inside the expanded inner group.
  function renderInTreeExpandedCardHtml(summary, full) {
    const aiWarnHtml = !full.folderAiAllowed
      ? `<span class="mini-chip draft" title="AI 자동 읽기 제외 폴더">${iconHtml('lock', 'ico ico-sm')} AI 제외</span>`
      : '';

    const msgsHtml = full.messages.map((m) => {
      const isSelf = m.from.email === api.selfUser.email;
      const depth = Math.min(2, m.depth || 0);
      const hasBlocked = m.blockedImages && m.blockedImages.length > 0;
      const imgsRevealed = state.revealedImgMsgs.has(m.id);
      const qOpen = state.expandedQuotes.has(m.id);
      const attCount = (m.attachments || []).length;

      let blockedHtml = '';
      if (hasBlocked) {
        blockedHtml += `
          <div class="blocked-img-banner">
            ${iconHtml('image', 'ico ico-sm')}
            <span>${imgsRevealed
              ? `외부 이미지 ${m.blockedImages.length}개 표시 중`
              : `보안을 위해 외부 이미지 ${m.blockedImages.length}개가 차단되었습니다 (추적 픽셀 방지)`}</span>
            <button type="button" class="btn-tonal btn-sm" data-tree-toggle-img="${esc(m.id)}">${imgsRevealed ? '이미지 숨기기' : '이미지 보기'}</button>
          </div>
        `;
        if (imgsRevealed) {
          blockedHtml += `<div class="revealed-images-grid">` + m.blockedImages.map(img => `
            <figure class="revealed-img-card">
              <img src="${img.uri}" alt="${esc(img.label)}">
              <figcaption>${esc(img.label)}</figcaption>
            </figure>
          `).join('') + `</div>`;
        }
      }

      const quoteHtml = m.quoted
        ? `<button type="button" class="quote-toggle-btn" data-tree-toggle-quote="${esc(m.id)}"><span>${qOpen ? '인용문 접기' : '... 이전 메일 인용문 보기'}</span></button>
           <div class="quote-block" ${qOpen ? '' : 'hidden'}>${esc(m.quoted)}</div>`
        : '';

      const attachHtml = attCount > 0
        ? `<div class="attach-bar">` + m.attachments.map(a => {
            const ext = (a.name.split('.').pop() || 'file').slice(0, 4);
            return `<button type="button" class="attach-chip" data-download-att="${esc(a.name)}" data-att-size="${formatSize(a.sizeKb)}"><span class="att-ext">${esc(ext)}</span><span>${esc(a.name)}</span><span class="att-size num">${formatSize(a.sizeKb)}</span></button>`;
          }).join('') + `</div>`
        : '';

      return `
        <div class="msg-thread-item" data-depth="${depth}" style="--depth:${depth}">
          <div class="tree-inline-msg">
            <div class="tree-inline-msg-head">
              <span class="avatar-dot${isSelf ? ' self' : ''}" style="width:24px;height:24px;font-size:10px">${esc(m.from.initials)}</span>
              <strong style="font-size:12.5px">${esc(m.from.name)}</strong>
              <span class="msg-email-muted">&lt;${esc(m.from.email)}&gt;</span>
              <time style="margin-inline-start:auto;font-size:11px;color:var(--wb-muted-fg)">${formatFullDate(m.ts)}</time>
            </div>
            <div class="tree-inline-msg-body">
              ${blockedHtml}
              <div class="mail-html-sandbox">${m.html}</div>
              ${quoteHtml}
              ${attachHtml}
            </div>
          </div>
        </div>
      `;
    }).join('');

    return `
      <article class="tree-expanded-card" data-tree-card-id="${esc(full.id)}">
        <!-- QUIET STICKY HEADER: identical column layout & calm density as collapsed row, ZERO action buttons -->
        <div class="mail-row-table is-expanded-head${summary.unread ? ' unread' : ''}" data-tree-collapse="${esc(full.id)}" role="button" tabindex="0" aria-expanded="true" title="클릭하여 본문 접기">
          ${renderTabularRowCellsHtml(summary, { isExpandedHead: true })}
        </div>
        <div class="tree-indented-body">
          ${msgsHtml}
          <div class="tree-action-bar" role="group" aria-label="스레드 작업">
            <button type="button" class="tb-btn" data-tree-act="reply" data-tid="${esc(full.id)}">${iconHtml('reply', 'ico ico-sm')}<span>답장</span></button>
            <button type="button" class="tb-btn" data-tree-act="replyAll" data-tid="${esc(full.id)}">${iconHtml('replyAll', 'ico ico-sm')}<span>전체답장</span></button>
            <button type="button" class="tb-btn" data-tree-act="forward" data-tid="${esc(full.id)}">${iconHtml('forward', 'ico ico-sm')}<span>전달</span></button>
            <span class="tb-sep" aria-hidden="true"></span>
            <button type="button" class="handoff-btn" data-tree-act="handoff" data-tid="${esc(full.id)}" title="현재 세션에 스레드 컨텍스트 전달">세션 넘기기</button>
            <button type="button" class="ai-draft-cta" data-tree-act="ai-draft" data-tid="${esc(full.id)}" title="AI 답장 초안 탭 바로 열기">✦ AI 답장 초안</button>
            ${aiWarnHtml}
            <button type="button" class="link-btn tree-collapse-link" data-tree-collapse="${esc(full.id)}" title="본문 접기">접기 ▴</button>
          </div>
        </div>
      </article>
    `;
  }

  function renderMailList() {
    const tabular = isTabularMode();
    const treeMode = isListOnlyTreeMode();
    dom.listTableHead.hidden = !tabular;

    dom.listTableHead.querySelectorAll('.sort-btn').forEach((btn) => {
      const col = btn.dataset.sort;
      const active = col === state.sortBy;
      btn.classList.toggle('active', active);
      const arrow = btn.querySelector('span');
      if (arrow) arrow.textContent = active ? (state.sortDir === 'asc' ? '▴' : '▾') : '▾';
    });

    if (!state.threads.length) {
      dom.mailListScroll.innerHTML = `
        <div class="empty-state">
          ${iconHtml('inbox', 'ico ico-lg')}
          <strong>표시할 메일이 없습니다</strong>
          <span>검색 조건을 변경하거나 다른 메일함을 선택해 보세요.</span>
        </div>
      `;
      dom.listJumpPillBtn.hidden = true;
      return;
    }

    const rowsHtml = state.threads.map((t) => {
      const checked = state.selectedIds.has(t.id);
      const selected = t.id === state.activeThreadId;
      const cntBadge = t.messageCount > 1 ? `<span class="thread-cnt num">${t.messageCount}</span>` : '';
      const receiptChip = t.readReceipt
        ? `<span class="mini-chip receipt num" title="${esc(t.readReceipt.details)}">수신확인 ${t.readReceipt.read}/${t.readReceipt.total}</span>`
        : '';
      const draftChip = t.isDraft
        ? `<span class="mini-chip ${t.draftOrigin === 'ai' ? 'ai-origin' : 'draft'}">${t.draftOrigin === 'ai' ? '✦ AI 초안' : '✎ 임시저장'}${t.draftTabOpen ? ' · 탭 열림' : ''}</span>`
        : '';
      const labelChips = (t.labels || []).map(l => `<span class="mini-chip">${esc(l.name)}</span>`).join('');

      // In 목록 전용 mode (at ALL widths): render quiet in-tree expanded card with identical-column sticky header
      if (treeMode && state.expandedListTreeIds.has(t.id) && state.treeThreadCache.has(t.id)) {
        return `<div class="tree-row-group" data-tree-group="${esc(t.id)}">${renderInTreeExpandedCardHtml(t, state.treeThreadCache.get(t.id))}</div>`;
      }

      if (tabular) {
        return `
          <div class="tree-row-group" data-tree-group="${esc(t.id)}">
            <div class="mail-row-table${t.unread ? ' unread' : ''}${selected ? ' selected' : ''}" data-thread-id="${esc(t.id)}" role="button" tabindex="0" aria-expanded="false">
              ${renderTabularRowCellsHtml(t, { isExpandedHead: false })}
            </div>
          </div>
        `;
      }

      // 2-line scan card (used ONLY in Horizontal Split left list column at >=1280px)
      return `
        <div class="mail-row-card${t.unread ? ' unread' : ''}${selected ? ' selected' : ''}" data-thread-id="${esc(t.id)}" role="button" tabindex="0">
          <div class="row-check-col">
            <input type="checkbox" class="row-chk" data-chk="${esc(t.id)}" ${checked ? 'checked' : ''} aria-label="메일 선택">
            <button type="button" class="star-btn${t.starred ? ' starred' : ''}" data-star-id="${esc(t.id)}" title="중요 별표">${t.starred ? '★' : '☆'}</button>
          </div>
          <div class="row-main-col">
            <div class="row-top-line">
              ${t.unread ? '<span class="unread-dot" title="안읽음"></span>' : ''}
              ${t.replied ? `<span style="color:var(--wb-muted-fg);display:inline-flex" title="답장함">${iconHtml('reply', 'ico ico-sm')}</span>` : ''}
              <span class="row-sender">${esc(t.senderName)}</span>
              ${cntBadge}
              ${t.hasAttachments ? `<span style="color:var(--wb-muted-fg);display:inline-flex" title="첨부파일">${iconHtml('paperclip', 'ico ico-sm')}</span>` : ''}
              <time class="row-time">${formatListDate(t.latestTs)}</time>
            </div>
            <div class="row-subj-line"><span class="row-subject">${esc(t.subject)}</span></div>
            <div class="row-snippet">${esc(t.snippet)}</div>
            ${(draftChip || receiptChip || labelChips) ? `<div class="row-badges">${draftChip}${receiptChip}${labelChips}</div>` : ''}
          </div>
          <div class="row-hover-actions" aria-label="빠른 정리">
            <button type="button" class="ibtn" data-quick-read="${esc(t.id)}" title="${t.unread ? '읽음으로 표시' : '안읽음으로 표시'}">${iconHtml(t.unread ? 'mailOpen' : 'mailClosed', 'ico ico-sm')}</button>
            <button type="button" class="ibtn" data-star-id="${esc(t.id)}" title="별표 토글">${iconHtml('star', 'ico ico-sm')}</button>
            <button type="button" class="ibtn" data-quick-archive="${esc(t.id)}" title="프로젝트/설비검토로 보관">${iconHtml('archive', 'ico ico-sm')}</button>
            <button type="button" class="ibtn" data-quick-delete="${esc(t.id)}" title="휴지통으로 삭제">${iconHtml('trash', 'ico ico-sm')}</button>
          </div>
        </div>
      `;
    }).join('');

    dom.mailListScroll.innerHTML = rowsHtml + `<div class="list-footer" id="listFooter"></div>`;
    renderListFooter(false);
    bindInfiniteScrollSentinel();
    requestAnimationFrame(updateListJumpPill);
  }

  async function toggleInTreeExpand(threadId) {
    // Draft rows in 임시보관함 reopen directly into the Stationary Bottom Draft Tab Strip!
    const summary = state.threads.find(t => t.id === threadId);
    if (summary && summary.isDraft) {
      await openExistingDraftInTab(threadId);
      return;
    }

    if (state.expandedListTreeIds.has(threadId)) {
      collapseInTreeItem(threadId);
      return;
    }

    const full = await api.getThread(threadId);
    if (!full) return;
    if (full.unread) {
      await api.markRead([full.id], true);
      full.unread = false;
      if (summary) summary.unread = false;
      await refreshFolders();
    }
    state.activeThreadId = full.id;
    state.activeThread = full;
    state.treeThreadCache.set(full.id, full);
    state.expandedListTreeIds.add(full.id);
    syncCollapseAllTreePill();
    renderMailList();
    syncToolbarState();
  }

  function collapseInTreeItem(threadId) {
    const scroller = dom.mailListScroll;
    const cardBefore = scroller.querySelector(`[data-tree-card-id="${threadId}"]`);
    const wasScrolledInside = cardBefore ? (cardBefore.offsetTop < scroller.scrollTop) : false;

    state.expandedListTreeIds.delete(threadId);
    syncCollapseAllTreePill();
    renderMailList();

    if (wasScrolledInside) {
      const collapsedRow = scroller.querySelector(`[data-tree-group="${threadId}"]`);
      if (collapsedRow) {
        collapsedRow.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
      }
    }
    updateListJumpPill();
  }

  // Floating Jump Pill in 목록 전용 view when scrolling inside a tall expanded in-tree card
  function updateListJumpPill() {
    if (!isListOnlyTreeMode() || state.expandedListTreeIds.size === 0) {
      dom.listJumpPillBtn.hidden = true;
      state.activeListJumpCardId = null;
      return;
    }
    const scroller = dom.mailListScroll;
    const viewTop = scroller.scrollTop;
    const viewBottom = viewTop + scroller.clientHeight;
    const cards = scroller.querySelectorAll('.tree-expanded-card');
    let matchId = null;

    for (const card of cards) {
      const top = card.offsetTop;
      const bottom = top + card.offsetHeight;
      if (top <= viewTop + 140 && bottom > viewBottom + 60) {
        matchId = card.dataset.treeCardId;
        break;
      }
    }

    state.activeListJumpCardId = matchId;
    dom.listJumpPillBtn.hidden = !matchId;
  }

  function renderListFooter(isLoading) {
    const foot = $('listFooter');
    if (!foot) return;
    if (isLoading) {
      foot.innerHTML = `<div class="skeleton-row"></div><div class="skeleton-row" style="opacity:.6"></div><span>추가 메일을 불러오는 중...</span>`;
      return;
    }
    if (state.hasMore) {
      const remaining = state.totalThreads - state.threads.length;
      foot.innerHTML = `
        <div id="infiniteSentinel" style="height:1px;width:100%"></div>
        <button type="button" class="btn-tonal btn-sm" id="loadMoreFallbackBtn">더 불러오기 (남은 ${remaining}건)</button>
        <span class="num">${state.threads.length} / ${state.totalThreads}건 표시됨 · 스크롤 시 자동 로드</span>
      `;
      const btn = $('loadMoreFallbackBtn');
      if (btn) btn.addEventListener('click', loadMoreThreads);
    } else {
      foot.innerHTML = `<span class="num">모든 메일을 불러왔습니다 (${state.threads.length}건)</span>`;
    }
  }

  function bindInfiniteScrollSentinel() {
    if (infiniteObserver) {
      infiniteObserver.disconnect();
      infiniteObserver = null;
    }
    const sentinel = $('infiniteSentinel');
    if (!sentinel || !state.hasMore || typeof IntersectionObserver === 'undefined') return;
    infiniteObserver = new IntersectionObserver(
      (entries) => { if (entries.some(e => e.isIntersecting)) void loadMoreThreads(); },
      { root: dom.mailListScroll, rootMargin: '120px' }
    );
    infiniteObserver.observe(sentinel);
  }

  function renderActiveFilterBar() {
    const tags = [];
    if (state.filterUnread || state.advanced.unreadOnly) tags.push('안읽은 메일만');
    if (state.quickQuery.trim()) tags.push(`검색: "${state.quickQuery.trim()}"`);
    if (state.advanced.sender.trim()) tags.push(`보낸사람: ${state.advanced.sender.trim()}`);
    if (state.advanced.subject.trim()) tags.push(`제목: ${state.advanced.subject.trim()}`);
    if (state.advanced.hasAttachment) tags.push('첨부파일 포함');

    const hasAdv = Boolean(state.advanced.sender || state.advanced.subject || state.advanced.hasAttachment || state.advanced.unreadOnly);
    dom.advSearchBtn.classList.toggle('has-filter', hasAdv);

    if (!tags.length) {
      dom.activeFilterBar.hidden = true;
      dom.activeFilterBar.innerHTML = '';
      return;
    }
    dom.activeFilterBar.hidden = false;
    dom.activeFilterBar.innerHTML =
      tags.map(t => `<span class="filter-tag">${esc(t)}</span>`).join('') +
      `<button type="button" class="link-btn" id="clearAllFiltersBtn" style="margin-inline-start:auto">필터 초기화</button>`;
    const clr = $('clearAllFiltersBtn');
    if (clr) {
      clr.addEventListener('click', async () => {
        state.filterUnread = false;
        state.quickQuery = '';
        state.advanced = { sender: '', subject: '', hasAttachment: false, unreadOnly: false };
        dom.quickSearchInput.value = '';
        dom.quickSearchClear.hidden = true;
        await refreshFolders();
        await loadThreads({ reset: true });
      });
    }
  }

  function getActionTargetIds() {
    if (state.selectedIds.size > 0) return Array.from(state.selectedIds);
    return state.activeThreadId ? [state.activeThreadId] : [];
  }

  function syncToolbarState() {
    const count = state.selectedIds.size;
    const targets = getActionTargetIds();
    const hasTarget = targets.length > 0;
    dom.tbDeleteBtn.disabled = !hasTarget;
    dom.tbReadToggleBtn.disabled = !hasTarget;
    dom.tbSpamBtn.disabled = !hasTarget;
    dom.tbMoveBtn.disabled = !hasTarget;
    dom.tbStarBtn.disabled = !hasTarget;
    dom.tbReplyBtn.disabled = !state.activeThreadId && count !== 1;
    dom.tbReplyAllBtn.disabled = !state.activeThreadId && count !== 1;
    dom.tbForwardBtn.disabled = !state.activeThreadId && count !== 1;

    const anyUnread = targets.some(id => {
      const t = state.threads.find(x => x.id === id);
      return t && t.unread;
    });
    dom.tbReadToggleBtn.textContent = anyUnread ? '읽음' : '안읽음';

    if (count === 0) {
      dom.selectAllCheckbox.checked = false;
      dom.selectAllCheckbox.indeterminate = false;
    } else if (count >= state.threads.length && state.threads.length > 0) {
      dom.selectAllCheckbox.checked = true;
      dom.selectAllCheckbox.indeterminate = false;
    } else {
      dom.selectAllCheckbox.checked = false;
      dom.selectAllCheckbox.indeterminate = true;
    }
  }

  // ---- Thread Reader (Vertical Split at all widths; Horizontal Split >=1280px) ----
  async function openThread(threadId, { autoMarkRead = true, reopenDraftTab = true } = {}) {
    const full = await api.getThread(threadId);
    if (!full) return;

    // Clicking a draft in 임시보관함 reopens it as an active tab in the Stationary Bottom Draft Tab Strip!
    if (full.isDraft && reopenDraftTab) {
      await openExistingDraftInTab(full.id);
      return;
    }

    state.activeThreadId = full.id;
    state.activeThread = full;

    if (!state.expandedMsgs.has(full.id)) {
      const set = new Set();
      const n = full.messages.length;
      if (n <= 2) full.messages.forEach(m => set.add(m.id));
      else {
        set.add(full.messages[n - 2].id);
        set.add(full.messages[n - 1].id);
      }
      state.expandedMsgs.set(full.id, set);
    }

    if (autoMarkRead && full.unread) {
      await api.markRead([full.id], true);
      full.unread = false;
      const row = state.threads.find(x => x.id === full.id);
      if (row) row.unread = false;
      await refreshFolders();
    }

    renderMailList();
    renderReader();
    syncToolbarState();
    dom.readerScroll.scrollTop = 0;
    requestAnimationFrame(updateJumpPill);
  }

  function getNeighborThreadIds() {
    const idx = state.threads.findIndex(t => t.id === state.activeThreadId);
    if (idx < 0) return { prev: null, next: null };
    return {
      prev: idx > 0 ? state.threads[idx - 1].id : null,
      next: idx < state.threads.length - 1 ? state.threads[idx + 1].id : null
    };
  }

  async function triggerHandoffForThread(threadId) {
    const full = (state.activeThread && state.activeThread.id === threadId)
      ? state.activeThread
      : await api.getThread(threadId);
    if (!full) return;
    const excluded = !full.folderAiAllowed;
    showToast(
      excluded
        ? 'AI 제외 폴더 메일을 1회 수동으로 현재 세션에 전달했습니다.'
        : `현재 세션에 스레드를 넘겼습니다 · "${full.subject.slice(0, 22)}..."`,
      excluded ? 'warn' : 'ok',
      {
        label: '✦ AI 답장 초안 열기',
        onClick: () => void openProactiveAiDraftForThread(full.id)
      }
    );
  }

  async function openProactiveAiDraftForThread(threadId) {
    const draft = await api.createAiDraftForThread(threadId, { background: false });
    await refreshFolders();
    await refreshDraftTabs();
    activateDraftTab(draft.id, { expand: true, focusBody: true });
    if (draft.aiExcludedManual) {
      showToast('AI 제외 폴더 1회 수동 전달 · ✦ AI 답장 초안 탭이 열렸습니다.', 'warn');
    } else {
      showToast('✦ AI 답장 초안이 새 탭에 작성되었습니다 (1클릭 되돌리기 가능).', 'ok');
    }
  }

  function renderReaderTopBar() {
    const t = state.activeThread;
    if (!t) {
      dom.readerTopBar.innerHTML = '';
      return;
    }

    const expSet = state.expandedMsgs.get(t.id) || new Set();
    const allExpanded = t.messages.length > 0 && expSet.size >= t.messages.length;
    const { prev, next } = getNeighborThreadIds();
    const isMax = state.preset === 'full';
    const labelsHtml = (t.labels || []).map(l => `<span class="reader-chip">${esc(l.name)}</span>`).join('');
    const aiWarnHtml = !t.folderAiAllowed
      ? `<span class="reader-chip ai-warn" title="이 폴더는 AI 자동 읽기 제외 상태입니다">${iconHtml('lock', 'ico ico-sm')} AI 제외 폴더</span>`
      : '';
    const receiptHtml = t.readReceipt
      ? `<span class="reader-chip num" title="${esc(t.readReceipt.details)}">수신확인 ${t.readReceipt.read}/${t.readReceipt.total}</span>`
      : '';

    dom.readerTopBar.innerHTML = `
      <div class="reader-top-row">
        <h2 class="reader-subject">${esc(t.subject)}</h2>
        <button type="button" class="ibtn" id="readerPrevBtn" ${prev ? '' : 'disabled'} title="이전 메일 (↑)">${iconHtml('arrowUp', 'ico ico-sm')}</button>
        <button type="button" class="ibtn" id="readerNextBtn" ${next ? '' : 'disabled'} title="다음 메일 (↓)">${iconHtml('arrowDown', 'ico ico-sm')}</button>
        <button type="button" class="ibtn" id="readerMaxBtn" title="${isMax ? '이전 카드 크기로 복원' : '1280px+ 전체폭으로 확대'}">${iconHtml(isMax ? 'restore' : 'maximize', 'ico ico-sm')}</button>
      </div>
      <div class="reader-meta-row">
        <span class="reader-chip">${esc(t.folderName)}</span>
        <span class="reader-chip num">${t.messages.length}개의 메일</span>
        ${labelsHtml}${receiptHtml}${aiWarnHtml}
        <div class="reader-actions-cluster">
          ${t.messages.length > 1 ? `<button type="button" class="btn-tonal btn-sm" id="toggleAllCardsBtn">${allExpanded ? '모두 접기' : '모두 펼치기'}</button>` : ''}
          <button type="button" class="handoff-btn" id="handoffSessionBtn" title="현재 세션에 스레드 컨텍스트 전달">
            <span>현재 세션에 넘기기</span>
          </button>
          <button type="button" class="ai-draft-cta" id="directAiDraftBtn" title="AI 답장 초안을 새 ✦ 탭에 바로 작성">
            <span>✦ AI 답장 초안</span>
          </button>
        </div>
      </div>
    `;

    const prevBtn = $('readerPrevBtn');
    if (prevBtn && prev) prevBtn.addEventListener('click', () => openThread(prev));
    const nextBtn = $('readerNextBtn');
    if (nextBtn && next) nextBtn.addEventListener('click', () => openThread(next));
    const maxBtn = $('readerMaxBtn');
    if (maxBtn) maxBtn.addEventListener('click', toggleMaximize);

    const toggleAllBtn = $('toggleAllCardsBtn');
    if (toggleAllBtn) {
      toggleAllBtn.addEventListener('click', () => {
        const set = state.expandedMsgs.get(t.id) || new Set();
        if (set.size >= t.messages.length) {
          set.clear();
          set.add(t.messages[t.messages.length - 1].id);
        } else {
          t.messages.forEach(m => set.add(m.id));
        }
        state.expandedMsgs.set(t.id, set);
        renderReader();
      });
    }

    const handoffBtn = $('handoffSessionBtn');
    if (handoffBtn) handoffBtn.addEventListener('click', () => void triggerHandoffForThread(t.id));
    const directAiBtn = $('directAiDraftBtn');
    if (directAiBtn) directAiBtn.addEventListener('click', () => void openProactiveAiDraftForThread(t.id));
  }

  function renderReader() {
    renderReaderTopBar();
    const t = state.activeThread;
    if (!t) {
      dom.readerScroll.innerHTML = `<div class="empty-state">${iconHtml('mailOpen', 'ico ico-lg')}<strong>메일을 선택해 내용을 확인하세요</strong></div>`;
      dom.jumpPillBtn.hidden = true;
      return;
    }

    const expSet = state.expandedMsgs.get(t.id) || new Set();
    let html = '';

    if (t.isDraft) {
      html += `
        <div class="blocked-img-banner" style="background:color-mix(in srgb, var(--wb-primary) 13%, var(--wb-well));box-shadow:inset 2.5px 0 0 var(--wb-primary);color:var(--wb-on-now)">
          <span>임시보관함에 저장된 초안입니다. 하단 멀티 초안 탭에서 이어서 작성할 수 있습니다.</span>
          <button type="button" class="btn-primary btn-sm" id="continueDraftBtn">초안 탭에서 열기</button>
        </div>
      `;
    }

    html += t.messages.map((m) => {
      const expanded = expSet.has(m.id);
      const isSelf = m.from.email === api.selfUser.email;
      const depth = Math.min(2, m.depth || 0);
      const attCount = (m.attachments || []).length;

      if (!expanded) {
        return `
          <div class="msg-thread-item" data-depth="${depth}" style="--depth:${depth}">
            <article class="msg-card collapsed" data-msg-id="${esc(m.id)}">
              <button type="button" class="msg-collapsed-bar" data-toggle-msg="${esc(m.id)}">
                <span class="avatar-dot${isSelf ? ' self' : ''}">${esc(m.from.initials)}</span>
                <span class="msg-col-sender">${esc(m.from.name)}</span>
                <span class="msg-col-snippet">${esc(m.snippet)}</span>
                ${attCount ? `<span class="mini-chip">${iconHtml('paperclip', 'ico ico-sm')} ${attCount}</span>` : ''}
                <time class="msg-col-time">${formatListDate(m.ts)}</time>
                ${iconHtml('chevDown', 'ico ico-sm')}
              </button>
            </article>
          </div>
        `;
      }

      const rcptExpanded = state.expandedRcptMsgs.has(m.id);
      const firstTo = (m.to && m.to[0]) ? m.to[0].replace(/<[^>]+>/g, '').trim() : '수신자';
      const extraCnt = Math.max(0, (m.to ? m.to.length : 0) + (m.cc ? m.cc.length : 0) - 1);
      const rcptSummary = extraCnt > 0 ? `받는사람: ${firstTo} 외 ${extraCnt}명` : `받는사람: ${firstTo}`;

      const hasBlocked = m.blockedImages && m.blockedImages.length > 0;
      const imgsRevealed = state.revealedImgMsgs.has(m.id);

      let blockedHtml = '';
      if (hasBlocked) {
        blockedHtml += `
          <div class="blocked-img-banner">
            ${iconHtml('image', 'ico ico-sm')}
            <span>${imgsRevealed
              ? `외부 이미지 ${m.blockedImages.length}개가 표시 중입니다 (인라인 샌드박스 모드)`
              : `보안을 위해 외부 이미지 ${m.blockedImages.length}개가 차단되었습니다 (추적 픽셀 방지)`}</span>
            <button type="button" class="btn-tonal btn-sm" data-toggle-img="${esc(m.id)}">${imgsRevealed ? '이미지 숨기기' : '이미지 보기'}</button>
          </div>
        `;
        if (imgsRevealed) {
          blockedHtml += `<div class="revealed-images-grid">` + m.blockedImages.map(img => `
            <figure class="revealed-img-card">
              <img src="${img.uri}" alt="${esc(img.label)}">
              <figcaption>${esc(img.label)}</figcaption>
            </figure>
          `).join('') + `</div>`;
        }
      }

      let quoteHtml = '';
      if (m.quoted) {
        const qOpen = state.expandedQuotes.has(m.id);
        quoteHtml = `
          <button type="button" class="quote-toggle-btn" data-toggle-quote="${esc(m.id)}">
            <span>${qOpen ? '인용문 접기' : '... 이전 메일 인용문 보기'}</span>
          </button>
          <div class="quote-block" ${qOpen ? '' : 'hidden'}>${esc(m.quoted)}</div>
        `;
      }

      const attachHtml = attCount > 0
        ? `<div class="attach-bar">` + m.attachments.map(a => {
            const ext = (a.name.split('.').pop() || 'file').slice(0, 4);
            return `<button type="button" class="attach-chip" data-download-att="${esc(a.name)}" data-att-size="${formatSize(a.sizeKb)}"><span class="att-ext">${esc(ext)}</span><span>${esc(a.name)}</span><span class="att-size num">${formatSize(a.sizeKb)}</span></button>`;
          }).join('') + `</div>`
        : '';

      return `
        <div class="msg-thread-item" data-depth="${depth}" style="--depth:${depth}">
          <article class="msg-card expanded" data-msg-id="${esc(m.id)}">
            <header class="msg-card-head">
              <div class="msg-head-main">
                <span class="avatar-dot${isSelf ? ' self' : ''}">${esc(m.from.initials)}</span>
                <div class="msg-sender-block">
                  <div class="msg-sender-line">
                    <span class="msg-sender-name">${esc(m.from.name)}</span>
                    <span class="msg-sender-email">&lt;${esc(m.from.email)}&gt;</span>
                  </div>
                  <button type="button" class="msg-rcpt-summary" data-toggle-rcpt="${esc(m.id)}">
                    <span>${esc(rcptSummary)}</span>
                    ${iconHtml(rcptExpanded ? 'chevUp' : 'chevDown', 'ico ico-sm')}
                  </button>
                </div>
                <div class="msg-head-right">
                  <time class="msg-head-time">${formatFullDate(m.ts)}</time>
                  <button type="button" class="ibtn" data-msg-action="reply" data-msg-id="${esc(m.id)}" title="답장">${iconHtml('reply', 'ico ico-sm')}</button>
                  <button type="button" class="ibtn" data-msg-action="replyAll" data-msg-id="${esc(m.id)}" title="전체답장">${iconHtml('replyAll', 'ico ico-sm')}</button>
                  <button type="button" class="ibtn" data-msg-action="forward" data-msg-id="${esc(m.id)}" title="전달">${iconHtml('forward', 'ico ico-sm')}</button>
                  <button type="button" class="ibtn" data-toggle-msg="${esc(m.id)}" title="카드 접기">${iconHtml('chevUp', 'ico ico-sm')}</button>
                </div>
              </div>
              <dl class="msg-rcpt-details" ${rcptExpanded ? '' : 'hidden'}>
                <dt>보낸사람</dt><dd>${esc(m.from.name)} &lt;${esc(m.from.email)}&gt; (${esc(m.from.dept || '')})</dd>
                <dt>받는사람</dt><dd>${esc((m.to || []).join(', '))}</dd>
                ${m.cc && m.cc.length ? `<dt>참조</dt><dd>${esc(m.cc.join(', '))}</dd>` : ''}
                <dt>보낸시각</dt><dd class="num">${formatFullDate(m.ts)}</dd>
              </dl>
            </header>
            <div class="msg-card-body">
              ${blockedHtml}
              <div class="mail-html-sandbox">${m.html}</div>
              ${quoteHtml}
              ${attachHtml}
            </div>
          </article>
        </div>
      `;
    }).join('');

    if (!t.isDraft) {
      const lastMsg = t.messages[t.messages.length - 1];
      html += `
        <div class="quick-reply-card" id="quickReplyCard">
          <textarea id="quickReplyInput" placeholder="${esc(lastMsg.from.name)}님에게 빠른 답장 작성... (Ctrl+Enter 발송)"></textarea>
          <div class="quick-reply-foot">
            <small>수신: ${esc(lastMsg.from.email)}</small>
            <button type="button" class="btn-tonal btn-sm" id="quickReplyExpandBtn">초안 탭에서 열기</button>
            <button type="button" class="btn-primary btn-sm" id="quickReplySendBtn">답장 발송</button>
          </div>
        </div>
      `;
    }

    dom.readerScroll.innerHTML = html;

    const contDraft = $('continueDraftBtn');
    if (contDraft) contDraft.addEventListener('click', () => void openExistingDraftInTab(t.id));

    const qrSend = $('quickReplySendBtn');
    const qrInput = $('quickReplyInput');
    const qrExpand = $('quickReplyExpandBtn');
    if (qrSend && qrInput) {
      const doQuickSend = async () => {
        const body = qrInput.value.trim();
        if (!body) {
          showToast('답장 내용을 입력해 주세요.', 'warn');
          qrInput.focus();
          return;
        }
        const lastMsg = t.messages[t.messages.length - 1];
        const toAddr = lastMsg.from.email === api.selfUser.email
          ? (lastMsg.to[0] ? lastMsg.to[0].replace(/.*<([^>]+)>.*/, '$1') : 'dh.kim@hanbit-tech.co.kr')
          : lastMsg.from.email;
        const res = await api.sendQuickReply({
          replyThreadId: t.id,
          to: toAddr,
          subject: t.subject.startsWith('Re:') ? t.subject : `Re: ${t.subject}`,
          body
        });
        await afterMessageSent(res);
      };
      qrSend.addEventListener('click', doQuickSend);
      qrInput.addEventListener('keydown', (ev) => {
        if ((ev.ctrlKey || ev.metaKey) && ev.key === 'Enter') {
          ev.preventDefault();
          void doQuickSend();
        }
      });
    }
    if (qrExpand && qrInput) {
      qrExpand.addEventListener('click', () => {
        void createAndOpenComposeTab('reply', { thread: t, message: t.messages[t.messages.length - 1], initialBody: qrInput.value });
      });
    }

    requestAnimationFrame(updateJumpPill);
  }

  function updateJumpPill() {
    const el = dom.readerScroll;
    if (!state.activeThread || !el || state.layout === 'list-only') {
      dom.jumpPillBtn.hidden = true;
      return;
    }
    if (el.scrollHeight - el.clientHeight < 90) {
      dom.jumpPillBtn.hidden = true;
      return;
    }
    dom.jumpPillBtn.hidden = false;
    const nearBottom = el.scrollTop + el.clientHeight >= el.scrollHeight - 72;
    dom.jumpPillBtn.dataset.dir = nearBottom ? 'top' : 'bottom';
    dom.jumpPillBtn.innerHTML = nearBottom ? `<span>↑ 맨 위로</span>` : `<span>↓ 최신 답장 / 맨 아래로</span>`;
  }

  // ---- STATIONARY BOTTOM DRAFT TAB STRIP + COMPOSER PANEL DIRECTLY ABOVE IT (v3 Change 1) ----
  async function refreshDraftTabs() {
    state.draftTabs = await api.listOpenDraftTabs();
    if (state.activeDraftId && !state.draftTabs.some(d => d.id === state.activeDraftId)) {
      state.activeDraftId = state.draftTabs.length ? state.draftTabs[state.draftTabs.length - 1].id : null;
    }
    if (!state.draftTabs.length) {
      state.composerExpanded = false;
      state.activeDraftId = null;
    }
    renderDraftDock();
  }

  function getActiveDraft() {
    return state.draftTabs.find(d => d.id === state.activeDraftId) || null;
  }

  function activateDraftTab(draftId, { expand = true, focusBody = false } = {}) {
    const d = state.draftTabs.find(x => x.id === draftId);
    if (!d) return;
    state.activeDraftId = d.id;
    state.composerExpanded = expand;
    if (d.hasNoticeDot && !d.pendingAiDiff) {
      d.hasNoticeDot = false;
      void api.updateDraft(d.id, { hasNoticeDot: false });
    }
    renderDraftDock();
    if (expand) {
      requestAnimationFrame(() => {
        const tabEl = dom.draftTabsScroll.querySelector(`[data-draft-tab="${d.id}"]`);
        if (tabEl) tabEl.scrollIntoView({ inline: 'nearest', block: 'nearest' });
        if (focusBody) dom.compBody.focus();
      });
    }
  }

  function setComposerExpanded(expanded) {
    if (!state.draftTabs.length) {
      state.composerExpanded = false;
    } else {
      state.composerExpanded = expanded;
      if (expanded && !state.activeDraftId) {
        state.activeDraftId = state.draftTabs[0].id;
      }
    }
    renderDraftDock();
  }

  async function openExistingDraftInTab(draftId) {
    const draft = await api.openDraftTab(draftId);
    await refreshDraftTabs();
    activateDraftTab(draft.id, { expand: true, focusBody: true });
  }

  async function createAndOpenComposeTab(mode, ctx = {}) {
    let to = '';
    let cc = '';
    let subject = '';
    let body = '';
    let attachments = [];
    let replyThreadId = null;
    let isSelfMail = false;

    if (mode === 'self') {
      to = api.selfUser.email;
      subject = '[내게쓰기] ';
      isSelfMail = true;
      attachments = [{ name: '현장메모_빠른첨부.txt', sizeKb: 4 }];
    } else if (mode === 'new' && ctx.to) {
      to = ctx.to;
    } else if (mode === 'reply' && ctx.thread) {
      const m = ctx.message || ctx.thread.messages[ctx.thread.messages.length - 1];
      to = m.from.email === api.selfUser.email
        ? (m.to[0] ? m.to[0].replace(/.*<([^>]+)>.*/, '$1') : '')
        : m.from.email;
      subject = ctx.thread.subject.startsWith('Re:') ? ctx.thread.subject : `Re: ${ctx.thread.subject}`;
      body = ctx.initialBody || `\n\n--- 원본 메일 (${m.from.name}, ${formatFullDate(m.ts)}) ---\n${m.snippet}`;
      replyThreadId = ctx.thread.id;
    } else if (mode === 'replyAll' && ctx.thread) {
      const m = ctx.message || ctx.thread.messages[ctx.thread.messages.length - 1];
      const extract = (s) => { const match = String(s).match(/<([^>]+)>/); return match ? match[1] : String(s).trim(); };
      const toSet = new Set([m.from.email, ...(m.to || []).map(extract)].filter(e => e && e !== api.selfUser.email));
      const ccSet = new Set((m.cc || []).map(extract).filter(e => e && e !== api.selfUser.email && !toSet.has(e)));
      to = Array.from(toSet).join(', ');
      cc = Array.from(ccSet).join(', ');
      subject = ctx.thread.subject.startsWith('Re:') ? ctx.thread.subject : `Re: ${ctx.thread.subject}`;
      body = `\n\n--- 원본 메일 (${m.from.name}, ${formatFullDate(m.ts)}) ---\n${m.snippet}`;
      replyThreadId = ctx.thread.id;
    } else if (mode === 'forward' && ctx.thread) {
      const m = ctx.message || ctx.thread.messages[ctx.thread.messages.length - 1];
      subject = ctx.thread.subject.startsWith('Fwd:') ? ctx.thread.subject : `Fwd: ${ctx.thread.subject}`;
      body = `\n\n---------- 전달된 메일 ----------\n보낸사람: ${m.from.name} <${m.from.email}>\n시각: ${formatFullDate(m.ts)}\n제목: ${ctx.thread.subject}\n\n${m.snippet}`;
      if (m.attachments && m.attachments.length) {
        attachments = m.attachments.map(a => ({ name: a.name, sizeKb: a.sizeKb }));
      }
    }

    // Human-started drafts ALWAYS start private (aiLinked: false -> 🔒 비공개 작성)!
    const draft = await api.createDraftTab({
      origin: 'human',
      aiLinked: false,
      to,
      cc,
      subject,
      body,
      attachments,
      replyThreadId,
      isSelfMail
    });
    await refreshFolders();
    await refreshDraftTabs();
    activateDraftTab(draft.id, { expand: true });
    requestAnimationFrame(() => {
      if (!to) dom.compTo.focus();
      else if (!subject || subject === '[내게쓰기] ') dom.compSubject.focus();
      else dom.compBody.focus();
    });
  }

  function renderDraftDock() {
    const hasTabs = state.draftTabs.length > 0;
    const isExpanded = hasTabs && state.composerExpanded;

    // Stationary Bottom Draft Tab Strip stays pinned at the exact same Y-position at the bottom of .ws-shell!
    dom.draftDock.hidden = !hasTabs;
    dom.draftDockScrim.hidden = !isExpanded;
    dom.draftComposerBody.hidden = !isExpanded;

    if (!hasTabs) return;

    dom.draftExpandToggleBtn.innerHTML = iconHtml(isExpanded ? 'chevDown' : 'chevUp', 'ico ico-sm');
    dom.draftExpandToggleBtn.title = isExpanded ? '작성기 최소화 (하단 탭 바 유지)' : '선택한 초안 탭 펼치기';

    // Render stationary tab strip items: ✎ for human-started, subtle ✦ ONLY for AI-initiated!
    dom.draftTabsScroll.innerHTML = state.draftTabs.map((d) => {
      const isActive = isExpanded && d.id === state.activeDraftId;
      const isAi = d.origin === 'ai';
      const label = (d.subject && d.subject.trim()) || (d.to && d.to.trim()) || '(새 초안)';
      const showDot = d.hasNoticeDot || Boolean(d.pendingAiDiff);
      return `
        <div class="draft-tab${isActive ? ' active' : ''}" data-draft-tab="${esc(d.id)}" role="tab" aria-selected="${isActive}" tabindex="0" title="${esc(label)} (${isAi ? 'AI 생성 초안' : '직접 작성 초안'})${isActive ? ' · 다시 클릭하여 최소화' : ''}">
          <span class="draft-tab-origin${isAi ? ' ai' : ''}" aria-hidden="true">${isAi ? '✦' : '✎'}</span>
          <span class="draft-tab-label">${esc(label)}</span>
          ${showDot ? `<span class="draft-tab-dot" title="${d.pendingAiDiff ? '확인 대기 중인 AI 수정 제안' : '새 AI 초안'}"></span>` : ''}
          <button type="button" class="draft-tab-close" data-draft-close="${esc(d.id)}" title="탭 닫기 (임시보관함에 보관됨)" aria-label="탭 닫기">×</button>
        </div>
      `;
    }).join('');

    requestAnimationFrame(updateDraftTabOverflow);

    if (!isExpanded) return;

    const active = getActiveDraft();
    if (!active) return;

    // Composer Own Header (title/recipient summary + privacy boundary toggle + undo + minimize)
    const isAi = active.origin === 'ai';
    dom.compOriginIcon.textContent = isAi ? '✦' : '✎';
    dom.compOriginIcon.className = `comp-origin-ico${isAi ? ' ai' : ''}`;
    dom.compSummaryText.textContent = formatDraftSummary(active);
    dom.compSummaryText.title = formatDraftSummary(active);

    // Privacy toggle pill ((5468)=a)
    dom.compPrivacyToggleBtn.className = `privacy-toggle-pill ${active.aiLinked ? 'linked' : 'private'}`;
    dom.compPrivacyToggleBtn.innerHTML = active.aiLinked
      ? `<span>🔗 현재 세션과 공동 작성 중</span>`
      : `<span>🔒 비공개 작성</span>`;
    dom.compPrivacyToggleBtn.title = active.aiLinked
      ? '현재 세션 에이전트와 공동 작성 중입니다. 클릭하여 비공개로 전환할 수 있습니다.'
      : '에이전트가 읽지 않는 비공개 작성 상태입니다. 클릭하여 현재 세션과 공동 작성을 켤 수 있습니다.';

    dom.compManualHandoffBadge.hidden = !active.aiExcludedManual;

    // Undo button
    const hasUndo = active.undoStack && active.undoStack.length > 0;
    dom.compUndoBtn.hidden = !hasUndo;
    if (hasUndo) {
      const topUndo = active.undoStack[active.undoStack.length - 1];
      dom.compUndoBtn.title = `되돌리기: ${topUndo.label || '직전 내용'}`;
    }

    // Sync input values cleanly without clobbering active focus typing
    state.syncingComposerInputs = true;
    if (document.activeElement !== dom.compTo) dom.compTo.value = active.to || '';
    if (document.activeElement !== dom.compCc) dom.compCc.value = active.cc || '';
    if (document.activeElement !== dom.compBcc) dom.compBcc.value = active.bcc || '';
    if (document.activeElement !== dom.compSubject) dom.compSubject.value = active.subject || '';
    if (document.activeElement !== dom.compBody) dom.compBody.value = active.body || '';
    dom.compBccRow.hidden = !active.bcc && dom.compBccRow.dataset.manualOpen !== '1';
    state.syncingComposerInputs = false;

    // Quiet AI-generated banner with 1-click Undo
    dom.aiFilledBanner.hidden = !active.aiGeneratedBanner;
    dom.aiFilledUndoBtn.hidden = !hasUndo;

    // In-Place AI Co-Authoring Bar ((5467)=a & (5468)=a)
    renderAiCoauthorBar(active);

    // Inline AI Change / Diff Preview Card ((5467)=a)
    renderAiDiffCard(active);

    // Attachments
    const atts = active.attachments || [];
    dom.compAttachRow.innerHTML = atts.map((a, i) => `
      <span class="comp-att-pill">
        ${iconHtml('paperclip', 'ico ico-sm')}
        <span>${esc(a.name)}</span>
        <span class="num" style="color:var(--wb-muted-fg)">${formatSize(a.sizeKb)}</span>
        <button type="button" data-rm-att="${i}" title="첨부 제거">×</button>
      </span>
    `).join('');
  }

  function renderAiCoauthorBar(draft) {
    if (!draft.aiLinked) {
      dom.aiCoauthorBar.innerHTML = `
        <div class="ai-coauthor-locked">
          <span>🔒 비공개 작성 중 — 현재 초안은 에이전트에게 노출되지 않습니다.</span>
          <button type="button" class="btn-tonal btn-sm" id="enableCoauthorBtn">현재 세션과 공동 작성 켜기</button>
        </div>
      `;
      const btn = $('enableCoauthorBtn');
      if (btn) {
        btn.addEventListener('click', async () => {
          await api.setDraftAiLinked(draft.id, true);
          await refreshDraftTabs();
          showToast('현재 세션과 공동 작성이 켜졌습니다.', 'ok');
        });
      }
      return;
    }

    dom.aiCoauthorBar.innerHTML = `
      <div class="ai-prompt-chips">
        <span style="font-size:11px;font-weight:700;color:var(--wb-on-now);margin-right:2px">✦ AI에게 다듬기:</span>
        <button type="button" class="ai-prompt-chip" data-ai-chip="더 정중하고 간결하게 다듬기">더 정중하고 간결하게 다듬기</button>
        <button type="button" class="ai-prompt-chip" data-ai-chip="참조(Cc)에 팀장 추가 + 일정 요약 반영">참조(Cc)에 팀장 추가 + 일정 요약 반영</button>
        <button type="button" class="ai-prompt-chip" data-ai-chip="핵심 액션아이템 불릿으로 정리">핵심 액션아이템 불릿으로 정리</button>
      </div>
      <form class="ai-prompt-row" id="aiCoauthorForm">
        <input type="text" id="aiCustomPromptInput" placeholder="AI에게 수정 지시 입력 (예: 납기 일정 강조하고 톤 부드럽게)..." autocomplete="off">
        <button type="submit" class="btn-tonal btn-sm">요청</button>
      </form>
    `;

    dom.aiCoauthorBar.querySelectorAll('[data-ai-chip]').forEach((chip) => {
      chip.addEventListener('click', () => void runAiCoauthorRequest(draft.id, chip.dataset.aiChip));
    });
    const form = $('aiCoauthorForm');
    if (form) {
      form.addEventListener('submit', (ev) => {
        ev.preventDefault();
        const inp = $('aiCustomPromptInput');
        const instr = inp ? inp.value.trim() : '';
        void runAiCoauthorRequest(draft.id, instr || '더 정중하고 간결하게 다듬기');
      });
    }
  }

  async function runAiCoauthorRequest(draftId, instruction) {
    try {
      const res = await api.requestAiRewrite(draftId, instruction);
      await refreshDraftTabs();
      if (res.mode === 'filled') {
        showToast('✦ 빈 초안에 AI가 내용을 작성했습니다 (1클릭 되돌리기 가능).', 'ok');
      } else {
        showToast('✦ AI 수정 제안이 도착했습니다. 변경 내용을 검토 후 반영하세요.', 'ok');
      }
    } catch (err) {
      showToast(err.message, 'warn');
    }
  }

  function renderAiDiffCard(draft) {
    const diff = draft.pendingAiDiff;
    if (!diff) {
      dom.aiDiffCard.hidden = true;
      dom.aiDiffCard.innerHTML = '';
      return;
    }

    let rcptWarnHtml = '';
    if (diff.hasRecipientChanges || diff.subjectChanged) {
      const parts = [];
      if (diff.recipientChanges.addedTo.length || diff.recipientChanges.removedTo.length) {
        parts.push(`<div class="rcpt-diff-line"><strong>받는사람:</strong>` +
          diff.recipientChanges.addedTo.map(a => `<span class="rcpt-chip-add">+ ${esc(a)}</span>`).join('') +
          diff.recipientChanges.removedTo.map(a => `<span class="rcpt-chip-del">- ${esc(a)}</span>`).join('') +
          `</div>`);
      }
      if (diff.recipientChanges.addedCc.length || diff.recipientChanges.removedCc.length) {
        parts.push(`<div class="rcpt-diff-line"><strong>참조 (Cc):</strong>` +
          diff.recipientChanges.addedCc.map(a => `<span class="rcpt-chip-add">+ ${esc(a)}</span>`).join('') +
          diff.recipientChanges.removedCc.map(a => `<span class="rcpt-chip-del">- ${esc(a)}</span>`).join('') +
          `</div>`);
      }
      if (diff.subjectChanged) {
        parts.push(`<div class="rcpt-diff-line"><strong>제목 변경:</strong> <span class="rcpt-chip-add">${esc(diff.proposedSubject)}</span></div>`);
      }
      rcptWarnHtml = `
        <div class="ai-rcpt-diff-warn">
          <div style="font-weight:800">⚠ 수신자 변경 제안 · 적용 전 주소를 꼭 확인하세요</div>
          ${parts.join('')}
        </div>
      `;
    }

    const lines = buildLineDiff(draft.body, diff.proposedBody);
    const linesHtml = lines.map((l) => {
      const prefix = l.kind === 'add' ? '+ ' : (l.kind === 'del' ? '- ' : '  ');
      return `<div class="diff-line ${l.kind}">${esc(prefix + l.text)}</div>`;
    }).join('');

    dom.aiDiffCard.hidden = false;
    dom.aiDiffCard.innerHTML = `
      <div class="ai-diff-head">
        <strong>✦ AI 수정 제안 미리보기</strong>
        <small>지시: "${esc(diff.instruction)}"</small>
        <button type="button" class="btn-tonal btn-sm" id="discardAiDiffBtn">되돌리기(취소)</button>
        <button type="button" class="btn-primary btn-sm" id="applyAiDiffBtn">모두 반영</button>
      </div>
      ${rcptWarnHtml}
      <div class="ai-diff-lines" aria-label="본문 변경 미리보기">${linesHtml}</div>
    `;

    const applyBtn = $('applyAiDiffBtn');
    if (applyBtn) {
      applyBtn.addEventListener('click', async () => {
        await api.applyPendingAiDiff(draft.id);
        await refreshFolders();
        await refreshDraftTabs();
        showToast('AI 수정 제안을 반영했습니다. 언제든 "이전 내용으로 되돌리기"가 가능합니다.', 'ok');
      });
    }
    const discardBtn = $('discardAiDiffBtn');
    if (discardBtn) {
      discardBtn.addEventListener('click', async () => {
        await api.discardPendingAiDiff(draft.id);
        await refreshDraftTabs();
        showToast('AI 수정 제안을 취소했습니다.');
      });
    }
  }

  function updateDraftTabOverflow() {
    const scroller = dom.draftTabsScroll;
    if (!scroller || !state.draftTabs.length) {
      dom.draftOverflowBtn.hidden = true;
      return;
    }
    const overflowing = scroller.scrollWidth > scroller.clientWidth + 6;
    dom.draftOverflowBtn.hidden = !overflowing;
    if (overflowing) {
      dom.draftOverflowBtn.textContent = `탭 ${state.draftTabs.length} ▾`;
    }
  }

  async function afterMessageSent(res) {
    await refreshFolders();
    await refreshDraftTabs();
    await loadThreads({ reset: true });

    if (res.updatedThreadId) {
      const updated = await api.getThread(res.updatedThreadId);
      state.activeThreadId = updated.id;
      state.activeThread = updated;
      if (state.treeThreadCache.has(updated.id)) state.treeThreadCache.set(updated.id, updated);
      const set = state.expandedMsgs.get(updated.id) || new Set();
      set.add(res.message.id);
      state.expandedMsgs.set(updated.id, set);
      renderMailList();
      renderReader();
      requestAnimationFrame(() => {
        dom.readerScroll.scrollTop = dom.readerScroll.scrollHeight;
        updateJumpPill();
      });
      showToast('답장을 발송했습니다 (보낸메일함 저장 · 스레드 반영 완료).', 'ok');
    } else {
      showToast(res.isSelfMail ? '내게쓴메일함에 저장되었습니다.' : '메일을 발송했습니다 (보낸메일함 저장 완료).', 'ok');
    }
  }

  // ---- Shared Popover Engine ----
  function closePopover() {
    dom.wsPopover.hidden = true;
    dom.wsPopover.innerHTML = '';
    state.activePopoverKey = null;
  }

  function openPopover(key, anchorEl, htmlContent, onBind) {
    if (state.activePopoverKey === key && !dom.wsPopover.hidden) {
      closePopover();
      return;
    }
    state.activePopoverKey = key;
    dom.wsPopover.innerHTML = htmlContent;
    dom.wsPopover.hidden = false;

    const r = anchorEl.getBoundingClientRect();
    const popRect = dom.wsPopover.getBoundingClientRect();
    let left = r.left;
    let top = r.bottom + 5;
    if (left + popRect.width > window.innerWidth - 10) left = Math.max(10, window.innerWidth - popRect.width - 10);
    if (top + popRect.height > window.innerHeight - 10) top = Math.max(10, r.top - popRect.height - 5);
    dom.wsPopover.style.left = `${left}px`;
    dom.wsPopover.style.top = `${top}px`;

    if (onBind) onBind(dom.wsPopover);
  }

  function openAiPermPopover(folderId, anchorEl) {
    const f = state.folders.find(x => x.id === folderId);
    if (!f || !f.ai_configurable) return;
    const allowed = Boolean(f.ai_read_allowed);

    const html = `
      <div class="pop-label">AI 읽기 경계 · ${esc(f.name)}</div>
      <div class="pop-form">
        <div class="switch-row">
          <div>
            <div style="font-size:12px;font-weight:700">${allowed ? 'AI 자동 읽기 허용됨' : 'AI 자동 읽기 제외됨'}</div>
            <div style="font-size:11px;color:var(--wb-muted-fg)">${allowed ? '에이전트가 컨텍스트 검색 가능' : '자동 탐색 차단 · 수동 전달만 허용'}</div>
          </div>
          <button type="button" class="switch-pill" id="aiPermSwitch" role="switch" aria-checked="${allowed ? 'true' : 'false'}" aria-label="AI 자동 읽기 전환"></button>
        </div>
        <p style="margin:2px 0 0;font-size:11px;color:var(--wb-muted-fg);line-height:1.45">
          제외된 메일함은 AI가 자동으로 읽지 않으며, 사용자가 <strong>현재 세션에 넘기기</strong> 또는 <strong>✦ AI 답장 초안</strong>을 눌렀을 때만 1회 수동 공유됩니다.
        </p>
      </div>
    `;

    openPopover(`ai-${folderId}`, anchorEl, html, (pop) => {
      const sw = pop.querySelector('#aiPermSwitch');
      if (sw) {
        sw.addEventListener('click', async () => {
          const next = sw.getAttribute('aria-checked') !== 'true';
          await api.toggleFolderAiAccess(folderId, next);
          await refreshFolders();
          if (state.activeThread && state.activeThread.folderId === folderId) {
            state.activeThread.folderAiAllowed = next;
            renderReaderTopBar();
          }
          closePopover();
          showToast(`"${f.name}" AI 자동 읽기를 ${next ? '허용' : '제외'}로 변경했습니다.`, next ? 'ok' : 'warn');
        });
      }
    });
  }

  // ---- Directory & Global Search Subviews ----
  function switchTab(tab) {
    state.activeTab = tab;
    dom.tabMail.hidden = tab !== 'mail';
    dom.tabDirectory.hidden = tab !== 'directory';
    dom.tabSearch.hidden = tab !== 'search';
    document.querySelectorAll('[data-tab]').forEach((btn) => {
      const active = btn.dataset.tab === tab;
      btn.classList.toggle('active', active);
      btn.setAttribute('aria-pressed', String(active));
    });
    if (tab === 'directory') void renderDirectory();
    if (tab === 'search') void renderGlobalSearch();
  }

  async function renderDirectory() {
    const people = await api.listDirectory(dom.dirSearchInput.value || '');
    if (!people.length) {
      dom.dirListHost.innerHTML = `<div class="empty-state"><strong>일치하는 임직원이 없습니다</strong></div>`;
      return;
    }
    const grouped = new Map();
    for (const p of people) {
      const arr = grouped.get(p.dept) || [];
      arr.push(p);
      grouped.set(p.dept, arr);
    }
    let html = '';
    for (const [dept, members] of grouped.entries()) {
      html += `<div class="dept-group"><h4>${esc(dept)} (${members.length})</h4>` +
        members.map(m => `
          <div class="person-row">
            <span class="avatar-dot">${esc(m.initials)}</span>
            <div class="person-info"><strong>${esc(m.name)} ${esc(m.title)}</strong><small>${esc(m.email)} · 내선 ${esc(m.ext)}</small></div>
            <button type="button" class="btn-tonal btn-sm" data-dir-mail="${esc(m.email)}">메일 쓰기</button>
          </div>
        `).join('') + `</div>`;
    }
    dom.dirListHost.innerHTML = html;
  }

  async function renderGlobalSearch() {
    const gs = state.globalSearch;
    const res = await api.listThreads({
      folderId: 'f-all',
      query: gs.query,
      advanced: {
        hasAttachment: gs.hasAttachment,
        unreadOnly: gs.unreadOnly,
        starredOnly: gs.starredOnly,
        aiAllowedOnly: gs.aiAllowedOnly
      },
      offset: 0,
      limit: 50
    });
    if (!res.threads.length) {
      dom.globalSearchResults.innerHTML = `<div class="empty-state"><strong>검색 결과가 없습니다</strong></div>`;
      return;
    }
    dom.globalSearchResults.innerHTML = res.threads.map(t => `
      <div class="mail-row-card${t.unread ? ' unread' : ''}" data-gsearch-thread="${esc(t.id)}" style="background:var(--wb-well);margin-bottom:4px">
        <div class="row-main-col">
          <div class="row-top-line">
            <span class="mini-chip">${esc(t.folderName)}</span>
            <span class="row-sender">${esc(t.senderName)}</span>
            ${t.hasAttachments ? iconHtml('paperclip', 'ico ico-sm') : ''}
            <time class="row-time">${formatListDate(t.latestTs)}</time>
          </div>
          <div class="row-subject">${esc(t.subject)}</div>
          <div class="row-snippet">${esc(t.snippet)}</div>
        </div>
      </div>
    `).join('');
  }

  // ---- Event Wiring ----
  function bindEvents() {
    // Viewport presets (640px 도킹 카드 | 900px 드로어 | 1280px+ 전체)
    document.querySelectorAll('.sim-btn').forEach((btn) => {
      btn.addEventListener('click', () => applyPreset(btn.dataset.preset));
    });

    // Background proactive AI draft simulation (MUST NOT steal focus or pop over!)
    dom.simBgAiDraftBtn.addEventListener('click', async () => {
      const draft = await api.simulateBackgroundAiDraft();
      await refreshFolders();
      await refreshDraftTabs();
      // Intentionally do NOT change state.composerExpanded or state.activeDraftId!
      showToast(`✦ 백그라운드 AI 초안 추가됨 · "${draft.subject.slice(0, 26)}..." (하단 탭에서 확인)`, 'ok');
    });

    dom.panelMaximizeBtn.addEventListener('click', toggleMaximize);

    document.querySelectorAll('[data-tab]').forEach((btn) => {
      btn.addEventListener('click', () => switchTab(btn.dataset.tab));
    });

    // Compose CTAs
    dom.composeBtn.addEventListener('click', () => void createAndOpenComposeTab('new'));
    dom.dockComposeBtn.addEventListener('click', () => void createAndOpenComposeTab('new'));
    dom.selfComposeBtn.addEventListener('click', () => void createAndOpenComposeTab('self'));

    // Sidebar toggle
    const toggleSidebar = () => {
      if (state.bp === 'wide') state.sidebarCollapsedWide = !state.sidebarCollapsedWide;
      else state.sidebarDrawerOpen = !state.sidebarDrawerOpen;
      syncSidebarVisibility();
    };
    dom.sidebarToggleBtn.addEventListener('click', toggleSidebar);
    dom.folderDropdownBtn.addEventListener('click', () => {
      if (state.bp !== 'wide') {
        state.sidebarDrawerOpen = true;
        syncSidebarVisibility();
      } else toggleSidebar();
    });
    dom.sidebarScrim.addEventListener('click', () => {
      state.sidebarDrawerOpen = false;
      syncSidebarVisibility();
    });

    // Folder list delegation
    dom.folderListHost.addEventListener('click', async (ev) => {
      const actionEl = ev.target.closest('[data-action]');
      if (!actionEl) return;
      const act = actionEl.dataset.action;

      if (act === 'select-folder') {
        state.activeFolderId = actionEl.dataset.folder;
        state.filterUnread = false;
        state.sidebarDrawerOpen = false;
        syncSidebarVisibility();
        await refreshFolders();
        await loadThreads({ reset: true });
      } else if (act === 'filter-unread-all') {
        state.activeFolderId = 'f-all';
        state.filterUnread = !state.filterUnread;
        state.sidebarDrawerOpen = false;
        syncSidebarVisibility();
        await refreshFolders();
        await loadThreads({ reset: true });
      } else if (act === 'adapter-badge') {
        const fid = actionEl.dataset.folder;
        if (fid === 'f-self') void createAndOpenComposeTab('self');
        else if (fid === 'f-sent') {
          state.activeFolderId = 'f-sent';
          await refreshFolders();
          await loadThreads({ reset: true });
          showToast('보낸메일함 수신확인 상태를 표시합니다.');
        }
      } else if (act === 'empty-folder') {
        const fid = actionEl.dataset.folder;
        const f = state.folders.find(x => x.id === fid);
        const res = await api.emptyFolder(fid);
        await refreshFolders();
        await loadThreads({ reset: true });
        showToast(`${f ? f.name : '메일함'}의 메일 ${res.removed}건을 모두 비웠습니다.`, 'warn');
      } else if (act === 'ai-perm') {
        ev.stopPropagation();
        openAiPermPopover(actionEl.dataset.folder, actionEl);
      } else if (act === 'toggle-custom-section') {
        state.customFoldersExpanded = !state.customFoldersExpanded;
        renderSidebar();
      } else if (act === 'toggle-add-folder') {
        state.addingFolder = !state.addingFolder;
        state.customFoldersExpanded = true;
        renderSidebar();
      }
    });

    dom.headerAiBadgeBtn.addEventListener('click', (ev) => {
      ev.stopPropagation();
      openAiPermPopover(state.activeFolderId, dom.headerAiBadgeBtn);
    });

    dom.markAllReadBtn.addEventListener('click', async () => {
      const res = await api.markAllRead(state.activeFolderId);
      await refreshFolders();
      await loadThreads({ reset: true });
      showToast(res.changed ? `${res.changed}건의 메일을 읽음 처리했습니다.` : '안읽은 메일이 없습니다.');
    });

    // Quick search & Adv search
    dom.quickSearchInput.addEventListener('input', async () => {
      state.quickQuery = dom.quickSearchInput.value;
      dom.quickSearchClear.hidden = !state.quickQuery;
      await loadThreads({ reset: true });
    });
    dom.quickSearchClear.addEventListener('click', async () => {
      state.quickQuery = '';
      dom.quickSearchInput.value = '';
      dom.quickSearchClear.hidden = true;
      await loadThreads({ reset: true });
    });

    dom.advSearchBtn.addEventListener('click', (ev) => {
      ev.stopPropagation();
      const adv = state.advanced;
      const html = `
        <div class="pop-label">상세 메일 검색</div>
        <form class="pop-form" id="advSearchForm">
          <div class="pop-field"><label for="advSender">보낸사람</label><input type="text" id="advSender" value="${esc(adv.sender)}" placeholder="이름 또는 이메일"></div>
          <div class="pop-field"><label for="advSubject">제목 포함</label><input type="text" id="advSubject" value="${esc(adv.subject)}" placeholder="키워드 입력"></div>
          <label class="pop-check"><input type="checkbox" id="advAttach" ${adv.hasAttachment ? 'checked' : ''}> 첨부파일 포함</label>
          <label class="pop-check"><input type="checkbox" id="advUnread" ${adv.unreadOnly ? 'checked' : ''}> 안읽은 메일만</label>
          <div class="pop-actions">
            <button type="button" class="btn-tonal btn-sm" id="advResetBtn">초기화</button>
            <button type="submit" class="btn-primary btn-sm">적용</button>
          </div>
        </form>
      `;
      openPopover('adv-search', dom.advSearchBtn, html, (pop) => {
        pop.querySelector('#advResetBtn').addEventListener('click', async () => {
          state.advanced = { sender: '', subject: '', hasAttachment: false, unreadOnly: false };
          closePopover();
          await loadThreads({ reset: true });
        });
        pop.querySelector('#advSearchForm').addEventListener('submit', async (e) => {
          e.preventDefault();
          state.advanced = {
            sender: pop.querySelector('#advSender').value.trim(),
            subject: pop.querySelector('#advSubject').value.trim(),
            hasAttachment: pop.querySelector('#advAttach').checked,
            unreadOnly: pop.querySelector('#advUnread').checked
          };
          closePopover();
          await loadThreads({ reset: true });
        });
      });
    });

    // Toolbar actions
    dom.selectAllCheckbox.addEventListener('change', () => {
      if (dom.selectAllCheckbox.checked) state.threads.forEach(t => state.selectedIds.add(t.id));
      else state.selectedIds.clear();
      renderMailList();
      syncToolbarState();
    });

    dom.selectMenuBtn.addEventListener('click', (ev) => {
      ev.stopPropagation();
      const html = `
        <div class="pop-label">선택 조건</div>
        <button type="button" class="pop-item" data-sel="all">전체 선택</button>
        <button type="button" class="pop-item" data-sel="unread">안읽은 메일</button>
        <button type="button" class="pop-item" data-sel="read">읽은 메일</button>
        <button type="button" class="pop-item" data-sel="starred">중요메일 (★)</button>
        <button type="button" class="pop-item" data-sel="none">선택 해제</button>
      `;
      openPopover('select-menu', dom.selectMenuBtn, html, (pop) => {
        pop.addEventListener('click', (e) => {
          const btn = e.target.closest('[data-sel]');
          if (!btn) return;
          const mode = btn.dataset.sel;
          state.selectedIds.clear();
          for (const t of state.threads) {
            if (mode === 'all') state.selectedIds.add(t.id);
            else if (mode === 'unread' && t.unread) state.selectedIds.add(t.id);
            else if (mode === 'read' && !t.unread) state.selectedIds.add(t.id);
            else if (mode === 'starred' && t.starred) state.selectedIds.add(t.id);
          }
          closePopover();
          renderMailList();
          syncToolbarState();
        });
      });
    });

    dom.tbDeleteBtn.addEventListener('click', async () => {
      const ids = getActionTargetIds();
      if (!ids.length) return;
      const res = await api.deleteThreads(ids, state.activeFolderId);
      ids.forEach(id => state.expandedListTreeIds.delete(id));
      await refreshFolders();
      await refreshDraftTabs();
      await loadThreads({ reset: true });
      showToast(res.permanent ? `${res.removed}건을 영구 삭제했습니다.` : `${res.removed}건을 휴지통으로 이동했습니다.`);
    });

    dom.tbReadToggleBtn.addEventListener('click', async () => {
      const ids = getActionTargetIds();
      if (!ids.length) return;
      const markAsRead = dom.tbReadToggleBtn.textContent === '읽음';
      await api.markRead(ids, markAsRead);
      await refreshFolders();
      await loadThreads({ reset: true });
      showToast(`${ids.length}건을 ${markAsRead ? '읽음' : '안읽음'} 처리했습니다.`);
    });

    dom.tbSpamBtn.addEventListener('click', async () => {
      const ids = getActionTargetIds();
      if (!ids.length) return;
      await api.markSpam(ids);
      ids.forEach(id => state.expandedListTreeIds.delete(id));
      await refreshFolders();
      await loadThreads({ reset: true });
      showToast(`${ids.length}건을 스팸메일함으로 신고했습니다.`, 'warn');
    });

    const openReplyMode = async (mode) => {
      const tid = state.selectedIds.size === 1 ? Array.from(state.selectedIds)[0] : state.activeThreadId;
      if (!tid) return;
      const full = state.activeThread && state.activeThread.id === tid ? state.activeThread : await api.getThread(tid);
      if (full) await createAndOpenComposeTab(mode, { thread: full });
    };
    dom.tbReplyBtn.addEventListener('click', () => void openReplyMode('reply'));
    dom.tbReplyAllBtn.addEventListener('click', () => void openReplyMode('replyAll'));
    dom.tbForwardBtn.addEventListener('click', () => void openReplyMode('forward'));

    dom.tbMoveBtn.addEventListener('click', (ev) => {
      ev.stopPropagation();
      const ids = getActionTargetIds();
      if (!ids.length) return;
      const movable = state.folders.filter(f => f.group !== 'virtual' && f.id !== 'f-drafts' && f.id !== 'f-sent');
      const html = `<div class="pop-label">메일 이동 (${ids.length}건)</div>` +
        movable.map(f => `<button type="button" class="pop-item" data-move-to="${esc(f.id)}"><span>${esc(f.name)}</span></button>`).join('');
      openPopover('move-menu', dom.tbMoveBtn, html, (pop) => {
        pop.addEventListener('click', async (e) => {
          const btn = e.target.closest('[data-move-to]');
          if (!btn) return;
          const res = await api.moveThreads(ids, btn.dataset.moveTo);
          closePopover();
          await refreshFolders();
          await loadThreads({ reset: true });
          showToast(`${res.moved}건을 "${res.targetName}"(으)로 이동했습니다.`, 'ok');
        });
      });
    });

    dom.tbStarBtn.addEventListener('click', async () => {
      const ids = getActionTargetIds();
      if (!ids.length) return;
      const anyUnstarred = ids.some(id => { const t = state.threads.find(x => x.id === id); return t && !t.starred; });
      await api.setStar(ids, anyUnstarred);
      await refreshFolders();
      await loadThreads({ reset: true });
      showToast(`${ids.length}건의 별표를 ${anyUnstarred ? '설정' : '해제'}했습니다.`);
    });

    dom.tbMoreBtn.addEventListener('click', (ev) => {
      ev.stopPropagation();
      const html = `
        <div class="pop-label">추가 기능</div>
        <button type="button" class="pop-item" data-more="archive">프로젝트/설비검토로 보관</button>
        <button type="button" class="pop-item" data-more="ai-draft">✦ AI 답장 초안 열기</button>
        <button type="button" class="pop-item" data-more="unread-only">${state.filterUnread ? '전체 메일 보기' : '안읽은 메일만 보기'}</button>
      `;
      openPopover('more-menu', dom.tbMoreBtn, html, (pop) => {
        pop.addEventListener('click', async (e) => {
          const btn = e.target.closest('[data-more]');
          if (!btn) return;
          const act = btn.dataset.more;
          closePopover();
          if (act === 'archive') {
            const ids = getActionTargetIds();
            if (!ids.length) return;
            await api.moveThreads(ids, 'f-proj');
            await refreshFolders();
            await loadThreads({ reset: true });
            showToast(`${ids.length}건을 프로젝트/설비검토로 분류했습니다.`, 'ok');
          } else if (act === 'ai-draft') {
            const tid = getActionTargetIds()[0];
            if (tid) await openProactiveAiDraftForThread(tid);
          } else if (act === 'unread-only') {
            state.filterUnread = !state.filterUnread;
            await loadThreads({ reset: true });
          }
        });
      });
    });

    // Collapse all expanded in-tree items in 목록 전용 mode
    dom.tbCollapseAllTreeBtn.addEventListener('click', () => {
      state.expandedListTreeIds.clear();
      syncCollapseAllTreePill();
      renderMailList();
      showToast('목록에 펼쳐진 모든 메일을 접었습니다.');
    });

    dom.tbRefreshBtn.addEventListener('click', async () => {
      dom.tbRefreshBtn.classList.remove('spin-once');
      void dom.tbRefreshBtn.offsetWidth;
      dom.tbRefreshBtn.classList.add('spin-once');
      await refreshFolders();
      await loadThreads({ reset: true });
      showToast('최신 메일 동기화 완료 · 어댑터 정상', 'ok');
    });

    document.querySelectorAll('.view-seg .ibtn').forEach((btn) => {
      btn.addEventListener('click', () => setLayout(btn.dataset.layout, { userInitiated: true }));
    });

    dom.listTableHead.addEventListener('click', async (ev) => {
      const btn = ev.target.closest('.sort-btn');
      if (!btn) return;
      const col = btn.dataset.sort;
      if (state.sortBy === col) state.sortDir = state.sortDir === 'desc' ? 'asc' : 'desc';
      else {
        state.sortBy = col;
        state.sortDir = col === 'date' || col === 'size' ? 'desc' : 'asc';
      }
      await loadThreads({ reset: true });
    });

    // Mail List click delegation (In-Tree expansion, quiet sticky header collapse, inner action group)
    dom.mailListScroll.addEventListener('click', async (ev) => {
      const chk = ev.target.closest('.row-chk');
      if (chk) {
        ev.stopPropagation();
        if (chk.checked) state.selectedIds.add(chk.dataset.chk);
        else state.selectedIds.delete(chk.dataset.chk);
        syncToolbarState();
        return;
      }

      const star = ev.target.closest('[data-star-id]');
      if (star) {
        ev.stopPropagation();
        const id = star.dataset.starId;
        const res = await api.toggleStar(id);
        const row = state.threads.find(t => t.id === id);
        if (row && res) row.starred = res.starred;
        await refreshFolders();
        renderMailList();
        return;
      }

      const treeAct = ev.target.closest('[data-tree-act]');
      if (treeAct) {
        ev.stopPropagation();
        const act = treeAct.dataset.treeAct;
        const tid = treeAct.dataset.tid;
        const full = state.treeThreadCache.get(tid) || await api.getThread(tid);
        if (!full) return;
        if (act === 'handoff') await triggerHandoffForThread(tid);
        else if (act === 'ai-draft') await openProactiveAiDraftForThread(tid);
        else await createAndOpenComposeTab(act, { thread: full });
        return;
      }

      const treeImg = ev.target.closest('[data-tree-toggle-img]');
      if (treeImg) {
        ev.stopPropagation();
        const mid = treeImg.dataset.treeToggleImg;
        if (state.revealedImgMsgs.has(mid)) state.revealedImgMsgs.delete(mid);
        else state.revealedImgMsgs.add(mid);
        renderMailList();
        return;
      }

      const treeQuote = ev.target.closest('[data-tree-toggle-quote]');
      if (treeQuote) {
        ev.stopPropagation();
        const mid = treeQuote.dataset.treeToggleQuote;
        if (state.expandedQuotes.has(mid)) state.expandedQuotes.delete(mid);
        else state.expandedQuotes.add(mid);
        renderMailList();
        return;
      }

      const attBtn = ev.target.closest('[data-download-att]');
      if (attBtn) {
        ev.stopPropagation();
        showToast(`안전 검사 통과 · ${attBtn.dataset.downloadAtt} (${attBtn.dataset.attSize}) 다운로드 시작 (데모)`, 'ok');
        return;
      }

      const collapseTarget = ev.target.closest('[data-tree-collapse]');
      if (collapseTarget) {
        ev.stopPropagation();
        collapseInTreeItem(collapseTarget.dataset.treeCollapse);
        return;
      }

      const qRead = ev.target.closest('[data-quick-read]');
      if (qRead) {
        ev.stopPropagation();
        const id = qRead.dataset.quickRead;
        const row = state.threads.find(t => t.id === id);
        if (!row) return;
        await api.markRead([id], row.unread);
        row.unread = !row.unread;
        await refreshFolders();
        renderMailList();
        syncToolbarState();
        return;
      }

      const qArch = ev.target.closest('[data-quick-archive]');
      if (qArch) {
        ev.stopPropagation();
        await api.moveThreads([qArch.dataset.quickArchive], 'f-proj');
        await refreshFolders();
        await loadThreads({ reset: true });
        showToast('★ 프로젝트/설비검토로 분류했습니다.', 'ok');
        return;
      }

      const qDel = ev.target.closest('[data-quick-delete]');
      if (qDel) {
        ev.stopPropagation();
        await api.deleteThreads([qDel.dataset.quickDelete], state.activeFolderId);
        await refreshFolders();
        await loadThreads({ reset: true });
        showToast('휴지통으로 이동했습니다.');
        return;
      }

      const rowEl = ev.target.closest('[data-thread-id]');
      if (rowEl) {
        const tid = rowEl.dataset.threadId;
        if (isListOnlyTreeMode()) {
          await toggleInTreeExpand(tid);
        } else {
          await openThread(tid, { autoMarkRead: true, reopenDraftTab: true });
        }
      }
    });

    dom.mailListScroll.addEventListener('keydown', async (ev) => {
      if (ev.key !== 'Enter' && ev.key !== ' ') return;
      if (ev.target.closest('button, input')) return;

      const collapseEl = ev.target.closest('[data-tree-collapse]');
      if (collapseEl) {
        ev.preventDefault();
        collapseInTreeItem(collapseEl.dataset.treeCollapse);
        return;
      }

      const rowEl = ev.target.closest('[data-thread-id]');
      if (!rowEl) return;
      ev.preventDefault();
      const tid = rowEl.dataset.threadId;
      if (isListOnlyTreeMode()) await toggleInTreeExpand(tid);
      else await openThread(tid, { autoMarkRead: true, reopenDraftTab: true });
    });

    dom.mailListScroll.addEventListener('scroll', () => {
      updateListJumpPill();
      if (!state.hasMore || state.loadingMore) return;
      const el = dom.mailListScroll;
      if (el.scrollTop + el.clientHeight >= el.scrollHeight - 90) void loadMoreThreads();
    }, { passive: true });

    // Floating Jump-to-Bottom / Next List Item pill in 목록 전용 view
    dom.listJumpPillBtn.addEventListener('click', () => {
      if (!state.activeListJumpCardId) return;
      const card = dom.mailListScroll.querySelector(`[data-tree-card-id="${state.activeListJumpCardId}"]`);
      if (!card) return;
      const nextTop = card.offsetTop + card.offsetHeight - 4;
      dom.mailListScroll.scrollTo({ top: nextTop, behavior: 'smooth' });
    });

    // Reader delegation
    dom.readerScroll.addEventListener('click', (ev) => {
      const toggleMsg = ev.target.closest('[data-toggle-msg]');
      if (toggleMsg && state.activeThread) {
        const mid = toggleMsg.dataset.toggleMsg;
        const set = state.expandedMsgs.get(state.activeThread.id) || new Set();
        if (set.has(mid)) set.delete(mid); else set.add(mid);
        state.expandedMsgs.set(state.activeThread.id, set);
        renderReader();
        return;
      }
      const toggleRcpt = ev.target.closest('[data-toggle-rcpt]');
      if (toggleRcpt) {
        const mid = toggleRcpt.dataset.toggleRcpt;
        if (state.expandedRcptMsgs.has(mid)) state.expandedRcptMsgs.delete(mid);
        else state.expandedRcptMsgs.add(mid);
        renderReader();
        return;
      }
      const toggleImg = ev.target.closest('[data-toggle-img]');
      if (toggleImg) {
        const mid = toggleImg.dataset.toggleImg;
        if (state.revealedImgMsgs.has(mid)) state.revealedImgMsgs.delete(mid);
        else state.revealedImgMsgs.add(mid);
        renderReader();
        return;
      }
      const toggleQuote = ev.target.closest('[data-toggle-quote]');
      if (toggleQuote) {
        const mid = toggleQuote.dataset.toggleQuote;
        if (state.expandedQuotes.has(mid)) state.expandedQuotes.delete(mid);
        else state.expandedQuotes.add(mid);
        renderReader();
        return;
      }
      const attBtn = ev.target.closest('[data-download-att]');
      if (attBtn) {
        showToast(`안전 검사 통과 · ${attBtn.dataset.downloadAtt} (${attBtn.dataset.attSize}) 다운로드 시작 (데모)`, 'ok');
        return;
      }
      const msgAct = ev.target.closest('[data-msg-action]');
      if (msgAct && state.activeThread) {
        const m = state.activeThread.messages.find(x => x.id === msgAct.dataset.msgId);
        void createAndOpenComposeTab(msgAct.dataset.msgAction, { thread: state.activeThread, message: m });
      }
    });

    dom.readerScroll.addEventListener('scroll', updateJumpPill, { passive: true });
    dom.jumpPillBtn.addEventListener('click', () => {
      if (dom.jumpPillBtn.dataset.dir === 'top') dom.readerScroll.scrollTo({ top: 0, behavior: 'smooth' });
      else dom.readerScroll.scrollTo({ top: dom.readerScroll.scrollHeight, behavior: 'smooth' });
    });

    // ---- Stationary Bottom Draft Tab Strip & Composer Events ----
    dom.draftDockScrim.addEventListener('click', () => setComposerExpanded(false));
    dom.compMinimizeBtn.addEventListener('click', () => setComposerExpanded(false));

    dom.draftTabsScroll.addEventListener('click', async (ev) => {
      const closeBtn = ev.target.closest('[data-draft-close]');
      if (closeBtn) {
        ev.stopPropagation();
        const did = closeBtn.dataset.draftClose;
        await api.closeDraftTab(did);
        await refreshFolders();
        await refreshDraftTabs();
        if (state.activeFolderId === 'f-drafts') await loadThreads({ reset: true });
        showToast('초안을 임시보관함에 보관했습니다.');
        return;
      }
      const tabEl = ev.target.closest('[data-draft-tab]');
      if (tabEl) {
        const did = tabEl.dataset.draftTab;
        if (state.composerExpanded && state.activeDraftId === did) {
          // Clicking the currently active tab while expanded minimizes back down (spatial idempotency!)
          setComposerExpanded(false);
        } else {
          activateDraftTab(did, { expand: true });
        }
      }
    });

    dom.draftTabsScroll.addEventListener('keydown', (ev) => {
      if (ev.key !== 'Enter' && ev.key !== ' ') return;
      if (ev.target.closest('[data-draft-close]')) return;
      const tabEl = ev.target.closest('[data-draft-tab]');
      if (!tabEl) return;
      ev.preventDefault();
      const did = tabEl.dataset.draftTab;
      if (state.composerExpanded && state.activeDraftId === did) setComposerExpanded(false);
      else activateDraftTab(did, { expand: true });
    });

    dom.draftOverflowBtn.addEventListener('click', (ev) => {
      ev.stopPropagation();
      const html = `<div class="pop-label">열려 있는 초안 탭 (${state.draftTabs.length})</div>` +
        state.draftTabs.map(d => {
          const icon = d.origin === 'ai' ? '✦' : '✎';
          const label = (d.subject && d.subject.trim()) || d.to || '(새 초안)';
          return `<button type="button" class="pop-item" data-pick-tab="${esc(d.id)}"><span style="overflow:hidden;text-overflow:ellipsis;white-space:nowrap">${icon} ${esc(label)}</span>${d.hasNoticeDot || d.pendingAiDiff ? '<span class="draft-tab-dot"></span>' : ''}</button>`;
        }).join('');
      openPopover('draft-overflow', dom.draftOverflowBtn, html, (pop) => {
        pop.addEventListener('click', (e) => {
          const btn = e.target.closest('[data-pick-tab]');
          if (!btn) return;
          closePopover();
          activateDraftTab(btn.dataset.pickTab, { expand: true });
        });
      });
    });

    dom.draftNewTabBtn.addEventListener('click', () => void createAndOpenComposeTab('new'));
    dom.draftExpandToggleBtn.addEventListener('click', () => setComposerExpanded(!state.composerExpanded));

    // Privacy boundary toggle ((5468)=a)
    dom.compPrivacyToggleBtn.addEventListener('click', async () => {
      const active = getActiveDraft();
      if (!active) return;
      const next = !active.aiLinked;
      await api.setDraftAiLinked(active.id, next);
      await refreshDraftTabs();
      showToast(next ? '🔗 현재 세션과 공동 작성이 켜졌습니다.' : '🔒 비공개 작성으로 전환했습니다 (AI 접근 차단).', next ? 'ok' : 'info');
    });

    // Undo AI edit
    const doUndo = async () => {
      const active = getActiveDraft();
      if (!active) return;
      try {
        const res = await api.undoDraftAiEdit(active.id);
        await refreshFolders();
        await refreshDraftTabs();
        showToast(`이전 내용으로 되돌렸습니다 (${res.restoredLabel}).`, 'ok');
      } catch (err) {
        showToast(err.message, 'warn');
      }
    };
    dom.compUndoBtn.addEventListener('click', () => void doUndo());
    dom.aiFilledUndoBtn.addEventListener('click', () => void doUndo());

    // Live auto-save edits into active draft tab & 임시보관함
    const syncField = (field, inputEl) => {
      inputEl.addEventListener('input', async () => {
        if (state.syncingComposerInputs) return;
        const active = getActiveDraft();
        if (!active) return;
        const patch = { [field]: inputEl.value };
        if (field === 'body') patch.aiGeneratedBanner = false;
        const updated = await api.updateDraft(active.id, patch);
        const idx = state.draftTabs.findIndex(d => d.id === active.id);
        if (idx >= 0) state.draftTabs[idx] = updated;
        if (field === 'subject' || field === 'to') {
          const lbl = dom.draftTabsScroll.querySelector(`[data-draft-tab="${active.id}"] .draft-tab-label`);
          if (lbl) lbl.textContent = (updated.subject && updated.subject.trim()) || (updated.to && updated.to.trim()) || '(새 초안)';
          dom.compSummaryText.textContent = formatDraftSummary(updated);
          dom.compSummaryText.title = formatDraftSummary(updated);
        }
        dom.compSavedHint.textContent = '임시보관함 자동 저장됨';
      });
    };
    syncField('to', dom.compTo);
    syncField('cc', dom.compCc);
    syncField('bcc', dom.compBcc);
    syncField('subject', dom.compSubject);
    syncField('body', dom.compBody);

    dom.compToggleBccBtn.addEventListener('click', () => {
      const show = dom.compBccRow.hidden;
      dom.compBccRow.hidden = !show;
      dom.compBccRow.dataset.manualOpen = show ? '1' : '0';
      if (show) dom.compBcc.focus();
    });

    dom.compAddAttachBtn.addEventListener('click', async () => {
      const active = getActiveDraft();
      if (!active) return;
      const samples = [
        { name: '현장점검_체크시트_v3.xlsx', sizeKb: 184 },
        { name: 'B라인_제어반_결선도.pdf', sizeKb: 642 },
        { name: '안전교육_이수증_사본.pdf', sizeKb: 310 }
      ];
      const nextAtts = [...(active.attachments || []), { ...samples[(active.attachments || []).length % samples.length] }];
      await api.updateDraft(active.id, { attachments: nextAtts });
      await refreshDraftTabs();
    });

    dom.compAttachRow.addEventListener('click', async (ev) => {
      const rm = ev.target.closest('[data-rm-att]');
      const active = getActiveDraft();
      if (!rm || !active) return;
      const nextAtts = [...(active.attachments || [])];
      nextAtts.splice(Number(rm.dataset.rmAtt), 1);
      await api.updateDraft(active.id, { attachments: nextAtts });
      await refreshDraftTabs();
    });

    // Dedicated permanent discard (`초안 삭제`)
    dom.compDeleteDraftBtn.addEventListener('click', async () => {
      const active = getActiveDraft();
      if (!active) return;
      await api.deleteDraftPermanently(active.id);
      await refreshFolders();
      await refreshDraftTabs();
      if (state.activeFolderId === 'f-drafts') await loadThreads({ reset: true });
      showToast('초안을 임시보관함에서 영구 삭제했습니다.', 'warn');
    });

    dom.compSaveDraftBtn.addEventListener('click', async () => {
      const active = getActiveDraft();
      if (!active) return;
      await api.updateDraft(active.id, {
        to: dom.compTo.value,
        cc: dom.compCc.value,
        bcc: dom.compBcc.value,
        subject: dom.compSubject.value,
        body: dom.compBody.value
      });
      await refreshFolders();
      await refreshDraftTabs();
      if (state.activeFolderId === 'f-drafts') await loadThreads({ reset: true });
      dom.compSavedHint.textContent = '방금 저장됨';
      showToast('임시보관함에 저장되었습니다.', 'ok');
    });

    dom.compSendBtn.addEventListener('click', async () => {
      const active = getActiveDraft();
      if (!active) return;
      try {
        await api.updateDraft(active.id, {
          to: dom.compTo.value,
          cc: dom.compCc.value,
          bcc: dom.compBcc.value,
          subject: dom.compSubject.value,
          body: dom.compBody.value
        });
        const res = await api.sendDraft(active.id);
        await afterMessageSent(res);
      } catch (err) {
        showToast(err.message, 'warn');
      }
    });

    // Directory & Global Search
    dom.dirSearchInput.addEventListener('input', () => void renderDirectory());
    dom.dirListHost.addEventListener('click', (ev) => {
      const btn = ev.target.closest('[data-dir-mail]');
      if (!btn) return;
      switchTab('mail');
      void createAndOpenComposeTab('new', { to: btn.dataset.dirMail });
    });

    dom.globalSearchInput.addEventListener('input', () => {
      state.globalSearch.query = dom.globalSearchInput.value;
      void renderGlobalSearch();
    });
    dom.globalSearchChips.addEventListener('click', (ev) => {
      const btn = ev.target.closest('[data-gchip]');
      if (!btn) return;
      state.globalSearch[btn.dataset.gchip] = !state.globalSearch[btn.dataset.gchip];
      btn.classList.toggle('active', state.globalSearch[btn.dataset.gchip]);
      void renderGlobalSearch();
    });
    dom.globalSearchResults.addEventListener('click', async (ev) => {
      const row = ev.target.closest('[data-gsearch-thread]');
      if (!row) return;
      const tid = row.dataset.gsearchThread;
      switchTab('mail');
      state.activeFolderId = 'f-all';
      await refreshFolders();
      await loadThreads({ reset: true });
      if (isListOnlyTreeMode()) await toggleInTreeExpand(tid);
      else await openThread(tid, { autoMarkRead: true, reopenDraftTab: true });
    });

    document.addEventListener('click', (ev) => {
      if (!dom.wsPopover.hidden && !dom.wsPopover.contains(ev.target)) closePopover();
    });
    document.addEventListener('keydown', (ev) => {
      if (ev.key === 'Escape') {
        if (!dom.wsPopover.hidden) closePopover();
        else if (state.composerExpanded) setComposerExpanded(false);
        else if (state.sidebarDrawerOpen) {
          state.sidebarDrawerOpen = false;
          syncSidebarVisibility();
        }
      }
    });

    if (typeof ResizeObserver !== 'undefined') {
      const ro = new ResizeObserver(() => {
        updateBreakpointFromWidth();
        updateJumpPill();
        updateDraftTabOverflow();
      });
      ro.observe(dom.wsShell);
    }
    window.addEventListener('resize', () => {
      updateBreakpointFromWidth();
      updateDraftTabOverflow();
    });
  }

  // ---- Boot ----
  async function boot() {
    state.adapter = await api.getAdapterInfo();
    dom.adapterName.textContent = state.adapter.plugin_name;
    dom.adapterAccount.textContent = state.adapter.account_email;

    bindEvents();
    updateBreakpointFromWidth();
    updateMaximizeIcon();
    syncSidebarVisibility();

    await refreshFolders();
    await refreshDraftTabs(); // Starts collapsed in Stationary Bottom Draft Tab Strip with 2 pre-seeded tabs!
    await loadThreads({ reset: true });

    // Open default rich multi-message thread without clearing unread badge immediately
    await openThread('t-1001', { autoMarkRead: false, reopenDraftTab: false });
  }

  void boot();
})();
