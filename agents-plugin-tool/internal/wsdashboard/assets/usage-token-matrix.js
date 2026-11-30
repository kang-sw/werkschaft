    // Token Usage Matrix (5-harness 7D weekly + 3H rotating chart + per-model breakdown).
    // Lives inside the WsUsage.mount closure so it shares i18n, DOM helpers, and
    // Werk tooltip utilities without leaking globals or extra network requests.

    var TM_HARNESSES = [
      { id: "claude", badge: "Cl", label: "Claude", title: "claude" },
      { id: "codex",  badge: "Co", label: "Codex",  title: "codex" },
      { id: "agy",    badge: "Ag", label: "AgY",    title: "agy" },
      { id: "werk",   badge: "Wk", label: "Werk",   title: "werk" },
      { id: "pi-rpc", badge: "Pi", label: "Pi",     title: "pi-rpc" }
    ];
    var TM_STACK_KEYS = [
      { key: "cacheRead",  color: "tm-cr",  i18n: "tmColCacheRead" },
      { key: "cacheWrite", color: "tm-cw",  i18n: "tmColCacheWrite" },
      { key: "input",      color: "tm-in",  i18n: "tmColInput" },
      { key: "output",     color: "tm-out", i18n: "tmColOutput" }
    ];

    var tmHarness = "all";
    var tmPeriodMode = "7d";     // "7d" | "3h"
    var tmWeekSelection = "4";   // "0".."4" or "all35d"
    var tmPendingDraw = null;
    var tmSvgCache = null;
    var tmHoverRaf = null;
    var tmPendingPointer = null;

    function cancelTmRaf() {
      if (tmHoverRaf !== null && typeof window.cancelAnimationFrame === "function") {
        window.cancelAnimationFrame(tmHoverRaf);
      }
      tmHoverRaf = null;
      tmPendingPointer = null;
    }

    function tmSumTotals(tot) {
      if (!tot) return 0;
      return (Number(tot.input) || 0) + (Number(tot.output) || 0) + (Number(tot.cacheRead) || 0) + (Number(tot.cacheWrite) || 0);
    }

    function tmBlankTotals() {
      return { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, turns: 0 };
    }

    function tmAddTotals(dst, src) {
      if (!src) return;
      dst.input += Number(src.input) || 0;
      dst.output += Number(src.output) || 0;
      dst.cacheRead += Number(src.cacheRead) || 0;
      dst.cacheWrite += Number(src.cacheWrite) || 0;
      dst.turns += Number(src.turns) || 0;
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
      return Math.round((cr / denom) * 100);
    }

    function hasTokenMatrixData() {
      var tm = data && data.tokenMatrix;
      if (!tm || !tm.harnesses) return false;
      for (var i = 0; i < TM_HARNESSES.length; i++) {
        var hv = tm.harnesses[TM_HARNESSES[i].id];
        if (!hv) continue;
        if (tmSumTotals(hv.totals35d) > 0 || tmSumTotals(hv.totals7d) > 0) return true;
        if (Array.isArray(hv.buckets3h) && hv.buckets3h.length > 0) return true;
      }
      return false;
    }

    function tmUtcShortDate(ms) {
      var d = new Date(ms);
      return (d.getUTCMonth() + 1) + "/" + d.getUTCDate();
    }

    function tmUtcTimeRange(startMs, endMs) {
      var a = new Date(startMs), b = new Date(endMs);
      function pad2(x) { return x < 10 ? "0" + x : String(x); }
      var ds = (a.getUTCMonth() + 1) + "/" + a.getUTCDate();
      var ts = pad2(a.getUTCHours()) + ":" + pad2(a.getUTCMinutes());
      var te = pad2(b.getUTCHours()) + ":" + pad2(b.getUTCMinutes());
      return ds + " " + ts + "–" + te + " UTC";
    }

    function tmResetTimeLabel(resetsAtMs) {
      if (!resetsAtMs || resetsAtMs <= 0) return "";
      try {
        var d = new Date(resetsAtMs);
        return (d.getUTCMonth() + 1) + "/" + d.getUTCDate() + " " +
          String(d.getUTCHours()).padStart(2, "0") + ":" + String(d.getUTCMinutes()).padStart(2, "0") + " UTC";
      } catch (_) {
        return "";
      }
    }

    function tmSortModels(modelMap) {
      var rows = [];
      for (var k in modelMap) {
        if (!Object.prototype.hasOwnProperty.call(modelMap, k)) continue;
        var m = modelMap[k];
        var tot = tmSumTotals(m);
        if (tot <= 0 && !m.turns) continue;
        rows.push({
          model: k,
          displayModel: werkPrettyModel(k),
          input: m.input,
          output: m.output,
          cacheRead: m.cacheRead,
          cacheWrite: m.cacheWrite,
          turns: m.turns,
          total: tot
        });
      }
      rows.sort(function (a, b) {
        if (b.total !== a.total) return b.total - a.total;
        return a.model < b.model ? -1 : (a.model > b.model ? 1 : 0);
      });
      return rows;
    }

    function tmMergeModelRows(modelMap, rows) {
      if (!Array.isArray(rows)) return;
      for (var i = 0; i < rows.length; i++) {
        var r = rows[i];
        if (!r || !r.model) continue;
        if (!modelMap[r.model]) modelMap[r.model] = tmBlankTotals();
        tmAddTotals(modelMap[r.model], r);
      }
    }

    function buildTokenMatrixViewModel(tm, harnessFilter, modeFilter, weekSel, now) {
      if (!tm || !tm.harnesses) return null;
      var activeIds = harnessFilter === "all"
        ? TM_HARNESSES.map(function (h) { return h.id; })
        : [harnessFilter];

      var harnessStats = {};
      var anchorsSeen = {};
      var singleResetAt = 0;
      for (var hi = 0; hi < TM_HARNESSES.length; hi++) {
        var hId = TM_HARNESSES[hi].id;
        var hvMeta = tm.harnesses[hId];
        var hTot = hvMeta ? tmSumTotals(hvMeta.totals35d) || tmSumTotals(hvMeta.totals7d) : 0;
        var hHas3h = !!(hvMeta && Array.isArray(hvMeta.buckets3h) && hvMeta.buckets3h.length > 0);
        harnessStats[hId] = { hasData: hTot > 0 || hHas3h, total35d: hTot };
      }

      var weeklyCount = Number(tm.weeklyCount) || 5;
      var weeks = [];
      for (var wi = 0; wi < weeklyCount; wi++) {
        weeks.push({
          index: wi,
          key: String(wi),
          startMs: 0,
          endMs: 0,
          current: wi === weeklyCount - 1,
          totals: tmBlankTotals(),
          modelMap: Object.create(null)
        });
      }

      var bMs = Number(tm.bucket3hMs) || 10800000;
      var end3h = Number(tm.window3hEnd) || (Math.floor((now || Date.now()) / bMs) + 1) * bMs;
      var start3h = end3h - 56 * bMs;
      var slots3h = [];
      for (var bi = 0; bi < 56; bi++) {
        slots3h.push({
          index: bi,
          startMs: start3h + bi * bMs,
          endMs: start3h + (bi + 1) * bMs,
          totals: tmBlankTotals(),
          modelMap: Object.create(null)
        });
      }

      var totals35d = tmBlankTotals();
      var models35dMap = Object.create(null);
      var totals3h = tmBlankTotals();
      var models3hMap = Object.create(null);
      var any3hModelsFromBuckets = false;

      for (var ai = 0; ai < activeIds.length; ai++) {
        var id = activeIds[ai];
        var hv = tm.harnesses[id];
        if (!hv) continue;
        if (tmSumTotals(hv.totals35d) > 0 || tmSumTotals(hv.totals7d) > 0 || (Array.isArray(hv.buckets3h) && hv.buckets3h.length > 0)) {
          if (hv.resetAnchor) anchorsSeen[hv.resetAnchor] = true;
        }
        if (activeIds.length === 1 && hv.resetsAt) singleResetAt = Number(hv.resetsAt) || 0;

        tmAddTotals(totals35d, hv.totals35d);
        tmMergeModelRows(models35dMap, hv.models35d);

        var hWeeks = Array.isArray(hv.weeklyWindows) ? hv.weeklyWindows : [];
        for (var w = 0; w < weeklyCount; w++) {
          var hw = hWeeks[w];
          if (!hw) continue;
          var dstW = weeks[w];
          if (hw.startMs && (!dstW.startMs || hw.startMs < dstW.startMs)) dstW.startMs = hw.startMs;
          if (hw.endMs && hw.endMs > dstW.endMs) dstW.endMs = hw.endMs;
          if (hw.current) dstW.current = true;
          tmAddTotals(dstW.totals, hw.totals);
          tmMergeModelRows(dstW.modelMap, hw.models);
        }

        var hBuckets = Array.isArray(hv.buckets3h) ? hv.buckets3h : [];
        for (var k = 0; k < hBuckets.length; k++) {
          var b = hBuckets[k];
          if (!b) continue;
          var idx = Math.floor(((Number(b.bucketStart) || 0) - start3h) / bMs);
          if (idx < 0 || idx >= 56) continue;
          tmAddTotals(slots3h[idx].totals, b.totals);
          tmAddTotals(totals3h, b.totals);
          if (Array.isArray(b.models) && b.models.length > 0) {
            any3hModelsFromBuckets = true;
            tmMergeModelRows(slots3h[idx].modelMap, b.models);
            tmMergeModelRows(models3hMap, b.models);
          }
        }
        if (!any3hModelsFromBuckets && Array.isArray(hv.models7d)) {
          tmMergeModelRows(models3hMap, hv.models7d);
        }
      }

      var maxWeekTotal = 0;
      for (var mi = 0; mi < weeks.length; mi++) {
        var wt = tmSumTotals(weeks[mi].totals);
        if (wt > maxWeekTotal) maxWeekTotal = wt;
      }

      var max3hTotal = 0;
      for (var si = 0; si < slots3h.length; si++) {
        var st = tmSumTotals(slots3h[si].totals);
        if (st > max3hTotal) max3hTotal = st;
      }

      var anchorKeys = Object.keys(anchorsSeen);
      var anchorKind = anchorKeys.length > 1 ? "mixed" : (anchorKeys[0] || "utc_week");

      var selectedTotals, selectedModelMap;
      if (modeFilter === "3h") {
        selectedTotals = totals3h;
        selectedModelMap = models3hMap;
      } else if (weekSel === "all35d") {
        selectedTotals = totals35d;
        selectedModelMap = models35dMap;
      } else {
        var wIdx = parseInt(weekSel, 10);
        if (isNaN(wIdx) || wIdx < 0 || wIdx >= weeks.length) wIdx = Math.max(0, weeks.length - 1);
        selectedTotals = weeks[wIdx] ? weeks[wIdx].totals : tmBlankTotals();
        selectedModelMap = weeks[wIdx] ? weeks[wIdx].modelMap : Object.create(null);
      }

      return {
        harnessStats: harnessStats,
        anchorKind: anchorKind,
        resetsAt: singleResetAt,
        weeks: weeks,
        maxWeekTotal: maxWeekTotal,
        totals35d: totals35d,
        slots3h: slots3h,
        start3h: start3h,
        end3h: end3h,
        bMs: bMs,
        max3hTotal: max3hTotal,
        selectedTotals: selectedTotals,
        selectedTotalSum: tmSumTotals(selectedTotals),
        modelRows: tmSortModels(selectedModelMap)
      };
    }

    function drawTm3hSvg(stageEl, tipEl, vmModel) {
      cancelTmRaf();
      tmSvgCache = null;
      stageEl.textContent = "";
      if (tipEl) {
        tipEl.hidden = true;
        stageEl.appendChild(tipEl);
      }

      var boxW = Math.max(300, Math.round(stageEl.clientWidth || 620));
      var svgH = 128;
      var L = 42, R = 8, T = 10, B = 20;
      var plotW = Math.max(180, boxW - L - R);
      var yb = svgH - B;
      var plotH = Math.max(24, yb - T);

      var svg = svgNode("svg", {
        "class": "up-tm-svg",
        viewBox: "0 0 " + boxW + " " + svgH,
        width: boxW,
        height: svgH,
        role: "img",
        "aria-label": t("tm3hSub")
      });

      var maxTot = Math.max(1, vmModel.max3hTotal || 0);
      // Clean 3-gridline scale: 0, 50%, 100% (plus 25/75 subtle if tall enough)
      var ticks = [0, maxTot * 0.5, maxTot];
      for (var gi = 0; gi < ticks.length; gi++) {
        var tv = ticks[gi];
        var gy = yb - (tv / maxTot) * plotH;
        svg.appendChild(svgNode("line", {
          "class": gi === 0 ? "up-tm-gl base" : "up-tm-gl",
          x1: L, x2: L + plotW, y1: gy.toFixed(1), y2: gy.toFixed(1)
        }));
        var lbl = svgNode("text", {
          "class": "up-tm-yl",
          x: L - 6,
          y: (gy + 3).toFixed(1),
          "text-anchor": "end"
        });
        lbl.textContent = formatMatrixTokens(tv);
        svg.appendChild(lbl);
      }

      // Day dividers along UTC midnight boundaries + X axis labels
      var slots = vmModel.slots3h;
      var slotW = plotW / 56;
      var lastLblX = -Infinity;
      for (var s = 0; s < slots.length; s++) {
        var sd = new Date(slots[s].startMs);
        if (sd.getUTCHours() === 0) {
          var dx = L + s * slotW;
          svg.appendChild(svgNode("line", {
            "class": "up-tm-dayline",
            x1: dx.toFixed(1), x2: dx.toFixed(1),
            y1: T, y2: yb + 3
          }));
          if (dx - lastLblX >= 36 && dx + 18 <= L + plotW + 4) {
            var xlbl = svgNode("text", {
              "class": "up-tm-xl",
              x: (dx + 2).toFixed(1),
              y: svgH - 5
            });
            xlbl.textContent = tmUtcShortDate(slots[s].startMs);
            svg.appendChild(xlbl);
            lastLblX = dx;
          }
        }
      }

      // 56 stacked bars
      var barW = Math.max(1.5, slotW - 1.5);
      for (var bi = 0; bi < slots.length; bi++) {
        var sl = slots[bi];
        var tot = tmSumTotals(sl.totals);
        if (tot <= 0) continue;
        var bx = L + bi * slotW + 0.75;
        var curY = yb;
        for (var sk = 0; sk < TM_STACK_KEYS.length; sk++) {
          var kDef = TM_STACK_KEYS[sk];
          var val = Number(sl.totals[kDef.key]) || 0;
          if (val <= 0) continue;
          var segH = (val / maxTot) * plotH;
          if (segH < 1) segH = 1;
          var topY = Math.max(T, curY - segH);
          var actualH = Math.max(0.8, curY - topY);
          svg.appendChild(svgNode("rect", {
            "class": "up-tm-bar",
            x: bx.toFixed(1),
            y: topY.toFixed(1),
            width: barW.toFixed(1),
            height: actualH.toFixed(1),
            rx: 1,
            fill: "var(--" + kDef.color + ")"
          }));
          curY = topY;
        }
      }

      // Scoped hover highlight column (never triggers SVG rebuild)
      var hoverCol = svgNode("rect", {
        "class": "up-tm-cursor",
        x: L,
        y: T,
        width: slotW.toFixed(1),
        height: plotH,
        visibility: "hidden"
      });
      hoverCol.style.display = "none";
      svg.appendChild(hoverCol);

      // Transparent pointer overlay
      var hitRect = svgNode("rect", {
        "class": "up-tm-hit",
        x: L,
        y: T,
        width: plotW,
        height: plotH,
        fill: "transparent"
      });
      svg.appendChild(hitRect);
      stageEl.appendChild(svg);

      tmSvgCache = {
        svg: svg,
        stageEl: stageEl,
        tipEl: tipEl,
        hoverCol: hoverCol,
        L: L,
        T: T,
        plotW: plotW,
        plotH: plotH,
        boxW: boxW,
        svgH: svgH,
        slotW: slotW,
        slots: slots
      };

      function showHoverAt(clientX, clientY) {
        if (!tmSvgCache || !tmSvgCache.slots) return;
        var c = tmSvgCache;
        var rect = (typeof c.svg.getBoundingClientRect === "function")
          ? c.svg.getBoundingClientRect()
          : { left: 0, top: 0, width: c.boxW, height: c.svgH };
        var scaleX = rect.width > 0 ? (c.boxW / rect.width) : 1;
        var px = (clientX - rect.left) * scaleX;
        var idx = Math.floor((px - c.L) / c.slotW);
        if (idx < 0 || idx >= c.slots.length) {
          hideHover();
          return;
        }
        var sl = c.slots[idx];
        var hx = c.L + idx * c.slotW;
        c.hoverCol.setAttribute("x", hx.toFixed(1));
        c.hoverCol.setAttribute("visibility", "visible");
        c.hoverCol.style.display = "";

        var tot = tmSumTotals(sl.totals);
        var hit = tmCacheHitPercent(sl.totals);
        var rows = [];
        for (var i = 0; i < TM_STACK_KEYS.length; i++) {
          var sk = TM_STACK_KEYS[i];
          var val = Number(sl.totals[sk.key]) || 0;
          rows.push({ mk: sk.color, l: t(sk.i18n), v: formatMatrixTokens(val) });
        }
        rows.push({ div: true });
        rows.push({ l: t("tmColTotal"), v: formatMatrixTokens(tot) });
        var footParts = [];
        if (sl.totals.turns > 0) footParts.push(t("tmTurns", tmExactTitle(sl.totals.turns)));
        if (hit !== null) footParts.push(t("tmCacheHit", hit));
        var anchorX = (hx + c.slotW / 2) / scaleX;
        var anchorY = clientY ? (clientY - rect.top) : (c.T + c.plotH * 0.4);
        fillWerkTip(c.tipEl, tmUtcTimeRange(sl.startMs, sl.endMs), rows, footParts.join(" · "));
        positionWerkTip(c.tipEl, rect.width || c.boxW, rect.height || c.svgH, anchorX, anchorY);
      }

      function hideHover() {
        cancelTmRaf();
        if (!tmSvgCache) return;
        tmSvgCache.hoverCol.setAttribute("visibility", "hidden");
        tmSvgCache.hoverCol.style.display = "none";
        if (tmSvgCache.tipEl) tmSvgCache.tipEl.hidden = true;
      }

      function scheduleHover(ev) {
        if (!ev) return;
        tmPendingPointer = { x: Number(ev.clientX) || 0, y: Number(ev.clientY) || 0 };
        if (typeof window.requestAnimationFrame !== "function") {
          showHoverAt(tmPendingPointer.x, tmPendingPointer.y);
          return;
        }
        if (tmHoverRaf !== null) return;
        tmHoverRaf = window.requestAnimationFrame(function () {
          tmHoverRaf = null;
          if (tmPendingPointer) showHoverAt(tmPendingPointer.x, tmPendingPointer.y);
        });
      }

      hitRect.addEventListener("pointerenter", scheduleHover);
      hitRect.addEventListener("pointermove", scheduleHover);
      hitRect.addEventListener("pointerleave", hideHover);
    }

    function drawTokenMatrix(now, deferCharts) {
      if (!popover) return;
      var hostEl = popover.querySelector(".up-tm");
      if (!hostEl) return;
      cancelTmRaf();
      tmPendingDraw = null;
      hostEl.textContent = "";

      var tm = data && data.tokenMatrix;
      var hasAny = hasTokenMatrixData();
      var vmModel = hasAny ? buildTokenMatrixViewModel(tm, tmHarness, tmPeriodMode, tmWeekSelection, now) : null;

      // Section card header + period toggle (7D Weekly default vs 3H Rolling)
      var head = el("div", "up-tm-hd");
      var headLeft = el("div", "up-tm-hd-l");
      headLeft.appendChild(el("span", "up-tm-title", t("tmTitle")));
      headLeft.appendChild(el("span", "up-tm-sub dim", t("tmSub")));
      head.appendChild(headLeft);

      if (hasAny) {
        var modeSeg = el("div", "up-tm-mode");
        modeSeg.setAttribute("role", "tablist");
        modeSeg.setAttribute("aria-label", t("tmTitle"));
        var modes = [
          { id: "7d", key: "tmMode7d" },
          { id: "3h", key: "tmMode3h" }
        ];
        for (var mi = 0; mi < modes.length; mi++) {
          (function (mDef) {
            var activeMode = tmPeriodMode === mDef.id;
            var btn = el("button", "up-tm-mbtn" + (activeMode ? " on" : ""), t(mDef.key));
            btn.type = "button";
            btn.setAttribute("role", "tab");
            btn.setAttribute("data-tm-mode", mDef.id);
            btn.setAttribute("aria-selected", activeMode ? "true" : "false");
            btn.addEventListener("click", function (ev) {
              if (ev && ev.stopPropagation) ev.stopPropagation();
              if (tmPeriodMode === mDef.id) return;
              tmPeriodMode = mDef.id;
              drawTokenMatrix(Date.now(), false);
              place();
            });
            modeSeg.appendChild(btn);
          })(modes[mi]);
        }
        head.appendChild(modeSeg);
      }
      hostEl.appendChild(head);

      // 5-Harness selector pills (All + Claude, Codex, AgY, Werk, Pi)
      var pills = el("div", "up-tm-hpills");
      pills.setAttribute("role", "tablist");
      pills.setAttribute("aria-label", t("tmTitle"));
      (function () {
        var isAllOn = tmHarness === "all";
        var allBtn = el("button", "up-tm-hpill" + (isAllOn ? " on" : "") + (!hasAny ? " empty" : ""), t("tmHarnessAll"));
        allBtn.type = "button";
        allBtn.setAttribute("role", "tab");
        allBtn.setAttribute("data-tm-harness", "all");
        allBtn.setAttribute("aria-selected", isAllOn ? "true" : "false");
        allBtn.addEventListener("click", function (ev) {
          if (ev && ev.stopPropagation) ev.stopPropagation();
          if (tmHarness === "all") return;
          tmHarness = "all";
          drawTokenMatrix(Date.now(), false);
          place();
        });
        pills.appendChild(allBtn);
      })();

      for (var hi = 0; hi < TM_HARNESSES.length; hi++) {
        (function (hDef) {
          var stat = vmModel && vmModel.harnessStats ? vmModel.harnessStats[hDef.id] : null;
          var hasH = !!(stat && stat.hasData);
          var isOn = tmHarness === hDef.id;
          var pill = el("button", "up-tm-hpill" + (isOn ? " on" : "") + (!hasH ? " empty" : ""));
          pill.type = "button";
          pill.setAttribute("role", "tab");
          pill.setAttribute("data-tm-harness", hDef.id);
          pill.setAttribute("aria-selected", isOn ? "true" : "false");
          pill.setAttribute("title", hDef.title + (hasH ? (" · " + formatMatrixTokens(stat.total35d)) : ""));
          var badge = el("span", "up-hb sm", hDef.badge);
          badge.setAttribute("data-k", hDef.id);
          pill.appendChild(badge);
          pill.appendChild(el("span", "up-tm-hname", hDef.label));
          if (hasH) {
            pill.appendChild(el("span", "up-tm-hdot"));
          }
          pill.addEventListener("click", function (ev) {
            if (ev && ev.stopPropagation) ev.stopPropagation();
            if (tmHarness === hDef.id) return;
            tmHarness = hDef.id;
            drawTokenMatrix(Date.now(), false);
            place();
          });
          pills.appendChild(pill);
        })(TM_HARNESSES[hi]);
      }
      hostEl.appendChild(pills);

      if (!hasAny || !vmModel) {
        hostEl.appendChild(el("div", "up-tm-empty dim", t("tmEmpty")));
        return;
      }

      // Legend + meta strip (Anchor note in 7D / bucket info in 3H)
      var metaBar = el("div", "up-tm-meta");
      var legend = el("div", "up-tm-legend");
      for (var li = 0; li < TM_STACK_KEYS.length; li++) {
        var lDef = TM_STACK_KEYS[li];
        var item = el("span", "up-tm-leg");
        var dot = el("i", "up-tm-dot");
        dot.style.background = "var(--" + lDef.color + ")";
        item.appendChild(dot);
        item.appendChild(doc.createTextNode(t(lDef.i18n)));
        legend.appendChild(item);
      }
      metaBar.appendChild(legend);

      var noteParts = [];
      if (tmPeriodMode === "7d") {
        var anchorText = vmModel.anchorKind === "seven_day"
          ? t("tmAnchorSevenDay")
          : (vmModel.anchorKind === "mixed" ? t("tmAnchorMixed") : t("tmAnchorUtcWeek"));
        noteParts.push(anchorText);
        if (vmModel.resetsAt > 0 && vmModel.anchorKind === "seven_day") {
          noteParts.push(t("tmResetsAt", tmResetTimeLabel(vmModel.resetsAt)));
        }
      } else {
        noteParts.push(t("tm3hSub"));
      }
      metaBar.appendChild(el("span", "up-tm-anchor dim", noteParts.join(" · ")));
      hostEl.appendChild(metaBar);

      if (tmPeriodMode === "7d") {
        // 5-Week visual stacked strip + "All 35d" selector
        var strip = el("div", "up-tm-wstrip");
        var maxW = Math.max(1, vmModel.maxWeekTotal || 0);
        for (var wi = 0; wi < vmModel.weeks.length; wi++) {
          (function (wItem) {
            var wTot = tmSumTotals(wItem.totals);
            var isSel = tmWeekSelection === wItem.key;
            var card = el("button", "up-tm-wcard" + (isSel ? " on" : "") + (wItem.current ? " cur" : ""));
            card.type = "button";
            card.setAttribute("data-tm-week", wItem.key);
            card.setAttribute("aria-pressed", isSel ? "true" : "false");

            var rangeTxt = wItem.startMs > 0
              ? (tmUtcShortDate(wItem.startMs) + "–" + tmUtcShortDate(Math.max(wItem.startMs, wItem.endMs - 1)))
              : ("W" + (wItem.index + 1));
            var barWrap = el("div", "up-tm-wbar");
            if (wTot > 0) {
              var barH = Math.max(10, Math.round((wTot / maxW) * 100));
              var fill = el("div", "up-tm-wfill");
              fill.style.height = barH + "%";
              for (var si = 0; si < TM_STACK_KEYS.length; si++) {
                var sk = TM_STACK_KEYS[si];
                var sv = Number(wItem.totals[sk.key]) || 0;
                if (sv <= 0) continue;
                var seg = el("span", "up-tm-wseg");
                seg.style.flexGrow = String(sv);
                seg.style.background = "var(--" + sk.color + ")";
                fill.appendChild(seg);
              }
              barWrap.appendChild(fill);
            }
            card.appendChild(barWrap);
            card.appendChild(el("span", "up-tm-wval", formatMatrixTokens(wTot)));
            card.appendChild(el("span", "up-tm-wlbl" + (wItem.current ? " cur" : ""), wItem.current ? t("tmWeekCurrent") : rangeTxt));
            card.setAttribute("title", (wItem.current ? t("tmWeekCurrent") + " · " : "") + rangeTxt + " · " + tmExactTitle(wTot));
            card.addEventListener("click", function (ev) {
              if (ev && ev.stopPropagation) ev.stopPropagation();
              tmWeekSelection = wItem.key;
              drawTokenMatrix(Date.now(), false);
              place();
            });
            strip.appendChild(card);
          })(vmModel.weeks[wi]);
        }

        // All 35d summary selector tile
        (function () {
          var tot35 = tmSumTotals(vmModel.totals35d);
          var isSel35 = tmWeekSelection === "all35d";
          var card35 = el("button", "up-tm-wcard all35d" + (isSel35 ? " on" : ""));
          card35.type = "button";
          card35.setAttribute("data-tm-week", "all35d");
          card35.setAttribute("aria-pressed", isSel35 ? "true" : "false");
          card35.appendChild(el("span", "up-tm-w35badge", "35D"));
          card35.appendChild(el("span", "up-tm-wval", formatMatrixTokens(tot35)));
          card35.appendChild(el("span", "up-tm-wlbl", t("tmWeek35d")));
          card35.setAttribute("title", t("tmWeek35d") + " · " + tmExactTitle(tot35));
          card35.addEventListener("click", function (ev) {
            if (ev && ev.stopPropagation) ev.stopPropagation();
            tmWeekSelection = "all35d";
            drawTokenMatrix(Date.now(), false);
            place();
          });
          strip.appendChild(card35);
        })();
        hostEl.appendChild(strip);
      } else {
        // 3H Rotating 56-bucket chart stage + scoped tooltip
        var cpanel = el("div", "up-tm-cpanel");
        var stage = el("div", "up-tm-stage");
        var tip = el("div", "up-w-tip up-tm-tip");
        tip.hidden = true;
        stage.appendChild(tip);
        cpanel.appendChild(stage);
        hostEl.appendChild(cpanel);

        if (deferCharts) {
          tmPendingDraw = { stage: stage, tip: tip, vmModel: vmModel };
        } else {
          drawTm3hSvg(stage, tip, vmModel);
        }
      }

      // Per-Model 4-Column (+Total) Token Matrix Table
      if (vmModel.modelRows.length === 0) {
        hostEl.appendChild(el("div", "up-tm-empty dim", t("tmEmptyFilter")));
        return;
      }

      var tableWrap = el("div", "up-tm-table-wrap");
      var table = el("table", "up-tm-table");
      var thead = el("thead");
      var hrow = el("tr");
      var cols = [
        { cls: "m", key: "tmColModel" },
        { cls: "num", key: "tmColCacheRead", dot: "tm-cr" },
        { cls: "num", key: "tmColCacheWrite", dot: "tm-cw" },
        { cls: "num", key: "tmColInput", dot: "tm-in" },
        { cls: "num", key: "tmColOutput", dot: "tm-out" },
        { cls: "num tot", key: "tmColTotal" }
      ];
      for (var ci = 0; ci < cols.length; ci++) {
        var cDef = cols[ci];
        var th = el("th", cDef.cls);
        if (cDef.dot) {
          var thDot = el("i", "up-tm-dot");
          thDot.style.background = "var(--" + cDef.dot + ")";
          th.appendChild(thDot);
        }
        th.appendChild(el("span", null, t(cDef.key)));
        hrow.appendChild(th);
      }
      thead.appendChild(hrow);
      table.appendChild(thead);

      function buildNumCell(tag, cls, val) {
        var cell = el(tag, "num" + (cls ? " " + cls : "") + (val <= 0 ? " dim" : ""), formatMatrixTokens(val));
        cell.setAttribute("title", tmExactTitle(val));
        return cell;
      }

      var tbody = el("tbody");
      for (var ri = 0; ri < vmModel.modelRows.length; ri++) {
        var mr = vmModel.modelRows[ri];
        var tr = el("tr");
        var tdM = el("td", "m", mr.displayModel);
        tdM.setAttribute("title", mr.model);
        tr.appendChild(tdM);
        tr.appendChild(buildNumCell("td", "", mr.cacheRead));
        tr.appendChild(buildNumCell("td", "", mr.cacheWrite));
        tr.appendChild(buildNumCell("td", "", mr.input));
        tr.appendChild(buildNumCell("td", "", mr.output));
        tr.appendChild(buildNumCell("td", "tot", mr.total));
        tbody.appendChild(tr);
      }
      table.appendChild(tbody);

      var tfoot = el("tfoot");
      var frow = el("tr", "up-tm-total-row");
      var stTot = vmModel.selectedTotals;
      var fLabelTd = el("td", "m");
      fLabelTd.appendChild(el("span", "up-tm-tot-lbl", t("tmTotalRow")));
      var hitPct = tmCacheHitPercent(stTot);
      if (hitPct !== null) {
        fLabelTd.appendChild(el("span", "up-tm-hit-pill", t("tmCacheHit", hitPct)));
      }
      frow.appendChild(fLabelTd);
      frow.appendChild(buildNumCell("td", "", stTot.cacheRead));
      frow.appendChild(buildNumCell("td", "", stTot.cacheWrite));
      frow.appendChild(buildNumCell("td", "", stTot.input));
      frow.appendChild(buildNumCell("td", "", stTot.output));
      frow.appendChild(buildNumCell("td", "tot", vmModel.selectedTotalSum));
      tfoot.appendChild(frow);
      table.appendChild(tfoot);

      tableWrap.appendChild(table);
      hostEl.appendChild(tableWrap);
    }

    function flushTokenMatrixCharts() {
      if (tmPendingDraw) {
        var p = tmPendingDraw;
        tmPendingDraw = null;
        drawTm3hSvg(p.stage, p.tip, p.vmModel);
        return;
      }
      if (popover && tmPeriodMode === "3h" && hasTokenMatrixData()) {
        drawTokenMatrix(Date.now(), false);
      }
    }
