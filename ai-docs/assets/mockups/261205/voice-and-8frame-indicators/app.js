(function () {
  'use strict';
  var root = document.documentElement;
  var $ = function (s, r) { return (r || document).querySelector(s); };

  /* ---------- global controls ---------- */
  $('#theme').addEventListener('click', function (e) {
    var b = e.target.closest('button'); if (!b) return;
    root.setAttribute('data-theme', b.dataset.v);
    this.querySelectorAll('button').forEach(function (x) { x.setAttribute('aria-checked', x === b); });
  });
  $('#before').addEventListener('click', function () {
    var on = this.getAttribute('aria-pressed') !== 'true';
    this.setAttribute('aria-pressed', on);
    this.textContent = 'Before (현재 2비트 깜빡임) · ' + (on ? '표시 중' : '숨김');
    document.body.classList.toggle('show-before', on);
  });
  $('#play').addEventListener('click', function () {
    var paused = this.getAttribute('aria-pressed') !== 'true';
    this.setAttribute('aria-pressed', paused);
    this.textContent = paused ? '▶ 재생' : '⏸ 일시정지';
    if (paused) root.setAttribute('data-animation-paused', ''); else root.removeAttribute('data-animation-paused');
  });

  /* ---------- Section 1: voice ---------- */
  var MIC = '<svg class="ico" viewBox="0 0 24 24" aria-hidden="true"><path d="M12 14a3 3 0 0 0 3-3V6a3 3 0 0 0-6 0v5a3 3 0 0 0 3 3zm5-3a5 5 0 0 1-10 0H5a7 7 0 0 0 6 6.92V21h2v-3.08A7 7 0 0 0 19 11z"/></svg>';
  var VOPTS = [
    { id: '0', badge: 'Before', before: 1, title: '현재 — 마이크 링 · 점 · 라벨 전체 2비트 깜빡임', desc: '비교용. 라벨 텍스트까지 깜빡여서 눈이 피로합니다.' },
    { id: '1a', badge: '1A', title: '8프레임 SVG 둘레 체이스 링 + 마이크로 스피너', desc: '마이크 둘레를 1s steps(8) 체이스, 라벨 옆에는 8프레임 마이크로 스피너. 녹음=빨강, 전사=파랑.' },
    { id: '1b', badge: '1B', title: '8프레임 스텝 이퀄라이저 → 전사 스피너', desc: '녹음 중에는 차분한 3/4바 레벨 표시, 놓으면 파란 8프레임 스피너로 전환.' },
    { id: '1c', badge: '1C', title: '차분한 8프레임 얇은 아크 헤일로 + 단색 빨강 마이크', desc: '마이크는 단색 빨강으로 고정, 얇은 아크 하나만 8프레임 회전. 전사 시 파랑 아크.' }
  ];
  var vstate = 'idle', timers = [];
  var LABEL = { rec: 'Listening…', trans: 'Transcribing…', refine: 'Refining…' };

  function pind(o, s) {
    if (o === '0') return '<i class="d b-blink"></i>';
    if (o === '1a') return '<i class="sp8" style="--s:12px"></i>';
    if (o === '1b') return s === 'rec' ? '<span class="eq sm"><b></b><b></b><b></b></span>' : '<i class="sp8" style="--s:12px"></i>';
    return '<i class="arc sm"></i>';
  }
  function micx(o, s, small) {
    if (s === 'idle') return MIC;
    if (o === '0') return MIC + '<svg class="rg ring blink-rg" viewBox="0 0 42 42"><circle class="trk" cx="21" cy="21" r="19" pathLength="80"/><circle class="ac" cx="21" cy="21" r="19" pathLength="80"/></svg>';
    if (o === '1a') return MIC + '<svg class="rg ring" viewBox="0 0 42 42"><circle class="trk" cx="21" cy="21" r="19" pathLength="80"/><circle class="ac" cx="21" cy="21" r="19" pathLength="80"/></svg>';
    if (o === '1b') return s === 'rec' ? '<span class="eq"><b></b><b></b><b></b><b></b></span>' : '<i class="sp8" style="--s:14px"></i>';
    return MIC + '<i class="arc halo"></i>';
  }
  function vspec(o, s) {
    var lab = s === 'idle' ? '' : LABEL[s];
    var lcls = o === '0' ? ' b-blink' : '';
    var pill = function (cls) {
      return s === 'idle' ? '' : '<span class="' + cls + '" data-voice-span>' + pind(o, s) + '<span class="vlbl' + lcls + '">' + lab + '</span></span>';
    };
    var solid = o === '1c' ? ' data-solid' : '';
    var mic = '<button class="mic" aria-label="음성 입력" id="cvox">' + micx(o, s) + '</button>';
    var micb = '<button class="mic bpc-mic" aria-label="음성 입력">' + micx(o, s) + '</button>';
    return '<div class="vspec" data-s="' + s + '"' + solid + '>' +
      '<div><p class="lbl">메인 컴포저 · 인라인 span</p><div class="cmp"><div class="cfield">' +
      (s === 'idle' ? '<span class="ph">메시지를 입력하세요…</span>' : '<span>배포 전에 롤백 절차를</span>' + pill('vs')) +
      '</div>' + mic + '<button class="send">전송</button></div></div>' +
      '<div><p class="lbl">플로팅 .cvox-cap</p><div class="cvox-wrap">' + (s === 'idle' ? '<span>(숨김)</span>' : pill('cvox-cap')) + '</div></div>' +
      '<div><p class="lbl">보드 노트 팝업</p><div class="bpc"><div class="bpc-ta">노트를 입력하거나 음성으로 추가…</div>' +
      '<div class="bpc-ft">' + micb + pill('bpc-voice-pill') + '<span class="sp"></span><button class="send">추가</button></div></div></div></div>';
  }
  function renderVoice() {
    var host = $('#voice-opts');
    host.innerHTML = VOPTS.map(function (v) {
      return '<div class="opt' + (v.before ? ' before' : '') + '"><div class="opt-hd"><span class="badge">' + v.badge + '</span><h3>' + v.title + '</h3></div><p class="opt-desc">' + v.desc + '</p>' + vspec(v.id, vstate) + '</div>';
    }).join('');
    document.querySelectorAll('#vstate button').forEach(function (b) {
      var on = b.dataset.v === vstate || (b.dataset.v === 'trans' && vstate === 'refine');
      b.setAttribute('aria-checked', on);
    });
    $('#hold').classList.toggle('on', vstate === 'rec');
  }
  function clearT() { timers.forEach(clearTimeout); timers = []; }
  function setV(s) { clearT(); vstate = s; renderVoice(); }
  function startHold() { if (vstate === 'rec') return; setV('rec'); }
  function release() {
    if (vstate !== 'rec') return;
    setV('trans');
    timers.push(setTimeout(function () { vstate = 'refine'; renderVoice(); }, 1300));
    timers.push(setTimeout(function () { setV('idle'); }, 2600));
  }
  $('#vstate').addEventListener('click', function (e) { var b = e.target.closest('button'); if (b) setV(b.dataset.v); });
  var holding = false;
  function down(e) {
    if (!e.target.closest('#hold, .mic')) return;
    holding = true; e.preventDefault(); startHold();
  }
  function up() { if (holding) { holding = false; release(); } }
  document.addEventListener('pointerdown', down);
  document.addEventListener('pointerup', up);
  document.addEventListener('pointercancel', up);
  window.addEventListener('blur', up);
  $('#hold').addEventListener('keydown', function (e) { if ((e.key === ' ' || e.key === 'Enter') && !e.repeat) { e.preventDefault(); holding = true; startHold(); } });
  $('#hold').addEventListener('keyup', function (e) { if (e.key === ' ' || e.key === 'Enter') up(); });

  /* ---------- Section 2: dots / rings ---------- */
  var BOPTS = [
    { badge: 'Before', before: 1, t: '현재 — 2비트 깜빡임', d: '점 ws-led-blink 1↔0.3, 링 전체 깜빡임.', work: 'blink', tiny: 'blink', ring: 'blink' },
    { badge: '2A', t: '8프레임 마이크로 스피너 + 둘레 체이스 링', d: '모든 점 → 8세그먼트 스피너, 링 → ws-ring-chase.', work: 'spin', tiny: 'spin', ring: 'chase' },
    { badge: '2B', t: '8스텝 밝기 웨이브(점) + 체이스 링(링)', d: '점은 솔리드 실루엣 유지, 불투명도 .38→1.0 8스텝. 링은 체이스.', work: 'wave', tiny: 'wave', ring: 'chase' },
    { badge: '2C', t: '하이브리드 — 작업은 스피너, 작은 점은 웨이브', d: '.pulse·.xp-dot·.gp-mode-dot·.rs-save-pulse = 스피너, 나머지 작은 점 = 웨이브, 링 = 체이스.', work: 'spin', tiny: 'wave', ring: 'chase' }
  ];
  function rg(c) {
    return '<svg class="rg" viewBox="0 0 24 24" style="--c:' + c + '"><circle class="trk" cx="12" cy="12" r="11" pathLength="80"/><circle class="ac" cx="12" cy="12" r="11" pathLength="80"/></svg>';
  }
  function dot(k, c) { return '<i class="d ' + k + '" style="--c:' + c + '"></i>'; }
  function row(slot, text, site) { return '<div class="brow"><span class="slot">' + slot + '</span><span>' + text + '</span><span class="site">' + site + '</span></div>'; }
  function bspec(o) {
    var r = function (c) { return '<span class="ringwrap">' + rg(c) + '</span>'; };
    return '<div class="bspec" data-work="' + o.work + '" data-tiny="' + o.tiny + '" data-ring="' + o.ring + '">' +
      row('<span class="hbp">!' + rg('var(--ring-perm)').replace('class="rg"', 'class="rg ' + (o.ring === 'blink' ? 'blink-rg' : '') + '"') + '</span>', '권한 요청 대기', '.rail .hb.perm · r') +
      row('<span class="hudn">⌘' + rg('var(--ring-perm)').replace('class="rg"', 'class="rg ' + (o.ring === 'blink' ? 'blink-rg' : '') + '"') + '</span>', '컴포저 HUD 권한 링', 'composer HUD · r') +
      row(dot('w', 'var(--wb-ok)'), '실행 중 · build.sh', '.xp-dot · w') +
      row('<span class="hudn"><i class="xsq"></i>' + rg('var(--ring-fail)').replace('class="rg"', 'class="rg ' + (o.ring === 'blink' ? 'blink-rg' : '') + '"') + '</span>', '정지 중…', '.xring · r') +
      row('<span class="chipx" style="--c:var(--wb-fail)">' + dot('t', 'var(--wb-fail)') + 'LIVE 출력</span>', '라이브 출력 배지', '.xlive · t') +
      row(dot('t', 'var(--wb-ok)'), 'claude · 응답 중', '.rhc-dot · t') +
      row(dot('t', 'var(--wb-warn)'), '메신저 · 승인 요청', '.ws-cm-status-dot · t') +
      row('<span class="chipx" style="--c:var(--wb-primary)">' + dot('w', 'var(--wb-primary)') + '저장 중…</span>', 'Rig Studio 저장', '.rs-save-pulse · w') +
      row(dot('w', 'var(--wb-hot)'), '저장소 스캔 중', '.gp-mode-dot · w') +
      row(dot('w', 'var(--wb-primary)'), '생성 중', '.pulse · w') +
      row('<span class="now">' + dot('t', 'var(--wb-primary)') + '지금</span>', '현재 항목 · 헤더 점', '.d-now / .hd-tdot · t') +
      '</div>';
  }
  $('#b-opts').innerHTML = BOPTS.map(function (o) {
    return '<div class="opt' + (o.before ? ' before' : '') + '"><div class="opt-hd"><span class="badge">' + o.badge + '</span><h3>' + o.t + '</h3></div><p class="opt-desc">' + o.d + '</p>' + bspec(o) + '</div>';
  }).join('');

  /* ---------- Section 3: skeletons ---------- */
  var COPTS = [
    { badge: 'Before', before: 1, t: '현재 — 전체 바 2비트 깜빡임', d: 'ws-led-dim 1↔0.58.', sk: 'blink' },
    { badge: '3A', t: '8프레임 스텝 쉬머 스윕', d: '저대비 하이라이트 밴드가 1s steps(8)로 이동. 바 전체 깜빡임 없음.', sk: 'shimmer' },
    { badge: '3B', t: '8스텝 초저진폭 브리드', d: '1.5s steps(8), 불투명도 .72↔1.0. 시선을 끌지 않음.', sk: 'breath' }
  ];
  function bar(w) { return '<i style="width:' + w + '%"></i>'; }
  function cspec(o) {
    var diff = '<div class="sk-card"><span class="sk-title">Git diff · .dskel</span>' +
      [70, 92, 55, 84, 40].map(function (w) { return '<div class="sk-row"><i></i>' + bar(w) + '</div>'; }).join('') + '</div>';
    var tier = '<div class="sk-card"><span class="sk-title">Tier 카드 · .tr-card .skel</span><i class="hd" style="width:50%"></i><i style="width:90%"></i><i style="width:72%"></i><i class="tall"></i></div>';
    var lazy = '<div class="sk-card"><span class="sk-title">Lazy 화이트보드 엔트리</span><i class="hd" style="width:38%"></i><div class="sk-drop"><i style="width:70%"></i><i style="width:46%"></i><span>불러오는 중…</span></div></div>';
    return '<div class="sk-wrap" data-sk="' + o.sk + '">' + diff + tier + lazy + '</div>';
  }
  $('#c-opts').innerHTML = COPTS.map(function (o) {
    return '<div class="opt' + (o.before ? ' before' : '') + '"><div class="opt-hd"><span class="badge">' + o.badge + '</span><h3>' + o.t + '</h3></div><p class="opt-desc">' + o.d + '</p>' + cspec(o) + '</div>';
  }).join('');

  renderVoice();
})();
