    // ---- Mode A: Normalized Progress % (x = window elapsed %, y = usage %) ----
    function drawModeA(kind, W, list, previewItems, now) {
      var H = 210, x0 = 30, x1 = W - 46, y0 = 14, y1 = H - 24;
      var isSevenDay = kind === "seven_day", axisDays = isSevenDay ? 8 : 1;
      var X = function (e) { return x0 + Math.max(0, Math.min(axisDays, e)) / axisDays * (x1 - x0); };
      var Y = function (p) { return y1 - (p / 100) * (y1 - y0); };
      var hasKnown = list.some(function (s) { return s.knownReset; });
      var stage = el("div", "up-cstage usage-chart");
      stage.setAttribute("role", "img");
      stage.setAttribute("aria-label", t("chart", windowLabel(kind), t(hasKnown ? "baseline" : "unknownReset")));

      var baseSvg = layerSvg(W, H, "up-clayer-base", { "aria-hidden": "true" });
      if (hasKnown && isSevenDay) {
        baseSvg.appendChild(svgNode("polygon", { "class": "up-wash", points: X(0) + "," + Y(0) + " " + X(7) + "," + Y(100) + " " + X(0) + "," + Y(100) }));
        baseSvg.appendChild(svgNode("polygon", {
          "class": "usage-pace-corridor",
          points: X(0) + "," + Y(0) + " " + X(1) + "," + Y(0) + " " + X(8) + "," + Y(100) + " " + X(7) + "," + Y(100)
        }));
      } else if (hasKnown) {
        baseSvg.appendChild(svgNode("polygon", { "class": "up-wash", points: x0 + "," + y1 + " " + x1 + "," + y0 + " " + x0 + "," + y0 }));
      }
      [0, 50, 100].forEach(function (p) {
        baseSvg.appendChild(svgNode("line", { "class": "usage-grid", x1: x0, x2: x1, y1: Y(p), y2: Y(p) }));
        baseSvg.appendChild(svgNode("text", { x: p === 0 ? 20 : p === 50 ? 14 : 4, y: Y(p) + 3 }, String(p)));
      });
      if (isSevenDay) {
        for (var day = 1; day <= 7; day++) {
          baseSvg.appendChild(svgNode("line", { "class": "usage-day-grid", x1: X(day), x2: X(day), y1: y0, y2: y1 }));
        }
        for (var labelDay = 1; labelDay <= 8; labelDay++) {
          baseSvg.appendChild(svgNode("text", { "class": "usage-day-label", x: X(labelDay - 0.5), y: H - 9, "text-anchor": "middle" }, labelDay + "D"));
        }
      } else {
        [0, 50, 100].forEach(function (p, i) {
          if (i) baseSvg.appendChild(svgNode("line", { "class": "usage-day-grid", x1: X(p / 100), x2: X(p / 100), y1: y0, y2: y1 }));
          baseSvg.appendChild(svgNode("text", { x: X(p / 100), y: H - 9, "text-anchor": i === 0 ? "start" : i === 2 ? "end" : "middle" }, p + "%"));
        });
      }
      if (hasKnown && !isSevenDay) {
        var ideal = svgNode("path", { "class": "usage-ideal", d: "M" + x0 + " " + y1 + "L" + x1 + " " + y0, "stroke-dasharray": "4 4" });
        ideal.appendChild(svgNode("title", {}, t("idealTitle")));
        baseSvg.appendChild(ideal);
      }
      stage.appendChild(baseSvg);

      var poly = hasKnown ? (x0 + "," + y1 + " " + x1 + "," + y0 + " " + x1 + ",0 " + x0 + ",0") : "";
      var cache = { focusLayers: [], seriesLayers: [], pinLayers: [], previewLayers: [], callouts: [] };
      var items = [], pins = [];
      list.forEach(function (s) {
        var map = function (ts, p) {
          if (ts === null || !s.knownReset) return { x: (x0 + x1) / 2, y: Y(p) };
          var xDays = isSevenDay ? s.progressAxis.xDays(ts) : (ts - s.start) / s.dur;
          return { x: X(xDays), y: Y(p) };
        };
        var geom = computeSeriesRuns(s, map);
        var pin = pinGeometry(s, geom, W, x0);
        pin.s = s;
        pins.push(pin);
        items.push({ s: s, geom: geom, pin: pin });
        var sid = seriesIdentity(s);
        cache.callouts.push({ pH: null, pS: null, k: s.def.k, id: sid, el: buildCalloutNode(s, geom.dot.x / W * 100, geom.dot.y / H * 100, now, { "data-callout-k": s.def.k, "data-chart-id": sid }) });
      });
      separatePins(pins, y0 - 3, y1 + 2, 16);

      var focusSvgs = [], serSvgs = [], pinSvgs = [];
      items.forEach(function (it) {
        var s = it.s, p = it.pin, geom = it.geom, sid = seriesIdentity(s);
        var focusSvg = layerSvg(W, H, "up-clayer up-clayer-focus", { "data-k": s.def.k, "data-chart-id": sid, "aria-hidden": "true" });
        var paceGuide = isSevenDay && s.knownReset ? {
          idealD: "M" + X(s.progressAxis.pace.start).toFixed(1) + " " + Y(0) + "L" + X(s.progressAxis.pace.end).toFixed(1) + " " + Y(100)
        } : null;
        var clipPoly = s.knownReset ? poly : "";
        if (isSevenDay && s.knownReset) {
          var pace = s.progressAxis.pace, paceStart = X(pace.start), paceEnd = X(pace.end);
          clipPoly = (paceStart > x0 ? x0 + "," + y1 + " " : "") + paceStart + "," + y1 + " " + paceEnd + "," + y0 + " " + x1 + "," + y0 + " " + x1 + ",0 " + x0 + ",0";
        }
        appendFocusVisuals(focusSvg, s, geom, clipPoly, y1, p, paceGuide);
        focusSvgs.push(focusSvg);
        cache.focusLayers.push({ k: s.def.k, id: sid, el: focusSvg });

        var serCls = "up-clayer up-clayer-ser up-ser" + (swapHarness === s.def.harness ? " swapin" : "") + (s.disabled ? " is-disabled" : "");
        var serSvg = layerSvg(W, H, serCls, { "data-k": s.def.k, "data-chart-id": sid, "aria-hidden": "true" });
        appendCurveAndDot(serSvg, s, geom, false);
        var lx1 = p.leftSide ? geom.dot.x - 4 : geom.dot.x + 4, lx2 = p.leftSide ? p.x + p.w : p.x;
        serSvg.appendChild(svgNode("line", { "class": "up-leader", "data-k": s.def.k, "data-chart-id": sid, x1: lx1.toFixed(1), y1: geom.dot.y.toFixed(1), x2: lx2.toFixed(1), y2: p.ly.toFixed(1) }));
        serSvgs.push(serSvg);
        cache.seriesLayers.push({ k: s.def.k, id: sid, el: serSvg });

        var pinSvg = layerSvg(W, H, "up-clayer up-clayer-pin", { "data-k": s.def.k, "data-chart-id": sid });
        pinSvg.appendChild(pinGroup(s.def, p.x, p.ly, p.w, p.text, pinAria(s)));
        pinSvgs.push(pinSvg);
        cache.pinLayers.push({ k: s.def.k, id: sid, el: pinSvg });
      });
      focusSvgs.forEach(function (n) { stage.appendChild(n); });
      serSvgs.forEach(function (n) { stage.appendChild(n); });
      pinSvgs.forEach(function (n) { stage.appendChild(n); });

      previewItems.forEach(function (item) {
        var pmap = function (ts, p) {
          var ps = item.series;
          if (ts === null || !ps.knownReset) return { x: (x0 + x1) / 2, y: Y(p) };
          var xDays = isSevenDay ? ps.progressAxis.xDays(ts) : (ts - ps.start) / ps.dur;
          return { x: X(xDays), y: Y(p) };
        };
        appendPreviewLayers(stage, cache, item, W, H, pmap, x0, y0, y1, now, null);
      });
      return { stage: stage, cache: cache };
    }

    // ---- Mode B: Shared Wall-Clock Axis + Now Line + Staggered Gantt Lanes ----
    function drawModeB(kind, W, list, previewItems, activeDefs, now) {
      var laneCount = Math.max(1, activeDefs.length);
      var x1 = W - 10, yt = 16, lh = 13, ls = 17;
      var maxGutter = Math.max(40, Math.floor(W * 0.38));
      var tagMaxW = Math.max(18, maxGutter - 12);
      var laneTexts = activeDefs.map(function (def) { return fitPinText(chartPinRaw(def), tagMaxW); });
      var maxTagW = 0, tagWs = [];
      laneTexts.forEach(function (txt) { var w = pinWidth(txt); tagWs.push(w); if (w > maxTagW) maxTagW = w; });
      var x0 = Math.max(40, Math.min(maxGutter, maxTagW + 8));
      var H = Math.max(210, 125 + laneCount * ls + 17), yEnd = H - 21, ly0 = yEnd - laneCount * ls + 4, yb = ly0 - 13;
      var knownList = list.filter(function (s) { return s.knownReset; });
      // Exact measured bounds for 5H and 7D (no artificial padding beyond window start/reset).
      var D0 = knownList.length ? Math.min.apply(null, knownList.map(function (s) { return s.start; })) : (now - DUR[kind]);
      var D1 = knownList.length ? Math.max.apply(null, knownList.map(function (s) { return s.reset; })) : now;
      if (D1 <= D0) D1 = D0 + DUR[kind];
      var X = function (ts) { return x0 + ((ts - D0) / (D1 - D0)) * (x1 - x0); };
      var Y = function (p) { return yb - (p / 100) * (yb - yt); };
      var nowInRange = now >= D0 && now <= D1;
      var nowX = Math.max(x0, Math.min(x1, X(now)));

      var stage = el("div", "up-cstage usage-chart");
      stage.setAttribute("role", "img");
      stage.setAttribute("aria-label", t("chart", windowLabel(kind), t("subTimeline")));

      var baseSvg = layerSvg(W, H, "up-clayer-base", { "aria-hidden": "true" });
      if (nowInRange && x1 > nowX) {
        baseSvg.appendChild(svgNode("rect", { "class": "up-fut", x: nowX.toFixed(1), y: yt - 6, width: Math.max(0, x1 - nowX).toFixed(1), height: yEnd - yt + 6 }));
      }
      // Time axis ticks & date labels
      var timeFmt = { hour: "2-digit", minute: "2-digit", hour12: false };
      if (kind === "seven_day") {
        var mid = new Date(D0), right = -Infinity, wdFmt = new Intl.DateTimeFormat(locale(), { weekday: "short" });
        mid.setHours(0, 0, 0, 0);
        while (mid.getTime() < D1) {
          var day = mid.getTime();
          mid.setDate(mid.getDate() + 1);
          var nx = mid.getTime();
          if (day > D0) baseSvg.appendChild(svgNode("line", { "class": "usage-day-grid", x1: X(day).toFixed(1), x2: X(day).toFixed(1), y1: yt, y2: yEnd }));
          var dObj = new Date(day), c = X(day + (nx - day) / 2);
          var dateTxt = (dObj.getMonth() + 1) + "/" + dObj.getDate() + " " + wdFmt.format(dObj);
          var tw = measureText(dateTxt, "9px system-ui");
          if (c - tw / 2 >= x0 && c + tw / 2 <= x1 && c - tw / 2 >= right + 4) {
            baseSvg.appendChild(svgNode("text", { "class": "usage-day-label", x: c.toFixed(1), y: H - 6, "text-anchor": "middle" }, dateTxt));
            right = c + tw / 2;
          }
        }
      } else {
        var spanH = Math.max(0.5, (D1 - D0) / 3600000);
        var pxPerH = (x1 - x0) / spanH;
        var stepH = Math.max(1, Math.ceil(38 / Math.max(1, pxPerH)));
        // Bound labels at exact measured D0 and D1
        var d0Date = new Date(D0), d1Date = new Date(D1);
        var d0Lbl = d0Date.toLocaleTimeString(locale(), timeFmt);
        var d1Lbl = d1Date.toLocaleTimeString(locale(), timeFmt);
        var d0Right = x0 + measureText(d0Lbl, "9px system-ui") + 4;
        var d1Left = x1 - measureText(d1Lbl, "9px system-ui") - 4;
        baseSvg.appendChild(svgNode("text", { "class": "up-bound-label", x: x0, y: H - 6, "text-anchor": "start" }, d0Lbl));
        baseSvg.appendChild(svgNode("text", { "class": "up-bound-label", x: x1, y: H - 6, "text-anchor": "end" }, d1Lbl));
        var curH = new Date(D0); curH.setMinutes(0, 0, 0);
        var firstTick = curH.getTime() <= D0 ? curH.getTime() + 3600000 : curH.getTime();
        var lastLblRight = d0Right;
        for (var tt = firstTick; tt < D1; tt += 3600000) {
          var dt = new Date(tt), isMidnight = dt.getHours() === 0;
          if (!isMidnight && dt.getHours() % stepH !== 0) continue;
          var tx = X(tt);
          baseSvg.appendChild(svgNode("line", { "class": isMidnight ? "usage-day-grid up-mid-grid" : "usage-day-grid", x1: tx.toFixed(1), x2: tx.toFixed(1), y1: yt, y2: yEnd }));
          var lbl = isMidnight ? ((dt.getMonth() + 1) + "/" + dt.getDate()) : dt.toLocaleTimeString(locale(), timeFmt);
          var lw = measureText(lbl, "9px system-ui");
          if (tx - lw / 2 >= lastLblRight + 3 && tx + lw / 2 <= d1Left - 3) {
            baseSvg.appendChild(svgNode("text", { "class": isMidnight ? "up-mid-label" : "", x: tx.toFixed(1), y: H - 6, "text-anchor": "middle" }, lbl));
            lastLblRight = tx + lw / 2;
          }
        }
      }
      [0, 50, 100].forEach(function (p) {
        baseSvg.appendChild(svgNode("line", { "class": "usage-grid", x1: x0, x2: x1, y1: Y(p), y2: Y(p) }));
        baseSvg.appendChild(svgNode("text", { x: p === 0 ? 30 : p === 50 ? 24 : 14, y: Y(p) + 3 }, String(p)));
      });
      if (nowInRange) {
        var guide = svgNode("line", { "class": "usage-now", x1: nowX.toFixed(1), x2: nowX.toFixed(1), y1: yt - 4, y2: yEnd + 2, "stroke-dasharray": "2 3" });
        guide.appendChild(svgNode("title", {}, t("nowTitle")));
        baseSvg.appendChild(guide);
        baseSvg.appendChild(svgNode("text", { "class": "usage-now-label", x: nowX.toFixed(1), y: yt - 6, "text-anchor": "middle" }, t("now")));
      }
      stage.appendChild(baseSvg);

      var cache = { focusLayers: [], seriesLayers: [], pinLayers: [], previewLayers: [], callouts: [] };
      var map = function (ts, p) {
        if (ts === null) return { x: nowX, y: Y(p) };
        return { x: X(ts), y: Y(p) };
      };
      var byK = Object.create(null), pins = [];
      list.forEach(function (s) {
        var smap = function (ts, p) {
          if (ts === null || !s.knownReset) return { x: nowX, y: Y(p) };
          return map(ts, p);
        };
        var geom = computeSeriesRuns(s, smap);
        // Anchor pin at X(s.at) (geom.dot.x), NOT nowX, so stale observations remain truthful.
        var pin = pinGeometry(s, geom, W, x0);
        pin.s = s;
        pins.push(pin);
        var sid = seriesIdentity(s);
        byK[sid] = { s: s, geom: geom, pin: pin };
        cache.callouts.push({ pH: null, pS: null, k: s.def.k, id: sid, el: buildCalloutNode(s, geom.dot.x / W * 100, geom.dot.y / H * 100, now, { "data-callout-k": s.def.k, "data-chart-id": sid }) });
      });
      separatePins(pins, yt - 3, yb + 2, 16);

      var laneYByK = {}, focusSvgs = [], serSvgs = [], pinSvgs = [];
      activeDefs.forEach(function (def, idx) {
        var defId = chartIdentity(def);
        var entry = byK[defId] || null;
        var s = entry ? entry.s : null;
        var y = ly0 + idx * ls;
        laneYByK[defId] = y;
        var gantt = buildGanttGroup(def, s, y, lh, x0, x1, W, X, nowX, now, laneTexts[idx], tagWs[idx]);
        var serCls = "up-clayer up-clayer-ser" + (s ? " up-ser" + (swapHarness === s.def.harness ? " swapin" : "") + (s.disabled ? " is-disabled" : "") : "");
        var serSvg = layerSvg(W, H, serCls, { "data-k": def.k, "data-chart-id": defId, "aria-hidden": "true" });
        if (entry) {
          var geom = entry.geom, p = entry.pin, sid = seriesIdentity(s);
          var poly = s.knownReset ? (X(s.start) + "," + Y(0) + " " + X(s.reset) + "," + Y(100) + " " + X(s.reset) + ",0 " + X(s.start) + ",0") : "";
          var ganttFocus = {
            idealD: s.knownReset ? ("M" + X(s.start).toFixed(1) + " " + Y(0) + "L" + X(s.reset).toFixed(1) + " " + Y(100)) : null,
            trk: gantt.trk
          };
          var focusSvg = layerSvg(W, H, "up-clayer up-clayer-focus", { "data-k": def.k, "data-chart-id": sid, "aria-hidden": "true" });
          appendFocusVisuals(focusSvg, s, geom, poly, yb, p, ganttFocus);
          focusSvgs.push(focusSvg);
          cache.focusLayers.push({ k: def.k, id: sid, el: focusSvg });

          appendCurveAndDot(serSvg, s, geom, false);
          var lx1 = p.leftSide ? geom.dot.x - 4 : geom.dot.x + 4, lx2 = p.leftSide ? p.x + p.w : p.x;
          serSvg.appendChild(svgNode("line", { "class": "up-leader", "data-k": def.k, "data-chart-id": sid, x1: lx1.toFixed(1), y1: geom.dot.y.toFixed(1), x2: lx2.toFixed(1), y2: p.ly.toFixed(1) }));

          var pinSvg = layerSvg(W, H, "up-clayer up-clayer-pin", { "data-k": def.k, "data-chart-id": sid });
          pinSvg.appendChild(pinGroup(s.def, p.x, p.ly, p.w, p.text, pinAria(s)));
          pinSvgs.push(pinSvg);
          cache.pinLayers.push({ k: def.k, id: sid, el: pinSvg });
        }
        serSvg.appendChild(gantt.g);
        serSvgs.push(serSvg);
        cache.seriesLayers.push({ k: def.k, id: defId, el: serSvg });
      });
      focusSvgs.forEach(function (n) { stage.appendChild(n); });
      serSvgs.forEach(function (n) { stage.appendChild(n); });
      pinSvgs.forEach(function (n) { stage.appendChild(n); });

      var ganttGeom = { laneYByK: laneYByK, lh: lh, x1: x1, X: X };
      previewItems.forEach(function (item) {
        var pmap = function (ts, p) {
          var ps = item.series;
          if (ts === null || !ps.knownReset) return { x: nowX, y: Y(p) };
          return { x: Math.max(x0, Math.min(x1, X(ts))), y: Y(p) };
        };
        appendPreviewLayers(stage, cache, item, W, H, pmap, x0, yt, yb, now, ganttGeom);
      });
      return { stage: stage, cache: cache };
    }

    function activeGroupDefs(now) {
      var at = typeof now === "number" ? now : Date.now();
      var list = DEFS.filter(function (def) {
        if (entryOf(def)) return true;
        if (!def.group && switcherOn && slotsOf(def.harness).some(function (s) { return s && !s.implicit; })) return true;
        return false;
      });
      return list.concat(openRouterChartDefs(at));
    }
    function drawCharts(now) {
      if (!popover) return;
      if (!popover.hidden && popover.clientWidth > 0) lastChartW = popover.clientWidth;
      var box = popover.querySelector(".up-charts");
      if (!box) return;
      box.textContent = "";
      chartCache = { focusLayers: [], seriesLayers: [], pinLayers: [], previewLayers: [], callouts: [], openRouterReady: Object.create(null) };
      lastAppliedVisSig = null;
      var allDefs = activeGroupDefs(now);
      if (!allDefs.length) { pruneFocus(); if (legendOpen) renderLegend(); return; }
      allDefs.forEach(function (d) { if (d.openRouter) chartCache.openRouterReady[chartIdentity(d)] = true; });
      var grid = el("div", "up-cgrid");
      box.appendChild(grid);
      var inactiveSlots = inactiveSlotsList();
      [["five_hour", "5H"], ["seven_day", "7D"]].forEach(function (cfg) {
        var kind = cfg[0], shortKind = cfg[1];
        var panel = el("div", "up-cpanel");
        panel.setAttribute("data-kind", kind);
        var head = el("div", "up-cp-h");
        head.appendChild(el("span", "up-cp-t", windowLabel(kind) + " (" + shortKind + ")"));
        head.appendChild(el("span", "up-cp-s", t(mode === "progress" ? (kind === "seven_day" ? "subProgressSevenDay" : "subProgress") : "subTimeline")));
        panel.appendChild(head);
        var body = el("div", "up-cp-body");
        panel.appendChild(body);
        grid.appendChild(panel);
        var W = (body.clientWidth && body.clientWidth > 120) ? Math.round(body.clientWidth) : 300;
        var activeDefs = allDefs.filter(function (d) { return kind === "seven_day" || !d.openRouter; });
        var list = activeDefs.map(function (d) { return activeSeries(d, kind, now); }).filter(Boolean);
        var previewItems = inactiveSlots.map(function (slotInfo) {
          return { slotInfo: slotInfo, series: previewSeries(slotInfo.def, slotInfo.slotId, kind, now) };
        });
        if (!list.length && !previewItems.some(function (p) { return !!p.series; })) {
          body.appendChild(el("div", "up-pstatus", t("noHarnesses")));
        } else {
          var res = mode === "progress"
            ? drawModeA(kind, W, list, previewItems, now)
            : drawModeB(kind, W, list, previewItems, activeDefs, now);
          body.appendChild(res.stage);
          res.cache.callouts.forEach(function (c) { c.panel = body; body.appendChild(c.el); });
          chartCache.focusLayers = chartCache.focusLayers.concat(res.cache.focusLayers);
          chartCache.seriesLayers = chartCache.seriesLayers.concat(res.cache.seriesLayers);
          chartCache.pinLayers = chartCache.pinLayers.concat(res.cache.pinLayers);
          chartCache.previewLayers = chartCache.previewLayers.concat(res.cache.previewLayers);
          chartCache.callouts = chartCache.callouts.concat(res.cache.callouts);
          var missing = activeDefs.filter(function (d) {
            return !d.openRouter && !list.some(function (s) { return s.def === d; });
          });
          if (missing.length) {
            panel.appendChild(el("div", "up-cp-note", t("noCurve", missing.map(function (d) { return d.short; }).join(" · "))));
          }
        }
      });
      pruneFocus();
      if (legendOpen) renderLegend();
    }
    // Zero-re-render, zero-querySelectorAll visual state: toggles ONLY compositor-only layer classes and hidden flags.
    function applyVisualState() {
      if (!popover) return;
      var pH = previewState && previewState.harness || null;
      var pS = previewState && previewState.slotId || null;
      var pDef = pH ? defForHarness(pH, "") : null;
      if (pDef && pDef.noQuota) {
        pH = null;
        pS = null;
        pDef = null;
      }
      var pG = pH && previewState.group || null;
      var pKeys = new Set(DEFS.filter(function (d) {
        return d.harness === pH && (!pG || d.group === pG);
      }).map(function (d) { return chartIdentity(d); }));
      var fNoQuota = focusKey && NON_QUOTA_DEFS.some(function (d) { return d.k === focusKey; });
      var f = (pH || fNoQuota) ? null : focusKey;
      var sig = (f || "") + "\x1f" + (pH || "") + "\x1f" + (pS || "") + "\x1f" + (pG || "");
      if (sig === lastAppliedVisSig) return;
      lastAppliedVisSig = sig;

      if (chartCache) {
        chartCache.focusLayers.forEach(function (item) {
          toggleCls(item.el, "is-focus", !!f && itemIdentity(item) === f);
        });
        chartCache.seriesLayers.forEach(function (item) {
          toggleCls(item.el, "is-focus", !!f && itemIdentity(item) === f);
          toggleCls(item.el, "is-preview-base", pKeys.has(itemIdentity(item)));
          toggleCls(item.el, "is-dim", (!!f && itemIdentity(item) !== f) || (!!pH && !pKeys.has(itemIdentity(item))));
        });
        chartCache.pinLayers.forEach(function (item) {
          toggleCls(item.el, "is-focus", !!f && itemIdentity(item) === f);
          toggleCls(item.el, "is-preview-base", pKeys.has(itemIdentity(item)));
          toggleCls(item.el, "is-dim", (!!f && itemIdentity(item) !== f) || (!!pH && !pKeys.has(itemIdentity(item))));
        });
        chartCache.previewLayers.forEach(function (item) {
          toggleCls(item.el, "is-preview-on", !!pH && item.h === pH && item.slot === pS && pKeys.has(itemIdentity(item)));
        });
        var shownPanels = new Set();
        chartCache.callouts.forEach(function (item) {
          if (item.pH) {
            var show = !item.noCache && !!pH && item.pH === pH && item.pS === pS && pKeys.has(itemIdentity(item)) && !shownPanels.has(item.panel);
            item.el.hidden = !show;
            if (show) shownPanels.add(item.panel);
          } else {
            item.el.hidden = !(!!f && itemIdentity(item) === f);
          }
        });
        chartCache.callouts.forEach(function (item) {
          if (!item.pH || !item.noCache) return;
          var show = !!pH && item.pH === pH && item.pS === pS && pKeys.has(itemIdentity(item)) && !shownPanels.has(item.panel);
          item.el.hidden = !show;
          if (show) shownPanels.add(item.panel);
        });
      }
      if (rowCache) {
        rowCache.forEach(function (row) {
          var match = !!row.h && pH === row.h && pS === row.slot && (!pG || !row.g || row.g === pG);
          toggleCls(row.el, "is-focus", row.h ? match : !!f && row.k === f);
          toggleCls(row.el, "is-dim", row.h ? !!f || (!!pH && !match) : (!!f && row.k !== f) || !!pH);
          toggleCls(row.el, "is-previewing", match);
        });
      }
    }
    function clearFocusState() {
      focusKey = null;
      focusLocked = false;
      lastHoverTarget = null;
      lastAppliedVisSig = null;
    }
    function pruneFocus() {
      if (!focusKey) return false;
      var id = focusKey, alive = false;
      function scan(list) {
        for (var i = 0; list && i < list.length; i++) if (itemIdentity(list[i]) === id) return true;
        return false;
      }
      if (chartCache && (scan(chartCache.focusLayers) || scan(chartCache.seriesLayers) || scan(chartCache.pinLayers) || scan(chartCache.previewLayers) || scan(chartCache.callouts))) alive = true;
      if (!alive && rowCache) {
        for (var r = 0; r < rowCache.length; r++) if (rowCache[r] && rowCache[r].k === id) { alive = true; break; }
      }
      if (alive) return false;
      clearFocusState();
      return true;
    }
    function openRouterChartReady(id) {
      var cid = openRouterChartId(id);
      return !!(chartCache && chartCache.openRouterReady && chartCache.openRouterReady[cid]);
    }
    function focusOpenRouterKey(id) {
      if (!id) return;
      var cid = openRouterChartId(id);
      if (!openRouterChartReady(id)) {
        if (focusKey && focusKey.indexOf("or:") === 0) { clearFocusState(); applyVisualState(); }
        return;
      }
      setFocus(cid, true);
    }
    function hoverOpenRouterKey(id, on) {
      if (!id) return;
      var cid = openRouterChartId(id);
      if (on) {
        if (focusLocked) return;
        if (openRouterChartReady(id)) setFocus(cid);
        else if (focusKey && focusKey.indexOf("or:") === 0) setFocus(null);
      } else if (!focusLocked && focusKey === cid) {
        setFocus(null);
      }
    }
    function renderOpenRouterLegend(item) {
      openRouterChartDefs(Date.now()).forEach(function (def) {
        var multi = def.multi && def.slotLabel;
        item(function (v) { v.appendChild(svgNode("rect", { x: 4, y: 1, width: 26, height: 12, rx: 3, fill: "var(--k-or)" })); },
          multi ? "OR · " + def.slotLabel : "OR", multi ? "" : t("openrouter"));
      });
    }
    function setFocus(k, lock) {
      focusKey = k;
      if (lock !== undefined) focusLocked = !!lock;
      applyVisualState();
    }
    function unlockFocus() {
      if (!focusLocked && !focusKey) return false;
      clearFocusState();
      applyVisualState();
      return true;
    }
    function toggleLock(k) {
      if (focusLocked && focusKey === k) { focusLocked = false; focusKey = null; }
      else { focusKey = k; focusLocked = true; }
      lastHoverTarget = null;
      applyVisualState();
    }
    function setPreview(harness, slotId, group) {
      var nextH = harness || null, nextS = slotId || null, nextG = group || null;
      var curH = previewState && previewState.harness || null;
      var curS = previewState && previewState.slotId || null;
      if (nextH === curH && nextS === curS && nextG === (previewState && previewState.group || null)) return;
      previewState = nextH && nextS ? { harness: nextH, slotId: nextS, group: nextG } : null;
      if (!previewState) lastHoverTarget = null;
      applyVisualState();
      if (popover) {
        var curW = popover.offsetWidth || 0, curHgt = popover.offsetHeight || 0;
        if (curW !== lastPlacedW || curHgt !== lastPlacedH) place();
      }
    }
