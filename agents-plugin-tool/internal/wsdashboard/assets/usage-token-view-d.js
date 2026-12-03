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
