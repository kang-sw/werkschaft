(function () {
  'use strict';
  var root = document.documentElement;
  var $ = function (id) { return document.getElementById(id); };
  var sel = { ring: 'A', rail: 'A', spin: 'A' };
  var fps = 8;

  /* ---------- generated frame-table keyframes (braille / blocks), dim floor .24 ---------- */
  function kf(name, n, on) {
    var out = '@keyframes ' + name + '{';
    for (var f = 0; f < n; f++) out += (f * 100 / n) + '%{opacity:' + (on.indexOf(f) >= 0 ? 1 : 0.24) + '}';
    return out + '100%{opacity:' + (on.indexOf(n - 1) >= 0 ? 1 : 0.24) + '}}';
  }
  var BRAILLE_FRAMES = [[1, 2, 4], [1, 4, 5], [1, 4, 5, 6], [4, 5, 6], [3, 4, 5, 6], [3, 5, 6], [2, 3, 6], [1, 2, 3, 6]];
  var css = '';
  for (var d = 1; d <= 6; d++) {
    var on = [];
    BRAILLE_FRAMES.forEach(function (fr, i) { if (fr.indexOf(d) >= 0) on.push(i); });
    css += kf('spC' + d, 8, on);
  }
  [[0], [1, 3], [2]].forEach(function (o, j) { css += kf('spDb' + j, 4, o); });
  var st = document.createElement('style');
  st.textContent = css;
  document.head.appendChild(st);

  /* ================= Section 3 spinner builders (v1 refined) ================= */
  function svg(cls, size, vb, n, inner, wh) {
    var h = wh ? size * wh : size;
    return '<svg class="sp ' + cls + '" width="' + size + '" height="' + h + '" viewBox="' + vb + '" style="--n:' + n + '" aria-hidden="true">' + inner + '</svg>';
  }
  function A(size) {
    var op = [1, .24, .24, .24, .24, .32, .5, .75], g = '';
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
    var g = '', op = [1, .24, .24, .32, .5, .75], R = 9;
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
    var h = BUILD[opt][v || '_'](size);
    return tone ? '<span class="t-' + tone + '" style="display:inline-flex">' + h + '</span>' : h;
  }
  /* slot-aware pick used by the live preview: pill = text pill, icon = square slot */
  function spin(size, tone, slot) {
    var k = sel.spin, v;
    if (k === 'B') v = size <= 11 ? '2' : '3';
    else if (k === 'D') v = slot === 'pill' ? 'block' : 'ring';
    return S(k, size, tone, v);
  }
  function legacy(size, tone) {
    return '<span class="lgring t-' + tone + '" style="width:' + size + 'px;height:' + size + 'px"></span>';
  }

  /* ================= Section 1: rounded-square rings ================= */
  var STATES = {
    thinking: { act: 1, l: 'thinking', t: '생각 중' }, tool: { act: 1, l: 'tool', t: '도구 실행' }, holding: { l: 'holding', t: '보류(holding)' },
    permission: { l: 'permission', t: '권한 대기' }, idle: { l: 'idle', t: '대기' }, failed: { l: 'failed', t: '실패' }
  };
  function corners(w, h, rr, L) {
    var o = .75, x1 = o, y1 = o, x2 = w - o, y2 = h - o, f = function (a) { return a.join(' '); };
    var tl = 'M' + f([x1, y1 + L]) + ' V' + (y1 + rr) + ' A' + f([rr, rr, 0, 0, 1, x1 + rr, y1]) + ' H' + (x1 + L);
    var tr = 'M' + f([x2 - L, y1]) + ' H' + (x2 - rr) + ' A' + f([rr, rr, 0, 0, 1, x2, y1 + rr]) + ' V' + (y1 + L);
    var br = 'M' + f([x2, y2 - L]) + ' V' + (y2 - rr) + ' A' + f([rr, rr, 0, 0, 1, x2 - rr, y2]) + ' H' + (x2 - L);
    var bl = 'M' + f([x1 + L, y2]) + ' H' + (x1 + rr) + ' A' + f([rr, rr, 0, 0, 1, x1, y2 - rr]) + ' V' + (y2 - L);
    return '<g class="mv ga"><path d="' + tl + '"/><path d="' + br + '"/></g><g class="mv gb"><path d="' + tr + '"/><path d="' + bl + '"/></g>';
  }
  function ringMarkup(v, w, h, r, act, L) {
    if (v === 'ref') return '<span class="lgr' + (act ? '' : ' off') + '"></span>';
    var o = .75, rr = r - o;
    var R = function (c) { return '<rect class="' + c + '" x="' + o + '" y="' + o + '" width="' + (w - 1.5) + '" height="' + (h - 1.5) + '" rx="' + rr + '" pathLength="80"/>'; };
    var s = '<svg class="rg" viewBox="0 0 ' + w + ' ' + h + '" aria-hidden="true">' + R('trk');
    if (v === 'A') s += R('mv tail') + R('mv head');
    else if (v === 'B') s += R('mv led');
    else if (v === 'C') s += corners(w, h, rr, L);
    s += '</svg>';
    if (v === 'D') s += '<span class="pip" aria-hidden="true"><i style="--i:0"></i><i style="--i:1"></i><i style="--i:3"></i><i style="--i:2"></i></span>';
    return s;
  }
  function node(v, label, state, pos) {
    var s = STATES[state];
    var badge = state === 'permission' ? '<span class="nb perm">!</span>' : state === 'failed' ? '<span class="nb fail">×</span>' : '';
    return '<span class="nd s-' + state + (s.act ? ' act' : '') + '"' + (pos ? ' style="left:' + pos[0] + 'px;top:' + pos[1] + 'px"' : '') + ' title="' + s.t + '">' +
      '<span class="emb">' + label + '</span>' + ringMarkup(v, 24, 24, 7, s.act, 9) + badge + '</span>';
  }
  function hbw(v, state) {
    var act = state === 'lead';
    var cls = state === 'lead' ? 's-lead act' : state === 'permission' ? 's-permission' : state === 'failed' ? 's-failed' : 's-idle none';
    var ring = state === 'idle' ? '' : ringMarkup(v, 28, 19, 6.5, act, 8);
    return '<span class="hbw ' + cls + '"><span class="hb">Ag</span>' + ring + '</span>';
  }
  var TREE = [
    { l: 'Ag', s: 'thinking', k: [1, 4, 6] }, { l: 'Co', s: 'tool', k: [2, 3] }, { l: 'Cl', s: 'holding', k: [] }, { l: 'Wk', s: 'permission', k: [] },
    { l: 'Co', s: 'idle', k: [5] }, { l: 'Wk', s: 'tool', k: [] }, { l: 'Cl', s: 'failed', k: [] }
  ];
  function tree(v, nodes) {
    var row = 0, GX = 52, GY = 32, pos = {};
    (function walk(i, d) {
      var n = nodes[i];
      if (!n.k.length) { pos[i] = [6 + d * GX, row * GY + 6]; row++; return; }
      n.k.forEach(function (c) { walk(c, d + 1); });
      var ys = n.k.map(function (c) { return pos[c][1]; });
      pos[i] = [6 + d * GX, (Math.min.apply(null, ys) + Math.max.apply(null, ys)) / 2];
    })(0, 0);
    var W = 6 + 2 * GX + 24 + 6, H = row * GY + 4, cn = '', html = '';
    nodes.forEach(function (n, i) {
      n.k.forEach(function (c) {
        var x1 = pos[i][0] + 24, y1 = pos[i][1] + 12, x2 = pos[c][0], y2 = pos[c][1] + 12, m = (x1 + x2) / 2;
        cn += '<path d="M' + x1 + ' ' + y1 + ' H' + m + ' V' + y2 + ' H' + x2 + '"/>';
      });
    });
    nodes.forEach(function (n, i) { html += node(v, n.l, n.s, pos[i]); });
    return '<div class="tree" style="width:' + W + 'px;height:' + H + 'px"><svg class="cn" viewBox="0 0 ' + W + ' ' + H + '" aria-hidden="true">' + cn + '</svg>' + html + '</div>';
  }
  function legend() {
    return '<div class="leg">' + ['thinking', 'tool', 'holding', 'permission', 'idle', 'failed'].map(function (k) {
      return '<span class="s-' + k + '"><b></b>' + STATES[k].l + '</span>';
    }).join('') + '</div>';
  }
  var RING_OPTS = [
    { k: 'ref', pk: '기존', n: '64×64 conic 링 @ 8fps (비교 기준)', m: 'xh-spin / hud-spin · mask xor', d: '현행 구조를 steps(8) 로만 낮춘 것. 노드마다 64×64 합성 레이어 + 마스크 — 프레임을 줄여도 레이어 비용은 그대로.' },
    { k: 'A', pk: '1A', n: '세그먼트 페리미터 체이스', m: 'dasharray · steps(8)', d: '24×24 라운드 스퀘어 둘레를 따라 30% 꼬리 + 밝은 헤드가 8칸씩 이동. 코너가 벡터라 또렷.' },
    { k: 'B', pk: '1B', n: '8-스테이션 LED 트랙', m: 'LED pip · steps(8)', d: '얇은 정적 테두리 위로 밝은 LED 한 점이 8개 스테이션을 이동. 하드웨어 상태등 느낌.' },
    { k: 'C', pk: '1C', n: '4-코너 브래킷 펄스', m: 'fps/2 = 4fps · steps(2)', d: '대각선 코너 쌍이 번갈아 점등 (TL+BR ↔ TR+BL). 4fps 라 12노드 트리에서도 한눈에.' },
    { k: 'D', pk: '1D', n: '정적 프레임 + 코너 2×2 핍', m: '테두리 0 애니 · pip', d: '테두리는 100% 정적. 활성 노드 우상단의 2×2 픽셀 핍만 스텝 이동 — 합성 비용 최소.' }
  ];
  function ringCard(o) {
    var v = o.k;
    var pv = '<div class="sv"><div class="pvrow">' + tree(v, TREE) + '</div>' +
      '<div class="pvrow"><span class="xhud">' + node(v, 'Cl', 'tool') + 'exec <span>go test · 00:42</span></span></div>' +
      '<div class="pvrow"><span class="cap">.hb 24×15</span>' + hbw(v, 'lead') + hbw(v, 'permission') + hbw(v, 'failed') + hbw(v, 'idle') + '</div>' + legend() + '</div>';
    return '<div class="pick rv-' + (v === 'ref' ? 'ref' : v) + (v === 'ref' ? ' ref' : '') + '" ' + (v === 'ref' ? '' : 'role="button" tabindex="0" data-grp="ring" data-k="' + v + '" aria-pressed="false"') + '>' +
      '<div class="ph"><span class="pk">' + o.pk + '</span><div><div class="pn">' + o.n + '</div><div class="pm">' + o.m + '</div></div></div><div class="pd">' + o.d + '</div>' + pv + '</div>';
  }

  /* ================= Section 2: session rail ================= */
  var ROBOT = '<svg class="i" viewBox="0 0 13 13" aria-hidden="true"><path d="M2.5 4.5h8a1 1 0 0 1 1 1v4a1 1 0 0 1-1 1h-8a1 1 0 0 1-1-1v-4a1 1 0 0 1 1-1z"/><path d="M6.5 4.5V3"/><rect class="px ant" x="5.5" y=".6" width="2" height="2"/><rect class="px" x="3.9" y="6.6" width="1.6" height="1.6"/><rect class="px" x="7.5" y="6.6" width="1.6" height="1.6"/></svg>';
  var TERM = '<svg class="i" viewBox="0 0 13 13" aria-hidden="true"><path d="M2 3.5l4 3-4 3"/><path class="cur" d="M7.5 10.5h4"/></svg>';
  function sbn(n) { return '<span class="sbn" title="서브에이전트 ' + n + '">' + ROBOT + '<span class="x">×' + n + '</span></span>'; }
  function ebn(n) { return '<span class="ebn" title="exec ' + n + '">' + TERM + '<span class="x">×' + n + '</span></span>'; }
  function railHtml(rr) {
    var v = sel.ring;
    return '<div class="rail rr-' + rr + ' rv-' + v + '">' +
      '<div class="wthd"><i>⎇</i><b>develop</b> · 루트</div>' +
      '<div class="rs cur">' + hbw(v, 'lead') + '<span class="nm">메인</span><span class="rt">' + sbn(10) + ebn(4) + '</span></div>' +
      '<div class="rs">' + hbw(v, 'idle') + '<span class="nm">서브</span></div>' +
      '<div class="rs">' + hbw(v, 'lead') + '<span class="nm">아트</span><span class="rt">' + sbn(1) + '</span></div>' +
      '<div class="rs attn">' + hbw(v, 'permission') + '<span class="nm">리뷰 · 권한 요청</span><span class="rt"><i class="qdot"></i></span></div>' +
      '</div>';
  }
  var RAIL_OPTS = [
    { k: 'ref', pk: '기존', n: '<code>sbn-breathe-soft</code> 연속 호흡 (비교 기준)', m: '2.8s ease-in-out · 120Hz 보간', d: '아이콘 불투명도 .72↔1 을 매 프레임 보간 + drop-shadow glow. 흐릿하게 페이드.' },
    { k: 'A', pk: '2A', n: '정적 아이콘 + 2Hz 디지털 도트/커서', m: 'steps(1) · 안테나 픽셀 / 커서', d: '🤖 와 >_ 는 항상 100% 선명. 🤖 안테나 2px 픽셀과 >_ 밑줄 커서만 2Hz 로 깜빡임. attn/qdot 은 2Hz 점멸.' },
    { k: 'B', pk: '2B', n: '2-스텝 LCD 펄스', m: '1.0 ↔ 0.58 · steps(2) @ 2Hz', d: '아이콘과 개수를 통째로 2단계 밝기 스텝. 연속 호흡 대비 프레임 60× 감소.' },
    { k: 'C', pk: '2C', n: '100% 정적 고대비', m: '애니메이션 0 · GPU 프레임 0', d: 'cyan/amber 색과 숫자 배지만으로 구분. 리드 링(① 선택안) 만 움직임.' }
  ];
  function railCard(o) {
    var rr = o.k;
    return '<div class="pick' + (rr === 'ref' ? ' ref' : '') + '" ' + (rr === 'ref' ? '' : 'role="button" tabindex="0" data-grp="rail" data-k="' + rr + '" aria-pressed="false"') + '>' +
      '<div class="ph"><span class="pk">' + o.pk + '</span><div><div class="pn">' + o.n + '</div><div class="pm">' + o.m + '</div></div></div><div class="pd">' + o.d + '</div>' + railHtml(rr) + '</div>';
  }

  /* ================= Section 3 cards ================= */
  var TONES = ['accent', 'muted', 'amber', 'green'];
  var SIZES = [[9, '.agp-act · .tk-qspin'], [11, '.spin 기본'], [14, '.wb-history-spin'], [18, '.lg-spin'], [24, '카드 로더']];
  var SPIN_OPTS = [
    { k: 'A', pk: '3A', n: '8-세그먼트 틱 링', m: 'steps(8) · 단일 회전 그룹', d: '틱 8개, 3단계 꼬리, 그룹 하나만 45° 스텝 회전.', variants: [null] },
    { k: 'B', pk: '3B', n: '3×3 / 2×2 도트 매트릭스 체이스', m: '도트 8 (3×3) / 4 (2×2 마이크로)', d: '둘레 8도트 체이스. 9–11px 은 2×2 마이크로로 대체.', variants: ['3', '2'] },
    { k: 'C', pk: '3C', n: '벡터 브라유 8스텝', m: '⠋⠙⠹⠸⠼⠴⠦⠧ · SVG', d: '터미널 브라유 스피너를 폰트 없이 픽셀 정렬 SVG 로.', variants: [null] },
    { k: 'D', pk: '3D', n: '3-블록 펄스 + 6-세그먼트 링', m: 'steps(4) 블록 · steps(6) 링', d: '텍스트 pill 엔 3-블록, 정사각 슬롯엔 6-세그먼트 링.', variants: ['ring', 'block'] }
  ];
  function matrix(o) {
    var h = '<table class="mx"><thead><tr><th></th>' + TONES.map(function (t) { return '<th>' + t + '</th>'; }).join('') + '</tr></thead><tbody>';
    SIZES.forEach(function (s) {
      h += '<tr><th class="rl">' + s[0] + 'px<br><span style="font-weight:500">' + s[1] + '</span></th>' + TONES.map(function (t) {
        return '<td><span class="cell">' + o.variants.map(function (v) { return S(o.k, s[0], t, v); }).join('') + '</span></td>';
      }).join('') + '</tr>';
    });
    return h + '</tbody></table>';
  }
  function spinCard(o) {
    return '<div class="pick" role="button" tabindex="0" data-grp="spin" data-k="' + o.k + '" aria-pressed="false">' +
      '<div class="ph"><span class="pk">' + o.pk + '</span><div><div class="pn">' + o.n + '</div><div class="pm">' + o.m + '</div></div></div><div class="pd">' + o.d + '</div>' + matrix(o) + '</div>';
  }
  function legacyRow() {
    var cells = SIZES.map(function (s) { return '<span class="cl" style="gap:6px">' + legacy(s[0], 'accent') + '<span class="pm">' + s[0] + '</span></span>'; }).join('');
    return '<div class="pick ref" style="grid-column:1/-1"><div class="ph"><span class="pk">기존</span><div class="pn">.spin 연속 링</div><div class="pvrow" style="margin-left:16px;gap:18px">' + cells + '</div></div></div>';
  }

  /* ================= Section 4 ================= */
  function dots(cls) {
    return '<span class="cl"><i class="dotx ' + cls + '" style="width:8px;height:8px"></i><i class="dotx ' + cls + '" style="width:7px;height:7px;background:var(--wb-ok)"></i><i class="dotx ' + cls + '" style="width:5.5px;height:5.5px;background:var(--wb-warn)"></i></span>';
  }
  function edge(cls, tone) {
    return '<svg class="edge ' + cls + '" viewBox="0 0 96 14" aria-hidden="true"><path style="stroke:' + tone + '" d="M2 11 C 32 11, 40 3, 94 3"/></svg>';
  }
  function section4() {
    var vo = '<span class="vring vo on"><span class="r"></span><span class="dot"></span></span>';
    var bars = function (on) { return '<span class="bars' + (on ? ' on' : '') + '">' + [0, 1, 2, 3, 4].map(function (i) { return '<i style="--i:' + i + '"></i>'; }).join('') + '</span>'; };
    var vn = '<span class="vring vn on"><span class="r r1"></span><span class="r r2"></span><span class="r r3"></span><span class="dot"></span></span>' + bars(true);
    var vs = '<span class="vring"><span class="dot"></span></span>' + bars(false);
    var blocks = function (on) { return '<span class="blocks' + (on ? ' on' : '') + '">' + [0, 1, 2, 3, 4, 5].map(function (i) { return '<i style="--i:' + i + '"></i>'; }).join('') + '</span>'; };
    var rows = [
      ['상태 도트', '.pulse 8 · .xp-dot 7 · .b-dot 5.5', dots('dx-old'), dots('dx-new'), dots('')],
      ['스트리밍 캐럿', '.caret 7×13', '<span class="tx">작성 중<i class="caret cr-old"></i></span>', '<span class="tx">작성 중<i class="caret cr-new"></i></span>', '<span class="tx">작성 중<i class="caret"></i></span>'],
      ['라이브 출력', '.xout.live', '<span class="tx">$ go test<i class="caret cr-old"></i></span>', '<span class="tx">$ go test<i class="caret cr-new"></i></span>', '<span class="tx">$ go test<i class="caret"></i></span>'],
      ['보이스 (녹음/전사 중에만)', '.cvox-ring · .cvox-dot <button type="button" class="vbtn" id="vtog" aria-pressed="true">● 녹음 중</button>', '<span class="vox">' + vo + '</span>', '<span class="vox">' + vn + '</span>', '<span class="vox">' + vs + '</span>'],
      ['Git 스캔 바', '.gp-sweep', '<span class="sweep old"></span>', blocks(true), blocks(false)],
      ['지연 스켈레톤', '.tr-sk · .wb-history-pulse', '<span class="skl old"></span>', '<span class="skl new"></span>', '<span class="skl"></span>'],
      ['그래프 엣지', '.wsv-edge-flow', edge('old', 'var(--wb-primary)'), edge('new', 'var(--wb-primary)'), edge('st', 'var(--wb-primary)')],
      ['러버밴드 경로', '.rubber-path', edge('old', 'var(--wb-warn)'), edge('new', 'var(--wb-warn)'), edge('st', 'var(--wb-warn)')],
      ['보드 갱신 pill', '.oq-pill.board-updated', '<span class="oqp old">보드 갱신됨</span>', '<span class="oqp new">보드 갱신됨</span>', '<span class="mut">제안과 동일 (애니 0)</span>']
    ];
    var h = '<table class="sx"><thead><tr><th>항목</th><th>기존 (연속·보간)</th><th>제안 (디지털 · 2–8fps)</th><th>정적</th></tr></thead><tbody>';
    rows.forEach(function (r) { h += '<tr><td>' + r[0] + '<span class="sel">' + r[1] + '</span></td><td>' + r[2] + '</td><td>' + r[3] + '</td><td>' + r[4] + '</td></tr>'; });
    h += '</tbody></table><div class="tok"><span><b>--fps</b> 8 · 링/스피너/블록</span><span><b>--fps-half</b> 4 · 브래킷·보이스·캐럿 프레임</span><span><b>--fps-slow</b> 2 · 점멸/헤비트/캐럿</span><span><b>--fps-edge</b> ≈5 · 엣지 packet march</span></div>';
    $('s4-body').innerHTML = h;
    $('vtog').addEventListener('click', function () {
      var on = this.getAttribute('aria-pressed') !== 'true';
      this.setAttribute('aria-pressed', String(on));
      this.textContent = on ? '● 녹음 중' : '대기';
      document.querySelectorAll('#s4-body .vo, #s4-body .vn, #s4-body .bars').forEach(function (e, i) {
        if (e.closest('td') && e.closest('td').cellIndex === 3) return;
        e.classList.toggle('on', on);
      });
    });
  }

  /* ================= Section 5: live mini dashboard ================= */
  function section5() {
    var v = sel.ring;
    var islandNodes = [{ l: 'Ag', s: 'thinking', k: [1, 2] }, { l: 'Co', s: 'tool', k: [] }, { l: 'Wk', s: 'permission', k: [] }];
    var h = '<div class="mini rv-' + v + '">' +
      '<div class="mcol">' + railHtml(sel.rail).replace('class="rail ', 'class="rail ') + '</div>' +
      '<div class="mcol">' +
        '<div class="mbar">Werkschaft · develop<span class="fill"></span><span class="xhud">' + node(v, 'Cl', 'tool') + 'exec <span>go test · 00:42</span></span></div>' +
        '<div class="convo">' +
          '<div class="msg me"><span class="mh">나</span>레일 배지 리스타일 확인해줘</div>' +
          '<div class="msg"><span class="mh">Ag 메인</span>서브에이전트 ' + spin(9, 'accent', 'pill') + ' 가 스캔 중입니다…</div>' +
          '<div class="msg"><span class="mh">Ag 아트</span><span class="tx" style="font-family:var(--wb-mono)">$ go test ./...<i class="caret cr-new" style="display:inline-block;width:7px;height:13px;vertical-align:-2px;margin-left:2px;background:var(--wb-primary)"></i></span></div>' +
        '</div>' +
        '<div class="comp"><div class="field">메시지를 입력하세요…</div><div class="crow"><span class="work">' + spin(14, null, 'pill') + '작업 중 · 12초</span><span class="work t-amber" style="background:color-mix(in srgb,var(--wb-warn) 14%,var(--wb-card));color:var(--wb-warn)">' + spin(11, null, 'icon') + '중단 중…</span></div></div>' +
      '</div>' +
      '<div class="mcol">' +
        '<div class="isl"><p class="lbl">#agisland</p>' + tree(v, islandNodes) + '</div>' +
        '<div class="wb"><div class="wbh">기록<span class="inl">' + spin(14, 'muted', 'pill') + '갱신 중…</span></div>' +
          '<div class="wbb"><div class="ldc">' + spin(24, 'accent', 'icon') + '패널 불러오는 중</div>' +
          '<div class="ldc">' + spin(18, 'green', 'icon') + '<span class="oqp new">보드 갱신됨</span></div></div></div>' +
      '</div></div>';
    $('s5-body').innerHTML = h;
  }

  /* ================= wiring ================= */
  function label() { return '1' + sel.ring + ' + 2' + sel.rail + ' + 3' + sel.spin + ' @ ' + (fps ? fps + 'fps' : '정지'); }
  function refresh() {
    document.querySelectorAll('.pick[data-grp]').forEach(function (e) { e.setAttribute('aria-pressed', String(sel[e.getAttribute('data-grp')] === e.getAttribute('data-k'))); });
    $('sum').innerHTML = '<i>조합</i> 1' + sel.ring + ' · 2' + sel.rail + ' · 3' + sel.spin + ' <i>@</i> ' + (fps ? fps + ' fps' : '정지');
    $('combo').textContent = '조합: ' + label();
    $('s2-ring').textContent = '1' + sel.ring;
  }
  function renderLive(rail) {
    if (rail) {
      document.querySelectorAll('#s2-body .pick').forEach(function (e, i) {
        e.querySelector('.rail').outerHTML = railHtml(RAIL_OPTS[i].k);
      });
    }
    section5();
    refresh();
  }
  $('s1-body').innerHTML = RING_OPTS.map(ringCard).join('');
  $('s2-body').innerHTML = RAIL_OPTS.map(railCard).join('');
  $('s3-body').innerHTML = legacyRow() + SPIN_OPTS.map(spinCard).join('');
  section4();
  renderLive(false);

  function choose(t) {
    var p = t.closest('.pick[data-grp]'); if (!p) return;
    var g = p.getAttribute('data-grp'), k = p.getAttribute('data-k');
    if (sel[g] === k) return;
    sel[g] = k;
    renderLive(g === 'ring');
  }
  document.addEventListener('click', function (e) { choose(e.target); });
  document.addEventListener('keydown', function (e) { if ((e.key === 'Enter' || e.key === ' ') && e.target.classList && e.target.classList.contains('pick')) { e.preventDefault(); choose(e.target); } });
  document.querySelectorAll('[data-go]').forEach(function (a) {
    a.addEventListener('click', function () { $(a.getAttribute('data-go')).scrollIntoView(); });
  });
  function pick(seg, attr, val) {
    Array.prototype.forEach.call(seg.children, function (b) { b.setAttribute('aria-checked', String(b.getAttribute(attr) === val)); });
  }
  $('seg-theme').addEventListener('click', function (e) {
    var t = e.target.closest('button'); if (!t) return;
    root.setAttribute('data-theme', t.getAttribute('data-theme'));
    pick(this, 'data-theme', t.getAttribute('data-theme'));
  });
  $('seg-fps').addEventListener('click', function (e) {
    var t = e.target.closest('button'); if (!t) return;
    fps = +t.getAttribute('data-fps');
    root.classList.toggle('still', fps === 0);
    if (fps) root.style.setProperty('--fps', fps);
    pick(this, 'data-fps', String(fps));
    refresh();
  });
  if (window.matchMedia && matchMedia('(prefers-reduced-motion: reduce)').matches) {
    document.querySelector('#seg-fps [data-fps="0"]').click();
  }
})();
