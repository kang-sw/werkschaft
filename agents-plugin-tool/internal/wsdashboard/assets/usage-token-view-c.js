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
        var current = new Date(now);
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
              var isCurrent = days[day].date.toDateString() === current.toDateString() && hour === current.getHours();
              if (isCurrent) cell.setAttribute("data-current", "true");
              else cell.removeAttribute("data-current");
              if (isCurrent && value === null) value = 0;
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
