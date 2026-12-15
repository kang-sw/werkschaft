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
