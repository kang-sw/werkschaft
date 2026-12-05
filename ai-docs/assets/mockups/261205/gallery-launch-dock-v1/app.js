/* app.js — Terrace Dock mockup view/state. Talks only to WsMockApi
   (mock-api.js); scenery is a layered SVG generated from seeded noise so
   "새 하늘" re-rolls the sky while the alpine terrace stays put. */
(function () {
  "use strict";
  var API = window.WsMockApi, doc = document, root = doc.documentElement;
  var $ = function (id) { return doc.getElementById(id); };
  var gp = $("gp"), scn = $("scn"), dock = $("dock"), grid = $("grid");
  var S = { bg: "day", pal: "day", theme: "dark", w: "wide", st: "base", scope: "session", split: 50, seed: 7, tools: [] };

  /* ───────── icons (lucide-style line set, matches o.icon names) ───────── */
  var IC = {
    "square-terminal": '<rect x="3" y="3" width="18" height="18" rx="2"/><path d="m7 11 2-2-2-2"/><path d="M11 13h4"/>',
    "folder-open": '<path d="m6 14 1.5-2.9A2 2 0 0 1 9.24 10H20a2 2 0 0 1 1.94 2.5l-1.54 6a2 2 0 0 1-1.95 1.5H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h3.9a2 2 0 0 1 1.69.9l.81 1.2a2 2 0 0 0 1.67.9H18a2 2 0 0 1 2 2v2"/>',
    globe: '<circle cx="12" cy="12" r="10"/><path d="M12 2a14.5 14.5 0 0 0 0 20 14.5 14.5 0 0 0 0-20"/><path d="M2 12h20"/>',
    "file-text": '<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/><path d="M10 9H8"/><path d="M16 13H8"/><path d="M16 17H8"/>',
    plus: '<path d="M5 12h14"/><path d="M12 5v14"/>',
    check: '<path d="M20 6 9 17l-5-5"/>',
    x: '<path d="M18 6 6 18"/><path d="m6 6 12 12"/>',
    pin: '<path d="M12 17v5"/><path d="M9 10.76a2 2 0 0 1-1.11 1.79l-1.78.9A2 2 0 0 0 5 15.24V16a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-.76a2 2 0 0 0-1.11-1.79l-1.78-.9A2 2 0 0 1 15 10.76V7a1 1 0 0 1 1-1 2 2 0 0 0 0-4H8a2 2 0 0 0 0 4 1 1 0 0 1 1 1z"/>',
    dice: '<rect x="3" y="3" width="18" height="18" rx="4"/><path d="M8.5 8.5h.01M15.5 8.5h.01M12 12h.01M8.5 15.5h.01M15.5 15.5h.01" stroke-width="2.6"/>',
    mountain: '<path d="m8 3 4 8 5-5 5 15H2L8 3z"/><path d="M4.14 15.08c2.62-1.57 5.24-1.43 7.86.42 2.74 1.94 5.49 2 8.23.19"/>',
    eyeOff: '<path d="M10.73 5.08A10.4 10.4 0 0 1 12 5c7 0 10 7 10 7a13.2 13.2 0 0 1-1.67 2.68"/><path d="M6.61 6.61A13.5 13.5 0 0 0 2 12s3 7 10 7a9.7 9.7 0 0 0 5.39-1.61"/><path d="M14.12 14.12a3 3 0 1 1-4.24-4.24"/><path d="m2 2 20 20"/>',
    sunGear: '<path d="M12 2v2"/><path d="m4.93 4.93 1.41 1.41"/><path d="M20 12h2"/><path d="m19.07 4.93-1.41 1.41"/><path d="M15.95 12.65a4 4 0 0 0-5.93-4.13"/><path d="M13 22H7a5 5 0 1 1 4.9-6H13a3 3 0 0 1 0 6Z"/>',
    sun: '<circle cx="12" cy="12" r="4"/><path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M6.34 17.66l-1.41 1.41M19.07 4.93l-1.41 1.41"/>'
  };
  function ic(n) { return '<svg class="li" viewBox="0 0 24 24" aria-hidden="true">' + (IC[n] || "") + "</svg>"; }
  function fillIcons(scope) {
    Array.prototype.forEach.call((scope || doc).querySelectorAll("[data-ic]"), function (el) {
      var old = el.querySelector(":scope > svg.li"); if (old) old.remove();
      el.insertAdjacentHTML("afterbegin", ic(el.getAttribute("data-ic")));
    });
  }

  /* ───────── scenery: layered alpine terrace SVG (viewBox 1600×1000) ─────────
     xMidYMax slice keeps meadow/lake anchored to the dock edge; everything
     that must stay visible on a 2:1 wide pane sits below y≈240. */
  function rng(s) { return function () { s = s + 0x6D2B79F5 | 0; var t = Math.imul(s ^ s >>> 15, 1 | s); t = t + Math.imul(t ^ t >>> 7, 61 | t) ^ t; return ((t ^ t >>> 14) >>> 0) / 4294967296; }; }
  function f(n) { return Math.round(n * 10) / 10; }
  function pathOf(p) { var s = ""; for (var i = 0; i < p.length; i++) s += (i ? "L" : "M") + f(p[i][0]) + " " + f(p[i][1]); return s; }
  function ridge(ctrl, r, amp, depth) {
    var out = [ctrl[0]];
    function sub(a, b, d, am) {
      if (!d) { out.push(b); return; }
      var m = [(a[0] + b[0]) / 2 + (r() - .5) * am * .25, (a[1] + b[1]) / 2 + (r() - .5) * am];
      sub(a, m, d - 1, am * .55); sub(m, b, d - 1, am * .55);
    }
    for (var i = 1; i < ctrl.length; i++) sub(ctrl[i - 1], ctrl[i], depth, amp);
    return out;
  }
  function yAt(p, x) {
    for (var i = 1; i < p.length; i++) if (p[i][0] >= x) { var a = p[i - 1], b = p[i], t = (x - a[0]) / ((b[0] - a[0]) || 1); return a[1] + (b[1] - a[1]) * t; }
    return p[p.length - 1][1];
  }
  function range(id, ctrl, o, r) {
    var N = 1 << o.depth, pts = ridge(ctrl, r, o.amp, o.depth), base = o.base;
    var body = pathOf(pts) + "L1620 " + base + "L-20 " + base + "Z", sh = "", tongues = [];
    for (var i = 1; i < ctrl.length - 1; i++) {
      if (!(ctrl[i][1] < ctrl[i - 1][1] && ctrl[i][1] < ctrl[i + 1][1])) continue;
      var j = i + 1; while (j < ctrl.length - 1 && ctrl[j + 1][1] > ctrl[j][1]) j++;
      var seg = pts.slice(i * N, j * N + 1), pk = ctrl[i], vx = ctrl[j][0], bx = pk[0] + (vx - pk[0]) * .32, line = [];
      for (var k = 1; k <= 7; k++) { var t = k / 8; line.push([pk[0] + (bx - pk[0]) * t + (r() - .5) * 18 * (1 - t * .5), pk[1] + (base - pk[1]) * t]); }
      line.reverse();
      sh += pathOf(seg.concat([[vx, base], [bx, base]], line)) + "Z";
      for (var q = 0; q < 3; q++) tongues.push({ x: pk[0] + (r() - .5) * 130, d: 18 + r() * (o.snow - pk[1]) * .55, w: 5 + r() * 12 });
    }
    var sl = [];
    for (var x = 1620; x >= -20; x -= 8) {
      var y = o.snow + 18 * Math.sin(x / 70 + 1) + 10 * Math.sin(x / 23) + (r() - .5) * 12;
      tongues.forEach(function (tg) { y += tg.d * Math.exp(-Math.pow((x - tg.x) / tg.w, 2)); });
      sl.push([x, y]);
    }
    var snow = "M-20 0L1620 0" + pathOf(sl).replace(/^M/, "L") + "Z";
    var top = Math.min.apply(null, ctrl.map(function (c) { return c[1]; }));
    var shg = '<linearGradient id="' + id + 'g" gradientUnits="userSpaceOnUse" x1="0" y1="' + top + '" x2="0" y2="' + base + '"><stop offset="0" style="stop-color:var(--rks);stop-opacity:' + o.shOp + '"/><stop offset=".55" style="stop-color:var(--rks);stop-opacity:' + f(o.shOp * .6) + '"/><stop offset="1" style="stop-color:var(--rks);stop-opacity:' + f(o.shOp * .12) + '"/></linearGradient>';
    return '<g id="' + id + '"><defs>' + shg + '<clipPath id="' + id + 'c"><path d="' + body + '"/></clipPath><clipPath id="' + id + 's"><path d="' + snow + '"/></clipPath></defs>' +
      '<path d="' + body + '" style="fill:var(' + o.rock + ')"/>' +
      '<g clip-path="url(#' + id + 'c)"><path d="' + sh + '" fill="url(#' + id + 'g)"/>' +
      '<path d="' + snow + '" style="fill:var(--sn)" opacity="' + o.snOp + '"/>' +
      '<g clip-path="url(#' + id + 's)"><path d="' + sh + '" style="fill:var(--sns)" opacity="' + o.snsOp + '"/></g>' +
      (o.rim ? '<path d="' + pathOf(pts) + '" style="fill:none;stroke:var(--sn)" stroke-width="1.4" opacity=".45"/>' : "") + "</g></g>";
  }
  function stops(id, arr, radial) {
    var s = arr.map(function (a) { return '<stop offset="' + a[0] + '" style="stop-color:var(' + a[1] + ');stop-opacity:' + (a[2] == null ? 1 : a[2]) + '"/>'; }).join("");
    return radial ? '<radialGradient id="' + id + '">' + s + "</radialGradient>" : '<linearGradient id="' + id + '" x1="0" y1="0" x2="0" y2="1">' + s + "</linearGradient>";
  }
  function skyLayers(seed) {
    var r = rng(seed), s = '<g class="stars">';
    for (var i = 0; i < 160; i++) {
      var y = Math.pow(r(), 1.4) * 600;
      s += '<circle cx="' + f(r() * 1600) + '" cy="' + f(y) + '" r="' + f(.5 + r() * 1.2) + '" fill="#fff"' + (r() < .22 ? ' class="tw" style="animation-delay:-' + f(r() * 4) + 's"' : "") + ' opacity="' + f(.45 + r() * .55) + '"/>';
    }
    s += '</g><g class="clouds"><g class="drift" filter="url(#cb)">';
    for (var c = 0; c < 6; c++) {
      var cx = -60 + r() * 1720, cy = 110 + r() * 300, k = .6 + r() * .8;
      s += '<g style="fill:var(--cl)"><ellipse cx="' + f(cx) + '" cy="' + f(cy) + '" rx="' + f(120 * k) + '" ry="' + f(22 * k) + '"/>';
      for (var p = 0; p < 5; p++) s += '<circle cx="' + f(cx + (p - 2) * 38 * k + (r() - .5) * 20) + '" cy="' + f(cy - (10 + r() * 22) * k) + '" r="' + f((20 + r() * 26) * k) + '"/>';
      s += "</g>";
    }
    s += '<ellipse cx="' + f(300 + r() * 1000) + '" cy="' + f(250 + r() * 80) + '" rx="260" ry="5" style="fill:var(--cl)" opacity=".55"/></g></g>';
    return s;
  }
  function buildScene(seed) {
    var r = rng(11), defs = "<defs>" +
      stops("sk", [[0, "--sk0"], [.42, "--sk1"], [.7, "--sk2"]]) +
      stops("sg", [[0, "--glow", .8], [.25, "--glow", .32], [1, "--glow", 0]], 1) +
      stops("mg", [[0, "--glow", .45], [1, "--glow", 0]], 1) +
      stops("hg", [[0, "--hglow", .95], [.5, "--hglow", .35], [1, "--hglow", 0]], 1) +
      stops("hz", [[0, "--sk2", 0], [1, "--sk2", .78]]) +
      stops("ms", [[0, "--mist", 0], [1, "--mist", .9]]) +
      stops("lk", [[0, "--lk0"], [1, "--lk1"]]) +
      stops("lf", [[0, "--lk1", 0], [1, "--lk1", .75]]) +
      stops("m1", [[0, "--md0"], [1, "--md1"]]) +
      stops("m2", [[0, "--md2"], [1, "--md3"]]) +
      '<filter id="cb" x="-20%" y="-50%" width="140%" height="200%"><feGaussianBlur stdDeviation="7"/></filter>' +
      '<filter id="rb" x="0" y="-5%" width="100%" height="110%"><feGaussianBlur stdDeviation="2.4 1.2"/></filter>' +
      '<filter id="gb" x="-100%" y="-50%" width="300%" height="200%"><feGaussianBlur stdDeviation="9"/></filter>' +
      '<mask id="mm" maskUnits="userSpaceOnUse" x="-40" y="-40" width="80" height="80"><circle r="24" fill="#fff"/><circle cx="10" cy="-7" r="21" fill="#000"/></mask>' +
      '<clipPath id="lkc"><rect x="-20" y="702" width="1640" height="300"/></clipPath></defs>';
    var far = range("far", [[-20, 540], [150, 470], [300, 510], [470, 445], [620, 500], [760, 460], [980, 490], [1150, 430], [1300, 490], [1450, 450], [1620, 500]],
      { base: 718, amp: 16, depth: 4, snow: 472, rock: "--far", shOp: .2, snOp: .72, snsOp: .5 }, r);
    var main = range("mt", [[-20, 520], [80, 468], [170, 505], [280, 428], [380, 482], [470, 452], [560, 492], [640, 432], [700, 398], [760, 340], [800, 288], [850, 346], [920, 412], [980, 472], [1080, 398], [1180, 456], [1270, 408], [1360, 470], [1460, 434], [1620, 500]],
      { base: 722, amp: 24, depth: 4, snow: 442, rock: "--rk", shOp: .62, snOp: 1, snsOp: .92, rim: 1 }, r);
    var hill = ridge([[-20, 690], [200, 672], [420, 694], [640, 680], [900, 698], [1150, 676], [1400, 690], [1620, 680]], r, 10, 3);
    var trees = "", trees2 = "";
    for (var x = -10; x < 1620; x += 6 + r() * 7) {
      var y = yAt(hill, x) + 4, h = 12 + r() * 26, w = h * .3;
      trees += "M" + f(x - w) + " " + f(y) + "L" + f(x) + " " + f(y - h) + "L" + f(x + w) + " " + f(y) + "Z";
      if (r() < .5) { var y2 = y + 10 + r() * 6, h2 = 8 + r() * 14; trees2 += "M" + f(x - h2 * .3) + " " + f(y2) + "L" + f(x + 3) + " " + f(y2 - h2) + "L" + f(x + 3 + h2 * .3) + " " + f(y2) + "Z"; }
    }
    var forest = '<g id="fo"><path d="' + pathOf(hill) + 'L1620 728L-20 728Z" style="fill:var(--fr)"/><path d="' + trees + '" style="fill:var(--fr)"/><path d="' + trees2 + '" style="fill:var(--fr2)"/></g>';
    var shim = "";
    for (var i = 0; i < 70; i++) { var sy = 712 + Math.pow(r(), 1.3) * 170, sx = r() * 1600, sl = 14 + r() * 80 * (sy - 690) / 170; shim += '<path d="M' + f(sx) + " " + f(sy) + "h" + f(sl) + '" opacity="' + f(.12 + r() * .3) + '"/>'; }
    var fl = "";
    for (var j = 0; j < 130; j++) {
      var fx = r() * 1600, fy = 872 + r() * 125, ff = r() < .25;
      fl += '<circle cx="' + f(fx) + '" cy="' + f(fy) + '" r="' + f(1.2 + r() * 2 * (fy - 850) / 150) + '"' + (ff ? ' class="ff" style="animation-delay:-' + f(r() * 3) + 's"' : "") + "/>";
    }
    var grass = "";
    [[-10, 200], [1400, 1620]].forEach(function (span) {
      for (var g = 0; g < 26; g++) { var gx = span[0] + r() * (span[1] - span[0]), gh = 30 + r() * 60, lean = (r() - .5) * 40; grass += "M" + f(gx) + " 1002Q" + f(gx + lean * .3) + " " + f(1000 - gh * .6) + " " + f(gx + lean) + " " + f(1000 - gh); }
    });
    return '<svg viewBox="0 0 1600 1000" preserveAspectRatio="xMidYMax slice" xmlns="http://www.w3.org/2000/svg">' + defs +
      '<rect class="sky" x="-20" y="-20" width="1640" height="760" fill="url(#sk)"/>' +
      '<ellipse class="hglow" cx="430" cy="650" rx="1050" ry="420" fill="url(#hg)"/>' +
      '<g class="skyset fade">' + skyLayers(seed) + "</g>" +
      '<g class="sun"><circle r="270" fill="url(#sg)"/><circle r="34" style="fill:var(--sun)"/></g>' +
      '<g class="moon"><circle r="170" fill="url(#mg)"/><circle r="24" fill="#eef2ff" mask="url(#mm)"/></g>' +
      far + '<rect x="-20" y="330" width="1640" height="392" fill="url(#hz)"/>' + main +
      '<rect class="mist" x="-20" y="470" width="1640" height="256" fill="url(#ms)"/>' + forest +
      '<rect x="-20" y="700" width="1640" height="300" fill="url(#lk)"/>' +
      '<g class="refl" clip-path="url(#lkc)"><g filter="url(#rb)"><g transform="matrix(1 0 0 -1 0 1404)"><use href="#far"/><use href="#mt"/><use href="#fo"/></g></g></g>' +
      '<rect x="-20" y="702" width="1640" height="200" fill="url(#lf)"/>' +
      '<g style="stroke:var(--shim)" stroke-width="1.3" stroke-linecap="round">' + shim + "</g>" +
      '<ellipse class="glint-s" cx="430" cy="770" rx="34" ry="88" style="fill:var(--glow)" filter="url(#gb)"/>' +
      '<ellipse class="glint-m" cx="1215" cy="772" rx="16" ry="80" fill="#dfe8ff" filter="url(#gb)"/>' +
      '<path d="M-20 868C260 836 520 846 800 860S1340 846 1620 838L1620 1000L-20 1000Z" fill="url(#m1)"/>' +
      '<path d="M-20 936C300 910 640 950 980 928S1460 918 1620 908L1620 1000L-20 1000Z" fill="url(#m2)"/>' +
      '<g class="flowers" style="fill:var(--fl)">' + fl + "</g>" +
      '<path d="' + grass + '" style="fill:none;stroke:var(--md3)" stroke-width="2.6" stroke-linecap="round"/></svg>';
  }
  function renderScene(crossfade) {
    var old = scn.querySelector("svg");
    if (old && crossfade) {
      var next = buildScene(S.seed), tmp = doc.createElement("div");
      tmp.innerHTML = next;
      var oldSky = old.querySelector(".skyset"), sky = tmp.querySelector(".skyset");
      sky.style.opacity = "0"; oldSky.parentNode.insertBefore(sky, oldSky.nextSibling);
      requestAnimationFrame(function () { requestAnimationFrame(function () { sky.style.opacity = "1"; oldSky.style.opacity = "0"; }); });
      setTimeout(function () { oldSky.remove(); }, 900);
      old.querySelector(".sky").style.setProperty("--hue", (Math.round((rng(S.seed)() - .5) * 18)) + "deg");
      return;
    }
    scn.innerHTML = buildScene(S.seed);
  }

  /* ───────── before: old 3+1 brick + 6 pills (live strings) ───────── */
  var OLD = { term: ["새 터미널", "셸을 열어 여기에 고정"], files: ["새 파일 탐색기", "파일을 탐색하고 여기에 고정"], web: ["새 웹 카드", "웹 페이지를 카드로 열어 여기에 고정"], scratchpad: ["메모장", "간단한 텍스트 메모를 여기에 고정합니다"] };
  function buildBefore() {
    var cards = S.tools.map(function (t) { return '<div class="o-card"><span class="gl-ic">' + ic(t.icon) + "</span><b>" + OLD[t.id][0] + "</b><small>" + OLD[t.id][1] + "</small></div>"; }).join("");
    $("before").innerHTML = '<div class="ow"><div class="o-target"><span class="on">현재 세션</span><span>전역</span></div><div class="o-cards">' + cards +
      '</div><div class="o-hd"><span class="o-pill">저장된 프리셋</span><span class="o-add">+ 프리셋 저장</span></div>' +
      '<span class="o-pill n">URL, 파일 또는 폴더를 저장해 한 번에 열 수 있습니다</span><span class="o-pill n">또는 패널이나 카드를 여기로 끌어 고정하세요</span>' +
      '<div class="o-bar"><span>풍경 끄기</span><span>🎲 새 하늘</span><span>날씨 배경 사용</span></div></div>';
  }

  /* ───────── dock cards ───────── */
  function scopeName() { return S.scope === "global" ? "전역" : "현재 세션"; }
  function buildDock() {
    grid.innerHTML = "";
    S.tools.forEach(function (t) {
      var b = doc.createElement("button");
      b.className = "gl-card"; b.type = "button"; b.dataset.tool = t.id;
      b.innerHTML = '<span class="gl-ic">' + ic(t.icon) + '<span class="gl-plusb">' + ic("plus") + '</span></span><span class="gl-tx"><span class="gl-t">' + t.title +
        '</span><span class="gl-d"><span class="off">' + t.desc + '</span><span class="on"></span></span></span>';
      b.addEventListener("click", function () { onCard(b, t); });
      grid.appendChild(b);
    });
    syncCards();
  }
  function syncCards() {
    Array.prototype.forEach.call(grid.children, function (b) {
      var t = S.tools.filter(function (x) { return x.id === b.dataset.tool; })[0];
      var blocked = S.scope === "global" && !(t.global && !t.sessionOnly);
      b.querySelector(".off").textContent = blocked ? "세션 전용" : t.desc;
      b.querySelector(".on").textContent = t.form ? "URL 입력" : (S.scope === "global" ? "전역에 추가" : "세션에 추가");
      if (blocked) { b.setAttribute("aria-disabled", "true"); b.title = "터미널은 현재 세션에만 고정할 수 있어요"; }
      else { b.removeAttribute("aria-disabled"); b.title = OLD[t.id][0] + " — " + OLD[t.id][1]; }
    });
  }
  function onCard(b, t) {
    if (b.getAttribute("aria-busy") === "true") return;
    if (t.form && b.getAttribute("aria-disabled") !== "true") { openForm(b); return; }
    run(b, { tool: t.id, target: S.scope });
  }
  function run(b, req) {
    b.setAttribute("aria-busy", "true");
    API.launch(req).then(function (res) {
      b.removeAttribute("aria-busy");
      if (!res.ok) { toast(res.error, true); return; }
      b.classList.remove("done"); void b.offsetWidth; b.classList.add("done");
      toast(res.card.title + " · " + scopeName() + "에 고정됨");
      refreshPins(true);
    });
  }
  var form = $("webForm"), webIn = $("webIn"), webBtn = null;
  function openForm(b) { webBtn = b; form.classList.add("open"); webIn.value = webIn.value || "localhost:5173"; setTimeout(function () { webIn.focus(); webIn.select(); }, 30); }
  function closeForm() { form.classList.remove("open"); if (webBtn && doc.activeElement === webIn) webBtn.focus(); }
  function submitForm() { if (!webBtn) return; var b = webBtn; run(b, { tool: "web", target: S.scope, data: { url: webIn.value } }); closeForm(); }
  $("webGo").addEventListener("click", submitForm);
  $("webX").addEventListener("click", closeForm);
  webIn.addEventListener("keydown", function (e) { if (e.key === "Enter") { e.preventDefault(); submitForm(); } else if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); closeForm(); } });

  /* ───────── pinned header (chips + counter) ───────── */
  function refreshPins(bump) {
    API.pinned(S.scope).then(function (res) {
      var cards = res.cards, chips = $("chips"), max = S.w === "narrow" ? 1 : (S.w === "mid" ? 2 : 4);
      chips.innerHTML = "";
      cards.slice(-max).forEach(function (c) {
        var el = doc.createElement("button");
        el.className = "ph-chip"; el.title = c.title + " — 클릭하면 고정 해제 (목업)";
        el.innerHTML = ic(c.icon) + "<span></span>"; el.querySelector("span").textContent = c.title;
        el.addEventListener("click", function () { API.unpin(c.id).then(function () { refreshPins(false); }); });
        chips.appendChild(el);
      });
      if (cards.length > max) chips.insertAdjacentHTML("afterbegin", '<span class="ph-more">+' + (cards.length - max) + "</span>");
      var cnt = $("count"); cnt.innerHTML = ic("pin") + "<b>" + cards.length + "</b>";
      if (bump) { cnt.classList.remove("bump"); void cnt.offsetWidth; cnt.classList.add("bump"); }
    });
  }

  /* ───────── toast ───────── */
  var tT = 0;
  function toast(msg, err) {
    var el = $("toast");
    el.classList.toggle("err", !!err);
    el.querySelector(".ti").innerHTML = ic(err ? "x" : "check");
    $("toastT").textContent = msg;
    el.classList.add("show"); clearTimeout(tT);
    tT = setTimeout(function () { el.classList.remove("show"); }, 2400);
  }

  /* ───────── contrast audit (estimate; drives the strip readout) ─────────
     backdrop samples behind the dock = meadow + lake blends, pushed through
     the backdrop brightness, then composited under the --wb-card glass. */
  function hex(s) { s = (s || "").trim(); if (s.charAt(0) !== "#") return null; if (s.length === 4) s = "#" + s[1] + s[1] + s[2] + s[2] + s[3] + s[3]; var n = parseInt(s.slice(1, 7), 16); return [n >> 16 & 255, n >> 8 & 255, n & 255]; }
  function mix(a, b, t) { return [0, 1, 2].map(function (i) { return a[i] * t + b[i] * (1 - t); }); }
  function lum(c) { var v = c.map(function (x) { x /= 255; return x <= .03928 ? x / 12.92 : Math.pow((x + .055) / 1.055, 2.4); }); return .2126 * v[0] + .7152 * v[1] + .0722 * v[2]; }
  function cr(a, b) { var x = lum(a), y = lum(b); return (Math.max(x, y) + .05) / (Math.min(x, y) + .05); }
  function audit() {
    var cs = getComputedStyle(gp), rs = getComputedStyle(root), v = function (k) { return cs.getPropertyValue(k).trim(); };
    var card = hex(rs.getPropertyValue("--wb-card")), fg = hex(rs.getPropertyValue("--wb-fg")), mfg = hex(rs.getPropertyValue("--wb-muted-fg"));
    if (S.bg === "off") return { a: 100, blur: 0, br: 1, ink: cr(fg, card), sub: cr(mfg, card), off: 1 };
    var ga = parseFloat(v("--ga")) / 100, br = parseFloat(v("--gbr")), ink = 99, sub = 99;
    [mix(hex(v("--md1")), hex(v("--md2")), .5), mix(hex(v("--lk0")), hex(v("--lk1")), .5), hex(v("--md0")), hex(v("--lk0"))].forEach(function (s) {
      var b = s.map(function (x) { return Math.min(255, x * br); }), g = mix(card, b, ga);
      var sc = S.theme === "light" ? hex("#474c53") : mix(fg, g, .78);
      ink = Math.min(ink, cr(fg, g)); sub = Math.min(sub, cr(sc, g));
    });
    return { a: Math.round(ga * 100), blur: parseFloat(v("--gblur")), br: br, ink: ink, sub: sub };
  }
  function readout() {
    var a = audit(), ok = a.ink >= 7 && a.sub >= 4.5;
    $("readout").innerHTML = (a.off ? "솔리드 --wb-card 표면" : "유리 α" + a.a + "% · blur " + a.blur + "px · 밝기 ×" + a.br) +
      " │ 추정 대비(최저) 본문 <b>" + a.ink.toFixed(1) + ":1</b> · 보조 <b>" + a.sub.toFixed(1) + ":1</b> " + (ok ? "✓ AA" : "⚠");
  }
  function caption() {
    var cols = getComputedStyle(grid).gridTemplateColumns.split(" ").length;
    $("cap").textContent = Math.round(gp.clientWidth) + "×" + Math.round(gp.clientHeight) + " · " + (cols === 4 ? "4열 1행" : "2×2");
  }

  /* compare split: clip each glass element on its own box. Clipping a shared
     ancestor would make it a backdrop root and flatten the frosted blur. */
  function clipAfter() {
    var els = [dock, form, $("toast"), doc.querySelector("#chipWrap .chip"), $("wxPop")], g = gp.getBoundingClientRect();
    var sx = g.left + g.width * S.split / 100;
    els.forEach(function (el) {
      if (S.st !== "cmp") { el.style.clipPath = ""; return; }
      var r = el.getBoundingClientRect(), x = Math.max(0, sx - r.left);
      el.style.clipPath = x >= r.width ? "inset(0 0 0 100%)" : "inset(-12px -12px -12px " + x.toFixed(1) + "px)";
    });
  }

  /* ───────── state → DOM ───────── */
  var LABEL = { session: "이 세션에만 고정", global: "모든 세션에서 보임" };
  function apply() {
    root.dataset.theme = S.theme;
    gp.dataset.bg = S.bg; gp.dataset.pal = S.pal; gp.dataset.scope = S.scope; gp.dataset.state = S.st;
    $("frame").dataset.w = S.w;
    Array.prototype.forEach.call(doc.querySelectorAll(".mk-seg"), function (g) {
      var key = g.dataset.ctl;
      Array.prototype.forEach.call(g.children, function (b) { b.setAttribute("aria-checked", String(S[key] === b.dataset.v)); b.tabIndex = S[key] === b.dataset.v ? 0 : -1; });
    });
    $("dragToggle").setAttribute("aria-pressed", String(S.st === "drag"));
    Array.prototype.forEach.call($("scope").children, function (b) { var on = b.dataset.v === S.scope; b.setAttribute("aria-checked", String(on)); b.tabIndex = on ? 0 : -1; });
    $("lipNote").textContent = LABEL[S.scope];
    $("phScope").textContent = scopeName();
    $("dzSub").textContent = scopeName() + " · 고정 갤러리";
    var tg = $("sceneToggle"), on = S.bg !== "off";
    tg.setAttribute("aria-pressed", String(on)); tg.setAttribute("data-ic", on ? "eyeOff" : "mountain");
    tg.querySelector("span").textContent = on ? "풍경 끄기" : "풍경 켜기";
    tg.title = on ? "풍경 끄기 — 솔리드 배경으로" : "풍경 켜기 — 마지막 하늘 복원";
    fillIcons($("chipWrap"));
    $("before").setAttribute("aria-hidden", String(S.st !== "cmp"));
    gp.style.setProperty("--split", S.split + "%");
    $("cmpK").setAttribute("aria-valuenow", String(Math.round(S.split)));
    syncCards();
    setTimeout(function () { readout(); caption(); clipAfter(); }, 20);
  }
  function set(key, val) {
    if (key === "bg") { if (val !== "off") S.pal = val; API.scenery.set({ on: val !== "off", mode: S.pal }); }
    if (key === "w") { S.w = val; refreshPins(false); }
    S[key] = val; apply();
  }

  /* mockup strip */
  Array.prototype.forEach.call(doc.querySelectorAll(".mk-seg"), function (g) {
    g.addEventListener("click", function (e) { var b = e.target.closest("button"); if (b) set(g.dataset.ctl, b.dataset.v); });
    g.addEventListener("keydown", function (e) {
      if (e.key !== "ArrowRight" && e.key !== "ArrowLeft") return;
      var bs = Array.prototype.slice.call(g.children), i = bs.findIndex(function (b) { return b.getAttribute("aria-checked") === "true"; });
      i = (i + (e.key === "ArrowRight" ? 1 : -1) + bs.length) % bs.length;
      set(g.dataset.ctl, bs[i].dataset.v); bs[i].focus(); e.preventDefault(); e.stopPropagation();
    });
  });
  $("dragToggle").addEventListener("click", function () { set("st", S.st === "drag" ? "base" : "drag"); });

  /* scope segmented pill (radiogroup, arrows toggle like gal-launch.js) */
  var scopeEl = $("scope");
  scopeEl.addEventListener("click", function (e) { var b = e.target.closest("button"); if (b && b.dataset.v !== S.scope) { S.scope = b.dataset.v; apply(); refreshPins(false); } });
  scopeEl.addEventListener("keydown", function (e) {
    if (["ArrowLeft", "ArrowRight", "ArrowUp", "ArrowDown"].indexOf(e.key) < 0) return;
    e.preventDefault(); e.stopPropagation();
    S.scope = S.scope === "session" ? "global" : "session"; apply(); refreshPins(false);
    scopeEl.querySelector('[data-v="' + S.scope + '"]').focus();
  });

  /* scenery micro-chip */
  function reseed() {
    if (S.bg === "off") return;
    API.scenery.reseed().then(function (res) { S.seed = res.seed; renderScene(true); });
  }
  $("reseed").addEventListener("click", reseed);
  $("sceneToggle").addEventListener("click", function () { set("bg", S.bg === "off" ? S.pal : "off"); });
  var chipWrap = $("chipWrap"), wxBtn = $("wxBtn");
  function pop(open) { chipWrap.classList.toggle("pop", open); wxBtn.setAttribute("aria-expanded", String(open)); }
  wxBtn.addEventListener("click", function (e) { e.stopPropagation(); pop(!chipWrap.classList.contains("pop")); });
  $("wxSw").addEventListener("click", function () {
    var sw = this, on = sw.getAttribute("aria-checked") !== "true";
    API.weather.set({ enabled: on }).then(function () { sw.setAttribute("aria-checked", String(on)); toast(on ? "날씨 배경 동기화를 켰습니다 (목업)" : "날씨 배경 동기화를 껐습니다 (목업)"); });
  });
  $("wxLink").addEventListener("click", function () { pop(false); toast("설정 › 외관 › 날씨 열기 (목업)"); });
  doc.addEventListener("click", function (e) {
    if (!chipWrap.contains(e.target)) pop(false);
    if (form.classList.contains("open") && !form.contains(e.target) && !(webBtn && webBtn.contains(e.target))) closeForm();
  });

  /* before/after split handle */
  var knob = $("cmpK"), dragging = false;
  function splitAt(x) { var r = gp.getBoundingClientRect(); S.split = Math.max(5, Math.min(95, (x - r.left) / r.width * 100)); gp.style.setProperty("--split", S.split + "%"); knob.setAttribute("aria-valuenow", String(Math.round(S.split))); clipAfter(); }
  knob.addEventListener("pointerdown", function (e) { dragging = true; knob.setPointerCapture(e.pointerId); e.preventDefault(); });
  knob.addEventListener("pointermove", function (e) { if (dragging) splitAt(e.clientX); });
  knob.addEventListener("pointerup", function () { dragging = false; });
  knob.addEventListener("pointercancel", function () { dragging = false; });
  knob.addEventListener("keydown", function (e) {
    var d = e.key === "ArrowLeft" ? -3 : e.key === "ArrowRight" ? 3 : 0; if (!d) return;
    e.preventDefault(); S.split = Math.max(5, Math.min(95, S.split + d)); apply();
  });

  /* shortcuts */
  var BG = ["day", "dusk", "night", "off"], W = ["wide", "mid", "narrow"];
  doc.addEventListener("keydown", function (e) {
    if (e.metaKey || e.ctrlKey || e.altKey || /INPUT|TEXTAREA/.test((e.target || {}).tagName || "")) return;
    var k = e.key.toLowerCase();
    if (k >= "1" && k <= "4") set("bg", BG[+k - 1]);
    else if (k === "t") set("theme", S.theme === "dark" ? "light" : "dark");
    else if (k === "w") set("w", W[(W.indexOf(S.w) + 1) % 3]);
    else if (k === "d") set("st", S.st === "drag" ? "base" : "drag");
    else if (k === "c") set("st", S.st === "cmp" ? "base" : "cmp");
    else if (k === "r") reseed();
    else if (k === "escape") { pop(false); if (S.st !== "base") set("st", "base"); }
  });

  /* dock height feeds the chip's "above-dock" placement on medium/narrow panes */
  if (window.ResizeObserver) {
    new ResizeObserver(function () { gp.style.setProperty("--dock-h", dock.offsetHeight + "px"); caption(); clipAfter(); }).observe(dock);
    new ResizeObserver(function () { caption(); clipAfter(); }).observe(gp);
  } else gp.style.setProperty("--dock-h", dock.offsetHeight + "px");
  $("frame").addEventListener("transitionend", function () { caption(); clipAfter(); });
  $("chipWrap").addEventListener("transitionend", clipAfter);

  /* boot */
  fillIcons(doc);
  $("toast").querySelector(".ti").innerHTML = ic("check");
  renderScene(false);
  API.tools().then(function (res) {
    S.tools = res.tools;
    buildDock(); buildBefore(); apply(); refreshPins(false);
  });
})();
