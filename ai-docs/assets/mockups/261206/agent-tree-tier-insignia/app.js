(function () {
  "use strict";
  var NS = "http://www.w3.org/2000/svg";
  var root = document.documentElement;

  /* ---------- rank palette ---------- */
  var RANKS = ["s", "m", "l", "x", "u"];
  var RNAME = { s: "small", m: "medium", l: "large", x: "xlarge", u: "? unknown" };
  var COL = { s: "#b9c0cb", m: "#6cbcf5", l: "#f2bb4a", x: "url(#gx)", u: "#8a8f98" };
  var SOLID = { s: "#b9c0cb", m: "#6cbcf5", l: "#f2bb4a", x: "#d7b6ff", u: "#8a8f98" };
  var GOLD = "#ffd36b";

  /* ---------- geometry helpers ---------- */
  function star4(cx, cy, r) {
    var k = r * 0.3;
    return "M" + cx + " " + (cy - r) + "L" + (cx + k) + " " + (cy - k) + "L" + (cx + r) + " " + cy + "L" + (cx + k) + " " + (cy + k) +
      "L" + cx + " " + (cy + r) + "L" + (cx - k) + " " + (cy + k) + "L" + (cx - r) + " " + cy + "L" + (cx - k) + " " + (cy - k) + "Z";
  }
  function star5(cx, cy, r) {
    var p = [], i, a, rr;
    for (i = 0; i < 10; i++) {
      a = -Math.PI / 2 + i * Math.PI / 5; rr = i % 2 ? r * 0.45 : r;
      p.push((cx + rr * Math.cos(a)).toFixed(2) + " " + (cy + rr * Math.sin(a)).toFixed(2));
    }
    return "M" + p.join("L") + "Z";
  }
  function q(cx, cy) { return '<text class="t" x="' + cx + '" y="' + cy + '" fill="' + SOLID.u + '">?</text>'; }

  /* ---------- 5 insignia concepts ---------- */
  var SHIELD = "M5.5 .6L10 2V6C10 8 7.5 9.7 5.5 10.4C3.5 9.7 1 8 1 6V2Z";
  function chev(y, w, sw, col) {
    var x0 = 5.5 - w, x1 = 5.5 + w, h = w * 0.85;
    return '<path d="M' + x0 + " " + (y + h) + "L5.5 " + y + "L" + x1 + " " + (y + h) + '" fill="none" stroke="' + col + '" stroke-width="' + sw + '" stroke-linecap="square" stroke-linejoin="miter"/>';
  }
  var INS = {
    a: function (r) {
      var c = COL[r], out = "";
      out += '<path class="halo" d="' + SHIELD + '"/><path class="body" d="' + SHIELD + '"/>';
      if (r === "s") out += chev(3.7, 2.6, 1.5, c);
      if (r === "m") out += chev(2.5, 2.6, 1.4, c) + chev(4.9, 2.6, 1.4, c);
      if (r === "l") out += chev(2.1, 2.5, 1.2, c) + chev(4.1, 2.5, 1.2, c) + chev(6.1, 2.1, 1.2, c);
      if (r === "x") {
        out = '<path class="halo" d="' + SHIELD + '"/><path class="body" d="' + SHIELD + '" stroke="' + GOLD + '" stroke-width=".8"/>' +
          chev(2.9, 2.5, 1.1, c) + chev(4.6, 2.5, 1.1, c) + chev(6.3, 2.0, 1.1, c) +
          '<path d="' + star4(5.5, 1.2, 1.9) + '" fill="' + GOLD + '"/>';
      }
      if (r === "u") out += q(5.5, 7.6);
      return '<svg class="ins o-a" viewBox="0 0 11 11" aria-hidden="true">' + out + "</svg>";
    },
    b: function (r) {
      var c = COL[r], out = '<rect class="halo" x="0" y="0" width="11" height="11" rx="2.5"/><rect class="body" x="0" y="0" width="11" height="11" rx="2.5"/>';
      var n = { s: 1, m: 2, l: 3 }[r], i;
      if (n) {
        var y0 = [4.5, 3, 1.5][n - 1] ;
        out += '<g shape-rendering="crispEdges" fill="' + c + '">';
        for (i = 0; i < n; i++) out += '<rect x="2" y="' + (y0 + i * 3) + '" width="7" height="2"/>';
        out += "</g>";
      }
      if (r === "x") out = '<rect class="halo" x="0" y="0" width="11" height="11" rx="2.5"/><rect class="body" x="0" y="0" width="11" height="11" rx="2.5" stroke="' + GOLD + '" stroke-width=".8"/><path d="' + star5(5.5, 5.9, 4.4) + '" fill="' + GOLD + '"/>';
      if (r === "u") out += q(5.5, 7.9);
      return '<svg class="ins o-b" viewBox="0 0 11 11" aria-hidden="true">' + out + "</svg>";
    },
    c: function (r) {
      var w = r === "x" ? 14 : 11, lab = { s: "S", m: "M", l: "L", x: "XL", u: "?" }[r];
      var fill = COL[r];
      var ink = r === "u" ? SOLID.u : "#14151a";
      var rect = '<rect x="0" y="0" width="' + w + '" height="10" rx="3.5"';
      return '<svg class="ins o-c" width="' + w + '" height="10" viewBox="0 0 ' + w + ' 10" aria-hidden="true">' +
        rect + ' class="halo"/>' + rect + (r === "u" ? ' class="body" stroke="' + SOLID.u + '" stroke-width=".7"' : ' fill="' + fill + '"') + "/>" +
        '<text class="t" x="' + w / 2 + '" y="7.4" fill="' + ink + '" style="font-size:' + (r === "x" ? 6.2 : 7.4) + 'px">' + lab + "</text></svg>";
    },
    d: function (r) {
      var c = COL[r], out = '<circle class="halo" cx="5" cy="5" r="4.6"/><circle class="body" cx="5" cy="5" r="4.6"/>';
      if (r === "s") out += '<circle cx="5" cy="5" r="1.5" fill="' + c + '"/>';
      if (r === "m") out += '<circle cx="3.4" cy="5" r="1.25" fill="' + c + '"/><circle cx="6.6" cy="5" r="1.25" fill="' + c + '"/>';
      if (r === "l") out += '<circle cx="5" cy="3.1" r="1.1" fill="' + c + '"/><circle cx="3.2" cy="6.2" r="1.1" fill="' + c + '"/><circle cx="6.8" cy="6.2" r="1.1" fill="' + c + '"/>';
      if (r === "x") out += '<circle cx="5" cy="5" r="4.2" fill="none" stroke="' + GOLD + '" stroke-width=".7" opacity=".8"/><path d="' + star4(5, 5, 3.6) + '" fill="' + GOLD + '"/>';
      if (r === "u") out += q(5, 7.2);
      return '<svg class="ins o-d" viewBox="0 0 10 10" aria-hidden="true">' + out + "</svg>";
    },
    e: function (r) {
      var c = COL[r], out = "", cs = [], i;
      var tri = "M10 24L24 10V24Z"; // corner wedge, clipped to the 24px silhouette
      out += '<defs><clipPath id="ce"><rect width="24" height="24" rx="7"/></clipPath></defs><g clip-path="url(#ce)">';
      out += '<path class="body" d="' + tri + '" opacity=".94"/>';
      var n = { s: 1, m: 2, l: 3, x: 2 }[r];
      if (n) {
        cs = [[40], [38, 41], [36.6, 39.4, 42.2], [37.2, 40.2]][r === "x" ? 3 : n - 1];
        for (i = 0; i < cs.length; i++) {
          var k = cs[i];
          out += '<path d="M24 ' + (k - 24) + "L" + (k - 24) + ' 24" stroke="' + (r === "x" ? GOLD : c) + '" stroke-width="1.5" stroke-linecap="butt" fill="none"/>';
        }
      }
      if (r === "x") out += '<path d="' + star4(22, 22, 2.8) + '" fill="' + GOLD + '"/>';
      if (r === "u") out += '<text class="t" x="20.4" y="23" fill="' + SOLID.u + '" style="font-size:7.5px">?</text>';
      out += "</g>";
      return '<svg class="ins o-e" viewBox="0 0 24 24" aria-hidden="true">' + out + "</svg>";
    }
  };

  var OPTS = [
    { id: "a", name: "A · 셰브론 계급장", sub: "Chevron Rank Shield",
      note: "<b>장점</b> 계급 진행(S→XL)이 직관적이고 방패 컷아웃이 흰색 Co·테라코타 Cl·파랑 Ag 위에서 모두 또렷함. <b>단점</b> 11px 안에 셰브론 3개+별은 빽빽해 1×에서 L/XL 구분이 약함; 6px 간격 대비 오버행 ≈2px(+헤일로 1.5px)로 안전하나 Co 흰 엠블럼 우하단 글자 일부를 가림." },
    { id: "b", name: "B · 가로 막대 (작대기+별)", sub: "Korean Rank Bars",
      note: "<b>장점</b> 정수 좌표 막대라 비Retina 24px에서 가장 선명, 1/2/3 개수 판독이 쉬움. <b>단점</b> 사각 배지가 둥근 7px 타일 실루엣과 다소 이질적; 오버행 ≈2px, 엠블럼 우하단 가림 면적이 가장 큼(11×11 사각)." },
    { id: "c", name: "C · 레터 쉴드 (S/M/L/XL/?)", sub: "Monogram Letter Tag",
      note: "<b>장점</b> 학습 비용 0, 색 없이도 읽힘. <b>단점</b> 하니스 코드(Cl/Co…)와 같은 글자 계열이라 1×에서 시각적으로 섞여 노이즈가 됨; XL은 14px로 넓어 왼쪽으로 3px 더 엠블럼을 덮음(오버행은 동일 2px)." },
    { id: "d", name: "D · 핍·스타 메달", sub: "Geometric Pips & Star",
      note: "<b>장점</b> 10×10 최소 면적, 엠블럼 가림이 가장 적고 원형이라 충돌 위험 최소. <b>단점</b> 1×에서 1·2·3핍은 점 크기 차이가 작아 S/M/L 구분에 눈을 가까이 대야 함; XL 별은 확실히 눈에 띔." },
    { id: "e", name: "E · 코너 견장 스트립", sub: "Corner Epaulette Strip",
      note: "<b>장점</b> 오버행 0px — 24×24 실루엣·6px 간격에 영향 없음, 링(z2) 아래에 깔려 상태 링이 끊기지 않음. <b>단점</b> 노치 1.3px 사선이 1×에서 가장 가늘어 개수 판독이 어렵고, 모서리 삼각형(레그 14px)이 엠블럼 우하단 약 5px 모서리를 덮음; 엠블럼 밖 영역은 어두운 배경에 묻혀 삼각형 윤곽이 거의 안 보임." }
  ];

  /* ---------- harness / state ---------- */
  var HNAME = { claude: "Claude", codex: "Codex", agy: "Antigravity", werk: "Werk", "pi-rpc": "Pi RPC" };
  var HCODE = { claude: "Cl", codex: "Co", agy: "Ag", werk: "Wk", "pi-rpc": "Pi" };
  var STATE_KO = { tool: "도구 실행", thinking: "생각 중", idle: "대기", holding: "보류", failed: "실패" };

  function el(tag, cls, html) { var e = document.createElement(tag); if (cls) e.className = cls; if (html != null) e.innerHTML = html; return e; }

  function ringSvg(active) {
    var rc = function (c) { return '<rect class="' + c + '" x="0.75" y="0.75" width="22.5" height="22.5" rx="6.25" pathLength="80"/>'; };
    return '<svg class="ws-ring-svg" viewBox="0 0 24 24" aria-hidden="true">' + rc("ws-ring-trk") + (active ? rc("ws-ring-tail") + rc("ws-ring-head") : "") + "</svg>";
  }
  function tile(n, opt, state, seed) {
    var b = el("button", "hud-node");
    b.type = "button"; b.setAttribute("data-state", state);
    var active = state === "tool" || state === "thinking";
    b.innerHTML = '<span class="hud-emblem" data-h="' + n.h + '">' + HCODE[n.h] + '</span>' +
      (opt === "e" ? INS.e(n.r) : "") + '<span class="hud-ring">' + ringSvg(active) + "</span>" + (opt !== "e" ? INS[opt](n.r) : "");
    if (active) {
      var ph = ((seed * 137) % 1200);
      b.querySelectorAll(".ws-ring-head,.ws-ring-tail").forEach(function (r) { r.parentNode.parentNode.style.setProperty("--ws-phase", -ph + "ms"); });
    }
    return b;
  }

  /* ---------- tree data (modelled on the reference screenshot) ---------- */
  function N(h, st, r, src, model, eff, kids) { return { h: h, st: st, r: r, src: src, model: model, eff: eff, kids: kids || [] }; }
  var TREE = [
    N("claude", "thinking", "x", "claude.opus -> xlarge", "claude-opus-4.7", "high", [
      N("codex", "tool", "m", "codex.medium", "gpt-5.4", "medium", [
        N("codex", "idle", "s", "codex.small", "gpt-5.4-mini", "low")])]),
    N("agy", "tool", "l", "bundle:work -> large", "gemini-3-pro", "high", [
      N("claude", "thinking", "m", "claude.sonnet -> medium", "claude-sonnet-5", "medium", [
        N("codex", "tool", "m", "codex.medium", "gpt-5.4", "medium"),
        N("codex", "idle", "u", "미매핑 (?)", "gpt-custom-x", "—"),
        N("claude", "holding", "l", "claude.opus -> large", "claude-opus-4.6", "medium", [
          N("codex", "idle", "s", "codex.small", "gpt-5.4-mini", "low"),
          N("codex", "failed", "m", "codex.medium", "gpt-5.4", "medium")])])]),
    N("codex", "tool", "l", "codex.large", "gpt-5.4", "high", [
      N("codex", "idle", "s", "codex.small", "gpt-5.4-mini", "low"),
      N("claude", "thinking", "m", "claude.sonnet -> medium", "claude-sonnet-5", "medium"),
      N("werk", "tool", "m", "bundle:work -> medium", "werk-pool", "medium", [
        N("agy", "idle", "u", "미매핑 (?)", "gemini-exp", "—")]),
      N("pi-rpc", "idle", "s", "pi.small", "pi-local-8b", "low"),
      N("codex", "holding", "x", "codex.xlarge", "gpt-5.4-pro", "xhigh")]),
    N("codex", "thinking", "m", "codex.medium", "gpt-5.4", "medium", [
      N("codex", "tool", "l", "codex.large", "gpt-5.4", "high"),
      N("agy", "idle", "m", "bundle:work -> medium", "gemini-3-flash", "medium"),
      N("agy", "thinking", "u", "미매핑 (?)", "gemini-exp", "—")])
  ];

  /* ---------- state ---------- */
  var S = { scale: 1, state: "mixed", opt: "a" };
  var counter = 0;
  function effState(n) {
    if (S.state === "idle") return "idle";
    if (S.state === "active") return (counter++ % 2) ? "tool" : "thinking";
    return n.st;
  }

  function build(n, opt, hook) {
    var wrap = el("div", "tree-node"), slot = el("div", "node-slot");
    var st = effState(n), t = tile(n, opt, st, ++counter);
    hook(t, n, st, opt);
    slot.appendChild(t); wrap.appendChild(slot);
    if (n.kids.length) {
      var k = el("div", "tree-kids");
      n.kids.forEach(function (c) { k.appendChild(build(c, opt, hook)); });
      wrap.appendChild(k);
    }
    return wrap;
  }

  function drawLines(canvas, s) {
    var svg = canvas.querySelector(".hud-lines"), cr = canvas.getBoundingClientRect(), d = "";
    function pos(t) { var r = t.getBoundingClientRect(); return { x: (r.left + r.width / 2 - cr.left) / s, t: (r.top - cr.top) / s, b: (r.bottom - cr.top) / s }; }
    canvas.querySelectorAll(".tree-node").forEach(function (nd) {
      var kids = nd.querySelector(":scope > .tree-kids"); if (!kids) return;
      var p = pos(nd.querySelector(":scope > .node-slot > .hud-node")), ks = [];
      kids.querySelectorAll(":scope > .tree-node > .node-slot > .hud-node").forEach(function (k) { ks.push(pos(k)); });
      var my = p.b + 5;
      d += "M" + p.x + " " + p.b + "V" + my;
      var xs = ks.map(function (k) { return k.x; }).concat([p.x]);
      d += "M" + Math.min.apply(null, xs) + " " + my + "H" + Math.max.apply(null, xs);
      ks.forEach(function (k) { d += "M" + k.x + " " + my + "V" + k.t; });
    });
    svg.innerHTML = '<path d="' + d + '"/>';
  }

  /* ---------- tooltip ---------- */
  var tt = document.getElementById("tt");
  function showTip(e, n, st, opt) {
    var cell = '<span class="tt-ins" style="transform:scale(1)"></span>';
    tt.innerHTML = '<div class="tt-head"><span class="hud-emblem" data-h="' + n.h + '" style="width:18px;height:18px;display:inline-flex;font-size:9px">' + HCODE[n.h] + "</span>" + HNAME[n.h] +
      '<span class="tt-pill">' + STATE_KO[st] + "</span></div>" +
      '<div class="tt-row"><b>Harness</b><span>' + HNAME[n.h] + " (" + HCODE[n.h] + ")</span></div>" +
      '<div class="tt-row"><b>Tier</b><span>' + RNAME[n.r] + " ← " + n.src + "</span></div>" +
      '<div class="tt-row"><b>Model</b><span>' + n.model + "</span></div>" +
      '<div class="tt-row"><b>Effort</b><span>' + n.eff + "</span></div>";
    tt.hidden = false;
    var r = e.currentTarget.getBoundingClientRect(), w = tt.offsetWidth, h = tt.offsetHeight;
    var x = Math.min(Math.max(8, r.left + r.width / 2 - w / 2), window.innerWidth - w - 8);
    var y = r.bottom + 8; if (y + h > window.innerHeight - 8) y = r.top - h - 8;
    tt.style.left = x + "px"; tt.style.top = y + "px";
  }
  function hook(t, n, st, opt) {
    t.addEventListener("mouseenter", function (e) { showTip(e, n, st, opt); });
    t.addEventListener("focus", function (e) { showTip(e, n, st, opt); });
    t.addEventListener("mouseleave", function () { tt.hidden = true; });
    t.addEventListener("blur", function () { tt.hidden = true; });
  }

  /* ---------- render ---------- */
  function renderTrees() {
    var host = document.getElementById("trees"); host.innerHTML = ""; counter = 0;
    var jobs = [];
    OPTS.forEach(function (o) {
      var card = el("div", "card"), sc = el("div", "hud-tree-scroll"), box = el("div", "scalebox"), cv = el("div", "hud-canvas");
      card.appendChild(el("h3", null, o.name + "<span>" + o.sub + "</span>"));
      cv.appendChild(el("svg", "hud-lines")); // placeholder replaced below
      var lines = document.createElementNS(NS, "svg"); lines.setAttribute("class", "hud-lines"); cv.replaceChild(lines, cv.firstChild);
      var roots = el("div", "hud-roots");
      TREE.forEach(function (n) { roots.appendChild(build(n, o.id, hook)); });
      cv.appendChild(roots); box.appendChild(cv); sc.appendChild(box); card.appendChild(sc); host.appendChild(card);
      jobs.push([cv, box]);
    });
    jobs.forEach(function (j) {
      var cv = j[0], box = j[1];
      cv.style.transform = "none"; drawLines(cv, 1);
      var w = cv.offsetWidth, h = cv.offsetHeight;
      cv.style.transform = "scale(" + S.scale + ")";
      box.style.width = w * S.scale + "px"; box.style.height = h * S.scale + "px";
    });
  }

  function renderMatrix() {
    var o = OPTS.filter(function (x) { return x.id === S.opt; })[0], host = document.getElementById("matrix");
    var hs = ["claude", "codex", "agy", "werk", "pi-rpc"];
    var html = '<table class="mx"><thead><tr><th class="rh">tier</th>' + hs.map(function (h) { return "<th>" + HCODE[h] + "</th>"; }).join("") + "</tr></thead><tbody>";
    RANKS.forEach(function (r) {
      html += '<tr><td class="rh">' + RNAME[r] + "</td>" + hs.map(function (h) { return '<td><div class="mz" data-h="' + h + '" data-r="' + r + '"></div></td>'; }).join("") + "</tr>";
    });
    host.innerHTML = '<div class="cmp">' + o.name + " — 모든 타일은 정적 <code>tool</code> 링, 2.5× 확대</div>" + html + "</tbody></table>";
    host.querySelectorAll(".mz").forEach(function (m) {
      m.appendChild(tile({ h: m.dataset.h, r: m.dataset.r }, o.id, "tool", 3));
    });
    document.getElementById("matrix-note").innerHTML = o.note;
    document.querySelectorAll("#seg-opt button").forEach(function (b) { b.classList.toggle("on", b.dataset.v === S.opt); });
  }

  /* ---------- controls ---------- */
  function seg(id, fn) {
    document.getElementById(id).addEventListener("click", function (e) {
      var b = e.target.closest("button"); if (!b) return;
      this.querySelectorAll("button").forEach(function (x) { x.classList.toggle("on", x === b); });
      fn(b.dataset.v);
    });
  }
  seg("seg-theme", function (v) { root.setAttribute("data-theme", v); });
  seg("seg-scale", function (v) { S.scale = parseFloat(v); renderTrees(); });
  seg("seg-state", function (v) { S.state = v; renderTrees(); });
  var tabs = document.getElementById("seg-opt");
  OPTS.forEach(function (o) { var b = el("button", null, o.id.toUpperCase() + " · " + o.name.split("· ")[1]); b.dataset.v = o.id; tabs.appendChild(b); });
  tabs.addEventListener("click", function (e) { var b = e.target.closest("button"); if (b) { S.opt = b.dataset.v; renderMatrix(); } });

  if (/^#[a-e]$/.test(location.hash)) S.opt = location.hash.slice(1);
  renderTrees(); renderMatrix();
  window.addEventListener("resize", function () { renderTrees(); });
})();
