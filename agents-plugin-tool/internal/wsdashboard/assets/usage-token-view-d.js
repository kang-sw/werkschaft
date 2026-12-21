    // View D's harness -> model table: ten columns (harness/model, input,
    // output, cache read, cache write, total, cost, coverage, share, cache
    // hit) with sortable headers, model and zero-row checkboxes, and a total
    // footer. The popover's telemetry view and the session telemetry modal
    // (WsUsage.tokenViewD) both draw through it, so both format identically.
    var TM_D_COPY = {
      rangeTotal: "js.usage.tm_d_range_total", cacheHit: "js.usage.tm_d_cache_hit",
      turns: "js.usage.tm_d_turns", active: "js.usage.tm_d_active",
      trend: "js.usage.tm_d_trend", models: "js.usage.tm_d_models",
      showZero: "js.usage.tm_d_show_zero", share: "js.usage.tm_d_share",
      zero: "js.usage.tm_d_zero", harness: "js.usage.tm_harness",
      combined: "js.usage.tm_d_combined", coverage: "js.usage.tm_d_coverage",
      partial: "js.usage.tm_d_partial", unmatched: "js.usage.tm_d_unmatched",
      provider_actual: "js.usage.tm_d_provider_actual", pi_estimate: "js.usage.tm_d_pi_estimate",
      pricing_catalog_estimate: "js.usage.tm_d_pricing_catalog_estimate",
      unmatchedRows: "js.usage.tm_d_unmatched_rows", unavailable: "js.usage.tm_d_price_unavailable",
      explanation: "js.usage.tm_d_price_explanation", fallback: "js.usage.tm_d_price_fallback",
      source: "js.usage.tm_d_price_source", covered: "js.usage.tm_d_covered",
      custom: "js.usage.tm_d_custom",
      dialog: "js.usage.tm_d_dialog",
      start: "js.usage.tm_d_start",
      end: "js.usage.tm_d_end",
      date: "js.usage.tm_d_date",
      time: "js.usage.tm_d_time",
      apply: "js.usage.tm_d_apply",
      cancel: "js.usage.tm_d_cancel",
      close: "js.usage.tm_d_close",
      local: "js.usage.tm_d_local",
      invalid: "js.usage.tm_d_invalid",
      order: "js.usage.tm_d_order",
      bounds: "js.usage.tm_d_bounds",
      slots: "js.usage.tm_d_slots",
      historical: "js.usage.tm_d_historical",
      unified: "js.usage.tm_d_unified",
      reset: "js.usage.tm_d_reset",
      reset7d: "js.usage.tm_d_reset_7d",
      resetWindow: "js.usage.tm_d_reset_window",
      missing: "js.usage.tm_d_missing",
      all: "js.usage.tm_d_all",
      loading: "js.usage.tm_d_loading",
      error: "js.usage.tm_d_error",
      retry: "js.usage.tm_d_retry"
    };
    var TM_D_COLUMNS = [
      ["input", "tmColInput", "tm-in"], ["output", "tmColOutput", "tm-out"],
      ["cacheRead", "tmColCacheRead", "tm-cr"], ["cacheWrite", "tmColCacheWrite", "tm-cw"],
      ["total", "tmColTotal"], ["pricedUSD", "combined"]
    ];
    function tmDTr(key, ...args) { return window.wsT(TM_D_COPY[key], ...args); }
    function tmDValue(totals, key) { return key === "total" ? tmSumTotals(totals) : totals[key]; }

    function tmDCatalogs(pricing) {
      var catalogs = new Map();
      if (!pricing) return catalogs;
      function add(id, asOf, url) {
        var label = id === "builtin" ? tmDTr("fallback") : id === "models.dev" ? id :
          id === "openrouter" ? t("openrouter") : "";
        if (!label) return;
        var date = new Date(asOf);
        var title = label;
        if (asOf && Number.isFinite(date.getTime())) {
          title = tmDTr("source", label,
            new Intl.DateTimeFormat(locale(), { year: "numeric", month: "short", day: "numeric", timeZone: "UTC" }).format(date));
        }
        catalogs.set(id, { label: label, title: title + (url ? " · " + url : "") });
      }
      add(pricing.source, pricing.asOf, pricing.url);
      if (pricing.openRouterSource === "openrouter") add("openrouter", pricing.openRouterAsOf, pricing.openRouterURL);
      return catalogs;
    }

    // Rate sources belong to dimensions. The catalog may offer rates even
    // when a provider covered all the tokens in a particular dimension.
    function tmDRateTitle(catalogs, subtotal) {
      var lines = [];
      if (subtotal.model) {
        TM_STACK_KEYS.forEach(function (dim) {
          var id = subtotal[dim.key + "Source"], catalog = catalogs.get(id);
          if (id && subtotal[dim.key] > 0) lines.push(t(dim.i18n) + " · " + (catalog ? catalog.title : tmDTr("unavailable")));
        });
      }
      if (!lines.length && catalogs.size === 1) lines.push(catalogs.values().next().value.title);
      return lines.join("\n");
    }

    // The pricing metadata describes the catalog only.
    function tmDPriceNote(parent, pricing) {
      var note = parent.appendChild(el("p", "d-price-note", tmDTr("explanation")));
      tmDPatchSource(note.appendChild(el("span", "d-price-source")), pricing);
      return note;
    }

    function tmDPatchSource(node, pricing) {
      var sources = Array.from(tmDCatalogs(pricing).values());
      node.textContent = sources.map(function (source) { return source.label; }).join(" · ") || tmDTr("unavailable");
      node.title = tmDTr("pricing_catalog_estimate") + " · " +
        (sources.map(function (source) { return source.title; }).join("\n") || tmDTr("unavailable"));
    }

    // tmViewDTable mounts the checkboxes in spec.checks and the table in
    // spec.host. spec.state ({ sortKey, descending, showZero, expanded }) is
    // the caller's, so sorting and expansion outlive a redraw; spec.defs is
    // the harness roster; spec.onLayout runs after a local control changes
    // the table's size. paint(rows, totals, footLabel) takes rows of
    // { def, window: { totals, models } }.
    function tmViewDTable(spec) {
      var state = spec.state, expanded = state.expanded, defs = spec.defs, pricing = spec.pricing;
      var catalogs = tmDCatalogs(pricing), priceRevision = 0;
      var unmatched = new WeakMap();
      var columns = TM_D_COLUMNS;
      var formatUSD = tmCostFormatter();
      function layout() { if (spec.onLayout) spec.onLayout(); }
      function compare(a, b) {
        if (state.sortKey === "pricedUSD") {
          var availableA = tmHasPrice(a), availableB = tmHasPrice(b);
          if (availableA !== availableB) return availableA ? -1 : 1;
        }
        return (tmDValue(a, state.sortKey) - tmDValue(b, state.sortKey)) * (state.descending ? -1 : 1);
      }
      var checks = spec.checks.appendChild(el("div", "up-tv-d-checks"));
      function checkbox(key, action) {
        var label = checks.appendChild(el("label", "up-tv-d-check"));
        var input = label.appendChild(el("input", "up-tv-d-" + key));
        input.type = "checkbox";
        input.addEventListener("change", function () {
          action(input.checked);
          layout();
        });
        label.appendChild(el("span", "", tmDTr(key)));
        return input;
      }
      var modelCheck = checkbox("models", function (on) {
        expanded.clear();
        if (on) defs.forEach(function (def) { expanded.add(def.id); });
        updateModels.forEach(function (update, id) { update(expanded.has(id)); });
        paintCheckbox();
      });
      var zeroCheck = checkbox("showZero", function (on) {
        state.showZero = on;
        paintRows();
      });
      zeroCheck.checked = state.showZero;

      var wrap = spec.host.appendChild(el("div", "up-tv-d-table-wrap"));
      var table = wrap.appendChild(el("table", "up-tv-table up-tv-d-table"));
      var head = table.appendChild(el("thead")).appendChild(el("tr"));
      head.appendChild(el("th", "", tmDTr("harness")));
      var headers = new Map();
      columns.forEach(function (col) {
        var th = head.appendChild(el("th"));
        var btn = th.appendChild(tmButton("up-tv-sort", "", function () {
          state.descending = state.sortKey === col[0] ? !state.descending : true;
          state.sortKey = col[0];
          paintSort();
          paintRows();
          layout();
        }));
        btn.setAttribute("data-sort", col[0]);
        if (col[2]) btn.appendChild(el("i")).style.background = "var(--" + col[2] + ")";
        headers.set(col[0], { th: th, text: btn.appendChild(el("span")), label: col[0] === "pricedUSD" ? tmDTr(col[1]) + " ($)" : t(col[1]) });
      });
      head.appendChild(el("th", "d-price-heading", tmDTr("coverage")));
      head.appendChild(el("th", "up-tv-d-share-heading", tmDTr("share")));
      head.appendChild(el("th", "", tmDTr("cacheHit")));
      var body = table.appendChild(el("tbody"));
      var foot = table.appendChild(el("tfoot")).appendChild(el("tr"));
      var totals = tmBlankTotals(), rows = [], updateModels = new Map();

      function paintSort() {
        headers.forEach(function (header, key) {
          var isSorted = key === state.sortKey;
          var order = isSorted ? (state.descending ? "descending" : "ascending") : "none";
          if (header.th.getAttribute("aria-sort") !== order) header.th.setAttribute("aria-sort", order);
          patchText(header.text, header.label + (isSorted ? (state.descending ? " ↓" : " ↑") : ""));
        });
      }
      function paintCheckbox() {
        modelCheck.checked = expanded.size === defs.length;
        modelCheck.indeterminate = expanded.size > 0 && !modelCheck.checked;
      }
      function priceAvailable(subtotal) {
        if (!pricing && !subtotal.costSources) return false;
        return ["pricedUSD", "pricedTokens", "unpricedTokens"].every(function (key) {
          return typeof subtotal[key] === "number" && Number.isFinite(subtotal[key]);
        });
      }
      function priceText(subtotal, exact, threeDecimal) {
        return priceAvailable(subtotal) && tmHasPrice(subtotal) ? formatUSD(subtotal.pricedUSD, exact, threeDecimal) : "—";
      }
      function fraction(tokens, total) {
        if (!total) return "—";
        // Preserve small positive fractions and never round partial coverage to 100%.
        var tenths = Math.floor(tokens * 1000 / total);
        return tokens > 0 && !tenths ? "<" + tmPercent(0.1, 1) : tmPercent(tenths / 10, 1);
      }
      function coverageText(subtotal) {
        return priceAvailable(subtotal) ? fraction(subtotal.pricedTokens, tmSumTotals(subtotal)) : "—";
      }
      function patchText(node, text) { if (node.textContent !== text) node.textContent = text; }
      function patchPrice(node, subtotal, summary) {
        var text = priceText(subtotal, false, summary);
        var partial = text !== "—" && subtotal.unpricedTokens > 0 ? " · " + tmDTr("partial") : "";
        patchText(node, text + (summary ? partial : ""));
        // Hosts may tint priced values; the placeholder stays neutral.
        node.classList.toggle("d-price-none", text === "—");
        node.title = tmDTr("combined") + ": " + priceText(subtotal, true) + partial;
        if (text !== "—" && (!subtotal.costSources || tmSourcePresent(subtotal.costSources.pricing_catalog_estimate))) {
          var rates = tmDRateTitle(catalogs, subtotal);
          node.title += " · " + tmDTr("pricing_catalog_estimate") + (rates ? " · " + rates : "");
        }
      }
      // Keep the same four rows across range changes on both surfaces.
      var breakdown = spec.breakdown && TM_COST_SOURCES.concat("unmatched").map(function (key) {
        var row = spec.breakdown.appendChild(el("div", "d-price-row"));
        row.setAttribute("data-source", key);
        var missing = key === "unmatched";
        row.appendChild(el("span", "d-price-label", tmDTr(key) + (missing ? " · " + t("colTokens") : "")));
        var amount = row.appendChild(el("b", "d-price-amount"));
        var rate = row.appendChild(el("span", "d-price-rate"));
        return function (subtotal) {
          var source = subtotal.costSources && subtotal.costSources[key];
          var tokens = missing ? subtotal.unpricedTokens : source ? source.tokens : 0;
          var available = priceAvailable(subtotal);
          var isUSD = !missing && tmSourcePresent(source);
          var value = missing ? tmExactTitle(tokens) : isUSD ? formatUSD(source.usd, false, true) : "—";
          patchText(amount, available ? value : "—");
          amount.title = available && isUSD ? formatUSD(source.usd, true) : "";
          patchText(rate, available ? fraction(tokens, tmSumTotals(subtotal)) : "—");
        };
      });
      function patchCoverage(node, subtotal) {
        var available = priceAvailable(subtotal);
        if (!unmatched.has(node)) unmatched.set(node, el("span", "d-price-unmatched"));
        patchText(node, coverageText(subtotal));
        node.title = available ? tmDTr("covered", tmExactTitle(subtotal.pricedTokens), tmExactTitle(subtotal.unpricedTokens)) : tmDTr("unavailable");
        if (available && subtotal.unmatchedModelRows) {
          var badge = node.appendChild(unmatched.get(node));
          patchText(badge, tmDTr("unmatchedRows", tmExactTitle(subtotal.unmatchedModelRows)));
        }
      }
      function addValues(trEl) {
        columns.forEach(function (col) { trEl.appendChild(el("td", col[0] === "pricedUSD" ? "d-price-value" : "")); });
        trEl.appendChild(el("td", "d-price-coverage"));
      }
      function shareOf(subtotal) {
        return tmSumTotals(totals) ? tmSumTotals(subtotal) / tmSumTotals(totals) * 100 : null;
      }
      function modelLine(group, id, model) {
        var line = group.models.get(model);
        if (!line) {
          var node = el("tr", "up-tv-d-model");
          node.setAttribute("data-harness", id);
          node.setAttribute("data-model", model);
          node.appendChild(el("td", "", "↳ " + werkPrettyModel(model))).title = model;
          line = { node: node };
          initCells(line, false);
          group.models.set(model, line);
        }
        return line;
      }
      var rowNodes = new Map();
      function paintRows() {
        var desired = [];
        rows.slice().sort(function (a, b) { return compare(a.window.totals, b.window.totals); }).forEach(function (row) {
          var subtotal = row.window.totals;
          var zero = !tmHasUsage(subtotal);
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
          // Reserve rows outside the initial 7D once per history snapshot.
          // The widest rolling window contains every preset model.
          if (spec.presets && group.presets !== spec.presets) {
            group.presets = spec.presets;
            group.models.forEach(function (line) { line.preset = false; });
            tmRolling(spec.presets[row.def.id], "35d").models.forEach(function (model) {
              modelLine(group, row.def.id, model.model).preset = true;
            });
          }
          function toggle() {
            if (expanded.has(row.def.id)) expanded.delete(row.def.id);
            else expanded.add(row.def.id);
            showModels(expanded.has(row.def.id));
            paintCheckbox();
            layout();
          }
          function showModels(on) {
            if (group.label.getAttribute("aria-expanded") !== String(on)) group.label.setAttribute("aria-expanded", String(on));
            group.models.forEach(function (model) { if (model.node.hidden === on) model.node.hidden = !on; });
          }
          var className = "up-tv-d-row" + (zero ? " is-zero" : "");
          if (group.node.className !== className) group.node.className = className;
          patchText(group.meta, zero ? tmDTr("zero") : t("tmTurns", tmExactTitle(subtotal.turns)));
          patchValues(group, subtotal, true, row.def);
          if (group.label.disabled !== !row.window.models.length) group.label.disabled = !row.window.models.length;
          if (group.chevron.hidden !== group.label.disabled) group.chevron.hidden = group.label.disabled;
          if (!zero || state.showZero) desired.push(group.node);
          row.window.models.slice().sort(compare).forEach(function (model) {
            var line = modelLine(group, row.def.id, model.model);
            if (!line.preset && spec.presets) line.paint = rows;
            patchValues(line, model, false);
            if (!zero || state.showZero) desired.push(line.node);
          });
          if (spec.presets) {
            // Exact windows can include models outside the current history.
            group.models.forEach(function (line, key) {
              if (!line.preset && line.paint !== rows) group.models.delete(key);
            });
          }
          showModels(expanded.has(row.def.id));
        });
        // Reorder retained keyed nodes; local sorting/filtering creates no cells.
        var retained = new Set(desired);
        Array.from(body.children).forEach(function (node) { if (!retained.has(node)) body.removeChild(node); });
        desired.forEach(function (node, index) {
          if (body.children[index] !== node) body.insertBefore(node, body.children[index] || null);
        });
      }
      function initCells(row, harness) {
        addValues(row.node);
        row.share = row.node.appendChild(el("td"));
        var layoutEl = row.share.appendChild(el("div", "up-tv-d-share-layout"));
        row.shareText = layoutEl.appendChild(el("span", "up-tv-d-share-text"));
        // Barless detail and total rows retain the same track slot.
        var meter = layoutEl.appendChild(el("div", "up-tv-d-share" + (harness ? "" : " is-reserved")));
        meter.setAttribute("aria-hidden", "true");
        if (harness) row.shareFill = meter.appendChild(el("i"));
        row.hit = row.node.appendChild(el("td"));
        row.cells = Array.from(row.node.children).slice(1, columns.length + 2);
        unmatched.set(row.cells[columns.length], el("span", "d-price-unmatched"));
      }
      function patchValues(row, subtotal, harness, def) {
        var signature = JSON.stringify([subtotal, tmSumTotals(totals), priceRevision]);
        if (row.signature === signature) return;
        row.signature = signature;
        if (!row.cells) initCells(row, harness);
        columns.forEach(function (col, index) {
          var cell = row.cells[index];
          if (col[0] === "pricedUSD") patchPrice(cell, subtotal);
          else { patchText(cell, formatMatrixTokens(tmDValue(subtotal, col[0]))); cell.title = tmExactTitle(tmDValue(subtotal, col[0])); }
        });
        patchCoverage(row.cells[columns.length], subtotal);
        var share = shareOf(subtotal);
        patchText(row.shareText, tmPercent(share, 1));
        if (harness) {
          var width = (share || 0) + "%";
          if (row.shareFill.style.width !== width) row.shareFill.style.width = width;
          if (row.shareFill.style.background !== def.color) row.shareFill.style.background = def.color;
        }
        patchText(row.hit, tmPercent(tmCacheHitPercent(subtotal), 1));
      }
      var footerLabel = foot.appendChild(el("td"));
      var footer = { node: foot };
      paintSort();
      paintCheckbox();
      return {
        paint: function (nextRows, nextTotals, footLabel) {
          if (pricing !== spec.pricing) {
            pricing = spec.pricing;
            catalogs = tmDCatalogs(pricing);
            priceRevision++;
          }
          rows = nextRows;
          totals = nextTotals;
          if (breakdown) breakdown.forEach(function (patch) { patch(totals); });
          paintRows();
          patchText(footerLabel, footLabel);
          patchValues(footer, totals, false);
        },
        priceText: priceText,
        coverageText: coverageText,
        patchPrice: patchPrice,
        patchCoverage: patchCoverage
      };
    }

    // The session telemetry modal's handle on this table and its formatting
    // (usage-popover.js returns it from a hostless mount).
    var tokenViewDKit = {
      harnesses: TM_HARNESSES,
      blankTotals: tmBlankTotals,
      addTotals: tmAddTotals,
      sumTotals: tmSumTotals,
      formatTokens: formatMatrixTokens,
      exactTitle: tmExactTitle,
      cacheHitPercent: tmCacheHitPercent,
      percent: tmPercent,
      priceNote: tmDPriceNote,
      table: tmViewDTable
    };

    var TM_D_RETENTION = 35 * 86400000;
    var TM_D_FIVE_HOURS = 5 * 3600000;
    var TM_D_SEVEN_DAYS = 7 * 24 * 3600000;

    function tmDLocal(ms) {
      var date = new Date(ms);
      function two(n) { return String(n).padStart(2, "0"); }
      return {
        date: [date.getFullYear(), two(date.getMonth() + 1), two(date.getDate())].join("-"),
        time: [two(date.getHours()), two(date.getMinutes()), two(date.getSeconds())].join(":")
      };
    }

    function tmDDialog(parent, opener, previous, finish) {
      var now = Date.now();
      var dialog = parent.appendChild(el("dialog", "up-tv-d-dialog"));
      dialog.setAttribute("aria-label", tmDTr("dialog"));
      dialog.setAttribute("aria-modal", "true");
      var header = dialog.appendChild(el("div", "up-tv-d-header"));
      header.appendChild(el("strong", "", tmDTr("dialog")));
      var close = header.appendChild(tmButton("up-tv-d-close", "×", cancel));
      close.setAttribute("aria-label", tmDTr("close"));
      close.title = tmDTr("close");
      dialog.appendChild(el("p", "up-tv-d-zone", tmDTr("local", Intl.DateTimeFormat().resolvedOptions().timeZone)));

      function endpoint(key, ms) {
        var initial = tmDLocal(ms);
        var group = dialog.appendChild(el("fieldset", "up-tv-d-endpoint"));
        group.appendChild(el("legend", "", tmDTr(key)));
        function field(type) {
          var input = group.appendChild(el("input", "up-tv-d-" + key + "-" + type));
          input.type = type;
          input.required = true;
          input.setAttribute("aria-label", tmDTr(key) + " · " + tmDTr(type));
          input.value = initial[type];
          input.addEventListener("input", function () { validation.textContent = ""; });
          return input;
        }
        var date = field("date");
        date.min = tmDLocal(now - TM_D_RETENTION).date;
        date.max = tmDLocal(now).date;
        var time = field("time");
        time.step = "1";
        return {
          date: date,
          read: function () {
            var clock = time.value.length === 5 ? time.value + ":00" : time.value;
            var value = new Date(date.value + "T" + clock).getTime();
            // Local Date normalizes invalid dates and skipped spring-forward
            // hours. Reject a changed wall time instead of shifting the query.
            var local = tmDLocal(value);
            return local.date === date.value && local.time === clock ? value : NaN;
          }
        };
      }
      var start = endpoint("start", previous ? previous.startMs : now - 86400000);
      var end = endpoint("end", previous ? previous.endMs : now);
      var validation = dialog.appendChild(el("div", "up-tv-d-validation"));
      validation.setAttribute("role", "alert");
      var actions = dialog.appendChild(el("div", "up-tv-d-actions"));
      actions.appendChild(tmButton("up-tv-d-cancel", tmDTr("cancel"), cancel));
      actions.appendChild(tmButton("up-tv-d-apply", tmDTr("apply"), apply));
      dialog.addEventListener("cancel", function (e) { e.preventDefault(); cancel(); });
      dialog.addEventListener("keydown", function (e) {
        if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); cancel(); }
      });
      function apply() {
        var from = start.read(), to = end.read(), current = Date.now();
        if (!Number.isFinite(from) || !Number.isFinite(to)) validation.textContent = tmDTr("invalid");
        else if (from >= to) validation.textContent = tmDTr("order");
        else if (from <= 0 || from < current - TM_D_RETENTION || to > current) validation.textContent = tmDTr("bounds");
        else dismiss({ startMs: from, endMs: to }, true);
      }
      function cancel() { dismiss(null, true); }
      function dismiss(result, restore) {
        if (!dialog.parentNode) return;
        dialog.close();
        parent.removeChild(dialog);
        if (restore) opener.focus();
        finish(result);
      }
      start.date.autofocus = true;
      dialog.showModal();
      start.date.focus();
      return dismiss;
    }

    function tmDMenus(toolbar, slots, change) {
      var filters = toolbar.appendChild(el("div", "up-tv-d-filters"));
      var bySlot = new Map(), byReset = new Map(), extraReset = null;
      var resetGroups = {}, resetPlaceholder = null;
      var dateTime = new Intl.DateTimeFormat(locale(), { month: "short", day: "numeric",
        hour: "2-digit", minute: "2-digit", second: "2-digit" });
      function option(menu, key, text) {
        var item = menu.appendChild(el("option", "", text));
        item.value = key;
        return item;
      }
      function menu(name, label) {
        var select = filters.appendChild(el("select", "up-tv-d-" + name));
        select.setAttribute("aria-label", label);
        option(select, "", label);
        select.disabled = !slots.length;
        return select;
      }
      var slot = menu("slot", tmDTr("slots"));
      var reset = menu("reset", tmDTr("resetWindow"));
      resetPlaceholder = reset.children[0] || null;
      var scope = filters.appendChild(el("label", "up-tv-d-check"));
      var all = scope.appendChild(el("input", "up-tv-d-all"));
      all.type = "checkbox";
      scope.appendChild(el("span", "", tmDTr("all")));
      function resetWindowLabel(window) {
        return window === "seven_day" ? tmDTr("reset7d") : tmDTr("reset");
      }
      function resetGroupFor(window) {
        var group = resetGroups[window];
        if (group) return group;
        group = el("optgroup");
        var label = resetWindowLabel(window);
        group.label = label;
        group.setAttribute("label", label);
        resetGroups[window] = group;
        var later = window === "five_hour" ? resetGroups.seven_day : null;
        if (later) reset.insertBefore(group, later);
        else reset.appendChild(group);
        return group;
      }
      function resetOptions() {
        var found = [];
        (function walk(node) {
          Array.from(node.children || []).forEach(function (child) {
            if (String(child.tagName || "").toLowerCase() === "option") found.push(child);
            walk(child);
          });
        })(reset);
        return found;
      }
      // Only entries carrying a valid reset clock become options: prefer the
      // additive resetWindows list, falling back to legacy resets (5H).
      function slotResetChoices(choice) {
        var list = [], seen = new Set();
        function push(window, group, raw) {
          if (window !== "five_hour" && window !== "seven_day") return;
          if (choice.harness === "agy") {
            if (group !== "gemini" && group !== "claude_gpt") return;
          } else group = "";
          var at = Number.isSafeInteger(raw) && raw > 0 ? raw : 0;
          if (!at) return;
          var dedupe = window + ":" + group;
          if (seen.has(dedupe)) return;
          seen.add(dedupe);
          list.push({ window: window, group: group, resetsAt: at });
        }
        if (Array.isArray(choice.resetWindows)) {
          choice.resetWindows.forEach(function (rw) { if (rw) push(rw.window, rw.group || "", rw.resetsAt); });
        } else if (choice.resets) {
          if (choice.harness === "agy") ["gemini", "claude_gpt"].forEach(function (g) { push("five_hour", g, choice.resets[g]); });
          else push("five_hour", "", choice.resets.five_hour);
        }
        var rank = { five_hour: 0, seven_day: 1 }, grank = { gemini: 0, claude_gpt: 1 };
        function groupRank(g) { return g in grank ? grank[g] : 2; }
        list.sort(function (a, b) { return (rank[a.window] - rank[b.window]) || (groupRank(a.group) - groupRank(b.group)); });
        return list;
      }
      function resetItem(choice, before) {
        var stamp = choice.resetsAt > 0 ? dateTime.format(choice.resetsAt) : tmDTr("missing");
        var item = el("option", "", choice.label + " · " + stamp);
        item.value = choice.id;
        item.setAttribute("data-slot", choice.slot);
        item.setAttribute("data-group", choice.key);
        item.setAttribute("data-window", choice.window || "five_hour");
        item.disabled = false;
        var group = resetGroupFor(choice.window || "five_hour");
        if (before && before.parentNode === group) group.insertBefore(item, before);
        else group.appendChild(item);
        var entry = { id: choice.id, slot: choice.slot, group: choice.group, key: choice.key,
          window: choice.window || "five_hour",
          resetsAt: choice.resetsAt, label: choice.label, item: item };
        byReset.set(choice.id, entry);
        return entry;
      }
      function addSlot(choice) {
        var def = TM_HARNESSES.find(function (h) { return h.id === choice.harness; });
        var name = choice.unified ? t("codexOpenai") : def ? def.label : choice.harness;
        var suffix = " · " + (choice.label === "default" ? t("defaultSlot") : choice.label);
        if (choice.unified) suffix += " · " + tmDTr("unified");
        if (choice.historical) suffix += " · " + tmDTr("historical");
        bySlot.set(choice.id, { item: option(slot, choice.id, name + suffix), choice: choice });
        slotResetChoices(choice).forEach(function (planned) {
          var family = choice.harness === "agy" ? (planned.group === "gemini" ? "Gemini" : "Claude/GPT") : "";
          resetItem({
            id: choice.id + ":" + (planned.group ? planned.window + ":" + planned.group : planned.window) + ":" + planned.resetsAt,
            slot: choice.id,
            group: planned.group,
            key: planned.group || planned.window,
            window: planned.window,
            resetsAt: planned.resetsAt,
            label: name + (family ? " · " + family : "") + suffix
          });
        });
      }
      slots.forEach(addSlot);
      slot.addEventListener("change", function () { change("slot", slot.value); });
      reset.addEventListener("change", function () {
        var choice = byReset.get(reset.value);
        if (!choice || !choice.item.disabled) change("reset", choice);
      });
      all.addEventListener("change", function () { change("scope", all.checked); });
      // Keep the selection tied to its original opaque ID and applied reset
      // clock until the user changes it, even if a refresh changes or drops it.
      function sync(id, windowChoice, both) {
        if (extraReset && (!windowChoice || extraReset.id !== windowChoice.id)) {
          var extraParent = extraReset.item.parentNode;
          if (extraParent) extraParent.removeChild(extraReset.item);
          if (extraParent && String(extraParent.tagName || "").toLowerCase() === "optgroup" && !extraParent.children.length) {
            if (extraParent.parentNode) extraParent.parentNode.removeChild(extraParent);
            delete resetGroups[extraReset.window || "five_hour"];
          }
          byReset.delete(extraReset.id);
          extraReset = null;
        }
        if (windowChoice && !byReset.has(windowChoice.id)) {
          var anchor = resetOptions().find(function (node) {
            return node.getAttribute("data-slot") === windowChoice.slot &&
              node.getAttribute("data-group") === windowChoice.key &&
              node.getAttribute("data-window") === (windowChoice.window || "five_hour");
          });
          extraReset = resetItem(windowChoice, anchor);
        }
        var current = bySlot.get(id);
        slot.value = id;
        slot.title = current ? current.item.textContent : tmDTr("slots");
        reset.value = windowChoice ? windowChoice.id : "";
        var selected = byReset.get(reset.value);
        reset.title = selected ? resetWindowLabel(selected.window) + " · " + selected.item.textContent : tmDTr("resetWindow");
        slot.classList.toggle("is-active", !!current);
        reset.classList.toggle("is-active", !!windowChoice);
        scope.hidden = !windowChoice || !windowChoice.group;
        all.checked = both;
        if (resetPlaceholder) {
          var hasResets = byReset.size > 0;
          resetPlaceholder.disabled = !hasResets;
          resetPlaceholder.textContent = hasResets ? tmDTr("resetWindow") : tmDTr("missing");
        }
        if (!byReset.size) reset.disabled = true;
        else if (bySlot.size) reset.disabled = false;
        return selected ? selected.label + (both ? " · " + tmDTr("all") : "") : slot.title;
      }
      sync.refresh = function (next, id, windowChoice, both) {
        if (JSON.stringify(slots) === JSON.stringify(next)) return;
        var previous = bySlot.get(id);
        slots = next;
        slot.textContent = reset.textContent = "";
        bySlot.clear();
        byReset.clear();
        extraReset = null;
        option(slot, "", tmDTr("slots"));
        option(reset, "", tmDTr("resetWindow"));
        resetPlaceholder = reset.children[0] || null;
        resetGroups = {};
        slots.forEach(addSlot);
        if (previous && !bySlot.has(id)) {
          addSlot(Object.assign({}, previous.choice, { historical: true, resets: null, resetWindows: null }));
          bySlot.get(id).item.disabled = true;
        }
        slot.disabled = reset.disabled = !bySlot.size;
        sync(id, windowChoice, both);
        // An applied selection retained across a refresh stays visible with
        // its clock but disabled, so it cannot be re-applied once the user
        // switches away. (The server-resolved clock extra stays enabled.)
        if (extraReset) extraReset.item.disabled = true;
      };
      return sync;
    }

    // Only explicit user selections may start an exact-range request.
    registerTokenView("telemetry", "modeTelemetry", (function () {
      var range = "7d";
      var state = { sortKey: "total", descending: true, showZero: true,
        expanded: new Set(TM_HARNESSES.map(function (def) { return def.id; })) };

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
        function paintTrend(clock) {
          var daily = tmLocalGrid(payload, clock, 7).map(function (day) {
            return { date: day.date, total: day.cells.reduce(function (sum, cell) {
              return sum + (cell ? tmSumTotals(cell.totals) : 0);
            }, 0) };
          });
          var max = Math.max(1, ...daily.map(function (day) { return day.total; }));
          var dateFormat = new Intl.DateTimeFormat(locale(), { weekday: "short", month: "short", day: "numeric" });
          daily.forEach(function (day, index) {
            var bar = bars.children[index] || bars.appendChild(el("i", "up-tv-d-bar" + (index === 6 ? " is-today" : "")));
            bar.style.height = Math.max(2, day.total / max * 25) + "px";
            bar.title = tmExactTitle(day.total);
            bar.setAttribute("role", "img");
            bar.setAttribute("aria-label", dateFormat.format(day.date) + " · " + tmExactTitle(day.total));
          });
          var weekTotal = roster.reduce(function (sum, row) {
            return sum + tmSumTotals(tmRolling(row.usage, "7d").totals);
          }, 0);
          sparkTitle.textContent = tmDTr("slots") + " · " + tmDTr("trend", formatMatrixTokens(weekTotal));
          sparkTitle.title = tmExactTitle(weekTotal);
        }
        paintTrend(now);

        var breakdown = pinTarget.appendChild(el("div", "d-price-breakdown"));
        var note = tmDPriceNote(pinTarget, payload.pricing);
        var toolbar = pinTarget.appendChild(el("div", "up-tv-d-toolbar"));
        var rangeGroup = toolbar.appendChild(el("div", "up-tv-controls"));
        var rangeButtons = new Map();
        var slot = "", reset = null, both = false, custom = null;
        var dismiss = null, request = null, disposed = false;
        function rangeButton(key, label, action) {
          var button = rangeGroup.appendChild(tmButton("up-tv-control", label, action));
          button.setAttribute("data-range", key);
          rangeButtons.set(key, button);
          return button;
        }
        TM_RANGES.forEach(function (key) {
          rangeButton(key, key.toUpperCase(), function () {
            if (key === range && !custom && !reset && !slot) return;
            range = key;
            custom = reset = null;
            both = false;
            selectRange();
          });
        });
        var opener = rangeButton("custom", tmDTr("custom"), function () {
          if (dismiss || disposed) return;
          dismiss = tmDDialog(pinTarget, opener, custom, function (result) {
            dismiss = null;
            if (!result) return;
            custom = result;
            reset = null;
            both = false;
            selectRange();
          });
        });
        opener.classList.toggle("up-tv-d-custom", true);
        opener.setAttribute("aria-haspopup", "dialog");
        var syncMenus = tmDMenus(toolbar, payload.slots || [], function (key, value) {
          if (key === "slot") {
            slot = value;
            reset = null;
            both = false;
          } else if (key === "reset") {
            reset = value ? { id: value.id, slot: value.slot, group: value.group,
              key: value.key, window: value.window, resetsAt: value.resetsAt, label: value.label } : null;
            if (reset) slot = reset.slot;
            custom = null;
            both = false;
          } else both = value;
          selectRange();
        });
        var spec = { host: host, checks: toolbar, breakdown: breakdown, defs: roster.map(function (row) { return row.def; }),
          presets: payload.harnesses, pricing: payload.pricing, state: state, onLayout: function () { place(); } };
        var table = tmViewDTable(spec);
        var status = pinTarget.appendChild(el("div", "up-tv-d-status"));
        status.setAttribute("role", "status");
        var message = status.appendChild(el("span"));
        var retry = status.appendChild(tmButton("up-tv-control up-tv-d-retry", tmDTr("retry"), selectRange));
        var stats = [];
        for (var i = 0; i < 6; i++) {
          var stat = kpis.appendChild(el("div", "up-tv-d-stat"));
          stats.push({ label: stat.appendChild(el("span", "dim")), value: stat.appendChild(el("b")) });
        }

        function stopRequest() {
          if (request) request.abort();
          request = null;
        }
        function cleanup() {
          disposed = true;
          stopRequest();
          if (dismiss) dismiss(null, false);
        }
        cleanup.keep = function () { return !!(dismiss || slot || custom); };
        cleanup.refresh = function (next, clock) {
          if (!next || !next.harnesses || next === payload) return;
          payload = next;
          roster = tmRoster(payload);
          spec.presets = payload.harnesses;
          syncMenus.refresh(payload.slots || [], slot, reset, both);
          paintTrend(clock);
          // Editing can cover a local preset. Keep that preset current while
          // leaving an explicit result or its request untouched.
          if (!slot && !custom) paintRange(range.toUpperCase(), null);
        };
        cleanup.back = function () {
          if (!dismiss) return false;
          dismiss(null, true);
          return true;
        };

        function showStatus(stage, text) {
          var ready = stage === "ready";
          status.hidden = !text;
          status.setAttribute("data-state", stage);
          message.textContent = text;
          retry.hidden = stage !== "error";
          kpis.hidden = breakdown.hidden = note.hidden = host.querySelector(".up-tv-d-table-wrap").hidden = !ready;
          host.setAttribute("aria-busy", String(stage === "loading"));
        }
        function stamp(ms) {
          var local = tmDLocal(ms);
          var fraction = ms % 1000;
          return local.date + " " + local.time + (fraction ? "." + String(fraction).padStart(3, "0") : "");
        }
        function selectRange() {
          if (disposed || dismiss) return;
          stopRequest();
          var key = reset ? "reset" : custom ? "custom" : range;
          var label = reset ? tmDTr(reset.window === "seven_day" ? "reset7d" : "reset") :
            custom ? tmDTr(key) : range.toUpperCase();
          var context = syncMenus(slot, reset, both);
          rangeButtons.forEach(function (button, name) { button.setAttribute("aria-pressed", String(name === key)); });
          if (!custom && !slot) {
            paintRange(label, null);
            showStatus("ready", "");
            return;
          }

          var query = custom ? "startMs=" + custom.startMs + "&endMs=" + custom.endMs :
            reset ? "reset=1&window=" + (reset.window === "seven_day" ? "seven_day" : "five_hour") : "preset=" + range;
          if (reset && reset.group) query += "&group=" + reset.group + (both ? "&scope=all" : "");
          if (slot) query += "&slot=" + encodeURIComponent(slot);
          var controller = new window.AbortController();
          request = controller;
          showStatus("loading", context + " · " + tmDTr("loading"));
          window.fetch("/rail/usage/telemetry?" + query, {
            credentials: "same-origin", cache: "no-store", signal: controller.signal
          }).then(function (response) {
            if (controller !== request) return;
            if (!response.ok) throw new Error("telemetry unavailable");
            return response.json();
          }).then(function (result) {
            if (controller !== request) return;
            if (!result || !result.harnesses || !Number.isSafeInteger(result.startMs) ||
                !Number.isSafeInteger(result.endMs) || result.startMs > result.endMs ||
                (!reset && result.startMs >= result.endMs)) throw new Error("invalid telemetry");
            if (reset) {
              var at = result.startMs + (reset.window === "seven_day" ? TM_D_SEVEN_DAYS : TM_D_FIVE_HOURS);
              if (Number.isSafeInteger(at) && at > 0 && at !== reset.resetsAt) {
                reset = { id: reset.slot + ":" + (reset.group ? (reset.window || "five_hour") + ":" + reset.group : (reset.window || "five_hour")) + ":" + at, slot: reset.slot,
                  group: reset.group, key: reset.key, window: reset.window, resetsAt: at, label: reset.label };
                context = syncMenus(slot, reset, both);
              }
            }
            paintRange(label, result);
            showStatus("ready", context + " · [" + stamp(result.startMs) + ", " + stamp(result.endMs) +
              ") · " + Intl.DateTimeFormat().resolvedOptions().timeZone);
            request = null;
          }).catch(function () {
            if (controller !== request) return;
            request = null;
            showStatus("error", context + " · " + tmDTr("error"));
          });
        }
        function patchText(node, text) { if (node.textContent !== text) node.textContent = text; }
        function paintRange(label, result) {
          var pricing = result ? result.pricing : payload.pricing;
          if (pricing !== spec.pricing) {
            spec.pricing = pricing;
            tmDPatchSource(note.querySelector(".d-price-source"), pricing);
          }
          var totals = tmBlankTotals();
          var rows = roster.map(function (row) {
            var current = result ? (result.harnesses[row.def.id] || emptyTokenWindow) : tmRolling(row.usage, range);
            tmAddTotals(totals, current.totals);
            return { def: row.def, window: current };
          });
          table.paint(rows, totals, t("tmTotalRow") + " · " + label);
          var active = rows.filter(function (row) { return tmHasUsage(row.window.totals); }).length;
          var items = [
            [tmDTr("rangeTotal", label), formatMatrixTokens(tmSumTotals(totals))],
            [tmDTr("cacheHit"), tmPercent(tmCacheHitPercent(totals), 1)],
            [tmDTr("turns"), tmExactTitle(totals.turns)],
            [tmDTr("active"), active + " / " + roster.length],
            [tmDTr("combined") + " ($)"],
            [tmDTr("coverage")]
          ];
          items.forEach(function (item, index) {
            patchText(stats[index].label, item[0]);
            if (item.length > 1) patchText(stats[index].value, item[1]);
          });
          stats[0].value.title = tmExactTitle(tmSumTotals(totals));
          stats[4].value.className = "d-price-value";
          table.patchPrice(stats[4].value, totals, true);
          stats[5].value.className = "d-price-coverage";
          table.patchCoverage(stats[5].value, totals);
        }
        selectRange();
        return cleanup;
      };
    })());
