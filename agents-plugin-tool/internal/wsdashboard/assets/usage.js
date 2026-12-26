/* Account plan usage: viewer-only cache, bottom-bar/header handle, and unified 2-chart popover. */
(function (window) {
  "use strict";
  var DUR = { five_hour: 5 * 3600000, seven_day: 7 * 86400000 };
  var SVGNS = "http://www.w3.org/2000/svg";
  function active(entry, now) {
    return (entry.windows || []).filter(function (w) { return !w.resetsAt || w.resetsAt > now; });
  }
  function vendorOrder(entry) {
    if (entry.harness === "claude") return 0;
    if (entry.harness === "codex" || entry.harness === "codex_openai") return 1;
    if (entry.harness === "agy") {
      if (entry.group === "gemini") return 2;
      if (entry.group === "claude_gpt") return 3;
      return 4;
    }
    if (entry.harness === "werk_openai") return 5;
    if (entry.harness === "openrouter") return 6;
    return 7;
  }
  function sorted(entries) {
    return entries.slice().sort(function (a, b) { return vendorOrder(a) - vendorOrder(b); });
  }
  function level(percent, warn, crit) { return percent >= crit ? "critical" : percent >= warn ? "warning" : "normal"; }
  function age(at, now) { return at ? "value from " + Math.max(0, Math.floor((now - at) / 60000)) + " min ago" : "usage unavailable"; }
  function shortAge(at, now) {
    if (!at) return "";
    var mins = Math.max(0, Math.floor((now - at) / 60000));
    if (mins < 60) return mins + "m ago";
    var hours = Math.floor(mins / 60);
    if (hours < 24) return hours + "h ago";
    return Math.floor(hours / 24) + "d ago";
  }
  function entryName(entry) {
    if (entry.harness === "claude") return "Claude";
    if (entry.harness === "codex") return "Codex / GPT";
    if (entry.harness === "codex_openai") return entry.label || "Codex / OpenAI";
    if (entry.harness === "werk_openai") return entry.label || "Werk (OpenAI)";
    if (entry.harness === "openrouter") return entry.label || "OpenRouter";
    if (entry.harness === "agy") return entry.label || "Antigravity";
    return entry.label || String(entry.harness || "");
  }
  function formatUsd(value) {
    if (typeof value !== "number" || !Number.isFinite(value)) return "—";
    if (Math.abs(value) > 0 && Math.abs(value) < 0.01) return "$" + value.toFixed(4);
    return "$" + value.toFixed(2);
  }
  function formatTokens(count) {
    if (typeof count !== "number" || !Number.isFinite(count) || count <= 0) return "0";
    if (count >= 1000000) return (count / 1000000).toFixed(1).replace(/\.0$/, "") + "M";
    if (count >= 1000) return (count / 1000).toFixed(1).replace(/\.0$/, "") + "k";
    return String(Math.round(count));
  }
  function footerGroupLabel(entry) {
    if (entry.harness !== "agy" || !entry.label) return "";
    if (entry.group === "gemini") return "Gemini";
    if (entry.group === "claude_gpt") return "Claude/GPT";
    return entry.label;
  }
  function label(kind) { return kind === "five_hour" ? "5-hour" : "Weekly"; }
  function observation(w, entry) { return w.asOf || (entry && entry.asOf) || 0; }
  function stale(at, now) { return !!at && now - at > 30 * 60000; }
  function unreported(at, now) { return !at || stale(at, now); }
  function pace(w, at) {
    var duration = DUR[w.kind] || 7 * 86400000;
    if (!w.resetsAt || !at) return null;
    var elapsed = Math.max(0, Math.min(1, (at - (w.resetsAt - duration)) / duration));
    return Math.round(w.percent - elapsed * 100);
  }
  var BURN_UNIT_MS = { five_hour: 3600000, seven_day: 86400000 };
  function burnValue(w) {
    if (!w) return null;
    var v = w.kind === "five_hour" ? w.hourlyBurnPct : w.kind === "seven_day" ? w.dailyBurnPct : null;
    return typeof v === "number" && isFinite(v) ? Math.max(0, v) : null;
  }
  function burnUnitText(kind) { return kind === "five_hour" ? "%/h" : "%/d"; }
  function burnText(v, kind) { return v === null ? "" : v.toFixed(1) + burnUnitText(kind || "seven_day"); }
  function burnWindowMs(w) { return w.kind === "five_hour" ? w.hourlyBurnWindowMs : w.dailyBurnWindowMs; }
  function burnRestUnits(w, at) { return w.resetsAt ? (w.resetsAt - at) / (BURN_UNIT_MS[w.kind] || BURN_UNIT_MS.seven_day) : 0; }
  function burnState(w, at) {
    var v = burnValue(w), rest = burnRestUnits(w, at);
    if (v === null || !(rest > 0)) return "";
    return v * rest > Math.max(0, 100 - w.percent) ? "over" : "under";
  }
  // Safe rate in %/unit: the burn that would exactly exhaust the window at reset.
  function safeRate(w, at) {
    var rest = burnRestUnits(w, at);
    if (w.percent >= 100) return 0;
    return rest > 0 ? (100 - Math.max(0, w.percent)) / rest : null;
  }
  function clampN(v, lo, hi) { return Math.max(lo, Math.min(hi, v)); }
  // Pure integer-px meter model. `at` is the single evaluation time for elapsed, rest, safe and state.
  function meterModel(w, at, W) {
    var m = { W: W, kind: w ? w.kind : null, empty: true, used: null, elapsed: null, restUnits: null, burn: null, state: "", safe: null, upPos: null, ux: 0, tcol: null, hatch: null, burnSpan: null, cap: false, ucol: null };
    if (!w || typeof w.percent !== "number" || !isFinite(w.percent)) return m;
    m.empty = false;
    m.used = clampN(w.percent, 0, 100);
    m.ux = Math.round(m.used * W / 100);
    var duration = DUR[w.kind] || DUR.seven_day;
    var pb = null;
    if (w.resetsAt && at) {
      m.elapsed = clampN((at - (w.resetsAt - duration)) / duration * 100, 0, 100);
      pb = Math.round(m.elapsed * W / 100);
      m.tcol = clampN(pb, 0, W - 1);
    }
    m.restUnits = burnRestUnits(w, at);
    m.burn = burnValue(w);
    m.state = burnState(w, at);
    if (m.elapsed !== null && m.used > m.elapsed && m.ux > pb) m.hatch = [pb, m.ux];
    if (m.burn !== null && m.burn > 0 && m.used < 100) {
      var x0 = Math.round(Math.max(0, 100 - m.burn) * W / 100);
      if (W - x0 < 3) x0 = W - 3;
      m.burnSpan = [x0, W];
      m.cap = m.burn > 100;
    }
    m.safe = safeRate(w, at);
    if (m.safe !== null) {
      m.upPos = 100 - Math.min(100, m.safe);
      m.ucol = clampN(Math.round(m.upPos * W / 100), 0, W - 1);
    }
    return m;
  }
  function meterSig(m) {
    return [m.empty ? 1 : 0, m.ux, m.tcol, m.hatch ? m.hatch.join("-") : "", m.burnSpan ? m.burnSpan.join("-") : "", m.cap ? 1 : 0, m.ucol, m.state].join(",");
  }
  function burnWindowText(ms) { return (ms / 3600000).toFixed(1).replace(/\.0$/, "") + "h"; }
  function signedDelta(n) { return (n > 0 ? "+" : n < 0 ? "\u2212" : "") + Math.abs(n) + "%"; }
  function remainText(ms) {
    var m = Math.max(0, Math.round(ms / 60000));
    if (m < 60) return m + "m";
    if (m < 1440) return Math.floor(m / 60) + "h " + (m % 60) + "m";
    return Math.floor(m / 1440) + "d " + Math.floor((m % 1440) / 60) + "h";
  }
  // Pure chart geometry. Crossing points and gap interpolation are visual
  // only: points contains real observations, never an origin or extrapolation.
  function trend(entry, w, history) {
    var duration = DUR[w.kind] || 7 * 86400000;
    var at = observation(w, entry), reset = w.resetsAt || 0, start = reset - duration;
    var knownReset = reset > 0, samples = [], points = [], segments = [];
    var valid = function (s) { return s.asOf > 0 && Number.isFinite(s.percent) && s.percent >= 0 && s.percent <= 100; };
    var identity = function (s) { return [s.source || "", s.resetsAt || 0, s.asOf].join("|"); };
    var indices = Object.create(null);
    function upsert(s) {
      var key = identity(s);
      if (indices[key] !== undefined) samples[indices[key]] = s;
      else { indices[key] = samples.length; samples.push(s); }
    }
    var entryGroup = (entry && entry.group) || "";
    var rawHarness = (entry && entry.harness) || "";
    var historyHarness = rawHarness === "codex_openai" ? "codex" : rawHarness;
    if (history && history.schema_version === 1 && history.status === "ok" && Array.isArray(history.samples)) {
      history.samples.forEach(function (s) {
        if (s.harness === historyHarness && (s.group || "") === entryGroup && s.kind === w.kind && valid(s) && s.asOf <= at) upsert(s);
      });
    }
    var current = { harness: historyHarness, group: entryGroup, kind: w.kind, source: (entry && entry.source) || "", resetsAt: reset, asOf: at, percent: w.percent };
    if (valid(current)) upsert(current);
    samples.sort(function (a, b) {
      return a.asOf - b.asOf || (identity(a) < identity(b) ? -1 : identity(a) > identity(b) ? 1 : 0);
    });
    function visible(s) { return (s.resetsAt || 0) === reset && (!knownReset || s.asOf >= start && s.asOf <= reset); }
    function geometry(s) {
      var elapsed = knownReset ? Math.max(0, Math.min(1, (s.asOf - start) / duration)) : null;
      return { asOf: s.asOf, percent: s.percent, elapsed: elapsed, delta: knownReset ? s.percent - elapsed * 100 : null,
        x: knownReset ? 24 + elapsed * 246 : 147, y: 88 - s.percent * 0.76,
        current: identity(s) === identity(current) };
    }
    samples.forEach(function (s, i) {
      if (!visible(s)) return;
      var b = geometry(s); points.push(b);
      var previous = samples[i - 1];
      // Inspect adjacent observations BEFORE selecting a reset/source. Otherwise
      // an intervening identity could disappear and reconnect A -> B -> A.
      if (!knownReset || !previous || !visible(previous) || !s.source || previous.source !== s.source ||
          previous.asOf >= s.asOf || previous.percent > s.percent) return;
      var a = geometry(previous), estimated = s.asOf - previous.asOf > 10 * 60000;
      function segment(left, right) { segments.push({ a: left, b: right, estimated: estimated, above: (left.delta + right.delta) / 2 > 0 }); }
      if (a.delta * b.delta < 0) {
        var fraction = -a.delta / (b.delta - a.delta);
        var cross = geometry({ asOf: a.asOf + (b.asOf - a.asOf) * fraction, percent: a.percent + (b.percent - a.percent) * fraction });
        cross.delta = 0; cross.current = false;
        segment(a, cross); segment(cross, b);
      } else segment(a, b);
    });
    return { knownReset: knownReset, start: knownReset ? start : null, reset: reset, at: at, points: points, segments: segments };
  }
  // Calendar stepping keeps the grid on local midnight even on 23/25-hour days.
  function weeklyAxis(start, reset, locale, measure) {
    var midnight = new Date(start), grid = [], labels = [], right = -Infinity;
    var formatter = new Intl.DateTimeFormat(locale, { weekday: "short" });
    var x = function (at) { return 24 + (at - start) / (reset - start) * 246; };
    midnight.setHours(0, 0, 0, 0);
    while (midnight.getTime() < reset) {
      var day = midnight.getTime();
      midnight.setDate(midnight.getDate() + 1);
      var next = midnight.getTime();
      if (day > start) grid.push(x(day));
      // Use the true day center, never clamp a label to a window edge.
      var center = x(day + (next - day) / 2), text = formatter.format(new Date(day));
      var width = measure(text), left = center - width / 2;
      if (left >= 24 && center + width / 2 <= 270 && left >= right + 3) {
        labels.push({ x: center, text: text }); right = center + width / 2;
      }
    }
    return { grid: grid, labels: labels };
  }
  function sevenDayProgressAxis(start, reset) {
    var midnight0 = new Date(start), dayMs = 86400000;
    midnight0.setHours(0, 0, 0, 0);
    var anchorDay = Date.UTC(midnight0.getFullYear(), midnight0.getMonth(), midnight0.getDate());
    function xDays(at) {
      var dayStart = new Date(at);
      dayStart.setHours(0, 0, 0, 0);
      var nextDay = new Date(dayStart);
      nextDay.setDate(nextDay.getDate() + 1);
      var dayIndex = (Date.UTC(dayStart.getFullYear(), dayStart.getMonth(), dayStart.getDate()) - anchorDay) / dayMs;
      var dayLength = nextDay.getTime() - dayStart.getTime();
      var fraction = dayLength > 0 ? (at - dayStart.getTime()) / dayLength : 0;
      return Math.max(0, Math.min(8, dayIndex + Math.max(0, Math.min(1, fraction))));
    }
    var offsetDays = xDays(start), endDays = xDays(reset);
    return {
      offsetDays: offsetDays,
      xDays: xDays,
      ticks: [1, 2, 3, 4, 5, 6, 7],
      labels: [1, 2, 3, 4, 5, 6, 7, 8].map(function (day) { return { day: day, text: day + "D" }; }),
      pace: { start: offsetDays, end: endDays },
      reset: reset
    };
  }
  function decimateXY(xy) {
    var out = [], lastBucket = null;
    xy.forEach(function (p, i) {
      var bucket = Math.round(p.x / 1.5);
      if (out.length && bucket === lastBucket && i < xy.length - 1) out[out.length - 1] = p;
      else out.push(p);
      lastBucket = bucket;
    });
    return out;
  }
  function pathD(xy) {
    return xy.map(function (p, i) { return (i ? "L" : "M") + p.x.toFixed(1) + " " + p.y.toFixed(1); }).join("");
  }
  function separatePins(items, minY, maxY, gap) {
    items.forEach(function (item) { item.ly = item.y; });
    function overlap(a, b) { return a.x < b.x + b.w && b.x < a.x + a.w; }
    for (var it = 0; it < 16; it++) {
      var moved = false;
      items.sort(function (a, b) { return a.ly - b.ly; });
      for (var i = 0; i < items.length; i++) {
        for (var j = i + 1; j < items.length; j++) {
          var a = items[i], b = items[j];
          if (overlap(a, b) && b.ly - a.ly < gap - 0.01) {
            var d = (gap - (b.ly - a.ly)) / 2;
            a.ly -= d; b.ly += d; moved = true;
          }
        }
      }
      items.forEach(function (item) { item.ly = Math.max(minY, Math.min(maxY, item.ly)); });
      if (!moved) break;
    }
  }
  function getAttr(node, name) {
    if (!node) return null;
    if (typeof node.getAttribute === "function") return node.getAttribute(name);
    return node.attributes && Object.prototype.hasOwnProperty.call(node.attributes, name) ? node.attributes[name] : null;
  }
  function getClassStr(node) {
    if (!node) return "";
    if (typeof node.className === "string") return node.className;
    if (node.className && typeof node.className.baseVal === "string") return node.className.baseVal;
    return getAttr(node, "class") || "";
  }
  function hasCls(node, cls) {
    if (!node) return false;
    if (node.classList && typeof node.classList.contains === "function") return node.classList.contains(cls);
    return getClassStr(node).split(/\s+/).indexOf(cls) >= 0;
  }
  function toggleCls(node, cls, on) {
    if (!node) return;
    if (node.classList && typeof node.classList.toggle === "function") {
      node.classList.toggle(cls, !!on);
      return;
    }
    var cur = getClassStr(node).split(/\s+/).filter(Boolean);
    var idx = cur.indexOf(cls);
    if (on && idx < 0) cur.push(cls);
    else if (!on && idx >= 0) cur.splice(idx, 1);
    var joined = cur.join(" ");
    if (typeof node.className === "string") node.className = joined;
    else if (typeof node.setAttribute === "function") node.setAttribute("class", joined);
    if (node.attributes) node.attributes["class"] = joined;
  }
  function queryAll(root, cls) {
    if (!root) return [];
    if (typeof root.querySelectorAll === "function") return Array.prototype.slice.call(root.querySelectorAll("." + cls));
    var out = [];
    (function walk(n) {
      if (!n || !n.children) return;
      for (var i = 0; i < n.children.length; i++) {
        var c = n.children[i];
        if (hasCls(c, cls)) out.push(c);
        walk(c);
      }
    })(root);
    return out;
  }
  function wsHC() { return typeof window !== "undefined" ? window.WsHoldConfirm : null; }
  function rmJsonFetch(url, opts, errFn) {
    return window.fetch(url, Object.assign({ credentials: "same-origin", cache: "no-store" }, opts || {})).then(function (r) {
      return r.json().catch(function () { return null; }).then(function (b) {
        if (!r.ok) { var e = new Error(errFn(b && b.error, (b && b.status_code) || r.status)); e.errCode = b && b.error; throw e; }
        return b;
      });
    });
  }
  function wireResetModal(doc, ui, st, tr, onRender, onConsume, onClose) {
    var hc = wsHC(), hd = null;
    if (hc && typeof hc.delegate === "function") {
      hd = hc.delegate(ui.body, ".up-rm-redeem", {
        duration: 1500, mode: "bar",
        canStart: function (b) { return !!(st.open && !st.consumingCreditId && b && !b.disabled); },
        shouldHold: function () { return true; },
        onStart: function () { if (st.feedback && st.feedback.isHoldHint) { st.feedback = null; onRender(); } },
        onCancel: function (_, r) {
          var needRender = !!st.deferredRender;
          st.deferredRender = false;
          if (r === "early-release" && st.open && !st.consumingCreditId) { st.feedback = { tone: "warn", text: tr("js.usage.rst_hold_short"), isHoldHint: true }; needRender = true; }
          if (needRender && st.open) onRender();
        },
        onConfirm: function (b) { st.deferredRender = false; var cid = b && b.getAttribute("data-credit-id"); if (cid) onConsume(st.slotId, cid); }
      });
    }
    ui.backdrop.addEventListener("click", function (ev) {
      if (ev && ev.stopPropagation) ev.stopPropagation();
      if (!ev || ev.target !== ui.backdrop) return;
      var h = wsHC();
      if (h && ((h.isHolding && h.isHolding()) || (h.wasJustCancelled && h.wasJustCancelled()))) return;
      onClose();
    });
    ui.backdrop.addEventListener("keydown", function (ev) {
      if (!ev || !st.open) return;
      if (ev.key === "Escape") {
        var h = wsHC(); if (h && h.isHolding && h.isHolding()) return;
        if (ev.preventDefault) ev.preventDefault(); if (ev.stopPropagation) ev.stopPropagation();
        onClose(); return;
      }
      if (ev.key === "Tab") {
        var fList = [];
        (function walk(n) {
          for (var i = 0; n && n.children && i < n.children.length; i++) {
            var ch = n.children[i];
            if (ch.tagName && String(ch.tagName).toLowerCase() === "button" && !ch.disabled && !ch.hidden) fList.push(ch);
            walk(ch);
          }
        })(ui.dialog);
        if (!fList.length) { if (ev.preventDefault) ev.preventDefault(); ui.dialog.focus(); return; }
        var idx = fList.indexOf(doc.activeElement);
        if (ev.shiftKey && idx <= 0) { if (ev.preventDefault) ev.preventDefault(); fList[fList.length - 1].focus(); }
        else if (!ev.shiftKey && (idx === -1 || idx >= fList.length - 1)) { if (ev.preventDefault) ev.preventDefault(); fList[0].focus(); }
      }
    });
    return hd;
  }
  var chartSerial = 0;
  window.WsUsage = { burnValue: burnValue, burnText: burnText, burnUnitText: burnUnitText, burnState: burnState, burnRestUnits: burnRestUnits, safeRate: safeRate, meterModel: meterModel, meterSig: meterSig, BURN_UNIT_MS: BURN_UNIT_MS, sorted: sorted, level: level, age: age, active: active, trend: trend, weeklyAxis: weeklyAxis, sevenDayProgressAxis: sevenDayProgressAxis, mount: function (doc, host, opts) {
    var switcherOn = !!(opts && opts.accountSwitcher);
    var openSettings = opts && typeof opts.openSettings === "function" ? opts.openSettings : null;
    var data = { entries: [], warnPercent: 80, critPercent: 95 }, pending = null, forceQueued = false, popover = null, shown = false, place = function () {}, followUps = [], resetTimer = null;
    var accountData = null, accountPending = null, switchBusy = false, busyHarness = null, busySlotId = null;
    var mode = "progress", focusKey = null, focusLocked = false, previewState = null;
    var banners = {}, bannerTimer = null, rowBannerTimers = {}, swapHarness = null, swapTimer = null;
    var confirmConv = null, sessOpen = false, sessUserTouched = false, legendOpen = false, refreshing = false, loadError = false;
    var measureCtx = null, lastFooterBtn = null, lastFooterSig = "";
    var lastChartW = 0, hasResizeObserver = typeof window.ResizeObserver === "function";
    var chartCache = null, rowCache = null, lastAppliedVisSig = null;
    var lastPlacedW = 0, lastPlacedH = 0;
    var hoverRaf = null, pendingHoverTarget = null, lastHoverTarget = null;

    function el(tag, cls, text) {
      var n = doc.createElement(tag); n.className = cls || "";
      if (text !== undefined) n.textContent = text;
      return n;
    }
    function svgNode(tag, attrs, text) {
      var n = doc.createElementNS(SVGNS, tag);
      Object.keys(attrs || {}).forEach(function (key) { n.setAttribute(key, String(attrs[key])); });
      if (text !== undefined) n.textContent = text;
      return n;
    }
    function setVar(node, name, value) {
      if (node.style && typeof node.style.setProperty === "function") node.style.setProperty(name, String(value));
      else if (node.style) node.style[name] = String(value);
    }
    function measureText(text, font) {
      if (!measureCtx && doc.createElement) {
        var c = doc.createElement("canvas");
        measureCtx = c && c.getContext ? c.getContext("2d") : false;
      }
      if (!measureCtx) return Array.from(String(text || "")).length * 6;
      measureCtx.font = font || "9px system-ui, sans-serif";
      return measureCtx.measureText(String(text || "")).width;
    }
