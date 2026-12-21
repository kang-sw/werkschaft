/* Werkschaft Mail Extension Interactive Prototype Controller
 * Talks exclusively to window.WsMailMockApi (decoupled adapter layer).
 * Zero external network calls, zero localStorage/sessionStorage/cookie access.
 */
(function () {
  'use strict';

  const api = window.WsMailMockApi;
  if (!api) {
    throw new Error('WsMailMockApi not loaded');
  }

  // ---- DOM refs ----
  const $ = (id) => document.getElementById(id);
  const dom = {
    simStage: $('simStage'),
    wsShell: $('wsShell'),
    simWidthVal: $('simWidthVal'),
    simBpLabel: $('simBpLabel'),
    adapterName: $('adapterName'),
    adapterAccount: $('adapterAccount'),
    dockComposeBtn: $('dockComposeBtn'),
    aiTrayToggleBtn: $('aiTrayToggleBtn'),
    aiPendingCount: $('aiPendingCount'),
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
    tbRefreshBtn: $('tbRefreshBtn'),

    aiTray: $('aiTray'),
    aiTrayCloseBtn: $('aiTrayCloseBtn'),
    aiTraySummary: $('aiTraySummary'),
    aiTrayBody: $('aiTrayBody'),

    mailWorkspace: $('mailWorkspace'),
    listTableHead: $('listTableHead'),
    mailListScroll: $('mailListScroll'),
    readerPane: $('readerPane'),
    readerTopBar: $('readerTopBar'),
    readerScroll: $('readerScroll'),
    jumpPillBtn: $('jumpPillBtn'),

    dirSearchInput: $('dirSearchInput'),
    dirListHost: $('dirListHost'),
    globalSearchInput: $('globalSearchInput'),
    globalSearchChips: $('globalSearchChips'),
    globalSearchResults: $('globalSearchResults'),

    composerBackdrop: $('composerBackdrop'),
    composerTitle: $('composerTitle'),
    composerAiPill: $('composerAiPill'),
    composerCloseBtn: $('composerCloseBtn'),
    compTo: $('compTo'),
    compCc: $('compCc'),
    compBccRow: $('compBccRow'),
    compBcc: $('compBcc'),
    compSubject: $('compSubject'),
    compAttachRow: $('compAttachRow'),
    compBody: $('compBody'),
    compAddAttachBtn: $('compAddAttachBtn'),
    compToggleBccBtn: $('compToggleBccBtn'),
    compSaveDraftBtn: $('compSaveDraftBtn'),
    compSendBtn: $('compSendBtn'),

    wsPopover: $('wsPopover'),
    toastHost: $('toastHost')
  };

  // ---- Application State (in-memory only) ----
  const state = {
    preset: 'full',          // 'full' | 'drawer820' | 'dock640'
    prevNonFullPreset: 'dock640',
    bp: 'wide',              // 'wide' (>=1050) | 'medium' (700..1049) | 'dock' (<700)
    activeTab: 'mail',       // 'mail' | 'directory' | 'search'
    layout: 'split-right',   // 'list-only' | 'split-right' | 'split-bottom'
    dockPane: 'list',        // 'list' | 'reader' (when bp === 'dock')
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

    aiTrayOpen: true,
    aiHandoffs: [],
    aiProposals: [],

    globalSearch: { query: '', hasAttachment: false, unreadOnly: false, starredOnly: false, aiAllowedOnly: false },

    composer: {
      open: false,
      mode: 'new', // 'new' | 'self' | 'reply' | 'replyAll' | 'forward' | 'aiDraft' | 'editDraft'
      replyThreadId: null,
      draftThreadId: null,
      proposalId: null,
      isSelfMail: false,
      attachments: []
    },

    activePopoverKey: null
  };

  let infiniteObserver = null;
  let toastSeq = 0;

  // ---- SVG Icons ----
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
    arrowLeft: 'M19 12H5 M12 19l-7-7 7-7',
    arrowUp: 'M12 19V5 M5 12l7-7 7 7',
    arrowDown: 'M12 5v14 M19 12l-7 7-7-7',
    maximize: 'M15 3h6v6 M9 21H3v-6 M21 3l-7 7 M3 21l7-7',
    restore: 'M4 14h6v6 M20 10h-6V4 M14 10l7-7 M10 14l-7 7',
    plus: 'M12 5v14 M5 12h14',
    image: 'M3 5h18v14H3z M8.5 10a1.5 1.5 0 1 0 0-3 1.5 1.5 0 0 0 0 3z M21 15l-5-5L5 19'
  };

  function iconHtml(name, cls = 'ico') {
    const d = ICONS[name] || ICONS.folder;
    const extra = name === 'star' ? ' data-star="1"' : '';
    return `<svg class="${cls}" viewBox="0 0 24 24" aria-hidden="true"${extra}><path d="${d}"/></svg>`;
  }

  function esc(str) {
    return String(str ?? '')
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;')
      .replace(/'/g, '&#39;');
  }

  // ---- Date & Size Formatting ----
  const REF_TODAY = new Date('2026-12-21T00:00:00+09:00').getTime();

  function formatListDate(ts) {
    const d = new Date(ts);
    const pad = (n) => String(n).padStart(2, '0');
    if (ts >= REF_TODAY) {
      return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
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

  // ---- Toast ----
  function showToast(text, tone = 'info') {
    toastSeq += 1;
    const el = document.createElement('div');
    el.className = `toast-item ${tone}`;
    el.textContent = text;
    dom.toastHost.appendChild(el);
    window.setTimeout(() => {
      el.style.opacity = '0';
      el.style.transition = 'opacity .2s';
      window.setTimeout(() => el.remove(), 220);
    }, 2600);
  }

  // ---- Responsive Breakpoint Engine ----
  function applyPreset(preset) {
    if (preset !== 'full') {
      state.prevNonFullPreset = preset;
    }
    state.preset = preset;
    dom.simStage.dataset.preset = preset;

    document.querySelectorAll('.sim-btn').forEach((btn) => {
      btn.classList.toggle('active', btn.dataset.preset === preset);
    });

    updateMaximizeIcon();
    // Measure right after layout transition
    requestAnimationFrame(updateBreakpointFromWidth);
    window.setTimeout(updateBreakpointFromWidth, 230);
  }

  function toggleMaximize() {
    if (state.preset === 'full') {
      applyPreset(state.prevNonFullPreset || 'dock640');
    } else {
      applyPreset('full');
    }
  }

  function updateMaximizeIcon() {
    const isMax = state.preset === 'full';
    dom.panelMaximizeBtn.innerHTML = iconHtml(isMax ? 'restore' : 'maximize');
    dom.panelMaximizeBtn.title = isMax ? '이전 카드 크기(640px/820px)로 복원' : '전체폭 3단으로 확대';
  }

  function updateBreakpointFromWidth() {
    const rect = dom.wsShell.getBoundingClientRect();
    const w = Math.round(rect.width);
    let bp = 'wide';
    if (w < 700) bp = 'dock';
    else if (w < 1050) bp = 'medium';

    const bpChanged = bp !== state.bp;
    state.bp = bp;
    dom.wsShell.dataset.bp = bp;

    dom.simWidthVal.textContent = `${w}px`;
    dom.simBpLabel.textContent =
      bp === 'dock' ? '도킹 1단 (<700px)' :
      bp === 'medium' ? '2단 드로어 (700~1049px)' :
      '3단 풀폭 (1050px+)';

    if (bpChanged) {
      state.sidebarDrawerOpen = false;
      if (bp === 'dock') {
        // Auto-collapse AI tray in 640px so reader/list gets full vertical height
        state.aiTrayOpen = false;
        syncAiTrayVisibility();
      }
      syncSidebarVisibility();
      renderMailList();
      renderReaderTopBar();
    }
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

  function setDockPane(pane) {
    state.dockPane = pane;
    dom.mailMain.dataset.dockPane = pane;
    if (pane === 'reader') {
      requestAnimationFrame(updateJumpPill);
    }
  }

  function setLayout(layout) {
    state.layout = layout;
    dom.mailWorkspace.dataset.layout = layout;
    document.querySelectorAll('.view-seg .ibtn').forEach((b) => {
      b.classList.toggle('active', b.dataset.layout === layout);
    });
    renderMailList();
  }

  // ---- Folder Sidebar Rendering ----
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
      html += `<div class="sb-divider"></div>`;
      html += `<div class="sb-section-head"><span>그룹웨어 연동</span><span style="font-weight:600;opacity:.75">어댑터</span></div>`;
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
    if (state.customFoldersExpanded) {
      html += customFolders.map(renderFolderRowHtml).join('');
    }

    html += `<div class="sb-divider"></div>`;
    html += systemFolders.map(renderFolderRowHtml).join('');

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

  // ---- Mail List & Infinite Scroll ----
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

    // Auto-select first thread if current active thread is not in list (only in split/wide)
    if (reset && state.threads.length && !state.threads.some(t => t.id === state.activeThreadId)) {
      await openThread(state.threads[0].id, { autoMarkRead: false, enterDockReader: false });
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
    await new Promise((r) => window.setTimeout(r, 220));
    await loadThreads({ reset: false });
    state.loadingMore = false;
  }

  function isTabularMode() {
    return state.bp !== 'dock' && (state.layout === 'list-only' || state.layout === 'split-bottom');
  }

  function renderMailList() {
    const tabular = isTabularMode();
    dom.listTableHead.hidden = !tabular;

    // Update sort indicators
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
      return;
    }

    const rowsHtml = state.threads.map((t) => {
      const checked = state.selectedIds.has(t.id);
      const selected = t.id === state.activeThreadId;
      const cntBadge = t.messageCount > 1 ? `<span class="thread-cnt num">${t.messageCount}</span>` : '';
      const receiptChip = t.readReceipt
        ? `<span class="mini-chip receipt num" title="${esc(t.readReceipt.details)}">수신확인 ${t.readReceipt.read}/${t.readReceipt.total}</span>`
        : '';
      const draftChip = t.isDraft ? `<span class="mini-chip draft">임시저장</span>` : '';
      const labelChips = (t.labels || []).map(l => `<span class="mini-chip">${esc(l.name)}</span>`).join('');

      if (tabular) {
        return `
          <div class="mail-row-table${t.unread ? ' unread' : ''}${selected ? ' selected' : ''}" data-thread-id="${esc(t.id)}" role="button" tabindex="0">
            <input type="checkbox" class="row-chk" data-chk="${esc(t.id)}" ${checked ? 'checked' : ''} aria-label="메일 선택">
            <button type="button" class="star-btn${t.starred ? ' starred' : ''}" data-star-id="${esc(t.id)}" title="중요 별표">${t.starred ? '★' : '☆'}</button>
            <span title="${t.unread ? '안읽음' : (t.replied ? '답장함' : '읽음')}" style="color:${t.unread ? 'var(--wb-primary)' : 'var(--wb-muted-fg)'};display:inline-flex;justify-content:center">
              ${iconHtml(t.unread ? 'mailClosed' : (t.replied ? 'reply' : 'mailOpen'), 'ico ico-sm')}
            </span>
            <span style="color:var(--wb-muted-fg);display:inline-flex;justify-content:center" title="${t.hasAttachments ? '첨부파일 있음' : ''}">
              ${t.hasAttachments ? iconHtml('paperclip', 'ico ico-sm') : ''}
            </span>
            <div class="cell-sender">
              <span class="cell-sender-name">${esc(t.senderName)}</span>
              ${cntBadge}
            </div>
            <div class="cell-subject">
              ${draftChip}${receiptChip}${labelChips}
              <span class="cell-subj-text">${esc(t.subject)}</span>
              <span class="cell-snippet">— ${esc(t.snippet)}</span>
            </div>
            <div class="date-cell">${formatListDate(t.latestTs)}</div>
            <div class="size-cell">${formatSize(t.sizeKb)}</div>
          </div>
        `;
      }

      // Compact 2-line scan row (Split Right & 640px 1-pane)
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
            <div class="row-subj-line">
              <span class="row-subject">${esc(t.subject)}</span>
            </div>
            <div class="row-snippet">${esc(t.snippet)}</div>
            ${(draftChip || receiptChip || labelChips) ? `<div class="row-badges">${draftChip}${receiptChip}${labelChips}</div>` : ''}
          </div>
          <div class="row-hover-actions" aria-label="빠른 정리">
            <button type="button" class="ibtn" data-quick-read="${esc(t.id)}" title="${t.unread ? '읽음으로 표시' : '안읽음으로 표시'}">
              ${iconHtml(t.unread ? 'mailOpen' : 'mailClosed', 'ico ico-sm')}
            </button>
            <button type="button" class="ibtn" data-star-id="${esc(t.id)}" title="별표 토글">
              ${iconHtml('star', 'ico ico-sm')}
            </button>
            <button type="button" class="ibtn" data-quick-archive="${esc(t.id)}" title="프로젝트/설비검토로 보관">
              ${iconHtml('archive', 'ico ico-sm')}
            </button>
            <button type="button" class="ibtn" data-quick-delete="${esc(t.id)}" title="휴지통으로 삭제">
              ${iconHtml('trash', 'ico ico-sm')}
            </button>
          </div>
        </div>
      `;
    }).join('');

    dom.mailListScroll.innerHTML = rowsHtml + `<div class="list-footer" id="listFooter"></div>`;
    renderListFooter(false);
    bindInfiniteScrollSentinel();
  }

  function renderListFooter(isLoading) {
    const foot = $('listFooter');
    if (!foot) return;
    if (isLoading) {
      foot.innerHTML = `
        <div class="skeleton-row"></div>
        <div class="skeleton-row" style="opacity:.6"></div>
        <span>추가 메일을 불러오는 중...</span>
      `;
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
      (entries) => {
        if (entries.some(e => e.isIntersecting)) {
          void loadMoreThreads();
        }
      },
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

    // Smart read/unread label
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

  function getActionTargetIds() {
    if (state.selectedIds.size > 0) return Array.from(state.selectedIds);
    return state.activeThreadId ? [state.activeThreadId] : [];
  }

  // ---- Thread Reader ----
  async function openThread(threadId, { autoMarkRead = true, enterDockReader = true } = {}) {
    const full = await api.getThread(threadId);
    if (!full) return;

    state.activeThreadId = full.id;
    state.activeThread = full;

    // Default expansion rule: earlier messages collapsed, latest 1-2 expanded
    if (!state.expandedMsgs.has(full.id)) {
      const set = new Set();
      const n = full.messages.length;
      if (n <= 2) {
        full.messages.forEach(m => set.add(m.id));
      } else {
        // Expand latest 2 messages so user immediately sees per-card sticky header handoff!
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

    if (state.bp === 'dock' && enterDockReader) {
      setDockPane('reader');
    } else if (state.bp !== 'dock' && state.layout === 'list-only' && enterDockReader) {
      setLayout('split-right');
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
        <button type="button" class="back-list-btn" id="readerBackBtn" title="목록으로 돌아가기">
          ${iconHtml('arrowLeft', 'ico ico-sm')}
          <span>목록</span>
        </button>
        <h2 class="reader-subject">${esc(t.subject)}</h2>
        <button type="button" class="ibtn" id="readerPrevBtn" ${prev ? '' : 'disabled'} title="이전 메일 (↑)">
          ${iconHtml('arrowUp', 'ico ico-sm')}
        </button>
        <button type="button" class="ibtn" id="readerNextBtn" ${next ? '' : 'disabled'} title="다음 메일 (↓)">
          ${iconHtml('arrowDown', 'ico ico-sm')}
        </button>
        <button type="button" class="ibtn" id="readerMaxBtn" title="${isMax ? '도킹 크기로 복원' : '전체폭 3단으로 확대'}">
          ${iconHtml(isMax ? 'restore' : 'maximize', 'ico ico-sm')}
        </button>
      </div>
      <div class="reader-meta-row">
        <span class="reader-chip">${esc(t.folderName)}</span>
        <span class="reader-chip num">${t.messages.length}개의 메일</span>
        ${labelsHtml}
        ${receiptHtml}
        ${aiWarnHtml}
        <div class="reader-actions-cluster">
          ${t.messages.length > 1 ? `<button type="button" class="btn-tonal btn-sm" id="toggleAllCardsBtn">${allExpanded ? '모두 접기' : '모두 펼치기'}</button>` : ''}
          <button type="button" class="handoff-btn" id="handoffSessionBtn" title="이 메일 스레드를 현재 AI 세션 컨텍스트에 전달">
            ${iconHtml('sparkle', 'ico ico-sm')}
            <span>현재 세션에 넘기기</span>
          </button>
        </div>
      </div>
    `;

    const backBtn = $('readerBackBtn');
    if (backBtn) backBtn.addEventListener('click', () => setDockPane('list'));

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
    if (handoffBtn) {
      handoffBtn.addEventListener('click', async () => {
        const res = await api.handoffToSession(t.id);
        await refreshAiCollaboration();
        state.aiTrayOpen = true;
        syncAiTrayVisibility();
        if (res.handoff.aiExcludedManual) {
          showToast('AI 제외 폴더 메일을 1회 수동으로 현재 세션에 전달했습니다.', 'warn');
        } else {
          showToast(`현재 세션에 스레드를 넘겼습니다 · "${t.subject.slice(0, 26)}..."`, 'ok');
        }
      });
    }
  }

  function renderReader() {
    renderReaderTopBar();
    const t = state.activeThread;
    if (!t) {
      dom.readerScroll.innerHTML = `
        <div class="empty-state">
          ${iconHtml('mailOpen', 'ico ico-lg')}
          <strong>메일을 선택해 내용을 확인하세요</strong>
          <span>목록에서 스레드를 클릭하면 계층형 답장 카드가 표시됩니다.</span>
        </div>
      `;
      dom.jumpPillBtn.hidden = true;
      return;
    }

    const expSet = state.expandedMsgs.get(t.id) || new Set();

    let html = '';

    // Draft continuation banner if viewing a draft in 임시보관함
    if (t.isDraft) {
      html += `
        <div class="blocked-img-banner" style="background:color-mix(in srgb, var(--wb-primary) 13%, var(--wb-well));box-shadow:inset 2.5px 0 0 var(--wb-primary);color:var(--wb-on-now)">
          <span>이 메일은 <strong>임시보관함</strong>에 저장된 초안입니다. 이어서 작성하거나 바로 발송할 수 있습니다.</span>
          <button type="button" class="btn-primary btn-sm" id="continueDraftBtn">계속 작성하기</button>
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
          blockedHtml += `
            <div class="revealed-images-grid">
              ${m.blockedImages.map(img => `
                <figure class="revealed-img-card" style="margin:0">
                  <img src="${img.uri}" alt="${esc(img.label)}">
                  <figcaption>${esc(img.label)}</figcaption>
                </figure>
              `).join('')}
            </div>
          `;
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

      let attachHtml = '';
      if (attCount > 0) {
        attachHtml = `
          <div class="attach-bar">
            ${m.attachments.map(a => {
              const ext = (a.name.split('.').pop() || 'file').slice(0, 4);
              return `
                <button type="button" class="attach-chip" data-download-att="${esc(a.name)}" data-att-size="${formatSize(a.sizeKb)}" title="안전 검사 후 다운로드">
                  <span class="att-ext">${esc(ext)}</span>
                  <span>${esc(a.name)}</span>
                  <span class="att-size num">${formatSize(a.sizeKb)}</span>
                </button>
              `;
            }).join('')}
          </div>
        `;
      }

      return `
        <div class="msg-thread-item" data-depth="${depth}" style="--depth:${depth}">
          <article class="msg-card expanded" data-msg-id="${esc(m.id)}">
            <!-- PER-CARD STICKY HEADER -->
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

    // Quick-Reply Well at bottom of thread
    if (!t.isDraft) {
      const lastMsg = t.messages[t.messages.length - 1];
      html += `
        <div class="quick-reply-card" id="quickReplyCard">
          <textarea id="quickReplyInput" placeholder="${esc(lastMsg.from.name)}님에게 빠른 답장 작성... (Ctrl+Enter 발송)"></textarea>
          <div class="quick-reply-foot">
            <small>수신: ${esc(lastMsg.from.email)}</small>
            <button type="button" class="btn-tonal btn-sm" id="quickReplyExpandBtn">전체 작성기 열기</button>
            <button type="button" class="btn-primary btn-sm" id="quickReplySendBtn">답장 발송</button>
          </div>
        </div>
      `;
    }

    dom.readerScroll.innerHTML = html;

    const contDraft = $('continueDraftBtn');
    if (contDraft && t.draftData) {
      contDraft.addEventListener('click', () => openComposer('editDraft', { thread: t }));
    }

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
          ? (lastMsg.to[0] || 'dh.kim@hanbit-tech.co.kr')
          : lastMsg.from.email;
        const res = await api.sendMessage({
          to: toAddr,
          cc: '',
          bcc: '',
          subject: t.subject.startsWith('Re:') ? t.subject : `Re: ${t.subject}`,
          body,
          replyThreadId: t.id
        });
        await refreshFolders();
        await loadThreads({ reset: true });
        if (res.updatedThreadId) {
          const updated = await api.getThread(res.updatedThreadId);
          state.activeThread = updated;
          const set = state.expandedMsgs.get(updated.id) || new Set();
          set.add(res.message.id);
          state.expandedMsgs.set(updated.id, set);
          renderReader();
          requestAnimationFrame(() => {
            dom.readerScroll.scrollTop = dom.readerScroll.scrollHeight;
            updateJumpPill();
          });
        }
        showToast('답장이 발송되어 스레드에 추가되었습니다.', 'ok');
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
        openComposer('reply', { thread: t, message: t.messages[t.messages.length - 1], initialBody: qrInput.value });
      });
    }

    requestAnimationFrame(updateJumpPill);
  }

  // ---- Floating Jump-to-Bottom / Jump-to-Top Pill ----
  function updateJumpPill() {
    const el = dom.readerScroll;
    if (!state.activeThread || !el) {
      dom.jumpPillBtn.hidden = true;
      return;
    }
    const overflow = el.scrollHeight - el.clientHeight;
    if (overflow < 90) {
      dom.jumpPillBtn.hidden = true;
      return;
    }
    dom.jumpPillBtn.hidden = false;
    const nearBottom = el.scrollTop + el.clientHeight >= el.scrollHeight - 72;
    dom.jumpPillBtn.dataset.dir = nearBottom ? 'top' : 'bottom';
    dom.jumpPillBtn.innerHTML = nearBottom
      ? `<span>↑ 맨 위로</span>`
      : `<span>↓ 최신 답장 / 맨 아래로</span>`;
  }

  // ---- AI Collaboration & Draft Approval Tray ----
  async function refreshAiCollaboration() {
    const data = await api.listAiCollaboration();
    state.aiHandoffs = data.handoffs;
    state.aiProposals = data.proposals;
    renderAiTray();
  }

  function syncAiTrayVisibility() {
    const hasAny = state.aiHandoffs.length > 0 || state.aiProposals.length > 0;
    dom.aiTray.hidden = !state.aiTrayOpen || !hasAny;
    const pendingCnt = state.aiProposals.length;
    dom.aiPendingCount.textContent = String(pendingCnt);
    dom.aiPendingCount.hidden = pendingCnt === 0;
    dom.aiTrayToggleBtn.classList.toggle('has-pending', pendingCnt > 0);
  }

  function renderAiTray() {
    syncAiTrayVisibility();
    const parts = [];

    // Pending AI Draft Proposals
    for (const p of state.aiProposals) {
      parts.push(`
        <article class="proposal-card" data-proposal-id="${esc(p.id)}">
          <div class="proposal-head">
            <strong>AI 답장 초안 승인 대기</strong>
            <span class="proposal-badge">${esc(p.proposerLabel)}</span>
          </div>
          <div class="proposal-meta">
            <strong>제목:</strong> ${esc(p.subject)} · <strong>받는사람:</strong> ${esc(p.to.join(', '))}
          </div>
          <div class="proposal-preview">${esc(p.body)}</div>
          <div class="proposal-actions">
            <button type="button" class="btn-primary btn-sm" data-prop-act="edit-send" data-prop-id="${esc(p.id)}">초안 수정 후 발송</button>
            <button type="button" class="btn-tonal btn-sm" data-prop-act="save-draft" data-prop-id="${esc(p.id)}">임시저장</button>
            <button type="button" class="tb-btn danger" data-prop-act="dismiss" data-prop-id="${esc(p.id)}">폐기</button>
          </div>
        </article>
      `);
    }

    // Handed-off session threads
    for (const h of state.aiHandoffs) {
      parts.push(`
        <div class="handoff-card" data-handoff-id="${esc(h.id)}">
          <div class="handoff-info">
            <div class="handoff-title">${esc(h.subject)}</div>
            <div class="handoff-meta">
              <span>세션 전달됨 · ${esc(h.folderName)}</span>
              ${h.aiExcludedManual ? `<span class="manual-handoff-badge">AI 자동 읽기 제외 폴더 · 1회 수동 전달</span>` : ''}
            </div>
          </div>
          <button type="button" class="btn-tonal btn-sm" data-ho-draft="${esc(h.threadId)}">AI 답장 초안 생성 (데모)</button>
          <button type="button" class="ibtn" data-ho-dismiss="${esc(h.id)}" title="전달 카드 닫기">
            <svg class="ico ico-sm" viewBox="0 0 24 24"><path d="M18 6L6 18 M6 6l12 12"/></svg>
          </button>
        </div>
      `);
    }

    if (!parts.length) {
      dom.aiTrayBody.innerHTML = `<div style="font-size:12px;color:var(--wb-muted-fg);padding:6px 4px">전달된 스레드나 대기 중인 AI 초안이 없습니다. 스레드 상단의 '현재 세션에 넘기기'를 눌러 시작하세요.</div>`;
    } else {
      dom.aiTrayBody.innerHTML = parts.join('');
    }
  }

  // ---- Composer ----
  function openComposer(mode, ctx = {}) {
    state.composer = {
      open: true,
      mode,
      replyThreadId: null,
      draftThreadId: null,
      proposalId: null,
      isSelfMail: mode === 'self',
      attachments: []
    };

    let title = '새 메일 쓰기';
    let to = '';
    let cc = '';
    let bcc = '';
    let subject = '';
    let body = '';
    let showAiPill = false;

    if (mode === 'self') {
      title = '내게 쓰기 · 빠른 메모';
      to = api.selfUser.email;
      subject = '[내게쓰기] ';
      state.composer.attachments = [{ name: '현장메모_빠른첨부.txt', sizeKb: 4 }];
    } else if (mode === 'new' && ctx.to) {
      to = ctx.to;
    } else if (mode === 'reply' && ctx.thread) {
      const m = ctx.message || ctx.thread.messages[ctx.thread.messages.length - 1];
      title = '답장 쓰기';
      to = m.from.email === api.selfUser.email ? (m.to[0] || '') : m.from.email;
      subject = ctx.thread.subject.startsWith('Re:') ? ctx.thread.subject : `Re: ${ctx.thread.subject}`;
      body = ctx.initialBody || `\n\n--- 원본 메일 (${m.from.name}, ${formatFullDate(m.ts)}) ---\n${m.snippet}`;
      state.composer.replyThreadId = ctx.thread.id;
    } else if (mode === 'replyAll' && ctx.thread) {
      const m = ctx.message || ctx.thread.messages[ctx.thread.messages.length - 1];
      title = '전체답장 쓰기';
      const extractEmail = (s) => {
        const match = String(s).match(/<([^>]+)>/);
        return match ? match[1] : String(s).trim();
      };
      const toSet = new Set([m.from.email, ...(m.to || []).map(extractEmail)].filter(e => e && e !== api.selfUser.email));
      const ccSet = new Set((m.cc || []).map(extractEmail).filter(e => e && e !== api.selfUser.email && !toSet.has(e)));
      to = Array.from(toSet).join(', ');
      cc = Array.from(ccSet).join(', ');
      subject = ctx.thread.subject.startsWith('Re:') ? ctx.thread.subject : `Re: ${ctx.thread.subject}`;
      body = `\n\n--- 원본 메일 (${m.from.name}, ${formatFullDate(m.ts)}) ---\n${m.snippet}`;
      state.composer.replyThreadId = ctx.thread.id;
    } else if (mode === 'forward' && ctx.thread) {
      const m = ctx.message || ctx.thread.messages[ctx.thread.messages.length - 1];
      title = '메일 전달';
      subject = ctx.thread.subject.startsWith('Fwd:') ? ctx.thread.subject : `Fwd: ${ctx.thread.subject}`;
      body = `\n\n---------- 전달된 메일 ----------\n보낸사람: ${m.from.name} <${m.from.email}>\n시각: ${formatFullDate(m.ts)}\n제목: ${ctx.thread.subject}\n\n${m.snippet}`;
      if (m.attachments && m.attachments.length) {
        state.composer.attachments = m.attachments.map(a => ({ name: a.name, sizeKb: a.sizeKb }));
      }
    } else if (mode === 'aiDraft' && ctx.proposal) {
      title = 'AI 초안 확인 및 발송';
      to = ctx.proposal.to.join(', ');
      cc = (ctx.proposal.cc || []).join(', ');
      bcc = (ctx.proposal.bcc || []).join(', ');
      subject = ctx.proposal.subject;
      body = ctx.proposal.body;
      showAiPill = true;
      state.composer.replyThreadId = ctx.proposal.threadId;
      state.composer.proposalId = ctx.proposal.id;
    } else if (mode === 'editDraft' && ctx.thread && ctx.thread.draftData) {
      title = '임시저장 메일 계속 작성';
      to = ctx.thread.draftData.to;
      cc = ctx.thread.draftData.cc;
      bcc = ctx.thread.draftData.bcc;
      subject = ctx.thread.draftData.subject;
      body = ctx.thread.draftData.body;
      state.composer.draftThreadId = ctx.thread.id;
    }

    dom.composerTitle.textContent = title;
    dom.composerAiPill.hidden = !showAiPill;
    dom.compTo.value = to;
    dom.compCc.value = cc;
    dom.compBcc.value = bcc;
    dom.compBccRow.hidden = !bcc;
    dom.compSubject.value = subject;
    dom.compBody.value = body;
    renderComposerAttachments();

    dom.composerBackdrop.hidden = false;
    if (!to) dom.compTo.focus();
    else if (!subject || subject === '[내게쓰기] ') dom.compSubject.focus();
    else dom.compBody.focus();
  }

  function closeComposer() {
    state.composer.open = false;
    dom.composerBackdrop.hidden = true;
  }

  function renderComposerAttachments() {
    if (!state.composer.attachments.length) {
      dom.compAttachRow.innerHTML = '';
      return;
    }
    dom.compAttachRow.innerHTML = state.composer.attachments.map((a, i) => `
      <span class="comp-att-pill">
        ${iconHtml('paperclip', 'ico ico-sm')}
        <span>${esc(a.name)}</span>
        <span class="num" style="color:var(--wb-muted-fg)">${formatSize(a.sizeKb)}</span>
        <button type="button" data-rm-att="${i}" title="첨부 제거">×</button>
      </span>
    `).join('');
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
    if (left + popRect.width > window.innerWidth - 10) {
      left = Math.max(10, window.innerWidth - popRect.width - 10);
    }
    if (top + popRect.height > window.innerHeight - 10) {
      top = Math.max(10, r.top - popRect.height - 5);
    }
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
          제외된 메일함(예: 보낸승인메일함·스팸메일함)은 AI가 자동으로 읽지 않으며, 사용자가 <strong>현재 세션에 넘기기</strong>를 누를 때만 1회 수동 공유됩니다.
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

  // ---- Directory & Global Search Tabs ----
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
    const q = dom.dirSearchInput.value || '';
    const people = await api.listDirectory(q);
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
      html += `<div class="dept-group"><h4>${esc(dept)} (${members.length})</h4>`;
      html += members.map(m => `
        <div class="person-row">
          <span class="avatar-dot">${esc(m.initials)}</span>
          <div class="person-info">
            <strong>${esc(m.name)} ${esc(m.title)}</strong>
            <small>${esc(m.email)} · 내선 ${esc(m.ext)}</small>
          </div>
          <button type="button" class="btn-tonal btn-sm" data-dir-mail="${esc(m.email)}">메일 쓰기</button>
        </div>
      `).join('');
      html += `</div>`;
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
      dom.globalSearchResults.innerHTML = `<div class="empty-state"><strong>검색 결과가 없습니다</strong><span>다른 키워드나 필터를 선택해 보세요.</span></div>`;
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
    // Viewport presets
    document.querySelectorAll('.sim-btn').forEach((btn) => {
      btn.addEventListener('click', () => {
        applyPreset(btn.dataset.preset);
        if (btn.dataset.preset === 'dock640') {
          setDockPane('list');
        }
      });
    });

    dom.panelMaximizeBtn.addEventListener('click', toggleMaximize);

    // Rail / header tabs
    document.querySelectorAll('[data-tab]').forEach((btn) => {
      btn.addEventListener('click', () => switchTab(btn.dataset.tab));
    });

    // AI Tray toggle
    dom.aiTrayToggleBtn.addEventListener('click', () => {
      state.aiTrayOpen = !state.aiTrayOpen;
      const hasAny = state.aiHandoffs.length > 0 || state.aiProposals.length > 0;
      if (state.aiTrayOpen && !hasAny) {
        showToast('현재 전달된 AI 협업 항목이 없습니다. 스레드에서 "현재 세션에 넘기기"를 눌러보세요.');
        state.aiTrayOpen = false;
      }
      syncAiTrayVisibility();
    });

    dom.aiTrayCloseBtn.addEventListener('click', () => {
      state.aiTrayOpen = false;
      syncAiTrayVisibility();
    });

    // AI Tray actions
    dom.aiTrayBody.addEventListener('click', async (ev) => {
      const propBtn = ev.target.closest('[data-prop-act]');
      if (propBtn) {
        const act = propBtn.dataset.propAct;
        const pid = propBtn.dataset.propId;
        const prop = state.aiProposals.find(p => p.id === pid);
        if (!prop) return;

        if (act === 'edit-send') {
          openComposer('aiDraft', { proposal: prop });
        } else if (act === 'save-draft') {
          await api.saveDraft({
            to: prop.to.join(', '),
            cc: (prop.cc || []).join(', '),
            bcc: '',
            subject: prop.subject,
            body: prop.body,
            proposalId: prop.id
          });
          await refreshFolders();
          await refreshAiCollaboration();
          if (state.activeFolderId === 'f-drafts') await loadThreads({ reset: true });
          showToast('AI 초안을 임시보관함에 저장했습니다.', 'ok');
        } else if (act === 'dismiss') {
          await api.dismissProposal(prop.id);
          await refreshAiCollaboration();
          showToast('AI 초안을 폐기했습니다.');
        }
        return;
      }

      const draftBtn = ev.target.closest('[data-ho-draft]');
      if (draftBtn) {
        const tid = draftBtn.dataset.hoDraft;
        await api.requestAiDraft(tid);
        await refreshAiCollaboration();
        showToast('AI 답장 초안이 생성되었습니다. 확인 후 직접 발송하세요.', 'ok');
        return;
      }

      const hoClose = ev.target.closest('[data-ho-dismiss]');
      if (hoClose) {
        await api.dismissHandoff(hoClose.dataset.hoDismiss);
        await refreshAiCollaboration();
      }
    });

    // Sidebar & dock compose CTAs
    dom.composeBtn.addEventListener('click', () => openComposer('new'));
    dom.dockComposeBtn.addEventListener('click', () => openComposer('new'));
    dom.selfComposeBtn.addEventListener('click', () => openComposer('self'));

    // Sidebar toggle / scrim / folder dropdown
    const toggleSidebar = () => {
      if (state.bp === 'wide') {
        state.sidebarCollapsedWide = !state.sidebarCollapsedWide;
      } else {
        state.sidebarDrawerOpen = !state.sidebarDrawerOpen;
      }
      syncSidebarVisibility();
    };
    dom.sidebarToggleBtn.addEventListener('click', toggleSidebar);
    dom.folderDropdownBtn.addEventListener('click', () => {
      if (state.bp !== 'wide') {
        state.sidebarDrawerOpen = true;
        syncSidebarVisibility();
      } else {
        toggleSidebar();
      }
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
        if (state.bp === 'dock') setDockPane('list');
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
        if (fid === 'f-self') {
          openComposer('self');
        } else if (fid === 'f-sent') {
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

    // Header AI badge click -> same popover
    dom.headerAiBadgeBtn.addEventListener('click', (ev) => {
      ev.stopPropagation();
      openAiPermPopover(state.activeFolderId, dom.headerAiBadgeBtn);
    });

    // Mark all read
    dom.markAllReadBtn.addEventListener('click', async () => {
      const res = await api.markAllRead(state.activeFolderId);
      await refreshFolders();
      await loadThreads({ reset: true });
      showToast(res.changed ? `${res.changed}건의 메일을 읽음 처리했습니다.` : '안읽은 메일이 없습니다.');
    });

    // Quick search live filter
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

    // Advanced search popover
    dom.advSearchBtn.addEventListener('click', (ev) => {
      ev.stopPropagation();
      const adv = state.advanced;
      const html = `
        <div class="pop-label">상세 메일 검색</div>
        <form class="pop-form" id="advSearchForm">
          <div class="pop-field">
            <label for="advSender">보낸사람</label>
            <input type="text" id="advSender" value="${esc(adv.sender)}" placeholder="이름 또는 이메일">
          </div>
          <div class="pop-field">
            <label for="advSubject">제목 포함</label>
            <input type="text" id="advSubject" value="${esc(adv.subject)}" placeholder="키워드 입력">
          </div>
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

    // Select all checkbox & dropdown menu
    dom.selectAllCheckbox.addEventListener('change', () => {
      if (dom.selectAllCheckbox.checked) {
        state.threads.forEach(t => state.selectedIds.add(t.id));
      } else {
        state.selectedIds.clear();
      }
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

    // Toolbar bulk actions
    dom.tbDeleteBtn.addEventListener('click', async () => {
      const ids = getActionTargetIds();
      if (!ids.length) return;
      const res = await api.deleteThreads(ids, state.activeFolderId);
      await refreshFolders();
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
      await refreshFolders();
      await loadThreads({ reset: true });
      showToast(`${ids.length}건을 스팸메일함으로 신고했습니다.`, 'warn');
    });

    const openReplyMode = async (mode) => {
      const tid = state.selectedIds.size === 1 ? Array.from(state.selectedIds)[0] : state.activeThreadId;
      if (!tid) return;
      const full = state.activeThread && state.activeThread.id === tid ? state.activeThread : await api.getThread(tid);
      if (full) openComposer(mode, { thread: full });
    };
    dom.tbReplyBtn.addEventListener('click', () => openReplyMode('reply'));
    dom.tbReplyAllBtn.addEventListener('click', () => openReplyMode('replyAll'));
    dom.tbForwardBtn.addEventListener('click', () => openReplyMode('forward'));

    // Move folder popover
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
      const anyUnstarred = ids.some(id => {
        const t = state.threads.find(x => x.id === id);
        return t && !t.starred;
      });
      await api.setStar(ids, anyUnstarred);
      await refreshFolders();
      await loadThreads({ reset: true });
      showToast(`${ids.length}건의 별표를 ${anyUnstarred ? '설정' : '해제'}했습니다.`);
    });

    // More actions popover
    dom.tbMoreBtn.addEventListener('click', (ev) => {
      ev.stopPropagation();
      const html = `
        <div class="pop-label">추가 기능</div>
        <button type="button" class="pop-item" data-more="archive">프로젝트/설비검토로 보관</button>
        <button type="button" class="pop-item" data-more="handoff">현재 세션에 넘기기 (AI)</button>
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
          } else if (act === 'handoff') {
            const tid = getActionTargetIds()[0];
            if (!tid) return;
            await api.handoffToSession(tid);
            await refreshAiCollaboration();
            state.aiTrayOpen = true;
            syncAiTrayVisibility();
            showToast('선택한 메일을 현재 세션에 전달했습니다.', 'ok');
          } else if (act === 'unread-only') {
            state.filterUnread = !state.filterUnread;
            await loadThreads({ reset: true });
          }
        });
      });
    });

    // Refresh button
    dom.tbRefreshBtn.addEventListener('click', async () => {
      dom.tbRefreshBtn.classList.remove('spin-once');
      void dom.tbRefreshBtn.offsetWidth;
      dom.tbRefreshBtn.classList.add('spin-once');
      await refreshFolders();
      await loadThreads({ reset: true });
      showToast('최신 메일 동기화 완료 · 어댑터 정상', 'ok');
    });

    // Split view 3-button toggle
    document.querySelectorAll('.view-seg .ibtn').forEach((btn) => {
      btn.addEventListener('click', () => setLayout(btn.dataset.layout));
    });

    // Column sorting in tabular mode
    dom.listTableHead.addEventListener('click', async (ev) => {
      const btn = ev.target.closest('.sort-btn');
      if (!btn) return;
      const col = btn.dataset.sort;
      if (state.sortBy === col) {
        state.sortDir = state.sortDir === 'desc' ? 'asc' : 'desc';
      } else {
        state.sortBy = col;
        state.sortDir = col === 'date' || col === 'size' ? 'desc' : 'asc';
      }
      await loadThreads({ reset: true });
    });

    // Mail list delegation + scroll fallback for infinite scroll
    dom.mailListScroll.addEventListener('click', async (ev) => {
      const chk = ev.target.closest('.row-chk');
      if (chk) {
        ev.stopPropagation();
        const id = chk.dataset.chk;
        if (chk.checked) state.selectedIds.add(id);
        else state.selectedIds.delete(id);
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
        const id = qArch.dataset.quickArchive;
        await api.moveThreads([id], 'f-proj');
        await refreshFolders();
        await loadThreads({ reset: true });
        showToast('★ 프로젝트/설비검토로 분류했습니다.', 'ok');
        return;
      }

      const qDel = ev.target.closest('[data-quick-delete]');
      if (qDel) {
        ev.stopPropagation();
        const id = qDel.dataset.quickDelete;
        await api.deleteThreads([id], state.activeFolderId);
        await refreshFolders();
        await loadThreads({ reset: true });
        showToast('휴지통으로 이동했습니다.');
        return;
      }

      const rowEl = ev.target.closest('[data-thread-id]');
      if (rowEl) {
        await openThread(rowEl.dataset.threadId, { autoMarkRead: true, enterDockReader: true });
      }
    });

    dom.mailListScroll.addEventListener('keydown', async (ev) => {
      if (ev.key !== 'Enter' && ev.key !== ' ') return;
      const rowEl = ev.target.closest('[data-thread-id]');
      if (!rowEl || ev.target.closest('button, input')) return;
      ev.preventDefault();
      await openThread(rowEl.dataset.threadId, { autoMarkRead: true, enterDockReader: true });
    });

    dom.mailListScroll.addEventListener('scroll', () => {
      if (!state.hasMore || state.loadingMore) return;
      const el = dom.mailListScroll;
      if (el.scrollTop + el.clientHeight >= el.scrollHeight - 90) {
        void loadMoreThreads();
      }
    });

    // Reader delegation (card toggle, rcpt details, blocked images, quotes, attachments, message actions)
    dom.readerScroll.addEventListener('click', (ev) => {
      const toggleMsg = ev.target.closest('[data-toggle-msg]');
      if (toggleMsg && state.activeThread) {
        const mid = toggleMsg.dataset.toggleMsg;
        const set = state.expandedMsgs.get(state.activeThread.id) || new Set();
        if (set.has(mid)) set.delete(mid);
        else set.add(mid);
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
        const mid = msgAct.dataset.msgId;
        const m = state.activeThread.messages.find(x => x.id === mid);
        openComposer(msgAct.dataset.msgAction, { thread: state.activeThread, message: m });
      }
    });

    // Reader scroll -> update floating Jump-to-Bottom / Jump-to-Top pill
    dom.readerScroll.addEventListener('scroll', updateJumpPill, { passive: true });

    dom.jumpPillBtn.addEventListener('click', () => {
      if (dom.jumpPillBtn.dataset.dir === 'top') {
        dom.readerScroll.scrollTo({ top: 0, behavior: 'smooth' });
      } else {
        dom.readerScroll.scrollTo({ top: dom.readerScroll.scrollHeight, behavior: 'smooth' });
      }
    });

    // Composer events
    dom.composerCloseBtn.addEventListener('click', closeComposer);
    dom.composerBackdrop.addEventListener('click', (ev) => {
      if (ev.target === dom.composerBackdrop) closeComposer();
    });
    dom.compToggleBccBtn.addEventListener('click', () => {
      dom.compBccRow.hidden = !dom.compBccRow.hidden;
      if (!dom.compBccRow.hidden) dom.compBcc.focus();
    });
    dom.compAddAttachBtn.addEventListener('click', () => {
      const sampleNames = [
        { name: '현장점검_체크시트_v3.xlsx', sizeKb: 184 },
        { name: 'B라인_제어반_결선도.pdf', sizeKb: 642 },
        { name: '안전교육_이수증_사본.pdf', sizeKb: 310 }
      ];
      const next = sampleNames[state.composer.attachments.length % sampleNames.length];
      state.composer.attachments.push({ ...next });
      renderComposerAttachments();
    });
    dom.compAttachRow.addEventListener('click', (ev) => {
      const rm = ev.target.closest('[data-rm-att]');
      if (!rm) return;
      state.composer.attachments.splice(Number(rm.dataset.rmAtt), 1);
      renderComposerAttachments();
    });

    dom.compSaveDraftBtn.addEventListener('click', async () => {
      const res = await api.saveDraft({
        draftThreadId: state.composer.draftThreadId,
        to: dom.compTo.value,
        cc: dom.compCc.value,
        bcc: dom.compBcc.value,
        subject: dom.compSubject.value,
        body: dom.compBody.value,
        attachments: [...state.composer.attachments],
        proposalId: state.composer.proposalId
      });
      state.composer.draftThreadId = res.thread.id;
      await refreshFolders();
      await refreshAiCollaboration();
      if (state.activeFolderId === 'f-drafts') await loadThreads({ reset: true });
      closeComposer();
      showToast('임시보관함에 저장되었습니다.', 'ok');
    });

    dom.compSendBtn.addEventListener('click', async () => {
      try {
        const res = await api.sendMessage({
          to: dom.compTo.value,
          cc: dom.compCc.value,
          bcc: dom.compBcc.value,
          subject: dom.compSubject.value,
          body: dom.compBody.value,
          attachments: [...state.composer.attachments],
          replyThreadId: state.composer.replyThreadId,
          draftThreadId: state.composer.draftThreadId,
          proposalId: state.composer.proposalId,
          isSelfMail: state.composer.isSelfMail
        });
        closeComposer();
        await refreshFolders();
        await refreshAiCollaboration();
        await loadThreads({ reset: true });

        if (res.updatedThreadId) {
          const updated = await api.getThread(res.updatedThreadId);
          state.activeThreadId = updated.id;
          state.activeThread = updated;
          const set = state.expandedMsgs.get(updated.id) || new Set();
          set.add(res.message.id);
          state.expandedMsgs.set(updated.id, set);
          renderReader();
          requestAnimationFrame(() => {
            dom.readerScroll.scrollTop = dom.readerScroll.scrollHeight;
            updateJumpPill();
          });
          showToast('답장을 발송했습니다 (보낸메일함 저장 · 스레드 반영 완료).', 'ok');
        } else {
          showToast(state.composer.isSelfMail ? '내게쓴메일함에 저장되었습니다.' : '메일을 발송했습니다 (보낸메일함 저장 완료).', 'ok');
        }
      } catch (err) {
        showToast(err.message, 'warn');
      }
    });

    // Directory tab events
    dom.dirSearchInput.addEventListener('input', () => void renderDirectory());
    dom.dirListHost.addEventListener('click', (ev) => {
      const btn = ev.target.closest('[data-dir-mail]');
      if (!btn) return;
      switchTab('mail');
      openComposer('new', { to: btn.dataset.dirMail });
    });

    // Global Search tab events
    dom.globalSearchInput.addEventListener('input', () => {
      state.globalSearch.query = dom.globalSearchInput.value;
      void renderGlobalSearch();
    });
    dom.globalSearchChips.addEventListener('click', (ev) => {
      const btn = ev.target.closest('[data-gchip]');
      if (!btn) return;
      const key = btn.dataset.gchip;
      state.globalSearch[key] = !state.globalSearch[key];
      btn.classList.toggle('active', state.globalSearch[key]);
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
      await openThread(tid, { autoMarkRead: true, enterDockReader: true });
    });

    // Global click-outside & Escape close for popovers/composer
    document.addEventListener('click', (ev) => {
      if (!dom.wsPopover.hidden && !dom.wsPopover.contains(ev.target)) {
        closePopover();
      }
    });
    document.addEventListener('keydown', (ev) => {
      if (ev.key === 'Escape') {
        if (!dom.wsPopover.hidden) closePopover();
        else if (state.composer.open) closeComposer();
        else if (state.sidebarDrawerOpen) {
          state.sidebarDrawerOpen = false;
          syncSidebarVisibility();
        }
      }
    });

    // ResizeObserver on .ws-shell for accurate live breakpoint & width pill
    if (typeof ResizeObserver !== 'undefined') {
      const ro = new ResizeObserver(() => {
        updateBreakpointFromWidth();
        updateJumpPill();
      });
      ro.observe(dom.wsShell);
    }
    window.addEventListener('resize', updateBreakpointFromWidth);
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
    await refreshAiCollaboration();
    await loadThreads({ reset: true });

    // Open default rich multi-message thread without marking it unread->read immediately so unread badge stays visible on first glance
    await openThread('t-1001', { autoMarkRead: false, enterDockReader: false });
  }

  void boot();
})();
