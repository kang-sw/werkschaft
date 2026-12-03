(function () {
  "use strict";

  var SVG_NS = "http://www.w3.org/2000/svg";
  var doc = document;

  // Fixed anchor timestamp so mockup numbers and charts stay deterministic
  var NOW = Date.UTC(2026, 11, 3, 2, 44, 0); // 2026-12-03 11:44 KST
  var HOUR = 3600000;
  var DAY = 86400000;

  var HARNESSES = [
    { id: "codex", k: "codex", short: "Cx", label: "Codex", color: "#d6d6da", anchor: "seven_day" },
    { id: "agy", k: "agyg", short: "Ag", label: "AgY", color: "#4d8af0", anchor: "seven_day" },
    { id: "claude", k: "claude", short: "Cl", label: "Claude", color: "#d97757", anchor: "seven_day" },
    { id: "werk", k: "werk", short: "Wk", label: "Werk", color: "#2f6f5e", anchor: "utc_week" },
    { id: "pi", k: "pi", short: "Pi", label: "Pi", color: "#7f8694", anchor: "utc_week" }
  ];

  // Quota chart definitions (Tabs 1 & 2)
  var QUOTA_DEFS = [
    { k: "claude", short: "Cl", name: "Claude", harness: "claude", group: "" },
    { k: "codex", short: "Cx", name: "Codex", harness: "codex", group: "" },
    { k: "agyg", short: "Ag·G", name: "Gemini", harness: "agy", group: "gemini" },
    { k: "agyc", short: "Ag·C", name: "Claude / GPT", harness: "agy", group: "claude_gpt" }
  ];

  var SLOT_CATALOG = {
    claude: [
      { id: "default", label: "기본", p5: 42, p7: 61, d5: -4, d7: 7, r5m: 134, r7h: 46, curve5: [6, 14, 21, 29, 36, 42], curve7: [12, 24, 38, 49, 56, 61] },
      { id: "work", label: "업무", p5: 19, p7: 34, d5: -18, d7: -12, r5m: 175, r7h: 72, curve5: [4, 9, 12, 16, 19], curve7: [7, 15, 22, 29, 34] }
    ],
    codex: [
      { id: "default", label: "기본", p5: 78, p7: 54, d5: 14, d7: -3, r5m: 76, r7h: 58, curve5: [12, 28, 46, 63, 72, 78], curve7: [9, 18, 29, 39, 47, 54] },
      { id: "personal", label: "개인", p5: 25, p7: 18, d5: -11, d7: -20, r5m: 190, r7h: 96, curve5: [5, 11, 18, 22, 25], curve7: [3, 7, 11, 15, 18] }
    ],
    agy: [
      { id: "default", label: "단일 계정" }
    ],
    pi: [
      { id: "default", label: "기본" },
      { id: "sub", label: "보조" }
    ]
  };

  var AGY_QUOTA = {
    agyg: { p5: 31, p7: 44, d5: -12, d7: -8, r5m: 162, r7h: 64, curve5: [5, 11, 18, 25, 31], curve7: [8, 17, 26, 35, 44] },
    agyc: { p5: 64, p7: 71, d5: 8, d7: 11, r5m: 98, r7h: 64, curve5: [10, 22, 37, 51, 64], curve7: [14, 29, 43, 58, 71] }
  };

  var ACTIVE_SESSIONS = [
    { id: "conv-1", backend: "codex", k: "codex", title: "devenv · plan-usage-unified-size", slot: "default", pending: null },
    { id: "conv-2", backend: "claude", k: "claude", title: "ws-mcp · router audit & tests", slot: "default", pending: "work" },
    { id: "conv-3", backend: "pi", k: "pi", title: "research · models.dev pricing sync", slot: "default", pending: null }
  ];

  var WERK_DATA = {
    balance: 14.82,
    totalCredits: 25.00,
    spend7d: 3.42,
    avgDaily: 0.49,
    runwayDays: 30,
    daily7: [0.38, 0.52, 0.41, 0.64, 0.45, 0.59, 0.43],
    topModels: [
      { name: "Claude Sonnet 4.5", color: "var(--m0)", usd: 1.64 },
      { name: "GPT-5.2", color: "var(--m2)", usd: 1.12 },
      { name: "DeepSeek R1", color: "var(--m1)", usd: 0.66 }
    ]
  };

  // Token usage fixtures across 3h, 24h, 7d, 35d with realistic models + pricing
  var TOKEN_USAGE = {
    codex: {
      weekly5: [11200000, 14800000, 18400000, 19600000, 21400000],
      models: {
        "gpt-5.2-codex": {
          "3h": { input: 340000, output: 112000, cacheRead: 1620000, cacheWrite: 190000, turns: 22, pricedUSD: 2.18, pricedRatio: 1 },
          "24h": { input: 1480000, output: 495000, cacheRead: 7620000, cacheWrite: 840000, turns: 94, pricedUSD: 9.84, pricedRatio: 1 },
          "7d": { input: 5120000, output: 1680000, cacheRead: 26400000, cacheWrite: 2940000, turns: 318, pricedUSD: 33.92, pricedRatio: 1 },
          "35d": { input: 18400000, output: 5920000, cacheRead: 91800000, cacheWrite: 10200000, turns: 1140, pricedUSD: 119.40, pricedRatio: 1 }
        },
        "gpt-5.1-codex-mini": {
          "3h": { input: 85000, output: 29000, cacheRead: 310000, cacheWrite: 42000, turns: 8, pricedUSD: 0.21, pricedRatio: 1 },
          "24h": { input: 390000, output: 132000, cacheRead: 1480000, cacheWrite: 175000, turns: 35, pricedUSD: 0.96, pricedRatio: 1 },
          "7d": { input: 1210000, output: 410000, cacheRead: 4620000, cacheWrite: 520000, turns: 112, pricedUSD: 2.98, pricedRatio: 1 },
          "35d": { input: 4240000, output: 1490000, cacheRead: 16200000, cacheWrite: 1840000, turns: 398, pricedUSD: 10.65, pricedRatio: 1 }
        }
      }
    },
    agy: {
      weekly5: [6400000, 8100000, 9900000, 12100000, 13200000],
      models: {
        "gemini-2.5-pro": {
          "3h": { input: 210000, output: 64000, cacheRead: 920000, cacheWrite: 115000, turns: 14, pricedUSD: 0.92, pricedRatio: 1 },
          "24h": { input: 960000, output: 288000, cacheRead: 4280000, cacheWrite: 490000, turns: 61, pricedUSD: 4.18, pricedRatio: 1 },
          "7d": { input: 3180000, output: 940000, cacheRead: 14600000, cacheWrite: 1650000, turns: 204, pricedUSD: 13.84, pricedRatio: 1 },
          "35d": { input: 10800000, output: 3250000, cacheRead: 49200000, cacheWrite: 5400000, turns: 690, pricedUSD: 46.90, pricedRatio: 1 }
        },
        "claude-sonnet-4-5-agy": {
          "3h": { input: 92000, output: 31000, cacheRead: 460000, cacheWrite: 58000, turns: 6, pricedUSD: 0.74, pricedRatio: 0.88 },
          "24h": { input: 440000, output: 142000, cacheRead: 2210000, cacheWrite: 265000, turns: 28, pricedUSD: 3.45, pricedRatio: 0.88 },
          "7d": { input: 1520000, output: 490000, cacheRead: 7650000, cacheWrite: 910000, turns: 95, pricedUSD: 11.95, pricedRatio: 0.88 },
          "35d": { input: 5140000, output: 1620000, cacheRead: 25400000, cacheWrite: 3020000, turns: 318, pricedUSD: 39.80, pricedRatio: 0.88 }
        }
      }
    },
    claude: {
      weekly5: [5200000, 6900000, 7400000, 8800000, 9600000],
      models: {
        "claude-opus-4-5": {
          "3h": { input: 145000, output: 48000, cacheRead: 810000, cacheWrite: 96000, turns: 9, pricedUSD: 3.12, pricedRatio: 1 },
          "24h": { input: 680000, output: 215000, cacheRead: 3840000, cacheWrite: 430000, turns: 42, pricedUSD: 14.40, pricedRatio: 1 },
          "7d": { input: 2240000, output: 710000, cacheRead: 12900000, cacheWrite: 1420000, turns: 140, pricedUSD: 47.80, pricedRatio: 1 },
          "35d": { input: 7600000, output: 2380000, cacheRead: 43600000, cacheWrite: 4810000, turns: 478, pricedUSD: 161.20, pricedRatio: 1 }
        },
        "claude-haiku-4-5": {
          "3h": { input: 42000, output: 14000, cacheRead: 195000, cacheWrite: 24000, turns: 5, pricedUSD: 0.09, pricedRatio: 1 },
          "24h": { input: 185000, output: 62000, cacheRead: 860000, cacheWrite: 105000, turns: 22, pricedUSD: 0.41, pricedRatio: 1 },
          "7d": { input: 610000, output: 205000, cacheRead: 2890000, cacheWrite: 340000, turns: 74, pricedUSD: 1.36, pricedRatio: 1 },
          "35d": { input: 2050000, output: 690000, cacheRead: 9800000, cacheWrite: 1140000, turns: 246, pricedUSD: 4.58, pricedRatio: 1 }
        }
      }
    },
    werk: {
      weekly5: [1400000, 1850000, 2200000, 2600000, 2950000],
      models: {
        "anthropic/claude-sonnet-4.5": {
          "3h": { input: 62000, output: 21000, cacheRead: 290000, cacheWrite: 34000, turns: 4, pricedUSD: 0.48, pricedRatio: 1 },
          "24h": { input: 295000, output: 98000, cacheRead: 1380000, cacheWrite: 162000, turns: 19, pricedUSD: 2.26, pricedRatio: 1 },
          "7d": { input: 980000, output: 320000, cacheRead: 4520000, cacheWrite: 510000, turns: 64, pricedUSD: 7.45, pricedRatio: 1 },
          "35d": { input: 3250000, output: 1060000, cacheRead: 14800000, cacheWrite: 1690000, turns: 212, pricedUSD: 24.70, pricedRatio: 1 }
        },
        "deepseek/deepseek-r1": {
          "3h": { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, turns: 0, pricedUSD: 0, pricedRatio: 1 },
          "24h": { input: 140000, output: 54000, cacheRead: 420000, cacheWrite: 48000, turns: 9, pricedUSD: 0.24, pricedRatio: 1 },
          "7d": { input: 460000, output: 185000, cacheRead: 1420000, cacheWrite: 165000, turns: 31, pricedUSD: 0.82, pricedRatio: 1 },
          "35d": { input: 1580000, output: 620000, cacheRead: 4890000, cacheWrite: 540000, turns: 104, pricedUSD: 2.75, pricedRatio: 1 }
        }
      }
    },
    pi: {
      weekly5: [320000, 480000, 510000, 620000, 790000],
      models: {
        "qwen3-coder-plus": {
          "3h": { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, turns: 0, pricedUSD: 0, pricedRatio: 0 },
          "24h": { input: 72000, output: 26000, cacheRead: 185000, cacheWrite: 21000, turns: 6, pricedUSD: 0, pricedRatio: 0 },
          "7d": { input: 245000, output: 88000, cacheRead: 620000, cacheWrite: 71000, turns: 21, pricedUSD: 0, pricedRatio: 0 },
          "35d": { input: 810000, output: 295000, cacheRead: 2050000, cacheWrite: 240000, turns: 68, pricedUSD: 0, pricedRatio: 0 }
        }
      }
    }
  };

  // Deterministic 35d x 24h heatmap fixture per harness
  function buildHeatmapDays() {
    var days = [];
    var endMidnight = new Date(NOW);
    endMidnight.setHours(0, 0, 0, 0);
    for (var d = 34; d >= 0; d--) {
      var dt = new Date(endMidnight.getTime() - d * DAY);
      var dayIndex = 34 - d;
      var hours = [];
      for (var h = 0; h < 24; h++) {
        // Uncovered first 2 days early hours
        if (dayIndex === 0 && h < 8) {
          hours.push(null);
          continue;
        }
        // Future hours today
        if (dayIndex === 34 && h > 11) {
          hours.push(null);
          continue;
        }
        var isWork = (h >= 9 && h <= 18) || (h >= 21 && h <= 23);
        var seed = ((dayIndex * 31 + h * 17 + 13) % 97) / 97;
        var weekend = dt.getDay() === 0 || dt.getDay() === 6;
        var baseMult = isWork ? (weekend ? 0.52 : 1.0) : 0.14;
        var activeFlag = seed < (isWork ? (weekend ? 0.58 : 0.84) : 0.22);
        var byH = {};
        HARNESSES.forEach(function (hr, idx) {
          var hSeed = ((dayIndex * 19 + h * 23 + idx * 41) % 89) / 89;
          var weight = hr.id === "codex" ? 1.4 : hr.id === "agy" ? 1.0 : hr.id === "claude" ? 0.85 : hr.id === "werk" ? 0.35 : 0.14;
          if (!activeFlag || hSeed < (hr.id === "pi" ? 0.65 : 0.25)) {
            byH[hr.id] = { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, turns: 0, cost: 0 };
            return;
          }
          var mag = Math.round((140000 + hSeed * 980000) * baseMult * weight);
          var inp = Math.round(mag * 0.14);
          var out = Math.round(mag * 0.05);
          var cr = Math.round(mag * 0.72);
          var cw = Math.max(0, mag - inp - out - cr);
          var turns = Math.max(1, Math.round(mag / 85000));
          var cost = Number(((inp * 3 + out * 15 + cr * 0.3 + cw * 3.75) / 1e6).toFixed(3));
          byH[hr.id] = { input: inp, output: out, cacheRead: cr, cacheWrite: cw, turns: turns, cost: cost };
        });
        var sum = { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, turns: 0, cost: 0 };
        Object.keys(byH).forEach(function (id) {
          sum.input += byH[id].input;
          sum.output += byH[id].output;
          sum.cacheRead += byH[id].cacheRead;
          sum.cacheWrite += byH[id].cacheWrite;
          sum.turns += byH[id].turns;
          sum.cost += byH[id].cost;
        });
        hours.push({ totals: sum, harnesses: byH });
      }
      days.push({ date: dt, hours: hours });
    }
    return days;
  }

  var HEATMAP_DAYS = buildHeatmapDays();

  // Application state
  var state = {
    tab: "progress", // progress | timeline | matrix | heatmap | telemetry
    frameMode: "after", // after | before
    viewport: "desktop", // desktop | compact | narrow
    legendOpen: false,
    focusK: null,
    focusLocked: false,
    activeSlots: {
      claude: "default",
      codex: "default",
      pi: "default"
    },
    sessions: ACTIVE_SESSIONS.map(function (s) { return Object.assign({}, s); }),
    matrixExpandedAfter: new Set(["codex", "agy"]),
    matrixExpandedBefore: new Set(),
    heatmapHarness: null,
    heatmapMetric: "tokens", // tokens | turns | cost
    heatmapPinnedDay: 33,
    telemetryRange: "7d",
    telemetrySort: "total",
    telemetryDesc: true,
    telemetryShowZero: true,
    telemetryExpanded: new Set(HARNESSES.map(function (h) { return h.id; })),
    prevGeom: null
  };

  // DOM helpers
  function el(tag, cls, text) {
    var n = doc.createElement(tag);
    if (cls) n.className = cls;
    if (text !== undefined && text !== null) n.textContent = String(text);
    return n;
  }

  function svgEl(tag, attrs, text) {
    var n = doc.createElementNS(SVG_NS, tag);
    if (attrs) {
      Object.keys(attrs).forEach(function (k) {
        n.setAttribute(k, String(attrs[k]));
      });
    }
    if (text !== undefined && text !== null) n.textContent = String(text);
    return n;
  }

  function fmtTok(n) {
    if (!n || n <= 0) return "0";
    if (n >= 1e9) return (n / 1e9).toFixed(2).replace(/\.00$/, "") + "B";
    if (n >= 1e6) return (n / 1e6).toFixed(n >= 1e8 ? 1 : 1).replace(/\.0$/, "") + "M";
    if (n >= 1e3) return Math.round(n / 1e3) + "K";
    return String(Math.round(n));
  }

  function fmtExact(n) {
    return Math.round(n || 0).toLocaleString("ko-KR");
  }

  function fmtPct(v, d) {
    if (v === null || v === undefined || !Number.isFinite(v)) return "—";
    return v.toFixed(d === undefined ? 1 : d) + "%";
  }

  function fmtUsd(v) {
    if (v === null || v === undefined || !Number.isFinite(v) || v <= 0) return "—";
    if (v < 0.01) return "<$0.01";
    return "$" + v.toFixed(2);
  }

  function sumModel(m) {
    return (m.input || 0) + (m.output || 0) + (m.cacheRead || 0) + (m.cacheWrite || 0);
  }

  function aggregateHarness(id, range) {
    var entry = TOKEN_USAGE[id];
    var out = { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, turns: 0, pricedUSD: 0, pricedTokens: 0, totalTokens: 0, models: [] };
    if (!entry) return out;
    Object.keys(entry.models).forEach(function (modelName) {
      var m = entry.models[modelName][range];
      if (!m) return;
      var tot = sumModel(m);
      out.input += m.input;
      out.output += m.output;
      out.cacheRead += m.cacheRead;
      out.cacheWrite += m.cacheWrite;
      out.turns += m.turns;
      out.pricedUSD += m.pricedUSD;
      out.pricedTokens += Math.round(tot * m.pricedRatio);
      out.totalTokens += tot;
      out.models.push({
        model: modelName,
        input: m.input,
        output: m.output,
        cacheRead: m.cacheRead,
        cacheWrite: m.cacheWrite,
        turns: m.turns,
        pricedUSD: m.pricedUSD,
        pricedRatio: m.pricedRatio,
        total: tot
      });
    });
    return out;
  }

  function cacheHitPct(t) {
    var denom = (t.input || 0) + (t.cacheRead || 0) + (t.cacheWrite || 0);
    if (!denom) return null;
    return (t.cacheRead / denom) * 100;
  }

  function hBadge(k, shortText, sm) {
    var span = el("span", "up-hb" + (sm ? " sm" : ""), shortText);
    span.setAttribute("data-k", k);
    return span;
  }

  function compBar(t) {
    var tot = (t.input || 0) + (t.output || 0) + (t.cacheRead || 0) + (t.cacheWrite || 0);
    var bar = el("div", "up-tv-composition");
    if (!tot) return bar;
    [
      { val: t.input, css: "var(--tm-in)" },
      { val: t.output, css: "var(--tm-out)" },
      { val: t.cacheRead, css: "var(--tm-cr)" },
      { val: t.cacheWrite, css: "var(--tm-cw)" }
    ].forEach(function (seg) {
      if (!seg.val) return;
      var part = el("i");
      part.style.width = ((seg.val / tot) * 100).toFixed(2) + "%";
      part.style.background = seg.css;
      bar.appendChild(part);
    });
    return bar;
  }

  function showBanner(msg) {
    var b = doc.getElementById("upBanner");
    if (!b) return;
    b.textContent = msg;
    b.hidden = false;
    if (typeof window.setTimeout === "function") {
      window.clearTimeout(showBanner._t);
      showBanner._t = window.setTimeout(function () {
        b.hidden = true;
      }, 3200);
    }
  }

  function getSlotData(harness) {
    var list = SLOT_CATALOG[harness] || [];
    var activeId = state.activeSlots[harness] || "default";
    for (var i = 0; i < list.length; i++) {
      if (list[i].id === activeId) return list[i];
    }
    return list[0];
  }

  function getQuotaSeries(kind) {
    var cl = getSlotData("claude");
    var cx = getSlotData("codex");
    var list = [
      { def: QUOTA_DEFS[0], pct: kind === "five_hour" ? cl.p5 : cl.p7, delta: kind === "five_hour" ? cl.d5 : cl.d7, resetMin: kind === "five_hour" ? cl.r5m : cl.r7h * 60, curve: kind === "five_hour" ? cl.curve5 : cl.curve7, elapsed: kind === "five_hour" ? 0.46 : 0.54 },
      { def: QUOTA_DEFS[1], pct: kind === "five_hour" ? cx.p5 : cx.p7, delta: kind === "five_hour" ? cx.d5 : cx.d7, resetMin: kind === "five_hour" ? cx.r5m : cx.r7h * 60, curve: kind === "five_hour" ? cx.curve5 : cx.curve7, elapsed: kind === "five_hour" ? 0.64 : 0.57 },
      { def: QUOTA_DEFS[2], pct: kind === "five_hour" ? AGY_QUOTA.agyg.p5 : AGY_QUOTA.agyg.p7, delta: kind === "five_hour" ? AGY_QUOTA.agyg.d5 : AGY_QUOTA.agyg.d7, resetMin: kind === "five_hour" ? AGY_QUOTA.agyg.r5m : AGY_QUOTA.agyg.r7h * 60, curve: kind === "five_hour" ? AGY_QUOTA.agyg.curve5 : AGY_QUOTA.agyg.curve7, elapsed: kind === "five_hour" ? 0.43 : 0.52 },
      { def: QUOTA_DEFS[3], pct: kind === "five_hour" ? AGY_QUOTA.agyc.p5 : AGY_QUOTA.agyc.p7, delta: kind === "five_hour" ? AGY_QUOTA.agyc.d5 : AGY_QUOTA.agyc.d7, resetMin: kind === "five_hour" ? AGY_QUOTA.agyc.r5m : AGY_QUOTA.agyc.r7h * 60, curve: kind === "five_hour" ? AGY_QUOTA.agyc.curve5 : AGY_QUOTA.agyc.curve7, elapsed: kind === "five_hour" ? 0.56 : 0.60 }
    ];
    return list;
  }

  function formatResetLabel(kind, resetMin) {
    if (kind === "five_hour") {
      var h = Math.floor(resetMin / 60);
      var m = resetMin % 60;
      return h > 0 ? (h + "h " + m + "m") : (m + "m");
    }
    var target = new Date(NOW + resetMin * 60000);
    var days = ["일", "월", "화", "수", "목", "금", "토"];
    var hh = String(target.getHours()).padStart(2, "0");
    var mm = String(target.getMinutes()).padStart(2, "0");
    return days[target.getDay()] + " " + hh + ":" + mm;
  }

  // ---- Legend ----
  function renderLegend() {
    var box = doc.getElementById("upLegend");
    if (!box) return;
    box.textContent = "";
    var isProgress = state.tab === "progress";
    var items = isProgress ? [
      { draw: function (s) { s.appendChild(svgEl("path", { d: "M2 12L32 2", "class": "up-ln", "stroke-width": 1.2, "stroke-dasharray": "4 4" })); }, title: "이상적 소비", desc: "균등 사용 기준선" },
      { draw: function (s) { s.appendChild(svgEl("polygon", { points: "2,12 32,2 2,2", fill: "var(--wb-fail)", opacity: "0.24" })); }, title: "붉은 영역", desc: "대각선 위 = 과소비 구간" },
      { draw: function (s) { s.appendChild(svgEl("rect", { x: 4, y: 1, width: 26, height: 12, rx: 3, fill: "var(--k-claude)" })); }, title: "끝점 배지", desc: "현재 경과 지점 (호버/클릭 강조)" }
    ] : [
      { draw: function (s) { s.appendChild(svgEl("path", { d: "M17 1V13", "class": "up-ln", "stroke-width": 1.2, "stroke-dasharray": "2 3" })); }, title: "현재", desc: "wall-clock 현재 시각선" },
      { draw: function (s) {
        s.appendChild(svgEl("rect", { x: 2, y: 3, width: 30, height: 8, rx: 4, fill: "var(--k-claude)", opacity: "0.25" }));
        s.appendChild(svgEl("rect", { x: 2, y: 3, width: 14, height: 8, rx: 4, fill: "var(--k-claude)" }));
      }, title: "간트 바", desc: "트랙 = 윈도우 전체 · 채움 = 사용 %" },
      { draw: function (s) {
        s.appendChild(svgEl("rect", { x: 2, y: 3, width: 30, height: 8, rx: 4, fill: "var(--k-claude)", opacity: "0.25" }));
        s.appendChild(svgEl("rect", { x: 2, y: 3, width: 10, height: 8, fill: "var(--k-claude)" }));
        s.appendChild(svgEl("rect", { x: 12, y: 3, width: 11, height: 8, fill: "var(--wb-fail)" }));
      }, title: "붉은 구간", desc: "현재를 넘은 채움 = 오버페이스" }
    ];
    items.forEach(function (it) {
      var sp = el("span");
      var s = svgEl("svg", { viewBox: "0 0 34 14", "aria-hidden": "true" });
      it.draw(s);
      sp.appendChild(s);
      var tWrap = el("span");
      tWrap.appendChild(el("b", "", it.title + " "));
      tWrap.appendChild(doc.createTextNode(it.desc));
      sp.appendChild(tWrap);
      box.appendChild(sp);
    });
  }

  // ---- Focus sync for Tabs 1 & 2 ----
  var activeChartCaches = [];

  function applyFocusState() {
    var f = state.focusK;
    activeChartCaches.forEach(function (c) {
      c.focusLayers.forEach(function (it) { it.el.classList.toggle("is-focus", !!f && it.k === f); });
      c.seriesLayers.forEach(function (it) { it.el.classList.toggle("is-dim", !!f && it.k !== f); });
      c.pinLayers.forEach(function (it) { it.el.classList.toggle("is-dim", !!f && it.k !== f); });
      c.callouts.forEach(function (it) { it.el.hidden = !(!!f && it.k === f); });
    });
    var rows = doc.querySelectorAll(".up-hr[data-k]");
    for (var i = 0; i < rows.length; i++) {
      var rk = rows[i].getAttribute("data-k");
      rows[i].classList.toggle("is-focus", !!f && rk === f);
      rows[i].classList.toggle("is-dim", !!f && rk !== f);
    }
  }

  function setFocus(k, lock) {
    state.focusK = k;
    if (lock !== undefined) state.focusLocked = !!lock;
    applyFocusState();
  }

  function toggleFocusLock(k) {
    if (state.focusLocked && state.focusK === k) {
      state.focusLocked = false;
      state.focusK = null;
    } else {
      state.focusLocked = true;
      state.focusK = k;
    }
    applyFocusState();
  }

  // ---- Tab 1 & Tab 2: Quota Charts + Bottom Split ----
  function pinStyle(k) {
    if (k === "codex") return { bg: "var(--k-codex-bg)", fg: "var(--k-codex-fg)", stroke: "var(--k-codex-stroke)" };
    return { bg: "var(--k-" + k + ")", fg: "#f2f2ef", stroke: "none" };
  }

  function drawProgressChartPanel(kind, title, sub) {
    var W = 504;
    var H = state.frameMode === "before" ? 172 : 210;
    var x0 = 32, x1 = W - 46, y0 = 16, y1 = H - 24;
    var X = function (e) { return x0 + e * (x1 - x0); };
    var Y = function (p) { return y1 - (p / 100) * (y1 - y0); };

    var panel = el("section", "up-cpanel");
    var hd = el("div", "up-cp-h");
    var hl = el("div", "up-cp-hl");
    hl.appendChild(el("span", "up-cp-t", title));
    hl.appendChild(el("span", "up-cp-s", sub));
    hd.appendChild(hl);
    panel.appendChild(hd);

    var body = el("div", "up-cp-body");
    var stage = el("div", "up-cstage");
    var base = svgEl("svg", { "class": "up-csvg up-clayer-base", viewBox: "0 0 " + W + " " + H });
    base.appendChild(svgEl("polygon", { "class": "up-wash", points: x0 + "," + y1 + " " + x1 + "," + y0 + " " + x0 + "," + y0 }));
    [0, 50, 100].forEach(function (p) {
      base.appendChild(svgEl("line", { "class": "usage-grid", x1: x0, x2: x1, y1: Y(p), y2: Y(p) }));
      base.appendChild(svgEl("text", { x: p === 0 ? 20 : p === 50 ? 14 : 4, y: Y(p) + 3 }, String(p)));
    });
    [0, 50, 100].forEach(function (p, i) {
      if (i) base.appendChild(svgEl("line", { "class": "usage-day-grid", x1: X(p / 100), x2: X(p / 100), y1: y0, y2: y1 }));
      base.appendChild(svgEl("text", { x: X(p / 100), y: H - 8, "text-anchor": i === 0 ? "start" : i === 2 ? "end" : "middle" }, p + "%"));
    });
    base.appendChild(svgEl("path", { "class": "usage-ideal", d: "M" + x0 + " " + y1 + "L" + x1 + " " + y0, "stroke-dasharray": "4 4" }));
    stage.appendChild(base);

    var series = getQuotaSeries(kind);
    var cache = { focusLayers: [], seriesLayers: [], pinLayers: [], callouts: [] };
    var pins = [];
    series.forEach(function (s, idx) {
      var pts = s.curve.map(function (pct, pi) {
        var frac = (pi / Math.max(1, s.curve.length - 1)) * s.elapsed;
        return { x: X(frac), y: Y(pct) };
      });
      var last = pts[pts.length - 1];
      var pw = s.def.short.length > 2 ? 32 : 24;
      var px = last.x + 10;
      if (px + pw > W - 2) px = last.x - pw - 10;
      pins.push({ s: s, pts: pts, last: last, x: px, ly: last.y, w: pw, leftSide: px < last.x, idx: idx });
    });
    pins.sort(function (a, b) { return a.ly - b.ly; });
    for (var i = 1; i < pins.length; i++) {
      if (pins[i].ly - pins[i - 1].ly < 18) pins[i].ly = pins[i - 1].ly + 18;
    }

    var clipPoly = x0 + "," + y1 + " " + x1 + "," + y0 + " " + x1 + ",0 " + x0 + ",0";
    pins.forEach(function (p, idx) {
      var s = p.s;
      var col = "var(--k-" + s.def.k + ")";
      var d = p.pts.map(function (pt, pi) { return (pi === 0 ? "M" : "L") + pt.x.toFixed(1) + " " + pt.y.toFixed(1); }).join("");
      var cid = "clip-" + kind + "-" + idx;

      var fSvg = svgEl("svg", { "class": "up-csvg up-clayer up-clayer-focus", viewBox: "0 0 " + W + " " + H, "data-k": s.def.k });
      var defs = svgEl("defs");
      var cp = svgEl("clipPath", { id: cid });
      cp.appendChild(svgEl("polygon", { points: clipPoly }));
      defs.appendChild(cp);
      fSvg.appendChild(defs);
      var areaD = d + "L" + p.last.x.toFixed(1) + " " + y1 + "L" + p.pts[0].x.toFixed(1) + " " + y1 + "Z";
      fSvg.appendChild(svgEl("path", { "class": "usage-area", d: areaD, fill: col }));
      fSvg.appendChild(svgEl("path", { "class": "usage-excess", d: areaD, fill: "var(--wb-fail)", "clip-path": "url(#" + cid + ")" }));
      fSvg.appendChild(svgEl("path", { "class": "up-focus-actual", d: d, stroke: col, "stroke-width": 2.6 }));
      stage.appendChild(fSvg);
      cache.focusLayers.push({ k: s.def.k, el: fSvg });

      var sSvg = svgEl("svg", { "class": "up-csvg up-clayer up-clayer-ser", viewBox: "0 0 " + W + " " + H, "data-k": s.def.k });
      sSvg.appendChild(svgEl("path", { "class": "usage-actual", d: d, stroke: col, "stroke-width": 2.0 }));
      sSvg.appendChild(svgEl("circle", { "class": "usage-point", cx: p.last.x.toFixed(1), cy: p.last.y.toFixed(1), r: 4, fill: col }));
      var lx1 = p.leftSide ? p.last.x - 4 : p.last.x + 4;
      var lx2 = p.leftSide ? p.x + p.w : p.x;
      sSvg.appendChild(svgEl("line", { "class": "up-leader", x1: lx1.toFixed(1), y1: p.last.y.toFixed(1), x2: lx2.toFixed(1), y2: p.ly.toFixed(1) }));
      stage.appendChild(sSvg);
      cache.seriesLayers.push({ k: s.def.k, el: sSvg });

      var pSvg = svgEl("svg", { "class": "up-csvg up-clayer up-clayer-pin", viewBox: "0 0 " + W + " " + H, "data-k": s.def.k });
      var st = pinStyle(s.def.k);
      var g = svgEl("g", { "class": "up-pin", "data-k": s.def.k, tabindex: "0", role: "button", transform: "translate(" + p.x.toFixed(1) + "," + (p.ly - 7.5).toFixed(1) + ")" });
      g.appendChild(svgEl("rect", { width: p.w, height: 15, rx: 4, fill: st.bg, stroke: st.stroke, "stroke-width": st.stroke === "none" ? 0 : 1 }));
      g.appendChild(svgEl("text", { x: (p.w / 2).toFixed(1), y: 10.6, "text-anchor": "middle", fill: st.fg }, s.def.short));
      g.addEventListener("mouseenter", function () { if (!state.focusLocked) setFocus(s.def.k); });
      g.addEventListener("mouseleave", function () { if (!state.focusLocked) setFocus(null); });
      g.addEventListener("click", function () { toggleFocusLock(s.def.k); });
      pSvg.appendChild(g);
      stage.appendChild(pSvg);
      cache.pinLayers.push({ k: s.def.k, el: pSvg });

      var xPct = (p.last.x / W) * 100;
      var yPct = (p.last.y / H) * 100;
      var callout = el("div", "up-callout" + (xPct > 62 ? " flip-x" : "") + (yPct < 24 ? " flip-y" : ""));
      callout.hidden = true;
      callout.style.left = xPct.toFixed(1) + "%";
      callout.style.top = yPct.toFixed(1) + "%";
      callout.appendChild(hBadge(s.def.k, s.def.short, true));
      callout.appendChild(el("b", "", s.pct + "%"));
      callout.appendChild(el("span", s.delta > 0 ? "over" : "under", "(" + (s.delta > 0 ? "+" : "") + s.delta + "%)"));
      callout.appendChild(el("span", "dim", "↻ " + formatResetLabel(kind, s.resetMin)));
      body.appendChild(callout);
      cache.callouts.push({ k: s.def.k, el: callout });
    });

    body.appendChild(stage);
    panel.appendChild(body);
    activeChartCaches.push(cache);
    return panel;
  }

  function drawTimelineChartPanel(kind, title, sub) {
    var W = 504;
    var H = state.frameMode === "before" ? 218 : 210;
    var x0 = 40, x1 = W - 12, yt = 16;
    var yb = state.frameMode === "before" ? 122 : 114;
    var ly0 = yb + 13, lh = 13, ls = 17;
    var yEnd = ly0 + 4 * ls - 4;
    var X = function (e) { return x0 + e * (x1 - x0); };
    var Y = function (p) { return yb - (p / 100) * (yb - yt); };
    var nowPos = 0.56;
    var nowX = X(nowPos);

    var panel = el("section", "up-cpanel");
    var hd = el("div", "up-cp-h");
    var hl = el("div", "up-cp-hl");
    hl.appendChild(el("span", "up-cp-t", title));
    hl.appendChild(el("span", "up-cp-s", sub));
    hd.appendChild(hl);
    panel.appendChild(hd);

    var body = el("div", "up-cp-body");
    var stage = el("div", "up-cstage");
    var base = svgEl("svg", { "class": "up-csvg up-clayer-base", viewBox: "0 0 " + W + " " + H });
    base.appendChild(svgEl("rect", { "class": "up-fut", x: nowX.toFixed(1), y: yt - 6, width: (x1 - nowX).toFixed(1), height: yEnd - yt + 6 }));

    [0, 50, 100].forEach(function (p) {
      base.appendChild(svgEl("line", { "class": "usage-grid", x1: x0, x2: x1, y1: Y(p), y2: Y(p) }));
      base.appendChild(svgEl("text", { x: p === 0 ? 28 : p === 50 ? 22 : 12, y: Y(p) + 3 }, String(p)));
    });

    var axisTicks = kind === "five_hour"
      ? [[0.04, "08:30"], [0.28, "10:00"], [0.56, "11:44"], [0.78, "13:00"], [0.96, "14:15"]]
      : [[0.06, "11/29 토"], [0.30, "12/1 월"], [0.56, "12/3 수"], [0.80, "12/5 금"], [0.96, "12/7 일"]];
    axisTicks.forEach(function (tk) {
      var tx = X(tk[0]);
      base.appendChild(svgEl("line", { "class": "usage-day-grid", x1: tx.toFixed(1), x2: tx.toFixed(1), y1: yt, y2: yEnd }));
      base.appendChild(svgEl("text", { x: tx.toFixed(1), y: H - 5, "text-anchor": "middle" }, tk[1]));
    });
    base.appendChild(svgEl("line", { "class": "usage-now", x1: nowX.toFixed(1), x2: nowX.toFixed(1), y1: yt - 4, y2: yEnd + 2, "stroke-dasharray": "2 3" }));
    base.appendChild(svgEl("text", { "class": "usage-now-label", x: nowX.toFixed(1), y: yt - 6, "text-anchor": "middle" }, "현재"));
    stage.appendChild(base);

    var series = getQuotaSeries(kind);
    var cache = { focusLayers: [], seriesLayers: [], pinLayers: [], callouts: [] };
    series.forEach(function (s, idx) {
      var col = "var(--k-" + s.def.k + ")";
      var startFrac = Math.max(0.02, nowPos - s.elapsed * 0.92);
      var endFrac = Math.min(0.98, startFrac + 0.92);
      var pts = s.curve.map(function (pct, pi) {
        var f = startFrac + (pi / Math.max(1, s.curve.length - 1)) * (nowPos - startFrac);
        return { x: X(f), y: Y(pct) };
      });
      var last = pts[pts.length - 1];
      var d = pts.map(function (pt, pi) { return (pi === 0 ? "M" : "L") + pt.x.toFixed(1) + " " + pt.y.toFixed(1); }).join("");
      var laneY = ly0 + idx * ls;
      var xs = X(startFrac), xe = X(endFrac), trkW = Math.max(12, xe - xs);
      var fe = xs + (s.pct / 100) * trkW;

      var fSvg = svgEl("svg", { "class": "up-csvg up-clayer up-clayer-focus", viewBox: "0 0 " + W + " " + H, "data-k": s.def.k });
      fSvg.appendChild(svgEl("path", { "class": "up-focus-actual", d: d, stroke: col, "stroke-width": 2.5 }));
      fSvg.appendChild(svgEl("path", { d: "M" + xs.toFixed(1) + " " + Y(0) + "L" + xe.toFixed(1) + " " + Y(100), stroke: col, "stroke-width": 1.3, "stroke-dasharray": "4 4", fill: "none", opacity: "0.8" }));
      fSvg.appendChild(svgEl("rect", { x: xs.toFixed(1), y: laneY, width: trkW.toFixed(1), height: lh, rx: lh / 2, fill: "none", stroke: "var(--wb-fg)", "stroke-width": 1, "stroke-opacity": "0.55" }));
      stage.appendChild(fSvg);
      cache.focusLayers.push({ k: s.def.k, el: fSvg });

      var sSvg = svgEl("svg", { "class": "up-csvg up-clayer up-clayer-ser", viewBox: "0 0 " + W + " " + H, "data-k": s.def.k });
      sSvg.appendChild(svgEl("path", { "class": "usage-actual", d: d, stroke: col, "stroke-width": 1.9 }));
      sSvg.appendChild(svgEl("circle", { "class": "usage-point", cx: last.x.toFixed(1), cy: last.y.toFixed(1), r: 3.8, fill: col }));

      var st = pinStyle(s.def.k);
      var pw = s.def.short.length > 2 ? 32 : 24;
      var gl = svgEl("g", { "class": "up-gl", "data-k": s.def.k });
      gl.appendChild(svgEl("rect", { x: 2, y: laneY, width: pw, height: lh, rx: 4, fill: st.bg, stroke: st.stroke, "stroke-width": st.stroke === "none" ? 0 : 1 }));
      gl.appendChild(svgEl("text", { x: (2 + pw / 2).toFixed(1), y: (laneY + 9.6).toFixed(1), "text-anchor": "middle", fill: st.fg, "class": "up-gl-tag" }, s.def.short));
      gl.appendChild(svgEl("rect", { x: xs.toFixed(1), y: laneY, width: trkW.toFixed(1), height: lh, rx: lh / 2, fill: "color-mix(in srgb, " + col + " 20%, transparent)" }));
      var baseW = Math.max(0, Math.min(fe, nowX) - xs);
      gl.appendChild(svgEl("rect", { x: xs.toFixed(1), y: laneY, width: baseW.toFixed(1), height: lh, rx: lh / 2, fill: col }));
      if (fe > nowX) {
        gl.appendChild(svgEl("rect", { x: nowX.toFixed(1), y: laneY, width: (fe - nowX).toFixed(1), height: lh, rx: 2, fill: "var(--wb-fail)", opacity: "0.92" }));
      }
      var rLbl = "↻ " + formatResetLabel(kind, s.resetMin);
      gl.appendChild(svgEl("text", { "class": "up-lbl out", x: (xe - 6).toFixed(1), y: (laneY + 9.6).toFixed(1), "text-anchor": "end" }, rLbl));
      gl.addEventListener("mouseenter", function () { if (!state.focusLocked) setFocus(s.def.k); });
      gl.addEventListener("mouseleave", function () { if (!state.focusLocked) setFocus(null); });
      gl.addEventListener("click", function () { toggleFocusLock(s.def.k); });
      sSvg.appendChild(gl);
      stage.appendChild(sSvg);
      cache.seriesLayers.push({ k: s.def.k, el: sSvg });

      var callout = el("div", "up-callout flip-y");
      callout.hidden = true;
      callout.style.left = ((last.x / W) * 100).toFixed(1) + "%";
      callout.style.top = ((last.y / H) * 100).toFixed(1) + "%";
      callout.appendChild(hBadge(s.def.k, s.def.short, true));
      callout.appendChild(el("b", "", s.pct + "%"));
      callout.appendChild(el("span", s.delta > 0 ? "over" : "under", "(" + (s.delta > 0 ? "+" : "") + s.delta + "%)"));
      callout.appendChild(el("span", "dim", rLbl));
      body.appendChild(callout);
      cache.callouts.push({ k: s.def.k, el: callout });
    });

    body.appendChild(stage);
    panel.appendChild(body);
    activeChartCaches.push(cache);
    return panel;
  }

  function buildQuotaBarCell(kindLabel, pct, delta, resetText, colorVar, elapsedPct) {
    var cell = el("div", "up-nc");
    var top = el("div", "up-nc-t");
    top.appendChild(el("span", "up-nc-k", kindLabel));
    top.appendChild(el("span", "up-nc-n", pct + "%"));
    top.appendChild(el("span", "up-nc-p " + (delta > 0 ? "over" : "under"), (delta > 0 ? "+" : "") + delta + "%"));
    top.appendChild(el("span", "up-nc-r", "↻ " + resetText));
    cell.appendChild(top);
    var mg = el("div", "up-mg");
    mg.style.setProperty("--kc", colorVar);
    var f1 = el("i", "f1");
    f1.style.width = Math.min(pct, elapsedPct).toFixed(1) + "%";
    mg.appendChild(f1);
    if (pct > elapsedPct) {
      var f2 = el("i", "f2");
      f2.style.left = elapsedPct.toFixed(1) + "%";
      f2.style.width = (pct - elapsedPct).toFixed(1) + "%";
      mg.appendChild(f2);
    }
    var nw = el("i", "nw");
    nw.style.left = elapsedPct.toFixed(1) + "%";
    mg.appendChild(nw);
    cell.appendChild(mg);
    return cell;
  }

  function buildSlotPillsForHarness(harness, onChange) {
    var slots = SLOT_CATALOG[harness] || [];
    var wrap = el("span", "up-slots");
    slots.forEach(function (slot) {
      var isOn = (state.activeSlots[harness] || "default") === slot.id;
      var btn = el("button", "up-sp", slot.label);
      btn.type = "button";
      btn.setAttribute("aria-pressed", String(isOn));
      btn.addEventListener("click", function (ev) {
        if (ev && ev.stopPropagation) ev.stopPropagation();
        if (state.activeSlots[harness] === slot.id) return;
        state.activeSlots[harness] = slot.id;
        showBanner(harness.toUpperCase() + " 기본 슬롯을 '" + slot.label + "'(으)로 전환했습니다.");
        onChange();
      });
      wrap.appendChild(btn);
    });
    return wrap;
  }

  function renderProgressOrTimelineTab(scroll, mode) {
    activeChartCaches = [];
    var chartGrid = el("div", "up-cgrid");
    if (mode === "progress") {
      chartGrid.appendChild(drawProgressChartPanel("five_hour", "5H 윈도우 (5시간)", "윈도우 경과 % → 사용 %"));
      chartGrid.appendChild(drawProgressChartPanel("seven_day", "7D 주간 윈도우", "윈도우 경과 % → 사용 %"));
    } else {
      chartGrid.appendChild(drawTimelineChartPanel("five_hour", "5H 타임라인", "wall-clock · 리셋 간트"));
      chartGrid.appendChild(drawTimelineChartPanel("seven_day", "7D 타임라인", "wall-clock · 리셋 간트"));
    }
    scroll.appendChild(chartGrid);

    var split = el("div", "up-bottom-split");

    // Left column: Provider quota rows
    var leftCol = el("div", "up-col-left");
    var g1Head = el("div", "up-grp-h");
    g1Head.appendChild(el("span", "up-grp-n", "①"));
    var g1Title = el("span", "up-grp-t", "외부 CLI 하네스 플랜 · 슬롯");
    g1Title.appendChild(el("small", "", "행에 마우스를 올리면 그래프에서 강조"));
    g1Head.appendChild(g1Title);
    leftCol.appendChild(g1Head);

    var rowsBox = el("div", "up-rows");
    function addQuotaRow(container, k, short, name, harness, slotObj, withSlots) {
      var row = el("div", "up-hr");
      row.setAttribute("data-k", k);
      row.addEventListener("mouseenter", function () { if (!state.focusLocked) setFocus(k); });
      row.addEventListener("mouseleave", function () { if (!state.focusLocked) setFocus(null); });
      row.addEventListener("click", function () { toggleFocusLock(k); });

      var idWrap = el("div", "up-hr-id");
      idWrap.appendChild(hBadge(k, short, false));
      idWrap.appendChild(el("span", "up-hr-name", name));
      if (withSlots) {
        idWrap.appendChild(buildSlotPillsForHarness(harness, function () { renderCurrentTab(); }));
      }
      row.appendChild(idWrap);
      row.appendChild(buildQuotaBarCell("5H", slotObj.p5, slotObj.d5, formatResetLabel("five_hour", slotObj.r5m), "var(--k-" + k + ")", 46));
      row.appendChild(buildQuotaBarCell("7D", slotObj.p7, slotObj.d7, formatResetLabel("seven_day", slotObj.r7h * 60), "var(--k-" + k + ")", 54));
      container.appendChild(row);
    }

    addQuotaRow(rowsBox, "claude", "Cl", "Claude", "claude", getSlotData("claude"), true);
    addQuotaRow(rowsBox, "codex", "Cx", "Codex", "codex", getSlotData("codex"), true);

    var hg = el("div", "up-hg");
    var hh = el("div", "up-hg-h");
    hh.appendChild(hBadge("agy", "Ag", false));
    hh.appendChild(el("span", "up-hr-name", "Antigravity"));
    hh.appendChild(el("span", "up-pill ok dot", "단일 계정"));
    hg.appendChild(hh);
    var kids = el("div", "up-hg-kids");
    addQuotaRow(kids, "agyg", "Ag·G", "Gemini", "agy", AGY_QUOTA.agyg, false);
    addQuotaRow(kids, "agyc", "Ag·C", "Claude / GPT", "agy", AGY_QUOTA.agyc, false);
    hg.appendChild(kids);
    rowsBox.appendChild(hg);

    var piRow = el("div", "up-hr");
    var piId = el("div", "up-hr-id");
    piId.appendChild(hBadge("pi", "Pi", false));
    piId.appendChild(el("span", "up-hr-name", "Pi"));
    piId.appendChild(buildSlotPillsForHarness("pi", function () { renderCurrentTab(); }));
    piRow.appendChild(piId);
    var piSt = el("div", "up-hr-status");
    piSt.appendChild(el("span", "", "멀티 프로바이더 · 플랜 한도 없음"));
    piSt.appendChild(el("span", "up-pill", "실시간 추적"));
    piRow.appendChild(piSt);
    rowsBox.appendChild(piRow);

    leftCol.appendChild(rowsBox);
    split.appendChild(leftCol);

    // Right column: Werk/OpenRouter summary + Active Sessions
    var rightCol = el("div", "up-col-right");
    var g2Head = el("div", "up-grp-h");
    g2Head.appendChild(el("span", "up-grp-n", "②"));
    var g2Title = el("span", "up-grp-t", "Werk 크레딧 · 활성 세션");
    g2Title.appendChild(el("small", "", "OpenRouter + 세션별 슬롯"));
    g2Head.appendChild(g2Title);
    rightCol.appendChild(g2Head);

    var rStack = el("div", "up-right-stack");
    var wCard = el("div", "up-werk-card");
    var wTop = el("div", "up-w-toprow");
    wTop.appendChild(el("span", "up-w-hb", "OR"));
    wTop.appendChild(el("span", "up-hr-name", "OpenRouter"));
    wTop.appendChild(el("span", "up-w-bal", "$" + WERK_DATA.balance.toFixed(2)));
    wTop.appendChild(el("span", "up-w-delta", "-$" + WERK_DATA.spend7d.toFixed(2) + " / 7일"));
    wTop.appendChild(el("span", "up-w-rw", "약 " + WERK_DATA.runwayDays + "일"));
    wCard.appendChild(wTop);

    var wBarLine = el("div", "up-w-barline");
    var wBWrap = el("div", "up-w-bwrap");
    var wMeta = el("div", "up-w-bmeta");
    wMeta.appendChild(el("span", "", "총 $" + WERK_DATA.totalCredits.toFixed(2) + " 중 $" + WERK_DATA.balance.toFixed(2) + " 남음"));
    wMeta.appendChild(el("b", "", "$" + WERK_DATA.avgDaily.toFixed(2) + "/일"));
    wBWrap.appendChild(wMeta);
    var wTrack = el("div", "up-w-btrack");
    var wFill = el("i");
    wFill.style.width = ((WERK_DATA.balance / WERK_DATA.totalCredits) * 100).toFixed(1) + "%";
    wTrack.appendChild(wFill);
    wBWrap.appendChild(wTrack);
    wBarLine.appendChild(wBWrap);

    var mini7 = el("div", "up-w-mini7");
    var maxD = Math.max.apply(null, WERK_DATA.daily7);
    WERK_DATA.daily7.forEach(function (v, idx) {
      var bar = el("i", idx === 6 ? "is-today" : "");
      bar.style.height = Math.max(4, Math.round((v / maxD) * 20)) + "px";
      bar.title = "$" + v.toFixed(2);
      mini7.appendChild(bar);
    });
    wBarLine.appendChild(mini7);
    wCard.appendChild(wBarLine);

    var wMods = el("div", "up-w-models");
    WERK_DATA.topModels.forEach(function (m) {
      var chip = el("span", "up-w-mchip");
      var dot = el("i");
      dot.style.background = m.color;
      chip.appendChild(dot);
      chip.appendChild(el("span", "", m.name));
      chip.appendChild(el("b", "", "$" + m.usd.toFixed(2)));
      wMods.appendChild(chip);
    });
    wCard.appendChild(wMods);
    rStack.appendChild(wCard);

    // Active Sessions Card
    var sessCard = el("div", "up-sess-card");
    var sessHd = el("div", "up-sess-head");
    sessHd.appendChild(el("span", "", "활성 세션 (" + state.sessions.length + ")"));
    var pendCount = state.sessions.filter(function (s) { return !!s.pending; }).length;
    if (pendCount > 0) sessHd.appendChild(el("span", "up-pill warn", "전환 대기 " + pendCount));
    sessHd.appendChild(el("span", "up-rsp"));
    sessHd.appendChild(el("span", "dim", "세션별 슬롯 지정"));
    sessCard.appendChild(sessHd);

    var sessBody = el("div", "up-sess-body");
    state.sessions.forEach(function (sess) {
      var sr = el("div", "up-srow");
      var srt = el("div", "up-srow-t");
      srt.appendChild(hBadge(sess.k, sess.backend === "codex" ? "Cx" : sess.backend === "claude" ? "Cl" : "Pi", true));
      srt.appendChild(el("span", "up-ttl", sess.title));
      srt.appendChild(el("span", "up-pill", sess.backend));
      sr.appendChild(srt);

      var sSlots = el("div", "up-srow-slots");
      (SLOT_CATALOG[sess.backend] || []).forEach(function (slot) {
        var isCur = sess.slot === slot.id;
        var isPend = sess.pending === slot.id;
        var sb = el("button", "up-sp", slot.label);
        sb.type = "button";
        sb.setAttribute("aria-pressed", String(isCur));
        if (isPend) sb.appendChild(el("span", "up-qtag", "대기"));
        sb.addEventListener("click", function () {
          if (isCur) return;
          sess.slot = slot.id;
          sess.pending = null;
          showBanner("세션 '" + sess.title + "' 슬롯을 '" + slot.label + "'(으)로 전환했습니다.");
          renderCurrentTab();
        });
        sSlots.appendChild(sb);
      });
      sr.appendChild(sSlots);
      sessBody.appendChild(sr);
    });
    sessCard.appendChild(sessBody);
    rStack.appendChild(sessCard);

    rightCol.appendChild(rStack);
    split.appendChild(rightCol);
    scroll.appendChild(split);
  }

  // ---- Tab 3: Token Matrix ----
  function renderMatrixTab(pinned, scroll) {
    pinned.hidden = false;
    var activeExpanded = state.frameMode === "before" ? state.matrixExpandedBefore : state.matrixExpandedAfter;

    var ranges = ["3h", "24h", "7d", "35d"];
    var grand = {};
    ranges.forEach(function (r) {
      grand[r] = { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, turns: 0, pricedUSD: 0, totalTokens: 0 };
      HARNESSES.forEach(function (h) {
        var agg = aggregateHarness(h.id, r);
        grand[r].input += agg.input;
        grand[r].output += agg.output;
        grand[r].cacheRead += agg.cacheRead;
        grand[r].cacheWrite += agg.cacheWrite;
        grand[r].turns += agg.turns;
        grand[r].pricedUSD += agg.pricedUSD;
        grand[r].totalTokens += agg.totalTokens;
      });
    });

    // 4-Card KPI Strip (7D 합계, 캐시 적중, 총 턴 수, API 환산 추정)
    var kpis = el("div", "up-tv-a-kpis");
    function addKpi(label, valText, subText, pillText, positive, extraMeter) {
      var card = el("div", "up-tv-a-kpi");
      var hd = el("div", "up-tv-kpi-label");
      hd.appendChild(el("span", "", label));
      if (pillText) hd.appendChild(el("span", "up-tv-pill" + (positive ? " is-positive" : ""), pillText));
      card.appendChild(hd);
      card.appendChild(el("div", "up-tv-kpi-value", valText));
      if (subText) card.appendChild(el("div", "up-tv-kpi-sub dim", subText));
      if (typeof extraMeter === "number") {
        var m = el("div", "up-tv-meter");
        var f = el("i");
        f.style.width = extraMeter.toFixed(1) + "%";
        m.appendChild(f);
        card.appendChild(m);
      }
      kpis.appendChild(card);
    }

    var w7 = grand["7d"];
    var w35 = grand["35d"];
    var hit7 = cacheHitPct(w7) || 0;
    addKpi(
      "7D 합계",
      fmtTok(w7.totalTokens),
      "입력 " + fmtTok(w7.input) + " · 출력 " + fmtTok(w7.output) + " · 캐시 " + fmtTok(w7.cacheRead + w7.cacheWrite),
      "35D " + fmtTok(w35.totalTokens),
      true
    );
    addKpi(
      "캐시 적중",
      fmtPct(hit7, 1),
      "캐시 읽기 " + fmtTok(w7.cacheRead) + " · 쓰기 " + fmtTok(w7.cacheWrite),
      "7D 기준",
      true,
      hit7
    );
    addKpi(
      "총 턴 수",
      fmtExact(w7.turns) + "턴",
      "3H " + fmtExact(grand["3h"].turns) + "턴 · 24H " + fmtExact(grand["24h"].turns) + "턴",
      "35D " + fmtExact(w35.turns) + "턴",
      false
    );
    addKpi(
      "API 환산 추정",
      fmtUsd(w7.pricedUSD),
      "35D 누적 " + fmtUsd(w35.pricedUSD) + " · models.dev 기준",
      "구독 외 추정",
      false
    );
    pinned.appendChild(kpis);

    // Pinned panel header + composition legend
    var pHead = el("div", "up-tv-panel-head");
    var pTitle = el("div", "up-tv-panel-title");
    pTitle.appendChild(el("strong", "", "하네스 × 기간 누적 매트릭스"));
    pTitle.appendChild(el("span", "dim", "행을 클릭해 모델별 세부 내역과 5주 추이 펼치기/접기"));
    pHead.appendChild(pTitle);

    var legend = el("div", "up-tv-a-legend dim");
    [
      ["입력", "--tm-in"],
      ["출력", "--tm-out"],
      ["캐시 읽기", "--tm-cr"],
      ["캐시 쓰기", "--tm-cw"]
    ].forEach(function (lg) {
      var sp = el("span");
      var dot = el("i");
      dot.style.background = "var(" + lg[1] + ")";
      sp.appendChild(dot);
      sp.appendChild(el("span", "", lg[0]));
      legend.appendChild(sp);
    });
    pHead.appendChild(legend);
    pinned.appendChild(pHead);

    // Scrollable 6-column table
    var shell = el("div", "up-tv-table-shell");
    var table = el("table", "up-tv-table up-tv-a-table");
    var thead = el("thead");
    var htr = el("tr");
    ["하네스", "3H", "24H", "7D (최근 7일)", "35D", "구성 비율 (35D)"].forEach(function (colName, idx) {
      htr.appendChild(el("th", idx === 3 ? "up-tv-a-week" : "", colName));
    });
    thead.appendChild(htr);
    table.appendChild(thead);

    var tbody = el("tbody");
    HARNESSES.forEach(function (h) {
      var agg35 = aggregateHarness(h.id, "35d");
      var isExp = activeExpanded.has(h.id);
      var tr = el("tr", "up-tv-a-row");
      tr.setAttribute("data-harness", h.id);

      var tdName = el("td");
      var btn = el("button", "up-tv-harness");
      btn.type = "button";
      btn.setAttribute("aria-expanded", String(isExp));
      btn.appendChild(el("span", "up-tv-chevron", "›"));
      btn.appendChild(hBadge(h.k, h.short, false));
      btn.appendChild(el("span", "", h.label));
      tdName.appendChild(btn);
      tr.appendChild(tdName);

      ranges.forEach(function (r) {
        var agg = aggregateHarness(h.id, r);
        var td = el("td", r === "7d" ? "up-tv-a-week" : "");
        if (agg.totalTokens > 0) {
          td.appendChild(el("div", "up-tv-a-num", fmtTok(agg.totalTokens)));
          var share = (agg.totalTokens / Math.max(1, grand[r].totalTokens)) * 100;
          td.appendChild(el("div", "up-tv-a-sub dim", share.toFixed(0) + "% · " + agg.turns + "턴"));
        } else {
          td.appendChild(el("div", "up-tv-a-num dim", "—"));
          td.appendChild(el("div", "up-tv-a-sub dim", "0턴"));
        }
        tr.appendChild(td);
      });

      var tdComp = el("td");
      tdComp.appendChild(compBar(agg35));
      var hit35 = cacheHitPct(agg35);
      tdComp.appendChild(el("div", "up-tv-a-sub dim", hit35 === null ? "—" : "캐시 적중 " + hit35.toFixed(0) + "%"));
      tr.appendChild(tdComp);

      var detailRow = el("tr", "up-tv-a-detail-row");
      detailRow.hidden = !isExp;
      var detailTd = el("td", "up-tv-a-detail-cell");
      detailTd.colSpan = 6;

      var detailGrid = el("div", "up-tv-a-detail");
      var mTable = el("table", "up-tv-table up-tv-a-models");
      var mHead = el("thead").appendChild(el("tr"));
      ["모델 · 35D", "입력", "출력", "캐시 읽기", "캐시 쓰기", "합계"].forEach(function (c) {
        mHead.appendChild(el("th", "", c));
      });
      mTable.appendChild(mHead.parentNode);
      var mBody = el("tbody");
      agg35.models.forEach(function (m) {
        var mtr = el("tr");
        mtr.appendChild(el("td", "", m.model));
        mtr.appendChild(el("td", "", fmtTok(m.input)));
        mtr.appendChild(el("td", "", fmtTok(m.output)));
        mtr.appendChild(el("td", "", fmtTok(m.cacheRead)));
        mtr.appendChild(el("td", "", fmtTok(m.cacheWrite)));
        mtr.appendChild(el("td", "", fmtTok(m.total)));
        mBody.appendChild(mtr);
      });
      mTable.appendChild(mBody);
      detailGrid.appendChild(mTable);

      var trendBox = el("div", "up-tv-a-trend");
      var trendHd = el("div", "up-tv-panel-head");
      trendHd.appendChild(el("strong", "", "5주 추이"));
      trendHd.appendChild(el("span", "up-tv-pill", h.anchor === "seven_day" ? "7D 리셋 기준" : "UTC 주간"));
      trendBox.appendChild(trendHd);
      var bars = el("div", "up-tv-a-bars");
      var weeks = TOKEN_USAGE[h.id].weekly5;
      var maxW = Math.max.apply(null, weeks);
      var wLabels = ["11/05", "11/12", "11/19", "11/26", "이번 주"];
      weeks.forEach(function (val, wi) {
        var b = el("div", "up-tv-a-bar");
        var fill = el("i", wi === 4 ? "is-on" : "");
        fill.style.height = Math.max(4, Math.round((val / Math.max(1, maxW)) * 36)) + "px";
        fill.style.setProperty("--up-tv-hue", h.color);
        fill.title = fmtExact(val);
        b.appendChild(fill);
        b.appendChild(el("span", "dim", wLabels[wi]));
        bars.appendChild(b);
      });
      trendBox.appendChild(bars);
      detailGrid.appendChild(trendBox);

      detailTd.appendChild(detailGrid);
      detailRow.appendChild(detailTd);

      function toggleRow() {
        if (activeExpanded.has(h.id)) activeExpanded.delete(h.id);
        else activeExpanded.add(h.id);
        var nowOpen = activeExpanded.has(h.id);
        detailRow.hidden = !nowOpen;
        btn.setAttribute("aria-expanded", String(nowOpen));
        updateGeometryTelemetry();
      }
      tr.addEventListener("click", toggleRow);
      btn.addEventListener("click", function (ev) {
        if (ev && ev.stopPropagation) ev.stopPropagation();
        toggleRow();
      });

      tbody.appendChild(tr);
      tbody.appendChild(detailRow);
    });
    table.appendChild(tbody);

    var tfoot = el("tfoot");
    var ftr = el("tr");
    ftr.appendChild(el("td", "", "합계"));
    ranges.forEach(function (r) {
      ftr.appendChild(el("td", r === "7d" ? "up-tv-a-week" : "", fmtTok(grand[r].totalTokens)));
    });
    var fComp = el("td");
    fComp.appendChild(compBar(grand["35d"]));
    ftr.appendChild(fComp);
    tfoot.appendChild(ftr);
    table.appendChild(tfoot);

    shell.appendChild(table);
    scroll.appendChild(shell);
  }

  // ---- Tab 4: 35-Day Heatmap ----
  function renderHeatmapTab(pinned, scroll) {
    pinned.hidden = false;

    function cellTotals(dayIdx, hrIdx) {
      var cell = HEATMAP_DAYS[dayIdx].hours[hrIdx];
      if (!cell) return null;
      return state.heatmapHarness ? (cell.harnesses[state.heatmapHarness] || null) : cell.totals;
    }

    function metricValue(t) {
      if (!t) return 0;
      if (state.heatmapMetric === "turns") return t.turns || 0;
      if (state.heatmapMetric === "cost") return t.cost || 0;
      return sumModel(t);
    }

    function formatMetric(v) {
      if (state.heatmapMetric === "turns") return fmtExact(v) + "턴";
      if (state.heatmapMetric === "cost") return fmtUsd(v);
      return fmtTok(v);
    }

    // Pinned top filter toolbar
    var toolbar = el("div", "up-tv-c-toolbar");
    var hChips = el("div", "up-tv-controls");
    var allBtn = el("button", "up-tv-control", "전체");
    allBtn.type = "button";
    allBtn.setAttribute("data-hm-harness", "all");
    allBtn.setAttribute("aria-pressed", String(state.heatmapHarness === null));
    allBtn.addEventListener("click", function () {
      state.heatmapHarness = null;
      renderCurrentTab();
    });
    hChips.appendChild(allBtn);

    HARNESSES.forEach(function (h) {
      var b = el("button", "up-tv-control");
      b.type = "button";
      b.setAttribute("data-hm-harness", h.id);
      b.setAttribute("aria-pressed", String(state.heatmapHarness === h.id));
      b.appendChild(hBadge(h.k, h.short, true));
      b.appendChild(el("span", "", h.label));
      b.addEventListener("click", function () {
        state.heatmapHarness = state.heatmapHarness === h.id ? null : h.id;
        renderCurrentTab();
      });
      hChips.appendChild(b);
    });
    toolbar.appendChild(hChips);

    var rightCtrls = el("div", "up-tv-controls");
    [
      ["tokens", "토큰"],
      ["turns", "턴"],
      ["cost", "비용"]
    ].forEach(function (m) {
      var mb = el("button", "up-tv-control", m[1]);
      mb.type = "button";
      mb.setAttribute("data-hm-metric", m[0]);
      mb.setAttribute("aria-pressed", String(state.heatmapMetric === m[0]));
      mb.addEventListener("click", function () {
        state.heatmapMetric = m[0];
        renderCurrentTab();
      });
      rightCtrls.appendChild(mb);
    });
    var scale = el("div", "up-tv-c-scale dim");
    scale.appendChild(el("span", "", "적음"));
    [0, 24, 48, 76, 100].forEach(function (lvl) {
      var sw = el("i", "up-tv-c-swatch" + (lvl === 100 ? " is-peak" : ""));
      sw.style.setProperty("--up-tv-level", lvl + "%");
      scale.appendChild(sw);
    });
    scale.appendChild(el("span", "", "피크"));
    rightCtrls.appendChild(scale);
    toolbar.appendChild(rightCtrls);
    pinned.appendChild(toolbar);

    // Heatmap stage panel
    var panel = el("section", "up-tv-c-panel");
    var stage = el("div", "up-tv-c-stage");
    var grid = el("div", "up-tv-c-grid");

    var axis = el("div", "up-tv-c-axis dim");
    axis.appendChild(el("span", "", ""));
    for (var hr = 0; hr < 24; hr++) {
      axis.appendChild(el("span", "", hr % 6 === 0 ? String(hr).padStart(2, "0") + ":00" : ""));
    }
    grid.appendChild(axis);

    var maxVal = 0;
    for (var di = 0; di < HEATMAP_DAYS.length; di++) {
      for (var hi = 0; hi < 24; hi++) {
        var mv = metricValue(cellTotals(di, hi));
        if (mv > maxVal) maxVal = mv;
      }
    }

    var tip = el("div", "up-tv-c-tip");
    tip.hidden = true;

    HEATMAP_DAYS.forEach(function (dayObj, dayIdx) {
      var col = el("div", "up-tv-c-day" + (dayIdx === state.heatmapPinnedDay ? " is-pinned" : ""));
      var dt = dayObj.date;
      var dBtn = el("button", "up-tv-c-date");
      dBtn.type = "button";
      dBtn.setAttribute("aria-pressed", String(dayIdx === state.heatmapPinnedDay));
      if (dayIdx % 5 === 0 || dayIdx === 34) {
        dBtn.appendChild(el("span", "up-tv-c-date-label", (dt.getMonth() + 1) + "/" + dt.getDate()));
        if (dayIdx % 10 === 0 || dayIdx === 34) dBtn.classList.add("up-tv-c-date-major");
      }
      dBtn.addEventListener("click", function () {
        state.heatmapPinnedDay = dayIdx;
        renderCurrentTab();
      });
      col.appendChild(dBtn);

      for (var h = 0; h < 24; h++) {
        var t = cellTotals(dayIdx, h);
        var cell = el("div", "up-tv-c-cell");
        cell.setAttribute("data-day", String(dayIdx));
        cell.setAttribute("data-hour", String(h));
        if (!t) {
          cell.setAttribute("data-state", "uncovered");
        } else {
          var v = metricValue(t);
          if (v <= 0) {
            cell.setAttribute("data-state", "zero");
            cell.style.setProperty("--up-tv-level", "0%");
          } else {
            var intensity = Math.max(18, Math.round(Math.sqrt(v / Math.max(1e-6, maxVal)) * 100));
            cell.setAttribute("data-state", "used");
            if (intensity >= 94) cell.classList.add("is-peak");
            cell.style.setProperty("--up-tv-level", intensity + "%");
          }
        }
        cell.addEventListener("mouseenter", function (ev) {
          var dI = Number(this.getAttribute("data-day"));
          var hI = Number(this.getAttribute("data-hour"));
          var ct = cellTotals(dI, hI);
          var dDate = HEATMAP_DAYS[dI].date;
          var wd = ["일", "월", "화", "수", "목", "금", "토"][dDate.getDay()];
          tip.textContent = "";
          tip.appendChild(el("div", "up-tv-c-tip-hd", (dDate.getMonth() + 1) + "월 " + dDate.getDate() + "일 (" + wd + ") · " + String(hI).padStart(2, "0") + ":00"));
          if (!ct) {
            tip.appendChild(el("div", "dim", "집계 범위 밖의 시간"));
          } else {
            [
              ["입력", fmtTok(ct.input)],
              ["출력", fmtTok(ct.output)],
              ["캐시 읽기", fmtTok(ct.cacheRead)],
              ["턴 · 추정 비용", ct.turns + "턴 · " + fmtUsd(ct.cost)]
            ].forEach(function (r) {
              var row = el("div", "up-tv-c-tip-row");
              row.appendChild(el("span", "", r[0]));
              row.appendChild(el("b", "", r[1]));
              tip.appendChild(row);
            });
            tip.appendChild(el("div", "up-tv-c-tip-ft", "합계 " + fmtTok(sumModel(ct))));
          }
          tip.hidden = false;
          var xPct = (dI / 35) * 100;
          var yPct = (hI / 24) * 100;
          tip.style.left = (xPct > 65 ? xPct - 18 : xPct + 3).toFixed(1) + "%";
          tip.style.top = (yPct > 65 ? yPct - 35 : yPct + 6).toFixed(1) + "%";
        });
        cell.addEventListener("mouseleave", function () { tip.hidden = true; });
        cell.addEventListener("click", function () {
          state.heatmapPinnedDay = Number(this.getAttribute("data-day"));
          renderCurrentTab();
        });
        col.appendChild(cell);
      }
      grid.appendChild(col);
    });
    stage.appendChild(grid);
    stage.appendChild(tip);
    panel.appendChild(stage);

    // Pinned day detail strip
    var pDay = HEATMAP_DAYS[state.heatmapPinnedDay] || HEATMAP_DAYS[34];
    var daySum = { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, turns: 0, cost: 0 };
    var peakH = null, peakV = 0;
    for (var ph = 0; ph < 24; ph++) {
      var ht = cellTotals(state.heatmapPinnedDay, ph);
      if (!ht) continue;
      daySum.input += ht.input;
      daySum.output += ht.output;
      daySum.cacheRead += ht.cacheRead;
      daySum.cacheWrite += ht.cacheWrite;
      daySum.turns += ht.turns;
      daySum.cost += ht.cost;
      var mv2 = metricValue(ht);
      if (mv2 > peakV) {
        peakV = mv2;
        peakH = ph;
      }
    }
    var wdTxt = ["일", "월", "화", "수", "목", "금", "토"][pDay.date.getDay()];
    var pinStrip = el("div", "up-tv-c-pin");
    pinStrip.appendChild(el("strong", "", "선택 일자: " + (pDay.date.getMonth() + 1) + "월 " + pDay.date.getDate() + "일 (" + wdTxt + ")"));
    pinStrip.appendChild(el("span", "up-tv-c-pin-stats", "일간 합계 " + fmtTok(sumModel(daySum)) + " · " + daySum.turns + "턴 · " + fmtUsd(daySum.cost)));
    if (peakH !== null) {
      pinStrip.appendChild(el("span", "dim", "피크 " + String(peakH).padStart(2, "0") + ":00 (" + formatMetric(peakV) + ")"));
    }
    panel.appendChild(pinStrip);
    scroll.appendChild(panel);

    // Bottom 5-harness summary cards
    var cards = el("div", "up-tv-c-cards");
    HARNESSES.forEach(function (h) {
      var agg3 = aggregateHarness(h.id, "3h");
      var agg7 = aggregateHarness(h.id, "7d");
      var hit = cacheHitPct(agg7);
      var card = el("button", "up-tv-c-card");
      card.type = "button";
      card.setAttribute("aria-pressed", String(state.heatmapHarness === h.id));
      card.addEventListener("click", function () {
        state.heatmapHarness = state.heatmapHarness === h.id ? null : h.id;
        renderCurrentTab();
      });

      var chd = el("span", "up-tv-c-card-head");
      var cname = el("span", "up-tv-c-card-name");
      cname.appendChild(hBadge(h.k, h.short, true));
      cname.appendChild(el("strong", "", h.label));
      chd.appendChild(cname);
      chd.appendChild(el("span", "up-tv-pill" + (hit !== null ? " is-positive" : ""), hit === null ? "—" : "절감 " + hit.toFixed(0) + "%"));
      card.appendChild(chd);

      var nums = el("span", "up-tv-c-numbers");
      var n1 = el("span");
      n1.appendChild(el("span", "dim", "3H 롤링"));
      n1.appendChild(el("b", "", fmtTok(agg3.totalTokens)));
      var n2 = el("span");
      n2.appendChild(el("span", "dim", "7D 누적"));
      n2.appendChild(el("b", "", fmtTok(agg7.totalTokens)));
      nums.appendChild(n1);
      nums.appendChild(n2);
      card.appendChild(nums);
      card.appendChild(compBar(agg7));

      var foot = el("span", "up-tv-c-card-foot dim");
      foot.appendChild(el("span", "", agg7.models[0] ? agg7.models[0].model : "—"));
      foot.appendChild(el("span", "", agg7.turns + "턴"));
      card.appendChild(foot);
      cards.appendChild(card);
    });
    scroll.appendChild(cards);
  }

  // ---- Tab 5: Telemetry ----
  function renderTelemetryTab(pinned, scroll) {
    pinned.hidden = false;

    var range = state.telemetryRange;
    var rows = HARNESSES.map(function (h) {
      return { def: h, agg: aggregateHarness(h.id, range) };
    });

    var grand = { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, turns: 0, pricedUSD: 0, pricedTokens: 0, totalTokens: 0 };
    var activeCount = 0;
    rows.forEach(function (r) {
      if (r.agg.totalTokens > 0) activeCount++;
      grand.input += r.agg.input;
      grand.output += r.agg.output;
      grand.cacheRead += r.agg.cacheRead;
      grand.cacheWrite += r.agg.cacheWrite;
      grand.turns += r.agg.turns;
      grand.pricedUSD += r.agg.pricedUSD;
      grand.pricedTokens += r.agg.pricedTokens;
      grand.totalTokens += r.agg.totalTokens;
    });

    function covPct(agg) {
      if (!agg.totalTokens || !agg.pricedTokens) return "—";
      return (Math.floor((agg.pricedTokens / agg.totalTokens) * 1000) / 10).toFixed(1) + "%";
    }

    // 6-KPI ribbon + 7D sparkline
    var ribbon = el("section", "up-tv-d-ribbon");
    var kpis = el("div", "up-tv-d-kpis");
    [
      [range.toUpperCase() + " 합계", fmtTok(grand.totalTokens)],
      ["캐시 적중", fmtPct(cacheHitPct(grand), 1)],
      ["총 턴수", fmtExact(grand.turns)],
      ["활성 하네스", activeCount + " / " + HARNESSES.length],
      ["API 환산 추정 ($)", fmtUsd(grand.pricedUSD)],
      ["가격 적용률", covPct(grand)]
    ].forEach(function (item) {
      var st = el("div", "up-tv-d-stat");
      st.appendChild(el("span", "dim", item[0]));
      st.appendChild(el("b", "", item[1]));
      kpis.appendChild(st);
    });
    ribbon.appendChild(kpis);

    var spark = el("div", "up-tv-d-spark");
    var weekGrand = 0;
    var daily7 = [];
    for (var di = 28; di < 35; di++) {
      var ds = 0;
      for (var hi = 0; hi < 24; hi++) {
        var c = HEATMAP_DAYS[di].hours[hi];
        if (c) ds += sumModel(c.totals);
      }
      daily7.push(ds);
      weekGrand += ds;
    }
    spark.appendChild(el("span", "dim", "7D 추이 (" + fmtTok(weekGrand) + ")"));
    var sBars = el("div", "up-tv-d-bars");
    var maxD = Math.max.apply(null, daily7);
    daily7.forEach(function (v, idx) {
      var b = el("i", "up-tv-d-bar" + (idx === 6 ? " is-today" : ""));
      b.style.height = Math.max(3, Math.round((v / Math.max(1, maxD)) * 22)) + "px";
      sBars.appendChild(b);
    });
    spark.appendChild(sBars);
    ribbon.appendChild(spark);
    pinned.appendChild(ribbon);

    // Pricing disclaimer
    var note = el("p", "d-price-note", "API 기준 환산 추정액(USD)이며 실제 구독 또는 OAuth 청구 금액이 아닙니다.");
    note.appendChild(el("span", "d-price-source", "models.dev"));
    pinned.appendChild(note);

    // Range pills + checkboxes toolbar
    var toolbar = el("div", "up-tv-d-toolbar");
    var rGrp = el("div", "up-tv-controls");
    ["3h", "24h", "7d", "35d"].forEach(function (rKey) {
      var rb = el("button", "up-tv-control", rKey.toUpperCase());
      rb.type = "button";
      rb.setAttribute("data-tm-range", rKey);
      rb.setAttribute("aria-pressed", String(state.telemetryRange === rKey));
      rb.addEventListener("click", function () {
        state.telemetryRange = rKey;
        renderCurrentTab();
      });
      rGrp.appendChild(rb);
    });
    toolbar.appendChild(rGrp);

    var checks = el("div", "up-tv-d-checks");
    var lblModels = el("label", "up-tv-d-check");
    var chkModels = el("input");
    chkModels.type = "checkbox";
    chkModels.setAttribute("data-tm-check", "models");
    chkModels.checked = state.telemetryExpanded.size === HARNESSES.length;
    chkModels.indeterminate = state.telemetryExpanded.size > 0 && state.telemetryExpanded.size < HARNESSES.length;
    chkModels.addEventListener("change", function () {
      state.telemetryExpanded.clear();
      if (chkModels.checked) HARNESSES.forEach(function (h) { state.telemetryExpanded.add(h.id); });
      renderCurrentTab();
    });
    lblModels.appendChild(chkModels);
    lblModels.appendChild(el("span", "", "모델별 세부 행 펼치기"));
    checks.appendChild(lblModels);

    var lblZero = el("label", "up-tv-d-check");
    var chkZero = el("input");
    chkZero.type = "checkbox";
    chkZero.setAttribute("data-tm-check", "zero");
    chkZero.checked = state.telemetryShowZero;
    chkZero.addEventListener("change", function () {
      state.telemetryShowZero = chkZero.checked;
      renderCurrentTab();
    });
    lblZero.appendChild(chkZero);
    lblZero.appendChild(el("span", "", "미사용(0) 하네스 표시"));
    checks.appendChild(lblZero);
    toolbar.appendChild(checks);
    pinned.appendChild(toolbar);

    // Sortable 10-column table with sticky thead + sticky tfoot
    var wrap = el("div", "up-tv-d-table-wrap");
    var table = el("table", "up-tv-table up-tv-d-table");
    var thead = el("thead");
    var htr = el("tr");
    htr.appendChild(el("th", "", "하네스"));

    var sortCols = [
      { key: "input", label: "입력", dot: "--tm-in" },
      { key: "output", label: "출력", dot: "--tm-out" },
      { key: "cacheRead", label: "캐시 읽기", dot: "--tm-cr" },
      { key: "cacheWrite", label: "캐시 쓰기", dot: "--tm-cw" },
      { key: "totalTokens", label: "합계", dot: null },
      { key: "pricedUSD", label: "API 환산 추정 ($)", dot: null }
    ];

    function sortVal(obj, key) {
      if (key === "totalTokens") return obj.total !== undefined ? obj.total : obj.totalTokens;
      return obj[key] || 0;
    }

    sortCols.forEach(function (col) {
      var isSorted = state.telemetrySort === col.key || (col.key === "totalTokens" && state.telemetrySort === "total");
      var th = el("th");
      th.setAttribute("aria-sort", isSorted ? (state.telemetryDesc ? "descending" : "ascending") : "none");
      var sb = el("button", "up-tv-sort");
      sb.type = "button";
      sb.setAttribute("data-sort", col.key);
      if (col.dot) {
        var dt = el("i");
        dt.style.background = "var(" + col.dot + ")";
        sb.appendChild(dt);
      }
      sb.appendChild(el("span", "", col.label + (isSorted ? (state.telemetryDesc ? " ↓" : " ↑") : "")));
      sb.addEventListener("click", function () {
        var targetKey = col.key === "totalTokens" ? "total" : col.key;
        if (state.telemetrySort === targetKey) state.telemetryDesc = !state.telemetryDesc;
        else {
          state.telemetrySort = targetKey;
          state.telemetryDesc = true;
        }
        renderCurrentTab();
      });
      th.appendChild(sb);
      htr.appendChild(th);
    });
    htr.appendChild(el("th", "", "가격 적용률"));
    htr.appendChild(el("th", "up-tv-d-share-heading", "비중"));
    htr.appendChild(el("th", "", "캐시 적중"));
    thead.appendChild(htr);
    table.appendChild(thead);

    var sortKey = state.telemetrySort === "total" ? "totalTokens" : state.telemetrySort;
    var sortedRows = rows.slice().sort(function (a, b) {
      return (sortVal(a.agg, sortKey) - sortVal(b.agg, sortKey)) * (state.telemetryDesc ? -1 : 1);
    });

    var tbody = el("tbody");
    sortedRows.forEach(function (row) {
      var isZero = row.agg.totalTokens === 0;
      if (isZero && !state.telemetryShowZero) return;
      var isExp = state.telemetryExpanded.has(row.def.id);

      var tr = el("tr", "up-tv-d-row" + (isZero ? " is-zero" : ""));
      tr.setAttribute("data-harness", row.def.id);

      var tdName = el("td");
      var hBtn = el("button", "up-tv-harness");
      hBtn.type = "button";
      hBtn.setAttribute("aria-expanded", String(isExp));
      hBtn.appendChild(el("span", "up-tv-chevron", "›"));
      hBtn.appendChild(hBadge(row.def.k, row.def.short, true));
      hBtn.appendChild(el("span", "", row.def.label));
      tdName.appendChild(hBtn);
      tdName.appendChild(el("span", "up-tv-d-row-meta dim", isZero ? "미사용" : row.agg.turns + "턴"));
      tr.appendChild(tdName);

      function appendNumericCells(targetTr, obj, isMainHarness) {
        targetTr.appendChild(el("td", "", fmtTok(obj.input)));
        targetTr.appendChild(el("td", "", fmtTok(obj.output)));
        targetTr.appendChild(el("td", "", fmtTok(obj.cacheRead)));
        targetTr.appendChild(el("td", "", fmtTok(obj.cacheWrite)));
        var totVal = obj.total !== undefined ? obj.total : obj.totalTokens;
        targetTr.appendChild(el("td", "", fmtTok(totVal)));
        targetTr.appendChild(el("td", "", fmtUsd(obj.pricedUSD)));
        targetTr.appendChild(el("td", "dim", isMainHarness ? covPct(obj) : (obj.pricedRatio > 0 ? (obj.pricedRatio * 100).toFixed(0) + "%" : "—")));

        var shareTd = el("td");
        var layout = el("div", "up-tv-d-share-layout");
        var sharePct = grand.totalTokens ? (totVal / grand.totalTokens) * 100 : 0;
        layout.appendChild(el("span", "up-tv-d-share-text", fmtPct(sharePct, 1)));
        var meter = el("div", "up-tv-d-share" + (isMainHarness ? "" : " is-reserved"));
        if (isMainHarness) {
          var fill = el("i");
          fill.style.width = sharePct.toFixed(1) + "%";
          fill.style.background = row.def.color;
          meter.appendChild(fill);
        }
        layout.appendChild(meter);
        shareTd.appendChild(layout);
        targetTr.appendChild(shareTd);
        targetTr.appendChild(el("td", "", fmtPct(cacheHitPct(obj), 1)));
      }

      appendNumericCells(tr, row.agg, true);

      function toggleH() {
        if (state.telemetryExpanded.has(row.def.id)) state.telemetryExpanded.delete(row.def.id);
        else state.telemetryExpanded.add(row.def.id);
        renderCurrentTab();
      }
      tr.addEventListener("click", toggleH);
      hBtn.addEventListener("click", function (ev) {
        if (ev && ev.stopPropagation) ev.stopPropagation();
        toggleH();
      });
      tbody.appendChild(tr);

      if (isExp) {
        var modelsSorted = row.agg.models.slice().sort(function (a, b) {
          return (sortVal(a, sortKey) - sortVal(b, sortKey)) * (state.telemetryDesc ? -1 : 1);
        });
        modelsSorted.forEach(function (m) {
          var mtr = el("tr", "up-tv-d-model");
          mtr.appendChild(el("td", "", "↳ " + m.model));
          appendNumericCells(mtr, m, false);
          tbody.appendChild(mtr);
        });
      }
    });
    table.appendChild(tbody);

    var tfoot = el("tfoot");
    var ftr = el("tr");
    ftr.appendChild(el("td", "", "합계 · " + range.toUpperCase()));
    ftr.appendChild(el("td", "", fmtTok(grand.input)));
    ftr.appendChild(el("td", "", fmtTok(grand.output)));
    ftr.appendChild(el("td", "", fmtTok(grand.cacheRead)));
    ftr.appendChild(el("td", "", fmtTok(grand.cacheWrite)));
    ftr.appendChild(el("td", "", fmtTok(grand.totalTokens)));
    ftr.appendChild(el("td", "", fmtUsd(grand.pricedUSD)));
    ftr.appendChild(el("td", "", covPct(grand)));
    var fShare = el("td");
    var fLay = el("div", "up-tv-d-share-layout");
    fLay.appendChild(el("span", "up-tv-d-share-text", "100.0%"));
    fLay.appendChild(el("div", "up-tv-d-share is-reserved"));
    fShare.appendChild(fLay);
    ftr.appendChild(fShare);
    ftr.appendChild(el("td", "", fmtPct(cacheHitPct(grand), 1)));
    tfoot.appendChild(ftr);
    table.appendChild(tfoot);

    wrap.appendChild(table);
    scroll.appendChild(wrap);
  }

  // ---- Geometry Telemetry Display ----
  function updateGeometryTelemetry() {
    var geomEl = doc.getElementById("mkGeom");
    var pop = doc.getElementById("usagePop");
    if (!geomEl || !pop) return;

    var w = pop.offsetWidth || 0;
    var h = pop.offsetHeight || 0;

    // Fallback estimation when running in a headless DOM without CSS layout engine
    if (!w || !h) {
      var vpW = state.viewport === "narrow" ? 720 : state.viewport === "compact" ? 1120 : 1440;
      var vpH = state.viewport === "compact" ? 800 : state.viewport === "narrow" ? 840 : 900;
      if (state.frameMode === "after") {
        w = Math.min(1080, vpW - 32);
        h = Math.min(720, vpH - 88);
      } else {
        w = (state.tab === "progress" || state.tab === "timeline") ? Math.min(1160, vpW - 32) : Math.min(1080, vpW - 32);
        h = state.tab === "progress" ? 574 : state.tab === "timeline" ? 626 : state.tab === "matrix" ? 495 : state.tab === "heatmap" ? 588 : 712;
      }
    }

    var deltaText = "Δ 0px";
    var isJump = false;
    if (state.prevGeom && (state.prevGeom.w !== w || state.prevGeom.h !== h)) {
      var dw = w - state.prevGeom.w;
      var dh = h - state.prevGeom.h;
      deltaText = "Δ " + (dw >= 0 ? "+" : "") + dw + "×" + (dh >= 0 ? "+" : "") + dh + "px";
      isJump = true;
    }
    geomEl.textContent = w + " × " + h + " px · " + deltaText;
    geomEl.classList.toggle("is-jump", isJump);
    state.prevGeom = { w: w, h: h };
  }

  // ---- Main Render Pipeline ----
  function renderCurrentTab() {
    var pop = doc.getElementById("usagePop");
    var pinned = doc.getElementById("upPinned");
    var scroll = doc.getElementById("upScroll");
    var legendBtn = doc.getElementById("legendBtn");
    var legendBox = doc.getElementById("upLegend");
    if (!pop || !pinned || !scroll) return;

    pop.setAttribute("data-tab", state.tab);
    pop.setAttribute("data-frame", state.frameMode);

    var tabButtons = doc.querySelectorAll(".up-tab[data-tab]");
    for (var i = 0; i < tabButtons.length; i++) {
      var btn = tabButtons[i];
      var on = btn.getAttribute("data-tab") === state.tab;
      btn.classList.toggle("is-on", on);
      btn.setAttribute("aria-selected", String(on));
    }

    var isChartTab = state.tab === "progress" || state.tab === "timeline";
    if (legendBtn) {
      legendBtn.disabled = !isChartTab;
      if (!isChartTab) {
        state.legendOpen = false;
        legendBtn.setAttribute("aria-expanded", "false");
      }
    }
    if (legendBox) {
      legendBox.hidden = !isChartTab || !state.legendOpen;
      if (!legendBox.hidden) renderLegend();
    }

    pinned.textContent = "";
    pinned.hidden = true;
    scroll.textContent = "";
    scroll.scrollTop = 0;

    if (state.tab === "progress" || state.tab === "timeline") {
      renderProgressOrTimelineTab(scroll, state.tab);
    } else if (state.tab === "matrix") {
      renderMatrixTab(pinned, scroll);
    } else if (state.tab === "heatmap") {
      renderHeatmapTab(pinned, scroll);
    } else if (state.tab === "telemetry") {
      renderTelemetryTab(pinned, scroll);
    }

    applyFocusState();
    updateGeometryTelemetry();
  }

  function wireControls() {
    var tabButtons = doc.querySelectorAll(".up-tab[data-tab]");
    for (var i = 0; i < tabButtons.length; i++) {
      (function (b) {
        b.addEventListener("click", function () {
          var nextTab = b.getAttribute("data-tab");
          if (!nextTab || nextTab === state.tab) return;
          state.tab = nextTab;
          state.focusK = null;
          state.focusLocked = false;
          renderCurrentTab();
        });
      })(tabButtons[i]);
    }

    var frameButtons = doc.querySelectorAll("[data-frame].mk-btn");
    for (var j = 0; j < frameButtons.length; j++) {
      (function (b) {
        b.addEventListener("click", function () {
          var mode = b.getAttribute("data-frame");
          if (!mode || mode === state.frameMode) return;
          state.frameMode = mode;
          for (var k = 0; k < frameButtons.length; k++) {
            var on = frameButtons[k].getAttribute("data-frame") === mode;
            frameButtons[k].classList.toggle("is-on", on);
            frameButtons[k].setAttribute("aria-pressed", String(on));
          }
          renderCurrentTab();
        });
      })(frameButtons[j]);
    }

    var vpButtons = doc.querySelectorAll("[data-vp].mk-btn");
    var stage = doc.getElementById("mkStage");
    for (var v = 0; v < vpButtons.length; v++) {
      (function (b) {
        b.addEventListener("click", function () {
          var vp = b.getAttribute("data-vp");
          if (!vp || vp === state.viewport) return;
          state.viewport = vp;
          if (stage) stage.setAttribute("data-vp", vp);
          for (var k = 0; k < vpButtons.length; k++) {
            var on = vpButtons[k].getAttribute("data-vp") === vp;
            vpButtons[k].classList.toggle("is-on", on);
            vpButtons[k].setAttribute("aria-pressed", String(on));
          }
          updateGeometryTelemetry();
        });
      })(vpButtons[v]);
    }

    var refreshBtn = doc.getElementById("refreshBtn");
    var syncBadge = doc.getElementById("upSync");
    if (refreshBtn && syncBadge) {
      refreshBtn.addEventListener("click", function () {
        syncBadge.setAttribute("data-tone", "busy");
        var st = syncBadge.querySelector(".up-sync-t");
        if (st) st.textContent = "동기화 중…";
        showBanner("사용량 및 토큰 텔레메트리를 새로고침했습니다.");
        if (typeof window.setTimeout === "function") {
          window.setTimeout(function () {
            syncBadge.setAttribute("data-tone", "ok");
            if (st) st.textContent = "방금 동기화";
          }, 400);
        }
      });
    }

    var legendBtn = doc.getElementById("legendBtn");
    if (legendBtn) {
      legendBtn.addEventListener("click", function () {
        if (legendBtn.disabled) return;
        state.legendOpen = !state.legendOpen;
        legendBtn.setAttribute("aria-expanded", String(state.legendOpen));
        renderCurrentTab();
      });
    }

    var manageBtn = doc.getElementById("manageBtn");
    if (manageBtn) {
      manageBtn.addEventListener("click", function () {
        showBanner("실제 대시보드에서는 설정 → 계정 관리(/settings?section=account)로 이동합니다.");
      });
    }

    var closeBtn = doc.getElementById("closeBtn");
    if (closeBtn) {
      closeBtn.addEventListener("click", function () {
        showBanner("프리뷰 모드에서는 팝오버를 닫지 않고 유지합니다.");
      });
    }

    if (typeof window.addEventListener === "function") {
      window.addEventListener("resize", updateGeometryTelemetry);
    }
  }

  wireControls();
  renderCurrentTab();
})();
