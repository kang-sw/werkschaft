    /* ---- Group 2 Werk v3 renderer (56 x 3h buckets, Tab 1 bars+burn+donut, Tab 2 strata, Bundle A-2 GPU-safe) ---- */
    var WERK_WARN_PATH = ["M12 8v5", "M12 16.5v.5"], WERK_BUCKET_MS = 3 * 3600000;
    var werkTab = "tab1", werkMetric = "cost", werkMetricUserSet = false, werkAxis = "dyn";
    var werkPinModel = null, werkHoverModel = null, werkGroupTab = "g1", werkLastLayout = "";
    var werkChartRaf = null, werkPendingDraw = null;

    function cancelWerkRaf() {
      if (werkChartRaf !== null && typeof window.cancelAnimationFrame === "function") window.cancelAnimationFrame(werkChartRaf);
      werkChartRaf = null;
    }
    function werkSum(arr) { var s = 0; for (var i = 0; i < arr.length; i++) s += arr[i]; return s; }
    function werkUsd(n, d) {
      if (typeof n !== "number" || !Number.isFinite(n)) return "—";
      if (d === undefined) {
        if (Math.abs(n) > 0 && Math.abs(n) < 0.01) return (n < 0 ? "-" : "") + "$" + Math.abs(n).toFixed(4);
        d = 2;
      }
      return (n < 0 ? "-" : "") + "$" + Math.abs(n).toFixed(d).replace(/\B(?=(\d{3})+(?!\d))/g, ",");
    }
    function werkAxisUsd(v, step) {
      if (Math.abs(v) > 0 && Math.abs(v) < 0.01) return werkUsd(v);
      var d = step < 0.01 ? 3 : (step < 0.1 ? 2 : (step < 1 || Math.abs(step - Math.round(step)) > 1e-9 ? 1 : 0));
      return werkUsd(v, d);
    }
    function werkTok(n) {
      if (typeof n !== "number" || !Number.isFinite(n) || n <= 0) return "0";
      if (n >= 1e6) return (n / 1e6).toFixed(n >= 1e7 ? 1 : 2).replace(/\.00$/, "").replace(/(\.\d)0$/, "$1") + "M";
      if (n >= 1e3) return Math.round(n / 1e3) + "K";
      return String(Math.round(n));
    }
    function werkPct(f, d) {
      if (typeof f !== "number" || !Number.isFinite(f)) return "0%";
      return (Math.max(0, f) * 100).toFixed(d === undefined ? 0 : d) + "%";
    }
    function werkNiceStep(raw) {
      if (!Number.isFinite(raw) || raw <= 0) return 1;
      var p = Math.pow(10, Math.floor(Math.log10(raw))), f = raw / p;
      return (f <= 1 ? 1 : f <= 2 ? 2 : f <= 2.5 ? 2.5 : f <= 5 ? 5 : 10) * p;
    }
    function werkPrettyModel(raw) {
      var s = String(raw || "").trim();
      if (!s) return t("werkOther");
      var slash = s.lastIndexOf("/"), base = (slash >= 0 ? s.slice(slash + 1) : s).replace(/:free$|:beta$|:thinking$/i, "");
      var parts = base.split(/[-_]+/).filter(Boolean).map(function (tokPart) {
        var lo = tokPart.toLowerCase();
        if (lo === "gpt") return "GPT";
        if (lo === "o1" || lo === "o3" || lo === "o4" || lo === "r1" || lo === "v3") return tokPart.toUpperCase();
        if (lo === "deepseek") return "DeepSeek";
        if (lo === "openai") return "OpenAI";
        return /^\d/.test(tokPart) ? tokPart : tokPart.charAt(0).toUpperCase() + tokPart.slice(1);
      });
      return parts.join(" ").replace(/^GPT (\d)/, "GPT-$1");
    }
    function werkShortModel(pretty) {
      var s = String(pretty || "").replace(/^Claude\s+/i, "");
      return s.length > 18 ? s.slice(0, 17) + "…" : s;
    }
    function werkOpenRouterEntry() {
      var list = data.entries || [];
      for (var i = 0; i < list.length; i++) if (list[i] && list[i].harness === "openrouter") return list[i];
      return null;
    }
    function werkOpenAIEntry() {
      var list = data.entries || [];
      for (var i = 0; i < list.length; i++) if (list[i] && (list[i].harness === "werk_openai" || (list[i].harness === "codex_openai" && !!list[i].werk))) return list[i];
      return null;
    }
    function hasGroup2Data() { return !!(werkOpenRouterEntry() || werkOpenAIEntry()); }
    function hasGroup1Data() {
      if (activeGroupDefs().length > 0) return true;
      var entries = data.entries || [];
      for (var i = 0; i < entries.length; i++) if (entries[i] && entries[i].harness === "agy" && !entries[i].group) return true;
      var piSlots = switcherOn ? slotsOf("pi-rpc") : [];
      if (piSlots.length > 0 && ((accountData && accountData.pi_runtime && accountData.pi_runtime.installed) || piSlots.length > 1)) return true;
      return !!(accountData && Array.isArray(accountData.harness_auth) && accountData.harness_auth.some(function (x) {
        return x && x.harness === "agy" && x.single_slot && (x.available || x.probed || x.auth_required);
      }));
    }
    function currentViewportW() {
      if (typeof window.innerWidth === "number" && window.innerWidth > 0) return window.innerWidth;
      return (doc.documentElement && typeof doc.documentElement.clientWidth === "number" && doc.documentElement.clientWidth > 0) ? doc.documentElement.clientWidth : 1280;
    }
    function computePopoverLayout() {
      var g1 = hasGroup1Data(), g2 = hasGroup2Data();
      if (!g1 && !g2) return hasTokenMatrixData() ? "matrix-only" : "empty";
      return (g1 && g2) ? (currentViewportW() >= 1240 ? "wide" : "tabbed") : (g1 ? "single" : "werk-only");
    }

    function buildWerkViewModel(now) {
      var orEntry = werkOpenRouterEntry(), woEntry = werkOpenAIEntry();
      var or = (orEntry && orEntry.openrouter) || null, wk = (woEntry && woEntry.werk) || null;
      var wh = data.werkHistory || null;
      var bMs = (wh && typeof wh.bucketMs === "number" && wh.bucketMs > 0) ? wh.bucketMs : WERK_BUCKET_MS;
      var windowEnd = (wh && typeof wh.windowEnd === "number" && wh.windowEnd > 0) ? wh.windowEnd : (Math.floor(now / bMs) + 1) * bMs;
      var windowStart = windowEnd - 56 * bMs;

      var todayMid = new Date(now);
      todayMid.setHours(0, 0, 0, 0);
      var todayStartMs = todayMid.getTime(), wdFmt;
      try { wdFmt = new Intl.DateTimeFormat(locale(), { weekday: "short" }); }
      catch (_) { wdFmt = { format: function (dt) { return ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"][dt.getDay()]; } }; }
      var days = [], curDay = new Date(windowStart), d, i, b, m;
      curDay.setHours(0, 0, 0, 0);
      while (curDay.getTime() < windowEnd) {
        var nextDt = new Date(curDay.getFullYear(), curDay.getMonth(), curDay.getDate() + 1);
        var sMs = curDay.getTime(), eMs = nextDt.getTime();
        var vStart = Math.max(windowStart, sMs), vEnd = Math.min(windowEnd, eMs);
        if (vEnd > vStart) days.push({ m: curDay.getMonth() + 1, d: curDay.getDate(), wd: wdFmt.format(curDay), startMs: sMs, endMs: eMs, visStart: vStart, visEnd: vEnd, isToday: sMs === todayStartMs });
        curDay = nextDt;
      }
      var D = days.length;

      var rawModels = Object.create(null), rawList = [];
      function ensureModel(id) {
        if (!rawModels[id]) {
          var pretty = werkPrettyModel(id);
          rawModels[id] = { id: id, name: pretty, short: werkShortModel(pretty), cost: 0, tok: 0, bCost: new Array(56).fill(0), bTok: new Array(56).fill(0), dCost: new Array(D).fill(0), dTok: new Array(D).fill(0) };
          rawList.push(rawModels[id]);
        }
        return rawModels[id];
      }

      var mbRows = (wh && Array.isArray(wh.modelBuckets)) ? wh.modelBuckets : [];
      var targetProvider = orEntry ? "openrouter" : "openai";
      for (i = 0; i < mbRows.length; i++) {
        var row = mbRows[i];
        if (!row || row.provider !== targetProvider) continue;
        var bs = Number(row.bucketStart) || 0, cost = Number(row.costUsd) || 0;
        var toks = (Number(row.inputTokens) || 0) + (Number(row.outputTokens) || 0);
        if (cost <= 0 && toks <= 0) continue;
        var bIdx = Math.floor((bs - windowStart) / bMs);
        if (bIdx < 0 || bIdx >= 56) continue;
        var dIdx = -1;
        for (var di = 0; di < D; di++) if (bs >= days[di].startMs && bs < days[di].endMs) { dIdx = di; break; }
        var rec = ensureModel(row.model || "unknown");
        rec.bCost[bIdx] += cost; rec.bTok[bIdx] += toks; rec.cost += cost; rec.tok += toks;
        if (dIdx >= 0) { rec.dCost[dIdx] += cost; rec.dTok[dIdx] += toks; }
      }

      if (!werkMetricUserSet) {
        var rawCost = 0, rawTok = 0;
        for (i = 0; i < rawList.length; i++) { rawCost += rawList[i].cost; rawTok += rawList[i].tok; }
        werkMetric = (rawCost === 0 && rawTok > 0) ? "tok" : "cost";
      }

      rawList.sort(function (a, c) {
        var va = werkMetric === "tok" ? a.tok : a.cost, vc = werkMetric === "tok" ? c.tok : c.cost;
        if (vc !== va) return vc - va;
        if (c.tok !== a.tok) return c.tok - a.tok;
        if (c.cost !== a.cost) return c.cost - a.cost;
        return a.id < c.id ? -1 : a.id > c.id ? 1 : 0;
      });

      var models = [], cap = rawList.length <= 4 ? rawList.length : 4;
      for (i = 0; i < cap; i++) models.push({ k: "m" + i, id: rawList[i].id, name: rawList[i].name, short: rawList[i].short, src: [rawList[i]] });
      if (rawList.length > 4) models.push({ k: "m4", id: "__other__", name: t("werkOther"), short: t("werkOther"), src: rawList.slice(4) });
      var M = models.length;
      if (werkPinModel !== null && werkPinModel >= M) werkPinModel = null;
      if (werkHoverModel !== null && werkHoverModel >= M) werkHoverModel = null;

      var buckets = [], btok = [], btot = [], btokTot = [];
      var perDay = [], dtok = [], dayCostTot = [], dayTokTot = [];
      var mcost = new Array(M).fill(0), mtok = new Array(M).fill(0);
      for (b = 0; b < 56; b++) {
        var bc = new Array(M).fill(0), bt = new Array(M).fill(0);
        for (m = 0; m < M; m++) {
          for (var si = 0; si < models[m].src.length; si++) { bc[m] += models[m].src[si].bCost[b]; bt[m] += models[m].src[si].bTok[b]; }
          mcost[m] += bc[m]; mtok[m] += bt[m];
        }
        buckets.push(bc); btok.push(bt);
        btot.push(werkSum(bc)); btokTot.push(werkSum(bt));
      }
      for (d = 0; d < D; d++) {
        var dc = new Array(M).fill(0), dtArr = new Array(M).fill(0);
        for (m = 0; m < M; m++) {
          for (var dsi = 0; dsi < models[m].src.length; dsi++) { dc[m] += models[m].src[dsi].dCost[d]; dtArr[m] += models[m].src[dsi].dTok[d]; }
        }
        perDay.push(dc); dtok.push(dtArr);
        dayCostTot.push(werkSum(dc)); dayTokTot.push(werkSum(dtArr));
      }

      var cumCost = [new Array(M).fill(0)], cumTok = [new Array(M).fill(0)];
      for (b = 0; b < 56; b++) {
        var nextC = new Array(M), nextT = new Array(M);
        for (m = 0; m < M; m++) { nextC[m] = cumCost[b][m] + buckets[b][m]; nextT[m] = cumTok[b][m] + btok[b][m]; }
        cumCost.push(nextC); cumTok.push(nextT);
      }

      var weeklyCost = werkSum(btot), weeklyTok = werkSum(btokTot), avgDaily = weeklyCost > 0 ? weeklyCost / 7 : 0;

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
          var balBeforeSpend = endBal + btot[b], tu = topupByB[b] || 0;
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
      var order = []; for (m = 0; m < M; m++) order.push(m);
      return {
        orEntry: orEntry, woEntry: woEntry, or: or, oai: oai, hasOpenRouter: !!orEntry, hasLiveBalance: hasLiveBalance,
        creditsRestricted: creditsRestricted, keyRejected: !!(orEntry && orEntry.status === "key rejected"), keyPending: !!(orEntry && orEntry.pending),
        balance: balance, totalCredits: totalCredits, limitRemaining: limitRemaining, runway: runway, tone: tone,
        windowStart: windowStart, windowEnd: windowEnd, bucketMs: bMs, days: days, models: models, order: order,
        buckets: buckets, btok: btok, btot: btot, btokTot: btokTot, perDay: perDay, dtok: dtok,
        dayCostTot: dayCostTot, dayTokTot: dayTokTot, cumCost: cumCost, cumTok: cumTok, mcost: mcost, mtok: mtok,
        weeklyCost: weeklyCost, weeklyTok: weeklyTok, avgDaily: avgDaily, bpts: bpts, topups: topups, totalTopup7d: totalTopup7d
      };
    }

    function werkRunwayText(sc) {
      if (sc.runway === null) return "—";
      return t("werkDays", sc.runway >= 10 ? String(Math.round(sc.runway)) : sc.runway.toFixed(1));
    }
    function werkCurveColor(sc) { return sc.tone === "ok" ? "var(--wb-primary)" : sc.tone === "warn" ? "var(--wb-warn)" : "var(--wb-fail)"; }
    function werkBucketLabel(sc, b) {
      var ts0 = sc.windowStart + b * sc.bucketMs, d0 = new Date(ts0), d1 = new Date(ts0 + sc.bucketMs);
      function pad2(n) { return n < 10 ? "0" + n : String(n); }
      var wd = "";
      try { wd = new Intl.DateTimeFormat(locale(), { weekday: "short" }).format(d0); } catch (_) { wd = ""; }
      var h0 = pad2(d0.getHours()) + ":" + pad2(d0.getMinutes());
      var h1 = (d1.getHours() === 0 && d1.getMinutes() === 0 && d1.getDate() !== d0.getDate()) ? "24:00" : pad2(d1.getHours()) + ":" + pad2(d1.getMinutes());
      return (d0.getMonth() + 1) + "/" + d0.getDate() + (wd ? " " + wd : "") + " · " + h0 + "\u2013" + h1;
    }

    // Single reusable in-panel tooltip helper (never appended to document.body).
    function fillWerkTip(tipEl, title, rows, foot) {
      tipEl.textContent = "";
      if (title) tipEl.appendChild(el("div", "up-w-tp-t", title));
      for (var i = 0; i < rows.length; i++) {
        var r = rows[i];
        if (r.div) { tipEl.appendChild(el("div", "up-w-tp-div")); continue; }
        var row = el("div", "up-w-tp-r");
        if (r.mk) { var dot = el("i", "up-w-tp-dot"); dot.style.background = "var(--" + r.mk + ")"; row.appendChild(dot); }
        row.appendChild(el("span", "up-w-tp-l", r.l));
        row.appendChild(el("b", "up-w-tp-v" + (r.c ? " " + r.c : ""), r.v));
        tipEl.appendChild(row);
      }
      if (foot) tipEl.appendChild(el("div", "up-w-tp-f", foot));
    }
    function positionWerkTip(tipEl, containerW, containerH, anchorX, anchorY) {
      tipEl.hidden = false;
      var tw = tipEl.offsetWidth || 168, th = tipEl.offsetHeight || 96, pad = 6;
      var left = anchorX + 10;
      if (left + tw > containerW - pad) left = anchorX - tw - 10;
      left = Math.max(pad, Math.min(left, Math.max(pad, containerW - tw - pad)));
      var top = anchorY - th - 10;
      if (top < pad) top = anchorY + 12;
      if (top + th > containerH - pad) top = Math.max(pad, containerH - th - pad);
      tipEl.style.transform = "translate3d(" + Math.round(left) + "px, " + Math.round(top) + "px, 0)";
    }

    function makeWerkClip(svg, prefix, L, T, plotW, yb) {
      var cid = prefix + (++chartSerial);
      var defs = svgNode("defs"), cp = svgNode("clipPath", { id: cid + "c" });
      cp.appendChild(svgNode("rect", { x: L, y: T - 6, width: plotW + 2, height: yb - T + 8 }));
      defs.appendChild(cp);
      svg.appendChild(defs);
      return cid;
    }
    function drawWerkXAxis(svg, L, yb, plotW, sc, Xt) {
      var lastRight = -Infinity;
      for (var d = 0; d < sc.days.length; d++) {
        var dd = sc.days[d], xL = Xt(dd.visStart), xR = Xt(dd.visEnd), spanW = xR - xL, cx = (xL + xR) / 2;
        if (dd.startMs >= sc.windowStart && dd.startMs < sc.windowEnd) {
          var mx = Xt(dd.startMs);
          svg.appendChild(svgNode("line", { x1: mx.toFixed(1), x2: mx.toFixed(1), y1: yb, y2: yb + 3, stroke: "var(--wb-line)", "stroke-width": 0.7 }));
        }
        var dateTxt = spanW >= 42 ? (dd.m + "/" + dd.d) : String(dd.d), cls = dd.isToday ? "up-w-xl-t" : "";
        var half = Math.max(measureText(dateTxt, "8.5px system-ui, sans-serif"), measureText(dd.wd, "8.5px system-ui, sans-serif")) / 2;
        if (cx - half >= L - 2 && cx + half <= L + plotW + 2 && cx - half >= lastRight + 2) {
          svg.appendChild(svgNode("text", { x: cx.toFixed(1), y: yb + 12, "text-anchor": "middle", "class": cls }, dateTxt));
          svg.appendChild(svgNode("text", { x: cx.toFixed(1), y: yb + 23, "text-anchor": "middle", "class": cls }, dd.wd));
          lastRight = cx + half;
        }
      }
    }
    // Shared rAF-coalesced pointer hover handler with cached stage/panel rects (zero per-move layout reads).
    function bindWerkChartHover(hit, stage, panelEl, W, H, L, plotW, onSample, onLeave) {
      var stageRect = null, panelRect = null, lastB = -1, pendingX = 0;
      function updateRects() {
        stageRect = stage.getBoundingClientRect ? stage.getBoundingClientRect() : null;
        panelRect = panelEl.getBoundingClientRect ? panelEl.getBoundingClientRect() : null;
      }
      function commitMove() {
        werkChartRaf = null;
        var sw = (stageRect && stageRect.width) || W, sLeft = (stageRect && stageRect.left) || 0;
        var b = Math.max(0, Math.min(55, Math.round((((pendingX - sLeft) * W / sw) - L) / plotW * 56 - 0.5)));
        if (b === lastB) return;
        lastB = b;
        onSample(b, stageRect, panelRect);
      }
      function schedule(clientX) {
        pendingX = clientX;
        if (typeof window.requestAnimationFrame !== "function") { commitMove(); return; }
        if (werkChartRaf === null) werkChartRaf = window.requestAnimationFrame(commitMove);
      }
      hit.addEventListener("pointerenter", function (ev) { updateRects(); if (ev && typeof ev.clientX === "number") schedule(ev.clientX); });
      hit.addEventListener("pointermove", function (ev) { if (!ev || typeof ev.clientX !== "number") return; if (!stageRect || !stageRect.width) updateRects(); schedule(ev.clientX); });
      hit.addEventListener("pointerleave", function () { cancelWerkRaf(); lastB = -1; onLeave(); });
    }
    function buildWerkSeg(cls, btnCls, ariaLabel, items, activeVal, attrName, onPick) {
      var seg = el("div", cls);
      seg.setAttribute("role", "tablist"); seg.setAttribute("aria-label", ariaLabel);
      items.forEach(function (cfg) {
        var on = activeVal === cfg[0], b = el("button", btnCls + (on ? " is-on" : ""), t(cfg[1]));
        b.type = "button"; b.setAttribute("role", "tab"); b.setAttribute(attrName, cfg[0]); b.setAttribute("aria-selected", String(on));
        b.addEventListener("click", function (ev) { if (ev && ev.stopPropagation) ev.stopPropagation(); onPick(cfg[0]); });
        seg.appendChild(b);
      });
      return seg;
    }

    function werkArcPath(cx, cy, r0, r1, a0, a1) {
      var large = (a1 - a0) > Math.PI ? 1 : 0;
      function p(r, a) { return [cx + r * Math.sin(a), cy - r * Math.cos(a)]; }
      function f(v) { return v.toFixed(2); }
      var s0 = p(r1, a0), e0 = p(r1, a1), s1 = p(r0, a1), e1 = p(r0, a0);
      return "M" + f(s0[0]) + " " + f(s0[1]) + "A" + r1 + " " + r1 + " 0 " + large + " 1 " + f(e0[0]) + " " + f(e0[1]) +
        "L" + f(s1[0]) + " " + f(s1[1]) + "A" + r0 + " " + r0 + " 0 " + large + " 0 " + f(e1[0]) + " " + f(e1[1]) + "Z";
    }

    function buildWerkDonut(sc, vals, tipEl, panelEl, onHover, onPin) {
      var size = 106, thick = 17, r1 = size / 2 - 3, r0 = r1 - thick;
      var svg = svgNode("svg", { "class": "up-w-dsvg", viewBox: "0 0 " + size + " " + size, width: size, height: size, role: "img", "aria-label": t("werkDonutTitle") });
      var tot = werkSum(vals), nz = 0;
      for (var i = 0; i < vals.length; i++) if (tot > 0 && vals[i] / tot > 0.0005) nz++;
      var gap = nz > 1 ? 0.03 : 0, TAU = Math.PI * 2, acc = 0, paths = [];
      sc.models.forEach(function (M, idx) {
        var frac = tot > 0 ? vals[idx] / tot : 0;
        var p = svgNode("path", { "class": "up-w-dslice", "data-m": idx, fill: "var(--" + M.k + ")" });
        if (frac > 0.0005) {
          var s = acc * TAU + gap / 2, e = (acc + frac) * TAU - gap / 2;
          if (e - s < 0.01) e = s + 0.01;
          if (e - s > TAU - 0.0005) e = s + TAU - 0.0005;
          p.setAttribute("d", werkArcPath(size / 2, size / 2, r0, r1, s, e));
        }
        acc += frac;
        p.addEventListener("pointerenter", function (ev) {
          var pr = panelEl.getBoundingClientRect ? panelEl.getBoundingClientRect() : null;
          onHover(idx);
          var v = vals[idx];
          fillWerkTip(tipEl, M.name, [
            { mk: M.k, l: werkMetric === "cost" ? t("colCost") : t("colTokens"), v: werkMetric === "cost" ? werkUsd(v) : werkTok(v) },
            { l: t("werkDonutShare"), v: werkPct(tot > 0 ? v / tot : 0, 1) }
          ]);
          var cw = (pr && pr.width) || panelEl.clientWidth || 260, ch = (pr && pr.height) || panelEl.clientHeight || 220;
          positionWerkTip(tipEl, cw, ch, (ev && pr && pr.width) ? (ev.clientX - pr.left) : cw / 2, (ev && pr && pr.height) ? (ev.clientY - pr.top) : 60);
        });
        p.addEventListener("pointerleave", function () { onHover(null); tipEl.hidden = true; });
        p.addEventListener("click", function (ev) { if (ev && ev.stopPropagation) ev.stopPropagation(); onPin(idx); });
        svg.appendChild(p);
        paths.push(p);
      });
      var t1 = svgNode("text", { x: size / 2, y: size / 2 - 3, "class": "up-w-dc1" });
      var t2 = svgNode("text", { x: size / 2, y: size / 2 + 12, "class": "up-w-dc2" });
      svg.appendChild(t1); svg.appendChild(t2);
      return {
        svg: svg,
        center: function (a, b) { t1.textContent = a; t2.textContent = b; },
        setHi: function (k) {
          paths.forEach(function (p, idx) { toggleCls(p, "is-dim", k !== null && idx !== k); toggleCls(p, "is-hi", k !== null && idx === k); });
        }
      };
    }

    function computeWerkRightAxis(sc, yb, T) {
      var allBal = sc.bpts.slice();
      sc.topups.forEach(function (tu) { allBal.push(tu.after); });
      var minBal = Math.min.apply(null, allBal), maxBal = Math.max.apply(null, allBal), span = Math.max(1, maxBal - minBal);
      var pieces;
      if (werkAxis === "zero" || (minBal < 10 && sc.topups.length === 0)) {
        var s0 = werkNiceStep(Math.max(maxBal, 1) / 3);
        pieces = [{ lo: 0, hi: Math.max(s0, Math.ceil((maxBal * (werkAxis === "zero" ? 1.06 : 1.08)) / s0) * s0), st: s0 }];
      } else if (sc.topups.length === 1) {
        var tu0 = sc.topups[0], preVals = sc.bpts.slice(0, tu0.b + 1), postVals = [tu0.after].concat(sc.bpts.slice(tu0.b + 1));
        var loPre = Math.min.apply(null, preVals), hiPre = Math.max.apply(null, preVals);
        var loPost = Math.min.apply(null, postVals), hiPost = Math.max.apply(null, postVals);
        if (loPost - hiPre > span * 0.25) {
          var st1 = werkNiceStep(Math.max(1, hiPre - loPre) / 2), st2 = werkNiceStep(Math.max(1, hiPost - loPost) / 2);
          var p1lo = Math.max(0, Math.floor((loPre - Math.max(1, hiPre - loPre) * 0.18) / st1) * st1);
          var p1hi = Math.ceil((hiPre + Math.max(1, hiPre - loPre) * 0.14) / st1) * st1;
          var p2lo = Math.floor((loPost - Math.max(1, hiPost - loPost) * 0.18) / st2) * st2;
          var p2hi = Math.ceil((hiPost + Math.max(1, hiPost - loPost) * 0.15) / st2) * st2;
          if (p2lo > p1hi + 2) pieces = [{ lo: p1lo, hi: p1hi, st: st1 }, { lo: p2lo, hi: p2hi, st: st2 }];
        }
      }
      if (!pieces) {
        var st = werkNiceStep(span / 3.2);
        var yl = Math.floor((minBal - span * 0.22) / st) * st, yh = Math.ceil((maxBal + span * 0.16) / st) * st;
        if (yl <= 2) yl = 0;
        if (yh <= yl) yh = yl + st;
        pieces = [{ lo: yl, hi: yh, st: st }];
      }
      var G = 16, n = pieces.length, totSpan = 0;
      pieces.forEach(function (p) { totSpan += Math.max(1, p.hi - p.lo); });
      var zoomedBottom = (n === 1 && pieces[0].lo > 0) ? 18 : 0;
      var scale = Math.max(40, yb - T - zoomedBottom - G * (n - 1)) / Math.max(1, totSpan);
      var off = zoomedBottom, ps = [];
      pieces.forEach(function (p) { var h = Math.max(1, p.hi - p.lo) * scale; ps.push({ lo: p.lo, hi: p.hi, st: p.st, off: off, h: h }); off += h + G; });
      return {
        pieces: pieces, G: G, ps: ps, zoomedBottom: zoomedBottom,
        YR: function (v) {
          for (var pi = 0; pi < ps.length; pi++) {
            var p = ps[pi];
            if (v <= p.hi + 1e-9) {
              if (v >= p.lo - 1e-9 || pi === 0) return yb - p.off - (v - p.lo) * scale;
              var q = ps[pi - 1], y0 = yb - q.off - q.h, y1 = yb - p.off;
              return y0 + ((v - q.hi) / Math.max(1e-6, p.lo - q.hi)) * (y1 - y0);
            }
          }
          var z = ps[ps.length - 1];
          return yb - z.off - (v - z.lo) * scale;
        }
      };
    }

    function renderWerkTab1Chart(bodyEl, panelEl, tipEl, sc) {
      bodyEl.textContent = "";
      var hasBars = sc.models.length > 0 && (werkMetric === "cost" ? sc.weeklyCost > 0 : sc.weeklyTok > 0);
      var hasCurve = sc.hasLiveBalance && Array.isArray(sc.bpts);
      if (!hasBars && !hasCurve) {
        bodyEl.appendChild(el("div", "up-w-empty", t("werkNoSpend")));
        return { applyModelHi: function () {} };
      }
      var W = Math.max(240, Math.round(bodyEl.clientWidth || 340)), H = W < 360 ? 188 : 182;
      var L = werkMetric === "cost" ? 36 : 40, R = hasCurve ? 50 : 12, T = 22, B = 28, yb = H - B;
      var plotW = Math.max(100, W - L - R), spanMs = Math.max(1, sc.windowEnd - sc.windowStart);
      var Xt = function (ts) { return L + ((ts - sc.windowStart) / spanMs) * plotW; };
      var Xb = function (idx) { return Xt(sc.windowStart + idx * sc.bucketMs); };
      var maxBarW = Math.min(26, (plotW / 7) * 0.56);

      var dayTotals = werkMetric === "cost" ? sc.dayCostTot : sc.dayTokTot;
      var maxDay = Math.max.apply(null, dayTotals.concat([0])), floorDay = Math.max(maxDay, werkMetric === "cost" ? 3e-4 : 1);
      var leftStep = werkNiceStep((floorDay * 1.18) / 3);
      var leftMax = Math.max(leftStep, Math.ceil((floorDay * 1.12) / leftStep) * leftStep);
      var YL = function (v) { return yb - (v / leftMax) * (yb - T); };
      var fmtLeft = function (v, axis) { return v === 0 ? "0" : (werkMetric === "cost" ? (axis ? werkAxisUsd(v, leftStep) : werkUsd(v)) : werkTok(v)); };

      var col = werkCurveColor(sc), lay = hasCurve ? computeWerkRightAxis(sc, yb, T) : null, YR = lay ? lay.YR : null;
      var stage = el("div", "up-w-stage");
      var svg = svgNode("svg", { "class": "up-w-svg", viewBox: "0 0 " + W + " " + H, role: "img", "aria-label": t("werkT1Title") });
      var cid = makeWerkClip(svg, "wt1_", L, T, plotW, yb);

      svg.appendChild(svgNode("text", { "class": "up-w-ax-hdr", x: L - 6, y: 10, "text-anchor": "end" }, werkMetric === "cost" ? t("werkT1AxisLCost") : t("werkT1AxisLTok")));
      svg.appendChild(svgNode("text", { "class": "up-w-xl-now", x: W - R - 3, y: 10, "text-anchor": "end" }, "\u25cf " + t("now")));
      if (hasCurve) svg.appendChild(svgNode("text", { "class": "up-w-ax-hdr", x: W - R + 8, y: 10, "text-anchor": "start", style: "fill:" + col }, t("werkT1AxisR")));

      for (var lv = 0; lv <= leftMax + leftStep * 1e-6; lv += leftStep) {
        var ylv = YL(lv);
        svg.appendChild(svgNode("line", { "class": "up-w-gl", x1: L, x2: W - R, y1: ylv, y2: ylv }));
        svg.appendChild(svgNode("text", { x: L - 6, y: ylv + 3, "text-anchor": "end" }, fmtLeft(lv, true)));
      }

      var rx = W - R;
      if (hasCurve) {
        svg.appendChild(svgNode("line", { "class": "up-w-ax-line", x1: rx, x2: rx, y1: T - 2, y2: yb }));
        var zoomedSingle = lay.pieces.length === 1 && lay.pieces[0].lo > 0, breakY = yb - 9, placedY = [];
        lay.pieces.forEach(function (tp) {
          for (var rv = Math.ceil(tp.lo / tp.st - 1e-9) * tp.st; rv <= tp.hi + tp.st * 1e-6; rv += tp.st) {
            var yr = YR(rv);
            if (yr < T - 2 || yr > yb + 2 || (zoomedSingle && Math.abs(yr - breakY) < 15)) continue;
            if (placedY.some(function (py) { return Math.abs(py - yr) < 14; })) continue;
            placedY.push(yr);
            svg.appendChild(svgNode("line", { x1: rx, x2: rx + 3, y1: yr, y2: yr, stroke: "var(--wb-muted-fg)", "stroke-width": 1, opacity: 0.6 }));
            svg.appendChild(svgNode("text", { "class": "up-w-ax-r", x: rx + 7, y: yr + 3, "text-anchor": "start" }, werkUsd(rv, tp.st % 1 === 0 ? 0 : 1)));
          }
        });
        if (zoomedSingle) {
          svg.appendChild(svgNode("line", { x1: L, x2: rx, y1: yb - lay.zoomedBottom, y2: yb - lay.zoomedBottom, stroke: "var(--wb-line)", "stroke-width": 0.7, "stroke-dasharray": "2 3", opacity: 0.55 }));
          svg.appendChild(svgNode("path", { d: "M" + (rx - 4) + " " + (breakY + 2) + "L" + (rx - 1) + " " + (breakY - 2) + "L" + (rx + 2) + " " + (breakY + 3) + "L" + (rx + 5) + " " + (breakY - 1), fill: "none", stroke: "var(--wb-warn)", "stroke-width": 1.6, "stroke-linecap": "round", "stroke-linejoin": "round" }));
          svg.appendChild(svgNode("text", { "class": "up-w-cap", x: rx + 8, y: breakY + 3, "text-anchor": "start" }, "\u2248 " + werkUsd(lay.pieces[0].lo, 0) + "~"));
        } else if (lay.ps.length > 1) {
          for (var gi = 1; gi < lay.ps.length; gi++) {
            var gy = yb - lay.ps[gi].off;
            svg.appendChild(svgNode("rect", { x: L, y: gy, width: plotW, height: lay.G, fill: "var(--up-tone-a)", opacity: 0.85 }));
            [gy, gy + lay.G].forEach(function (yy) { svg.appendChild(svgNode("line", { x1: L, x2: rx, y1: yy, y2: yy, stroke: "var(--wb-line)", "stroke-width": 0.8, "stroke-dasharray": "2 3" })); });
            svg.appendChild(svgNode("path", { d: "M" + (rx - 4) + " " + (gy + 6) + "L" + (rx - 1) + " " + (gy + 2) + "L" + (rx + 2) + " " + (gy + 8) + "L" + (rx + 5) + " " + (gy + 4), fill: "none", stroke: "var(--wb-warn)", "stroke-width": 1.6, "stroke-linecap": "round", "stroke-linejoin": "round" }));
            svg.appendChild(svgNode("text", { "class": "up-w-cap", x: L + 6, y: gy + lay.G / 2 + 3 }, t("werkT1SkipRange", werkUsd(lay.ps[gi - 1].hi, 0), werkUsd(lay.ps[gi].lo, 0))));
          }
        } else if (!placedY.some(function (py) { return Math.abs(py - yb) < 10; })) {
          svg.appendChild(svgNode("text", { "class": "up-w-ax-r", x: rx + 7, y: yb + 3, "text-anchor": "start" }, "$0"));
        }
      }

      var plotG = svgNode("g", { "clip-path": "url(#" + cid + "c)" }), barSegs = [];
      svg.appendChild(plotG);
      if (hasBars) {
        for (var d = 0; d < sc.days.length; d++) {
          var dd = sc.days[d], xL = Xt(dd.visStart), xR = Xt(dd.visEnd);
          var bw = Math.max(2, Math.min(maxBarW, (xR - xL) * 0.72));
          var x0 = Math.max(L, Math.min(L + plotW - bw, (xL + xR) / 2 - bw / 2)), acc = 0;
          sc.models.forEach(function (M, m) {
            var vv = werkMetric === "cost" ? sc.perDay[d][m] : sc.dtok[d][m];
            if (vv <= 0) return;
            var y1 = YL(acc), y2 = YL(acc + vv);
            acc += vv;
            var seg = svgNode("rect", { "class": "up-w-bar", x: x0.toFixed(1), y: y2.toFixed(1), width: bw.toFixed(1), height: Math.max(0.8, y1 - y2).toFixed(1), rx: 1.5, fill: "var(--" + M.k + ")", opacity: 0.48, "data-m": m, "data-d": d });
            barSegs.push(seg);
            plotG.appendChild(seg);
          });
        }
      }

      if (hasCurve) {
        var buildPath = function (fromIdx, toIdx, startVal) {
          var cmds = [];
          for (var i = fromIdx; i <= toIdx; i++) cmds.push((i === fromIdx ? "M" : "L") + Xb(i).toFixed(1) + " " + YR((i === fromIdx && startVal !== undefined) ? startVal : sc.bpts[i]).toFixed(1));
          return cmds.join("");
        };
        var paths = [], curStart = 0, curStartVal = undefined;
        sc.topups.forEach(function (tu) { paths.push(buildPath(curStart, tu.b, curStartVal)); curStart = tu.b; curStartVal = tu.after; });
        paths.push(buildPath(curStart, 56, curStartVal));
        paths.forEach(function (dStr) {
          plotG.appendChild(svgNode("path", { d: dStr, fill: "none", stroke: "var(--up-tone-a)", "stroke-width": 4.6, "stroke-linejoin": "round", "stroke-linecap": "round" }));
          plotG.appendChild(svgNode("path", { d: dStr, fill: "none", stroke: col, "stroke-width": 2.2, "stroke-linejoin": "round", "stroke-linecap": "round" }));
        });
        sc.topups.forEach(function (tu) {
          var tx = Xb(tu.b), ty0 = YR(tu.before), ty1 = YR(tu.after), lblLeft = tx - L > 90;
          plotG.appendChild(svgNode("line", { x1: tx, x2: tx, y1: ty0, y2: ty1, stroke: "var(--up-tone-a)", "stroke-width": 4.4 }));
          plotG.appendChild(svgNode("line", { x1: tx, x2: tx, y1: ty0, y2: ty1, stroke: "var(--wb-ok)", "stroke-width": 2.1, "stroke-linecap": "round" }));
          plotG.appendChild(svgNode("path", { d: "M" + (tx - 3.5) + " " + (ty1 + 5) + "L" + tx + " " + (ty1 + 0.5) + "L" + (tx + 3.5) + " " + (ty1 + 5), fill: "none", stroke: "var(--wb-ok)", "stroke-width": 2, "stroke-linecap": "round", "stroke-linejoin": "round" }));
          svg.appendChild(svgNode("text", { "class": "up-w-up", x: tx + (lblLeft ? -6 : 6), y: Math.min(ty0 - 6, ty1 + 14), "text-anchor": lblLeft ? "end" : "start" }, t("werkT1TopupLbl", werkUsd(tu.amt, 0))));
        });
        var liveX = Xb(56), liveY = YR(sc.balance);
        svg.appendChild(svgNode("circle", { cx: liveX, cy: liveY, r: 6.5, fill: col, opacity: 0.22 }));
        svg.appendChild(svgNode("circle", { cx: liveX, cy: liveY, r: 4, fill: col, stroke: "var(--up-tone-a)", "stroke-width": 1.8 }));
      }
      drawWerkXAxis(svg, L, yb, plotW, sc, Xt);

      var crs = el("div", "up-w-crs"), cdot = el("div", "up-w-cdot"), hit = el("div", "up-w-hit");
      crs.hidden = true; cdot.hidden = true; cdot.style.borderColor = col;
      stage.appendChild(svg); stage.appendChild(crs);
      if (hasCurve) stage.appendChild(cdot);
      stage.appendChild(hit); bodyEl.appendChild(stage);

      bindWerkChartHover(hit, stage, panelEl, W, H, L, plotW, function (b, stageRect, panelRect) {
        var sw = (stageRect && stageRect.width) || W, sh = (stageRect && stageRect.height) || H;
        var scaleX = sw / W, scaleY = sh / H, xCss = Xb(b + 1) * scaleX, anchorY = (T + (yb - T) * 0.45) * scaleY;
        crs.hidden = false;
        crs.style.top = Math.round((T - 4) * scaleY) + "px";
        crs.style.height = Math.round((yb - T + 4) * scaleY) + "px";
        crs.style.transform = "translate3d(" + xCss.toFixed(1) + "px, 0, 0)";
        var rows = [];
        if (hasCurve) {
          var balVal = sc.bpts[b + 1], yCss = YR(balVal) * scaleY;
          cdot.hidden = false;
          cdot.style.transform = "translate3d(" + xCss.toFixed(1) + "px, " + yCss.toFixed(1) + "px, 0)";
          anchorY = yCss;
          rows.push({ l: t("werkTipBal"), v: werkUsd(balVal) });
        }
        rows.push({ l: t("werkTip3hSpend"), v: werkMetric === "cost" ? ("\u2212" + werkUsd(sc.btot[b])) : werkTok(sc.btokTot[b]), c: (werkMetric === "cost" ? sc.btot[b] : sc.btokTot[b]) > 0 ? "neg" : "" });
        sc.topups.forEach(function (tu) { if (tu.b === b) rows.push({ l: t("werkTipTopup"), v: "+" + werkUsd(tu.amt, 0), c: "pos" }); });
        var modelRows = [];
        sc.order.forEach(function (m) {
          var v = werkMetric === "cost" ? sc.buckets[b][m] : sc.btok[b][m];
          if (v > 0) modelRows.push({ mk: sc.models[m].k, l: sc.models[m].short, v: werkMetric === "cost" ? werkUsd(v) : werkTok(v) });
        });
        if (modelRows.length) { rows.push({ div: true }); rows = rows.concat(modelRows); }
        var bTs = sc.windowStart + b * sc.bucketMs, foot = "";
        for (var di = 0; di < sc.days.length; di++) {
          if (bTs >= sc.days[di].startMs && bTs < sc.days[di].endMs) {
            foot = t("werkTipDayTotal", sc.days[di].m + "/" + sc.days[di].d + " " + sc.days[di].wd, werkMetric === "cost" ? werkUsd(sc.dayCostTot[di]) : werkTok(sc.dayTokTot[di]));
            break;
          }
        }
        fillWerkTip(tipEl, werkBucketLabel(sc, b) + (b === 55 ? " · " + t("now") : ""), rows, foot);
        var cw = (panelRect && panelRect.width) || sw, ch = (panelRect && panelRect.height) || (sh + 36);
        var offX = (stageRect && panelRect) ? (stageRect.left - panelRect.left) : 0;
        var offY = (stageRect && panelRect) ? (stageRect.top - panelRect.top) : 28;
        positionWerkTip(tipEl, cw, ch, offX + xCss, offY + anchorY);
      }, function () { crs.hidden = true; cdot.hidden = true; tipEl.hidden = true; });

      return {
        applyModelHi: function (k) {
          barSegs.forEach(function (s) {
            var m = Number(getAttr(s, "data-m"));
            toggleCls(s, "is-dim", k !== null && m !== k);
            toggleCls(s, "is-hi", k !== null && m === k);
          });
        }
      };
    }

    function renderWerkTab2Chart(bodyEl, panelEl, tipEl, sc) {
      bodyEl.textContent = "";
      var cumSeries = werkMetric === "cost" ? sc.cumCost : sc.cumTok;
      var finalTotal = sc.models.length ? werkSum(cumSeries[56]) : 0;
      if (!sc.models.length || finalTotal <= 0) {
        bodyEl.appendChild(el("div", "up-w-empty", t("werkNoSpend")));
        return { applyModelHi: function () {} };
      }
      var W = Math.max(240, Math.round(bodyEl.clientWidth || 560)), H = W < 440 ? 190 : 182;
      var L = werkMetric === "cost" ? 42 : 46, R = 52, T = 22, B = 28, yb = H - B;
      var plotW = Math.max(100, W - L - R), spanMs = Math.max(1, sc.windowEnd - sc.windowStart);
      var Xt = function (ts) { return L + ((ts - sc.windowStart) / spanMs) * plotW; };
      var Xb = function (idx) { return Xt(sc.windowStart + idx * sc.bucketMs); };
      var floorTotal = Math.max(finalTotal, werkMetric === "cost" ? 4e-4 : 1);
      var step = werkNiceStep((floorTotal * 1.08) / 4), ymax = Math.max(step, Math.ceil((floorTotal * 1.05) / step) * step);
      var Y = function (v) { return yb - (v / ymax) * (yb - T); };
      var fmtV = function (v, axis) { return v === 0 ? (werkMetric === "cost" ? "$0" : "0") : (werkMetric === "cost" ? (axis ? werkAxisUsd(v, step) : werkUsd(v)) : werkTok(v)); };

      var stage = el("div", "up-w-stage");
      var svg = svgNode("svg", { "class": "up-w-svg", viewBox: "0 0 " + W + " " + H, role: "img", "aria-label": t("werkT2Title") });
      var cid = makeWerkClip(svg, "wt2_", L, T, plotW, yb);

      svg.appendChild(svgNode("text", { "class": "up-w-ax-hdr", x: L - 6, y: 10, "text-anchor": "end" }, werkMetric === "cost" ? t("werkT2AxisCost") : t("werkT2AxisTok")));
      svg.appendChild(svgNode("text", { "class": "up-w-xl-now", x: L + plotW - 3, y: 10, "text-anchor": "end" }, "\u25cf " + t("now")));
      for (var v = 0; v <= ymax + step * 1e-6; v += step) {
        var yv = Y(v);
        svg.appendChild(svgNode("line", { "class": "up-w-gl", x1: L, x2: L + plotW, y1: yv, y2: yv }));
        svg.appendChild(svgNode("text", { x: L - 6, y: yv + 3, "text-anchor": "end" }, fmtV(v, true)));
      }
      for (var d = 0; d < sc.days.length; d++) {
        if (sc.days[d].startMs > sc.windowStart && sc.days[d].startMs < sc.windowEnd) {
          var mx = Xt(sc.days[d].startMs).toFixed(1);
          svg.appendChild(svgNode("line", { "class": "up-w-mgl", x1: mx, x2: mx, y1: T, y2: yb, stroke: "var(--wb-line)", "stroke-width": 0.6, opacity: 0.45, "stroke-dasharray": "2 3" }));
        }
      }

      var plotG = svgNode("g", { "clip-path": "url(#" + cid + "c)" }), bands = [], lines = [], upperByOrder = [];
      svg.appendChild(plotG);
      var topYAt = new Array(57).fill(0);
      sc.order.forEach(function (m) {
        var upPts = [], loPts = [], upperArr = [];
        for (var i = 0; i <= 56; i++) {
          var loVal = topYAt[i], hiVal = loVal + cumSeries[i][m];
          topYAt[i] = hiVal; upperArr.push(hiVal);
          upPts.push([Xb(i), Y(hiVal)]); loPts.push([Xb(i), Y(loVal)]);
        }
        upperByOrder.push({ m: m, vals: upperArr });
        var polyD = "M" + upPts.map(function (p) { return p[0].toFixed(1) + " " + p[1].toFixed(1); }).join("L") +
          "L" + loPts.slice().reverse().map(function (p) { return p[0].toFixed(1) + " " + p[1].toFixed(1); }).join("L") + "Z";
        var band = svgNode("path", { "class": "up-w-strata-band", d: polyD, fill: "var(--" + sc.models[m].k + ")", "fill-opacity": 0.62, "data-m": m });
        var topLine = svgNode("path", { "class": "up-w-strata-line", d: "M" + upPts.map(function (p) { return p[0].toFixed(1) + " " + p[1].toFixed(1); }).join("L"), stroke: "var(--" + sc.models[m].k + ")", "data-m": m });
        plotG.appendChild(band); plotG.appendChild(topLine);
        bands.push(band); lines.push(topLine);
      });

      var rightX = Xb(56), topEndY = Y(finalTotal);
      svg.appendChild(svgNode("line", { x1: rightX, x2: rightX, y1: T, y2: yb, stroke: "var(--wb-line)", "stroke-width": 0.9 }));
      svg.appendChild(svgNode("circle", { cx: rightX, cy: topEndY, r: 4, fill: "var(--wb-fg)", stroke: "var(--up-tone-a)", "stroke-width": 1.6 }));
      svg.appendChild(svgNode("text", { "class": "up-w-end-lbl", x: rightX + 6, y: topEndY + 3, "text-anchor": "start" }, fmtV(finalTotal, false)));
      var prevLblY = topEndY + 12;
      for (var k = sc.order.length - 1; k >= 0; k--) {
        var mEnd = sc.order[k], ym = Y(upperByOrder[k].vals[56] - cumSeries[56][mEnd] / 2);
        if (ym - prevLblY >= 13 && ym <= yb - 5) {
          svg.appendChild(svgNode("text", { x: rightX + 6, y: ym + 3, "text-anchor": "start", style: "font-size:8.5px;font-weight:700;fill:var(--" + sc.models[mEnd].k + ")" }, werkPct(cumSeries[56][mEnd] / finalTotal)));
          prevLblY = ym;
        }
      }
      drawWerkXAxis(svg, L, yb, plotW, sc, Xt);

      var crs = el("div", "up-w-crs"), hit = el("div", "up-w-hit");
      crs.hidden = true;
      var sDots = sc.order.map(function (m) { var dtEl = el("div", "up-w-sdot"); dtEl.style.background = "var(--" + sc.models[m].k + ")"; dtEl.hidden = true; return dtEl; });
      stage.appendChild(svg); stage.appendChild(crs);
      sDots.forEach(function (dtEl) { stage.appendChild(dtEl); });
      stage.appendChild(hit); bodyEl.appendChild(stage);

      bindWerkChartHover(hit, stage, panelEl, W, H, L, plotW, function (b, stageRect, panelRect) {
        var idx = b + 1, sw = (stageRect && stageRect.width) || W, sh = (stageRect && stageRect.height) || H;
        var scaleX = sw / W, scaleY = sh / H, xCss = Xb(idx) * scaleX;
        var cumTotAt = werkSum(cumSeries[idx]), burstAt = werkMetric === "cost" ? sc.btot[b] : sc.btokTot[b];
        crs.hidden = false;
        crs.style.top = Math.round((T - 4) * scaleY) + "px";
        crs.style.height = Math.round((yb - T + 4) * scaleY) + "px";
        crs.style.transform = "translate3d(" + xCss.toFixed(1) + "px, 0, 0)";
        upperByOrder.forEach(function (u, uk) {
          sDots[uk].hidden = false;
          sDots[uk].style.transform = "translate3d(" + xCss.toFixed(1) + "px, " + (Y(u.vals[idx]) * scaleY).toFixed(1) + "px, 0)";
        });
        var rows = [
          { l: t("werkTipCumTotal"), v: fmtV(cumTotAt, false) },
          { l: t("werkTip3hInc"), v: "+" + fmtV(burstAt, false), c: burstAt > 0 ? "pos" : "" },
          { div: true }
        ];
        sc.order.forEach(function (m) {
          var mv = cumSeries[idx][m], mb = werkMetric === "cost" ? sc.buckets[b][m] : sc.btok[b][m];
          rows.push({ mk: sc.models[m].k, l: sc.models[m].short + " (" + (cumTotAt > 0 ? werkPct(mv / cumTotAt) : "0%") + ")", v: fmtV(mv, false) + (mb > 0 ? " (+" + fmtV(mb, false) + ")" : "") });
        });
        fillWerkTip(tipEl, werkBucketLabel(sc, b) + (b === 55 ? " · " + t("now") : ""), rows);
        var cw = (panelRect && panelRect.width) || sw, ch = (panelRect && panelRect.height) || (sh + 52);
        var offX = (stageRect && panelRect) ? (stageRect.left - panelRect.left) : 0;
        var offY = (stageRect && panelRect) ? (stageRect.top - panelRect.top) : 28;
        positionWerkTip(tipEl, cw, ch, offX + xCss, offY + Y(cumTotAt) * scaleY);
      }, function () {
        crs.hidden = true;
        sDots.forEach(function (dtEl) { dtEl.hidden = true; });
        tipEl.hidden = true;
      });

      return {
        applyModelHi: function (k) {
          bands.forEach(function (bd) { toggleCls(bd, "is-dim", k !== null && Number(getAttr(bd, "data-m")) !== k); });
          lines.forEach(function (ln) {
            var m = Number(getAttr(ln, "data-m"));
            toggleCls(ln, "is-dim", k !== null && m !== k);
            toggleCls(ln, "is-hi", k !== null && m === k);
          });
        }
      };
    }

    function openAccountSettings(anchor) {
      if (openSettings) openSettings("/settings?section=account", anchor);
      else if (window.location) window.location.href = "/settings?section=account";
    }
    function buildWerkPlaceholder() {
      var ph = el("div", "up-ph");
      ph.appendChild(el("b", "", t("group2Title")));
      ph.appendChild(el("span", "", t("group2Body")));
      ph.appendChild(el("span", "up-rsp"));
      var cta = el("a", "up-w-ghost", t("werkSetupCta"));
      cta.href = "/settings?section=account";
      if (openSettings) {
        cta.addEventListener("click", function (ev) {
          if (ev && (ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey || ev.button)) return;
          if (ev && ev.preventDefault) ev.preventDefault();
          if (ev && ev.stopPropagation) ev.stopPropagation();
          openAccountSettings(cta);
        });
      }
      ph.appendChild(cta);
      return ph;
    }
    function flushWerkCharts() {
      if (typeof werkPendingDraw === "function") { var fn = werkPendingDraw; werkPendingDraw = null; fn(); }
    }

    function drawGroup2(now, deferCharts) {
      if (!popover) return;
      cancelWerkRaf();
      werkPendingDraw = null;
      var g = popover.querySelector(".up-grp2");
      if (!g) return;
      g.textContent = "";

      var hd = el("div", "up-grp-h");
      hd.appendChild(el("span", "up-grp-n", "\u2461"));
      var gt = el("span", "up-grp-t", t("group2Title"));
      if (hasGroup2Data()) gt.appendChild(el("small", "", t("group2Hint")));
      hd.appendChild(gt);
      g.appendChild(hd);
      if (!hasGroup2Data()) { g.appendChild(buildWerkPlaceholder()); return; }

      var sc = buildWerkViewModel(now || Date.now()), root = el("div", "up-w-root");
      var activeChart = null, syncHiFn = null;
      function effModel() { return werkHoverModel !== null ? werkHoverModel : werkPinModel; }

      // Low-balance alert banner (dynamic warn vs fail)
      if (sc.hasLiveBalance && (sc.tone === "warn" || sc.tone === "fail")) {
        var ab = el("div", "up-w-banner " + sc.tone);
        ab.setAttribute("role", "status");
        var ic = svgNode("svg", { "class": "up-ic", viewBox: "0 0 24 24", "aria-hidden": "true" });
        ic.appendChild(svgNode("circle", { cx: 12, cy: 12, r: 9 }));
        WERK_WARN_PATH.forEach(function (d) { ic.appendChild(svgNode("path", { d: d })); });
        ab.appendChild(ic);
        var msg = el("span");
        msg.appendChild(el("b", "", t("werkLowTitle")));
        var bodyTxt = sc.balance <= 0 ? t("werkLowZero") : t("werkLowBody", werkUsd(sc.balance), werkUsd(sc.avgDaily), werkRunwayText(sc));
        msg.appendChild(doc.createTextNode ? doc.createTextNode(bodyTxt) : el("span", "", bodyTxt));
        ab.appendChild(msg);
        root.appendChild(ab);
      }

      // 1. Hero KPI & Controls Card
      var topCard = el("div", "up-w-top"), kpi = el("div", "up-w-kpi");
      if (sc.hasOpenRouter) {
        var orB = el("span", "up-w-hb", "OR"); orB.setAttribute("data-k", "or"); kpi.appendChild(orB);
        if (sc.hasLiveBalance) kpi.appendChild(el("span", "up-w-bal" + (sc.tone !== "ok" ? " " + sc.tone : ""), werkUsd(sc.balance)));
        else if (sc.keyRejected) kpi.appendChild(el("span", "up-pill fail sm", t("keyRejected")));
        else if (sc.keyPending) kpi.appendChild(el("span", "up-pill sm", t("pending")));
        else if (sc.creditsRestricted) kpi.appendChild(el("span", "up-pill warn sm", t("werkCreditsRestricted")));
        else kpi.appendChild(el("span", "up-pill sm", t("unavailable")));
        if (sc.weeklyCost > 0) kpi.appendChild(el("span", "up-w-delta", t("werk7dSpend", werkUsd(sc.weeklyCost))));
        if (sc.totalTopup7d > 0) kpi.appendChild(el("span", "up-pill sm ok", t("werkTopupBadge", werkUsd(sc.totalTopup7d, 0))));
        if (sc.hasLiveBalance && sc.runway !== null) kpi.appendChild(el("span", "up-w-rw" + (sc.tone !== "ok" ? " " + sc.tone : ""), t("werkRunway", werkUsd(sc.avgDaily), werkRunwayText(sc))));
        kpi.appendChild(el("span", "up-rsp"));
        if (!sc.keyRejected && !sc.keyPending) kpi.appendChild(el("span", "up-pill sm", sc.limitRemaining === null ? t("werkNoLimit") : t("werkLimitRem", werkUsd(sc.limitRemaining))));
      } else if (sc.oai) {
        var woB = el("span", "up-w-hb", "WO"); woB.setAttribute("data-k", "wo"); kpi.appendChild(woB);
        kpi.appendChild(el("span", "up-w-oai-hd", t("werkOpenai")));
        kpi.appendChild(el("span", "up-pill sm dot " + (sc.oai.paused ? "warn" : "ok"), sc.oai.paused ? t("planPaused") : t("werkOaiIntegrated")));
        kpi.appendChild(el("span", "up-rsp"));
        kpi.appendChild(el("span", "up-pill sm", werkTok(sc.oai.tokens) + " " + t("keyTok")));
      }
      topCard.appendChild(kpi);

      var ctrl = el("div", "up-w-ctrl"), subCtrls = el("div", "up-w-sub-ctrls");
      ctrl.appendChild(buildWerkSeg("up-w-tab-seg", "up-w-tab", t("werkTabLabel"), [["tab1", "werkTabBars"], ["tab2", "werkTabStrata"]], werkTab, "data-wt", function (v) {
        if (werkTab === v) return; werkTab = v; werkHoverModel = null; drawGroup2(Date.now(), false); place();
      }));
      subCtrls.appendChild(buildWerkSeg("up-w-axis-seg", "up-w-as-opt", t("werkUnitLabel"), [["cost", "werkUnitCost"], ["tok", "werkUnitTok"]], werkMetric, "data-wm", function (v) {
        werkMetricUserSet = true;
        if (werkMetric === v) return; werkMetric = v; werkHoverModel = null; drawGroup2(Date.now(), false); place();
      }));
      if (werkTab === "tab1" && sc.hasLiveBalance) {
        subCtrls.appendChild(buildWerkSeg("up-w-axis-seg", "up-w-as-opt", t("werkAxisLabel"), [["dyn", "werkAxisDyn"], ["zero", "werkAxisZero"]], werkAxis, "data-wa", function (v) {
          if (werkAxis === v) return; werkAxis = v; drawGroup2(Date.now(), false); place();
        }));
      }
      ctrl.appendChild(subCtrls);
      topCard.appendChild(ctrl);

      // 2. Balance Progress Strip + Werk OpenAI SIWC Badge (folded inside .up-w-top)
      var showBalBar = sc.hasLiveBalance && sc.totalCredits > 0;
      var showOaiStrip = !!(sc.oai && sc.hasOpenRouter);
      var bindOaiTip = function (targetEl) {
        var oaiTip = el("div", "up-w-tip"); oaiTip.hidden = true; root.appendChild(oaiTip);
        targetEl.addEventListener("pointerenter", function (ev) {
          var rows = sc.oai.models.map(function (m) { return { l: m[0], v: werkTok(m[1]) + (m[2] > 0 ? " \u00b7 \u2248" + werkUsd(m[2]) : "") }; });
          fillWerkTip(oaiTip, t("werkOaiTipTitle"), rows, sc.oai.paused ? t("werkOaiTipPaused") : t("werkOaiTipOk"));
          var rr = root.getBoundingClientRect ? root.getBoundingClientRect() : null;
          var cw = (rr && rr.width) || root.clientWidth || 320, ch = (rr && rr.height) || root.clientHeight || 260;
          positionWerkTip(oaiTip, cw, ch, (ev && rr && rr.width) ? (ev.clientX - rr.left) : cw - 40, (ev && rr && rr.height) ? (ev.clientY - rr.top) : 96);
        });
        targetEl.addEventListener("pointerleave", function () { oaiTip.hidden = true; });
      };
      if (!sc.hasOpenRouter && sc.oai) bindOaiTip(kpi);
      if (showBalBar || showOaiStrip) {
        var bstrip = el("div", "up-w-bstrip");
        if (showBalBar) {
          var bb = el("div", "up-w-bbal"), bt = el("div", "up-w-bbal-t" + (sc.tone !== "ok" ? " " + sc.tone : ""));
          bt.appendChild(el("span", sc.tone !== "ok" ? sc.tone : "", t("werkBalOf", werkUsd(sc.totalCredits), werkPct(sc.balance / sc.totalCredits, 1))));
          var track = el("div", "up-w-btrack" + (sc.tone !== "ok" ? " " + sc.tone : "")), fill = el("i");
          fill.style.width = Math.max(2, Math.min(100, (sc.balance / sc.totalCredits) * 100)).toFixed(1) + "%";
          track.appendChild(fill); bb.appendChild(bt); bb.appendChild(track); bstrip.appendChild(bb);
        }
        if (showOaiStrip) {
          var oNode = el("div", "up-w-estrip" + (sc.oai.paused ? " paused" : "")), woTag = el("span", "up-w-hb", "WO");
          woTag.setAttribute("data-k", "wo");
          oNode.appendChild(woTag);
          oNode.appendChild(el("span", "nm", t("werkOpenai")));
          oNode.appendChild(el("span", "up-pill sm dot " + (sc.oai.paused ? "warn" : "ok"), sc.oai.paused ? t("planPaused") : t("werkOaiIntegrated")));
          oNode.appendChild(el("span", "tk", "\u00b7 " + werkTok(sc.oai.tokens) + " " + t("keyTok")));
          bindOaiTip(oNode);
          bstrip.appendChild(oNode);
        }
        topCard.appendChild(bstrip);
      }
      root.appendChild(topCard);

      // 3. Tab Page Content
      var vals = sc.models.map(function (_, i) { return werkMetric === "cost" ? sc.mcost[i] : sc.mtok[i]; }), totVals = werkSum(vals);
      if (werkTab === "tab1") {
        var grid = el("div", "up-w-bgrid"), leftPanel = el("div", "up-w-cpanel"), leftTip = el("div", "up-w-tip");
        leftTip.hidden = true;
        var lh = el("div", "up-w-cp-h"), keysWrap = el("div", "up-w-keys");
        lh.appendChild(el("span", "up-w-cp-t", t("werkT1Title")));
        lh.appendChild(el("span", "up-w-cp-s", t("werkT1Sub")));
        lh.appendChild(el("span", "up-rsp"));
        var k1 = el("span"), kb = el("i", "up-w-kbar"); kb.style.background = "var(--m0)";
        k1.appendChild(kb); k1.appendChild(doc.createTextNode ? doc.createTextNode(t("werkT1KeyBar")) : el("span", "", t("werkT1KeyBar")));
        keysWrap.appendChild(k1);
        if (sc.hasLiveBalance) {
          var k2 = el("span"), kl = el("i", "up-w-kline"); kl.style.background = werkCurveColor(sc);
          k2.appendChild(kl); k2.appendChild(doc.createTextNode ? doc.createTextNode(t("werkT1KeyLine")) : el("span", "", t("werkT1KeyLine")));
          keysWrap.appendChild(k2);
        }
        lh.appendChild(keysWrap);
        var leftBody = el("div", "up-w-cp-body");
        leftPanel.appendChild(lh); leftPanel.appendChild(leftBody); leftPanel.appendChild(leftTip);

        var rightPanel = el("div", "up-w-cpanel"), rightTip = el("div", "up-w-tip"), rh = el("div", "up-w-cp-h"), dwrap = el("div", "up-w-bdon");
        rightTip.hidden = true;
        rh.appendChild(el("span", "up-w-cp-t", t("werkDonutTitle")));
        rh.appendChild(el("span", "up-w-cp-s", t("werkDonutHint")));
        rightPanel.appendChild(rh);
        var legRows = [], donut = null;
        if (sc.models.length > 0 && totVals > 0) {
          donut = buildWerkDonut(sc, vals, rightTip, rightPanel,
            function (idx) { werkHoverModel = idx; if (syncHiFn) syncHiFn(); },
            function (idx) { werkPinModel = werkPinModel === idx ? null : idx; if (syncHiFn) syncHiFn(); }
          );
          dwrap.appendChild(donut.svg);
          var lg = el("div", "up-w-lg");
          sc.order.forEach(function (i) {
            var r = el("button", "up-w-lr"); r.type = "button"; r.setAttribute("data-m", i);
            var dot = el("i", "up-w-mdot"); dot.style.background = "var(--" + sc.models[i].k + ")";
            r.appendChild(dot); r.appendChild(el("span", "n", sc.models[i].short));
            r.appendChild(el("span", "v", werkMetric === "cost" ? werkUsd(vals[i]) : werkTok(vals[i])));
            r.appendChild(el("span", "p", werkPct(totVals > 0 ? vals[i] / totVals : 0)));
            r.addEventListener("pointerenter", function () { werkHoverModel = i; if (syncHiFn) syncHiFn(); });
            r.addEventListener("pointerleave", function () { werkHoverModel = null; if (syncHiFn) syncHiFn(); });
            r.addEventListener("click", function (ev) { if (ev && ev.stopPropagation) ev.stopPropagation(); werkPinModel = werkPinModel === i ? null : i; if (syncHiFn) syncHiFn(); });
            lg.appendChild(r); legRows.push({ i: i, el: r });
          });
          dwrap.appendChild(lg);
        } else {
          dwrap.appendChild(el("div", "up-w-empty", t("werkNoSpend")));
        }
        rightPanel.appendChild(dwrap); rightPanel.appendChild(rightTip);
        grid.appendChild(leftPanel); grid.appendChild(rightPanel); root.appendChild(grid);

        syncHiFn = function () {
          var k = effModel();
          if (donut) {
            donut.setHi(k);
            if (k === null) donut.center(t("werkDonutTotal"), werkMetric === "cost" ? werkUsd(sc.weeklyCost) : werkTok(sc.weeklyTok));
            else donut.center(sc.models[k].short, werkMetric === "cost" ? werkUsd(vals[k]) : werkTok(vals[k]));
          }
          legRows.forEach(function (r) { toggleCls(r.el, "is-hi", k === r.i); toggleCls(r.el, "is-pin", werkPinModel === r.i); toggleCls(r.el, "is-dim", k !== null && k !== r.i); });
          if (activeChart) activeChart.applyModelHi(k);
        };
        var paintTab1 = function () { activeChart = renderWerkTab1Chart(leftBody, leftPanel, leftTip, sc); syncHiFn(); };
        if (deferCharts) werkPendingDraw = paintTab1;
        else { g.appendChild(root); paintTab1(); }
      } else {
        var panel = el("div", "up-w-cpanel"), pTip = el("div", "up-w-tip"), ph = el("div", "up-w-cp-h"), pBody = el("div", "up-w-cp-body");
        pTip.hidden = true;
        ph.appendChild(el("span", "up-w-cp-t", t("werkT2Title")));
        ph.appendChild(el("span", "up-w-cp-s", t("werkT2Sub")));
        panel.appendChild(ph); panel.appendChild(pBody);
        var chips = [];
        if (sc.models.length > 0 && totVals > 0) {
          var chipWrap = el("div", "up-w-fchips");
          sc.order.forEach(function (i) {
            var c = el("button", "up-w-fchip"); c.type = "button"; c.setAttribute("data-m", i); c.setAttribute("aria-pressed", String(werkPinModel === i));
            var dot = el("i", "up-w-mdot"); dot.style.background = "var(--" + sc.models[i].k + ")";
            c.appendChild(dot); c.appendChild(el("span", "n", sc.models[i].short));
            c.appendChild(el("span", "v", werkMetric === "cost" ? werkUsd(vals[i]) : werkTok(vals[i])));
            c.appendChild(el("span", "pct", werkPct(totVals > 0 ? vals[i] / totVals : 0)));
            c.title = t("werkChipHint", sc.models[i].name);
            c.addEventListener("pointerenter", function () { werkHoverModel = i; if (syncHiFn) syncHiFn(); });
            c.addEventListener("pointerleave", function () { werkHoverModel = null; if (syncHiFn) syncHiFn(); });
            c.addEventListener("click", function (ev) { if (ev && ev.stopPropagation) ev.stopPropagation(); werkPinModel = werkPinModel === i ? null : i; if (syncHiFn) syncHiFn(); });
            chipWrap.appendChild(c); chips.push({ i: i, el: c });
          });
          panel.appendChild(chipWrap);
        }
        panel.appendChild(pTip); root.appendChild(panel);

        syncHiFn = function () {
          var k = effModel();
          chips.forEach(function (c) { toggleCls(c.el, "is-hi", k === c.i); toggleCls(c.el, "is-dim", k !== null && k !== c.i); c.el.setAttribute("aria-pressed", String(werkPinModel === c.i)); });
          if (activeChart) activeChart.applyModelHi(k);
        };
        var paintTab2 = function () { activeChart = renderWerkTab2Chart(pBody, panel, pTip, sc); syncHiFn(); };
        if (deferCharts) werkPendingDraw = paintTab2;
        else { g.appendChild(root); paintTab2(); }
      }

      // 4. Bottom Footer
      var foot = el("div", "up-w-foot"), kbBtn = el("button", "up-w-ghost", t("werkManageKey"));
      kbBtn.type = "button";
      kbBtn.addEventListener("click", function (ev) { if (ev && ev.stopPropagation) ev.stopPropagation(); openAccountSettings(kbBtn); });
      foot.appendChild(el("span", "", t("werkFootSummary")));
      foot.appendChild(el("span", "up-rsp"));
      foot.appendChild(kbBtn);
      root.appendChild(foot);
      if (!root.parentNode) g.appendChild(root);
    }
