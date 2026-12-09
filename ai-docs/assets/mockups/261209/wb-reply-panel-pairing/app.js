/* wb:reply ↔ wb:panel pairing mockup — pure visual; all content is fixture text.
   One data set, three layout renderers (option 1/2/3), two surfaces
   (whiteboard stream, dashboard whiteboard.update card). */
(function () {
  'use strict';

  var $ = function (s, r) { return (r || document).querySelector(s); };
  var $$ = function (s, r) { return Array.prototype.slice.call((r || document).querySelectorAll(s)); };
  var reduced = window.matchMedia && matchMedia('(prefers-reduced-motion: reduce)').matches;

  var state = { opt: 1, open: false, view: 'both', theme: 'dark' };
  var openMap = {}; // per-panel override of state.open, keyed by data-key

  function ico(id, cls) {
    return '<svg class="' + (cls || '') + '" viewBox="0 0 16 16" aria-hidden="true"><use href="#' + id + '"/></svg>';
  }
  function isOpenKey(k) { return openMap[k] === undefined ? state.open : openMap[k]; }

  /* ── fixture content ─────────────────────────────────────── */
  var P = { id: 'p248', name: 'analysis', title: 'wb:reply ↔ wb:panel 페어링 렌더링 분석', at: '10:46', ver: 'v1', lines: '38줄' };

  var R1 = {
    about: '분석 결과 한 줄로 요약해 줘',
    body: '<p><strong>같은 배치의 <code>wb:reply</code>와 <code>wb:panel</code>은 한 묶음으로 그립니다.</strong> 답변은 항상 보이고, 근거와 상세 분석은 패널을 펼쳐서 확인합니다.</p>' +
      '<ul><li>패널을 접어도 답변은 그대로 읽힙니다</li><li>후속 턴의 참조는 <code>re: #p248</code> 칩으로 연결합니다</li></ul>',
    at: '10:46', eid: 'e41'
  };
  var R2 = {
    about: 'p248에서 말한 칩 규칙, 대시보드에도 똑같이 들어가?',
    body: '<p>네. 대시보드 <code>whiteboard.update</code> 카드의 답변 푸터에도 같은 <code>re: #p248</code> 칩이 들어가고, 누르면 해당 패널로 이동합니다.</p>',
    at: '10:58', eid: 'e57', chip: { pid: P.id, title: P.title }
  };
  var R3 = {
    about: '',
    body: '<p>다음 단계 구현 계획은 <code>next-phase</code> 패널로 따로 정리할 예정입니다. 패널이 만들어지면 이 칩이 링크로 바뀝니다.</p>',
    at: '10:59', eid: 'e58', chip: { pending: true, name: 'next-phase' }
  };

  var PANEL_DOC =
    '<h4>1. 렌더링 규칙</h4>' +
    '<p>답변이 어떤 패널을 가리키는지에 따라 배치가 달라집니다.</p>' +
    '<table><thead><tr><th>참조</th><th>배치</th><th>칩</th></tr></thead><tbody>' +
    '<tr><td><code>panel="analysis"</code> · 같은 배치</td><td>한 묶음으로 렌더</td><td>없음</td></tr>' +
    '<tr><td><code>panel="p248"</code> · 후속 턴</td><td>시간순 위치 유지</td><td><code>re: #p248</code></td></tr>' +
    '<tr><td><code>panel="next-phase"</code> · 미생성</td><td>시간순 위치 유지</td><td>음영 칩(비링크)</td></tr>' +
    '</tbody></table>' +
    '<div class="ws-view"><div class="vh">ws:view · 페어링 판정 흐름</div><div class="flow">' +
    '<span class="step">wb:reply<small>panel="…"</small></span><span class="arr">→</span>' +
    '<span class="step hl">같은 배치?<small>인접 · 동일 batch</small></span><span class="arr">→</span>' +
    '<span class="step">한 묶음 / 칩<small>.wb-rcard + .entry-panel</small></span></div></div>' +
    '<h4>2. 마크업</h4>' +
    '<pre><code>&lt;wb:reply panel="analysis"&gt;한 줄 답변&lt;/wb:reply&gt;\n&lt;wb:panel name="analysis"&gt;# 상세 분석 …&lt;/wb:panel&gt;</code></pre>' +
    '<ul><li>답변은 <code>.wb-rcard</code> 그대로, 패널은 <code>.entry-panel</code> 그대로 재사용</li><li>접힘 상태에서도 답변 카드는 줄어들지 않음</li></ul>';

  var PANEL_PREVIEW =
    '<p><strong>페어링 규칙 3종</strong></p>' +
    '<ul><li>같은 배치 → 한 묶음으로 렌더</li><li>후속 턴 → 시간순 위치 + <code>re:</code> 칩</li><li>미생성 → 음영 비링크 칩</li></ul>' +
    '<p>상세 표와 판정 흐름도는 패널에서 확인합니다.</p>';

  var NOTES = {
    1: '<b>① 답변 위 · 패널 도킹</b> — 답변 카드 바로 아래에 패널 막대가 붙어 한 장의 카드처럼 읽힙니다. 네이티브 <code>&lt;details&gt;</code> 그대로 유지. 패널 메타(이름·버전)는 답변 밑에 위치.',
    2: '<b>② 통합 프레임 · 답변 밴드 고정</b> — 패널 헤더(#pN·제목·메타)가 맨 위, 답변은 헤더 바로 아래에 고정, 상세는 그 아래로 펼침. 답변을 접히는 영역 밖에 두려면 <code>&lt;summary&gt;</code> 대신 <code>button[aria-expanded]</code> 토글이 필요.',
    3: '<b>③ 분리 카드 · 좌측 레일</b> — 두 카드는 기존 모양을 그대로 두고 primary 틴트 레일과 노드로만 한 쌍임을 표시. 마크업 변경이 가장 작지만 시각적 결속은 가장 약함.'
  };

  /* ── shared fragments ────────────────────────────────────── */
  function chipHtml(c) {
    if (!c) return '';
    if (c.pending) {
      return '<span class="wb-rechip pending" aria-disabled="true" title="아직 생성되지 않은 패널입니다 — 생성되면 링크로 바뀝니다">' +
        ico('i-pending') + '<span class="re">re:</span><span class="ttl">' + c.name + ' · 대기 중</span></span>';
    }
    return '<button type="button" class="wb-rechip" data-jump="' + c.pid + '" title="#' + c.pid + ' · ' + c.title + ' 로 이동">' +
      '<span class="re">re:</span><span class="pid">#' + c.pid + '</span><span class="ttl">· ' + c.title + '</span>' + ico('i-jump') + '</button>';
  }
  function badge() { return '<span class="evi lead" title="리드 답변">L</span>'; }
  function time(t) { return '<span class="rat"><span class="entry-at">' + t + '</span></span>'; }

  function replyCard(r) {
    var about = r.about
      ? '<div class="wb-rabout">' + ico('i-q', 'wb-rqi') + '<span class="wb-raq">' + r.about + '</span></div>' : '';
    var foot = r.chip ? '<div class="wb-rfoot">' + chipHtml(r.chip) + '</div>' : '';
    return '<div class="wb-rcard">' + about + '<div class="wb-rrow"><div class="wb-rbody">' + r.body + '</div></div>' + foot + '</div>';
  }

  function panelHead(open) {
    return '<span class="pmark">' + ico('i-env', 'c') + ico('i-env-open', 'o') + '</span>' +
      '<span class="entry-recap"><span class="pid">#' + P.id + '</span>' + P.title + '</span>' +
      '<span class="pchev">' + ico('i-chev') + '</span>' +
      '<span class="pmeta"><span class="entry-at">' + P.at + '</span><span class="pfname">' + P.name + '</span><span class="pfver">' + P.ver + '</span><span>' + P.lines + '</span></span>';
  }
  function bodyDoc() { return '<div class="pbody"><div class="entry-body doc-body">' + PANEL_DOC + '</div></div>'; }

  function detailsPanel(key) {
    var o = isOpenKey(key);
    return '<details class="entry-panel" data-key="' + key + '" data-pid="' + P.id + '"' + (o ? ' open' : '') + '>' +
      '<summary data-toggle aria-expanded="' + o + '">' + panelHead() + '</summary>' + bodyDoc() + '</details>';
  }

  function entry(kind, t, text) {
    var evi = kind === 'owner' ? '<span class="evi owner">O</span>' : '<span class="evi lead">L</span>';
    return '<div class="wb-entry ' + kind + '"><div class="entry-line">' + evi + '<span class="entry-text"><span class="entry-at">' + t + '</span>' + text + '</span></div></div>';
  }

  /* ── whiteboard stream ───────────────────────────────────── */
  function streamPair(opt) {
    var key = 's-analysis';
    if (opt === 1) {
      return '<div class="pair o1">' + badge() + time(R1.at) + '<div class="stack">' + replyCard(R1) + detailsPanel(key) + '</div></div>';
    }
    if (opt === 2) {
      var o = isOpenKey(key);
      return '<div class="pair o2">' + badge() + time(R1.at) +
        '<div class="frame entry-panel" data-key="' + key + '" data-pid="' + P.id + '"' + (o ? ' data-open' : '') + '>' +
        '<button type="button" class="phead" data-toggle aria-expanded="' + o + '">' + panelHead() + '</button>' +
        '<div class="band">' + replyCard(R1) + '</div>' + bodyDoc() + '</div></div>';
    }
    return '<div class="pair o3">' + badge() + time(R1.at) + replyCard(R1) + detailsPanel(key) + '</div>';
  }

  function standaloneReply(r) {
    return '<div class="wb-reply' + (r.about ? '' : ' wb-noabout') + '">' + badge() + time(r.at) + replyCard(r) + '</div>';
  }

  function foldBar() {
    return '<details class="wb-lfold"><summary><span class="rl">' + ico('i-fchev', 'wb-fchev') + '</span>' +
      '<span class="wb-fbar"><span class="lbl">이전 로그 6건 · 10:47–10:55</span>' +
      '<span class="wb-fpv">토큰 점검표 갱신 — wb-rcard 라디우스 10px 확정</span></span></summary>' +
      entry('agent', '10:47', '<code>.wb-rcard</code> / <code>.entry-panel</code> 토큰 점검 시작') +
      entry('agent', '10:49', '패널 요약 막대 높이(24px)와 답변 카드 패딩 비교') +
      entry('agent', '10:52', '접힘 상태에서 답변 가독성 확인 — 이상 없음') +
      entry('agent', '10:55', '토큰 점검표 갱신 — wb-rcard 라디우스 10px 확정') +
      '</details>';
  }

  function renderStream() {
    $('#stream').innerHTML =
      '<div class="tbar"><span class="tname">wb:reply 페어링 설계</span><span class="tkey">wb-reply-pairing</span></div>' +
      '<div class="scroller history-live">' +
      entry('owner', '10:44', '분석 결과 한 줄로 요약해 줘 — 패널은 접어둬도 돼.') +
      entry('agent', '10:45', 'reply/panel 렌더 경로 조사 후 분석 패널을 올립니다.') +
      streamPair(state.opt) +
      foldBar() +
      entry('agent', '10:57', '후속 질문을 확인했습니다.') +
      entry('owner', '10:57', 'p248에서 말한 칩 규칙, 대시보드에도 똑같이 들어가?') +
      standaloneReply(R2) +
      standaloneReply(R3) +
      entry('agent', '11:00', '다음 단계 패널을 준비하는 중입니다.') +
      '</div>';
  }

  /* ── dashboard whiteboard.update card ────────────────────── */
  function dReply(r) {
    var about = r.about
      ? '<div class="wbupdate-reply-about" title="' + r.about + '">' + ico('i-q', 'wbupdate-reply-qi') + '<span class="wbupdate-reply-aq">' + r.about + '</span></div>' : '';
    return '<div class="wbupdate-reply">' + about + '<div class="wbupdate-reply-body"><div class="wbupdate-reply-prose md">' + r.body + '</div>' +
      '<div class="wbupdate-reply-foot"><span class="wbupdate-reply-tag">' + ico('i-bubble') + '답변</span>' + chipHtml(r.chip) +
      '<a class="wbupdate-reply-jump" href="#' + r.eid + '">#' + r.eid + ' ↗</a></div></div></div>';
  }
  function dBar(open) {
    return '<button type="button" class="wbupdate-panel wbupdate-row" data-toggle aria-expanded="' + open + '">' +
      '<span class="wbupdate-panel-label">' + ico('i-env') + '패널</span><span class="pid">#' + P.id + '</span>' +
      '<span class="wbupdate-text">' + P.title + '</span><span class="pchev">' + ico('i-chev') + '</span></button>';
  }
  function dPreview() { return '<div class="pbody"><div class="wbupdate-panel-body md">' + PANEL_PREVIEW + '</div></div>'; }
  function dPanelWrap(key) {
    var o = isOpenKey(key);
    return '<div class="wbupdate-panel-wrap entry-panel" data-key="' + key + '" data-pid="' + P.id + '"' + (o ? ' data-open' : '') + '>' + dBar(o) + dPreview() + '</div>';
  }
  function dPair(opt) {
    var key = 'd-analysis';
    if (opt === 1) return '<div class="dpair o1">' + dReply(R1) + dPanelWrap(key) + '</div>';
    if (opt === 2) {
      var o = isOpenKey(key);
      return '<div class="dpair o2 entry-panel" data-key="' + key + '" data-pid="' + P.id + '"' + (o ? ' data-open' : '') + '>' +
        dBar(o) + '<div class="dband">' + dReply(R1) + '</div>' + dPreview() + '</div>';
    }
    return '<div class="dpair o3">' + dReply(R1) + dPanelWrap(key) + '</div>';
  }
  function dCard(at, rows) {
    return '<article class="wbeffects wbupdate"><div class="wbupdate-head"><b>화이트보드</b><span class="t">' + at + '</span></div>' +
      '<div class="wbupdate-topic"><div class="wbupdate-bar"><b>wb:reply 페어링 설계</b><span class="wbupdate-key">wb-reply-pairing</span></div>' +
      '<div class="wbupdate-rows">' + rows + '</div></div></article>';
  }

  function renderDash() {
    var log = '<div class="wbupdate-log-well"><div class="wbupdate-row wbupdate-log"><span class="wbupdate-l">L</span>' +
      '<span class="wbupdate-text">reply/panel 렌더 경로 조사 후 분석 패널을 올립니다.</span></div></div>';
    $('#dash').innerHTML = '<div class="scroller">' +
      '<div class="cmsg">분석 결과 한 줄로 요약해 줘 — 패널은 접어둬도 돼.</div>' +
      dCard('10:46', log + dPair(state.opt)) +
      '<div class="cmsg">p248에서 말한 칩 규칙, 대시보드에도 똑같이 들어가?</div>' +
      dCard('10:58', dReply(R2) + dReply(R3)) +
      '</div>';
  }

  /* ── open / close (smooth) ───────────────────────────────── */
  function elOpen(p) { return p.tagName === 'DETAILS' ? p.open : p.hasAttribute('data-open'); }
  function mark(p, v) {
    if (p.tagName === 'DETAILS') p.open = v;
    else if (v) p.setAttribute('data-open', '');
    else p.removeAttribute('data-open');
  }
  function setOpen(p, want, animate) {
    var body = p.querySelector(':scope > .pbody');
    var btn = p.querySelector(':scope > [data-toggle]');
    if (btn) btn.setAttribute('aria-expanded', String(want));
    if (p._a) { p._a.cancel(); p._a = null; }
    if (elOpen(p) === want) return;
    if (!body || animate === false || reduced) { mark(p, want); return; }
    var h, a, done;
    if (want) {
      mark(p, true);
      h = body.getBoundingClientRect().height;
      a = p._a = body.animate([{ height: '0px', opacity: 0 }, { height: h + 'px', opacity: 1 }], { duration: 220, easing: 'cubic-bezier(.2,.7,.2,1)' });
      done = function () { if (p._a === a) p._a = null; };
    } else {
      h = body.getBoundingClientRect().height;
      a = p._a = body.animate([{ height: h + 'px', opacity: 1 }, { height: '0px', opacity: 0 }], { duration: 180, easing: 'ease-in' });
      done = function () { if (p._a === a) { mark(p, false); p._a = null; } };
    }
    a.onfinish = done;
    setTimeout(done, 260); // safety net when animation clocks are throttled (background tab)
  }

  /* ── jump chip ───────────────────────────────────────────── */
  var toastTimer = 0;
  function toast(msg) {
    var t = $('#toast'); t.textContent = msg; t.classList.add('on');
    clearTimeout(toastTimer); toastTimer = setTimeout(function () { t.classList.remove('on'); }, 2600);
  }
  function jump(pid, from) {
    var root = from.closest('#stream, #dash');
    var target = root && $('[data-pid="' + pid + '"]', root);
    var sc = root && $('.scroller', root);
    if (!target || !sc) return;
    var y = target.getBoundingClientRect().top - sc.getBoundingClientRect().top + sc.scrollTop - 28;
    sc.scrollTo({ top: Math.max(0, y), behavior: reduced ? 'auto' : 'smooth' });
    target.classList.remove('flash');
    setTimeout(function () { target.classList.add('flash'); }, reduced ? 0 : 220);
    setTimeout(function () { target.classList.remove('flash'); }, 2000);
    toast(root.id === 'dash'
      ? '#' + pid + ' 로 이동 — 실제 대시보드에서는 화이트보드의 해당 패널로 점프합니다'
      : '#' + pid + ' 패널로 이동했습니다');
  }

  /* ── wiring ──────────────────────────────────────────────── */
  function syncControls() {
    $$('#seg-opt button').forEach(function (b) { b.setAttribute('aria-selected', String(+b.dataset.opt === state.opt)); });
    $$('#seg-open button').forEach(function (b) { b.setAttribute('aria-pressed', String((b.dataset.open === '1') === state.open)); });
    $$('#seg-view button').forEach(function (b) { b.setAttribute('aria-pressed', String(b.dataset.view === state.view)); });
    $$('#seg-theme button').forEach(function (b) { b.setAttribute('aria-pressed', String(b.dataset.theme === state.theme)); });
    $('#opt-note').innerHTML = NOTES[state.opt];
    $('#stage').dataset.view = state.view;
    document.documentElement.dataset.theme = state.theme;
  }
  function renderAll() {
    var s = $('#stream .scroller'), d = $('#dash .scroller');
    var st = s ? s.scrollTop : 0, dt = d ? d.scrollTop : 0;
    renderStream(); renderDash();
    $('#stream .scroller').scrollTop = st; $('#dash .scroller').scrollTop = dt;
    syncControls();
  }

  document.addEventListener('click', function (e) {
    var t = e.target.closest('[data-toggle]');
    if (t) {
      e.preventDefault();
      var p = t.closest('.entry-panel');
      var want = !elOpen(p);
      openMap[p.dataset.key] = want;
      setOpen(p, want);
      return;
    }
    var j = e.target.closest('[data-jump]');
    if (j) { jump(j.dataset.jump, j); return; }
    var a = e.target.closest('a[href^="#"]');
    if (a) { e.preventDefault(); toast(a.textContent.replace(' ↗', '') + ' — 실제 화면에서는 화이트보드 해당 항목으로 이동합니다'); return; }
    var b = e.target.closest('#seg-opt button');
    if (b) { state.opt = +b.dataset.opt; renderAll(); return; }
    b = e.target.closest('#seg-open button');
    if (b) {
      state.open = b.dataset.open === '1'; openMap = {};
      syncControls();
      $$('.entry-panel[data-key]').forEach(function (p) { setOpen(p, state.open); });
      return;
    }
    b = e.target.closest('#seg-view button');
    if (b) { state.view = b.dataset.view; syncControls(); return; }
    b = e.target.closest('#seg-theme button');
    if (b) { state.theme = b.dataset.theme; syncControls(); }
  });

  // Optional deep link, e.g. index.html?opt=2&open=1&view=stream&theme=light
  var q = new URLSearchParams(location.search);
  if (q.get('opt')) state.opt = Math.min(3, Math.max(1, +q.get('opt') || 1));
  if (q.get('open') === '1') state.open = true;
  if (/^(stream|dash|both)$/.test(q.get('view') || '')) state.view = q.get('view');
  if (q.get('theme') === 'light') state.theme = 'light';

  renderAll();
})();
