    // Telemetry: rolling-window totals with sortable per-model detail.
    registerTokenView("telemetry", "modeTelemetry", (function () {
      var range = "7d", sortKey = "total", descending = true, showZero = true;
      var expanded = new Set(TM_HARNESSES.map(function (def) { return def.id; }));
      var copy = {
        rangeTotal: "js.usage.tm_d_range_total", cacheHit: "js.usage.tm_d_cache_hit",
        turns: "js.usage.tm_d_turns", active: "js.usage.tm_d_active",
        trend: "js.usage.tm_d_trend", models: "js.usage.tm_d_models",
        showZero: "js.usage.tm_d_show_zero", share: "js.usage.tm_d_share",
        zero: "js.usage.tm_d_zero", harness: "js.usage.tm_harness"
      };
      var columns = [
        ["input", "tmColInput", "tm-in"], ["output", "tmColOutput", "tm-out"],
        ["cacheRead", "tmColCacheRead", "tm-cr"], ["cacheWrite", "tmColCacheWrite", "tm-cw"],
        ["total", "tmColTotal"]
      ];
      function tr(key, ...args) { return window.wsT(copy[key], ...args); }
      function value(totals, key) { return key === "total" ? tmSumTotals(totals) : totals[key]; }
      function compare(a, b) {
        return (value(a, sortKey) - value(b, sortKey)) * (descending ? -1 : 1);
      }

      return function drawTelemetry(host, payload, now) {
        var roster = tmRoster(payload);
        var ribbon = host.appendChild(el("section", "up-tv-d-ribbon"));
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

        var toolbar = host.appendChild(el("div", "up-tv-d-toolbar"));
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
          headers.set(col[0], { th: th, text: btn.appendChild(el("span")), label: t(col[1]) });
        });
        head.appendChild(el("th", "", tr("share")));
        head.appendChild(el("th", "", tr("cacheHit")));
        var body = table.appendChild(el("tbody"));
        var foot = table.appendChild(el("tfoot")).appendChild(el("tr"));
        var totals, rows, updateModels;

        function paintSort() {
          headers.forEach(function (header, key) {
            var isSorted = key === sortKey;
            header.th.setAttribute("aria-sort", isSorted ? (descending ? "descending" : "ascending") : "none");
            header.text.textContent = header.label + (isSorted ? (descending ? " ↓" : " ↑") : "");
          });
        }
        function paintCheckbox() {
          modelCheck.checked = expanded.size === roster.length;
          modelCheck.indeterminate = expanded.size > 0 && !modelCheck.checked;
        }
        function addValues(trEl, subtotal) {
          columns.forEach(function (col) { trEl.appendChild(tmNumber("td", "", value(subtotal, col[0]))); });
        }
        function shareOf(subtotal) {
          return tmSumTotals(totals) ? tmSumTotals(subtotal) / tmSumTotals(totals) * 100 : 0;
        }
        function paintRows() {
          body.textContent = "";
          updateModels = new Map();
          rows.slice().sort(function (a, b) { return compare(a.window.totals, b.window.totals); }).forEach(function (row) {
            var subtotal = row.window.totals;
            var zero = !tmSumTotals(subtotal);
            if (zero && !showZero) return;
            var trEl = body.appendChild(el("tr", "up-tv-d-row" + (zero ? " is-zero" : "")));
            trEl.setAttribute("data-harness", row.def.id);
            var name = trEl.appendChild(el("td"));
            var models = row.window.models;
            function toggle() {
              if (expanded.has(row.def.id)) expanded.delete(row.def.id);
              else expanded.add(row.def.id);
              showModels(expanded.has(row.def.id));
              paintCheckbox();
              place();
            }
            var label = models.length ? tmButton("up-tv-harness", "", function (event) { event.stopPropagation(); toggle(); }) :
              el("span", "up-tv-harness");
            if (models.length) label.appendChild(el("span", "up-tv-chevron", "›")).setAttribute("aria-hidden", "true");
            label.appendChild(tmBadge(row.def));
            label.appendChild(el("span", "up-tv-harness-name", row.def.label));
            name.appendChild(label);
            name.appendChild(el("span", "up-tv-d-row-meta dim", zero ? tr("zero") : t("tmTurns", tmExactTitle(subtotal.turns))));
            if (models.length) trEl.addEventListener("click", toggle);
            addValues(trEl, subtotal);
            var share = shareOf(subtotal);
            var shareCell = trEl.appendChild(el("td"));
            var meter = shareCell.appendChild(el("div", "up-tv-d-share"));
            var fill = meter.appendChild(el("i"));
            fill.style.width = share + "%";
            fill.style.background = row.def.color;
            shareCell.appendChild(el("span", "", tmPercent(share, 1)));
            trEl.appendChild(el("td", "", tmPercent(tmCacheHitPercent(subtotal), 1)));
            if (!models.length) return;
            var modelRows = models.slice().sort(compare).map(function (model) {
              var line = body.appendChild(el("tr", "up-tv-d-model"));
              line.setAttribute("data-harness", row.def.id);
              line.appendChild(el("td", "", "↳ " + werkPrettyModel(model.model))).title = model.model;
              addValues(line, model);
              line.appendChild(el("td", "", tmPercent(shareOf(model), 1)));
              line.appendChild(el("td", "", tmPercent(tmCacheHitPercent(model), 1)));
              return line;
            });
            function showModels(on) {
              label.setAttribute("aria-expanded", String(on));
              modelRows.forEach(function (model) { model.hidden = !on; });
            }
            updateModels.set(row.def.id, showModels);
            showModels(expanded.has(row.def.id));
          });
        }
        function paintRange() {
          totals = tmBlankTotals();
          rows = roster.map(function (row) {
            var current = tmRolling(row.usage, range);
            tmAddTotals(totals, current.totals);
            return { def: row.def, window: current };
          });
          rangeButtons.forEach(function (button, key) { button.setAttribute("aria-pressed", String(key === range)); });
          kpis.textContent = "";
          var active = rows.filter(function (row) { return tmSumTotals(row.window.totals); }).length;
          [
            [tr("rangeTotal", range.toUpperCase()), tmNumber("b", "", tmSumTotals(totals))],
            [tr("cacheHit"), el("b", "", tmPercent(tmCacheHitPercent(totals), 1))],
            [tr("turns"), el("b", "", tmExactTitle(totals.turns))],
            [tr("active"), el("b", "", active + " / " + roster.length)]
          ].forEach(function (item) {
            var stat = kpis.appendChild(el("div", "up-tv-d-stat"));
            stat.appendChild(el("span", "dim", item[0]));
            stat.appendChild(item[1]);
          });
          paintRows();
          foot.textContent = "";
          foot.appendChild(el("td", "", t("tmTotalRow") + " · " + range.toUpperCase()));
          addValues(foot, totals);
          foot.appendChild(el("td", "", tmPercent(tmSumTotals(totals) ? 100 : 0, 1)));
          foot.appendChild(el("td", "", tmPercent(tmCacheHitPercent(totals), 1)));
        }
        paintSort();
        paintCheckbox();
        paintRange();
      };
    })());
