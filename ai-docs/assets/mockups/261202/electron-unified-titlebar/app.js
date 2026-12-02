(() => {
  'use strict';

  const state = {
    view: 'after',      // 'after' | 'compare'
    os: 'win',          // 'win' | 'linux' | 'web'
    opt: 'A',           // 'A' | 'B'
    width: 1280,        // 1680 | 1280 | 960 | 800
    theme: 'dark',      // 'dark' | 'light'
    showDrag: false,
    surface: 'shell',   // 'shell' | 'fallback'
    menuOpenFor: null,  // frame id ('after' | 'before' | null)
    activeSub: 'Connection',
    railOpen: false,
    activeTab: 'convo',
  };

  const MENU_DATA = [
    {
      id: 'File',
      label: 'File',
      items: [
        { label: 'New Window', kbd: 'Ctrl+Shift+N' },
        { label: 'Close Window', kbd: 'Ctrl+W' },
        { sep: true },
        { label: 'Exit', kbd: 'Alt+F4' },
      ],
    },
    {
      id: 'Edit',
      label: 'Edit',
      items: [
        { label: 'Undo', kbd: 'Ctrl+Z' },
        { label: 'Redo', kbd: 'Ctrl+Y' },
        { sep: true },
        { label: 'Cut', kbd: 'Ctrl+X' },
        { label: 'Copy', kbd: 'Ctrl+C' },
        { label: 'Paste', kbd: 'Ctrl+V' },
        { label: 'Select All', kbd: 'Ctrl+A' },
      ],
    },
    {
      id: 'Window',
      label: 'Window',
      items: [
        { label: 'Minimize', kbd: 'Ctrl+M' },
        { label: 'Maximize / Restore', kbd: '' },
        { label: 'Toggle Always on Top', kbd: '' },
      ],
    },
    {
      id: 'Connection',
      label: 'Connection',
      dot: true,
      items: [
        { label: 'Retry', kbd: 'Ctrl+R' },
        { label: 'Replace daemon (same core)', kbd: '' },
        { label: 'Copy Browser Login Link to Clipboard', kbd: '' },
        { sep: true },
        { label: 'Restart to Update (v0.54.2)', kbd: '', hi: true },
      ],
    },
    {
      id: 'View',
      label: 'View',
      items: [
        { label: 'Open Developer Tools', kbd: 'Ctrl+Shift+I' },
        { label: 'Toggle DevTools', kbd: 'F12' },
        { sep: true },
        { label: 'Actual Size', kbd: 'Ctrl+0' },
        { label: 'Zoom In', kbd: 'Ctrl+=' },
        { label: 'Zoom Out', kbd: 'Ctrl+-' },
      ],
    },
    {
      id: 'Help',
      label: 'Help',
      items: [
        { label: 'Werkschaft Documentation', kbd: '' },
        { label: 'About Werkschaft', kbd: '' },
      ],
    },
  ];

  // Inline SVG helper
  const LOGO_SVG = `<svg width="16" height="16" viewBox="0 0 24 24" aria-hidden="true">
    <rect x="1.5" y="1.5" width="21" height="21" rx="6" fill="#202534"/>
    <path d="M12 4.2a2.2 2.2 0 1 1 0 4.4 2.2 2.2 0 0 1 0-4.4Z" fill="#f5f5f2"/>
    <circle cx="12" cy="6.4" r="1" fill="#e2492f"/>
    <path d="M7.2 10.2h9.6l1.3 2.4H5.9l1.3-2.4Z" fill="#e2492f"/>
    <path d="M8.1 12.8h7.8l-.8 4.4-3.1 1.6-3.1-1.6-.8-4.4Z" fill="#f0a818"/>
    <circle cx="7.4" cy="18.2" r="2.1" fill="none" stroke="#f5f5f2" stroke-width="1.6"/>
    <circle cx="16.6" cy="18.2" r="2.1" fill="none" stroke="#f5f5f2" stroke-width="1.6"/>
  </svg>`;

  const IC = {
    menu: `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round"><path d="M2.5 4h11M2.5 8h11M2.5 12h11"/></svg>`,
    chevDown: `<svg class="chev" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="m4.5 6 3.5 3.5L11.5 6"/></svg>`,
    chevRight: `<svg class="am-chev" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="m6 4.5 3.5 3.5L6 11.5"/></svg>`,
    panelLeft: `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><rect x="2" y="2.5" width="12" height="11" rx="2"/><path d="M6 2.5v11"/></svg>`,
    pencil: `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M11.2 2.6a1.4 1.4 0 0 1 2 2L5.6 12.2l-2.8.8.8-2.8 7.6-7.6Z"/></svg>`,
    branch: `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><circle cx="4.5" cy="3.5" r="1.5"/><circle cx="4.5" cy="12.5" r="1.5"/><circle cx="11.5" cy="5.5" r="1.5"/><path d="M4.5 5v6M11.5 7c0 2.5-7 1.5-7 4"/></svg>`,
    ask: `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><circle cx="8" cy="8" r="6"/><path d="M6.4 6.2a1.7 1.7 0 0 1 3.2.8c0 1-1.6 1.3-1.6 2.3"/><circle cx="8" cy="11.6" r=".5" fill="currentColor"/></svg>`,
    search: `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round"><circle cx="7" cy="7" r="4.5"/><path d="m10.5 10.5 3 3"/></svg>`,
    plus: `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"><path d="M8 3.2v9.6M3.2 8h9.6"/></svg>`,
    chat: `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M3 3.5h10v7.5H6.5L3.5 13v-2H3z"/></svg>`,
    folder: `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M2 4.2h4.2l1.4 1.4H14v6.7H2z"/></svg>`,
    term: `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><rect x="2" y="3" width="12" height="10" rx="2"/><path d="m5 6.5 2 1.8-2 1.8M8.5 10.2h2.5"/></svg>`,
    home: `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M2.5 7.5 8 2.8l5.5 4.7V13.5h-3.8V9.8H6.3v3.7H2.5z"/></svg>`,
    memo: `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M10.5 2.5H4a1.5 1.5 0 0 0-1.5 1.5v8A1.5 1.5 0 0 0 4 13.5h8a1.5 1.5 0 0 0 1.5-1.5V5.5L10.5 2.5Z"/><path d="M10.5 2.5v3h3"/></svg>`,
    gear: `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><circle cx="8" cy="8" r="2.2"/><path d="M8 2.2v1.3M8 12.5v1.3M2.2 8h1.3M12.5 8h1.3M3.9 3.9l.9.9M11.2 11.2l.9.9M12.1 3.9l-.9.9M4.8 11.2l-.9.9"/></svg>`,
    layers: `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="m8 2.5 5.5 2.8L8 8.1 2.5 5.3zM2.5 8.2 8 11l5.5-2.8M2.5 11.1 8 13.9l5.5-2.8"/></svg>`,
  };

  function renderWinCaps(withSnapTooltip) {
    return `
      <div class="win-caps nodrag-zone" aria-label="Window controls (titleBarOverlay)">
        <button type="button" class="cap-btn min" title="Minimize" data-win-cap="Minimize">
          <svg viewBox="0 0 10 10"><path d="M0 5.5h10"/></svg>
        </button>
        <button type="button" class="cap-btn max" title="Maximize / Restore" data-win-cap="Maximize">
          <svg viewBox="0 0 10 10"><rect x=".5" y=".5" width="9" height="9"/></svg>
          ${withSnapTooltip ? `
            <div class="snap-flyout" role="tooltip">
              <div class="snap-title"><span>Windows 11 Snap Layouts</span><span class="snap-tag">titleBarOverlay</span></div>
              <div class="snap-grid">
                <div class="snap-lay l1"><i></i><i></i></div>
                <div class="snap-lay l2"><i></i><i></i></div>
                <div class="snap-lay l3"><i></i><i></i><i></i></div>
              </div>
            </div>` : ''}
        </button>
        <button type="button" class="cap-btn close" title="Close" data-win-cap="Close">
          <svg viewBox="0 0 10 10"><path d="M0 0l10 10M10 0L0 10"/></svg>
        </button>
      </div>`;
  }

  function renderLinuxCaps() {
    return `
      <div class="linux-caps nodrag-zone" aria-label="Custom Linux CSD window controls">
        <button type="button" class="lcap-btn" title="Minimize (Linux 커스텀 HTML)" data-win-cap="Minimize">
          <svg viewBox="0 0 10 10"><path d="M1.5 5.5h7"/></svg>
        </button>
        <button type="button" class="lcap-btn" title="Maximize (Linux 커스텀 HTML)" data-win-cap="Maximize">
          <svg viewBox="0 0 10 10"><rect x="1.8" y="1.8" width="6.4" height="6.4" rx="1"/></svg>
        </button>
        <button type="button" class="lcap-btn close" title="Close (Linux 커스텀 HTML)" data-win-cap="Close">
          <svg viewBox="0 0 10 10"><path d="M2 2l6 6M8 2L2 8"/></svg>
        </button>
      </div>`;
  }

  function renderMenuPopup(frameId) {
    if (state.menuOpenFor !== frameId) return '';
    return `
      <div class="app-menu-pop nodrag-zone" role="menu" aria-label="Application Menu">
        ${MENU_DATA.map((cat) => {
          const isAct = state.activeSub === cat.id;
          return `
            <div class="am-row ${isAct ? 'is-active' : ''}" data-am-cat="${cat.id}" role="menuitem" tabindex="0">
              <span class="am-l">
                <span>${cat.label}</span>
                ${cat.dot ? '<span class="am-dot" title="Connected"></span>' : ''}
              </span>
              ${IC.chevRight}
              <div class="am-sub" role="menu">
                ${cat.items.map((it) => it.sep ? '<div class="am-sep"></div>' : `
                  <button type="button" class="am-sub-item ${it.hi ? 'is-hi' : ''}" data-am-act="${cat.id} → ${it.label}">
                    <span>${it.label}</span>
                    ${it.kbd ? `<span class="am-kbd">${it.kbd}</span>` : ''}
                  </button>`).join('')}
              </div>
            </div>`;
        }).join('')}
      </div>`;
  }

  function renderLeftAppControls(kind, frameId) {
    // kind: 'after' | 'before'
    const isDesktop = state.os !== 'web';
    const isDocked = state.width >= 1600;
    const isOpen = state.menuOpenFor === frameId;
    const railIcon = kind === 'before' ? IC.menu : IC.panelLeft;
    const railTitle = kind === 'before' ? '세션 레일 (Ctrl+`)' : '사이드바 패널 토글 (Ctrl+`)';

    if (kind === 'before') {
      return isDocked ? '' : `<button type="button" class="rail-btn nodrag-zone" data-rail-toggle title="${railTitle}">${railIcon}</button>`;
    }

    let html = '';
    if (isDesktop) {
      if (state.opt === 'A') {
        html += `
          <span class="app-brand-btn is-static nodrag-zone" title="Werkschaft">${LOGO_SVG}</span>
          <button type="button" class="app-menu-btn nodrag-zone" data-menu-trigger="${frameId}" aria-expanded="${isOpen}" title="앱 메뉴 (Alt / F10)">${IC.menu}</button>`;
      } else {
        html += `
          <button type="button" class="app-brand-btn is-merged nodrag-zone" data-menu-trigger="${frameId}" aria-expanded="${isOpen}" title="Werkschaft 앱 메뉴 (Alt / F10)">
            ${LOGO_SVG}${IC.chevDown}
          </button>`;
      }
    }

    if (!isDocked && state.surface === 'shell') {
      html += `<button type="button" class="rail-btn nodrag-zone" data-rail-toggle aria-expanded="${state.railOpen}" title="${railTitle}">${railIcon}</button>`;
    }
    if (isDesktop && (state.surface === 'shell' || !isDocked)) {
      html += `<span class="left-sep" aria-hidden="true"></span>`;
    }
    return html;
  }

  function renderSessionBreadcrumb() {
    return `
      <span class="tph tph-id nodrag-zone">
        <span class="tph-c">
          <span class="tph-r1">devenv</span>
          <span class="sname">
            <button type="button" class="snm" title="클릭하여 메일박스 주소 복사">메인</button>
            <button type="button" class="sren" title="이름 바꾸기">${IC.pencil}</button>
            <span class="sseq">· #3663</span>
          </span>
        </span>
      </span>
      <span class="tph tph-branch nodrag-zone" title="develop">
        <span class="worktree-branch">${IC.branch}<span class="wbr-tx">develop</span></span>
      </span>
      <span class="tph tph-chips nodrag-zone">
        <span class="chip-policy" title="응답 대기 질문 3">${IC.ask}3</span>
      </span>
      <span class="sse-pill nodrag-zone" title="실시간 스트림 연결됨"><span class="sse-dot"></span></span>`;
  }

  function renderBody(kind) {
    if (state.surface === 'fallback' && kind === 'after') {
      return `
        <div class="fallback-stage">
          <section class="fb-card">
            <div class="fb-pills">
              <span class="fb-pill">연결 대기 · Connection Standby</span>
              <span class="fb-ver">v0.54.1 · desktop/ui/index.html</span>
            </div>
            <h2 class="fb-h">대시보드 연결 대기 중</h2>
            <p class="fb-p"><code>shell</code>이 아직 마운트되지 않은 로그인 게이트/복구 화면에서도 동일한 36px 상단 드래그 바 + <code>☰ Connection</code> 메뉴 + 창 제어 버튼이 유지됩니다.</p>
            <div class="fb-well">
              <span>daemon-endpoint</span>
              <span>127.0.0.1:41932 · waiting</span>
            </div>
            <div class="fb-acts">
              <button type="button" class="fb-btn primary" data-toast-msg="Connection → Retry 요청됨">Retry</button>
              <button type="button" class="fb-btn" data-toast-msg="진단 정보 클립보드 복사됨">Copy Diagnostics</button>
              <button type="button" class="fb-btn" data-menu-trigger="after">Connection 메뉴 열기</button>
            </div>
          </section>
        </div>`;
    }

    const active = (t) => state.activeTab === t ? 'is-on' : '';
    return `
      <div class="win-body">
        <div class="mock-scrim" data-rail-close></div>
        <aside class="mock-rail" aria-label="세션 레일">
          <div class="rhd">
            <span>세션</span>
            <span class="r-chip ok">실시간 12</span>
            <span class="r-chip pol">? 21</span>
            <span class="rsp"></span>
          </div>
          <div class="wsbar">
            <span>devenv</span>
            <span class="pp">D:\\Workspace\\Repos\\devenv</span>
            <span class="ct">8</span>
          </div>
          <div class="wthd">${IC.branch}<span>develop</span></div>
          <div class="rsessions">
            <div class="rs-row cur">
              <span class="hb ag"><span class="qdot"></span>Ag</span>
              <span class="rs-name">메인</span>
              <span class="rs-when">방금</span>
            </div>
            <div class="rs-row">
              <span class="hb cl">Cl</span>
              <span class="rs-name">electron-titlebar-research</span>
              <span class="rs-when">4분 전</span>
            </div>
            <div class="rs-row">
              <span class="hb co">Co</span>
              <span class="rs-name">wsdashboard-topfit</span>
              <span class="rs-when">18분 전</span>
            </div>
            <div class="rs-row">
              <span class="hb wk">Wk</span>
              <span class="rs-name">tracker-drawer-sync</span>
              <span class="rs-when">1시간 전</span>
            </div>
          </div>
        </aside>
        <main class="mock-stage">
          <header class="stage-head">
            <nav class="ctabs" aria-label="컬럼 탭">
              <button type="button" class="ctab ${active('convo')}" data-tab="convo">${IC.chat}<span>대화</span></button>
              <button type="button" class="ctab ${active('files')}" data-tab="files">${IC.folder}<span>파일</span></button>
              <button type="button" class="ctab ${active('term')}" data-tab="term">${IC.term}<span>터미널 +</span></button>
            </nav>
            <div class="stage-sum">
              <span class="s-chip">사용자 14</span>
              <span class="s-chip">메일 3</span>
            </div>
          </header>
          <div class="stage-convo">
            <div class="m-user">Windows/Linux 데스크톱에서도 별도 34px strip 없이 기존 36px <code>.top</code> 헤더에 로고·메뉴·창 제어를 통합할 수 있을까요?</div>
            <div class="m-tools"><b>✓</b> <span>Read 4 · rg 2</span> <span>· 1.2s</span></div>
            <div class="m-lead">
              <div class="m-lead-meta"><b>Werkschaft Lead</b><span>·</span><span>electron / dashboard-ide-shell.css</span></div>
              <div>좌측 <code>#slot-top-left</code>에 로고·앱 메뉴를 두고 <code>#slot-top-center</code> 양옆 빈 공간을 <code>-webkit-app-region: drag</code>로 유지하면, 우측 <code>[+ SW개발실]</code>과 Windows <code>titleBarOverlay</code> <code>[— □ ×]</code>가 한 줄 36px에 깔끔하게 공존합니다.</div>
            </div>
            <div class="stage-composer">
              <div class="comp-well">Enter로 전송 · Ctrl+K 빠른 검색 · Alt로 앱 메뉴…</div>
              <div class="comp-send">전송</div>
            </div>
          </div>
        </main>
      </div>
      <footer class="shell-bottom">
        <div class="bot-group">
          <span class="bot-btn">${IC.home}<span>홈</span></span>
          <span class="bot-btn">${IC.memo}<span>메모</span><span class="bot-badge">4</span></span>
          <span class="bot-btn">${IC.gear}<span>설정</span></span>
        </div>
        <div class="bot-group">
          <span class="bot-pill"><span class="bot-dot"></span><span>Plan usage · 42%</span></span>
          <span class="bot-pill">${IC.layers}<span>3</span></span>
        </div>
      </footer>`;
  }

  function renderLegacyChrome() {
    if (state.os === 'web') return '';
    if (state.os === 'linux') {
      return `
        <div class="legacy-linux-bar">
          <div class="legacy-linux-titlebar">
            <span>메인 - Werkschaft (alpha)</span>
            <span style="opacity:.7;font-family:var(--wb-mono);font-size:11px;">[Native GTK Titlebar — □ ×]</span>
          </div>
          <div class="legacy-linux-menubar">
            <span>File</span><span>Edit</span><span>Window</span><span>Connection</span><span>View</span><span>Help</span>
          </div>
        </div>`;
    }
    return `
      <div class="legacy-strip">
        <div class="app">
          ${LOGO_SVG}
          <span class="title">메인 - Werkschaft (alpha)</span>
        </div>
        <div class="menus">
          ${MENU_DATA.map((m) => `<button type="button" class="menu" data-menu-trigger="before" data-menu-jump="${m.id}">${m.label}</button>`).join('')}
        </div>
        <div class="drag drag-zone" data-drag-lbl="drag (strip.html)"></div>
        ${renderWinCaps(false)}
      </div>`;
  }

  function renderFrame(kind) {
    const isBefore = kind === 'before';
    const isDesktop = state.os !== 'web';
    const isDocked = state.width >= 1600 && (isBefore || state.surface === 'shell');
    const isCompact = state.width <= 1260;
    const isNarrow = state.width <= 820;

    // Height: before adds 34px strip (or ~54px Linux native bar) above same body
    const bodyH = 440;
    const extraH = isBefore && state.os === 'win' ? 34 : isBefore && state.os === 'linux' ? 54 : state.os === 'web' ? 34 : 0;
    const winH = 36 + bodyH + extraH;

    const frameCls = [
      'win-frame',
      `w-${state.width}`,
      isCompact ? 'w-compact' : '',
      isNarrow ? 'w-narrow' : '',
      isDocked ? 'has-docked-rail' : '',
      state.railOpen ? 'rail-open' : '',
      state.showDrag ? 'show-drag' : '',
      state.os === 'web' ? 'is-web' : '',
      isBefore ? 'is-before' : 'is-after',
    ].filter(Boolean).join(' ');

    const browserChrome = state.os === 'web' ? `
      <div class="browser-bar">
        <div class="browser-dots"><i></i><i></i><i></i></div>
        <div class="browser-tab">${LOGO_SVG}<span>메인 - Werkschaft</span></div>
        <div class="browser-url">http://127.0.0.1:41932/s/crusher-bucket-recopy</div>
      </div>` : '';

    const rightControls = isBefore || !isDesktop
      ? ''
      : (state.os === 'win' ? renderWinCaps(true) : renderLinuxCaps());

    const topRightHtml = (kind === 'after' && state.surface === 'fallback')
      ? `<div class="drag-fill drag-zone" data-drag-lbl="drag"></div>${rightControls}`
      : `
        <div class="drag-fill drag-zone" data-drag-lbl="drag (empty spacer)"></div>
        <div class="tk-handles nodrag-zone">
          <button type="button" class="tk-handle tk-add" title="새 트래커/저장소 추가" data-toast-msg="[+] 트래커 추가 클릭">${IC.plus}</button>
          <button type="button" class="tk-handle" title="SW개발실 보드 열기" data-toast-msg="[SW개발실] 드로어 토글"><span class="tk-dot"></span><span>SW개발실</span></button>
        </div>
        ${rightControls}`;

    const topCenterHtml = (kind === 'after' && state.surface === 'fallback')
      ? `<div class="drag-fill drag-zone" data-drag-lbl="drag" style="min-width:120px;"></div>`
      : `
        <button type="button" class="tkqs-btn nodrag-zone" title="빠른 검색 (Ctrl+K)" data-toast-msg="빠른 검색 팔레트 (Ctrl+K)">
          ${IC.search}
          <span class="tkqs-ph">빠른 검색</span>
          <kbd class="tkqs-kbd">Ctrl+K</kbd>
        </button>`;

    const topLeftHtml = (kind === 'after' && state.surface === 'fallback')
      ? `${renderLeftAppControls(kind, kind)}
         <span class="fb-top-label nodrag-zone">Werkschaft</span>
         <span class="fb-top-sub drag-zone" data-drag-lbl="drag">— 연결 대기 중</span>`
      : `${renderLeftAppControls(kind, kind)}
         ${renderSessionBreadcrumb()}
         <div class="drag-fill drag-zone" data-drag-lbl="drag"></div>`;

    const captionHtml = isBefore
      ? `<div class="frame-caption">
           <div class="cap-left">
             <span class="cap-tag before">현재 (Before) · ${state.os === 'win' ? '34px strip + 36px .top = 70px' : state.os === 'linux' ? '54px 네이티브 바 + 36px .top = 90px' : '브라우저 탭 + 36px .top'}</span>
             <span>별도 상단 스트립과 대시보드 헤더가 2단으로 분리됨</span>
           </div>
           <div class="cap-right">${state.width}px × ${winH}px</div>
         </div>`
      : `<div class="frame-caption">
           <div class="cap-left">
             <span class="cap-tag after">통합 후 (After) · 단일 36px .top</span>
             ${isDesktop ? `<span class="cap-tag save">-${state.os === 'win' ? '34' : '54'}px 세로 절감</span>` : ''}
             <span>${state.surface === 'fallback' ? 'Non-Shell 로그인/연결 대기 폴백' : (state.opt === 'A' ? 'A안: [로고] [☰] + 사이드바 ◧' : 'B안: [로고▾] 통합 메뉴 + 사이드바 ◧ (가로 절약)')}</span>
           </div>
           <div class="cap-right">${state.width}px × ${winH}px</div>
         </div>`;

    return `
      <div class="frame-block" data-frame-kind="${kind}">
        ${captionHtml}
        <div class="scale-host" data-win-w="${state.width}" data-win-h="${winH}">
          <div class="${frameCls}" style="--win-w:${state.width}px;--win-h:${winH}px;">
            ${browserChrome}
            ${isBefore ? renderLegacyChrome() : ''}
            <header class="d-top ${isDesktop && !isBefore ? 'drag-zone' : ''}" data-drag-lbl="drag">
              <div class="top-left">${topLeftHtml}</div>
              <div class="top-center">${topCenterHtml}</div>
              <div class="top-right">${topRightHtml}</div>
            </header>
            ${renderMenuPopup(kind)}
            ${renderBody(kind)}
            <div class="frame-toast" id="toast-${kind}" role="status"></div>
          </div>
        </div>
      </div>`;
  }

  function applyScale() {
    const area = document.getElementById('stage-area');
    if (!area) return;
    const avail = Math.max(320, area.clientWidth - 36);
    const scale = Math.min(1, avail / state.width);
    document.querySelectorAll('.scale-host').forEach((host) => {
      const w = Number(host.dataset.winW);
      const h = Number(host.dataset.winH);
      host.style.setProperty('--scaled-w', `${Math.round(w * scale)}px`);
      host.style.setProperty('--scaled-h', `${Math.round(h * scale)}px`);
      const frame = host.querySelector('.win-frame');
      if (frame) frame.style.setProperty('--win-scale', scale.toFixed(4));
      const cap = host.previousElementSibling;
      if (cap && cap.classList.contains('frame-caption')) {
        cap.style.setProperty('--scaled-w', `${Math.round(w * scale)}px`);
      }
    });
    const meta = document.getElementById('scale-meta');
    if (meta) {
      const pct = Math.round(scale * 100);
      meta.textContent = pct < 100 ? `${state.width}px 프리셋 (${pct}% 화면 맞춤)` : `${state.width}px 프리셋 (1:1 실측)`;
    }
  }

  function syncToolbar() {
    document.querySelectorAll('[data-ctl]').forEach((btn) => {
      const key = btn.dataset.ctl;
      const val = btn.dataset.val;
      const active = key === 'width' ? String(state.width) === val : String(state[key]) === val;
      btn.setAttribute('aria-pressed', active ? 'true' : 'false');
    });
    const dragBtn = document.getElementById('toggle-drag');
    if (dragBtn) dragBtn.setAttribute('aria-pressed', state.showDrag ? 'true' : 'false');
    const legend = document.getElementById('drag-legend');
    if (legend) legend.hidden = !state.showDrag;

    document.documentElement.dataset.theme = state.theme;
  }

  let toastTimer = null;
  function showToast(msg) {
    document.querySelectorAll('.frame-toast').forEach((el) => {
      el.textContent = msg;
      el.classList.add('is-on');
    });
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => {
      document.querySelectorAll('.frame-toast').forEach((el) => el.classList.remove('is-on'));
    }, 1800);
  }

  function render() {
    syncToolbar();
    const root = document.getElementById('preview-root');
    if (!root) return;
    if (state.view === 'compare') {
      root.innerHTML = `<div class="compare-stack">${renderFrame('before')}${renderFrame('after')}</div>`;
    } else {
      root.innerHTML = renderFrame('after');
    }
    applyScale();
  }

  // Event wiring
  document.addEventListener('click', (e) => {
    const ctl = e.target.closest('[data-ctl]');
    if (ctl) {
      const key = ctl.dataset.ctl;
      const val = ctl.dataset.val;
      state[key] = key === 'width' ? Number(val) : val;
      if (key === 'width' && state.width >= 1600) state.railOpen = false;
      if (key === 'surface' && state.surface === 'fallback') state.activeSub = 'Connection';
      if (key === 'os' && state.os === 'web') state.menuOpenFor = null;
      render();
      return;
    }

    if (e.target.closest('#toggle-drag')) {
      state.showDrag = !state.showDrag;
      render();
      return;
    }

    const menuTrigger = e.target.closest('[data-menu-trigger]');
    if (menuTrigger) {
      e.stopPropagation();
      const targetFrame = menuTrigger.dataset.menuTrigger;
      const jump = menuTrigger.dataset.menuJump;
      if (jump) {
        state.activeSub = jump;
        state.menuOpenFor = targetFrame;
      } else {
        state.menuOpenFor = state.menuOpenFor === targetFrame ? null : targetFrame;
      }
      render();
      return;
    }

    const amSubItem = e.target.closest('[data-am-act]');
    if (amSubItem) {
      const act = amSubItem.dataset.amAct;
      state.menuOpenFor = null;
      render();
      showToast(`실행: ${act}`);
      return;
    }

    if (e.target.closest('[data-rail-toggle]')) {
      state.railOpen = !state.railOpen;
      render();
      return;
    }
    if (e.target.closest('[data-rail-close]')) {
      state.railOpen = false;
      render();
      return;
    }

    const tab = e.target.closest('[data-tab]');
    if (tab) {
      state.activeTab = tab.dataset.tab;
      render();
      return;
    }

    const toastEl = e.target.closest('[data-toast-msg]');
    if (toastEl) {
      showToast(toastEl.dataset.toastMsg);
      return;
    }

    const capEl = e.target.closest('[data-win-cap]');
    if (capEl) {
      showToast(`창 제어: ${capEl.dataset.winCap}`);
      return;
    }

    if (!e.target.closest('.app-menu-pop') && state.menuOpenFor !== null) {
      state.menuOpenFor = null;
      render();
    }
  });

  document.addEventListener('mouseover', (e) => {
    const row = e.target.closest('.am-row[data-am-cat]');
    if (row && state.menuOpenFor !== null) {
      const cat = row.dataset.amCat;
      if (state.activeSub !== cat) {
        state.activeSub = cat;
        document.querySelectorAll('.am-row').forEach((r) => {
          r.classList.toggle('is-active', r.dataset.amCat === cat);
        });
      }
    }
  });

  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape' && (state.menuOpenFor !== null || state.railOpen)) {
      state.menuOpenFor = null;
      state.railOpen = false;
      render();
    }
  });

  window.addEventListener('resize', applyScale);
  render();
})();
