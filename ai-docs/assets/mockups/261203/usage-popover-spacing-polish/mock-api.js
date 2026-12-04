/* Mock API adapter & realistic workspace fixture for Usage Popover spacing/density polish */
(function (window) {
  "use strict";

  var H = 3600000;
  var D = 86400000;

  // 1. Provide Korean i18n runtime (window.wsI18n & window.wsT) from ko.json
  var table = window.WS_USAGE_KO || {};
  window.wsI18n = { lang: "ko", t: table };
  window.wsT = function (key) {
    var tpl = Object.prototype.hasOwnProperty.call(table, key) ? table[key] : key;
    var args = Array.prototype.slice.call(arguments, 1);
    return String(tpl).replace(/\{(\d+)\}/g, function (m, i) {
      var idx = Number(i);
      return idx < args.length ? String(args[idx]) : m;
    });
  };

  function rng(seed) {
    var a = seed >>> 0;
    return function () {
      a = (a + 0x6D2B79F5) | 0;
      var t = Math.imul(a ^ (a >>> 15), 1 | a);
      t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
      return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
    };
  }

  function nextWeekdayTime(now, targetDay, hour, minute) {
    var d = new Date(now);
    var cur = new Date(d.getFullYear(), d.getMonth(), d.getDate(), hour, minute, 0, 0);
    var diff = (targetDay - cur.getDay() + 7) % 7;
    cur.setDate(cur.getDate() + diff);
    if (cur.getTime() <= now) cur.setDate(cur.getDate() + 7);
    return cur.getTime();
  }

  function buildCurveSamples(harness, group, kind, start, resetsAt, now, pct, seed, gaps) {
    var rand = rng(seed);
    var step = kind === "five_hour" ? 6 * 60000 : 2 * H;
    var span = Math.max(step, now - start);
    var n = Math.max(4, Math.floor(span / step));
    var weights = [];
    var total = 0;
    for (var i = 0; i < n; i++) {
      var w = Math.pow(rand(), 1.9) + 0.08;
      weights.push(w);
      total += w;
    }
    var out = [];
    var acc = 0;
    for (var j = 0; j < n - 1; j++) {
      acc += weights[j];
      var frac = (j + 1) / n;
      var at = Math.round(start + frac * (now - start));
      var inGap = (gaps || []).some(function (g) { return frac >= g[0] && frac <= g[1]; });
      if (inGap) continue;
      out.push({
        harness: harness,
        group: group || "",
        kind: kind,
        source: "oauth",
        resetsAt: resetsAt,
        asOf: at,
        percent: Math.round((acc / total) * pct * 10) / 10
      });
    }
    return out;
  }

  function createFixture() {
    var now = Date.now();
    var werkConnected = false;

    var slots = {
      claude: [
        { id: "default", harness: "claude", label: "Default", active: true },
        { id: "work", harness: "claude", label: "Work", active: false }
      ],
      codex: [
        { id: "default", harness: "codex", label: "Default", active: true },
        { id: "team", harness: "codex", label: "Team", active: false }
      ],
      agy: [
        { id: "ki6080", harness: "agy", label: "ki6080@gmail.com", active: true },
        { id: "backup", harness: "agy", label: "sub@gmail.com", active: false }
      ],
      "pi-rpc": [
        { id: "pi-rpc-40fe7d39", harness: "pi-rpc", label: "pi-rpc-40fe7d39", active: true }
      ]
    };

    var conversations = [
      { id: "s-101", backend: "claude", label: "usage-popover-spacing-polish · 여백 및 밀도 개선", account_slot_id: "default", process: true, status: "running", lifecycle: "active_on" },
      { id: "s-102", backend: "codex", label: "wsdashboard · 5탭 프레임 통합 검증", account_slot_id: "default", pending_account_slot: "team", process: true, status: "idle", lifecycle: "active_on" },
      { id: "s-103", backend: "agy", label: "ticket · 261203-usage-popover-polish", account_slot_id: "ki6080", process: true, status: "idle", lifecycle: "active_on" }
    ];

    function buildUsagePayload() {
      var curNow = Date.now();
      var claudeReset7 = nextWeekdayTime(curNow, 0, 7, 0);   // (일) 07:00
      var codexReset7 = nextWeekdayTime(curNow, 4, 16, 27);  // (목) 16:27
      var agyReset5 = curNow + (4 * 60 + 25) * 60000;        // 4h 25m
      var agyReset7 = nextWeekdayTime(curNow, 2, 14, 59);    // (화) 14:59

      var entries = [
        {
          harness: "claude",
          group: "",
          source: "oauth",
          status: "ok",
          asOf: curNow,
          windows: [
            { kind: "seven_day", percent: 92, resetsAt: claudeReset7, asOf: curNow }
          ]
        },
        {
          harness: "codex",
          group: "",
          source: "oauth",
          status: "ok",
          asOf: curNow,
          windows: [
            { kind: "seven_day", percent: 6, resetsAt: codexReset7, asOf: curNow }
          ]
        },
        {
          harness: "agy",
          group: "gemini",
          label: "Gemini Models",
          source: "oauth",
          status: "ok",
          asOf: curNow,
          windows: [
            { kind: "five_hour", percent: 9, resetsAt: agyReset5, asOf: curNow },
            { kind: "seven_day", percent: 82, resetsAt: agyReset7, asOf: curNow }
          ]
        }
      ];

      if (werkConnected) {
        entries.push({
          harness: "openrouter",
          group: "",
          label: "OpenRouter",
          source: "api",
          status: "ok",
          asOf: curNow,
          windows: [],
          openrouter: {
            balance: 34.06,
            totalCredits: 100.00,
            limitRemaining: 50.00,
            usageDaily: 2.18,
            totalCostUsd: 15.24
          }
        });
      }

      var samples = []
        .concat(buildCurveSamples("claude", "", "seven_day", claudeReset7 - 7 * D, claudeReset7, curNow, 92, 101))
        .concat(buildCurveSamples("codex", "", "seven_day", codexReset7 - 7 * D, codexReset7, curNow, 6, 202))
        .concat(buildCurveSamples("agy", "gemini", "five_hour", agyReset5 - 5 * H, agyReset5, curNow, 9, 303))
        .concat(buildCurveSamples("agy", "gemini", "seven_day", agyReset7 - 7 * D, agyReset7, curNow, 82, 404));

      var claudeWorkReset7 = nextWeekdayTime(curNow, 3, 11, 0);
      var codexTeamReset7 = nextWeekdayTime(curNow, 1, 9, 30);
      var slotPreviews = {
        claude: {
          work: {
            asOf: curNow - 14 * 60000,
            windows: [{ kind: "seven_day", percent: 38, resetsAt: claudeWorkReset7, asOf: curNow - 14 * 60000 }],
            samples: buildCurveSamples("claude", "", "seven_day", claudeWorkReset7 - 7 * D, claudeWorkReset7, curNow - 14 * 60000, 38, 505)
          }
        },
        codex: {
          team: {
            asOf: curNow - 22 * 60000,
            windows: [{ kind: "seven_day", percent: 19, resetsAt: codexTeamReset7, asOf: curNow - 22 * 60000 }],
            samples: buildCurveSamples("codex", "", "seven_day", codexTeamReset7 - 7 * D, codexTeamReset7, curNow - 22 * 60000, 19, 606)
          }
        }
      };

      var bMs = 3 * H;
      var windowEnd = (Math.floor(curNow / bMs) + 1) * bMs;
      var windowStart = windowEnd - 56 * bMs;
      var modelBuckets = [];
      var balanceBuckets = [];

      if (werkConnected) {
        var wkRand = rng(909);
        var werkModels = [
          { id: "anthropic/claude-sonnet-4.5", share: 0.44, tokPerUsd: 95000 },
          { id: "google/gemini-2.5-pro", share: 0.28, tokPerUsd: 160000 },
          { id: "openai/gpt-4.1", share: 0.18, tokPerUsd: 120000 },
          { id: "deepseek/deepseek-r1", share: 0.10, tokPerUsd: 380000 }
        ];
        var bal = 49.30;
        for (var bi = 0; bi < 56; bi++) {
          var bStart = windowStart + bi * bMs;
          var dtB = new Date(bStart);
          var hrB = dtB.getHours();
          var activeW = (hrB >= 9 && hrB <= 23) ? (0.6 + wkRand() * 1.1) : (wkRand() < 0.3 ? wkRand() * 0.35 : 0);
          if (bi === 55) activeW = 0.85;
          var bucketCost = 0;
          if (activeW > 0) {
            werkModels.forEach(function (wm) {
              var c = Math.round((0.36 * wm.share * activeW) * 1000) / 1000;
              if (c <= 0.001) return;
              var totTok = Math.round(c * wm.tokPerUsd);
              var inpTok = Math.round(totTok * 0.72);
              var outTok = Math.max(100, totTok - inpTok);
              modelBuckets.push({
                provider: "openrouter",
                bucketStart: bStart,
                model: wm.id,
                costUsd: c,
                inputTokens: inpTok,
                outputTokens: outTok
              });
              bucketCost += c;
            });
          }
          bal = Math.max(34.06, Math.round((bal - bucketCost) * 100) / 100);
          if (bi % 4 === 0 || bi === 55) {
            balanceBuckets.push({ bucketStart: bStart, balance: bi === 55 ? 34.06 : bal });
          }
        }
      }

      // Token Matrix / Heatmap / Telemetry payload
      var tokenMatrix = buildTokenMatrix(curNow);

      return {
        warnPercent: 80,
        critPercent: 95,
        entries: entries,
        history: { schema_version: 1, status: "ok", samples: samples },
        slotPreviews: slotPreviews,
        werkHistory: {
          bucketMs: bMs,
          windowEnd: windowEnd,
          modelBuckets: modelBuckets,
          balanceBuckets: balanceBuckets
        },
        tokenMatrix: tokenMatrix
      };
    }

    function mkModel(name, total, crShare, cwShare, inShare, turns, usdPerM, unmatched) {
      var cr = Math.round(total * crShare);
      var cw = Math.round(total * cwShare);
      var inp = Math.round(total * inShare);
      var out = Math.max(0, total - cr - cw - inp);
      var priced = unmatched ? 0 : total;
      var unpriced = unmatched ? total : 0;
      var usd = unmatched ? 0 : (inp * (usdPerM * 1.0) + out * (usdPerM * 4.5) + cw * (usdPerM * 1.25) + cr * (usdPerM * 0.1)) / 1e6;
      return {
        model: name,
        input: inp,
        output: out,
        cacheRead: cr,
        cacheWrite: cw,
        turns: turns,
        pricedUSD: Math.round(usd * 100) / 100,
        pricedTokens: priced,
        unpricedTokens: unpriced,
        unmatchedModelRows: unmatched ? 1 : 0
      };
    }

    function sumModels(models) {
      var t = { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, turns: 0, pricedUSD: 0, pricedTokens: 0, unpricedTokens: 0, unmatchedModelRows: 0 };
      models.forEach(function (m) {
        t.input += m.input;
        t.output += m.output;
        t.cacheRead += m.cacheRead;
        t.cacheWrite += m.cacheWrite;
        t.turns += m.turns;
        t.pricedUSD += m.pricedUSD;
        t.pricedTokens += m.pricedTokens;
        t.unpricedTokens += m.unpricedTokens;
        t.unmatchedModelRows += m.unmatchedModelRows;
      });
      t.pricedUSD = Math.round(t.pricedUSD * 100) / 100;
      return t;
    }

    function scaleModels(models, factor, turnScale) {
      return models.map(function (m) {
        var inp = Math.round(m.input * factor);
        var out = Math.round(m.output * factor);
        var cr = Math.round(m.cacheRead * factor);
        var cw = Math.round(m.cacheWrite * factor);
        var tot = inp + out + cr + cw;
        return {
          model: m.model,
          input: inp,
          output: out,
          cacheRead: cr,
          cacheWrite: cw,
          turns: Math.max(1, Math.round(m.turns * (turnScale || factor))),
          pricedUSD: Math.round(m.pricedUSD * factor * 100) / 100,
          pricedTokens: m.unmatchedModelRows ? 0 : tot,
          unpricedTokens: m.unmatchedModelRows ? tot : 0,
          unmatchedModelRows: m.unmatchedModelRows
        };
      });
    }

    function buildTokenMatrix(curNow) {
      var hourlyCount = 840; // 35 days * 24h
      var curHourStart = Math.floor(curNow / H) * H;
      var hourlyStart = curHourStart - (hourlyCount - 1) * H;

      // Exact target figures:
      // 35D total = 7.28B (~7.3B), cache hit ~96.3% (6.9B cacheRead), 3H = 515M (+48% vs 24H, 2,791 turns), 7D top = Codex 3.6B (50.3%)
      // Codex 35D: 3.64B (7D: 3.58B)
      var codexModels35 = [
        mkModel("openai/gpt-5.3-codex", 2240000000, 0.958, 0.018, 0.012, 8120, 2.0, false),
        mkModel("openai/gpt-5.2-codex",  980000000, 0.954, 0.020, 0.014, 3490, 1.8, false),
        mkModel("openai/o4-mini",        420000000, 0.946, 0.022, 0.016, 1680, 1.1, false)
      ];
      // AgY 35D: 2.42B (7D: 2.36B)
      var agyModels35 = [
        mkModel("google/gemini-3-pro",       1380000000, 0.956, 0.019, 0.013, 4920, 1.6, false),
        mkModel("anthropic/claude-sonnet-4-5", 760000000, 0.948, 0.026, 0.014, 2810, 3.0, false),
        mkModel("openai/gpt-oss-120b",        280000000, 0.935, 0.028, 0.019, 1090, 0.5, true)
      ];
      // Claude 35D: 1.22B (7D: 1.177B)
      var claudeModels35 = [
        mkModel("anthropic/claude-opus-4-5",   720000000, 0.949, 0.029, 0.011, 2410, 5.0, false),
        mkModel("anthropic/claude-sonnet-4-5", 390000000, 0.951, 0.027, 0.012, 1640, 3.0, false),
        mkModel("anthropic/claude-haiku-4-5",  110000000, 0.942, 0.025, 0.016,  890, 0.8, false)
      ];

      // 7D models (Codex 3.58B / (3.58+2.36+1.177 = 7.117B) = 50.30%)
      var codexModels7 = scaleModels(codexModels35, 3580 / 3640);
      var agyModels7   = scaleModels(agyModels35,   2360 / 2420);
      var claudeModels7 = scaleModels(claudeModels35, 1177 / 1220);

      // 24H total = 2,784M (116M/h)
      var codexModels24 = scaleModels(codexModels35, 1392 / 3640);
      var agyModels24   = scaleModels(agyModels35,    934 / 2420);
      var claudeModels24 = scaleModels(claudeModels35, 458 / 1220);

      // 3H total = 515M (171.67M/h -> +48% vs 24H) and turns = 2,791
      var codexModels3 = scaleModels(codexModels35, 258 / 3640, 1400 / 13290);
      var agyModels3   = scaleModels(agyModels35,   172 / 2420,  930 / 8820);
      var claudeModels3 = scaleModels(claudeModels35, 85 / 1220,  461 / 4940);
      // Adjust exact turn count to 2791
      var sum3Turns = sumModels(codexModels3).turns + sumModels(agyModels3).turns + sumModels(claudeModels3).turns;
      codexModels3[0].turns += (2791 - sum3Turns);

      function buildWeeklyWindows(m35, wShares) {
        var baseSunday = curHourStart - (curHourStart % (7 * D));
        return wShares.map(function (sh, idx) {
          var weeksAgo = wShares.length - 1 - idx;
          return {
            startMs: baseSunday - weeksAgo * 7 * D,
            current: idx === wShares.length - 1,
            totals: sumModels(scaleModels(m35, sh))
          };
        });
      }

      function buildHourly(idSeed, tot35, tot7, tot24, tot3) {
        var r = rng(idSeed);
        var entries = [];
        var h3Start = hourlyCount - 3;
        var h24Start = hourlyCount - 24;
        var h7dStart = hourlyCount - 168;
        // Distribute bucket weights so recent days are active and earlier weeks show realistic rhythm
        for (var i = 0; i < hourlyCount; i++) {
          var dt = new Date(hourlyStart + i * H);
          var hr = dt.getHours();
          var activeHour = (hr >= 9 && hr <= 23) || hr <= 2;
          var weight = activeHour ? (0.3 + r() * 1.4) : (r() < 0.25 ? r() * 0.25 : 0);
          if (i < h7dStart) weight *= 0.08;
          else if (i < h24Start) weight *= 0.72;
          else if (i < h3Start) weight *= 1.15;
          else weight = 0.8 + r() * 0.6;
          if (weight <= 0.01) continue;
          var baseScale = i >= h3Start ? (tmTot(tot3) / 3.2) :
                          i >= h24Start ? ((tmTot(tot24) - tmTot(tot3)) / 18) :
                          i >= h7dStart ? ((tmTot(tot7) - tmTot(tot24)) / 96) :
                          ((tmTot(tot35) - tmTot(tot7)) / 240);
          var tok = Math.max(1000, Math.round(baseScale * weight * 0.55));
          var cr = Math.round(tok * 0.953);
          var cw = Math.round(tok * 0.022);
          var inp = Math.round(tok * 0.013);
          var out = Math.max(100, tok - cr - cw - inp);
          var trn = Math.max(1, Math.round(tok / 185000));
          entries.push([i, inp, out, cr, cw, trn]);
        }
        return entries;
      }

      function tmTot(t) {
        return (t.input || 0) + (t.output || 0) + (t.cacheRead || 0) + (t.cacheWrite || 0);
      }

      var claudeTot35 = sumModels(claudeModels35);
      var codexTot35  = sumModels(codexModels35);
      var agyTot35    = sumModels(agyModels35);

      return {
        hourlyStart: hourlyStart,
        hourlyCount: hourlyCount,
        bucketMs: H,
        pricing: {
          source: "models.dev",
          asOf: curNow - 2 * H,
          url: "https://models.dev/api.json"
        },
        harnesses: {
          claude: {
            resetAnchor: "seven_day",
            rolling: {
              "3h":  { totals: sumModels(claudeModels3),  models: claudeModels3 },
              "24h": { totals: sumModels(claudeModels24), models: claudeModels24 },
              "7d":  { totals: sumModels(claudeModels7),  models: claudeModels7 },
              "35d": { totals: claudeTot35,               models: claudeModels35 }
            },
            weeklyWindows: buildWeeklyWindows(claudeModels35, [0.14, 0.22, 0.34, 0.48, 0.96]),
            hourly: buildHourly(71, claudeTot35, sumModels(claudeModels7), sumModels(claudeModels24), sumModels(claudeModels3))
          },
          codex: {
            resetAnchor: "seven_day",
            rolling: {
              "3h":  { totals: sumModels(codexModels3),  models: codexModels3 },
              "24h": { totals: sumModels(codexModels24), models: codexModels24 },
              "7d":  { totals: sumModels(codexModels7),  models: codexModels7 },
              "35d": { totals: codexTot35,               models: codexModels35 }
            },
            weeklyWindows: buildWeeklyWindows(codexModels35, [0.12, 0.26, 0.42, 0.65, 0.98]),
            hourly: buildHourly(83, codexTot35, sumModels(codexModels7), sumModels(codexModels24), sumModels(codexModels3))
          },
          agy: {
            resetAnchor: "seven_day",
            rolling: {
              "3h":  { totals: sumModels(agyModels3),  models: agyModels3 },
              "24h": { totals: sumModels(agyModels24), models: agyModels24 },
              "7d":  { totals: sumModels(agyModels7),  models: agyModels7 },
              "35d": { totals: agyTot35,               models: agyModels35 }
            },
            weeklyWindows: buildWeeklyWindows(agyModels35, [0.18, 0.29, 0.44, 0.58, 0.97]),
            hourly: buildHourly(97, agyTot35, sumModels(agyModels7), sumModels(agyModels24), sumModels(agyModels3))
          },
          werk: {
            resetAnchor: "utc_week",
            rolling: {
              "3h":  { totals: sumModels([]), models: [] },
              "24h": { totals: sumModels([]), models: [] },
              "7d":  { totals: sumModels([]), models: [] },
              "35d": { totals: sumModels([]), models: [] }
            },
            weeklyWindows: [],
            hourly: []
          },
          "pi-rpc": {
            resetAnchor: "utc_week",
            rolling: {
              "3h":  { totals: sumModels([]), models: [] },
              "24h": { totals: sumModels([]), models: [] },
              "7d":  { totals: sumModels([]), models: [] },
              "35d": { totals: sumModels([]), models: [] }
            },
            weeklyWindows: [],
            hourly: []
          }
        }
      };
    }

    function buildAccountStatus() {
      return {
        loopback_peer: true,
        pi_runtime: { installed: true },
        slots: {
          claude: slots.claude.map(function (s) { return Object.assign({}, s); }),
          codex: slots.codex.map(function (s) { return Object.assign({}, s); }),
          agy: slots.agy.map(function (s) { return Object.assign({}, s); }),
          "pi-rpc": slots["pi-rpc"].map(function (s) { return Object.assign({}, s); })
        },
        conversations: conversations.map(function (c) { return Object.assign({}, c); })
      };
    }

    function switchSlot(body) {
      if (body && body.conversation_id) {
        var c = conversations.find(function (x) { return x.id === body.conversation_id; });
        if (!c) return { ok: false, status: 404, body: { error: "unknown_conversation" } };
        if (body.mode === "now") {
          c.account_slot_id = body.slot_id;
          delete c.pending_account_slot;
        } else {
          if (body.slot_id === c.account_slot_id) delete c.pending_account_slot;
          else c.pending_account_slot = body.slot_id;
        }
        return { ok: true, status: 200, body: { conversation_id: c.id, mode: body.mode || "queue" } };
      }
      var list = body && slots[body.harness];
      if (!list || !list.some(function (x) { return x.id === body.slot_id; })) {
        return { ok: false, status: 400, body: { error: "unknown_slot" } };
      }
      list.forEach(function (x) { x.active = x.id === body.slot_id; });
      var queued = 0;
      conversations.forEach(function (c) {
        if (c.backend !== body.harness || c.account_slot_id === body.slot_id || c.pending_account_slot === body.slot_id) return;
        c.pending_account_slot = body.slot_id;
        queued++;
      });
      return { ok: true, status: 200, body: { mode: "harness_default", queued_count: queued } };
    }

    return {
      usagePayload: buildUsagePayload,
      accountStatusPayload: buildAccountStatus,
      switchSlot: switchSlot,
      isWerkConnected: function () { return werkConnected; },
      setWerkConnected: function (v) { werkConnected = !!v; }
    };
  }

  var fixture = createFixture();
  window.WsMockUsage = {
    isWerkConnected: fixture.isWerkConnected,
    setWerkConnected: fixture.setWerkConnected
  };
  var realFetch = typeof window.fetch === "function" ? window.fetch.bind(window) : null;

  function jsonResponse(status, obj) {
    var body = JSON.stringify(obj);
    return Promise.resolve(new Response(body, {
      status: status,
      headers: { "Content-Type": "application/json" }
    }));
  }

  window.fetch = function (input, options) {
    var url = typeof input === "string" ? input : (input && input.url) || "";
    if (url.indexOf("/rail/usage") === 0) {
      return jsonResponse(200, fixture.usagePayload());
    }
    if (url.indexOf("/api/account/status") === 0) {
      return jsonResponse(200, fixture.accountStatusPayload());
    }
    if (url.indexOf("/api/account/slots/switch") === 0) {
      var parsed = {};
      try {
        if (options && options.body) parsed = JSON.parse(options.body);
      } catch (_) {}
      var res = fixture.switchSlot(parsed);
      return jsonResponse(res.status, res.body);
    }
    if (realFetch) return realFetch(input, options);
    return jsonResponse(404, { error: "not_mocked" });
  };
})(window);
