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
