    /* ---- Unified 2-chart renderer (Mode A: Progress % / Mode B: Timeline · Gantt) + pre-built hover previews ---- */
    var DEFS = [
      { k: "claude", short: "Cl", name: "Claude", harness: "claude", group: "" },
      { k: "codex", short: "Cx", name: "Codex", harness: "codex", group: "" },
      { k: "agyg", short: "Ag·G", name: "Gemini", harness: "agy", group: "gemini" },
      { k: "agyc", short: "Ag·C", name: "Claude / GPT", harness: "agy", group: "claude_gpt" }
    ];
    // Non-quota harnesses resolve badges for session/switcher rows without entering
    // quota DEFS, activeGroupDefs(), inactiveSlotsList(), or "No curve" chart notes.
    var NON_QUOTA_DEFS = [
      { k: "pi-rpc", short: "Pi", name: "Pi", harness: "pi-rpc", group: "", noQuota: true }
    ];
    function chartIdentity(def) { return (def && (def.chartId || def.k)) || ""; }
    function seriesIdentity(s) { return (s && (s.chartId || chartIdentity(s.def))) || ""; }
    function itemIdentity(item) { return (item && (item.id || item.k)) || ""; }
    function chartNodeId(node) { return getAttr(node, "data-chart-id") || getAttr(node, "data-k"); }
    function closestEl(target, matcher) {
      var cur = target;
      while (cur && cur !== popover) {
        if (matcher(cur)) return cur;
        cur = cur.parentNode;
      }
      return null;
    }
    function hasAnyClass(node, list) {
      var cls = (node && node.className && typeof node.className === "string") ? node.className.split(/\s+/) :
        (node && typeof node.getAttribute === "function" ? (node.getAttribute("class") || "").split(/\s+/) : []);
      for (var i = 0; i < list.length; i++) {
        if (cls.indexOf(list[i]) >= 0) return true;
      }
      return false;
    }
    function orKeyBtn(target) {
      return closestEl(target, function (x) {
        return x && x.tagName && String(x.tagName).toLowerCase() === "button" && !!getAttr(x, "data-or-key");
      });
    }
    function openRouterChartId(id) { return "or:" + id; }
    function openRouterCompactLabel(slot) {
      var parts = [], ids = slot.piSlots && slot.piSlots.length ? slot.piSlots : (slot.activePiSlot ? [slot.activePiSlot] : []);
      if (slot.shared) parts.push("Werk");
      ids.forEach(function (id) { parts.push(t("orPi", slotDisplayLabel("pi-rpc", id))); });
      return parts.join(" + ");
    }
    function openRouterSlotDef(slot, multi) {
      var label = openRouterLabel(slot, false) || t("openrouter");
      return {
        k: "or", short: "OR", name: "OpenRouter", harness: "openrouter", group: slot.entry.group || "",
        openRouter: true, chartId: openRouterChartId(slot.id), slot: slot, slotId: slot.id,
        slotLabel: multi ? label : "", label: label, compactLabel: multi ? (openRouterCompactLabel(slot) || label) : "", multi: !!multi
      };
    }
    function openRouterWeeklyWindow(entry, now) {
      return active(entry, now).filter(function (v) {
        return v && v.kind === "seven_day" && v.resetsAt > now &&
          Number.isFinite(v.percent) && v.percent >= 0 && v.percent <= 100;
      })[0] || null;
    }
    function openRouterChartDefs(now) {
      var at = typeof now === "number" ? now : Date.now();
      var slots = data && Array.isArray(data.openRouterSlots) ? data.openRouterSlots : [];
      var picked = [], seenId = Object.create(null), seenGroup = Object.create(null);
      slots.forEach(function (slot) {
        if (!slot || typeof slot.id !== "string" || !slot.id || seenId[slot.id]) return;
        var e = slot.entry;
        if (!e || e.harness !== "openrouter" || !e.group || e.group !== slot.id || seenGroup[e.group]) return;
        if (!openRouterWeeklyWindow(e, at)) return;
        seenId[slot.id] = true; seenGroup[e.group] = true;
        picked.push(slot);
      });
      var multi = picked.length > 1;
      return picked.map(function (slot) { return openRouterSlotDef(slot, multi); });
    }
    function buildSeriesFromWindow(def, entry, w, history, now, extra) {
      var geom = trend(entry, w, history);
      var progressAxis = w.kind === "seven_day" && geom.knownReset ? sevenDayProgressAxis(geom.start, geom.reset) : null;
      var at = geom.at, old = stale(at, now), noRecent = unreported(at, now);
      var dur = DUR[w.kind] || 7 * 86400000;
      var elapsedNow = geom.knownReset ? Math.max(0, Math.min(1, (now - geom.start) / dur)) : null;
      var delta = noRecent || !geom.knownReset ? null : pace(w, now);
      var gapLimit = w.kind === "five_hour" ? 30 * 60000 : 12 * 3600000;
      var runs = [], cur = null;
      geom.segments.forEach(function (seg) {
        if (seg.b.asOf - seg.a.asOf > gapLimit) {
          cur = null; runs.push({ gap: true, pts: [seg.a, seg.b] });
        } else if (cur && cur.pts[cur.pts.length - 1] === seg.a) {
          cur.pts.push(seg.b);
        } else {
          cur = { gap: false, pts: [seg.a, seg.b] }; runs.push(cur);
        }
      });
      return {
        def: def, e: entry, w: w, kind: w.kind, dur: dur,
        knownReset: geom.knownReset, start: geom.start, reset: geom.reset,
        at: at, pct: w.percent, old: old, noRecent: noRecent, disabled: !!w.disabled,
        elapsedNow: elapsedNow, delta: delta, now: now,
        points: geom.points, runs: runs,
        slotId: extra && extra.slotId || def.slotId || "",
        slotLabel: extra && extra.slotLabel || def.slotLabel || "",
        chartId: extra && extra.chartId || chartIdentity(def),
        isPreview: !!(extra && extra.isPreview),
        progressAxis: progressAxis,
        offsetDays: progressAxis ? progressAxis.offsetDays : null
      };
    }
    function activeSeries(def, kind, now) {
      if (def.openRouter) {
        if (kind !== "seven_day") return null;
        var slot = def.slot, oe = slot && slot.entry;
        if (!oe || oe.harness !== "openrouter" || oe.group !== slot.id) return null;
        var orw = openRouterWeeklyWindow(oe, now);
        if (!orw) return null;
        return buildSeriesFromWindow(def, oe, orw, slot.quotaHistory, now, {
          slotId: slot.id, slotLabel: def.slotLabel, chartId: def.chartId
        });
      }
      var e = entryOf(def);
      if (!e || e.pending) return null;
      var wins = active(e, now);
      var w = wins.filter(function (v) { return v.kind === kind; })[0];
      if (!w) return null;
      return buildSeriesFromWindow(def, e, w, entryHistory(e, kind), now, null);
    }
    function chartSeriesName(s) {
      var def = s.def;
      if (def.openRouter) return def.multi ? def.name + " \u00b7 " + (def.slotLabel || def.label) : def.name;
      return def.name;
    }
    function chartSeriesShort(s) {
      var def = s.def;
      if (def.openRouter) return def.multi ? def.short + "\u00b7" + (def.slotLabel || def.label) : def.short;
      return def.short;
    }
    function chartPinRaw(def) {
      if (!def.openRouter) return def.short;
      return def.multi ? def.short + "\u00b7" + (def.compactLabel || def.slotLabel || def.label || def.name) : def.short;
    }
    function previewRecord(harness, slotId, group) {
      var map = data.slotPreviews && data.slotPreviews[harness];
      var rec = map && map[slotId];
      return (group ? rec && rec.groups && rec.groups[group] : rec) || null;
    }
    function previewSeries(def, slotId, kind, now) {
      var rec = previewRecord(def.harness, slotId, def.group);
      if (!rec || !Array.isArray(rec.windows)) return null;
      var w = rec.windows.filter(function (v) { return v.kind === kind && (!v.resetsAt || v.resetsAt > now); })[0];
      if (!w) return null;
      var fakeEntry = { harness: def.harness, group: def.group, asOf: rec.asOf || w.asOf, source: (rec.samples && rec.samples[0] && rec.samples[0].source) || "cache" };
      var hist = { schema_version: 1, status: "ok", samples: Array.isArray(rec.samples) ? rec.samples : [] };
      return buildSeriesFromWindow(def, fakeEntry, w, hist, now, {
        isPreview: true,
        slotId: slotId,
        slotLabel: slotDisplayLabel(def.harness, slotId)
      });
    }
    function inactiveSlotsList() {
      var out = [];
      DEFS.forEach(function (def) {
        slotsOf(def.harness).forEach(function (slot) {
          if (def.group === "claude_gpt" && !previewRecord("agy", slot.id)) return;
          if (!slot.active) out.push({ def: def, harness: def.harness, slotId: slot.id, slotLabel: slot.id === "default" ? t("defaultSlot") : (slot.label || slot.id) });
        });
      });
      return out;
    }
    var PIN_FONT = "800 9px ui-rounded, system-ui", PIN_PREFIX_MAX = 64, PIN_TAIL_MAX = 6;
    function pinWidth(text) { return Math.ceil(measureText(text, PIN_FONT)) + 10; }
    function fitPinText(text, maxW) {
      var raw = String(text == null ? "" : text);
      var limit = Math.max(12, maxW - 10);
      if (measureText(raw, PIN_FONT) <= limit) return raw;
      var chars = Array.from(raw);
      var tailLen = chars.length > 2 ? Math.min(PIN_TAIL_MAX, chars.length - 1) : 0;
      var tail = tailLen ? chars.slice(chars.length - tailLen).join("") : "";
      var hi = Math.min(PIN_PREFIX_MAX, chars.length - tailLen), lo = 0, best = -1;
      while (lo <= hi) {
        var mid = (lo + hi) >> 1;
        if (measureText(chars.slice(0, mid).join("") + "\u2026" + tail, PIN_FONT) <= limit) { best = mid; lo = mid + 1; }
        else hi = mid - 1;
      }
      if (best >= 0) return chars.slice(0, best).join("") + "\u2026" + tail;
      var fallback = "\u2026" + tail;
      return measureText(fallback, PIN_FONT) <= limit ? fallback : "\u2026";
    }
    function pinGeometry(s, geom, W, x0) {
      var right = geom.dot.x + 8, left = geom.dot.x - 8;
      var rightAvail = W - 2 - right, leftAvail = left - (x0 + 2);
      var sideAvail = Math.max(rightAvail, leftAvail);
      var maxW = Math.max(34, Math.min(200, W - x0 - 14));
      if (sideAvail >= 34) maxW = Math.min(maxW, sideAvail);
      var text = fitPinText(chartPinRaw(s.def), maxW);
      var w = Math.min(maxW, pinWidth(text));
      var px = rightAvail >= w ? right : Math.max(x0 + 2, left - w);
      if (px + w > W - 2) px = Math.max(x0 + 2, W - 2 - w);
      if (px < x0 + 2) px = x0 + 2;
      return { x: px, y: geom.dot.y, w: w, leftSide: px < geom.dot.x, text: text };
    }
    function pinFillStyle(def) {
      return def.k === "codex" ? { bg: "var(--k-codex-bg)", fg: "var(--k-codex-fg)", stroke: "var(--k-codex-stroke)" }
        : { bg: "var(--k-" + def.k + ")", fg: "#ffffff", stroke: "none" };
    }
    function pinGroup(def, x, ly, w, text, aria, extraAttrs) {
      var st = pinFillStyle(def);
      var attrs = Object.assign({
        "class": "up-pin", "data-k": def.k, "data-chart-id": chartIdentity(def), tabindex: "0", role: "button",
        "aria-label": aria, title: aria || text, transform: "translate(" + x.toFixed(1) + "," + (ly - 7.5).toFixed(1) + ")"
      }, extraAttrs || {});
      var g = svgNode("g", attrs);
      g.appendChild(svgNode("rect", { "class": "up-pb", width: w, height: 15, rx: 4, fill: st.bg, stroke: st.stroke, "stroke-width": st.stroke === "none" ? 0 : 1 }));
      var txt = svgNode("text", { x: (w / 2).toFixed(1), y: "10.6", "text-anchor": "middle", fill: st.fg }, text);
      g.appendChild(txt);
      if (def.openRouter && def.multi) g.appendChild(svgNode("title", {}, aria || text));
      return g;
    }
    function layerSvg(W, H, cls, extraAttrs) {
      var attrs = Object.assign({ "class": "up-csvg " + cls, viewBox: "0 0 " + W + " " + H }, extraAttrs || {});
      return svgNode("svg", attrs);
    }
    function computeSeriesRuns(s, map) {
      var runs = [];
      if (s.knownReset) {
        s.runs.forEach(function (r) {
          var xy = r.pts.map(function (p) { return map(p.asOf, p.percent); });
          if (!r.gap) xy = decimateXY(xy);
          if (xy.length >= 2) runs.push({ gap: r.gap, xy: xy });
        });
      }
      var dotPos = s.knownReset ? map(s.at, s.pct) : map(null, s.pct);
      return { runs: runs, dot: dotPos };
    }
    function appendCurveAndDot(parent, s, geom, isPreview) {
      var col = "var(--k-" + s.def.k + ")";
      geom.runs.forEach(function (r) {
        var lineAttrs = { "class": "usage-actual", d: pathD(r.xy), stroke: col, "stroke-width": isPreview ? 1.8 : 1.9 };
        if (isPreview || r.gap) lineAttrs["stroke-dasharray"] = "4 3";
        var line = svgNode("path", lineAttrs);
        line.appendChild(svgNode("title", {}, t(r.gap ? "estimatedTitle" : "interval")));
        parent.appendChild(line);
      });
      var dot = svgNode("circle", {
        "class": "usage-point usage-point-current",
        cx: geom.dot.x.toFixed(1), cy: geom.dot.y.toFixed(1), r: isPreview ? 3.8 : 4,
        fill: s.old && !isPreview ? "var(--wb-muted-fg)" : col
      });
      dot.appendChild(svgNode("title", {}, chartSeriesShort(s) + " " + Math.round(s.pct) + "%" + (s.old ? " (" + t("stale") + ")" : "")));
      parent.appendChild(dot);
    }
    function appendFocusVisuals(focusSvg, s, geom, clipPoly, fillBase, pin, ganttFocus) {
      var col = "var(--k-" + s.def.k + ")";
      var cid = "usage-clip-" + (++chartSerial);
      if (clipPoly && geom.runs.some(function (r) { return !r.gap; })) {
        var defs = svgNode("defs"), cp = svgNode("clipPath", { id: cid });
        cp.appendChild(svgNode("polygon", { points: clipPoly }));
        defs.appendChild(cp); focusSvg.appendChild(defs);
      }
      geom.runs.forEach(function (r) {
        var d = pathD(r.xy);
        if (!r.gap) {
          var last = r.xy[r.xy.length - 1], first = r.xy[0];
          var base = d + "L" + last.x.toFixed(1) + " " + fillBase + "L" + first.x.toFixed(1) + " " + fillBase + "Z";
          focusSvg.appendChild(svgNode("path", { "class": "usage-area", d: base, fill: col }));
          if (clipPoly) focusSvg.appendChild(svgNode("path", { "class": "usage-excess", d: base, fill: "var(--wb-fail)", "clip-path": "url(#" + cid + ")" }));
        }
        var fLineAttrs = { "class": "up-focus-actual", d: d, stroke: col, "stroke-width": 2.5 };
        if (r.gap) fLineAttrs["stroke-dasharray"] = "4 3";
        focusSvg.appendChild(svgNode("path", fLineAttrs));
      });
      if (ganttFocus && ganttFocus.idealD) {
        var ideal = svgNode("path", {
          "class": "up-fxd", d: ganttFocus.idealD,
          stroke: col, "stroke-width": 1.3, "stroke-dasharray": "4 4", fill: "none"
        });
        ideal.appendChild(svgNode("title", {}, chartSeriesShort(s) + " " + t("ideal")));
        focusSvg.appendChild(ideal);
      }
      if (ganttFocus && ganttFocus.trk) {
        focusSvg.appendChild(svgNode("rect", {
          "class": "up-focus-trk",
          x: ganttFocus.trk.x, y: ganttFocus.trk.y, width: ganttFocus.trk.w, height: ganttFocus.trk.h, rx: ganttFocus.trk.rx,
          fill: "none", stroke: "var(--wb-fg)", "stroke-width": 1, "stroke-opacity": "0.5"
        }));
      }
      if (pin) {
        focusSvg.appendChild(svgNode("rect", {
          "class": "up-focus-pb",
          x: (pin.x - 0.6).toFixed(1), y: (pin.ly - 8.1).toFixed(1), width: (pin.w + 1.2).toFixed(1), height: "16.2", rx: "4.5",
          fill: "none", stroke: "var(--wb-fg)", "stroke-width": "1.2"
        }));
      }
    }
    function buildGanttGroup(def, s, y, lh, x0, x1, W, X, nowX, now, tagText, tagW) {
      var fullName = def.openRouter && def.multi ? def.name + " · " + (def.slotLabel || def.label) : def.name;
      var ariaName = fullName + (s ? " " + Math.round(s.pct) + "%" : "");
      var g = svgNode("g", {
        "class": "up-gl" + (s && swapHarness === def.harness ? " swapin" : ""),
        "data-k": def.k, "data-chart-id": chartIdentity(def), tabindex: "0", role: "button",
        "aria-label": ariaName, title: fullName
      });
      var st = pinFillStyle(def), pw = tagW || pinWidth(def.short), tag = tagText || def.short;
      var lab = svgNode("g", { transform: "translate(2," + y + ")" });
      lab.appendChild(svgNode("rect", { width: pw, height: lh, rx: 4, fill: st.bg, stroke: st.stroke, "stroke-width": st.stroke === "none" ? 0 : 1, opacity: s ? 1 : 0.35 }));
      lab.appendChild(svgNode("text", { x: (pw / 2).toFixed(1), y: "9.6", "text-anchor": "middle", fill: st.fg, "class": "up-gl-tag" }, tag));
      g.appendChild(lab);
      if (!s || !s.knownReset) {
        var laneEnt = def.openRouter ? (def.slot && def.slot.entry) : entryOf(def);
        var laneMsg = (laneEnt && laneEnt.status === "sign-in required") ? (t("signInRequired") + " — " + t("noLane")) : t("noLane");
        g.appendChild(svgNode("text", { "class": "up-lane-msg", x: x0 + 4, y: y + 10 }, laneMsg));
        return { g: g, trk: null };
      }
      var xs = X(s.start), xe = X(s.reset), cid = "usage-lane-" + (++chartSerial), trkW = Math.max(1, xe - xs);
      var defsEl = svgNode("defs"), cp = svgNode("clipPath", { id: cid });
      cp.appendChild(svgNode("rect", { x: xs.toFixed(1), y: y, width: trkW.toFixed(1), height: lh, rx: lh / 2 }));
      defsEl.appendChild(cp); g.appendChild(defsEl);
      g.appendChild(svgNode("rect", { "class": "up-trk", x: xs.toFixed(1), y: y, width: trkW.toFixed(1), height: lh, rx: lh / 2, fill: "color-mix(in srgb, var(--k-" + def.k + ") 18%, transparent)" }));
      var fe = xs + (s.pct / 100) * (xe - xs), fg = svgNode("g", { "class": "up-fillg", "clip-path": "url(#" + cid + ")" });
      var baseW = Math.max(0, Math.min(fe, nowX) - xs);
      fg.appendChild(svgNode("rect", { x: xs.toFixed(1), y: y, width: baseW.toFixed(1), height: lh, fill: "var(--k-" + def.k + ")" }));
      if (fe > nowX) fg.appendChild(svgNode("rect", { x: nowX.toFixed(1), y: y, width: Math.max(0, fe - nowX).toFixed(1), height: lh, fill: "var(--wb-fail)", opacity: "0.92" }));
      g.appendChild(fg);
      var txt = "\u21bb " + shortResetText(s.w, now), tw = measureText(txt, "700 9px system-ui");
      if (xe + 5 + tw <= W - 1) g.appendChild(svgNode("text", { "class": "up-lbl out", x: (xe + 5).toFixed(1), y: (y + 9.6).toFixed(1) }, txt));
      else g.appendChild(svgNode("text", { "class": "up-lbl", x: (xe - 6).toFixed(1), y: (y + 9.6).toFixed(1), "text-anchor": "end" }, txt));
      g.appendChild(svgNode("title", {}, fullName + ": " + Math.round(s.pct) + "% · " + t("resets", new Date(s.reset).toLocaleString(locale()))));
      return { g: g, trk: { x: xs.toFixed(1), y: y, w: trkW.toFixed(1), h: lh, rx: lh / 2 } };
    }
    function appendPreviewLayers(stage, cache, item, W, H, map, x0, yMin, yMax, now, ganttGeom) {
      var ps = item.series;
      if (!ps) {
        cache.callouts.push({ pH: item.slotInfo.harness, pS: item.slotInfo.slotId, k: item.slotInfo.def.k, id: chartIdentity(item.slotInfo.def), noCache: true, el: buildNoCacheCallout(item.slotInfo) });
        return;
      }
      var geom = computeSeriesRuns(ps, map);
      var pid = seriesIdentity(ps);
      var pserSvg = layerSvg(W, H, "up-clayer up-clayer-preview up-pser", {
        "data-k": ps.def.k, "data-chart-id": pid, "data-preview-h": ps.def.harness, "data-preview-slot": ps.slotId, "aria-hidden": "true"
      });
      appendCurveAndDot(pserSvg, ps, geom, true);
      stage.appendChild(pserSvg);
      cache.previewLayers.push({ k: ps.def.k, id: pid, h: ps.def.harness, slot: ps.slotId, el: pserSvg });

      var pText = ps.def.short + "·" + ps.slotLabel + " · " + previewAgeText(ps.at, now);
      var pw = pinWidth(pText);
      var px = geom.dot.x + 8;
      if (px + pw > W - 2) px = Math.max(x0 + 2, geom.dot.x - pw - 8);
      var leftSide = px < geom.dot.x;
      var ppinSvg = layerSvg(W, H, "up-clayer up-clayer-preview up-ppin", {
        "data-chart-id": pid, "data-preview-h": ps.def.harness, "data-preview-slot": ps.slotId, "aria-hidden": "true"
      });
      ppinSvg.appendChild(svgNode("line", {
        "class": "up-leader up-pleader", "stroke-dasharray": "3 2",
        x1: (leftSide ? geom.dot.x - 4 : geom.dot.x + 4).toFixed(1), y1: geom.dot.y.toFixed(1),
        x2: (leftSide ? px + pw : px).toFixed(1), y2: geom.dot.y.toFixed(1)
      }));
      ppinSvg.appendChild(pinGroup(ps.def, px, Math.max(yMin, Math.min(yMax, geom.dot.y)), pw, pText, pText, { tabindex: "-1" }));
      stage.appendChild(ppinSvg);
      cache.previewLayers.push({ k: ps.def.k, id: pid, h: ps.def.harness, slot: ps.slotId, el: ppinSvg });

      if (ganttGeom && ps.knownReset && ganttGeom.laneYByK[pid] !== undefined) {
        var py = ganttGeom.laneYByK[pid], lh = ganttGeom.lh;
        var pxs = Math.max(x0, Math.min(ganttGeom.x1, ganttGeom.X(ps.start))), pxe = Math.max(pxs + 4, Math.min(ganttGeom.x1, ganttGeom.X(ps.reset)));
        var pglSvg = layerSvg(W, H, "up-clayer up-clayer-preview up-pgl", {
          "data-chart-id": pid, "data-preview-h": ps.def.harness, "data-preview-slot": ps.slotId, "aria-hidden": "true"
        });
        pglSvg.appendChild(svgNode("rect", {
          x: pxs.toFixed(1), y: py, width: (pxe - pxs).toFixed(1), height: lh, rx: lh / 2,
          fill: "color-mix(in srgb, var(--k-" + ps.def.k + ") 22%, transparent)",
          stroke: "var(--k-" + ps.def.k + ")", "stroke-width": 1.2, "stroke-dasharray": "3 2"
        }));
        var pFillW = Math.max(0, (ps.pct / 100) * (pxe - pxs));
        pglSvg.appendChild(svgNode("rect", {
          x: pxs.toFixed(1), y: py, width: pFillW.toFixed(1), height: lh, rx: lh / 2,
          fill: "var(--k-" + ps.def.k + ")", opacity: "0.75"
        }));
        stage.appendChild(pglSvg);
        cache.previewLayers.push({ k: ps.def.k, id: pid, h: ps.def.harness, slot: ps.slotId, el: pglSvg });
      }

      cache.callouts.push({
        pH: ps.def.harness, pS: ps.slotId, k: ps.def.k, id: pid, noCache: false,
        el: buildCalloutNode(ps, geom.dot.x / W * 100, geom.dot.y / H * 100, now, {
          "data-chart-id": pid, "data-preview-h": ps.def.harness, "data-preview-slot": ps.slotId
        })
      });
    }
    function pinAria(s) {
      return chartSeriesName(s) + " " + Math.round(s.pct) + "%" + (s.delta !== null ? " (" + signedDelta(s.delta) + ")" : " (" + t("stale") + ")");
    }
    function buildCalloutNode(s, xPct, yPct, now, extraAttrs) {
      var cls = "up-callout" + (s.isPreview ? " up-pcallout" : "");
      if (!s.isPreview && xPct > 62) cls += " flip-x";
      if (yPct < 24) cls += " flip-y";
      var c = el("div", cls);
      c.hidden = true;
      Object.keys(extraAttrs || {}).forEach(function (k) { c.setAttribute(k, extraAttrs[k]); });
      var leftPct = Math.max(4, Math.min(96, xPct));
      c.style.left = s.isPreview ? "50%" : (leftPct.toFixed(1) + "%");
      c.style.top = Math.max(4, Math.min(92, yPct)).toFixed(1) + "%";
      if (!s.isPreview) {
        var maxPct = xPct > 62 ? leftPct : 2 * Math.min(leftPct, 100 - leftPct);
        c.style.maxWidth = "calc(" + Math.max(20, maxPct * 0.96).toFixed(1) + "% - 4px)";
      }
      if (s.def.openRouter) c.setAttribute("data-k", s.def.k);
      c.appendChild(hbadge(s.def, true, s.isPreview ? (s.def.short + "·" + s.slotLabel) : s.def.short));
      if (s.def.openRouter && s.def.multi) c.appendChild(el("span", "up-c-label", s.def.slotLabel || s.def.label));
      c.appendChild(el("b", "", Math.round(s.pct) + "%"));
      if (s.def.openRouter) c.title = chartSeriesName(s) + " " + Math.round(s.pct) + "%";
      if (s.delta !== null) c.appendChild(el("span", s.delta > 0 ? "over" : s.delta < 0 ? "under" : "dim", "(" + signedDelta(s.delta) + ")"));
      if (s.knownReset) c.appendChild(el("span", "dim", "\u21bb " + shortResetText(s.w, now)));
      if (s.isPreview) {
        c.appendChild(el("span", "up-pcache-tag", t("previewCachedTag", previewAgeText(s.at, now))));
      } else if (s.old) {
        c.appendChild(el("span", "up-warnc", t("staleMin", Math.max(1, Math.round((now - s.at) / 60000)))));
      }
      return c;
    }
    function buildNoCacheCallout(slotInfo) {
      var c = el("div", "up-callout up-pcallout up-nocache-callout");
      c.hidden = true;
      c.setAttribute("data-preview-h", slotInfo.harness);
      c.setAttribute("data-preview-slot", slotInfo.slotId);
      c.style.left = "50%";
      c.style.top = "18%";
      c.appendChild(hbadge(slotInfo.def, true, slotInfo.def.short + "·" + slotInfo.slotLabel));
      c.appendChild(el("span", "dim", t("previewNoCache")));
      return c;
    }

