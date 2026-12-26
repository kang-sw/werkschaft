    function svgIcon(paths, cls) {
      var s = svgNode("svg", { "class": cls || "up-ic", viewBox: "0 0 24 24", "aria-hidden": "true" });
      paths.forEach(function (d) { s.appendChild(svgNode("path", { d: d })); });
      return s;
    }
    var keys = {
      heading: "js.usage.heading", footerSummary: "js.usage.footer_summary", close: "js.usage.close", legend: "js.usage.legend", refresh: "js.usage.refresh",
      fiveHour: "js.usage.fivehour", weekly: "js.usage.weekly", age: "js.usage.age",
      unavailable: "js.usage.unavailable", signInRequired: "js.usage.signinrequired", disabled: "js.usage.disabled",
      pending: "js.usage.pending", chart: "js.usage.chart", baseline: "js.usage.baseline",
      unknownReset: "js.usage.unknownreset", noRecent5h: "js.usage.norecent5h", noRecentWeekly: "js.usage.norecentweekly",
      lastReading: "js.usage.lastreading", idealTitle: "js.usage.idealtitle",
      nowTitle: "js.usage.nowtitle", now: "js.usage.now", estimatedTitle: "js.usage.estimatedtitle",
      burnRate: "js.usage.burn_rate", burnBudget: "js.usage.burn_budget",
      paceDelta: "js.usage.pace_delta", resetsIn: "js.usage.resets_in",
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
      orKeys: "js.usage.openrouter_keys", orShared: "js.usage.openrouter_shared",
      orPi: "js.usage.openrouter_pi", orLegacy: "js.usage.openrouter_legacy",
      keyBal: "js.usage.key_bal", keyRem: "js.usage.key_rem", keyDay: "js.usage.key_day", keyTok: "js.usage.key_tok",
      balance: "js.usage.balance", keyLimit: "js.usage.key_limit", spendDaily: "js.usage.spend_daily",
      colCost: "js.usage.col_cost", colTokens: "js.usage.col_tokens",
      localUsage: "js.usage.local_usage", planPaused: "js.usage.plan_paused", keyRejected: "js.usage.key_rejected",
      modeProgress: "js.usage.mode_progress", modeTimeline: "js.usage.mode_timeline",
      modeMatrix: "js.usage.mode_matrix", modeHeatmap: "js.usage.mode_heatmap", modeTelemetry: "js.usage.mode_telemetry",
      subProgress: "js.usage.sub_progress", subTimeline: "js.usage.sub_timeline",
      subProgressSevenDay: "js.usage.sub_progress_7d",
      syncOk: "js.usage.sync_ok", syncBusy: "js.usage.sync_busy", syncErr: "js.usage.sync_err", syncStale: "js.usage.sync_stale",
      group1Title: "js.usage.group1_title", group1Hint: "js.usage.group1_hint",
      group2Title: "js.usage.group2_title", group2Hint: "js.usage.group2_hint", group2Body: "js.usage.group2_body",
      werkRequests: "js.usage.werk_requests", werkClearFilter: "js.usage.werk_clear_filter",
      werkFilterModel: "js.usage.werk_filter_model", werkLegacy: "js.usage.werk_legacy",
      werkModels: "js.usage.werk_models", werkHarnessShare: "js.usage.werk_harness_share",
      werkSetupCta: "js.usage.werk_setup_cta",
      werkSlimTitle: "js.usage.werk_slim_title", werkSlimDesc: "js.usage.werk_slim_desc", werkSlimCta: "js.usage.werk_slim_cta",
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
      acctCount: "js.usage.acct_count", agyAcctCount: "js.usage.agy_acct_count", acctActive: "js.usage.acct_active",
      holdHint: "js.usage.hold_hint", holdAria: "js.usage.hold_aria",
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
    // Popover number cell title: rate over window, plus the sustainable budget when the reset is ahead.
    function burnTitle(w, now) {
      var v = burnValue(w);
      if (v === null) return "";
      var parts = [t("burnRate", burnText(v, w.kind), burnWindowText(burnWindowMs(w)))];
      if (burnRestUnits(w, now) > 0) parts.push(t("burnBudget", safeRate(w, now).toFixed(1) + burnUnitText(w.kind)));
      return parts.join("; ");
    }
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
      function scan(entry) {
        if (!entry) return;
        active(entry, now).forEach(function (w) {
          if (w.resetsAt > now && (!nearest || w.resetsAt < nearest)) nearest = w.resetsAt;
        });
      }
      (Array.isArray(data.entries) ? data.entries : []).forEach(scan);
      (Array.isArray(data.openRouterSlots) ? data.openRouterSlots : []).forEach(function (slot) { if (slot) scan(slot.entry); });
      if (!nearest) return;
      resetTimer = window.setTimeout(function () {
        resetTimer = null;
        drawFooter(); drawPopover();
        if (!doc.hidden) refresh(false);
      }, nearest - now + 100);
    }
    // Meter widths in px; they mirror usage.css --qm-w / --qm-w-compact, which
    // rail.js botWatch reads to undo the compact stage when it sizes the handle.
    var QM_W = 56, QM_WC = 36, TRI_DN = "M0 0H5L2.5 4Z", TRI_UP = "M2.5 0L5 4H0Z";
    // One quota window's footer state. Geometry is evaluated at wall-clock now for
    // both meter widths, so the ▲ crossing and the burn colour always agree and the
    // compact stage switches widths in CSS without a redraw.
    function footerWindow(w, entry, now) {
      var at = observation(w, entry), noRecent = unreported(at, now);
      var noReading = (noRecent && !at) || typeof w.percent !== "number" || !isFinite(w.percent);
      var models = [QM_W, QM_WC].map(function (W) {
        var m = meterModel(noReading ? null : w, now, W);
        // A stale reading keeps its usage and pace but drops the burn strip, whose rate is as old as the reading.
        if (noRecent) { m.burnSpan = null; m.cap = false; m.state = ""; }
        // Without a reset time neither cursor has a scale.
        if (m.tcol === null) m.ucol = null;
        return m;
      });
      return { w: w, at: at, old: stale(at, now), noRecent: noRecent, noReading: noReading, models: models,
        delta: noRecent ? null : pace(w, now), burn: noRecent ? null : burnValue(w) };
    }
    function footerWindowTitle(name, fw, now) {
      var w = fw.w, kind = w.kind, m = fw.models[0];
      if (fw.noRecent || fw.noReading) {
        var last = lastReading(w, fw.at, now);
        return name + " " + windowLabel(kind) + ": " + noRecentLabel(kind) + (last ? "; " + last + "; " + observedAge(fw.at, now) : "; " + t("unavailable"));
      }
      var parts = [name + " " + windowLabel(kind) + ": " + Math.round(w.percent) + "%"];
      if (fw.delta !== null) parts.push(t("paceDelta", signedDelta(fw.delta)));
      if (fw.burn !== null) parts.push(t("burnRate", burnText(fw.burn, kind), burnWindowText(burnWindowMs(w))));
      if (m.ucol !== null) parts.push(t("burnBudget", m.safe.toFixed(1) + burnUnitText(kind)));
      parts.push(w.resetsAt ? t("resetsIn", remainText(w.resetsAt - now)) : t("resets", t("unknown")));
      parts.push(observedAge(fw.at, now));
      return parts.join("; ");
    }
    function footerSig(items, now) {
      var agyCount = items.filter(function (item) { return item.entry.harness === "agy"; }).length;
      var parts = [locale(), String(items.length), String(agyCount)];
      items.forEach(function (item) {
        var entry = item.entry, enabled = item.enabled;
        parts.push(entry.harness || "", entry.group || "", entry.label || "", entry.status || "");
        if (item.slot) parts.push(item.slot.id, item.slot.activePiSlot, item.source, entry.pending, entry.openrouter?.creditsRestricted);
        if (entry.harness === "openrouter" && entry.openrouter) {
          var or = entry.openrouter;
          parts.push("or", or.creditsRestricted, or.balance, or.usageDaily, or.limitRemaining, or.totalCostUsd, or.totalInputTokens, or.totalOutputTokens);
        } else if (entry.harness === "werk_openai" && !enabled.length && entry.werk) {
          var wk = entry.werk;
          parts.push("wk", wk.totalInputTokens, wk.totalOutputTokens, wk.planPaused ? 1 : 0);
        } else {
          ["five_hour", "seven_day"].forEach(function (kind) {
            var w = enabled.filter(function (v) { return v.kind === kind; })[0];
            if (!w) { parts.push(kind, "-"); return; }
            // Every input that moves a meter pixel or colour (both widths) and every tooltip input.
            var fw = footerWindow(w, entry, now);
            parts.push(kind, meterSig(fw.models[0]), meterSig(fw.models[1]), fw.old ? 1 : 0, fw.noRecent ? 1 : 0,
              fw.noReading ? "" : Math.round(w.percent), fw.delta === null ? "n" : fw.delta, fw.at,
              fw.at ? Math.floor((now - fw.at) / 60000) : -1, w.resetsAt ? Math.round((w.resetsAt - now) / 60000) : 0,
              fw.burn === null ? "" : burnText(fw.burn, kind), fw.burn === null ? "" : burnWindowMs(w),
              fw.models[0].ucol === null ? "" : fw.models[0].safe.toFixed(1));
          });
          if (entry.harness === "werk_openai" && entry.werk) parts.push("wkl");
        }
      });
      return parts.map(function (v) { return v === undefined || v === null ? "" : String(v); }).join("\x1f");
    }
    // One window's share of the button's accessible name: what its meter shows, without the pace detail.
    function footerWindowSummary(fw) {
      var label = windowLabel(fw.w.kind);
      if (fw.noReading) return label + " " + t("unavailable");
      return label + " " + Math.round(fw.w.percent) + "%" + (fw.noRecent ? " " + t("stale") : "");
    }
    function qmVar(node, name, full, compact) {
      setVar(node, "--" + name, full + "px");
      setVar(node, "--" + name + "c", compact + "px");
    }
    // A horizontal part [x0, x1]; a part that rounds away at one width keeps a zero-width box there.
    function qmSpan(cls, full, compact) {
      var n = el("i", cls), f = full || [0, 0], c = compact || [0, 0];
      qmVar(n, "x", f[0], c[0]);
      qmVar(n, "w", f[1] - f[0], c[1] - c[0]);
      return n;
    }
    // 5x4 triangle cursor with its tip centred on pixel column col.
    function qmTri(cls, full, compact, d) {
      var n = svgNode("svg", { "class": cls, viewBox: "0 0 5 4", "aria-hidden": "true" });
      n.appendChild(svgNode("path", { d: d }));
      qmVar(n, "x", full - 2, compact - 2);
      return n;
    }
    function meterNode(models) {
      var f = models[0], c = models[1], qm = el("span", "qm"), track = el("i", "qm-track");
      qm.appendChild(track);
      if (f.ux > 0 || c.ux > 0) {
        var fill = el("i", "qm-fill");
        qmVar(fill, "w", f.ux, c.ux);
        track.appendChild(fill);
      }
      if (f.hatch || c.hatch) track.appendChild(qmSpan("qm-hatch", f.hatch, c.hatch));
      if (f.tcol !== null) qm.appendChild(qmTri("qm-tri", f.tcol, c.tcol, TRI_DN));
      if (f.burnSpan) {
        var tone = f.state || "neutral";
        // The cap precedes the strip so usage.css squares the strip's clamped end with a sibling selector.
        if (f.cap) qm.appendChild(el("i", "qm-cap " + tone));
        qm.appendChild(qmSpan("qm-burn " + tone, f.burnSpan, c.burnSpan));
      }
      if (f.ucol !== null) qm.appendChild(qmTri("qm-up", f.ucol, c.ucol, TRI_UP));
      return qm;
    }
    // The window's usage as a number, for the bottom bar stage that has no room for the
    // meter. It takes the level colour of the compact meter it replaces: the burn forecast
    // where that draws its strip, else the pace hatch. A zero burn draws no strip, so it
    // must not turn a hatched bar into a calm number.
    // The meter's title already says all of it, so it stays out of the accessible name.
    function percentNode(fw) {
      var percent = fw.noReading ? null : Math.round(fw.w.percent), m = fw.models[1], state = m.burnSpan ? m.state : "", tone = "";
      if (percent === null) tone = " none";
      else if (!fw.noRecent) {
        tone = percent >= 100 || (!state && m.hatch) ? " over" : state ? " " + state : "";
      }
      var n = el("span", "usage-pct" + tone, percent === null ? "\u2013" : percent + "%");
      n.setAttribute("aria-hidden", "true");
      return n;
    }
    // The provider mark says what the bottom bar hides beside it when it runs short.
    function nameMark(mark, title) {
      mark.title = title;
      mark.setAttribute("role", "img");
      mark.setAttribute("aria-label", title);
    }
    // Compact key + value text for non-quota entries (OpenRouter balance, local token totals).
    // The bottom bar hides it first when it runs short, so the provider mark carries the same title.
    function textColumn(mark, keyText, value, title) {
      var col = el("span", "usage-column"), cur = el("span", "usage-current");
      cur.appendChild(el("span", "usage-key", keyText));
      cur.appendChild(el("span", "usage-number", value));
      col.appendChild(cur);
      col.title = title;
      col.setAttribute("aria-label", title);
      nameMark(mark, title);
      return col;
    }
    function drawFooter() {
      var button = host.querySelector(".usage-toggle"); if (!button) return false;
      var now = Date.now(), details = [];
      var items = [];
      sorted(data.entries).forEach(function (entry) {
        if (entry.pending || (orSlots && entry.harness === "openrouter")) return;
        var windows = active(entry, now), enabled = windows.filter(function (v) { return !v.disabled; });
        if (windows.length && !enabled.length) return;
        items.push({ entry: entry, enabled: enabled });
      });
      (orSlots || []).forEach(function (slot) {
        if (!slot.shared && !slot.activePiSlot) return;
        items.push({ entry: slot.entry, slot: slot, source: openRouterLabel(slot, true), enabled: [] });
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
        var mark = el("span", "usage-mark"), hasStale = false, shown = 0, spoken = [];
        var name = localizedEntryName(entry), groupLabel = footerGroupLabel(entry);
        mark.appendChild(icon(entry, true)); group.appendChild(mark);
        if (agyCount >= 2 && groupLabel) {
          group.appendChild(el("span", "usage-group-label", groupLabel));
        }
        if (item.slot) {
          group.setAttribute("data-or-key", item.slot.id);
          group.appendChild(el("span", "usage-group-label", item.source));
          name += " · " + item.source;
          nameMark(mark, name);
        }
        function add(node) { group.appendChild(node); shown++; }
        if (entry.harness === "openrouter" && (item.slot || entry.openrouter)) {
          var or = entry.openrouter || {}, value, key, desc;
          if (typeof or.balance === "number" && !or.creditsRestricted) {
            key = "keyBal"; desc = "balance"; value = formatUsd(or.balance);
          } else if (typeof or.limitRemaining === "number") {
            key = "keyRem"; desc = "keyLimit"; value = formatUsd(or.limitRemaining);
          } else if (typeof or.usageDaily === "number") {
            key = "keyDay"; desc = "spendDaily"; value = formatUsd(or.usageDaily);
          } else if (or.totalCostUsd > 0) {
            key = desc = "colCost"; value = formatUsd(or.totalCostUsd);
          } else if ((or.totalInputTokens || 0) + (or.totalOutputTokens || 0) > 0) {
            key = "keyTok"; desc = "colTokens"; value = formatTokens((or.totalInputTokens || 0) + (or.totalOutputTokens || 0));
          }
          if (key) {
            var daily = key === "keyBal" && typeof or.usageDaily === "number" ? formatUsd(or.usageDaily) : "";
            var orCol = textColumn(mark, t(key), value, name + " " + t(desc) + ": " + value + (daily ? "; " + t("spendDaily") + ": " + daily : ""));
            if (daily) orCol.appendChild(el("span", "usage-pace", daily));
            spoken.push(t(desc) + " " + value);
            if (daily) spoken.push(t("spendDaily") + " " + daily);
            add(orCol);
          } else if (item.slot) {
            var status = openRouterStatus(entry);
            add(el("span", "usage-empty", status));
            spoken.push(status);
          }
        } else if (entry.harness === "werk_openai" && !enabled.length && entry.werk) {
          var wk = entry.werk, wkTok = (wk.totalInputTokens || 0) + (wk.totalOutputTokens || 0);
          if (wkTok > 0 || wk.planPaused) {
            var wkCol = textColumn(mark, t("keyTok"), formatTokens(wkTok), name + ": " + formatTokens(wkTok) + (wk.planPaused ? " (" + t("planPaused") + ")" : ""));
            if (wk.planPaused) wkCol.appendChild(el("span", "usage-pace over", t("planPaused")));
            add(wkCol);
            spoken.push(t("colTokens") + " " + formatTokens(wkTok));
            if (wk.planPaused) spoken.push(t("planPaused"));
          }
        } else {
          ["five_hour", "seven_day"].forEach(function (kind) {
            var w = enabled.filter(function (v) { return v.kind === kind; })[0];
            if (!w) return;
            var fw = footerWindow(w, entry, now);
            var meter = el("span", "usage-meter" + (fw.noRecent ? " usage-stale" : ""));
            meter.setAttribute("data-kind", kind);
            meter.appendChild(el("span", "usage-wtag", kind === "five_hour" ? t("key5h") : t("keyWeekly")));
            meter.appendChild(meterNode(fw.models));
            meter.appendChild(percentNode(fw));
            meter.title = footerWindowTitle(name, fw, now);
            meter.setAttribute("aria-label", meter.title);
            spoken.push(footerWindowSummary(fw));
            add(meter); hasStale = hasStale || fw.old;
          });
        }
        if (hasStale) mark.appendChild(clock());
        group.title = name;
        if (!shown) {
          var empty = entry.harness === "werk_openai" && entry.werk ? t("localUsage") : (entry.status === "sign-in required" ? t("signInRequired") : (entry.status === "key rejected" ? t("keyRejected") : "usage unavailable"));
          group.appendChild(el("span", "usage-empty", empty));
          spoken.push(empty === "usage unavailable" ? t("unavailable") : empty);
        }
        button.appendChild(group);
        details.push(name + " " + spoken.join(", "));
      });
      if (!details.length) button.appendChild(el("span", "usage-empty", t("heading")));
      button.setAttribute("aria-label", details.length ? t("footerSummary", t("heading"), details.join("; ")) : t("heading"));
      armReset();
      return true;
    }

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
      if (entry.harness === "openrouter") return null;
      if (entry.harness === "agy") return data.agyHistory || data.history;
      if ((entry.harness === "codex" || entry.harness === "codex_openai") && kind === "five_hour") return data.codexFiveHourHistory || data.history;
      return data.history;
    }
    function shortResetText(w, now) {
      if (!w || !w.resetsAt) return t("unknown");
      if (w.kind === "five_hour") return remainText(w.resetsAt - now);
      return new Intl.DateTimeFormat(locale(), { weekday: "short", hour: "2-digit", minute: "2-digit", hour12: false }).format(new Date(w.resetsAt));
    }
