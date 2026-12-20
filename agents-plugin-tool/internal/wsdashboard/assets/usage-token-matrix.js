    // Shared token views inside the WsUsage.mount closure.
    var TM_HARNESSES = [
      { id: "claude", badge: "Cl", label: "Claude", color: "var(--k-claude)" },
      { id: "codex",  badge: "Co", label: "Codex",  color: "var(--k-codex)" },
      { id: "agy",    badge: "Ag", label: "AgY",    color: "var(--k-agyg)" },
      { id: "werk",   badge: "Wk", label: "Werk",   color: "var(--m1)" },
      { id: "pi-rpc", badge: "Pi", label: "Pi",     color: "var(--m4)" }
    ];
    var TM_STACK_KEYS = [
      { key: "cacheRead",  color: "tm-cr",  i18n: "tmColCacheRead" },
      { key: "cacheWrite", color: "tm-cw",  i18n: "tmColCacheWrite" },
      { key: "input",      color: "tm-in",  i18n: "tmColInput" },
      { key: "output",     color: "tm-out", i18n: "tmColOutput" }
    ];

    function tmSumTotals(tot) {
      if (!tot) return 0;
      return (Number(tot.input) || 0) + (Number(tot.output) || 0) + (Number(tot.cacheRead) || 0) + (Number(tot.cacheWrite) || 0);
    }

    function tmBlankTotals() {
      return { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, turns: 0,
        pricedUSD: 0, pricedTokens: 0, unpricedTokens: 0, unmatchedModelRows: 0 };
    }

    var TM_COST_SOURCES = ["provider_actual", "pi_estimate", "pricing_catalog_estimate"];

    // Zero USD with no tokens can still be a reported, explicitly free event.
    function tmSourcePresent(source) {
      return !!source && (source.events > 0 || source.tokens > 0 || source.usd > 0);
    }

    // Key-scoped projections share the token matrix's source-presence rules.
    // A missing collection means an older response. An empty one explicitly
    // suppresses the compatibility singleton and its combined history.
    var orSlots = null, orSelected = null, orLegacy = null, orByPi = new Map();
    function setOpenRouterKey(slot) {
      if (orSelected?.id !== slot?.id) {
        werkFilter = werkPinKey = werkHoverModel = werkPendingDraw = null;
      }
      orSelected = slot;
    }
    // The visible footer shares the popover's bounded RAM reads, including
    // while discovery has no keys. Hold the batch until pending clears so
    // the last pending response cannot schedule another round.
    var followPopover = false;
    function clearFollowUps() {
      if (!followUps.length) return;
      followUps.forEach(function (id) { window.clearTimeout(id); });
      followUps = [];
    }
    function endPopoverFollowUps() {
      followPopover = false;
      if (data.openRouterPending !== true) clearFollowUps();
    }
    function followUp(force) {
      if (force && shown) {
        clearFollowUps();
        followPopover = true;
      }
      if (!followPopover && data.openRouterPending !== true) return clearFollowUps();
      if (doc.hidden || followUps.length) return;
      var batch = [2000, 11000, 32000].map(function (ms, index, delays) {
        return window.setTimeout(function () {
          if (batch !== followUps || doc.hidden) return;
          if (index === delays.length - 1) endPopoverFollowUps();
          refresh(false);
        }, ms);
      });
      followUps = batch;
    }
    function applyUsagePayload(next, force) {
      data = next && Array.isArray(next.entries) ? next : { entries: [], warnPercent: 80, critPercent: 95 };
      mergeResetSummary(data);
      followUp(force);
      var legacy = data.openRouterUnattributed;
      orSlots = Array.isArray(data.openRouterSlots) ? data.openRouterSlots : legacy ? [] : null;
      orByPi.clear();
      (orSlots || []).forEach(function (slot) {
        (slot.piSlots || []).forEach(function (id) { orByPi.set(id, slot); });
      });
      setOpenRouterKey(orSlots && (orSlots.find(function (slot) { return slot.id === orSelected?.id; }) ||
        orSlots.find(function (slot) { return slot.shared; }) ||
        orSlots.find(function (slot) { return slot.activePiSlot; }) || orSlots[0] || null));

      // Lifetime and detail cover overlapping events. Prefer the lifetime
      // projection even when its reported total is explicitly zero.
      orLegacy = null;
      if (legacy) {
        var usage = legacy.usage || {}, rows = usage.models;
        orLegacy = werkTotals();
        if (!rows?.length && !Number.isFinite(usage.totalCostUsd)) rows = legacy.history?.modelBuckets;
        (rows || []).forEach(function (row) { werkAdd(orLegacy, row); });
        if (Number.isFinite(usage.totalCostUsd)) {
          orLegacy.known = true;
          orLegacy.cost = usage.totalCostUsd;
        }
        if (!rows?.length) orLegacy.tok = (usage.totalInputTokens || 0) + (usage.totalOutputTokens || 0);
      }
    }

    function werkTotals() {
      return { cost: 0, tok: 0, requests: 0, known: false, sources: {}, unpriced: 0,
        legacyCost: 0, legacyTokens: 0, harnesses: Object.create(null) };
    }

    // costUsd already includes all three sources and historical spend. Only
    // source presence can distinguish reported zero from an empty wire field.
    function werkAdd(sum, row) {
      var tokens = Number.isFinite(row.tokens) ? row.tokens :
        (row.inputTokens || 0) + (row.outputTokens || 0) + (row.cacheWriteTokens || 0);
      var legacy = !row.costSources && !row.harnesses && row.unpricedTokens == null;
      var legacyCost = row.legacyCostUsd || (legacy ? row.costUsd : 0) || 0;
      var cost = legacyCost, known = false;
      sum.tok += tokens;
      sum.requests += row.requests || 0;
      sum.unpriced += row.unpricedTokens || 0;
      sum.legacyCost += legacyCost;
      sum.legacyTokens += row.legacyTokens || (legacy ? tokens : 0);
      TM_COST_SOURCES.forEach(function (key) {
        var part = row.costSources && row.costSources[key];
        if (!tmSourcePresent(part)) return;
        var source = sum.sources[key] || (sum.sources[key] = { usd: 0, tokens: 0 });
        source.usd += part.usd || 0;
        source.tokens += part.tokens || 0;
        cost += part.usd || 0;
        known = true;
      });
      if (Number.isFinite(row.costUsd)) cost = row.costUsd;
      sum.cost += cost;
      known = known || cost > 0;
      if (known) sum.known = true;
      (row.harnesses || []).forEach(function (h) {
        var sub = sum.harnesses[h.harness] || (sum.harnesses[h.harness] = werkTotals());
        werkAdd(sub, h);
      });
      return { cost: cost, tok: tokens, known: known };
    }

    function werkShare(value, total) {
      if (!total || value == null) return "—";
      if (value > 0 && value < total * 0.001) return "<0.1%";
      if (value < total && value > total * 0.9995) return ">99.9%";
      return werkPct(value / total, 1);
    }
    function werkCostText(sum) { return sum.known ? werkUsd(sum.cost) : "—"; }
    function werkHarnessRows(sum) {
      return Object.keys(sum.harnesses).sort().map(function (id) {
        var h = sum.harnesses[id], name = id === "pi" ? "Pi" : id === "werk" ? "Werk" : id;
        return { id: id, l: name, v: werkCostText(h) + " (" + werkShare(h.known ? h.cost : null, sum.cost) +
          ") · " + formatMatrixTokens(h.tok) + " " + t("keyTok") + " (" + werkShare(h.tok, sum.tok) + ")" };
      });
    }
    function werkBucketHarnessRows(sum) {
      return werkHarnessRows(sum).map(function (row) {
        row.l += " · " + t("werkTip3hInc");
        return row;
      });
    }
    function werkSourceRows(sum) {
      var rows = [];
      TM_COST_SOURCES.forEach(function (id) {
        var part = sum.sources[id];
        if (part) rows.push({ id: id, l: tmDTr(id), v: werkUsd(part.usd) + " · " + formatMatrixTokens(part.tokens) + " " + t("keyTok") });
      });
      if (sum.legacyCost || sum.legacyTokens) rows.push({ id: "legacy", l: t("werkLegacy"),
        v: (sum.legacyCost ? werkUsd(sum.legacyCost) : "—") + " · " + formatMatrixTokens(sum.legacyTokens) + " " + t("keyTok") });
      if (sum.unpriced || (!sum.known && !sum.legacyTokens)) rows.push({ id: "unmatched", l: tmDTr("unmatched"),
        v: formatMatrixTokens(sum.unpriced) + " " + t("keyTok") });
      return rows;
    }

    function buildWerkViewModel(now) {
      var orEntry = werkOpenRouterEntry(), woEntry = werkOpenAIEntry();
      var or = (orEntry && orEntry.openrouter) || null, wk = (woEntry && woEntry.werk) || null;
      var wh = orSelected ? orSelected.history : data.werkHistory;
      var bMs = (wh && typeof wh.bucketMs === "number" && wh.bucketMs > 0) ? wh.bucketMs : WERK_BUCKET_MS;
      var windowEnd = (wh && typeof wh.windowEnd === "number" && wh.windowEnd > 0) ? wh.windowEnd : (Math.floor(now / bMs) + 1) * bMs;
      var windowStart = windowEnd - 56 * bMs;

      var todayMid = new Date(now);
      todayMid.setHours(0, 0, 0, 0);
      var todayStartMs = todayMid.getTime(), wdFmt;
      try { wdFmt = new Intl.DateTimeFormat(locale(), { weekday: "short" }); }
      catch (_) { wdFmt = { format: function (dt) { return ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"][dt.getDay()]; } }; }
      var days = [], curDay = new Date(windowStart), i, b;
      curDay.setHours(0, 0, 0, 0);
      while (curDay.getTime() < windowEnd) {
        var nextDt = new Date(curDay.getFullYear(), curDay.getMonth(), curDay.getDate() + 1);
        var sMs = curDay.getTime(), eMs = nextDt.getTime();
        var vStart = Math.max(windowStart, sMs), vEnd = Math.min(windowEnd, eMs);
        if (vEnd > vStart) days.push({ m: curDay.getMonth() + 1, d: curDay.getDate(), wd: wdFmt.format(curDay), startMs: sMs, endMs: eMs, visStart: vStart, visEnd: vEnd, isToday: sMs === todayStartMs });
        curDay = nextDt;
      }

      var rawModels = new Map(), total = werkTotals(), windowCosts = new Array(56).fill(0);
      var mbRows = (wh && Array.isArray(wh.modelBuckets)) ? wh.modelBuckets : [];
      var targetProvider = orEntry || werkHasHistory() ? "openrouter" : "openai";
      for (i = 0; i < mbRows.length; i++) {
        var row = mbRows[i];
        if (!row || row.provider !== targetProvider) continue;
        var bs = Number(row.bucketStart) || 0, bIdx = Math.floor((bs - windowStart) / bMs);
        if (bIdx < 0 || bIdx >= 56) continue;
        var dIdx = days.findIndex(function (day) { return bs >= day.startMs && bs < day.endMs; });
        var id = row.model || "unknown", rec = rawModels.get(id);
        if (!rec) {
          rec = werkTotals();
          rec.id = id;
          rec.name = werkPrettyModel(id);
          rec.short = werkShortModel(rec.name);
          rec.rows = [];
          rawModels.set(id, rec);
        }
        var part = werkAdd(rec, row);
        rec.rows.push({ row: row, b: bIdx, d: dIdx, part: part });
        werkAdd(total, row);
        windowCosts[bIdx] += part.cost;
      }
      if (!werkMetricUserSet) werkMetric = total.cost === 0 && total.tok > 0 ? "tok" : "cost";
      var rawList = Array.from(rawModels.values());
      var shortNames = new Set(), ambiguous = new Set();
      rawList.forEach(function (rec) {
        if (shortNames.has(rec.short)) ambiguous.add(rec.short);
        shortNames.add(rec.short);
      });
      rawList.forEach(function (rec) {
        if (ambiguous.has(rec.short)) rec.short = werkShortModel(rec.id);
      });
      rawList.sort(function (a, c) {
        var va = werkMetric === "tok" ? a.tok : a.cost, vc = werkMetric === "tok" ? c.tok : c.cost;
        if (vc !== va) return vc - va;
        if (c.tok !== a.tok) return c.tok - a.tok;
        if (c.cost !== a.cost) return c.cost - a.cost;
        return a.id < c.id ? -1 : a.id > c.id ? 1 : 0;
      });

      var weeklyCost = total.cost, weeklyTok = total.tok, avgDaily = weeklyCost / 7;

      var creditsRestricted = !!(or && or.creditsRestricted);
      var hasLiveBalance = !!(orEntry && or && typeof or.balance === "number" && Number.isFinite(or.balance) && !creditsRestricted);
      var balance = hasLiveBalance ? or.balance : null;
      var totalCredits = (or && typeof or.totalCredits === "number" && Number.isFinite(or.totalCredits) && or.totalCredits > 0) ? or.totalCredits : 0;
      var limitRemaining = (or && typeof or.limitRemaining === "number" && Number.isFinite(or.limitRemaining)) ? or.limitRemaining : null;
      var runway = (hasLiveBalance && avgDaily > 1e-6) ? (balance / avgDaily) : null;
      var tone = "ok";
      if (hasLiveBalance) {
        if (balance <= 0 || (runway !== null && runway < 3)) tone = "fail";
        else if (runway !== null && runway < 7) tone = "warn";
      }

      var obsByB = Object.create(null), topupByB = Object.create(null);
      var bbRows = (wh && Array.isArray(wh.balanceBuckets)) ? wh.balanceBuckets : [];
      for (i = 0; i < bbRows.length; i++) {
        var bb = bbRows[i];
        if (!bb) continue;
        var bbi = Math.floor(((Number(bb.bucketStart) || 0) - windowStart) / bMs);
        if (bbi < 0 || bbi >= 56) continue;
        obsByB[bbi] = bb;
        if (typeof bb.topupUsd === "number" && Number.isFinite(bb.topupUsd) && bb.topupUsd > 1e-6) topupByB[bbi] = (topupByB[bbi] || 0) + bb.topupUsd;
      }

      var bpts = null, topups = [], totalTopup7d = 0;
      if (hasLiveBalance) {
        bpts = new Array(57);
        bpts[56] = balance;
        for (b = 55; b >= 0; b--) {
          var obs = obsByB[b], hasObs = b < 55 && obs && typeof obs.balance === "number" && Number.isFinite(obs.balance);
          var endBal = hasObs ? obs.balance : bpts[b + 1];
          if (hasObs) bpts[b + 1] = obs.balance;
          var balBeforeSpend = endBal + windowCosts[b], tu = topupByB[b] || 0;
          if (tu > 1e-6) {
            var before = Math.max(0, balBeforeSpend - tu);
            topups.push({ b: b, amt: tu, before: before, after: balBeforeSpend });
            totalTopup7d += tu;
            bpts[b] = before;
          } else {
            bpts[b] = Math.max(0, balBeforeSpend);
          }
        }
        topups.sort(function (a, c) { return a.b - c.b; });
      }

      var oai = wk ? {
        paused: !!wk.planPaused, tokens: (Number(wk.totalInputTokens) || 0) + (Number(wk.totalOutputTokens) || 0), cost: Number(wk.totalCostUsd) || 0,
        models: (wk.models || []).map(function (r) { return [werkPrettyModel(r.model), (Number(r.inputTokens) || 0) + (Number(r.outputTokens) || 0), Number(r.costUsd) || 0]; })
      } : null;
      return {
        orEntry: orEntry, oai: oai, hasOpenRouter: targetProvider === "openrouter", hasLiveBalance: hasLiveBalance,
        creditsRestricted: creditsRestricted, keyRejected: !!(orEntry && orEntry.status === "key rejected"), keyPending: !!(orEntry && orEntry.pending),
        balance: balance, totalCredits: totalCredits, limitRemaining: limitRemaining, runway: runway, tone: tone,
        windowStart: windowStart, windowEnd: windowEnd, bucketMs: bMs, days: days, rawModels: rawModels, rawList: rawList, total: total,
        weeklyCost: weeklyCost, weeklyTok: weeklyTok, avgDaily: avgDaily, bpts: bpts, topups: topups, totalTopup7d: totalTopup7d
      };
    }

    function tmHasPrice(totals) {
      return !!totals && (totals.pricedTokens > 0 || totals.pricedUSD > 0 ||
        !!totals.costSources && TM_COST_SOURCES.some(function (key) { return tmSourcePresent(totals.costSources[key]); }));
    }

    function tmHasUsage(totals) {
      return tmSumTotals(totals) > 0 || tmHasPrice(totals);
    }

    // Reuse the formatters for all cells in a view. Sub-cent charges stay
    // distinguishable from explicit zero even in the compact table.
    function tmCostFormatter() {
      function currency(digits, minimumFractionDigits) {
        var options = { style: "currency", currency: "USD",
          currencyDisplay: "narrowSymbol", maximumFractionDigits: digits };
        if (minimumFractionDigits !== undefined) options.minimumFractionDigits = minimumFractionDigits;
        return new Intl.NumberFormat(locale(), options);
      }
      var compact = currency(2), precise = currency(12), display3 = currency(3, 2);
      return function (usd, exact, threeDecimal) {
        if (threeDecimal) return usd > 0 && usd < 0.001 ? "<" + display3.format(0.001) : display3.format(usd);
        if (!exact) return usd > 0 && usd < 0.01 ? "<" + compact.format(0.01) : compact.format(usd);
        return usd > 0 && usd < 1e-12 ? "<" + precise.format(1e-12) : precise.format(usd);
      };
    }

    function tmAddTotals(dst, src) {
      if (!src) return;
      dst.input += Number(src.input) || 0;
      dst.output += Number(src.output) || 0;
      dst.cacheRead += Number(src.cacheRead) || 0;
      dst.cacheWrite += Number(src.cacheWrite) || 0;
      dst.turns += Number(src.turns) || 0;
      // Legacy rows retain their token mass as unpriced when combined with new rows.
      if (!Number.isFinite(src.pricedUSD) || !Number.isFinite(src.pricedTokens)) {
        dst.unpricedTokens += tmSumTotals(src);
        return;
      }
      dst.pricedUSD += src.pricedUSD;
      dst.pricedTokens += src.pricedTokens;
      dst.unpricedTokens += Math.max(Number(src.unpricedTokens) || 0, tmSumTotals(src) - src.pricedTokens);
      dst.unmatchedModelRows += Number(src.unmatchedModelRows) || 0;
      // Before the split, only catalog rates contributed to pricedUSD.
      // The split describes this same amount and never adds to it.
      if (!tmHasPrice(src)) return;
      var sources = src.costSources || { pricing_catalog_estimate: { usd: src.pricedUSD, tokens: src.pricedTokens } };
      TM_COST_SOURCES.forEach(function (key) {
        var part = sources[key];
        if (!tmSourcePresent(part)) return;
        var split = dst.costSources || (dst.costSources = {});
        var sum = split[key] || (split[key] = { usd: 0, tokens: 0, events: 0 });
        sum.usd += part.usd;
        sum.tokens += part.tokens;
        sum.events += part.events || 0;
      });
    }

    function formatMatrixTokens(n) {
      var v = Math.round(Number(n) || 0);
      if (v <= 0) return "0";
      if (v < 1000) return String(v);
      if (v < 999500) {
        var k = v / 1000;
        var ks = k >= 100 ? String(Math.round(k)) : k.toFixed(1).replace(/\.0$/, "");
        return ks + "K";
      }
      if (v < 999500000) {
        var m = v / 1e6;
        var ms = m >= 100 ? String(Math.round(m)) : m.toFixed(1).replace(/\.0$/, "");
        return ms + "M";
      }
      var b = v / 1e9;
      return b.toFixed(1).replace(/\.0$/, "") + "B";
    }

    function tmExactTitle(n) {
      var v = Math.round(Number(n) || 0);
      try {
        return v.toLocaleString(locale());
      } catch (_) {
        return String(v);
      }
    }

    function tmCacheHitPercent(tot) {
      if (!tot) return null;
      var cr = Number(tot.cacheRead) || 0;
      var denom = cr + (Number(tot.cacheWrite) || 0) + (Number(tot.input) || 0);
      if (denom <= 0) return null;
      return (cr / denom) * 100;
    }

    // A history refresh must not tear down a modal or replace an explicit
    // range snapshot. Switching views and closing still dispose it normally.
    function keepTelemetry() {
      return mode === "telemetry" && renderedTokenView === mode && tokenRenderCleanup && tokenRenderCleanup.keep();
    }

    function hasTokenMatrixData() {
      if (keepTelemetry()) return true;
      var tm = data && data.tokenMatrix;
      if (!tm || !tm.harnesses) return false;
      for (var i = 0; i < TM_HARNESSES.length; i++) {
        var hv = tm.harnesses[TM_HARNESSES[i].id];
        if (!hv) continue;
        if (TM_RANGES.some(function (key) { return tmHasUsage(tmRolling(hv, key).totals); }) || (hv.hourly && hv.hourly.length)) return true;
        if (tmHasUsage(hv.totals35d) || tmHasUsage(hv.totals7d)) return true;
        if (Array.isArray(hv.buckets3h) && hv.buckets3h.length > 0) return true;
      }
      return false;
    }

    var TM_RANGES = ["3h", "24h", "7d", "35d"];
    var tokenViews = new Map();
    var emptyTokenTotals = tmBlankTotals();
    var emptyTokenWindow = { totals: emptyTokenTotals, models: [] };
    var tokenRenderCleanup = null;
    var pendingTokenMode = null;
    var renderedTokenView = null;

    function tmRolling(harness, range) {
      return (harness && harness.rolling && harness.rolling[range]) || emptyTokenWindow;
    }

    function tmRoster(payload) {
      return TM_HARNESSES.map(function (def) {
        return { def: def, usage: (payload.harnesses || {})[def.id] || {} };
      });
    }

    function tmBadge(def) {
      var badge = el("span", "up-hb", def.badge);
      badge.setAttribute("data-k", def.id);
      badge.setAttribute("aria-hidden", "true");
      return badge;
    }

    function tmNumber(tag, cls, value) {
      var node = el(tag, cls, formatMatrixTokens(value));
      node.title = tmExactTitle(value);
      return node;
    }

    function tmPercent(value, digits) {
      return value === null ? "—" : new Intl.NumberFormat(locale(), {
        style: "percent", maximumFractionDigits: digits, minimumFractionDigits: digits
      }).format(value / 100);
    }

    function tmButton(cls, label, action) {
      var button = el("button", cls, label);
      button.type = "button";
      button.addEventListener("click", action);
      return button;
    }

    function tmComposition(totals) {
      var bar = el("span", "up-tv-composition");
      var sum = tmSumTotals(totals);
      if (sum === 0) return bar;
      TM_STACK_KEYS.forEach(function (type) {
        if (!totals[type.key]) return;
        var part = el("i");
        part.style.background = "var(--" + type.color + ")";
        part.style.width = (totals[type.key] / sum * 100) + "%";
        part.title = t(type.i18n) + " · " + tmExactTitle(totals[type.key]);
        bar.appendChild(part);
      });
      return bar;
    }

    function tmLocalDateKey(date) {
      return new Date(date.getFullYear(), date.getMonth(), date.getDate()).getTime();
    }

    // Walk UTC coverage as well as usage. The local hour containing each UTC
    // start may repeat (fall back), or have no corresponding start (spring forward).
    function tmLocalGrid(payload, now, dayCount) {
      var today = new Date(now);
      var dates = new Map();
      var days = Array.from({ length: dayCount }, function (_, index) {
        var date = new Date(today.getFullYear(), today.getMonth(), today.getDate() - dayCount + 1 + index);
        var day = { date: date, cells: Array.from({ length: 24 }, function () { return null; }) };
        dates.set(date.getTime(), day);
        return day;
      });
      var offsets = [];
      for (var i = 0; i < payload.hourlyCount; i++) {
        var date = new Date(payload.hourlyStart + i * payload.bucketMs);
        var day = dates.get(tmLocalDateKey(date));
        if (!day) continue;
        var hour = date.getHours();
        if (!day.cells[hour]) day.cells[hour] = { totals: tmBlankTotals(), harnesses: Object.create(null) };
        offsets[i] = day.cells[hour];
      }
      tmRoster(payload).forEach(function (row) {
        (row.usage.hourly || []).forEach(function (entry) {
          // History keeps its six-field tuple. Heatmap hours additionally
          // carry pricing, summed through the same repeated-hour fold.
          var tuple = Array.isArray(entry);
          var cell = offsets[tuple ? entry[0] : entry.offset];
          if (!cell) return;
          var totals = cell.harnesses[row.def.id] || (cell.harnesses[row.def.id] = tmBlankTotals());
          var part = tuple ? { input: entry[1], output: entry[2], cacheRead: entry[3], cacheWrite: entry[4], turns: entry[5] } : entry;
          tmAddTotals(totals, part);
          tmAddTotals(cell.totals, part);
        });
      });
      return days;
    }

    function registerTokenView(name, label, draw) {
      tokenViews.set(name, { label: label, draw: draw });
    }

    function clearTokenView() {
      pendingTokenMode = null;
      renderedTokenView = null;
      if (tokenRenderCleanup) tokenRenderCleanup();
      tokenRenderCleanup = null;
      var pinned = popover && popover.querySelector(".up-pinned");
      var scroll = popover && popover.querySelector(".up-scroll");
      if (scroll && typeof scroll.removeAttribute === "function") scroll.removeAttribute("data-token-view");
      if (pinned && typeof pinned.removeAttribute === "function") pinned.removeAttribute("data-token-view");
      if (pinned && (!pinned.hidden || (pinned.children && pinned.children.length))) {
        pinned.hidden = true;
        pinned.textContent = "";
      }
      var host = popover && popover.querySelector(".up-token-view");
      if (!host || host.hidden) return;
      host.hidden = true;
      host.textContent = "";
    }

    function drawTokenView(view, now) {
      var host = popover && popover.querySelector(".up-token-view");
      if (!host) return;
      var pinned = popover && popover.querySelector(".up-pinned");
      var scroll = popover && popover.querySelector(".up-scroll");
      if (popover.hidden) {
        pendingTokenMode = view;
        return;
      }
      pendingTokenMode = null;
      // Keep the live combobox (including focus and IME drafts) across
      // refreshes. Empty history still gets the normal empty-state teardown.
      if ((view === "heatmap" && renderedTokenView === view && hasTokenMatrixData()) ||
          (view === "telemetry" && keepTelemetry())) {
        tokenRenderCleanup.refresh(data.tokenMatrix, now);
        return;
      }
      if (tokenRenderCleanup) tokenRenderCleanup();
      tokenRenderCleanup = null;
      if (pinned && (view !== renderedTokenView || !pinned.hidden || (pinned.children && pinned.children.length))) {
        pinned.hidden = true;
        pinned.textContent = "";
      }
      host.hidden = false;
      host.textContent = "";
      var payload = data && data.tokenMatrix;
      if (!hasTokenMatrixData()) {
        if (scroll && typeof scroll.removeAttribute === "function") scroll.removeAttribute("data-token-view");
        if (pinned && typeof pinned.removeAttribute === "function") pinned.removeAttribute("data-token-view");
        renderedTokenView = null;
        if (pinned) {
          pinned.hidden = true;
          pinned.textContent = "";
        }
        host.appendChild(el("p", "up-tv-empty dim", t("tmEmpty")));
        return;
      }
      var spec = tokenViews.get(view);
      if (!spec) {
        if (scroll && typeof scroll.removeAttribute === "function") scroll.removeAttribute("data-token-view");
        if (pinned && typeof pinned.removeAttribute === "function") pinned.removeAttribute("data-token-view");
        renderedTokenView = null;
        return;
      }
      renderedTokenView = view;
      if (scroll) scroll.setAttribute("data-token-view", view);
      if (pinned) pinned.setAttribute("data-token-view", view);
      tokenRenderCleanup = spec.draw(host, payload, now, pinned) || null;
    }

    function flushTokenView() {
      if (shown && pendingTokenMode) drawTokenView(pendingTokenMode, Date.now());
    }
