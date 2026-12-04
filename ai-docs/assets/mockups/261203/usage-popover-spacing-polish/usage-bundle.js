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
  var chartSerial = 0;
  window.WsUsage = { sorted: sorted, level: level, age: age, active: active, trend: trend, weeklyAxis: weeklyAxis, mount: function (doc, host, opts) {
    var switcherOn = !!(opts && opts.accountSwitcher);
    var openSettings = opts && typeof opts.openSettings === "function" ? opts.openSettings : null;
    var data = { entries: [], warnPercent: 80, critPercent: 95 }, pending = null, forceQueued = false, popover = null, shown = false, place = function () {}, followUps = [], resetTimer = null;
    var accountData = null, accountPending = null, switchBusy = false, busyHarness = null, busySlotId = null;
    var mode = "progress", focusKey = null, focusLocked = false, previewState = null;
    var banners = {}, bannerTimer = null, rowBannerTimers = {}, swapHarness = null, swapTimer = null;
    var confirmConv = null, sessOpen = false, legendOpen = false, refreshing = false, loadError = false;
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
    function svgIcon(paths, cls) {
      var s = svgNode("svg", { "class": cls || "up-ic", viewBox: "0 0 24 24", "aria-hidden": "true" });
      paths.forEach(function (d) { s.appendChild(svgNode("path", { d: d })); });
      return s;
    }
    var keys = {
      heading: "js.usage.heading", close: "js.usage.close", legend: "js.usage.legend", refresh: "js.usage.refresh",
      fiveHour: "js.usage.fivehour", weekly: "js.usage.weekly", age: "js.usage.age",
      unavailable: "js.usage.unavailable", signInRequired: "js.usage.signinrequired", disabled: "js.usage.disabled",
      pending: "js.usage.pending", chart: "js.usage.chart", baseline: "js.usage.baseline",
      unknownReset: "js.usage.unknownreset", noRecent5h: "js.usage.norecent5h", noRecentWeekly: "js.usage.norecentweekly",
      lastReading: "js.usage.lastreading", idealTitle: "js.usage.idealtitle",
      nowTitle: "js.usage.nowtitle", now: "js.usage.now", estimatedTitle: "js.usage.estimatedtitle",
      interval: "js.usage.interval", stale: "js.usage.stale",
      resets: "js.usage.resets", unknown: "js.usage.unknown", notLoggedIn: "js.usage.notloggedin",
      ideal: "js.usage.ideal", estimated: "js.usage.estimated",
      key5h: "js.usage.key5h", keyWeekly: "js.usage.keyweekly",
      manageAccounts: "js.usage.manage_accounts", defaultSlot: "js.usage.default_slot",
      activeSessions: "js.usage.active_sessions", queuedSlot: "js.usage.queued_slot",
      switchNow: "js.usage.switch_now", switchBoundary: "js.usage.switch_boundary",
      switchConfirm: "js.usage.switch_confirm", switchedDefault: "js.usage.switched_default",
      switchedDefaultOnly: "js.usage.switched_default_only", switchedQueued: "js.usage.switched_queued",
      switchedNow: "js.usage.switched_now", switchFailed: "js.usage.switch_failed", cancel: "js.usage.cancel",
      singleAccount: "js.usage.single_account", codexOpenai: "js.usage.codex_openai",
      werkOpenai: "js.usage.werk_openai", openrouter: "js.usage.openrouter",
      keyBal: "js.usage.key_bal", keyRem: "js.usage.key_rem", keyDay: "js.usage.key_day", keyTok: "js.usage.key_tok",
      balance: "js.usage.balance", keyLimit: "js.usage.key_limit", spendDaily: "js.usage.spend_daily",
      colCost: "js.usage.col_cost", colTokens: "js.usage.col_tokens",
      localUsage: "js.usage.local_usage", planPaused: "js.usage.plan_paused", keyRejected: "js.usage.key_rejected",
      modeProgress: "js.usage.mode_progress", modeTimeline: "js.usage.mode_timeline",
      modeMatrix: "js.usage.mode_matrix", modeHeatmap: "js.usage.mode_heatmap", modeTelemetry: "js.usage.mode_telemetry",
      subProgress: "js.usage.sub_progress", subTimeline: "js.usage.sub_timeline",
      syncOk: "js.usage.sync_ok", syncBusy: "js.usage.sync_busy", syncErr: "js.usage.sync_err", syncStale: "js.usage.sync_stale",
      group1Title: "js.usage.group1_title", group1Hint: "js.usage.group1_hint",
      group2Title: "js.usage.group2_title", group2Hint: "js.usage.group2_hint", group2Body: "js.usage.group2_body",
      werkSetupCta: "js.usage.werk_setup_cta",
      werkTabBars: "js.usage.werk_tab_bars", werkTabStrata: "js.usage.werk_tab_strata", werkTabLabel: "js.usage.werk_tab_label",
      werkUnitLabel: "js.usage.werk_unit_label", werkUnitCost: "js.usage.werk_unit_cost", werkUnitTok: "js.usage.werk_unit_tok",
      werkAxisLabel: "js.usage.werk_axis_label", werkAxisDyn: "js.usage.werk_axis_dyn", werkAxisZero: "js.usage.werk_axis_zero",
      werkLowTitle: "js.usage.werk_low_title", werkLowBody: "js.usage.werk_low_body", werkLowZero: "js.usage.werk_low_zero",
      werk7dSpend: "js.usage.werk_7d_spend", werkTopupBadge: "js.usage.werk_topup_badge",
      werkRunway: "js.usage.werk_runway", werkDays: "js.usage.werk_days",
      werkNoLimit: "js.usage.werk_no_limit", werkLimitRem: "js.usage.werk_limit_rem",
      werkBalOf: "js.usage.werk_bal_of", werkCreditsRestricted: "js.usage.werk_credits_restricted",
      werkOaiIntegrated: "js.usage.werk_oai_integrated", werkOaiTipTitle: "js.usage.werk_oai_tip_title",
      werkOaiTipOk: "js.usage.werk_oai_tip_ok", werkOaiTipPaused: "js.usage.werk_oai_tip_paused",
      werkT1Title: "js.usage.werk_t1_title", werkT1Sub: "js.usage.werk_t1_sub",
      werkT1KeyBar: "js.usage.werk_t1_key_bar", werkT1KeyLine: "js.usage.werk_t1_key_line",
      werkT1AxisLCost: "js.usage.werk_t1_axis_l_cost", werkT1AxisLTok: "js.usage.werk_t1_axis_l_tok", werkT1AxisR: "js.usage.werk_t1_axis_r",
      werkT1SkipRange: "js.usage.werk_t1_skip_range", werkT1TopupLbl: "js.usage.werk_t1_topup_lbl",
      werkDonutTitle: "js.usage.werk_donut_title", werkDonutHint: "js.usage.werk_donut_hint",
      werkDonutTotal: "js.usage.werk_donut_total", werkDonutShare: "js.usage.werk_donut_share",
      werkT2Title: "js.usage.werk_t2_title", werkT2Sub: "js.usage.werk_t2_sub",
      werkT2AxisCost: "js.usage.werk_t2_axis_cost", werkT2AxisTok: "js.usage.werk_t2_axis_tok",
      werkOther: "js.usage.werk_other",
      werkTipBal: "js.usage.werk_tip_bal", werkTip3hSpend: "js.usage.werk_tip_3h_spend", werkTip3hInc: "js.usage.werk_tip_3h_inc",
      werkTipTopup: "js.usage.werk_tip_topup", werkTipCumTotal: "js.usage.werk_tip_cum_total", werkTipDayTotal: "js.usage.werk_tip_day_total",
      werkFootSummary: "js.usage.werk_foot_summary", werkManageKey: "js.usage.werk_manage_key",
      werkNoSpend: "js.usage.werk_no_spend", werkChipHint: "js.usage.werk_chip_hint",
      werkGtabsLabel: "js.usage.werk_gtabs_label",
      noCurve: "js.usage.no_curve", noLane: "js.usage.no_lane", noHarnesses: "js.usage.no_harnesses",
      sessQueuedBadge: "js.usage.sess_queued_badge", sessCollapse: "js.usage.sess_collapse",
      sessExpand: "js.usage.sess_expand", sessEmpty: "js.usage.sess_empty",
      slotActiveTip: "js.usage.slot_active_tip", slotSwitchTip: "js.usage.slot_switch_tip",
      queuedShort: "js.usage.queued_short",
      previewAgeMin: "js.usage.preview_age_min", previewAgeHour: "js.usage.preview_age_hour",
      previewAgeDay: "js.usage.preview_age_day", previewNoCache: "js.usage.preview_no_cache",
      previewCachedTag: "js.usage.preview_cached_tag", staleMin: "js.usage.stale_min",
      legendExcess: "js.usage.legend_excess", legendPin: "js.usage.legend_pin",
      legendClock: "js.usage.legend_clock", legendFocus: "js.usage.legend_focus",
      legendGantt: "js.usage.legend_gantt", legendGanttOver: "js.usage.legend_gantt_over",
      legendReset: "js.usage.legend_reset", legendPreview: "js.usage.legend_preview",
      piNoQuotaNote: "js.usage.pi_no_quota_note",
      tmTitle: "js.usage.tm_title", tmSub: "js.usage.tm_sub",
      tmHarnessAll: "js.usage.tm_harness_all",
      tmMode7d: "js.usage.tm_mode_7d", tmMode3h: "js.usage.tm_mode_3h",
      tmWeek35d: "js.usage.tm_week_35d", tmWeekCurrent: "js.usage.tm_week_current",
      tmAnchorSevenDay: "js.usage.tm_anchor_seven_day", tmAnchorUtcWeek: "js.usage.tm_anchor_utc_week",
      tmAnchorMixed: "js.usage.tm_anchor_mixed", tmResetsAt: "js.usage.tm_resets_at",
      tm3hSub: "js.usage.tm_3h_sub",
      tmColModel: "js.usage.tm_col_model", tmColCacheRead: "js.usage.tm_col_cache_read",
      tmColCacheWrite: "js.usage.tm_col_cache_write", tmColInput: "js.usage.tm_col_input",
      tmColOutput: "js.usage.tm_col_output", tmColTotal: "js.usage.tm_col_total",
      tmTotalRow: "js.usage.tm_total_row", tmCacheHit: "js.usage.tm_cache_hit",
      tmTurns: "js.usage.tm_turns", tmEmpty: "js.usage.tm_empty", tmEmptyFilter: "js.usage.tm_empty_filter"
    };
    function t(key) { return window.wsT.apply(null, [keys[key]].concat(Array.prototype.slice.call(arguments, 1))); }
    function locale() { return (window.wsI18n && window.wsI18n.lang) || "en"; }
    function windowLabel(kind) { return t(kind === "five_hour" ? "fiveHour" : "weekly"); }
    function noRecentLabel(kind) { return t(kind === "five_hour" ? "noRecent5h" : "noRecentWeekly"); }
    function observedAge(at, now) { return at ? t("age", Math.max(0, Math.floor((now - at) / 60000))) : t("unavailable"); }
    function previewAgeText(at, now) {
      if (!at) return "";
      var mins = Math.max(0, Math.floor((now - at) / 60000));
      if (mins < 60) return t("previewAgeMin", mins);
      var hours = Math.floor(mins / 60);
      if (hours < 24) return t("previewAgeHour", hours);
      return t("previewAgeDay", Math.floor(hours / 24));
    }
    function observedTime(at, now) {
      var d = new Date(at), cur = new Date(now);
      if (d.getFullYear() === cur.getFullYear() && d.getMonth() === cur.getMonth() && d.getDate() === cur.getDate()) {
        return d.toLocaleTimeString(locale(), { hour: "2-digit", minute: "2-digit" });
      }
      return new Intl.DateTimeFormat(locale(), { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" }).format(d);
    }
    function lastReading(w, at, now) {
      return at && Number.isFinite(w.percent) ? t("lastReading", Math.round(w.percent), observedTime(at, now)) : "";
    }
    function statusText(status) {
      if (status === "sign-in required") return t("signInRequired");
      if (status === "key rejected") return t("keyRejected");
      if (!status || status === "usage unavailable") return t("unavailable");
      return status;
    }
    function localizedEntryName(entry) {
      if (entry.harness === "codex_openai") return t("codexOpenai");
      if (entry.harness === "werk_openai") return t("werkOpenai");
      if (entry.harness === "openrouter") return t("openrouter");
      return entryName(entry);
    }
    function icon(entry, small) { var n = el("span", small ? "hb sm" : "hb"); n.setAttribute("data-h", String(entry.harness || "")); return n; }
    // mini is the compact trigger the handle steps down to where the header
    // or bottom bar runs short (rail.js topFit / botWatch).
    function mini() {
      var wrap = el("span", "usage-mini"), svg = svgNode("svg", { viewBox: "0 0 24 24", "aria-hidden": "true" });
      [["path", "M4.5 16.5a8 8 0 1 1 15 0"], ["path", "M12 13.5l3.5-4"], ["circle", ""]].forEach(function (d) {
        var n = svgNode(d[0]);
        if (d[0] === "path") n.setAttribute("d", d[1]); else { n.setAttribute("cx", "12"); n.setAttribute("cy", "14"); n.setAttribute("r", "1.6"); }
        svg.appendChild(n);
      });
      wrap.appendChild(svg);
      return wrap;
    }
    function clock(cls) {
      var svg = svgNode("svg", { "class": cls || "usage-clock", viewBox: "0 0 16 16", "aria-hidden": "true" });
      svg.appendChild(svgNode("circle", { cx: "8", cy: "8", r: "5.8" }));
      svg.appendChild(svgNode("path", { d: "M8 4.8V8l2.2 1.4" }));
      return svg;
    }
    function armReset() {
      if (resetTimer !== null) window.clearTimeout(resetTimer);
      resetTimer = null;
      var now = Date.now(), nearest = 0;
      data.entries.forEach(function (entry) {
        active(entry, now).forEach(function (w) {
          if (w.resetsAt > now && (!nearest || w.resetsAt < nearest)) nearest = w.resetsAt;
        });
      });
      if (!nearest) return;
      resetTimer = window.setTimeout(function () {
        resetTimer = null;
        drawFooter(); drawPopover();
        if (!doc.hidden) refresh(false);
      }, nearest - now + 100);
    }
    function footerSig(items, now) {
      var agyCount = items.filter(function (item) { return item.entry.harness === "agy"; }).length;
      var parts = [locale(), String(items.length), String(agyCount)];
      items.forEach(function (item) {
        var entry = item.entry, enabled = item.enabled;
        parts.push(entry.harness || "", entry.group || "", entry.label || "", entry.status || "");
        if (entry.harness === "openrouter" && entry.openrouter) {
          var or = entry.openrouter;
          parts.push("or", or.balance, or.usageDaily, or.limitRemaining, or.totalCostUsd, or.totalInputTokens, or.totalOutputTokens);
        } else if (entry.harness === "werk_openai" && !enabled.length && entry.werk) {
          var wk = entry.werk;
          parts.push("wk", wk.totalInputTokens, wk.totalOutputTokens, wk.planPaused ? 1 : 0);
        } else {
          ["five_hour", "seven_day"].forEach(function (kind) {
            var w = enabled.filter(function (v) { return v.kind === kind; })[0];
            if (!w) { parts.push(kind, "-"); return; }
            var at = observation(w, entry), old = stale(at, now), noRecent = unreported(at, now);
            var ageMin = at ? Math.max(0, Math.floor((now - at) / 60000)) : -1;
            var delta = noRecent ? "" : pace(w, now);
            parts.push(
              kind,
              (noRecent && !at) ? "—" : Math.round(w.percent),
              old ? 1 : 0,
              noRecent ? 1 : 0,
              delta === null ? "n" : delta,
              ageMin,
              at,
              w.resetsAt || 0
            );
          });
          if (entry.harness === "werk_openai" && entry.werk) parts.push("wkl");
        }
      });
      return parts.map(function (v) { return v === undefined || v === null ? "" : String(v); }).join("\x1f");
    }
    function drawFooter() {
      var button = host.querySelector(".usage-toggle"); if (!button) return false;
      var now = Date.now(), rendered = 0;
      var items = [];
      sorted(data.entries).forEach(function (entry) {
        if (entry.pending) return;
        var windows = active(entry, now), enabled = windows.filter(function (v) { return !v.disabled; });
        if (windows.length && !enabled.length) return;
        items.push({ entry: entry, enabled: enabled });
      });
      var sig = footerSig(items, now);
      if (button === lastFooterBtn && button.children.length > 0 && sig === lastFooterSig) return false;
      lastFooterBtn = button;
      lastFooterSig = sig;
      button.textContent = "";
      button.appendChild(mini());
      var agyCount = items.filter(function (item) { return item.entry.harness === "agy"; }).length;
      items.forEach(function (item) {
        var entry = item.entry, enabled = item.enabled;
        var group = el("span", "usage-harness");
        var mark = el("span", "usage-mark"), columns = el("span", "usage-columns"), hasStale = false;
        var name = localizedEntryName(entry), groupLabel = footerGroupLabel(entry);
        mark.appendChild(icon(entry, true)); group.appendChild(mark);
        if (agyCount >= 2 && groupLabel) {
          group.appendChild(el("span", "usage-group-label", groupLabel));
        }
        if (entry.harness === "openrouter" && entry.openrouter) {
          var or = entry.openrouter, orCol = null;
          if (typeof or.balance === "number") {
            orCol = el("span", "usage-column");
            var orCur = el("span", "usage-current");
            orCur.appendChild(el("span", "usage-key", t("keyBal")));
            orCur.appendChild(el("span", "usage-number", formatUsd(or.balance)));
            orCol.appendChild(orCur);
            if (typeof or.usageDaily === "number") orCol.appendChild(el("span", "usage-pace", formatUsd(or.usageDaily)));
            orCol.title = name + " " + t("balance") + ": " + formatUsd(or.balance);
          } else if (typeof or.limitRemaining === "number") {
            orCol = el("span", "usage-column");
            var remCur = el("span", "usage-current");
            remCur.appendChild(el("span", "usage-key", t("keyRem")));
            remCur.appendChild(el("span", "usage-number", formatUsd(or.limitRemaining)));
            orCol.appendChild(remCur);
            orCol.title = name + " " + t("keyLimit") + ": " + formatUsd(or.limitRemaining);
          } else if (typeof or.usageDaily === "number") {
            orCol = el("span", "usage-column");
            var dayCur = el("span", "usage-current");
            dayCur.appendChild(el("span", "usage-key", t("keyDay")));
            dayCur.appendChild(el("span", "usage-number", formatUsd(or.usageDaily)));
            orCol.appendChild(dayCur);
            orCol.title = name + " " + t("spendDaily") + ": " + formatUsd(or.usageDaily);
          } else if (or.totalCostUsd > 0 || (or.totalInputTokens || 0) + (or.totalOutputTokens || 0) > 0) {
            orCol = el("span", "usage-column");
            var locCur = el("span", "usage-current");
            var orTok = (or.totalInputTokens || 0) + (or.totalOutputTokens || 0);
            locCur.appendChild(el("span", "usage-key", or.totalCostUsd > 0 ? t("colCost") : t("keyTok")));
            locCur.appendChild(el("span", "usage-number", or.totalCostUsd > 0 ? formatUsd(or.totalCostUsd) : formatTokens(orTok)));
            orCol.appendChild(locCur);
            orCol.title = name + " " + (or.totalCostUsd > 0 ? t("colCost") + ": " + formatUsd(or.totalCostUsd) : t("colTokens") + ": " + formatTokens(orTok));
          }
          if (orCol) {
            orCol.setAttribute("aria-label", orCol.title);
            columns.appendChild(orCol);
          }
        } else if (entry.harness === "werk_openai" && !enabled.length && entry.werk) {
          var wk = entry.werk, wkTok = (wk.totalInputTokens || 0) + (wk.totalOutputTokens || 0);
          if (wkTok > 0 || wk.planPaused) {
            var wkCol = el("span", "usage-column");
            var wkCur = el("span", "usage-current");
            wkCur.appendChild(el("span", "usage-key", t("keyTok")));
            wkCur.appendChild(el("span", "usage-number", formatTokens(wkTok)));
            wkCol.appendChild(wkCur);
            if (wk.planPaused) wkCol.appendChild(el("span", "usage-pace over", t("planPaused")));
            wkCol.title = name + ": " + formatTokens(wkTok) + (wk.planPaused ? " (" + t("planPaused") + ")" : "");
            wkCol.setAttribute("aria-label", wkCol.title);
            columns.appendChild(wkCol);
          }
        } else {
          ["five_hour", "seven_day"].forEach(function (kind) {
            var w = enabled.filter(function (v) { return v.kind === kind; })[0];
            if (!w) return;
            var at = observation(w, entry), old = stale(at, now), noRecent = unreported(at, now);
            var column = el("span", "usage-column" + (noRecent ? " usage-stale" : ""));
            var current = el("span", "usage-current"), number;
            if (noRecent && !at) {
              number = el("span", "usage-number", "—");
            } else {
              number = el("span", "usage-number", Math.round(w.percent));
              number.appendChild(el("span", "usage-percent", "%"));
            }
            current.appendChild(el("span", "usage-key", kind === "five_hour" ? t("key5h") : t("keyWeekly")));
            current.appendChild(number);
            column.appendChild(current);
            if (noRecent) {
              var last = lastReading(w, at, now);
              column.title = name + " " + windowLabel(kind) + ": " + noRecentLabel(kind) + (last ? "; " + last + "; " + observedAge(at, now) : "; " + t("unavailable"));
            } else {
              var delta = pace(w, now);
              var comparison = delta === null ? "—" : signedDelta(delta);
              column.appendChild(el("span", "usage-pace" + (delta > 0 ? " over" : delta < 0 ? " under" : ""), comparison));
              column.title = name + " " + label(kind) + ": " + Math.round(w.percent) + "%; " + (delta === null ? "pace unavailable" : "pace " + comparison + " (percentage points)") + "; " + age(at, now);
            }
            column.setAttribute("aria-label", column.title);
            columns.appendChild(column); hasStale = hasStale || old;
          });
        }
        if (hasStale) mark.appendChild(clock());
        group.title = name;
        if (columns.children.length) group.appendChild(columns);
        else group.appendChild(el("span", "usage-empty", entry.harness === "werk_openai" && entry.werk ? t("localUsage") : (entry.status === "sign-in required" ? t("signInRequired") : (entry.status === "key rejected" ? t("keyRejected") : "usage unavailable"))));
        button.appendChild(group); rendered++;
      });
      if (!rendered) button.appendChild(el("span", "usage-empty", "Plan usage"));
      armReset();
      return true;
    }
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
    function hbadge(def, sm, textOverride) {
      var n = el("span", "up-hb" + (sm ? " sm" : ""), textOverride || def.short);
      n.setAttribute("data-k", def.k);
      return n;
    }
    function entryOf(def) {
      var entries = data.entries || [];
      for (var i = 0; i < entries.length; i++) {
        var e = entries[i];
        var hMatch = def.harness === "codex" ? (e.harness === "codex" || e.harness === "codex_openai") : (e.harness === def.harness);
        if (hMatch && (e.group || "") === def.group) return e;
      }
      return null;
    }
    function defForHarness(harness, group) {
      var norm = harness === "codex_openai" ? "codex" : harness;
      var g = group || "";
      for (var i = 0; i < DEFS.length; i++) {
        if (DEFS[i].harness === norm && DEFS[i].group === g) return DEFS[i];
      }
      for (var j = 0; j < NON_QUOTA_DEFS.length; j++) {
        if (NON_QUOTA_DEFS[j].harness === norm && NON_QUOTA_DEFS[j].group === g) return NON_QUOTA_DEFS[j];
      }
      return null;
    }
    function slotsOf(harness) {
      var map = accountData && accountData.slots;
      return (map && Array.isArray(map[harness])) ? map[harness] : [];
    }
    function slotDisplayLabel(harness, slotId) {
      if (!slotId || slotId === "default") return t("defaultSlot");
      var list = slotsOf(harness);
      for (var i = 0; i < list.length; i++) {
        if (list[i].id === slotId) return list[i].label || list[i].id;
      }
      return slotId;
    }
    function entryHistory(entry, kind) {
      if (entry.harness === "agy") return data.agyHistory || data.history;
      if ((entry.harness === "codex" || entry.harness === "codex_openai") && kind === "five_hour") return data.codexFiveHourHistory || data.history;
      return data.history;
    }
    function shortResetText(w, now) {
      if (!w || !w.resetsAt) return t("unknown");
      if (w.kind === "five_hour") return remainText(w.resetsAt - now);
      return new Intl.DateTimeFormat(locale(), { weekday: "short", hour: "2-digit", minute: "2-digit", hour12: false }).format(new Date(w.resetsAt));
    }
    function buildSeriesFromWindow(def, entry, w, history, now, extra) {
      var geom = trend(entry, w, history);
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
        slotId: extra && extra.slotId || "",
        slotLabel: extra && extra.slotLabel || "",
        isPreview: !!(extra && extra.isPreview)
      };
    }
    function activeSeries(def, kind, now) {
      var e = entryOf(def);
      if (!e || e.pending) return null;
      var wins = active(e, now);
      var w = wins.filter(function (v) { return v.kind === kind; })[0];
      if (!w) return null;
      return buildSeriesFromWindow(def, e, w, entryHistory(e, kind), now, null);
    }
    function previewRecord(harness, slotId) {
      var map = data.slotPreviews && data.slotPreviews[harness];
      return (map && map[slotId]) || null;
    }
    function previewSeries(def, slotId, kind, now) {
      var rec = previewRecord(def.harness, slotId);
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
        if (def.group) return;
        slotsOf(def.harness).forEach(function (slot) {
          if (!slot.active) out.push({ def: def, harness: def.harness, slotId: slot.id, slotLabel: slot.id === "default" ? t("defaultSlot") : (slot.label || slot.id) });
        });
      });
      return out;
    }
    function pinWidth(text) { return Math.ceil(measureText(text, "800 9px ui-rounded, system-ui")) + 10; }
    function pinFillStyle(def) {
      return def.k === "codex" ? { bg: "var(--k-codex-bg)", fg: "var(--k-codex-fg)", stroke: "var(--k-codex-stroke)" }
        : { bg: "var(--k-" + def.k + ")", fg: "#ffffff", stroke: "none" };
    }
    function pinGroup(def, x, ly, w, text, aria, extraAttrs) {
      var st = pinFillStyle(def);
      var attrs = Object.assign({
        "class": "up-pin", "data-k": def.k, tabindex: "0", role: "button",
        "aria-label": aria, transform: "translate(" + x.toFixed(1) + "," + (ly - 7.5).toFixed(1) + ")"
      }, extraAttrs || {});
      var g = svgNode("g", attrs);
      g.appendChild(svgNode("rect", { "class": "up-pb", width: w, height: 15, rx: 4, fill: st.bg, stroke: st.stroke, "stroke-width": st.stroke === "none" ? 0 : 1 }));
      var txt = svgNode("text", { x: (w / 2).toFixed(1), y: "10.6", "text-anchor": "middle", fill: st.fg }, text);
      g.appendChild(txt);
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
      dot.appendChild(svgNode("title", {}, s.def.short + " " + Math.round(s.pct) + "%" + (s.old ? " (" + t("stale") + ")" : "")));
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
        ideal.appendChild(svgNode("title", {}, s.def.short + " " + t("ideal")));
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
    function buildGanttGroup(def, s, y, lh, x0, x1, W, X, nowX, now) {
      var g = svgNode("g", { "class": "up-gl" + (s && swapHarness === def.harness ? " swapin" : ""), "data-k": def.k });
      var st = pinFillStyle(def), pw = pinWidth(def.short);
      var lab = svgNode("g", { transform: "translate(2," + y + ")" });
      lab.appendChild(svgNode("rect", { width: pw, height: lh, rx: 4, fill: st.bg, stroke: st.stroke, "stroke-width": st.stroke === "none" ? 0 : 1, opacity: s ? 1 : 0.35 }));
      lab.appendChild(svgNode("text", { x: (pw / 2).toFixed(1), y: "9.6", "text-anchor": "middle", fill: st.fg, "class": "up-gl-tag" }, def.short));
      g.appendChild(lab);
      if (!s || !s.knownReset) {
        var laneEnt = entryOf(def);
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
      g.appendChild(svgNode("title", {}, def.name + ": " + Math.round(s.pct) + "% · " + t("resets", new Date(s.reset).toLocaleString(locale()))));
      return { g: g, trk: { x: xs.toFixed(1), y: y, w: trkW.toFixed(1), h: lh, rx: lh / 2 } };
    }
    function appendPreviewLayers(stage, cache, item, W, H, map, x0, yMin, yMax, now, ganttGeom) {
      var ps = item.series;
      if (!ps) {
        cache.callouts.push({ pH: item.slotInfo.harness, pS: item.slotInfo.slotId, k: null, el: buildNoCacheCallout(item.slotInfo) });
        return;
      }
      var geom = computeSeriesRuns(ps, map);
      var pserSvg = layerSvg(W, H, "up-clayer up-clayer-preview up-pser", {
        "data-k": ps.def.k, "data-preview-h": ps.def.harness, "data-preview-slot": ps.slotId, "aria-hidden": "true"
      });
      appendCurveAndDot(pserSvg, ps, geom, true);
      stage.appendChild(pserSvg);
      cache.previewLayers.push({ h: ps.def.harness, slot: ps.slotId, el: pserSvg });

      var pText = ps.def.short + "·" + ps.slotLabel + " · " + previewAgeText(ps.at, now);
      var pw = pinWidth(pText);
      var px = geom.dot.x + 8;
      if (px + pw > W - 2) px = Math.max(x0 + 2, geom.dot.x - pw - 8);
      var leftSide = px < geom.dot.x;
      var ppinSvg = layerSvg(W, H, "up-clayer up-clayer-preview up-ppin", {
        "data-preview-h": ps.def.harness, "data-preview-slot": ps.slotId, "aria-hidden": "true"
      });
      ppinSvg.appendChild(svgNode("line", {
        "class": "up-leader up-pleader", "stroke-dasharray": "3 2",
        x1: (leftSide ? geom.dot.x - 4 : geom.dot.x + 4).toFixed(1), y1: geom.dot.y.toFixed(1),
        x2: (leftSide ? px + pw : px).toFixed(1), y2: geom.dot.y.toFixed(1)
      }));
      ppinSvg.appendChild(pinGroup(ps.def, px, Math.max(yMin, Math.min(yMax, geom.dot.y)), pw, pText, pText, { tabindex: "-1" }));
      stage.appendChild(ppinSvg);
      cache.previewLayers.push({ h: ps.def.harness, slot: ps.slotId, el: ppinSvg });

      if (ganttGeom && ps.knownReset && ganttGeom.laneYByK[ps.def.k] !== undefined) {
        var py = ganttGeom.laneYByK[ps.def.k], lh = ganttGeom.lh;
        var pxs = Math.max(x0, Math.min(ganttGeom.x1, ganttGeom.X(ps.start))), pxe = Math.max(pxs + 4, Math.min(ganttGeom.x1, ganttGeom.X(ps.reset)));
        var pglSvg = layerSvg(W, H, "up-clayer up-clayer-preview up-pgl", {
          "data-preview-h": ps.def.harness, "data-preview-slot": ps.slotId, "aria-hidden": "true"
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
        cache.previewLayers.push({ h: ps.def.harness, slot: ps.slotId, el: pglSvg });
      }

      cache.callouts.push({
        pH: ps.def.harness, pS: ps.slotId, k: null,
        el: buildCalloutNode(ps, geom.dot.x / W * 100, geom.dot.y / H * 100, now, {
          "data-preview-h": ps.def.harness, "data-preview-slot": ps.slotId
        })
      });
    }
    function pinAria(s) {
      return s.def.name + " " + Math.round(s.pct) + "%" + (s.delta !== null ? " (" + signedDelta(s.delta) + ")" : " (" + t("stale") + ")");
    }
    function buildCalloutNode(s, xPct, yPct, now, extraAttrs) {
      var cls = "up-callout" + (s.isPreview ? " up-pcallout" : "");
      if (!s.isPreview && xPct > 62) cls += " flip-x";
      if (yPct < 24) cls += " flip-y";
      var c = el("div", cls);
      c.hidden = true;
      Object.keys(extraAttrs || {}).forEach(function (k) { c.setAttribute(k, extraAttrs[k]); });
      c.style.left = s.isPreview ? "50%" : (Math.max(4, Math.min(96, xPct)).toFixed(1) + "%");
      c.style.top = Math.max(4, Math.min(92, yPct)).toFixed(1) + "%";
      c.appendChild(hbadge(s.def, true, s.isPreview ? (s.def.short + "·" + s.slotLabel) : s.def.short));
      c.appendChild(el("b", "", Math.round(s.pct) + "%"));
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
      var X = function (e) { return x0 + Math.max(0, Math.min(1, e)) * (x1 - x0); };
      var Y = function (p) { return y1 - (p / 100) * (y1 - y0); };
      var hasKnown = list.some(function (s) { return s.knownReset; });
      var stage = el("div", "up-cstage usage-chart");
      stage.setAttribute("role", "img");
      stage.setAttribute("aria-label", t("chart", windowLabel(kind), t(hasKnown ? "baseline" : "unknownReset")));

      var baseSvg = layerSvg(W, H, "up-clayer-base", { "aria-hidden": "true" });
      if (hasKnown) {
        baseSvg.appendChild(svgNode("polygon", { "class": "up-wash", points: x0 + "," + y1 + " " + x1 + "," + y0 + " " + x0 + "," + y0 }));
      }
      [0, 50, 100].forEach(function (p) {
        baseSvg.appendChild(svgNode("line", { "class": "usage-grid", x1: x0, x2: x1, y1: Y(p), y2: Y(p) }));
        baseSvg.appendChild(svgNode("text", { x: p === 0 ? 20 : p === 50 ? 14 : 4, y: Y(p) + 3 }, String(p)));
      });
      [0, 50, 100].forEach(function (p, i) {
        if (i) baseSvg.appendChild(svgNode("line", { "class": "usage-day-grid", x1: X(p / 100), x2: X(p / 100), y1: y0, y2: y1 }));
        baseSvg.appendChild(svgNode("text", { x: X(p / 100), y: H - 9, "text-anchor": i === 0 ? "start" : i === 2 ? "end" : "middle" }, p + "%"));
      });
      if (hasKnown) {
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
          return { x: X((ts - s.start) / s.dur), y: Y(p) };
        };
        var geom = computeSeriesRuns(s, map);
        var pw = pinWidth(s.def.short);
        var px = geom.dot.x + 8;
        if (px + pw > W - 2) px = Math.max(x0 + 2, geom.dot.x - pw - 8);
        var pin = { s: s, x: px, y: geom.dot.y, w: pw, leftSide: px < geom.dot.x };
        pins.push(pin);
        items.push({ s: s, geom: geom, pin: pin });
        cache.callouts.push({ pH: null, pS: null, k: s.def.k, el: buildCalloutNode(s, geom.dot.x / W * 100, geom.dot.y / H * 100, now, { "data-callout-k": s.def.k }) });
      });
      separatePins(pins, y0 - 3, y1 + 2, 16);

      var focusSvgs = [], serSvgs = [], pinSvgs = [];
      items.forEach(function (it) {
        var s = it.s, p = it.pin, geom = it.geom;
        var focusSvg = layerSvg(W, H, "up-clayer up-clayer-focus", { "data-k": s.def.k, "aria-hidden": "true" });
        appendFocusVisuals(focusSvg, s, geom, s.knownReset ? poly : "", y1, p, null);
        focusSvgs.push(focusSvg);
        cache.focusLayers.push({ k: s.def.k, el: focusSvg });

        var serCls = "up-clayer up-clayer-ser up-ser" + (swapHarness === s.def.harness ? " swapin" : "") + (s.disabled ? " is-disabled" : "");
        var serSvg = layerSvg(W, H, serCls, { "data-k": s.def.k, "aria-hidden": "true" });
        appendCurveAndDot(serSvg, s, geom, false);
        var lx1 = p.leftSide ? geom.dot.x - 4 : geom.dot.x + 4, lx2 = p.leftSide ? p.x + p.w : p.x;
        serSvg.appendChild(svgNode("line", { "class": "up-leader", "data-k": s.def.k, x1: lx1.toFixed(1), y1: geom.dot.y.toFixed(1), x2: lx2.toFixed(1), y2: p.ly.toFixed(1) }));
        serSvgs.push(serSvg);
        cache.seriesLayers.push({ k: s.def.k, el: serSvg });

        var pinSvg = layerSvg(W, H, "up-clayer up-clayer-pin", { "data-k": s.def.k });
        pinSvg.appendChild(pinGroup(s.def, p.x, p.ly, p.w, s.def.short, pinAria(s)));
        pinSvgs.push(pinSvg);
        cache.pinLayers.push({ k: s.def.k, el: pinSvg });
      });
      focusSvgs.forEach(function (n) { stage.appendChild(n); });
      serSvgs.forEach(function (n) { stage.appendChild(n); });
      pinSvgs.forEach(function (n) { stage.appendChild(n); });

      previewItems.forEach(function (item) {
        var pmap = function (ts, p) {
          var ps = item.series;
          if (ts === null || !ps.knownReset) return { x: (x0 + x1) / 2, y: Y(p) };
          return { x: X((ts - ps.start) / ps.dur), y: Y(p) };
        };
        appendPreviewLayers(stage, cache, item, W, H, pmap, x0, y0, y1, now, null);
      });
      return { stage: stage, cache: cache };
    }

    // ---- Mode B: Shared Wall-Clock Axis + Now Line + Staggered Gantt Lanes ----
    function drawModeB(kind, W, list, previewItems, activeDefs, now) {
      var laneCount = Math.max(1, activeDefs.length);
      var x0 = 40, x1 = W - 10, yt = 16, lh = 13, ls = 17;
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
        var pw = pinWidth(s.def.short);
        var px = geom.dot.x + 8;
        if (px + pw > W - 2) px = Math.max(x0 + 2, geom.dot.x - pw - 8);
        var pin = { s: s, x: px, y: geom.dot.y, w: pw, leftSide: px < geom.dot.x };
        pins.push(pin);
        byK[s.def.k] = { s: s, geom: geom, pin: pin };
        cache.callouts.push({ pH: null, pS: null, k: s.def.k, el: buildCalloutNode(s, geom.dot.x / W * 100, geom.dot.y / H * 100, now, { "data-callout-k": s.def.k }) });
      });
      separatePins(pins, yt - 3, yb + 2, 16);

      var laneYByK = {}, focusSvgs = [], serSvgs = [], pinSvgs = [];
      activeDefs.forEach(function (def, idx) {
        var entry = byK[def.k] || null;
        var s = entry ? entry.s : null;
        var y = ly0 + idx * ls;
        laneYByK[def.k] = y;
        var gantt = buildGanttGroup(def, s, y, lh, x0, x1, W, X, nowX, now);
        var serCls = "up-clayer up-clayer-ser" + (s ? " up-ser" + (swapHarness === s.def.harness ? " swapin" : "") + (s.disabled ? " is-disabled" : "") : "");
        var serSvg = layerSvg(W, H, serCls, { "data-k": def.k, "aria-hidden": "true" });
        if (entry) {
          var geom = entry.geom, p = entry.pin;
          var poly = s.knownReset ? (X(s.start) + "," + Y(0) + " " + X(s.reset) + "," + Y(100) + " " + X(s.reset) + ",0 " + X(s.start) + ",0") : "";
          var ganttFocus = {
            idealD: s.knownReset ? ("M" + X(s.start).toFixed(1) + " " + Y(0) + "L" + X(s.reset).toFixed(1) + " " + Y(100)) : null,
            trk: gantt.trk
          };
          var focusSvg = layerSvg(W, H, "up-clayer up-clayer-focus", { "data-k": def.k, "aria-hidden": "true" });
          appendFocusVisuals(focusSvg, s, geom, poly, yb, p, ganttFocus);
          focusSvgs.push(focusSvg);
          cache.focusLayers.push({ k: def.k, el: focusSvg });

          appendCurveAndDot(serSvg, s, geom, false);
          var lx1 = p.leftSide ? geom.dot.x - 4 : geom.dot.x + 4, lx2 = p.leftSide ? p.x + p.w : p.x;
          serSvg.appendChild(svgNode("line", { "class": "up-leader", "data-k": def.k, x1: lx1.toFixed(1), y1: geom.dot.y.toFixed(1), x2: lx2.toFixed(1), y2: p.ly.toFixed(1) }));

          var pinSvg = layerSvg(W, H, "up-clayer up-clayer-pin", { "data-k": def.k });
          pinSvg.appendChild(pinGroup(s.def, p.x, p.ly, p.w, s.def.short, pinAria(s)));
          pinSvgs.push(pinSvg);
          cache.pinLayers.push({ k: def.k, el: pinSvg });
        }
        serSvg.appendChild(gantt.g);
        serSvgs.push(serSvg);
        cache.seriesLayers.push({ k: def.k, el: serSvg });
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

    function activeGroupDefs() {
      var list = DEFS.filter(function (def) {
        if (entryOf(def)) return true;
        if (!def.group && switcherOn && slotsOf(def.harness).some(function (s) { return s && !s.implicit; })) return true;
        return false;
      });
      return list;
    }
    function drawCharts(now) {
      if (!popover) return;
      if (!popover.hidden && popover.clientWidth > 0) lastChartW = popover.clientWidth;
      var box = popover.querySelector(".up-charts");
      if (!box) return;
      box.textContent = "";
      chartCache = { focusLayers: [], seriesLayers: [], pinLayers: [], previewLayers: [], callouts: [] };
      lastAppliedVisSig = null;
      var activeDefs = activeGroupDefs();
      if (!activeDefs.length) return;
      var grid = el("div", "up-cgrid");
      box.appendChild(grid);
      var inactiveSlots = inactiveSlotsList();
      [["five_hour", "5H"], ["seven_day", "7D"]].forEach(function (cfg) {
        var kind = cfg[0], shortKind = cfg[1];
        var panel = el("div", "up-cpanel");
        panel.setAttribute("data-kind", kind);
        var head = el("div", "up-cp-h");
        head.appendChild(el("span", "up-cp-t", windowLabel(kind) + " (" + shortKind + ")"));
        head.appendChild(el("span", "up-cp-s", t(mode === "progress" ? "subProgress" : "subTimeline")));
        panel.appendChild(head);
        var body = el("div", "up-cp-body");
        panel.appendChild(body);
        grid.appendChild(panel);
        var W = (body.clientWidth && body.clientWidth > 120) ? Math.round(body.clientWidth) : 300;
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
          res.cache.callouts.forEach(function (c) { body.appendChild(c.el); });
          chartCache.focusLayers = chartCache.focusLayers.concat(res.cache.focusLayers);
          chartCache.seriesLayers = chartCache.seriesLayers.concat(res.cache.seriesLayers);
          chartCache.pinLayers = chartCache.pinLayers.concat(res.cache.pinLayers);
          chartCache.previewLayers = chartCache.previewLayers.concat(res.cache.previewLayers);
          chartCache.callouts = chartCache.callouts.concat(res.cache.callouts);
          var missing = activeDefs.filter(function (d) { return !list.some(function (s) { return s.def === d; }); });
          if (missing.length) {
            panel.appendChild(el("div", "up-cp-note", t("noCurve", missing.map(function (d) { return d.short; }).join(" · "))));
          }
        }
      });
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
      var pK = pDef ? pDef.k : null;
      var fNoQuota = focusKey && NON_QUOTA_DEFS.some(function (d) { return d.k === focusKey; });
      var f = (pK || fNoQuota) ? null : focusKey;
      var sig = (f || "") + "\x1f" + (pH || "") + "\x1f" + (pS || "");
      if (sig === lastAppliedVisSig) return;
      lastAppliedVisSig = sig;

      if (chartCache) {
        chartCache.focusLayers.forEach(function (item) {
          toggleCls(item.el, "is-focus", !!f && item.k === f);
        });
        chartCache.seriesLayers.forEach(function (item) {
          toggleCls(item.el, "is-focus", !!f && item.k === f);
          toggleCls(item.el, "is-preview-base", !!pK && item.k === pK);
          toggleCls(item.el, "is-dim", (!!f && item.k !== f) || (!!pK && item.k !== pK));
        });
        chartCache.pinLayers.forEach(function (item) {
          toggleCls(item.el, "is-focus", !!f && item.k === f);
          toggleCls(item.el, "is-preview-base", !!pK && item.k === pK);
          toggleCls(item.el, "is-dim", (!!f && item.k !== f) || (!!pK && item.k !== pK));
        });
        chartCache.previewLayers.forEach(function (item) {
          toggleCls(item.el, "is-preview-on", !!pH && item.h === pH && item.slot === pS);
        });
        chartCache.callouts.forEach(function (item) {
          if (item.pH) {
            item.el.hidden = !(!!pH && item.pH === pH && item.pS === pS);
          } else {
            item.el.hidden = !(!!f && item.k === f);
          }
        });
      }
      if (rowCache) {
        rowCache.forEach(function (row) {
          var isPrevRow = !!pK && row.k === pK;
          toggleCls(row.el, "is-focus", (!!f && row.k === f) || isPrevRow);
          toggleCls(row.el, "is-dim", (!!f && row.k !== f) || (!!pK && row.k !== pK));
          toggleCls(row.el, "is-previewing", isPrevRow);
          row.liveCells.forEach(function (cell) { cell.hidden = isPrevRow; });
          row.liveStatus.forEach(function (st) { st.hidden = isPrevRow; });
          row.prevCells.forEach(function (item) { item.el.hidden = !(isPrevRow && item.slot === pS); });
          row.nocacheEls.forEach(function (item) { item.el.hidden = !(isPrevRow && item.slot === pS); });
        });
      }
    }
    function setFocus(k, lock) {
      focusKey = k;
      if (lock !== undefined) focusLocked = !!lock;
      applyVisualState();
    }
    function unlockFocus() {
      if (!focusLocked && !focusKey) return false;
      focusLocked = false;
      focusKey = null;
      lastHoverTarget = null;
      applyVisualState();
      return true;
    }
    function toggleLock(k) {
      if (focusLocked && focusKey === k) { focusLocked = false; focusKey = null; }
      else { focusKey = k; focusLocked = true; }
      lastHoverTarget = null;
      applyVisualState();
    }
    function setPreview(harness, slotId) {
      var nextH = harness || null, nextS = slotId || null;
      var curH = previewState && previewState.harness || null;
      var curS = previewState && previewState.slotId || null;
      if (nextH === curH && nextS === curS) return;
      previewState = nextH && nextS ? { harness: nextH, slotId: nextS } : null;
      if (!previewState) lastHoverTarget = null;
      applyVisualState();
      if (popover) {
        var curW = popover.offsetWidth || 0, curHgt = popover.offsetHeight || 0;
        if (curW !== lastPlacedW || curHgt !== lastPlacedH) place();
      }
    }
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
    /* ---- Account slot pills, provider rows, sessions drawer, Group 1 (fragment of the usage.js closure) ---- */
    function buildSlotPills(harness) {
      var list = slotsOf(harness);
      if (list.length < 2) return null;
      var wrap = el("span", "up-slots");
      wrap.setAttribute("role", "group");
      wrap.setAttribute("aria-label", harness);
      list.forEach(function (slot) {
        var lbl = slot.id === "default" ? t("defaultSlot") : (slot.label || slot.id);
        var isBusy = busyHarness === harness && busySlotId === slot.id;
        var b = el("button", "up-sp" + (isBusy ? " busy" : ""), lbl);
        b.type = "button";
        b.setAttribute("data-slot-harness", harness);
        b.setAttribute("data-slot-id", slot.id);
        b.setAttribute("aria-pressed", String(!!slot.active));
        b.disabled = switchBusy;
        b.title = slot.active ? t("slotActiveTip", lbl) : t("slotSwitchTip", lbl);
        b.addEventListener("click", function (ev) {
          if (ev && ev.stopPropagation) ev.stopPropagation();
          if (slot.active || switchBusy) return;
          setPreview(null, null);
          switchHarnessSlot(harness, slot.id, lbl);
        });
        var hDef = defForHarness(harness, "");
        // Antigravity keeps one probed quota set (the active slot's), so inactive slots have no cached preview.
        if (!slot.active && harness !== "agy" && !(hDef && hDef.noQuota)) {
          b.addEventListener("mouseenter", function () { setPreview(harness, slot.id); });
          b.addEventListener("mouseleave", function () { setPreview(null, null); });
          b.addEventListener("focus", function () { setPreview(harness, slot.id); });
          b.addEventListener("blur", function () { setPreview(null, null); });
        }
        wrap.appendChild(b);
      });
      return wrap;
    }
    function buildAuthCta() {
      var a = el("a", "up-pill fail sm", t("signInRequired"));
      a.href = "/settings?section=account";
      if (openSettings) {
        a.addEventListener("click", function (e) {
          if (e && (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button)) return;
          if (e && e.preventDefault) e.preventDefault();
          if (e && e.stopPropagation) e.stopPropagation();
          openSettings("/settings?section=account", a);
        });
      }
      return a;
    }
    function buildRowBanner(harness) {
      var b = banners[harness];
      if (!b || !b.text) return null;
      var n = el("div", "up-rbanner" + (b.tone ? " " + b.tone : ""));
      n.setAttribute("role", "status");
      n.appendChild(svgIcon(b.tone === "warn" || b.tone === "fail" ? WARN_PATH : CHECK_PATH, "up-ic"));
      n.appendChild(el("span", "", b.text));
      return n;
    }
    function buildProviderRow(def, now, withSlots) {
      var e = entryOf(def);
      var slots = withSlots && switcherOn ? slotsOf(def.harness) : [];
      if (!e && !slots.some(function (s) { return s && !s.implicit; })) return null;
      var r = el("div", "up-hr");
      r.setAttribute("data-k", def.k);
      var rec = { k: def.k, el: r, liveCells: [], liveStatus: [], prevCells: [], nocacheEls: [] };
      var id = el("div", "up-hr-id");
      id.appendChild(hbadge(def, false));
      var displayName = def.harness === "codex" && e && e.harness === "codex_openai" ? localizedEntryName(e)
        : (def.group && e && e.label ? e.label : def.name);
      id.appendChild(el("span", "up-hr-name", displayName));
      if (withSlots && switcherOn) {
        var pills = buildSlotPills(def.harness);
        if (pills) id.appendChild(pills);
      }
      r.appendChild(id);
      var s5 = activeSeries(def, "five_hour", now);
      var s7 = activeSeries(def, "seven_day", now);
      if (e && e.pending) {
        var pendEl = el("div", "up-hr-status up-hr-status-live");
        pendEl.setAttribute("aria-busy", "true");
        var sp = el("span", "spin"); sp.setAttribute("aria-hidden", "true");
        pendEl.appendChild(sp);
        pendEl.appendChild(el("span", "", t("pending")));
        r.appendChild(pendEl);
        rec.liveStatus.push(pendEl);
      } else if (!s5 && !s7) {
        var st = el("div", "up-hr-status up-hr-status-live");
        st.appendChild(el("span", "", e ? statusText(e.status) : t("unavailable")));
        if (e && e.status === "sign-in required" && !def.group) st.appendChild(buildAuthCta());
        r.appendChild(st);
        rec.liveStatus.push(st);
      } else {
        var l5 = buildNumCell(s5, "five_hour", now, "up-nc-live", null);
        var l7 = buildNumCell(s7, "seven_day", now, "up-nc-live", null);
        r.appendChild(l5);
        r.appendChild(l7);
        rec.liveCells.push(l5, l7);
      }
      // Pre-built inactive slot preview cells (hidden until pill hover/focus).
      if (withSlots && switcherOn && slots.length > 1) {
        slots.forEach(function (slot) {
          if (slot.active) return;
          var p5 = previewSeries(def, slot.id, "five_hour", now);
          var p7 = previewSeries(def, slot.id, "seven_day", now);
          if (p5 || p7) {
            var c5 = buildNumCell(p5, "five_hour", now, "up-nc-prev", { "data-preview-slot": slot.id });
            var c7 = buildNumCell(p7, "seven_day", now, "up-nc-prev", { "data-preview-slot": slot.id });
            c5.hidden = true; c7.hidden = true;
            r.appendChild(c5); r.appendChild(c7);
            rec.prevCells.push({ slot: slot.id, el: c5 }, { slot: slot.id, el: c7 });
          } else {
            var nc = el("div", "up-hr-status up-hr-nocache", t("previewNoCache"));
            nc.setAttribute("data-preview-slot", slot.id);
            nc.hidden = true;
            r.appendChild(nc);
            rec.nocacheEls.push({ slot: slot.id, el: nc });
          }
        });
      }
      if (rowCache) rowCache.push(rec);
      return r;
    }
    function eligibleConversations() {
      if (!accountData || !Array.isArray(accountData.conversations)) return [];
      return accountData.conversations.filter(function (c) {
        if (!c || c.hidden === true) return false;
        if (c.status === "closed" || c.status === "handed_off") return false;
        if (c.lifecycle && c.lifecycle !== "active_on") return false;
        var live = c.process === true || c.status === "running" || c.lifecycle === "active_on";
        if (!live) return false;
        var list = slotsOf(c.backend);
        return list.length > 1 || !!c.pending_account_slot;
      });
    }
    function drawSessions(preserveScrollTop, revealConfirm) {
      if (!popover) return;
      var box = popover.querySelector(".up-sess");
      if (!box) return;
      var prevBody = box.querySelector(".up-sess-body");
      var savedScrollTop = typeof preserveScrollTop === "number" ? preserveScrollTop : (prevBody ? prevBody.scrollTop : 0);
      box.textContent = "";
      if (!switcherOn || !accountData) { box.hidden = true; return; }
      var list = eligibleConversations();
      var hasMultiSlots = Object.keys((accountData && accountData.slots) || {}).some(function (h) { return slotsOf(h).length > 1; });
      if (!hasMultiSlots && !list.length) { box.hidden = true; return; }
      box.hidden = false;
      var pendCount = list.filter(function (c) { return !!c.pending_account_slot; }).length;
      var hd = el("button", "up-sess-hd");
      hd.type = "button";
      hd.setAttribute("aria-expanded", String(sessOpen));
      hd.appendChild(svgIcon(CHEV_PATH, "up-ic"));
      hd.appendChild(el("span", "", t("activeSessions") + " (" + list.length + ")"));
      if (pendCount > 0) hd.appendChild(el("span", "up-pill warn sm", t("sessQueuedBadge", pendCount)));
      hd.appendChild(el("span", "up-rsp"));
      hd.appendChild(el("span", "up-sub", t(sessOpen ? "sessCollapse" : "sessExpand")));
      hd.addEventListener("click", function (ev) {
        if (ev && ev.stopPropagation) ev.stopPropagation();
        sessOpen = !sessOpen;
        drawSessions();
        place();
      });
      box.appendChild(hd);
      if (!sessOpen) return;
      var body = el("div", "up-sess-body");
      if (!list.length) {
        body.appendChild(el("div", "up-sess-empty", t("sessEmpty")));
      }
      var confirmRow = null;
      list.forEach(function (conv) {
        var row = el("div", "up-srow");
        row.setAttribute("data-conv-id", conv.id);
        var top = el("div", "up-srow-t");
        var bDef = defForHarness(conv.backend, "");
        if (bDef) top.appendChild(hbadge(bDef, true));
        var titleText = conv.label || conv.id;
        var ttl = el("span", "up-ttl", titleText);
        ttl.title = titleText;
        top.appendChild(ttl);
        top.appendChild(el("span", "up-pill sm", conv.backend));
        row.appendChild(top);
        var slotsWrap = el("div", "up-srow-slots");
        var curSlot = conv.account_slot_id || "default";
        slotsOf(conv.backend).forEach(function (slot) {
          var isCur = slot.id === curSlot, isQueued = conv.pending_account_slot === slot.id;
          var lbl = slot.id === "default" ? t("defaultSlot") : (slot.label || slot.id);
          var sb = el("button", "up-sp" + (isQueued ? " queued" : ""), lbl);
          sb.type = "button";
          sb.setAttribute("data-slot-id", slot.id);
          sb.setAttribute("aria-pressed", String(isCur));
          sb.disabled = switchBusy;
          if (isQueued) {
            var qTag = el("span", "up-qtag", t("queuedShort"));
            sb.appendChild(qTag);
          }
          sb.addEventListener("click", function (ev) {
            if (ev && ev.stopPropagation) ev.stopPropagation();
            if (isCur || switchBusy) return;
            confirmConv = { convId: conv.id, backend: conv.backend, slotId: slot.id, slotLabel: lbl, convTitle: titleText };
            drawSessions(null, true);
            place();
          });
          slotsWrap.appendChild(sb);
        });
        if (conv.pending_account_slot) {
          slotsWrap.appendChild(el("span", "up-pend", "\u2192 " + t("queuedSlot", slotDisplayLabel(conv.backend, conv.pending_account_slot))));
          var quickNow = el("button", "up-cbtn primary", t("switchNow"));
          quickNow.type = "button";
          quickNow.setAttribute("data-mode", "now");
          quickNow.disabled = switchBusy;
          quickNow.addEventListener("click", function (ev) {
            if (ev && ev.stopPropagation) ev.stopPropagation();
            switchSessionSlot(conv, conv.pending_account_slot, "now");
          });
          slotsWrap.appendChild(quickNow);
        }
        row.appendChild(slotsWrap);
        if (confirmConv && confirmConv.convId === conv.id) {
          var cf = el("div", "up-confirm");
          cf.setAttribute("role", "group");
          cf.appendChild(el("span", "", t("switchConfirm", confirmConv.slotLabel, confirmConv.convTitle)));
          [[t("switchNow"), "now", "primary"], [t("switchBoundary"), "queue", ""]].forEach(function (cfg) {
            var cb = el("button", "up-cbtn" + (cfg[2] ? " " + cfg[2] : ""), cfg[0]);
            cb.type = "button";
            cb.setAttribute("data-mode", cfg[1]);
            cb.disabled = switchBusy;
            cb.addEventListener("click", function (ev) {
              if (ev && ev.stopPropagation) ev.stopPropagation();
              switchSessionSlot(conv, confirmConv.slotId, cfg[1]);
            });
            cf.appendChild(cb);
          });
          var cancelBtn = el("button", "up-cbtn", t("cancel"));
          cancelBtn.type = "button";
          cancelBtn.disabled = switchBusy;
          cancelBtn.addEventListener("click", function (ev) {
            if (ev && ev.stopPropagation) ev.stopPropagation();
            confirmConv = null;
            drawSessions();
            place();
          });
          cf.appendChild(cancelBtn);
          row.appendChild(cf);
          confirmRow = row;
        }
        body.appendChild(row);
      });
      box.appendChild(body);
      if (savedScrollTop > 0) body.scrollTop = savedScrollTop;
      if (revealConfirm && confirmRow && typeof confirmRow.scrollIntoView === "function") {
        confirmRow.scrollIntoView({ block: "nearest" });
      }
    }
    function drawGroup1(now) {
      if (!popover) return;
      var g = popover.querySelector(".up-grp1");
      if (!g) return;
      var prevSess = popover.querySelector(".up-sess");
      var prevSessBody = prevSess ? prevSess.querySelector(".up-sess-body") : null;
      var savedSessScroll = prevSessBody ? prevSessBody.scrollTop : 0;
      g.textContent = "";
      rowCache = [];
      lastAppliedVisSig = null;
      var hd = el("div", "up-grp-h");
      hd.appendChild(el("span", "up-grp-n", "\u2460"));
      var titleWrap = el("span", "up-grp-t", t("group1Title"));
      titleWrap.appendChild(el("small", "", t("group1Hint")));
      hd.appendChild(titleWrap);
      g.appendChild(hd);
      var rows = el("div", "up-rows");
      var clRow = buildProviderRow(DEFS[0], now, true);
      if (clRow) {
        rows.appendChild(clRow);
        var b1 = buildRowBanner("claude");
        if (b1) rows.appendChild(b1);
      }
      var cxRow = buildProviderRow(DEFS[1], now, true);
      if (cxRow) {
        rows.appendChild(cxRow);
        var b2 = buildRowBanner("codex");
        if (b2) rows.appendChild(b2);
      }
      // Antigravity nested group (handles gemini + claude_gpt, or single bare agy entry, or harness_auth single_slot)
      var agyG = entryOf(DEFS[2]), agyC = entryOf(DEFS[3]);
      var agyBare = (data.entries || []).filter(function (e) { return e.harness === "agy" && !e.group; })[0] || null;
      var agyAuth = accountData && Array.isArray(accountData.harness_auth)
        ? accountData.harness_auth.filter(function (item) { return item && item.harness === "agy" && item.single_slot && (item.available || item.probed || item.auth_required); })[0] || null
        : null;
      var agySlotList = switcherOn ? slotsOf("agy") : [];
      var agyMulti = agySlotList.length > 1;
      if (agyG || agyC || agyBare || agyAuth || agyMulti) {
        var hg = el("div", "up-hg");
        hg.setAttribute("data-slot-harness", "agy");
        if (!agyMulti) hg.setAttribute("data-readonly-slot", "1");
        var hh = el("div", "up-hg-h");
        var ab = el("span", "up-hb", "Ag"); ab.setAttribute("data-k", "agy");
        hh.appendChild(ab);
        hh.appendChild(el("span", "up-hr-name", "Antigravity"));
        var authReq = (agyAuth && agyAuth.auth_required) ||
          ((agyBare && agyBare.status === "sign-in required") && !agyG && !agyC) ||
          ((agyG && agyG.status === "sign-in required") && (!agyC || agyC.status === "sign-in required"));
        var agyPills = agyMulti ? buildSlotPills("agy") : null;
        if (agyPills) hh.appendChild(agyPills);
        if (authReq) {
          hh.appendChild(buildAuthCta());
        } else if (!agyMulti) {
          hh.appendChild(el("span", "up-pill ok sm dot", t("singleAccount")));
        }
        hg.appendChild(hh);
        var kids = el("div", "up-hg-kids");
        if (agyG) { var gr = buildProviderRow(DEFS[2], now, false); if (gr) kids.appendChild(gr); }
        if (agyC) { var cr = buildProviderRow(DEFS[3], now, false); if (cr) kids.appendChild(cr); }
        if (agyBare && !agyG && !agyC) {
          var bareRow = el("div", "up-hr");
          var bId = el("div", "up-hr-id"); bId.appendChild(el("span", "up-hr-name", localizedEntryName(agyBare)));
          bareRow.appendChild(bId);
          var bSt = el("div", "up-hr-status", statusText(agyBare.status));
          bareRow.appendChild(bSt);
          kids.appendChild(bareRow);
        }
        if (kids.children.length) hg.appendChild(kids);
        rows.appendChild(hg);
      }
      // Managed Pi (pi-rpc) compact switcher row without data-k so hover/click never
      // locks or dims Claude/Codex/Agy quota charts or rows.
      var piSlots = switcherOn ? slotsOf("pi-rpc") : [];
      if (switcherOn && piSlots.length > 0 && ((accountData && accountData.pi_runtime && accountData.pi_runtime.installed) || piSlots.length > 1)) {
        var piDef = defForHarness("pi-rpc", "");
        var piRow = el("div", "up-hr up-hr-noquota");
        piRow.setAttribute("data-slot-harness", "pi-rpc");
        var piId = el("div", "up-hr-id");
        if (piDef) piId.appendChild(hbadge(piDef, false));
        piId.appendChild(el("span", "up-hr-name", "Pi"));
        if (piSlots.length >= 2) {
          var piPills = buildSlotPills("pi-rpc");
          if (piPills) piId.appendChild(piPills);
        } else {
          var activePi = piSlots.filter(function (s) { return s.active; })[0] || piSlots[0];
          var piLbl = activePi.id === "default" ? t("defaultSlot") : (activePi.label || activePi.id);
          piId.appendChild(el("span", "up-pill sm", piLbl));
        }
        piRow.appendChild(piId);
        var piSt = el("div", "up-hr-status");
        piSt.appendChild(el("span", "", t("piNoQuotaNote")));
        if (piSlots.length < 2) {
          var piManage = el("a", "usage-manage-link", t("manageAccounts"));
          piManage.href = "/settings?section=account&provider=pi-rpc";
          if (openSettings) {
            piManage.addEventListener("click", function (ev) {
              if (ev && (ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey || ev.button)) return;
              if (ev && ev.preventDefault) ev.preventDefault();
              if (ev && ev.stopPropagation) ev.stopPropagation();
              openSettings("/settings?section=account&provider=pi-rpc", piManage);
            });
          }
          piSt.appendChild(piManage);
        }
        piRow.appendChild(piSt);
        rows.appendChild(piRow);
        var bPi = buildRowBanner("pi-rpc");
        if (bPi) rows.appendChild(bPi);
      }
      g.appendChild(rows);
      drawSessions(savedSessScroll);
    }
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

    function tmAddTotals(dst, src) {
      if (!src) return;
      dst.input += Number(src.input) || 0;
      dst.output += Number(src.output) || 0;
      dst.cacheRead += Number(src.cacheRead) || 0;
      dst.cacheWrite += Number(src.cacheWrite) || 0;
      dst.turns += Number(src.turns) || 0;
      // Legacy rows retain their token mass as unpriced when combined with new rows.
      var keys = ["pricedUSD", "pricedTokens", "unpricedTokens", "unmatchedModelRows"];
      if (keys.every(function (key) { return typeof src[key] === "number" && Number.isFinite(src[key]); })) {
        keys.forEach(function (key) { dst[key] += src[key]; });
      } else {
        dst.unpricedTokens += tmSumTotals(src);
      }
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

    function hasTokenMatrixData() {
      var tm = data && data.tokenMatrix;
      if (!tm || !tm.harnesses) return false;
      for (var i = 0; i < TM_HARNESSES.length; i++) {
        var hv = tm.harnesses[TM_HARNESSES[i].id];
        if (!hv) continue;
        if (tmSumTotals(tmRolling(hv, "35d").totals) > 0 || (hv.hourly && hv.hourly.length)) return true;
        if (tmSumTotals(hv.totals35d) > 0 || tmSumTotals(hv.totals7d) > 0) return true;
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
          var cell = offsets[entry[0]];
          if (!cell) return;
          var totals = cell.harnesses[row.def.id] || (cell.harnesses[row.def.id] = tmBlankTotals());
          var part = { input: entry[1], output: entry[2], cacheRead: entry[3], cacheWrite: entry[4], turns: entry[5] };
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
      var pinned = popover ? popover.querySelector(".up-pinned") : null;
      if (popover.hidden) {
        pendingTokenMode = view;
        return;
      }
      pendingTokenMode = null;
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
        renderedTokenView = null;
        return;
      }
      renderedTokenView = view;
      tokenRenderCleanup = spec.draw(host, payload, now, pinned) || null;
    }

    function flushTokenView() {
      if (shown && pendingTokenMode) drawTokenView(pendingTokenMode, Date.now());
    }
    // Matrix: rolling totals and reset-aligned weekly detail.
    registerTokenView("matrix", "modeMatrix", (function () {
      var expanded = new Set(), autoExpanded = false;
      var copy = {
        cumulative: "js.usage.tm_a_cumulative", hit: "js.usage.tm_a_hit",
        pace: "js.usage.tm_a_pace", top: "js.usage.tm_a_top",
        breakdown: "js.usage.tm_a_breakdown", paceDelta: "js.usage.tm_a_pace_delta",
        perHour: "js.usage.tm_a_per_hour", share: "js.usage.tm_a_share",
        title: "js.usage.tm_a_title", hint: "js.usage.tm_a_hint",
        harness: "js.usage.tm_harness", rollingWeek: "js.usage.tm_a_rolling_week",
        composition: "js.usage.tm_a_composition", trend: "js.usage.tm_a_trend"
      };
      function tr(key, ...args) { return window.wsT(copy[key], ...args); }

      function addCard(strip, label, value, subtitle, note, positive) {
        var card = el("div", "up-tv-a-kpi");
        var head = el("div", "up-tv-kpi-label", label);
        if (note) head.appendChild(el("span", "up-tv-pill" + (positive ? " is-positive" : ""), note));
        card.appendChild(head);
        card.appendChild(value);
        if (subtitle) card.appendChild(el("div", "up-tv-kpi-sub dim", subtitle));
        strip.appendChild(card);
        return card;
      }

      function kpis(roster, totals) {
        var strip = el("div", "up-tv-a-kpis");
        var all = totals["35d"];
        var recent = totals["3h"];
        var hit = tmCacheHitPercent(all);
        var pace = tmSumTotals(recent) / 3;
        var baseline = tmSumTotals(totals["24h"]) / 24;
        var delta = baseline ? Math.round((pace / baseline - 1) * 100) : 0;
        var top = roster.reduce(function (best, row) {
          var total = tmSumTotals(tmRolling(row.usage, "7d").totals);
          return total > best.total ? { def: row.def, total: total } : best;
        }, { def: null, total: 0 });
        addCard(strip, tr("cumulative"), tmNumber("div", "up-tv-kpi-value", tmSumTotals(all)),
          tr("breakdown", formatMatrixTokens(all.input), formatMatrixTokens(all.output), formatMatrixTokens(all.cacheRead + all.cacheWrite)));
        var hitCard = addCard(strip, tr("hit"), el("div", "up-tv-kpi-value", tmPercent(hit, 1)), "",
          t("tmColCacheRead") + " " + formatMatrixTokens(all.cacheRead), hit !== null);
        var meter = el("div", "up-tv-meter");
        var fill = el("i");
        fill.style.width = (hit || 0) + "%";
        meter.appendChild(fill);
        hitCard.appendChild(meter);
        addCard(strip, tr("pace"), tmNumber("div", "up-tv-kpi-value", tmSumTotals(recent)),
          tr("perHour", formatMatrixTokens(pace)) + " · " + t("tmTurns", tmExactTitle(recent.turns)),
          tr("paceDelta", (delta >= 0 ? "+" : "") + tmPercent(delta, 0)), delta >= 0);
        var topValue = el("div", "up-tv-kpi-value");
        if (top.def) topValue.appendChild(tmBadge(top.def));
        topValue.appendChild(top.def ? tmNumber("span", "", top.total) : el("span", "", "—"));
        addCard(strip, tr("top"), topValue, top.def ? top.def.label + " · " + tr("share",
          tmPercent(top.total / tmSumTotals(totals["7d"]) * 100, 1)) : "");
        return strip;
      }

      function windowCell(range, totals, grand) {
        var td = el("td", range === "7d" ? "up-tv-a-week" : "");
        var total = tmSumTotals(totals);
        td.appendChild(total ? tmNumber("div", "up-tv-a-num", total) : el("div", "dim", "—"));
        if (total) {
          td.appendChild(el("div", "up-tv-a-sub dim", tmPercent(total / grand * 100, 0) +
            " · " + t("tmTurns", tmExactTitle(totals.turns))));
        }
        return td;
      }

      function detail(row, current) {
        var box = el("div", "up-tv-a-detail");
        if (!tmSumTotals(current.totals)) {
          box.appendChild(el("p", "dim", t("tmEmptyFilter")));
          return box;
        }
        var table = el("table", "up-tv-table up-tv-a-models");
        var head = table.appendChild(el("thead")).appendChild(el("tr"));
        head.appendChild(el("th", "", t("tmColModel") + " · 35D"));
        TM_STACK_KEYS.forEach(function (type) { head.appendChild(el("th", "", t(type.i18n))); });
        head.appendChild(el("th", "", t("tmColTotal")));
        var body = table.appendChild(el("tbody"));
        current.models.forEach(function (model) {
          var trEl = body.appendChild(el("tr"));
          var name = werkPrettyModel(model.model);
          trEl.appendChild(el("td", "", name)).title = model.model;
          TM_STACK_KEYS.forEach(function (type) { trEl.appendChild(tmNumber("td", "", model[type.key])); });
          trEl.appendChild(tmNumber("td", "", tmSumTotals(model)));
        });
        box.appendChild(table);
        var trend = box.appendChild(el("div", "up-tv-a-trend"));
        var heading = trend.appendChild(el("div", "up-tv-panel-head"));
        heading.appendChild(el("strong", "", tr("trend")));
        heading.appendChild(el("span", "up-tv-pill", t(row.usage.resetAnchor === "seven_day" ? "tmAnchorSevenDay" : "tmAnchorUtcWeek")));
        var weeks = row.usage.weeklyWindows || [];
        var max = Math.max(1, ...weeks.map(function (week) { return tmSumTotals(week.totals); }));
        var bars = trend.appendChild(el("div", "up-tv-a-bars"));
        var dateFormat = new Intl.DateTimeFormat(locale(), { month: "short", day: "numeric" });
        weeks.forEach(function (week) {
          var total = tmSumTotals(week.totals);
          var bar = bars.appendChild(el("div", "up-tv-a-bar"));
          var fill = bar.appendChild(el("i", week.current ? "is-on" : ""));
          fill.style.height = Math.max(3, total / max * 38) + "px";
          setVar(fill, "--up-tv-hue", row.def.color);
          fill.title = tmExactTitle(total);
          bar.appendChild(el("span", "dim", week.current ? t("tmWeekCurrent") : dateFormat.format(week.startMs)));
        });
        return box;
      }

      return function drawMatrix(host, payload, now, pinned) {
        var roster = tmRoster(payload);
        if (!autoExpanded) {
          var active = roster.map(function (row, idx) {
            return { id: row.def.id, total: tmSumTotals(tmRolling(row.usage, "35d").totals), idx: idx };
          }).filter(function (item) {
            return item.total > 0;
          });
          if (active.length) {
            active.sort(function (a, b) {
              return (b.total - a.total) || (a.idx - b.idx);
            });
            for (var i = 0; i < Math.min(2, active.length); i++) {
              expanded.add(active[i].id);
            }
            autoExpanded = true;
          }
        }
        var totals = {};
        TM_RANGES.forEach(function (range) {
          totals[range] = tmBlankTotals();
          roster.forEach(function (row) { tmAddTotals(totals[range], tmRolling(row.usage, range).totals); });
        });
        var pinTarget = pinned || host;
        if (pinned) {
          pinned.hidden = false;
          if (pinned !== host) pinned.textContent = "";
        }
        pinTarget.appendChild(kpis(roster, totals));
        var head = pinTarget.appendChild(el("div", "up-tv-panel-head"));
        var label = head.appendChild(el("div", "up-tv-panel-title"));
        label.appendChild(el("strong", "", tr("title")));
        label.appendChild(el("span", "dim", tr("hint")));
        var legend = head.appendChild(el("div", "up-tv-a-legend dim"));
        TM_STACK_KEYS.forEach(function (type) {
          var key = legend.appendChild(el("span"));
          key.appendChild(el("i")).style.background = "var(--" + type.color + ")";
          key.appendChild(el("span", "", t(type.i18n)));
        });
        var panel = host.appendChild(el("section", "up-tv-panel up-tv-table-wrap"));
        var table = panel.appendChild(el("table", "up-tv-table up-tv-a-table"));
        var headings = table.appendChild(el("thead")).appendChild(el("tr"));
        [tr("harness"), "3H", "24H", tr("rollingWeek"), "35D", tr("composition")].forEach(function (text, i) {
          headings.appendChild(el("th", i === 3 ? "up-tv-a-week" : i === 5 ? "up-tv-a-comp-col" : "", text));
        });
        var body = table.appendChild(el("tbody"));
        roster.forEach(function (row) {
          var current = tmRolling(row.usage, "35d");
          var total = tmSumTotals(current.totals);
          var trEl = body.appendChild(el("tr", "up-tv-a-row" + (total ? "" : " is-zero")));
          trEl.setAttribute("data-harness", row.def.id);
          var detailRow = el("tr", "up-tv-a-detail-row");
          detailRow.hidden = true;
          var detailCell = detailRow.appendChild(el("td", "up-tv-a-detail-cell"));
          detailCell.colSpan = 6;
          function showDetail(on) {
            detailCell.textContent = "";
            detailRow.hidden = !on;
            button.setAttribute("aria-expanded", String(on));
            if (on) detailCell.appendChild(detail(row, current));
          }
          function toggle() {
            autoExpanded = true;
            if (expanded.has(row.def.id)) expanded.delete(row.def.id);
            else expanded.add(row.def.id);
            showDetail(expanded.has(row.def.id));
            place();
          }
          var button = tmButton("up-tv-harness", "", function (e) { e.stopPropagation(); toggle(); });
          button.appendChild(el("span", "up-tv-chevron", "›")).setAttribute("aria-hidden", "true");
          button.appendChild(tmBadge(row.def));
          button.appendChild(el("span", "up-tv-harness-name", row.def.label));
          trEl.appendChild(el("td")).appendChild(button);
          trEl.addEventListener("click", toggle);
          TM_RANGES.forEach(function (range) {
            trEl.appendChild(windowCell(range, tmRolling(row.usage, range).totals, tmSumTotals(totals[range])));
          });
          var composition = trEl.appendChild(el("td", "up-tv-a-comp-col"));
          composition.appendChild(tmComposition(current.totals));
          var hit = tmCacheHitPercent(current.totals);
          composition.appendChild(el("div", "up-tv-a-sub dim", hit === null ? "—" : t("tmCacheHit", hit.toFixed(0))));
          body.appendChild(detailRow);
          showDetail(expanded.has(row.def.id));
        });
        var foot = table.appendChild(el("tfoot")).appendChild(el("tr"));
        foot.appendChild(el("td", "", t("tmTotalRow")));
        TM_RANGES.forEach(function (range) {
          foot.appendChild(tmNumber("td", range === "7d" ? "up-tv-a-week" : "", tmSumTotals(totals[range])));
        });
        foot.appendChild(el("td", "up-tv-a-comp-col")).appendChild(tmComposition(totals["35d"]));
      };
    })());
    // Heatmap: display UTC bucket starts in the browser's local calendar.
    registerTokenView("heatmap", "modeHeatmap", (function () {
      var harness = null, metric = "total", pinned = null;
      var copy = {
        all: "js.usage.tm_c_all", total: "js.usage.tm_c_total", output: "js.usage.tm_c_output",
        read: "js.usage.tm_col_cache_read", low: "js.usage.tm_c_low", high: "js.usage.tm_c_high",
        noData: "js.usage.tm_c_no_data", selected: "js.usage.tm_c_selected",
        summary: "js.usage.tm_c_summary", peak: "js.usage.tm_c_peak",
        savings: "js.usage.tm_c_savings", rolling: "js.usage.tm_c_rolling",
        weekly: "js.usage.tm_c_weekly", noModel: "js.usage.tm_c_no_model"
      };
      var metrics = [["total", "total"], ["output", "output"], ["cacheRead", "read"]];
      function tr(key, ...args) { return window.wsT(copy[key], ...args); }
      function amount(t) { return metric === "total" ? tmSumTotals(t) : t[metric]; }

      return function drawHeatmap(host, payload, now, pinnedSlot) {
        var roster = tmRoster(payload);
        var days = tmLocalGrid(payload, now, 35);
        var pinnedDay = days.findIndex(function (day) { return day.date.getTime() === pinned; });
        if (pinnedDay < 0) pinnedDay = days.length - 1;
        var longDate = new Intl.DateTimeFormat(locale(), { month: "long", day: "numeric", weekday: "short" });
        var shortDate = new Intl.DateTimeFormat(locale(), { month: "numeric", day: "numeric" });
        var hourFormat = new Intl.NumberFormat(locale(), { minimumIntegerDigits: 2 });
        function hourText(hour) { return hourFormat.format(hour) + ":00"; }
        function totalsAt(day, hour) {
          var cell = days[day].cells[hour];
          if (!cell) return null;
          return harness ? cell.harnesses[harness] || emptyTokenTotals : cell.totals;
        }

        var pinTarget = pinnedSlot || host;
        if (pinnedSlot) {
          pinnedSlot.hidden = false;
          if (pinnedSlot !== host) pinnedSlot.textContent = "";
        }
        var head = pinTarget.appendChild(el("div", "up-tv-c-toolbar"));
        var chips = head.appendChild(el("div", "up-tv-controls"));
        var harnessButtons = new Map();
        harnessButtons.set(null, chips.appendChild(tmButton("up-tv-control", tr("all"), function () { chooseHarness(null); })));
        roster.forEach(function (row) {
          var zero = !tmSumTotals(tmRolling(row.usage, "35d").totals);
          var button = tmButton("up-tv-control" + (zero ? " is-zero" : ""), "", function () { chooseHarness(row.def.id); });
          button.appendChild(tmBadge(row.def));
          button.appendChild(el("span", "", row.def.label));
          chips.appendChild(button);
          harnessButtons.set(row.def.id, button);
        });
        var controls = head.appendChild(el("div", "up-tv-controls"));
        var metricButtons = new Map();
        metrics.forEach(function (item) {
          var button = tmButton("up-tv-control", tr(item[1]), function () {
            if (metric === item[0]) return;
            metric = item[0];
            updateGrid();
            place();
          });
          button.setAttribute("data-metric", item[0]);
          metricButtons.set(item[0], controls.appendChild(button));
        });
        var scale = controls.appendChild(el("div", "up-tv-c-scale dim", tr("low")));
        [0, 24, 48, 76, 100].forEach(function (step) {
          setVar(scale.appendChild(el("i", "up-tv-c-swatch" + (step === 100 ? " is-peak" : ""))), "--up-tv-level", step + "%");
        });
        scale.appendChild(el("span", "", tr("high")));

        var panel = host.appendChild(el("section", "up-tv-panel up-tv-c-panel"));

        var stage = panel.appendChild(el("div", "up-tv-c-stage"));
        var grid = stage.appendChild(el("div", "up-tv-c-grid"));
        var axis = grid.appendChild(el("div", "up-tv-c-axis dim"));
        axis.appendChild(el("span"));
        for (var hour = 0; hour < 24; hour++) axis.appendChild(el("span", "", hour % 6 === 0 ? hourText(hour) : ""));
        var columns = [], markers = [], cells = [];
        days.forEach(function (day, index) {
          var column = grid.appendChild(el("div", "up-tv-c-day"));
          columns.push(column);
          var date = longDate.format(day.date);
          var marker = tmButton("up-tv-c-date", "", function () { pinDay(index); });
          marker.title = date;
          marker.setAttribute("aria-label", date);
          if (index % 5 === 0 || index === 34) marker.appendChild(el("span", "up-tv-c-date-label", shortDate.format(day.date)));
          if (index % 10 === 0 || index === 34) toggleCls(marker, "up-tv-c-date-major", true);
          markers.push(column.appendChild(marker));
          var row = [];
          for (var h = 0; h < 24; h++) {
            var cell = column.appendChild(el("div", "up-tv-c-cell"));
            cell.setAttribute("data-day", String(index));
            cell.setAttribute("data-hour", String(h));
            row.push(cell);
          }
          cells.push(row);
        });
        var tip = stage.appendChild(el("div", "up-w-tip up-tv-c-tip"));
        tip.hidden = true;
        var strip = panel.appendChild(el("div", "up-tv-c-pin"));
        var pinLabel = strip.appendChild(el("strong"));
        var pinStats = strip.appendChild(el("span", "up-tv-c-pin-stats"));
        var pinPeak = strip.appendChild(el("span", "dim"));

        var cards = host.appendChild(el("div", "up-tv-c-cards"));
        var cardButtons = new Map();
        roster.forEach(function (row) {
          var recent = tmRolling(row.usage, "3h").totals;
          var week = tmRolling(row.usage, "7d");
          var hit = tmCacheHitPercent(week.totals);
          var zero = !tmSumTotals(tmRolling(row.usage, "35d").totals);
          var card = cards.appendChild(tmButton("up-tv-c-card" + (zero ? " is-zero" : ""), "", function () { chooseHarness(row.def.id); }));
          card.setAttribute("data-harness", row.def.id);
          var heading = card.appendChild(el("span", "up-tv-c-card-head"));
          var name = heading.appendChild(el("span", "up-tv-c-card-name"));
          name.appendChild(tmBadge(row.def));
          name.appendChild(el("strong", "", row.def.label));
          heading.appendChild(el("span", "up-tv-pill" + (hit === null ? "" : " is-positive"), tr("savings", tmPercent(hit, 0))));
          var numbers = card.appendChild(el("span", "up-tv-c-numbers"));
          [["rolling", recent], ["weekly", week.totals]].forEach(function (entry) {
            var item = numbers.appendChild(el("span"));
            item.appendChild(el("span", "dim", tr(entry[0])));
            item.appendChild(tmNumber("b", "", tmSumTotals(entry[1])));
          });
          card.appendChild(tmComposition(week.totals));
          var foot = card.appendChild(el("span", "up-tv-c-card-foot dim"));
          foot.appendChild(el("span", "", week.models.length ? werkPrettyModel(week.models[0].model) : tr("noModel")));
          foot.appendChild(el("span", "", t("tmTurns", tmExactTitle(week.totals.turns))));
          cardButtons.set(row.def.id, card);
        });

        var pointerFrame = null, pointer = null, tipCell = null;
        function hideTip() {
          if (pointerFrame !== null && typeof window.cancelAnimationFrame === "function") window.cancelAnimationFrame(pointerFrame);
          pointerFrame = null;
          pointer = null;
          tipCell = null;
          tip.hidden = true;
        }
        function showTip() {
          pointerFrame = null;
          if (!pointer) return;
          var cell = pointer.target;
          var day = Number(getAttr(cell, "data-day"));
          var hour = Number(getAttr(cell, "data-hour"));
          if (tipCell !== cell) {
            var totals = totalsAt(day, hour);
            var rows = totals ? TM_STACK_KEYS.map(function (type) {
              return { mk: type.color, l: t(type.i18n), v: tmExactTitle(totals[type.key]) };
            }) : [];
            var foot = totals ? tmExactTitle(tmSumTotals(totals)) + " · " + t("tmTurns", tmExactTitle(totals.turns)) : tr("noData");
            fillWerkTip(tip, longDate.format(days[day].date) + " · " + hourText(hour), rows, foot);
            tipCell = cell;
          }
          var rect = stage.getBoundingClientRect();
          positionWerkTip(tip, rect.width, rect.height, pointer.clientX - rect.left, pointer.clientY - rect.top);
        }
        grid.addEventListener("pointermove", function (event) {
          if (getAttr(event.target, "data-day") == null) { hideTip(); return; }
          pointer = event;
          if (pointerFrame !== null) return;
          if (typeof window.requestAnimationFrame === "function") pointerFrame = window.requestAnimationFrame(showTip);
          else showTip();
        });
        grid.addEventListener("pointerleave", hideTip);
        grid.addEventListener("click", function (event) {
          var day = getAttr(event.target, "data-day");
          if (day != null) pinDay(Number(day));
        });

        function paintPin() {
          var sum = tmBlankTotals(), peakHour = null, peakValue = 0;
          for (var hour = 0; hour < 24; hour++) {
            var totals = totalsAt(pinnedDay, hour);
            tmAddTotals(sum, totals);
            if (totals && amount(totals) > peakValue) {
              peakHour = hour;
              peakValue = amount(totals);
            }
          }
          pinLabel.textContent = tr("selected", longDate.format(days[pinnedDay].date));
          pinStats.textContent = tr("summary", formatMatrixTokens(tmSumTotals(sum)), t("tmTurns", tmExactTitle(sum.turns)));
          pinStats.title = tmExactTitle(tmSumTotals(sum));
          pinPeak.textContent = peakHour === null ? "" : tr("peak", hourText(peakHour), formatMatrixTokens(peakValue));
          pinPeak.title = peakHour === null ? "" : tmExactTitle(peakValue);
        }
        function markColumn(index, on) {
          toggleCls(columns[index], "is-pinned", on);
          markers[index].setAttribute("aria-pressed", String(on));
        }
        function pinDay(index) {
          markColumn(pinnedDay, false);
          pinnedDay = index;
          pinned = days[index].date.getTime();
          markColumn(pinnedDay, true);
          paintPin();
          place();
        }
        function chooseHarness(id) {
          harness = harness === id ? null : id;
          updateGrid();
          place();
        }
        function updateGrid() {
          hideTip();
          harnessButtons.forEach(function (btn, id) { btn.setAttribute("aria-pressed", String(id === harness)); });
          cardButtons.forEach(function (btn, id) { btn.setAttribute("aria-pressed", String(id === harness)); });
          metricButtons.forEach(function (btn, key) { btn.setAttribute("aria-pressed", String(key === metric)); });
          var levels = cells.map(function (column, day) {
            return column.map(function (_, hour) {
              var totals = totalsAt(day, hour);
              return totals ? amount(totals) : null;
            });
          });
          var max = 0;
          levels.forEach(function (column) { max = Math.max(max, ...column); });
          levels.forEach(function (column, day) {
            column.forEach(function (value, hour) {
              var cell = cells[day][hour];
              cell.setAttribute("data-state", value === null ? "uncovered" : value === 0 ? "zero" : "used");
              var intensity = value > 0 ? Math.max(16, Math.round(Math.sqrt(value / max) * 100)) : 0;
              toggleCls(cell, "is-peak", intensity >= 95);
              setVar(cell, "--up-tv-level", intensity + "%");
            });
          });
          paintPin();
        }
        markColumn(pinnedDay, true);
        updateGrid();
        return hideTip;
      };
    })());
    // Telemetry: rolling-window totals with sortable per-model detail.
    registerTokenView("telemetry", "modeTelemetry", (function () {
      var range = "7d", sortKey = "total", descending = true, showZero = true;
      var expanded = new Set(TM_HARNESSES.map(function (def) { return def.id; }));
      var copy = {
        rangeTotal: "js.usage.tm_d_range_total", cacheHit: "js.usage.tm_d_cache_hit",
        turns: "js.usage.tm_d_turns", active: "js.usage.tm_d_active",
        trend: "js.usage.tm_d_trend", models: "js.usage.tm_d_models",
        showZero: "js.usage.tm_d_show_zero", share: "js.usage.tm_d_share",
        zero: "js.usage.tm_d_zero", harness: "js.usage.tm_harness",
        estimate: "js.usage.tm_d_estimate", coverage: "js.usage.tm_d_coverage",
        unmatched: "js.usage.tm_d_unmatched_rows", unavailable: "js.usage.tm_d_price_unavailable",
        explanation: "js.usage.tm_d_price_explanation", fallback: "js.usage.tm_d_price_fallback",
        source: "js.usage.tm_d_price_source", covered: "js.usage.tm_d_covered"
      };
      var columns = [
        ["input", "tmColInput", "tm-in"], ["output", "tmColOutput", "tm-out"],
        ["cacheRead", "tmColCacheRead", "tm-cr"], ["cacheWrite", "tmColCacheWrite", "tm-cw"],
        ["total", "tmColTotal"], ["pricedUSD", "estimate"]
      ];
      function tr(key, ...args) { return window.wsT(copy[key], ...args); }
      function value(totals, key) { return key === "total" ? tmSumTotals(totals) : totals[key]; }
      function compare(a, b) {
        if (sortKey === "pricedUSD") {
          var availableA = a.pricedTokens > 0, availableB = b.pricedTokens > 0;
          if (availableA !== availableB) return availableA ? -1 : 1;
        }
        return (value(a, sortKey) - value(b, sortKey)) * (descending ? -1 : 1);
      }

      return function drawTelemetry(host, payload, now, pinned) {
        var roster = tmRoster(payload);
        var pinTarget = pinned || host;
        if (pinned) {
          pinned.hidden = false;
          if (pinned !== host) pinned.textContent = "";
        }
        var ribbon = pinTarget.appendChild(el("section", "up-tv-d-ribbon"));
        var kpis = ribbon.appendChild(el("div", "up-tv-d-kpis"));
        var spark = ribbon.appendChild(el("div", "up-tv-d-spark"));
        var sparkTitle = spark.appendChild(el("span", "dim"));
        var bars = spark.appendChild(el("div", "up-tv-d-bars"));
        var daily = tmLocalGrid(payload, now, 7).map(function (day) {
          return { date: day.date, total: day.cells.reduce(function (sum, cell) {
            return sum + (cell ? tmSumTotals(cell.totals) : 0);
          }, 0) };
        });
        var max = Math.max(1, ...daily.map(function (day) { return day.total; }));
        var dateFormat = new Intl.DateTimeFormat(locale(), { weekday: "short", month: "short", day: "numeric" });
        daily.forEach(function (day, index) {
          var bar = bars.appendChild(el("i", "up-tv-d-bar" + (index === 6 ? " is-today" : "")));
          bar.style.height = Math.max(2, day.total / max * 25) + "px";
          bar.title = tmExactTitle(day.total);
          bar.setAttribute("role", "img");
          bar.setAttribute("aria-label", dateFormat.format(day.date) + " · " + tmExactTitle(day.total));
        });
        var weekTotal = roster.reduce(function (sum, row) {
          return sum + tmSumTotals(tmRolling(row.usage, "7d").totals);
        }, 0);
        sparkTitle.textContent = tr("trend", formatMatrixTokens(weekTotal));
        sparkTitle.title = tmExactTitle(weekTotal);

        var pricing = payload.pricing;
        var sourceTitle = tr("unavailable");
        if (pricing && (pricing.source === "models.dev" || pricing.source === "builtin") && pricing.asOf) {
          var date = new Date(pricing.asOf);
          if (Number.isFinite(date.getTime())) {
            sourceTitle = tr("source", pricing.source === "builtin" ? tr("fallback") : "models.dev",
              new Intl.DateTimeFormat(locale(), { year: "numeric", month: "short", day: "numeric", timeZone: "UTC" }).format(date));
            if (pricing.url) sourceTitle += " · " + pricing.url;
          }
        }
        var note = pinTarget.appendChild(el("p", "d-price-note", tr("explanation")));
        note.appendChild(el("span", "d-price-source", pricing && pricing.source === "builtin" ? tr("fallback") :
          pricing && pricing.source === "models.dev" ? "models.dev" : tr("unavailable"))).title = sourceTitle;

        var toolbar = pinTarget.appendChild(el("div", "up-tv-d-toolbar"));
        var rangeGroup = toolbar.appendChild(el("div", "up-tv-controls"));
        var rangeButtons = new Map();
        TM_RANGES.forEach(function (key) {
          var button = rangeGroup.appendChild(tmButton("up-tv-control", key.toUpperCase(), function () {
            if (key === range) return;
            range = key;
            paintRange();
            place();
          }));
          button.setAttribute("data-range", key);
          rangeButtons.set(key, button);
        });
        var checks = toolbar.appendChild(el("div", "up-tv-d-checks"));
        function checkbox(key, action) {
          var label = checks.appendChild(el("label", "up-tv-d-check"));
          var input = label.appendChild(el("input", "up-tv-d-" + key));
          input.type = "checkbox";
          input.addEventListener("change", function () {
            action(input.checked);
            place();
          });
          label.appendChild(el("span", "", tr(key)));
          return input;
        }
        var modelCheck = checkbox("models", function (on) {
          expanded.clear();
          if (on) roster.forEach(function (row) { expanded.add(row.def.id); });
          updateModels.forEach(function (update, id) { update(expanded.has(id)); });
          paintCheckbox();
        });
        var zeroCheck = checkbox("showZero", function (on) {
          showZero = on;
          paintRows();
        });
        zeroCheck.checked = showZero;

        var wrap = host.appendChild(el("div", "up-tv-d-table-wrap"));
        var table = wrap.appendChild(el("table", "up-tv-table up-tv-d-table"));
        var head = table.appendChild(el("thead")).appendChild(el("tr"));
        head.appendChild(el("th", "", tr("harness")));
        var headers = new Map();
        columns.forEach(function (col) {
          var th = head.appendChild(el("th"));
          var btn = th.appendChild(tmButton("up-tv-sort", "", function () {
            descending = sortKey === col[0] ? !descending : true;
            sortKey = col[0];
            paintSort();
            paintRows();
            place();
          }));
          btn.setAttribute("data-sort", col[0]);
          if (col[2]) btn.appendChild(el("i")).style.background = "var(--" + col[2] + ")";
          headers.set(col[0], { th: th, text: btn.appendChild(el("span")), label: col[0] === "pricedUSD" ? tr("estimate") + " ($)" : t(col[1]) });
        });
        head.appendChild(el("th", "d-price-heading", tr("coverage")));
        head.appendChild(el("th", "up-tv-d-share-heading", tr("share")));
        head.appendChild(el("th", "", tr("cacheHit")));
        var body = table.appendChild(el("tbody"));
        var foot = table.appendChild(el("tfoot")).appendChild(el("tr"));
        var totals, rows, updateModels;

        function paintSort() {
          headers.forEach(function (header, key) {
            var isSorted = key === sortKey;
            var order = isSorted ? (descending ? "descending" : "ascending") : "none";
            if (header.th.getAttribute("aria-sort") !== order) header.th.setAttribute("aria-sort", order);
            patchText(header.text, header.label + (isSorted ? (descending ? " ↓" : " ↑") : ""));
          });
        }
        function paintCheckbox() {
          modelCheck.checked = expanded.size === roster.length;
          modelCheck.indeterminate = expanded.size > 0 && !modelCheck.checked;
        }
        function priceAvailable(subtotal) {
          if (!pricing) return false;
          return ["pricedUSD", "pricedTokens", "unpricedTokens", "unmatchedModelRows"].every(function (key) {
            return typeof subtotal[key] === "number" && Number.isFinite(subtotal[key]);
          });
        }
        function priceText(subtotal, exact) {
          if (!priceAvailable(subtotal) || !subtotal.pricedTokens) return "—";
          var usd = subtotal.pricedUSD;
          var format = new Intl.NumberFormat(locale(), { style: "currency", currency: "USD",
            currencyDisplay: "narrowSymbol", maximumFractionDigits: exact ? 12 : 2 });
          return !exact && usd > 0 && usd < 0.01 ? "<" + format.format(0.01) : format.format(usd);
        }
        function coverageText(subtotal) {
          var count = subtotal.pricedTokens + subtotal.unpricedTokens;
          if (!priceAvailable(subtotal) || !count) return "—";
          // A partial estimate must never round up to 100%.
          return tmPercent(Math.floor(subtotal.pricedTokens / count * 1000) / 10, 1);
        }
        function patchText(node, text) { if (node.textContent !== text) node.textContent = text; }
        function patchPrice(node, subtotal) {
          patchText(node, priceText(subtotal, false));
          node.title = sourceTitle + " · " + tr("estimate") + ": " + priceText(subtotal, true);
        }
        function patchCoverage(node, subtotal) {
          var available = priceAvailable(subtotal);
          patchText(node, coverageText(subtotal));
          node.title = available ? tr("covered", tmExactTitle(subtotal.pricedTokens), tmExactTitle(subtotal.unpricedTokens)) : tr("unavailable");
          if (available && subtotal.unmatchedModelRows) {
            node.appendChild(el("span", "d-price-unmatched", tr("unmatched", tmExactTitle(subtotal.unmatchedModelRows))));
          }
        }
        function addValues(trEl) {
          columns.forEach(function (col) { trEl.appendChild(el("td", col[0] === "pricedUSD" ? "d-price-value" : "")); });
          trEl.appendChild(el("td", "d-price-coverage"));
        }
        function shareOf(subtotal) {
          return tmSumTotals(totals) ? tmSumTotals(subtotal) / tmSumTotals(totals) * 100 : 0;
        }
        var rowNodes = new Map();
        updateModels = new Map();
        function paintRows() {
          var desired = [];
          rows.slice().sort(function (a, b) { return compare(a.window.totals, b.window.totals); }).forEach(function (row) {
            var subtotal = row.window.totals;
            var zero = !tmSumTotals(subtotal);
            var group = rowNodes.get(row.def.id);
            if (!group) {
              var trEl = el("tr", "up-tv-d-row");
              trEl.setAttribute("data-harness", row.def.id);
              var name = trEl.appendChild(el("td"));
              var label = name.appendChild(tmButton("up-tv-harness", "", function (event) { event.stopPropagation(); toggle(); }));
              var chevron = label.appendChild(el("span", "up-tv-chevron", "›"));
              chevron.setAttribute("aria-hidden", "true");
              label.appendChild(tmBadge(row.def));
              label.appendChild(el("span", "up-tv-harness-name", row.def.label));
              var meta = name.appendChild(el("span", "up-tv-d-row-meta dim"));
              trEl.addEventListener("click", toggle);
              group = { node: trEl, label: label, chevron: chevron, meta: meta, models: new Map() };
              rowNodes.set(row.def.id, group);
              updateModels.set(row.def.id, showModels);
            }
            function toggle() {
              if (expanded.has(row.def.id)) expanded.delete(row.def.id);
              else expanded.add(row.def.id);
              showModels(expanded.has(row.def.id));
              paintCheckbox();
              place();
            }
            function showModels(on) {
              if (group.label.getAttribute("aria-expanded") !== String(on)) group.label.setAttribute("aria-expanded", String(on));
              group.models.forEach(function (model) { if (model.node.hidden === on) model.node.hidden = !on; });
            }
            var className = "up-tv-d-row" + (zero ? " is-zero" : "");
            if (group.node.className !== className) group.node.className = className;
            patchText(group.meta, zero ? tr("zero") : t("tmTurns", tmExactTitle(subtotal.turns)));
            patchValues(group, subtotal, true, row.def);
            if (group.label.disabled !== !row.window.models.length) group.label.disabled = !row.window.models.length;
            if (group.chevron.hidden !== group.label.disabled) group.chevron.hidden = group.label.disabled;
            if (!zero || showZero) desired.push(group.node);
            row.window.models.slice().sort(compare).forEach(function (model) {
              var line = group.models.get(model.model);
              if (!line) {
                var node = el("tr", "up-tv-d-model");
                node.setAttribute("data-harness", row.def.id);
                node.setAttribute("data-model", model.model);
                node.appendChild(el("td", "", "↳ " + werkPrettyModel(model.model))).title = model.model;
                line = { node: node };
                group.models.set(model.model, line);
              }
              patchValues(line, model, false);
              if (!zero || showZero) desired.push(line.node);
            });
            showModels(expanded.has(row.def.id));
          });
          // Reorder retained keyed nodes; local sorting/filtering creates no cells.
          var retained = new Set(desired);
          Array.from(body.children).forEach(function (node) { if (!retained.has(node)) body.removeChild(node); });
          desired.forEach(function (node, index) {
            if (body.children[index] !== node) body.insertBefore(node, body.children[index] || null);
          });
        }
        function patchValues(row, subtotal, harness, def) {
          var signature = JSON.stringify([subtotal, tmSumTotals(totals)]);
          if (row.signature === signature) return;
          row.signature = signature;
          if (!row.cells) {
            addValues(row.node);
            row.share = row.node.appendChild(el("td"));
            var layout = row.share.appendChild(el("div", "up-tv-d-share-layout"));
            row.shareText = layout.appendChild(el("span", "up-tv-d-share-text"));
            // Barless detail and total rows retain the same track slot.
            var meter = layout.appendChild(el("div", "up-tv-d-share" + (harness ? "" : " is-reserved")));
            meter.setAttribute("aria-hidden", "true");
            if (harness) row.shareFill = meter.appendChild(el("i"));
            row.hit = row.node.appendChild(el("td"));
            row.cells = Array.from(row.node.children).slice(1, columns.length + 2);
          }
          columns.forEach(function (col, index) {
            var cell = row.cells[index];
            if (col[0] === "pricedUSD") patchPrice(cell, subtotal);
            else { patchText(cell, formatMatrixTokens(value(subtotal, col[0]))); cell.title = tmExactTitle(value(subtotal, col[0])); }
          });
          patchCoverage(row.cells[columns.length], subtotal);
          var share = shareOf(subtotal);
          patchText(row.shareText, tmPercent(share, 1));
          if (harness) {
            if (row.shareFill.style.width !== share + "%") row.shareFill.style.width = share + "%";
            if (row.shareFill.style.background !== def.color) row.shareFill.style.background = def.color;
          }
          patchText(row.hit, tmPercent(tmCacheHitPercent(subtotal), 1));
        }
        var stats = [];
        for (var i = 0; i < 6; i++) {
          var stat = kpis.appendChild(el("div", "up-tv-d-stat"));
          stats.push({ label: stat.appendChild(el("span", "dim")), value: stat.appendChild(el("b")) });
        }
        var footerLabel = foot.appendChild(el("td"));
        var footer = { node: foot };
        function paintRange() {
          totals = tmBlankTotals();
          rows = roster.map(function (row) {
            var current = tmRolling(row.usage, range);
            tmAddTotals(totals, current.totals);
            return { def: row.def, window: current };
          });
          rangeButtons.forEach(function (button, key) { button.setAttribute("aria-pressed", String(key === range)); });
          var active = rows.filter(function (row) { return tmSumTotals(row.window.totals); }).length;
          var items = [
            [tr("rangeTotal", range.toUpperCase()), formatMatrixTokens(tmSumTotals(totals))],
            [tr("cacheHit"), tmPercent(tmCacheHitPercent(totals), 1)],
            [tr("turns"), tmExactTitle(totals.turns)],
            [tr("active"), active + " / " + roster.length],
            [tr("estimate") + " ($)", priceText(totals, false)],
            [tr("coverage"), coverageText(totals)]
          ];
          items.forEach(function (item, index) {
            patchText(stats[index].label, item[0]);
            patchText(stats[index].value, item[1]);
          });
          stats[0].value.title = tmExactTitle(tmSumTotals(totals));
          stats[4].value.className = "d-price-value";
          patchPrice(stats[4].value, totals);
          stats[5].value.className = "d-price-coverage";
          patchCoverage(stats[5].value, totals);
          paintRows();
          patchText(footerLabel, t("tmTotalRow") + " · " + range.toUpperCase());
          patchValues(footer, totals, false);
        }
        paintSort();
        paintCheckbox();
        paintRange();
      };
    })());
    /* ---- Popover header, Group 1/2 rows, collapsible sessions drawer, actions, and lifecycle ---- */
    var CHEV_PATH = ["M6 9l6 6 6-6"];
    var CHECK_PATH = ["M5 12.5l4.5 4.5L19 7.5"];
    var WARN_PATH = ["M12 8v5", "M12 16.5v.5"];
    var REFRESH_PATH = ["M21 12a9 9 0 1 1-2.64-6.36", "M21 3v6h-6"];
    var HELP_PATH = ["M12 22a10 10 0 1 0 0-20 10 10 0 0 0 0 20z", "M9.09 9a3 3 0 0 1 5.83 1c0 2-3 3-3 3", "M12 17h.01"];

    function drawSync(now) {
      if (!popover) return;
      var node = popover.querySelector(".up-sync"), txtEl = popover.querySelector(".up-sync-t");
      if (!node || !txtEl) return;
      var tone = "ok", txt = t("syncOk"), staleMax = 0;
      (data.entries || []).forEach(function (e) {
        active(e, now).forEach(function (w) {
          var at = observation(w, e);
          if (stale(at, now)) staleMax = Math.max(staleMax, Math.round((now - at) / 60000));
        });
      });
      if (refreshing) { tone = "busy"; txt = t("syncBusy"); }
      else if (loadError) { tone = "err"; txt = t("syncErr"); }
      else if (staleMax > 0) { tone = "warn"; txt = t("syncStale", staleMax); }
      node.setAttribute("data-tone", tone);
      node.title = txt;
      txtEl.textContent = txt;
    }
    function renderLegend() {
      if (!popover) return;
      var L = popover.querySelector(".up-legend");
      if (!L) return;
      L.textContent = "";
      function item(inner, heading, desc) {
        var wrap = el("span"), v = svgNode("svg", { viewBox: "0 0 34 14", "aria-hidden": "true" });
        inner(v); wrap.appendChild(v);
        var txt = el("span");
        txt.appendChild(el("b", "", heading + " "));
        txt.appendChild(doc.createTextNode ? doc.createTextNode(desc) : el("span", "", desc));
        wrap.appendChild(txt); L.appendChild(wrap);
      }
      var ln = function (v, a) { v.appendChild(svgNode("path", Object.assign({ "class": "up-ln", "stroke-width": 1.2 }, a))); };
      if (mode === "progress") {
        item(function (v) { ln(v, { d: "M2 12L32 2", "stroke-dasharray": "4 4" }); }, t("ideal"), "");
        item(function (v) { v.appendChild(svgNode("polygon", { points: "2,12 32,2 2,2", fill: "var(--wb-fail)", opacity: "0.22" })); }, "", t("legendExcess"));
        item(function (v) { v.appendChild(svgNode("rect", { x: 4, y: 1, width: 26, height: 12, rx: 3, fill: "var(--k-claude)" })); }, "", t("legendPin"));
        item(function (v) {
          v.appendChild(svgNode("path", { d: "M2 9H12", stroke: "var(--wb-muted-fg)", "stroke-width": 2, fill: "none" }));
          v.appendChild(svgNode("path", { d: "M12 9L26 5", stroke: "var(--wb-muted-fg)", "stroke-width": 2, fill: "none", "stroke-dasharray": "4 3" }));
        }, t("estimated"), "");
        item(function (v) {
          v.appendChild(svgNode("circle", { cx: 17, cy: 7, r: 5.2, fill: "none", stroke: "var(--wb-warn-ink)", "stroke-width": 1.4 }));
          v.appendChild(svgNode("path", { d: "M17 4.5V7l1.8 1.1", fill: "none", stroke: "var(--wb-warn-ink)", "stroke-width": 1.4, "stroke-linecap": "round" }));
        }, "", t("legendClock"));
        item(function (v) { v.appendChild(svgNode("circle", { cx: 17, cy: 7, r: 4, fill: "var(--k-codex)" })); }, "", t("legendFocus"));
      } else {
        item(function (v) { ln(v, { d: "M17 1V13", "stroke-dasharray": "2 3" }); }, t("now"), t("nowTitle"));
        item(function (v) {
          v.appendChild(svgNode("rect", { x: 2, y: 3, width: 30, height: 8, rx: 4, fill: "var(--k-claude)", opacity: "0.25" }));
          v.appendChild(svgNode("rect", { x: 2, y: 3, width: 14, height: 8, rx: 4, fill: "var(--k-claude)" }));
        }, "", t("legendGantt"));
        item(function (v) {
          v.appendChild(svgNode("rect", { x: 2, y: 3, width: 30, height: 8, rx: 4, fill: "var(--k-claude)", opacity: "0.25" }));
          v.appendChild(svgNode("rect", { x: 2, y: 3, width: 10, height: 8, fill: "var(--k-claude)" }));
          v.appendChild(svgNode("rect", { x: 12, y: 3, width: 12, height: 8, fill: "var(--wb-fail)" }));
        }, "", t("legendGanttOver"));
        item(function (v) { v.appendChild(svgNode("text", { x: 2, y: 10, fill: "var(--wb-muted-fg)", "class": "up-lg-txt" }, "\u21bb 42m")); }, "", t("legendReset"));
        item(function (v) { ln(v, { d: "M2 12L32 2", "stroke-dasharray": "4 4" }); }, t("ideal"), "");
        item(function (v) { v.appendChild(svgNode("path", { d: "M2 9L30 4", stroke: "var(--k-claude)", "stroke-width": 2, fill: "none", "stroke-dasharray": "4 3" })); }, "", t("legendPreview"));
      }
    }
    function buildNumCell(s, kind, now, extraCls, extraAttrs) {
      var cls = "up-nc" + (extraCls ? " " + extraCls : "") + (s && s.old ? " is-stale" : "") + (s && s.disabled ? " usage-disabled" : "");
      var cell = el("div", cls);
      cell.setAttribute("data-kind", kind);
      Object.keys(extraAttrs || {}).forEach(function (k) { cell.setAttribute(k, extraAttrs[k]); });
      if (!s) {
        var emptyTop = el("div", "up-nc-t");
        emptyTop.appendChild(el("span", "up-nc-k", kind === "five_hour" ? "5H" : "7D"));
        emptyTop.appendChild(el("span", "up-nc-n dim", "—"));
        cell.appendChild(emptyTop);
        return cell;
      }
      var top = el("div", "up-nc-t");
      top.appendChild(el("span", "up-nc-k", kind === "five_hour" ? "5H" : "7D"));
      top.appendChild(el("span", "up-nc-n", s.noRecent && !s.isPreview && !s.at ? "—" : Math.round(s.pct) + "%"));
      if (s.delta !== null) {
        top.appendChild(el("span", "up-nc-p " + (s.delta > 0 ? "over" : s.delta < 0 ? "under" : ""), signedDelta(s.delta)));
      }
      if (s.disabled) top.appendChild(el("span", "up-pill sm", t("disabled")));
      if (s.isPreview) {
        top.appendChild(el("span", "up-nc-age", previewAgeText(s.at, now)));
      } else if (s.old) {
        var ck = clock("up-nc-clk");
        ck.appendChild(svgNode("title", {}, t("staleMin", Math.max(1, Math.round((now - s.at) / 60000)))));
        top.appendChild(ck);
      }
      var rs = el("span", "up-nc-r", "\u21bb " + shortResetText(s.w, now));
      rs.title = t("resets", s.knownReset ? new Date(s.reset).toLocaleString(locale()) : t("unknown"));
      top.appendChild(rs);
      cell.appendChild(top);
      var mg = el("div", "up-mg");
      setVar(mg, "--kc", "var(--k-" + s.def.k + ")");
      var elPct = s.elapsedNow !== null ? s.elapsedNow * 100 : 0;
      var p = Math.max(0, Math.min(100, s.pct));
      var f1 = el("i", "f1");
      f1.style.width = (s.knownReset ? Math.min(p, elPct) : p).toFixed(1) + "%";
      mg.appendChild(f1);
      if (s.knownReset && p > elPct) {
        var f2 = el("i", "f2");
        f2.style.left = elPct.toFixed(1) + "%";
        f2.style.width = (p - elPct).toFixed(1) + "%";
        mg.appendChild(f2);
      }
      if (s.knownReset) {
        var nw = el("i", "nw");
        nw.style.left = elPct.toFixed(1) + "%";
        mg.appendChild(nw);
      }
      cell.appendChild(mg);
      return cell;
    }
    function cancelHoverRaf() {
      if (hoverRaf !== null && typeof window.cancelAnimationFrame === "function") {
        window.cancelAnimationFrame(hoverRaf);
      }
      hoverRaf = null;
      pendingHoverTarget = null;
    }
    function drawPopover() {
      if (!popover || !shown) return;
      cancelHoverRaf();
      cancelWerkRaf();
      lastHoverTarget = null;
      var now = Date.now();
      var scroll = popover.querySelector(".up-scroll");
      var bodyGrid = popover.querySelector(".up-body-grid");
      var chartsBox = popover.querySelector(".up-charts");
      var bottomSplit = popover.querySelector(".up-bottom-split");
      var emptyBox = popover.querySelector(".up-empty-state");
      var col1 = popover.querySelector(".up-col1");
      var col2 = popover.querySelector(".up-col2");
      var grp2 = popover.querySelector(".up-grp2");
      var sessEl = popover.querySelector(".up-sess");
      var pinnedBox = popover.querySelector(".up-pinned");
      var tabsWrap = popover.querySelector(".up-tabs-unified");
      var tabSep = popover.querySelector(".up-tab-sep");
      var seg = popover.querySelector(".up-axis-seg");
      var tokenSeg = popover.querySelector(".up-token-seg");
      var legendBtn = popover.querySelector(".up-legend-btn");
      var legendBox = popover.querySelector(".up-legend");
      drawSync(now);
      var rawLayout = computePopoverLayout();
      var layout = rawLayout === "tabbed" ? "wide" : rawLayout;
      werkLastLayout = layout;
      if (layout === "empty") {
        chartCache = null;
        rowCache = null;
        lastAppliedVisSig = null;
        popover.setAttribute("data-cols", "0");
        popover.setAttribute("data-layout", "empty");
        clearTokenView();
        if (pinnedBox) { pinnedBox.hidden = true; pinnedBox.textContent = ""; }
        if (seg) seg.hidden = true;
        if (tokenSeg) tokenSeg.hidden = true;
        if (tabSep) tabSep.hidden = true;
        if (tabsWrap) tabsWrap.hidden = true;
        if (legendBtn) legendBtn.hidden = true;
        if (legendBox) legendBox.hidden = true;
        if (scroll) scroll.hidden = true;
        if (emptyBox) {
          emptyBox.hidden = false;
          emptyBox.textContent = loadError ? t("unavailable") : t("notLoggedIn");
        }
        place();
        return;
      }
      var view = tokenViews.has(mode) ? mode : layout === "matrix-only" ? "matrix" : null;
      popover.setAttribute("data-cols", String(Math.max(1, activeGroupDefs().length)));
      popover.setAttribute("data-layout", view ? "token" : layout);
      if (emptyBox) emptyBox.hidden = true;
      if (scroll) scroll.hidden = false;
      var g1Visible = !view && (layout === "wide" || layout === "single");
      var g2Visible = !view && (layout === "wide" || layout === "single" || layout === "werk-only");
      if (chartsBox) chartsBox.hidden = !g1Visible;
      if (col1) col1.hidden = !g1Visible;
      if (grp2) grp2.hidden = !g2Visible;
      if (bodyGrid) bodyGrid.hidden = !g1Visible && !g2Visible;
      if (seg) seg.hidden = view ? layout === "matrix-only" : !g1Visible;
      if (tokenSeg) tokenSeg.hidden = !view && !hasTokenMatrixData();
      if (tabSep) tabSep.hidden = !seg || seg.hidden || !tokenSeg || tokenSeg.hidden;
      if (tabsWrap) tabsWrap.hidden = (!seg || seg.hidden) && (!tokenSeg || tokenSeg.hidden);
      syncUsageMode(view || mode);
      if (view) {
        focusKey = null;
        focusLocked = false;
        legendOpen = false;
        if (legendBtn) legendBtn.setAttribute("aria-expanded", "false");
      }
      if (legendBtn) legendBtn.hidden = !g1Visible;
      if (legendBox) legendBox.hidden = !g1Visible || !legendOpen;
      // Pill DOM nodes are rebuilt in drawGroup1, so mouseleave/blur on a replaced
      // pill will never fire and the previewed slot may have become active or gone.
      previewState = null;
      var deferCharts = !view && hasResizeObserver && (popover.hidden || !(popover.clientWidth > 0));
      if (g1Visible) {
        if (!deferCharts) drawCharts(now);
        drawGroup1(now);
      } else {
        chartCache = null;
        rowCache = null;
        if (sessEl) sessEl.hidden = true;
      }
      if (g2Visible) {
        drawGroup2(now, deferCharts);
      }
      if (col2) {
        col2.hidden = !g2Visible && (!sessEl || sessEl.hidden);
      }
      if (bottomSplit) {
        var splitCols = (col1 && !col1.hidden ? 1 : 0) + (col2 && !col2.hidden ? 1 : 0);
        bottomSplit.setAttribute("data-split", String(splitCols <= 1 ? 1 : 2));
      }
      if (view) {
        drawTokenView(view, now);
      } else {
        clearTokenView();
        if (pinnedBox) { pinnedBox.hidden = true; pinnedBox.textContent = ""; }
        applyVisualState();
      }
      place();
      armReset();
    }
    function showTopBanner(text, isErr) {
      if (!popover) return;
      var b = popover.querySelector(".up-banner");
      if (!b) return;
      b.className = "up-banner" + (isErr ? " err" : "");
      b.textContent = text;
      b.hidden = false;
      place();
      if (bannerTimer !== null) window.clearTimeout(bannerTimer);
      bannerTimer = window.setTimeout(function () {
        bannerTimer = null;
        if (b) { b.hidden = true; place(); }
      }, 4500);
    }
    function setRowBanner(harness, text, tone) {
      banners[harness] = { text: text, tone: tone || "" };
      if (rowBannerTimers[harness]) window.clearTimeout(rowBannerTimers[harness]);
      rowBannerTimers[harness] = window.setTimeout(function () {
        delete banners[harness];
        delete rowBannerTimers[harness];
        if (shown) drawPopover();
      }, 7000);
    }
    function refresh(force) {
      if (pending) {
        if (force) forceQueued = true;
        return pending;
      }
      forceQueued = false;
      refreshing = true;
      if (shown) drawSync(Date.now());
      pending = window.fetch("/rail/usage?history=1" + (force ? "&refresh=1" : ""), {
        credentials: "same-origin", cache: "no-store",
        headers: force ? { "X-WS-Usage-Refresh": "1" } : {}
      }).then(function (r) {
        if (!r.ok) throw new Error("usage unavailable");
        return r.json();
      }).then(function (next) {
        loadError = false;
        data = next && Array.isArray(next.entries) ? next : { entries: [], warnPercent: 80, critPercent: 95 };
        refreshing = false;
        drawFooter();
        drawPopover();
        if (force) followUp();
      }).catch(function () {
        loadError = true;
        refreshing = false;
        data.entries.forEach(function (entry) { entry.status = "usage unavailable"; });
        drawPopover();
      }).then(function () {
        pending = null;
        if (forceQueued && !force) return refresh(true);
      });
      return pending;
    }
    function clearFollowUps() {
      followUps.forEach(function (id) { window.clearTimeout(id); });
      followUps = [];
    }
    function followUp() {
      clearFollowUps();
      if (!shown) return;
      followUps = [2000, 11000, 32000].map(function (ms) {
        return window.setTimeout(function () { if (shown && !doc.hidden) refresh(false); }, ms);
      });
    }
    function fetchAccountStatus() {
      if (!switcherOn) return Promise.resolve();
      if (accountPending) return accountPending;
      accountPending = window.fetch("/api/account/status", { credentials: "same-origin", cache: "no-store" }).then(function (r) {
        if (!r.ok) return null;
        return r.json();
      }).then(function (next) {
        accountData = next && typeof next === "object" && typeof next.loopback_peer === "boolean" ? next : null;
        drawPopover();
      }).catch(function () {
        accountData = null;
        drawPopover();
      }).then(function () {
        accountPending = null;
      });
      return accountPending;
    }
    function postAccountSwitch(path, body, onSuccess, onFail) {
      if (switchBusy) return;
      switchBusy = true;
      drawPopover();
      window.fetch("/api/account/" + path, {
        method: "POST", credentials: "same-origin", cache: "no-store",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body)
      }).then(function (r) {
        return r.json().catch(function () { return {}; }).then(function (res) {
          if (!r.ok) throw new Error(res.error || "switch_failed");
          return res;
        });
      }).then(function (res) {
        confirmConv = null;
        if (onSuccess) onSuccess(res);
        return Promise.all([fetchAccountStatus(), refresh(false)]);
      }).catch(function () {
        if (onFail) onFail();
        else showTopBanner(t("switchFailed"), true);
      }).then(function () {
        switchBusy = false;
        busyHarness = null;
        busySlotId = null;
        drawPopover();
      });
    }
    function switchHarnessSlot(harness, slotId) {
      busyHarness = harness;
      busySlotId = slotId;
      delete banners[harness];
      postAccountSwitch("slots/switch", { harness: harness, slot_id: slotId }, function (res) {
        var msg = res && res.queued_count > 0 ? t("switchedDefault", res.queued_count) : t("switchedDefaultOnly");
        setRowBanner(harness, msg, "");
        swapHarness = harness;
        if (swapTimer) window.clearTimeout(swapTimer);
        swapTimer = window.setTimeout(function () { swapHarness = null; swapTimer = null; }, 900);
      }, function () {
        setRowBanner(harness, t("switchFailed"), "warn");
      });
    }
    function switchSessionSlot(conv, slotId, modeVal) {
      postAccountSwitch("slots/switch", { conversation_id: conv.id, slot_id: slotId, mode: modeVal }, function () {
        showTopBanner(modeVal === "now" ? t("switchedNow") : t("switchedQueued"), false);
      }, function () {
        showTopBanner(t("switchFailed"), true);
      });
    }
    function syncUsageMode(selected) {
      queryAll(popover, "up-as-opt").forEach(function (btn) {
        var on = getAttr(btn, "data-v") === selected;
        toggleCls(btn, "is-on", on);
        btn.setAttribute("aria-selected", String(on));
      });
    }
    function setMode(nextMode) {
      var isToken = tokenViews.has(nextMode);
      if (!isToken && nextMode !== "progress" && nextMode !== "timeline") return;
      var wasToken = tokenViews.has(mode);
      mode = nextMode;
      if (!popover || !shown) return;
      if (isToken || wasToken || werkLastLayout === "matrix-only") {
        drawPopover();
        return;
      }
      syncUsageMode(mode);
      if (popover.querySelector(".up-col1").hidden) return;
      drawCharts(Date.now());
      if (legendOpen) renderLegend();
      applyVisualState();
      place();
    }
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
    function makePopover(onPlace, onClose) {
      var rawPlace = onPlace || function () {};
      place = function () {
        rawPlace();
        if (popover) {
          lastPlacedW = popover.offsetWidth || 0;
          lastPlacedH = popover.offsetHeight || 0;
        }
      };
      var box = el("div", "rpop usage-pop");
      box.hidden = true;
      box.tabIndex = -1;
      box.setAttribute("role", "dialog");
      box.setAttribute("aria-label", t("heading"));

      // Header
      var hd = el("div", "up-hd");
      hd.appendChild(el("span", "up-title", t("heading")));
      var sync = el("span", "up-sync");
      sync.setAttribute("data-tone", "ok");
      sync.appendChild(el("span", "up-sdot"));
      sync.appendChild(el("span", "up-sync-t", t("syncOk")));
      hd.appendChild(sync);

      function makeModeGroup(cls, modes) {
        var seg = el("div", cls);
        seg.setAttribute("role", "tablist");
        seg.hidden = true;
        modes.forEach(function (cfg) {
          var b = tmButton("up-as-opt", t(cfg[1]), function (ev) {
            if (ev && ev.stopPropagation) ev.stopPropagation();
            setMode(cfg[0]);
          });
          b.setAttribute("role", "tab");
          b.setAttribute("data-v", cfg[0]);
          b.setAttribute("aria-selected", "false");
          seg.appendChild(b);
        });
        return seg;
      }
      var tabsWrap = el("nav", "up-tabs-unified");
      tabsWrap.setAttribute("aria-label", t("heading"));
      tabsWrap.hidden = true;
      tabsWrap.appendChild(makeModeGroup("up-axis-seg", [["progress", "modeProgress"], ["timeline", "modeTimeline"]]));
      var tabSep = el("span", "up-tab-sep");
      tabSep.setAttribute("aria-hidden", "true");
      tabSep.hidden = true;
      tabsWrap.appendChild(tabSep);
      tabsWrap.appendChild(makeModeGroup("up-token-seg", Array.from(tokenViews, function (entry) {
        return [entry[0], entry[1].label];
      })));
      hd.appendChild(tabsWrap);
      hd.appendChild(el("span", "up-rsp"));

      var refreshBtn = el("button", "up-ibtn up-refresh-btn");
      refreshBtn.type = "button";
      refreshBtn.setAttribute("aria-label", t("refresh"));
      refreshBtn.title = t("refresh");
      refreshBtn.appendChild(svgIcon(REFRESH_PATH, "up-ic"));
      refreshBtn.addEventListener("click", function (ev) {
        if (ev && ev.stopPropagation) ev.stopPropagation();
        refresh(true);
        if (switcherOn) fetchAccountStatus();
      });
      hd.appendChild(refreshBtn);

      var legendId = "usage-legend-" + (++chartSerial);
      var legendBtn = el("button", "up-ibtn up-legend-btn");
      legendBtn.type = "button";
      legendBtn.setAttribute("aria-label", t("legend"));
      legendBtn.setAttribute("aria-expanded", "false");
      legendBtn.setAttribute("aria-controls", legendId);
      legendBtn.title = t("legend");
      legendBtn.appendChild(svgIcon(HELP_PATH, "up-ic"));
      legendBtn.addEventListener("click", function (ev) {
        if (ev && ev.stopPropagation) ev.stopPropagation();
        if (legendBtn.hidden) return;
        legendOpen = !legendOpen;
        legendBtn.setAttribute("aria-expanded", String(legendOpen));
        legendBox.hidden = !legendOpen;
        if (legendOpen) renderLegend();
        place();
      });
      hd.appendChild(legendBtn);

      if (switcherOn) {
        var manage = el("a", "usage-manage-link", t("manageAccounts"));
        manage.href = "/settings?section=account";
        if (openSettings) {
          manage.addEventListener("click", function (e) {
            if (e && (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button)) return;
            if (e && e.preventDefault) e.preventDefault();
            openSettings("/settings?section=account", manage);
          });
        }
        hd.appendChild(manage);
      }

      var close = el("button", "usage-close", "\u2715");
      close.type = "button";
      close.setAttribute("aria-label", t("close"));
      close.addEventListener("click", onClose);
      hd.appendChild(close);
      box.appendChild(hd);

      var topBanner = el("div", "up-banner");
      topBanner.setAttribute("role", "status");
      topBanner.hidden = true;
      box.appendChild(topBanner);

      var legendBox = el("div", "up-legend");
      legendBox.setAttribute("id", legendId);
      legendBox.hidden = true;
      box.appendChild(legendBox);

      var emptyBox = el("p", "usage-status up-empty-state");
      emptyBox.hidden = true;
      box.appendChild(emptyBox);

      var pinnedBox = el("div", "up-pinned");
      pinnedBox.hidden = true;
      box.appendChild(pinnedBox);

      var scroll = el("div", "up-scroll");
      var bodyGrid = el("div", "up-body-grid");
      bodyGrid.appendChild(el("div", "up-charts"));
      var bottomSplit = el("div", "up-bottom-split");
      var col1 = el("div", "up-col1");
      col1.appendChild(el("div", "up-grp1"));
      var col2 = el("div", "up-col2");
      var grp2 = el("div", "up-grp2");
      col2.appendChild(grp2);
      var sessEl = el("div", "up-sess");
      sessEl.hidden = true;
      col2.appendChild(sessEl);
      bottomSplit.appendChild(col1);
      bottomSplit.appendChild(col2);
      bodyGrid.appendChild(bottomSplit);
      scroll.appendChild(bodyGrid);
      var tokenHost = el("div", "up-token-view");
      tokenHost.hidden = true;
      scroll.appendChild(tokenHost);
      box.appendChild(scroll);

      // Hover, focus, lock, and Esc delegation (zero SVG re-render, rAF-coalesced mouseover)
      function applyHoverTarget(targetEl) {
        if (focusLocked || previewState) return;
        var target = closestEl(targetEl, function (n) {
          return hasAnyClass(n, ["up-pin", "up-gl", "up-hr"]) && !!getAttr(n, "data-k") && getAttr(n, "tabindex") !== "-1";
        });
        var k = target ? getAttr(target, "data-k") : null;
        if (k !== focusKey) setFocus(k);
      }
      box.addEventListener("mouseover", function (e) {
        if (col1.hidden || focusLocked || previewState) return;
        var tNode = e && e.target;
        if (tNode === lastHoverTarget) return;
        lastHoverTarget = tNode;
        if (typeof window.requestAnimationFrame !== "function") {
          applyHoverTarget(tNode);
          return;
        }
        pendingHoverTarget = tNode;
        if (hoverRaf !== null) return;
        hoverRaf = window.requestAnimationFrame(function () {
          hoverRaf = null;
          var tEl = pendingHoverTarget;
          pendingHoverTarget = null;
          applyHoverTarget(tEl);
        });
      });
      box.addEventListener("mouseleave", function () {
        if (col1.hidden) return;
        cancelHoverRaf();
        lastHoverTarget = null;
        if (previewState) setPreview(null, null);
        if (!focusLocked && focusKey) setFocus(null);
      });
      box.addEventListener("focusin", function (e) {
        if (col1.hidden) return;
        var pin = closestEl(e && e.target, function (n) { return hasAnyClass(n, ["up-pin"]) && !!getAttr(n, "data-k") && getAttr(n, "tabindex") !== "-1"; });
        if (pin && !focusLocked && !previewState) setFocus(getAttr(pin, "data-k"));
      });
      box.addEventListener("keydown", function (e) {
        if (!e || col1.hidden) return;
        if (e.key === "Escape" && focusLocked) {
          if (e.preventDefault) e.preventDefault();
          if (e.stopPropagation) e.stopPropagation();
          unlockFocus();
          return;
        }
        var pin = closestEl(e.target, function (n) { return hasAnyClass(n, ["up-pin"]) && !!getAttr(n, "data-k"); });
        if (pin && (e.key === "Enter" || e.key === " ")) {
          if (e.preventDefault) e.preventDefault();
          toggleLock(getAttr(pin, "data-k"));
        }
      });
      box.addEventListener("click", function (e) {
        if (col1.hidden) return;
        var interactive = closestEl(e && e.target, function (n) {
          var tag = n && n.tagName ? String(n.tagName).toLowerCase() : "";
          return tag === "button" || tag === "a";
        });
        if (interactive) return;
        var target = closestEl(e && e.target, function (n) {
          return hasAnyClass(n, ["up-pin", "up-gl", "up-hr"]) && !!getAttr(n, "data-k") && getAttr(n, "tabindex") !== "-1";
        });
        if (target) toggleLock(getAttr(target, "data-k"));
        else if (focusLocked) unlockFocus();
      });

      var rzTimer = null;
      var winRzTimer = null;
      function onWinResize() {
        if (!shown) return;
        if (winRzTimer !== null) { window.clearTimeout(winRzTimer); winRzTimer = null; }
        winRzTimer = window.setTimeout(function () {
          winRzTimer = null;
          if (!shown) return;
          var rawNext = computePopoverLayout();
          var nextLayout = rawNext === "tabbed" ? "wide" : rawNext;
          if (nextLayout !== werkLastLayout) {
            drawPopover();
          } else {
            place();
          }
        }, 60);
      }
      if (typeof window.addEventListener === "function") {
        window.addEventListener("resize", onWinResize);
      }
      if (hasResizeObserver) {
        new window.ResizeObserver(function () {
          var curW = box.clientWidth || 0;
          if (!shown || !curW || Math.abs(curW - lastChartW) < 4) return;
          if (scroll && scroll.hidden) return;
          var firstPaint = lastChartW === 0;
          lastChartW = curW;
          if (rzTimer !== null) { window.clearTimeout(rzTimer); rzTimer = null; }
          if (firstPaint) {
            if (!col1.hidden) { drawCharts(Date.now()); applyVisualState(); }
            if (grp2 && !grp2.hidden) flushWerkCharts();
            flushTokenView();
            place();
            return;
          }
          rzTimer = window.setTimeout(function () {
            rzTimer = null;
            if (!shown) return;
            if (!col1.hidden) { drawCharts(Date.now()); applyVisualState(); }
            if (grp2 && !grp2.hidden) drawGroup2(Date.now(), false);
            flushTokenView();
            place();
          }, 60);
        }).observe(box);
      }

      popover = box;
      return {
        el: box,
        open: function () {
          shown = true;
          cancelHoverRaf();
          cancelWerkRaf();
          lastHoverTarget = null;
          lastAppliedVisSig = null;
          lastPlacedW = 0;
          lastPlacedH = 0;
          confirmConv = null;
          focusKey = null;
          focusLocked = false;
          previewState = null;
          werkHoverModel = null;
          drawPopover();
          refresh(true);
          if (switcherOn) fetchAccountStatus();
        },
        close: function () {
          shown = false;
          cancelHoverRaf();
          cancelWerkRaf();
          clearTokenView();
          if (pinnedBox) { pinnedBox.hidden = true; pinnedBox.textContent = ""; }
          werkPendingDraw = null;
          werkHoverModel = null;
          lastHoverTarget = null;
          chartCache = null;
          rowCache = null;
          lastAppliedVisSig = null;
          lastPlacedW = 0;
          lastPlacedH = 0;
          lastChartW = 0;
          if (rzTimer !== null) { window.clearTimeout(rzTimer); rzTimer = null; }
          if (winRzTimer !== null) { window.clearTimeout(winRzTimer); winRzTimer = null; }
          confirmConv = null;
          focusKey = null;
          focusLocked = false;
          previewState = null;
          clearFollowUps();
        },
        focus: function () {
          flushTokenView();
          if (!tokenHost.hidden) place();
          box.focus();
        },
        back: function () {
          if (!col1.hidden && focusLocked) return unlockFocus();
          return false;
        }
      };
    }
    refresh(false);
    // Only connected, visible pages trigger periodic queries. The daemon
    // coalesces viewers and does no background polling with no page open.
    window.setInterval(function () { if (!doc.hidden) { drawFooter(); drawPopover(); refresh(false); } }, 300000);
    doc.addEventListener("visibilitychange", function () { if (!doc.hidden) refresh(false); });
    if (switcherOn) {
      doc.addEventListener("ws-account-changed", function () {
        if (shown) { fetchAccountStatus(); refresh(false); }
        else refresh(false);
      });
    }
    return { sync: drawFooter, makePopover: makePopover };
  } };
})(window);
