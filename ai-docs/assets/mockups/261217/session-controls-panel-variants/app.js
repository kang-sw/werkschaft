(function () {
  'use strict';

  var PERM_KEYS = [
    'dashboard_control_access',
    'conv_history_access',
    'ext_chat_access',
    'computer_use_access',
    'hiring'
  ];
  var PERMS = [
    ['dashboard_control_access', '대시보드 제어 (MCP)'],
    ['conv_history_access', '전체 대화 기록 접근'],
    ['ext_chat_access', '외부 메신저 접근'],
    ['computer_use_access', '컴퓨터 사용'],
    ['hiring', '세션 요청 허용']
  ];
  var MESSENGERS = ['Telegram', 'Slack', 'Discord'];
  var VIEWS = ['v1', 'v2', 'v3'];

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

  var state = { busy: false, session: defaults() };
  var open = { v1: true, v2: true, v3: true };
  var holdTimer = null;
  var holdRow = null;
  var holdArmed = false;

  function on(key) {
    var v = state.session[key];
    return Array.isArray(v) ? v.length > 0 : !!v;
  }

  function rowHTML(o) {
    var disabled = o.disabled ? ' disabled' : '';
    var hint = o.hint ? '<span class="hint">' + o.hint + '</span>' : '';
    var badge = o.restart ? '<span class="badge">재시작 필요</span>' : '';
    var cls = 'row' + (o.sub ? ' sub' : '') + (o.checked ? ' on' : '') + (o.disabled ? ' disabled' : '');
    return (
      '<div class="' + cls + '" data-row="' + o.key + '">' +
        '<div class="meta"><span class="label">' + o.label + '</span>' + hint + '</div>' +
        badge +
        '<button type="button" class="switch" role="switch" aria-checked="' + (o.checked ? 'true' : 'false') +
          '" aria-label="' + o.label + '" data-key="' + o.key + '"' + disabled + '>' +
          '<span class="knob"></span>' +
        '</button>' +
        '<span class="holdbar" aria-hidden="true"></span>' +
      '</div>'
    );
  }

  function panelHTML() {
    var s = state.session;
    var html = '';

    /* Group 1 · 모드 · 워크플로 */
    html += '<section class="group group-mode">';
    html += '<div class="ghead"><span class="gtitle">모드 · 워크플로</span><span class="gnote">새 세션 자동 기억</span></div>';
    html += rowHTML({
      key: 'whiteboard_only',
      label: '화이트보드 전용',
      checked: s.whiteboard_only,
      hint: s.whiteboard_only ? '1.5초 길게 눌러 해제' : '한 번 클릭으로 켜기'
    });
    if (s.whiteboard_only) {
      html += rowHTML({
        key: 'whiteboard_sidecar',
        label: '사이드카 에이전트 사용',
        sub: true,
        checked: s.whiteboard_sidecar,
        disabled: state.busy,
        hint: state.busy ? '유휴 상태일 때만 전환 가능' : '화이트보드에 붙는 보조 에이전트'
      });
    }
    html += rowHTML({
      key: 'user_input_router',
      label: '사용자 입력 라우터 사용',
      checked: s.user_input_router,
      hint: '확장 슬롯 · 세션별 적용'
    });
    html += '</section>';

    /* Group 2 · 고영향 권한 */
    html += '<section class="group group-perm">';
    html += '<div class="ghead"><span class="gtitle">고영향 권한 <span class="gcount">5종</span></span><span class="gnote">새 세션 항상 꺼짐</span></div>';
    for (var i = 0; i < PERMS.length; i++) {
      var key = PERMS[i][0];
      var label = PERMS[i][1];
      if (key === 'ext_chat_access') {
        var chatOn = s.ext_chat_access.length > 0;
        html += rowHTML({
          key: key,
          label: label,
          checked: chatOn,
          restart: chatOn,
          hint: chatOn ? '메신저별로 세부 허용' : '외부 메신저 도구 사용 허용'
        });
        if (chatOn) {
          for (var m = 0; m < MESSENGERS.length; m++) {
            var name = MESSENGERS[m];
            html += rowHTML({
              key: 'messenger:' + name,
              label: name,
              sub: true,
              checked: s.ext_chat_access.indexOf(name) !== -1
            });
          }
        }
      } else if (key === 'conv_history_access') {
        html += rowHTML({
          key: key,
          label: label,
          checked: s.conv_history_access,
          restart: s.conv_history_access,
          hint: '기존 대화 전체 검색 허용'
        });
      } else if (key === 'hiring') {
        html += rowHTML({
          key: key,
          label: label,
          checked: s.hiring,
          hint: '루트 세션 전용'
        });
      } else if (key === 'dashboard_control_access') {
        html += rowHTML({
          key: key,
          label: label,
          checked: s.dashboard_control_access,
          hint: '대시보드 UI 제어 도구 허용'
        });
      } else {
        html += rowHTML({
          key: key,
          label: label,
          checked: s[key],
          hint: '화면 · 입력 장치 제어 허용'
        });
      }
    }
    html += '</section>';
    return html;
  }

  function permCount() {
    var n = 0;
    for (var i = 0; i < PERM_KEYS.length; i++) {
      if (on(PERM_KEYS[i])) n++;
    }
    return n;
  }

  function render() {
    document.querySelectorAll('[data-panel]').forEach(function (el) {
      el.innerHTML = panelHTML();
    });

    var count = permCount();
    VIEWS.forEach(function (v) {
      var trig = document.querySelector('[data-trigger="' + v + '"]');
      var panel = document.querySelector('[data-panelwrap="' + v + '"]');
      if (!trig || !panel) return;
      var dot = trig.querySelector('.trig-dot');
      var badge = trig.querySelector('.trig-count');
      if (dot) dot.hidden = !state.session.whiteboard_only;
      if (badge) {
        badge.hidden = count === 0;
        badge.textContent = '권한 ' + count;
      }
      trig.classList.toggle('on', state.session.whiteboard_only);
      trig.setAttribute('aria-expanded', String(open[v]));
      panel.hidden = !open[v];
    });

    document.querySelectorAll('#busySeg button').forEach(function (b) {
      b.classList.toggle('on', (b.dataset.busy === '1') === state.busy);
    });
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
    } else if (key === 'ext_chat_access') {
      s.ext_chat_access = s.ext_chat_access.length ? [] : ['Telegram'];
    } else {
      s[key] = !s[key];
      if (key === 'whiteboard_only' && !s.whiteboard_only) {
        s.whiteboard_sidecar = false;
      }
    }
    render();
  }

  function cancelHold() {
    if (holdTimer) {
      clearTimeout(holdTimer);
      holdTimer = null;
    }
    if (holdRow) {
      holdRow.classList.remove('holding');
      holdRow = null;
    }
  }

  /* Press-and-hold (1.5s) to turn off 화이트보드 전용 while ON. */
  document.addEventListener('pointerdown', function (e) {
    var sw = e.target.closest('.switch[data-key="whiteboard_only"]');
    if (!sw || sw.disabled) return;
    if (!state.session.whiteboard_only) return;
    if (e.button !== undefined && e.button !== 0) return;

    cancelHold();
    holdRow = sw.closest('.row');
    if (holdRow) holdRow.classList.add('holding');

    holdTimer = setTimeout(function () {
      holdTimer = null;
      holdRow = null;
      state.session.whiteboard_only = false;
      state.session.whiteboard_sidecar = false;
      holdArmed = true;
      render();
    }, 1500);
  });

  function releaseHold() {
    cancelHold();
    if (holdArmed) {
      setTimeout(function () { holdArmed = false; }, 350);
    }
  }

  window.addEventListener('pointerup', releaseHold);
  window.addEventListener('pointercancel', releaseHold);
  window.addEventListener('blur', releaseHold);

  document.addEventListener('click', function (e) {
    var viewBtn = e.target.closest('button[data-view]');
    if (viewBtn) {
      document.body.dataset.view = viewBtn.dataset.view;
      document.querySelectorAll('button[data-view]').forEach(function (b) {
        b.classList.toggle('on', b === viewBtn);
      });
      return;
    }

    if (e.target.closest('#resetBtn')) {
      cancelHold();
      holdArmed = false;
      state.session = defaults();
      state.busy = false;
      open = { v1: true, v2: true, v3: true };
      render();
      return;
    }

    var busyBtn = e.target.closest('#busySeg button');
    if (busyBtn) {
      state.busy = busyBtn.dataset.busy === '1';
      render();
      return;
    }

    var trig = e.target.closest('[data-trigger]');
    if (trig) {
      var v = trig.dataset.trigger;
      open[v] = !open[v];
      render();
      return;
    }

    var sw = e.target.closest('.switch');
    if (sw) {
      if (sw.disabled) return;
      var key = sw.dataset.key;
      if (key === 'whiteboard_only') {
        /* OFF only via a 1.5s hold; ignore ordinary clicks while ON and
           any click synthesized right after a completed hold. */
        if (holdArmed || state.session.whiteboard_only) return;
      }
      toggleKey(key);
    }
  });

  render();
})();
