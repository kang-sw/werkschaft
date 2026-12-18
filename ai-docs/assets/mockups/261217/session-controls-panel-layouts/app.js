(function () {
  'use strict';

  var HOLD_MS = 1500;
  var VIEWS = ['A', 'B', 'C'];
  var PERM_KEYS = [
    'dashboard_control_access',
    'conv_history_access',
    'ext_chat_access',
    'computer_use_access',
    'hiring'
  ];
  var PERMS = [
    ['dashboard_control_access', '대시보드 제어 (MCP)', '대시보드 UI 제어 도구 허용'],
    ['conv_history_access', '전체 대화 기록 접근', '기존 대화 전체 검색 허용'],
    ['ext_chat_access', '외부 메신저 접근', '메신저별로 세부 허용'],
    ['computer_use_access', '컴퓨터 사용', '화면 · 입력 장치 제어 허용'],
    ['hiring', '세션 요청 허용', '루트 세션 전용']
  ];
  var MESSENGERS = ['Telegram', 'Slack', 'Discord'];

  function defaults() {
    return {
      whiteboard_only: false,
      whiteboard_sidecar: false,
      user_input_router: false,
      dashboard_control_access: false,
      conv_history_access: false,
      ext_chat_access: [],
      computer_use_access: false,
      hiring: false
    };
  }

  var state = {
    busy: false,
    session: defaults(),
    effective: { conv_history_access: false, ext_chat_access: [] },
    open: { A: true, B: true, C: true },
    cTab: 'mode',
    view: 'all',
    notice: '준비됨 · 변경 사항은 현재 세션에 즉시 반영됩니다.'
  };

  var hold = null;
  var suppressClickUntil = 0;

  function on(key) {
    var v = state.session[key];
    return Array.isArray(v) ? v.length > 0 : !!v;
  }

  function sameSet(a, b) {
    if (a.length !== b.length) return false;
    for (var i = 0; i < a.length; i++) {
      if (b.indexOf(a[i]) === -1) return false;
    }
    return true;
  }

  function restartFor(key) {
    if (key === 'conv_history_access') {
      return !!state.session.conv_history_access !== !!state.effective.conv_history_access;
    }
    if (key === 'ext_chat_access') {
      return !sameSet(state.session.ext_chat_access, state.effective.ext_chat_access);
    }
    return false;
  }

  function restartPending() {
    return restartFor('conv_history_access') || restartFor('ext_chat_access');
  }

  function messengerRestart(name) {
    var current = state.session.ext_chat_access.indexOf(name) !== -1;
    var base = state.effective.ext_chat_access.indexOf(name) !== -1;
    return current !== base;
  }

  function permCount() {
    var n = 0;
    for (var i = 0; i < PERM_KEYS.length; i++) {
      if (on(PERM_KEYS[i])) n++;
    }
    return n;
  }

  function activeModes() {
    var out = [];
    if (state.session.whiteboard_only) out.push('화이트보드 전용');
    if (state.session.whiteboard_only && state.session.whiteboard_sidecar) out.push('사이드카');
    if (state.session.user_input_router) out.push('입력 라우터');
    return out;
  }

  function labelFor(key) {
    if (key === 'whiteboard_only') return '화이트보드 전용';
    if (key === 'whiteboard_sidecar') return '사이드카 에이전트 사용';
    if (key === 'user_input_router') return '사용자 입력 라우터 사용';
    if (key.indexOf('messenger:') === 0) return key.slice(10);
    for (var i = 0; i < PERMS.length; i++) {
      if (PERMS[i][0] === key) return PERMS[i][1];
    }
    return key;
  }

  function rowHTML(o) {
    var checked = o.checked ? 'true' : 'false';
    var classes = 'row' + (o.sub ? ' sub' : '') + (o.checked ? ' on' : '') + (o.disabled ? ' disabled' : '');
    var hint = o.hint ? '<span class="hint">' + o.hint + '</span>' : '';
    var badge = o.badge ? '<span class="badge restart' + (o.sub ? ' mini' : '') + '">' + o.badge + '</span>' : '';
    return (
      '<div class="' + classes + '" data-row="' + o.key + '">' +
        '<div class="meta"><span class="label">' + o.label + '</span>' + hint + '</div>' +
        badge +
        '<button type="button" class="switch" role="switch" aria-checked="' + checked + '" aria-label="' + o.label + '" data-key="' + o.key + '"' + (o.disabled ? ' disabled' : '') + '>' +
          '<span class="knob"></span>' +
        '</button>' +
        '<span class="holdbar" aria-hidden="true"></span>' +
      '</div>'
    );
  }

  function modeRows() {
    var s = state.session;
    var html = '';
    html += rowHTML({
      key: 'whiteboard_only',
      label: '화이트보드 전용',
      checked: s.whiteboard_only,
      hint: s.whiteboard_only ? '1.5초 길게 눌러 해제' : '한 번 클릭으로 켜기'
    });
    if (s.whiteboard_only) {
      html += '<div class="subgroup">' + rowHTML({
        key: 'whiteboard_sidecar',
        label: '사이드카 에이전트 사용',
        sub: true,
        checked: s.whiteboard_sidecar,
        disabled: state.busy,
        hint: state.busy ? '유휴 상태일 때만 전환 가능' : '화이트보드에 붙는 보조 에이전트'
      }) + '</div>';
    }
    html += rowHTML({
      key: 'user_input_router',
      label: '사용자 입력 라우터 사용',
      checked: s.user_input_router,
      hint: '확장 슬롯 · 세션별 적용'
    });
    return html;
  }

  function permRows() {
    var s = state.session;
    var html = '';
    for (var i = 0; i < PERMS.length; i++) {
      var key = PERMS[i][0];
      var label = PERMS[i][1];
      var hint = PERMS[i][2];
      if (key === 'ext_chat_access') {
        var chatOn = s.ext_chat_access.length > 0;
        html += rowHTML({
          key: key,
          label: label,
          checked: chatOn,
          badge: chatOn && restartFor(key) ? '재시작 필요' : '',
          hint: chatOn ? '메신저별로 세부 허용' : hint
        });
        if (chatOn) {
          var sub = '';
          for (var m = 0; m < MESSENGERS.length; m++) {
            var name = MESSENGERS[m];
            sub += rowHTML({
              key: 'messenger:' + name,
              label: name,
              sub: true,
              checked: s.ext_chat_access.indexOf(name) !== -1,
              badge: messengerRestart(name) ? '재시작 필요' : ''
            });
          }
          html += '<div class="subgroup">' + sub + '</div>';
        }
      } else if (key === 'conv_history_access') {
        html += rowHTML({
          key: key,
          label: label,
          checked: !!s[key],
          badge: restartFor(key) ? '재시작 필요' : '',
          hint: hint
        });
      } else {
        html += rowHTML({
          key: key,
          label: label,
          checked: !!s[key],
          hint: hint
        });
      }
    }
    return html;
  }

  function pheadHTML(variant, title, eyebrow) {
    return (
      '<div class="phead">' +
        '<div class="phead-main"><span class="eyebrow">' + eyebrow + '</span><strong>' + title + '</strong></div>' +
        '<button type="button" class="iconbtn" data-close="' + variant + '" aria-label="패널 닫기">×</button>' +
      '</div>'
    );
  }

  function panelA() {
    var modes = activeModes();
    var count = permCount();
    var modeText = modes.length ? modes.join(' · ') : '없음';
    return (
      pheadHTML('A', '세션 컨트롤', '현재 세션') +
      '<div class="psummary">' +
        '<span class="psummary-label">활성 모드</span>' +
        '<span class="psummary-val">' + modeText + '</span>' +
        '<span class="pill' + (count ? ' warn' : '') + '">고영향 권한 ' + count + '/5</span>' +
      '</div>' +
      '<div class="pbody">' +
        '<section class="group group-mode">' +
          '<div class="ghead"><span class="gtitle">모드 · 워크플로</span><span class="gnote">새 세션 자동 기억</span></div>' +
          modeRows() +
        '</section>' +
        '<section class="group group-perm">' +
          '<div class="ghead"><span class="gtitle">고영향 권한 <span class="gcount">5종</span></span><span class="gnote">새 세션 항상 꺼짐</span></div>' +
          permRows() +
        '</section>' +
      '</div>' +
      '<div class="pfoot"><span>변경 즉시 반영</span><span>모드만 새 세션에 기억</span></div>'
    );
  }

  function panelB() {
    var modes = activeModes();
    var count = permCount();
    var meter = '';
    for (var i = 0; i < 5; i++) {
      meter += '<i class="' + (i < count ? 'on' : '') + '"></i>';
    }
    var chips = modes.length
      ? modes.map(function (m) { return '<span class="modechip">' + m + '</span>'; }).join('')
      : '<span class="modechip none">활성 모드 없음</span>';
    return (
      pheadHTML('B', '세션 컨트롤 콘솔', '현재 세션 · 공유 상태') +
      '<div class="b-summary">' +
        '<div class="b-summary-left">' + chips + '</div>' +
        '<div class="b-summary-right"><span>고영향 권한 <b>' + count + ' / 5</b></span><span class="b-meter" aria-hidden="true">' + meter + '</span></div>' +
      '</div>' +
      '<div class="b-cols">' +
        '<section class="b-col b-col-mode">' +
          '<div class="ghead"><span class="gtitle">모드 · 워크플로</span><span class="gnote">자동 기억</span></div>' +
          modeRows() +
        '</section>' +
        '<section class="b-col b-col-perm">' +
          '<div class="ghead"><span class="gtitle">고영향 권한 <span class="gcount">5종</span></span><span class="gnote">항상 꺼짐</span></div>' +
          permRows() +
        '</section>' +
      '</div>' +
      '<div class="pfoot"><span>새 세션에서 모드만 기억</span><span>고영향 권한은 항상 꺼짐</span></div>'
    );
  }

  function panelC() {
    var modes = activeModes();
    var count = permCount();
    var needsRestart = restartPending();
    var tab = state.cTab;
    var modeText = modes.length ? modes.join(' · ') : '없음';
    var summary =
      '<div class="c-summary">' +
        '<span class="c-summary-label">활성 모드</span>' +
        '<span class="c-summary-val">' + modeText + '</span>' +
        '<span class="c-summary-right">' +
          '<span class="pill' + (count ? ' warn' : '') + '">권한 ' + count + '/5</span>' +
          (needsRestart ? '<span class="badge restart">재시작 필요</span>' : '') +
        '</span>' +
      '</div>';
    var tabs =
      '<div class="c-tabs" role="tablist" aria-label="세션 컨트롤 그룹">' +
        '<button type="button" role="tab" aria-selected="' + (tab === 'mode' ? 'true' : 'false') + '" class="' + (tab === 'mode' ? 'on' : '') + '" data-tab="mode">모드 · 워크플로 <span class="tab-count">' + modes.length + '</span></button>' +
        '<button type="button" role="tab" aria-selected="' + (tab === 'perm' ? 'true' : 'false') + '" class="' + (tab === 'perm' ? 'on' : '') + '" data-tab="perm">고영향 권한 <span class="tab-count' + (needsRestart ? ' warn' : '') + '">' + count + '/5</span></button>' +
      '</div>';
    var body = tab === 'mode'
      ? '<section class="group group-mode"><div class="ghead"><span class="gtitle">모드 · 워크플로</span><span class="gnote">새 세션 자동 기억</span></div>' + modeRows() + '</section>'
      : '<section class="group group-perm"><div class="ghead"><span class="gtitle">고영향 권한 <span class="gcount">5종</span></span><span class="gnote">새 세션 항상 꺼짐</span></div>' + permRows() + '</section>';
    return (
      pheadHTML('C', '세션 컨트롤', '현재 세션') +
      summary +
      tabs +
      '<div class="c-body">' + body + '</div>' +
      '<div class="pfoot"><span>한 번에 한 그룹에 집중</span><span>변경 즉시 반영</span></div>'
    );
  }

  function render() {
    var html = { A: panelA(), B: panelB(), C: panelC() };
    var count = permCount();

    VIEWS.forEach(function (v) {
      var wrap = document.querySelector('[data-panel-wrap="' + v + '"]');
      if (wrap) {
        wrap.hidden = !state.open[v];
        var panel = wrap.querySelector('.panel');
        if (panel) panel.innerHTML = html[v];
      }
      var trig = document.querySelector('[data-trigger="' + v + '"]');
      if (trig) {
        trig.classList.toggle('on', state.session.whiteboard_only);
        trig.setAttribute('aria-expanded', state.open[v] ? 'true' : 'false');
        var dot = trig.querySelector('.trig-dot');
        if (dot) dot.hidden = !state.session.whiteboard_only;
        var cnt = trig.querySelector('.trig-count');
        if (cnt) {
          cnt.hidden = count === 0;
          cnt.textContent = '권한 ' + count;
          cnt.setAttribute('aria-label', '고영향 권한 ' + count + '개 활성');
        }
      }
    });

    document.querySelectorAll('[data-busy-label]').forEach(function (el) {
      el.textContent = state.busy ? '작업 중' : '유휴';
    });

    document.querySelectorAll('#busySeg button').forEach(function (b) {
      var isOn = (b.dataset.busy === '1') === state.busy;
      b.classList.toggle('on', isOn);
      b.setAttribute('aria-pressed', isOn ? 'true' : 'false');
    });

    document.querySelectorAll('button[data-view]').forEach(function (b) {
      var isOn = b.dataset.view === state.view;
      b.classList.toggle('on', isOn);
      b.setAttribute('aria-pressed', isOn ? 'true' : 'false');
    });

    document.body.dataset.view = state.view;

    var notice = document.getElementById('notice');
    if (notice) notice.textContent = state.notice;
  }

  function setNotice(text) {
    state.notice = text;
    var notice = document.getElementById('notice');
    if (notice) notice.textContent = text;
  }

  function toggleKey(key) {
    var s = state.session;
    if (key.indexOf('messenger:') === 0) {
      var name = key.slice(10);
      if (s.ext_chat_access.indexOf(name) !== -1) {
        s.ext_chat_access = s.ext_chat_access.filter(function (x) { return x !== name; });
      } else {
        s.ext_chat_access = s.ext_chat_access.concat([name]);
      }
      state.notice = restartPending()
        ? '재시작이 필요한 변경이 있습니다. 재시작 후 적용됩니다.'
        : '변경 사항이 현재 세션에 반영되었습니다.';
    } else if (key === 'ext_chat_access') {
      s.ext_chat_access = s.ext_chat_access.length ? [] : ['Telegram'];
      state.notice = restartPending()
        ? '재시작이 필요한 변경이 있습니다. 재시작 후 적용됩니다.'
        : '변경 사항이 현재 세션에 반영되었습니다.';
    } else if (key === 'whiteboard_only') {
      s.whiteboard_only = !s.whiteboard_only;
      if (!s.whiteboard_only) s.whiteboard_sidecar = false;
      state.notice = s.whiteboard_only
        ? '화이트보드 전용을 켰습니다. 해제하려면 1.5초간 길게 누르세요.'
        : '화이트보드 전용을 해제했습니다.';
    } else if (key === 'whiteboard_sidecar') {
      if (state.busy) return;
      s.whiteboard_sidecar = !s.whiteboard_sidecar;
      state.notice = s.whiteboard_sidecar ? '사이드카 에이전트를 사용합니다.' : '사이드카 에이전트를 껐습니다.';
    } else if (key === 'conv_history_access') {
      s.conv_history_access = !s.conv_history_access;
      state.notice = restartPending()
        ? '재시작이 필요한 변경이 있습니다. 재시작 후 적용됩니다.'
        : '변경 사항이 현재 세션에 반영되었습니다.';
    } else {
      s[key] = !s[key];
      state.notice = labelFor(key) + (s[key] ? ' 켜짐' : ' 꺼짐');
    }
    render();
  }

  function cancelHold(message) {
    if (!hold) return;
    var h = hold;
    hold = null;
    cancelAnimationFrame(h.frame);
    if (h.row) h.row.classList.remove('holding');
    if (h.bar) h.bar.style.width = '0%';
    if (h.hint) h.hint.textContent = h.hintText || '1.5초 길게 눌러 해제';
    if (message) setNotice(message);
  }

  function startHold(sw) {
    if (hold) return;
    if (!sw || sw.disabled) return;
    if (sw.dataset.key !== 'whiteboard_only') return;
    if (!state.session.whiteboard_only) return;
    var row = sw.closest('.row');
    if (!row) return;
    var hint = row.querySelector('.hint');
    var bar = row.querySelector('.holdbar');
    hold = {
      row: row,
      hint: hint,
      bar: bar,
      hintText: hint ? hint.textContent : '1.5초 길게 눌러 해제',
      start: performance.now(),
      frame: 0
    };
    row.classList.add('holding');
    if (hint) hint.textContent = '계속 누르고 있으세요…';
    if (bar) bar.style.width = '0%';

    function tick(now) {
      if (!hold) return;
      var elapsed = now - hold.start;
      var progress = Math.min(1, elapsed / HOLD_MS);
      if (hold.bar) hold.bar.style.width = (progress * 100).toFixed(1) + '%';
      if (elapsed >= HOLD_MS) {
        var h = hold;
        hold = null;
        suppressClickUntil = performance.now() + 120;
        h.row.classList.remove('holding');
        if (h.bar) h.bar.style.width = '0%';
        state.session.whiteboard_only = false;
        state.session.whiteboard_sidecar = false;
        state.notice = '화이트보드 전용을 해제했습니다.';
        render();
        return;
      }
      hold.frame = requestAnimationFrame(tick);
    }
    hold.frame = requestAnimationFrame(tick);
  }

  function setBusy(busy) {
    if (hold) cancelHold('1.5초 길게 눌러 해제');
    if (state.busy === busy) return;
    state.busy = busy;
    state.notice = busy
      ? '세션 상태를 작업 중으로 바꿨습니다. 사이드카 전환은 유휴 상태에서만 가능합니다.'
      : '세션 상태를 유휴로 바꿨습니다.';
    render();
  }

  function resetAll() {
    if (hold) cancelHold('1.5초 길게 눌러 해제');
    state.busy = false;
    state.session = defaults();
    state.effective = { conv_history_access: false, ext_chat_access: [] };
    state.open = { A: true, B: true, C: true };
    state.cTab = 'mode';
    state.notice = '초기 상태로 되돌렸습니다. 모드만 새 세션에 기억되고 고영향 권한은 항상 꺼짐으로 시작합니다.';
    render();
  }

  document.addEventListener('pointerdown', function (e) {
    var sw = e.target && e.target.closest ? e.target.closest('.switch') : null;
    if (!sw || sw.disabled) return;
    if (e.button !== undefined && e.button !== 0) return;
    if (sw.dataset.key === 'whiteboard_only' && state.session.whiteboard_only) {
      startHold(sw);
    }
  });

  window.addEventListener('pointerup', function () {
    if (hold) cancelHold('1.5초 길게 눌러 해제');
  });
  window.addEventListener('pointercancel', function () {
    if (hold) cancelHold('1.5초 길게 눌러 해제');
  });
  window.addEventListener('blur', function () {
    if (hold) cancelHold('1.5초 길게 눌러 해제');
  });
  document.addEventListener('visibilitychange', function () {
    if (document.hidden && hold) cancelHold('1.5초 길게 눌러 해제');
  });

  document.addEventListener('keydown', function (e) {
    if (e.key === 'Escape') {
      if (hold) {
        cancelHold('1.5초 길게 눌러 해제');
        e.preventDefault();
        return;
      }
      var anyOpen = VIEWS.some(function (v) { return state.open[v]; });
      if (anyOpen) {
        VIEWS.forEach(function (v) { state.open[v] = false; });
        state.notice = '패널을 닫았습니다. 우하단 트리거로 다시 열 수 있습니다.';
        render();
      }
      return;
    }
    var sw = e.target && e.target.closest ? e.target.closest('.switch') : null;
    if (!sw) return;
    if (e.key === ' ' || e.key === 'Enter') {
      if (e.repeat) return;
      if (sw.dataset.key === 'whiteboard_only' && state.session.whiteboard_only && !sw.disabled) {
        e.preventDefault();
        startHold(sw);
      }
    }
  });

  document.addEventListener('keyup', function (e) {
    var sw = e.target && e.target.closest ? e.target.closest('.switch') : null;
    if (!sw) return;
    if (e.key === ' ' || e.key === 'Enter') {
      if (hold && hold.row === sw.closest('.row')) {
        e.preventDefault();
        cancelHold('1.5초 길게 눌러 해제');
      }
    }
  });

  document.addEventListener('click', function (e) {
    var t = e.target;
    if (!t || !t.closest) return;

    var tab = t.closest('[data-tab]');
    if (tab) {
      state.cTab = tab.dataset.tab;
      render();
      return;
    }

    var viewBtn = t.closest('button[data-view]');
    if (viewBtn) {
      state.view = viewBtn.dataset.view;
      render();
      return;
    }

    var busyBtn = t.closest('#busySeg button');
    if (busyBtn) {
      setBusy(busyBtn.dataset.busy === '1');
      return;
    }

    if (t.closest('#resetBtn')) {
      resetAll();
      return;
    }

    var closeBtn = t.closest('[data-close]');
    if (closeBtn) {
      state.open[closeBtn.dataset.close] = false;
      render();
      return;
    }

    var trig = t.closest('[data-trigger]');
    if (trig) {
      var v = trig.dataset.trigger;
      state.open[v] = !state.open[v];
      render();
      return;
    }

    var sw = t.closest('.switch');
    if (sw) {
      if (sw.disabled) return;
      var key = sw.dataset.key;
      if (key === 'whiteboard_only') {
        if (performance.now() < suppressClickUntil) return;
        if (state.session.whiteboard_only) return;
        toggleKey(key);
        return;
      }
      if (key === 'whiteboard_sidecar' && state.busy) return;
      toggleKey(key);
    }
  });

  render();
})();
