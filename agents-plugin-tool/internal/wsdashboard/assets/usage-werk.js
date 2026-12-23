    /* ---- Group 2 Werk v3 renderer (56 x 3h buckets, Tab 1 bars+burn+donut, Tab 2 strata, Bundle A-2 GPU-safe) ---- */
    var WERK_WARN_PATH = ["M12 8v5", "M12 16.5v.5"], WERK_BUCKET_MS = 3 * 3600000;
    var werkTab = "tab1", werkMetric = "cost", werkMetricUserSet = false, werkAxis = "dyn";
    var werkFilter = null, werkPinKey = null, werkHoverModel = null, werkLastLayout = "";
    var werkChartRaf = null, werkPendingDraw = null;

    function cancelWerkRaf() {
      if (werkChartRaf !== null && typeof window.cancelAnimationFrame === "function") window.cancelAnimationFrame(werkChartRaf);
      werkChartRaf = null;
    }
    function werkSum(arr) { var s = 0; for (var i = 0; i < arr.length; i++) s += arr[i]; return s; }
    function werkUsd(n, d) {
      if (typeof n !== "number" || !Number.isFinite(n)) return "—";
      if (d === undefined) {
        if (n > 0 && n < 0.0001) return "<$0.0001";
        if (Math.abs(n) > 0 && Math.abs(n) < 0.01) return (n < 0 ? "-" : "") + "$" + Math.abs(n).toFixed(4);
        d = 2;
      }
      return (n < 0 ? "-" : "") + "$" + Math.abs(n).toFixed(d).replace(/\B(?=(\d{3})+(?!\d))/g, ",");
    }
    function werkAxisUsd(v, step) {
      if (Math.abs(v) > 0 && Math.abs(v) < 0.01) return werkUsd(v);
      var d = step < 0.01 ? 3 : (step < 0.1 ? 2 : (step < 1 || Math.abs(step - Math.round(step)) > 1e-9 ? 1 : 0));
      return werkUsd(v, d);
    }
    function werkTok(n) {
      if (typeof n !== "number" || !Number.isFinite(n) || n <= 0) return "0";
      if (n >= 1e6) return (n / 1e6).toFixed(n >= 1e7 ? 1 : 2).replace(/\.00$/, "").replace(/(\.\d)0$/, "$1") + "M";
      if (n >= 1e3) return Math.round(n / 1e3) + "K";
      return String(Math.round(n));
    }
    function werkPct(f, d) {
      if (typeof f !== "number" || !Number.isFinite(f)) return "0%";
      return (Math.max(0, f) * 100).toFixed(d === undefined ? 0 : d) + "%";
    }
    function werkNiceStep(raw) {
      if (!Number.isFinite(raw) || raw <= 0) return 1;
      var p = Math.pow(10, Math.floor(Math.log10(raw))), f = raw / p;
      return (f <= 1 ? 1 : f <= 2 ? 2 : f <= 2.5 ? 2.5 : f <= 5 ? 5 : 10) * p;
    }
    function werkPrettyModel(raw) {
      var s = String(raw || "").trim();
      if (!s) return t("werkOther");
      var slash = s.lastIndexOf("/"), base = (slash >= 0 ? s.slice(slash + 1) : s).replace(/:free$|:beta$|:thinking$/i, "");
      var parts = base.split(/[-_]+/).filter(Boolean).map(function (tokPart) {
        var lo = tokPart.toLowerCase();
        if (lo === "gpt") return "GPT";
        if (lo === "o1" || lo === "o3" || lo === "o4" || lo === "r1" || lo === "v3") return tokPart.toUpperCase();
        if (lo === "deepseek") return "DeepSeek";
        if (lo === "openai") return "OpenAI";
        return /^\d/.test(tokPart) ? tokPart : tokPart.charAt(0).toUpperCase() + tokPart.slice(1);
      });
      return parts.join(" ").replace(/^GPT (\d)/, "GPT-$1");
    }
    function werkShortModel(pretty) {
      var s = String(pretty || "").replace(/^Claude\s+/i, "");
      return s.length > 18 ? s.slice(0, 17) + "…" : s;
    }
    function openRouterLabel(slot, compact) {
      var parts = slot.shared ? [compact ? "Werk" : t("orShared")] : [];
      var ids = compact ? (slot.activePiSlot ? [slot.activePiSlot] : []) : (slot.piSlots || []);
      ids.forEach(function (id) {
        var label = slotDisplayLabel("pi-rpc", id);
        parts.push(t("orPi", label) + (!compact && label !== id && id !== "default" ? " (" + id + ")" : ""));
      });
      return parts.join(" + ");
    }
    function openRouterStatus(entry) {
      if (entry.status === "key rejected") return t("keyRejected");
      if (entry.pending) return t("pending");
      return entry.openrouter?.creditsRestricted ? t("werkCreditsRestricted") : t("unavailable");
    }
    function openRouterResetCadence(value) {
      if (typeof value !== "string") return "";
      var trimmed = value.trim();
      if (!trimmed) return "";
      var known = trimmed.toLowerCase();
      var key = known === "daily" ? "js.usage.werk_reset_daily" :
        known === "weekly" ? "js.usage.werk_reset_weekly" :
          known === "monthly" ? "js.usage.werk_reset_monthly" : "";
      if (!key) return trimmed;
      var label = typeof window.wsT === "function" ? window.wsT(key) : "";
      return label || trimmed;
    }
    function openRouterResetTimestamp(value) {
      if (typeof value !== "string") return "";
      var trimmed = value.trim();
      if (!trimmed) return "";
      var date = new Date(trimmed);
      if (!Number.isFinite(date.getTime())) return "";
      try { return date.toLocaleString(locale()); } catch (_) { return date.toLocaleString(); }
    }
    function openRouterResetText(or) {
      if (!or) return "";
      var parts = [], cadence = openRouterResetCadence(or.limitReset), resetAt = openRouterResetTimestamp(or.resetsAt);
      if (cadence) parts.push(cadence);
      if (resetAt) parts.push(t("tmResetsAt", resetAt));
      return parts.join(" \u00b7 ");
    }
    function showPiSlots(slots) {
      return slots.length > 1 || (slots.length === 1 && (accountData?.pi_runtime?.installed || orByPi.has(slots[0].id)));
    }
    function openRouterButton(cls, id) {
      var button = tmButton(cls, "", function () {
        var slot = orSlots?.find(function (item) { return item.id === id; });
        if (!slot) return;
        if (slot !== orSelected) {
          setOpenRouterKey(slot);
          queryAll(popover, "up-or-pi").forEach(function (pill) {
            pill.setAttribute("aria-pressed", String(getAttr(pill, "data-or-key") === id));
          });
          drawGroup2(Date.now(), false);
          place();
        }
        focusOpenRouterKey(id);
      });
      button.setAttribute("data-or-key", id);
      return button;
    }
    function piOpenRouterPill(id) {
      var slot = orByPi.get(id);
      if (!slot) return el("span", "", t("piNoQuotaNote"));
      var entry = slot.entry, or = entry.openrouter || {};
      var summary = openRouterStatus(entry);
      if (Number.isFinite(or.balance) && !or.creditsRestricted) summary = t("balance") + " " + werkUsd(or.balance);
      else if (Number.isFinite(or.limitRemaining)) summary = t("werkLimitRem", werkUsd(or.limitRemaining));
      var pill = openRouterButton("up-pill up-or-pi", slot.id);
      pill.textContent = t("openrouter") + " · " + summary;
      pill.title = t("orPi", slotDisplayLabel("pi-rpc", id));
      pill.setAttribute("aria-label", pill.title + " · " + pill.textContent);
      pill.setAttribute("data-pi-slot", id);
      pill.setAttribute("aria-pressed", String(slot === orSelected));
      return pill;
    }
    function patchOpenRouterKeys(card) {
      if (!orSlots?.length) {
        if (card.keys) card.root.removeChild(card.keys);
        card.keys = null;
        return;
      }
      if (!card.keys) {
        var list = card.keys = el("div", "up-w-key-list up-w-tab-seg");
        list.setAttribute("role", "group");
        list.setAttribute("aria-label", t("orKeys"));
        card.root.insertBefore(list, card.root.firstChild);
      }
      var buttons = new Map();
      Array.from(card.keys.children).forEach(function (button) { buttons.set(getAttr(button, "data-or-key"), button); });
      orSlots.forEach(function (slot, index) {
        var button = buttons.get(slot.id);
        if (!button) {
          button = openRouterButton("up-w-key up-w-focus", slot.id);
          button.setAttribute("data-werk-focus", "key:" + slot.id);
        }
        buttons.delete(slot.id);
        if (card.keys.children[index] !== button) card.keys.insertBefore(button, card.keys.children[index] || null);
        patchWerkText(button, openRouterLabel(slot, false));
        var selected = String(slot === orSelected);
        if (getAttr(button, "aria-pressed") !== selected) button.setAttribute("aria-pressed", selected);
      });
      buttons.forEach(function (button) { card.keys.removeChild(button); });
    }
    function patchOpenRouterLegacy(card) {
      if (!orLegacy) {
        if (card.legacy) card.group.removeChild(card.legacy);
        card.legacy = null;
        return;
      }
      if (!card.legacy) {
        var section = card.legacy = card.group.appendChild(el("section", "up-w-legacy"));
        section.setAttribute("aria-label", t("orLegacy"));
        section.appendChild(el("b", "", t("orLegacy")));
        section.appendChild(el("strong"));
      }
      var text = werkCostText(orLegacy) + " · " + formatMatrixTokens(orLegacy.tok) + " " + t("keyTok");
      patchWerkText(card.legacy.querySelector("strong"), text);
      patchWerkDetails(card.legacy, "source", werkSourceRows(orLegacy));
    }
    function werkOpenRouterEntry() {
      if (orSlots) return orSelected && orSelected.entry;
      var list = data.entries || [];
      for (var i = 0; i < list.length; i++) if (list[i] && list[i].harness === "openrouter") return list[i];
      return null;
    }
    function werkOpenAIEntry() {
      var list = data.entries || [];
      for (var i = 0; i < list.length; i++) if (list[i] && (list[i].harness === "werk_openai" || (list[i].harness === "codex_openai" && !!list[i].werk))) return list[i];
      return null;
    }
    function werkHasHistory(model) {
      if (orSlots && !orSelected) return false;
      var wh = orSelected ? orSelected.history : data.werkHistory;
      if (!wh || !Array.isArray(wh.modelBuckets)) return false;
      var ms = wh.bucketMs || WERK_BUCKET_MS, end = wh.windowEnd || (Math.floor(Date.now() / ms) + 1) * ms;
      return wh.modelBuckets.some(function (row) {
        return row && row.provider === "openrouter" && row.bucketStart >= end - 56 * ms && row.bucketStart < end &&
          (model == null || (row.model || "unknown") === model);
      });
    }
    function hasGroup2Data() { return !!(orLegacy || werkOpenRouterEntry() || werkOpenAIEntry() || werkHasHistory()); }
    function hasGroup1Data() {
      if (activeGroupDefs().length > 0) return true;
      var entries = data.entries || [];
      for (var i = 0; i < entries.length; i++) if (entries[i] && entries[i].harness === "agy" && !entries[i].group) return true;
      var piSlots = switcherOn ? slotsOf("pi-rpc") : [];
      if (showPiSlots(piSlots)) return true;
      return !!(accountData && Array.isArray(accountData.harness_auth) && accountData.harness_auth.some(function (x) {
        return x && x.harness === "agy" && x.single_slot && (x.available || x.probed || x.auth_required);
      }));
    }
    function currentViewportW() {
      if (typeof window.innerWidth === "number" && window.innerWidth > 0) return window.innerWidth;
      return (doc.documentElement && typeof doc.documentElement.clientWidth === "number" && doc.documentElement.clientWidth > 0) ? doc.documentElement.clientWidth : 1280;
    }
    function computePopoverLayout() {
      var g1 = hasGroup1Data(), g2 = hasGroup2Data();
      if (!g1 && !g2) return hasTokenMatrixData() ? "matrix-only" : "empty";
      return (g1 && g2) ? (currentViewportW() >= 1240 ? "wide" : "tabbed") : (g1 ? "single" : "werk-only");
    }

    // Project only the charts. The KPI, reconstructed balance and model table
    // keep the complete window even when an individual Other member is selected.
    function werkChartView(full) {
      var selected = full.rawModels.get(werkFilter), list = selected ? [selected] : full.rawList;
      var models = [], D = full.days.length;
      var byBucket = Array.from({ length: 56 }, werkTotals), dayKnown = new Array(D).fill(false);
      var cumKnown = [false];
      function addModel(src, other) {
        var first = src[0], summary = other ? werkTotals() : first;
        var model = { k: "m" + models.length, name: other ? t("werkOther") : first.name,
          short: other ? t("werkOther") : first.short, title: other ? t("werkOther") : first.id,
          key: JSON.stringify([full.hasOpenRouter, other, src.map(function (r) { return r.id; }).sort()]),
          summary: summary, firstKnown: Infinity, known: new Array(56).fill(false),
          bCost: new Array(56).fill(0), bTok: new Array(56).fill(0), dCost: new Array(D).fill(0), dTok: new Array(D).fill(0) };
        src.forEach(function (rec) {
          rec.rows.forEach(function (item) {
            var b = item.b, d = item.d, row = item.row, part = item.part;
            werkAdd(byBucket[b], row);
            if (other) werkAdd(summary, row);
            model.bCost[b] += part.cost; model.bTok[b] += part.tok;
            if (d >= 0) { model.dCost[d] += part.cost; model.dTok[d] += part.tok; }
            if (part.known) {
              model.known[b] = true;
              model.firstKnown = Math.min(model.firstKnown, b);
              if (d >= 0) dayKnown[d] = true;
            }
          });
        });
        models.push(model);
      }
      list.slice(0, 4).forEach(function (rec) { addModel([rec], false); });
      if (list.length > 4) addModel(list.slice(4), true);
      function series(key, count) {
        return Array.from({ length: count }, function (_, index) {
          return models.map(function (model) { return model[key][index]; });
        });
      }
      var buckets = series("bCost", 56), btok = series("bTok", 56);
      var perDay = series("dCost", D), dtok = series("dTok", D);
      var cumCost = [new Array(models.length).fill(0)], cumTok = [new Array(models.length).fill(0)];
      for (var b = 0; b < 56; b++) {
        cumKnown.push(cumKnown[b] || byBucket[b].known);
        cumCost.push(buckets[b].map(function (v, m) { return cumCost[b][m] + v; }));
        cumTok.push(btok[b].map(function (v, m) { return cumTok[b][m] + v; }));
      }
      return Object.assign({}, full, {
        chartTotal: selected || full.total, models: models, order: models.map(function (_, index) { return index; }),
        byBucket: byBucket, dayKnown: dayKnown, cumKnown: cumKnown,
        buckets: buckets, btok: btok, btot: buckets.map(werkSum), btokTot: btok.map(werkSum),
        perDay: perDay, dtok: dtok, dayCostTot: perDay.map(werkSum), dayTokTot: dtok.map(werkSum),
        cumCost: cumCost, cumTok: cumTok, mcost: cumCost[56], mtok: cumTok[56],
        weeklyCost: (selected || full.total).cost, weeklyTok: (selected || full.total).tok
      });
    }

    function werkRunwayText(sc) {
      if (sc.runway === null) return "—";
      return t("werkDays", sc.runway >= 10 ? String(Math.round(sc.runway)) : sc.runway.toFixed(1));
    }
    function werkCurveColor(sc) { return sc.tone === "ok" ? "var(--wb-primary)" : sc.tone === "warn" ? "var(--wb-warn)" : "var(--wb-fail)"; }
    function werkBucketLabel(sc, b) {
      var ts0 = sc.windowStart + b * sc.bucketMs, d0 = new Date(ts0), d1 = new Date(ts0 + sc.bucketMs);
      function pad2(n) { return n < 10 ? "0" + n : String(n); }
      var wd = "";
      try { wd = new Intl.DateTimeFormat(locale(), { weekday: "short" }).format(d0); } catch (_) { wd = ""; }
      var h0 = pad2(d0.getHours()) + ":" + pad2(d0.getMinutes());
      var h1 = (d1.getHours() === 0 && d1.getMinutes() === 0 && d1.getDate() !== d0.getDate()) ? "24:00" : pad2(d1.getHours()) + ":" + pad2(d1.getMinutes());
      return (d0.getMonth() + 1) + "/" + d0.getDate() + (wd ? " " + wd : "") + " · " + h0 + "\u2013" + h1;
    }

    // Single reusable in-panel tooltip helper (never appended to document.body).
    function fillWerkTip(tipEl, title, rows, foot) {
      tipEl.textContent = "";
      if (title) tipEl.appendChild(el("div", "up-w-tp-t", title));
      for (var i = 0; i < rows.length; i++) {
        var r = rows[i];
        if (r.div) { tipEl.appendChild(el("div", "up-w-tp-div")); continue; }
        var row = el("div", "up-w-tp-r");
        if (r.mk) { var dot = el("i", "up-w-tp-dot"); dot.style.background = "var(--" + r.mk + ")"; row.appendChild(dot); }
        row.appendChild(el("span", "up-w-tp-l", r.l));
        row.appendChild(el("b", "up-w-tp-v" + (r.c ? " " + r.c : ""), r.v));
        tipEl.appendChild(row);
      }
      if (foot) tipEl.appendChild(el("div", "up-w-tp-f", foot));
    }
    function positionWerkTip(tipEl, containerW, containerH, anchorX, anchorY) {
      tipEl.hidden = false;
      var tw = tipEl.offsetWidth || 168, th = tipEl.offsetHeight || 96, pad = 6;
      var left = anchorX + 10;
      if (left + tw > containerW - pad) left = anchorX - tw - 10;
      left = Math.max(pad, Math.min(left, Math.max(pad, containerW - tw - pad)));
      var top = anchorY - th - 10;
      if (top < pad) top = anchorY + 12;
      if (top + th > containerH - pad) top = Math.max(pad, containerH - th - pad);
      tipEl.style.transform = "translate3d(" + Math.round(left) + "px, " + Math.round(top) + "px, 0)";
    }

    function makeWerkClip(svg, prefix, L, T, plotW, yb) {
      var cid = prefix + (++chartSerial);
      var defs = svgNode("defs"), cp = svgNode("clipPath", { id: cid + "c" });
      cp.appendChild(svgNode("rect", { x: L, y: T - 6, width: plotW + 2, height: yb - T + 8 }));
      defs.appendChild(cp);
      svg.appendChild(defs);
      return cid;
    }
    function drawWerkXAxis(svg, L, yb, plotW, sc, Xt) {
      var lastRight = -Infinity;
      for (var d = 0; d < sc.days.length; d++) {
        var dd = sc.days[d], xL = Xt(dd.visStart), xR = Xt(dd.visEnd), spanW = xR - xL, cx = (xL + xR) / 2;
        if (dd.startMs >= sc.windowStart && dd.startMs < sc.windowEnd) {
          var mx = Xt(dd.startMs);
          svg.appendChild(svgNode("line", { x1: mx.toFixed(1), x2: mx.toFixed(1), y1: yb, y2: yb + 3, stroke: "var(--wb-line)", "stroke-width": 0.7 }));
        }
        var dateTxt = spanW >= 42 ? (dd.m + "/" + dd.d) : String(dd.d), cls = dd.isToday ? "up-w-xl-t" : "";
        var half = Math.max(measureText(dateTxt, "8.5px system-ui, sans-serif"), measureText(dd.wd, "8.5px system-ui, sans-serif")) / 2;
        if (cx - half >= L - 2 && cx + half <= L + plotW + 2 && cx - half >= lastRight + 2) {
          svg.appendChild(svgNode("text", { x: cx.toFixed(1), y: yb + 12, "text-anchor": "middle", "class": cls }, dateTxt));
          svg.appendChild(svgNode("text", { x: cx.toFixed(1), y: yb + 23, "text-anchor": "middle", "class": cls }, dd.wd));
          lastRight = cx + half;
        }
      }
    }
    // Shared rAF-coalesced pointer hover handler with cached stage/panel rects (zero per-move layout reads).
    function bindWerkChartHover(hit, stage, panelEl, W, H, L, plotW, onSample, onLeave) {
      var stageRect = null, panelRect = null, lastB = -1, pendingX = 0;
      function updateRects() {
        stageRect = stage.getBoundingClientRect ? stage.getBoundingClientRect() : null;
        panelRect = panelEl.getBoundingClientRect ? panelEl.getBoundingClientRect() : null;
      }
      function commitMove() {
        werkChartRaf = null;
        var sw = (stageRect && stageRect.width) || W, sLeft = (stageRect && stageRect.left) || 0;
        var b = Math.max(0, Math.min(55, Math.round((((pendingX - sLeft) * W / sw) - L) / plotW * 56 - 0.5)));
        if (b === lastB) return;
        lastB = b;
        onSample(b, stageRect, panelRect);
      }
      function schedule(clientX) {
        pendingX = clientX;
        if (typeof window.requestAnimationFrame !== "function") { commitMove(); return; }
        if (werkChartRaf === null) werkChartRaf = window.requestAnimationFrame(commitMove);
      }
      hit.addEventListener("pointerenter", function (ev) { updateRects(); if (ev && typeof ev.clientX === "number") schedule(ev.clientX); });
      hit.addEventListener("pointermove", function (ev) { if (!ev || typeof ev.clientX !== "number") return; if (!stageRect || !stageRect.width) updateRects(); schedule(ev.clientX); });
      hit.addEventListener("pointerleave", function () { cancelWerkRaf(); lastB = -1; onLeave(); });
    }
    function buildWerkSeg(cls, btnCls, ariaLabel, items, activeVal, attrName, onPick) {
      var seg = el("div", cls);
      seg.setAttribute("role", "tablist"); seg.setAttribute("aria-label", ariaLabel);
      items.forEach(function (cfg) {
        var on = activeVal === cfg[0], b = el("button", btnCls + " up-w-focus" + (on ? " is-on" : ""), t(cfg[1]));
        b.type = "button"; b.setAttribute("role", "tab"); b.setAttribute(attrName, cfg[0]); b.setAttribute("data-werk-focus", attrName + cfg[0]); b.setAttribute("aria-selected", String(on));
        b.addEventListener("click", function (ev) { if (ev && ev.stopPropagation) ev.stopPropagation(); onPick(cfg[0]); });
        seg.appendChild(b);
      });
      return seg;
    }

    function werkArcPath(cx, cy, r0, r1, a0, a1) {
      var large = (a1 - a0) > Math.PI ? 1 : 0;
      function p(r, a) { return [cx + r * Math.sin(a), cy - r * Math.cos(a)]; }
      function f(v) { return v.toFixed(2); }
      var s0 = p(r1, a0), e0 = p(r1, a1), s1 = p(r0, a1), e1 = p(r0, a0);
      return "M" + f(s0[0]) + " " + f(s0[1]) + "A" + r1 + " " + r1 + " 0 " + large + " 1 " + f(e0[0]) + " " + f(e0[1]) +
        "L" + f(s1[0]) + " " + f(s1[1]) + "A" + r0 + " " + r0 + " 0 " + large + " 0 " + f(e1[0]) + " " + f(e1[1]) + "Z";
    }

    function werkModelValue(model) {
      return werkMetric === "cost" ? werkCostText(model.summary) : werkTok(model.summary.tok);
    }
    function werkModelShare(model, total) {
      return werkShare(werkMetric === "tok" ? model.summary.tok : model.summary.known ? model.summary.cost : null, total);
    }
    function werkModelTitle(model) {
      return [t("werkChipHint", model.title)].concat(werkHarnessRows(model.summary), werkSourceRows(model.summary))
        .map(function (r) { return typeof r === "string" ? r : r.l + " " + r.v; }).join("\n");
    }
    function werkEmptyLabel(sc) {
      if (!sc.models.length) return t("werkNoSpend");
      return werkMetric === "tok" ? t("colTokens") + " 0" : t("colCost") + " " + werkCostText(sc.chartTotal);
    }

    function buildWerkDonut(sc, vals, tipEl, panelEl, onHover, onPin) {
      var size = 106, thick = 17, r1 = size / 2 - 3, r0 = r1 - thick;
      var svg = svgNode("svg", { "class": "up-w-dsvg", viewBox: "0 0 " + size + " " + size, width: size, height: size, role: "img", "aria-label": t("werkDonutTitle") });
      var tot = werkSum(vals), nz = 0;
      for (var i = 0; i < vals.length; i++) if (tot > 0 && vals[i] / tot > 0.0005) nz++;
      var gap = nz > 1 ? 0.03 : 0, TAU = Math.PI * 2, acc = 0, paths = [];
      sc.models.forEach(function (M, idx) {
        var frac = tot > 0 ? vals[idx] / tot : 0;
        var p = svgNode("path", { "class": "up-w-dslice", "data-m": idx, fill: "var(--" + M.k + ")" });
        if (frac > 0.0005) {
          var s = acc * TAU + gap / 2, e = (acc + frac) * TAU - gap / 2;
          if (e - s < 0.01) e = s + 0.01;
          if (e - s > TAU - 0.0005) e = s + TAU - 0.0005;
          p.setAttribute("d", werkArcPath(size / 2, size / 2, r0, r1, s, e));
        }
        acc += frac;
        p.addEventListener("pointerenter", function (ev) {
          var pr = panelEl.getBoundingClientRect ? panelEl.getBoundingClientRect() : null;
          onHover(idx);
          fillWerkTip(tipEl, M.title, [
            { mk: M.k, l: werkMetric === "cost" ? t("colCost") : t("colTokens"), v: werkModelValue(M) },
            { l: t("werkDonutShare"), v: werkModelShare(M, tot) }
          ].concat(werkHarnessRows(M.summary), werkSourceRows(M.summary)));
          var cw = (pr && pr.width) || panelEl.clientWidth || 260, ch = (pr && pr.height) || panelEl.clientHeight || 220;
          positionWerkTip(tipEl, cw, ch, (ev && pr && pr.width) ? (ev.clientX - pr.left) : cw / 2, (ev && pr && pr.height) ? (ev.clientY - pr.top) : 60);
        });
        p.addEventListener("pointerleave", function () { onHover(null); tipEl.hidden = true; });
        p.addEventListener("click", function (ev) { if (ev && ev.stopPropagation) ev.stopPropagation(); onPin(idx); });
        svg.appendChild(p);
        paths.push(p);
      });
      var t1 = svgNode("text", { x: size / 2, y: size / 2 - 3, "class": "up-w-dc1" });
      var t2 = svgNode("text", { x: size / 2, y: size / 2 + 12, "class": "up-w-dc2" });
      svg.appendChild(t1); svg.appendChild(t2);
      return {
        svg: svg,
        center: function (a, b) {
          t1.textContent = a;
          t2.textContent = b;
          t1.style.fontSize = Math.min(9, 90 / a.length) + "px";
          t2.style.fontSize = Math.min(13.5, 94 / b.length) + "px";
        },
        setHi: function (k) {
          paths.forEach(function (p, idx) { toggleCls(p, "is-dim", k !== null && idx !== k); toggleCls(p, "is-hi", k !== null && idx === k); });
        }
      };
    }

