    // Heatmap: display UTC bucket starts in the browser's local calendar.
    registerTokenView("heatmap", "modeHeatmap", (function () {
      var harness = "", model = "", metric = "total", pinned = null;
      var copy = {
        all: "js.usage.tm_c_all", total: "js.usage.tm_c_total", output: "js.usage.tm_c_output",
        read: "js.usage.tm_col_cache_read", low: "js.usage.tm_c_low", high: "js.usage.tm_c_high",
        noData: "js.usage.tm_c_no_data", selected: "js.usage.tm_c_selected",
        summary: "js.usage.tm_c_summary", peak: "js.usage.tm_c_peak",
        savings: "js.usage.tm_c_savings", rolling: "js.usage.tm_c_rolling",
        weekly: "js.usage.tm_c_weekly", noModel: "js.usage.tm_c_no_model",
        models: "js.usage.tm_c_models", clear: "js.usage.tm_c_clear", usd: "js.usage.tm_c_usd",
        unpriced: "js.usage.tm_c_unpriced", partial: "js.usage.tm_c_partial", error: "js.usage.tm_c_error"
      };
      var metrics = [["total", "total"], ["output", "output"], ["cacheRead", "read"], ["pricedUSD", "usd"]];
      function tr(key, ...args) { return window.wsT(copy[key], ...args); }
      function amount(t) { return metric === "total" ? tmSumTotals(t) : t[metric]; }

      function modelsFor(roster) {
        var choices = new Set();
        roster.forEach(function (row) {
          if (harness && harness !== row.def.id) return;
          (tmRolling(row.usage, "35d").models || []).forEach(function (item) {
            if (item.model && item.model.trim()) choices.add(item.model);
          });
        });
        return Array.from(choices).sort();
      }

      // Search the raw identifiers case-insensitively, ranking literal hits
      // ahead of subsequences. Only committing an option changes the query.
      function matches(choices, draft) {
        var needle = draft.toLowerCase().replace(/\s/g, "");
        if (!needle) return [""].concat(choices);
        var prefix = [], contains = [], fuzzy = [];
        choices.forEach(function (name) {
          var text = name.toLowerCase().replace(/\s/g, "");
          if (name === draft) prefix.unshift(name);
          else if (text.startsWith(needle)) prefix.push(name);
          else if (text.includes(needle)) contains.push(name);
          else {
            var i = 0;
            for (var j = 0; j < text.length; j++) {
              if (text[j] === needle[i]) i++;
              if (i === needle.length) { fuzzy.push(name); break; }
            }
          }
        });
        return prefix.concat(contains, fuzzy);
      }

      function modelPicker(parent, roster, onCommit) {
        var choices = modelsFor(roster), options = [], active = -1;
        var box = parent.appendChild(el("div", "up-tv-c-picker"));
        var input = box.appendChild(el("input", "up-tv-c-model"));
        var clear = box.appendChild(tmButton("up-tv-c-clear", "×", function () { commit(""); }));
        var menu = box.appendChild(el("div", "up-tv-c-menu"));
        var id = "up-tv-c-models-" + (++chartSerial);
        input.type = "text";
        input.autocomplete = "off";
        input.spellcheck = false;
        input.setAttribute("role", "combobox");
        input.setAttribute("aria-label", t("tmColModel"));
        input.setAttribute("aria-autocomplete", "list");
        input.setAttribute("aria-controls", id);
        menu.setAttribute("id", id);
        menu.setAttribute("role", "listbox");
        menu.setAttribute("aria-label", t("tmColModel"));
        clear.title = tr("clear");
        clear.setAttribute("aria-label", clear.title);

        function sync() {
          clear.hidden = !model;
          input.placeholder = model || tr("models");
          input.title = model || tr("models");
          if (menu.hidden) input.value = model;
        }
        function close() {
          menu.hidden = true;
          menu.textContent = "";
          options = [];
          active = -1;
          input.setAttribute("aria-expanded", "false");
          input.removeAttribute("aria-activedescendant");
          sync();
        }
        function commit(value) {
          var changed = model !== value;
          model = value;
          input.focus();
          close();
          if (changed) onCommit();
        }
        function highlight(index, scroll) {
          if (active >= 0) toggleCls(menu.children[active], "is-active", false);
          active = index;
          if (active < 0) {
            input.removeAttribute("aria-activedescendant");
            return;
          }
          var node = menu.children[active];
          toggleCls(node, "is-active", true);
          input.setAttribute("aria-activedescendant", id + "-" + active);
          if (scroll) node.scrollIntoView({ block: "nearest" });
        }
        function search() {
          options = matches(choices, input.value);
          active = -1;
          menu.textContent = "";
          options.forEach(function (name, index) {
            var item = menu.appendChild(el("div", "up-tv-c-option", name || tr("models")));
            item.setAttribute("id", id + "-" + index);
            item.setAttribute("role", "option");
            item.setAttribute("data-model", name);
            item.setAttribute("aria-selected", String(name === model));
            item.addEventListener("click", function () { commit(name); });
          });
          if (!options.length) menu.appendChild(el("div", "up-tv-c-no-match dim", tr("noModel")));
          menu.hidden = false;
          input.setAttribute("aria-expanded", "true");
          highlight(input.value && options.length ? 0 : -1, false);
        }
        function open() {
          if (!menu.hidden) return;
          input.value = "";
          search();
        }
        function escape() {
          if (menu.hidden) return false;
          close();
          return true;
        }
        close();
        input.addEventListener("focus", open);
        input.addEventListener("click", open);
        input.addEventListener("input", search);
        input.addEventListener("blur", close);
        // The text input owns focus through option and clear-button clicks.
        menu.addEventListener("mousedown", function (e) { e.preventDefault(); });
        clear.addEventListener("mousedown", function (e) { e.preventDefault(); });
        input.addEventListener("keydown", function (e) {
          if (e.isComposing) return;
          if (e.key === "Escape") {
            if (!escape()) return;
          } else if (e.key === "ArrowDown" || e.key === "ArrowUp") {
            open();
            var size = options.length;
            if (size) highlight(e.key === "ArrowDown" ? (active + 1) % size : active <= 0 ? size - 1 : active - 1, true);
          } else if (e.key === "Enter" && !menu.hidden) {
            if (active >= 0) commit(options[active]);
            else if (!input.value) commit("");
          } else return;
          e.preventDefault();
          e.stopPropagation();
        });
        return {
          escape: escape, sync: sync,
          refresh: function (next) {
            choices = modelsFor(next);
            // Leave the active option, draft and IME composition undisturbed
            // until the next edit or open.
          }
        };
      }

      function priceState(totals, pricing) {
        if (!pricing || !Number.isFinite(totals.pricedUSD) || totals.pricedUSD < 0 ||
            !Number.isFinite(totals.pricedTokens) || !Number.isFinite(totals.unpricedTokens) ||
            totals.pricedTokens + totals.unpricedTokens !== tmSumTotals(totals)) return "unavailable";
        if (!totals.unpricedTokens) return "full";
        return totals.pricedTokens ? "partial" : "unpriced";
      }

      function validProjection(result) {
        if (!result || !result.pricing || !result.harnesses || Array.isArray(result.harnesses) ||
            typeof result.harnesses !== "object" || !Number.isSafeInteger(result.hourlyStart) ||
            result.bucketMs !== 3600000 || result.hourlyCount !== 840) return false;
        return Object.values(result.harnesses).every(function (row) {
          return row && Array.isArray(row.hourly) && row.hourly.length <= result.hourlyCount &&
            row.hourly.every(function (entry, i) {
              return entry && Number.isInteger(entry.offset) && entry.offset >= 0 && entry.offset < result.hourlyCount &&
                (!i || row.hourly[i - 1].offset < entry.offset) && priceState(entry, result.pricing) !== "unavailable";
            }) && ["3h", "7d"].every(function (key) {
              var slice = row.rolling && row.rolling[key];
              return slice && slice.totals && priceState(slice.totals, result.pricing) !== "unavailable";
            });
        });
      }

      return function drawHeatmap(host, payload, now, pinnedSlot) {
        var roster = tmRoster(payload), projection = null, request = null, disposed = false;
        var days, pinnedDay, current;
        var longDate = new Intl.DateTimeFormat(locale(), { month: "long", day: "numeric", weekday: "short" });
        var shortDate = new Intl.DateTimeFormat(locale(), { month: "numeric", day: "numeric" });
        var hourFormat = new Intl.NumberFormat(locale(), { minimumIntegerDigits: 2 });
        function hourText(hour) { return hourFormat.format(hour) + ":00"; }
        function totalsAt(day, hour) {
          var cell = days[day].cells[hour];
          if (!cell) return null;
          return harness ? cell.harnesses[harness] || emptyTokenTotals : cell.totals;
        }

        // Use the same USD precision as Telemetry. Known free and covered
        // zero hours have a real $0 value. No price is a separate state.
        function currency(digits) {
          return new Intl.NumberFormat(locale(), { style: "currency", currency: "USD",
            currencyDisplay: "narrowSymbol", maximumFractionDigits: digits });
        }
        var usd = currency(2), exactUSD = currency(12);
        function priceText(totals, state) {
          if (state === "unavailable" || state === "unpriced") return "USD —";
          var value = totals.pricedUSD;
          return value > 0 && value < 0.01 ? "<" + usd.format(0.01) : usd.format(value);
        }
        function coverage(totals, state) {
          if (state === "unavailable") return tmDTr("unavailable");
          return tmDTr("covered", tmExactTitle(totals.pricedTokens), tmExactTitle(totals.unpricedTokens));
        }
        function priceLabel(totals, state) {
          var label = priceText(totals, state);
          if (state === "partial" || state === "unpriced") label += " · " + tr(state);
          return label;
        }
        function paintPrice(node, totals, pricing) {
          var state = priceState(totals, pricing);
          node.setAttribute("data-state", state);
          node.textContent = priceLabel(totals, state);
          var estimate = state === "full" || state === "partial" ? exactUSD.format(totals.pricedUSD) : "USD —";
          node.title = tmDTr("estimate") + " " + estimate + " · " + coverage(totals, state);
        }

        var pinTarget = pinnedSlot || host;
        if (pinnedSlot) {
          pinnedSlot.hidden = false;
          if (pinnedSlot !== host) pinnedSlot.textContent = "";
        }
        var head = pinTarget.appendChild(el("div", "up-tv-c-toolbar"));
        var filters = head.appendChild(el("div", "up-tv-c-filters"));
        var select = filters.appendChild(el("select", "up-tv-c-harness"));
        select.setAttribute("aria-label", tmDTr("harness"));
        select.appendChild(el("option", "", tr("all"))).value = "";
        roster.forEach(function (row) {
          select.appendChild(el("option", "", row.def.label)).value = row.def.id;
        });
        select.value = harness;
        select.addEventListener("change", function () { chooseHarness(select.value); });
        var picker = modelPicker(filters, roster, function () {
          projection = null;
          load();
        });
        var controls = head.appendChild(el("div", "up-tv-controls"));
        var metricButtons = new Map();
        metrics.forEach(function (item) {
          var button = tmButton("up-tv-control", tr(item[1]), function () {
            if (metric === item[0]) return;
            metric = item[0];
            if (metric === "pricedUSD") load();
            else updateGrid();
          });
          if (item[0] === "pricedUSD") button.title = tmDTr("explanation");
          button.setAttribute("data-metric", item[0]);
          metricButtons.set(item[0], controls.appendChild(button));
        });
        var scale = controls.appendChild(el("div", "up-tv-c-scale dim", tr("low")));
        [0, 24, 48, 76, 100].forEach(function (step) {
          setVar(scale.appendChild(el("i", "up-tv-c-swatch" + (step === 100 ? " is-peak" : ""))), "--up-tv-level", step + "%");
        });
        scale.appendChild(el("span", "", tr("high")));

        var status = pinTarget.appendChild(el("div", "up-tv-c-status"));
        status.setAttribute("role", "status");

        var panel = host.appendChild(el("section", "up-tv-panel up-tv-c-panel"));
        var stage = panel.appendChild(el("div", "up-tv-c-stage"));
        var grid = stage.appendChild(el("div", "up-tv-c-grid"));
        var axis = grid.appendChild(el("div", "up-tv-c-axis dim"));
        axis.appendChild(el("span"));
        for (var hour = 0; hour < 24; hour++) axis.appendChild(el("span", "", hour % 6 === 0 ? hourText(hour) : ""));
        var columns = [], markers = [], cells = [];
        for (var index = 0; index < 35; index++) makeDay(index);
        function makeDay(index) {
          var column = grid.appendChild(el("div", "up-tv-c-day"));
          columns.push(column);
          var marker = tmButton("up-tv-c-date", "", function () { pinDay(index); });
          if (index % 5 === 0 || index === 34) marker.appendChild(el("span", "up-tv-c-date-label"));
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
        }
        var tip = stage.appendChild(el("div", "up-w-tip up-tv-c-tip"));
        tip.hidden = true;
        var strip = panel.appendChild(el("div", "up-tv-c-pin"));
        var pinLabel = strip.appendChild(el("strong"));
        var pinStats = strip.appendChild(el("span", "up-tv-c-pin-stats up-tv-c-tokens"));
        var pinPrice = strip.appendChild(el("span", "up-tv-c-price"));
        var pinPeak = strip.appendChild(el("span", "up-tv-c-peak dim"));

        var cards = host.appendChild(el("div", "up-tv-c-cards"));
        var cardNodes = new Map();
        roster.forEach(function (row) {
          var id = row.def.id;
          var card = cards.appendChild(tmButton("up-tv-c-card", "", function () { chooseHarness(harness === id ? "" : id); }));
          card.setAttribute("data-harness", id);
          var heading = card.appendChild(el("span", "up-tv-c-card-head"));
          var name = heading.appendChild(el("span", "up-tv-c-card-name"));
          name.appendChild(tmBadge(row.def));
          name.appendChild(el("strong", "", row.def.label));
          var pill = heading.appendChild(el("span", "up-tv-pill"));
          var numbers = card.appendChild(el("span", "up-tv-c-numbers"));
          var blocks = ["3h", "7d"].map(function (range) {
            var item = numbers.appendChild(el("span"));
            item.setAttribute("data-range", range);
            item.appendChild(el("span", "dim", tr(range === "3h" ? "rolling" : "weekly")));
            return { range: range, tokens: item.appendChild(el("b", "up-tv-c-tokens")),
              price: item.appendChild(el("span", "up-tv-c-price")) };
          });
          var stack = card.appendChild(el("span", "up-tv-c-stack"));
          var foot = card.appendChild(el("span", "up-tv-c-card-foot dim"));
          cardNodes.set(id, { card: card, pill: pill, blocks: blocks, stack: stack,
            topModel: foot.appendChild(el("span")), turns: foot.appendChild(el("span")) });
        });

        function paintCards() {
          var source = projection || payload;
          tmRoster(source).forEach(function (row) {
            var nodes = cardNodes.get(row.def.id);
            var week = tmRolling(row.usage, "7d");
            var hit = tmCacheHitPercent(week.totals);
            var used = projection ? row.usage.hourly && row.usage.hourly.length : tmSumTotals(tmRolling(row.usage, "35d").totals);
            toggleCls(nodes.card, "is-zero", !used);
            toggleCls(nodes.pill, "is-positive", hit !== null);
            nodes.pill.textContent = tr("savings", tmPercent(hit, 0));
            nodes.blocks.forEach(function (block) {
              var totals = tmRolling(row.usage, block.range).totals;
              block.tokens.textContent = formatMatrixTokens(tmSumTotals(totals));
              block.tokens.title = tmExactTitle(tmSumTotals(totals));
              paintPrice(block.price, totals, source.pricing);
            });
            nodes.stack.textContent = "";
            nodes.stack.appendChild(tmComposition(week.totals));
            nodes.topModel.textContent = week.models && week.models.length ? werkPrettyModel(week.models[0].model) : tr("noModel");
            nodes.turns.textContent = t("tmTurns", tmExactTitle(week.totals.turns));
          });
        }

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
            if (totals) {
              var state = priceState(totals, projection && projection.pricing);
              rows.push({ l: tmDTr("estimate"), v: priceLabel(totals, state) });
              if (state !== "unavailable" && tmSumTotals(totals)) {
                rows.push({ l: tmDTr("coverage"), v: tmPercent(Math.floor(totals.pricedTokens / tmSumTotals(totals) * 1000) / 10, 1) });
              }
            }
            var foot = totals ? tmExactTitle(tmSumTotals(totals)) + " · " + t("tmTurns", tmExactTitle(totals.turns)) : tr("noData");
            if (totals && tmSumTotals(totals)) foot += " · " + coverage(totals, state);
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
          paintPrice(pinPrice, sum, projection && projection.pricing);
          var cost = metric === "pricedUSD";
          var peak = peakHour === null ? null : totalsAt(pinnedDay, peakHour);
          pinPeak.textContent = !peak ? "" : tr("peak", hourText(peakHour), cost ?
            priceLabel(peak, priceState(peak, projection.pricing)) : formatMatrixTokens(peakValue));
          pinPeak.title = !peak ? "" : cost ? exactUSD.format(peakValue) : tmExactTitle(peakValue);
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
          harness = id;
          select.value = id;
          picker.escape();
          picker.refresh(roster);
          updateGrid();
        }

        function rebuild() {
          days = tmLocalGrid(projection || payload, now, 35);
          current = new Date(now);
          pinnedDay = days.findIndex(function (day) { return day.date.getTime() === pinned; });
          if (pinnedDay < 0) pinnedDay = days.length - 1;
          markers.forEach(function (marker, index) {
            var date = days[index].date;
            marker.title = longDate.format(date);
            marker.setAttribute("aria-label", marker.title);
            if (marker.firstChild) marker.firstChild.textContent = shortDate.format(date);
            markColumn(index, index === pinnedDay);
          });
          paintCards();
          updateGrid();
        }
        function updateGrid() {
          hideTip();
          var cost = metric === "pricedUSD";
          var waiting = !projection && (model !== "" || cost);
          panel.hidden = cards.hidden = waiting;
          cardNodes.forEach(function (nodes, id) { nodes.card.setAttribute("aria-pressed", String(id === harness)); });
          metricButtons.forEach(function (btn, key) { btn.setAttribute("aria-pressed", String(key === metric)); });
          cards.setAttribute("data-primary", cost ? "usd" : "tokens");
          strip.setAttribute("data-primary", cost ? "usd" : "tokens");
          if (waiting) return;
          var max = 0;
          days.forEach(function (day, index) {
            day.cells.forEach(function (_, hour) {
              var totals = totalsAt(index, hour);
              if (totals) max = Math.max(max, amount(totals));
            });
          });
          cells.forEach(function (column, day) {
            var today = days[day].date.toDateString() === current.toDateString();
            column.forEach(function (cell, hour) {
              var totals = totalsAt(day, hour);
              var value = totals ? amount(totals) : null;
              var isCurrent = today && hour === current.getHours();
              if (isCurrent) cell.setAttribute("data-current", "true");
              else if (getAttr(cell, "data-current")) cell.removeAttribute("data-current");
              if (isCurrent && value === null) value = 0;
              var state = value === null ? "uncovered" : value === 0 ? "zero" : "used";
              if (cost && totals && totals.unpricedTokens) state = totals.pricedTokens ? "partial" : "unpriced";
              if (getAttr(cell, "data-state") !== state) cell.setAttribute("data-state", state);
              var intensity = value > 0 ? Math.max(16, Math.round(Math.sqrt(value / max) * 100)) : 0;
              toggleCls(cell, "is-peak", intensity >= 95);
              setVar(cell, "--up-tv-level", intensity + "%");
            });
          });
          paintPin();
        }

        function showStatus(state) {
          host.setAttribute("aria-busy", String(state === "loading"));
          status.setAttribute("data-state", state);
          status.hidden = state === "ready";
          status.textContent = state === "loading" ? tmDTr("loading") : state === "error" ? tr("error") : "";
        }
        function load(refresh) {
          if (disposed) return;
          if (request) request.abort();
          var controller = new window.AbortController();
          request = controller;
          if (!refresh) {
            showStatus("loading");
            if (projection || model) updateGrid();
            else rebuild();
          }
          var query = model ? "?model=" + encodeURIComponent(model).replace(/\(/g, "%28").replace(/\)/g, "%29") : "";
          window.fetch("/rail/usage/heatmap" + query, {
            credentials: "same-origin", cache: "no-store", signal: controller.signal
          }).then(function (response) {
            if (request !== controller) return;
            if (!response.ok) throw new Error("heatmap unavailable");
            return response.json();
          }).then(function (result) {
            if (request !== controller) return;
            if (!validProjection(result)) throw new Error("invalid heatmap");
            projection = result;
            rebuild();
            showStatus("ready");
            request = null;
          }).catch(function () {
            if (request !== controller) return;
            request = null;
            // A legacy server still supplies usable history. Never put its
            // all-model token values under a model or cost selection.
            projection = null;
            model = "";
            if (metric === "pricedUSD") metric = "total";
            picker.sync();
            showStatus("error");
            rebuild();
          });
        }
        function cleanup() {
          disposed = true;
          if (request) request.abort();
          request = null;
          host.removeAttribute("aria-busy");
          hideTip();
        }
        cleanup.back = picker.escape;
        cleanup.refresh = function (next, clock) {
          var changed = payload !== next;
          var hourChanged = Math.floor(clock / 3600000) !== Math.floor(now / 3600000);
          now = clock;
          if (changed) {
            payload = next;
            roster = tmRoster(payload);
            picker.refresh(roster);
            // Reuse an in-flight request for this selection unless its
            // coverage belongs to the previous UTC hour.
            if (!request || hourChanged) load(true);
          }
          if ((changed && !projection && !model) || (hourChanged && (projection || !model))) rebuild();
        };
        load();
        return cleanup;
      };
    })());
