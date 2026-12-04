/* Plan Usage Popover Interactive Mockup
 * Models unified Harness -> Account -> Usage Row hierarchy & 0.75s Hold-to-Switch.
 */
(function (window, document) {
  "use strict";

  var HOLD_DURATION_MS = 750;
  var SVGNS = "http://www.w3.org/2000/svg";
  var DUR = { five_hour: 5 * 3600000, seven_day: 7 * 86400000 };

  var DEFS = [
    { k: "claude", short: "Cl", name: "Claude", harness: "claude", group: "" },
    { k: "codex", short: "Cx", name: "Codex / GPT", harness: "codex", group: "" },
    { k: "agyg", short: "Ag·G", name: "Gemini Models", harness: "agy", group: "gemini" },
    { k: "agyc", short: "Ag·C", name: "Claude / GPT", harness: "agy", group: "claude_gpt" }
  ];

  var HARNESS_LABELS = {
    claude: "Claude",
    codex: "Codex",
    agy: "Antigravity",
    "pi-rpc": "Pi"
  };

  var state = {
    viewMode: "after",     // "after" | "before"
    scenario: "mixed",     // "mixed" | "single" | "expanded"
    cacheMode: "full",     // "full" | "partial"
    theme: "dark",         // "dark" | "light"
    chartMode: "progress", // "progress" | "timeline"
    legendOpen: false,
    sessOpen: false,
    confirmConv: null,
    usageData: null,
    accountData: null,
    focusKey: null,
    focusLocked: false,
    previewState: null,    // { harness, slotId, group }
    promotedKey: null,     // `${harness}|${slotId}`
    promotedTimer: 0,
    toastTimer: 0,
    bannerTimer: 0,
    hintTimers: Object.create(null),
    activeHints: Object.create(null) // `${harness}|${slotId}` -> true
  };

  var activeHold = null;
  var chartSerial = 0;
  var chartCache = null;

  function el(tag, cls, text) {
    var n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text !== undefined && text !== null) n.textContent = String(text);
    return n;
  }

  function svgNode(tag, attrs, text) {
    var n = document.createElementNS(SVGNS, tag);
    Object.keys(attrs || {}).forEach(function (k) {
      n.setAttribute(k, String(attrs[k]));
    });
    if (text !== undefined && text !== null) n.textContent = String(text);
    return n;
  }

  function hbadge(k, shortText, sm) {
    var n = el("span", "up-hb" + (sm ? " sm" : ""), shortText);
    n.setAttribute("data-k", k);
    return n;
  }

  function defForHarness(harness, group) {
    var g = group || "";
    for (var i = 0; i < DEFS.length; i++) {
      if (DEFS[i].harness === harness && DEFS[i].group === g) return DEFS[i];
    }
    if (harness === "pi-rpc") {
      return { k: "pi-rpc", short: "Pi", name: "Pi", harness: "pi-rpc", group: "", noQuota: true };
    }
    return null;
  }

  function slotsOf(harness) {
    var map = state.accountData && state.accountData.slots;
    return (map && Array.isArray(map[harness])) ? map[harness] : [];
  }

  function activeEntryOf(def) {
    var entries = (state.usageData && state.usageData.entries) || [];
    for (var i = 0; i < entries.length; i++) {
      if (entries[i].harness === def.harness && (entries[i].group || "") === def.group) {
        return entries[i];
      }
    }
    return null;
  }

  function signedDelta(n) {
    if (n === null || n === undefined) return "";
    return (n > 0 ? "+" : n < 0 ? "−" : "") + Math.abs(n) + "%";
  }

  function paceDelta(w, at) {
    if (!w || !w.resetsAt || !at) return null;
    var dur = DUR[w.kind] || DUR.seven_day;
    var elapsed = Math.max(0, Math.min(1, (at - (w.resetsAt - dur)) / dur));
    return Math.round(w.percent - elapsed * 100);
  }

  function remainText(ms) {
    var m = Math.max(0, Math.round(ms / 60000));
    if (m < 60) return m + "m";
    if (m < 1440) return Math.floor(m / 60) + "h " + (m % 60) + "m";
    return Math.floor(m / 1440) + "d " + Math.floor((m % 1440) / 60) + "h";
  }

  function shortResetText(w, now) {
    if (!w || !w.resetsAt) return "알 수 없음";
    if (w.kind === "five_hour") return remainText(w.resetsAt - now);
    return new Intl.DateTimeFormat("ko", {
      weekday: "short",
      hour: "2-digit",
      minute: "2-digit",
      hour12: false
    }).format(new Date(w.resetsAt));
  }

  function ageText(at, now) {
    if (!at) return "";
    var mins = Math.max(0, Math.floor((now - at) / 60000));
    if (mins < 1) return "방금";
    if (mins < 60) return mins + "분 전";
    return Math.floor(mins / 60) + "시간 전";
  }

  function buildQuotaCell(def, w, asOf, now, extraLabel) {
    var cell = el("div", "up-nc");
    cell.setAttribute("data-kind", w ? w.kind : "");
    if (!w) {
      var emptyTop = el("div", "up-nc-t");
      emptyTop.appendChild(el("span", "up-nc-k", extraLabel || "—"));
      emptyTop.appendChild(el("span", "up-nc-n dim", "—"));
      cell.appendChild(emptyTop);
      return cell;
    }

    var dur = DUR[w.kind] || DUR.seven_day;
    var start = w.resetsAt ? (w.resetsAt - dur) : 0;
    var knownReset = w.resetsAt > 0;
    var elapsedNow = knownReset ? Math.max(0, Math.min(1, (now - start) / dur)) : 0;
    var delta = knownReset ? paceDelta(w, w.asOf || asOf || now) : null;

    var top = el("div", "up-nc-t");
    top.appendChild(el("span", "up-nc-k", w.kind === "five_hour" ? "5H" : "7D"));
    top.appendChild(el("span", "up-nc-n", Math.round(w.percent) + "%"));
    if (delta !== null) {
      top.appendChild(el("span", "up-nc-p " + (delta > 0 ? "over" : delta < 0 ? "under" : ""), signedDelta(delta)));
    }
    top.appendChild(el("span", "up-nc-r", "↻ " + shortResetText(w, now)));
    cell.appendChild(top);

    var mg = el("div", "up-mg");
    mg.style.setProperty("--kc", "var(--k-" + def.k + ")");
    var elPct = elapsedNow * 100;
    var p = Math.max(0, Math.min(100, w.percent));
    var f1 = el("i", "f1");
    f1.style.width = (knownReset ? Math.min(p, elPct) : p).toFixed(1) + "%";
    mg.appendChild(f1);
    if (knownReset && p > elPct) {
      var f2 = el("i", "f2");
      f2.style.left = elPct.toFixed(1) + "%";
      f2.style.width = (p - elPct).toFixed(1) + "%";
      mg.appendChild(f2);
    }
    if (knownReset) {
      var nw = el("i", "nw");
      nw.style.left = elPct.toFixed(1) + "%";
      mg.appendChild(nw);
    }
    cell.appendChild(mg);
    return cell;
  }

  /* ---- Chart Data & SVG Renderer ---- */
  function buildSeries(def, entry, w, history, now, previewInfo) {
    if (!entry || !w) return null;
    var dur = DUR[w.kind] || DUR.seven_day;
    var reset = w.resetsAt || 0;
    var start = reset - dur;
    var at = w.asOf || entry.asOf || now;
    var samples = ((history && history.samples) || []).filter(function (s) {
      return s.harness === def.harness && (s.group || "") === def.group && s.kind === w.kind;
    });
    if (!samples.length) {
      samples = [{ asOf: at, percent: w.percent }];
    }
    samples = samples.slice().sort(function (a, b) { return a.asOf - b.asOf; });
    return {
      def: def,
      w: w,
      kind: w.kind,
      dur: dur,
      start: start,
      reset: reset,
      knownReset: reset > 0,
      at: at,
      pct: w.percent,
      delta: paceDelta(w, at),
      samples: samples,
      isPreview: !!(previewInfo && previewInfo.isPreview),
      slotId: previewInfo ? previewInfo.slotId : "",
      slotLabel: previewInfo ? previewInfo.slotLabel : ""
    };
  }

  function pinWidth(txt) {
    return Math.max(24, Array.from(String(txt || "")).length * 6.1 + 10);
  }

  function pinStyle(def) {
    if (def.k === "codex") {
      return { bg: "var(--k-codex-bg)", fg: "var(--k-codex-fg)", stroke: "var(--k-codex-stroke)" };
    }
    return { bg: "var(--k-" + def.k + ")", fg: "#ffffff", stroke: "none" };
  }

  function pinGroup(def, x, ly, w, text, aria) {
    var st = pinStyle(def);
    var g = svgNode("g", {
      "class": "up-pin",
      "data-k": def.k,
      tabindex: "0",
      role: "button",
      "aria-label": aria,
      transform: "translate(" + x.toFixed(1) + "," + (ly - 7.5).toFixed(1) + ")"
    });
    g.appendChild(svgNode("rect", {
      "class": "up-pb",
      width: w,
      height: 15,
      rx: 4,
      fill: st.bg,
      stroke: st.stroke,
      "stroke-width": st.stroke === "none" ? 0 : 1
    }));
    g.appendChild(svgNode("text", {
      x: (w / 2).toFixed(1),
      y: "10.6",
      "text-anchor": "middle",
      fill: st.fg
    }, text));
    return g;
  }

  function separatePins(items, minY, maxY, gap) {
    items.forEach(function (it) { it.ly = it.y; });
    for (var iter = 0; iter < 14; iter++) {
      var moved = false;
      items.sort(function (a, b) { return a.ly - b.ly; });
      for (var i = 0; i < items.length; i++) {
        for (var j = i + 1; j < items.length; j++) {
          var a = items[i], b = items[j];
          var overlapX = a.x < b.x + b.w && b.x < a.x + a.w;
          if (overlapX && b.ly - a.ly < gap) {
            var d = (gap - (b.ly - a.ly)) / 2;
            a.ly -= d;
            b.ly += d;
            moved = true;
          }
        }
      }
      items.forEach(function (it) {
        it.ly = Math.max(minY, Math.min(maxY, it.ly));
      });
      if (!moved) break;
    }
  }

  function pathD(pts) {
    return pts.map(function (p, i) {
      return (i ? "L" : "M") + p.x.toFixed(1) + " " + p.y.toFixed(1);
    }).join("");
  }

  function buildCallout(s, xPct, yPct, now) {
    var cls = "up-callout" + (s.isPreview ? " up-pcallout" : "");
    if (!s.isPreview && xPct > 62) cls += " flip-x";
    if (yPct < 26) cls += " flip-y";
    var c = el("div", cls);
    c.hidden = true;
    c.style.left = s.isPreview ? "50%" : (Math.max(8, Math.min(92, xPct)).toFixed(1) + "%");
    c.style.top = Math.max(8, Math.min(86, yPct)).toFixed(1) + "%";
    var badgeTxt = s.isPreview ? (s.def.short + "·" + s.slotLabel) : s.def.short;
    c.appendChild(hbadge(s.def.k, badgeTxt, true));
    c.appendChild(el("b", "", Math.round(s.pct) + "%"));
    if (s.delta !== null) {
      c.appendChild(el("span", s.delta > 0 ? "over" : s.delta < 0 ? "under" : "dim", "(" + signedDelta(s.delta) + ")"));
    }
    c.appendChild(el("span", "dim", "↻ " + shortResetText(s.w, now)));
    if (s.isPreview) {
      c.appendChild(el("span", "up-pcache-tag", "미리보기 · " + ageText(s.at, now)));
    }
    return c;
  }

  function buildNoCacheCallout(def, slot) {
    var c = el("div", "up-callout up-pcallout up-nocache-callout");
    c.hidden = true;
    c.style.left = "50%";
    c.style.top = "18%";
    c.appendChild(hbadge(def.k, def.short + "·" + slot.label, true));
    c.appendChild(el("span", "dim", "미조회 · 0.75초 전환 시 갱신"));
    return c;
  }

  function renderChartPanel(kind, activeSeriesList, previewSeriesList, uncachedPreviews, now) {
    var W = 456;
    var isTimeline = state.chartMode === "timeline";
    var H = 126;
    var stage = el("div", "up-cstage");
    var cache = {
      focusLayers: [],
      seriesLayers: [],
      pinLayers: [],
      previewLayers: [],
      callouts: []
    };

    if (!isTimeline) {
      // Mode A: Progress % (Elapsed % -> Usage %)
      var x0 = 28, x1 = W - 44, y0 = 14, y1 = H - 22;
      var X = function (e) { return x0 + Math.max(0, Math.min(1, e)) * (x1 - x0); };
      var Y = function (p) { return y1 - (Math.max(0, Math.min(100, p)) / 100) * (y1 - y0); };

      var baseSvg = svgNode("svg", { "class": "up-csvg up-clayer-base", viewBox: "0 0 " + W + " " + H, "aria-hidden": "true" });
      baseSvg.appendChild(svgNode("polygon", { "class": "up-wash", points: x0 + "," + y1 + " " + x1 + "," + y0 + " " + x0 + "," + y0 }));
      [0, 50, 100].forEach(function (p) {
        baseSvg.appendChild(svgNode("line", { "class": "usage-grid", x1: x0, x2: x1, y1: Y(p), y2: Y(p) }));
        baseSvg.appendChild(svgNode("text", { x: p === 0 ? 18 : p === 50 ? 12 : 4, y: Y(p) + 3 }, String(p)));
      });
      [0, 50, 100].forEach(function (p, i) {
        if (i) baseSvg.appendChild(svgNode("line", { "class": "usage-day-grid", x1: X(p / 100), x2: X(p / 100), y1: y0, y2: y1 }));
        baseSvg.appendChild(svgNode("text", { x: X(p / 100), y: H - 7, "text-anchor": i === 0 ? "start" : i === 2 ? "end" : "middle" }, p + "%"));
      });
      baseSvg.appendChild(svgNode("path", { "class": "usage-ideal", d: "M" + x0 + " " + y1 + "L" + x1 + " " + y0, "stroke-dasharray": "4 4" }));
      stage.appendChild(baseSvg);

      var clipPoly = x0 + "," + y1 + " " + x1 + "," + y0 + " " + x1 + ",0 " + x0 + ",0";
      var pins = [];
      var items = activeSeriesList.map(function (s) {
        var xy = s.samples.map(function (pt) {
          var e = (pt.asOf - s.start) / s.dur;
          return { x: X(e), y: Y(pt.percent) };
        });
        var dot = xy[xy.length - 1];
        var pw = pinWidth(s.def.short);
        var px = dot.x + 8;
        if (px + pw > W - 2) px = Math.max(x0 + 2, dot.x - pw - 8);
        var pin = { s: s, x: px, y: dot.y, w: pw, leftSide: px < dot.x };
        pins.push(pin);
        cache.callouts.push({ pH: null, pS: null, k: s.def.k, el: buildCallout(s, dot.x / W * 100, dot.y / H * 100, now) });
        return { s: s, xy: xy, dot: dot, pin: pin };
      });
      separatePins(pins, y0, y1 - 2, 16);

      items.forEach(function (it) {
        var s = it.s, col = "var(--k-" + s.def.k + ")";
        var focusSvg = svgNode("svg", { "class": "up-csvg up-clayer up-clayer-focus", viewBox: "0 0 " + W + " " + H, "data-k": s.def.k });
        var cid = "clip-" + (++chartSerial);
        var defsEl = svgNode("defs"), cp = svgNode("clipPath", { id: cid });
        cp.appendChild(svgNode("polygon", { points: clipPoly }));
        defsEl.appendChild(cp);
        focusSvg.appendChild(defsEl);

        var d = pathD(it.xy);
        var areaD = d + "L" + it.dot.x.toFixed(1) + " " + y1 + "L" + it.xy[0].x.toFixed(1) + " " + y1 + "Z";
        focusSvg.appendChild(svgNode("path", { "class": "usage-area", d: areaD, fill: col }));
        focusSvg.appendChild(svgNode("path", { "class": "usage-excess", d: areaD, fill: "var(--wb-fail)", "clip-path": "url(#" + cid + ")" }));
        focusSvg.appendChild(svgNode("path", { "class": "up-focus-actual", d: d, stroke: col, "stroke-width": 2.6 }));
        focusSvg.appendChild(svgNode("rect", {
          x: (it.pin.x - 0.8).toFixed(1), y: (it.pin.ly - 8.3).toFixed(1),
          width: (it.pin.w + 1.6).toFixed(1), height: "16.6", rx: "4.5",
          fill: "none", stroke: "var(--wb-fg)", "stroke-width": "1.2"
        }));
        stage.appendChild(focusSvg);
        cache.focusLayers.push({ k: s.def.k, el: focusSvg });

        var serSvg = svgNode("svg", { "class": "up-csvg up-clayer up-clayer-ser", viewBox: "0 0 " + W + " " + H, "data-k": s.def.k });
        serSvg.appendChild(svgNode("path", { "class": "usage-actual", d: d, stroke: col, "stroke-width": 1.9 }));
        serSvg.appendChild(svgNode("circle", { "class": "usage-point", cx: it.dot.x.toFixed(1), cy: it.dot.y.toFixed(1), r: 3.8, fill: col }));
        var lx1 = it.pin.leftSide ? it.dot.x - 4 : it.dot.x + 4;
        var lx2 = it.pin.leftSide ? it.pin.x + it.pin.w : it.pin.x;
        serSvg.appendChild(svgNode("line", { "class": "up-leader", x1: lx1.toFixed(1), y1: it.dot.y.toFixed(1), x2: lx2.toFixed(1), y2: it.pin.ly.toFixed(1) }));
        stage.appendChild(serSvg);
        cache.seriesLayers.push({ k: s.def.k, el: serSvg });

        var pinSvg = svgNode("svg", { "class": "up-csvg up-clayer up-clayer-pin", viewBox: "0 0 " + W + " " + H, "data-k": s.def.k });
        pinSvg.appendChild(pinGroup(s.def, it.pin.x, it.pin.ly, it.pin.w, s.def.short, s.def.name + " " + Math.round(s.pct) + "%"));
        stage.appendChild(pinSvg);
        cache.pinLayers.push({ k: s.def.k, el: pinSvg });
      });

      // Inactive account preview layers
      previewSeriesList.forEach(function (ps) {
        var col = "var(--k-" + ps.def.k + ")";
        var xy = ps.samples.map(function (pt) {
          return { x: X((pt.asOf - ps.start) / ps.dur), y: Y(pt.percent) };
        });
        var dot = xy[xy.length - 1];
        var pSvg = svgNode("svg", {
          "class": "up-csvg up-clayer up-clayer-preview",
          viewBox: "0 0 " + W + " " + H,
          "data-preview-h": ps.def.harness,
          "data-preview-slot": ps.slotId,
          "data-preview-g": ps.def.group
        });
        pSvg.appendChild(svgNode("path", { "class": "usage-actual", d: pathD(xy), stroke: col, "stroke-width": 2, "stroke-dasharray": "4 3" }));
        pSvg.appendChild(svgNode("circle", { "class": "usage-point", cx: dot.x.toFixed(1), cy: dot.y.toFixed(1), r: 3.8, fill: col }));
        var pText = ps.def.short + "·" + ps.slotLabel;
        var pw = pinWidth(pText);
        var px = dot.x + 8;
        if (px + pw > W - 2) px = Math.max(x0 + 2, dot.x - pw - 8);
        var leftSide = px < dot.x;
        pSvg.appendChild(svgNode("line", {
          "class": "up-leader",
          "stroke-dasharray": "3 2",
          x1: (leftSide ? dot.x - 4 : dot.x + 4).toFixed(1), y1: dot.y.toFixed(1),
          x2: (leftSide ? px + pw : px).toFixed(1), y2: dot.y.toFixed(1)
        }));
        pSvg.appendChild(pinGroup(ps.def, px, Math.max(y0, Math.min(y1 - 2, dot.y)), pw, pText, pText));
        stage.appendChild(pSvg);
        cache.previewLayers.push({ h: ps.def.harness, slot: ps.slotId, g: ps.def.group, el: pSvg });
        cache.callouts.push({ pH: ps.def.harness, pS: ps.slotId, pG: ps.def.group, k: null, el: buildCallout(ps, dot.x / W * 100, dot.y / H * 100, now) });
      });
    } else {
      // Mode B: Timeline · Gantt
      var x0b = 42, x1b = W - 12, yt = 14, lh = 10, ls = 13.5;
      var laneCount = Math.max(1, activeSeriesList.length);
      var yEnd = H - 18, ly0 = yEnd - laneCount * ls + 2, yb = ly0 - 11;
      var D0 = activeSeriesList.length ? Math.min.apply(null, activeSeriesList.map(function (s) { return s.start; })) : (now - DUR[kind]);
      var D1 = activeSeriesList.length ? Math.max.apply(null, activeSeriesList.map(function (s) { return s.reset; })) : now;
      if (D1 <= D0) D1 = D0 + DUR[kind];
      var Xb = function (ts) { return x0b + ((ts - D0) / (D1 - D0)) * (x1b - x0b); };
      var Yb = function (p) { return yb - (Math.max(0, Math.min(100, p)) / 100) * (yb - yt); };
      var nowX = Math.max(x0b, Math.min(x1b, Xb(now)));

      var baseSvgB = svgNode("svg", { "class": "up-csvg up-clayer-base", viewBox: "0 0 " + W + " " + H, "aria-hidden": "true" });
      baseSvgB.appendChild(svgNode("rect", { "class": "up-fut", x: nowX.toFixed(1), y: yt - 4, width: Math.max(0, x1b - nowX).toFixed(1), height: yEnd - yt + 4 }));
      [0, 50, 100].forEach(function (p) {
        baseSvgB.appendChild(svgNode("line", { "class": "usage-grid", x1: x0b, x2: x1b, y1: Yb(p), y2: Yb(p) }));
        baseSvgB.appendChild(svgNode("text", { x: p === 0 ? 32 : p === 50 ? 26 : 16, y: Yb(p) + 3 }, String(p)));
      });
      baseSvgB.appendChild(svgNode("line", { "class": "usage-now", x1: nowX.toFixed(1), x2: nowX.toFixed(1), y1: yt - 2, y2: yEnd, "stroke-dasharray": "2 3" }));
      baseSvgB.appendChild(svgNode("text", { "class": "usage-now-label", x: nowX.toFixed(1), y: yt - 4, "text-anchor": "middle" }, "현재"));
      var fmt = kind === "five_hour"
        ? function (ts) { return new Date(ts).toLocaleTimeString("ko", { hour: "2-digit", minute: "2-digit", hour12: false }); }
        : function (ts) { var d = new Date(ts); return (d.getMonth() + 1) + "/" + d.getDate(); };
      baseSvgB.appendChild(svgNode("text", { x: x0b, y: H - 5, "text-anchor": "start" }, fmt(D0)));
      baseSvgB.appendChild(svgNode("text", { x: x1b, y: H - 5, "text-anchor": "end" }, fmt(D1)));
      stage.appendChild(baseSvgB);

      var pinsB = [];
      var itemsB = activeSeriesList.map(function (s, idx) {
        var xy = s.samples.map(function (pt) { return { x: Xb(pt.asOf), y: Yb(pt.percent) }; });
        var dot = xy[xy.length - 1];
        var pw = pinWidth(s.def.short);
        var px = dot.x + 8;
        if (px + pw > W - 2) px = Math.max(x0b + 2, dot.x - pw - 8);
        var pin = { s: s, x: px, y: dot.y, w: pw, leftSide: px < dot.x };
        pinsB.push(pin);
        cache.callouts.push({ pH: null, pS: null, k: s.def.k, el: buildCallout(s, dot.x / W * 100, dot.y / H * 100, now) });
        return { s: s, xy: xy, dot: dot, pin: pin, laneY: ly0 + idx * ls };
      });
      separatePins(pinsB, yt, yb - 2, 15);

      var laneYByK = {};
      itemsB.forEach(function (it) {
        var s = it.s, col = "var(--k-" + s.def.k + ")";
        laneYByK[s.def.k] = it.laneY;
        var xs = Xb(s.start), xe = Xb(s.reset), trkW = Math.max(2, xe - xs);

        var focusSvg = svgNode("svg", { "class": "up-csvg up-clayer up-clayer-focus", viewBox: "0 0 " + W + " " + H, "data-k": s.def.k });
        var d = pathD(it.xy);
        var areaD = d + "L" + it.dot.x.toFixed(1) + " " + yb + "L" + it.xy[0].x.toFixed(1) + " " + yb + "Z";
        focusSvg.appendChild(svgNode("path", { "class": "usage-area", d: areaD, fill: col }));
        focusSvg.appendChild(svgNode("path", { "class": "up-focus-actual", d: d, stroke: col, "stroke-width": 2.4 }));
        focusSvg.appendChild(svgNode("rect", { x: xs.toFixed(1), y: it.laneY, width: trkW.toFixed(1), height: lh, rx: lh / 2, fill: "none", stroke: "var(--wb-fg)", "stroke-width": 1, "stroke-opacity": ".55" }));
        stage.appendChild(focusSvg);
        cache.focusLayers.push({ k: s.def.k, el: focusSvg });

        var serSvg = svgNode("svg", { "class": "up-csvg up-clayer up-clayer-ser", viewBox: "0 0 " + W + " " + H, "data-k": s.def.k });
        serSvg.appendChild(svgNode("path", { "class": "usage-actual", d: d, stroke: col, "stroke-width": 1.8 }));
        serSvg.appendChild(svgNode("circle", { "class": "usage-point", cx: it.dot.x.toFixed(1), cy: it.dot.y.toFixed(1), r: 3.5, fill: col }));

        // Gantt lane tag + bar
        var st = pinStyle(s.def), tagW = pinWidth(s.def.short);
        var gl = svgNode("g", { "class": "up-gl", "data-k": s.def.k });
        gl.appendChild(svgNode("rect", { x: 2, y: it.laneY, width: tagW, height: lh, rx: 3.5, fill: st.bg, stroke: st.stroke, "stroke-width": st.stroke === "none" ? 0 : 1 }));
        gl.appendChild(svgNode("text", { x: (2 + tagW / 2).toFixed(1), y: (it.laneY + 8).toFixed(1), "text-anchor": "middle", fill: st.fg, "class": "up-gl-tag" }, s.def.short));
        gl.appendChild(svgNode("rect", { x: xs.toFixed(1), y: it.laneY, width: trkW.toFixed(1), height: lh, rx: lh / 2, fill: "color-mix(in srgb, " + col + " 18%, transparent)" }));
        var fe = xs + (s.pct / 100) * trkW;
        var baseW = Math.max(0, Math.min(fe, nowX) - xs);
        gl.appendChild(svgNode("rect", { x: xs.toFixed(1), y: it.laneY, width: baseW.toFixed(1), height: lh, rx: lh / 2, fill: col }));
        if (fe > nowX) {
          gl.appendChild(svgNode("rect", { x: nowX.toFixed(1), y: it.laneY, width: Math.max(0, fe - nowX).toFixed(1), height: lh, rx: 2, fill: "var(--wb-fail)", opacity: ".9" }));
        }
        serSvg.appendChild(gl);
        stage.appendChild(serSvg);
        cache.seriesLayers.push({ k: s.def.k, el: serSvg });

        var pinSvg = svgNode("svg", { "class": "up-csvg up-clayer up-clayer-pin", viewBox: "0 0 " + W + " " + H, "data-k": s.def.k });
        pinSvg.appendChild(pinGroup(s.def, it.pin.x, it.pin.ly, it.pin.w, s.def.short, s.def.name + " " + Math.round(s.pct) + "%"));
        stage.appendChild(pinSvg);
        cache.pinLayers.push({ k: s.def.k, el: pinSvg });
      });

      previewSeriesList.forEach(function (ps) {
        var col = "var(--k-" + ps.def.k + ")";
        var xy = ps.samples.map(function (pt) {
          return { x: Math.max(x0b, Math.min(x1b, Xb(pt.asOf))), y: Yb(pt.percent) };
        });
        var dot = xy[xy.length - 1];
        var pSvg = svgNode("svg", {
          "class": "up-csvg up-clayer up-clayer-preview",
          viewBox: "0 0 " + W + " " + H,
          "data-preview-h": ps.def.harness,
          "data-preview-slot": ps.slotId,
          "data-preview-g": ps.def.group
        });
        pSvg.appendChild(svgNode("path", { "class": "usage-actual", d: pathD(xy), stroke: col, "stroke-width": 1.9, "stroke-dasharray": "4 3" }));
        pSvg.appendChild(svgNode("circle", { "class": "usage-point", cx: dot.x.toFixed(1), cy: dot.y.toFixed(1), r: 3.6, fill: col }));
        var py = laneYByK[ps.def.k];
        if (py !== undefined) {
          var pxs = Math.max(x0b, Math.min(x1b, Xb(ps.start))), pxe = Math.max(pxs + 6, Math.min(x1b, Xb(ps.reset)));
          pSvg.appendChild(svgNode("rect", {
            x: pxs.toFixed(1), y: py, width: (pxe - pxs).toFixed(1), height: lh, rx: lh / 2,
            fill: "color-mix(in srgb, " + col + " 20%, transparent)", stroke: col, "stroke-width": 1.1, "stroke-dasharray": "3 2"
          }));
        }
        stage.appendChild(pSvg);
        cache.previewLayers.push({ h: ps.def.harness, slot: ps.slotId, g: ps.def.group, el: pSvg });
        cache.callouts.push({ pH: ps.def.harness, pS: ps.slotId, pG: ps.def.group, k: null, el: buildCallout(ps, dot.x / W * 100, dot.y / H * 100, now) });
      });
    }

    uncachedPreviews.forEach(function (up) {
      cache.callouts.push({
        pH: up.def.harness, pS: up.slot.id, pG: up.def.group, k: null,
        el: buildNoCacheCallout(up.def, up.slot)
      });
    });

    return { stage: stage, cache: cache };
  }

  function drawCharts() {
    var box = document.getElementById("up-charts");
    box.textContent = "";
    chartCache = { focusLayers: [], seriesLayers: [], pinLayers: [], previewLayers: [], callouts: [] };
    var now = window.MockUsageApi.getNow();
    var uData = state.usageData;
    var grid = el("div", "up-cgrid");
    box.appendChild(grid);

    [["five_hour", "5시간 (5H)"], ["seven_day", "주간 (7D)"]].forEach(function (cfg) {
      var kind = cfg[0], title = cfg[1];
      var panel = el("div", "up-cpanel");
      var head = el("div", "up-cp-h");
      head.appendChild(el("span", "up-cp-t", title));
      head.appendChild(el("span", "up-cp-s", state.chartMode === "progress" ? "윈도우 경과 % → 사용 %" : "wall-clock · 리셋 간트"));
      panel.appendChild(head);

      var body = el("div", "up-cp-body");
      var activeSeriesList = [];
      var previewSeriesList = [];
      var uncachedPreviews = [];

      DEFS.forEach(function (def) {
        var entry = activeEntryOf(def);
        if (entry) {
          var hist = def.harness === "agy" ? uData.agyHistory : uData.history;
          var win = (entry.windows || []).filter(function (w) { return w.kind === kind; })[0];
          var s = buildSeries(def, entry, win, hist, now, null);
          if (s) activeSeriesList.push(s);
        }
        var slots = slotsOf(def.harness);
        slots.forEach(function (slot) {
          if (slot.active) return;
          var pRec = uData.slotPreviews && uData.slotPreviews[def.harness] && uData.slotPreviews[def.harness][slot.id];
          if (!pRec || !pRec.cached) {
            uncachedPreviews.push({ def: def, slot: slot });
            return;
          }
          var srcRec = def.harness === "agy" ? (pRec.groups && pRec.groups[def.group]) : pRec;
          if (!srcRec) return;
          var pw = (srcRec.windows || []).filter(function (w) { return w.kind === kind; })[0];
          var ps = buildSeries(def, srcRec, pw, { samples: srcRec.samples || [] }, now, {
            isPreview: true,
            slotId: slot.id,
            slotLabel: slot.label
          });
          if (ps) previewSeriesList.push(ps);
        });
      });

      var res = renderChartPanel(kind, activeSeriesList, previewSeriesList, uncachedPreviews, now);
      body.appendChild(res.stage);
      res.cache.callouts.forEach(function (c) { body.appendChild(c.el); });
      panel.appendChild(body);
      grid.appendChild(panel);

      chartCache.focusLayers = chartCache.focusLayers.concat(res.cache.focusLayers);
      chartCache.seriesLayers = chartCache.seriesLayers.concat(res.cache.seriesLayers);
      chartCache.pinLayers = chartCache.pinLayers.concat(res.cache.pinLayers);
      chartCache.previewLayers = chartCache.previewLayers.concat(res.cache.previewLayers);
      chartCache.callouts = chartCache.callouts.concat(res.cache.callouts);
    });
  }

  function applyChartVisualState() {
    if (!chartCache) return;
    var p = state.previewState;
    var pKeys = [];
    if (p) {
      if (p.harness === "agy") {
        if (p.group === "gemini") pKeys = ["agyg"];
        else if (p.group === "claude_gpt") pKeys = ["agyc"];
        else pKeys = ["agyg", "agyc"];
      } else {
        var d = defForHarness(p.harness, "");
        if (d && !d.noQuota) pKeys = [d.k];
      }
    }
    var hasPreview = !!(p && pKeys.length);
    var f = hasPreview ? null : state.focusKey;

    chartCache.focusLayers.forEach(function (it) {
      it.el.classList.toggle("is-focus", !!f && it.k === f);
    });
    chartCache.seriesLayers.forEach(function (it) {
      var dim = (!!f && it.k !== f) || (hasPreview && pKeys.indexOf(it.k) < 0);
      it.el.classList.toggle("is-preview-base", hasPreview && pKeys.indexOf(it.k) >= 0);
      it.el.classList.toggle("is-dim", dim);
    });
    chartCache.pinLayers.forEach(function (it) {
      var dim = (!!f && it.k !== f) || (hasPreview && pKeys.indexOf(it.k) < 0);
      it.el.classList.toggle("is-preview-base", hasPreview && pKeys.indexOf(it.k) >= 0);
      it.el.classList.toggle("is-dim", dim);
    });
    chartCache.previewLayers.forEach(function (it) {
      var match = hasPreview && it.h === p.harness && it.slot === p.slotId && (!p.group || it.g === p.group);
      it.el.classList.toggle("is-preview-on", match);
    });
    chartCache.callouts.forEach(function (it) {
      if (it.pH) {
        var showP = hasPreview && it.pH === p.harness && it.pS === p.slotId && (!p.group || !it.pG || it.pG === p.group);
        // For full Antigravity block hover (no specific group), show Gemini callout to avoid two overlapping center callouts
        if (showP && p.harness === "agy" && !p.group && it.pG === "claude_gpt") showP = false;
        it.el.hidden = !showP;
      } else {
        it.el.hidden = !(!!f && it.k === f);
      }
    });

    // Also sync row focus/dim classes
    var rows = document.querySelectorAll("#up-grp1 [data-focus-k]");
    for (var i = 0; i < rows.length; i++) {
      var rk = rows[i].getAttribute("data-focus-k");
      rows[i].classList.toggle("is-focus", !!f && rk === f);
      rows[i].classList.toggle("is-dim", (!!f && rk !== f) || (hasPreview && pKeys.indexOf(rk) < 0));
    }
  }

  function setFocus(k) {
    if (state.focusKey === k && !state.previewState) return;
    state.previewState = null;
    state.focusKey = k;
    applyChartVisualState();
  }

  function setPreview(harness, slotId, group) {
    if (!harness || !slotId) {
      if (!state.previewState) return;
      state.previewState = null;
      applyChartVisualState();
      return;
    }
    var cur = state.previewState;
    if (cur && cur.harness === harness && cur.slotId === slotId && (cur.group || "") === (group || "")) return;
    state.previewState = { harness: harness, slotId: slotId, group: group || "" };
    applyChartVisualState();
  }

  /* ---- Toast & API Log Feedback ---- */
  function showToast(msg, apiInfo) {
    var layer = document.getElementById("up-toast-layer");
    layer.textContent = "";
    var toast = el("div", "up-mock-toast");
    toast.appendChild(el("span", "up-mock-toast-dot"));
    toast.appendChild(el("span", "", msg));
    if (apiInfo) {
      toast.appendChild(el("span", "up-mock-toast-meta", apiInfo));
    }
    layer.appendChild(toast);
    if (state.toastTimer) window.clearTimeout(state.toastTimer);
    state.toastTimer = window.setTimeout(function () {
      state.toastTimer = 0;
      layer.textContent = "";
    }, 3600);
  }

  function showBanner(msg, tone) {
    var b = document.getElementById("up-banner");
    b.className = "up-banner" + (tone ? " " + tone : "");
    b.textContent = msg;
    b.hidden = false;
    if (state.bannerTimer) window.clearTimeout(state.bannerTimer);
    state.bannerTimer = window.setTimeout(function () {
      state.bannerTimer = 0;
      b.hidden = true;
    }, 4500);
  }

  function updateApiLogBar() {
    var box = document.getElementById("mock-api-log");
    var last = window.MockUsageApi.getLastApiCall();
    if (!last) {
      box.textContent = "";
      box.appendChild(el("span", "mock-api-empty", "API 대기 중 — 계정을 0.75초 길게 눌러 POST /api/account/slots/switch 확인"));
      return;
    }
    box.textContent = "";
    box.appendChild(el("span", "mock-api-pill", "200 OK"));
    box.appendChild(el("span", "", last.method + " " + last.path + " " + JSON.stringify(last.body)));
  }

  /* ---- 0.75s Press-and-Hold Controller ---- */
  function createHoldChrome() {
    var frag = document.createDocumentFragment();
    frag.appendChild(el("span", "up-hold-wash"));
    frag.appendChild(el("span", "up-hold-bar"));
    return frag;
  }

  function createHoldStatusSlot(isActive, key) {
    var wrap = el("span", "up-acct-status-inline");
    if (isActive) {
      wrap.appendChild(el("span", "up-acct-badge active", "활성"));
      return wrap;
    }

    wrap.appendChild(el("span", "up-hold-idle", "0.75초 길게 눌러 전환"));

    var ind = el("span", "up-hold-ind");
    var ring = svgNode("svg", { "class": "up-hold-ring", viewBox: "0 0 12 12", "aria-hidden": "true" });
    ring.appendChild(svgNode("circle", { "class": "up-hold-ring-bg", cx: "6", cy: "6", r: "4.5" }));
    ring.appendChild(svgNode("circle", { "class": "up-hold-ring-fg", cx: "6", cy: "6", r: "4.5" }));
    ind.appendChild(ring);
    ind.appendChild(el("span", "up-hold-ind-txt", "길게 눌러 전환…"));
    wrap.appendChild(ind);

    var hint = el("span", "up-hold-hint", "0.75초 길게 눌러 계정 전환");
    wrap.appendChild(hint);

    if (state.activeHints[key]) {
      wrap.setAttribute("data-hold-hint", "visible");
    }
    return wrap;
  }

  function showMicroHint(elNode, key) {
    if (!key) return;
    state.activeHints[key] = true;
    var statusSlot = elNode.querySelector(".up-acct-status-inline");
    if (statusSlot) statusSlot.setAttribute("data-hold-hint", "visible");
    if (state.hintTimers[key]) window.clearTimeout(state.hintTimers[key]);
    state.hintTimers[key] = window.setTimeout(function () {
      delete state.hintTimers[key];
      delete state.activeHints[key];
      var liveSlot = document.querySelector('[data-acct-key="' + key + '"] .up-acct-status-inline');
      if (liveSlot) liveSlot.removeAttribute("data-hold-hint");
    }, 2200);
  }

  function cancelActiveHold(showHintIfInside, inside) {
    if (!activeHold) return;
    var h = activeHold;
    activeHold = null;
    if (h.rafId) window.cancelAnimationFrame(h.rafId);
    if (h.el) {
      h.el.removeAttribute("data-hold-state");
      h.el.style.removeProperty("--hold-p");
      var txt = h.el.querySelector(".up-hold-ind-txt");
      if (txt) txt.textContent = "길게 눌러 전환…";
    }
    if (showHintIfInside && inside) {
      showMicroHint(h.el, h.key);
    }
  }

  function completeHold(h) {
    activeHold = null;
    if (h.rafId) window.cancelAnimationFrame(h.rafId);
    if (h.el) {
      h.el.removeAttribute("data-hold-state");
      h.el.style.removeProperty("--hold-p");
    }
    performSlotSwitch(h.harness, h.slotId, h.slotLabel, "hold");
  }

  function startHold(elNode, meta) {
    cancelActiveHold(false, false);
    var harness = elNode.getAttribute("data-harness");
    var slotId = elNode.getAttribute("data-slot-id");
    var slotLabel = elNode.getAttribute("data-slot-label") || slotId;
    var key = harness + "|" + slotId;
    delete state.activeHints[key];

    var h = {
      el: elNode,
      harness: harness,
      slotId: slotId,
      slotLabel: slotLabel,
      key: key,
      source: meta.source,
      pointerId: meta.pointerId,
      keyName: meta.keyName,
      startAt: performance.now(),
      rafId: 0
    };
    activeHold = h;
    elNode.setAttribute("data-hold-state", "holding");
    elNode.style.setProperty("--hold-p", "0");

    function tick(nowTs) {
      if (activeHold !== h) return;
      var elapsed = Math.max(0, nowTs - h.startAt);
      var p = Math.min(1, elapsed / HOLD_DURATION_MS);
      h.el.style.setProperty("--hold-p", p.toFixed(4));
      var txt = h.el.querySelector(".up-hold-ind-txt");
      if (txt) {
        txt.textContent = "길게 눌러 전환… " + Math.round(p * 100) + "%";
      }
      if (p >= 1) {
        completeHold(h);
        return;
      }
      h.rafId = window.requestAnimationFrame(tick);
    }
    h.rafId = window.requestAnimationFrame(tick);
  }

  function isInsideRect(node, x, y) {
    if (!node || !node.isConnected) return false;
    var r = node.getBoundingClientRect();
    return x >= r.left && x <= r.right && y >= r.top && y <= r.bottom;
  }

  function attachHoldHandlers(elNode) {
    elNode.addEventListener("pointerdown", function (e) {
      if (typeof e.button === "number" && e.button !== 0) return;
      if (e.ctrlKey || e.metaKey || e.altKey) return;
      if (e.target && e.target.closest && e.target.closest("a, button")) return;
      startHold(elNode, { source: "pointer", pointerId: e.pointerId });
    });

    elNode.addEventListener("keydown", function (e) {
      if (e.key !== " " && e.key !== "Enter") return;
      if (e.ctrlKey || e.metaKey || e.altKey) return;
      e.preventDefault();
      if (e.repeat) return;
      startHold(elNode, { source: "key", keyName: e.key });
    });
  }

  window.addEventListener("pointermove", function (e) {
    if (!activeHold || activeHold.source !== "pointer") return;
    if (activeHold.pointerId !== undefined && e.pointerId !== undefined && e.pointerId !== activeHold.pointerId) return;
    if (!isInsideRect(activeHold.el, e.clientX, e.clientY)) {
      cancelActiveHold(false, false);
    }
  }, true);

  window.addEventListener("pointerup", function (e) {
    if (!activeHold || activeHold.source !== "pointer") return;
    if (activeHold.pointerId !== undefined && e.pointerId !== undefined && e.pointerId !== activeHold.pointerId) return;
    var inside = isInsideRect(activeHold.el, e.clientX, e.clientY);
    cancelActiveHold(true, inside);
  }, true);

  window.addEventListener("pointercancel", function () {
    if (activeHold && activeHold.source === "pointer") {
      cancelActiveHold(false, false);
    }
  }, true);

  window.addEventListener("keyup", function (e) {
    if (!activeHold || activeHold.source !== "key" || e.key !== activeHold.keyName) return;
    e.preventDefault();
    cancelActiveHold(true, true);
  }, true);

  window.addEventListener("keydown", function (e) {
    if (activeHold && e.key === "Escape") {
      e.preventDefault();
      cancelActiveHold(false, false);
    }
  }, true);

  window.addEventListener("blur", function () {
    cancelActiveHold(false, false);
  });

  /* ---- Slot Switch & Data Refresh ---- */
  function performSlotSwitch(harness, slotId, slotLabel, via) {
    var hLabel = HARNESS_LABELS[harness] || harness;
    return window.MockUsageApi.switchSlot({ harness: harness, slot_id: slotId }).then(function (res) {
      state.promotedKey = harness + "|" + slotId;
      if (state.promotedTimer) window.clearTimeout(state.promotedTimer);
      state.promotedTimer = window.setTimeout(function () {
        state.promotedKey = null;
        state.promotedTimer = 0;
      }, 900);

      var msg = hLabel + " 활성 계정 전환: " + slotLabel;
      var meta = res.queued_count > 0
        ? ("세션 " + res.queued_count + "개 대기 · POST /api/account/slots/switch")
        : ((via === "hold" ? "0.75s hold · " : "") + "POST /api/account/slots/switch");

      showToast(msg, meta);
      updateApiLogBar();
      return reloadAllData();
    });
  }

  /* ---- Group 1 Renderers: After (New Unified Hierarchy) & Before (Inline Pills) ---- */
  function buildSlotQuotaCells(def, slot, now) {
    var pRec = state.usageData.slotPreviews &&
      state.usageData.slotPreviews[def.harness] &&
      state.usageData.slotPreviews[def.harness][slot.id];

    if (slot.active) {
      var actEntry = activeEntryOf(def);
      var w5 = actEntry && (actEntry.windows || []).filter(function (w) { return w.kind === "five_hour"; })[0];
      var w7 = actEntry && (actEntry.windows || []).filter(function (w) { return w.kind === "seven_day"; })[0];
      return {
        cached: true,
        c5: buildQuotaCell(def, w5, actEntry && actEntry.asOf, now, "5H"),
        c7: buildQuotaCell(def, w7, actEntry && actEntry.asOf, now, "7D")
      };
    }

    if (!pRec || !pRec.cached) {
      return { cached: false };
    }
    var srcRec = def.harness === "agy" ? (pRec.groups && pRec.groups[def.group]) : pRec;
    if (!srcRec) return { cached: false };
    var pw5 = (srcRec.windows || []).filter(function (w) { return w.kind === "five_hour"; })[0];
    var pw7 = (srcRec.windows || []).filter(function (w) { return w.kind === "seven_day"; })[0];
    return {
      cached: true,
      c5: buildQuotaCell(def, pw5, srcRec.asOf, now, "5H"),
      c7: buildQuotaCell(def, pw7, srcRec.asOf, now, "7D")
    };
  }

  function buildCollapsedSingleRow(def, slot, now) {
    var row = el("div", "up-hr");
    if (!def.noQuota) row.setAttribute("data-focus-k", def.k);
    var id = el("div", "up-hr-id");
    id.appendChild(hbadge(def.k, def.short, false));
    id.appendChild(el("span", "up-hr-name", def.name));
    if (def.noQuota) {
      id.appendChild(el("span", "up-pill sm", slot ? slot.label : "기본"));
    }
    row.appendChild(id);

    if (def.noQuota) {
      var st = el("div", "up-hr-status");
      st.appendChild(el("span", "", "멀티 프로바이더 · 플랜 한도 없음"));
      row.appendChild(st);
    } else {
      var cells = buildSlotQuotaCells(def, slot, now);
      row.appendChild(cells.c5);
      row.appendChild(cells.c7);
      row.addEventListener("mouseenter", function () {
        if (!state.focusLocked) setFocus(def.k);
      });
      row.addEventListener("mouseleave", function () {
        if (!state.focusLocked) setFocus(null);
      });
    }
    return row;
  }

  function buildMultiAccountHarness(harness, now) {
    var slots = slotsOf(harness);
    var def = defForHarness(harness, "");
    var hg = el("div", "up-hg");
    hg.setAttribute("data-harness", harness);

    var hh = el("div", "up-hg-h");
    hh.appendChild(hbadge(def.k, def.short, false));
    hh.appendChild(el("span", "up-hr-name", def.name));
    hh.appendChild(el("span", "up-hg-count", slots.length + "개 계정"));
    hh.appendChild(el("span", "up-hg-hint", "비활성 행 0.75초 꾹 눌러 전환"));
    hg.appendChild(hh);

    var kids = el("div", "up-hg-kids");
    slots.forEach(function (slot) {
      var key = harness + "|" + slot.id;
      var row = el("div", "up-acct-row" + (state.promotedKey === key ? " is-just-promoted" : ""));
      row.setAttribute("data-acct-key", key);
      row.setAttribute("data-harness", harness);
      row.setAttribute("data-slot-id", slot.id);
      row.setAttribute("data-slot-label", slot.label);
      row.setAttribute("data-active", String(!!slot.active));
      if (slot.active && !def.noQuota) row.setAttribute("data-focus-k", def.k);

      if (!slot.active) {
        row.setAttribute("data-hold-target", "true");
        row.setAttribute("role", "button");
        row.setAttribute("tabindex", "0");
        row.setAttribute("aria-label", def.name + " " + slot.label + " 계정으로 전환하려면 0.75초 길게 누르세요");
        row.appendChild(createHoldChrome());
        attachHoldHandlers(row);
      }

      var id = el("div", "up-acct-id");
      id.appendChild(el("span", "up-acct-dot"));
      id.appendChild(el("span", "up-acct-name", slot.label));
      id.appendChild(createHoldStatusSlot(!!slot.active, key));
      row.appendChild(id);

      if (def.noQuota) {
        var st = el("div", "up-hr-status");
        st.appendChild(el("span", "", "멀티 프로바이더 · 플랜 한도 없음"));
        row.appendChild(st);
      } else {
        var cells = buildSlotQuotaCells(def, slot, now);
        if (cells.cached) {
          row.appendChild(cells.c5);
          row.appendChild(cells.c7);
        } else {
          var nc = el("div", "up-acct-nocache");
          nc.appendChild(el("span", "up-hr-nocache", "미조회 · 전환 시 갱신"));
          nc.appendChild(el("span", "up-acct-nocache-tag", "비활성 캐시 없음"));
          row.appendChild(nc);
        }

        row.addEventListener("mouseenter", function () {
          if (state.focusLocked) return;
          if (slot.active) setFocus(def.k);
          else setPreview(harness, slot.id, "");
        });
        row.addEventListener("mouseleave", function () {
          if (state.focusLocked) return;
          if (slot.active) setFocus(null);
          else setPreview(null, null, "");
        });
      }

      kids.appendChild(row);
    });

    hg.appendChild(kids);
    return hg;
  }

  function buildAntigravityAfter(now) {
    var slots = slotsOf("agy");
    var defG = DEFS[2], defC = DEFS[3];
    var hg = el("div", "up-hg");
    hg.setAttribute("data-harness", "agy");

    var hh = el("div", "up-hg-h");
    hh.appendChild(hbadge("agy", "Ag", false));
    hh.appendChild(el("span", "up-hr-name", "Antigravity"));

    if (slots.length <= 1) {
      var onlySlot = slots[0] || { id: "default", label: "기본", active: true };
      hh.appendChild(el("span", "up-pill ok sm dot", "단일 계정"));
      hh.appendChild(el("span", "up-hg-count", onlySlot.label));
      hg.appendChild(hh);

      var singleKids = el("div", "up-hg-kids");
      [defG, defC].forEach(function (d) {
        var r = buildCollapsedSingleRow(d, onlySlot, now);
        singleKids.appendChild(r);
      });
      hg.appendChild(singleKids);
      return hg;
    }

    hh.appendChild(el("span", "up-hg-count", slots.length + "개 계정 · 계정별 2개 모델 버킷"));
    hh.appendChild(el("span", "up-hg-hint", "계정 블록(2행) 아무 곳이나 0.75초 꾹 눌러 전환"));
    hg.appendChild(hh);

    var kids = el("div", "up-hg-kids");
    var list = el("div", "up-ag-acct-list");

    slots.forEach(function (slot) {
      var key = "agy|" + slot.id;
      var block = el("div", "up-ag-acct-block" + (state.promotedKey === key ? " is-just-promoted" : ""));
      block.setAttribute("data-acct-key", key);
      block.setAttribute("data-harness", "agy");
      block.setAttribute("data-slot-id", slot.id);
      block.setAttribute("data-slot-label", slot.label);
      block.setAttribute("data-active", String(!!slot.active));

      if (!slot.active) {
        block.setAttribute("data-hold-target", "true");
        block.setAttribute("role", "button");
        block.setAttribute("tabindex", "0");
        block.setAttribute("aria-label", "Antigravity " + slot.label + " 계정으로 전환하려면 0.75초 길게 누르세요");
        block.appendChild(createHoldChrome());
        attachHoldHandlers(block);
      }

      var acctHd = el("div", "up-ag-acct-hd");
      acctHd.appendChild(el("span", "up-acct-dot"));
      acctHd.appendChild(el("span", "up-acct-name", slot.label));
      acctHd.appendChild(createHoldStatusSlot(!!slot.active, key));
      block.appendChild(acctHd);

      var subRows = el("div", "up-ag-acct-subrows");
      var cellsG = buildSlotQuotaCells(defG, slot, now);
      var cellsC = buildSlotQuotaCells(defC, slot, now);

      if (!cellsG.cached && !cellsC.cached) {
        [defG, defC].forEach(function (d) {
          var sub = el("div", "up-ag-subrow");
          var sid = el("div", "up-hr-id");
          sid.appendChild(hbadge(d.k, d.short, true));
          sid.appendChild(el("span", "up-hr-name", d.name));
          sub.appendChild(sid);
          var nc = el("div", "up-acct-nocache");
          nc.appendChild(el("span", "up-hr-nocache", "미조회 · 전환 시 갱신"));
          nc.appendChild(el("span", "up-acct-nocache-tag", "현행 Antigravity 단일 프로브 제약"));
          sub.appendChild(nc);
          subRows.appendChild(sub);
        });
      } else {
        [[defG, cellsG], [defC, cellsC]].forEach(function (pair) {
          var d = pair[0], c = pair[1];
          var sub = el("div", "up-ag-subrow");
          if (slot.active) sub.setAttribute("data-focus-k", d.k);
          var sid = el("div", "up-hr-id");
          sid.appendChild(hbadge(d.k, d.short, true));
          sid.appendChild(el("span", "up-hr-name", d.name));
          sub.appendChild(sid);
          if (c.cached) {
            sub.appendChild(c.c5);
            sub.appendChild(c.c7);
          } else {
            var nc = el("div", "up-acct-nocache");
            nc.appendChild(el("span", "up-hr-nocache", "미조회 · 전환 시 갱신"));
            sub.appendChild(nc);
          }
          sub.addEventListener("mouseenter", function () {
            if (state.focusLocked) return;
            if (slot.active) setFocus(d.k);
            else setPreview("agy", slot.id, d.group);
          });
          subRows.appendChild(sub);
        });
      }

      block.addEventListener("mouseenter", function (e) {
        if (state.focusLocked) return;
        if (!slot.active && !(e.target && e.target.closest && e.target.closest(".up-ag-subrow"))) {
          setPreview("agy", slot.id, "");
        }
      });
      block.addEventListener("mouseleave", function () {
        if (state.focusLocked) return;
        if (slot.active) setFocus(null);
        else setPreview(null, null, "");
      });

      block.appendChild(subRows);
      list.appendChild(block);
    });

    kids.appendChild(list);
    hg.appendChild(kids);
    return hg;
  }

  /* ---- Before Mode: Legacy Inline Pills Renderer ---- */
  function buildLegacySlotPills(harness) {
    var list = slotsOf(harness);
    if (list.length < 2) return null;
    var wrap = el("span", "up-slots");
    wrap.setAttribute("role", "group");
    wrap.setAttribute("aria-label", harness);
    list.forEach(function (slot) {
      var b = el("button", "up-sp", slot.label);
      b.type = "button";
      b.setAttribute("aria-pressed", String(!!slot.active));
      b.addEventListener("click", function (ev) {
        if (ev && ev.stopPropagation) ev.stopPropagation();
        if (slot.active) return;
        setPreview(null, null, "");
        performSlotSwitch(harness, slot.id, slot.label, "pill");
      });
      if (!slot.active && harness !== "pi-rpc") {
        b.addEventListener("mouseenter", function () { setPreview(harness, slot.id, ""); });
        b.addEventListener("mouseleave", function () { setPreview(null, null, ""); });
      }
      wrap.appendChild(b);
    });
    return wrap;
  }

  function buildBeforeProviderRow(def, now) {
    var row = el("div", "up-hr");
    row.setAttribute("data-focus-k", def.k);
    var id = el("div", "up-hr-id");
    id.appendChild(hbadge(def.k, def.short, false));
    id.appendChild(el("span", "up-hr-name", def.name));
    if (!def.group) {
      var pills = buildLegacySlotPills(def.harness);
      if (pills) id.appendChild(pills);
    }
    row.appendChild(id);

    var entry = activeEntryOf(def);
    var w5 = entry && (entry.windows || []).filter(function (w) { return w.kind === "five_hour"; })[0];
    var w7 = entry && (entry.windows || []).filter(function (w) { return w.kind === "seven_day"; })[0];
    row.appendChild(buildQuotaCell(def, w5, entry && entry.asOf, now, "5H"));
    row.appendChild(buildQuotaCell(def, w7, entry && entry.asOf, now, "7D"));
    row.addEventListener("mouseenter", function () {
      if (!state.focusLocked) setFocus(def.k);
    });
    row.addEventListener("mouseleave", function () {
      if (!state.focusLocked) setFocus(null);
    });
    return row;
  }

  function drawGroup1() {
    var g = document.getElementById("up-grp1");
    g.textContent = "";
    var now = window.MockUsageApi.getNow();

    var hd = el("div", "up-grp-h");
    hd.appendChild(el("span", "up-grp-n", "①"));
    var titleWrap = el("span", "up-grp-t", "외부 CLI 하네스 플랜 · 슬롯");
    titleWrap.appendChild(el("small", "", "행에 마우스를 올리면 그래프에서 강조"));
    hd.appendChild(titleWrap);
    if (state.viewMode === "after") {
      hd.appendChild(el("span", "up-grp-tip", "단일 계정 = 1행 접힘 · 멀티 계정 = 하네스 트리 + 0.75초 꾹 눌러 전환"));
    } else {
      hd.appendChild(el("span", "up-grp-tip", "현행: 이름 옆 인라인 알약 클릭 전환 (타 슬롯 한도 한눈에 비교 불가)"));
    }
    g.appendChild(hd);

    var rows = el("div", "up-rows");

    if (state.viewMode === "before") {
      rows.appendChild(buildBeforeProviderRow(DEFS[0], now));
      rows.appendChild(buildBeforeProviderRow(DEFS[1], now));

      var agHg = el("div", "up-hg");
      agHg.setAttribute("data-harness", "agy");
      var agHh = el("div", "up-hg-h");
      agHh.appendChild(hbadge("agy", "Ag", false));
      agHh.appendChild(el("span", "up-hr-name", "Antigravity"));
      var agPills = buildLegacySlotPills("agy");
      if (agPills) agHh.appendChild(agPills);
      else agHh.appendChild(el("span", "up-pill ok sm dot", "단일 계정"));
      agHg.appendChild(agHh);

      var agKids = el("div", "up-hg-kids");
      agKids.appendChild(buildBeforeProviderRow(DEFS[2], now));
      agKids.appendChild(buildBeforeProviderRow(DEFS[3], now));
      agHg.appendChild(agKids);
      rows.appendChild(agHg);

      var piRow = el("div", "up-hr");
      var piId = el("div", "up-hr-id");
      piId.appendChild(hbadge("pi-rpc", "Pi", false));
      piId.appendChild(el("span", "up-hr-name", "Pi"));
      var piPills = buildLegacySlotPills("pi-rpc");
      if (piPills) piId.appendChild(piPills);
      else piId.appendChild(el("span", "up-pill sm", "기본"));
      piRow.appendChild(piId);
      var piSt = el("div", "up-hr-status");
      piSt.appendChild(el("span", "", "멀티 프로바이더 · 플랜 한도 없음"));
      piRow.appendChild(piSt);
      rows.appendChild(piRow);
    } else {
      // Unified After Hierarchy
      var clSlots = slotsOf("claude");
      if (clSlots.length <= 1) {
        rows.appendChild(buildCollapsedSingleRow(DEFS[0], clSlots[0], now));
      } else {
        rows.appendChild(buildMultiAccountHarness("claude", now));
      }

      var cxSlots = slotsOf("codex");
      if (cxSlots.length <= 1) {
        rows.appendChild(buildCollapsedSingleRow(DEFS[1], cxSlots[0], now));
      } else {
        rows.appendChild(buildMultiAccountHarness("codex", now));
      }

      rows.appendChild(buildAntigravityAfter(now));

      var piSlots = slotsOf("pi-rpc");
      if (piSlots.length <= 1) {
        rows.appendChild(buildCollapsedSingleRow(defForHarness("pi-rpc", ""), piSlots[0], now));
      } else {
        rows.appendChild(buildMultiAccountHarness("pi-rpc", now));
      }
    }

    g.appendChild(rows);
  }

  /* ---- Collapsible Running Sessions Drawer ---- */
  function drawSessions() {
    var box = document.getElementById("up-sess");
    box.textContent = "";
    var convs = (state.accountData && state.accountData.conversations) || [];
    var hasMulti = Object.keys((state.accountData && state.accountData.slots) || {}).some(function (h) {
      return slotsOf(h).length > 1;
    });
    if (!hasMulti && !convs.length) {
      box.hidden = true;
      return;
    }
    box.hidden = false;
    var pendCount = convs.filter(function (c) { return !!c.pending_account_slot; }).length;

    var hd = el("button", "up-sess-hd");
    hd.type = "button";
    hd.setAttribute("aria-expanded", String(state.sessOpen));
    var chev = svgNode("svg", { "class": "up-ic", viewBox: "0 0 24 24", "aria-hidden": "true" });
    chev.appendChild(svgNode("path", { d: "M6 9l6 6 6-6" }));
    hd.appendChild(chev);
    hd.appendChild(el("span", "", "실행 중인 세션 (" + convs.length + ")"));
    if (pendCount > 0) {
      hd.appendChild(el("span", "up-pill warn sm", "전환 대기 " + pendCount));
    }
    hd.appendChild(el("span", "up-rsp"));
    hd.appendChild(el("span", "up-sub", state.sessOpen ? "접기" : "세션별로 다른 슬롯 지정"));
    hd.addEventListener("click", function () {
      state.sessOpen = !state.sessOpen;
      drawSessions();
    });
    box.appendChild(hd);

    if (!state.sessOpen) return;

    var body = el("div", "up-sess-body");
    if (!convs.length) {
      body.appendChild(el("div", "up-sess-empty", "실행 중인 세션이 없습니다."));
      box.appendChild(body);
      return;
    }

    convs.forEach(function (conv) {
      var row = el("div", "up-srow");
      var top = el("div", "up-srow-t");
      var def = defForHarness(conv.backend, conv.backend === "agy" ? "gemini" : "");
      if (def) top.appendChild(hbadge(conv.backend === "agy" ? "agy" : def.k, conv.backend === "agy" ? "Ag" : def.short, true));
      top.appendChild(el("span", "up-ttl", conv.label));
      top.appendChild(el("span", "up-pill sm", conv.backend));
      row.appendChild(top);

      var slotsWrap = el("div", "up-srow-slots");
      var curSlot = conv.account_slot_id || "default";
      var slotList = slotsOf(conv.backend);
      slotList.forEach(function (slot) {
        var isCur = slot.id === curSlot;
        var isQueued = conv.pending_account_slot === slot.id;
        var sb = el("button", "up-sp", slot.label);
        sb.type = "button";
        sb.setAttribute("aria-pressed", String(isCur));
        if (isQueued) sb.appendChild(el("span", "up-qtag", "대기"));
        sb.addEventListener("click", function () {
          if (isCur) return;
          state.confirmConv = { convId: conv.id, slotId: slot.id, slotLabel: slot.label, convTitle: conv.label };
          drawSessions();
        });
        slotsWrap.appendChild(sb);
      });

      if (conv.pending_account_slot) {
        var qSlot = slotList.filter(function (s) { return s.id === conv.pending_account_slot; })[0];
        var qLbl = qSlot ? qSlot.label : conv.pending_account_slot;
        slotsWrap.appendChild(el("span", "up-pend", "→ 다음: " + qLbl));
        var quickNow = el("button", "up-cbtn primary", "지금 전환 (중지 후 재시작)");
        quickNow.type = "button";
        quickNow.addEventListener("click", function () {
          window.MockUsageApi.switchSlot({ conversation_id: conv.id, slot_id: conv.pending_account_slot, mode: "now" })
            .then(function () {
              state.confirmConv = null;
              showToast("세션 계정 즉시 전환: " + qLbl, "POST /api/account/slots/switch");
              updateApiLogBar();
              return reloadAllData();
            });
        });
        slotsWrap.appendChild(quickNow);
      }
      row.appendChild(slotsWrap);

      if (state.confirmConv && state.confirmConv.convId === conv.id) {
        var cf = el("div", "up-confirm");
        cf.appendChild(el("span", "", state.confirmConv.convTitle + "에 " + state.confirmConv.slotLabel + " 적용:"));
        [["지금 전환 (중지 후 재시작)", "now", "primary"], ["다음 압축 또는 /clear 시 적용", "queue", ""]].forEach(function (cfg) {
          var cb = el("button", "up-cbtn" + (cfg[2] ? " " + cfg[2] : ""), cfg[0]);
          cb.type = "button";
          cb.addEventListener("click", function () {
            window.MockUsageApi.switchSlot({ conversation_id: conv.id, slot_id: state.confirmConv.slotId, mode: cfg[1] })
              .then(function () {
                showToast(cfg[1] === "now" ? "세션 재시작 완료: " + state.confirmConv.slotLabel : "다음 경계에 전환 예약됨", "POST /api/account/slots/switch");
                state.confirmConv = null;
                updateApiLogBar();
                return reloadAllData();
              });
          });
          cf.appendChild(cb);
        });
        var cancelBtn = el("button", "up-cbtn", "취소");
        cancelBtn.type = "button";
        cancelBtn.addEventListener("click", function () {
          state.confirmConv = null;
          drawSessions();
        });
        cf.appendChild(cancelBtn);
        row.appendChild(cf);
      }

      body.appendChild(row);
    });

    box.appendChild(body);
  }

  /* ---- Legend ---- */
  function renderLegend() {
    var L = document.getElementById("usage-legend-1");
    L.textContent = "";
    [
      ["이상적 소비", "대각선 기준선 (균등 소비)"],
      ["붉은 영역", "대각선 위 = 과소비 구간"],
      ["점선 곡선", "비활성 계정 hover 시 미리보기"],
      ["0.75초 꾹 누름", "비활성 계정 행/블록 전환 제스처"]
    ].forEach(function (item) {
      var sp = el("span");
      sp.appendChild(el("b", "", item[0]));
      sp.appendChild(document.createTextNode(" " + item[1]));
      L.appendChild(sp);
    });
  }

  function renderAll() {
    drawCharts();
    drawGroup1();
    drawSessions();
    applyChartVisualState();
  }

  function reloadAllData() {
    return Promise.all([
      window.MockUsageApi.fetchUsage({ refresh: false }),
      window.MockUsageApi.fetchAccountStatus()
    ]).then(function (pair) {
      state.usageData = pair[0];
      state.accountData = pair[1];
      renderAll();
    });
  }

  /* ---- Control Bar & Popover Header Event Wiring ---- */
  function syncControlButtons() {
    var btns = document.querySelectorAll(".mock-seg-btn");
    for (var i = 0; i < btns.length; i++) {
      var b = btns[i];
      var c = b.getAttribute("data-ctrl");
      var v = b.getAttribute("data-val");
      var on = (c === "view" && v === state.viewMode) ||
        (c === "scenario" && v === state.scenario) ||
        (c === "cache" && v === state.cacheMode) ||
        (c === "theme" && v === state.theme);
      b.classList.toggle("is-on", on);
      b.setAttribute("aria-pressed", String(on));
    }
  }

  function bindControls() {
    var btns = document.querySelectorAll(".mock-seg-btn");
    for (var i = 0; i < btns.length; i++) {
      btns[i].addEventListener("click", function () {
        var c = this.getAttribute("data-ctrl");
        var v = this.getAttribute("data-val");
        cancelActiveHold(false, false);
        state.focusKey = null;
        state.focusLocked = false;
        state.previewState = null;

        if (c === "view") {
          state.viewMode = v;
          syncControlButtons();
          renderAll();
        } else if (c === "scenario") {
          state.scenario = v;
          state.confirmConv = null;
          window.MockUsageApi.setScenario(v);
          syncControlButtons();
          reloadAllData();
        } else if (c === "cache") {
          state.cacheMode = v;
          window.MockUsageApi.setCacheMode(v);
          syncControlButtons();
          reloadAllData();
        } else if (c === "theme") {
          state.theme = v;
          document.documentElement.setAttribute("data-theme", v);
          syncControlButtons();
        }
      });
    }

    var modeTabs = document.querySelectorAll(".up-as-opt");
    for (var j = 0; j < modeTabs.length; j++) {
      modeTabs[j].addEventListener("click", function () {
        var nextMode = this.getAttribute("data-mode");
        if (nextMode === state.chartMode) return;
        state.chartMode = nextMode;
        for (var k = 0; k < modeTabs.length; k++) {
          var on = modeTabs[k].getAttribute("data-mode") === nextMode;
          modeTabs[k].classList.toggle("is-on", on);
          modeTabs[k].setAttribute("aria-selected", String(on));
        }
        drawCharts();
        applyChartVisualState();
      });
    }

    var refreshBtn = document.querySelector(".up-refresh-btn");
    refreshBtn.addEventListener("click", function () {
      var sync = document.querySelector(".up-sync");
      var syncTxt = document.querySelector(".up-sync-t");
      refreshBtn.classList.add("is-spinning");
      sync.setAttribute("data-tone", "busy");
      syncTxt.textContent = "동기화 중…";
      window.setTimeout(function () {
        window.MockUsageApi.fetchUsage({ refresh: true }).then(function (u) {
          state.usageData = u;
          refreshBtn.classList.remove("is-spinning");
          sync.setAttribute("data-tone", "ok");
          syncTxt.textContent = "방금 동기화";
          renderAll();
          showToast("플랜 사용량 동기화 완료", "GET /rail/usage?history=1&refresh=1");
        });
      }, 260);
    });

    var legendBtn = document.querySelector(".up-legend-btn");
    var legendBox = document.getElementById("usage-legend-1");
    legendBtn.addEventListener("click", function () {
      state.legendOpen = !state.legendOpen;
      legendBtn.setAttribute("aria-expanded", String(state.legendOpen));
      legendBox.hidden = !state.legendOpen;
      if (state.legendOpen) renderLegend();
    });

    document.querySelector(".usage-manage-link").addEventListener("click", function (e) {
      e.preventDefault();
      showToast("계정 관리 설정(/settings?section=account)으로 이동 (목업)");
    });

    document.querySelector(".usage-close").addEventListener("click", function () {
      showToast("목업 프레임에서는 팝오버가 항상 열려 있습니다");
    });

    // Pin hover/click on charts
    var chartsBox = document.getElementById("up-charts");
    chartsBox.addEventListener("mouseover", function (e) {
      if (state.focusLocked) return;
      var target = e.target && e.target.closest ? e.target.closest(".up-pin, .up-gl") : null;
      var k = target ? target.getAttribute("data-k") : null;
      if (k !== state.focusKey) setFocus(k);
    });
    chartsBox.addEventListener("mouseleave", function () {
      if (!state.focusLocked) setFocus(null);
    });
  }

  /* ---- Init ---- */
  bindControls();
  syncControlButtons();
  updateApiLogBar();
  reloadAllData();
})(window, document);
