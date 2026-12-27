/* wb-look-thread-rework mockup: one shared topic fixture rendered three ways
   (A minimal thread, B compact card thread, current UI reference). Static
   fixture strings only; no network, no storage. */
(function () {
  'use strict';

  var TOPIC = {
    id: 't42',
    title: '원격 빌드 레인 부하 분산 정책 (Local ↔ wsl-build)',
    ago: '3분 전',
    recap: 'Local·wsl-build 이중 레인 분산 규칙을 확정하는 중입니다. 무거운 -race·다중 패키지는 wsl-build로, 타깃 테스트·Darwin 전용 작업은 Local에 남기는 방향입니다.',
    oldRecapHTML: '<span class="rat">07:18 L</span> 정책 노트에 반영하기 전에 두 가지만 확정해 주세요. 아래 질문 카드에서 한 번에 답하시면 됩니다. #q12 — wsl-build가 SSH/연결 오류로 실패했을 때의 기본 폴백 #q13 — 메가 패키지 전체 -race 실행을 언제 허용할지 답변이 오면 env.remote-build-wsl-profile 노트와… <span class="rat">07:12 L</span> 측정 결과를 정리했습니다. 최근 24시간 heavy 잡 312건 중 71%가 wsl-build로 몰렸고, 같은 시간 Local 레인은 평균 62% 유휴 상태였습니다. 원인은 워커 프롬프트가…'
  };

  var KLBL = { log: '로그', status: '상태', answer: '답변', owner: '오너' };

  var STREAM = [
    { type: 'fold', key: 'f1', range: '06:52–07:08', items: [
      { k: 'status', t: '06:52:10', id: 'e171', text: '토픽 상태 → 조사 중' },
      { k: 'log', t: '06:55:33', id: 'e173', text: 'exec.locked 감사 로그 24시간 구간 수집 (heavy 잡 312건)' },
      { k: 'answer', t: '06:58:02', id: 'e175', qid: '#q11', qtitle: '원격 동기화 대상', pick: 'a) internal/mcp는 agents-plugin-tool·agents-plugin-wsflow·ai-docs/manuals를 함께 동기화하고, 그 외 패키지는 agents-plugin-tool만 동기화한다' },
      { k: 'log', t: '07:03:47', id: 'e176', text: '레인별 큐 대기 분포 계산 — wsl-build p50 18s / p95 2m41s' },
      { k: 'status', t: '07:05:12', id: 'e177', text: '토픽 상태 → 논의 중' },
      { k: 'log', t: '07:08:20', id: 'e178', text: 'wsl-build 큐 대기 p50 18s · Local 유휴 62% 측정 완료' }
    ] },
    { type: 'turn', key: 'r1', t: '07:12:41', id: 'e180',
      about: 'Local이 거의 놀고 있는데 왜 heavy 잡이 전부 원격으로 가?',
      html: '<p>측정 결과를 정리했습니다. 최근 24시간 heavy 잡 <b>312건</b> 중 <b>71%</b>가 wsl-build로 몰렸고, 같은 시간 Local 레인은 평균 <b>62%</b> 유휴 상태였습니다.</p><p>원인은 워커 프롬프트가 "무거우면 원격"만 안내하고 패키지 크기 기준을 주지 않은 데 있습니다. 아래 패널에 레인별 지표와 분산 규칙 초안을 정리했습니다.</p>',
      panel: { id: 'p7', v: 2, of: 2, title: '레인별 부하 측정 · 최근 24시간', open: true } },
    { type: 'fold', key: 'f2', range: '07:14–07:16', items: [
      { k: 'owner', t: '07:14:09', id: 'e182', text: '둘 다 쓰라고 했잖아. Local이 놀고 있으면 안 돼. 정책으로 박아줘' },
      { k: 'log', t: '07:15:30', id: 'e183', text: 'ws-note env.remote-build-wsl-profile 분산 규칙 초안 작성' },
      { k: 'status', t: '07:16:02', id: 'e184', text: '질문 #q12, #q13 열림' }
    ] },
    { type: 'turn', key: 'r2', t: '07:18:05', id: 'e186', re: { id: 'p7', ttl: '레인별 부하 측정' },
      html: '<p>정책 노트에 반영하기 전에 두 가지만 확정해 주세요. 아래 질문 카드에서 한 번에 답하시면 됩니다.</p><ul><li><b>#q12</b> — wsl-build가 SSH/연결 오류로 실패했을 때의 기본 폴백</li><li><b>#q13</b> — 메가 패키지 전체 <code>-race</code> 실행을 언제 허용할지</li></ul><p>답변이 오면 <code>env.remote-build-wsl-profile</code> 노트와 워커 프롬프트를 같은 커밋으로 갱신하겠습니다.</p>' },
    { type: 'fold', key: 'f3', latest: true, range: '07:18–07:21', items: [
      { k: 'log', t: '07:18:44', id: 'e187', text: '정책 노트 diff 준비 (+14 −3)' },
      { k: 'log', t: '07:20:12', id: 'e188', text: 'TestRemoteLaneFallback 타깃 실행 통과 (Local, 41s)' },
      { k: 'log', t: '07:21:03', id: 'e189', text: '질문 응답 대기 — 리드 대기 상태 진입' }
    ] }
  ];

  var QUESTIONS = [
    { id: 'q12', title: '원격 레인 실패 시 기본 폴백',
      ctx: 'wsl-build 프로파일이 SSH/연결 오류(PC 꺼짐·로그아웃)로 실패할 때 워커가 취할 기본 동작입니다.',
      opts: [
        { k: 'a', text: '즉시 Local exec.locked로 폴백하고, 리포트에 원격 실패 사실과 오류 원문을 남긴다 (재시도 루프 없음)', rec: true },
        { k: 'b', text: '30초 뒤 원격으로 1회만 재시도하고, 다시 실패하면 Local로 폴백한다' },
        { k: 'c', text: '폴백하지 않고 작업을 멈춘 뒤 lead에게 blocked로 보고한다 (원격 결과만 신뢰)' }
      ] },
    { id: 'q13', title: '메가 패키지 전체 -race 실행 승인 범위',
      ctx: 'internal/mcp·internal/wsagent 등 메가 패키지 전체 -race는 20분 이상 걸리고 원격 레인 하나를 통째로 점유합니다.',
      opts: [
        { k: 'a', text: '현행 유지 — lead가 필요성을 확인해 승인한 경우에만 wsl-build에서 실행한다', rec: true },
        { k: 'b', text: '야간(02:00–06:00 KST) 유휴 시간대에는 승인 없이 wsl-build에서 자동 실행을 허용한다' },
        { k: 'c', text: 'internal/mcp만 상시 허용하고, 나머지 메가 패키지는 lead 승인을 유지한다' }
      ] }
  ];

  var METRICS = [
    { l: 'wsl-build 점유율', v: '71', u: '%', d: '+18pt', tone: 'amber' },
    { l: 'Local 유휴율', v: '62', u: '%', d: '+9pt', tone: 'red' },
    { l: '원격 큐 대기 p50', v: '18', u: 's', d: 'p95 2m41s', tone: 'blue' },
    { l: '동기화 누락 실패', v: '3', u: '건', d: '−2', tone: 'green' }
  ];
  var ROUTES = [
    ['internal/mcp', '20m31s', 'remote', 'sync_dirs 3종 필요'],
    ['internal/wsagent', '11m02s', 'remote', '—'],
    ['internal/wsdashboard', '6m48s', 'local', '루트 문서 참조'],
    ['internal/wscodeindex', '1m12s', 'local', '—'],
    ['internal/wsconfig', '0m48s', 'local', '—'],
    ['frontend build', '2m05s', 'local', 'Darwin 산출물'],
    ['desktop package', '4m30s', 'local', '서명 필요']
  ];

  var OVERVIEW = [
    { here: true, s: 'discussing', title: TOPIC.title, ago: '3분', badge: ['open', '질문 2'], recap: TOPIC.recap,
      old: '<span class="rat">07:18 L</span> 정책 노트에 반영하기 전에 두 가지만 확정해 주세요. 아래 질문 카드에서 한 번에 답하시면 됩니다. #q12 — wsl-build가 SSH/연결 오류로… <span class="rat">07:12 L</span> 측정 결과를 정리했습니다…' },
    { s: 'implementing', title: 'Codex 멀티플렉서 재접속 안정화', ago: '12분', badge: ['done', '답변 3'],
      recap: 'app-server 재접속 시 세션 재바인딩 누락을 수정 중입니다. 회귀 테스트 2건 추가, Office PC 검증만 남았습니다.',
      old: '<span class="rat">07:04 L</span> 재현 로그를 붙였습니다. 재접속 직후 첫 turn에서 thread id가 비어 있고… <span class="rat">06:51 L</span> 원인 후보는 세 가지입니다. 1) 멀티플렉서 핸드셰이크 순서 2)…' },
    { s: 'awaiting', title: '세션 레일 아카이브 보존 정책', ago: '41분', badge: ['held', '보류 1'],
      recap: '아카이브는 즉시 숨김, 영구 닫기만 확인 모달을 거치도록 확정했습니다. 자식 세션 보존 문구 확인만 남았습니다.',
      old: '<span class="rat">06:30 L</span> 확인 부탁드립니다. 아카이브(숨기기)는 즉시 적용되고 대상 미리보기가 함께 표시됩니다. 영구 닫기는… <span class="rat">06:12 L</span> 두 동작을…' }
  ];

  var state = { view: 'ab', theme: 'dark', ov: false, picks: {}, dock: {} };

  function esc(s) {
    return String(s).replace(/[&<>"']/g, function (c) {
      return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c];
    });
  }
  function stamp(t, id) { return '2026-12-26 ' + t + ' KST · #' + id; }

  var ICON = {
    chev: '<svg class="fchev" viewBox="0 0 16 16" aria-hidden="true"><path d="M6 4l4 4-4 4"/></svg>',
    down: '<svg class="ico pchev" viewBox="0 0 16 16" aria-hidden="true"><path d="M4 6l4 4 4-4"/></svg>',
    up: '<svg class="ico" viewBox="0 0 16 16" aria-hidden="true"><path d="M4 10l4-4 4 4"/></svg>',
    panel: '<svg class="ico pico" viewBox="0 0 16 16" aria-hidden="true"><rect x="2" y="2.5" width="12" height="11" rx="2"/><path d="M5 6h6M5 9h4"/></svg>',
    q: '<svg viewBox="0 0 16 16" aria-hidden="true"><circle cx="8" cy="8" r="7" fill="currentColor" opacity=".18"/><path d="M6.1 6.4a1.95 1.95 0 1 1 3 1.65c-.75.45-1.1.85-1.1 1.55" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round"/><circle cx="8" cy="11.7" r=".85" fill="currentColor"/></svg>',
    more: '<svg class="ico" viewBox="0 0 16 16" aria-hidden="true"><circle cx="4" cy="8" r=".6"/><circle cx="8" cy="8" r=".6"/><circle cx="12" cy="8" r=".6"/></svg>',
    hold: '<svg class="ico" viewBox="0 0 16 16" aria-hidden="true"><path d="M6 4v8M10 4v8"/></svg>'
  };

  function evi(k) {
    if (k === 'log') return '<span class="evi lead">L</span>';
    if (k === 'owner') return '<span class="evi owner">O</span>';
    if (k === 'answer') return '<span class="evi ans">✓</span>';
    return '<span class="evi sys"></span>';
  }

  /* ---------- ws:view panel body (shared by A, B, current) ---------- */
  function panelBody() {
    var m = METRICS.map(function (x) {
      return '<div class="wsv-metric" style="--wsv-accent: var(--wsv-' + x.tone + ')"><div class="wsv-metric-label">' + esc(x.l) + '</div><div class="wsv-metric-val-row"><span class="wsv-metric-value">' + esc(x.v) + '</span><span class="wsv-metric-unit">' + esc(x.u) + '</span><span class="wsv-metric-delta">' + esc(x.d) + '</span></div></div>';
    }).join('');
    var rows = ROUTES.map(function (r) {
      return '<tr><td class="mono">' + esc(r[0]) + '</td><td class="mono">' + esc(r[1]) + '</td><td><span class="lane ' + r[2] + '">' + (r[2] === 'remote' ? 'wsl-build' : 'Local') + '</span></td><td>' + esc(r[3]) + '</td></tr>';
    }).join('');
    return '<div class="wsv-view">' +
      '<div class="wsv-grid wsv-grid-4">' + m + '</div>' +
      '<div class="wsv-callout" style="--wsv-accent: var(--wsv-amber)"><div class="wsv-callout-title">권장 분산 규칙 (초안)</div><div>메가 패키지 전체 실행·다중 패키지 <code>go test</code>·교차 타깃 빌드는 wsl-build로 보내고, 타깃 <code>-race -run</code>·단일 소형 패키지·Darwin 전용·브라우저 테스트는 Local <code>exec.locked</code>에 둡니다. wsl-build에 대기열이 생기면 Local로 넘칩니다.</div></div>' +
      '<details class="wsv-deep"><summary>' + ICON.chev.replace('fchev', 'ico chev') + '<span>패키지별 라우팅 표</span><span class="cnt">7행</span></summary><div class="wsv-deep-body"><table><thead><tr><th>패키지</th><th>평균 소요</th><th>권장 레인</th><th>비고</th></tr></thead><tbody>' + rows + '</tbody></table></div></details>' +
      '</div>';
  }

  /* ---------- proposal renderers (A and B share markup; CSS differs) ---------- */
  function tophead() {
    return '<div class="tophead">' +
      '<div class="tbar"><span class="tstate" title="논의 중"></span><span class="tname" title="' + esc(TOPIC.title) + '">' + esc(TOPIC.title) + '</span>' +
      '<span class="chip policy" title="열린 질문 2"><span class="n">?2</span></span><span class="tago">' + TOPIC.ago + '</span>' +
      '<button type="button" class="ibtn" title="보류" aria-label="보류">' + ICON.hold + '</button>' +
      '<button type="button" class="ibtn" title="토픽 메뉴" aria-label="토픽 메뉴">' + ICON.more + '</button></div>' +
      '<div class="trecap-v2" title="&lt;wb:topic recap=…&gt; · 리드가 직접 작성한 1–2줄 요약">' + esc(TOPIC.recap) + '</div>' +
      '</div>';
  }

  function foldStrip(f) {
    var counts = {};
    f.items.forEach(function (it) { counts[it.k] = (counts[it.k] || 0) + 1; });
    var order = ['owner', 'answer', 'log', 'status'];
    var c = order.filter(function (k) { return counts[k]; }).map(function (k) {
      return '<span class="fc ' + k + '">' + KLBL[k] + ' ' + counts[k] + '</span>';
    }).join('');
    var last = f.items[f.items.length - 1];
    var owner = f.items.filter(function (it) { return it.k === 'owner'; })[0];
    var pv = owner ? '오너: ' + owner.text : (last.text || last.pick);
    var rows = f.items.map(function (it) {
      var txt = it.k === 'answer'
        ? '<span class="qid">' + esc(it.qid) + '</span>' + esc(it.qtitle) + ' → <span class="ans-pick">' + esc(it.pick) + '</span>'
        : esc(it.text);
      return '<div class="fs-row ' + it.k + '" title="' + esc(stamp(it.t, it.id)) + '">' + evi(it.k) + '<span class="txt">' + txt + '</span><span class="hov">' + it.t.slice(0, 5) + ' · #' + it.id + '</span></div>';
    }).join('');
    return '<details class="fs" data-fold="' + f.key + '"><summary title="' + esc(f.items.length + '개 이벤트 · ' + f.range) + '">' + ICON.chev +
      '<span class="fcounts">' + c + '</span><span class="fpv">' + esc(pv) + '</span>' +
      (f.latest ? '<span class="live">최신</span>' : '') +
      '<span class="hov">' + f.range + '</span></summary><div class="fs-list">' + rows + '</div></details>';
  }

  function turn(r) {
    var h = '<article class="tturn" data-entry="' + r.id + '" tabindex="-1">' +
      '<div class="tmeta" title="' + esc(stamp(r.t, r.id)) + '"><span class="evi lead">L</span><span class="who">리드</span>' +
      (r.panel ? '<span class="who-sub">· 응답 + 패널</span>' : '') +
      '<span class="hov">' + r.t + ' · #' + r.id + '</span></div>';
    if (r.about) h += '<div class="rabout">' + ICON.q + '<span class="q">' + esc(r.about) + '</span></div>';
    h += '<div class="md rbody">' + r.html + '</div>';
    if (r.re) h += '<div class="rfoot"><button type="button" class="rechip" data-jump="' + r.re.id + '" title="답하는 패널로 이동"><span class="re">re:</span><span class="pid">#' + r.re.id + '</span><span class="ttl">' + esc(r.re.ttl) + '</span></button></div>';
    if (r.panel) {
      var p = r.panel;
      h += '<section class="pnl" data-panel="' + p.id + '">' +
        '<button type="button" class="pnl-head" aria-expanded="' + (p.open ? 'true' : 'false') + '" title="' + esc('<wb:panel title="' + p.title + '"> · v' + p.v + '/' + p.of) + '">' + ICON.panel +
        '<span class="ptitle">' + esc(p.title) + '</span><span class="hov">#' + p.id + ' · v' + p.v + '/' + p.of + ' · ' + r.t.slice(0, 5) + '</span>' + ICON.down + '</button>' +
        '<div class="pnl-body"' + (p.open ? '' : ' hidden') + '>' + panelBody() + '</div></section>';
    }
    return h + '</article>';
  }

  function dock(key) {
    var cards = QUESTIONS.map(function (q) {
      var opts = q.opts.map(function (o) {
        return '<button type="button" class="opt" data-q="' + q.id + '" data-k="' + o.k + '" aria-pressed="false"><span class="k">' + o.k + '</span><span>' + esc(o.text) + (o.rec ? '<span class="rec">추천</span>' : '') + '</span></button>';
      }).join('');
      return '<div class="qcard" data-qcard="' + q.id + '"><div class="qhead"><span class="qid">#' + q.id + '</span><span class="qcls">정책</span><span class="qtitle">' + esc(q.title) + '</span></div><p class="qctx">' + esc(q.ctx) + '</p><div class="opts" role="group" aria-label="' + esc(q.title) + '">' + opts + '</div></div>';
    }).join('');
    return '<section class="dock" data-dock="' + key + '" aria-label="열린 질문">' +
      '<div class="dock-head"><span class="chip policy"><span class="n">?' + QUESTIONS.length + '</span></span><span class="dtitle">열린 질문</span><span class="dprog" data-prog>0/' + QUESTIONS.length + ' 선택</span><span class="dsp"></span>' +
      '<button type="button" class="dsend" data-send disabled>일괄 답변 보내기</button>' +
      '<button type="button" class="ibtn" data-dock-toggle aria-expanded="true" title="질문 접기/펼치기" aria-label="질문 접기/펼치기">' + ICON.down.replace('ico pchev', 'ico') + '</button></div>' +
      '<div class="dock-body">' + cards + '</div></section>';
  }

  function renderProposal(key) {
    var s = STREAM.map(function (e) { return e.type === 'fold' ? foldStrip(e) : turn(e); }).join('');
    return tophead() + '<div class="stream">' + s + '</div>' + dock(key);
  }

  /* ---------- current UI reference ---------- */
  function renderCurrent() {
    function a(n) { return '<span class="anno" aria-hidden="true">' + n + '</span>'; }
    var f1 = STREAM[0], r1 = STREAM[1], f2 = STREAM[2], r2 = STREAM[3], f3 = STREAM[4];
    function oldFold(f, n) {
      var last = f.items[f.items.length - 1];
      return '<details class="lfold"><summary><span class="rl">' + ICON.chev + '</span><span style="min-width:0"><span class="lbl">이벤트 ' + f.items.length + '개 · ' + f.range + (n ? ' ' + a(n) : '') + '</span><span class="l2">' + esc(last.text || last.pick) + '</span></span></summary>' +
        f.items.map(function (it) {
          if (it.k === 'answer') return '<div class="hrow"><span class="evi ans">✓</span><span class="at">' + it.t + '</span><span style="min-width:0">' + esc(it.qid) + ' ' + esc(it.qtitle) + '</span><span class="hstatus" title="' + esc(it.pick) + '">' + esc(it.pick) + '</span></div>';
          return '<div class="row' + (it.k === 'status' ? ' sys' : '') + '">' + evi(it.k) + '<span class="at">' + it.t + '</span><span style="min-width:0">' + esc(it.text) + '</span></div>';
        }).join('') + '</details>';
    }
    var h = '<div class="tophead"><div class="tbar"><span class="tstate"></span><span class="tname">' + esc(TOPIC.title) + '</span><span class="chip policy"><span class="n">?2</span></span><span class="tago">' + TOPIC.ago + '</span></div>' +
      '<div class="tsub"><div class="trecap-old">' + a(1) + TOPIC.oldRecapHTML + '</div></div>' + '</div>';
    h += '<div class="cur-legend"><span>' + a(1) + '4줄 자동 연결 recap</span><span>' + a(2) + '64px 시간 열</span><span>' + a(3) + '42px 2줄 폴드 바</span><span>' + a(4) + '타임라인 스파인</span><span>' + a(5) + '헤어라인 6종</span><span>' + a(6) + '답변 10em 잘림</span></div>';
    h += '<div class="topic-stream"><div class="mhead"><span><b>기록</b> · 18 ' + a(5) + '</span><span>오너 1 · 질문 2 · 답변 1</span></div><div class="history-live">';
    h += '<div class="row"><span class="evi lead">L</span><span class="at">06:41:02 ' + a(2) + '</span><span>토픽 생성 — 원격 빌드 레인 부하 분산 조사 시작</span></div>';
    h += '<div class="hrow"><span class="evi ans">✓</span><span class="at">06:58:02</span><span style="min-width:0">#q11 원격 동기화 대상 ' + a(6) + '</span><span class="hstatus" title="' + esc(f1.items[2].pick) + '">' + esc(f1.items[2].pick) + '</span></div>';
    h += oldFold(f1, 3);
    h += '<div class="row"><span class="evi lead" style="opacity:0"></span><span class="at"></span><span style="color:var(--wb-muted-fg)">' + a(4) + ' 왼쪽 세로선 = 타임라인 스파인</span></div>';
    h += '<div class="paired"><div class="phead">' + ICON.panel + '<span class="ptitle">' + esc(r1.panel.title) + '</span><span class="meta">07:12 · v2/2 · #p7</span></div>' +
      '<div class="pband"><div class="rabout">' + ICON.q + '<span class="q">' + esc(r1.about) + '</span></div><div class="md">' + r1.html + '</div></div>' +
      '<div class="pbody">' + panelBody() + '</div></div>';
    h += oldFold(f2, 0);
    h += '<div class="row"><span class="evi owner">O</span><span class="at">07:14:09</span><span>' + esc(f2.items[0].text) + '</span></div>';
    h += '<div class="wb-reply"><span class="evi lead">L</span><span class="at">07:18:05</span><div class="wb-rcard"><div class="md">' + r2.html + '</div></div></div>';
    f3.items.forEach(function (it) { h += '<div class="row">' + evi(it.k) + '<span class="at">' + it.t + '</span><span>' + esc(it.text) + '</span></div>'; });
    h += '</div>';
    QUESTIONS.forEach(function (q) {
      h += '<div class="oldq"><div class="cbar"><span>#' + q.id + '</span><span class="ttl">' + esc(q.title) + '</span></div><div class="cbody"><p class="qctx">' + esc(q.ctx) + '</p><div class="opts">' +
        q.opts.map(function (o) { return '<button type="button" class="opt" data-q="cur-' + q.id + '" data-k="' + o.k + '" aria-pressed="false"><span class="k">' + o.k + '</span><span>' + esc(o.text) + '</span></button>'; }).join('') + '</div></div></div>';
    });
    return h + '</div>';
  }

  function renderOverview() {
    var cur = state.view === 'cur';
    var lbl = document.querySelector('.ov-lbl');
    lbl.classList.toggle('old', cur);
    document.getElementById('ovLblMode').textContent = cur ? '현재' : '제안';
    document.getElementById('ovLblText').innerHTML = cur
      ? '개요 카드 본문 = 최근 응답 자동 연결 (3줄 클램프, 시각 접두어 포함)'
      : '개요 카드 본문 = <code>&lt;wb:topic recap="…"&gt;</code> 전용 1–2줄 (자동 연결 없음)';
    document.getElementById('ovGrid').innerHTML = OVERVIEW.map(function (o) {
      return '<button type="button" class="d-ov-card' + (o.here ? ' d-ov-here' : '') + '"><span class="d-ov-head"><span class="d-ov-dot" data-s="' + o.s + '"></span><span class="d-ov-title">' + esc(o.title) + '</span><span class="d-ov-badge ' + o.badge[0] + '">' + esc(o.badge[1]) + '</span><span class="d-ov-ago">' + o.ago + '</span></span>' +
        (cur ? '<span class="d-ov-recap">' + o.old + '</span>' : '<span class="d-ov-recap v2" title="&lt;wb:topic recap=…&gt;">' + esc(o.recap) + '</span>') + '</button>';
    }).join('');
  }

  /* ---------- interactions ---------- */
  var toastTimer = 0;
  function toast(msg) {
    var t = document.getElementById('toast');
    t.textContent = msg; t.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(function () { t.hidden = true; }, 2400);
  }

  function updateDock(d) {
    var picked = QUESTIONS.filter(function (q) { return d.querySelector('.opt[data-q="' + q.id + '"][aria-pressed="true"]'); }).length;
    d.querySelector('[data-prog]').textContent = picked + '/' + QUESTIONS.length + ' 선택' + (picked ? ' · 한 번에 전송' : '');
    var b = d.querySelector('[data-send]');
    b.disabled = picked === 0;
    b.textContent = picked ? '일괄 답변 보내기 (' + picked + ')' : '일괄 답변 보내기';
  }

  function onClick(ev) {
    var t = ev.target;
    var opt = t.closest('.opt');
    if (opt) {
      var grp = opt.parentNode;
      var was = opt.getAttribute('aria-pressed') === 'true';
      grp.querySelectorAll('.opt').forEach(function (o) { o.setAttribute('aria-pressed', 'false'); });
      opt.setAttribute('aria-pressed', was ? 'false' : 'true');
      var d = opt.closest('.dock');
      if (d) updateDock(d);
      return;
    }
    var send = t.closest('[data-send]');
    if (send) {
      var dk = send.closest('.dock');
      var n = dk.querySelectorAll('.opt[aria-pressed="true"]').length;
      toast('목업: 답변 ' + n + '건을 한 번에 전송한 것으로 표시합니다 (실제 전송 없음)');
      return;
    }
    var dt = t.closest('[data-dock-toggle]');
    if (dt) {
      var dd = dt.closest('.dock');
      var col = dd.classList.toggle('collapsed');
      dt.setAttribute('aria-expanded', col ? 'false' : 'true');
      return;
    }
    var ph = t.closest('.pnl-head');
    if (ph) {
      var open = ph.getAttribute('aria-expanded') === 'true';
      ph.setAttribute('aria-expanded', open ? 'false' : 'true');
      ph.nextElementSibling.hidden = open;
      return;
    }
    var j = t.closest('[data-jump]');
    if (j) {
      var scope = j.closest('.topic');
      var p = scope.querySelector('[data-panel="' + j.getAttribute('data-jump') + '"]');
      if (p) {
        p.scrollIntoView({ block: 'center', behavior: 'smooth' });
        p.classList.remove('flash'); void p.offsetWidth; p.classList.add('flash');
      }
      return;
    }
    var vb = t.closest('[data-view]');
    if (vb && vb.closest('#viewSeg')) { setView(vb.getAttribute('data-view')); return; }
    var th = t.closest('[data-theme-set]');
    if (th) { setTheme(th.getAttribute('data-theme-set')); return; }
    if (t.closest('#ovToggle')) { setOverview(!state.ov); return; }
  }

  function pressed(sel, attr, val) {
    document.querySelectorAll(sel).forEach(function (b) { b.setAttribute('aria-pressed', b.getAttribute(attr) === val ? 'true' : 'false'); });
  }
  function setView(v) {
    state.view = v;
    var stage = document.getElementById('stage');
    stage.setAttribute('data-view', v);
    stage.querySelector('[data-pane="a"]').hidden = !(v === 'ab' || v === 'a');
    stage.querySelector('[data-pane="b"]').hidden = !(v === 'ab' || v === 'b');
    stage.querySelector('[data-pane="cur"]').hidden = v !== 'cur';
    pressed('#viewSeg [data-view]', 'data-view', v);
    if (state.ov) renderOverview();
  }
  function setTheme(th) {
    state.theme = th;
    var root = document.documentElement;
    root.classList.add('no-tr');
    root.setAttribute('data-theme', th);
    requestAnimationFrame(function () { requestAnimationFrame(function () { root.classList.remove('no-tr'); }); });
    pressed('#themeSeg [data-theme-set]', 'data-theme-set', th);
  }
  function setOverview(on) {
    state.ov = on;
    document.getElementById('ovStrip').hidden = !on;
    document.getElementById('ovToggle').setAttribute('aria-pressed', on ? 'true' : 'false');
    if (on) renderOverview();
  }

  function bindStuck(sc) {
    var head = sc.querySelector('.tophead');
    if (!head) return;
    sc.addEventListener('scroll', function () { head.classList.toggle('stuck', sc.scrollTop > 2); }, { passive: true });
  }

  function init() {
    document.querySelector('.topic.v-a').innerHTML = renderProposal('a');
    document.querySelector('.topic.v-b').innerHTML = renderProposal('b');
    document.querySelector('.topic.v-cur').innerHTML = renderCurrent();
    document.getElementById('curLegend').textContent = '64px 시간 열 · 42px 폴드 바 · 스파인 · 헤어라인 · 4줄 recap · 10em 잘림';
    document.querySelectorAll('[data-scroller]').forEach(bindStuck);
    document.addEventListener('click', onClick);
    var q = /[?&]view=(ab|a|b|cur)/.exec(location.search || '');
    setView(q ? q[1] : (window.innerWidth < 900 ? 'a' : 'ab'));
    var tq = /[?&]theme=(dark|light)/.exec(location.search || '');
    if (tq) setTheme(tq[1]);
    if (/[?&]ov=1/.test(location.search || '')) setOverview(true);
  }

  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', init);
  else init();
})();
