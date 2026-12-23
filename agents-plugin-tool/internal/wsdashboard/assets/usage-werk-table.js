    function buildWerkTable(chartRoot) {
      var rows = new Map(), formatUSD = tmCostFormatter(), full, metric;
      var filter = el("div", "up-w-filter"), label = filter.appendChild(el("b"));
      var clear = filter.appendChild(tmButton("up-w-ghost up-w-clear up-w-focus", t("werkClearFilter"), function (ev) {
        if (ev && ev.stopPropagation) ev.stopPropagation();
        choose(null);
      }));
      clear.setAttribute("data-werk-focus", "clear");
      var table = el("table", "up-w-models");
      var caption = table.appendChild(el("caption", "", t("werkModels")));
      caption.appendChild(el("small", "", t("werkHarnessShare")));
      var head = table.appendChild(el("thead")).appendChild(el("tr"));
      [t("tmColModel"), t("colCost"), t("colTokens"), t("werkRequests"), ""].forEach(function (name) {
        head.appendChild(el("th", "", name)).setAttribute("scope", "col");
      });
      var total = createRow(null);

      function syncFilter() {
        if (filter.hidden !== (werkFilter === null)) filter.hidden = werkFilter === null;
        patchWerkText(label, werkFilter || "");
      }
      function choose(id) {
        if (!werkCard || !werkCard.models || werkCard.models.table !== table) return;
        var old = rows.get(werkFilter);
        if (id === null && !old) return;
        if (old) old.button.setAttribute("aria-pressed", "false");
        werkFilter = werkFilter === id ? null : id;
        var selected = rows.get(werkFilter);
        if (selected) selected.button.setAttribute("aria-pressed", "true");
        werkPinKey = null;
        syncFilter();
        drawWerkCharts(chartRoot, full, false);
        var target = (selected || old).button;
        if (doc.activeElement !== target) target.focus({ preventScroll: true });
        place();
      }
      function createRow(id) {
        var group = el(id === null ? "tfoot" : "tbody", id === null ? "up-w-total" : "up-w-model");
        var tr = group.appendChild(el("tr", "up-w-values"));
        var th = tr.appendChild(el("th")), button;
        th.setAttribute("scope", "row");
        if (id === null) th.textContent = t("werkDonutTotal");
        else {
          function select(ev) {
            if (ev && ev.stopPropagation) ev.stopPropagation();
            if (group.parentNode === table) choose(id);
          }
          button = th.appendChild(tmButton("up-w-select up-w-focus", id, select));
          button.setAttribute("data-model", id);
          button.setAttribute("data-werk-focus", "model:" + id);
          button.setAttribute("aria-label", t("werkFilterModel", id));
          group.setAttribute("data-model", id);
          group.addEventListener("click", select);
        }
        var detail = group.appendChild(el("tr")).appendChild(el("td", "up-w-detail"));
        detail.setAttribute("colspan", "5");
        return { group: group, button: button, detail: detail,
          cost: tr.appendChild(el("td", "up-w-cost")), tokens: tr.appendChild(el("td", "up-w-tokens")),
          requests: tr.appendChild(el("td", "up-w-requests")), share: tr.appendChild(el("td", "up-w-share")) };
      }
      function patchRow(row, sum) {
        var costTitle = sum.known ? formatUSD(sum.cost, true) : "—", tokenTitle = tmExactTitle(sum.tok);
        if (row.cost.title !== costTitle) row.cost.title = costTitle;
        if (row.tokens.title !== tokenTitle) row.tokens.title = tokenTitle;
        patchWerkText(row.cost, werkCostText(sum));
        patchWerkText(row.tokens, formatMatrixTokens(sum.tok));
        patchWerkText(row.requests, tmExactTitle(sum.requests));
        patchWerkText(row.share, werkMetric === "cost" ? werkShare(sum.known ? sum.cost : null, full.total.cost) : werkShare(sum.tok, full.total.tok));
        patchWerkDetails(row.detail, "harness", werkHarnessRows(sum));
        patchWerkDetails(row.detail, "source", werkSourceRows(sum));
      }
      function patch(sc) {
        var previous = full, reorder = false;
        full = sc;
        patchWerkText(head.children[4], (werkMetric === "cost" ? t("colCost") : t("colTokens")) + " · " + tmDTr("share"));
        rows.forEach(function (row, id) {
          if (sc.rawModels.has(id)) return;
          table.removeChild(row.group);
          rows.delete(id);
        });
        sc.rawList.forEach(function (sum, index) {
          var row = rows.get(sum.id);
          if (!row) {
            row = createRow(sum.id);
            rows.set(sum.id, row);
            if (!previous) table.appendChild(row.group);
          }
          // Caption and column headings precede the model groups.
          if (table.children[index + 2] !== row.group) reorder = true;
          var pressed = String(sum.id === werkFilter);
          if (getAttr(row.button, "aria-pressed") !== pressed) row.button.setAttribute("aria-pressed", pressed);
          patchRow(row, sum);
        });
        if (!previous) table.appendChild(total.group);
        else if (reorder) {
          // Moving a group with insertBefore can collapse a range even when
          // its text survived the patch. Save the endpoints, not a live Range.
          var selection = doc.getSelection && doc.getSelection();
          if (selection && !selection.isCollapsed && table.contains(selection.anchorNode) && table.contains(selection.focusNode)) {
            var anchor = selection.anchorNode, start = selection.anchorOffset, focus = selection.focusNode, end = selection.focusOffset;
          }
          // Unchanged sort keys retain their relative order. Move only the
          // other groups, working backwards from the permanent footer.
          var next = total.group;
          for (var i = sc.rawList.length - 1; i >= 0; i--) {
            var sum = sc.rawList[i], old = previous.rawModels.get(sum.id), group = rows.get(sum.id).group;
            var stable = old && (metric === werkMetric ? old.cost === sum.cost && old.tok === sum.tok : old === previous.rawList[i]);
            if (!stable && group.nextElementSibling !== next) {
              if (old && table.moveBefore) table.moveBefore(group, next);
              else table.insertBefore(group, next);
            }
            next = group;
          }
          if (anchor && (selection.anchorNode !== anchor || selection.focusNode !== focus ||
              selection.anchorOffset !== start || selection.focusOffset !== end)) {
            selection.setBaseAndExtent(anchor, start, focus, end);
          }
        }
        metric = werkMetric;
        patchRow(total, sc.total);
        syncFilter();
      }
      return { table: table, filter: filter, patch: patch };
    }

    var werkCard = null;
    function clearWerkCard() {
      werkPendingDraw = null;
      if (!werkCard) return;
      werkCard.group.textContent = "";
      werkCard = null;
    }
    function mountWerkCard(g, available, legacyOnly) {
      if (g.children.length) g.textContent = "";
      var hd = el("div", "up-grp-h");
      hd.appendChild(el("span", "up-grp-n", "\u2461"));
      var gt = el("span", "up-grp-t", t("group2Title"));
      if (available && !legacyOnly) gt.appendChild(el("small", "", t("group2Hint")));
      hd.appendChild(gt);
      g.appendChild(hd);
      if (!available) { g.appendChild(buildWerkPlaceholder()); return; }
      if (legacyOnly) {
        werkCard = { group: g, lang: locale(), legacyOnly: true };
        return;
      }

      var foot = el("div", "up-w-foot"), kbBtn = el("button", "up-w-ghost up-w-focus", t("werkManageKey"));
      kbBtn.type = "button"; kbBtn.setAttribute("data-werk-focus", "manage");
      kbBtn.addEventListener("click", function (ev) { if (ev && ev.stopPropagation) ev.stopPropagation(); openAccountSettings(kbBtn); });
      foot.appendChild(el("span", "", t("werkFootSummary")));
      foot.appendChild(el("span", "up-rsp"));
      foot.appendChild(kbBtn);
      werkCard = { group: g, lang: locale(), legacyOnly: legacyOnly, root: g.appendChild(el("div", "up-w-root")),
        chart: el("div", "up-w-chart"), foot: foot, top: el("div", "up-w-top"), summary: [], models: null };
    }
    function buildWerkControls(topCard) {
      var ctrl = el("div", "up-w-ctrl"), subCtrls = el("div", "up-w-sub-ctrls");
      var tabs = ctrl.appendChild(buildWerkSeg("up-w-tab-seg", "up-w-tab", t("werkTabLabel"), [["tab1", "werkTabBars"], ["tab2", "werkTabStrata"]], werkTab, "data-wt", function (v) {
        if (werkTab === v) return; werkTab = v; werkHoverModel = null; drawGroup2(Date.now(), false); place();
      }));
      var units = subCtrls.appendChild(buildWerkSeg("up-w-axis-seg", "up-w-as-opt", t("werkUnitLabel"), [["cost", "werkUnitCost"], ["tok", "werkUnitTok"]], werkMetric, "data-wm", function (v) {
        werkMetricUserSet = true;
        if (werkMetric === v) return; werkMetric = v; werkHoverModel = null; drawGroup2(Date.now(), false); place();
      }));
      ctrl.appendChild(subCtrls);
      topCard.appendChild(ctrl);
      var axis = null;
      function sync(seg, attr, value) {
        Array.from(seg.children).forEach(function (button) {
          var active = getAttr(button, attr) === value;
          if (getAttr(button, "aria-selected") === String(active)) return;
          button.setAttribute("aria-selected", String(active));
          toggleCls(button, "is-on", active);
        });
      }
      return function (hasBalance) {
        sync(tabs, "data-wt", werkTab);
        sync(units, "data-wm", werkMetric);
        if (werkTab === "tab1" && hasBalance) {
          if (!axis) axis = subCtrls.appendChild(buildWerkSeg("up-w-axis-seg", "up-w-as-opt", t("werkAxisLabel"), [["dyn", "werkAxisDyn"], ["zero", "werkAxisZero"]], werkAxis, "data-wa", function (v) {
            if (werkAxis === v) return; werkAxis = v; drawGroup2(Date.now(), false); place();
          }));
          sync(axis, "data-wa", werkAxis);
        } else if (axis) {
          subCtrls.removeChild(axis);
          axis = null;
        }
      };
    }
    function patchWerkTop(card, sc) {
      var root = card.root, topCard = card.top;
      card.oai = sc.oai;
      var key = JSON.stringify([sc.orEntry?.status, sc.hasOpenRouter, !!sc.orEntry, sc.keyRejected,
        sc.keyPending, sc.creditsRestricted, sc.balance, sc.totalCredits, sc.limitRemaining, sc.total.known,
        sc.orEntry?.openrouter?.limitReset, sc.orEntry?.openrouter?.resetsAt,
        !!sc.total.unpriced, sc.weeklyCost, sc.totalTopup7d, sc.oai && sc.oai.paused, sc.oai && sc.oai.tokens]);
      if (key === card.topKey) return;
      card.topKey = key;
      card.summary.forEach(function (node) { node.parentNode.removeChild(node); });
      card.summary = [];
      function addSummary(parent, node, before) {
        if (before && before.parentNode) parent.insertBefore(node, before);
        else parent.appendChild(node);
        card.summary.push(node);
      }
      // Low-balance alert banner (dynamic warn vs fail)
      if (sc.hasLiveBalance && (sc.tone === "warn" || sc.tone === "fail")) {
        var ab = el("div", "up-w-banner " + sc.tone);
        ab.setAttribute("role", "status");
        var ic = svgNode("svg", { "class": "up-ic", viewBox: "0 0 24 24", "aria-hidden": "true" });
        ic.appendChild(svgNode("circle", { cx: 12, cy: 12, r: 9 }));
        WERK_WARN_PATH.forEach(function (d) { ic.appendChild(svgNode("path", { d: d })); });
        ab.appendChild(ic);
        var msg = el("span");
        msg.appendChild(el("b", "", t("werkLowTitle")));
        var bodyTxt = sc.balance <= 0 ? t("werkLowZero") : t("werkLowBody", werkUsd(sc.balance), werkUsd(sc.avgDaily), werkRunwayText(sc));
        msg.appendChild(doc.createTextNode ? doc.createTextNode(bodyTxt) : el("span", "", bodyTxt));
        ab.appendChild(msg);
        addSummary(root, ab, topCard);
      }

      // 1. Hero KPI & Controls Card
      var kpi = el("div", "up-w-kpi");
      if (sc.hasOpenRouter) {
        var orB = el("span", "up-w-hb", "OR"); orB.setAttribute("data-k", "or"); kpi.appendChild(orB);
        if (sc.hasLiveBalance) kpi.appendChild(el("span", "up-w-bal" + (sc.tone !== "ok" ? " " + sc.tone : ""), werkUsd(sc.balance)));
        else if (sc.keyRejected) kpi.appendChild(el("span", "up-pill fail sm", t("keyRejected")));
        else if (sc.keyPending) kpi.appendChild(el("span", "up-pill sm", t("pending")));
        else if (sc.creditsRestricted) kpi.appendChild(el("span", "up-pill warn sm", t("werkCreditsRestricted")));
        else kpi.appendChild(el("span", "up-pill sm", sc.orEntry?.status ? openRouterStatus(sc.orEntry) : t("werkTipBal") + " —"));
        if (sc.total.known) kpi.appendChild(el("span", "up-w-delta", t("werk7dSpend", werkUsd(sc.weeklyCost)) +
          (sc.total.unpriced ? " · " + tmDTr("partial") : "")));
        if (sc.totalTopup7d > 0) kpi.appendChild(el("span", "up-pill sm ok", t("werkTopupBadge", werkUsd(sc.totalTopup7d, 0))));
        if (sc.hasLiveBalance && sc.runway !== null) kpi.appendChild(el("span", "up-w-rw" + (sc.tone !== "ok" ? " " + sc.tone : ""), t("werkRunway", werkUsd(sc.avgDaily), werkRunwayText(sc))));
        kpi.appendChild(el("span", "up-rsp"));
        if (sc.orEntry && !sc.keyRejected && !sc.keyPending && (sc.limitRemaining !== null || !sc.orEntry.status)) kpi.appendChild(el("span", "up-pill sm", sc.limitRemaining === null ? t("werkNoLimit") : t("werkLimitRem", werkUsd(sc.limitRemaining))));
        var resetText = sc.orEntry && !sc.keyRejected && !sc.keyPending ? openRouterResetText(sc.orEntry.openrouter) : "";
        if (resetText) kpi.appendChild(el("span", "up-pill sm up-w-reset", resetText));
      } else if (sc.oai) {
        var woB = el("span", "up-w-hb", "WO"); woB.setAttribute("data-k", "wo"); kpi.appendChild(woB);
        kpi.appendChild(el("span", "up-w-oai-hd", t("werkOpenai")));
        kpi.appendChild(el("span", "up-pill sm dot " + (sc.oai.paused ? "warn" : "ok"), sc.oai.paused ? t("planPaused") : t("werkOaiIntegrated")));
        kpi.appendChild(el("span", "up-rsp"));
        kpi.appendChild(el("span", "up-pill sm", werkTok(sc.oai.tokens) + " " + t("keyTok")));
      }
      addSummary(topCard, kpi, topCard.children[0]);
      if (!card.syncControls) card.syncControls = buildWerkControls(topCard);

      // 2. Balance Progress Strip + Werk OpenAI SIWC Badge (folded inside .up-w-top)
      var showBalBar = sc.hasLiveBalance && sc.totalCredits > 0;
      var showOaiStrip = !!(sc.oai && sc.hasOpenRouter);
      var bindOaiTip = function (targetEl) {
        var oaiTip = el("div", "up-w-tip"); oaiTip.hidden = true; addSummary(root, oaiTip, topCard);
        targetEl.addEventListener("pointerenter", function (ev) {
          var rows = card.oai.models.map(function (m) { return { l: m[0], v: werkTok(m[1]) + (m[2] > 0 ? " \u00b7 \u2248" + werkUsd(m[2]) : "") }; });
          fillWerkTip(oaiTip, t("werkOaiTipTitle"), rows, card.oai.paused ? t("werkOaiTipPaused") : t("werkOaiTipOk"));
          var rr = root.getBoundingClientRect ? root.getBoundingClientRect() : null;
          var cw = (rr && rr.width) || root.clientWidth || 320, ch = (rr && rr.height) || root.clientHeight || 260;
          positionWerkTip(oaiTip, cw, ch, (ev && rr && rr.width) ? (ev.clientX - rr.left) : cw - 40, (ev && rr && rr.height) ? (ev.clientY - rr.top) : 96);
        });
        targetEl.addEventListener("pointerleave", function () { oaiTip.hidden = true; });
      };
      if (!sc.hasOpenRouter && sc.oai) bindOaiTip(kpi);
      if (showBalBar || showOaiStrip) {
        var bstrip = el("div", "up-w-bstrip");
        if (showBalBar) {
          var bb = el("div", "up-w-bbal"), bt = el("div", "up-w-bbal-t" + (sc.tone !== "ok" ? " " + sc.tone : ""));
          bt.appendChild(el("span", sc.tone !== "ok" ? sc.tone : "", t("werkBalOf", werkUsd(sc.totalCredits), werkPct(sc.balance / sc.totalCredits, 1))));
          var track = el("div", "up-w-btrack" + (sc.tone !== "ok" ? " " + sc.tone : "")), fill = el("i");
          fill.style.width = Math.max(2, Math.min(100, (sc.balance / sc.totalCredits) * 100)).toFixed(1) + "%";
          track.appendChild(fill); bb.appendChild(bt); bb.appendChild(track); bstrip.appendChild(bb);
        }
        if (showOaiStrip) {
          var oNode = el("div", "up-w-estrip" + (sc.oai.paused ? " paused" : "")), woTag = el("span", "up-w-hb", "WO");
          woTag.setAttribute("data-k", "wo");
          oNode.appendChild(woTag);
          oNode.appendChild(el("span", "nm", t("werkOpenai")));
          oNode.appendChild(el("span", "up-pill sm dot " + (sc.oai.paused ? "warn" : "ok"), sc.oai.paused ? t("planPaused") : t("werkOaiIntegrated")));
          oNode.appendChild(el("span", "tk", "\u00b7 " + werkTok(sc.oai.tokens) + " " + t("keyTok")));
          bindOaiTip(oNode);
          bstrip.appendChild(oNode);
        }
        addSummary(topCard, bstrip);
      }
      if (!topCard.parentNode) root.appendChild(topCard);
    }

    function drawGroup2(now, deferCharts) {
      if (!popover) return;
      cancelWerkRaf();
      werkPendingDraw = null;
      var g = popover.querySelector(".up-grp2");
      if (!g) return;
      var focused = doc.activeElement, focusId = getAttr(focused, "data-werk-focus");
      var available = hasGroup2Data();
      var legacyOnly = !!(orLegacy && !orSelected && !werkOpenAIEntry());
      if (!available || !werkCard || werkCard.group !== g || werkCard.lang !== locale() || werkCard.legacyOnly !== legacyOnly) {
        clearWerkCard();
        if (available || !g.querySelector(".up-ph")) mountWerkCard(g, available, legacyOnly);
        if (!available) return;
      }
      patchOpenRouterLegacy(werkCard);
      if (legacyOnly) {
        if (focusId) {
          werkCard.legacy.setAttribute("tabindex", "-1");
          werkCard.legacy.focus({ preventScroll: true });
        }
        return;
      }
      patchOpenRouterKeys(werkCard);
      var sc = buildWerkViewModel(now || Date.now()), card = werkCard, root = card.root;
      if (!sc.hasOpenRouter || !sc.rawModels.has(werkFilter)) werkFilter = null;
      patchWerkTop(card, sc);
      card.syncControls(sc.hasLiveBalance);
      if (sc.hasOpenRouter && sc.rawList.length) {
        if (!card.models) {
          card.models = buildWerkTable(card.chart);
          if (card.chart.parentNode) {
            root.insertBefore(card.models.filter, card.chart);
            root.insertBefore(card.models.table, card.foot);
          } else {
            root.appendChild(card.models.filter);
            root.appendChild(card.chart);
            root.appendChild(card.models.table);
          }
        }
        card.models.patch(sc);
      } else if (card.models) {
        root.removeChild(card.models.filter);
        root.removeChild(card.models.table);
        card.models = null;
      }
      if (!card.chart.parentNode) root.appendChild(card.chart);
      if (!card.foot.parentNode) root.appendChild(card.foot);
      drawWerkCharts(card.chart, sc, deferCharts);
      if (focusId) {
        var hiddenClear = focusId === "clear" && werkFilter === null;
        if (!hiddenClear && doc.activeElement === focused && closestEl(focused, function (node) { return node === root; })) return;
        var target = queryAll(root, "up-w-focus").find(function (button) {
          return getAttr(button, "data-werk-focus") === focusId;
        });
        if (!target || hiddenClear) target = queryAll(root, "up-w-key").find(function (b) {
          return getAttr(b, "aria-pressed") === "true";
        }) || root.querySelector(".up-w-tab");
        if (doc.activeElement !== target) target.focus({ preventScroll: true });
      }
    }

    function drawWerkCharts(root, full, deferCharts) {
      cancelWerkRaf();
      werkPendingDraw = null;
      werkHoverModel = null;
      root.textContent = "";
      var sc = werkChartView(full), activeChart = null, syncHiFn = null;
      var werkPinModel = sc.models.findIndex(function (model) { return model.key === werkPinKey; });
      if (werkPinModel < 0) werkPinModel = werkPinKey = null;
      function effModel() { return werkHoverModel !== null ? werkHoverModel : werkPinModel; }
      function pin(idx) {
        werkPinModel = werkPinModel === idx ? null : idx;
        werkPinKey = werkPinModel === null ? null : sc.models[idx].key;
        syncHiFn();
      }
      // 3. Tab Page Content
      var vals = sc.models.map(function (_, i) { return werkMetric === "cost" ? sc.mcost[i] : sc.mtok[i]; }), totVals = werkSum(vals);
      if (werkTab === "tab1") {
        var grid = el("div", "up-w-bgrid"), leftPanel = el("div", "up-w-cpanel"), leftTip = el("div", "up-w-tip");
        leftTip.hidden = true;
        var lh = el("div", "up-w-cp-h"), keysWrap = el("div", "up-w-keys");
        lh.appendChild(el("span", "up-w-cp-t", t("werkT1Title")));
        lh.appendChild(el("span", "up-w-cp-s", t("werkT1Sub")));
        lh.appendChild(el("span", "up-rsp"));
        var k1 = el("span"), kb = el("i", "up-w-kbar"); kb.style.background = "var(--m0)";
        k1.appendChild(kb); k1.appendChild(doc.createTextNode ? doc.createTextNode(t("werkT1KeyBar")) : el("span", "", t("werkT1KeyBar")));
        keysWrap.appendChild(k1);
        if (sc.hasLiveBalance) {
          var k2 = el("span"), kl = el("i", "up-w-kline"); kl.style.background = werkCurveColor(sc);
          k2.appendChild(kl); k2.appendChild(doc.createTextNode ? doc.createTextNode(t("werkT1KeyLine")) : el("span", "", t("werkT1KeyLine")));
          keysWrap.appendChild(k2);
        }
        lh.appendChild(keysWrap);
        var leftBody = el("div", "up-w-cp-body");
        leftPanel.appendChild(lh); leftPanel.appendChild(leftBody); leftPanel.appendChild(leftTip);

        var rightPanel = el("div", "up-w-cpanel"), rightTip = el("div", "up-w-tip"), rh = el("div", "up-w-cp-h"), dwrap = el("div", "up-w-bdon");
        rightTip.hidden = true;
        rh.appendChild(el("span", "up-w-cp-t", t("werkDonutTitle")));
        rh.appendChild(el("span", "up-w-cp-s", t("werkDonutHint")));
        rightPanel.appendChild(rh);
        var legRows = [], donut = null;
        if (sc.models.length > 0 && totVals > 0) {
          donut = buildWerkDonut(sc, vals, rightTip, rightPanel,
            function (idx) { werkHoverModel = idx; if (syncHiFn) syncHiFn(); },
            pin
          );
          dwrap.appendChild(donut.svg);
          var lg = el("div", "up-w-lg");
          sc.order.forEach(function (i) {
            var r = el("button", "up-w-lr up-w-focus"); r.type = "button"; r.setAttribute("data-m", i);
            var dot = el("i", "up-w-mdot"); dot.style.background = "var(--" + sc.models[i].k + ")";
            r.setAttribute("data-werk-focus", sc.models[i].key);
            r.title = werkModelTitle(sc.models[i]);
            r.appendChild(dot); r.appendChild(el("span", "n", sc.models[i].short));
            r.appendChild(el("span", "v", werkModelValue(sc.models[i])));
            r.appendChild(el("span", "p", werkModelShare(sc.models[i], totVals)));
            r.addEventListener("pointerenter", function () { werkHoverModel = i; if (syncHiFn) syncHiFn(); });
            r.addEventListener("pointerleave", function () { werkHoverModel = null; if (syncHiFn) syncHiFn(); });
            r.addEventListener("click", function (ev) { if (ev && ev.stopPropagation) ev.stopPropagation(); pin(i); });
            lg.appendChild(r); legRows.push({ i: i, el: r });
          });
          dwrap.appendChild(lg);
        } else {
          dwrap.appendChild(el("div", "up-w-empty", werkEmptyLabel(sc)));
        }
        rightPanel.appendChild(dwrap); rightPanel.appendChild(rightTip);
        grid.appendChild(leftPanel); grid.appendChild(rightPanel); root.appendChild(grid);

        syncHiFn = function () {
          var k = effModel();
          if (donut) {
            donut.setHi(k);
            if (k === null) donut.center(t("werkDonutTotal"), werkMetric === "cost" ? werkUsd(sc.weeklyCost) : werkTok(sc.weeklyTok));
            else donut.center(sc.models[k].short, werkModelValue(sc.models[k]));
          }
          legRows.forEach(function (r) { r.el.setAttribute("aria-pressed", String(werkPinModel === r.i)); toggleCls(r.el, "is-hi", k === r.i); toggleCls(r.el, "is-pin", werkPinModel === r.i); toggleCls(r.el, "is-dim", k !== null && k !== r.i); });
          if (activeChart) activeChart.applyModelHi(k);
        };
        var paintTab1 = function () { activeChart = renderWerkTab1Chart(leftBody, leftPanel, leftTip, sc); syncHiFn(); };
        if (deferCharts) werkPendingDraw = paintTab1;
        else paintTab1();
      } else {
        var panel = el("div", "up-w-cpanel"), pTip = el("div", "up-w-tip"), ph = el("div", "up-w-cp-h"), pBody = el("div", "up-w-cp-body");
        pTip.hidden = true;
        ph.appendChild(el("span", "up-w-cp-t", t("werkT2Title")));
        ph.appendChild(el("span", "up-w-cp-s", t("werkT2Sub")));
        panel.appendChild(ph); panel.appendChild(pBody);
        var chips = [];
        if (sc.models.length > 0 && totVals > 0) {
          var chipWrap = el("div", "up-w-fchips");
          sc.order.forEach(function (i) {
            var c = el("button", "up-w-fchip up-w-focus"); c.type = "button"; c.setAttribute("data-m", i); c.setAttribute("aria-pressed", String(werkPinModel === i));
            var dot = el("i", "up-w-mdot"); dot.style.background = "var(--" + sc.models[i].k + ")";
            c.appendChild(dot); c.appendChild(el("span", "n", sc.models[i].short));
            c.appendChild(el("span", "v", werkModelValue(sc.models[i])));
            c.appendChild(el("span", "pct", werkModelShare(sc.models[i], totVals)));
            c.setAttribute("data-werk-focus", sc.models[i].key);
            c.title = werkModelTitle(sc.models[i]);
            c.addEventListener("pointerenter", function () { werkHoverModel = i; if (syncHiFn) syncHiFn(); });
            c.addEventListener("pointerleave", function () { werkHoverModel = null; if (syncHiFn) syncHiFn(); });
            c.addEventListener("click", function (ev) { if (ev && ev.stopPropagation) ev.stopPropagation(); pin(i); });
            chipWrap.appendChild(c); chips.push({ i: i, el: c });
          });
          panel.appendChild(chipWrap);
        }
        panel.appendChild(pTip); root.appendChild(panel);

        syncHiFn = function () {
          var k = effModel();
          chips.forEach(function (c) { toggleCls(c.el, "is-hi", k === c.i); toggleCls(c.el, "is-dim", k !== null && k !== c.i); c.el.setAttribute("aria-pressed", String(werkPinModel === c.i)); });
          if (activeChart) activeChart.applyModelHi(k);
        };
        var paintTab2 = function () { activeChart = renderWerkTab2Chart(pBody, panel, pTip, sc); syncHiFn(); };
        if (deferCharts) werkPendingDraw = paintTab2;
        else paintTab2();
      }

    }
