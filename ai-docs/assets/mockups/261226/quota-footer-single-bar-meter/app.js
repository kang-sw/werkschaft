/* Quota footer single-bar meter mockup — rev2 (261226). Visual mode: all
   values are authored fixtures. Logic mirrors the dashboard:
   - pace (usage.js): delta = round(used - elapsed%), elapsed% = "pace%" here;
     remaining units = (1 - pace) * window length.
   - burn colour (usage.js burnState / plan_usage_burn.go): RED when
     burn * remainingUnits > max(0, 100 - used), GREEN otherwise; neutral when
     no burn or no remaining time. Equivalent to burn > safeRate where
     safeRate = (100 - used) / remainingUnits (usage-icons.js "burnBudget").
   - 5h burn (%/h, "hourlyBurnPct") is a proposed field; today only the weekly
     dailyBurnPct exists.
   rev2 (owner (7722)=a): the bottom burn bar fills RIGHT-TO-LEFT from the 100%
   wall ([100 - burn, 100]) and a bottom ▲ cursor marks the recommended rate,
   also measured from the right wall. Formula toggle = open item (7723). */
(function () {
  "use strict";

  var $ = function (s, r) { return (r || document).querySelector(s); };
  var $$ = function (s, r) { return Array.prototype.slice.call((r || document).querySelectorAll(s)); };
  function clamp(v, lo, hi) { lo = lo === undefined ? 0 : lo; hi = hi === undefined ? 100 : hi; return Math.max(lo, Math.min(hi, v)); }
  function px(v) { return +v.toFixed(2) + "px"; }

  var PROV = {
    cl: { h: "claude", name: "Claude" },
    co: { h: "codex", name: "Codex" },
    ag: { h: "agy", name: "Antigravity" },
    or: { h: "openrouter", name: "OpenRouter" }
  };
  var KIND = {
    "5h": { tag: "5h", name: "5시간 창", units: 5, unit: "시간", rate: "%/h", plus: "+1시간", basis: "신규 hourlyBurnPct (제안)", mpu: 60 },
    "7d": { tag: "주", name: "주간 창", units: 7, unit: "일", rate: "%/d", plus: "+1일", basis: "dailyBurnPct · 최근 6h", mpu: 1440 }
  };
  var REC_NAME = { safe: "잔여 안전 한도", fixed: "고정 균등 속도" };
  var MINW = 3;        // minimum visible burn-bar width at 1x (px)
  var HATCH = 5;       // hatch tile at 1x (px)
  var COMPACT_W = 36;  // proposed stage-1 bar width when the right cell overflows
  var TRI_DN = '<path d="M0 0H5L2.5 4Z"/>';
  var TRI_UP = '<path d="M2.5 0L5 4H0Z"/>';

  var SCN = {
    shot: { label: "스크린샷 현재값", provs: [
      { id: "cl", wins: [{ kind: "7d", used: 46, pace: 92, burn: 56.0 }] },
      { id: "co", wins: [{ kind: "7d", used: 14, pace: 66, burn: null }] },
      { id: "ag", wins: [{ kind: "5h", used: 11, pace: 96, burn: 1.8 }, { kind: "7d", used: 18, pace: 91, burn: 2.3 }] },
      { id: "or", bal: 4.12 }
    ] },
    high: { label: "고사용 · 2일차 빨강", provs: [
      { id: "cl", wins: [{ kind: "7d", used: 85, pace: 75, burn: 60.0 }] },
      { id: "co", wins: [{ kind: "7d", used: 30, pace: 200 / 7, burn: 20.0 }] },
      { id: "ag", wins: [{ kind: "5h", used: 63, pace: 40, burn: 14.0 }, { kind: "7d", used: 41, pace: 52, burn: 9.0 }] },
      { id: "or", bal: 2.05 }
    ] },
    over: { label: "추세 초과 경고", provs: [
      { id: "cl", wins: [{ kind: "7d", used: 72, pace: 48, burn: 22.0 }] },
      { id: "co", wins: [{ kind: "7d", used: 58, pace: 40, burn: 4.0 }] },
      { id: "ag", wins: [{ kind: "5h", used: 63, pace: 40, burn: 130.0 }, { kind: "7d", used: 41, pace: 52, burn: 9.0 }] },
      { id: "or", bal: 1.37 }
    ] },
    reset: { label: "리셋 임박", provs: [
      { id: "cl", wins: [{ kind: "7d", used: 84, pace: 97.02, burn: 12.0 }] },
      { id: "co", wins: [{ kind: "7d", used: 61, pace: 99, burn: 30.0 }] },
      { id: "ag", wins: [{ kind: "5h", used: 92, pace: 94, burn: 20.0 }, { kind: "7d", used: 77, pace: 96, burn: 8.0 }] },
      { id: "or", bal: 4.12 }
    ] },
    edge: { label: "소진 · 데이터 없음", provs: [
      { id: "cl", wins: [{ kind: "7d", used: 100, pace: 70, burn: 18.0 }] },
      { id: "co", wins: [{ kind: "7d", used: 9, pace: 4, burn: null }] },
      { id: "ag", wins: [{ kind: "5h", used: 0, pace: 2, burn: null }, { kind: "7d", used: 33, pace: 45, burn: 0 }] },
      { id: "or", bal: 0 }
    ] },
    calm: { label: "주 초반 · 여유", provs: [
      { id: "cl", wins: [{ kind: "7d", used: 12, pace: 30, burn: 8.0 }] },
      { id: "co", wins: [{ kind: "7d", used: 6, pace: 30, burn: 3.5 }] },
      { id: "ag", wins: [{ kind: "5h", used: 22, pace: 50, burn: 6.0 }, { kind: "7d", used: 10, pace: 30, burn: 4.0 }] },
      { id: "or", bal: 12.4 }
    ] }
  };

  var state = { theme: "dark", simw: 1280, barw: 56, dual: "same", scn: "shot", dir: "rtl", rec: "safe", thick: 7 };
  var REG = {};

  // ---------- vertical layout inside the 20px meter box (1x px) ----------
  // 1 pad | 4 ▼ | T bar | 1 gap | 3 burn | 4 ▲ | (7 - T) pad  = 20
  function layout() {
    var T = state.thick;
    return { pad: 1, tri: 1, bar: 5, barH: T, gap: 5 + T, burn: 6 + T, up: 9 + T, end: 13 + T, H: 20, stack: 12 + T };
  }

  // ---------- derivations ----------
  function derive(w) {
    var k = KIND[w.kind];
    var u = clamp(w.used), p = clamp(w.pace);
    var rem = (1 - p / 100) * k.units;
    var burn = typeof w.burn === "number" && isFinite(w.burn) ? Math.max(0, w.burn) : null;
    var headroom = Math.max(0, 100 - u);
    var exhausted = u >= 100;
    var st = (burn === null || !(rem > 0)) ? "" : (burn * rem > headroom ? "over" : "under");
    var safe = exhausted ? 0 : (rem > 0 ? headroom / rem : null);
    var fixed = 100 / k.units;
    var rec = state.rec === "fixed" ? fixed : safe;
    var live = burn !== null && burn > 0 && !exhausted;
    var cross = live && rec !== null && burn > rec;
    return {
      k: k, u: u, p: p, rem: rem, burn: burn, headroom: headroom, state: st, exhausted: exhausted,
      delta: Math.round(u - p), live: live,
      reach: burn === null ? null : u + burn,
      after1: burn === null ? null : 100 - u - burn,
      atReset: burn === null ? null : u + burn * rem,
      tte: live ? headroom / burn : null,
      safe: safe, fixed: fixed, rec: rec, cross: cross,
      mismatch: state.rec === "fixed" && live && !!st && cross !== (st === "over")
    };
  }
  function durText(units, k) {
    var m = Math.max(0, Math.round(units * k.mpu));
    if (m < 60) return m + "분";
    if (m < 1440) return Math.floor(m / 60) + "시간 " + (m % 60) + "분";
    return Math.floor(m / 1440) + "일 " + Math.floor((m % 1440) / 60) + "시간";
  }
  function remText(d) { return durText(d.rem, d.k); }
  function signedPct(n) { return (n > 0 ? "+" : n < 0 ? "−" : "") + Math.abs(n) + "%"; }
  function signedPP(n) { return (n > 0 ? "+" : n < 0 ? "−" : "±") + Math.abs(n) + "%p"; }
  function r1(v) { return (Math.round(v * 10) / 10).toFixed(1); }
  function fmtUsd(v) { return "$" + v.toFixed(2); }
  function burnText(d) { return d.burn === null ? "—" : r1(d.burn) + d.k.rate; }
  function recShort(d) { return d.rec === null ? "—" : d.rec >= 100 ? "100+" + d.k.rate : r1(d.rec) + d.k.rate; }
  function upPos(d) {
    if (d.rec === null) return null;
    return state.dir === "rtl" ? 100 - Math.min(100, d.rec) : Math.min(100, d.u + d.rec);
  }
  function recText(d) {
    if (d.rec === null) return '<span class="dim">— (리셋 시각 미상 · ▲ 생략)</span>';
    var t = d.rec >= 100 ? "100" + d.k.rate + " 이상" : r1(d.rec) + d.k.rate;
    var where = d.exhausted && state.rec === "safe" ? "▲ 우측 100% 고정" : d.rec >= 100 && state.dir === "rtl" ? "▲ 좌측 0% 고정" : "▲ " + r1(upPos(d)) + "% 위치";
    var raw = state.rec === "safe" && d.rec > 100 ? " · 계산값 " + r1(d.rec) : "";
    return t + ' <span class="k dim">(' + REC_NAME[state.rec] + raw + " · " + where + ")</span>";
  }
  function after1Text(d) {
    if (!d.live) return '<span class="dim">—</span>';
    var v = d.after1;
    if (v >= 0) return '<span class="under">잔여 ' + r1(v) + "%p</span>" + ' <span class="k dim">(가운데 빈칸)</span>';
    return r1(d.u + d.burn) + '% <span class="k dim">→ ' + r1(-v) + "%p 초과 · " + (state.dir === "rtl" ? "두 막대 겹침" : "100% 상한에서 잘림") + "</span>";
  }
  function atResetText(d) {
    if (!d.live) return '<span class="dim">—</span>';
    if (!(d.rem > 0)) return '<span class="dim">—</span>';
    if (d.atReset >= 100) return '<span class="over">≥100%</span> <span class="k dim">(' + durText(d.tte, d.k) + " 후 소진)</span>";
    return '<span class="under">약 ' + Math.round(d.atReset) + "%</span>";
  }
  function crossText(d) {
    if (!d.live || d.rec === null) return null;
    var bEdge = state.dir === "rtl" ? 100 - Math.min(100, d.burn) : Math.min(100, d.u + d.burn);
    var side = state.dir === "rtl" ? "좌단" : "우단";
    var s = "소모 " + side + " " + r1(bEdge) + "% vs ▲ " + r1(upPos(d)) + "% → ";
    return s + (d.cross ? '<span class="k over">▲ 넘음</span>' : '<span class="k under">▲ 안쪽</span>');
  }
  function verdict(d) {
    if (d.exhausted) return { cls: "over", t: "한도 소진 — 리셋까지 " + remText(d) + " 대기" };
    if (d.burn === null) return { cls: "neutral", t: "소모율 데이터 없음 — 소모 바 생략 (최근 구간 표본 부족)" };
    if (d.burn === 0) return { cls: "neutral", t: "최근 소모 없음 — 소모 바 생략" };
    if (!d.state) return { cls: "neutral", t: "리셋 시각 미상 — 판정 생략" };
    var sym = state.rec === "safe";
    if (d.state === "over") return { cls: "over", t: (sym ? "소모 바가 ▲ 왼쪽으로 넘어감 — " : "") + "리셋 전 소진 예상 (현 속도면 " + durText(d.tte, d.k) + " 후 100%, 리셋까지 " + remText(d) + ")" };
    return { cls: "under", t: (sym ? "소모 바가 ▲에 못 미침 — " : "") + "리셋까지 여유 (리셋 시점 약 " + Math.round(d.atReset) + "%)" };
  }
  function mismatchText(d) {
    return "▲(" + REC_NAME.fixed + ") " + (d.cross ? "넘음" : "안쪽") + " ↔ 색은 " + (d.state === "over" ? "빨강" : "초록") + " — 고정 균등은 남은 시간을 반영하지 않아 교차와 색이 어긋남";
  }

  // ---------- meter geometry (integer px at 1x, scaled by s) ----------
  function geom(w, W) {
    var d = derive(w), L = layout(), rtl = state.dir === "rtl";
    var ux = Math.round(d.u * W / 100), pb = Math.round(d.p * W / 100);
    var g = { W: W, L: L, rtl: rtl, ux: ux, pb: pb, tcol: clamp(pb, 0, W - 1), d: d, hatch: null, burn: null, capL: false, capR: false, ucol: null };
    if (d.u > d.p && ux > pb) g.hatch = [pb, ux];
    if (d.live) {
      var x0, x1;
      if (rtl) {
        x1 = W; x0 = Math.round(Math.max(0, 100 - d.burn) * W / 100);
        if (x1 - x0 < MINW) x0 = W - MINW;
        g.capL = d.burn > 100;
      } else {
        x0 = ux; x1 = Math.round(Math.min(100, d.u + d.burn) * W / 100);
        if (x1 - x0 < MINW) { x1 = Math.min(W, x0 + MINW); x0 = Math.max(0, Math.min(x0, x1 - MINW)); }
        g.capR = d.u + d.burn > 100;
      }
      g.burn = [x0, x1];
    }
    var up = upPos(d);
    if (up !== null) { g.up = up; g.ucol = clamp(Math.round(up * W / 100), 0, W - 1); }
    return g;
  }
  // Triangle cursors: 5x4 px near-equilateral, tip centred on pixel column `col`.
  function triSVG(cls, col, top, s, path) {
    return '<svg class="' + cls + '" viewBox="0 0 5 4" aria-hidden="true" style="left:' + px((col - 2) * s) + ";top:" + px(top * s) + ";width:" + px(5 * s) + ";height:" + px(4 * s) + '">' + path + "</svg>";
  }
  function meterHTML(w, W, s) {
    s = s || 1;
    var g = geom(w, W), d = g.d, L = g.L, P = function (v) { return px(v * s); };
    var h = '<span class="qm ' + (g.rtl ? "rtl" : "ltr") + '" style="width:' + P(W) + ";height:" + P(L.H) + '">';
    h += '<i class="qm-track" style="top:' + P(L.bar) + ";width:" + P(W) + ";height:" + P(L.barH) + ";border-radius:" + P(1.5) + '">';
    if (g.ux > 0) h += '<i class="qm-fill" style="width:' + P(g.ux) + '"></i>';
    if (g.hatch) h += '<i class="qm-hatch" style="left:' + P(g.hatch[0]) + ";width:" + P(g.hatch[1] - g.hatch[0]) + ";background-size:" + P(HATCH) + " " + P(HATCH) + '"></i>';
    h += "</i>";
    h += triSVG("qm-tri", g.tcol, L.tri, s, TRI_DN);
    if (g.burn) {
      var rad = g.rtl ? (g.capL ? "0" : P(1) + " 0 0 " + P(1)) : (g.capR ? "0" : "0 " + P(1) + " " + P(1) + " 0");
      h += '<i class="qm-burn ' + (d.state || "neutral") + '" style="left:' + P(g.burn[0]) + ";top:" + P(L.burn) + ";width:" + P(g.burn[1] - g.burn[0]) + ";height:" + P(3) + ";border-radius:" + rad + '"></i>';
    }
    if (g.capL) h += '<i class="qm-cap ' + (d.state || "neutral") + '" style="left:' + P(-1) + ";top:" + P(L.gap) + ";width:" + P(1) + ";height:" + P(4) + '"></i>';
    if (g.capR) h += '<i class="qm-cap ' + (d.state || "neutral") + '" style="left:' + P(W) + ";top:" + P(L.gap) + ";width:" + P(1) + ";height:" + P(4) + '"></i>';
    if (g.ucol !== null) h += triSVG("qm-up" + (d.mismatch ? " mis" : ""), g.ucol, L.up, s, TRI_UP);
    return h + "</span>";
  }

  // ---------- anatomy (magnified + layer annotations) ----------
  function tw(t) { var n = 0; for (var i = 0; i < t.length; i++) n += t.charCodeAt(i) < 0x2000 ? 6.5 : 10.5; return n + 4; }
  function anatomyHTML(w, W, s) {
    var g = geom(w, W), d = g.d, k = d.k, L = g.L, SW = W * s;
    var rows = [
      { y: (L.tri + 2) * s, t: "▼ 추세 · 4px" },
      { y: (L.bar + L.barH / 2) * s, t: (g.hatch ? "사용+초과" : "사용") + " · " + L.barH + "px" },
      { y: (L.burn + 1.5) * s, t: (g.burn ? "소모 " + (g.rtl ? "←" : "→") : "소모 없음") + " · 3px" },
      { y: (L.up + 2) * s, t: g.ucol !== null ? "▲ 권장 · 4px" : "▲ 없음" }
    ];
    rows.forEach(function (r, i) { r.ly = i ? Math.max(r.y, rows[i - 1].ly + 12) : r.y; });
    var drift = (rows[3].ly - rows[3].y) / 2;
    rows.forEach(function (r) { r.ly -= drift; });
    var meterH = L.H * s, top0 = meterH + 6, RH = 15;
    var items = [{ x: (g.tcol + 0.5) * s, t: "▼" + Math.round(d.p) + "%", c: "tri", gy: (L.tri + 4) * s }];
    items.push({ x: g.ux * s, t: Math.round(d.u) + "%", c: "fill", gy: (L.bar + L.barH) * s });
    if (g.burn) {
      if (g.rtl) items.push({ x: g.burn[0] * s, t: "←" + (d.burn > 100 ? "100+" : r1(d.burn)) + k.rate, c: d.state || "", gy: (L.burn + 3) * s });
      else items.push({ x: g.burn[1] * s, t: k.plus + " " + (d.reach > 100 ? "100%↑" : Math.round(d.reach) + "%"), c: d.state || "", gy: (L.burn + 3) * s });
    }
    if (g.ucol !== null) items.push({ x: (g.ucol + 0.5) * s, t: "▲" + recShort(d), c: "up", gy: (L.up + 4) * s });
    items.sort(function (a, b) { return a.x - b.x; });
    var rowsEnd = [], maxW = SW + 22;
    items.forEach(function (it) {
      var wdt = tw(it.t);
      var left = clamp(it.x - wdt / 2, -4, Math.max(0, maxW - wdt));
      var r = 0;
      while (rowsEnd[r] !== undefined && rowsEnd[r] > left - 4) r++;
      rowsEnd[r] = left + wdt;
      it.left = left; it.row = r; it.w = wdt;
    });
    var nRows = Math.max(1, rowsEnd.length);
    [{ x: 0, t: "0" }, { x: SW, t: "100" }].forEach(function (a) {
      var wdt = tw(a.t) - 2, left = a.x === 0 ? -2 : SW - wdt + 4;
      var clash = items.some(function (it) { return it.row === 0 && left < it.left + it.w + 3 && it.left < left + wdt + 3; });
      if (!clash) items.push({ x: a.x, t: a.t, c: "axis", left: left, row: 0, w: wdt, noGuide: true });
    });
    // span: headroom after +1 unit (RTL: gap/overlap between bars; LTR: burn end..100)
    var span = null;
    if (g.burn && d.after1 !== null) {
      var gap = d.after1;
      if (g.rtl) {
        var a = g.ux * s, b = g.burn[0] * s;
        span = { l: Math.min(a, b), r: Math.max(a, b), c: gap >= 0 ? "gap" : "ovl",
          t: gap >= 0 ? k.plus + " 후 잔여 " + r1(gap) + "%p" : k.plus + " 후 " + r1(-gap) + "%p 초과 · 겹침" };
      } else if (gap > 0) {
        span = { l: g.burn[1] * s, r: SW, c: "gap", t: k.plus + " 후 잔여 " + r1(gap) + "%p" };
      } else {
        span = { l: SW, r: SW, c: "clip", t: "100% 상한에서 " + r1(-gap) + "%p 잘림" };
      }
    }
    var spanY = top0 + nRows * RH + 4;
    var H = spanY + (span ? 26 : 0);
    var h = '<div class="an"><div class="an-rows" style="height:' + px(H) + '"><svg class="an-lead" width="86" height="' + Math.ceil(H) + '" aria-hidden="true">';
    rows.forEach(function (r) { h += '<path d="M72 ' + r1(r.ly) + " L80 " + r1(r.ly) + " L86 " + r1(r.y) + '"/>'; });
    h += "</svg>";
    rows.forEach(function (r) { h += '<span class="an-row" style="top:' + px(r.ly) + '">' + r.t + "</span>"; });
    h += '</div><div class="an-stage" style="width:' + px(SW + 26) + ";height:" + px(H) + '">';
    items.forEach(function (it) {
      if (it.noGuide) return;
      var ly = top0 + it.row * RH;
      h += '<i class="an-guide ' + it.c + '" style="left:' + px(Math.round(it.x) - 0.5) + ";top:" + px(it.gy + 1) + ";height:" + px(ly - it.gy) + '"></i>';
    });
    h += meterHTML(w, W, s);
    items.forEach(function (it) {
      h += '<span class="an-lab ' + it.c + '" style="left:' + px(it.left) + ";top:" + px(top0 + it.row * RH) + '">' + it.t + "</span>";
    });
    if (span) {
      var sw = Math.max(0, span.r - span.l), lw = tw(span.t);
      var ll = clamp(span.l + sw / 2 - lw / 2, -4, Math.max(0, SW + 22 - lw));
      if (sw > 0) h += '<i class="an-span ' + span.c + '" style="left:' + px(span.l) + ";top:" + px(spanY) + ";width:" + px(sw) + '"></i>';
      h += '<span class="an-lab span ' + span.c + '" style="left:' + px(ll) + ";top:" + px(spanY + 7) + '">' + span.t + "</span>";
    }
    return h + "</div></div>";
  }
  function stackText() {
    var L = layout(), tail = L.H - L.end;
    return "세로 " + L.H + "px = 여백 1 · ▼ 4 · 막대 " + L.barH + " · 간격 1 · 소모 3 · ▲ 4" + (tail ? " · 여백 " + tail : "");
  }
  function factsHTML(w) {
    var d = derive(w), v = verdict(d), k = d.k;
    var hatch = d.u > d.p ? '<span class="k over">해치 ' + Math.round(d.p) + "→" + Math.round(d.u) + "%</span>" : '<span class="k under">해치 없음</span>';
    var h = '<dl class="facts">';
    h += "<dt>현재 사용량</dt><dd>" + Math.round(d.u) + "%</dd>";
    h += "<dt>권장 추세 ▼</dt><dd>" + r1(d.p) + "% · 편차 " + signedPP(d.delta) + " " + hatch + "</dd>";
    h += "<dt>현재 소모 속도</dt><dd>" + (d.burn === null ? '<span class="k dim">데이터 없음</span>'
      : d.exhausted ? '<span class="dim">' + burnText(d) + ' <span class="k">(소진 — 바 생략)</span></span>'
      : '<span class="' + (d.state || "dim") + '">' + burnText(d) + "</span>") + "</dd>";
    h += "<dt>권장 소모 속도 ▲</dt><dd>" + recText(d) + "</dd>";
    var cx = crossText(d);
    if (cx) h += "<dt>▲ 교차</dt><dd>" + cx + "</dd>";
    h += "<dt>" + k.plus + " 후</dt><dd>" + after1Text(d) + "</dd>";
    h += "<dt>리셋 시점 예상</dt><dd>" + atResetText(d) + "</dd>";
    h += "<dt>리셋까지</dt><dd>" + remText(d) + ' <span class="k dim">(' + r1(d.rem) + k.unit + ")</span></dd>";
    h += '<dt>판정</dt><dd class="' + v.cls + '"><span class="k">' + v.t + "</span></dd>";
    if (d.mismatch) h += '<dt>주의</dt><dd class="warn"><span class="k">' + mismatchText(d) + "</span></dd>";
    return h + "</dl>";
  }

  // ---------- footer pieces ----------
  var MINI = '<span class="usage-mini"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4.5 16.5a8 8 0 1 1 15 0"/><path d="M12 13.5l3.5-4"/><circle cx="12" cy="14" r="1.6"/></svg></span>';
  var BOT_LEFT =
    '<button type="button" class="bot-btn" title="홈"><svg class="i" viewBox="0 0 24 24" aria-hidden="true"><path d="M3 10.5 12 3l9 7.5"/><path d="M5.5 9v11.5h13V9"/></svg><span class="bot-lbl">홈</span></button>' +
    '<button type="button" class="bot-btn" title="메모"><svg class="i" viewBox="0 0 24 24" aria-hidden="true"><path d="M16 3H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2V8Z"/><path d="M15 3v4a2 2 0 0 0 2 2h4"/></svg><span class="bot-lbl">메모</span><span class="memo-badge">3</span></button>' +
    '<button type="button" class="bot-btn" title="Werkschaft 설정"><svg class="i" viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="3"/><path d="M12 2.5v3M12 18.5v3M2.5 12h3M18.5 12h3M5.3 5.3l2.1 2.1M16.6 16.6l2.1 2.1M5.3 18.7l2.1-2.1M16.6 7.4l2.1-2.1"/></svg><span class="bot-lbl">Werkschaft 설정</span></button>' +
    '<button type="button" class="bot-btn" title="UI 설정"><svg class="i" viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="3"/><path d="M12 2.5v3M12 18.5v3M2.5 12h3M18.5 12h3M5.3 5.3l2.1 2.1M16.6 16.6l2.1 2.1M5.3 18.7l2.1-2.1M16.6 7.4l2.1-2.1"/></svg><span class="bot-lbl">UI 설정</span></button>';
  var BOT_RIGHT =
    '<a class="d-ins-entry" title="인사이트 열기"><svg class="i" viewBox="0 0 16 16" aria-hidden="true"><path d="M2.5 13.5h11M4.5 11V7.5M8 11V3.5M11.5 11V6"/></svg></a>' +
    '<span class="lk-trigger" title="잠금"><svg class="i" viewBox="0 0 24 24" aria-hidden="true"><rect x="3" y="11" width="18" height="11" rx="2"/><path d="M7 11V7a5 5 0 0 1 10 0v4"/></svg>' +
    '<span class="lk-chip"><svg class="i" viewBox="0 0 24 24" aria-hidden="true"><rect x="2.5" y="4" width="19" height="12.5" rx="2"/><path d="M8 21h8M12 16.5V21"/></svg>1</span>' +
    '<span class="lk-chip"><svg class="i" viewBox="0 0 24 24" aria-hidden="true"><rect x="3" y="3.5" width="18" height="7" rx="2"/><rect x="3" y="13.5" width="18" height="7" rx="2"/></svg>0</span></span>';

  function beforeToggle(provs) {
    var h = '<button type="button" class="usage-toggle" aria-label="Plan usage" title="Plan usage">' + MINI;
    provs.forEach(function (p) {
      var pv = PROV[p.id];
      h += '<span class="usage-harness" title="' + pv.name + '"><span class="usage-mark"><span class="hb sm" data-h="' + pv.h + '"></span></span><span class="usage-columns">';
      if (p.id === "or") {
        h += '<span class="usage-column"><span class="usage-current"><span class="usage-key">잔고</span><span class="usage-number">' + fmtUsd(p.bal) + "</span></span></span>";
      } else {
        p.wins.forEach(function (w) {
          var d = derive(w);
          h += '<span class="usage-column"><span class="usage-current"><span class="usage-key">' + d.k.tag + '</span><span class="usage-number">' + Math.round(d.u) + '<span class="usage-percent">%</span></span></span>';
          h += '<span class="usage-pace' + (d.delta > 0 ? " over" : d.delta < 0 ? " under" : "") + '">' + signedPct(d.delta) + "</span>";
          if (w.kind === "7d" && d.burn !== null) h += '<span class="usage-burn ' + d.state + '"><span class="usage-burn-v">' + r1(d.burn) + "%/d</span></span>";
          h += "</span>";
        });
      }
      h += "</span></span>";
    });
    return h + "</button>";
  }
  function groupHTML(p, W, key, dual) {
    REG[key] = p;
    var pv = PROV[p.id];
    var h = '<span class="qh" tabindex="0" role="button" aria-haspopup="dialog" aria-expanded="false" data-key="' + key + '" aria-label="' + pv.name + ' 사용량 상세">';
    h += '<span class="usage-mark"><span class="hb sm" data-h="' + pv.h + '"></span></span>';
    if (p.id === "or") {
      h += '<span class="qor"><span class="usage-key">잔고</span><span class="usage-number">' + fmtUsd(p.bal) + "</span></span>";
    } else {
      p.wins.forEach(function (w, i) {
        var bw = p.wins.length > 1 && dual === "shrink" ? Math.round(W * 0.7) : W;
        h += '<span class="qw" data-key="' + key + '" data-wi="' + i + '"><span class="qtag">' + KIND[w.kind].tag + "</span>" + meterHTML(w, bw, 1) + "</span>";
      });
    }
    return h + "</span>";
  }
  function afterToggle(provs, W, prefix, dual) {
    var h = '<div class="usage-toggle q-after" role="group" aria-label="Plan usage">' + MINI;
    provs.forEach(function (p, i) { h += groupHTML(p, W, prefix + "-" + p.id + "-" + i, dual); });
    return h + "</div>";
  }
  function footer(inner, withStage, chrome) {
    return (withStage ? '<div class="sim-stage" aria-hidden="true"></div>' : "") +
      '<footer class="shell-bottom" aria-label="Status bar">' +
      '<div class="bot-left">' + (chrome ? BOT_LEFT : "") + '</div><div class="bot-center"></div>' +
      '<div class="bot-right">' + inner + (chrome ? BOT_RIGHT : "") + "</div></footer>";
  }
  function overRight(sim) {
    // Same test as rail.js botOver: flex-end content spills to the left, which
    // scrollWidth does not count, so compare the handle box against the cell.
    var r = sim.querySelector(".bot-right");
    if (r.scrollWidth > r.clientWidth + 1) return true;
    var rb = r.getBoundingClientRect(), t = r.querySelector(".usage-toggle");
    if (!t) return false;
    var tb = t.getBoundingClientRect();
    return tb.width > 0 && (tb.left < rb.left - 0.5 || tb.right > rb.right + 0.5);
  }

  // ---------- hero ----------
  var STAGE_B = ["전체 표시", "1단계 · 소모율 숨김", "2단계 · 아이콘만"];
  var STAGE_A = ["전체 표시", "1단계 · 막대 " + COMPACT_W + "px 축소 (제안)", "2단계 · 아이콘만"];
  // Measured vertical stack of the live After pill, relative to the 26px footer top.
  function measureStack(sim) {
    var f = sim.querySelector(".shell-bottom"), t = sim.querySelector(".usage-toggle"), q = sim.querySelector(".qm");
    if (!f || !t || !q || !q.getBoundingClientRect().width) return null;
    var fr = f.getBoundingClientRect();
    function y(el) { if (!el) return null; var r = el.getBoundingClientRect(); return [+(r.top - fr.top).toFixed(2), +(r.bottom - fr.top).toFixed(2)]; }
    var out = { footer: +fr.height.toFixed(2), toggle: y(t), meter: y(q), tri: y(sim.querySelector(".qm-tri")), bar: y(sim.querySelector(".qm-track")), burn: y(sim.querySelector(".qm-burn")), up: y(sim.querySelector(".qm-up")) };
    out.integer = ["toggle", "meter", "tri", "bar", "burn", "up"].every(function (k) { return !out[k] || (out[k][0] % 1 === 0 && out[k][1] % 1 === 0); });
    return out;
  }
  function stackChip(m) {
    if (!m) return "실측 불가 (아이콘만 단계)";
    function f(n, v) { return v ? n + " " + v[0] + "–" + v[1] : ""; }
    return ["푸터 " + m.footer + "px", f("핸들", m.toggle), f("▼", m.tri), f("막대", m.bar), f("소모", m.burn), f("▲", m.up)].filter(Boolean).join(" · ") + (m.integer ? " · 정수 px ✓" : " · 소수 px ✗");
  }
  function renderHero() {
    var sc = SCN[state.scn];
    var sb = $("#sim-before"), sa = $("#sim-after");
    [sb, sa].forEach(function (s) { s.style.setProperty("--simw", state.simw + "px"); });
    sb.innerHTML = footer(beforeToggle(sc.provs), true, true);
    var bar = sb.querySelector(".shell-bottom"), stB = 0;
    if (overRight(sb)) { bar.classList.add("bu-base"); stB = 1; if (overRight(sb)) { bar.classList.add("bu"); stB = 2; } }
    var stA = 0;
    sa.innerHTML = footer(afterToggle(sc.provs, state.barw, "after", state.dual), true, true);
    if (overRight(sa)) {
      stA = 1;
      sa.innerHTML = footer(afterToggle(sc.provs, COMPACT_W, "after", state.dual), true, true);
      if (overRight(sa)) { sa.querySelector(".shell-bottom").classList.add("bu"); stA = 2; }
    }
    $("#st-before").textContent = STAGE_B[stB];
    $("#st-before").className = "chip" + (stB ? " warn" : "");
    $("#st-after").textContent = STAGE_A[stA];
    $("#st-after").className = "chip" + (stA ? " warn" : "");
    var aw = Math.round(sa.getBoundingClientRect().width);
    $("#simw-lbl").textContent = "적용 폭 " + aw + "px" + (aw < state.simw ? " (요청 " + state.simw + "px · 화면 한계)" : "");
    var m = measureStack(sa);
    $("#st-stack").textContent = stackChip(m);
    $("#st-stack").className = "chip " + (m && m.integer ? "ok" : "warn");
    $("#st-stack").dataset.measure = JSON.stringify(m);
    $("#stack-txt").textContent = stackText();
    // natural widths, measured off-screen
    var mh = $("#meas");
    mh.innerHTML = beforeToggle(sc.provs) + afterToggle(sc.provs, state.barw, "meas", state.dual);
    var t = $$(".usage-toggle", mh), wb = Math.round(t[0].getBoundingClientRect().width), wa = Math.round(t[1].getBoundingClientRect().width);
    var dlt = wa - wb;
    $("#w-before").textContent = "핸들 폭 " + wb + "px";
    $("#w-after").textContent = "핸들 폭 " + wa + "px (" + (dlt > 0 ? "+" : dlt < 0 ? "−" : "±") + Math.abs(dlt) + "px)";
    $("#w-after").className = "chip " + (dlt <= 0 ? "ok" : "warn");
    $("#w-after").dataset.w = String(wa); $("#w-before").dataset.w = String(wb);
    mh.innerHTML = "";
  }

  // ---------- gallery ----------
  var GAL = [
    { t: "스크린샷 Cl · 초록 (겹침)", s: "used 46 · ▼92 · 56%/d · 잔여 0.56일", provs: [{ id: "cl", wins: [{ kind: "7d", used: 46, pace: 92, burn: 56.0 }] }],
      exp: "파랑 0→46%, 소모 바 44→100%(우→좌)로 파랑과 2%p 겹침. ▲은 3.6%(안전 한도 96.4%/d) — 소모 바 좌단 44%가 ▲에 한참 못 미쳐 초록.",
      note: "<b>대칭 규칙:</b> 위 막대가 ▼ 오른쪽으로 넘으면 추세 초과(빨강 해치), 아래 막대가 ▲ 왼쪽으로 넘으면 안전 한도 초과(빨강 소모 바). 56%/d는 빠르지만 리셋(13시간 26분)이 먼저 와서 ▲이 왼쪽 끝 근처 — 그래서 <b>초록</b>." },
    { t: "고사용 · 비클리핑 빨강", s: "used 85 · ▼75 · 60%/d · 잔여 1.75일", provs: [{ id: "cl", wins: [{ kind: "7d", used: 85, pace: 75, burn: 60.0 }] }],
      exp: "해치 75→85%, 소모 바 40→100% 전 길이가 잘림 없이 표시(rev1은 85→100% 15%p 토막). 파랑 40→85%와 겹치고 ▲91.4%(8.6%/d)를 훨씬 넘어 빨강." },
    { t: "2일차 · 넓은 빈칸인데 빨강", s: "used 30 · ▼28.6 · 20%/d · 잔여 5.0일", provs: [{ id: "co", wins: [{ kind: "7d", used: 30, pace: 200 / 7, burn: 20.0 }] }],
      exp: "가운데 빈칸 30→80%(+1일 후 잔여 50%p)는 넓지만, 소모 바 좌단 80%가 ▲86%(14.0%/d) 왼쪽으로 넘어감 → 빨강.",
      note: "<b>왜 빨강인가:</b> 빈칸은 <i>+1일</i> 뒤 여유, ▲은 <i>리셋까지 남은 5일</i> 전체를 나눠 쓴 속도입니다. 20%/d × 5일 = 100%p &gt; 잔여 70%p. 스크린샷 Cl(1번)과 정확히 반대 상황." },
    { t: "추세 초과 + 소모 안정화", s: "used 58 · ▼40 · 4%/d · 잔여 4.2일", provs: [{ id: "co", wins: [{ kind: "7d", used: 58, pace: 40, burn: 4.0 }] }],
      exp: "빨강 해치 40→58%(과거 초과)와 초록 소모 바 96→100%(최소 3px 보정, ▲90%에 못 미침)가 서로 구분됨." },
    { t: "저속 소모 · Ag 5h + 주", s: "스크린샷 Ag 케이스", provs: [{ id: "ag", wins: [{ kind: "5h", used: 11, pace: 96, burn: 1.8 }, { kind: "7d", used: 18, pace: 91, burn: 2.3 }] }],
      exp: "1.8%/h · 2.3%/d는 우측 100% 벽에 붙은 최소 " + MINW + "px. 안전 한도가 100%/단위 이상이라 ▲은 좌측 0%에 고정(고정 균등이면 80% · 85.7%)." },
    { t: "100% 소진 / 소모 데이터 없음", s: "엣지 케이스", provs: [{ id: "cl", wins: [{ kind: "7d", used: 100, pace: 70, burn: 18.0 }] }, { id: "co", wins: [{ kind: "7d", used: 35, pace: 20, burn: null }] }],
      exp: "소진: 막대 가득 + 70→100% 해치, 소모 바 생략, 안전 한도 0 → ▲ 우측 100% 고정. 데이터 없음: 소모 바만 생략, ▲(11.6%/d → 88.4%)은 유지." }
  ];
  function renderGallery() {
    var W = state.barw;
    var h = "";
    GAL.forEach(function (c, ci) {
      h += '<article class="gcard" data-card="' + (ci + 1) + '"><div class="gcard-h"><span class="gcard-n">' + (ci + 1) + '</span><span class="gcard-t">' + c.t + '</span><span class="gcard-s">' + c.s + "</span></div>";
      h += '<div class="gcard-row"><span class="lbl">1:1</span><div class="sim flat">' + footer(afterToggle(c.provs, W, "gal" + ci, state.dual), false, false) + "</div></div>";
      c.provs.forEach(function (p) {
        p.wins.forEach(function (w) {
          h += '<div class="an-win"><div class="an-win-h"><span class="hb sm" data-h="' + PROV[p.id].h + '"></span>' + PROV[p.id].name + ' <span class="dim">' + KIND[w.kind].name + " · 2.5×</span></div>" + '<div class="an-stack">' + stackText() + "</div>" + anatomyHTML(w, W, 2.5) + factsHTML(w) + "</div>";
        });
      });
      h += '<div class="gexp">기대 (' + (state.dir === "rtl" ? "우→좌" : "rev1 비교") + " · ▲ " + REC_NAME[state.rec] + "): " + c.exp + "</div>";
      if (c.note) h += '<div class="gnote">' + c.note + "</div>";
      h += "</article>";
    });
    $("#gal").innerHTML = h;
  }

  // ---------- sandbox ----------
  var sb = { kind: "7d", used: 30, pace: 28.6, burn: 20.0, noburn: false, W: 56 };
  function renderSandbox() {
    var k = KIND[sb.kind];
    var br = $("#sb-burn");
    br.value = String(sb.burn);
    br.disabled = sb.noburn;
    $("#sb-used-o").textContent = sb.used + "%";
    $("#sb-pace-o").textContent = r1(sb.pace) + "%";
    $("#sb-burn-o").textContent = sb.noburn ? "—" : r1(sb.burn) + k.rate;
    $("#sb-w-o").textContent = sb.W + "px";
    var w = { kind: sb.kind, used: sb.used, pace: sb.pace, burn: sb.noburn ? null : sb.burn };
    var d = derive(w);
    $("#sb-meta").textContent = "리셋까지 " + remText(d) + " (" + r1(d.rem) + k.unit + ") · 안전 한도 " + (d.safe === null ? "—" : r1(d.safe) + k.rate) + " · 균등 " + r1(d.fixed) + k.rate;
    var p = { id: "cl", wins: [w] };
    $("#sb-pill").innerHTML = footer(afterToggle([p], sb.W, "sb", "same"), false, false);
    $("#sb-an").innerHTML = '<div class="an-win-h"><span class="hb sm" data-h="claude"></span>Claude <span class="dim">' + k.name + " · 3×</span></div>" + '<div class="an-stack">' + stackText() + "</div>" + anatomyHTML(w, sb.W, 3) + factsHTML(w);
  }
  function wireSandbox() {
    $$("#sb-kind button").forEach(function (b) {
      b.addEventListener("click", function () {
        sb.kind = b.dataset.v;
        $$("#sb-kind button").forEach(function (x) { x.classList.toggle("on", x === b); });
        renderSandbox();
      });
    });
    [["#sb-used", "used"], ["#sb-pace", "pace"], ["#sb-burn", "burn"], ["#sb-w", "W"]].forEach(function (f) {
      $(f[0]).addEventListener("input", function (e) { sb[f[1]] = parseFloat(e.target.value); renderSandbox(); });
    });
    $("#sb-noburn").addEventListener("change", function (e) { sb.noburn = e.target.checked; renderSandbox(); });
  }

  // ---------- tooltip ----------
  var tip = null, tipFor = null;
  function winTip(p, w) {
    var pv = PROV[p.id], d = derive(w), v = verdict(d), k = d.k;
    var h = '<div class="tt-h"><span class="hb sm" data-h="' + pv.h + '"></span>' + pv.name + ' <span class="dim">' + k.name + "</span></div>";
    h += '<div class="tt-g"><span>현재 사용량</span><span>' + Math.round(d.u) + "%</span>";
    h += "<span>권장 추세 ▼</span><span>" + Math.round(d.p) + '% <span class="' + (d.delta > 0 ? "over" : "under") + '">(편차 ' + signedPP(d.delta) + ")</span></span>";
    h += "<span>현재 소모 속도</span><span>" + (d.burn === null ? '<span class="dim">데이터 없음</span>' : '<span class="' + (d.state || "dim") + '">' + burnText(d) + "</span>") + "</span>";
    h += "<span>권장 소모 속도 ▲</span><span>" + recShort(d) + ' <span class="dim">' + REC_NAME[state.rec] + "</span></span>";
    h += "<span>" + k.plus + " 후</span><span>" + after1Text(d) + "</span>";
    h += "<span>리셋 시점 예상</span><span>" + atResetText(d) + "</span>";
    h += "<span>리셋까지</span><span>" + remText(d) + "</span></div>";
    h += '<div class="tt-v ' + v.cls + '">' + v.t + "</div>";
    if (d.mismatch) h += '<div class="tt-v warn">' + mismatchText(d) + "</div>";
    h += '<div class="tt-f">클릭: 상세 팝오버</div>';
    return h;
  }
  function groupTip(p) {
    var pv = PROV[p.id];
    var h = '<div class="tt-h"><span class="hb sm" data-h="' + pv.h + '"></span>' + pv.name + "</div><div class=\"tt-g\">";
    if (p.id === "or") h += "<span>잔고</span><span>" + fmtUsd(p.bal) + "</span><span>일간 지출</span><span class=\"dim\">—</span>";
    else p.wins.forEach(function (w) {
      var d = derive(w);
      h += "<span>" + d.k.tag + "</span><span>" + Math.round(d.u) + "% · ▼" + Math.round(d.p) + "% · " + (d.burn === null ? "소모 —" : '<span class="' + (d.state || "dim") + '">' + burnText(d) + "</span>") + " · ▲" + recShort(d) + "</span>";
    });
    return h + '</div><div class="tt-f">막대에 올리면 창별 상세 · 클릭: 팝오버</div>';
  }
  function showTip(target, html) {
    tip.innerHTML = html; tip.hidden = false;
    var r = target.getBoundingClientRect(), tr = tip.getBoundingClientRect();
    var top = r.top - tr.height - 8;
    if (top < 6) top = r.bottom + 8;
    var left = clamp(r.left + r.width / 2 - tr.width / 2, 6, window.innerWidth - tr.width - 6);
    tip.style.left = px(left); tip.style.top = px(top);
  }
  function hideTip() { tip.hidden = true; tipFor = null; }
  function tipTarget(el) {
    if (!el || !el.closest) return null;
    return el.closest(".q-after .qw") || el.closest(".q-after .qh");
  }
  function onOver(e) {
    var t = tipTarget(e.target);
    if (!t || t === tipFor) return;
    if (!pop.hidden && popFor && popFor.contains(t)) return;
    tipFor = t;
    var p = REG[t.dataset.key];
    if (!p) return;
    showTip(t, t.classList.contains("qw") ? winTip(p, p.wins[+t.dataset.wi]) : groupTip(p));
  }
  function onOut(e) {
    if (!tipFor) return;
    var to = tipTarget(e.relatedTarget);
    if (to === tipFor) return;
    if (to) { onOver({ target: e.relatedTarget }); return; }
    hideTip();
  }

  // ---------- popover ----------
  var pop = null, popFor = null;
  function popHTML(p) {
    var pv = PROV[p.id];
    var h = '<div class="qp-hd"><span class="hb" data-h="' + pv.h + '"></span><span class="qp-t">' + pv.name + '</span><span class="dim">사용량</span><span class="qp-sp"></span><button type="button" class="qp-x" aria-label="닫기">✕</button></div><div class="qp-body">';
    if (p.id === "or") {
      h += '<div class="qp-win"><div class="qp-top"><span class="qp-k">잔고</span><span class="qp-n">' + fmtUsd(p.bal) + '</span></div><dl class="facts"><dt>일간 지출</dt><dd class="dim">—</dd><dt>표시 방식</dt><dd><span class="k">크레딧형 — 막대 대신 금액 유지</span></dd></dl></div>';
    } else {
      p.wins.forEach(function (w) {
        var d = derive(w), k = d.k;
        h += '<div class="qp-win"><div class="qp-top"><span class="qp-k">' + k.name + '</span><span class="qp-n">' + Math.round(d.u) + '%</span><span class="qp-d ' + (d.delta > 0 ? "over" : "under") + '">' + signedPP(d.delta) + '</span><span class="qp-r">↻ ' + remText(d) + "</span></div>";
        h += '<div class="qp-meter">' + meterHTML(w, state.barw, 3) + "</div>";
        h += '<dl class="facts"><dt>현재 사용량</dt><dd>' + Math.round(d.u) + "%</dd>";
        h += "<dt>권장 추세 ▼</dt><dd>" + Math.round(d.p) + "% · 편차 " + signedPP(d.delta) + "</dd>";
        h += "<dt>현재 소모 속도</dt><dd>" + (d.burn === null ? '<span class="k dim">데이터 없음</span>' : '<span class="' + (d.state || "dim") + '">' + burnText(d) + '</span> <span class="k dim">' + k.basis + "</span>") + "</dd>";
        h += "<dt>권장 소모 속도 ▲</dt><dd>" + recText(d) + "</dd>";
        h += "<dt>" + k.plus + " 후</dt><dd>" + after1Text(d) + "</dd>";
        h += "<dt>리셋 시점 예상</dt><dd>" + atResetText(d) + "</dd>";
        h += "<dt>리셋까지</dt><dd>" + remText(d) + "</dd>";
        var v = verdict(d);
        h += '<dt>판정</dt><dd class="' + v.cls + '"><span class="k">' + v.t + "</span></dd>";
        if (d.mismatch) h += '<dt>주의</dt><dd class="warn"><span class="k">' + mismatchText(d) + "</span></dd>";
        h += "</dl></div>";
      });
    }
    return h + '</div><div class="qp-ft"><span>전체 차트 열기 →</span></div>';
  }
  function placePop() {
    if (!popFor) return;
    var r = popFor.getBoundingClientRect(), pr = pop.getBoundingClientRect();
    var top = r.top - pr.height - 8;
    if (top < 6) top = r.bottom + 8;
    top = clamp(top, 6, Math.max(6, window.innerHeight - pr.height - 6));
    var left = clamp(r.right - pr.width, 8, window.innerWidth - pr.width - 8);
    pop.style.left = px(left); pop.style.top = px(top);
  }
  function openPop(qh) {
    if (popFor === qh) { closePop(); return; }
    closePop();
    var p = REG[qh.dataset.key]; if (!p) return;
    hideTip();
    pop.innerHTML = popHTML(p); pop.hidden = false; popFor = qh;
    pop.setAttribute("aria-label", PROV[p.id].name + " 사용량");
    qh.setAttribute("aria-expanded", "true");
    placePop();
  }
  function closePop() {
    if (popFor) popFor.setAttribute("aria-expanded", "false");
    popFor = null; pop.hidden = true;
  }

  // ---------- controls (segmented groups keyed by data-key, kept in sync) ----------
  function all() { closePop(); hideTip(); renderHero(); renderGallery(); renderSandbox(); }
  var ON = {
    theme: function () { document.documentElement.setAttribute("data-theme", state.theme); all(); },
    simw: function () { closePop(); renderHero(); },
    scn: function () { closePop(); renderHero(); },
    barw: all, dual: all, dir: all, rec: all, thick: all
  };
  function syncSegs(key) {
    $$('.seg[data-key="' + key + '"] button').forEach(function (b) { b.classList.toggle("on", b.dataset.v === String(state[key])); });
  }
  function wireSegs() {
    $$(".seg[data-key]").forEach(function (grp) {
      var key = grp.dataset.key;
      $$("button", grp).forEach(function (b) {
        b.addEventListener("click", function () {
          var v = b.dataset.v;
          state[key] = /^\d+$/.test(v) ? +v : v;
          syncSegs(key);
          ON[key]();
        });
      });
    });
    Object.keys(ON).forEach(syncSegs);
  }
  function renderPresets() {
    var h = "";
    Object.keys(SCN).forEach(function (k) { h += '<button type="button" data-v="' + k + '">' + SCN[k].label + "</button>"; });
    $("#presets").innerHTML = h;
  }

  function init() {
    tip = $("#tip"); pop = $("#qpop");
    renderPresets();
    wireSegs();
    wireSandbox();
    document.addEventListener("pointerover", onOver);
    document.addEventListener("pointerout", onOut);
    document.addEventListener("focusin", function (e) { var t = tipTarget(e.target); if (t) onOver({ target: t }); });
    document.addEventListener("focusout", function () { hideTip(); });
    document.addEventListener("click", function (e) {
      var x = e.target.closest && e.target.closest(".qp-x");
      if (x) { var f = popFor; closePop(); if (f) f.focus(); return; }
      var qh = e.target.closest && e.target.closest(".q-after .qh");
      if (qh) { openPop(qh); return; }
      if (!pop.hidden && !pop.contains(e.target)) closePop();
    });
    document.addEventListener("keydown", function (e) {
      if (e.key === "Escape") { var f = popFor; closePop(); hideTip(); if (f) f.focus(); }
      if ((e.key === "Enter" || e.key === " ") && e.target.classList && e.target.classList.contains("qh")) { e.preventDefault(); openPop(e.target); }
    });
    window.addEventListener("scroll", function () { placePop(); if (tipFor) hideTip(); }, { passive: true });
    var rt = 0, lastW = window.innerWidth;
    window.addEventListener("resize", function () {
      if (window.innerWidth === lastW) return;
      lastW = window.innerWidth;
      clearTimeout(rt); rt = setTimeout(function () { closePop(); renderHero(); }, 60);
    });
    all();
  }
  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", init); else init();
})();
