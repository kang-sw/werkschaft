/* Group ② (OpenRouter + Werk OpenAI) visualization variants A–E.
   Visual-mode mockup: data is generated locally, shaped like /rail/usage fields
   (balance/totalCredits/totalUsage/usageDaily/usageWeekly/usageMonthly/models[]) plus an
   additive 7-day daily rollup (perDay) that the real endpoint does not expose yet. */
(function () {
  "use strict";
  var doc = document, NS = "http://www.w3.org/2000/svg";
  var REDUCED = !!(window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches);
  function $(id) { return doc.getElementById(id); }
  function el(tag, cls, text) { var n = doc.createElement(tag); if (cls) n.className = cls; if (text !== undefined) n.textContent = text; return n; }
  function sv(tag, attrs, text) {
    var n = doc.createElementNS(NS, tag);
    Object.keys(attrs || {}).forEach(function (k) { n.setAttribute(k, String(attrs[k])); });
    if (text !== undefined) n.textContent = text; return n;
  }
  function clear(n) { while (n.firstChild) n.removeChild(n.firstChild); }
  function sum(a) { return a.reduce(function (s, x) { return s + x; }, 0); }
  function r2(x) { return Math.round(x * 100) / 100; }
  function usd(n, d) { d = d === undefined ? 2 : d; return "$" + n.toFixed(d).replace(/\B(?=(\d{3})+(?!\d))/g, ","); }
  function sgn(n) { return (n < 0 ? "−" : "+") + usd(Math.abs(n)); }
  function tok(n) { if (n >= 1e6) return (n / 1e6).toFixed(n >= 1e7 ? 1 : 2) + "M"; if (n >= 1e3) return Math.round(n / 1e3) + "K"; return String(Math.round(n)); }
  function pct(f, d) { return (f * 100).toFixed(d === undefined ? 0 : d) + "%"; }

  // ---------------------------------------------------------------- dates (fixture: 오늘 = 11/28 금)
  var WD = ["일", "월", "화", "수", "목", "금", "토"];
  function dateAt(off) { // off = days relative to 오늘
    var t = new Date(Date.UTC(2026, 10, 28) + off * 864e5);
    return { m: t.getUTCMonth() + 1, d: t.getUTCDate(), wd: WD[((off + 5) % 7 + 7) % 7], off: off };
  }
  function md(o) { return o.m + "/" + o.d; }
  function mdw(o) { return o.m + "/" + o.d + " " + o.wd; }

  // ---------------------------------------------------------------- models + scenarios
  var MODELS = [
    { k: "m0", name: "Claude Sonnet 4.5", short: "Sonnet 4.5", price: 5.4, rpd: 22, mix: [.62, .14, .20, .04] },
    { k: "m1", name: "GPT-5.4", short: "GPT-5.4", price: 4.4, rpd: 28, mix: [.58, .16, .18, .08] },
    { k: "m2", name: "Gemini 2.5 Pro", short: "Gemini 2.5", price: 2.9, rpd: 34, mix: [.66, .12, .12, .10] },
    { k: "m3", name: "DeepSeek R1", short: "DeepSeek R1", price: .9, rpd: 80, mix: [.40, .16, .04, .40] },
    { k: "m4", name: "기타 모델", short: "기타", price: .6, rpd: 120, mix: [.60, .20, .12, .08] }
  ];
  function genCosts(total, base, d) {
    var w = base.map(function (b, m) { return b * (1 + .2 * Math.sin(d * 1.7 + m * 2.1 + 1)); }), s = sum(w);
    var c = w.map(function (x) { return r2(total * x / s); });
    c[0] = r2(total - sum(c.slice(1))); return c;
  }
  function genWeek(totals, base) { return totals.map(function (t, d) { return genCosts(t, base, d); }); }
  var DEFS = {
    normal: {
      id: "normal", balance: 42.80, total: 100, topups: {}, limitRemaining: null, free: false,
      perDay: [[.90, .60, .35, .15, .10], [.60, .40, .25, .10, .05], [1.70, 1.00, .55, .30, .15], [1.50, .95, .60, .25, .10], [1.20, .80, .50, .20, .10], [1.25, .75, .55, .15, .10], [1.05, .65, .45, .15, .10]],
      oai: { unified: true, paused: false, tokens: 142000, cost: .84, models: [["GPT-5.4", 98000, .58], ["GPT-5.4 mini", 31000, .09], ["GPT-5.3 Codex", 13000, .17]] }
    },
    low: {
      id: "low", balance: 4.20, total: 100, topups: {}, limitRemaining: 4.20, free: false,
      perDay: genWeek([2.4, 2.6, 3.2, 2.9, 3.4, 2.7, 2.4], [.40, .30, .15, .08, .07]),
      oai: { unified: true, paused: true, tokens: 96000, cost: .61, models: [["GPT-5.4", 71000, .44], ["GPT-5.4 mini", 25000, .17]] }
    },
    big: {
      id: "big", balance: 86.40, total: 300, topups: { 4: 100 }, monthly: 148.20, limitRemaining: null, free: false,
      perDay: genWeek([4.2, 3.6, 6.8, 7.4, 9.1, 8.3, 7.6], [.36, .30, .18, .10, .06]),
      oai: { unified: true, paused: false, tokens: 618000, cost: 3.92, models: [["GPT-5.4", 402000, 2.55], ["GPT-5.3 Codex", 148000, .91], ["GPT-5.4 mini", 68000, .46]] }
    }
  };
  function modelStats(mi, cost) {
    var M = MODELS[mi], t = cost / M.price * 1e6;
    return { tokens: t, req: Math.round(cost * M.rpd), tin: t * M.mix[0], tout: t * M.mix[1], tcache: t * M.mix[2], treason: t * M.mix[3] };
  }
  function build(def) {
    var sc = { id: def.id, balance: def.balance, total: def.total, topups: def.topups, perDay: def.perDay, oai: def.oai, free: def.free, limitRemaining: def.limitRemaining };
    sc.tot = def.perDay.map(function (c) { return r2(sum(c)); });
    sc.weekly = r2(sum(sc.tot)); sc.daily = sc.tot[6];
    sc.used = r2(def.total - def.balance); sc.monthly = def.monthly || sc.used;
    sc.end = []; var bal = def.balance;
    for (var d = 6; d >= 0; d--) { sc.end[d] = r2(bal); bal = bal + sc.tot[d] - (def.topups[d] || 0); }
    sc.start = r2(bal);
    sc.pts = [{ x: 0, v: sc.start }];
    for (d = 0; d < 7; d++) {
      var s = d === 0 ? sc.start : sc.end[d - 1];
      if (def.topups[d]) sc.pts.push({ x: d, v: r2(s + def.topups[d]), up: def.topups[d] });
      sc.pts.push({ x: d + 1, v: sc.end[d] });
    }
    sc.avg = Math.floor(sc.weekly / 7 * 100) / 100; sc.runway = sc.balance / sc.avg;
    sc.tone = sc.runway < 3 ? "fail" : sc.runway < 7 ? "warn" : "ok";
    sc.mcost = MODELS.map(function (m, i) { return r2(sum(def.perDay.map(function (c) { return c[i]; }))); });
    sc.mstat = sc.mcost.map(function (c, i) { return modelStats(i, c); });
    sc.dtok = def.perDay.map(function (c) { return c.map(function (x, i) { return x / MODELS[i].price * 1e6; }); });
    sc.order = MODELS.map(function (_, i) { return i; }).sort(function (a, b) { return sc.mcost[b] - sc.mcost[a]; });
    return sc;
  }
  var SCN = { normal: build(DEFS.normal), low: build(DEFS.low), big: build(DEFS.big) };
  function runwayTxt(sc) { return "약 " + (sc.runway >= 10 ? String(Math.round(sc.runway)) : sc.runway.toFixed(1)) + "일"; }
  function runwayDate(sc) { return md(dateAt(Math.round(sc.runway))); }
  function topModel(sc, d) { var c = sc.perDay[d], b = 0; c.forEach(function (x, i) { if (x > c[b]) b = i; }); return b; }
  function curveColor(sc) { return sc.tone === "ok" ? "var(--wb-primary)" : sc.tone === "warn" ? "var(--wb-warn)" : "var(--wb-fail)"; }

  // ---------------------------------------------------------------- state
  var S = { variant: "F", scn: "normal", w: "680", g1: true, theme: "dark", period: "7d", metric: "cost", cDay: -1, dOpen: false, eOpen: false, fMode: "ribbon", fAxis: "dyn", fPin: null };
  var pending = [], timers = [];

  // ---------------------------------------------------------------- tooltip
  var tipEl = el("div", "tip"); tipEl.hidden = true; doc.body.appendChild(tipEl);
  function tipNode(title, rows, foot) {
    var n = el("div", "tp");
    if (title) n.appendChild(el("div", "tp-t", title));
    rows.forEach(function (r) {
      var d = el("div", "tp-r");
      if (r.m !== undefined) { var dot = el("i", "dot"); dot.style.background = "var(--" + MODELS[r.m].k + ")"; d.appendChild(dot); }
      d.appendChild(el("span", "tp-l", r.l)); d.appendChild(el("b", "tp-v" + (r.c ? " " + r.c : ""), r.v)); n.appendChild(d);
    });
    if (foot) n.appendChild(el("div", "tp-f", foot));
    return n;
  }
  function showTip(node, x, y) {
    clear(tipEl); tipEl.appendChild(node); tipEl.hidden = false;
    var r = tipEl.getBoundingClientRect(), left = x + 12, top = y - r.height - 12;
    if (left + r.width > innerWidth - 6) left = x - r.width - 12;
    if (left < 6) left = 6;
    if (top < 6) top = y + 16;
    tipEl.style.left = left + "px"; tipEl.style.top = top + "px";
  }
  function hideTip() { tipEl.hidden = true; }
  function svgClient(svg, W, H, x, y) { var r = svg.getBoundingClientRect(); return [r.left + x * r.width / W, r.top + y * r.height / H]; }

  // ---------------------------------------------------------------- hover link (model highlight)
  function Link() { this.hi = null; this.subs = []; }
  Link.prototype.set = function (k) { if (k === this.hi) return; this.hi = k; this.subs.forEach(function (f) { f(k); }); };

  // ---------------------------------------------------------------- donut
  function arcPath(cx, cy, r0, r1, a0, a1) {
    var large = (a1 - a0) > Math.PI ? 1 : 0;
    function p(r, a) { return [cx + r * Math.sin(a), cy - r * Math.cos(a)]; }
    var s0 = p(r1, a0), e0 = p(r1, a1), s1 = p(r0, a1), e1 = p(r0, a0);
    function f(v) { return v.toFixed(2); }
    return "M" + f(s0[0]) + " " + f(s0[1]) + "A" + r1 + " " + r1 + " 0 " + large + " 1 " + f(e0[0]) + " " + f(e0[1]) +
      "L" + f(s1[0]) + " " + f(s1[1]) + "A" + r0 + " " + r0 + " 0 " + large + " 0 " + f(e1[0]) + " " + f(e1[1]) + "Z";
  }
  function Donut(size, thick, o) {
    var self = this; this.size = size; this.r1 = size / 2 - 3; this.r0 = this.r1 - thick; this.o = o || {};
    this.svg = sv("svg", { "class": "dsvg", viewBox: "0 0 " + size + " " + size, width: size, height: size, role: "img", "aria-label": this.o.label || "모델별 비중" });
    this.paths = MODELS.map(function (m, i) {
      var p = sv("path", { "class": "dslice", "data-m": i, fill: "var(--" + m.k + ")" });
      p.style.transformOrigin = size / 2 + "px " + size / 2 + "px";
      p.addEventListener("pointerenter", function (e) { if (self.o.onEnter) self.o.onEnter(i, e); });
      p.addEventListener("pointermove", function (e) { if (self.o.onMove) self.o.onMove(i, e); });
      p.addEventListener("pointerleave", function () { if (self.o.onLeave) self.o.onLeave(i); });
      self.svg.appendChild(p); return p;
    });
    this.t1 = sv("text", { x: size / 2, y: size / 2 - 3, "class": "dc1" }); this.t2 = sv("text", { x: size / 2, y: size / 2 + 13, "class": "dc2" });
    this.svg.appendChild(this.t1); this.svg.appendChild(this.t2);
    this.fr = MODELS.map(function () { return 0; }); this.raf = 0;
  }
  Donut.prototype.center = function (a, b) { this.t1.textContent = a; this.t2.textContent = b; };
  Donut.prototype.setHi = function (k) {
    this.paths.forEach(function (p, i) { p.classList.toggle("is-dim", k !== null && i !== k); p.classList.toggle("is-hi", k !== null && i === k); });
  };
  function norm(v) { var t = sum(v) || 1; return v.map(function (x) { return x / t; }); }
  Donut.prototype.render = function (fr) {
    var acc = 0, nz = fr.filter(function (x) { return x > .0005; }).length, gap = nz > 1 ? .03 : 0, TAU = Math.PI * 2, self = this;
    fr.forEach(function (f, i) {
      var a0 = acc * TAU, a1 = (acc + f) * TAU; acc += f;
      if (f <= .0005) { self.paths[i].setAttribute("d", ""); return; }
      var s = a0 + gap / 2, e = a1 - gap / 2; if (e - s < .01) e = s + .01; if (e - s > TAU - .0005) e = s + TAU - .0005;
      self.paths[i].setAttribute("d", arcPath(self.size / 2, self.size / 2, self.r0, self.r1, s, e));
    });
    this.fr = fr;
  };
  Donut.prototype.to = function (vals, ms) {
    var from = this.fr.slice(), to = norm(vals), self = this, t0 = null;
    cancelAnimationFrame(this.raf);
    if (REDUCED || !ms) { this.render(to); return; }
    function step(t) {
      if (t0 === null) t0 = t; var k = Math.min(1, (t - t0) / ms), e = 1 - Math.pow(1 - k, 3);
      self.render(from.map(function (f, i) { return f + (to[i] - f) * e; }));
      if (k < 1) self.raf = requestAnimationFrame(step);
    }
    this.raf = requestAnimationFrame(step);
  };

  // ---------------------------------------------------------------- shared chunks
  function badge(k, t) { var b = el("span", "hb", t); b.setAttribute("data-k", k); return b; }
  function orHead(sc) {
    var h = el("div", "or-h"); h.appendChild(badge("or", "OR")); h.appendChild(el("span", "nm", "OpenRouter"));
    h.appendChild(el("span", "pill sm " + (sc.free ? "warn" : "ok") + " dot", sc.free ? "무료 티어" : "유료 크레딧"));
    h.appendChild(el("span", "pill sm", sc.limitRemaining == null ? "키 한도 없음" : "키 한도 잔여 " + usd(sc.limitRemaining)));
    return h;
  }
  function alertBanner(sc) {
    if (sc.tone === "ok") return null;
    var b = el("div", "rbanner " + (sc.tone === "fail" ? "fail" : "warn")); b.setAttribute("role", "status");
    var s = sv("svg", { "class": "ic", viewBox: "0 0 24 24" }); s.appendChild(sv("path", { d: "M12 8v5" })); s.appendChild(sv("path", { d: "M12 16.5v.5" })); b.appendChild(s);
    var t = el("span"); t.appendChild(el("b", "", "잔고 부족 · "));
    t.appendChild(doc.createTextNode(usd(sc.balance) + " 남음 — 현재 속도(" + usd(sc.avg) + "/일)로 " + runwayTxt(sc) + " 내 소진 예상. 충전이 필요합니다."));
    b.appendChild(t); return b;
  }
  function oaiNode(sc, compact) {
    var o = sc.oai, n = el("div", compact ? "estrip" : "oai" + (o.paused ? " paused" : ""));
    n.appendChild(badge("wo", "WO")); n.appendChild(el("span", "nm", "Werk OpenAI"));
    n.appendChild(el("span", "pill sm dot " + (o.paused ? "warn" : "ok"), o.paused ? "플랜 일시중지" : "ChatGPT 플랜 통합"));
    n.appendChild(el("span", "tk", (compact ? "· " : "") + tok(o.tokens) + " tok"));
    if (!compact) n.appendChild(el("span", "est", "≈" + usd(o.cost) + " 추정 · 플랜 포함 (별도 과금 없음)"));
    n.addEventListener("pointerenter", function (e) {
      showTip(tipNode("Werk OpenAI · 모델별 토큰", o.models.map(function (m) { return { l: m[0], v: tok(m[1]) + " · ≈" + usd(m[2]) }; }), o.paused ? "플랜 한도 도달 — 리셋까지 일시중지" : "ChatGPT/Codex 플랜에 통합 — 비용은 추정치"), e.clientX, e.clientY);
    });
    n.addEventListener("pointermove", function (e) { showTip(tipEl.firstChild, e.clientX, e.clientY); });
    n.addEventListener("pointerleave", hideTip);
    return n;
  }
  function panel(title, sub) {
    var p = el("div", "cpanel"), h = el("div", "cp-h"); h.appendChild(el("span", "cp-t", title)); if (sub) h.appendChild(el("span", "cp-s", sub));
    p.appendChild(h); var body = el("div", "cp-body"); p.appendChild(body); return { el: p, head: h, body: body };
  }
  function niceStep(raw) { var p = Math.pow(10, Math.floor(Math.log10(raw))), f = raw / p; return (f <= 1 ? 1 : f <= 2 ? 2 : f <= 2.5 ? 2.5 : f <= 5 ? 5 : 10) * p; }
  function pillBtn(cls, text) { var b = el("button", cls, text); b.type = "button"; return b; }
  function dotNode(i) { var d = el("i", "mdot"); d.style.background = "var(--" + MODELS[i].k + ")"; return d; }
  function legendRows(sc, o) { // sortable model legend; returns {el, rows, update(metric)}
    var box = el("div", "lg"), rows = [], list = o.list || sc.order;
    list.forEach(function (i) {
      var r = el(o.btn ? "button" : "div", "lr" + (o.btn ? " btn" : "")); if (o.btn) r.type = "button";
      r.appendChild(dotNode(i)); r.appendChild(el("span", "n", MODELS[i].short)); r.appendChild(el("span", "v")); r.appendChild(el("span", "p"));
      r.addEventListener("pointerenter", function () { o.link && o.link.set(i); }); r.addEventListener("pointerleave", function () { o.link && o.link.set(null); });
      if (o.onClick) r.addEventListener("click", function () { o.onClick(i); });
      box.appendChild(r); rows.push({ i: i, el: r });
    });
    function update(metric) {
      var vals = MODELS.map(function (_, i) { return metric === "cost" ? sc.mcost[i] : sc.mstat[i].tokens; }), t = sum(vals);
      rows.forEach(function (r) { r.el.children[2].textContent = metric === "cost" ? usd(vals[r.i]) : tok(vals[r.i]); r.el.children[3].textContent = pct(vals[r.i] / t); });
    }
    update(o.metric || "cost");
    if (o.link) o.link.subs.push(function (k) { rows.forEach(function (r) { r.el.classList.toggle("is-hi", k === r.i); r.el.classList.toggle("is-dim", k !== null && k !== r.i); }); });
    return { el: box, rows: rows, update: update };
  }
  function modelTable(sc) {
    var w = el("div", "tblw"), t = el("table", "mt"), th = el("thead"), tr = el("tr");
    ["모델", "요청", "토큰", "비용"].forEach(function (h) { tr.appendChild(el("th", "", h)); }); th.appendChild(tr); t.appendChild(th);
    var tb = el("tbody");
    sc.order.forEach(function (i) {
      var st = sc.mstat[i], r = el("tr"), c0 = el("td"); c0.appendChild(dotNode(i)); c0.appendChild(el("span", "", MODELS[i].name)); r.appendChild(c0);
      r.appendChild(el("td", "", st.req.toLocaleString("ko-KR")));
      var ct = el("td", "tkc", tok(st.tokens));
      ct.addEventListener("pointerenter", function (e) { showTip(tipNode(MODELS[i].name, [{ l: "입력", v: tok(st.tin) }, { l: "출력", v: tok(st.tout) }, { l: "캐시", v: tok(st.tcache) }, { l: "추론", v: tok(st.treason) }]), e.clientX, e.clientY); });
      ct.addEventListener("pointerleave", hideTip); r.appendChild(ct);
      r.appendChild(el("td", "", usd(sc.mcost[i]))); tb.appendChild(r);
    });
    var s = el("tr", "sum"); s.appendChild(el("td", "", "합계 (7일)")); s.appendChild(el("td", "", sum(sc.mstat.map(function (x) { return x.req; })).toLocaleString("ko-KR")));
    s.appendChild(el("td", "", tok(sum(sc.mstat.map(function (x) { return x.tokens; }))))); s.appendChild(el("td", "", usd(sc.weekly))); tb.appendChild(s);
    t.appendChild(tb); w.appendChild(t); return w;
  }

  // ---------------------------------------------------------------- balance chart (A, E)
  var gid = 0;
  function balanceChart(box, sc, o) {
    var W = Math.max(220, Math.round(box.clientWidth)), H = o.H, L = o.yAxis ? 36 : 6, R = 18, T = o.compact ? 8 : 14, B = o.compact ? 17 : 21, XM = 11;
    var plotW = W - L - R, X = function (x) { return L + x / XM * plotW; };
    var maxV = Math.max.apply(null, sc.pts.map(function (p) { return p.v; }));
    var step = niceStep(maxV / (o.compact ? 2 : 3)), ymax = Math.ceil(maxV * 1.04 / step) * step;
    var Y = function (v) { return H - B - v / ymax * (H - B - T); };
    var col = curveColor(sc), id = "bg" + (++gid);
    var svg = sv("svg", { "class": "csvg", viewBox: "0 0 " + W + " " + H, role: "img", "aria-label": "잔고 소진 곡선: 7일 실측과 4일 전망" });
    var defs = sv("defs"), lg = sv("linearGradient", { id: id, x1: 0, y1: 0, x2: 0, y2: 1 });
    lg.appendChild(sv("stop", { offset: "0%", "stop-color": col, "stop-opacity": .32 })); lg.appendChild(sv("stop", { offset: "100%", "stop-color": col, "stop-opacity": 0 }));
    defs.appendChild(lg); svg.appendChild(defs);
    svg.appendChild(sv("rect", { "class": "fut", x: X(7), y: T - 4, width: X(XM) - X(7), height: H - B - T + 4 }));
    for (var v = 0; v <= ymax + .001; v += step) {
      svg.appendChild(sv("line", { "class": "gl", x1: L, x2: W - R, y1: Y(v), y2: Y(v) }));
      if (o.yAxis) svg.appendChild(sv("text", { x: L - 6, y: Y(v) + 3, "text-anchor": "end" }, usd(v, 0)));
    }
    if (sc.tone !== "ok" && ymax > 10) {
      svg.appendChild(sv("line", { x1: L, x2: W - R, y1: Y(10), y2: Y(10), stroke: "var(--wb-fail)", "stroke-width": 1, "stroke-dasharray": "3 3", opacity: .6 }));
      svg.appendChild(sv("text", { x: L + 3, y: Y(10) - 3, style: "fill:var(--wb-fail);font-weight:700" }, "경고선 $10"));
    }
    svg.appendChild(sv("line", { "class": "now", x1: X(7), x2: X(7), y1: T - 4, y2: H - B }));
    if (!o.compact) svg.appendChild(sv("text", { x: X(7) + 4, y: T + 4, style: "fill:var(--wb-dim);font-weight:700" }, "전망 →"));
    var colW = plotW / XM;
    for (var xi = 1; xi <= XM; xi++) {
      var dd = dateAt(xi - 7), lbl = colW >= 34 ? md(dd) : String(dd.d);
      svg.appendChild(sv("text", { x: X(xi), y: H - (o.compact ? 4 : 6), "text-anchor": "middle", "class": xi === 7 ? "xl-t" : xi > 7 ? "xl-f" : "" }, lbl));
    }
    var d = sc.pts.map(function (p, i) { return (i ? "L" : "M") + X(p.x).toFixed(1) + " " + Y(p.v).toFixed(1); }).join("");
    svg.appendChild(sv("path", { d: d + "L" + X(7).toFixed(1) + " " + Y(0).toFixed(1) + "L" + X(0).toFixed(1) + " " + Y(0).toFixed(1) + "Z", fill: "url(#" + id + ")" }));
    svg.appendChild(sv("path", { d: d, fill: "none", stroke: col, "stroke-width": o.compact ? 2 : 2.2, "stroke-linejoin": "round", "stroke-linecap": "round" }));
    var e6 = sc.end[6], dx = Math.min(4, sc.runway), fv = Math.max(0, e6 - sc.avg * dx);
    svg.appendChild(sv("path", { d: "M" + X(7).toFixed(1) + " " + Y(e6).toFixed(1) + "L" + X(7 + dx).toFixed(1) + " " + Y(fv).toFixed(1), fill: "none", stroke: col, "stroke-width": 1.8, "stroke-dasharray": "5 4", "stroke-linecap": "round", opacity: .9 }));
    if (sc.runway <= 4) {
      svg.appendChild(sv("circle", { cx: X(7 + dx), cy: Y(0), r: 3.4, fill: "var(--wb-fail)", stroke: "var(--pbg)", "stroke-width": 1.5 }));
      svg.appendChild(sv("text", { "class": "zt", x: X(7 + dx), y: Y(0) - 7, "text-anchor": "middle" }, "$0 · " + runwayDate(sc)));
    }
    sc.pts.forEach(function (p) {
      if (p.up) {
        var left = X(p.x) - L > 78;
        svg.appendChild(sv("text", { "class": "up", x: X(p.x) + (left ? -6 : 6), y: Y(p.v) + 3, "text-anchor": left ? "end" : "start" }, "▲ +" + usd(p.up, 0) + " 충전"));
      } else if (p.x >= 1) svg.appendChild(sv("circle", { cx: X(p.x), cy: Y(p.v), r: p.x === 7 ? 4 : 2.4, fill: col, stroke: "var(--pbg)", "stroke-width": 1.5 }));
    });
    var cr = sv("line", { "class": "crs", y1: T - 4, y2: H - B }), cd = sv("circle", { r: 4.6, fill: "var(--wb-card)", stroke: col, "stroke-width": 2 });
    cr.style.display = cd.style.display = "none"; svg.appendChild(cr); svg.appendChild(cd);
    var hit = sv("rect", { x: L - 4, y: 0, width: plotW + R + 4, height: H, fill: "transparent" }); hit.style.cursor = "crosshair"; svg.appendChild(hit);
    function show(i) {
      var vv, rows = [], title, dd2 = dateAt(i - 7), pc;
      if (i <= 7) {
        vv = i === 0 ? sc.start : sc.end[i - 1];
        title = i === 0 ? md(dateAt(-6)) + " 시작 잔고" : mdw(dd2) + " 마감";
        rows.push({ l: i === 0 ? "시작 잔고" : "마감 잔고", v: usd(vv) });
        if (i > 0) {
          rows.push({ l: "그날 소모", v: "−" + usd(sc.tot[i - 1]), c: "neg" });
          if (sc.topups[i - 1]) rows.push({ l: "충전", v: "+" + usd(sc.topups[i - 1], 0), c: "pos" });
          var tm = topModel(sc, i - 1); rows.push({ m: tm, l: "Top 모델", v: MODELS[tm].short + " " + usd(sc.perDay[i - 1][tm]) });
        }
      } else {
        vv = Math.max(0, e6 - sc.avg * (i - 7)); title = md(dd2) + " (전망)";
        rows.push({ l: "예상 잔고", v: usd(vv) }); rows.push({ l: "일평균 소모", v: "−" + usd(sc.avg), c: "neg" });
      }
      cr.style.display = cd.style.display = ""; cr.setAttribute("x1", X(i)); cr.setAttribute("x2", X(i)); cd.setAttribute("cx", X(i)); cd.setAttribute("cy", Y(vv));
      pc = svgClient(svg, W, H, X(i), Y(vv)); showTip(tipNode(title, rows), pc[0], pc[1]);
    }
    hit.addEventListener("pointermove", function (ev) {
      var r = svg.getBoundingClientRect(), px = (ev.clientX - r.left) * W / r.width;
      show(Math.max(0, Math.min(XM, Math.round((px - L) / plotW * XM))));
    });
    hit.addEventListener("pointerleave", function () { cr.style.display = cd.style.display = "none"; hideTip(); });
    clear(box); box.appendChild(svg);
  }

  // ---------------------------------------------------------------- bars chart (B)
  function barsChart(box, sc, metric, link) {
    var W = Math.max(220, Math.round(box.clientWidth)), H = W < 400 ? 226 : 188, L = 34, R = 4, T = 16, B = 40;
    var val = function (d, m) { return metric === "cost" ? sc.perDay[d][m] : sc.dtok[d][m]; };
    var totals = sc.perDay.map(function (_, d) { return sum(MODELS.map(function (_, m) { return val(d, m); })); });
    var step = niceStep(Math.max.apply(null, totals) / 3), ymax = Math.ceil(Math.max.apply(null, totals) * 1.04 / step) * step;
    var Y = function (v) { return H - B - v / ymax * (H - B - T); }, colW = (W - L - R) / 7, bw = Math.min(30, colW * .6);
    var fmtV = function (v, ax) { return metric === "cost" ? usd(v, ax ? 0 : 2) : tok(v); };
    var svg = sv("svg", { "class": "csvg", viewBox: "0 0 " + W + " " + H, role: "img", "aria-label": "7일 일별 모델 누적 소모" });
    for (var v = 0; v <= ymax + .001; v += step) {
      svg.appendChild(sv("line", { "class": "gl", x1: L, x2: W - R, y1: Y(v), y2: Y(v) }));
      svg.appendChild(sv("text", { x: L - 5, y: Y(v) + 3, "text-anchor": "end" }, v === 0 ? "0" : fmtV(v, true)));
    }
    var segs = [];
    for (var d = 0; d < 7; d++) {
      (function (d) {
        var cx = L + colW * (d + .5), x0 = cx - bw / 2, acc = 0, dd = dateAt(d - 6), col = sv("g");
        col.appendChild(sv("rect", { x: L + colW * d, y: 0, width: colW, height: H - B + 4, fill: "transparent", "data-day": d }));
        MODELS.forEach(function (M, m) {
          var vv = val(d, m); if (vv <= 0) return;
          var y1 = Y(acc), y2 = Y(acc + vv); acc += vv;
          var r = sv("rect", { "class": "seg", x: x0, y: y2, width: bw, height: Math.max(.8, y1 - y2), rx: 1.5, fill: "var(--" + M.k + ")", "data-m": m });
          r.addEventListener("pointermove", function (e) {
            link.set(m);
            showTip(tipNode(mdw(dd) + " · " + M.short, [
              { m: m, l: metric === "cost" ? "비용" : "토큰", v: fmtV(vv) }, { l: "그날 비중", v: pct(vv / totals[d]) }, { l: "그날 합계", v: fmtV(totals[d]) }]), e.clientX, e.clientY);
          });
          r.addEventListener("pointerleave", function () { link.set(null); hideTip(); });
          segs.push(r); col.appendChild(r);
        });
        svg.appendChild(col);
        col.firstChild.addEventListener("pointermove", function (e) {
          link.set(null);
          var rows = sc.order.map(function (m) { return { m: m, l: MODELS[m].short, v: fmtV(val(d, m)) }; });
          rows.push({ l: "합계", v: fmtV(totals[d]) }); if (sc.topups[d]) rows.push({ l: "충전", v: "+" + usd(sc.topups[d], 0), c: "pos" });
          showTip(tipNode(mdw(dd), rows, "마감 잔고 " + usd(sc.end[d])), e.clientX, e.clientY);
        });
        col.firstChild.addEventListener("pointerleave", hideTip);
        svg.appendChild(sv("text", { "class": "tot", x: cx, y: Y(totals[d]) - 4, "text-anchor": "middle" }, fmtV(totals[d])));
        svg.appendChild(sv("text", { x: cx, y: H - B + 13, "text-anchor": "middle", "class": d === 6 ? "xl-t" : "" }, colW >= 44 ? md(dd) : String(dd.d)));
        svg.appendChild(sv("text", { x: cx, y: H - B + 24, "text-anchor": "middle", "class": d === 6 ? "xl-t" : "" }, dd.wd));
        if (sc.topups[d]) svg.appendChild(sv("text", { "class": "up", x: cx, y: H - B + 36, "text-anchor": "middle" }, "▲ +" + usd(sc.topups[d], 0)));
      })(d);
    }
    clear(box); box.appendChild(svg);
    return { segs: segs };
  }

  // ---------------------------------------------------------------- group 1 context
  function g1Node() {
    var sec = el("section", "grp"), hd = el("div", "grp-h"); hd.appendChild(el("span", "grp-n", "①"));
    var t = el("span", "grp-t", "외부 CLI 하네스 플랜 · 슬롯"); t.appendChild(el("small", "", "리셋형 한도 — 컨텍스트")); hd.appendChild(t); sec.appendChild(hd);
    var rows = el("div", "rows");
    function cell(k, p, dl, el_, rs, kc) {
      var c = el("div", "nc"), tt = el("div", "nc-t");
      tt.appendChild(el("span", "nc-k", k)); tt.appendChild(el("span", "nc-n", p + "%"));
      tt.appendChild(el("span", "nc-p " + (dl > 0 ? "over" : "under"), (dl > 0 ? "+" : "−") + Math.abs(dl) + "%")); tt.appendChild(el("span", "nc-r", "↻ " + rs)); c.appendChild(tt);
      var mg = el("div", "mg"); mg.style.setProperty("--kc", kc);
      var f1 = el("i", "f1"); f1.style.width = Math.min(p, el_) + "%"; mg.appendChild(f1);
      if (p > el_) { var f2 = el("i", "f2"); f2.style.left = el_ + "%"; f2.style.width = (p - el_) + "%"; mg.appendChild(f2); }
      var nw = el("i", "nw"); nw.style.left = el_ + "%"; mg.appendChild(nw); c.appendChild(mg); return c;
    }
    [["claude", "Cl", "Claude", [38, -12, 50, "3h 12m"], [54, 6, 48, "화 09:00"], "var(--k-claude)"],
     ["codex", "Cx", "Codex", [22, -18, 40, "1h 48m"], [61, 9, 52, "수 14:00"], "var(--k-codex)"],
     ["agyg", "Ag·G", "Gemini", [12, -22, 34, "2h 05m"], [30, -14, 44, "금 18:30"], "var(--k-agyg)"]].forEach(function (r) {
      var row = el("div", "hr"), id = el("div", "hr-id"); id.appendChild(badge(r[0], r[1])); id.appendChild(el("span", "hr-name", r[2])); row.appendChild(id);
      row.appendChild(cell("5H", r[3][0], r[3][1], r[3][2], r[3][3], r[5])); row.appendChild(cell("7D", r[4][0], r[4][1], r[4][2], r[4][3], r[5])); rows.appendChild(row);
    });
    sec.appendChild(rows);
    var ph = el("div", "ph"); ph.style.marginTop = "6px"; ph.appendChild(el("b", "", "5H · 7D 통합 그래프")); ph.appendChild(el("span", "", "(컨텍스트 — 이 목업에서는 생략)")); sec.appendChild(ph);
    return sec;
  }

  // ================================================================ variant A — balance burn-down
  function varA(sc) {
    var root = el("div", "g2"); root.appendChild(orHead(sc)); var ab = alertBanner(sc); if (ab) root.appendChild(ab);
    var kpi = el("div", "kpi"), k1 = el("div", "kpi-main"); k1.appendChild(el("span", "kpi-k", "OpenRouter 잔고"));
    k1.appendChild(el("span", "kpi-v " + (sc.tone === "ok" ? "" : sc.tone), usd(sc.balance)));
    k1.appendChild(el("span", "kpi-sub", "총 충전 " + usd(sc.total) + " · 누적 사용 " + usd(sc.used))); kpi.appendChild(k1);
    var k2 = el("div", "kpi-d"), pills = el("div", "pills3"), dv = el("span", "kpi-dv"), dvs = el("small");
    var P = { today: ["오늘", sc.daily], "7d": ["7일", sc.weekly], "30d": ["30일", sc.monthly] };
    function setP(k) {
      S.period = k; dv.textContent = "−" + usd(P[k][1]); dvs.textContent = "충전액의 " + pct(P[k][1] / sc.total, 1);
      Array.prototype.forEach.call(pills.children, function (b) { b.setAttribute("aria-pressed", String(b.getAttribute("data-k") === k)); });
    }
    [["today", "오늘"], ["7d", "7일"], ["30d", "30일"]].forEach(function (p) {
      var b = pillBtn("", p[1]); b.setAttribute("data-k", p[0]); b.addEventListener("click", function () { setP(p[0]); }); pills.appendChild(b);
    });
    dv.appendChild(dvs); k2.appendChild(pills); k2.appendChild(dv); kpi.appendChild(k2); root.appendChild(kpi);
    // dv.textContent reset would drop <small>; rebuild as two nodes
    dv.removeChild(dvs); var dvw = el("div"); dvw.style.cssText = "display:flex;align-items:baseline;gap:4px;white-space:nowrap";
    k2.removeChild(dv); dvw.appendChild(dv); dvw.appendChild(dvs); k2.appendChild(dvw); setP(S.period);
    var pn = panel("잔고 소진 곡선", "7일 실측 + 4일 전망"); pn.head.appendChild(el("span", "rsp"));
    pn.head.appendChild(el("span", "rw " + (sc.tone === "ok" ? "" : sc.tone), "~" + usd(sc.avg) + "/일 · " + runwayTxt(sc) + " 남음"));
    var keys = el("div", "keys"), kk = [["M0 4H20", "", "실측"], ["M0 4H20", "5 4", "전망"]];
    kk.forEach(function (k) { var s = el("span"), g = sv("svg", { viewBox: "0 0 20 8" }); g.appendChild(sv("path", { d: k[0], stroke: curveColor(sc), "stroke-width": 2, fill: "none", "stroke-dasharray": k[1] })); s.appendChild(g); s.appendChild(doc.createTextNode(k[2])); keys.appendChild(s); });
    if (Object.keys(sc.topups).length) { var s = el("span", "", "▲ 충전"); s.style.cssText = "color:var(--wb-ok);font-weight:700"; keys.appendChild(s); }
    pn.el.insertBefore(keys, pn.body);
    pending.push(function () { balanceChart(pn.body, sc, { H: 172, yAxis: true }); });
    root.appendChild(pn.el); root.appendChild(oaiNode(sc, false)); return root;
  }

  // ================================================================ variant B — stacked bars + linked donut
  function varB(sc) {
    var root = el("div", "g2"), link = new Link(); root.appendChild(orHead(sc)); var ab = alertBanner(sc); if (ab) root.appendChild(ab);
    var st = el("div", "bstrip"), bb = el("div", "bbal"), bt = el("div", "bbal-t");
    bt.appendChild(el("b", sc.tone === "ok" ? "" : sc.tone, usd(sc.balance))); bt.appendChild(el("span", "", "/ " + usd(sc.total) + " 남음 · " + pct(sc.balance / sc.total, 1)));
    bb.appendChild(bt); var tr = el("div", "btrack " + (sc.tone === "ok" ? "" : sc.tone)), fi = el("i"); fi.style.width = Math.max(1.5, sc.balance / sc.total * 100) + "%"; tr.appendChild(fi); bb.appendChild(tr);
    st.appendChild(bb); st.appendChild(oaiNode(sc, true)); root.appendChild(st);
    var grid = el("div", "bgrid"), left = panel("일별 소모", "모델별 누적 · 7일"), right = el("div", "cpanel"), rh = el("div", "cp-h");
    var seg = el("div", "axis-seg"); seg.setAttribute("role", "tablist"); rh.appendChild(el("span", "cp-t", "모델 비중")); rh.appendChild(el("span", "rsp")); rh.appendChild(seg); right.appendChild(rh);
    var dwrap = el("div", "bdon");
    var donut = new Donut(124, 20, {
      onEnter: function (i) { link.set(i); }, onLeave: function () { link.set(null); hideTip(); },
      onMove: function (i, e) { var v = S.metric === "cost" ? sc.mcost[i] : sc.mstat[i].tokens, t = sum(MODELS.map(function (_, j) { return S.metric === "cost" ? sc.mcost[j] : sc.mstat[j].tokens; })); showTip(tipNode(MODELS[i].name, [{ m: i, l: S.metric === "cost" ? "비용" : "토큰", v: S.metric === "cost" ? usd(v) : tok(v) }, { l: "비중", v: pct(v / t, 1) }]), e.clientX, e.clientY); }
    });
    dwrap.appendChild(donut.svg);
    var leg = legendRows(sc, { link: link, metric: S.metric }); dwrap.appendChild(leg.el); right.appendChild(dwrap);
    var barsRef = null;
    function centerDefault() { donut.center("7일 합계", S.metric === "cost" ? usd(sc.weekly) : tok(sum(sc.mstat.map(function (x) { return x.tokens; })))); }
    function vals() { return MODELS.map(function (_, i) { return S.metric === "cost" ? sc.mcost[i] : sc.mstat[i].tokens; }); }
    link.subs.push(function (k) {
      donut.setHi(k);
      if (barsRef) barsRef.segs.forEach(function (r) { r.classList.toggle("is-dim", k !== null && Number(r.getAttribute("data-m")) !== k); });
      if (k === null) centerDefault(); else { var v = vals()[k]; donut.center(MODELS[k].short.replace("Claude ", ""), S.metric === "cost" ? usd(v) : tok(v)); }
    });
    function drawBars() { barsRef = barsChart(left.body, sc, S.metric, link); link.subs[link.subs.length - 1](link.hi); }
    [["cost", "비용($)"], ["tok", "토큰"]].forEach(function (m) {
      var b = pillBtn("as-opt" + (S.metric === m[0] ? " is-on" : ""), m[1]); b.setAttribute("role", "tab"); b.setAttribute("aria-selected", String(S.metric === m[0]));
      b.addEventListener("click", function () {
        S.metric = m[0]; Array.prototype.forEach.call(seg.children, function (x) { var on = x === b; x.classList.toggle("is-on", on); x.setAttribute("aria-selected", String(on)); });
        donut.to(vals(), 420); leg.update(S.metric); centerDefault(); drawBars();
      }); seg.appendChild(b);
    });
    grid.appendChild(left.el); grid.appendChild(right); root.appendChild(grid);
    pending.push(function () { donut.render(norm(vals())); centerDefault(); drawBars(); });
    return root;
  }

  // ================================================================ variant C — time-scrubbable pie
  function varC(sc) {
    var root = el("div", "g2"); root.appendChild(orHead(sc)); var ab = alertBanner(sc); if (ab) root.appendChild(ab);
    var pn = el("div", "cpanel"), ph = el("div", "cp-h"); ph.appendChild(el("span", "cp-t", "시계열 파이")); ph.appendChild(el("span", "cp-s", "일 선택 · 호버 미리보기 · 클릭 고정")); ph.appendChild(el("span", "rsp"));
    var play = pillBtn("play"); play.setAttribute("aria-pressed", "false"); ph.appendChild(play); pn.appendChild(ph);
    var strip = el("div", "cstrip"), all = pillBtn("call"); all.appendChild(el("span", "", "전체")); all.appendChild(el("b", "", "7일")); strip.appendChild(all);
    var right = el("div", "cright"), sb = el("div", "sparkbox"), dg = el("div", "dgrid"), chips = [];
    right.appendChild(sb); right.appendChild(dg); strip.appendChild(right); pn.appendChild(strip);
    for (var d = 0; d < 7; d++) {
      (function (d) {
        var dd = dateAt(d - 6), c = pillBtn("dchip"), l = el("span"); l.appendChild(el("span", "md", dd.m + "/")); l.appendChild(doc.createTextNode(dd.d + " " + dd.wd)); c.appendChild(l);
        c.appendChild(el("small", "", usd(sc.tot[d]))); c.setAttribute("aria-label", mdw(dd) + " " + usd(sc.tot[d]));
        c.addEventListener("pointerenter", function () { prev(d); }); c.addEventListener("pointerleave", function () { prev(null); });
        c.addEventListener("click", function () { stop(); pin(S.cDay === d ? -1 : d); }); dg.appendChild(c); chips.push(c);
      })(d);
    }
    var main = el("div", "cmain"), sel = el("div", "csel"), selT = el("span", "t"), selB = el("span", "bal"), selC = el("span"), selU = el("span");
    sel.appendChild(selT); sel.appendChild(selB); sel.appendChild(selC); sel.appendChild(selU); main.appendChild(sel);
    var cdon = el("div", "cdon"), donut = new Donut(132, 22, {
      onMove: function (i, e) { var v = dayVals()[i], t = sum(dayVals()); showTip(tipNode(MODELS[i].name, [{ m: i, l: "비용", v: usd(v) }, { l: "비중", v: pct(v / t, 1) }]), e.clientX, e.clientY); }, onLeave: hideTip
    });
    cdon.appendChild(donut.svg); main.appendChild(cdon);
    var cl = el("div", "cl"), rows = MODELS.map(function (M, i) {
      var r = el("div", "cr"); r.appendChild(dotNode(i)); r.appendChild(el("span", "n", M.short));
      var tr = el("div", "tr"), fi = el("i"); fi.style.background = "var(--" + M.k + ")"; tr.appendChild(fi); r.appendChild(tr); r.appendChild(el("span", "v")); r.appendChild(el("span", "p")); cl.appendChild(r);
      return { fi: fi, v: r.children[3], p: r.children[4], el: r };
    });
    main.appendChild(cl); pn.appendChild(main); root.appendChild(pn); root.appendChild(oaiNode(sc, false));
    var hoverIdx = null, spark = null;
    function dayVals() { var e = hoverIdx !== null ? hoverIdx : S.cDay; return e < 0 ? sc.mcost : sc.perDay[e]; }
    function apply(tween) {
      var e = hoverIdx !== null ? hoverIdx : S.cDay, v = e < 0 ? sc.mcost : sc.perDay[e], t = sum(v), dd = e >= 0 ? dateAt(e - 6) : null;
      donut.to(v, tween ? 520 : 0); donut.center(e < 0 ? "7일 합계" : mdw(dd), usd(t));
      var mx = Math.max.apply(null, v);
      rows.forEach(function (r, i) { r.fi.style.width = (mx ? v[i] / mx * 100 : 0) + "%"; r.v.textContent = usd(v[i]); r.p.textContent = t ? pct(v[i] / t) : "–"; });
      selT.textContent = e < 0 ? "전체 7일 · " + md(dateAt(-6)) + " – " + md(dateAt(0)) : mdw(dd) + (e === 6 ? " · 오늘" : "");
      var before = e < 0 ? sc.start : e === 0 ? sc.start : sc.end[e - 1], after = e < 0 ? sc.end[6] : sc.end[e];
      clear(selB); selB.appendChild(doc.createTextNode("잔고 ")); selB.appendChild(el("b", "", usd(before))); selB.appendChild(doc.createTextNode(" → ")); selB.appendChild(el("b", "", usd(after)));
      selC.className = "pill sm fail"; selC.textContent = "소모 −" + usd(t);
      var up = e < 0 ? sum(Object.keys(sc.topups).map(function (k) { return sc.topups[k]; })) : (sc.topups[e] || 0);
      selU.hidden = !up; selU.className = "pill sm ok"; selU.textContent = "충전 +" + usd(up, 0);
      all.setAttribute("aria-pressed", String(S.cDay < 0)); chips.forEach(function (c, i) { c.setAttribute("aria-pressed", String(S.cDay === i)); c.classList.toggle("is-prev", hoverIdx === i); });
      if (spark) spark.mark(e);
    }
    function prev(i) { hoverIdx = i; apply(true); }
    function pin(i) { S.cDay = i; apply(true); }
    all.addEventListener("click", function () { stop(); pin(-1); });
    all.addEventListener("pointerenter", function () { prev(-1); }); all.addEventListener("pointerleave", function () { prev(null); });
    var tm = null;
    function setPlay(on) {
      play.setAttribute("aria-pressed", String(on)); clear(play);
      var ic = sv("svg", { "class": "ic", viewBox: "0 0 10 10" }); ic.appendChild(on ? sv("path", { d: "M1 1h3v8H1zM6 1h3v8H6z" }) : sv("path", { d: "M2 1l7 4-7 4z" })); play.appendChild(ic);
      play.appendChild(doc.createTextNode(on ? "정지" : "7일 흐름 재생"));
    }
    function stop() { if (tm) { clearInterval(tm); timers = timers.filter(function (x) { return x !== tm; }); tm = null; setPlay(false); } }
    play.addEventListener("click", function () {
      if (tm) { stop(); return; }
      var i = -1; setPlay(true); pin(0); i = 0;
      tm = setInterval(function () { i++; if (i > 6) { stop(); pin(-1); return; } pin(i); }, 1250); timers.push(tm);
    });
    pending.push(function () {
      var W = Math.max(160, Math.round(sb.clientWidth)), H = 62, T = 12, B = 5, cw = W / 7, X = function (i) { return (i + .5) * cw; };
      var pts = [{ x: 0, v: sc.start }].concat(sc.end.map(function (v, i) { return { x: X(i), v: v }; }));
      var all_ = pts.map(function (p) { return p.v; }), lo = Math.min.apply(null, all_), hi = Math.max.apply(null, all_), pad = (hi - lo) * .15 || 1;
      var Y = function (v) { return H - B - (v - lo + pad) / (hi - lo + 2 * pad) * (H - T - B); };
      var svg = sv("svg", { "class": "csvg", viewBox: "0 0 " + W + " " + H, role: "img", "aria-label": "7일 잔고 스파크라인" }), col = curveColor(sc), id = "sp" + (++gid);
      var defs = sv("defs"), lg = sv("linearGradient", { id: id, x1: 0, y1: 0, x2: 0, y2: 1 });
      lg.appendChild(sv("stop", { offset: "0%", "stop-color": col, "stop-opacity": .28 })); lg.appendChild(sv("stop", { offset: "100%", "stop-color": col, "stop-opacity": 0 })); defs.appendChild(lg); svg.appendChild(defs);
      var line = pts.map(function (p, i) { return (i ? "L" : "M") + p.x.toFixed(1) + " " + Y(p.v).toFixed(1); }).join("");
      svg.appendChild(sv("path", { d: line + "L" + W + " " + (H - B) + "L0 " + (H - B) + "Z", fill: "url(#" + id + ")" }));
      var segs = [];
      for (var i = 1; i < pts.length; i++) { var s = sv("path", { d: "M" + pts[i - 1].x.toFixed(1) + " " + Y(pts[i - 1].v).toFixed(1) + "L" + pts[i].x.toFixed(1) + " " + Y(pts[i].v).toFixed(1), fill: "none", stroke: col, "stroke-width": 1.8, "stroke-linecap": "round", opacity: .75 }); svg.appendChild(s); segs.push(s); }
      var vl = sv("line", { y1: 0, y2: H - B, stroke: "var(--wb-fg)", "stroke-width": 1, opacity: .35, "stroke-dasharray": "2 3" }), dots = [];
      svg.appendChild(vl);
      pts.forEach(function (p, i) { if (i) { var c = sv("circle", { cx: p.x, cy: Y(p.v), r: 2.6, fill: col, stroke: "var(--pbg)", "stroke-width": 1.4 }); svg.appendChild(c); dots.push(c); } });
      var ghost = sv("circle", { r: 3.2, fill: "var(--wb-card)", stroke: col, "stroke-width": 1.6 }); svg.appendChild(ghost);
      svg.appendChild(sv("text", { x: 2, y: 9, style: "font-weight:700" }, usd(sc.start))); svg.appendChild(sv("text", { x: W - 2, y: Y(sc.end[6]) < 22 ? 21 : 9, "text-anchor": "end", style: "font-weight:700;fill:" + col }, usd(sc.end[6])));
      Object.keys(sc.topups).forEach(function (k) { svg.appendChild(sv("text", { "class": "up", x: X(Number(k)) - 2, y: Y(sc.end[Number(k)]) - 7, "text-anchor": "middle" }, "▲ +" + usd(sc.topups[k], 0))); });
      for (var d2 = 0; d2 < 7; d2++) (function (d2) {
        var h = sv("rect", { x: cw * d2, y: 0, width: cw, height: H, fill: "transparent" }); h.style.cursor = "pointer";
        h.addEventListener("pointerenter", function () { prev(d2); }); h.addEventListener("pointerleave", function () { prev(null); });
        h.addEventListener("click", function () { stop(); pin(S.cDay === d2 ? -1 : d2); }); svg.appendChild(h);
      })(d2);
      spark = { mark: function (e) {
        segs.forEach(function (s, i) { var on = e < 0 || i === e; s.setAttribute("stroke-width", on && e >= 0 ? 3.4 : 1.8); s.setAttribute("opacity", e < 0 ? .9 : on ? 1 : .35); });
        dots.forEach(function (c, i) { c.setAttribute("r", i === e ? 4.4 : 2.6); });
        if (e < 0) { vl.style.display = ghost.style.display = "none"; } else { vl.style.display = ghost.style.display = ""; vl.setAttribute("x1", X(e)); vl.setAttribute("x2", X(e)); ghost.setAttribute("cx", pts[e].x); ghost.setAttribute("cy", Y(pts[e].v)); }
      } };
      clear(sb); sb.appendChild(svg); donut.render(norm(dayVals())); apply(false);
    });
    setPlay(false); return root;
  }

  // ================================================================ variant D — fuel tank
  function varD(sc) {
    var root = el("div", "g2"), link = new Link(); root.appendChild(orHead(sc)); var ab = alertBanner(sc); if (ab) root.appendChild(ab);
    var tc = el("div", "tankc"), top = el("div", "tk-top");
    top.appendChild(el("b", sc.tone === "ok" ? "" : sc.tone, usd(sc.balance))); top.appendChild(el("span", "", "/ " + usd(sc.total) + " · 잔여 " + pct(sc.balance / sc.total, 1) + " · 연료 탱크")); tc.appendChild(top);
    var tank = el("div", "tank"), older = Math.max(0, sc.used - sc.weekly), P = function (v) { return (v / sc.total * 100) + "%"; };
    tank.style.setProperty("--tc", curveColor(sc));
    var o = el("div", "tk-old"); o.style.width = P(older); tank.appendChild(o);
    function bind(n, fn) { n.addEventListener("pointermove", function (e) { showTip(fn(), e.clientX, e.clientY); }); n.addEventListener("pointerleave", hideTip); }
    bind(o, function () { return tipNode("이전 사용", [{ l: "7일 이전 누적", v: usd(older) }], "충전 대비 " + pct(older / sc.total, 1)); });
    sc.tot.forEach(function (v, i) {
      var s = el("div", "tk-d" + (i === 6 ? " is-today" : "")); s.style.width = P(v); s.style.setProperty("--i", i); tank.appendChild(s);
      bind(s, function () { var dd = dateAt(i - 6), tm = topModel(sc, i); return tipNode(mdw(dd), [{ l: "소모", v: "−" + usd(v), c: "neg" }, { m: tm, l: "Top 모델", v: MODELS[tm].short }], "탱크의 " + pct(v / sc.total, 1)); });
    });
    var rem = el("div", "tk-rem", sc.balance / sc.total >= .18 ? usd(sc.balance) : ""); tank.appendChild(rem);
    bind(rem, function () { return tipNode("남은 크레딧", [{ l: "잔고", v: usd(sc.balance) }, { l: "예상 소진", v: runwayDate(sc) + " (" + runwayTxt(sc) + ")" }]); });
    var res = el("div", "tk-res"); res.style.left = ((sc.total - 10) / sc.total * 100) + "%"; tank.appendChild(res); tc.appendChild(tank);
    var lg = el("div", "tk-lg");
    [["old", "이전 사용 " + usd(older)], ["d", "최근 7일 −" + usd(sc.weekly)], ["res", "경고선 $10"]].forEach(function (x) { var s = el("span"); s.appendChild(el("i", x[0])); s.appendChild(doc.createTextNode(x[1])); lg.appendChild(s); });
    var s2 = el("span"); var sw = el("i"); sw.style.background = curveColor(sc); s2.appendChild(sw); s2.appendChild(doc.createTextNode("잔고 " + usd(sc.balance))); lg.insertBefore(s2, lg.lastChild); tc.appendChild(lg); root.appendChild(tc);
    // model strip
    var ms = el("div", "mstrip"), mh = el("div", "cp-h"); mh.appendChild(el("span", "cp-t", "모델별 소모")); mh.appendChild(el("span", "cp-s", "7일 합계 " + usd(sc.weekly) + " · 호버로 강조")); ms.appendChild(mh);
    var bar = el("div", "mbar"), mlg = el("div", "mlg"), segs = [], items = [];
    sc.order.forEach(function (i) {
      var f = sc.mcost[i] / sc.weekly, s = el("div", "mseg", f >= .09 ? pct(f) : ""); s.style.flex = f + " 1 0"; s.style.background = "var(--" + MODELS[i].k + ")"; bar.appendChild(s); segs.push({ i: i, el: s });
      s.addEventListener("pointerenter", function () { link.set(i); }); s.addEventListener("pointerleave", function () { link.set(null); hideTip(); });
      s.addEventListener("pointermove", function (e) { showTip(tipNode(MODELS[i].name, [{ m: i, l: "비용", v: usd(sc.mcost[i]) }, { l: "비중", v: pct(f, 1) }, { l: "토큰", v: tok(sc.mstat[i].tokens) }]), e.clientX, e.clientY); });
      var li = el("span", "li"); li.appendChild(dotNode(i)); li.appendChild(doc.createTextNode(MODELS[i].short + " ")); li.appendChild(el("b", "", usd(sc.mcost[i]))); mlg.appendChild(li); items.push({ i: i, el: li });
      li.addEventListener("pointerenter", function () { link.set(i); }); li.addEventListener("pointerleave", function () { link.set(null); });
    });
    link.subs.push(function (k) { segs.concat(items).forEach(function (x) { x.el.classList.toggle("is-dim", k !== null && x.i !== k); }); });
    ms.appendChild(bar); ms.appendChild(mlg); root.appendChild(ms);
    // cockpit
    var ck = el("div", "cock");
    [["잔고", usd(sc.balance), "충전액의 " + pct(sc.balance / sc.total, 1), sc.tone === "ok" ? "" : sc.tone],
     ["일평균 소모", usd(sc.avg), "7일 " + usd(sc.weekly) + " ÷ 7", ""],
     ["예상 소진일", runwayDate(sc), runwayTxt(sc) + " 후", sc.tone === "ok" ? "" : sc.tone]].forEach(function (c) {
      var n = el("div", "cc"); n.appendChild(el("span", "k", c[0])); n.appendChild(el("span", "v " + c[3], c[1])); n.appendChild(el("span", "s", c[2])); ck.appendChild(n);
    });
    root.appendChild(ck);
    var eb = pillBtn("expb"); eb.setAttribute("aria-expanded", String(S.dOpen));
    var chev = sv("svg", { "class": "ic", viewBox: "0 0 24 24" }); chev.appendChild(sv("path", { d: "M6 9l6 6 6-6" })); eb.appendChild(chev); eb.appendChild(el("span", "", "모델별 상세")); eb.appendChild(el("span", "cnt dim", "요청 · 토큰 · 비용 (" + MODELS.length + ")"));
    var tw = modelTable(sc); tw.hidden = !S.dOpen;
    eb.addEventListener("click", function () { S.dOpen = !S.dOpen; eb.setAttribute("aria-expanded", String(S.dOpen)); tw.hidden = !S.dOpen; });
    root.appendChild(eb); root.appendChild(tw); root.appendChild(oaiNode(sc, false)); return root;
  }

  // ================================================================ variant E — compact hybrid
  function varE(sc) {
    var root = el("div", "g2"); var ab = alertBanner(sc); if (ab) root.appendChild(ab);
    var grid = el("div", "egrid"), left = el("div", "cpanel"), lh = el("div", "cp-h");
    lh.appendChild(badge("or", "OR")); lh.appendChild(el("span", "cp-t", "OpenRouter")); lh.appendChild(el("span", "pill sm " + (sc.free ? "warn" : "ok") + " dot", sc.free ? "무료" : "유료")); lh.appendChild(el("span", "rsp"));
    lh.appendChild(el("span", "rw " + (sc.tone === "ok" ? "" : sc.tone), "~" + runwayTxt(sc).replace("약 ", "")));
    left.appendChild(lh);
    var hero = el("div", "ehero"); hero.appendChild(el("b", sc.tone === "ok" ? "" : sc.tone, usd(sc.balance))); hero.appendChild(el("span", "dl", "7일 −" + usd(sc.weekly))); hero.appendChild(el("small", "", "~" + usd(sc.avg) + "/일 · " + runwayTxt(sc) + " 남음")); left.appendChild(hero);
    var cb = el("div", "cp-body"); left.appendChild(cb); grid.appendChild(left);
    pending.push(function () { balanceChart(cb, sc, { H: 104, yAxis: false, compact: true }); });
    var right = el("div", "cpanel ecr"), rh = el("div", "cp-h"); rh.appendChild(el("span", "cp-t", "모델 비중")); rh.appendChild(el("span", "cp-s", "7일")); right.appendChild(rh);
    var link = new Link(), body = el("div", "cp-body"), donut = new Donut(98, 15, {
      onEnter: function (i) { link.set(i); }, onLeave: function () { link.set(null); hideTip(); },
      onMove: function (i, e) { showTip(tipNode(MODELS[i].name, [{ m: i, l: "비용", v: usd(sc.mcost[i]) }, { l: "비중", v: pct(sc.mcost[i] / sc.weekly, 1) }]), e.clientX, e.clientY); }
    });
    var tw = el("div", "etab"), tb;
    var leg = legendRows(sc, { link: link, list: sc.order.slice(0, 3), btn: true, metric: "cost", onClick: function () { tb.click(); } });
    // legend % relative to full week (3 of 5 rows)
    link.subs.push(function (k) { donut.setHi(k); if (k === null) donut.center("7일", usd(sc.weekly)); else donut.center(MODELS[k].short.replace("Claude ", "").replace(" Pro", ""), usd(sc.mcost[k])); });
    var col = el("div"); col.style.cssText = "flex:1;min-width:0;display:flex;flex-direction:column;gap:3px";
    col.appendChild(leg.el);
    tb = pillBtn("expb"); tb.style.height = "24px"; tb.setAttribute("aria-expanded", String(S.eOpen));
    var chev = sv("svg", { "class": "ic", viewBox: "0 0 24 24" }); chev.appendChild(sv("path", { d: "M6 9l6 6 6-6" })); tb.appendChild(chev); tb.appendChild(el("span", "", "전체 " + MODELS.length + "개 모델 보기"));
    tw.appendChild(modelTable(sc)); tw.hidden = !S.eOpen;
    tb.addEventListener("click", function () { S.eOpen = !S.eOpen; tb.setAttribute("aria-expanded", String(S.eOpen)); tw.hidden = !S.eOpen; });
    col.appendChild(tb);
    body.appendChild(donut.svg); body.appendChild(col); right.appendChild(body); grid.appendChild(right); grid.appendChild(tw); root.appendChild(grid);
    pending.push(function () { donut.render(norm(sc.mcost)); donut.center("7일", usd(sc.weekly)); });
    var strip = oaiNode(sc, true); strip.appendChild(el("span", "rsp")); var kb = pillBtn("ghost", "OpenRouter 키 관리 →"); kb.title = "설정 → OpenRouter 키 (목업: 이동하지 않음)"; strip.appendChild(kb); root.appendChild(strip);
    return root;
  }

  // ---------------------------------------------------------------- burn chart (F): dynamic Y axis + per-model depletion
  // ctl: { H, axis(): "dyn"|"zero", mode(): "ribbon"|"fall", hi(): model idx|null }
  function burnChart(box, sc, ctl) {
    var W = Math.max(240, Math.round(box.clientWidth)), H = ctl.H, L = 40, R = 8, T = 12, B = 31, XM = 9;
    var plotW = W - L - R, X = function (x) { return L + x / XM * plotW; }, colW = plotW / XM;
    var stack = sc.order, id = "bc" + (++gid), col = curveColor(sc);
    var opening = function (d) { return d === 0 ? sc.start : sc.end[d - 1]; };
    var topv = function (d) { return opening(d) + (sc.topups[d] || 0); };
    var vals = sc.pts.map(function (p) { return p.v; }), lo = Math.min.apply(null, vals), hi = Math.max.apply(null, vals), span = (hi - lo) || 1;
    var e6 = sc.end[6], dxp = Math.min(2, sc.runway), fv = Math.max(0, e6 - sc.avg * dxp);
    var bps = [0].concat(Object.keys(sc.topups).map(Number).filter(function (d) { return d > 0; }).sort(function (a, b) { return a - b; })).concat([7]);
    // The Y axis is a list of value "pieces". Normally one piece (dynamic window or $0..max); when a top-up splits the
    // week into two distant bands, the empty value range between them is collapsed into a labelled axis break.
    function segIv() {
      var raw = [], merged = [];
      for (var si = 0; si < bps.length - 1; si++) {
        var a = bps[si], b = bps[si + 1]; if (b <= a) continue;
        var ceil = topv(a), mn = sc.end[b - 1]; if (b === 7) mn = Math.min(mn, fv);
        var sp = (ceil - mn) || 1; raw.push({ lo: Math.max(0, mn - .18 * sp), hi: ceil + .5 * sp });
      }
      raw.sort(function (p, q) { return p.lo - q.lo; });
      raw.forEach(function (r) { var l = merged[merged.length - 1]; if (l && r.lo - l.hi < .15 * span) l.hi = Math.max(l.hi, r.hi); else merged.push({ lo: r.lo, hi: r.hi }); });
      if (merged.length > 1) merged.forEach(function (p) { p.lo = Math.floor(p.lo); p.hi = Math.ceil(p.hi); p.st = niceStep((p.hi - p.lo) / 3); });
      return merged;
    }
    function rangeFor(axis) {
      if (axis === "zero") { var s0 = niceStep(hi / 3); return { pieces: [{ lo: 0, hi: Math.ceil(hi * 1.04 / s0) * s0, st: s0 }] }; }
      var iv = segIv(); if (iv.length > 1) return { pieces: iv };
      var st = niceStep(span / 4), yl = Math.floor((lo - span * .18) / st) * st, yh = Math.ceil((hi + span * .12) / st) * st;
      return { pieces: [{ lo: yl > 0 ? yl : 0, hi: yh, st: st }] };
    }
    function layout(r, yb) {
      var G = 15, n = r.pieces.length, tot = 0, off = 0, ps = [];
      r.pieces.forEach(function (p) { tot += p.hi - p.lo; });
      var scale = (yb - T - G * (n - 1)) / tot;
      r.pieces.forEach(function (p) { var h = (p.hi - p.lo) * scale; ps.push({ lo: p.lo, hi: p.hi, st: p.st, off: off, h: h }); off += h + G; });
      function Y(v) {
        for (var i = 0; i < ps.length; i++) {
          var p = ps[i];
          if (v <= p.hi + 1e-9) {
            if (v >= p.lo - 1e-9 || i === 0) return yb - p.off - (v - p.lo) * scale;
            var q = ps[i - 1], y0 = yb - q.off - q.h, y1 = yb - p.off, t = (v - q.hi) / (p.lo - q.hi); return y0 + t * (y1 - y0);
          }
        }
        var z = ps[ps.length - 1]; return yb - z.off - (v - z.lo) * scale;
      }
      return { G: G, ps: ps, Y: Y, scale: scale };
    }
    var tgt = rangeFor(ctl.axis()), cur = tgt, raf = 0, api = {}, lab2 = [], bands = [], hv1 = null, hv2 = null;
    var svg = sv("svg", { "class": "csvg fsvg", viewBox: "0 0 " + W + " " + H, role: "img", "aria-label": "잔고 소진 곡선: 모델별 소진분 (동적 Y축)" });
    function tickFmt(v, st) { return usd(v, st % 1 === 0 ? 0 : 1); }

    function draw() {
      clear(svg); lab2 = []; bands = [];
      var mode = ctl.mode(), yb = H - B, lay = layout(cur, yb), Y = lay.Y, p0 = cur.pieces[0];
      var defs = sv("defs"), lg = sv("linearGradient", { id: id, x1: 0, y1: 0, x2: 0, y2: 1 });
      lg.appendChild(sv("stop", { offset: "0%", "stop-color": col, "stop-opacity": .2 })); lg.appendChild(sv("stop", { offset: "100%", "stop-color": col, "stop-opacity": 0 }));
      defs.appendChild(lg);
      var cp = sv("clipPath", { id: id + "c" }); cp.appendChild(sv("rect", { x: L - 2, y: T - 6, width: plotW + 4, height: yb - T + 6 })); defs.appendChild(cp); svg.appendChild(defs);
      svg.appendChild(sv("rect", { "class": "fut", x: X(7), y: T - 4, width: X(XM) - X(7), height: yb - T + 4 }));
      // grid (ticks follow the target range so lines slide while the axis tweens)
      var zoomed = tgt.pieces[0].lo > 0;
      tgt.pieces.forEach(function (tp, pi) {
        var cp2 = cur.pieces[pi]; if (!cp2) return;
        for (var v = Math.ceil(tp.lo / tp.st - 1e-9) * tp.st; v <= tp.hi + 1e-6; v += tp.st) {
          if (v < cp2.lo - 1e-6 || v > cp2.hi + 1e-6) continue;
          svg.appendChild(sv("line", { "class": "gl", x1: L, x2: W - R, y1: Y(v), y2: Y(v) }));
          svg.appendChild(sv("text", { x: L - 5, y: Y(v) + 3, "text-anchor": "end" }, (pi === 0 && zoomed && Math.abs(v - tp.lo) < 1e-6 ? "≈" : "") + tickFmt(v, tp.st)));
        }
      });
      if (zoomed && p0.lo > 0.01) { // axis-break zigzag + caption at the bottom of the (zoomed) axis
        svg.appendChild(sv("path", { d: "M" + (L - 5) + " " + (yb - 8) + "L" + (L - 2) + " " + (yb - 12) + "L" + (L + 2) + " " + (yb - 7) + "L" + (L + 5) + " " + (yb - 11), fill: "none", stroke: "var(--wb-warn)", "stroke-width": 1.4, "stroke-linecap": "round", "stroke-linejoin": "round" }));
        if (tgt.pieces.length === 1) svg.appendChild(sv("text", { "class": "cap", x: L + 8, y: yb - 4 }, "≈ " + usd(tgt.pieces[0].lo, 0) + " 부터 확대"));
      }
      svg.appendChild(sv("line", { "class": "now", x1: X(7), x2: X(7), y1: T - 4, y2: yb }));
      var g = sv("g", { "clip-path": "url(#" + id + "c)" }); svg.appendChild(g);
      var pts = sc.pts, line = pts.map(function (p, k) { return (k ? "L" : "M") + X(p.x).toFixed(1) + " " + Y(p.v).toFixed(1); }).join("");
      var lblTop = [];
      if (mode === "ribbon") {
        for (var si = 0; si < bps.length - 1; si++) (function (a, b, first) {
          if (b <= a) return;
          var ceil = topv(a), pb = lay.ps[0], fp = [["M", X(a), Y(ceil)]];
          lay.ps.forEach(function (p) { if (ceil >= p.lo - 1e-9) pb = p; });
          for (var fx = a + 1; fx <= b; fx++) fp.push(["L", X(fx), Y(sc.end[fx - 1])]);
          fp.push(["L", X(b), yb - pb.off], ["L", X(a), yb - pb.off]);
          g.appendChild(sv("path", { d: fp.map(function (q) { return q[0] + q[1].toFixed(1) + " " + q[2].toFixed(1); }).join("") + "Z", fill: "url(#" + id + ")" }));
          function cum(x, m) { var s = 0; for (var d = a; d < x; d++) s += sc.perDay[d][m]; return s; }
          stack.forEach(function (m, k) {
            var up = [], lw = [];
            for (var x = a; x <= b; x++) {
              var above = 0, j; for (j = 0; j < k; j++) above += cum(x, stack[j]);
              up.push([X(x), Y(ceil - above)]); lw.push([X(x), Y(ceil - above - cum(x, m))]);
            }
            var d = "M" + up.map(function (p) { return p[0].toFixed(1) + " " + p[1].toFixed(1); }).join("L") + "L" + lw.reverse().map(function (p) { return p[0].toFixed(1) + " " + p[1].toFixed(1); }).join("L") + "Z";
            var band = sv("path", { "class": "fb", d: d, fill: "var(--" + MODELS[m].k + ")", "data-m": m }); g.appendChild(band); bands.push(band);
          });
          g.appendChild(sv("line", { x1: X(a), x2: X(b), y1: Y(ceil), y2: Y(ceil), stroke: "var(--wb-muted-fg)", "stroke-width": .9, "stroke-dasharray": "3 3", opacity: .65 }));
          lblTop.push({ x: X(a) + 4, y: Y(ceil) - 3, t: (first ? "7일 전 " : "충전 후 ") + usd(ceil) });
        })(bps[si], bps[si + 1], si === 0);
      } else {
        for (var d = 0; d < 7; d++) {
          var xa = X(d + .1), xb = X(d + .9), t0 = topv(d), acc = 0, op = opening(d);
          var hairEnd = d < 6 ? (sc.topups[d + 1] ? X(d + 1) : X(d + 1.1)) : X(7);
          g.appendChild(sv("line", { x1: xb, x2: hairEnd, y1: Y(sc.end[d]), y2: Y(sc.end[d]), stroke: "var(--wb-muted-fg)", "stroke-width": 1, "stroke-dasharray": "2 3", opacity: .75 }));
          if (sc.topups[d]) g.appendChild(sv("line", { x1: X(d), x2: xa, y1: Y(t0), y2: Y(t0), stroke: "var(--wb-muted-fg)", "stroke-width": 1, "stroke-dasharray": "2 3", opacity: .75 }));
          stack.forEach(function (m) {
            var c = sc.perDay[d][m]; if (c <= 0) return;
            var y1 = Y(t0 - acc), y2 = Y(t0 - acc - c); acc += c;
            var band = sv("rect", { "class": "fb nb", x: xa, y: y2, width: xb - xa, height: Math.max(.8, y1 - y2), fill: "var(--" + MODELS[m].k + ")", "data-m": m }); g.appendChild(band); bands.push(band);
          });
          g.appendChild(sv("line", { x1: xa, x2: xb, y1: Y(sc.end[d]) + 1.1, y2: Y(sc.end[d]) + 1.1, stroke: "var(--wb-fg)", "stroke-width": 1.6 }));
          if (d === 0) lblTop.push({ x: xa, y: Y(t0) - 3, t: "7일 전 " + usd(op) });
        }
      }
      // axis break between distant value bands (only when a top-up splits the week)
      for (var gi = 1; gi < lay.ps.length; gi++) {
        var gy = yb - lay.ps[gi].off, lo1 = lay.ps[gi - 1].hi, hi1 = lay.ps[gi].lo;
        g.appendChild(sv("rect", { x: L - 2, y: gy, width: plotW + 4, height: lay.G, fill: "var(--pbg)" }));
        [gy, gy + lay.G].forEach(function (yy) { g.appendChild(sv("line", { x1: L, x2: W - R, y1: yy, y2: yy, stroke: "var(--wb-line)", "stroke-width": .8, "stroke-dasharray": "2 3" })); });
        svg.appendChild(sv("path", { d: "M" + (L - 5) + " " + (gy + 4) + "L" + (L - 2) + " " + (gy + 1) + "L" + (L + 2) + " " + (gy + 6) + "L" + (L + 5) + " " + (gy + 3), fill: "none", stroke: "var(--wb-warn)", "stroke-width": 1.4, "stroke-linecap": "round", "stroke-linejoin": "round" }));
        svg.appendChild(sv("text", { "class": "cap", x: L + 8, y: gy + lay.G / 2 + 3 }, "≈ " + usd(lo1, 0) + "–" + usd(hi1, 0) + " 구간 생략"));
      }
      // balance trend line (ribbon: the depletion edge itself; fall: closing-level trend)
      if (mode === "ribbon") {
        g.appendChild(sv("path", { d: line, fill: "none", stroke: "var(--pbg)", "stroke-width": 4.6, "stroke-linejoin": "round", "stroke-linecap": "round" }));
        g.appendChild(sv("path", { d: line, fill: "none", stroke: "var(--wb-fg)", "stroke-width": 2, "stroke-linejoin": "round", "stroke-linecap": "round" }));
        for (var k2 = 1; k2 < 7; k2++) g.appendChild(sv("circle", { cx: X(k2), cy: Y(sc.end[k2 - 1]), r: 2.1, fill: "var(--wb-fg)", stroke: "var(--pbg)", "stroke-width": 1.2 }));
      } else {
        var tl = sc.end.map(function (v, k3) { return (k3 && !sc.topups[k3] ? "L" : "M") + X(k3 + .5).toFixed(1) + " " + Y(v).toFixed(1); }).join("");
        g.appendChild(sv("path", { d: tl, fill: "none", stroke: "var(--wb-fg)", "stroke-width": 1, opacity: .5, "stroke-dasharray": "1 3", "stroke-linecap": "round" }));
      }
      // top-up jump
      Object.keys(sc.topups).forEach(function (kd) {
        var dd = Number(kd), x = mode === "ribbon" ? X(dd) : X(dd), y0 = Y(opening(dd)), y1 = Y(topv(dd));
        g.appendChild(sv("line", { x1: x, x2: x, y1: y0, y2: y1, stroke: "var(--pbg)", "stroke-width": 4.4 }));
        g.appendChild(sv("line", { x1: x, x2: x, y1: y0, y2: y1, stroke: "var(--wb-ok)", "stroke-width": 2.2, "stroke-linecap": "round" }));
        g.appendChild(sv("path", { d: "M" + (x - 3.5) + " " + (y1 + 5) + "L" + x + " " + (y1 + .5) + "L" + (x + 3.5) + " " + (y1 + 5), fill: "none", stroke: "var(--wb-ok)", "stroke-width": 2, "stroke-linecap": "round", "stroke-linejoin": "round" }));
        var left = x - L > 80;
        svg.appendChild(sv("text", { "class": "up", x: x + (left ? -6 : 6), y: (y0 + y1) / 2 + 3, "text-anchor": left ? "end" : "start" }, "▲ +" + usd(sc.topups[dd], 0) + " 충전"));
      });
      // projection
      var px0 = mode === "ribbon" ? X(7) : X(7), py0 = Y(e6);
      g.appendChild(sv("path", { d: "M" + px0.toFixed(1) + " " + py0.toFixed(1) + "L" + X(7 + dxp).toFixed(1) + " " + Y(fv).toFixed(1), fill: "none", stroke: col, "stroke-width": 1.8, "stroke-dasharray": "5 4", "stroke-linecap": "round" }));
      if (sc.runway <= 2) {
        svg.appendChild(sv("circle", { cx: X(7 + dxp), cy: Y(0), r: 3.4, fill: "var(--wb-fail)", stroke: "var(--pbg)", "stroke-width": 1.5 }));
        svg.appendChild(sv("text", { "class": "zt", x: X(7 + dxp) - 3, y: Y(0) - 7, "text-anchor": "end" }, "$0 · " + runwayDate(sc)));
      }
      svg.appendChild(sv("circle", { cx: X(7), cy: Y(e6), r: 4.4, fill: col, stroke: "var(--pbg)", "stroke-width": 2 }));
      svg.appendChild(sv("text", { x: X(7) + 7, y: Y(e6) - 6, style: "font-weight:800;font-size:10px;fill:" + col, "class": "cur" }, usd(e6)));
      lblTop.forEach(function (l) { svg.appendChild(sv("text", { x: l.x, y: l.y, style: "font-weight:700;fill:var(--wb-muted-fg)" }, l.t)); });
      // x labels (2 rows: date, daily drop or highlighted-model spend)
      for (var xi = 0; xi < XM; xi++) {
        var dd2 = dateAt(xi - 6), cx = X(xi + .5);
        svg.appendChild(sv("text", { x: cx, y: yb + 11, "text-anchor": "middle", "class": xi === 6 ? "xl-t" : xi > 6 ? "xl-f" : "" }, colW >= 34 ? md(dd2) : String(dd2.d)));
        if (xi <= 6) { var t2 = sv("text", { "class": "fl2", x: cx, y: yb + 22, "text-anchor": "middle" }); svg.appendChild(t2); lab2.push(t2); }
      }
      // highlight card (top-right, forward area)
      hv1 = sv("text", { "class": "hv1", x: W - R - 3, y: T + 8, "text-anchor": "end" }); hv2 = sv("text", { "class": "hv2", x: W - R - 3, y: T + 20, "text-anchor": "end" }); svg.appendChild(hv1); svg.appendChild(hv2);
      // hover layer
      var fcol = sv("rect", { "class": "fcol", y: T - 4, height: yb - T + 4, width: colW }), cr = sv("line", { "class": "crs", y1: T - 4, y2: yb }), cd = sv("circle", { r: 4.6, fill: "var(--wb-card)", stroke: "var(--wb-fg)", "stroke-width": 2 });
      [fcol, cr, cd].forEach(function (n2) { n2.style.display = "none"; svg.appendChild(n2); });
      function off() { fcol.style.display = cr.style.display = cd.style.display = "none"; hideTip(); }
      for (var di = 0; di < XM; di++) (function (d) {
        var hit = sv("rect", { x: X(d), y: 0, width: colW, height: H, fill: "transparent" }); hit.style.cursor = "crosshair";
        hit.addEventListener("pointermove", function () {
          var rows = [], title, vv, cx2, pc;
          if (d <= 6) {
            var dd3 = dateAt(d - 6); vv = sc.end[d]; cx2 = mode === "ribbon" ? X(d + 1) : X(d + .5); title = mdw(dd3) + " 마감";
            rows.push({ l: "마감 잔고", v: usd(vv) }); rows.push({ l: "그날 소모", v: "−" + usd(sc.tot[d]), c: "neg" });
            if (sc.topups[d]) rows.push({ l: "충전", v: "+" + usd(sc.topups[d], 0), c: "pos" });
            stack.slice().sort(function (p, q) { return sc.perDay[d][q] - sc.perDay[d][p]; }).forEach(function (m) { if (sc.perDay[d][m] > 0) rows.push({ m: m, l: MODELS[m].short, v: "−" + usd(sc.perDay[d][m]), c: "neg" }); });
          } else {
            vv = Math.max(0, e6 - sc.avg * (d - 6)); cx2 = X(d + 1); title = md(dateAt(d - 6)) + " (전망)";
            rows.push({ l: "예상 잔고", v: usd(vv) }); rows.push({ l: "일평균 소모", v: "−" + usd(sc.avg), c: "neg" });
          }
          fcol.setAttribute("x", X(d)); fcol.style.display = ""; cr.setAttribute("x1", cx2); cr.setAttribute("x2", cx2); cr.style.display = "";
          cd.setAttribute("cx", cx2); cd.setAttribute("cy", Y(vv)); cd.style.display = "";
          pc = svgClient(svg, W, H, cx2, Y(vv)); showTip(tipNode(title, rows), pc[0], pc[1]);
        });
        hit.addEventListener("pointerleave", off); svg.appendChild(hit);
      })(di);
      api.applyHi();
    }
    api.applyHi = function () {
      var k = ctl.hi();
      bands.forEach(function (b) { b.classList.toggle("is-dim", k !== null && Number(b.getAttribute("data-m")) !== k); });
      lab2.forEach(function (t, d) {
        if (k === null) { t.textContent = "−" + usd(sc.tot[d], sc.tot[d] >= 10 ? 1 : 2); t.style.fill = "var(--wb-fail)"; }
        else { var c = sc.perDay[d][k]; t.textContent = c > 0 ? usd(c, c >= 10 ? 1 : 2) : "–"; t.style.fill = "var(--" + MODELS[k].k + ")"; }
      });
      if (!hv1) return;
      if (k === null) { hv1.textContent = ""; hv2.textContent = ""; return; }
      hv1.textContent = MODELS[k].short; hv1.style.fill = "var(--" + MODELS[k].k + ")";
      hv2.textContent = usd(sc.mcost[k]) + " · " + pct(sc.mcost[k] / sc.weekly, 1);
    };
    api.setMode = function () { svg.classList.remove("fsvg"); void svg.getBoundingClientRect(); svg.classList.add("fsvg"); draw(); };
    api.setAxis = function (axis, animate) {
      cancelAnimationFrame(raf); tgt = rangeFor(axis);
      if (REDUCED || !animate || cur.pieces.length !== tgt.pieces.length) { cur = tgt; draw(); return; } // piece-count change: no tween
      var from = cur.pieces.map(function (p) { return { lo: p.lo, hi: p.hi }; }), t0 = null;
      function step(t) {
        if (t0 === null) t0 = t; var k = Math.min(1, (t - t0) / 340), e = 1 - Math.pow(1 - k, 3);
        cur = { pieces: tgt.pieces.map(function (p, i) { return { lo: from[i].lo + (p.lo - from[i].lo) * e, hi: from[i].hi + (p.hi - from[i].hi) * e, st: p.st }; }) }; draw();
        if (k < 1) raf = requestAnimationFrame(step);
      }
      raf = requestAnimationFrame(step);
    };
    api.range = function () { return tgt; };
    clear(box); box.appendChild(svg); draw();
    return api;
  }

  // ================================================================ variant F — dynamic-axis model depletion curve
  function varF(sc) {
    var root = el("div", "g2"), ab = alertBanner(sc); if (ab) root.appendChild(ab);
    var pn = el("div", "cpanel"), fh = el("div", "fh"), hover = null, chart = null, chips = [];
    fh.appendChild(badge("or", "OR"));
    fh.appendChild(el("b", "fbal " + (sc.tone === "ok" ? "" : sc.tone), usd(sc.balance)));
    var dl = el("span", "fdl", "7일 −" + usd(sc.weekly)); dl.title = "최근 7일 소모 합계"; fh.appendChild(dl);
    var tu = sum(Object.keys(sc.topups).map(function (k) { return sc.topups[k]; }));
    if (tu) fh.appendChild(el("span", "fs", "충전 +" + usd(tu, 0)));
    fh.appendChild(el("span", "rw " + (sc.tone === "ok" ? "" : sc.tone), "~" + usd(sc.avg) + "/일 · " + runwayTxt(sc) + " 남음"));
    fh.appendChild(el("span", "rsp"));
    var ctl = el("div", "fctl");
    function segCtl(label, opts, key, onSet) {
      var seg = el("div", "axis-seg"); seg.setAttribute("role", "tablist"); seg.setAttribute("aria-label", label);
      opts.forEach(function (o) {
        var b = pillBtn("as-opt" + (S[key] === o[0] ? " is-on" : ""), o[1]); b.setAttribute("role", "tab"); b.setAttribute("aria-selected", String(S[key] === o[0]));
        b.addEventListener("click", function () {
          if (S[key] === o[0]) return; S[key] = o[0];
          Array.prototype.forEach.call(seg.children, function (x) { var on = x === b; x.classList.toggle("is-on", on); x.setAttribute("aria-selected", String(on)); });
          onSet();
        }); seg.appendChild(b);
      }); return seg;
    }
    ctl.appendChild(segCtl("표현 방식", [["ribbon", "누적 리본"], ["fall", "일별 워터폴"]], "fMode", function () { chart && chart.setMode(); }));
    ctl.appendChild(segCtl("Y축 기준", [["dyn", "동적 Y축"], ["zero", "$0 기준"]], "fAxis", function () { chart && chart.setAxis(S.fAxis, true); }));
    fh.appendChild(ctl); pn.appendChild(fh);
    var body = el("div", "cp-body"); pn.appendChild(body);
    var cw = el("div", "fchips");
    function hi() { return hover !== null ? hover : S.fPin; }
    function sync() {
      var k = hi();
      chips.forEach(function (c) { c.el.classList.toggle("is-hi", k === c.i); c.el.classList.toggle("is-dim", k !== null && k !== c.i); c.el.setAttribute("aria-pressed", String(S.fPin === c.i)); });
      chart && chart.applyHi();
    }
    sc.order.forEach(function (i) {
      var c = pillBtn("fchip"); c.appendChild(dotNode(i)); c.appendChild(el("span", "n", MODELS[i].short)); c.appendChild(el("span", "v", usd(sc.mcost[i])));
      c.title = MODELS[i].name + " · 7일 " + usd(sc.mcost[i]) + " · " + pct(sc.mcost[i] / sc.weekly, 1) + " — 클릭하여 고정";
      c.addEventListener("pointerenter", function () { hover = i; sync(); }); c.addEventListener("pointerleave", function () { hover = null; sync(); });
      c.addEventListener("click", function () { S.fPin = S.fPin === i ? null : i; sync(); });
      cw.appendChild(c); chips.push({ i: i, el: c });
    });
    pn.appendChild(cw); root.appendChild(pn);
    var strip = oaiNode(sc, true); strip.appendChild(el("span", "rsp")); var kb = pillBtn("ghost", "OpenRouter 키 관리 →"); kb.title = "설정 → OpenRouter 키 (목업: 이동하지 않음)"; strip.appendChild(kb); root.appendChild(strip);
    pending.push(function () { chart = burnChart(body, sc, { H: 138, axis: function () { return S.fAxis; }, mode: function () { return S.fMode; }, hi: hi }); sync(); });
    return root;
  }

  // ---------------------------------------------------------------- frames + render
  var VARS = {
    F: { fn: varF, name: "동적 Y축 모델 소진 곡선 (누적 리본 · 일별 워터폴)", short: "동적 Y축",
      src: [["now", "잔고 · 7일 소모 · 런웨이 · 모델 칩 (models[])"], ["roll", "일별 마감 잔고 → 동적 Y축 · 모델별 일 소진 리본/워터폴"]] },
    A: { fn: varA, name: "주가/잔고 소진 곡선 (Balance Burn-Down + Runway)", short: "소진 곡선",
      src: [["now", "잔고 · 오늘/7일/30일 KPI"], ["now", "런웨이 (7일 ÷ 7)"], ["roll", "소진 곡선 · 크로스헤어 · 충전 마커"]] },
    B: { fn: varB, name: "일별 소모 누적 막대 + 모델 도넛 연동", short: "막대+도넛",
      src: [["now", "잔고 스트립"], ["now", "모델 도넛 · 범례 (models[])"], ["roll", "7일 일별 누적 막대"]] },
    C: { fn: varC, name: "타임라인 스크럽 시계열 파이 차트", short: "시계열 파이",
      src: [["now", "전체 7일 파이 (models[])"], ["roll", "일 선택 · 재생 · 스파크라인 · 일별 파이"]] },
    D: { fn: varD, name: "연료 탱크 게이지 & 모델 비례 바", short: "연료 탱크",
      src: [["now", "탱크 · 코크핏 · 모델 바 · 표"], ["roll", "최근 7일 슬라이스 일별 분할"]] },
    E: { fn: varE, name: "컴팩트 하이브리드 (소진 곡선 + 모델 도넛)", short: "컴팩트",
      src: [["now", "히어로 · 도넛 · 표 · 런웨이"], ["roll", "스파크 소진 곡선"]] }
  };
  function frame(vk) {
    var sc = SCN[S.scn], p = el("div", "rpop usage-pop"); p.setAttribute("data-w", S.w); p.setAttribute("role", "dialog"); p.setAttribute("aria-label", "플랜 사용량 · 계정");
    var hd = el("div", "usage-hd"); hd.appendChild(el("span", "up-title", "플랜 사용량 · 계정"));
    var sy = el("span", "sync"); sy.appendChild(el("i")); sy.appendChild(el("span", "", "방금 동기화")); hd.appendChild(sy); hd.appendChild(el("span", "rsp"));
    [["M20 12a8 8 0 1 1-2.6-5.9", "M20 4v5h-5"], ["M6 6l12 12M18 6 6 18"]].forEach(function (ps) {
      var b = pillBtn("ibtn"), s = sv("svg", { "class": "ic", viewBox: "0 0 24 24" }); ps.forEach(function (d) { s.appendChild(sv("path", { d: d })); }); b.appendChild(s); hd.appendChild(b);
    });
    p.appendChild(hd);
    var sc2 = el("div", "up-scroll"); if (S.g1) sc2.appendChild(g1Node());
    var g = el("section", "grp g2sec"), gh = el("div", "grp-h"); gh.appendChild(el("span", "grp-n", "②"));
    var t = el("span", "grp-t", "내장 Werk 런타임 · API"); t.appendChild(el("small", "", "OpenRouter 잔고 · Werk OpenAI")); gh.appendChild(t); g.appendChild(gh);
    g.appendChild(VARS[vk].fn(sc)); sc2.appendChild(g); p.appendChild(sc2); return p;
  }
  function renderInfo(h) {
    var n = $("m-info"); clear(n);
    if (S.variant === "ALL") { n.appendChild(el("span", "vt", "한눈에 비교 — 시안 F · A–E")); }
    else { n.appendChild(el("span", "vt", "시안 " + S.variant + " — " + VARS[S.variant].name)); }
    n.appendChild(el("span", "sep"));
    var legend = [["now", "현재 /rail/usage 필드로 가능"], ["roll", "+ 7일 일별 SQLite 롤업 필요"]];
    legend.forEach(function (l) { var s = el("span", "src " + l[0]); s.appendChild(doc.createTextNode(l[1])); n.appendChild(s); });
    if (S.variant !== "ALL") {
      n.appendChild(el("span", "sep"));
      VARS[S.variant].src.forEach(function (x) { var s = el("span", "src " + x[0]); s.appendChild(doc.createTextNode(x[1])); n.appendChild(s); });
      n.appendChild(el("span", "sep")); n.appendChild(el("span", "hh", "Group ② 높이 " + (h || "–") + "px"));
    }
  }
  function render() {
    timers.forEach(clearInterval); timers = []; hideTip(); pending = [];
    var host = $("host"); clear(host); doc.documentElement.setAttribute("data-theme", S.theme);
    var keys = S.variant === "ALL" ? ["F", "A", "B", "C", "D", "E"] : [S.variant], first = null;
    keys.forEach(function (k) {
      var f = frame(k);
      if (S.variant === "ALL") {
        var c = el("div", "cmp-cell"), l = el("div", "cmp-lbl"); l.appendChild(el("b", "", k)); l.appendChild(doc.createTextNode(VARS[k].name)); c.appendChild(l); c.appendChild(f); host.appendChild(c);
      } else host.appendChild(f);
      if (!first) first = f;
    });
    pending.forEach(function (fn) { fn(); });
    var g2 = first && first.querySelector(".g2sec");
    renderInfo(g2 && S.variant !== "ALL" ? Math.round(g2.getBoundingClientRect().height) : null);
  }

  // ---------------------------------------------------------------- toolbar wiring
  function seg(id, fn) {
    var root = $(id);
    root.addEventListener("click", function (e) {
      var b = e.target.closest(".m-opt"); if (!b) return;
      Array.prototype.forEach.call(root.querySelectorAll(".m-opt"), function (x) { x.classList.toggle("is-on", x === b); }); fn(b.getAttribute("data-v"));
    });
  }
  seg("m-var", function (v) { S.variant = v; S.cDay = -1; render(); });
  seg("m-scn", function (v) { S.scn = v; S.cDay = -1; render(); });
  seg("m-w", function (v) { S.w = v; render(); });
  seg("m-theme", function (v) { S.theme = v; render(); });
  $("m-g1").addEventListener("click", function () { S.g1 = !S.g1; this.classList.toggle("is-on", S.g1); this.setAttribute("aria-pressed", String(S.g1)); render(); });
  var rz = null, lastW = 0;
  if (window.ResizeObserver) new ResizeObserver(function (es) {
    var w = Math.round(es[0].contentRect.width); if (Math.abs(w - lastW) < 2) return; lastW = w;
    clearTimeout(rz); rz = setTimeout(render, 80);
  }).observe($("m-stage"));
  render();
  window.__werkG2 = { state: S, render: render };
})();
