/* data.js — Deterministic 5-harness 1H×35d token usage dataset & Plan Usage preview fixture.
   Matches wsmeta/harness_usage.go & wsdashboard/plan_usage_token_matrix.go data shapes. */
(function (window) {
  "use strict";

  // Fixed reference "now" aligned cleanly on 2026-12-01 00:00 KST (2026-11-30 15:00 UTC)
  var NOW_MS = Date.UTC(2026, 10, 30, 15, 0, 0);
  var HOUR_MS = 3600000;
  var BUCKET_3H_MS = 3 * HOUR_MS;
  var DAY_MS = 24 * HOUR_MS;
  var RETENTION_DAYS = 35;
  var TOTAL_HOURS = RETENTION_DAYS * 24; // 840 1H buckets

  var HARNESSES = [
    {
      id: "claude",
      badge: "Cl",
      label: "Claude",
      subLabel: "Claude Code · Max 20x",
      colorVar: "--k-claude",
      colorHex: "#d97757",
      resetAnchor: "seven_day",
      resetsAt: NOW_MS + (3 * DAY_MS) + (18 * HOUR_MS), // 12/04 18:00 KST
      models: [
        { id: "claude-sonnet-4-5", label: "Claude Sonnet 4.5", weight: 0.62, inRatio: 0.09, outRatio: 0.045, crRatio: 0.78, cwRatio: 0.085, avgTokPerTurn: 46000 },
        { id: "claude-opus-4-1",   label: "Claude Opus 4.1",   weight: 0.27, inRatio: 0.11, outRatio: 0.055, crRatio: 0.73, cwRatio: 0.105, avgTokPerTurn: 61000 },
        { id: "claude-haiku-4-5",  label: "Claude Haiku 4.5",  weight: 0.11, inRatio: 0.14, outRatio: 0.06,  crRatio: 0.72, cwRatio: 0.08,  avgTokPerTurn: 19000 }
      ]
    },
    {
      id: "codex",
      badge: "Co",
      label: "Codex",
      subLabel: "Codex / ChatGPT Pro",
      colorVar: "--k-codex",
      colorHex: "#d6d6da",
      resetAnchor: "seven_day",
      resetsAt: NOW_MS + (2 * DAY_MS) + (9 * HOUR_MS),
      models: [
        { id: "gpt-5.2-codex", label: "GPT-5.2 Codex", weight: 0.71, inRatio: 0.14, outRatio: 0.065, crRatio: 0.72, cwRatio: 0.075, avgTokPerTurn: 38000 },
        { id: "o3",            label: "o3",            weight: 0.19, inRatio: 0.18, outRatio: 0.09,  crRatio: 0.66, cwRatio: 0.07,  avgTokPerTurn: 31000 },
        { id: "gpt-4.1-mini",  label: "GPT-4.1 Mini",  weight: 0.10, inRatio: 0.22, outRatio: 0.09,  crRatio: 0.63, cwRatio: 0.06,  avgTokPerTurn: 14000 }
      ]
    },
    {
      id: "agy",
      badge: "Ag",
      label: "AgY (Gemini)",
      subLabel: "Antigravity · Gemini / Claude",
      colorVar: "--k-agyg",
      colorHex: "#4d8af0",
      resetAnchor: "seven_day",
      resetsAt: NOW_MS + (1 * DAY_MS) + (15 * HOUR_MS),
      models: [
        { id: "gemini-2.5-pro",   label: "Gemini 2.5 Pro",   weight: 0.68, inRatio: 0.19, outRatio: 0.07, crRatio: 0.66, cwRatio: 0.08, avgTokPerTurn: 34000 },
        { id: "gemini-2.5-flash", label: "Gemini 2.5 Flash", weight: 0.32, inRatio: 0.24, outRatio: 0.08, crRatio: 0.61, cwRatio: 0.07, avgTokPerTurn: 18000 }
      ]
    },
    {
      id: "werk",
      badge: "Wk",
      label: "Werk",
      subLabel: "내장 Werk 런타임 · API",
      colorVar: "--k-werk",
      colorHex: "#2f6f5e",
      resetAnchor: "utc_week",
      resetsAt: NOW_MS + (6 * DAY_MS) + (9 * HOUR_MS),
      models: [
        { id: "gpt-5-mini",  label: "GPT-5 Mini",  weight: 0.64, inRatio: 0.31, outRatio: 0.12, crRatio: 0.49, cwRatio: 0.08, avgTokPerTurn: 17000 },
        { id: "deepseek-r1", label: "DeepSeek R1", weight: 0.36, inRatio: 0.36, outRatio: 0.16, crRatio: 0.42, cwRatio: 0.06, avgTokPerTurn: 21000 }
      ]
    },
    {
      id: "pi-rpc",
      badge: "Pi",
      label: "Pi",
      subLabel: "멀티 프로바이더 · 미사용",
      colorVar: "--k-pi",
      colorHex: "#8b9099",
      resetAnchor: "utc_week",
      resetsAt: 0,
      models: []
    }
  ];

  // Deterministic PRNG (Mulberry32)
  function createRng(seed) {
    var a = seed >>> 0;
    return function () {
      a |= 0;
      a = (a + 0x6D2B79F5) | 0;
      var t = Math.imul(a ^ (a >>> 15), 1 | a);
      t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
      return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
    };
  }

  var rng = createRng(20261201);

  // Build 840 hourly slots ending at NOW_MS (last bucket starts at NOW_MS - HOUR_MS)
  var startHourMs = NOW_MS - TOTAL_HOURS * HOUR_MS;
  var hourlyGrid = []; // [dayIdx 0..34][hourKst 0..23] -> { bucketStart, dayStartMs, kstHour, byHarness: {...}, total, turns }

  // Realistic KST hour-of-day activity curve (00..23)
  var HOUR_WEIGHTS = [
    0.58, 0.34, 0.12, 0.04, 0.02, 0.02, // 00-05 late coding tail & sleep
    0.05, 0.12, 0.35, 0.72, 1.05, 1.18, // 06-11 morning ramp
    0.82, 1.10, 1.32, 1.42, 1.38, 1.12, // 12-17 afternoon peak
    0.78, 0.92, 1.15, 1.24, 1.08, 0.86  // 18-23 evening focus
  ];

  // Day-by-day momentum across 35 days (index 34 = today)
  var dayBaseScale = [];
  for (var d = 0; d < RETENTION_DAYS; d++) {
    var dMs = startHourMs + d * DAY_MS + 9 * HOUR_MS; // KST shift
    var dow = new Date(dMs).getUTCDay(); // 0=Sun..6=Sat
    var isWeekend = (dow === 0 || dow === 6);
    var trend = 0.72 + (d / RETENTION_DAYS) * 0.45; // slight upward trajectory over 5 weeks
    var wave = 0.8 + 0.35 * Math.sin(d * 0.55) + (rng() * 0.35);
    var wkFactor = isWeekend ? 0.48 : 1.0;
    // A couple of intense sprint days + one very quiet Sunday
    if (d === 18 || d === 27 || d === 33) wkFactor *= 1.45;
    if (d === 13) wkFactor *= 0.25;
    dayBaseScale.push(trend * wave * wkFactor);
  }

  var HARNESS_BASE_HOURLY = {
    "claude": 380000,
    "codex":  210000,
    "agy":    135000,
    "werk":    48000,
    "pi-rpc":      0
  };

  var rawBuckets = []; // flat list of 1H×harness×model buckets (like wsmeta.LoadHarnessTokenUsage)

  for (var di = 0; di < RETENTION_DAYS; di++) {
    var dayRow = {
      dayIndex: di,
      dayStartMs: startHourMs + di * DAY_MS,
      cells: []
    };
    for (var hi = 0; hi < 24; hi++) {
      var bucketStart = startHourMs + (di * 24 + hi) * HOUR_MS;
      var kstHour = (new Date(bucketStart + 9 * HOUR_MS)).getUTCHours();
      var hw = HOUR_WEIGHTS[kstHour];

      var cell = {
        dayIndex: di,
        hourIndex: hi,
        kstHour: kstHour,
        bucketStart: bucketStart,
        byHarness: {},
        totals: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, turns: 0, total: 0 }
      };

      for (var hIdx = 0; hIdx < HARNESSES.length; hIdx++) {
        var hDef = HARNESSES[hIdx];
        var hTot = { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, turns: 0, total: 0 };
        cell.byHarness[hDef.id] = hTot;

        var base = HARNESS_BASE_HOURLY[hDef.id];
        if (base <= 0) continue;

        // Deterministic activity gate so some low-weight hours are genuinely 0
        var activeProb = Math.min(0.96, hw * 0.85 + 0.14);
        if (hDef.id === "werk") activeProb *= 0.55;
        if (hDef.id === "agy") activeProb *= 0.78;
        if (di === RETENTION_DAYS - 1 && hi >= 21) activeProb = hDef.id === "werk" ? 0.6 : 1.0; // lively recent 3H!
        if (rng() > activeProb) continue;

        var jitter = 0.45 + rng() * 1.15;
        // Boost recent 3H slightly for realistic "active coding right now" feel
        var recencyBoost = (di === RETENTION_DAYS - 1 && hi >= 21) ? 1.55 : 1.0;
        var volume = Math.round(base * dayBaseScale[di] * hw * jitter * recencyBoost);
        if (volume < 2500) continue;

        for (var mIdx = 0; mIdx < hDef.models.length; mIdx++) {
          var mDef = hDef.models[mIdx];
          // Split volume across models with slight hour-to-hour variance
          var mShare = mDef.weight * (0.75 + rng() * 0.5);
          var mVol = Math.round(volume * mShare);
          if (mVol < 1000) continue;

          var inp = Math.round(mVol * mDef.inRatio);
          var out = Math.round(mVol * mDef.outRatio);
          var cr  = Math.round(mVol * mDef.crRatio);
          var cw  = Math.max(0, mVol - inp - out - cr);
          var turns = Math.max(1, Math.round(mVol / mDef.avgTokPerTurn));

          rawBuckets.push({
            bucketStart: bucketStart,
            harness: hDef.id,
            model: mDef.id,
            modelLabel: mDef.label,
            input: inp,
            output: out,
            cacheRead: cr,
            cacheWrite: cw,
            turns: turns
          });

          hTot.input += inp;
          hTot.output += out;
          hTot.cacheRead += cr;
          hTot.cacheWrite += cw;
          hTot.turns += turns;
          hTot.total += (inp + out + cr + cw);

          cell.totals.input += inp;
          cell.totals.output += out;
          cell.totals.cacheRead += cr;
          cell.totals.cacheWrite += cw;
          cell.totals.turns += turns;
          cell.totals.total += (inp + out + cr + cw);
        }
      }
      dayRow.cells.push(cell);
    }
    hourlyGrid.push(dayRow);
  }

  function blankTotals() {
    return { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, turns: 0, total: 0 };
  }

  function addTotals(dst, src) {
    dst.input += src.input;
    dst.output += src.output;
    dst.cacheRead += src.cacheRead;
    dst.cacheWrite += src.cacheWrite;
    dst.turns += src.turns;
    dst.total += (src.input + src.output + src.cacheRead + src.cacheWrite);
  }

  // Query helper over rawBuckets for arbitrary [sinceMs, untilMs) and harness filter ("all" or id)
  function queryRange(sinceMs, untilMs, harnessFilter) {
    var totals = blankTotals();
    var byHarness = {};
    var byModel = {};
    for (var hi = 0; hi < HARNESSES.length; hi++) {
      byHarness[HARNESSES[hi].id] = blankTotals();
    }
    for (var i = 0; i < rawBuckets.length; i++) {
      var b = rawBuckets[i];
      if (b.bucketStart < sinceMs || b.bucketStart >= untilMs) continue;
      if (harnessFilter && harnessFilter !== "all" && b.harness !== harnessFilter) continue;
      addTotals(totals, b);
      addTotals(byHarness[b.harness], b);
      var mk = b.harness + "::" + b.model;
      if (!byModel[mk]) {
        byModel[mk] = {
          harness: b.harness,
          model: b.model,
          modelLabel: b.modelLabel,
          input: 0, output: 0, cacheRead: 0, cacheWrite: 0, turns: 0, total: 0
        };
      }
      addTotals(byModel[mk], b);
    }
    var models = Object.keys(byModel).map(function (k) { return byModel[k]; });
    models.sort(function (a, b) { return b.total - a.total; });
    return { totals: totals, byHarness: byHarness, models: models };
  }

  // 56 x 3H rolling buckets over the last 7 days
  function get3hSeries(harnessFilter) {
    var start3h = NOW_MS - 56 * BUCKET_3H_MS;
    var slots = [];
    for (var i = 0; i < 56; i++) {
      var sMs = start3h + i * BUCKET_3H_MS;
      slots.push({
        index: i,
        startMs: sMs,
        endMs: sMs + BUCKET_3H_MS,
        totals: blankTotals(),
        byHarness: { claude: 0, codex: 0, agy: 0, werk: 0, "pi-rpc": 0 }
      });
    }
    for (var j = 0; j < rawBuckets.length; j++) {
      var b = rawBuckets[j];
      if (b.bucketStart < start3h || b.bucketStart >= NOW_MS) continue;
      if (harnessFilter && harnessFilter !== "all" && b.harness !== harnessFilter) continue;
      var idx = Math.floor((b.bucketStart - start3h) / BUCKET_3H_MS);
      if (idx < 0 || idx >= 56) continue;
      addTotals(slots[idx].totals, b);
      slots[idx].byHarness[b.harness] += (b.input + b.output + b.cacheRead + b.cacheWrite);
    }
    return slots;
  }

  // 35 daily bars
  function getDailySeries(harnessFilter) {
    var days = [];
    for (var d = 0; d < RETENTION_DAYS; d++) {
      var dStart = startHourMs + d * DAY_MS;
      days.push({
        index: d,
        startMs: dStart,
        endMs: dStart + DAY_MS,
        totals: blankTotals(),
        byHarness: { claude: 0, codex: 0, agy: 0, werk: 0, "pi-rpc": 0 }
      });
    }
    for (var j = 0; j < rawBuckets.length; j++) {
      var b = rawBuckets[j];
      if (harnessFilter && harnessFilter !== "all" && b.harness !== harnessFilter) continue;
      var idx = Math.floor((b.bucketStart - startHourMs) / DAY_MS);
      if (idx < 0 || idx >= RETENTION_DAYS) continue;
      addTotals(days[idx].totals, b);
      days[idx].byHarness[b.harness] += (b.input + b.output + b.cacheRead + b.cacheWrite);
    }
    return days;
  }

  // 24 hourly profile (summed across last 7D or 35D by KST hour 0..23)
  function getHourlyProfile(daysBack, harnessFilter) {
    var since = NOW_MS - daysBack * DAY_MS;
    var hours = [];
    for (var h = 0; h < 24; h++) {
      hours.push({
        hour: h,
        totals: blankTotals(),
        byHarness: { claude: 0, codex: 0, agy: 0, werk: 0, "pi-rpc": 0 }
      });
    }
    for (var j = 0; j < rawBuckets.length; j++) {
      var b = rawBuckets[j];
      if (b.bucketStart < since || b.bucketStart >= NOW_MS) continue;
      if (harnessFilter && harnessFilter !== "all" && b.harness !== harnessFilter) continue;
      var kstH = (new Date(b.bucketStart + 9 * HOUR_MS)).getUTCHours();
      addTotals(hours[kstH].totals, b);
      hours[kstH].byHarness[b.harness] += (b.input + b.output + b.cacheRead + b.cacheWrite);
    }
    return hours;
  }

  // 5-week windows per harness (matching weeklyWindows in plan_usage_token_matrix.go)
  function get5WeekWindows(harnessFilter) {
    var weeks = [];
    for (var w = 0; w < 5; w++) {
      var wEnd = NOW_MS - (4 - w) * 7 * DAY_MS;
      var wStart = wEnd - 7 * DAY_MS;
      var q = queryRange(wStart, wEnd, harnessFilter);
      weeks.push({
        index: w,
        startMs: wStart,
        endMs: wEnd,
        current: w === 4,
        totals: q.totals
      });
    }
    return weeks;
  }

  // Lightweight Plan Usage preview entries for "진행률 %" and "타임라인 · 간트" back-and-forth feel
  var PLAN_PREVIEW = [
    {
      k: "claude", badge: "Cl", name: "Claude", color: "#d97757",
      slot: "기본",
      fiveH: { pct: 44, elapsedPct: 38, delta: "+6%", reset: "3시간 6분", curve: [[0,0],[12,14],[24,28],[38,44]] },
      sevenD: { pct: 58, elapsedPct: 48, delta: "+10%", reset: "목 18:00", curve: [[0,0],[14,18],[28,36],[48,58]] }
    },
    {
      k: "codex", badge: "Co", name: "Codex / GPT", color: "#d6d6da",
      slot: "기본",
      fiveH: { pct: 29, elapsedPct: 38, delta: "−9%", reset: "3시간 6분", curve: [[0,0],[15,12],[28,22],[38,29]] },
      sevenD: { pct: 41, elapsedPct: 62, delta: "−21%", reset: "수 09:00", curve: [[0,0],[22,14],[45,31],[62,41]] }
    },
    {
      k: "agyg", badge: "Ag·G", name: "Antigravity · Gemini", color: "#4d8af0",
      slot: "work",
      fiveH: { pct: 18, elapsedPct: 52, delta: "−34%", reset: "2시간 24분", curve: [[0,0],[25,9],[52,18]] },
      sevenD: { pct: 33, elapsedPct: 76, delta: "−43%", reset: "화 15:00", curve: [[0,0],[30,15],[55,24],[76,33]] }
    },
    {
      k: "agyc", badge: "Ag·C", name: "Antigravity · Claude/GPT", color: "#9a82e8",
      slot: "work",
      fiveH: { pct: 12, elapsedPct: 52, delta: "−40%", reset: "2시간 24분", curve: [[0,0],[25,6],[52,12]] },
      sevenD: { pct: 21, elapsedPct: 76, delta: "−55%", reset: "화 15:00", curve: [[0,0],[30,8],[55,16],[76,21]] }
    }
  ];

  window.TokenMatrixMockData = {
    NOW_MS: NOW_MS,
    HOUR_MS: HOUR_MS,
    DAY_MS: DAY_MS,
    BUCKET_3H_MS: BUCKET_3H_MS,
    HARNESSES: HARNESSES,
    hourlyGrid: hourlyGrid,
    queryRange: queryRange,
    get3hSeries: get3hSeries,
    getDailySeries: getDailySeries,
    getHourlyProfile: getHourlyProfile,
    get5WeekWindows: get5WeekWindows,
    PLAN_PREVIEW: PLAN_PREVIEW
  };
})(window);
