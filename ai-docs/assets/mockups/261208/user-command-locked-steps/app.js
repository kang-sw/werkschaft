/* User Command `steps` + `locked` mockup. Pure view logic over inline fixtures;
   no network, no storage. Three tabs: list/preview, editor, call_user alert. */
(function () {
  'use strict';
  var $ = function (s, r) { return (r || document).querySelector(s); };
  var $$ = function (s, r) { return Array.prototype.slice.call((r || document).querySelectorAll(s)); };
  var esc = function (s) { return String(s == null ? '' : s).replace(/[&<>"]/g, function (c) { return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' }[c]; }); };
  var ic = function (n, s, cls) { return '<svg class="ic ' + (cls || '') + '" width="' + (s || 13) + '" height="' + (s || 13) + '"><use href="#i-' + n + '"/></svg>'; };
  var rid = function () { return 'x_' + Math.random().toString(16).slice(2, 8); };

  /* ---------- toast ---------- */
  var toastEl = $('#toast'), toastT = 0;
  function toast(msg, warn) {
    toastEl.textContent = msg;
    toastEl.className = 'mk-toast show' + (warn ? ' warn' : '');
    clearTimeout(toastT);
    toastT = setTimeout(function () { toastEl.className = 'mk-toast'; }, 2400);
  }

  /* ---------- tiny bash highlighter (ucmd-hl-*) ---------- */
  function hl(src) {
    var cmd = true;
    var re = /(#.*$)|("[^"]*"|'[^']*')|(&&|\|\||\||;|2>&1|>>?)|((?:^|(?<=\s))--?[A-Za-z][\w-]*)|(\S+)/gm;
    return String(src).replace(re, function (m, c, s, o, f, w) {
      if (c) return '<span class="ucmd-hl-c">' + esc(c) + '</span>';
      if (s) { cmd = false; return '<span class="ucmd-hl-s">' + esc(s) + '</span>'; }
      if (o) { cmd = o !== '2>&1' && o.charAt(0) !== '>'; return '<span class="ucmd-hl-o">' + esc(o) + '</span>'; }
      if (f) return '<span class="ucmd-hl-f">' + esc(f) + '</span>';
      if (w) {
        if (cmd) { cmd = false; return '<span class="ucmd-hl-x">' + esc(w) + '</span>'; }
        if (/^\d+$/.test(w)) return '<span class="ucmd-hl-n">' + esc(w) + '</span>';
        return esc(w);
      }
      return m;
    });
  }

  /* ---------- fixtures (shape mirrors register_user_command / call_user `steps`) ---------- */
  var CMDS = {
    lint: { id: 'local-lint', label: '로컬 린트 실행', description: 'go vet + 프런트엔드 lint', cwd: 'agents-plugin-tool', line: 'go vet ./... && npm --prefix frontend run lint', prompt: '' },
    daemon: {
      id: 'daemon-rebuild-reload', label: '데몬 빌드 후 로컬 리로드', description: '데몬 바이너리를 빌드한 뒤 개발 데몬에 리로드합니다.', prompt: '리로드 후 헬스체크 결과를 확인해 주세요.',
      steps: [
        { label: '데몬 빌드', cwd: 'agents-plugin-tool', line: 'go build -o bin/wsdaemon ./cmd/wsdaemon', locked: { lane: 'default', timeout_sec: 900 } },
        { label: '로컬 리로드', cwd: '', line: 'bin/wsdaemon reload --local', locked: false }
      ]
    },
    remote: {
      id: 'w5090-test-collect', label: 'w5090 원격 테스트 후 결과 수집', description: 'w5090에서 -short 테스트를 돌리고 리포트를 가져옵니다.', prompt: '실패한 패키지가 있으면 원인을 요약해 주세요.',
      steps: [
        { label: '원격 테스트', cwd: 'agents-plugin-tool', line: 'go test -short ./internal/... 2>&1 | tee .test-out/report.txt', locked: { lane: 'default', profile: 'w5090', timeout_sec: 1800, sync_dirs: ['agents-plugin-tool'], fetch_paths: ['agents-plugin-tool/.test-out'] } },
        { label: '결과 수집', cwd: 'agents-plugin-tool/.test-out', line: 'node scripts/summarize-report.mjs report.txt', locked: false }
      ]
    }
  };
  var LIST = [CMDS.lint, CMDS.daemon, CMDS.remote];

  /* ---------- shared pieces ---------- */
  function lockChip(s) {
    if (!s.locked) return '<span class="ls-chip local">' + ic('unlock', 11) + 'local</span>';
    var L = s.locked;
    return '<span class="ls-chip lock">' + ic('lock', 11) + 'locked · ' + esc(L.profile || L.lane || 'default') + '</span>';
  }
  function optChips(s) {
    var L = s.locked, o = [];
    if (!L) return '';
    if (L.profile) o.push('lane ' + (L.lane || 'default'));
    if (L.timeout_sec) o.push('timeout ' + L.timeout_sec + 's');
    if (L.sync_dirs && L.sync_dirs.length) o.push('sync ' + L.sync_dirs.length);
    if (L.fetch_paths && L.fetch_paths.length) o.push('fetch ' + L.fetch_paths.length);
    if (L.exclusive) o.push('exclusive');
    if (L.job_breakaway) o.push('breakaway');
    return o.map(function (t) { return '<span class="ls-chip opt">' + esc(t) + '</span>'; }).join('');
  }
  function sumChips(steps) {
    if (!steps || !steps.length) return '';
    var any = steps.some(function (s) { return s.locked; });
    var prof = '';
    steps.forEach(function (s) { if (s.locked && s.locked.profile && !prof) prof = s.locked.profile; });
    var flow = steps.map(function (s) {
      return s.locked ? '<span class="lk">' + ic('lock', 11) + '</span>' : ic('unlock', 11);
    }).join('<span class="ar">→</span>');
    return '<span class="ls-sum"><span class="ls-n" title="단계 ' + steps.length + '개">' + ic('chain', 11) + steps.length + '단계</span>' +
      '<span class="ls-flow' + (any ? '' : ' all-local') + '" title="잠금 흐름">' + flow + '</span>' +
      (prof ? '<span class="ls-chip remote" title="원격 profile">' + esc(prof) + '</span>' : '') + '</span>';
  }
  function stepRow(s, i, st) {
    var k = st ? st.k : 'pending';
    var idx = k === 'ok' ? ic('check', 12) : k === 'fail' ? ic('x', 12) : k === 'skipped' ? ic('skip', 12) : k === 'running' ? ic('spin', 13, 'spin') : String(i + 1);
    /* v2: header band (idx + label + chips) wrapping a recessed body (status + code well) */
    return '<div class="ls-step' + (s.locked ? ' lk' : '') + ' st-' + k + '">' +
      '<div class="ls-step-hd"><span class="ls-idx">' + idx + '</span><span class="ls-step-lbl">' + esc(s.label || ('단계 ' + (i + 1))) + '</span>' + lockChip(s) +
      (s.cwd ? '<span class="ls-chip cwd" title="cwd: ' + esc(s.cwd) + '">' + esc(s.cwd) + '</span>' : '') + optChips(s) + '</div>' +
      '<div class="ls-step-main">' +
      (st && st.sub ? '<div class="ls-step-sub ' + (st.cls || '') + '">' + st.sub + '</div>' : '') +
      '<div class="ls-code">' + hl(s.line) + '</div></div></div>';
  }
  function holdBtn(attrs, idle, cls) {
    return '<button type="button" class="ls-hold ' + (cls || '') + '" data-hold="bar" ' + attrs + '><span class="t-idle">' + idle + '</span><span class="t-hold">누르는 중…</span><span class="t-ready">놓으면 실행</span></button>';
  }
  var PIPE = '<div class="ls-pipe">' + ic('info', 13) + '<span><b>파이프라인 1개(ExecID 1개)</b>로 순서대로 실행 · 데몬이 재로드돼도 유지 · 단계가 <code>exit≠0</code> 또는 <code>timeout 124</code>이면 즉시 중단</span></div>';

  /* ---------- row (shared by tab 1 and tab 2) ---------- */
  function rowHtml(c, o) {
    var steps = c.steps;
    return '<div class="uc-item ucmd-card' + (o.open ? ' is-open' : '') + '" role="listitem" data-id="' + esc(c.id) + '">' +
      '<div class="uc-row"><div class="uc-body" role="button" tabindex="0" aria-expanded="' + (!!o.open) + '" data-toggle="' + esc(c.id) + '">' +
      '<span class="ucmd-src user">사용자</span><div class="uc-main"><span class="uc-title" title="' + esc(c.description || c.label) + '">' + esc(c.label) + '</span>' +
      '<span style="display:contents" data-sumhost>' + sumChips(steps) + '</span>' +
      (!steps && c.cwd ? '<span class="ucmd-cwd" title="cwd: ' + esc(c.cwd) + '">' + esc(c.cwd) + '</span>' : '') +
      (c.prompt ? '<span class="uc-pmark" title="저장된 프롬프트">' + ic('chat', 12) + '</span>' : '') + '</div>' +
      '<span class="uc-chev">' + ic('chev', 13) + '</span></div>' +
      '<div class="ucmd-acts">' +
      '<button type="button" class="ucmd-ibtn ucmd-ibtn-run is-hold" data-hold="radial" data-act="run" data-id="' + esc(c.id) + '" title="' + (steps ? '1초 길게 눌러 ' + steps.length + '단계 실행' : '1초 길게 눌러 실행') + '" aria-label="실행">' + ic('play', 13) + '</button>' +
      '<button type="button" class="ucmd-ibtn ucmd-ibtn-ask is-hold" data-hold="radial" data-act="ask" data-id="' + esc(c.id) + '" title="1초 길게 눌러 에이전트에게 요청" aria-label="에이전트에게 요청">' + ic('ask', 14) + '</button>' +
      '<button type="button" class="ucmd-ibtn ucmd-ibtn-more" aria-expanded="' + (!!o.editing) + '" title="영구 편집 / 삭제" aria-label="영구 편집 / 삭제">' + ic('more', 14) + '</button>' +
      '</div></div>' + (o.drawer || '') + '</div>';
  }

  /* =========================================================
     TAB 1 — list + read-only step preview
     ========================================================= */
  var openId = CMDS.daemon.id;
  function byId(id) { return LIST.filter(function (c) { return c.id === id; })[0]; }
  function previewDrawer(c) {
    if (!c.steps) {
      return '<div class="uc-drawer"><div class="uc-dh"><span class="uc-pill inst">인스턴스 편집</span><span>단일 라인 — <code style="font:10.5px var(--wb-mono)">steps</code> 없음, 기존 동작 그대로</span></div>' +
        '<div class="ls-code">' + hl(c.line) + '</div></div>';
    }
    return '<div class="uc-drawer" data-kind="steps"><div class="uc-dh"><span class="uc-pill multi">' + ic('chain', 11) + '단계 미리보기</span><span>읽기 전용 · 수정은 ⋯ 영구 편집에서</span></div>' +
      '<div class="ls-steps">' + c.steps.map(function (s, i) { return stepRow(s, i); }).join('') + '</div>' + PIPE +
      '<div class="uc-foot">' + holdBtn('data-act="run" data-id="' + esc(c.id) + '"', ic('play', 12) + ' 1초 길게 눌러 ' + c.steps.length + '단계 실행') +
      '<button type="button" class="uc-tbtn ask is-hold" data-hold="radial" data-act="ask" data-id="' + esc(c.id) + '">' + ic('ask', 13) + '<span>에이전트에게 요청</span></button></div></div>';
  }
  function renderList() {
    $('#l-list').innerHTML = LIST.map(function (c) {
      var open = openId === c.id;
      return rowHtml(c, { open: open, drawer: open ? previewDrawer(c) : '' });
    }).join('');
  }
  function renderSpecs() {
    var h = function (cls, st, p) { return '<button type="button" class="ls-hold spec ' + cls + '" style="--p:' + p + '" tabindex="-1"><span class="t-idle">' + ic('play', 12) + ' 1초 길게 눌러 2단계 실행</span><span class="t-hold">누르는 중…</span><span class="t-ready">놓으면 실행</span></button>'; };
    var r = function (cls) { return '<span class="ucmd-ibtn ucmd-ibtn-run is-hold spec ' + cls + '">' + ic('play', 13) + '</span>'; };
    $('#l-specs').innerHTML =
      '<figure>' + h('', '', 0) + '<figcaption>대기</figcaption></figure>' +
      '<figure>' + h('d-hold-active', '', .55) + '<figcaption>누르는 중 (바 채움 0→100% / 1s)</figcaption></figure>' +
      '<figure>' + h('d-hold-ready', '', 1) + '<figcaption>준비됨 (놓으면 실행)</figcaption></figure>' +
      '<figure style="flex-direction:row;align-items:center;gap:8px">' + r('') + r('d-hold-active') + r('d-hold-ready') + '<figcaption>행 ▶ (방사형)</figcaption></figure>';
  }
  var subEl = $('#l-sub'), SUB0 = subEl.textContent, subT = 0;
  function setSub(t, cls) { clearTimeout(subT); subEl.textContent = t; subEl.className = 'ucmd-pop-sub' + (cls ? ' ' + cls : ''); }
  function resetSub() { setSub(SUB0, ''); }
  function onToggle(el) {
    var id = el.getAttribute('data-toggle');
    openId = openId === id ? '' : id;
    renderList();
    var again = $('[data-toggle="' + id + '"]', $('#l-list'));
    if (again && openId === id) again.focus();
  }
  $('#l-list').addEventListener('click', function (e) {
    var b = e.target.closest('[data-toggle]');
    if (b) onToggle(b);
  });
  $('#l-list').addEventListener('keydown', function (e) {
    var b = e.target.closest('[data-toggle]');
    if (b && b === e.target && (e.key === 'Enter' || e.key === ' ')) { e.preventDefault(); onToggle(b); }
  });

  /* =========================================================
     Hold-to-confirm (1s). Release after ready = confirm.
     ========================================================= */
  var hold = null;
  function holdName(btn) { var c = byId(btn.getAttribute('data-id')); return c ? c.label : ''; }
  function holdStart(btn) {
    if (hold || btn.disabled) return;
    hold = { btn: btn, ready: false };
    btn.classList.add('d-hold-active');
    if (btn.closest('#l-pop')) setSub('▶ ' + holdName(btn) + ' — 누르는 중… 1초 유지하세요', 'is-holding-run');
    hold.t = setTimeout(function () {
      if (!hold) return;
      hold.ready = true;
      btn.classList.add('d-hold-ready');
      var c = byId(btn.getAttribute('data-id'));
      if (btn.closest('#l-pop')) setSub(btn.getAttribute('data-act') === 'ask' ? '↗ 놓으면 에이전트에게 요청합니다' : '▶ 놓으면 ' + (c && c.steps ? c.steps.length + '단계 파이프라인을' : '명령을') + ' 실행합니다', 'is-holding-run');
    }, 1000);
  }
  function holdEnd(cancel) {
    if (!hold) return;
    var h = hold; hold = null;
    clearTimeout(h.t);
    h.btn.classList.remove('d-hold-active', 'd-hold-ready');
    if (h.btn.closest('#l-pop')) resetSub();
    if (cancel) return;
    if (!h.ready) {
      if (h.btn.closest('#l-pop')) { setSub('1초 이상 누르고 계세요', 'is-early'); subT = setTimeout(resetSub, 1600); }
      toast('1초 이상 길게 눌러야 실행됩니다', true);
      return;
    }
    confirmHold(h.btn);
  }
  function confirmHold(btn) {
    var act = btn.getAttribute('data-act');
    if (act === 'a-run' || act === 'a-retry') {
      if (btn.getAttribute('data-card') === 'live') { startLive(); return; }
      toast('목업: 정적 스냅샷 카드입니다 — 왼쪽 첫 카드에서 눌러보세요');
      return;
    }
    if (act === 'del') { toast('목업: 커맨드 삭제 요청'); return; }
    var c = byId(btn.getAttribute('data-id'));
    var name = c ? c.label : '';
    if (act === 'ask') { toast('↗ 에이전트에게 요청됨 — ' + name); return; }
    toast('▶ ' + name + (c && c.steps ? ' · ' + c.steps.length + '단계' : '') + ' 실행 요청 · ExecID ' + rid() + ' (목업)');
  }
  document.addEventListener('pointerdown', function (e) {
    if (e.button !== 0) return;
    var b = e.target.closest('[data-hold]');
    if (b) holdStart(b);
  });
  document.addEventListener('pointerup', function () { holdEnd(false); });
  document.addEventListener('pointercancel', function () { holdEnd(true); });
  document.addEventListener('pointerout', function (e) {
    if (hold && hold.btn.contains(e.target) && !hold.btn.contains(e.relatedTarget)) holdEnd(true);
  });
  document.addEventListener('keydown', function (e) {
    var b = e.target.closest && e.target.closest('[data-hold]');
    if (b && (e.key === ' ' || e.key === 'Enter') && !e.repeat) { e.preventDefault(); holdStart(b); }
    else if (e.key === 'Escape') holdEnd(true);
  });
  document.addEventListener('keyup', function (e) {
    if (hold && (e.key === ' ' || e.key === 'Enter')) holdEnd(false);
  });
  document.addEventListener('focusout', function (e) { if (hold && hold.btn === e.target) holdEnd(true); });
  document.addEventListener('contextmenu', function (e) { if (e.target.closest && e.target.closest('[data-hold]')) e.preventDefault(); });

  /* =========================================================
     TAB 2 — permanent edit drawer (single line ⇄ steps)
     ========================================================= */
  var edit = { cmd: null, dirty: false };
  function clone(o) { return JSON.parse(JSON.stringify(o)); }
  function loadPreset(p) {
    if (p === 'single') { edit.cmd = clone(CMDS.lint); edit.dirty = false; }
    else if (p === 'upgraded') {
      var l = clone(CMDS.lint);
      edit.cmd = { id: l.id, label: l.label, description: l.description, prompt: l.prompt, steps: [{ label: '린트', cwd: l.cwd, line: l.line, locked: false }, { label: '', cwd: '', line: '', locked: false }] };
      edit.dirty = true;
    } else { edit.cmd = clone(CMDS.remote); edit.dirty = false; }
    $$('.mk-seg button').forEach(function (b) { b.setAttribute('aria-pressed', String(b.getAttribute('data-preset') === p)); });
    renderEdit();
  }
  function editor(line) {
    var rows = Math.max(1, String(line).split('\n').length);
    return '<div class="ucmd-code" style="--rows:' + rows + '"><span class="ucmd-code-gl">$</span><pre class="ucmd-code-hl" aria-hidden="true"><code>' + hl(line) + '</code></pre>' +
      '<textarea class="ucmd-code-ta" rows="' + rows + '" spellcheck="false" data-f="line" placeholder="실행할 셸 명령">' + esc(line) + '</textarea></div>';
  }
  function gf(name, hint, ph, val, type) {
    return '<label class="ls-gf"><span class="ls-fl">' + name + (hint ? ' <i>' + hint + '</i>' : '') + '</span><input class="ls-in mono" data-t="' + name + '" type="' + (type || 'text') + '" placeholder="' + esc(ph) + '" value="' + esc(val == null ? '' : val) + '"></label>';
  }
  function sel(name, opts, val) {
    return '<label class="ls-gf"><span class="ls-fl">' + name + ' <i>기본값 사용 가능</i></span><select class="ls-in mono" data-t="' + name + '"><option value="">(기본)</option>' +
      opts.map(function (o) { return '<option value="' + o + '"' + (o === val ? ' selected' : '') + '>' + o + '</option>'; }).join('') + '</select></label>';
  }
  function tags(name, arr, ph) {
    return '<div class="ls-gf"><span class="ls-fl">' + name + '</span><div class="ls-tags" data-tags="' + name + '">' +
      (arr || []).map(function (t) { return '<span class="ls-tag">' + esc(t) + '<button type="button" aria-label="제거">' + ic('x', 9) + '</button></span>'; }).join('') +
      '<input placeholder="' + ph + '" aria-label="' + name + ' 추가"></div></div>';
  }
  function sw(name, on, hint) {
    return '<label class="ls-swl"><input type="checkbox" data-t="' + name + '"' + (on ? ' checked' : '') + '><span class="ls-sw"></span><code>' + name + '</code>' + (hint ? '<span class="ls-hint">' + hint + '</span>' : '') + '</label>';
  }
  function trayStr(L) {
    var p = [];
    p.push('lane ' + (L.lane || 'default'));
    if (L.profile) p.push('profile ' + L.profile);
    if (L.timeout_sec) p.push('timeout ' + L.timeout_sec + 's');
    if (L.sync_dirs && L.sync_dirs.length) p.push('sync ' + L.sync_dirs.length);
    if (L.fetch_paths && L.fetch_paths.length) p.push('fetch ' + L.fetch_paths.length);
    if (L.exclusive) p.push('exclusive');
    if (L.job_breakaway) p.push('breakaway');
    return p.length === 1 && !L.lane ? '기본값 · locked: true' : p.join(' · ');
  }
  function trayHtml(L, open) {
    L = L || {};
    return '<details class="ls-adv"' + (open ? ' open' : '') + '><summary>' + ic('chev', 11, 'chev') + '<span>exec.locked 옵션</span><span class="sum" data-sum>' + esc(trayStr(L)) + '</span></summary><div class="ls-adv-body">' +
      '<div class="ls-g3">' + gf('lane', '', 'default', L.lane) + gf('profile', '비우면 로컬', '(로컬)', L.profile) + gf('timeout_sec', '', '(없음)', L.timeout_sec, 'number') + '</div>' +
      '<div class="ls-g2">' + tags('sync_dirs', L.sync_dirs, '경로 추가 ⏎') + tags('fetch_paths', L.fetch_paths, '경로 추가 ⏎') + '</div>' +
      '<div class="ls-g2">' + sel('mode', ['run', 'hold'], L.mode) + sel('sync_mode', ['incremental', 'ephemeral'], L.sync_mode) + '</div>' +
      '<div class="ls-sws">' + sw('exclusive', L.exclusive, '레인 전체 슬롯 점유') + sw('job_breakaway', L.job_breakaway, '') + '</div>' +
      '<div class="ls-hint"><code>priority</code>는 <code>user</code>로 고정 · 모든 값을 비우면 <code>locked: true</code> 단축형으로 저장됩니다.</div></div></details>';
  }
  function stepCard(s, i) {
    var locked = !!s.locked;
    return '<div class="ls-card' + (locked ? ' is-locked' : '') + '" data-step>' +
      '<div class="ls-card-hd"><span class="ls-idx" data-idx>' + (i + 1) + '</span>' +
      '<input class="ls-in" data-t="label" placeholder="단계 이름 (선택)" value="' + esc(s.label || '') + '" aria-label="단계 이름">' +
      '<button type="button" class="ls-lock" data-a="lock" aria-pressed="' + locked + '" title="잠금 실행(exec.locked) 켜기/끄기">' + lockInner(locked) + '</button>' +
      '<span class="ls-mv"><button type="button" class="ls-ib" data-a="up" title="위로" aria-label="위로">' + ic('up', 14) + '</button><button type="button" class="ls-ib" data-a="down" title="아래로" aria-label="아래로">' + ic('down', 14) + '</button><button type="button" class="ls-ib del" data-a="del" title="단계 삭제" aria-label="단계 삭제">' + ic('trash', 14) + '</button></span></div>' +
      '<div class="ls-card-body">' +
      '<div class="ls-f"><label>cwd</label><input class="ls-in mono" data-t="cwd" placeholder="worktree 루트 기준 (선택)" value="' + esc(s.cwd || '') + '"></div>' +
      '<div class="ls-f top"><label>line</label>' + editor(s.line || '') + '</div>' +
      trayHtml(typeof s.locked === 'object' ? s.locked : {}, locked && typeof s.locked === 'object' && Object.keys(s.locked).length > 0) + '</div></div>';
  }
  function lockInner(on) { return on ? ic('lock', 12) + 'locked' : ic('unlock', 12) + 'local'; }
  function footHtml() {
    return '<div class="uc-foot"><button type="button" class="uc-tbtn del is-hold" data-hold="radial" data-act="del"><span>' + ic('trash', 13) + '</span><span class="uc-lab"><span class="when-idle">삭제</span><span class="when-ready">놓으면 삭제</span></span></button>' +
      '<span class="uc-dirtytag" data-dirtytag hidden>● 수정됨</span><span class="uc-grow"></span>' +
      '<button type="button" class="uc-btn uc-btn-quiet" data-mock="닫기 (목업)">닫기</button>' +
      '<button type="button" class="uc-btn warn" data-a="revert" disabled>' + ic('undo', 13) + '되돌리기</button>' +
      '<button type="button" class="uc-btn green" data-a="save" disabled>' + ic('save', 13) + '저장</button></div>';
  }
  function editDrawer(c) {
    var meta = function (extra) {
      return '<label class="uc-field"><span class="uc-lbl">설명 <i>선택 · 행 툴팁</i></span><input class="ucmd-input" data-t="description" value="' + esc(c.description || '') + '"></label>' + (extra || '');
    };
    var prompt = '<label class="uc-field"><span class="uc-lbl">프롬프트 <i>선택 · ↗ 요청에 기본으로 첨부</i></span><textarea class="ucmd-ta" rows="2" data-t="prompt" placeholder="에이전트에게 보낼 기본 지시">' + esc(c.prompt || '') + '</textarea></label>';
    if (!c.steps) {
      return '<div class="uc-drawer" data-kind="edit" data-mode="single"><div class="uc-dh"><span class="uc-pill edit">영구 편집</span><span>저장하면 이 템플릿 자체가 바뀝니다</span></div>' +
        '<div class="uc-grid2"><label class="uc-field"><span class="uc-lbl">라벨</span><input class="ucmd-input" data-t="label" value="' + esc(c.label) + '"></label>' +
        '<label class="uc-field"><span class="uc-lbl">cwd <i>선택</i></span><input class="ucmd-input mono" data-t="cwd" value="' + esc(c.cwd || '') + '"></label></div>' +
        meta() +
        '<div class="uc-field"><span class="uc-lbl">실행할 명령 <span class="uc-lines" data-lines>1줄</span></span>' + editor(c.line) +
        '<div class="ls-upg"><button type="button" class="uc-link" data-a="to-multi">' + ic('plus', 11) + '단계 추가</button><span class="ls-upg-hint">잠금 실행 · 여러 단계로 나누기</span></div></div>' +
        prompt + footHtml() + '</div>';
    }
    return '<div class="uc-drawer" data-kind="edit" data-mode="multi"><div class="uc-dh"><span class="uc-pill edit">영구 편집</span><span class="uc-pill multi">' + ic('chain', 11) + '다단계</span><span class="uc-grow"></span>' +
      '<button type="button" class="uc-link" data-a="to-single" hidden>단일 라인으로 되돌리기</button></div>' +
      '<div class="uc-grid2" style="grid-template-columns:minmax(0,1fr) minmax(0,220px)"><label class="uc-field"><span class="uc-lbl">라벨</span><input class="ucmd-input" data-t="label" value="' + esc(c.label) + '"></label>' +
      '<label class="uc-field"><span class="uc-lbl">id <i>변경 불가</i></span><input class="ucmd-input mono" value="' + esc(c.id) + '" readonly title="id는 생성 후 바꿀 수 없습니다"></label></div>' +
      meta() +
      '<div class="ls-sechd"><span class="t">단계</span><span class="c" data-count></span></div>' +
      '<div class="ls-cards" data-cards>' + c.steps.map(stepCard).join('') + '</div>' +
      '<button type="button" class="ls-add" data-a="add">' + ic('plus', 12) + '단계 추가</button>' + PIPE + prompt + footHtml() + '</div>';
  }
  function renderEdit() {
    var c = edit.cmd;
    $('#e-list').innerHTML = rowHtml(c, { open: true, editing: true, drawer: editDrawer(c) });
    syncEdit();
    setDirty(edit.dirty);
  }
  function drawer() { return $('#e-list .uc-drawer'); }
  function readTray(card) {
    var L = {}, d = $('.ls-adv', card), v = function (n) { var i = $('[data-t="' + n + '"]', d); return i ? i.value.trim() : ''; };
    if (v('lane')) L.lane = v('lane');
    if (v('profile')) L.profile = v('profile');
    if (v('timeout_sec')) L.timeout_sec = +v('timeout_sec');
    if (v('mode')) L.mode = v('mode');
    if (v('sync_mode')) L.sync_mode = v('sync_mode');
    ['sync_dirs', 'fetch_paths'].forEach(function (n) {
      var t = $$('[data-tags="' + n + '"] .ls-tag', d).map(function (e) { return e.firstChild.textContent; });
      if (t.length) L[n] = t;
    });
    if ($('[data-t="exclusive"]', d).checked) L.exclusive = true;
    if ($('[data-t="job_breakaway"]', d).checked) L.job_breakaway = true;
    return L;
  }
  function liveSteps() {
    return $$('.ls-card', drawer()).map(function (card) {
      return { locked: card.classList.contains('is-locked') ? readTray(card) : false };
    });
  }
  function syncEdit() {
    var dw = drawer();
    if (!dw) return;
    var cards = $$('.ls-card', dw);
    if (dw.getAttribute('data-mode') === 'multi') {
      cards.forEach(function (c, i) {
        $('[data-idx]', c).textContent = i + 1;
        $('[data-a="up"]', c).disabled = i === 0;
        $('[data-a="down"]', c).disabled = i === cards.length - 1;
        $('[data-a="del"]', c).disabled = cards.length === 1;
      });
      $('[data-count]', dw).textContent = cards.length + '개';
      var steps = liveSteps();
      $('[data-a="to-single"]', dw).hidden = !(cards.length === 1 && !steps[0].locked);
      $('[data-sumhost]', $('#e-list')).innerHTML = sumChips(steps);
    } else {
      var ta = $('.ucmd-code-ta', dw), n = ta.value.split('\n').length;
      $('[data-lines]', dw).textContent = n + '줄';
    }
  }
  function setDirty(on) {
    edit.dirty = on;
    var dw = drawer();
    if (!dw) return;
    $('[data-dirtytag]', dw).hidden = !on;
    $('[data-a="revert"]', dw).disabled = !on;
    $('[data-a="save"]', dw).disabled = !on;
  }
  function harvest() {
    var dw = drawer(), c = edit.cmd, g = function (n) { var i = $('[data-t="' + n + '"]', dw); return i ? i.value : undefined; };
    ['label', 'description', 'prompt'].forEach(function (n) { var v = g(n); if (v !== undefined) c[n] = v; });
    return c;
  }
  var tab2 = $('#e-list');
  tab2.addEventListener('input', function (e) {
    var t = e.target;
    if (t.classList.contains('ucmd-code-ta')) {
      var rows = Math.max(1, t.value.split('\n').length);
      t.rows = rows;
      t.parentNode.style.setProperty('--rows', rows);
      $('code', t.parentNode).innerHTML = hl(t.value);
    }
    var det = t.closest('.ls-adv');
    if (det) $('[data-sum]', det).textContent = trayStr(readTray(det.parentNode));
    setDirty(true);
    syncEdit();
  });
  tab2.addEventListener('keydown', function (e) {
    var t = e.target;
    if (t.matches('.ls-tags input') && e.key === 'Enter' && !e.isComposing) {
      e.preventDefault();
      var v = t.value.trim();
      if (!v) return;
      var tag = document.createElement('span');
      tag.className = 'ls-tag';
      tag.innerHTML = esc(v) + '<button type="button" aria-label="제거">' + ic('x', 9) + '</button>';
      t.parentNode.insertBefore(tag, t);
      t.value = '';
      var det = t.closest('.ls-adv');
      $('[data-sum]', det).textContent = trayStr(readTray(det.parentNode));
      setDirty(true);
    }
    if (t.matches('.ls-tags input') && e.key === 'Backspace' && !t.value && t.previousElementSibling && t.previousElementSibling.classList.contains('ls-tag')) {
      t.previousElementSibling.remove(); setDirty(true);
    }
  });
  tab2.addEventListener('click', function (e) {
    var tagBtn = e.target.closest('.ls-tag button');
    if (tagBtn) {
      var det = tagBtn.closest('.ls-adv'), card = det.parentNode;
      tagBtn.parentNode.remove();
      $('[data-sum]', det).textContent = trayStr(readTray(card));
      setDirty(true);
      return;
    }
    var mock = e.target.closest('[data-mock]');
    if (mock) { toast(mock.getAttribute('data-mock')); return; }
    var b = e.target.closest('[data-a]');
    if (!b || b.disabled) return;
    var a = b.getAttribute('data-a'), dw = drawer(), card2 = b.closest('.ls-card');
    if (a === 'to-multi') {
      var c = harvest();
      var line = $('.ucmd-code-ta', dw).value, cwd = ($('[data-t="cwd"]', dw) || {}).value || '';
      edit.cmd = { id: c.id, label: c.label, description: c.description, prompt: c.prompt, steps: [{ label: '린트', cwd: cwd, line: line, locked: false }, { label: '', cwd: '', line: '', locked: false }] };
      edit.dirty = true;
      $$('.mk-seg button').forEach(function (x) { x.setAttribute('aria-pressed', String(x.getAttribute('data-preset') === 'upgraded')); });
      renderEdit();
      var last = $$('.ls-card .ucmd-code-ta', drawer()).pop();
      if (last) last.focus();
      toast('기존 line이 1단계로 승격되었습니다 — 빈 2단계를 채워 보세요');
      return;
    }
    if (a === 'to-single') {
      var c2 = harvest(), first = $('.ls-card', dw);
      edit.cmd = { id: c2.id, label: c2.label, description: c2.description, prompt: c2.prompt, cwd: $('[data-t="cwd"]', first).value, line: $('.ucmd-code-ta', first).value };
      edit.dirty = true;
      renderEdit();
      toast('단일 라인으로 되돌렸습니다');
      return;
    }
    if (a === 'lock') {
      var on = !card2.classList.contains('is-locked');
      card2.classList.toggle('is-locked', on);
      b.setAttribute('aria-pressed', String(on));
      b.innerHTML = lockInner(on);
      if (on) $('.ls-adv', card2).open = true;
      $('[data-sum]', card2).textContent = trayStr(readTray(card2));
    } else if (a === 'up' && card2.previousElementSibling) card2.parentNode.insertBefore(card2, card2.previousElementSibling);
    else if (a === 'down' && card2.nextElementSibling) card2.parentNode.insertBefore(card2.nextElementSibling, card2);
    else if (a === 'del') card2.remove();
    else if (a === 'add') {
      var wrap = document.createElement('div');
      wrap.innerHTML = stepCard({ locked: false }, 0);
      var nc = wrap.firstChild;
      $('[data-cards]', dw).appendChild(nc);
      $('[data-t="label"]', nc).focus();
    } else if (a === 'revert') { loadPreset(currentPreset()); toast('되돌렸습니다'); return; }
    else if (a === 'save') {
      var n = dw.getAttribute('data-mode') === 'multi' ? $$('.ls-card', dw).length + '단계' : '단일 라인';
      toast('저장됨 (목업) · ' + n);
      setDirty(false);
      return;
    }
    setDirty(true);
    syncEdit();
  });
  function currentPreset() { var b = $('.mk-seg [aria-pressed="true"]'); return b ? b.getAttribute('data-preset') : 'single'; }
  $$('.mk-seg button').forEach(function (b) { b.addEventListener('click', function () { loadPreset(b.getAttribute('data-preset')); }); });

  /* =========================================================
     TAB 3 — call_user alert + run states
     ========================================================= */
  var ALERT = {
    title: 'w5090 원격 테스트를 실행해도 될까요?',
    topic: '테스트',
    message: '변경한 wsdashboard 패키지를 w5090에서 -short로 검증한 뒤 리포트를 가져옵니다.\n승인하시면 아래 2단계가 하나의 파이프라인으로 실행됩니다.',
    label: CMDS.remote.label, steps: CMDS.remote.steps, execId: 'x_9a41c2'
  };
  var Q = { w: 'lane default 슬롯 대기 3s', r: 'w5090 실행 중 00:12' };
  var STATES = {
    idle: {
      label: '대기', steps: [{ k: 'pending' }, { k: 'pending' }], pill: ['', '대기 · 실행 가능'], btn: 'run',
      chip: null
    },
    a1: {
      label: '진행 중 1/2',
      steps: [{ k: 'running', cls: 'run', sub: '<span class="ls-seq">' + Q.w + ' <span class="ar">▸</span> <b>' + Q.r + '</b></span>' }, { k: 'pending' }],
      pill: ['running', ic('lock', 12) + ' Step 1/2 · locked 대기/실행 중 <code>' + ALERT.execId + '</code>'], btn: null,
      chip: { st: 'running', icon: ic('spin', 13, 'spin'), n: '1/2', lbl: '원격 테스트', lk: ic('lock', 11) + '대기/실행', tm: '00:15', dots: ['run', ''] }
    },
    a2: {
      label: '진행 중 2/2',
      steps: [{ k: 'ok', cls: 'ok', sub: 'exit 0 · 00:41' }, { k: 'running', cls: 'run', sub: ic('unlock', 11) + ' local 실행 중 · 00:03' }],
      pill: ['running', ic('unlock', 12) + ' Step 2/2 · local 실행 중 <code>' + ALERT.execId + '</code>'], btn: null,
      chip: { st: 'running', icon: ic('spin', 13, 'spin'), n: '2/2', lbl: '결과 수집', lc: ic('unlock', 11) + 'local', tm: '00:44', dots: ['ok', 'run'] }
    },
    ok: {
      label: '완료',
      steps: [{ k: 'ok', cls: 'ok', sub: 'exit 0 · 00:41' }, { k: 'ok', cls: 'ok', sub: 'exit 0 · 00:06' }],
      pill: ['succeeded', ic('check', 12) + ' 2/2 단계 완료 <code>' + ALERT.execId + '</code>'], btn: 'retry',
      chip: { st: 'ok', icon: '<span style="color:var(--wb-ok)">' + ic('check', 13) + '</span>', n: '2/2', lbl: '완료', tm: '00:47', dots: ['ok', 'ok'] }
    },
    fail: {
      label: '실패 · 단락',
      steps: [{ k: 'fail', cls: 'fail', sub: 'exit 124 · timeout_sec 1800 초과 · 30:00' }, { k: 'skipped', sub: '건너뜀 — 이전 단계 실패' }],
      pill: ['failed', ic('x', 12) + ' Step 1 실패 exit 124 — Step 2 건너뜀 <code>' + ALERT.execId + '</code>'], btn: 'retry',
      err: '원격 테스트가 timeout_sec 1800s를 넘겨 파이프라인이 중단되었습니다. 로그는 실행 HUD에서 확인하세요.',
      chip: { st: 'failed', icon: ic('x', 13), n: '1/2', lbl: '실패 · exit 124', tm: '30:00', dots: ['fail', 'skip'] }
    }
  };
  function chipHtml(c) {
    if (!c) return '<span class="rcpt-cap">실행 전 — 영수증 없음</span>';
    return '<span class="xchip" data-st="' + c.st + '">' + c.icon + '<span class="stp">' + c.n + '</span><span>' + esc(c.lbl) + '</span>' +
      (c.lk ? '<span class="lk">' + c.lk + '</span>' : '') + (c.lc ? '<span class="lc">' + c.lc + '</span>' : '') +
      '<span class="tm">' + c.tm + '</span><span class="xdots">' + c.dots.map(function (d) { return '<i class="' + d + '"></i>'; }).join('') + '</span></span>';
  }
  function alertCard(id, state) {
    var S = STATES[state];
    var btn = '';
    if (S.btn === 'run') btn = holdBtn('data-act="a-run" data-card="' + id + '"', ic('play', 12) + ' 실행', 'd-ualert-play');
    if (S.btn === 'retry') btn = holdBtn('data-act="a-retry" data-card="' + id + '"', ic('undo', 12) + ' 다시 실행', 'd-ualert-play retry');
    return '<section class="d-ualert" role="alert" data-state="' + state + '">' +
      '<div class="d-ualert-header"><div class="d-ualert-head"><span class="d-ualert-badge">알림</span><strong class="d-ualert-title">' + esc(ALERT.title) + '</strong><span class="d-ualert-topic">주제: ' + ALERT.topic + '</span></div>' +
      '<div class="d-ualert-meta"><span class="ls-state">' + S.label + '</span><time class="d-ualert-time">방금 전</time><button type="button" class="d-ualert-dismiss" aria-label="닫기">✕</button></div></div>' +
      '<p class="d-ualert-body">' + esc(ALERT.message) + '</p>' +
      '<div class="d-ualert-command"><strong>' + esc(ALERT.label) + '</strong>' +
      '<div class="ls-steps">' + ALERT.steps.map(function (s, i) { return stepRow(s, i, S.steps[i]); }).join('') + '</div>' +
      (S.err ? '<p class="d-ualert-command-error">' + esc(S.err) + '</p>' : '') +
      '<div class="d-ualert-command-foot"><span class="d-ualert-command-status" data-status="' + S.pill[0] + '">' + S.pill[1] + '</span>' + btn + '</div></div>' +
      '<div class="d-ualert-actions"><div class="d-ualert-address"><span class="ws">devenv</span><span class="wt">wt-3</span><span class="sep">/</span><span class="br">feat/user-command-steps</span><span class="sep">·</span><span class="lb">lead</span><span class="hn">claude</span></div>' +
      '<button type="button" class="d-ualert-go">이동<span aria-hidden="true">↗</span></button></div></section>' +
      '<div class="rcpt"><span class="rcpt-cap">컴포저 영수증</span>' + chipHtml(S.chip) + '</div>';
  }
  var FRAMES = [
    ['live', 'idle', '초기 · 직접 눌러보기', '▶ 1초 → 대기 → 실행 → 완료'],
    ['s-a1', 'a1', '(a-1) Step 1/2 · 🔒 locked 대기/실행 중', ''],
    ['s-a2', 'a2', '(a-2) Step 2/2 · 🔓 local 실행 중', ''],
    ['s-fail', 'fail', '(b) Step 1 실패 · 단락(short-circuit)', 'exit 124 → Step 2 건너뜀']
  ];
  function renderAlerts() {
    $('#a-grid').innerHTML = FRAMES.map(function (f) {
      return '<div data-frame="' + f[0] + '"><div class="mk-cap">' + f[2] + (f[3] ? ' <i>' + f[3] + '</i>' : '') + '</div><div class="frame-body">' + alertCard(f[0], f[1]) + '</div></div>';
    }).join('');
  }
  var liveT = 0;
  function setLive(state) {
    var el = $('[data-frame="live"] .frame-body');
    if (el) el.innerHTML = alertCard('live', state);
  }
  function startLive() {
    clearTimeout(liveT);
    setLive('a1');
    liveT = setTimeout(function () { setLive('a2'); liveT = setTimeout(function () { setLive('ok'); }, 2400); }, 2400);
  }

  /* ---------- tabs ---------- */
  var TABS = ['list', 'edit', 'alert'];
  function showTab(name) {
    TABS.forEach(function (t) {
      var on = t === name;
      $('#tab-' + t).hidden = !on;
      $('#tab-btn-' + t).setAttribute('aria-selected', String(on));
    });
    holdEnd(true);
  }
  TABS.forEach(function (t) { $('#tab-btn-' + t).addEventListener('click', function () { showTab(t); }); });
  $('.mk-tabs').addEventListener('keydown', function (e) {
    var i = TABS.indexOf((e.target.id || '').replace('tab-btn-', ''));
    if (i < 0 || (e.key !== 'ArrowRight' && e.key !== 'ArrowLeft')) return;
    var n = TABS[(i + (e.key === 'ArrowRight' ? 1 : TABS.length - 1)) % TABS.length];
    showTab(n); $('#tab-btn-' + n).focus();
  });

  /* ---------- init ---------- */
  renderList();
  renderSpecs();
  loadPreset('single');
  renderAlerts();
  var q = (location.hash || '').replace('#', '');
  if (TABS.indexOf(q) >= 0) showTab(q);
})();
