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

