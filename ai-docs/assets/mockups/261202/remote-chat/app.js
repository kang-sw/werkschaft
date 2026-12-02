/* ==========================================================================
   Werkschaft Companion Remote Chat — Interactive Mockup UI & Shared Core
   ========================================================================== */
(function () {
  'use strict';

  const api = window.WsRemoteMockApi;
  if (!api) return;

  const $ = (sel, root = document) => root.querySelector(sel);
  const $$ = (sel, root = document) => Array.from(root.querySelectorAll(sel));

  function esc(str) {
    return String(str ?? '')
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;')
      .replace(/'/g, '&#39;');
  }

  // Inline Vector Icons (Zero external URLs)
  const ICONS = {
    chat: '<svg class="i" viewBox="0 0 16 16" aria-hidden="true"><path fill="none" stroke="currentColor" stroke-width="1.5" stroke-linejoin="round" d="M2.5 3.5h11a1 1 0 0 1 1 1v6.2a1 1 0 0 1-1 1H6.2l-3.2 2.3v-2.3h-.5a1 1 0 0 1-1-1V4.5a1 1 0 0 1 1-1Z"/></svg>',
    serve: '<svg class="i" viewBox="0 0 16 16" aria-hidden="true"><path fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" d="M3 4.2h10a1 1 0 0 1 1 1v2a1 1 0 0 1-1 1H3a1 1 0 0 1-1-1v-2a1 1 0 0 1 1-1Zm0 5.6h10a1 1 0 0 1 1 1v1a1 1 0 0 1-1 1H3a1 1 0 0 1-1-1v-1a1 1 0 0 1 1-1Zm2-3.6h.01M5 11.3h.01"/></svg>',
    chevron: '<svg class="i hl-fold" viewBox="0 0 16 16" aria-hidden="true"><path fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" d="m4.2 6.2 3.8 3.8 3.8-3.8"/></svg>',
    back: '<svg class="i" viewBox="0 0 16 16" aria-hidden="true"><path fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" d="M9.8 3.5 5.2 8l4.6 4.5"/></svg>',
    search: '<svg class="i" viewBox="0 0 16 16" aria-hidden="true"><circle cx="7" cy="7" r="4.3" fill="none" stroke="currentColor" stroke-width="1.5"/><path fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" d="m10.3 10.3 3.2 3.2"/></svg>',
    plus: '<svg class="i" viewBox="0 0 16 16" aria-hidden="true"><path fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" d="M8 3.2v9.6M3.2 8h9.6"/></svg>',
    lock: '<svg class="i" viewBox="0 0 16 16" aria-hidden="true"><rect x="3.5" y="7.2" width="9" height="6.2" rx="1.4" fill="none" stroke="currentColor" stroke-width="1.4"/><path fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" d="M5.5 7.2V5.4a2.5 2.5 0 0 1 5 0v1.8"/></svg>',
    send: '<svg class="i" viewBox="0 0 16 16" aria-hidden="true"><path fill="currentColor" d="M2.2 2.4 14 8 2.2 13.6l1.7-4.5L9.5 8 3.9 6.9 2.2 2.4Z"/></svg>',
    bell: '<svg class="i" viewBox="0 0 16 16" aria-hidden="true"><path fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" d="M8 2.2a3.6 3.6 0 0 0-3.6 3.6v2.3c0 .8-.3 1.5-.8 2.1l-.6.7h10l-.6-.7a3.2 3.2 0 0 1-.8-2.1V5.8A3.6 3.6 0 0 0 8 2.2Zm-1.5 10a1.6 1.6 0 0 0 3 0"/></svg>',
    close: '<svg class="i" viewBox="0 0 16 16" aria-hidden="true"><path fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" d="m4 4 8 8M12 4l-8 8"/></svg>',
    copy: '<svg class="i" viewBox="0 0 16 16" aria-hidden="true"><rect x="5.5" y="5.5" width="7.5" height="8" rx="1.4" fill="none" stroke="currentColor" stroke-width="1.4"/><path fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" d="M10.5 5.5V3.9A1.4 1.4 0 0 0 9.1 2.5H4.4A1.4 1.4 0 0 0 3 3.9v6.2a1.4 1.4 0 0 0 1.4 1.4h1.1"/></svg>',
    qr: '<svg class="i" viewBox="0 0 16 16" aria-hidden="true"><path fill="none" stroke="currentColor" stroke-width="1.4" d="M2.5 2.5h4v4h-4zm7 0h4v4h-4zm-7 7h4v4h-4z"/><path fill="currentColor" d="M9.5 9.5h1.5V11H9.5zm2.5 0h1.5V11H12zm-2.5 2.5h1.5v1.5H9.5zm2.5 0h1.5v1.5H12z"/></svg>',
    cloud: '<svg class="i" viewBox="0 0 16 16" aria-hidden="true"><path fill="none" stroke="currentColor" stroke-width="1.5" stroke-linejoin="round" d="M4.6 12.2h7.1a2.6 2.6 0 0 0 .4-5.1A3.6 3.6 0 0 0 5.1 6a2.8 2.8 0 0 0-.5 6.2Z"/></svg>',
    info: '<svg class="i" viewBox="0 0 16 16" aria-hidden="true"><circle cx="8" cy="8" r="5.6" fill="none" stroke="currentColor" stroke-width="1.4"/><path fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" d="M8 7.3v3.4M8 5.2h.01"/></svg>',
    check: '<svg class="i" viewBox="0 0 16 16" aria-hidden="true"><path fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" d="m3.5 8.2 3 3 6-6.2"/></svg>'
  };

  // UI View State (separate from domain data in mock-api.js)
  const ui = {
    host: 'desktop', // 'desktop' | 'mobile'
    drawerOpen: true,
    desktopTab: 'chat', // 'chat' | 'serve'
    mobileWidth: 'phone', // 'phone' | 'full'
    mobileScreen: 'list', // 'list' | 'thread'
    pushEnabled: true,
    simulateNoReply: false,
    pcFilter: 'all',
    searchQuery: '',
    activeSessionId: 's-rc-lead',
    drafts: {},
    guidedSetupOpen: false,
    guidedDraftUrl: 'wss://ws-remote.kang-sw.workers.dev',
    guidedMode: 'cloudflare',
    guidedTestResult: null,
    guidedTesting: false,
    pairModalTab: 'paste', // 'paste' | 'qr'
    pairInputUri: '',
    pairError: null,
    pairSubmitting: false
  };

  // DOM References
  const elDesktopHost = $('#desktop-host');
  const elMobileHost = $('#mobile-host');
  const elSlotTopRight = $('#slot-top-right');
  const elDrawer = $('#tk-drawer');
  const elSheet = $('#tk-dr-sheet');
  const elStageBg = $('#ws-stage-bg');
  const elMobileMount = $('#mobile-core-mount');
  const elPwaFrame = $('#pwa-frame');
  const elModalBackdrop = $('#modal-backdrop');
  const elModalBox = $('#modal-box');
  const elPushHost = $('#push-host');
  const elTooltip = $('#ws-tooltip');
  const elToastHost = $('#toast-host');

  // Snapshot cache
  let snap = api.getState().data;

  // ========================================================================
  // Toast, Push Preview & Tooltip Helpers
  // ========================================================================
  function showToast(msg, tone = 'info') {
    const el = document.createElement('div');
    el.className = 'ws-toast';
    const dotColor = tone === 'ok' ? 'var(--wb-ok)' : tone === 'warn' ? 'var(--wb-warn)' : tone === 'fail' ? 'var(--wb-fail)' : 'var(--wb-primary)';
    el.innerHTML = `<span class="ws-dot" style="background:${dotColor}"></span><span>${esc(msg)}</span>`;
    elToastHost.appendChild(el);
    setTimeout(() => {
      el.style.opacity = '0';
      el.style.transform = 'translateY(4px)';
      el.style.transition = 'opacity .15s, transform .15s';
      setTimeout(() => el.remove(), 160);
    }, 2600);
  }

  function showPushNotification(payload) {
    const card = document.createElement('div');
    card.className = 'ws-push-card';
    card.setAttribute('role', 'status');
    card.innerHTML = `
      <div class="ws-push-icon">${ICONS.bell}</div>
      <div class="ws-push-txt">
        <div class="ws-push-hd">
          <strong>${esc(payload.title)}</strong>
          <span>지금 · Web Push</span>
        </div>
        <div class="ws-push-body">${esc(payload.body)}</div>
        <div class="ws-push-meta">${esc(payload.meta)}</div>
      </div>
    `;
    card.addEventListener('click', () => {
      if (payload.sessionId) {
        ui.activeSessionId = payload.sessionId;
        api.markSessionRead(payload.sessionId);
        if (ui.host === 'mobile') ui.mobileScreen = 'thread';
        else {
          ui.drawerOpen = true;
          ui.desktopTab = 'chat';
        }
        render();
      }
      card.remove();
    });
    elPushHost.appendChild(card);
    setTimeout(() => {
      if (!card.isConnected) return;
      card.style.opacity = '0';
      card.style.transform = 'translateY(-6px)';
      card.style.transition = 'opacity .16s, transform .16s';
      setTimeout(() => card.remove(), 180);
    }, 4400);
  }

  api.onPush(payload => {
    showPushNotification(payload);
  });

  // Floating Borderless Tooltip
  let tipTarget = null;
  document.addEventListener('mouseover', e => {
    const t = e.target.closest('[data-tip]');
    if (!t) return;
    tipTarget = t;
    elTooltip.textContent = t.getAttribute('data-tip');
    elTooltip.hidden = false;
    const r = t.getBoundingClientRect();
    const tw = elTooltip.offsetWidth || 200;
    const th = elTooltip.offsetHeight || 32;
    let left = r.left + r.width / 2 - tw / 2;
    left = Math.max(8, Math.min(window.innerWidth - tw - 8, left));
    let top = r.bottom + 7;
    if (top + th > window.innerHeight - 8) top = r.top - th - 7;
    elTooltip.style.left = `${Math.round(left)}px`;
    elTooltip.style.top = `${Math.round(top)}px`;
  });

  document.addEventListener('mouseout', e => {
    if (tipTarget && !e.relatedTarget?.closest('[data-tip]')) {
      tipTarget = null;
      elTooltip.hidden = true;
    }
  });

  // ========================================================================
  // 1.5s Hold-to-Confirm (Pointer + Space/Enter + Escape/Blur/Leave Cancel)
  // ========================================================================
  const activeHoldCleanups = new Set();

  function clearAllHoldTimers() {
    activeHoldCleanups.forEach(fn => fn());
  }

  window.addEventListener('blur', clearAllHoldTimers);
  document.addEventListener('visibilitychange', () => {
    if (document.hidden) clearAllHoldTimers();
  });

  function attachHoldConfirm(btn, onConfirm) {
    let timer = null;
    let keyHolding = false;
    let pointerHolding = false;

    const cancel = () => {
      if (timer !== null) {
        clearTimeout(timer);
        timer = null;
      }
      keyHolding = false;
      pointerHolding = false;
      btn.classList.remove('holding', 'd-hold-ready');
      btn.setAttribute('aria-pressed', 'false');
    };

    const start = () => {
      if (timer !== null) return;
      btn.classList.remove('d-hold-ready');
      // Force reflow so repeat holds restart transition cleanly
      void btn.offsetWidth;
      btn.classList.add('holding');
      btn.setAttribute('aria-pressed', 'true');
      timer = setTimeout(() => {
        timer = null;
        keyHolding = false;
        pointerHolding = false;
        btn.classList.remove('holding');
        btn.classList.add('d-hold-ready');
        onConfirm();
      }, 1500);
    };

    activeHoldCleanups.add(cancel);

    btn.addEventListener('pointerdown', e => {
      if (e.button !== 0) return;
      pointerHolding = true;
      start();
    });
    btn.addEventListener('pointerup', () => {
      if (pointerHolding) cancel();
    });
    btn.addEventListener('pointerleave', () => {
      if (pointerHolding) cancel();
    });
    btn.addEventListener('pointercancel', cancel);

    btn.addEventListener('keydown', e => {
      if (e.key === 'Escape') {
        if (timer !== null) {
          e.preventDefault();
          cancel();
        }
        return;
      }
      if ((e.key === ' ' || e.key === 'Enter') && !e.repeat) {
        e.preventDefault();
        keyHolding = true;
        start();
      }
    });

    btn.addEventListener('keyup', e => {
      if ((e.key === ' ' || e.key === 'Enter') && keyHolding) {
        e.preventDefault();
        cancel();
      }
    });

    btn.addEventListener('blur', cancel);
  }

  // ========================================================================
  // Shared Core Component (RemoteChatCore)
  // Reused identically by Desktop Drawer ('split') & Mobile PWA ('stack')
  // ========================================================================
  function getLastMessageMeta(sessionId) {
    const list = snap.messagesBySession[sessionId] || [];
    if (!list.length) return { preview: '대화 내역이 없습니다', time: '' };
    const last = list[list.length - 1];
    return {
      preview: last.text,
      time: last.time || ''
    };
  }

  function renderDeliveryLabel(status) {
    if (status === 'encrypting') return '암호화 전송';
    if (status === 'relayed') return '릴레이 전달';
    if (status === 'delivered') return '메일박스 도착';
    return '';
  }

  function renderRemoteChatCore(container, { layout }) {
    const bound = snap.boundSessions;
    // Ensure activeSessionId points to a bound session if available
    if (!bound.some(s => s.id === ui.activeSessionId) && bound.length) {
      ui.activeSessionId = bound[0].id;
    }

    const activeSess = bound.find(s => s.id === ui.activeSessionId) || null;
    const activePc = activeSess ? snap.pcs.find(p => p.id === activeSess.pcId) : null;
    const q = ui.searchQuery.trim().toLowerCase();

    // Filter sessions by PC chip & search text
    const visiblePcs = snap.pcs.filter(pc => ui.pcFilter === 'all' || pc.id === ui.pcFilter);
    const filteredSessions = bound.filter(s => {
      if (ui.pcFilter !== 'all' && s.pcId !== ui.pcFilter) return false;
      if (!q) return true;
      const pc = snap.pcs.find(p => p.id === s.pcId);
      return (
        s.title.toLowerCase().includes(q) ||
        s.kind.toLowerCase().includes(q) ||
        s.wakeLabel.toLowerCase().includes(q) ||
        (pc && pc.name.toLowerCase().includes(q))
      );
    });

    const pcGroupsHtml = visiblePcs.map(pc => {
      const pcSessions = filteredSessions.filter(s => s.pcId === pc.id);
      if (!pcSessions.length) return '';
      const rowsHtml = pcSessions.map(s => {
        const meta = getLastMessageMeta(s.id);
        const isActive = activeSess && activeSess.id === s.id;
        const wakeClass = s.wakeMode === 'auto' ? 'auto' : s.wakeMode === 'manual' ? 'manual' : 'none';
        return `
          <button type="button" class="rc-session-row ${isActive ? 'active' : ''} ${s.unread > 0 ? 'unread' : ''}"
            data-rc-action="select-session" data-session-id="${esc(s.id)}">
            <span class="rc-sess-av ${esc(s.av)}">
              ${esc(s.initials)}
              <span class="pdot ${s.online ? '' : 'off'}"></span>
            </span>
            <span class="rc-sess-main">
              <span class="rc-sess-r1">
                <span class="rc-sess-name">${esc(s.title)}</span>
                <span class="rc-sess-time">${esc(meta.time)}</span>
              </span>
              <span class="rc-sess-r2">
                <span class="rc-kind-badge">${esc(s.kind)}</span>
                <span class="wake-badge ${wakeClass}">${esc(s.wakeLabel)}</span>
              </span>
              <span class="rc-sess-preview-row">
                <span class="rc-sess-preview">${esc(meta.preview)}</span>
                ${s.unread > 0 ? `<span class="sb-pill">${s.unread}</span>` : ''}
              </span>
            </span>
          </button>
        `;
      }).join('');

      return `
        <div class="rc-pc-group-hd">
          <span class="rc-pc-tag">
            <span class="ws-dot ${pc.online ? 'ok' : 'off'}"></span>
            <span>${esc(pc.name)}</span>
          </span>
          <span>${esc(pc.tag)}</span>
        </div>
        ${rowsHtml}
      `;
    }).join('');

    const pcFilterChipsHtml = `
      <div class="pc-filter-row" role="tablist" aria-label="PC 필터">
        <button type="button" class="pc-chip ${ui.pcFilter === 'all' ? 'active' : ''}"
          data-rc-action="filter-pc" data-pc-id="all">전체</button>
        ${snap.pcs.map(pc => `
          <button type="button" class="pc-chip ${ui.pcFilter === pc.id ? 'active' : ''}"
            data-rc-action="filter-pc" data-pc-id="${esc(pc.id)}">
            <span class="pc-chip-dot ${pc.online ? '' : 'off'}"></span>
            <span>${esc(pc.name)}</span>
          </button>
        `).join('')}
      </div>
    `;

    const mobileHeaderHtml = layout === 'stack' ? `
      <div class="rc-mobile-top">
        <div class="rc-mobile-brand">
          <span class="rc-mobile-brand-ic">${ICONS.chat}</span>
          <span class="rc-mobile-brand-txt">
            <strong>Werkschaft Remote</strong>
            <small>${snap.pcs.length} PC · ${bound.length} 세션 · E2E</small>
          </span>
        </div>
        <div class="rc-mobile-actions">
          <button type="button" class="push-bell-btn ${ui.pushEnabled ? 'on' : ''}" data-rc-action="toggle-push"
            data-tip="VAPID Web Push 중립 알림 켜기/끄기">
            ${ICONS.bell}
            <span>${ui.pushEnabled ? 'Push 켜짐' : '꺼짐'}</span>
          </button>
          <button type="button" class="btn-tonal" style="height:26px;padding:0 9px;font-size:11px" data-rc-action="open-pair-modal">
            ${ICONS.plus}
            <span>연결</span>
          </button>
        </div>
      </div>
    ` : `
      <div class="rc-sb-head">
        <span class="rc-sb-title">${snap.pcs.length} PC : ${bound.length} 세션</span>
        <span class="e2e-pill" title="종단간 암호화">${ICONS.lock}<span>E2E</span></span>
      </div>
    `;

    const sidebarFooterHtml = layout === 'split' ? `
      <div class="rc-sb-foot">
        <button type="button" class="rc-add-btn" data-rc-action="open-pair-modal">
          ${ICONS.plus}
          <span>기기/PC 추가</span>
        </button>
      </div>
    ` : '';

    // Thread Pane
    let threadHtml = '';
    if (!activeSess) {
      threadHtml = `
        <div class="empty-state">
          <div>원격으로 공개된 세션이 없습니다.</div>
          <div style="font-size:12px">Serve 탭에서 로컬 세션을 원격 공개하거나 새 PC를 페어링하세요.</div>
        </div>
      `;
    } else {
      const msgs = snap.messagesBySession[activeSess.id] || [];
      const timelineHtml = msgs.map(m => {
        const divider = m.unreadDividerBefore
          ? `<div class="unread-div"><span>여기까지 읽음 · 새 원격 응답</span></div>`
          : '';

        if (m.sender === 'system-turn') {
          return divider + `
            <div class="turn-notice">
              <span class="turn-notice-left">
                ${ICONS.info}
                <span>${esc(m.text)}</span>
              </span>
              <span class="turn-notice-time">${esc(m.time)}</span>
            </div>
          `;
        }

        const isMine = m.sender === 'user';
        const avCls = isMine ? 'av-me' : activeSess.av;
        const avTxt = isMine ? '나' : activeSess.initials;
        const deliveryPill = isMine && m.deliveryStatus
          ? `<span class="delivery-pill ${esc(m.deliveryStatus)}">${esc(renderDeliveryLabel(m.deliveryStatus))}</span>`
          : '';
        const curatedPill = m.curated
          ? `<span class="curated-pill" title="mailbox.send(to: ${esc(m.curatedTarget || activeSess.mailboxId)})">mailbox.send 큐레이션 응답</span>`
          : '';

        return divider + `
          <div class="msg ${isMine ? 'mine' : ''}">
            <div class="msg-av ${esc(avCls)}">${esc(avTxt)}</div>
            <div class="msg-body">
              <div class="msg-head">
                <span class="msg-author">${esc(m.author)}</span>
                <span class="msg-role">${esc(m.role)}</span>
                <span class="msg-time">${esc(m.time)}</span>
                ${deliveryPill}
                ${curatedPill}
              </div>
              <div class="msg-text">${esc(m.text)}</div>
            </div>
          </div>
        `;
      }).join('');

      const wakeClass = activeSess.wakeMode === 'auto' ? 'auto' : activeSess.wakeMode === 'manual' ? 'manual' : 'none';
      const draftVal = ui.drafts[activeSess.id] || '';
      const relayOk = snap.relay.status === 'connected';
      const typingText = activeSess.typing
        ? (activeSess.wakeMode === 'manual'
          ? '메일박스 대기열에 전달됨 · 다음 수동 수신 턴 대기 중...'
          : `${activeSess.title} 세션이 턴을 실행 중...`)
        : '';

      threadHtml = `
        <header class="ch-header">
          <div class="ch-hd-left">
            ${layout === 'stack' ? `
              <button type="button" class="back-btn" data-rc-action="mobile-back" aria-label="목록으로 돌아가기">
                ${ICONS.back}
              </button>
            ` : ''}
            <div class="ch-title-col">
              <div class="ch-title-r1">
                <span class="ch-title">${esc(activeSess.title)}</span>
                <span class="wake-badge ${wakeClass}">${esc(activeSess.wakeLabel)}</span>
              </div>
              <div class="ch-prov-row">
                <span>${esc(activePc ? `${activePc.name} · ${activePc.tag}` : '')}</span>
                <span>·</span>
                <span>${esc(activeSess.kind)}</span>
                <span class="e2e-pill">${ICONS.lock}<span>E2E · ${esc(activeSess.mailboxId)}</span></span>
              </div>
            </div>
          </div>
          <div class="ch-hd-right">
            ${layout === 'split' ? `
              <span class="dr-pill ${relayOk ? 'ok' : 'warn'}">
                <span class="ws-dot ${relayOk ? 'ok' : 'warn'}"></span>
                <span>${relayOk ? '릴레이 연결' : '릴레이 끊김'}</span>
              </span>
            ` : ''}
          </div>
        </header>

        <div class="timeline" id="rc-timeline-${layout}">
          ${timelineHtml}
        </div>

        <div class="composer-wrap">
          <div class="typing-row">
            ${activeSess.typing ? `
              <span class="typing-dots"><i></i><i></i><i></i></span>
              <span>${esc(typingText)}</span>
            ` : ''}
          </div>
          <div class="composer-well">
            <textarea class="comp-input" id="rc-composer-${layout}" rows="2"
              placeholder="${relayOk ? `${esc(activeSess.title)}에게 E2E 메시지 보내기... (Enter 전송)` : '릴레이 연결이 끊어져 메시지를 보낼 수 없습니다'}"
              ${relayOk ? '' : 'disabled'}>${esc(draftVal)}</textarea>
            <div class="comp-bar">
              <span class="comp-hint">
                ${ui.simulateNoReply
                  ? '시뮬레이션: 다음 턴은 mailbox.send 없이 종료됩니다'
                  : `수신자: ${esc(activeSess.mailboxId)} · ${activeSess.wakeMode === 'auto' ? '자동 기상 즉시 응답' : '수동 수신 대기열'}`}
              </span>
              <button type="button" class="comp-send" data-rc-action="send-msg" data-layout="${layout}" ${relayOk ? '' : 'disabled'}>
                <span>전송</span>
                ${ICONS.send}
              </button>
            </div>
          </div>
        </div>
      `;
    }

    container.innerHTML = `
      <div class="rc-core layout-${layout}" data-screen="${layout === 'stack' ? ui.mobileScreen : 'split'}">
        <aside class="pane rc-sidebar" aria-label="PC 및 세션 목록">
          ${mobileHeaderHtml}
          <label class="rc-search-well">
            ${ICONS.search}
            <input type="search" class="rc-search-input" id="rc-search-${layout}"
              value="${esc(ui.searchQuery)}" placeholder="PC·세션 이름 검색...">
          </label>
          ${pcFilterChipsHtml}
          <div class="rc-session-list">
            ${pcGroupsHtml || '<div class="empty-state" style="font-size:12px">조건에 맞는 세션이 없습니다.</div>'}
          </div>
          ${sidebarFooterHtml}
        </aside>

        <section class="pane rc-thread-pane" aria-label="활성 원격 대화">
          ${threadHtml}
        </section>
      </div>
    `;

    // Auto-scroll timeline to bottom
    const tl = $(`#rc-timeline-${layout}`, container);
    if (tl) tl.scrollTop = tl.scrollHeight;
  }

  // ========================================================================
  // Desktop Serve Tab (Relay + Guided Setup, Local Sessions, QR & Devices)
  // ========================================================================
  function formatCountdown(expiresAt, used) {
    if (used) return '사용 완료 (1회용)';
    const rem = Math.max(0, Math.floor((expiresAt - Date.now()) / 1000));
    if (rem <= 0) return '만료됨';
    const mm = String(Math.floor(rem / 60)).padStart(2, '0');
    const ss = String(rem % 60).padStart(2, '0');
    return `유효 ${mm}:${ss}`;
  }

  function renderServeTab(container) {
    const relay = snap.relay;
    const localSessions = snap.sessions.filter(s => s.pcId === 'pc-home');
    const pair = snap.pairing;
    const qrSvg = pair ? api.buildQrSvg(pair.uri) : '';
    const isExpired = pair && !pair.used && Date.now() >= pair.expiresAt;
    const countdownTxt = pair ? formatCountdown(pair.expiresAt, pair.used) : '';

    const guidedHtml = ui.guidedSetupOpen ? `
      <div class="guided-box">
        <div class="guided-steps">
          <div class="guided-step">
            <div class="guided-step-num">1. Deploy to Cloudflare 원클릭</div>
            <p>Google 로그인만으로 즉시 배포됩니다 (카드·도메인 불필요, 무료 티어 WS Hibernation 지원).</p>
            <div>
              <button type="button" class="btn-tonal" data-serve-action="sim-deploy">
                ${ICONS.cloud}
                <span>원클릭 배포 흐름 보기</span>
              </button>
            </div>
          </div>
          <div class="guided-step">
            <div class="guided-step-num">2. 릴레이 URL 입력 및 연결 테스트</div>
            <p>배포된 <code>*.workers.dev</code> 또는 자체 호스팅 릴레이 주소를 검증합니다.</p>
            <div class="mk-seg" style="align-self:flex-start">
              <button type="button" class="mk-seg-btn ${ui.guidedMode === 'cloudflare' ? 'active' : ''}"
                data-serve-action="guided-mode" data-mode="cloudflare">Cloudflare Workers</button>
              <button type="button" class="mk-seg-btn ${ui.guidedMode === 'custom' ? 'active' : ''}"
                data-serve-action="guided-mode" data-mode="custom">자체 호스팅 URL</button>
            </div>
          </div>
          <div class="guided-step">
            <div class="guided-step-num">3. 아웃바운드 연결 완료</div>
            <p>PC 데몬이 릴레이로 아웃바운드 WSS를 유지하고, VAPID Web Push를 기기로 직발송합니다.</p>
            <div style="font-size:11px;color:var(--wb-ok);font-weight:600">
              ✓ 인바운드 포트 개방 불필요 · X25519 블라인드 중계
            </div>
          </div>
        </div>
        <div class="guided-url-row">
          <input type="text" class="well-input mono" id="guided-relay-url" style="flex:1 1 260px"
            value="${esc(ui.guidedDraftUrl)}" placeholder="wss://your-worker.workers.dev">
          <button type="button" class="btn-tonal" data-serve-action="test-relay" ${ui.guidedTesting ? 'disabled' : ''}>
            ${ui.guidedTesting ? '연결 확인 중...' : '연결 테스트'}
          </button>
          <button type="button" class="btn-primary" data-serve-action="save-relay">
            ${ICONS.check}
            <span>저장 및 적용</span>
          </button>
        </div>
        ${ui.guidedTestResult ? `
          <div style="font-size:11.5px;color:${ui.guidedTestResult.ok ? 'var(--wb-ok)' : 'var(--wb-fail)'}">
            ${esc(ui.guidedTestResult.text)}
          </div>
        ` : ''}
      </div>
    ` : '';

    const localSessionRowsHtml = localSessions.map(s => {
      const wakeClass = s.wakeMode === 'auto' ? 'auto' : s.wakeMode === 'manual' ? 'manual' : 'none';
      const statusHint = s.stopped
        ? '종료됨 · 원격 연결 대기 불가'
        : !s.canBind
          ? (s.bindReason || '어댑터 미지원')
          : `${s.kind} · ${s.mailboxId} · 브랜치 ${s.branch}`;

      return `
        <div class="serve-sess-row">
          <div class="serve-sess-info">
            <span class="rc-sess-av ${esc(s.av)}">
              ${esc(s.initials)}
              <span class="pdot ${s.online ? '' : 'off'}"></span>
            </span>
            <div class="serve-sess-text">
              <div class="serve-sess-name">
                <span>${esc(s.title)}</span>
                <span class="wake-badge ${wakeClass}">${esc(s.wakeLabel)}</span>
                ${s.stopped ? '<span class="rc-kind-badge">종료됨</span>' : ''}
              </div>
              <div class="serve-sess-sub">${esc(statusHint)}</div>
            </div>
          </div>
          <div class="serve-sess-ctrl">
            <span style="font-size:11px;color:${s.bound ? 'var(--wb-ok)' : 'var(--wb-dim-fg)'};font-weight:600">
              ${s.bound ? '공개 중' : s.canBind ? '비공개' : '불가'}
            </span>
            <button type="button" class="ws-switch-ctrl" role="switch"
              aria-checked="${s.bound ? 'true' : 'false'}"
              aria-label="${esc(s.title)} 원격 공개 전환"
              data-serve-action="toggle-bind" data-session-id="${esc(s.id)}"
              ${s.canBind ? '' : `disabled data-tip="${esc(s.bindReason || '원격 공개를 지원하지 않는 세션입니다')}"`}>
            </button>
          </div>
        </div>
      `;
    }).join('');

    const devicesHtml = snap.devices.map(d => `
      <div class="device-row">
        <div class="device-info">
          <div class="device-name">
            <span>${esc(d.name)}</span>
            <span class="meta-pill ${d.pushOk ? 'ok' : 'warn'}">${esc(d.pushStatus)}</span>
          </div>
          <div class="device-meta">
            <span>${esc(d.platform)}</span>
            <span>·</span>
            <span class="fp-mono">${esc(d.fingerprint)}</span>
            <span>·</span>
            <span>최근 활동 ${esc(d.lastActive)}</span>
          </div>
        </div>
        <button type="button" class="d-hold-btn" data-revoke-device="${esc(d.id)}"
          aria-pressed="false"
          data-tip="실수 방지를 위해 1.5초 동안 길게 눌러 기기 인증을 해제합니다 (Space/Enter 가능)">
          <span>1.5초 길게 눌러 해제</span>
        </button>
      </div>
    `).join('');

    container.innerHTML = `
      <div class="serve-pane">
        <!-- 1. Relay Status & Guided Setup -->
        <section class="serve-card">
          <div class="serve-card-hd">
            <div class="serve-card-title">
              <h3>${ICONS.cloud} <span>릴레이 연결 상태 &amp; Guided Setup</span></h3>
              <p>릴레이 서버는 암호문만 중계하는 블라인드 프록시이며, Web Push는 PC 데몬이 VAPID로 직접 발송합니다.</p>
            </div>
            <div class="serve-actions">
              <button type="button" class="btn-tonal ${ui.guidedSetupOpen ? 'active' : ''}" data-serve-action="toggle-guided">
                <span>Guided Setup ${ui.guidedSetupOpen ? '접기' : '열기'}</span>
              </button>
              <button type="button" class="btn-tonal" data-serve-action="toggle-relay-link">
                <span>${relay.status === 'connected' ? '연결 일시 끊기' : '릴레이 다시 연결'}</span>
              </button>
            </div>
          </div>

          <div class="relay-status-box">
            <div>
              <div class="relay-url-line">
                <span class="ws-dot ${relay.status === 'connected' ? 'ok' : 'warn'}"></span>
                <span class="relay-url-mono">${esc(relay.url)}</span>
                <span class="meta-pill ${relay.status === 'connected' ? 'ok' : 'warn'}">
                  ${relay.status === 'connected' ? `연결됨 · ${relay.latencyMs}ms` : '연결 끊김'}
                </span>
              </div>
              <div class="relay-meta-row">
                <span class="meta-pill">${esc(relay.tierLabel)}</span>
                <span class="meta-pill">${esc(relay.transportLabel)}</span>
                <span class="meta-pill">${esc(relay.pushLabel)}</span>
              </div>
            </div>
            <span style="font-size:11px;color:var(--wb-dim-fg)" class="tnum">최종 점검: ${esc(relay.lastCheckedAt)}</span>
          </div>

          ${guidedHtml}
        </section>

        <!-- 2. Local Session Remote Exposure ("어느 채팅이든 연결") -->
        <section class="serve-card">
          <div class="serve-card-hd">
            <div class="serve-card-title">
              <h3>${ICONS.chat} <span>로컬 세션 원격 공개 ("어느 채팅이든 연결")</span></h3>
              <p>Home Mac에서 실행 중인 세션을 선택적으로 원격 공개합니다. 전환 즉시 채팅 탭과 모바일 PWA 목록에 반영됩니다.</p>
            </div>
            <span class="dr-pill ok tnum">공개 중 ${localSessions.filter(s => s.bound).length} / ${localSessions.length}</span>
          </div>
          <div class="serve-session-list">
            ${localSessionRowsHtml}
          </div>
        </section>

        <!-- 3. New Device Pairing (QR + Text Copy) & Registered Devices -->
        <section class="serve-card">
          <div class="serve-card-hd">
            <div class="serve-card-title">
              <h3>${ICONS.qr} <span>새 기기 페어링 &amp; 등록 기기 목록</span></h3>
              <p>1회용 X25519 공개키 페어링 토큰을 생성해 모바일 PWA나 다른 PC 대시보드를 연결합니다.</p>
            </div>
            <button type="button" class="btn-primary" data-serve-action="new-pairing">
              ${ICONS.plus}
              <span>새 페어링 생성</span>
            </button>
          </div>

          ${pair ? `
            <div class="pair-layout">
              <div class="qr-frame" id="serve-qr-frame">${qrSvg}</div>
              <div class="pair-details">
                <div class="pair-meta-line">
                  <span class="countdown-pill ${isExpired || pair.used ? 'expired' : ''}" id="pair-countdown">${esc(countdownTxt)}</span>
                  <span class="fp-mono">${esc(pair.fingerprint)}</span>
                  <span class="meta-pill">1회용 · 카메라 불가 시 메신저로 복사 전달</span>
                </div>
                <div class="pair-uri-box" id="pair-uri-text">${esc(pair.uri)}</div>
                <div class="serve-actions">
                  <button type="button" class="btn-tonal" data-serve-action="copy-pairing">
                    ${ICONS.copy}
                    <span>페어링 코드 복사</span>
                  </button>
                  <span class="pair-note">모바일 PWA → <strong>+ 연결</strong> → 붙여넣기 탭에서 바로 테스트할 수 있습니다.</span>
                </div>
              </div>
            </div>
          ` : ''}

          <div style="display:flex;align-items:center;justify-content:space-between;padding-top:4px">
            <span style="font-size:12px;font-weight:700;color:var(--wb-muted-fg)">등록된 기기 (${snap.devices.length}대)</span>
            <span style="font-size:11px;color:var(--wb-dim-fg)">해제 버튼은 실수 방지를 위해 1.5초 홀드 확인이 필요합니다</span>
          </div>
          <div class="device-list">
            ${devicesHtml || '<div class="empty-state" style="padding:14px">등록된 원격 기기가 없습니다.</div>'}
          </div>
        </section>
      </div>
    `;

    // Bind 1.5s hold-to-confirm handlers on each device revoke button
    $$('[data-revoke-device]', container).forEach(btn => {
      const devId = btn.getAttribute('data-revoke-device');
      attachHoldConfirm(btn, () => {
        const res = api.revokeDevice(devId);
        if (res.ok) {
          showToast(`"${res.data.removed.name}" 기기의 원격 접근 권한이 해제되었습니다`, 'warn');
        }
      });
    });
  }

  // ========================================================================
  // Add / Pair Modal (Shared by Desktop Sidebar & Mobile PWA '+ 연결')
  // ========================================================================
  function openPairModal() {
    ui.pairError = null;
    if (!ui.pairInputUri && snap.pairing && !snap.pairing.used) {
      ui.pairInputUri = '';
    }
    renderPairModal();
    elModalBackdrop.hidden = false;
  }

  function closeModal() {
    elModalBackdrop.hidden = true;
    ui.pairError = null;
  }

  function renderPairModal() {
    const activeTokenAvailable = snap.pairing && !snap.pairing.used && Date.now() < snap.pairing.expiresAt;
    const sampleRemoteUri = `ws-remote://pair?v=1&relay=${encodeURIComponent(snap.relay.url)}&pub=x25519_lablinux904a&nonce=${Date.now().toString(16)}`;

    elModalBox.innerHTML = `
      <div class="modal-hd">
        <h2 id="modal-title">새 기기 · 원격 PC 페어링</h2>
        <button type="button" class="ibtn ibtn-sm" data-modal-action="close" aria-label="닫기">${ICONS.close}</button>
      </div>
      <div class="modal-body">
        <div class="mk-seg" style="align-self:flex-start" role="tablist">
          <button type="button" class="mk-seg-btn ${ui.pairModalTab === 'paste' ? 'active' : ''}"
            data-modal-action="tab" data-tab="paste">페어링 코드 붙여넣기</button>
          <button type="button" class="mk-seg-btn ${ui.pairModalTab === 'qr' ? 'active' : ''}"
            data-modal-action="tab" data-tab="qr">QR 스캔</button>
        </div>

        ${ui.pairModalTab === 'qr' ? `
          <div class="qr-scanner-sim">
            <div class="qr-viewfinder">
              <div style="opacity:.35;width:96px;height:96px">${api.buildQrSvg(snap.pairing ? snap.pairing.uri : sampleRemoteUri)}</div>
              <div class="qr-scan-line"></div>
            </div>
            <div style="font-size:12.5px;font-weight:700;color:var(--wb-fg)">Serve 탭의 1회용 QR 코드를 카메라에 비추세요</div>
            <div style="font-size:11.5px;color:var(--wb-muted-fg)">카메라 사용이 어려운 환경에서는 <strong>페어링 코드 붙여넣기</strong> 탭을 이용할 수 있습니다.</div>
            <button type="button" class="btn-primary" data-modal-action="sim-qr-scan" ${ui.pairSubmitting ? 'disabled' : ''}>
              ${ui.pairSubmitting ? 'X25519 키 교환 중...' : '시뮬레이션 QR 스캔 완료'}
            </button>
          </div>
        ` : `
          <div style="font-size:12px;color:var(--wb-muted-fg)">
            데스크톱 <strong>Serve</strong> 탭에서 복사한 <code>ws-remote://pair?...</code> 1회용 코드를 붙여넣거나, 아래 빠른 입력 버튼을 사용하세요.
          </div>
          <textarea class="modal-textarea" id="pair-uri-input"
            placeholder="ws-remote://pair?v=1&relay=wss://...&pub=x25519_...&nonce=...">${esc(ui.pairInputUri)}</textarea>
          <div style="display:flex;align-items:center;gap:6px;flex-wrap:wrap">
            ${activeTokenAvailable ? `
              <button type="button" class="btn-tonal" data-modal-action="fill-serve-uri">
                Serve 탭 최신 코드 불러오기
              </button>
            ` : ''}
            <button type="button" class="btn-tonal" data-modal-action="fill-sample-uri" data-sample="${esc(sampleRemoteUri)}">
              샘플 코드 입력 (원격 Lab Linux PC)
            </button>
          </div>
        `}

        ${ui.pairError ? `<div class="modal-error">${esc(ui.pairError)}</div>` : ''}
      </div>
      <div class="modal-foot">
        <button type="button" class="btn-ghost" data-modal-action="close">취소</button>
        ${ui.pairModalTab === 'paste' ? `
          <button type="button" class="btn-primary" data-modal-action="submit-pair" ${ui.pairSubmitting ? 'disabled' : ''}>
            ${ui.pairSubmitting ? '핸드셰이크 중...' : '페어링 연결'}
          </button>
        ` : ''}
      </div>
    `;
  }

  async function submitPairingUri(uri, customLabel) {
    ui.pairSubmitting = true;
    ui.pairError = null;
    renderPairModal();

    const res = await api.redeemPairingUri(uri, customLabel);
    ui.pairSubmitting = false;

    if (!res.ok) {
      ui.pairError = res.error.message;
      renderPairModal();
      return;
    }

    ui.pairInputUri = '';
    closeModal();
    if (res.data.addedSession) {
      ui.activeSessionId = res.data.addedSession.id;
      if (ui.host === 'mobile') ui.mobileScreen = 'thread';
      showToast(`원격 PC "${res.data.device.name}" 및 새 세션이 연결되었습니다`, 'ok');
    } else {
      showToast(`"${res.data.device.name}" 기기 페어링 완료 (등록 기기 목록 반영)`, 'ok');
    }
    render();
  }

  // ========================================================================
  // Desktop Chrome & Drawer Render
  // ========================================================================
  function renderDesktopShell() {
    const relayOk = snap.relay.status === 'connected';
    const unread = snap.totalUnread;

    elDesktopHost.classList.toggle('drawer-open', ui.drawerOpen);
    elDrawer.classList.toggle('open', ui.drawerOpen);

    // Single Top-Right Handle (#slot-top-right)
    elSlotTopRight.innerHTML = `
      <button type="button" class="tk-handle ${ui.drawerOpen ? 'on' : ''}" id="btn-remote-handle"
        aria-expanded="${ui.drawerOpen ? 'true' : 'false'}"
        data-tip="Companion Remote Chat 드로어 열기/접기">
        <span class="hl-ic">${ICONS.chat}</span>
        <span>원격 채팅</span>
        <span class="hl-dot ${relayOk ? '' : 'warn'}" title="${relayOk ? '릴레이 연결됨' : '릴레이 끊김'}"></span>
        ${unread > 0 ? `<span class="tk-badge">${unread}</span>` : ''}
        ${ICONS.chevron}
      </button>
    `;

    // Bottom Status Bar & Left Rail Foot
    const railFoot = $('#rail-relay-foot');
    if (railFoot) {
      railFoot.textContent = relayOk ? '블라인드 E2E 릴레이 연결됨' : '릴레이 연결 끊김';
    }
    const botRelay = $('#bot-relay-status');
    if (botRelay) {
      botRelay.textContent = relayOk ? `릴레이 연결됨 · ${snap.relay.latencyMs}ms` : '릴레이 끊김';
    }
    const botSummary = $('#bot-bound-summary');
    if (botSummary) {
      botSummary.textContent = `원격 공개 세션 ${snap.boundSessions.length}개 · 페어링 기기 ${snap.devices.length}대`;
    }

    // Drawer Sheet Structure
    elSheet.innerHTML = `
      <header class="dr-header">
        <div class="dr-hd-left">
          <span class="dr-icon-badge">${ICONS.chat}</span>
          <span class="dr-title">원격 채팅</span>
          <span class="dr-pill ${relayOk ? 'ok' : 'warn'}">
            <span class="ws-dot ${relayOk ? 'ok' : 'warn'}"></span>
            <span>${relayOk ? 'E2E 릴레이 연결됨' : '릴레이 끊김'}</span>
          </span>
          <span class="dr-pill mono">${esc(snap.relay.url)}</span>
        </div>
        <div class="dr-hd-right">
          <span class="dr-pill tnum">${snap.pcs.length} PC · ${snap.boundSessions.length} 세션</span>
          <button type="button" class="ibtn" id="btn-fold-drawer" aria-label="드로어 접기" data-tip="드로어 접기 (Esc)">
            ${ICONS.chevron}
          </button>
        </div>
      </header>

      <div class="dr-body">
        <nav class="nav-rail" aria-label="원격 채팅 탭">
          <button type="button" class="nav-btn ${ui.desktopTab === 'chat' ? 'active' : ''}" data-desktop-tab="chat">
            ${ICONS.chat}
            <span class="nav-lbl">채팅</span>
            ${unread > 0 ? `<span class="nav-badge">${unread}</span>` : ''}
          </button>
          <button type="button" class="nav-btn ${ui.desktopTab === 'serve' ? 'active' : ''}" data-desktop-tab="serve"
            data-tip="데스크톱 호스트 전용 · 릴레이/로컬 세션 공개/페어링 관리">
            ${ICONS.serve}
            <span class="nav-lbl">Serve</span>
          </button>
        </nav>

        <div class="dr-content" id="dr-tab-content"></div>
      </div>
    `;

    const tabContent = $('#dr-tab-content', elSheet);
    if (ui.desktopTab === 'chat') {
      renderRemoteChatCore(tabContent, { layout: 'split' });
    } else {
      renderServeTab(tabContent);
    }
  }

  // ========================================================================
  // Master Render (Preserves active input focus & cursor position)
  // ========================================================================
  function captureFocusState() {
    const ae = document.activeElement;
    if (!ae || !ae.id) return null;
    if (ae.id.startsWith('rc-composer-') || ae.id.startsWith('rc-search-') || ae.id === 'guided-relay-url' || ae.id === 'pair-uri-input') {
      return {
        id: ae.id,
        start: ae.selectionStart,
        end: ae.selectionEnd
      };
    }
    return null;
  }

  function restoreFocusState(focusInfo) {
    if (!focusInfo) return;
    const el = document.getElementById(focusInfo.id);
    if (!el || el.disabled) return;
    el.focus();
    if (typeof focusInfo.start === 'number' && typeof el.setSelectionRange === 'function') {
      try {
        el.setSelectionRange(focusInfo.start, focusInfo.end);
      } catch (_) { /* ignore */ }
    }
  }

  function render() {
    const focusInfo = captureFocusState();

    // Sync harness bar controls
    $$('#host-switcher .mk-seg-btn').forEach(btn => {
      btn.classList.toggle('active', btn.getAttribute('data-host') === ui.host);
    });
    const noReplyBtn = $('#btn-noreply-sim');
    if (noReplyBtn) {
      noReplyBtn.classList.toggle('active', ui.simulateNoReply);
      noReplyBtn.setAttribute('aria-pressed', ui.simulateNoReply ? 'true' : 'false');
    }

    if (ui.host === 'desktop') {
      elDesktopHost.hidden = false;
      elMobileHost.hidden = true;
      renderDesktopShell();
    } else {
      elDesktopHost.hidden = true;
      elMobileHost.hidden = false;
      elPwaFrame.classList.toggle('full-width', ui.mobileWidth === 'full');
      $$('#mobile-width-toggle .mk-seg-btn').forEach(btn => {
        btn.classList.toggle('active', btn.getAttribute('data-width') === ui.mobileWidth);
      });
      renderRemoteChatCore(elMobileMount, { layout: 'stack' });
    }

    restoreFocusState(focusInfo);
  }

  // Subscribe to mock-api updates
  api.subscribe(nextSnap => {
    snap = nextSnap;
    render();
  });

  // Live 1-second countdown updater for Pairing QR in Serve tab (DOM-only, avoids full re-render)
  setInterval(() => {
    if (ui.host !== 'desktop' || !ui.drawerOpen || ui.desktopTab !== 'serve') return;
    const el = $('#pair-countdown');
    if (!el || !snap.pairing) return;
    const txt = formatCountdown(snap.pairing.expiresAt, snap.pairing.used);
    el.textContent = txt;
    const expired = snap.pairing.used || Date.now() >= snap.pairing.expiresAt;
    el.classList.toggle('expired', expired);
  }, 1000);

  // ========================================================================
  // Event Delegation
  // ========================================================================
  // 1. Top Preview Harness Bar
  $('#host-switcher').addEventListener('click', e => {
    const btn = e.target.closest('[data-host]');
    if (!btn) return;
    ui.host = btn.getAttribute('data-host');
    render();
  });

  $('#btn-noreply-sim').addEventListener('click', () => {
    ui.simulateNoReply = !ui.simulateNoReply;
    showToast(
      ui.simulateNoReply
        ? '답신 없는 턴 시뮬레이션 ON: 다음 전송은 별도 답신 없이 턴을 종료합니다'
        : '답신 없는 턴 시뮬레이션 OFF: mailbox.send 큐레이션 응답을 시뮬레이션합니다',
      ui.simulateNoReply ? 'warn' : 'ok'
    );
    render();
  });

  $('#btn-preview-push').addEventListener('click', () => {
    api.triggerPreviewPush();
  });

  // 2. Mobile Width Switcher
  $('#mobile-width-toggle').addEventListener('click', e => {
    const btn = e.target.closest('[data-width]');
    if (!btn) return;
    ui.mobileWidth = btn.getAttribute('data-width');
    render();
  });

  // 3. Desktop Topbar & Stage Background Click
  elSlotTopRight.addEventListener('click', e => {
    if (e.target.closest('#btn-remote-handle')) {
      ui.drawerOpen = !ui.drawerOpen;
      render();
    }
  });

  elStageBg.addEventListener('click', () => {
    if (ui.drawerOpen) {
      ui.drawerOpen = false;
      render();
    }
  });

  // 4. Shared Core + Serve Interactions (both Desktop Sheet and Mobile Mount)
  function handleDelegatedClick(e) {
    // Fold drawer button
    if (e.target.closest('#btn-fold-drawer')) {
      ui.drawerOpen = false;
      render();
      return;
    }

    // Desktop rail tab
    const tabBtn = e.target.closest('[data-desktop-tab]');
    if (tabBtn) {
      ui.desktopTab = tabBtn.getAttribute('data-desktop-tab');
      render();
      return;
    }

    // Shared Core Actions
    const rcBtn = e.target.closest('[data-rc-action]');
    if (rcBtn) {
      const action = rcBtn.getAttribute('data-rc-action');
      if (action === 'select-session') {
        const sid = rcBtn.getAttribute('data-session-id');
        ui.activeSessionId = sid;
        api.markSessionRead(sid);
        if (ui.host === 'mobile') ui.mobileScreen = 'thread';
        render();
      } else if (action === 'mobile-back') {
        ui.mobileScreen = 'list';
        render();
      } else if (action === 'filter-pc') {
        ui.pcFilter = rcBtn.getAttribute('data-pc-id');
        render();
      } else if (action === 'toggle-push') {
        ui.pushEnabled = !ui.pushEnabled;
        showToast(ui.pushEnabled ? '모바일 Web Push 알림이 켜졌습니다' : '모바일 Web Push 알림이 일시정지되었습니다');
        render();
      } else if (action === 'open-pair-modal') {
        openPairModal();
      } else if (action === 'send-msg') {
        const layout = rcBtn.getAttribute('data-layout');
        submitComposer(layout);
      }
      return;
    }

    // Serve Tab Actions
    const serveBtn = e.target.closest('[data-serve-action]');
    if (serveBtn) {
      const action = serveBtn.getAttribute('data-serve-action');
      if (action === 'toggle-guided') {
        ui.guidedSetupOpen = !ui.guidedSetupOpen;
        render();
      } else if (action === 'guided-mode') {
        ui.guidedMode = serveBtn.getAttribute('data-mode');
        ui.guidedDraftUrl = ui.guidedMode === 'cloudflare'
          ? 'wss://ws-remote.kang-sw.workers.dev'
          : snap.relay.customUrl;
        ui.guidedTestResult = null;
        render();
      } else if (action === 'sim-deploy') {
        showToast('Cloudflare Workers 원클릭 배포 템플릿이 준비되었습니다 (무료 티어 · 카드 불필요)', 'ok');
      } else if (action === 'test-relay') {
        const inp = $('#guided-relay-url');
        const url = inp ? inp.value : ui.guidedDraftUrl;
        ui.guidedDraftUrl = url;
        ui.guidedTesting = true;
        ui.guidedTestResult = null;
        render();
        api.testRelayConnection(url).then(res => {
          ui.guidedTesting = false;
          if (res.ok) {
            ui.guidedTestResult = {
              ok: true,
              text: `연결 테스트 성공: ${res.data.url} (${res.data.latencyMs}ms · WS Hibernation · E2E 블라인드 확인)`
            };
          } else {
            ui.guidedTestResult = { ok: false, text: res.error.message };
          }
          render();
        });
      } else if (action === 'save-relay') {
        const inp = $('#guided-relay-url');
        const url = inp ? inp.value : ui.guidedDraftUrl;
        ui.guidedDraftUrl = url;
        const res = api.saveRelayConfig({ url, mode: ui.guidedMode });
        if (res.ok) {
          ui.guidedTestResult = { ok: true, text: `릴레이 주소가 적용되었습니다 (${res.data.relay.url})` };
          showToast('릴레이 설정이 저장되고 아웃바운드 연결이 갱신되었습니다', 'ok');
        } else {
          ui.guidedTestResult = { ok: false, text: res.error.message };
        }
        render();
      } else if (action === 'toggle-relay-link') {
        const res = api.toggleRelayConnection();
        if (res.ok) {
          showToast(
            res.data.relay.status === 'connected' ? '릴레이 아웃바운드 연결이 복구되었습니다' : '릴레이 연결이 일시 중지되었습니다',
            res.data.relay.status === 'connected' ? 'ok' : 'warn'
          );
        }
      } else if (action === 'toggle-bind') {
        const sid = serveBtn.getAttribute('data-session-id');
        const target = snap.sessions.find(s => s.id === sid);
        if (!target) return;
        const res = api.toggleLocalSessionBinding(sid, !target.bound);
        if (res.ok) {
          const s = res.data.session;
          showToast(
            s.bound ? `"${s.title}" 원격 공개 켜짐 (공유 코어에 즉시 반영)` : `"${s.title}" 원격 공개 꺼짐`,
            s.bound ? 'ok' : 'info'
          );
        } else {
          showToast(res.error.message, 'warn');
        }
      } else if (action === 'new-pairing') {
        api.createPairingToken();
        showToast('새 1회용 페어링 QR 및 URI가 생성되었습니다 (유효시간 5분)', 'ok');
      } else if (action === 'copy-pairing') {
        const uri = snap.pairing ? snap.pairing.uri : '';
        if (uri && navigator.clipboard && navigator.clipboard.writeText) {
          navigator.clipboard.writeText(uri).catch(() => {});
        }
        ui.pairInputUri = uri;
        showToast('1회용 페어링 URI를 클립보드에 복사했습니다', 'ok');
      }
    }
  }

  function submitComposer(layout) {
    const inp = $(`#rc-composer-${layout}`);
    const text = inp ? inp.value : (ui.drafts[ui.activeSessionId] || '');
    if (!text.trim()) return;
    const res = api.sendMessage({
      sessionId: ui.activeSessionId,
      text,
      simulateNoReply: ui.simulateNoReply,
      hostOrigin: ui.host,
      pushEnabled: ui.pushEnabled
    });
    if (!res.ok) {
      showToast(res.error.message, 'warn');
      return;
    }
    ui.drafts[ui.activeSessionId] = '';
    render();
  }

  elSheet.addEventListener('click', handleDelegatedClick);
  elMobileMount.addEventListener('click', handleDelegatedClick);

  // Input & Keydown listeners (Composer, Search, Guided URL)
  function handleDelegatedInput(e) {
    if (e.target.id.startsWith('rc-composer-')) {
      if (ui.activeSessionId) ui.drafts[ui.activeSessionId] = e.target.value;
    } else if (e.target.id.startsWith('rc-search-')) {
      ui.searchQuery = e.target.value;
      render();
    } else if (e.target.id === 'guided-relay-url') {
      ui.guidedDraftUrl = e.target.value;
    }
  }

  function handleDelegatedKeydown(e) {
    if (e.target.id.startsWith('rc-composer-') && e.key === 'Enter' && !e.shiftKey) {
      e.preventDefault();
      const layout = e.target.id.replace('rc-composer-', '');
      submitComposer(layout);
    }
  }

  elSheet.addEventListener('input', handleDelegatedInput);
  elMobileMount.addEventListener('input', handleDelegatedInput);
  elSheet.addEventListener('keydown', handleDelegatedKeydown);
  elMobileMount.addEventListener('keydown', handleDelegatedKeydown);

  // 5. Modal Interactions
  elModalBackdrop.addEventListener('click', e => {
    if (e.target === elModalBackdrop) {
      closeModal();
      return;
    }
    const actBtn = e.target.closest('[data-modal-action]');
    if (!actBtn) return;
    const act = actBtn.getAttribute('data-modal-action');
    if (act === 'close') {
      closeModal();
    } else if (act === 'tab') {
      ui.pairModalTab = actBtn.getAttribute('data-tab');
      ui.pairError = null;
      renderPairModal();
    } else if (act === 'fill-serve-uri') {
      if (snap.pairing) ui.pairInputUri = snap.pairing.uri;
      ui.pairError = null;
      renderPairModal();
    } else if (act === 'fill-sample-uri') {
      ui.pairInputUri = actBtn.getAttribute('data-sample');
      ui.pairError = null;
      renderPairModal();
    } else if (act === 'submit-pair') {
      const inp = $('#pair-uri-input', elModalBox);
      const uri = inp ? inp.value : ui.pairInputUri;
      ui.pairInputUri = uri;
      submitPairingUri(uri);
    } else if (act === 'sim-qr-scan') {
      const targetUri = (snap.pairing && !snap.pairing.used)
        ? snap.pairing.uri
        : `ws-remote://pair?v=1&relay=${encodeURIComponent(snap.relay.url)}&pub=x25519_qrscan_${Date.now().toString(16)}&nonce=${Date.now().toString(16)}`;
      submitPairingUri(targetUri, 'iPhone 16 Pro (QR 스캔 연결)');
    }
  });

  elModalBox.addEventListener('input', e => {
    if (e.target.id === 'pair-uri-input') {
      ui.pairInputUri = e.target.value;
    }
  });

  // Escape key closes modal or folds drawer
  document.addEventListener('keydown', e => {
    if (e.key === 'Escape') {
      if (!elModalBackdrop.hidden) {
        closeModal();
      } else if (ui.host === 'desktop' && ui.drawerOpen) {
        ui.drawerOpen = false;
        render();
      }
    }
  });

  // Initial Mount
  render();
})();
