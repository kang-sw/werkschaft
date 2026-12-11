    // View D's harness -> model table: ten columns (harness/model, input,
    // output, cache read, cache write, total, estimate, coverage, share, cache
    // hit) with sortable headers, model and zero-row checkboxes, and a total
    // footer. The popover's telemetry view and the session telemetry modal
    // (WsUsage.tokenViewD) both draw through it, so both format identically.
    var TM_D_COPY = {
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
    var TM_D_COLUMNS = [
      ["input", "tmColInput", "tm-in"], ["output", "tmColOutput", "tm-out"],
      ["cacheRead", "tmColCacheRead", "tm-cr"], ["cacheWrite", "tmColCacheWrite", "tm-cw"],
      ["total", "tmColTotal"], ["pricedUSD", "estimate"]
    ];
    function tmDTr(key, ...args) { return window.wsT(TM_D_COPY[key], ...args); }
    function tmDValue(totals, key) { return key === "total" ? tmSumTotals(totals) : totals[key]; }

    function tmDSourceTitle(pricing) {
      var sourceTitle = tmDTr("unavailable");
      if (pricing && (pricing.source === "models.dev" || pricing.source === "builtin") && pricing.asOf) {
        var date = new Date(pricing.asOf);
        if (Number.isFinite(date.getTime())) {
          sourceTitle = tmDTr("source", pricing.source === "builtin" ? tmDTr("fallback") : "models.dev",
            new Intl.DateTimeFormat(locale(), { year: "numeric", month: "short", day: "numeric", timeZone: "UTC" }).format(date));
          if (pricing.url) sourceTitle += " · " + pricing.url;
        }
      }
      return sourceTitle;
    }

    // tmDPriceNote appends the estimate explanation with its pricing source chip.
    function tmDPriceNote(parent, pricing) {
      var note = parent.appendChild(el("p", "d-price-note", tmDTr("explanation")));
      note.appendChild(el("span", "d-price-source", pricing && pricing.source === "builtin" ? tmDTr("fallback") :
        pricing && pricing.source === "models.dev" ? "models.dev" : tmDTr("unavailable"))).title = tmDSourceTitle(pricing);
      return note;
    }

    // tmViewDTable mounts the checkboxes in spec.checks and the table in
    // spec.host. spec.state ({ sortKey, descending, showZero, expanded }) is
    // the caller's, so sorting and expansion outlive a redraw; spec.defs is
    // the harness roster; spec.onLayout runs after a local control changes
    // the table's size. paint(rows, totals, footLabel) takes rows of
    // { def, window: { totals, models } }.
    function tmViewDTable(spec) {
      var state = spec.state, expanded = state.expanded, defs = spec.defs, pricing = spec.pricing;
      var sourceTitle = tmDSourceTitle(pricing);
      var columns = TM_D_COLUMNS;
      function layout() { if (spec.onLayout) spec.onLayout(); }
      function compare(a, b) {
        if (state.sortKey === "pricedUSD") {
          var availableA = a.pricedTokens > 0, availableB = b.pricedTokens > 0;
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
        headers.set(col[0], { th: th, text: btn.appendChild(el("span")), label: col[0] === "pricedUSD" ? tmDTr("estimate") + " ($)" : t(col[1]) });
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
        var text = priceText(subtotal, false);
        patchText(node, text);
        // Hosts may tint priced values; the placeholder stays neutral.
        node.classList.toggle("d-price-none", text === "—");
        node.title = sourceTitle + " · " + tmDTr("estimate") + ": " + priceText(subtotal, true);
      }
      function patchCoverage(node, subtotal) {
        var available = priceAvailable(subtotal);
        patchText(node, coverageText(subtotal));
        node.title = available ? tmDTr("covered", tmExactTitle(subtotal.pricedTokens), tmExactTitle(subtotal.unpricedTokens)) : tmDTr("unavailable");
        if (available && subtotal.unmatchedModelRows) {
          node.appendChild(el("span", "d-price-unmatched", tmDTr("unmatched", tmExactTitle(subtotal.unmatchedModelRows))));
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
            if (!zero || state.showZero) desired.push(line.node);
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
          var layoutEl = row.share.appendChild(el("div", "up-tv-d-share-layout"));
          row.shareText = layoutEl.appendChild(el("span", "up-tv-d-share-text"));
          // Barless detail and total rows retain the same track slot.
          var meter = layoutEl.appendChild(el("div", "up-tv-d-share" + (harness ? "" : " is-reserved")));
          meter.setAttribute("aria-hidden", "true");
          if (harness) row.shareFill = meter.appendChild(el("i"));
          row.hit = row.node.appendChild(el("td"));
          row.cells = Array.from(row.node.children).slice(1, columns.length + 2);
        }
        columns.forEach(function (col, index) {
          var cell = row.cells[index];
          if (col[0] === "pricedUSD") patchPrice(cell, subtotal);
          else { patchText(cell, formatMatrixTokens(tmDValue(subtotal, col[0]))); cell.title = tmExactTitle(tmDValue(subtotal, col[0])); }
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
      var footerLabel = foot.appendChild(el("td"));
      var footer = { node: foot };
      paintSort();
      paintCheckbox();
      return {
        paint: function (nextRows, nextTotals, footLabel) {
          rows = nextRows;
          totals = nextTotals;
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

    // Telemetry: rolling-window totals with sortable per-model detail.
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
        sparkTitle.textContent = tmDTr("trend", formatMatrixTokens(weekTotal));
        sparkTitle.title = tmExactTitle(weekTotal);

        tmDPriceNote(pinTarget, payload.pricing);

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
        var table = tmViewDTable({ host: host, checks: toolbar, defs: roster.map(function (row) { return row.def; }),
          pricing: payload.pricing, state: state, onLayout: function () { place(); } });
        var stats = [];
        for (var i = 0; i < 6; i++) {
          var stat = kpis.appendChild(el("div", "up-tv-d-stat"));
          stats.push({ label: stat.appendChild(el("span", "dim")), value: stat.appendChild(el("b")) });
        }
        function patchText(node, text) { if (node.textContent !== text) node.textContent = text; }
        function paintRange() {
          var totals = tmBlankTotals();
          var rows = roster.map(function (row) {
            var current = tmRolling(row.usage, range);
            tmAddTotals(totals, current.totals);
            return { def: row.def, window: current };
          });
          rangeButtons.forEach(function (button, key) { button.setAttribute("aria-pressed", String(key === range)); });
          var active = rows.filter(function (row) { return tmSumTotals(row.window.totals); }).length;
          var items = [
            [tmDTr("rangeTotal", range.toUpperCase()), formatMatrixTokens(tmSumTotals(totals))],
            [tmDTr("cacheHit"), tmPercent(tmCacheHitPercent(totals), 1)],
            [tmDTr("turns"), tmExactTitle(totals.turns)],
            [tmDTr("active"), active + " / " + roster.length],
            [tmDTr("estimate") + " ($)", table.priceText(totals, false)],
            [tmDTr("coverage"), table.coverageText(totals)]
          ];
          items.forEach(function (item, index) {
            patchText(stats[index].label, item[0]);
            patchText(stats[index].value, item[1]);
          });
          stats[0].value.title = tmExactTitle(tmSumTotals(totals));
          stats[4].value.className = "d-price-value";
          table.patchPrice(stats[4].value, totals);
          stats[5].value.className = "d-price-coverage";
          table.patchCoverage(stats[5].value, totals);
          table.paint(rows, totals, t("tmTotalRow") + " · " + range.toUpperCase());
        }
        paintRange();
      };
    })());
