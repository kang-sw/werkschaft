/* Quota footer single-bar meter mockup — rev3 (261226). Visual mode: all
   values are authored fixtures. Logic mirrors the dashboard:
   - pace (usage.js): delta = round(used - elapsed%), elapsed% = "pace%" here;
     remaining units = (1 - pace) * window length.
   - burn colour (usage.js burnState / plan_usage_burn.go): RED when
     burn * remainingUnits > max(0, 100 - used), GREEN otherwise; neutral when
     no burn or no remaining time. Equivalent to burn > safeRate where
     safeRate = (100 - used) / remainingUnits (usage-icons.js "burnBudget").
   - 5h burn (%/h, "hourlyBurnPct") is a proposed field; today only the weekly
     dailyBurnPct exists.
   Settled: (7714)=b bar-only footer, (7719)=a 56px, (7722)=a right-to-left
   burn from the 100% wall, (7723)=a ▲ = (100 - used) / remaining.
   rev3: the burn band is drawn INSIDE the bottom B px of the main bar
   (default 9px bar / 3px band = 1/3) instead of a separate row, and the slice
   where it overlaps the usage fill — [max(0, 100 - burn), used] whenever
   used + burn > 100 — is the "encroachment" (침식). Four colour modes:
     A  band calm green, only the encroached slice turns crimson (default)
     B  whole band flips red the moment used + burn > 100
     C  colour from ▲ (burn > safe rate → amber), slice crimson when both.
     D  RPM gradient: green → yellow → red laid out in FULL-TRACK coordinates
        (distance b from the 100% wall; green < 0.65T, yellow by 0.95T, red
        >= T) and clipped to the band span, so a small burn stays green.
        Redline T = ▲ safe rate (default) or 100 - used (main-bar end). */
(function () {
  "use strict";

  var $ = function (s, r) { return (r || document).querySelector(s); };
  var $$ = function (s, r) { return Array.prototype.slice.call((r || document).querySelectorAll(s)); };
  function clamp(v, lo, hi) { lo = lo === undefined ? 0 : lo; hi = hi === undefined ? 100 : hi; return Math.max(lo, Math.min(hi, v)); }
  function px(v) { return +v.toFixed(3) + "px"; }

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
  var MODE_NAME = { a: "A 침식 구간만 빨강", b: "B 침식 시 전체 빨강", c: "C ▲ 초과 + 침식 강조", d: "D RPM 그래디언트" };
  var COLOR_NAME = { ok: "초록", warn: "호박", yel: "노랑", fail: "빨강", neutral: "회색" };
  var TXT_CLS = { ok: "under", warn: "warn", yel: "warn", fail: "over", neutral: "dim" };
  var ZONE_NAME = { ok: "초록 구역", yel: "노랑 구역 · 임계 접근", fail: "빨강 구역 · 임계 넘음", neutral: "회색 · 임계 미상" };
  var RPM_T_NAME = { safe: "▲ 임계점", main: "메인 바 끝" };
  var MINW = 3;        // minimum visible burn-band width at 1x (px)
  var HATCH = 5;       // hatch tile at 1x (px)
  var COMPACT_W = 36;  // proposed stage-1 bar width when the right cell overflows
  var TRI_DN = '<path d="M0 0H5L2.5 4Z"/>';
  var TRI_UP = '<path d="M2.5 0L5 4H0Z"/>';
  var DIMS = {
    barH: { label: "메인 바 높이", min: 6, max: 12, presets: [7, 8, 9, 10, 12], def: 9 },
    bandH: { label: "아래쪽 채움 높이", min: 2, max: 6, presets: [2, 3, 4, 5], def: 3 }
  };

  var SCN = {
    bite: { label: "침식 쇼케이스", provs: [
      { id: "cl", wins: [{ kind: "7d", used: 65, pace: 400 / 7, burn: 50.0 }] },
      { id: "co", wins: [{ kind: "7d", used: 70, pace: 650 / 7, burn: 40.0 }] },
      { id: "ag", wins: [{ kind: "5h", used: 48, pace: 60, burn: 30.0 }, { kind: "7d", used: 30, pace: 200 / 7, burn: 20.0 }] },
      { id: "or", bal: 4.12 }
    ] },
    shot: { label: "스크린샷 현재값", provs: [
      { id: "cl", wins: [{ kind: "7d", used: 46, pace: 92, burn: 56.0 }] },
      { id: "co", wins: [{ kind: "7d", used: 14, pace: 66, burn: null }] },
      { id: "ag", wins: [{ kind: "5h", used: 11, pace: 96, burn: 1.8 }, { kind: "7d", used: 18, pace: 91, burn: 2.3 }] },
      { id: "or", bal: 4.12 }
    ] },
    high: { label: "고사용 · 2일차", provs: [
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

  var state = {
    theme: "dark", simw: 1280, barw: 56, dual: "same", scn: "bite", rec: "safe",
    layer: "embed", mode: "a", barH: 9, bandH: 3, alpha: 55, fillc: "blue", upsafe: "show", rpmT: "safe"
  };
  var REG = {};

  function opts(o) { o = o || {}; return { layer: o.layer || state.layer, mode: o.mode || state.mode }; }

  // ---------- vertical layout inside the 20px meter box (1x px) ----------
  // embed (rev3): pad | 4 ▼ | H bar (bottom B = burn band) | 4 ▲ | pad, bar centred
  // row   (rev2): 1 pad | 4 ▼ | 7 bar | 1 gap | 3 burn | 4 ▲  (fixed, comparison)
  function bandEff() { return Math.min(state.bandH, state.barH); }
  function layout(layer) {
    if ((layer || state.layer) === "row") {
      return { layer: "row", pad: 1, tri: 1, bar: 5, barH: 7, gap: 12, band: 13, bandH: 3, up: 16, end: 20, H: 20, stack: 19 };
    }
    var H = state.barH, B = bandEff(), pad = Math.floor((12 - H) / 2);
    return { layer: "embed", pad: pad, tri: pad, bar: pad + 4, barH: H, band: pad + 4 + H - B, bandH: B, up: pad + 4 + H, end: pad + 8 + H, H: 20, stack: 8 + H };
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
      enc: live ? u + burn - 100 : null,
      after1: burn === null ? null : 100 - u - burn,
      atReset: burn === null ? null : u + burn * rem,
      tte: live ? headroom / burn : null,
      safe: safe, fixed: fixed, rec: rec, cross: cross,
      mismatch: state.rec === "fixed" && live && !!st && cross !== (st === "over")
    };
  }
  // Band colouring per encroachment mode. calm = band over the empty track,
  // bite = encroached slice over the usage fill (null when not touching).
  function paint(d, mode) {
    if (!d.live) return null;
    var enc = d.enc > 0;
    if (mode === "d") {
      var T = rpmT(d);
      if (T === null) return { enc: enc, calm: "neutral", bite: enc ? "neutral" : null, rpm: false };
      return { enc: enc, calm: "rpm", bite: enc ? "rpm" : null, rpm: true, T: T, zone: rpmZone(d) };
    }
    if (mode === "b") return enc ? { enc: true, calm: "fail", bite: "fail" } : { enc: false, calm: "ok", bite: null };
    if (mode === "c") {
      var c = d.rec === null ? "neutral" : d.cross ? "warn" : "ok";
      return { enc: enc, calm: c, bite: enc ? (c === "warn" ? "fail" : c) : null };
    }
    return { enc: enc, calm: "ok", bite: enc ? "fail" : null };
  }
  // RPM redline T (in %-of-track measured leftwards from the 100% wall).
  function rpmT(d) { return state.rpmT === "main" ? 100 - d.u : d.rec; }
  function rpmZone(d) {
    var T = rpmT(d), b = Math.min(100, d.burn);
    if (T === null) return "neutral";
    if (T <= 0) return "fail";
    if (T >= 100) return "ok";
    if (b >= T) return "fail";
    return b >= 0.65 * T ? "yel" : "ok";
  }
  // Full-track gradient, left-to-right track %: red [0, 100-T], yellow at
  // 100-0.95T, green from 100-0.65T to the right wall.
  function rpmStops(T) {
    if (T <= 0) return [["red", 0], ["red", 100]];
    if (T >= 100) return [["ok", 0], ["ok", 100]];
    function p(f) { return +(100 - f * T).toFixed(2); }
    return [["red", 0], ["red", p(1)], ["yel", p(0.95)], ["ok", p(0.65)], ["ok", 100]];
  }
  function rpmGrad(T) {
    return "linear-gradient(to right, " + rpmStops(T).map(function (s) { return "var(--rpm-" + s[0] + ") " + s[1] + "%"; }).join(", ") + ")";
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
  function upHidden(d) { return state.upsafe === "hide" && d.rec !== null && d.rec >= 100; }
  function upPos(d) { return d.rec === null ? null : 100 - Math.min(100, d.rec); }
  function recText(d) {
    if (d.rec === null) return '<span class="dim">— (리셋 시각 미상 · ▲ 생략)</span>';
    var t = d.rec >= 100 ? "100" + d.k.rate + " 이상" : r1(d.rec) + d.k.rate;
    var where = d.exhausted && state.rec === "safe" ? "▲ 우측 100% 고정" : d.rec >= 100 ? (upHidden(d) ? "여유 구간 · ▲ 숨김" : "▲ 좌측 0% 고정") : "▲ " + r1(upPos(d)) + "% 위치";
    var raw = state.rec === "safe" && d.rec > 100 ? " · 계산값 " + r1(d.rec) : "";
    return t + ' <span class="k dim">(' + REC_NAME[state.rec] + raw + " · " + where + ")</span>";
  }
  function after1Text(d) {
    if (!d.live) return '<span class="dim">—</span>';
    var v = d.after1;
    if (v >= 0) return '<span class="under">잔여 ' + r1(v) + "%p</span>" + ' <span class="k dim">(사용 끝과 띠 사이 빈칸)</span>';
    return r1(d.u + d.burn) + '% <span class="k dim">→ ' + r1(-v) + "%p 초과 · 침식</span>";
  }
  function encText(d) {
    if (!d.live) return '<span class="dim">—</span>';
    if (d.enc > 0) return '<span class="over">침식 ' + r1(d.enc) + '%p</span> <span class="k dim">(조각 ' + r1(Math.max(0, 100 - d.burn)) + "→" + r1(d.u) + "%)</span>";
    if (d.enc === 0) return '<span class="warn">맞닿음</span> <span class="k dim">(used + 소모 = 100%)</span>';
    return '<span class="under">닿기까지 ' + r1(-d.enc) + "%p</span>";
  }
  function paintText(d, mode) {
    var p = paint(d, mode);
    if (!p) return '<span class="k dim">띠 없음</span>';
    if (mode === "d") {
      var T = rpmT(d), z = rpmZone(d);
      return '<span class="k ' + TXT_CLS[z] + '">RPM ' + ZONE_NAME[z] + '</span> <span class="k dim">(띠 ' + r1(Math.min(100, d.burn)) + "%p vs " + RPM_T_NAME[state.rpmT] + " T " + (T === null ? "—" : T >= 100 ? "100+" : r1(Math.max(0, T))) + "%p)</span>";
    }
    var s = '<span class="k ' + TXT_CLS[p.calm] + '">' + COLOR_NAME[p.calm] + " 띠</span>";
    if (p.bite) s += ' <span class="k">+</span> <span class="k ' + TXT_CLS[p.bite] + '">' + (p.bite === "fail" ? "진홍" : COLOR_NAME[p.bite]) + " 조각 " + r1(d.enc) + "%p</span>";
    return s;
  }
  function atResetText(d) {
    if (!d.live) return '<span class="dim">—</span>';
    if (!(d.rem > 0)) return '<span class="dim">—</span>';
    if (d.atReset >= 100) return '<span class="over">≥100%</span> <span class="k dim">(' + durText(d.tte, d.k) + " 후 소진)</span>";
    return '<span class="under">약 ' + Math.round(d.atReset) + "%</span>";
  }
  function crossText(d) {
    if (!d.live || d.rec === null) return null;
    var s = "띠 좌단 " + r1(100 - Math.min(100, d.burn)) + "% vs ▲ " + r1(upPos(d)) + "% → ";
    return s + (d.cross ? '<span class="k over">▲ 넘음</span>' : '<span class="k under">▲ 안쪽</span>');
  }
  function verdict(d) {
    if (d.exhausted) return { cls: "over", t: "한도 소진 — 리셋까지 " + remText(d) + " 대기" };
    if (d.burn === null) return { cls: "neutral", t: "소모율 데이터 없음 — 띠 생략 (최근 구간 표본 부족)" };
    if (d.burn === 0) return { cls: "neutral", t: "최근 소모 없음 — 띠 생략" };
    if (!d.state) return { cls: "neutral", t: "리셋 시각 미상 — 판정 생략" };
    if (d.state === "over") return { cls: "over", t: "리셋 전 소진 예상 (현 속도면 " + durText(d.tte, d.k) + " 후 100%, 리셋까지 " + remText(d) + ")" };
    return { cls: "under", t: "리셋까지 여유 (리셋 시점 약 " + Math.round(d.atReset) + "%)" };
  }
  function mismatchText(d) {
    return "▲(" + REC_NAME.fixed + ") " + (d.cross ? "넘음" : "안쪽") + " ↔ 판정 " + (d.state === "over" ? "소진" : "여유") + " — 고정 균등은 남은 시간을 반영하지 않아 어긋남";
  }

  // ---------- meter geometry (integer px at 1x, scaled by s) ----------
  function geom(w, W, o) {
    o = opts(o);
    var d = derive(w), L = layout(o.layer), emb = L.layer === "embed";
    var ux = Math.round(d.u * W / 100), pb = Math.round(d.p * W / 100);
    var g = { W: W, L: L, o: o, ux: ux, pb: pb, tcol: clamp(pb, 0, W - 1), d: d, hatch: null,
      x0: null, band: null, bite: null, calm: null, cap: false, paint: null, ucol: null, fill: "" };
    if (state.fillc === "level") g.fill = d.u >= 85 ? "lv-fail" : d.u >= 60 ? "lv-warn" : "lv-ok";
    if (d.u > d.p && ux > pb) g.hatch = [pb, ux];
    if (d.live) {
      var p = paint(d, o.mode), x0 = Math.round(Math.max(0, 100 - d.burn) * W / 100);
      if (W - x0 < MINW) x0 = W - MINW;
      g.x0 = x0;
      g.paint = p;
      if (p.enc) {
        // encroaching: the slice [x0, ux] bites the usage fill; keep >= 1px
        if (ux >= 1 && x0 > ux - 1) x0 = ux - 1;
        if (ux > x0) g.bite = [x0, ux];
        if (W > Math.max(ux, x0)) g.calm = [Math.max(ux, x0), W];
      } else {
        // not touching: in the embedded band, never paint calm over the fill
        if (emb) x0 = Math.max(x0, ux);
        if (W > x0) g.calm = [x0, W];
      }
      if (g.bite || g.calm) g.band = [x0, W];
      g.cap = d.burn > 100 && !!g.band;
    }
    var up = upPos(d);
    if (up !== null && !upHidden(d)) { g.up = up; g.ucol = clamp(Math.round(up * W / 100), 0, W - 1); }
    return g;
  }
  // Triangle cursors: 5x4 px near-equilateral, tip centred on pixel column `col`.
  function triSVG(cls, col, top, s, path) {
    return '<svg class="' + cls + '" viewBox="0 0 5 4" aria-hidden="true" style="left:' + px((col - 2) * s) + ";top:" + px(top * s) + ";width:" + px(5 * s) + ";height:" + px(4 * s) + '">' + path + "</svg>";
  }
  function bandHTML(g, s) {
    if (!g.band) return "";
    var L = g.L, emb = L.layer === "embed", P = function (v) { return px(v * s); };
    var vpos = emb ? "bottom:0;height:" + P(L.bandH) : "top:" + P(L.band) + ";height:" + P(L.bandH);
    var first = g.bite ? "bite" : "calm", h = "";
    function rad(which) { return emb || g.cap || which !== first ? "" : ";border-radius:" + P(1) + " 0 0 " + P(1); }
    // RPM: each segment shows the same full-track gradient, offset by its own
    // left edge, so the band is a clip window onto the track-anchored ramp.
    function rpm(left) {
      if (!g.paint.rpm) return "";
      return ";background-image:" + rpmGrad(g.paint.T) + ";background-size:" + P(g.W) + " 100%;background-position:" + P(-left) + " 0;background-repeat:no-repeat";
    }
    var dt = g.paint.rpm ? ' data-t="' + r1(g.paint.T) + '" data-zone="' + g.paint.zone + '"' : "";
    if (g.bite) {
      var sep = emb && L.bandH >= 3 ? " sep" : "";
      h += '<i class="qm-bite ' + g.paint.bite + sep + '"' + dt + ' style="left:' + P(g.bite[0]) + ";width:" + P(g.bite[1] - g.bite[0]) + ";" + vpos + rad("bite") + rpm(g.bite[0]) + '"></i>';
    }
    if (g.calm) h += '<i class="qm-band ' + g.paint.calm + '"' + dt + ' style="right:0;width:' + P(g.calm[1] - g.calm[0]) + ";" + vpos + rad("calm") + rpm(g.calm[0]) + '"></i>';
    return h;
  }
  function meterHTML(w, W, s, o) {
    s = s || 1;
    var g = geom(w, W, o), d = g.d, L = g.L, emb = L.layer === "embed", P = function (v) { return px(v * s); };
    var h = '<span class="qm ' + L.layer + '" style="width:' + P(W) + ";height:" + P(L.H) + '">';
    h += '<i class="qm-track' + (g.fill ? " " + g.fill : "") + '" style="top:' + P(L.bar) + ";width:" + P(W) + ";height:" + P(L.barH) + ";border-radius:" + P(L.barH >= 10 ? 2 : 1.5) + '">';
    if (g.ux > 0) h += '<i class="qm-fill" style="width:' + P(g.ux) + '"></i>';
    if (g.hatch) h += '<i class="qm-hatch" style="left:' + P(g.hatch[0]) + ";width:" + P(g.hatch[1] - g.hatch[0]) + ";background-size:" + P(HATCH) + " " + P(HATCH) + '"></i>';
    if (emb) h += bandHTML(g, s);
    h += "</i>";
    h += triSVG("qm-tri", g.tcol, L.tri, s, TRI_DN);
    if (!emb) h += bandHTML(g, s);
    if (g.cap) {
      var ct = emb ? L.band : L.gap, ch = emb ? L.bandH : 4;
      h += '<i class="qm-cap ' + (g.paint.rpm ? g.paint.zone : g.paint.bite || g.paint.calm) + '" style="left:' + P(-1) + ";top:" + P(ct) + ";width:" + P(1) + ";height:" + P(ch) + '"></i>';
    }
    if (g.ucol !== null) h += triSVG("qm-up" + (d.mismatch ? " mis" : ""), g.ucol, L.up, s, TRI_UP);
    return h + "</span>";
  }

  // ---------- anatomy (magnified + layer annotations) ----------
  var RW = 124; // left label column width
  function tw(t) { var n = 0; for (var i = 0; i < t.length; i++) n += t.charCodeAt(i) < 0x2000 ? 6.5 : 10.5; return n + 4; }
  function anatomyHTML(w, W, s, o) {
    var g = geom(w, W, o), d = g.d, k = d.k, L = g.L, SW = W * s, emb = L.layer === "embed";
    var uname = g.hatch ? "사용+초과" : "사용";
    var rows = [{ y: (L.tri + 2) * s, t: "▼ 추세 · 4px" }];
    if (emb) {
      rows.push({ y: (L.bar + (L.barH - L.bandH) / 2) * s, t: uname + " · 바 " + L.barH + "px" });
      rows.push({ y: (L.band + L.bandH / 2) * s, t: (g.band ? "└ 하단 소모 ←" : "└ 소모 없음") + " · " + L.bandH + "px" });
    } else {
      rows.push({ y: (L.bar + L.barH / 2) * s, t: uname + " · " + L.barH + "px" });
      rows.push({ y: (L.band + L.bandH / 2) * s, t: (g.band ? "소모 ← 별도 행" : "소모 없음") + " · " + L.bandH + "px" });
    }
    rows.push({ y: (L.up + 2) * s, t: g.ucol !== null ? "▲ 권장 · 4px" : "▲ 없음" });
    rows.forEach(function (r, i) { r.ly = i ? Math.max(r.y, rows[i - 1].ly + 13) : r.y; });
    var drift = (rows[3].ly - rows[3].y) / 2;
    rows.forEach(function (r) { r.ly -= drift; });
    var minLy = rows[0].ly - 6, shift = minLy < 0 ? -minLy : 0;
    var meterH = L.H * s, top0 = meterH + 6, RH = 15;
    var items = [{ x: (g.tcol + 0.5) * s, t: "▼" + Math.round(d.p) + "%", c: "tri", gy: (L.tri + 4) * s }];
    items.push({ x: g.ux * s, t: Math.round(d.u) + "%", c: "fill", gy: (L.bar + L.barH) * s });
    if (g.band) {
      var bc = g.paint.rpm ? g.paint.zone : g.paint.bite || g.paint.calm;
      items.push({ x: g.band[0] * s, t: "←" + (d.burn > 100 ? "100+" : r1(d.burn)) + k.rate, c: TXT_CLS[bc], gy: (L.band + L.bandH) * s });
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
    // span: +1 unit headroom (gap between fill end and band) or encroachment
    var span = null;
    if (g.band && d.after1 !== null) {
      var gap = d.after1, a = g.ux * s, b = g.band[0] * s;
      span = { l: Math.min(a, b), r: Math.max(a, b), c: gap >= 0 ? "gap" : "bite",
        t: gap >= 0 ? k.plus + " 후 잔여 " + r1(gap) + "%p" : "침식 " + r1(-gap) + "%p (" + k.plus + " 후 초과)" };
    }
    var spanY = top0 + nRows * RH + 4;
    var H = spanY + (span ? 26 : 0);
    var h = '<div class="an" style="padding-top:' + px(shift) + '"><div class="an-rows" style="width:' + RW + "px;height:" + px(H) + '"><svg class="an-lead" width="' + RW + '" height="' + Math.ceil(H) + '" aria-hidden="true">';
    rows.forEach(function (r) { h += '<path d="M' + (RW - 14) + " " + r1(r.ly) + " L" + (RW - 6) + " " + r1(r.ly) + " L" + RW + " " + r1(r.y) + '"/>'; });
    h += "</svg>";
    rows.forEach(function (r) { h += '<span class="an-row" style="top:' + px(r.ly) + '">' + r.t + "</span>"; });
    h += '</div><div class="an-stage" style="width:' + px(SW + 26) + ";height:" + px(H) + '">';
    items.forEach(function (it) {
      if (it.noGuide) return;
      var ly = top0 + it.row * RH;
      h += '<i class="an-guide ' + it.c + '" style="left:' + px(Math.round(it.x) - 0.5) + ";top:" + px(it.gy + 1) + ";height:" + px(ly - it.gy) + '"></i>';
    });
    h += meterHTML(w, W, s, o);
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
  function stackFormula(layer) {
    var L = layout(layer);
    if (L.layer === "row") return "▼4 + 바7 + 간격1 + 소모3 + ▲4 = 19px / 26px (rev2 고정)";
    return "▼4 + 바" + L.barH + "(내부하단" + L.bandH + "=" + Math.round(L.bandH / L.barH * 100) + "%) + ▲4 = " + L.stack + "px / 26px";
  }
  function stackText(layer) {
    var L = layout(layer), tail = L.H - L.end;
    var pads = "위 여백 " + L.pad + " · 아래 여백 " + tail;
    if (L.layer === "row") return "세로 20px 박스 = 여백 1 · ▼ 4 · 막대 7 · 간격 1 · 소모 3 · ▲ 4 (rev2 별도 행)";
    return "세로 20px 박스 = " + pads + " · ▼ 4 · 바 " + L.barH + " (하단 " + L.bandH + "px 반투명 띠) · ▲ 4";
  }
  function factsHTML(w, o) {
    o = opts(o);
    var d = derive(w), v = verdict(d), k = d.k;
    var hatch = d.u > d.p ? '<span class="k over">해치 ' + Math.round(d.p) + "→" + Math.round(d.u) + "%</span>" : '<span class="k under">해치 없음</span>';
    var h = '<dl class="facts">';
    h += "<dt>현재 사용량</dt><dd>" + Math.round(d.u) + "%</dd>";
    h += "<dt>권장 추세 ▼</dt><dd>" + r1(d.p) + "% · 편차 " + signedPP(d.delta) + " " + hatch + "</dd>";
    h += "<dt>현재 소모 속도</dt><dd>" + (d.burn === null ? '<span class="k dim">데이터 없음</span>'
      : d.exhausted ? '<span class="dim">' + burnText(d) + ' <span class="k">(소진 — 띠 생략)</span></span>'
      : '<span class="' + (d.state || "dim") + '">' + burnText(d) + "</span>") + "</dd>";
    h += "<dt>권장 소모 속도 ▲</dt><dd>" + recText(d) + "</dd>";
    var cx = crossText(d);
    if (cx) h += "<dt>▲ 교차</dt><dd>" + cx + "</dd>";
    h += "<dt>침식</dt><dd>" + encText(d) + "</dd>";
    h += "<dt>띠 표시 (" + o.mode.toUpperCase() + ")</dt><dd>" + paintText(d, o.mode) + "</dd>";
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
  function groupHTML(p, W, key, dual, o) {
    REG[key] = { p: p, o: o || null };
    var pv = PROV[p.id];
    var h = '<span class="qh" tabindex="0" role="button" aria-haspopup="dialog" aria-expanded="false" data-key="' + key + '" aria-label="' + pv.name + ' 사용량 상세">';
    h += '<span class="usage-mark"><span class="hb sm" data-h="' + pv.h + '"></span></span>';
    if (p.id === "or") {
      h += '<span class="qor"><span class="usage-key">잔고</span><span class="usage-number">' + fmtUsd(p.bal) + "</span></span>";
    } else {
      p.wins.forEach(function (w, i) {
        var bw = p.wins.length > 1 && dual === "shrink" ? Math.round(W * 0.7) : W;
        h += '<span class="qw" data-key="' + key + '" data-wi="' + i + '"><span class="qtag">' + KIND[w.kind].tag + "</span>" + meterHTML(w, bw, 1, o) + "</span>";
      });
    }
    return h + "</span>";
  }
  function afterToggle(provs, W, prefix, dual, o) {
    var h = '<div class="usage-toggle q-after" role="group" aria-label="Plan usage">' + MINI;
    provs.forEach(function (p, i) { h += groupHTML(p, W, prefix + "-" + p.id + "-" + i, dual, o); });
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
  // Pixel snap: the real footer sits on an integer device row, and right-aligned
  // text widths (OR balance) can leave the handle on a sub-pixel column. Nudge
  // each footer to an integer row and each handle to an integer column so the
  // 1x meters render with crisp edges (DPR 1). Use relative top/left, not a
  // transform: layout offsets are pixel-snapped at paint, while a fractional
  // translate is rasterised at the sub-pixel offset and blurs the 1px edges.
  // Layout offsets are quantised to 1/64 px (LayoutUnit); emit them on that grid.
  function q64(v) { return (Math.round(v * 64) / 64).toFixed(6); }
  function snap(root) {
    var fs = $$(".shell-bottom", root), ts = $$(".usage-toggle.q-after", root);
    fs.concat(ts).forEach(function (el) { el.style.top = ""; el.style.left = ""; });
    var fy = fs.map(function (f) { var t = f.getBoundingClientRect().top; return t - Math.round(t); });
    fs.forEach(function (f, i) { if (Math.abs(fy[i]) > 0.001) f.style.top = q64(-fy[i]) + "px"; });
    var tx = ts.map(function (t) { var l = t.getBoundingClientRect().left; return l - Math.round(l); });
    ts.forEach(function (t, i) { if (Math.abs(tx[i]) > 0.001) { t.style.position = "relative"; t.style.left = q64(-tx[i]) + "px"; } });
  }

  // ---------- hero ----------
  var STAGE_B = ["전체 표시", "1단계 · 소모율 숨김", "2단계 · 아이콘만"];
  var STAGE_A = ["전체 표시", "1단계 · 막대 " + COMPACT_W + "px 축소 (제안)", "2단계 · 아이콘만"];
  function renderAfterInto(sim, provs, prefix, o) {
    var st = 0;
    sim.innerHTML = footer(afterToggle(provs, state.barw, prefix, state.dual, o), true, true);
    if (overRight(sim)) {
      st = 1;
      sim.innerHTML = footer(afterToggle(provs, COMPACT_W, prefix, state.dual, o), true, true);
      if (overRight(sim)) { sim.querySelector(".shell-bottom").classList.add("bu"); st = 2; }
    }
    return st;
  }
  // Measured vertical stack of the live After pill, relative to the 26px footer top.
  function measureStack(sim) {
    var f = sim.querySelector(".shell-bottom"), t = sim.querySelector(".usage-toggle");
    var qs = $$(".qm", sim).filter(function (m) { return m.getBoundingClientRect().width > 0; });
    var q = qs.filter(function (m) { return m.querySelector(".qm-band, .qm-bite"); })[0] || qs[0];
    if (!f || !t || !q) return null;
    var fr = f.getBoundingClientRect();
    function y(el) { if (!el) return null; var r = el.getBoundingClientRect(); return [+(r.top - fr.top).toFixed(2), +(r.bottom - fr.top).toFixed(2)]; }
    function absInt(el) { if (!el) return true; var r = el.getBoundingClientRect(); return [r.left, r.right, r.top, r.bottom].every(function (v) { return Math.abs(v - Math.round(v)) < 0.01; }); }
    var band = q.querySelector(".qm-band") || q.querySelector(".qm-bite");
    var out = { footer: +fr.height.toFixed(2), toggle: y(t), meter: y(q), tri: y(q.querySelector(".qm-tri")), bar: y(q.querySelector(".qm-track")), band: y(band), up: y(q.querySelector(".qm-up")) };
    out.integer = ["toggle", "meter", "tri", "bar", "band", "up"].every(function (k) { return !out[k] || (out[k][0] % 1 === 0 && out[k][1] % 1 === 0); });
    out.absInteger = [q, q.querySelector(".qm-track"), q.querySelector(".qm-band"), q.querySelector(".qm-bite")].every(absInt);
    return out;
  }
  function stackChip(m, layer) {
    if (!m) return "실측 불가 (아이콘만 단계)";
    function f(n, v) { return v ? n + " " + v[0] + "–" + v[1] : ""; }
    var bn = layout(layer).layer === "embed" ? "하단 채움" : "소모 행";
    return ["푸터 " + m.footer + "px", f("핸들", m.toggle), f("▼", m.tri), f("바", m.bar), f(bn, m.band), f("▲", m.up)].filter(Boolean).join(" · ") + (m.integer && m.absInteger ? " · 정수 px ✓" : " · 소수 px ✗");
  }
  var MODE_NOTE = {
    a: "<b>A</b> · 띠는 늘 차분한 초록, 사용 막대를 파고든 조각 <b>[100−소모, 사용]</b>만 진홍 — 기하 그대로 읽힘. ▲은 참고선(색에 관여 안 함).",
    b: "<b>B</b> · 닿기 전(used+소모 ≤ 100)은 띠 전체 초록, 닿는 순간 띠 전체가 빨강으로 전환되고 겹친 조각은 더 진하게.",
    c: "<b>C</b> · 소모 ≤ ▲이면 초록(겹쳐도), 소모 > ▲이면 호박, 거기에 침식까지 겹치면 조각만 진홍. " +
       "<b>Day-2</b>(used 30·20%/d·5일): A·B 초록인데 C만 호박 경고 · <b>&lt;1단위</b>(used 70·40%/d·0.5일): 10%p 겹쳐 A·B는 빨강, C는 리셋이 먼저라 초록 유지.",
    d: "<b>D RPM</b> · 오른쪽 벽에서 왼쪽으로 트랙 좌표에 고정된 초록→노랑→빨강 눈금(임계 T의 65%부터 노랑, T부터 빨강)을 띠가 드러내는 방식 — 작은 소모는 계속 초록. " +
       "임계 T = <b>▲ 임계점</b>(안전 한도, 기본) 또는 <b>메인 바 끝</b>(100 − used, 닿는 순간 빨강)."
  };
  function renderHero() {
    var sc = SCN[state.scn], alt = state.layer === "embed" ? "row" : "embed";
    var sb0 = $("#sim-before"), sa = $("#sim-after"), sx = $("#sim-alt");
    [sb0, sa, sx].forEach(function (s) { s.style.setProperty("--simw", state.simw + "px"); });
    sb0.innerHTML = footer(beforeToggle(sc.provs), true, true);
    var bar = sb0.querySelector(".shell-bottom"), stB = 0;
    if (overRight(sb0)) { bar.classList.add("bu-base"); stB = 1; if (overRight(sb0)) { bar.classList.add("bu"); stB = 2; } }
    var stA = renderAfterInto(sa, sc.provs, "after", null);
    var stX = renderAfterInto(sx, sc.provs, "alt", { layer: alt });
    snap(sa); snap(sx); snap(sb0);
    $("#st-before").textContent = STAGE_B[stB];
    $("#st-before").className = "chip" + (stB ? " warn" : "");
    $("#st-after").textContent = STAGE_A[stA];
    $("#st-after").className = "chip" + (stA ? " warn" : "");
    $("#st-alt").textContent = STAGE_A[stX];
    $("#alt-t").textContent = alt === "row" ? "비교: rev2 별도 행 (7·1·3 고정)" : "비교: rev3 내부 하단 채움";
    $("#after-t").textContent = "개선안 " + (state.layer === "embed" ? "rev3 내부 하단 채움" : "rev2 별도 행") + " · 1:1 26px";
    var aw = Math.round(sa.getBoundingClientRect().width);
    $("#simw-lbl").textContent = "적용 폭 " + aw + "px" + (aw < state.simw ? " (요청 " + state.simw + "px · 화면 한계)" : "");
    var m = measureStack(sa);
    $("#st-stack").textContent = stackChip(m);
    $("#st-stack").className = "chip " + (m && m.integer && m.absInteger ? "ok" : "warn");
    $("#st-stack").dataset.measure = JSON.stringify(m);
    $("#st-formula").textContent = stackFormula();
    $("#stack-txt").textContent = stackText();
    $("#mode-note").innerHTML = MODE_NOTE[state.mode];
    $("#rpm-sub").hidden = state.mode !== "d";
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
  var BITE = [
    { t: "여유 · 저속", s: "잔여 4일 · used 20 · 8%/d", w: { kind: "7d", used: 20, pace: 300 / 7, burn: 8.0 } },
    { t: "<1단위 · 리셋 직전", s: "잔여 0.5일 · used 70 · 40%/d", w: { kind: "7d", used: 70, pace: 650 / 7, burn: 40.0 } },
    { t: "Day-2 · 아직 닿기 전", s: "잔여 5일 · used 30 · 20%/d", w: { kind: "7d", used: 30, pace: 200 / 7, burn: 20.0 } },
    { t: "침식 진행", s: "잔여 3일 · used 65 · 50%/d", w: { kind: "7d", used: 65, pace: 400 / 7, burn: 50.0 } }
  ];
  function biteCardHTML() {
    var W = state.barw, zs = W > 60 ? 2 : 2.5;
    var h = '<article class="gcard wide" data-card="bite"><div class="gcard-h"><span class="gcard-n">★</span><span class="gcard-t">침식 경계 — 모드 A · B · C · D 한눈 비교</span><span class="gcard-s">같은 데이터 · 1:1 + ' + zs + "× · 현재 레이어 " + (state.layer === "embed" ? "rev3 내부 하단" : "rev2 별도 행") + "</span></div>";
    h += '<div class="bx"><span></span>';
    BITE.forEach(function (c) {
      var d = derive(c.w);
      h += '<div class="bx-h">' + c.t + '<small>' + c.s + "</small><small>used+소모 " + r1(d.u + d.burn) + "% · " + (d.enc > 0 ? '<span class="over">침식 ' + r1(d.enc) + "%p</span>" : '<span class="under">닿기까지 ' + r1(-d.enc) + "%p</span>") +
        ' · <span class="nw">▲' + recShort(d) + " " + (d.cross ? '<span class="over">초과</span>' : '<span class="under">이내</span>') + "</span></small></div>";
    });
    ["a", "b", "c", "d"].forEach(function (m) {
      h += '<div class="bx-m' + (m === state.mode ? " on" : "") + '" data-mode="' + m + '">' + MODE_NAME[m] + (m === "d" ? "<small>T = " + RPM_T_NAME[state.rpmT] + "</small>" : "") + (m === state.mode ? "<small>· 선택됨</small>" : "") + "</div>";
      BITE.forEach(function (c, ci) {
        var d = derive(c.w), o = { mode: m };
        h += '<div class="bx-cell' + (m === state.mode ? " on" : "") + '" data-mode="' + m + '" data-case="' + ci + '">';
        h += '<div class="sim flat">' + footer(afterToggle([{ id: "cl", wins: [c.w] }], W, "bx-" + m + ci, "same", o), false, false) + "</div>";
        h += '<div class="bx-zoom">' + meterHTML(c.w, W, zs, o) + "</div>";
        h += '<div class="bx-cap">' + paintText(d, m) + "</div></div>";
      });
    });
    h += "</div>";
    h += '<div class="gnote"><b>트레이드오프:</b> A·B는 “+1단위 뒤 사용 막대에 닿나(기하)”만 보고, C는 “리셋까지 버티나(▲, (7720)=a·(7723)=a)”를 색으로 함께 봅니다. ' +
      "<b>Day-2</b>는 아직 50%p 떨어져 있어 A·B가 초록이지만 20%/d×5일 &gt; 잔여 70%p라 C만 호박. <b>&lt;1단위</b>는 이미 10%p 겹쳐 A·B가 빨강인데, 0.5일 뒤 리셋이 먼저 와 C는 초록(겹친 조각만 진하게). " +
      "<b>D(RPM)</b>는 같은 판정을 연속 눈금으로: 여유는 초록, &lt;1단위는 ▲60%p의 67%라 노랑 진입, Day-2·침식 진행은 ▲을 넘어 좌단이 빨강.</div>";
    return h + "</article>";
  }
  var GAL = [
    { t: "스크린샷 Cl · 2%p 침식", s: "used 46 · ▼92 · 56%/d · 잔여 0.56일", provs: [{ id: "cl", wins: [{ kind: "7d", used: 46, pace: 92, burn: 56.0 }] }],
      exp: "띠 44→100%가 사용 0→46%를 2%p(≈1px) 파고듦. A: 1px 진홍 조각 · B: 띠 전체 빨강 · C: 56%/d &lt; ▲96.4%/d(리셋 13시간 26분이 먼저) → 초록 유지." },
    { t: "고사용 · 깊은 침식", s: "used 85 · ▼75 · 60%/d · 잔여 1.75일", provs: [{ id: "cl", wins: [{ kind: "7d", used: 85, pace: 75, burn: 60.0 }] }],
      exp: "해치 75→85% 위에 띠 40→100%, 침식 45%p(40→85%) — 사용 막대 하단이 절반 가까이 진홍. ▲8.6%/d를 크게 넘어 C도 호박 띠 + 진홍 조각." },
    { t: "2일차 · 넓은 빈칸, C만 경고", s: "used 30 · ▼28.6 · 20%/d · 잔여 5.0일", provs: [{ id: "co", wins: [{ kind: "7d", used: 30, pace: 200 / 7, burn: 20.0 }] }],
      exp: "띠 80→100%는 사용 30%와 50%p 떨어져 A·B 초록. 띠 좌단 80%가 ▲86%(14.0%/d) 왼쪽으로 넘어 C만 호박.",
      note: "<b>왜 갈리나:</b> 빈칸은 <i>+1일</i> 뒤 여유, ▲은 <i>리셋까지 남은 5일</i> 전체를 나눠 쓴 속도입니다. 20%/d × 5일 = 100%p &gt; 잔여 70%p — 침식(A·B)은 아직, 소진 위험(C)은 이미." },
    { t: "추세 초과 + 소모 안정화", s: "used 58 · ▼40 · 4%/d · 잔여 4.2일", provs: [{ id: "co", wins: [{ kind: "7d", used: 58, pace: 40, burn: 4.0 }] }],
      exp: "빨강 해치 40→58%(과거 초과)는 바 전체 높이, 초록 띠 96→100%(최소 3px 보정)는 바 하단만 — 같은 막대 안에서 위/아래로 구분됨." },
    { t: "저속 소모 · Ag 5h + 주", s: "스크린샷 Ag 케이스", provs: [{ id: "ag", wins: [{ kind: "5h", used: 11, pace: 96, burn: 1.8 }, { kind: "7d", used: 18, pace: 91, burn: 2.3 }] }],
      exp: "1.8%/h · 2.3%/d는 우측 100% 벽에 붙은 최소 " + MINW + "px 띠. 안전 한도가 100%/단위 이상이라 ▲은 좌측 0% 고정 — ‘여유 ▲ 숨김’이면 생략." },
    { t: "100% 소진 / 소모 데이터 없음", s: "엣지 케이스", provs: [{ id: "cl", wins: [{ kind: "7d", used: 100, pace: 70, burn: 18.0 }] }, { id: "co", wins: [{ kind: "7d", used: 35, pace: 20, burn: null }] }],
      exp: "소진: 막대 가득 + 70→100% 해치, 띠 생략, 안전 한도 0 → ▲ 우측 100% 고정. 데이터 없음: 띠만 생략, ▲(11.6%/d → 88.4%)은 유지." }
  ];
  function renderGallery() {
    var W = state.barw;
    var h = biteCardHTML();
    GAL.forEach(function (c, ci) {
      h += '<article class="gcard" data-card="' + (ci + 1) + '"><div class="gcard-h"><span class="gcard-n">' + (ci + 1) + '</span><span class="gcard-t">' + c.t + '</span><span class="gcard-s">' + c.s + "</span></div>";
      h += '<div class="gcard-row"><span class="lbl">1:1</span><div class="sim flat">' + footer(afterToggle(c.provs, W, "gal" + ci, state.dual), false, false) + "</div></div>";
      c.provs.forEach(function (p) {
        p.wins.forEach(function (w) {
          h += '<div class="an-win"><div class="an-win-h"><span class="hb sm" data-h="' + PROV[p.id].h + '"></span>' + PROV[p.id].name + ' <span class="dim">' + KIND[w.kind].name + " · 2.5×</span></div>" + '<div class="an-stack">' + stackFormula() + "</div>" + anatomyHTML(w, W, 2.5) + factsHTML(w) + "</div>";
        });
      });
      h += '<div class="gexp">기대 (' + MODE_NAME[state.mode] + " · ▲ " + REC_NAME[state.rec] + "): " + c.exp + "</div>";
      if (c.note) h += '<div class="gnote">' + c.note + "</div>";
      h += "</article>";
    });
    $("#gal").innerHTML = h;
    snap($("#gal"));
  }

  // ---------- sandbox ----------
  var sb = { kind: "7d", used: 60, pace: 400 / 7, burn: 35.0, noburn: false, W: 56 };
  var SCRUB = [90, 98, 100, 102, 105, 120];
  function renderSandbox() {
    var k = KIND[sb.kind];
    var br = $("#sb-burn"), ur = $("#sb-used");
    if (+br.value !== sb.burn) br.value = String(sb.burn);
    if (+ur.value !== sb.used) ur.value = String(sb.used);
    br.disabled = sb.noburn;
    $("#sb-used-o").textContent = sb.used + "%";
    $("#sb-pace-o").textContent = r1(sb.pace) + "%";
    $("#sb-burn-o").textContent = sb.noburn ? "—" : r1(sb.burn) + k.rate;
    $("#sb-w-o").textContent = sb.W + "px";
    var w = { kind: sb.kind, used: sb.used, pace: sb.pace, burn: sb.noburn ? null : sb.burn };
    var d = derive(w);
    var sum = sb.noburn ? "—" : r1(sb.used + sb.burn) + "%";
    $("#sb-meta").innerHTML = "used+소모 " + sum + " · " + encText(d) + "<br>리셋까지 " + remText(d) + " (" + r1(d.rem) + k.unit + ") · 안전 한도 " + (d.safe === null ? "—" : r1(d.safe) + k.rate) + " · 균등 " + r1(d.fixed) + k.rate;
    $("#sb-meta").dataset.enc = d.enc === null ? "" : String(+d.enc.toFixed(3));
    var p = { id: "cl", wins: [w] };
    $("#sb-pill").innerHTML = footer(afterToggle([p], sb.W, "sb", "same"), false, false);
    $("#sb-zoom").innerHTML = '<span class="zcap">×6 픽셀 격자 · 1칸 = 1px · ' + stackFormula() + '</span><span class="zgrid">' + meterHTML(w, sb.W, 6) + "</span>";
    $("#sb-an").innerHTML = '<div class="an-win-h"><span class="hb sm" data-h="claude"></span>Claude <span class="dim">' + k.name + " · 3× · " + MODE_NAME[state.mode] + '</span></div><div class="an-stack">' + stackText() + "</div>" + anatomyHTML(w, sb.W, 3) + factsHTML(w);
    $$("#sb-scrub button[data-sum]").forEach(function (b) { b.classList.toggle("on", !sb.noburn && Math.abs(sb.used + sb.burn - +b.dataset.sum) < 0.05); });
    snap($("#sb-pill"));
  }
  var anim = 0;
  function stopAuto() { if (anim) cancelAnimationFrame(anim); anim = 0; var b = $("#sb-auto"); b.textContent = "▶ 자동 스크럽"; b.classList.remove("on"); }
  function startAuto() {
    var t0 = performance.now(), b = $("#sb-auto");
    b.textContent = "■ 정지"; b.classList.add("on");
    sb.noburn = false; $("#sb-noburn").checked = false;
    function step(t) {
      var ph = ((t - t0) / 5000) % 1, tri = ph < 0.5 ? ph * 2 : 2 - ph * 2;
      sb.burn = clamp(Math.round((80 + tri * 35 - sb.used) * 10) / 10, 0, 150);
      renderSandbox();
      anim = requestAnimationFrame(step);
    }
    anim = requestAnimationFrame(step);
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
      $(f[0]).addEventListener("input", function (e) { stopAuto(); sb[f[1]] = parseFloat(e.target.value); renderSandbox(); });
    });
    $("#sb-noburn").addEventListener("change", function (e) { stopAuto(); sb.noburn = e.target.checked; renderSandbox(); });
    $("#sb-scrub").innerHTML = SCRUB.map(function (v) { return '<button type="button" data-sum="' + v + '">' + v + "</button>"; }).join("");
    $$("#sb-scrub button").forEach(function (b) {
      b.addEventListener("click", function () {
        stopAuto();
        sb.noburn = false; $("#sb-noburn").checked = false;
        sb.burn = clamp(Math.round((+b.dataset.sum - sb.used) * 10) / 10, 0, 150);
        renderSandbox();
      });
    });
    $("#sb-auto").addEventListener("click", function () { if (anim) stopAuto(); else startAuto(); });
  }

  // ---------- tooltip ----------
  var tip = null, tipFor = null;
  function winTip(p, w, o) {
    o = opts(o);
    var pv = PROV[p.id], d = derive(w), v = verdict(d), k = d.k;
    var h = '<div class="tt-h"><span class="hb sm" data-h="' + pv.h + '"></span>' + pv.name + ' <span class="dim">' + k.name + "</span></div>";
    h += '<div class="tt-g"><span>현재 사용량</span><span>' + Math.round(d.u) + "%</span>";
    h += "<span>권장 추세 ▼</span><span>" + Math.round(d.p) + '% <span class="' + (d.delta > 0 ? "over" : "under") + '">(편차 ' + signedPP(d.delta) + ")</span></span>";
    h += "<span>현재 소모 속도</span><span>" + (d.burn === null ? '<span class="dim">데이터 없음</span>' : '<span class="' + (d.state || "dim") + '">' + burnText(d) + "</span>") + "</span>";
    h += "<span>권장 소모 속도 ▲</span><span>" + recShort(d) + ' <span class="dim">' + REC_NAME[state.rec] + "</span></span>";
    h += "<span>침식</span><span>" + encText(d) + "</span>";
    h += "<span>띠 표시 (" + o.mode.toUpperCase() + ")</span><span>" + paintText(d, o.mode) + "</span>";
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
      h += "<span>" + d.k.tag + "</span><span>" + Math.round(d.u) + "% · ▼" + Math.round(d.p) + "% · " + (d.burn === null ? "소모 —" : '<span class="' + (d.state || "dim") + '">' + burnText(d) + "</span>") + " · ▲" + recShort(d) + (d.enc > 0 ? ' · <span class="over">침식 ' + r1(d.enc) + "%p</span>" : "") + "</span>";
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
    var r = REG[t.dataset.key];
    if (!r) return;
    showTip(t, t.classList.contains("qw") ? winTip(r.p, r.p.wins[+t.dataset.wi], r.o) : groupTip(r.p));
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
  function popHTML(p, o) {
    o = opts(o);
    var pv = PROV[p.id];
    var h = '<div class="qp-hd"><span class="hb" data-h="' + pv.h + '"></span><span class="qp-t">' + pv.name + '</span><span class="dim">사용량</span><span class="qp-sp"></span><button type="button" class="qp-x" aria-label="닫기">✕</button></div><div class="qp-body">';
    if (p.id === "or") {
      h += '<div class="qp-win"><div class="qp-top"><span class="qp-k">잔고</span><span class="qp-n">' + fmtUsd(p.bal) + '</span></div><dl class="facts"><dt>일간 지출</dt><dd class="dim">—</dd><dt>표시 방식</dt><dd><span class="k">크레딧형 — 막대 대신 금액 유지</span></dd></dl></div>';
    } else {
      p.wins.forEach(function (w) {
        var d = derive(w), k = d.k;
        h += '<div class="qp-win"><div class="qp-top"><span class="qp-k">' + k.name + '</span><span class="qp-n">' + Math.round(d.u) + '%</span><span class="qp-d ' + (d.delta > 0 ? "over" : "under") + '">' + signedPP(d.delta) + '</span><span class="qp-r">↻ ' + remText(d) + "</span></div>";
        h += '<div class="qp-meter">' + meterHTML(w, state.barw, 3, o) + "</div>";
        h += '<dl class="facts"><dt>현재 사용량</dt><dd>' + Math.round(d.u) + "%</dd>";
        h += "<dt>권장 추세 ▼</dt><dd>" + Math.round(d.p) + "% · 편차 " + signedPP(d.delta) + "</dd>";
        h += "<dt>현재 소모 속도</dt><dd>" + (d.burn === null ? '<span class="k dim">데이터 없음</span>' : '<span class="' + (d.state || "dim") + '">' + burnText(d) + '</span> <span class="k dim">' + k.basis + "</span>") + "</dd>";
        h += "<dt>권장 소모 속도 ▲</dt><dd>" + recText(d) + "</dd>";
        h += "<dt>" + k.plus + " 후</dt><dd>" + after1Text(d) + "</dd>";
        h += "<dt>침식</dt><dd>" + encText(d) + "</dd>";
        h += "<dt>띠 표시 (" + o.mode.toUpperCase() + ")</dt><dd>" + paintText(d, o.mode) + "</dd>";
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
    var r = REG[qh.dataset.key]; if (!r) return;
    hideTip();
    pop.innerHTML = popHTML(r.p, r.o); pop.hidden = false; popFor = qh;
    pop.setAttribute("aria-label", PROV[r.p.id].name + " 사용량");
    qh.setAttribute("aria-expanded", "true");
    placePop();
  }
  function closePop() {
    if (popFor) popFor.setAttribute("aria-expanded", "false");
    popFor = null; pop.hidden = true;
  }

  // ---------- controls ----------
  function applyVars() {
    var root = document.documentElement;
    root.setAttribute("data-theme", state.theme);
    root.style.setProperty("--q-band-a", state.alpha + "%");
    root.style.setProperty("--q-bite-a", Math.min(95, state.alpha + 30) + "%");
  }
  function all() { closePop(); hideTip(); applyVars(); syncDims(); renderHero(); renderGallery(); renderSandbox(); }
  var ON = {
    theme: all,
    simw: function () { closePop(); renderHero(); },
    scn: function () { closePop(); renderHero(); },
    barw: all, dual: all, rec: all, layer: all, mode: all, alpha: all, fillc: all, upsafe: all, rpmT: all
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
  // Height controls (slider + presets), rendered in Hero and Sandbox, kept in sync.
  function dimHTML(key) {
    var c = DIMS[key];
    var h = '<span class="lbl">' + c.label + '</span><input type="range" min="' + c.min + '" max="' + c.max + '" step="1" aria-label="' + c.label + '">';
    h += '<span class="seg sm" role="group" aria-label="' + c.label + ' 프리셋">';
    c.presets.forEach(function (v) { h += '<button type="button" data-v="' + v + '">' + v + (v === c.def ? " (기본)" : "") + "</button>"; });
    return h + '</span><span class="chip pri dim-o"></span>';
  }
  function setDim(key, v) {
    var c = DIMS[key];
    state[key] = clamp(Math.round(v), c.min, c.max);
    if (key === "barH" && state.bandH > state.barH) state.bandH = state.barH;
    if (key === "bandH" && state.bandH > state.barH) state.bandH = state.barH;
    all();
  }
  function syncDims() {
    $$(".dimctl").forEach(function (el) {
      var key = el.dataset.dim, v = state[key];
      var inp = $("input", el);
      if (+inp.value !== v) inp.value = String(v);
      $$("button", el).forEach(function (b) { b.classList.toggle("on", +b.dataset.v === v); });
      var o = $(".dim-o", el);
      if (key === "barH") o.textContent = v + "px · 스택 " + (v + 8) + "px";
      else o.textContent = bandEff() + "px · " + Math.round(bandEff() / state.barH * 100) + "%";
      el.classList.toggle("is-off", state.layer === "row");
      el.title = state.layer === "row" ? "rev2 별도 행은 막대 7 · 간격 1 · 소모 3px 고정 — rev3 내부 하단 채움에서 적용" : "";
    });
  }
  function wireDims() {
    $$(".dimctl").forEach(function (el) {
      var key = el.dataset.dim;
      el.innerHTML = dimHTML(key);
      $("input", el).addEventListener("input", function (e) { setDim(key, +e.target.value); });
      $$("button", el).forEach(function (b) { b.addEventListener("click", function () { setDim(key, +b.dataset.v); }); });
    });
  }
  function renderPresets() {
    var h = "";
    Object.keys(SCN).forEach(function (k) { h += '<button type="button" data-v="' + k + '">' + SCN[k].label + "</button>"; });
    $("#presets").innerHTML = h;
  }

  function init() {
    tip = $("#tip"); pop = $("#qpop");
    renderPresets();
    wireDims();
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
      clearTimeout(rt); rt = setTimeout(function () { closePop(); renderHero(); snap($("#gal")); snap($("#sb-pill")); }, 60);
    });
    all();
    if (document.fonts && document.fonts.ready) document.fonts.ready.then(function () { renderHero(); snap($("#gal")); snap($("#sb-pill")); });
    // Read-only inspection hook for verification scripts.
    window.__quotaMock = { state: state, sb: sb, all: all, renderSandbox: renderSandbox, geom: geom, layout: layout, derive: derive, paint: paint, setDim: setDim, rpmStops: rpmStops, rpmT: rpmT };
  }
  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", init); else init();
})();
