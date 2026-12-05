(function () {
  'use strict';
  var root = document.documentElement;
  var TONES = ['accent', 'muted', 'amber', 'green'];
  var SIZES = [[12, '레일/배지'], [14, '인라인 버튼/칩'], [16, '컴포저/헤더'], [24, '로딩 카드']];

  /* ---------- generated frame-table keyframes (C braille, D blocks) ---------- */
  function kf(name, n, on) {
    var out = '@keyframes ' + name + '{';
    for (var f = 0; f < n; f++) out += (f * 100 / n) + '%{opacity:' + (on.indexOf(f) >= 0 ? 1 : 0.12) + '}';
    return out + '100%{opacity:' + (on.indexOf(n - 1) >= 0 ? 1 : 0.12) + '}}';
  }
  // ⠋⠙⠹⠸⠼⠴⠦⠧ -> lit dots (1..6) per frame; frames listed per dot
  var BRAILLE_FRAMES = [[1, 2, 4], [1, 4, 5], [1, 4, 5, 6], [4, 5, 6], [3, 4, 5, 6], [3, 5, 6], [2, 3, 6], [1, 2, 3, 6]];
  var css = '';
  for (var d = 1; d <= 6; d++) {
    var on = [];
    BRAILLE_FRAMES.forEach(function (fr, i) { if (fr.indexOf(d) >= 0) on.push(i); });
    css += kf('spC' + d, 8, on);
  }
  var BLOCK_ON = [[0], [1, 3], [2]];
  BLOCK_ON.forEach(function (on, j) { css += kf('spDb' + j, 4, on); });
  var st = document.createElement('style');
  st.textContent = css;
  document.head.appendChild(st);

  /* ---------- spinner builders ---------- */
  function svg(cls, size, vb, n, inner, wh) {
    var w = size, h = wh ? size * wh : size;
    return '<svg class="sp ' + cls + '" width="' + w + '" height="' + h + '" viewBox="' + vb + '" style="--n:' + n + '" aria-hidden="true">' + inner + '</svg>';
  }
  function A(size) {
    var op = [1, .2, .2, .2, .2, .3, .5, .75], g = '';
    for (var i = 0; i < 8; i++) g += '<rect x="10.5" y="1" width="3" height="8" rx="1.2" opacity="' + op[i] + '" transform="rotate(' + i * 45 + ' 12 12)"/>';
    return svg('spA', size, '0 0 24 24', 8, '<g class="rot">' + g + '</g>');
  }
  function B3(size) {
    var order = [[0, 0], [1, 0], [2, 0], [2, 1], [2, 2], [1, 2], [0, 2], [0, 1]], g = '';
    order.forEach(function (p, i) { g += '<rect class="d" style="--i:' + i + '" x="' + p[0] * 4 + '" y="' + p[1] * 4 + '" width="3" height="3" rx=".4"/>'; });
    g += '<rect class="core" x="4" y="4" width="3" height="3" rx=".4"/>';
    return svg('spB crisp', size, '0 0 11 11', 8, g);
  }
  function B2(size) {
    var order = [[0, 0], [1, 0], [1, 1], [0, 1]], g = '';
    order.forEach(function (p, i) { g += '<rect class="d d4" style="--i:' + i + '" x="' + p[0] * 6 + '" y="' + p[1] * 6 + '" width="4" height="4" rx=".5"/>'; });
    return svg('spB crisp', size, '0 0 10 10', 4, g);
  }
  function C(size) {
    var pos = { 1: [2, .5], 2: [2, 4.5], 3: [2, 8.5], 4: [7, .5], 5: [7, 4.5], 6: [7, 8.5] }, g = '';
    for (var d = 1; d <= 6; d++) g += '<rect class="c" style="animation-name:spC' + d + '" x="' + pos[d][0] + '" y="' + pos[d][1] + '" width="3" height="3" rx=".5"/>';
    return svg('spC crisp', size, '0 0 12 12', 8, g);
  }
  function Dring(size) {
    var g = '', op = [1, .2, .2, .3, .5, .75], R = 9;
    for (var i = 0; i < 6; i++) {
      var a0 = (i * 60 - 90 + 8) * Math.PI / 180, a1 = (i * 60 - 90 + 52) * Math.PI / 180;
      g += '<path opacity="' + op[i] + '" d="M' + (12 + R * Math.cos(a0)).toFixed(2) + ' ' + (12 + R * Math.sin(a0)).toFixed(2) +
        ' A' + R + ' ' + R + ' 0 0 1 ' + (12 + R * Math.cos(a1)).toFixed(2) + ' ' + (12 + R * Math.sin(a1)).toFixed(2) + '"/>';
    }
    return svg('spD', size, '0 0 24 24', 6, '<g class="rot">' + g + '</g>');
  }
  function Dblock(size) {
    var g = '';
    for (var j = 0; j < 3; j++) g += '<rect class="b" style="animation-name:spDb' + j + '" x="' + j * 4 + '" y="0" width="3" height="3" rx=".4"/>';
    return svg('spD crisp', size, '0 0 11 3', 4, g, 3 / 11);
  }
  var BUILD = { A: { _: A }, B: { 3: B3, 2: B2 }, C: { _: C }, D: { ring: Dring, block: Dblock } };
  function S(opt, size, tone, v) {
    var f = BUILD[opt][v || '_'];
    var h = f(size);
    return tone ? '<span class="t-' + tone + '" style="display:inline-flex">' + h + '</span>' : h;
  }
  function legacy(size, tone, smooth) {
    return '<span class="lgring' + (smooth ? ' smooth' : '') + (tone ? ' t-' + tone : '') + '" style="width:' + size + 'px;height:' + size + 'px"></span>';
  }

  /* ---------- option definitions ---------- */
  var OPTS = [
    { k: 'A', name: '8-세그먼트 정밀 다이얼', sub: '세그먼트 틱 링 · steps(8)', frames: '8프레임',
      desc: '원형 틱 8개, 3단계 꼬리. 그룹 하나만 45° 씩 스텝 회전.',
      pro: '계기판 같은 정밀감, 애니메이션 노드 1개', con: '12px 에서 꼬리 3단계 구분이 약함', fit: '헤더·컴포저·로딩 카드 (14px+)',
      variants: [null], rail: null, chip: null, pill: null, hud: null, btn: null, card: null },
    { k: 'B', name: '3×3 도트 매트릭스 체이스', sub: '도트 매트릭스 · 8-dot / 2×2', frames: '8프레임 (2×2 는 4)',
      desc: '둘레 8도트 체이스 + 중앙 코어. 10–12px 슬롯은 2×2 마이크로.',
      pro: '격자 정렬로 12px 에서도 또렷함', con: '도트별 애니메이션 8개, 둥근 느낌 약함', fit: '레일 배지·에이전트 칩 (10–12px)',
      variants: ['3', '2'], rail: '2', chip: '2', pill: '3', hud: '3', btn: '3', card: '3' },
    { k: 'C', name: '벡터 브라유-8 스테퍼', sub: '⠋⠙⠹⠸⠼⠴⠦⠧ · inline SVG', frames: '8프레임',
      desc: '터미널 브라유 스피너를 SVG 사각 도트로 재현 — 폰트 비의존, 픽셀 정렬.',
      pro: '개발자 도구 정체성, 12px 인라인 가독성', con: '방향성 약함, 24px 에서 성김', fit: '모노 라벨 옆 인라인 (12–14px)',
      variants: [null], rail: null, chip: null, pill: null, hud: null, btn: null, card: null },
    { k: 'D', name: '마이크로 블록 + 6-세그먼트', sub: '블록 pulse · 6-segment ring', frames: '블록 4 / 링 6프레임',
      desc: '텍스트 pill·배너엔 3-블록 펄스, 정사각 배지·버튼엔 6-세그먼트 링.',
      pro: '슬롯 형태별 최적화, 링은 6스텝으로 가장 가벼움', con: '두 형태 유지 비용', fit: '배너·pill(블록) + 아이콘 버튼(링)',
      variants: ['ring', 'block'], rail: 'ring', chip: 'ring', pill: 'block', hud: 'ring', btn: 'ring', card: 'ring' }
  ];

  function cellHtml(o, size, tone) {
    return '<span class="cell">' + o.variants.map(function (v) { return S(o.k, size, tone, v); }).join('') + '</span>';
  }
  function matrix(o) {
    var h = '<table class="mx"><thead><tr><th></th>' + TONES.map(function (t) { return '<th>' + t + '</th>'; }).join('') + '</tr></thead><tbody>';
    SIZES.forEach(function (s) {
      h += '<tr><th class="rl">' + s[0] + 'px <span style="font-weight:500">' + s[1] + '</span></th>' +
        TONES.map(function (t) { return '<td>' + cellHtml(o, s[0], t) + '</td>'; }).join('') + '</tr>';
    });
    return h + '</tbody></table>';
  }
  function context(o) {
    var k = o.k;
    return '<div class="ctx">' +
      '<div class="m-rail"><div class="lblr">세션</div>' +
        '<div class="m-rs cur"><span class="sl t-accent">' + S(k, 12, null, o.rail) + '</span>lead · 0307<span class="meta">12px</span></div>' +
        '<div class="m-rs"><span class="sl t-amber">' + S(k, 12, null, o.rail) + '</span>mockup-writer</div>' +
        '<div class="m-rs"><span class="sl"><i class="dot"></i></span>docs-review</div>' +
        '<div class="m-rs"><span class="sl t-green">' + S(k, 12, null, o.rail) + '</span>explore:small</div>' +
      '</div>' +
      '<div class="ctx-col">' +
        '<div class="m-bar"><span class="ttl">Werkschaft</span><span class="sp-fill"></span>' +
          '<span class="pill t-accent"><span>' + S(k, 12, null, o.chip) + '</span><span style="color:var(--wb-fg)">#agisland · 탐색 중 · 2</span></span></div>' +
        '<div class="m-comp"><div class="m-field">메시지를 입력하세요…</div>' +
          '<div class="m-crow"><span class="m-work">' + S(k, 14, null, o.pill) + '작업 중 · 12초</span>' +
          '<span class="m-stop">' + S(k, 12, null, o.chip) + '중단 중…</span>' +
          '<span class="m-xhud">' + S(k, 12, null, o.hud) + 'exec <span>go test · 00:42</span></span></div></div>' +
        '<div class="m-wb"><div class="m-wbh">기록<span class="inl">' + S(k, 14, 'muted', o.pill) + '기록 갱신 중…</span>' +
          '<span class="ibtn" title="새로고침">' + S(k, 16, null, o.btn) + '</span></div>' +
          '<div class="m-wbb"><div class="m-ldc">' + S(k, 24, 'accent', o.card) + '패널 불러오는 중</div>' +
          '<div class="m-sk"><i></i><i></i><i></i></div></div></div>' +
      '</div></div>';
  }
  function optionCard(o) {
    return '<section class="card opt" aria-labelledby="o-' + o.k + '">' +
      '<div class="opt-hd"><div class="opt-key">' + o.k + '</div>' +
      '<h3 id="o-' + o.k + '">Option ' + o.k + ' — ' + o.name + '<small>' + o.sub + ' · ' + o.frames + '</small></h3>' +
      '<div class="opt-desc">' + o.desc + '</div></div>' +
      '<div class="pc"><div class="pro"><b>장점</b>' + o.pro + '</div><div class="con"><b>단점</b>' + o.con + '</div><div class="fit"><b>적합</b>' + o.fit + '</div></div>' +
      '<div class="opt-body"><div><p class="lbl">스케일 매트릭스 · 톤</p>' + matrix(o) + '</div>' +
      '<div><p class="lbl">Werkschaft 컨텍스트 (실제 지오메트리 축소판)</p>' + context(o) + '</div></div></section>';
  }

  /* ---------- compare strip ---------- */
  function compare() {
    var old = '', neu = '';
    [12, 16, 24].forEach(function (s) {
      old += '<div class="cmp-row"><span class="nm">' + s + 'px</span><span class="cell">' + legacy(s, 'accent') + legacy(s, 'amber') +
        '</span><span class="nm" style="width:auto">연속(참고)</span>' + legacy(s, 'muted', true) + '</div>';
      neu += '<div class="cmp-row"><span class="nm">' + s + 'px</span><span class="cell">' +
        ['A', 'B', 'C', 'D'].map(function (k) {
          var o = OPTS.filter(function (x) { return x.k === k; })[0];
          return S(k, s, 'accent', s <= 12 && o.rail ? o.rail : (o.card || undefined));
        }).join('') + '</span></div>';
    });
    document.getElementById('cmp-old').innerHTML = old;
    document.getElementById('cmp-new').innerHTML = neu;
  }

  document.getElementById('options').innerHTML = OPTS.map(optionCard).join('');
  compare();

  /* ---------- controls ---------- */
  function pick(seg, attr, val) {
    Array.prototype.forEach.call(seg.children, function (b) { b.setAttribute('aria-checked', String(b.getAttribute(attr) === val)); });
  }
  var fps = 8;
  function readout() {
    var f = fps || 8;
    document.querySelectorAll('.fpsv').forEach(function (e) { e.textContent = fps || '정지'; });
    document.getElementById('readout').textContent = fps
      ? 'A ' + Math.round(8000 / f) + 'ms · B ' + Math.round(8000 / f) + 'ms (2×2 ' + Math.round(4000 / f) + 'ms) · C ' + Math.round(8000 / f) + 'ms · D ' + Math.round(6000 / f) + 'ms (블록 ' + Math.round(4000 / f) + 'ms)'
      : '정지 — 대표 프레임 고정 (animation-play-state: paused)';
  }
  document.getElementById('seg-theme').addEventListener('click', function (e) {
    var t = e.target.closest('button'); if (!t) return;
    root.setAttribute('data-theme', t.getAttribute('data-theme'));
    pick(this, 'data-theme', t.getAttribute('data-theme'));
  });
  document.getElementById('seg-fps').addEventListener('click', function (e) {
    var t = e.target.closest('button'); if (!t) return;
    fps = +t.getAttribute('data-fps');
    root.classList.toggle('still', fps === 0);
    if (fps) root.style.setProperty('--fps', fps);
    pick(this, 'data-fps', String(fps));
    readout();
  });
  if (window.matchMedia && matchMedia('(prefers-reduced-motion: reduce)').matches) {
    document.querySelector('#seg-fps [data-fps="0"]').click();
  }
  readout();
})();
