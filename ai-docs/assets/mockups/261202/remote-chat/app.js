/**
 * app.js — Werkschaft Remote Chat v2 Interactive UI
 *
 * Implements:
 *   - Dual Viewport (Desktop #slot-top-right Drawer + Left Session Rail / Mobile PWA 390x844) + Dark/Light theme
 *   - 3-Column Drawer (52px slim rail | 260px list/directory | 1fr chat timeline)
 *   - Authentic Left Session Rail with Hosted green fill (remote_bound only), right-click context menu,
 *     and real HTML5 drag-and-drop into 1:N group rooms (local_only without turning remote Serve ON)
 *   - Serve tab (Cloudflare / wrangler guide + /v1/health + ws-pair://v1 QR + 1.5s hold-to-revoke)
 *   - Address Book (m PC : n Session, Host #0 collapsed on Desktop / expanded on Mobile, QR/JSON backup modal)
 *   - Group Loop Guard (max_hops = 4), Manual-Poll mailbox.recv, 1:1 neutral turn-end, Reconnect Flush bar
 */
(function () {
  'use strict';

  var api = window.WsRemoteMockApi;
  if (!api) return;

  var ui = {
    viewport: 'desktop', // 'desktop' | 'mobile'
    theme: 'dark',       // 'dark' | 'light'
    mobileFrame: 'phone', // 'phone' | 'full'
    drawerOpen: true,
    desktopTab: 'chats', // 'chats' | 'addressbook' | 'serve'
    mobileTab: 'chats',  // 'chats' | 'addressbook' (Serve hidden on mobile)
    mobilePane: 'list',  // 'list' | 'chat'
    expandedHosts: {
      'desktop': { 'host-0': false }, // Desktop: Host #0 collapsed by default; remote hosts expanded
      'mobile': {}                    // Mobile: all expanded by default
    },
    composerDrafts: {},
    dragPayload: null, // { kind: 'session'|'branch'|'workspace', id, label, dirName?, branchName?, sessionIds: [] }
    ctxMenuSessionId: null,
    modal: null // null | { kind: 'pair' | 'create-group' | 'add-member' | 'snapshot', ... }
  };

  var countdownTimer = null;

  function esc(str) {
    return String(str == null ? '' : str)
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;')
      .replace(/'/g, '&#39;');
  }

  function harnessShort(h) {
    switch (h) {
      case 'claude': return 'Cl';
      case 'codex': return 'Co';
      case 'pi-rpc': return 'Pi';
      case 'agy': return 'Ag';
      case 'werk': return 'Wk';
      default: return 'Ws';
    }
  }

  function sessionLabelOf(ses) {
    return ses ? (ses.sessionLabel || ses.name || '') : '';
  }

  function sessionDirOf(ses) {
    return ses ? (ses.dirName || ses.repo || '') : '';
  }

  function sessionBranchOf(ses) {
    return ses ? (ses.branchName || ses.branch || '') : '';
  }

  function renderRepoBranchHtml(dirName, branchName) {
    return (
      '<span class="meta-repo-branch">' +
        '<svg class="meta-svg" viewBox="0 0 16 16" aria-hidden="true"><use href="#i-repo"/></svg>' +
        '<span class="meta-txt">' + esc(dirName) + '</span>' +
        '<span class="meta-sep" aria-hidden="true">·</span>' +
        '<svg class="meta-svg" viewBox="0 0 16 16" aria-hidden="true"><use href="#i-branch"/></svg>' +
        '<span class="meta-txt">' + esc(branchName) + '</span>' +
      '</span>'
    );
  }

  function getDragSubLabel(payload) {
    if (!payload || !payload.sessionIds || !payload.sessionIds.length) {
      return '여기에 놓아 새 채팅방을 만듭니다';
    }
    return payload.label + ' (' + payload.sessionIds.length + '개 세션)으로 새 채팅방 만들기';
  }

  function syncDragVisualState() {
    var coreMount = document.getElementById('desktop-core-mount');
    if (!coreMount) return;
    var shell = coreMount.querySelector('.rc-shell');
    if (!shell) return;
    var active = Boolean(ui.dragPayload);
    shell.classList.toggle('is-rail-dragging', active);
    var subEl = shell.querySelector('.rc-new-room-drop-sub');
    if (subEl) {
      subEl.textContent = getDragSubLabel(ui.dragPayload);
    }
  }

  function readDragPayload(e) {
    if (ui.dragPayload && Array.isArray(ui.dragPayload.sessionIds) && ui.dragPayload.sessionIds.length) {
      return ui.dragPayload;
    }
    if (e && e.dataTransfer) {
      try {
        var raw = e.dataTransfer.getData('application/x-ws-drag');
        if (raw) {
          var parsed = JSON.parse(raw);
          if (parsed && Array.isArray(parsed.sessionIds)) return parsed;
        }
      } catch (err) {}
      var sid = e.dataTransfer.getData('text/ws-session-id') || e.dataTransfer.getData('text/plain');
      if (sid) {
        var ses = api.getSession(sid);
        return {
          kind: 'session',
          id: sid,
          label: ses ? sessionLabelOf(ses) : sid,
          sessionIds: [sid]
        };
      }
    }
    return null;
  }

  function showToast(msg) {
    var host = document.getElementById('toast-host');
    if (!host) return;
    var el = document.createElement('div');
    el.className = 'toast-pill';
    el.textContent = msg;
    host.appendChild(el);
    setTimeout(function () {
      if (el.parentNode) el.parentNode.removeChild(el);
    }, 3200);
  }

  function showPushPreview() {
    var host = document.getElementById('push-host');
    if (!host) return;
    host.classList.remove('is-hidden');
    host.innerHTML =
      '<div style="display:flex;align-items:center;justify-content:space-between;gap:8px;">' +
        '<strong style="font-size:12px;">Werkschaft 원격 알림</strong>' +
        '<button type="button" class="rc-chip-btn" id="btn-close-push">닫기</button>' +
      '</div>' +
      '<div style="font-size:12px;color:var(--wb-muted-fg);">새 원격 응답이 도착했습니다 · 탭하여 PWA 열기</div>' +
      '<div style="font-size:10.5px;color:var(--wb-subtle-fg);">보안 정책: 프롬프트·코드 원문은 잠금화면에 노출되지 않음</div>';
    var closeBtn = document.getElementById('btn-close-push');
    if (closeBtn) {
      closeBtn.addEventListener('click', function () {
        host.classList.add('is-hidden');
      });
    }
  }

  function getActiveTab(isDesktop) {
    if (isDesktop) return ui.desktopTab;
    return ui.mobileTab === 'serve' ? 'chats' : ui.mobileTab;
  }

  function setActiveTab(isDesktop, tab) {
    if (isDesktop) {
      ui.desktopTab = tab;
    } else {
      ui.mobileTab = tab === 'serve' ? 'chats' : tab;
      ui.mobilePane = 'list';
    }
  }

  function isHostExpanded(isDesktop, hostId) {
    var map = ui.expandedHosts[isDesktop ? 'desktop' : 'mobile'];
    if (Object.prototype.hasOwnProperty.call(map, hostId)) {
      return Boolean(map[hostId]);
    }
    if (isDesktop && hostId === 'host-0') return false;
    return true;
  }

  function toggleHostExpanded(isDesktop, hostId) {
    var key = isDesktop ? 'desktop' : 'mobile';
    var cur = isHostExpanded(isDesktop, hostId);
    ui.expandedHosts[key][hostId] = !cur;
  }

  /* ========================================================================
     1.5s Hold-to-Revoke Control (dashboard-style.md compliant)
     ======================================================================== */
  function attachHoldConfirm(btn, onConfirm) {
    if (!btn || typeof onConfirm !== 'function') return;
    var durationMs = 1500;
    var rafId = null;
    var startTs = 0;
    var active = false;
    var fill = btn.querySelector('.hold-btn-fill');
    var labelEl = btn.querySelector('.hold-btn-label');
    var defaultLabel = btn.getAttribute('data-label') || '길게 눌러 연결 해제 (1.5s)';

    function resetHold() {
      active = false;
      if (rafId) {
        cancelAnimationFrame(rafId);
        rafId = null;
      }
      if (fill) fill.style.width = '0%';
      if (labelEl) labelEl.textContent = defaultLabel;
    }

    function step(now) {
      if (!active) return;
      var elapsed = now - startTs;
      var pct = Math.min(100, (elapsed / durationMs) * 100);
      if (fill) fill.style.width = pct.toFixed(1) + '%';
      if (elapsed >= durationMs) {
        resetHold();
        onConfirm();
        return;
      }
      var rem = ((durationMs - elapsed) / 1000).toFixed(1);
      if (labelEl) labelEl.textContent = '해제 중... ' + rem + 's';
      rafId = requestAnimationFrame(step);
    }

    function beginHold(e) {
      if (active) return;
      if (window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches) {
        e.preventDefault();
        if (window.confirm('이 페어링 기기의 접근 권한을 즉시 해제할까요?')) {
          onConfirm();
        }
        return;
      }
      active = true;
      startTs = performance.now();
      rafId = requestAnimationFrame(step);
    }

    btn.addEventListener('pointerdown', function (e) {
      if (e.button !== 0) return;
      beginHold(e);
    });
    btn.addEventListener('pointerup', resetHold);
    btn.addEventListener('pointerleave', resetHold);
    btn.addEventListener('pointercancel', resetHold);
    btn.addEventListener('blur', resetHold);
    btn.addEventListener('keydown', function (e) {
      if ((e.key === ' ' || e.key === 'Enter') && !e.repeat) {
        e.preventDefault();
        beginHold(e);
      } else if (e.key === 'Escape') {
        resetHold();
      }
    });
    btn.addEventListener('keyup', function (e) {
      if (e.key === ' ' || e.key === 'Enter') {
        resetHold();
      }
    });
  }

  /* ========================================================================
     Left Session Rail (Faithful Werkschaft Layout + Green Hosted Fill + DnD)
     ======================================================================== */
  function renderDesktopRail(state) {
    var rail = document.getElementById('desktop-rail');
    if (!rail) return;

    var localSessions = state.sessions.filter(function (s) {
      return s.hostId === state.localHostId;
    });

    // Group by repo -> worktreeLabel + branch
    var repoMap = {};
    var repoOrder = [];
    localSessions.forEach(function (s) {
      if (!repoMap[s.repo]) {
        repoMap[s.repo] = { repo: s.repo, repoPath: s.repoPath, worktrees: {}, wtOrder: [] };
        repoOrder.push(s.repo);
      }
      var wtKey = s.branch + '::' + s.worktreeLabel;
      if (!repoMap[s.repo].worktrees[wtKey]) {
        repoMap[s.repo].worktrees[wtKey] = {
          branch: s.branch,
          worktreeLabel: s.worktreeLabel,
          sessions: []
        };
        repoMap[s.repo].wtOrder.push(wtKey);
      }
      repoMap[s.repo].worktrees[wtKey].sessions.push(s);
    });

    var currentSession = localSessions.find(function (s) { return s.current; }) || localSessions[0];
    var stageLabel = document.getElementById('stage-active-session-label');
    if (stageLabel && currentSession) {
      stageLabel.textContent = '활성 세션: ' + sessionLabelOf(currentSession) +
        ' · ' + api.BINDING_LABELS[currentSession.bindingMode];
    }

    var html =
      '<div class="rail-head">' +
        '<span class="rail-head-title">세션 레일</span>' +
        '<span class="rail-legend-pill" title="초록 채움 / 점 = remote_bound 원격 노출 ON">' +
          '<span class="rail-legend-dot"></span>원격 노출' +
        '</span>' +
      '</div>';

    repoOrder.forEach(function (repoKey) {
      var grp = repoMap[repoKey];
      var count = grp.wtOrder.reduce(function (acc, k) { return acc + grp.worktrees[k].sessions.length; }, 0);
      var wsActiveIds = [];
      grp.wtOrder.forEach(function (k) {
        grp.worktrees[k].sessions.forEach(function (s) {
          if (s.status !== 'stopped') wsActiveIds.push(s.id);
        });
      });

      html += '<section class="rws">';
      html +=
        '<div class="wsbar" draggable="' + String(wsActiveIds.length > 0) + '"' +
          ' data-drag-kind="workspace"' +
          ' data-drag-id="' + esc(grp.repo) + '"' +
          ' data-drag-label="' + esc(grp.repo) + '"' +
          ' data-drag-sids="' + esc(wsActiveIds.join(',')) + '"' +
          ' title="드래그해 ' + esc(grp.repo) + ' 전체 활성 세션(' + wsActiveIds.length + '개)을 채팅방에 추가">' +
          '<span class="drgrip" aria-hidden="true"><svg class="i" viewBox="0 0 16 16"><use href="#i-grip"/></svg></span>' +
          '<div class="wstog">' +
            '<span class="wsi"><svg class="i" viewBox="0 0 16 16"><use href="#i-repo"/></svg></span>' +
            '<span class="nm">' + esc(grp.repo) + '</span>' +
            '<span class="pp">' + esc(grp.repoPath) + '</span>' +
          '</div>' +
          '<span class="ct">' + count + '</span>' +
        '</div>';

      grp.wtOrder.forEach(function (wtKey) {
        var wt = grp.worktrees[wtKey];
        var brActiveIds = wt.sessions
          .filter(function (s) { return s.status !== 'stopped'; })
          .map(function (s) { return s.id; });
        var brLabel = grp.repo + ' · ' + wt.branch;

        html += '<div class="rwt">';
        html +=
          '<div class="wthd" draggable="' + String(brActiveIds.length > 0) + '"' +
            ' data-drag-kind="branch"' +
            ' data-drag-id="' + esc(grp.repo + '/' + wt.branch) + '"' +
            ' data-drag-dir="' + esc(grp.repo) + '"' +
            ' data-drag-branch="' + esc(wt.branch) + '"' +
            ' data-drag-label="' + esc(brLabel) + '"' +
            ' data-drag-sids="' + esc(brActiveIds.join(',')) + '"' +
            ' title="드래그해 ' + esc(wt.branch) + ' 브랜치 활성 세션(' + brActiveIds.length + '개)을 채팅방에 추가">' +
            '<span class="drgrip" aria-hidden="true"><svg class="i" viewBox="0 0 16 16"><use href="#i-grip"/></svg></span>' +
            '<svg class="i" viewBox="0 0 16 16"><use href="#i-branch"/></svg>' +
            '<span class="wt-label"><span class="br">' + esc(wt.branch) + '</span><span class="wf">· ' + esc(wt.worktreeLabel) + '</span></span>' +
          '</div>';
        html += '<div class="rsessions">';

        wt.sessions.forEach(function (ses) {
          var isRemote = ses.bindingMode === 'remote_bound';
          var isLocalOnly = ses.bindingMode === 'local_only';
          var cls = 'rs' +
            (ses.current ? ' cur' : '') +
            (ses.status === 'stopped' ? ' stopped' : '') +
            (ses.isHosted ? ' hosted-row' : '');

          var hostedMarkup = ses.isHosted
            ? '<span class="hosted' + (isRemote ? ' remote-on' : '') + '" title="' +
                (isRemote ? 'Hosted · 원격 노출 ON (remote_bound)' : 'Hosted · 원격 노출 OFF (' + ses.bindingMode + ')') +
              '"><svg class="i" viewBox="0 0 16 16"><use href="#i-hosted"/></svg></span>'
            : '';

          var nonHostedBadge = (!ses.isHosted && isRemote)
            ? '<span class="nonhost-remote-badge" title="비-Hosted · 원격 노출 ON (remote_bound)"></span>'
            : '';

          var localOnlyChip = isLocalOnly
            ? '<span class="rail-mode-chip" title="단톡방 로컬 전용 (Serve 원격 노출 OFF)">로컬전용</span>'
            : '';

          html +=
            '<div class="' + cls + '" draggable="true"' +
              ' data-rail-session-id="' + esc(ses.id) + '"' +
              ' data-drag-kind="session"' +
              ' data-drag-id="' + esc(ses.id) + '"' +
              ' data-drag-label="' + esc(sessionLabelOf(ses)) + '"' +
              ' data-drag-sids="' + esc(ses.id) + '"' +
              ' tabindex="0" title="드래그해 채팅방 추가 / 우클릭으로 원격 노출 설정">' +
              '<span class="drgrip" aria-hidden="true"><svg class="i" viewBox="0 0 16 16"><use href="#i-grip"/></svg></span>' +
              '<div class="drbody">' +
                '<div class="s1">' +
                  '<div class="rl">' +
                    '<span class="hiw">' +
                      '<span class="hb" data-h="' + esc(ses.harness) + '">' + esc(harnessShort(ses.harness)) + '</span>' +
                      nonHostedBadge +
                    '</span>' +
                    '<span class="rid lbl">' + esc(sessionLabelOf(ses)) + '</span>' +
                    hostedMarkup +
                    localOnlyChip +
                  '</div>' +
                  '<div class="drtail">' +
                    '<span class="drslot"><time class="when">' + esc(ses.when) + '</time></span>' +
                    '<span class="dracts">' +
                      '<button type="button" class="rail-more-btn" data-open-ctx="' + esc(ses.id) + '" aria-label="' + esc(sessionLabelOf(ses)) + ' 원격 메뉴 열기">⋯</button>' +
                    '</span>' +
                  '</div>' +
                '</div>' +
                '<div class="drmsg"><span class="s2">' + esc(ses.preview) + '</span></div>' +
              '</div>' +
            '</div>';
        });

        html += '</div></div>';
      });
      html += '</section>';
    });

    rail.innerHTML = html;

    // Bind row selection & contextmenu on session rows
    rail.querySelectorAll('[data-rail-session-id]').forEach(function (row) {
      var sid = row.getAttribute('data-rail-session-id');

      row.addEventListener('click', function (e) {
        if (e.target.closest('[data-open-ctx]')) return;
        api.selectSessionInRail(sid);
        renderAll();
      });

      row.addEventListener('contextmenu', function (e) {
        e.preventDefault();
        openRailContextMenu(sid, e.clientX, e.clientY);
      });
    });

    // Multi-level HTML5 dragstart/dragend on session, branch, and workspace rows
    rail.querySelectorAll('[data-drag-kind]').forEach(function (el) {
      el.addEventListener('dragstart', function (e) {
        e.stopPropagation();
        var sidsRaw = el.getAttribute('data-drag-sids') || '';
        var sids = sidsRaw ? sidsRaw.split(',').filter(Boolean) : [];
        if (!sids.length) {
          e.preventDefault();
          showToast('드래그할 수 있는 활성 세션이 없습니다.');
          return;
        }
        var payload = {
          kind: el.getAttribute('data-drag-kind'),
          id: el.getAttribute('data-drag-id') || '',
          label: el.getAttribute('data-drag-label') || '',
          dirName: el.getAttribute('data-drag-dir') || '',
          branchName: el.getAttribute('data-drag-branch') || '',
          sessionIds: sids
        };
        ui.dragPayload = payload;
        el.classList.add('is-dragging');
        if (e.dataTransfer) {
          e.dataTransfer.effectAllowed = 'copy';
          e.dataTransfer.setData('application/x-ws-drag', JSON.stringify(payload));
          e.dataTransfer.setData('text/ws-session-id', sids[0]);
          e.dataTransfer.setData('text/plain', payload.label);
        }
        syncDragVisualState();
      });

      el.addEventListener('dragend', function (e) {
        e.stopPropagation();
        ui.dragPayload = null;
        el.classList.remove('is-dragging');
        document.querySelectorAll('.drop-target-active').forEach(function (t) {
          t.classList.remove('drop-target-active');
        });
        syncDragVisualState();
      });
    });

    rail.querySelectorAll('[data-open-ctx]').forEach(function (btn) {
      btn.addEventListener('click', function (e) {
        e.stopPropagation();
        var sid = btn.getAttribute('data-open-ctx');
        var rect = btn.getBoundingClientRect();
        openRailContextMenu(sid, rect.right + 6, rect.top);
      });
    });
  }

  function openRailContextMenu(sessionId, x, y) {
    var session = api.getSession(sessionId);
    var menu = document.getElementById('rail-ctx-menu');
    if (!session || !menu) return;

    ui.ctxMenuSessionId = sessionId;
    var isRemote = session.bindingMode === 'remote_bound';
    var state = api.getState();
    var groups = state.conversations.filter(function (c) { return c.kind === 'group'; });
    var targetGroup = groups[0];

    var html =
      '<div class="ctx-header">' + esc(session.name) + ' · ' + esc(api.BINDING_LABELS[session.bindingMode]) + '</div>' +
      '<button type="button" class="ctx-item" id="ctx-toggle-remote">' +
        '<span>원격 채팅 노출 (Remote Serve)</span>' +
        '<span class="switch-pill' + (isRemote ? ' is-on' : '') + '"></span>' +
      '</button>' +
      '<div class="ctx-divider"></div>';

    if (targetGroup) {
      html +=
        '<button type="button" class="ctx-item" data-ctx-add-group="' + esc(targetGroup.conv_id) + '">' +
          '<span>단톡방에 추가 (' + esc(targetGroup.title) + ')</span>' +
          '<span style="font-size:10.5px;color:var(--wb-muted-fg);">+ 추가</span>' +
        '</button>';
    }

    menu.innerHTML = html;
    menu.classList.remove('is-hidden');

    var left = Math.min(window.innerWidth - 252, Math.max(8, x));
    var top = Math.min(window.innerHeight - 160, Math.max(8, y));
    menu.style.left = left + 'px';
    menu.style.top = top + 'px';

    var toggleBtn = document.getElementById('ctx-toggle-remote');
    if (toggleBtn) {
      toggleBtn.addEventListener('click', function () {
        var nextOn = !isRemote;
        api.setSessionRemoteExposure(sessionId, nextOn);
        closeRailContextMenu();
        showToast(nextOn
          ? session.name + ': 원격 채팅 노출 ON (remote_bound)'
          : session.name + ': 원격 채팅 노출 OFF');
        renderAll();
      });
    }

    menu.querySelectorAll('[data-ctx-add-group]').forEach(function (btn) {
      btn.addEventListener('click', function () {
        var cid = btn.getAttribute('data-ctx-add-group');
        var res = api.addSessionToGroup(cid, sessionId, false);
        closeRailContextMenu();
        if (res.ok) {
          api.selectConversation(cid);
          showToast(res.toastMessage || '단톡방에 추가했습니다.');
          renderAll();
        }
      });
    });
  }

  function closeRailContextMenu() {
    var menu = document.getElementById('rail-ctx-menu');
    if (menu) menu.classList.add('is-hidden');
    ui.ctxMenuSessionId = null;
  }

  /* ========================================================================
     Shared 3-Column Drawer / Mobile Stacked Renderer
     ======================================================================== */
  function renderConversationCardHtml(conv, state) {
    var isSelected = conv.conv_id === state.selectedConvId;
    var lastMsg = conv.messages[conv.messages.length - 1];
    var preview = lastMsg ? lastMsg.text : '대화 없음';
    var members = conv.memberSessionIds.map(function (id) {
      return state.sessions.find(function (s) { return s.id === id; });
    }).filter(Boolean);

    var muteIcon = conv.muted
      ? '<span class="rc-mute-icon" title="음소거"><svg class="meta-svg" viewBox="0 0 16 16" aria-hidden="true"><use href="#i-mute"/></svg></span>'
      : '';
    var unreadPill = conv.unreadCount > 0
      ? '<span class="badge-chip badge-unread">' + conv.unreadCount + '</span>'
      : '';

    if (conv.kind === 'group') {
      var memberNames = members.map(sessionLabelOf).join(', ');
      var lastPrefix = '';
      if (lastMsg && lastMsg.senderType === 'agent' && lastMsg.sessionId) {
        var ls = state.sessions.find(function (s) { return s.id === lastMsg.sessionId; });
        if (ls) lastPrefix = sessionLabelOf(ls) + ': ';
      } else if (lastMsg && lastMsg.senderType === 'user') {
        lastPrefix = '나: ';
      }

      return (
        '<button type="button" class="rc-conv-item' + (isSelected ? ' is-selected' : '') + '" data-select-conv="' + esc(conv.conv_id) + '" data-drop-conv="' + esc(conv.conv_id) + '">' +
          '<div class="rc-conv-top">' +
            '<span class="rc-conv-title-row">' +
              '<span class="rc-group-icon" aria-hidden="true"><svg class="meta-svg" viewBox="0 0 16 16"><use href="#i-group"/></svg></span>' +
              '<span class="rc-conv-name">' + esc(conv.title) + '</span>' +
              '<span class="rc-member-count">' + members.length + '명</span>' +
            '</span>' +
            '<span class="rc-conv-badges">' +
              '<span class="rc-conv-drop-cue">이 채팅방에 추가</span>' +
              (conv.loopPaused ? '<span class="badge-chip badge-loop">max_hops=' + conv.maxHops + '</span>' : '') +
              (conv.autoFlush ? '<span class="badge-chip badge-flush">Auto-Flush</span>' : '') +
              muteIcon +
              unreadPill +
            '</span>' +
          '</div>' +
          '<div class="rc-conv-sub">' +
            '<span class="rc-conv-context">' + esc(memberNames) + '</span>' +
          '</div>' +
          '<div class="rc-conv-preview">' + esc(lastPrefix + preview) + '</div>' +
        '</button>'
      );
    }

    var ses = members[0];
    var host = ses ? state.hosts.find(function (x) { return x.id === ses.hostId; }) : null;
    var sesLabel = ses ? sessionLabelOf(ses) : conv.title;
    var contextText = '';
    if (ses) {
      contextText = (host && !host.isLocal)
        ? host.name + ' · ' + sessionDirOf(ses) + ' / ' + sessionBranchOf(ses)
        : sessionDirOf(ses) + ' · ' + sessionBranchOf(ses);
    }
    var isStopped = Boolean(conv.readOnly || (ses && ses.status === 'stopped'));
    var isCli = Boolean(ses && ses.adapterType === 'manual-poll');

    return (
      '<button type="button" class="rc-conv-item' + (isStopped ? ' is-stopped' : '') + (isSelected ? ' is-selected' : '') + '" data-select-conv="' + esc(conv.conv_id) + '"' + (isStopped ? '' : ' data-drop-conv="' + esc(conv.conv_id) + '"') + '>' +
        '<div class="rc-conv-top">' +
          '<span class="rc-conv-title-row">' +
            (ses ? '<span class="hb hb-sm" data-h="' + esc(ses.harness) + '">' + esc(harnessShort(ses.harness)) + '</span>' : '') +
            '<span class="rc-conv-name">' + esc(sesLabel) + '</span>' +
          '</span>' +
          '<span class="rc-conv-badges">' +
            (isStopped ? '' : '<span class="rc-conv-drop-cue">이 채팅방에 추가</span>') +
            (isCli ? '<span class="badge-chip badge-cli" title="CLI 수동 폴링">CLI</span>' : '') +
            (isStopped ? '<span class="badge-chip">종료됨</span>' : '') +
            muteIcon +
            unreadPill +
          '</span>' +
        '</div>' +
        (contextText
          ? '<div class="rc-conv-sub"><span class="rc-conv-context">' + esc(contextText) + '</span></div>'
          : '') +
        '<div class="rc-conv-preview">' + esc(preview) + '</div>' +
      '</button>'
    );
  }

  function renderChatListCol(state, isDesktop) {
    var viewportKey = isDesktop ? 'desktop' : 'mobile';
    var visible = api.getVisibleConversations(viewportKey);
    var activeConvs = visible.filter(function (c) { return !c.readOnly; });
    var stoppedConvs = visible.filter(function (c) { return Boolean(c.readOnly); });

    var html =
      '<div class="rc-mid-header">' +
        '<h2 class="rc-mid-title">채팅 (' + activeConvs.length + ')</h2>' +
        '<div class="rc-mid-actions">' +
          '<button type="button" class="rc-chip-btn is-primary" data-action="open-create-group">+ 새 단톡방</button>' +
        '</div>' +
      '</div>' +
      '<div class="rc-mid-scroll">' +
        (isDesktop
          ? '<div class="rc-new-room-dropzone" data-drop-new-room="1">' +
              '<span class="rc-new-room-drop-title">+ 여기에 놓아 새 채팅방 만들기</span>' +
              '<span class="rc-new-room-drop-sub">' + esc(getDragSubLabel(ui.dragPayload)) + '</span>' +
            '</div>'
          : '');

    activeConvs.forEach(function (conv) {
      html += renderConversationCardHtml(conv, state);
    });

    if (stoppedConvs.length) {
      html += '<div class="rc-section-label">종료됨 (읽기 전용)</div>';
      stoppedConvs.forEach(function (conv) {
        html += renderConversationCardHtml(conv, state);
      });
    }

    html += '</div>';
    return html;
  }

  function renderAddressBookCol(state, isDesktop) {
    var hostCount = state.hosts.length;
    var sessionCount = state.sessions.filter(function (s) {
      return isDesktop ? true : s.bindingMode === 'remote_bound';
    }).length;

    var html =
      '<div class="rc-mid-header">' +
        '<h2 class="rc-mid-title">주소록</h2>' +
        '<div class="rc-mid-actions">' +
          '<button type="button" class="rc-chip-btn" data-action="open-snapshot" title="주소록 백업 및 가져오기 (QR·텍스트)">백업/가져오기</button>' +
        '</div>' +
      '</div>' +
      '<div class="rc-mid-scroll">' +
        '<div class="ab-summary">' + hostCount + ' PC · ' + sessionCount + ' 세션</div>';

    state.hosts.forEach(function (host) {
      var hostSessions = state.sessions.filter(function (s) {
        if (s.hostId !== host.id) return false;
        return isDesktop ? true : s.bindingMode === 'remote_bound';
      });
      var expanded = isHostExpanded(isDesktop, host.id);

      html +=
        '<div class="ab-host-card">' +
          '<button type="button" class="ab-host-toggle" data-toggle-host="' + esc(host.id) + '" aria-expanded="' + String(expanded) + '">' +
            '<div class="ab-host-meta">' +
              '<span class="ab-host-name">' + esc(host.name) + '</span>' +
              '<span class="ab-host-sub">' + esc(host.os) + ' · ' + hostSessions.length + '세션</span>' +
            '</div>' +
            '<span class="badge-chip' + (host.online ? ' badge-ok' : '') + '">' + (expanded ? '▾' : '▸') + '</span>' +
          '</button>';

      if (expanded) {
        html += '<div class="ab-host-list">';
        if (!hostSessions.length) {
          html += '<div style="font-size:11px;color:var(--wb-subtle-fg);padding:4px 8px;">노출된 원격 세션이 없습니다.</div>';
        }
        hostSessions.forEach(function (ses) {
          var isLocalRemote = host.isLocal && ses.bindingMode === 'remote_bound';
          var isLocalOnly = host.isLocal && ses.bindingMode === 'local_only';
          var isCli = ses.adapterType === 'manual-poll';
          var isStopped = ses.status === 'stopped';

          var tagsHtml = '';
          if (isCli) {
            tagsHtml += '<span class="badge-chip badge-cli" title="CLI 수동 폴링 (mailbox.recv)">CLI</span>';
          }
          if (isLocalOnly) {
            tagsHtml += '<span class="badge-chip badge-local-only" title="로컬 단톡방 전용">로컬전용</span>';
          }
          if (isStopped) {
            tagsHtml += '<span class="badge-chip">종료됨</span>';
          }

          html +=
            '<button type="button" class="ab-session-row' + (isStopped ? ' is-stopped' : '') + '" data-ab-open-session="' + esc(ses.id) + '">' +
              '<div class="ab-session-line1">' +
                '<span class="ab-session-left">' +
                  '<span class="hiw">' +
                    '<span class="hb" data-h="' + esc(ses.harness) + '">' + esc(harnessShort(ses.harness)) + '</span>' +
                    (isLocalRemote ? '<span class="ab-remote-dot" title="원격 노출 ON"></span>' : '') +
                  '</span>' +
                  '<span class="ab-session-title">' + esc(sessionLabelOf(ses)) + '</span>' +
                '</span>' +
                (tagsHtml ? '<span class="ab-session-tags">' + tagsHtml + '</span>' : '') +
              '</div>' +
              '<div class="ab-session-line2">' +
                renderRepoBranchHtml(sessionDirOf(ses), sessionBranchOf(ses)) +
              '</div>' +
            '</button>';
        });
        html += '</div>';
      }
      html += '</div>';
    });

    html += '</div>';
    return html;
  }

  function renderServeCol(state) {
    var serve = state.serve;
    var remainingSec = Math.max(0, Math.floor((serve.pairToken.expiresAt - Date.now()) / 1000));
    var mm = String(Math.floor(remainingSec / 60)).padStart(2, '0');
    var ss = String(remainingSec % 60).padStart(2, '0');
    var qrFg = ui.theme === 'light' ? '#141518' : '#141518';
    var qrBg = ui.theme === 'light' ? '#ffffff' : '#e7e7e4';
    var qrSvg = api.buildQrSvg(serve.pairToken.uri, { size: 132, fg: qrFg, bg: qrBg });

    var localSessions = state.sessions.filter(function (s) {
      return s.hostId === state.localHostId && s.status !== 'stopped';
    });

    var healthBadge = serve.healthStatus === 'ok'
      ? '<span class="badge-chip badge-ok">200 OK · ' + serve.healthLatencyMs + 'ms</span>'
      : '<span class="badge-chip badge-loop">연결 오류 · 401</span>';

    var html =
      '<div class="rc-mid-header">' +
        '<h2 class="rc-mid-title">Serve 설정</h2>' +
        '<span class="badge-chip badge-ok">릴레이 활성</span>' +
      '</div>' +
      '<div class="rc-mid-scroll">' +
        // 1. Deploy to Cloudflare / npx wrangler deploy guide + /v1/health
        '<div class="serve-card">' +
          '<h3 class="serve-card-title">Cloudflare Worker 릴레이 ' + healthBadge + '</h3>' +
          '<div class="serve-subtabs">' +
            '<button type="button" class="serve-subtab' + (serve.deployTab === 'button' ? ' is-active' : '') + '" data-serve-tab="button">Deploy to Cloudflare</button>' +
            '<button type="button" class="serve-subtab' + (serve.deployTab === 'cli' ? ' is-active' : '') + '" data-serve-tab="cli">wrangler CLI</button>' +
          '</div>' +
          (serve.deployTab === 'button'
            ? '<div style="font-size:11px;color:var(--wb-muted-fg);">개인 Cloudflare 계정에 Durable Object 릴레이를 1클릭 배포한 뒤 아래 URL과 토큰을 입력하세요.</div>'
            : '<div class="serve-code-box">npx wrangler deploy --name ws-relay-seoul</div>') +
          '<div>' +
            '<label class="serve-field-label" for="serve-worker-url">Worker URL</label>' +
            '<input id="serve-worker-url" class="serve-input" type="text" value="' + esc(serve.workerUrl) + '" />' +
          '</div>' +
          '<div>' +
            '<label class="serve-field-label" for="serve-host-token">HOST_TOKEN</label>' +
            '<input id="serve-host-token" class="serve-input" type="password" value="' + esc(serve.hostToken) + '" />' +
          '</div>' +
          '<div class="serve-health-row">' +
            '<span style="font-size:10.5px;color:var(--wb-subtle-fg);">GET /v1/health</span>' +
            '<button type="button" class="rc-chip-btn is-primary" data-action="check-health">연결 테스트</button>' +
          '</div>' +
        '</div>' +

        // 2. One-time ws-pair://v1 QR + copyable URI + 5m timer
        '<div class="serve-card">' +
          '<h3 class="serve-card-title">1회용 기기 페어링 <span class="badge-chip" id="serve-qr-countdown">' + mm + ':' + ss + '</span></h3>' +
          '<div class="qr-wrap">' +
            '<div class="qr-frame">' + qrSvg + '</div>' +
            '<div class="serve-code-box">' + esc(serve.pairToken.uri) + '</div>' +
            '<div style="display:flex;gap:6px;width:100%;justify-content:center;">' +
              '<button type="button" class="rc-chip-btn" data-action="copy-pair-uri">URI 복사</button>' +
              '<button type="button" class="rc-chip-btn is-primary" data-action="regen-pair-uri">재발급</button>' +
            '</div>' +
          '</div>' +
        '</div>' +

        // 3. Paired devices with 1.5s hold-to-revoke
        '<div class="serve-card">' +
          '<h3 class="serve-card-title">페어링된 기기 (' + state.pairedDevices.length + ')</h3>' +
          state.pairedDevices.map(function (dev) {
            return (
              '<div class="serve-device-row">' +
                '<div class="serve-device-top">' +
                  '<span class="serve-device-name">' + esc(dev.name) + '</span>' +
                  '<span class="badge-chip">' + esc(dev.kind) + '</span>' +
                '</div>' +
                '<div class="serve-device-sub">' + esc(dev.lastSeen) + '</div>' +
                '<button type="button" class="hold-btn" data-hold-revoke="' + esc(dev.id) + '" data-label="길게 눌러 연결 해제 (1.5s)">' +
                  '<span class="hold-btn-fill"></span>' +
                  '<span class="hold-btn-label">길게 눌러 연결 해제 (1.5s)</span>' +
                '</button>' +
              '</div>'
            );
          }).join('') +
        '</div>' +

        // 4. Local Session Remote Exposure list synchronized with Rail
        '<div class="serve-card">' +
          '<h3 class="serve-card-title">이 PC 세션 원격 노출</h3>' +
          localSessions.map(function (ses) {
            var isOn = ses.bindingMode === 'remote_bound';
            return (
              '<div class="serve-expose-row">' +
                '<div style="display:flex;align-items:center;gap:6px;min-width:0;">' +
                  '<span class="hb" data-h="' + esc(ses.harness) + '">' + esc(harnessShort(ses.harness)) + '</span>' +
                  '<div style="min-width:0;display:flex;flex-direction:column;gap:1px;">' +
                    '<span style="font-size:11.5px;font-weight:600;white-space:nowrap;overflow:hidden;text-overflow:ellipsis;">' + esc(sessionLabelOf(ses)) + '</span>' +
                    '<span style="font-size:10px;color:var(--wb-subtle-fg);white-space:nowrap;overflow:hidden;text-overflow:ellipsis;">' + esc(sessionDirOf(ses) + ' · ' + sessionBranchOf(ses)) + '</span>' +
                  '</div>' +
                '</div>' +
                '<button type="button" data-serve-toggle-session="' + esc(ses.id) + '" aria-pressed="' + String(isOn) + '" title="원격 채팅 노출 토글">' +
                  '<span class="switch-pill' + (isOn ? ' is-on' : '') + '"></span>' +
                '</button>' +
              '</div>'
            );
          }).join('') +
        '</div>' +
      '</div>';

    return html;
  }

  function renderChatTimelineCol(state, isDesktop) {
    var conv = state.conversations.find(function (c) { return c.conv_id === state.selectedConvId; }) ||
      api.getVisibleConversations(isDesktop ? 'desktop' : 'mobile')[0];

    if (!conv) {
      return '<div class="rc-chat-col" style="align-items:center;justify-content:center;color:var(--wb-muted-fg);">표시할 대화가 없습니다.</div>';
    }

    var members = conv.memberSessionIds.map(function (sid) {
      return state.sessions.find(function (s) { return s.id === sid; });
    }).filter(Boolean);

    var titleHtml = '';
    if (conv.kind === 'dm') {
      var dmSes = members[0];
      var dmHost = dmSes ? state.hosts.find(function (x) { return x.id === dmSes.hostId; }) : null;
      var dmLabel = dmSes ? sessionLabelOf(dmSes) : conv.title;
      var dmCli = dmSes && dmSes.adapterType === 'manual-poll';
      var dmStopped = Boolean(conv.readOnly || (dmSes && dmSes.status === 'stopped'));
      titleHtml =
        '<div class="rc-chat-title-stack">' +
          '<div class="rc-chat-title-line">' +
            (dmSes ? '<span class="hb hb-sm" data-h="' + esc(dmSes.harness) + '">' + esc(harnessShort(dmSes.harness)) + '</span>' : '') +
            '<h3 class="rc-chat-title">' + esc(dmLabel) + '</h3>' +
            (dmCli ? '<span class="badge-chip badge-cli">CLI</span>' : '') +
            (dmStopped ? '<span class="badge-chip">종료됨</span>' : '') +
          '</div>' +
          (dmSes
            ? '<div class="rc-chat-subtitle">' +
                (dmHost && !dmHost.isLocal
                  ? '<span class="rc-chat-subtitle-host">' + esc(dmHost.name) + '</span><span class="meta-sep" aria-hidden="true">·</span>'
                  : '') +
                renderRepoBranchHtml(sessionDirOf(dmSes), sessionBranchOf(dmSes)) +
              '</div>'
            : '') +
        '</div>';
    } else {
      titleHtml =
        '<div class="rc-chat-title-line">' +
          '<span class="rc-group-icon" aria-hidden="true"><svg class="meta-svg" viewBox="0 0 16 16"><use href="#i-group"/></svg></span>' +
          '<h3 class="rc-chat-title">' + esc(conv.title) + '</h3>' +
          '<span class="rc-member-count">' + members.length + '명</span>' +
        '</div>';
    }

    var headerHtml =
      '<div class="rc-chat-header">' +
        '<div class="rc-chat-head-top">' +
          '<div class="rc-chat-title-wrap">' +
            '<button type="button" class="rc-mobile-back" data-action="mobile-back">← 목록</button>' +
            titleHtml +
          '</div>' +
          '<div class="rc-chat-controls">' +
            '<button type="button" class="rc-toggle-pill' + (conv.muted ? ' is-warn' : '') + '" data-action="toggle-mute">' +
              (conv.muted ? '음소거 ON' : '음소거') +
            '</button>' +
            (conv.kind === 'group'
              ? '<button type="button" class="rc-toggle-pill' + (conv.autoFlush ? ' is-on' : '') + '" data-action="toggle-autoflush">Auto-Flush: ' +
                  (conv.autoFlush ? 'ON' : 'OFF') +
                '</button>' +
                '<button type="button" class="rc-chip-btn is-primary" data-action="open-add-member">+ 멤버 추가</button>'
              : '') +
          '</div>' +
        '</div>';

    if (conv.kind === 'group') {
      headerHtml += '<div class="rc-member-bar">';
      members.forEach(function (m) {
        var h = state.hosts.find(function (x) { return x.id === m.hostId; });
        var isLocalOnly = m.bindingMode === 'local_only';
        var dir = sessionDirOf(m);
        var br = sessionBranchOf(m);
        var pillTooltip = (h && !h.isLocal ? h.name + ' · ' : '') + dir + ' · ' + br + (isLocalOnly ? ' (로컬 전용)' : '');
        var pillSubHint = (h && !h.isLocal) ? (h.shortName + ' · ' + dir) : (dir + ' · ' + br);
        headerHtml +=
          '<span class="member-pill" title="' + esc(pillTooltip) + '">' +
            '<span class="hb" data-h="' + esc(m.harness) + '" style="width:18px;height:13px;font-size:8.5px;">' + esc(harnessShort(m.harness)) + '</span>' +
            '<strong>' + esc(sessionLabelOf(m)) + '</strong>' +
            '<span class="member-pill-sub">' + esc(pillSubHint) + '</span>' +
            (isLocalOnly ? '<span class="member-pill-mode is-local">로컬 전용</span>' : '') +
            '<button type="button" class="member-pill-remove" data-remove-member="' + esc(m.id) + '" title="멤버 제외" aria-label="' + esc(sessionLabelOf(m)) + ' 제외">×</button>' +
          '</span>';
      });
      if (isDesktop) {
        headerHtml +=
          '<div class="rc-drop-zone" data-drop-conv="' + esc(conv.conv_id) + '">' +
            '+ 세션·브랜치·워크스페이스 드래그' +
          '</div>';
      }
      headerHtml += '</div>';
    }
    headerHtml += '</div>';

    // Reconnect Flush 1-tap confirmation bar
    var flushHtml = '';
    if (conv.pendingFlushEvents && conv.pendingFlushEvents.length > 0) {
      flushHtml =
        '<div class="rc-flush-bar">' +
          '<span class="rc-flush-text">오프라인 중 도착한 ' + conv.pendingFlushEvents.length + '건의 응답을 단톡방 멤버에게 전달할까요?</span>' +
          '<div class="rc-flush-actions">' +
            '<button type="button" class="btn-solid" data-flush-action="deliver">전달하기</button>' +
            '<button type="button" class="btn-tonal" data-flush-action="skip">건너뛰기</button>' +
          '</div>' +
        '</div>';
    }

    // Group loop guard banner (max_hops = 4)
    var loopHtml = '';
    if (conv.kind === 'group' && conv.loopPaused) {
      loopHtml =
        '<div class="rc-loop-banner">' +
          '<div>' +
            '<div class="rc-loop-title">max_hops = ' + conv.maxHops + ' 도달 · 에이전트 연속 응답 자동 일시정지</div>' +
            '<div class="rc-loop-sub">무한 릴레이 루프 방지를 위해 사람 확인 전까지 자동 연쇄 호출이 멈춰 있습니다.</div>' +
          '</div>' +
          '<div class="rc-flush-actions">' +
            '<button type="button" class="btn-solid" data-action="continue-hops">+4 hops 계속</button>' +
            '<button type="button" class="btn-tonal" data-action="toggle-mute">' + (conv.muted ? '음소거 해제' : '음소거') + '</button>' +
          '</div>' +
        '</div>';
    }

    // Messages
    var msgHtml = '<div class="rc-messages" data-msg-scroll="1">';
    conv.messages.forEach(function (msg) {
      if (msg.senderType === 'system') {
        msgHtml += '<div class="msg-row is-system"><div class="msg-system-pill">' + esc(msg.text) + '</div></div>';
        return;
      }

      var senderSession = msg.sessionId
        ? state.sessions.find(function (s) { return s.id === msg.sessionId; })
        : null;
      var host = state.hosts.find(function (h) { return h.id === msg.hostId; });
      var isUser = msg.senderType === 'user';

      msgHtml +=
        '<div class="msg-row ' + (isUser ? 'is-user' : 'is-agent') + '">' +
          '<div class="msg-meta">' +
            '<strong>' + esc(isUser ? msg.senderName : (senderSession ? sessionLabelOf(senderSession) : '에이전트')) + '</strong>' +
            (host && !host.isLocal ? '<span>· ' + esc(host.name) + '</span>' : '') +
            '<span>· ' + esc(msg.ts) + '</span>' +
            '<span>· <code>' + esc(msg.event_id) + '</code></span>' +
          '</div>' +
          '<div class="msg-bubble">' + esc(msg.text) + '</div>';

      // Manual-poll pending vs CLI received indicator
      if (isUser && msg.consumed_by_cli && msg.consumed_by_cli !== 'n/a') {
        if (msg.consumed_by_cli === 'pending') {
          msgHtml +=
            '<div class="msg-poll-footer">' +
              '<span class="poll-badge is-pending">대기열 보관 · 미수신</span>' +
              '<button type="button" class="poll-recv-btn" data-simulate-recv="' + esc(msg.event_id) + '">mailbox.recv 시뮬레이션</button>' +
            '</div>';
        } else {
          msgHtml +=
            '<div class="msg-poll-footer">' +
              '<span class="poll-badge is-received">CLI 수신 확인' + (msg.receivedAt ? ' (' + esc(msg.receivedAt) + ')' : '') + '</span>' +
            '</div>';
        }
      }

      msgHtml += '</div>';
    });

    // Neutral 1:1 Turn-End Status Divider ((1556)=a) — never shown in groups
    if (conv.kind === 'dm' && conv.turnNotice) {
      msgHtml +=
        '<div class="turn-end-divider">' +
          '<span>' + esc(conv.turnNotice.text) + ' (' + esc(conv.turnNotice.ts) + ')</span>' +
        '</div>';
    }
    msgHtml += '</div>';

    var draft = ui.composerDrafts[conv.conv_id] || '';
    var composerHtml =
      '<div class="rc-composer">' +
        '<textarea class="rc-composer-input" rows="1" data-composer-conv="' + esc(conv.conv_id) + '"' +
          (conv.readOnly ? ' disabled placeholder="종료된 세션은 읽기 전용입니다."' : ' placeholder="메시지를 입력하세요 (@세션명으로 특정 에이전트 호출 · Enter 전송)"') +
        '>' + esc(draft) + '</textarea>' +
        '<button type="button" class="rc-send-btn" data-action="send-msg"' + (conv.readOnly ? ' disabled' : '') + '>전송</button>' +
      '</div>';

    return (
      '<section class="rc-chat-col" data-drop-conv="' + esc(conv.conv_id) + '" aria-label="대화 타임라인">' +
        headerHtml +
        flushHtml +
        loopHtml +
        msgHtml +
        composerHtml +
      '</section>'
    );
  }

  function renderRemoteChatCore(mountEl, isDesktop) {
    if (!mountEl) return;
    var state = api.getState();
    var activeTab = getActiveTab(isDesktop);
    var visibleConvs = api.getVisibleConversations(isDesktop ? 'desktop' : 'mobile');
    var totalUnread = visibleConvs.reduce(function (sum, c) { return sum + (c.unreadCount || 0); }, 0);

    var midHtml = '';
    if (activeTab === 'chats') {
      midHtml = renderChatListCol(state, isDesktop);
    } else if (activeTab === 'addressbook') {
      midHtml = renderAddressBookCol(state, isDesktop);
    } else if (activeTab === 'serve' && isDesktop) {
      midHtml = renderServeCol(state);
    }

    var chatHtml = renderChatTimelineCol(state, isDesktop);
    var paneAttr = !isDesktop ? ' data-mobile-pane="' + esc(ui.mobilePane) + '"' : '';

    var coreHtml =
      '<div class="rc-shell"' + paneAttr + '>' +
        '<nav class="rc-icon-rail" aria-label="원격 채팅 내비게이션">' +
          '<div class="rc-rail-group">' +
            '<button type="button" class="rc-rail-btn' + (activeTab === 'chats' ? ' is-active' : '') + '" data-nav-tab="chats">' +
              (totalUnread > 0 ? '<span class="rc-unread-pill">' + totalUnread + '</span>' : '') +
              '<span class="rc-rail-glyph" aria-hidden="true">💬</span>' +
              '<span class="rc-rail-label">채팅</span>' +
            '</button>' +
            '<button type="button" class="rc-rail-btn' + (activeTab === 'addressbook' ? ' is-active' : '') + '" data-nav-tab="addressbook">' +
              '<span class="rc-rail-glyph" aria-hidden="true">📒</span>' +
              '<span class="rc-rail-label">주소록</span>' +
            '</button>' +
          '</div>' +
          '<div class="rc-rail-group">' +
            '<button type="button" class="rc-rail-btn" data-action="open-pair-modal" title="새 PC 페어링 추가 (ws-pair://v1)">' +
              '<span class="rc-rail-glyph" aria-hidden="true">＋</span>' +
              '<span class="rc-rail-label">PC 추가</span>' +
            '</button>' +
            (isDesktop
              ? '<button type="button" class="rc-rail-btn' + (activeTab === 'serve' ? ' is-active' : '') + '" data-nav-tab="serve" title="이 PC 원격 Serve 설정">' +
                  '<span class="rc-serve-dot" aria-hidden="true"></span>' +
                  '<span class="rc-rail-glyph" aria-hidden="true">📡</span>' +
                  '<span class="rc-rail-label">Serve</span>' +
                '</button>'
              : '') +
          '</div>' +
        '</nav>' +
        '<div class="rc-mid-col">' + midHtml + '</div>' +
        chatHtml +
      '</div>';

    mountEl.innerHTML = coreHtml;

    // Bind navigation
    mountEl.querySelectorAll('[data-nav-tab]').forEach(function (btn) {
      btn.addEventListener('click', function () {
        setActiveTab(isDesktop, btn.getAttribute('data-nav-tab'));
        renderAll();
      });
    });

    // Conversation select
    mountEl.querySelectorAll('[data-select-conv]').forEach(function (btn) {
      btn.addEventListener('click', function () {
        var cid = btn.getAttribute('data-select-conv');
        api.selectConversation(cid);
        if (!isDesktop) ui.mobilePane = 'chat';
        renderAll();
      });
    });

    // Mobile back button
    mountEl.querySelectorAll('[data-action="mobile-back"]').forEach(function (btn) {
      btn.addEventListener('click', function () {
        ui.mobilePane = 'list';
        renderAll();
      });
    });

    // Address book host expand/collapse + session click
    mountEl.querySelectorAll('[data-toggle-host]').forEach(function (btn) {
      btn.addEventListener('click', function () {
        toggleHostExpanded(isDesktop, btn.getAttribute('data-toggle-host'));
        renderAll();
      });
    });

    mountEl.querySelectorAll('[data-ab-open-session]').forEach(function (btn) {
      btn.addEventListener('click', function () {
        var sid = btn.getAttribute('data-ab-open-session');
        var ses = api.getSession(sid);
        if (!ses) return;
        if (ses.bindingMode === 'unbound') {
          api.setSessionRemoteExposure(sid, true);
          showToast(ses.name + ': 원격 채팅 노출을 ON으로 전환하고 대화를 열었습니다.');
        } else {
          var st = api.getState();
          var dm = st.conversations.find(function (c) {
            return c.kind === 'dm' && c.memberSessionIds[0] === sid;
          });
          if (dm) api.selectConversation(dm.conv_id);
        }
        setActiveTab(isDesktop, 'chats');
        if (!isDesktop) ui.mobilePane = 'chat';
        renderAll();
      });
    });

    // Modals from core actions
    mountEl.querySelectorAll('[data-action="open-pair-modal"]').forEach(function (btn) {
      btn.addEventListener('click', function () {
        ui.modal = { kind: 'pair' };
        renderModal();
      });
    });

    mountEl.querySelectorAll('[data-action="open-create-group"]').forEach(function (btn) {
      btn.addEventListener('click', function () {
        ui.modal = { kind: 'create-group' };
        renderModal();
      });
    });

    mountEl.querySelectorAll('[data-action="open-add-member"]').forEach(function (btn) {
      btn.addEventListener('click', function () {
        ui.modal = { kind: 'add-member', convId: api.getState().selectedConvId };
        renderModal();
      });
    });

    mountEl.querySelectorAll('[data-action="open-snapshot"]').forEach(function (btn) {
      btn.addEventListener('click', function () {
        ui.modal = { kind: 'snapshot' };
        renderModal();
      });
    });

    // Group & DM toggles
    mountEl.querySelectorAll('[data-action="toggle-mute"]').forEach(function (btn) {
      btn.addEventListener('click', function () {
        var conv = api.toggleMute(api.getState().selectedConvId);
        if (conv) showToast(conv.muted ? '대화 음소거가 켜졌습니다.' : '대화 음소거가 해제되었습니다.');
        renderAll();
      });
    });

    mountEl.querySelectorAll('[data-action="toggle-autoflush"]').forEach(function (btn) {
      btn.addEventListener('click', function () {
        var conv = api.toggleAutoFlush(api.getState().selectedConvId);
        if (conv) showToast('Auto-Flush ' + (conv.autoFlush ? 'ON (재접속 시 자동 전달)' : 'OFF (재접속 시 1탭 확인)'));
        renderAll();
      });
    });

    mountEl.querySelectorAll('[data-action="continue-hops"]').forEach(function (btn) {
      btn.addEventListener('click', function () {
        var res = api.continueGroupHops(api.getState().selectedConvId);
        if (res.ok) {
          showToast('max_hops 상한을 +4 hops 연장했습니다.');
          renderAll();
        }
      });
    });

    mountEl.querySelectorAll('[data-flush-action]').forEach(function (btn) {
      btn.addEventListener('click', function () {
        var act = btn.getAttribute('data-flush-action');
        var res = api.resolvePendingFlush(api.getState().selectedConvId, act);
        if (res.ok) {
          showToast(act === 'deliver' ? '대기 응답을 단톡방 멤버에게 전달했습니다.' : '재접속 전달을 건너뛰었습니다.');
          renderAll();
        }
      });
    });

    mountEl.querySelectorAll('[data-remove-member]').forEach(function (btn) {
      btn.addEventListener('click', function () {
        var sid = btn.getAttribute('data-remove-member');
        var res = api.removeSessionFromGroup(api.getState().selectedConvId, sid);
        if (!res.ok) showToast(res.error);
        else renderAll();
      });
    });

    mountEl.querySelectorAll('[data-simulate-recv]').forEach(function (btn) {
      btn.addEventListener('click', function () {
        var eid = btn.getAttribute('data-simulate-recv');
        var res = api.simulateMailboxRecv(api.getState().selectedConvId, eid);
        if (res.ok) {
          showToast('CLI가 mailbox.recv로 메시지를 수신했습니다.');
          renderAll();
        }
      });
    });

    // Composer input & send
    mountEl.querySelectorAll('[data-composer-conv]').forEach(function (textarea) {
      var cid = textarea.getAttribute('data-composer-conv');
      textarea.addEventListener('input', function () {
        ui.composerDrafts[cid] = textarea.value;
      });
      textarea.addEventListener('keydown', function (e) {
        if (e.key === 'Enter' && !e.shiftKey) {
          e.preventDefault();
          sendFromComposer(cid);
        }
      });
    });

    mountEl.querySelectorAll('[data-action="send-msg"]').forEach(function (btn) {
      btn.addEventListener('click', function () {
        sendFromComposer(api.getState().selectedConvId);
      });
    });

    // Serve view bindings
    if (activeTab === 'serve' && isDesktop) {
      mountEl.querySelectorAll('[data-serve-tab]').forEach(function (btn) {
        btn.addEventListener('click', function () {
          api.updateServeConfig({ deployTab: btn.getAttribute('data-serve-tab') });
          renderAll();
        });
      });

      var urlInput = mountEl.querySelector('#serve-worker-url');
      if (urlInput) {
        urlInput.addEventListener('change', function () {
          api.updateServeConfig({ workerUrl: urlInput.value });
        });
      }

      var tokInput = mountEl.querySelector('#serve-host-token');
      if (tokInput) {
        tokInput.addEventListener('change', function () {
          api.updateServeConfig({ hostToken: tokInput.value });
        });
      }

      var healthBtn = mountEl.querySelector('[data-action="check-health"]');
      if (healthBtn) {
        healthBtn.addEventListener('click', function () {
          if (urlInput) api.updateServeConfig({ workerUrl: urlInput.value });
          if (tokInput) api.updateServeConfig({ hostToken: tokInput.value });
          var res = api.checkServeHealth();
          showToast(res.ok ? '/v1/health 200 OK (' + res.latencyMs + 'ms)' : res.error);
          renderAll();
        });
      }

      var copyBtn = mountEl.querySelector('[data-action="copy-pair-uri"]');
      if (copyBtn) {
        copyBtn.addEventListener('click', function () {
          var uri = api.getState().serve.pairToken.uri;
          if (navigator.clipboard && navigator.clipboard.writeText) {
            navigator.clipboard.writeText(uri).catch(function () {});
          }
          showToast('ws-pair://v1 1회용 URI를 클립보드에 복사했습니다.');
        });
      }

      var regenBtn = mountEl.querySelector('[data-action="regen-pair-uri"]');
      if (regenBtn) {
        regenBtn.addEventListener('click', function () {
          api.regeneratePairToken();
          showToast('새 1회용 페어링 QR/URI를 발급했습니다 (유효시간 5분).');
          renderAll();
        });
      }

      mountEl.querySelectorAll('[data-hold-revoke]').forEach(function (btn) {
        var devId = btn.getAttribute('data-hold-revoke');
        attachHoldConfirm(btn, function () {
          var res = api.revokePairedDevice(devId);
          if (res.ok) {
            showToast(res.removed.name + ' 기기 페어링이 해제되었습니다.');
            renderAll();
          }
        });
      });

      mountEl.querySelectorAll('[data-serve-toggle-session]').forEach(function (btn) {
        btn.addEventListener('click', function () {
          var sid = btn.getAttribute('data-serve-toggle-session');
          var cur = api.getSession(sid);
          if (!cur) return;
          var nextOn = cur.bindingMode !== 'remote_bound';
          api.setSessionRemoteExposure(sid, nextOn);
          showToast(cur.name + ': 원격 채팅 노출 ' + (nextOn ? 'ON' : 'OFF'));
          renderAll();
        });
      });
    }

    // HTML5 Drag & Drop targets onto Column 2 new-room placeholder, existing conversations, & Column 3 timeline
    if (isDesktop) {
      var newRoomDrop = mountEl.querySelector('[data-drop-new-room]');
      if (newRoomDrop) {
        newRoomDrop.addEventListener('dragover', function (e) {
          if (!ui.dragPayload) return;
          e.preventDefault();
          e.stopPropagation();
          if (e.dataTransfer) e.dataTransfer.dropEffect = 'copy';
          newRoomDrop.classList.add('drop-target-active');
        });

        newRoomDrop.addEventListener('dragleave', function (e) {
          if (e.relatedTarget && newRoomDrop.contains(e.relatedTarget)) return;
          newRoomDrop.classList.remove('drop-target-active');
        });

        newRoomDrop.addEventListener('drop', function (e) {
          e.preventDefault();
          e.stopPropagation();
          newRoomDrop.classList.remove('drop-target-active');
          var payload = readDragPayload(e);
          ui.dragPayload = null;
          if (!payload) return;
          var res = api.createConversationFromDrag(payload);
          if (res.ok) {
            showToast(res.toastMessage || '새 채팅방을 만들었습니다.');
            renderAll();
          } else {
            showToast(res.error);
            syncDragVisualState();
          }
        });
      }

      mountEl.querySelectorAll('[data-drop-conv]').forEach(function (dropEl) {
        var targetConvId = dropEl.getAttribute('data-drop-conv');

        dropEl.addEventListener('dragover', function (e) {
          if (!ui.dragPayload) return;
          e.preventDefault();
          e.stopPropagation();
          if (e.dataTransfer) e.dataTransfer.dropEffect = 'copy';
          dropEl.classList.add('drop-target-active');
        });

        dropEl.addEventListener('dragleave', function (e) {
          if (e.relatedTarget && dropEl.contains(e.relatedTarget)) return;
          dropEl.classList.remove('drop-target-active');
        });

        dropEl.addEventListener('drop', function (e) {
          e.preventDefault();
          e.stopPropagation();
          dropEl.classList.remove('drop-target-active');
          var payload = readDragPayload(e);
          ui.dragPayload = null;
          if (!payload || !payload.sessionIds.length) return;
          var res = api.addSessionsToGroup(targetConvId, payload.sessionIds, {
            viaDragDrop: true,
            kind: payload.kind,
            label: payload.label,
            branchName: payload.branchName
          });
          if (res.ok) {
            if (res.conversation) api.selectConversation(res.conversation.conv_id);
            showToast(res.alreadyMember
              ? '이미 이 채팅방에 참여 중인 세션입니다.'
              : (res.toastMessage || '채팅방에 세션을 추가했습니다.'));
            renderAll();
          } else {
            showToast(res.error);
            syncDragVisualState();
          }
        });
      });

      syncDragVisualState();
    }

    // Scroll timeline to bottom
    var msgScroll = mountEl.querySelector('[data-msg-scroll]');
    if (msgScroll) {
      msgScroll.scrollTop = msgScroll.scrollHeight;
    }
  }

  function sendFromComposer(convId) {
    var text = ui.composerDrafts[convId] || '';
    if (!text.trim()) return;
    var res = api.sendMessage(convId, text);
    if (!res.ok) {
      showToast(res.error);
      return;
    }
    ui.composerDrafts[convId] = '';
    renderAll();
  }

  /* ========================================================================
     Modals: Inbound Pair (ws-pair://v1), Create Group, Add Member, Address Book Snapshot
     ======================================================================== */
  function renderModal() {
    var backdrop = document.getElementById('modal-backdrop');
    if (!backdrop) return;

    if (!ui.modal) {
      backdrop.classList.add('is-hidden');
      backdrop.innerHTML = '';
      return;
    }

    backdrop.classList.remove('is-hidden');
    var state = api.getState();

    if (ui.modal.kind === 'pair') {
      var sampleUri = 'ws-pair://v1?relay=wss%3A%2F%2Fws-relay-home.workers.dev&name=Home-MacStudio&tok=otk_49a20b&fp=sha256:88f10d22';
      backdrop.innerHTML =
        '<div class="modal-card">' +
          '<div class="modal-head">' +
            '<h3 class="modal-title" id="modal-title">+ PC 추가 (ws-pair://v1)</h3>' +
            '<button type="button" class="modal-close" data-modal-close aria-label="닫기">×</button>' +
          '</div>' +
          '<p style="margin:0;font-size:12px;color:var(--wb-muted-fg);">원격 PC의 Serve 탭에서 발급한 <code>ws-pair://v1</code> 1회용 URI를 붙여넣거나 QR 스캔을 시뮬레이션하세요.</p>' +
          '<div>' +
            '<label class="serve-field-label" for="pair-uri-input">ws-pair://v1 URI</label>' +
            '<textarea id="pair-uri-input" class="modal-textarea">' + esc(sampleUri) + '</textarea>' +
          '</div>' +
          '<div class="modal-actions">' +
            '<button type="button" class="btn-tonal" id="btn-sim-qr-scan">카메라 QR 스캔 시뮬레이션</button>' +
            '<button type="button" class="btn-solid" id="btn-redeem-pair">페어링 연결</button>' +
          '</div>' +
        '</div>';

      document.getElementById('btn-sim-qr-scan').addEventListener('click', function () {
        var inp = document.getElementById('pair-uri-input');
        inp.value = 'ws-pair://v1?relay=wss%3A%2F%2Fws-relay-gpu.workers.dev&name=GPU-Rig-Ubuntu&os=Ubuntu+24.04&tok=otk_' + Math.random().toString(36).slice(2, 7);
        showToast('QR 코드 인식을 시뮬레이션했습니다. 아래 "페어링 연결"을 누르세요.');
      });

      document.getElementById('btn-redeem-pair').addEventListener('click', function () {
        var val = document.getElementById('pair-uri-input').value;
        var res = api.redeemPairingUri(val);
        if (!res.ok) {
          showToast(res.error);
          return;
        }
        ui.modal = null;
        if (ui.viewport === 'mobile') ui.mobilePane = 'chat';
        showToast(res.host.name + ' PC가 주소록과 채팅에 연결되었습니다.');
        renderAll();
      });
    } else if (ui.modal.kind === 'create-group') {
      var selectable = state.sessions.filter(function (s) { return s.status !== 'stopped'; });
      backdrop.innerHTML =
        '<div class="modal-card">' +
          '<div class="modal-head">' +
            '<h3 class="modal-title" id="modal-title">+ 새 단톡방 만들기</h3>' +
            '<button type="button" class="modal-close" data-modal-close aria-label="닫기">×</button>' +
          '</div>' +
          '<div>' +
            '<label class="serve-field-label" for="new-group-title">단톡방 이름</label>' +
            '<input id="new-group-title" class="serve-input" type="text" placeholder="예: 릴리스 검증 브리지" />' +
          '</div>' +
          '<div class="serve-field-label">참여 멤버 선택 (로컬 미노출 세션은 local_only로 합류)</div>' +
          '<div class="modal-pick-list">' +
            selectable.map(function (ses) {
              var host = state.hosts.find(function (h) { return h.id === ses.hostId; });
              var ctx = (host && !host.isLocal ? host.name + ' · ' : '') + sessionDirOf(ses) + ' · ' + sessionBranchOf(ses);
              return (
                '<label class="modal-pick-item">' +
                  '<span style="display:flex;align-items:center;gap:6px;min-width:0;">' +
                    '<input type="checkbox" data-group-pick="' + esc(ses.id) + '" />' +
                    '<span class="hb" data-h="' + esc(ses.harness) + '">' + esc(harnessShort(ses.harness)) + '</span>' +
                    '<strong style="white-space:nowrap;">' + esc(sessionLabelOf(ses)) + '</strong>' +
                    '<span style="font-size:11px;color:var(--wb-subtle-fg);white-space:nowrap;overflow:hidden;text-overflow:ellipsis;">' + esc(ctx) + '</span>' +
                  '</span>' +
                  (ses.bindingMode === 'unbound' ? '<span class="badge-chip">미연결</span>' : '') +
                '</label>'
              );
            }).join('') +
          '</div>' +
          '<div class="modal-actions">' +
            '<button type="button" class="btn-tonal" data-modal-close>취소</button>' +
            '<button type="button" class="btn-solid" id="btn-confirm-create-group">단톡방 생성</button>' +
          '</div>' +
        '</div>';

      document.getElementById('btn-confirm-create-group').addEventListener('click', function () {
        var title = document.getElementById('new-group-title').value;
        var ids = [];
        backdrop.querySelectorAll('[data-group-pick]:checked').forEach(function (cb) {
          ids.push(cb.getAttribute('data-group-pick'));
        });
        var res = api.createGroupConversation(title, ids);
        if (!res.ok) {
          showToast(res.error);
          return;
        }
        ui.modal = null;
        if (ui.viewport === 'mobile') ui.mobilePane = 'chat';
        showToast('단톡방을 생성했습니다.' + (res.promotedLocalOnly.length ? ' (원격 노출 OFF 유지)' : ''));
        renderAll();
      });
    } else if (ui.modal.kind === 'add-member') {
      var targetConv = api.getConversation(ui.modal.convId);
      var existing = targetConv ? targetConv.memberSessionIds : [];
      var candidates = state.sessions.filter(function (s) {
        return s.status !== 'stopped' && existing.indexOf(s.id) === -1;
      });

      backdrop.innerHTML =
        '<div class="modal-card">' +
          '<div class="modal-head">' +
            '<h3 class="modal-title" id="modal-title">+ 멤버 추가 (드래그 대체)</h3>' +
            '<button type="button" class="modal-close" data-modal-close aria-label="닫기">×</button>' +
          '</div>' +
          '<p style="margin:0;font-size:12px;color:var(--wb-muted-fg);">미노출 로컬 세션을 추가하면 <code>local_only</code>로 합류하며 Serve 원격 노출은 OFF를 유지합니다.</p>' +
          '<div class="modal-pick-list">' +
            (candidates.length
              ? candidates.map(function (ses) {
                  var host = state.hosts.find(function (h) { return h.id === ses.hostId; });
                  var ctx = (host && !host.isLocal ? host.name + ' · ' : '') + sessionDirOf(ses) + ' · ' + sessionBranchOf(ses);
                  return (
                    '<div class="modal-pick-item">' +
                      '<span style="display:flex;align-items:center;gap:6px;min-width:0;">' +
                        '<span class="hb" data-h="' + esc(ses.harness) + '">' + esc(harnessShort(ses.harness)) + '</span>' +
                        '<strong style="white-space:nowrap;">' + esc(sessionLabelOf(ses)) + '</strong>' +
                        '<span style="font-size:11px;color:var(--wb-subtle-fg);white-space:nowrap;overflow:hidden;text-overflow:ellipsis;">' + esc(ctx) + '</span>' +
                      '</span>' +
                      '<button type="button" class="btn-solid" data-pick-add-member="' + esc(ses.id) + '">추가</button>' +
                    '</div>'
                  );
                }).join('')
              : '<div style="padding:10px;color:var(--wb-subtle-fg);font-size:12px;">추가 가능한 활성 세션이 모두 이미 참여 중입니다.</div>') +
          '</div>' +
          '<div class="modal-actions"><button type="button" class="btn-tonal" data-modal-close>닫기</button></div>' +
        '</div>';

      backdrop.querySelectorAll('[data-pick-add-member]').forEach(function (btn) {
        btn.addEventListener('click', function () {
          var sid = btn.getAttribute('data-pick-add-member');
          var res = api.addSessionToGroup(ui.modal.convId, sid, false);
          if (res.ok) {
            ui.modal = null;
            showToast(res.toastMessage || '멤버를 추가했습니다.');
            renderAll();
          }
        });
      });
    } else if (ui.modal.kind === 'snapshot') {
      var snapshotText = api.exportAddressBookSnapshot();
      var qrSvg = api.buildQrSvg('ws-ab://' + state.hosts.length + '-hosts', {
        size: 112,
        fg: '#141518',
        bg: ui.theme === 'light' ? '#ffffff' : '#e7e7e4'
      });
      backdrop.innerHTML =
        '<div class="modal-card">' +
          '<div class="modal-head">' +
            '<h3 class="modal-title" id="modal-title">주소록 백업 / 가져오기 (QR · 텍스트)</h3>' +
            '<button type="button" class="modal-close" data-modal-close aria-label="닫기">×</button>' +
          '</div>' +
          '<div class="qr-wrap" style="flex-direction:row;justify-content:flex-start;gap:12px;">' +
            '<div class="qr-frame">' + qrSvg + '</div>' +
            '<div style="font-size:11.5px;color:var(--wb-muted-fg);line-height:1.5;">' +
              '현재 페어링된 <strong>' + state.hosts.length + '개 PC</strong>의 릴레이 엔드포인트와 지문(Fingerprint)을 스냅샷으로 내보내거나 다른 기기 스냅샷 JSON을 붙여넣어 복원합니다.' +
            '</div>' +
          '</div>' +
          '<div>' +
            '<label class="serve-field-label" for="snapshot-json-box">주소록 스냅샷 JSON</label>' +
            '<textarea id="snapshot-json-box" class="modal-textarea">' + esc(snapshotText) + '</textarea>' +
          '</div>' +
          '<div class="modal-actions">' +
            '<button type="button" class="btn-tonal" id="btn-copy-snapshot">텍스트 복사</button>' +
            '<button type="button" class="btn-tonal" id="btn-sample-import">샘플 백업 채우기</button>' +
            '<button type="button" class="btn-solid" id="btn-import-snapshot">스냅샷 가져오기</button>' +
          '</div>' +
        '</div>';

      document.getElementById('btn-copy-snapshot').addEventListener('click', function () {
        var box = document.getElementById('snapshot-json-box');
        if (navigator.clipboard && navigator.clipboard.writeText) {
          navigator.clipboard.writeText(box.value).catch(function () {});
        }
        showToast('주소록 스냅샷 JSON을 복사했습니다.');
      });

      document.getElementById('btn-sample-import').addEventListener('click', function () {
        document.getElementById('snapshot-json-box').value = JSON.stringify({
          schema: 'ws-address-book/v1',
          hosts: [
            {
              id: 'host-macmini',
              name: 'Build-MacMini',
              os: 'macOS Sequoia',
              isLocal: false,
              relayUrl: 'wss://ws-relay-mini.workers.dev',
              fingerprint: 'sha256:aa12bc90'
            }
          ]
        }, null, 2);
      });

      document.getElementById('btn-import-snapshot').addEventListener('click', function () {
        var raw = document.getElementById('snapshot-json-box').value;
        var res = api.importAddressBookSnapshot(raw);
        if (!res.ok) {
          showToast(res.error);
          return;
        }
        ui.modal = null;
        showToast(res.addedCount > 0
          ? res.addedHosts.join(', ') + ' 호스트를 주소록에 복원했습니다.'
          : '이미 최신 주소록 상태입니다 (신규 호스트 0건).');
        renderAll();
      });
    }

    backdrop.querySelectorAll('[data-modal-close]').forEach(function (btn) {
      btn.addEventListener('click', function () {
        ui.modal = null;
        renderModal();
      });
    });
  }

  /* ========================================================================
     Master Render & Global Shell Controls
     ======================================================================== */
  function renderAll() {
    document.documentElement.setAttribute('data-theme', ui.theme);

    var desktopHost = document.getElementById('desktop-host');
    var mobileHost = document.getElementById('mobile-host');
    if (desktopHost) desktopHost.classList.toggle('is-hidden', ui.viewport !== 'desktop');
    if (mobileHost) mobileHost.classList.toggle('is-hidden', ui.viewport !== 'mobile');

    document.querySelectorAll('[data-viewport]').forEach(function (btn) {
      var active = btn.getAttribute('data-viewport') === ui.viewport;
      btn.classList.toggle('is-active', active);
      btn.setAttribute('aria-selected', String(active));
    });

    document.querySelectorAll('[data-theme-val]').forEach(function (btn) {
      var active = btn.getAttribute('data-theme-val') === ui.theme;
      btn.classList.toggle('is-active', active);
      btn.setAttribute('aria-pressed', String(active));
    });

    var drawer = document.getElementById('slot-top-right-drawer');
    var drawerBtn = document.getElementById('btn-toggle-drawer');
    if (drawer) drawer.classList.toggle('is-open', ui.drawerOpen);
    if (drawerBtn) drawerBtn.setAttribute('aria-expanded', String(ui.drawerOpen));

    var phoneBezel = document.getElementById('mobile-phone-bezel');
    if (phoneBezel) phoneBezel.classList.toggle('is-full', ui.mobileFrame === 'full');
    document.querySelectorAll('[data-frame]').forEach(function (btn) {
      btn.classList.toggle('is-active', btn.getAttribute('data-frame') === ui.mobileFrame);
    });

    var state = api.getState();
    renderDesktopRail(state);
    renderRemoteChatCore(document.getElementById('desktop-core-mount'), true);
    renderRemoteChatCore(document.getElementById('mobile-core-mount'), false);
    renderModal();
  }

  function startCountdownTick() {
    if (countdownTimer) clearInterval(countdownTimer);
    countdownTimer = setInterval(function () {
      var els = document.querySelectorAll('#serve-qr-countdown');
      if (!els.length) return;
      var pair = api.getState().serve.pairToken;
      var remainingSec = Math.max(0, Math.floor((pair.expiresAt - Date.now()) / 1000));
      var mm = String(Math.floor(remainingSec / 60)).padStart(2, '0');
      var ss = String(remainingSec % 60).padStart(2, '0');
      els.forEach(function (el) { el.textContent = mm + ':' + ss; });
    }, 1000);
  }

  function init() {
    // Viewport switcher
    document.querySelectorAll('[data-viewport]').forEach(function (btn) {
      btn.addEventListener('click', function () {
        ui.viewport = btn.getAttribute('data-viewport');
        renderAll();
      });
    });

    // Theme switcher
    document.querySelectorAll('[data-theme-val]').forEach(function (btn) {
      btn.addEventListener('click', function () {
        ui.theme = btn.getAttribute('data-theme-val');
        renderAll();
      });
    });

    // Mobile frame size switcher
    document.querySelectorAll('[data-frame]').forEach(function (btn) {
      btn.addEventListener('click', function () {
        ui.mobileFrame = btn.getAttribute('data-frame');
        renderAll();
      });
    });

    // Drawer toggle & Alt+R
    var drawerToggle = document.getElementById('btn-toggle-drawer');
    if (drawerToggle) {
      drawerToggle.addEventListener('click', function () {
        ui.drawerOpen = !ui.drawerOpen;
        renderAll();
      });
    }

    // Auto-switch Column 2 to '채팅' when dragging from Left Rail over Drawer while on AddressBook/Serve
    var drawerEl = document.getElementById('slot-top-right-drawer');
    if (drawerEl) {
      drawerEl.addEventListener('dragover', function (e) {
        if (!ui.dragPayload) return;
        e.preventDefault();
        if (ui.desktopTab !== 'chats') {
          ui.desktopTab = 'chats';
          renderRemoteChatCore(document.getElementById('desktop-core-mount'), true);
          syncDragVisualState();
        }
      });
    }

    document.addEventListener('keydown', function (e) {
      if (e.altKey && (e.key === 'r' || e.key === 'R')) {
        e.preventDefault();
        ui.drawerOpen = !ui.drawerOpen;
        renderAll();
      } else if (e.key === 'Escape') {
        closeRailContextMenu();
        if (ui.modal) {
          ui.modal = null;
          renderModal();
        }
      }
    });

    document.addEventListener('click', function (e) {
      var menu = document.getElementById('rail-ctx-menu');
      if (menu && !menu.classList.contains('is-hidden') && !menu.contains(e.target)) {
        closeRailContextMenu();
      }
      var backdrop = document.getElementById('modal-backdrop');
      if (backdrop && e.target === backdrop) {
        ui.modal = null;
        renderModal();
      }
    });

    // Simulation triggers (shared between top demo bar and Mobile PWA bar)
    function triggerReconnectFlush() {
      var curId = api.getState().selectedConvId;
      var res = api.simulateReconnectFlush(curId);
      if (!res.ok) {
        showToast(res.error);
        return;
      }
      setActiveTab(ui.viewport === 'desktop', 'chats');
      if (ui.viewport === 'mobile') ui.mobilePane = 'chat';
      showToast(res.autoForwarded
        ? 'Auto-Flush ON: 2건의 오프라인 응답을 즉시 전달했습니다.'
        : '재접속 완료: 상단 확인 바에서 2건 전달 여부를 1탭으로 선택하세요.');
      renderAll();
    }

    document.getElementById('btn-sim-reconnect').addEventListener('click', triggerReconnectFlush);
    document.getElementById('btn-mobile-reconnect').addEventListener('click', triggerReconnectFlush);

    document.getElementById('btn-sim-turn-end').addEventListener('click', function () {
      var state = api.getState();
      var cur = state.conversations.find(function (c) { return c.conv_id === state.selectedConvId; });
      var targetId = (cur && cur.kind === 'dm') ? cur.conv_id : 'conv-dm-main';
      var res = api.simulateTurnEndNoReply(targetId);
      api.selectConversation(targetId);
      setActiveTab(ui.viewport === 'desktop', 'chats');
      if (ui.viewport === 'mobile') ui.mobilePane = 'chat';
      showToast(res.silentGroup ? res.toastMessage : '1:1 DM에 중립 턴 종료 구분선을 표시했습니다.');
      renderAll();
    });

    document.getElementById('btn-sim-push').addEventListener('click', showPushPreview);
    document.getElementById('btn-mobile-push').addEventListener('click', showPushPreview);

    startCountdownTick();
    renderAll();
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', init);
  } else {
    init();
  }
})();
