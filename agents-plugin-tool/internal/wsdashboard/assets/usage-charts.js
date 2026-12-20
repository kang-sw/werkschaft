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
