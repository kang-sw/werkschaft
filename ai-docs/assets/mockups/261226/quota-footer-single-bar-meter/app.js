/* Quota footer single-bar meter mockup (261226). Visual mode: all values are
   authored fixtures. Logic mirrors the dashboard:
   - pace (usage.js): delta = round(used - elapsed%), elapsed% = "pace%" here.
   - burn colour (usage.js burnState / plan_usage_burn.go): RED when
     burn * remainingUnits > max(0, 100 - used), GREEN otherwise; neutral when
     no burn or no remaining time.
   - 5h burn (%/h, "hourlyBurnPct") is a proposed field; today only the weekly
     dailyBurnPct exists. */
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
    "5h": { tag: "5h", name: "5시간 창", units: 5, unit: "시간", rate: "%/h", plus: "+1시간", basis: "신규 hourlyBurnPct (제안)" },
    "7d": { tag: "주", name: "주간 창", units: 7, unit: "일", rate: "%/d", plus: "+1일", basis: "dailyBurnPct · 최근 6h" }
  };
  var MINW = 3;        // minimum visible burn-line width at 1x (px)
  var HATCH = 5;       // hatch tile at 1x (px)
  var COMPACT_W = 36;  // proposed stage-1 bar width when the right cell overflows

  var SCN = {
    shot: { label: "스크린샷 현재값", provs: [
      { id: "cl", wins: [{ kind: "7d", used: 46, pace: 92, burn: 56.0 }] },
      { id: "co", wins: [{ kind: "7d", used: 14, pace: 66, burn: null }] },
      { id: "ag", wins: [{ kind: "5h", used: 11, pace: 96, burn: 1.8 }, { kind: "7d", used: 18, pace: 91, burn: 2.3 }] },
      { id: "or", bal: 4.12 }
    ] },
    over: { label: "추세 초과 경고", provs: [
      { id: "cl", wins: [{ kind: "7d", used: 72, pace: 48, burn: 22.0 }] },
      { id: "co", wins: [{ kind: "7d", used: 58, pace: 40, burn: 4.0 }] },
      { id: "ag", wins: [{ kind: "5h", used: 63, pace: 40, burn: 14.0 }, { kind: "7d", used: 41, pace: 52, burn: 9.0 }] },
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

  var state = { theme: "dark", simw: 1280, barw: 68, dual: "same", scn: "shot" };
  var REG = {};

  // ---------- derivations ----------
  function derive(w) {
    var k = KIND[w.kind];
    var u = clamp(w.used), p = clamp(w.pace);
    var rem = (1 - p / 100) * k.units;
    var burn = typeof w.burn === "number" && isFinite(w.burn) ? Math.max(0, w.burn) : null;
    var headroom = Math.max(0, 100 - u);
    var st = (burn === null || !(rem > 0)) ? "" : (burn * rem > headroom ? "over" : "under");
    return {
      k: k, u: u, p: p, rem: rem, burn: burn, headroom: headroom, state: st,
      delta: Math.round(u - p),
      reach: burn === null ? null : u + burn,
      atReset: burn === null ? null : u + burn * rem,
      exhausted: u >= 100
    };
  }
  function remText(d) {
    var m = Math.max(0, Math.round(d.rem * (d.k.units === 5 ? 60 : 1440)));
    if (m < 60) return m + "분";
    if (m < 1440) return Math.floor(m / 60) + "시간 " + (m % 60) + "분";
    return Math.floor(m / 1440) + "일 " + Math.floor((m % 1440) / 60) + "시간";
  }
  function signedPct(n) { return (n > 0 ? "+" : n < 0 ? "−" : "") + Math.abs(n) + "%"; }
  function signedPP(n) { return (n > 0 ? "+" : n < 0 ? "−" : "±") + Math.abs(n) + "%p"; }
  function r1(v) { return (Math.round(v * 10) / 10).toFixed(1); }
  function fmtUsd(v) { return "$" + v.toFixed(2); }
  function burnText(d) { return d.burn === null ? "—" : r1(d.burn) + d.k.rate; }
  function reachText(d) {
    if (d.reach === null) return "—";
    return d.reach > 100 ? Math.round(d.reach) + "% → 100% 상한" : Math.round(d.reach) + "%";
  }
  // usage-icons.js burnTitle "burnBudget": headroom / remaining units.
  function sustainText(d) {
    if (!(d.rem > 0)) return "—";
    var v = d.headroom / d.rem;
    return v >= 100 ? "100" + d.k.rate + " 이상" : r1(v) + d.k.rate;
  }
  function verdict(d) {
    if (d.exhausted) return { cls: "over", t: "한도 소진 — 리셋까지 " + remText(d) + " 대기" };
    if (d.burn === null) return { cls: "neutral", t: "소모율 데이터 없음 — 소모선 생략 (최근 구간 표본 부족)" };
    if (d.burn === 0) return { cls: "neutral", t: "최근 소모 없음 — 소모선 생략" };
    if (!d.state) return { cls: "neutral", t: "리셋 시각 미상 — 판정 생략" };
    var at = Math.round(d.atReset);
    if (d.state === "over") return { cls: "over", t: "리셋 전 소진 예상 (현 속도면 리셋 시점 " + (at >= 100 ? "≥100" : at) + "%)" };
    return { cls: "under", t: "리셋까지 여유 (현 속도면 리셋 시점 약 " + at + "%)" };
  }

  // ---------- meter geometry (integer px at 1x, scaled by s) ----------
  function geom(w, W) {
    var d = derive(w);
    var ux = Math.round(d.u * W / 100), pxx = Math.round(d.p * W / 100);
    var g = { W: W, ux: ux, px: pxx, d: d, hatch: null, burn: null, cap: false };
    if (d.u > d.p && ux > pxx) g.hatch = [pxx, ux];
    if (d.burn !== null && d.burn > 0 && !d.exhausted) {
      var x0 = ux, x1 = Math.round(Math.min(100, d.u + d.burn) * W / 100);
      if (x1 - x0 < MINW) { x1 = Math.min(W, x0 + MINW); x0 = Math.max(0, Math.min(x0, x1 - MINW)); }
      g.burn = [x0, x1];
      g.cap = d.u + d.burn > 100;
    }
    return g;
  }
  function meterHTML(w, W, s) {
    s = s || 1;
    var g = geom(w, W), d = g.d, P = function (v) { return px(v * s); };
    var h = '<span class="qm" style="width:' + P(W) + ";height:" + P(16) + '">';
    h += '<i class="qm-track" style="top:' + P(5) + ";width:" + P(W) + ";height:" + P(7) + ";border-radius:" + P(1.5) + '">';
    if (g.ux > 0) h += '<i class="qm-fill" style="width:' + P(g.ux) + '"></i>';
    if (g.hatch) h += '<i class="qm-hatch" style="left:' + P(g.hatch[0]) + ";width:" + P(g.hatch[1] - g.hatch[0]) + ";background-size:" + P(HATCH) + " " + P(HATCH) + '"></i>';
    h += "</i>";
    h += '<i class="qm-tri" style="left:' + P(g.px - 3) + ";top:" + P(1) + ";width:" + P(6) + ";height:" + P(4) + '"></i>';
    if (g.burn) h += '<i class="qm-burn ' + (d.state || "neutral") + '" style="left:' + P(g.burn[0]) + ";top:" + P(13) + ";width:" + P(g.burn[1] - g.burn[0]) + ";height:" + P(3) + '"></i>';
    if (g.cap) h += '<i class="qm-cap ' + (d.state || "neutral") + '" style="left:' + P(W) + ";top:" + P(12) + ";width:" + P(1) + ";height:" + P(4) + '"></i>';
    return h + "</span>";
  }

  // ---------- anatomy (magnified + layer annotations) ----------
  function anatomyHTML(w, W, s) {
    var g = geom(w, W), d = g.d, k = d.k, SW = W * s;
    var rows = [
      { y: 3 * s, t: "▼ 추세" },
      { y: 8.5 * s, t: g.hatch ? "사용 · 초과" : "사용" },
      { y: 14.5 * s, t: g.burn ? "소모 " + k.plus : "소모 (없음)" }
    ];
    var meterH = 16 * s, top0 = meterH + 6, RH = 15;
    var items = [{ x: g.px * s, t: "▼" + Math.round(d.p) + "%", c: "tri", gy: 4 * s }];
    items.push({ x: g.ux * s, t: Math.round(d.u) + "%", c: "fill", gy: 12 * s });
    if (g.burn) items.push({ x: g.burn[1] * s, t: k.plus + " " + (d.reach > 100 ? "100%↑" : Math.round(d.reach) + "%"), c: d.state || "", gy: 16 * s });
    items.sort(function (a, b) { return a.x - b.x; });
    var rowsEnd = [];
    items.forEach(function (it) {
      var wdt = it.t.length * 6.6 + 4;
      var left = clamp(it.x - wdt / 2, 0, Math.max(0, SW + 18 - wdt));
      var r = 0;
      while (rowsEnd[r] !== undefined && rowsEnd[r] > left - 4) r++;
      rowsEnd[r] = left + wdt;
      it.left = left; it.row = r; it.w = wdt;
    });
    var nRows = Math.max(1, rowsEnd.length);
    // axis labels only where row 0 has room
    [{ x: 0, t: "0" }, { x: SW, t: "100" }].forEach(function (a) {
      var wdt = a.t.length * 6.6 + 2, left = a.x === 0 ? -2 : SW - wdt + 4;
      var clash = items.some(function (it) { return it.row === 0 && left < it.left + it.w + 3 && it.left < left + wdt + 3; });
      if (!clash) items.push({ x: a.x, t: a.t, c: "axis", left: left, row: 0, w: wdt, noGuide: true });
    });
    var H = top0 + nRows * RH;
    var h = '<div class="an"><div class="an-rows" style="height:' + px(H) + '">';
    rows.forEach(function (r) { h += '<span class="an-row" style="top:' + px(r.y) + '">' + r.t + "</span>"; });
    h += '</div><div class="an-stage" style="width:' + px(SW + 22) + ";height:" + px(H) + '">';
    h += meterHTML(w, W, s);
    items.forEach(function (it) {
      var ly = top0 + it.row * RH;
      if (!it.noGuide) h += '<i class="an-guide" style="left:' + px(Math.round(it.x) - 0.5) + ";top:" + px(it.gy + 1) + ";height:" + px(ly - it.gy) + '"></i>';
      h += '<span class="an-lab ' + it.c + '" style="left:' + px(it.left) + ";top:" + px(ly) + '">' + it.t + "</span>";
    });
    return h + "</div></div>";
  }
  function factsHTML(w) {
    var d = derive(w), v = verdict(d), k = d.k;
    var ex = d.u > d.p ? Math.round(d.p) + "% → " + Math.round(d.u) + "% <span class=\"k over\">(" + signedPP(d.delta) + ")</span>" : "없음 <span class=\"k under\">(" + signedPP(d.delta) + ")</span>";
    var h = '<dl class="facts">';
    h += "<dt>사용 / 추세▼</dt><dd>" + Math.round(d.u) + "% / " + Math.round(d.p) + "%</dd>";
    h += "<dt>초과 해치</dt><dd>" + ex + "</dd>";
    h += "<dt>소모율</dt><dd>" + (d.burn === null ? '<span class="k dim">데이터 없음</span>'
      : d.exhausted ? '<span class="dim">' + burnText(d) + ' <span class="k">(소진 — 선 생략)</span></span>'
      : '<span class="' + d.state + '">' + burnText(d) + "</span> → " + k.plus + " " + reachText(d)) + "</dd>";
    h += "<dt>리셋까지</dt><dd>" + remText(d) + (d.burn !== null && d.burn > 0 && !d.exhausted ? ' <span class="k dim">(소모×잔여 ' + r1(d.burn * d.rem) + "%p vs 잔여한도 " + Math.round(d.headroom) + "%p)</span>" : "") + "</dd>";
    h += '<dt>판정</dt><dd class="' + v.cls + '"><span class="k">' + v.t + "</span></dd>";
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
    // natural widths, measured off-screen
    var m = $("#meas");
    m.innerHTML = beforeToggle(sc.provs) + afterToggle(sc.provs, state.barw, "meas", state.dual);
    var t = $$(".usage-toggle", m), wb = Math.round(t[0].getBoundingClientRect().width), wa = Math.round(t[1].getBoundingClientRect().width);
    var dlt = wa - wb;
    $("#w-before").textContent = "핸들 폭 " + wb + "px";
    $("#w-after").textContent = "핸들 폭 " + wa + "px (" + (dlt > 0 ? "+" : dlt < 0 ? "−" : "±") + Math.abs(dlt) + "px)";
    $("#w-after").className = "chip " + (dlt <= 0 ? "ok" : "warn");
    m.innerHTML = "";
  }

  // ---------- gallery ----------
  var GAL = [
    { t: "정상 · 여유 추세 + 고속 소모", s: "스크린샷 Cl 케이스", provs: [{ id: "cl", wins: [{ kind: "7d", used: 46, pace: 92, burn: 56.0 }] }],
      exp: "순수 파랑 0→46%, ▼92%, 소모선 46%→100% 상한(+1일 102%).",
      note: "<b>규칙 대조:</b> 지시 문구는 빨간 소모선이었지만, 합의된 규칙(소모×잔여 &gt; 100−사용)으로는 56.0%/d × 0.56일 = 31.4%p ≤ 잔여 54%p → <b>초록</b>. 리셋(13시간 26분)이 소진보다 먼저 옵니다. 선의 <i>길이</i>가 고속 소모를, <i>색</i>이 리셋 전 소진 여부를 전달합니다." },
    { t: "추세 초과 + 고속 소모 경고", s: "used 72 · pace 48 · 22%/d", provs: [{ id: "cl", wins: [{ kind: "7d", used: 72, pace: 48, burn: 22.0 }] }],
      exp: "순수 파랑 0→48%, 파랑+빨강 해치 48→72%, 빨강 소모선 72→94%." },
    { t: "추세 초과 + 소모 안정화", s: "used 58 · pace 40 · 4%/d", provs: [{ id: "co", wins: [{ kind: "7d", used: 58, pace: 40, burn: 4.0 }] }],
      exp: "빨강 해치 40→58%(과거 초과)와 초록 소모선 58→62%(현재 속도 안정)가 서로 구분됨." },
    { t: "저속 소모 · 극소 구간", s: "스크린샷 Ag 케이스 (5h + 주)", provs: [{ id: "ag", wins: [{ kind: "5h", used: 11, pace: 96, burn: 1.8 }, { kind: "7d", used: 18, pace: 91, burn: 2.3 }] }],
      exp: "1.8%/h · 2.3%/d처럼 1~2px 폭은 최소 " + MINW + "px로 보정되어 사라지지 않음. 5h+주 두 막대가 한 pill에 들어감." },
    { t: "리셋 임박", s: "used 84 · pace 97 · 잔여 5시간 · 12%/d", provs: [{ id: "cl", wins: [{ kind: "7d", used: 84, pace: 97.02, burn: 12.0 }] }],
      exp: "▼이 오른쪽 끝 근처. 12%/d × 0.21일 = 2.5%p ≤ 16%p → 초록 소모선." },
    { t: "100% 도달 / 소모 데이터 없음", s: "엣지 케이스", provs: [{ id: "cl", wins: [{ kind: "7d", used: 100, pace: 70, burn: 18.0 }] }, { id: "co", wins: [{ kind: "7d", used: 35, pace: 20, burn: null }] }],
      exp: "소진: 막대 가득 + 70→100% 해치, 더 그릴 곳이 없어 소모선 생략. 데이터 없음(창 초반·6h 표본 부족): 소모선만 깔끔히 생략, 나머지 층 유지." }
  ];
  function renderGallery() {
    var W = state.barw;
    var h = "";
    GAL.forEach(function (c, ci) {
      h += '<article class="gcard"><div class="gcard-h"><span class="gcard-n">' + (ci + 1) + '</span><span class="gcard-t">' + c.t + '</span><span class="gcard-s">' + c.s + "</span></div>";
      h += '<div class="gcard-row"><span class="lbl">1:1</span><div class="sim flat">' + footer(afterToggle(c.provs, W, "gal" + ci, state.dual), false, false) + "</div></div>";
      c.provs.forEach(function (p) {
        p.wins.forEach(function (w) {
          h += '<div class="an-win"><div class="an-win-h"><span class="hb sm" data-h="' + PROV[p.id].h + '"></span>' + PROV[p.id].name + ' <span class="dim">' + KIND[w.kind].name + ' · 2.5×</span></div>' + anatomyHTML(w, W, 2.5) + factsHTML(w) + "</div>";
        });
      });
      h += '<div class="gexp">기대: ' + c.exp + "</div>";
      if (c.note) h += '<div class="gnote">' + c.note + "</div>";
      h += "</article>";
    });
    $("#gal").innerHTML = h;
  }

  // ---------- sandbox ----------
  var sb = { kind: "7d", used: 58, pace: 40, burn: 4.0, noburn: false, W: 68 };
  function renderSandbox() {
    var k = KIND[sb.kind], bmax = sb.kind === "5h" ? 40 : 100;
    var br = $("#sb-burn");
    br.max = String(bmax);
    if (sb.burn > bmax) sb.burn = bmax;
    br.value = String(sb.burn);
    br.disabled = sb.noburn;
    $("#sb-used-o").textContent = sb.used + "%";
    $("#sb-pace-o").textContent = r1(sb.pace) + "%";
    $("#sb-burn-o").textContent = sb.noburn ? "—" : r1(sb.burn) + k.rate;
    $("#sb-w-o").textContent = sb.W + "px";
    var w = { kind: sb.kind, used: sb.used, pace: sb.pace, burn: sb.noburn ? null : sb.burn };
    var p = { id: "cl", wins: [w] };
    $("#sb-pill").innerHTML = footer(afterToggle([p], sb.W, "sb", "same"), false, false);
    $("#sb-an").innerHTML = '<div class="an-win-h"><span class="hb sm" data-h="claude"></span>Claude <span class="dim">' + k.name + " · 3×</span></div>" + anatomyHTML(w, sb.W, 3) + factsHTML(w);
  }
  function wireSandbox() {
    $$("#sb-kind button").forEach(function (b) {
      b.addEventListener("click", function () {
        sb.kind = b.dataset.v;
        if (sb.kind === "5h" && sb.burn > 40) sb.burn = 12;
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
    var pv = PROV[p.id], d = derive(w), v = verdict(d);
    var h = '<div class="tt-h"><span class="hb sm" data-h="' + pv.h + '"></span>' + pv.name + ' <span class="dim">' + d.k.name + "</span></div>";
    h += '<div class="tt-g"><span>사용</span><span>' + Math.round(d.u) + "%</span>";
    h += "<span>추세 ▼</span><span>" + Math.round(d.p) + '% <span class="' + (d.delta > 0 ? "over" : "under") + '">(' + signedPP(d.delta) + ")</span></span>";
    h += "<span>소모</span><span>" + (d.burn === null ? '<span class="dim">데이터 없음</span>' : '<span class="' + d.state + '">' + burnText(d) + "</span>") + "</span>";
    if (d.burn !== null && d.burn > 0 && !d.exhausted) h += "<span>" + d.k.plus + " 도달</span><span>" + reachText(d) + "</span>";
    h += "<span>리셋까지</span><span>" + remText(d) + "</span></div>";
    h += '<div class="tt-v ' + v.cls + '">' + v.t + "</div>";
    h += '<div class="tt-f">클릭: 상세 팝오버</div>';
    return h;
  }
  function groupTip(p) {
    var pv = PROV[p.id];
    var h = '<div class="tt-h"><span class="hb sm" data-h="' + pv.h + '"></span>' + pv.name + "</div><div class=\"tt-g\">";
    if (p.id === "or") h += "<span>잔고</span><span>" + fmtUsd(p.bal) + "</span><span>일간 지출</span><span class=\"dim\">—</span>";
    else p.wins.forEach(function (w) {
      var d = derive(w);
      h += "<span>" + d.k.tag + "</span><span>" + Math.round(d.u) + "% · ▼" + Math.round(d.p) + "% · " + (d.burn === null ? "소모 —" : '<span class="' + d.state + '">' + burnText(d) + "</span>") + "</span>";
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
        var d = derive(w);
        h += '<div class="qp-win"><div class="qp-top"><span class="qp-k">' + d.k.name + '</span><span class="qp-n">' + Math.round(d.u) + '%</span><span class="qp-d ' + (d.delta > 0 ? "over" : "under") + '">' + signedPP(d.delta) + '</span><span class="qp-r">↻ ' + remText(d) + "</span></div>";
        h += '<div class="qp-meter">' + meterHTML(w, state.barw, 3) + "</div>";
        h += '<dl class="facts"><dt>추세 ▼</dt><dd>' + Math.round(d.p) + '% <span class="k dim">(경과 비율)</span></dd>';
        h += "<dt>소모율</dt><dd>" + (d.burn === null ? '<span class="k dim">데이터 없음</span>' : '<span class="' + d.state + '">' + burnText(d) + '</span> <span class="k dim">' + d.k.basis + "</span>") + "</dd>";
        if (d.burn !== null && d.burn > 0 && !d.exhausted) {
          h += "<dt>" + d.k.plus + " 도달</dt><dd>" + reachText(d) + "</dd>";
          h += "<dt>리셋 시점</dt><dd>약 " + Math.min(999, Math.round(d.atReset)) + '% <span class="k dim">(지속 가능 ' + sustainText(d) + ")</span></dd>";
        }
        var v = verdict(d);
        h += '<dt>판정</dt><dd class="' + v.cls + '"><span class="k">' + v.t + "</span></dd></dl></div>";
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

  // ---------- controls ----------
  function seg(id, key, cb) {
    $$("#" + id + " button").forEach(function (b) {
      b.addEventListener("click", function () {
        var v = b.dataset.v;
        state[key] = /^\d+$/.test(v) ? +v : v;
        $$("#" + id + " button").forEach(function (x) { x.classList.toggle("on", x === b); });
        cb();
      });
    });
  }
  function renderPresets() {
    var h = "";
    Object.keys(SCN).forEach(function (k) { h += '<button type="button" data-v="' + k + '"' + (k === state.scn ? ' class="on"' : "") + ">" + SCN[k].label + "</button>"; });
    $("#presets").innerHTML = h;
    seg("presets", "scn", function () { closePop(); renderHero(); });
  }
  function all() { closePop(); hideTip(); renderHero(); renderGallery(); renderSandbox(); }

  function init() {
    tip = $("#tip"); pop = $("#qpop");
    renderPresets();
    seg("ctl-theme", "theme", function () { document.documentElement.setAttribute("data-theme", state.theme); all(); });
    seg("ctl-simw", "simw", function () { closePop(); renderHero(); });
    seg("ctl-barw", "barw", function () { all(); });
    seg("ctl-dual", "dual", function () { all(); });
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
