    // Matrix: rolling totals and reset-aligned weekly detail.
    registerTokenView("matrix", "modeMatrix", (function () {
      var expanded = new Set(), autoExpanded = false;
      var copy = {
        cumulative: "js.usage.tm_a_cumulative", hit: "js.usage.tm_a_hit",
        pace: "js.usage.tm_a_pace", top: "js.usage.tm_a_top",
        breakdown: "js.usage.tm_a_breakdown", paceDelta: "js.usage.tm_a_pace_delta",
        perHour: "js.usage.tm_a_per_hour", share: "js.usage.tm_a_share",
        title: "js.usage.tm_a_title", hint: "js.usage.tm_a_hint",
        harness: "js.usage.tm_harness", rollingWeek: "js.usage.tm_a_rolling_week",
        composition: "js.usage.tm_a_composition", trend: "js.usage.tm_a_trend"
      };
      function tr(key, ...args) { return window.wsT(copy[key], ...args); }

      function addCard(strip, label, value, subtitle, note, positive) {
        var card = el("div", "up-tv-a-kpi");
        var head = el("div", "up-tv-kpi-label", label);
        if (note) head.appendChild(el("span", "up-tv-pill" + (positive ? " is-positive" : ""), note));
        card.appendChild(head);
        card.appendChild(value);
        if (subtitle) card.appendChild(el("div", "up-tv-kpi-sub dim", subtitle));
        strip.appendChild(card);
        return card;
      }

      function kpis(roster, totals) {
        var strip = el("div", "up-tv-a-kpis");
        var all = totals["35d"];
        var recent = totals["3h"];
        var hit = tmCacheHitPercent(all);
        var pace = tmSumTotals(recent) / 3;
        var baseline = tmSumTotals(totals["24h"]) / 24;
        var delta = baseline ? Math.round((pace / baseline - 1) * 100) : 0;
        var top = roster.reduce(function (best, row) {
          var total = tmSumTotals(tmRolling(row.usage, "7d").totals);
          return total > best.total ? { def: row.def, total: total } : best;
        }, { def: null, total: 0 });
        addCard(strip, tr("cumulative"), tmNumber("div", "up-tv-kpi-value", tmSumTotals(all)),
          tr("breakdown", formatMatrixTokens(all.input), formatMatrixTokens(all.output), formatMatrixTokens(all.cacheRead + all.cacheWrite)));
        var hitCard = addCard(strip, tr("hit"), el("div", "up-tv-kpi-value", tmPercent(hit, 1)), "",
          t("tmColCacheRead") + " " + formatMatrixTokens(all.cacheRead), hit !== null);
        var meter = el("div", "up-tv-meter");
        var fill = el("i");
        fill.style.width = (hit || 0) + "%";
        meter.appendChild(fill);
        hitCard.appendChild(meter);
        addCard(strip, tr("pace"), tmNumber("div", "up-tv-kpi-value", tmSumTotals(recent)),
          tr("perHour", formatMatrixTokens(pace)) + " · " + t("tmTurns", tmExactTitle(recent.turns)),
          tr("paceDelta", (delta >= 0 ? "+" : "") + tmPercent(delta, 0)), delta >= 0);
        var topValue = el("div", "up-tv-kpi-value");
        if (top.def) topValue.appendChild(tmBadge(top.def));
        topValue.appendChild(top.def ? tmNumber("span", "", top.total) : el("span", "", "—"));
        addCard(strip, tr("top"), topValue, top.def ? top.def.label + " · " + tr("share",
          tmPercent(top.total / tmSumTotals(totals["7d"]) * 100, 1)) : "");
        return strip;
      }

      function windowCell(range, totals, grand) {
        var td = el("td", range === "7d" ? "up-tv-a-week" : "");
        var total = tmSumTotals(totals);
        td.appendChild(total ? tmNumber("div", "up-tv-a-num", total) : el("div", "dim", "—"));
        if (total) {
          td.appendChild(el("div", "up-tv-a-sub dim", tmPercent(total / grand * 100, 0) +
            " · " + t("tmTurns", tmExactTitle(totals.turns))));
        }
        return td;
      }

      function detail(row, current) {
        var box = el("div", "up-tv-a-detail");
        if (!tmSumTotals(current.totals)) {
          box.appendChild(el("p", "dim", t("tmEmptyFilter")));
          return box;
        }
        var table = el("table", "up-tv-table up-tv-a-models");
        var head = table.appendChild(el("thead")).appendChild(el("tr"));
        head.appendChild(el("th", "", t("tmColModel") + " · 35D"));
        TM_STACK_KEYS.forEach(function (type) { head.appendChild(el("th", "", t(type.i18n))); });
        head.appendChild(el("th", "", t("tmColTotal")));
        var body = table.appendChild(el("tbody"));
        current.models.forEach(function (model) {
          var trEl = body.appendChild(el("tr"));
          var name = werkPrettyModel(model.model);
          trEl.appendChild(el("td", "", name)).title = model.model;
          TM_STACK_KEYS.forEach(function (type) { trEl.appendChild(tmNumber("td", "", model[type.key])); });
          trEl.appendChild(tmNumber("td", "", tmSumTotals(model)));
        });
        box.appendChild(table);
        var trend = box.appendChild(el("div", "up-tv-a-trend"));
        var heading = trend.appendChild(el("div", "up-tv-panel-head"));
        heading.appendChild(el("strong", "", tr("trend")));
        heading.appendChild(el("span", "up-tv-pill", t(row.usage.resetAnchor === "seven_day" ? "tmAnchorSevenDay" : "tmAnchorUtcWeek")));
        var weeks = row.usage.weeklyWindows || [];
        var max = Math.max(1, ...weeks.map(function (week) { return tmSumTotals(week.totals); }));
        var bars = trend.appendChild(el("div", "up-tv-a-bars"));
        var dateFormat = new Intl.DateTimeFormat(locale(), { month: "short", day: "numeric" });
        weeks.forEach(function (week) {
          var total = tmSumTotals(week.totals);
          var bar = bars.appendChild(el("div", "up-tv-a-bar"));
          var fill = bar.appendChild(el("i", week.current ? "is-on" : ""));
          fill.style.height = Math.max(3, total / max * 38) + "px";
          setVar(fill, "--up-tv-hue", row.def.color);
          fill.title = tmExactTitle(total);
          bar.appendChild(el("span", "dim", week.current ? t("tmWeekCurrent") : dateFormat.format(week.startMs)));
        });
        return box;
      }

      return function drawMatrix(host, payload, now, pinned) {
        var roster = tmRoster(payload);
        if (!autoExpanded) {
          var active = roster.map(function (row, idx) {
            return { id: row.def.id, total: tmSumTotals(tmRolling(row.usage, "35d").totals), idx: idx };
          }).filter(function (item) {
            return item.total > 0;
          });
          if (active.length) {
            active.sort(function (a, b) {
              return (b.total - a.total) || (a.idx - b.idx);
            });
            for (var i = 0; i < Math.min(2, active.length); i++) {
              expanded.add(active[i].id);
            }
            autoExpanded = true;
          }
        }
        var totals = {};
        TM_RANGES.forEach(function (range) {
          totals[range] = tmBlankTotals();
          roster.forEach(function (row) { tmAddTotals(totals[range], tmRolling(row.usage, range).totals); });
        });
        var pinTarget = pinned || host;
        if (pinned) {
          pinned.hidden = false;
          if (pinned !== host) pinned.textContent = "";
        }
        pinTarget.appendChild(kpis(roster, totals));
        var head = pinTarget.appendChild(el("div", "up-tv-panel-head"));
        var label = head.appendChild(el("div", "up-tv-panel-title"));
        label.appendChild(el("strong", "", tr("title")));
        label.appendChild(el("span", "dim", tr("hint")));
        var legend = head.appendChild(el("div", "up-tv-a-legend dim"));
        TM_STACK_KEYS.forEach(function (type) {
          var key = legend.appendChild(el("span"));
          key.appendChild(el("i")).style.background = "var(--" + type.color + ")";
          key.appendChild(el("span", "", t(type.i18n)));
        });
        var panel = host.appendChild(el("section", "up-tv-panel up-tv-table-wrap"));
        var table = panel.appendChild(el("table", "up-tv-table up-tv-a-table"));
        var headings = table.appendChild(el("thead")).appendChild(el("tr"));
        [tr("harness"), "3H", "24H", tr("rollingWeek"), "35D", tr("composition")].forEach(function (text, i) {
          headings.appendChild(el("th", i === 3 ? "up-tv-a-week" : i === 5 ? "up-tv-a-comp-col" : "", text));
        });
        var body = table.appendChild(el("tbody"));
        roster.forEach(function (row) {
          var current = tmRolling(row.usage, "35d");
          var total = tmSumTotals(current.totals);
          var trEl = body.appendChild(el("tr", "up-tv-a-row" + (total ? "" : " is-zero")));
          trEl.setAttribute("data-harness", row.def.id);
          var detailRow = el("tr", "up-tv-a-detail-row");
          detailRow.hidden = true;
          var detailCell = detailRow.appendChild(el("td", "up-tv-a-detail-cell"));
          detailCell.colSpan = 6;
          function showDetail(on) {
            detailCell.textContent = "";
            detailRow.hidden = !on;
            button.setAttribute("aria-expanded", String(on));
            if (on) detailCell.appendChild(detail(row, current));
          }
          function toggle() {
            autoExpanded = true;
            if (expanded.has(row.def.id)) expanded.delete(row.def.id);
            else expanded.add(row.def.id);
            showDetail(expanded.has(row.def.id));
            place();
          }
          var button = tmButton("up-tv-harness", "", function (e) { e.stopPropagation(); toggle(); });
          button.appendChild(el("span", "up-tv-chevron", "›")).setAttribute("aria-hidden", "true");
          button.appendChild(tmBadge(row.def));
          button.appendChild(el("span", "up-tv-harness-name", row.def.label));
          trEl.appendChild(el("td")).appendChild(button);
          trEl.addEventListener("click", toggle);
          TM_RANGES.forEach(function (range) {
            trEl.appendChild(windowCell(range, tmRolling(row.usage, range).totals, tmSumTotals(totals[range])));
          });
          var composition = trEl.appendChild(el("td", "up-tv-a-comp-col"));
          composition.appendChild(tmComposition(current.totals));
          var hit = tmCacheHitPercent(current.totals);
          composition.appendChild(el("div", "up-tv-a-sub dim", hit === null ? "—" : t("tmCacheHit", hit.toFixed(0))));
          body.appendChild(detailRow);
          showDetail(expanded.has(row.def.id));
        });
        var foot = table.appendChild(el("tfoot")).appendChild(el("tr"));
        foot.appendChild(el("td", "", t("tmTotalRow")));
        TM_RANGES.forEach(function (range) {
          foot.appendChild(tmNumber("td", range === "7d" ? "up-tv-a-week" : "", tmSumTotals(totals[range])));
        });
        foot.appendChild(el("td", "up-tv-a-comp-col")).appendChild(tmComposition(totals["35d"]));
      };
    })());
