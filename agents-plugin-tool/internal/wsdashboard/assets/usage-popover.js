    /* ---- Popover header, Group 1/2 rows, collapsible sessions drawer, actions, and lifecycle ---- */
    var CHEV_PATH = ["M6 9l6 6 6-6"];
    var CHECK_PATH = ["M5 12.5l4.5 4.5L19 7.5"];
    var WARN_PATH = ["M12 8v5", "M12 16.5v.5"];
    var REFRESH_PATH = ["M21 12a9 9 0 1 1-2.64-6.36", "M21 3v6h-6"];
    var HELP_PATH = ["M12 22a10 10 0 1 0 0-20 10 10 0 0 0 0 20z", "M9.09 9a3 3 0 0 1 5.83 1c0 2-3 3-3 3", "M12 17h.01"];

    function drawSync(now) {
      if (!popover) return;
      var node = popover.querySelector(".up-sync"), txtEl = popover.querySelector(".up-sync-t");
      if (!node || !txtEl) return;
      var tone = "ok", txt = t("syncOk"), staleMax = 0;
      (data.entries || []).forEach(function (e) {
        active(e, now).forEach(function (w) {
          var at = observation(w, e);
          if (stale(at, now)) staleMax = Math.max(staleMax, Math.round((now - at) / 60000));
        });
      });
      if (refreshing) { tone = "busy"; txt = t("syncBusy"); }
      else if (loadError) { tone = "err"; txt = t("syncErr"); }
      else if (staleMax > 0) { tone = "warn"; txt = t("syncStale", staleMax); }
      node.setAttribute("data-tone", tone);
      node.title = txt;
      txtEl.textContent = txt;
    }
    function renderLegend() {
      if (!popover) return;
      var L = popover.querySelector(".up-legend");
      if (!L) return;
      L.textContent = "";
      function item(inner, heading, desc) {
        var wrap = el("span"), v = svgNode("svg", { viewBox: "0 0 34 14", "aria-hidden": "true" });
        inner(v); wrap.appendChild(v);
        var txt = el("span");
        txt.appendChild(el("b", "", heading + " "));
        txt.appendChild(doc.createTextNode ? doc.createTextNode(desc) : el("span", "", desc));
        wrap.appendChild(txt); L.appendChild(wrap);
      }
      var ln = function (v, a) { v.appendChild(svgNode("path", Object.assign({ "class": "up-ln", "stroke-width": 1.2 }, a))); };
      if (mode === "progress") {
        item(function (v) { ln(v, { d: "M2 12L32 2", "stroke-dasharray": "4 4" }); }, t("ideal"), "");
        item(function (v) { v.appendChild(svgNode("polygon", { points: "2,12 32,2 2,2", fill: "var(--wb-fail)", opacity: "0.22" })); }, "", t("legendExcess"));
        item(function (v) { v.appendChild(svgNode("rect", { x: 4, y: 1, width: 26, height: 12, rx: 3, fill: "var(--k-claude)" })); }, "", t("legendPin"));
        item(function (v) {
          v.appendChild(svgNode("path", { d: "M2 9H12", stroke: "var(--wb-muted-fg)", "stroke-width": 2, fill: "none" }));
          v.appendChild(svgNode("path", { d: "M12 9L26 5", stroke: "var(--wb-muted-fg)", "stroke-width": 2, fill: "none", "stroke-dasharray": "4 3" }));
        }, t("estimated"), "");
        item(function (v) {
          v.appendChild(svgNode("circle", { cx: 17, cy: 7, r: 5.2, fill: "none", stroke: "var(--wb-warn-ink)", "stroke-width": 1.4 }));
          v.appendChild(svgNode("path", { d: "M17 4.5V7l1.8 1.1", fill: "none", stroke: "var(--wb-warn-ink)", "stroke-width": 1.4, "stroke-linecap": "round" }));
        }, "", t("legendClock"));
        item(function (v) { v.appendChild(svgNode("circle", { cx: 17, cy: 7, r: 4, fill: "var(--k-codex)" })); }, "", t("legendFocus"));
      } else {
        item(function (v) { ln(v, { d: "M17 1V13", "stroke-dasharray": "2 3" }); }, t("now"), t("nowTitle"));
        item(function (v) {
          v.appendChild(svgNode("rect", { x: 2, y: 3, width: 30, height: 8, rx: 4, fill: "var(--k-claude)", opacity: "0.25" }));
          v.appendChild(svgNode("rect", { x: 2, y: 3, width: 14, height: 8, rx: 4, fill: "var(--k-claude)" }));
        }, "", t("legendGantt"));
        item(function (v) {
          v.appendChild(svgNode("rect", { x: 2, y: 3, width: 30, height: 8, rx: 4, fill: "var(--k-claude)", opacity: "0.25" }));
          v.appendChild(svgNode("rect", { x: 2, y: 3, width: 10, height: 8, fill: "var(--k-claude)" }));
          v.appendChild(svgNode("rect", { x: 12, y: 3, width: 12, height: 8, fill: "var(--wb-fail)" }));
        }, "", t("legendGanttOver"));
        item(function (v) { v.appendChild(svgNode("text", { x: 2, y: 10, fill: "var(--wb-muted-fg)", "class": "up-lg-txt" }, "\u21bb 42m")); }, "", t("legendReset"));
        item(function (v) { ln(v, { d: "M2 12L32 2", "stroke-dasharray": "4 4" }); }, t("ideal"), "");
        item(function (v) { v.appendChild(svgNode("path", { d: "M2 9L30 4", stroke: "var(--k-claude)", "stroke-width": 2, fill: "none", "stroke-dasharray": "4 3" })); }, "", t("legendPreview"));
      }
    }
    function buildNumCell(s, kind, now, extraCls, extraAttrs) {
      var cls = "up-nc" + (extraCls ? " " + extraCls : "") + (s && s.old ? " is-stale" : "") + (s && s.disabled ? " usage-disabled" : "");
      var cell = el("div", cls);
      cell.setAttribute("data-kind", kind);
      Object.keys(extraAttrs || {}).forEach(function (k) { cell.setAttribute(k, extraAttrs[k]); });
      if (!s) {
        var emptyTop = el("div", "up-nc-t");
        emptyTop.appendChild(el("span", "up-nc-k", kind === "five_hour" ? "5H" : "7D"));
        emptyTop.appendChild(el("span", "up-nc-n dim", "—"));
        cell.appendChild(emptyTop);
        return cell;
      }
      var top = el("div", "up-nc-t");
      top.appendChild(el("span", "up-nc-k", kind === "five_hour" ? "5H" : "7D"));
      top.appendChild(el("span", "up-nc-n", s.noRecent && !s.isPreview && !s.at ? "—" : Math.round(s.pct) + "%"));
      if (s.delta !== null) {
        top.appendChild(el("span", "up-nc-p " + (s.delta > 0 ? "over" : s.delta < 0 ? "under" : ""), signedDelta(s.delta)));
      }
      if (s.disabled) top.appendChild(el("span", "up-pill sm", t("disabled")));
      if (s.isPreview) {
        top.appendChild(el("span", "up-nc-age", previewAgeText(s.at, now)));
      } else if (s.old) {
        var ck = clock("up-nc-clk");
        ck.appendChild(svgNode("title", {}, t("staleMin", Math.max(1, Math.round((now - s.at) / 60000)))));
        top.appendChild(ck);
      }
      var rs = el("span", "up-nc-r", "\u21bb " + shortResetText(s.w, now));
      rs.title = t("resets", s.knownReset ? new Date(s.reset).toLocaleString(locale()) : t("unknown"));
      top.appendChild(rs);
      cell.appendChild(top);
      var mg = el("div", "up-mg");
      setVar(mg, "--kc", "var(--k-" + s.def.k + ")");
      var elPct = s.elapsedNow !== null ? s.elapsedNow * 100 : 0;
      var p = Math.max(0, Math.min(100, s.pct));
      var f1 = el("i", "f1");
      f1.style.width = (s.knownReset ? Math.min(p, elPct) : p).toFixed(1) + "%";
      mg.appendChild(f1);
      if (s.knownReset && p > elPct) {
        var f2 = el("i", "f2");
        f2.style.left = elPct.toFixed(1) + "%";
        f2.style.width = (p - elPct).toFixed(1) + "%";
        mg.appendChild(f2);
      }
      if (s.knownReset) {
        var nw = el("i", "nw");
        nw.style.left = elPct.toFixed(1) + "%";
        mg.appendChild(nw);
      }
      cell.appendChild(mg);
      return cell;
    }
    function cancelHoverRaf() {
      if (hoverRaf !== null && typeof window.cancelAnimationFrame === "function") {
        window.cancelAnimationFrame(hoverRaf);
      }
      hoverRaf = null;
      pendingHoverTarget = null;
    }
    function buildWerkSlimBar() {
      var bar = el("div", "up-w-slim");
      var title = bar.appendChild(el("span", "up-w-slim-title"));
      title.appendChild(el("span", "up-grp-n", "\u2461"));
      title.appendChild(el("span", "", t("werkSlimTitle")));
      bar.appendChild(el("span", "up-w-slim-desc", t("werkSlimDesc")));
      bar.appendChild(el("span", "up-rsp"));
      var cta = bar.appendChild(el("a", "up-w-ghost", t("werkSlimCta")));
      cta.href = "/settings?section=account";
      if (openSettings) cta.addEventListener("click", function (e) {
        if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button) return;
        e.preventDefault();
        e.stopPropagation();
        openAccountSettings(cta);
      });
      return bar;
    }
    function syncWerkSlimLayout(g1Visible, g2Visible) {
      var isWerkSlim = !!(g1Visible && g2Visible && !hasGroup2Data());
      var bodyGrid = popover.querySelector(".up-body-grid");
      var bottomSplit = popover.querySelector(".up-bottom-split");
      var col1 = popover.querySelector(".up-col1");
      var col2 = popover.querySelector(".up-col2");
      var grp2 = popover.querySelector(".up-grp2");
      var sessEl = popover.querySelector(".up-sess");
      if (isWerkSlim) {
        if (sessEl && col2 && sessEl.parentNode !== col2) col2.appendChild(sessEl);
        if (grp2 && bodyGrid && (grp2.parentNode !== bodyGrid || bodyGrid.lastChild !== grp2)) bodyGrid.appendChild(grp2);
        toggleCls(grp2, "is-werk-slim", true);
        if (grp2 && !grp2.querySelector(".up-w-slim")) grp2.appendChild(buildWerkSlimBar());
        if (bottomSplit) bottomSplit.setAttribute("data-after-werk", "empty");
        if (col2) col2.hidden = !sessEl || !!sessEl.hidden;
      } else {
        if (grp2) {
          toggleCls(grp2, "is-werk-slim", false);
          var slim = grp2.querySelector(".up-w-slim");
          if (slim && slim.parentNode) slim.parentNode.removeChild(slim);
          if (col2 && grp2.parentNode !== col2) col2.insertBefore(grp2, col2.firstChild || (col2.children && col2.children[0]) || null);
        }
        if (sessEl && col1 && sessEl.parentNode !== col1) col1.appendChild(sessEl);
        if (bottomSplit && typeof bottomSplit.removeAttribute === "function") bottomSplit.removeAttribute("data-after-werk");
        if (col2) col2.hidden = !g2Visible;
      }
      if (bottomSplit) {
        var splitCols = (col1 && !col1.hidden ? 1 : 0) + (col2 && !col2.hidden ? 1 : 0);
        bottomSplit.setAttribute("data-split", String(splitCols <= 1 ? 1 : 2));
      }
    }
    function drawPopover() {
      if (!popover || !shown) return;
      cancelHoverRaf();
      cancelWerkRaf();
      cancelHold();
      clearHoldTip();
      lastHoverTarget = null;
      var now = Date.now();
      var scroll = popover.querySelector(".up-scroll");
      var bodyGrid = popover.querySelector(".up-body-grid");
      var chartsBox = popover.querySelector(".up-charts");
      var emptyBox = popover.querySelector(".up-empty-state");
      var col1 = popover.querySelector(".up-col1");
      var grp2 = popover.querySelector(".up-grp2");
      var sessEl = popover.querySelector(".up-sess");
      var pinnedBox = popover.querySelector(".up-pinned");
      var tabsWrap = popover.querySelector(".up-tabs-unified");
      var tabSep = popover.querySelector(".up-tab-sep");
      var seg = popover.querySelector(".up-axis-seg");
      var tokenSeg = popover.querySelector(".up-token-seg");
      var legendBtn = popover.querySelector(".up-legend-btn");
      var legendBox = popover.querySelector(".up-legend");
      drawSync(now);
      var rawLayout = computePopoverLayout();
      var layout = rawLayout === "tabbed" ? "wide" : rawLayout;
      werkLastLayout = layout;
      if (werkFilter !== null && !werkHasHistory(werkFilter)) werkFilter = null;
      if (layout === "empty" || layout === "single" || layout === "matrix-only") {
        werkPinKey = null;
        // Empty and token-only layouts can skip drawGroup2 entirely.
        clearWerkCard();
      }
      if (layout === "empty") {
        syncWerkSlimLayout(false, false);
        chartCache = null;
        rowCache = null;
        lastAppliedVisSig = null;
        popover.setAttribute("data-cols", "0");
        popover.setAttribute("data-layout", "empty");
        clearTokenView();
        if (pinnedBox) { pinnedBox.hidden = true; pinnedBox.textContent = ""; }
        if (seg) seg.hidden = true;
        if (tokenSeg) tokenSeg.hidden = true;
        if (tabSep) tabSep.hidden = true;
        if (tabsWrap) tabsWrap.hidden = true;
        if (legendBtn) legendBtn.hidden = true;
        if (legendBox) legendBox.hidden = true;
        if (scroll) scroll.hidden = true;
        if (emptyBox) {
          emptyBox.hidden = false;
          emptyBox.textContent = loadError ? t("unavailable") : t("notLoggedIn");
        }
        place();
        return;
      }
      var view = tokenViews.has(mode) ? mode : layout === "matrix-only" ? "matrix" : null;
      popover.setAttribute("data-cols", String(Math.max(1, activeGroupDefs().length)));
      popover.setAttribute("data-layout", view ? "token" : layout);
      if (emptyBox) emptyBox.hidden = true;
      if (scroll) scroll.hidden = false;
      var g1Visible = !view && (layout === "wide" || layout === "single");
      var g2Visible = !view && (layout === "wide" || layout === "single" || layout === "werk-only");
      if (chartsBox) chartsBox.hidden = !g1Visible;
      if (col1) col1.hidden = !g1Visible;
      if (grp2) grp2.hidden = !g2Visible;
      if (bodyGrid) bodyGrid.hidden = !g1Visible && !g2Visible;
      if (seg) seg.hidden = view ? layout === "matrix-only" : !g1Visible;
      if (tokenSeg) tokenSeg.hidden = !view && !hasTokenMatrixData();
      if (tabSep) tabSep.hidden = !seg || seg.hidden || !tokenSeg || tokenSeg.hidden;
      if (tabsWrap) tabsWrap.hidden = (!seg || seg.hidden) && (!tokenSeg || tokenSeg.hidden);
      syncUsageMode(view || mode);
      if (view) {
        focusKey = null;
        focusLocked = false;
        legendOpen = false;
        if (legendBtn) legendBtn.setAttribute("aria-expanded", "false");
      }
      if (legendBtn) legendBtn.hidden = !g1Visible;
      if (legendBox) legendBox.hidden = !g1Visible || !legendOpen;
      // Account rows are rebuilt in drawGroup1, so mouseleave/blur on a replaced
      // row will never fire and the previewed slot may have become active or gone.
      previewState = null;
      var deferCharts = !view && hasResizeObserver && (popover.hidden || !(popover.clientWidth > 0));
      var isWerkSlim = g1Visible && g2Visible && !hasGroup2Data();
      if (g1Visible && !sessUserTouched) sessOpen = isWerkSlim;
      if (g1Visible) {
        if (!deferCharts) drawCharts(now);
        drawGroup1(now);
      } else {
        chartCache = null;
        rowCache = null;
        if (sessEl) { sessEl.hidden = true; toggleCls(sessEl, "open", false); }
      }
      if (g2Visible) {
        drawGroup2(now, deferCharts);
      }
      syncWerkSlimLayout(g1Visible, g2Visible);
      if (view) {
        drawTokenView(view, now);
      } else {
        clearTokenView();
        if (pinnedBox) { pinnedBox.hidden = true; pinnedBox.textContent = ""; }
        applyVisualState();
      }
      place();
      armReset();
    }
    function showTopBanner(text, isErr) {
      if (!popover) return;
      var b = popover.querySelector(".up-banner");
      if (!b) return;
      b.className = "up-banner" + (isErr ? " err" : "");
      b.textContent = text;
      b.hidden = false;
      place();
      if (bannerTimer !== null) window.clearTimeout(bannerTimer);
      bannerTimer = window.setTimeout(function () {
        bannerTimer = null;
        if (b) { b.hidden = true; place(); }
      }, 4500);
    }
    function setRowBanner(harness, text, tone) {
      banners[harness] = { text: text, tone: tone || "" };
      if (rowBannerTimers[harness]) window.clearTimeout(rowBannerTimers[harness]);
      rowBannerTimers[harness] = window.setTimeout(function () {
        delete banners[harness];
        delete rowBannerTimers[harness];
        if (shown) drawPopover();
      }, 7000);
    }
    var rmState = { open: false, slotId: "default", slotLabel: "Codex", opener: null, loading: false, refreshing: false, fetchError: null, consumingCreditId: null, feedback: null, fetchSeq: 0 };
    var rmUi = null, rmHoldDelegate = null, rmReadSeq = Object.create(null);
    function closeResetsModal(restoreFocus) {
      if (!rmState.open) return false;
      var hc = wsHC(); if (hc && hc.cancelAll) hc.cancelAll();
      var sid = rmState.slotId, opener = rmState.opener;
      rmState.open = false; rmState.opener = null; rmState.fetchError = rmState.feedback = null;
      if (rmUi && rmUi.backdrop) {
        rmUi.backdrop.hidden = true;
        rmUi.dialog.hidden = true;
      }
      if (restoreFocus && popover) {
        var btns = queryAll(popover, "up-rst-btn").filter(function (b) { return b.getAttribute("data-resets-slot-id") === sid; });
        var target = (btns[0] && btns[0].isConnected !== false ? btns[0] : null) || opener;
        if (target && target.focus) target.focus();
      }
      return true;
    }
    function renderResetModalSafe() {
      if (!rmState.open) return;
      var hc = wsHC();
      if (hc && hc.isHolding && hc.isHolding()) { rmState.deferredRender = true; return; }
      rmState.deferredRender = false;
      renderResetModal(rmUi, rmState);
    }
    function fetchCodexResets(slotId, force) {
      var sid = slotId || "default", seq = ++rmState.fetchSeq;
      var readSeq = rmReadSeq[sid] = (rmReadSeq[sid] || 0) + 1;
      if (force) rmState.refreshing = true; else rmState.loading = true;
      rmState.fetchError = null;
      if (rmState.open && rmState.slotId === sid) renderResetModalSafe();
      return rmJsonFetch("/rail/usage/codex-resets?slot_id=" + encodeURIComponent(sid) + (force ? "&refresh=1" : ""),
        { headers: force ? { "X-WS-Usage-Refresh": "1" } : {} }, function (e, s) { return resetErrorText(e, s, false); }).then(function (snap) {
        if (readSeq !== rmReadSeq[sid]) return;
        if (snap && typeof snap === "object") applyResetSnapshot(sid, snap);
        if (seq !== rmState.fetchSeq || rmState.slotId !== sid) return;
        rmState.loading = rmState.refreshing = false; rmState.fetchError = null;
        renderResetModalSafe();
      }).catch(function (err) {
        if (readSeq !== rmReadSeq[sid] || seq !== rmState.fetchSeq || rmState.slotId !== sid) return;
        rmState.loading = rmState.refreshing = false;
        rmState.fetchError = (err && err.message && err.message !== "Failed to fetch" && !/network/i.test(err.message)) ? err.message : tr("js.usage.rst_err_unavailable");
        renderResetModalSafe();
      });
    }
    function consumeCodexReset(slotId, creditId) {
      var sid = slotId || "default", epoch = accountEpoch;
      if (rmState.consumingCreditId || !creditId) return Promise.resolve();
      // Redemption retires reads before they can update cache, badges or modal state.
      rmReadSeq[sid] = (rmReadSeq[sid] || 0) + 1;
      if (rmState.slotId === sid) rmState.loading = rmState.refreshing = false;
      rmState.consumingCreditId = creditId; rmState.feedback = rmState.fetchError = null;
      if (rmState.open && rmState.slotId === sid) renderResetModal(rmUi, rmState);
      return rmJsonFetch("/rail/usage/codex-resets/consume",
        { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ slot_id: sid, credit_id: creditId }) },
        function (e, s) { return resetErrorText(e, s, true); }).then(function (res) {
        rmState.consumingCreditId = null;
        if (res && res.resets && typeof res.resets === "object") applyResetSnapshot(sid, res.resets);
        if (epoch === accountEpoch && Array.isArray(res?.usage?.entries)) { loadError = false; applyUsagePayload(res.usage); drawFooter(); drawPopover(); }
        else refresh(false);
        if (rmState.open && rmState.slotId === sid) { rmState.feedback = resetOutcomeMeta(res && res.outcome); renderResetModal(rmUi, rmState); }
      }).catch(function (err) {
        rmState.consumingCreditId = null;
        var reFetch = err && (err.errCode === "credential_changed" || err.errCode === "reset_credits_not_loaded");
        if (reFetch && rmState.open && rmState.slotId === sid) fetchCodexResets(sid, true);
        if (rmState.open && rmState.slotId === sid) {
          var msg = (err && err.message && err.message !== "Failed to fetch" && !/network/i.test(err.message)) ? err.message : tr("js.usage.rst_consume_err_failed", tr("js.usage.unknown"));
          rmState.feedback = { tone: reFetch ? "warn" : "err", text: msg };
          renderResetModal(rmUi, rmState);
        }
      });
    }
    function openResetsModal(slotId, slotName, openerEl) {
      if (!popover) return;
      if (!rmUi || rmUi.backdrop.parentNode !== popover) {
        rmUi = buildResetModalDom(function () { if (!rmState.consumingCreditId) fetchCodexResets(rmState.slotId, true); }, function () { closeResetsModal(true); });
        if (rmHoldDelegate && rmHoldDelegate.destroy) rmHoldDelegate.destroy();
        rmHoldDelegate = wireResetModal(doc, rmUi, rmState, tr, renderResetModalSafe, consumeCodexReset, function () { closeResetsModal(true); });
        popover.appendChild(rmUi.backdrop);
      }
      rmState.open = true; rmState.slotId = slotId || "default"; rmState.slotLabel = slotName || "Codex";
      rmState.opener = openerEl || null; rmState.fetchError = rmState.feedback = null;
      rmUi.backdrop.hidden = false;
      rmUi.dialog.hidden = false;
      renderResetModal(rmUi, rmState);
      if (rmUi.dialog && rmUi.dialog.focus) rmUi.dialog.focus();
      fetchCodexResets(rmState.slotId, false);
    }
    // A poll started before a switch cannot satisfy its refresh.
    var accountEpoch = 0;
    function refresh(force) {
      if (pending) {
        if (force) forceQueued = true;
        return pending;
      }
      var epoch = accountEpoch;
      forceQueued = false;
      refreshing = true;
      if (shown) drawSync(Date.now());
      pending = window.fetch("/rail/usage?history=1" + (force ? "&refresh=1" : ""), {
        credentials: "same-origin", cache: "no-store",
        headers: force ? { "X-WS-Usage-Refresh": "1" } : {}
      }).then(function (r) {
        if (!r.ok) throw new Error("usage unavailable");
        return r.json();
      }).then(function (next) {
        if (epoch !== accountEpoch) return;
        loadError = false;
        applyUsagePayload(next);
        refreshing = false;
        drawFooter();
        drawPopover();
        if (force) followUp();
      }).catch(function () {
        if (epoch !== accountEpoch) return;
        loadError = true;
        refreshing = false;
        data.entries.forEach(function (entry) { entry.status = "usage unavailable"; });
        drawPopover();
      }).then(function () {
        pending = null;
        if (epoch !== accountEpoch || (forceQueued && !force)) return refresh(forceQueued);
      });
      return pending;
    }
    function clearFollowUps() {
      followUps.forEach(function (id) { window.clearTimeout(id); });
      followUps = [];
    }
    function followUp() {
      clearFollowUps();
      if (!shown) return;
      followUps = [2000, 11000, 32000].map(function (ms) {
        return window.setTimeout(function () { if (shown && !doc.hidden) refresh(false); }, ms);
      });
    }
    function fetchAccountStatus() {
      if (!switcherOn) return Promise.resolve();
      if (accountPending) return accountPending;
      var epoch = accountEpoch;
      accountPending = window.fetch("/api/account/status", { credentials: "same-origin", cache: "no-store" }).then(function (r) {
        if (!r.ok) return null;
        return r.json();
      }).then(function (next) {
        if (epoch !== accountEpoch) return;
        accountData = next && typeof next === "object" && typeof next.loopback_peer === "boolean" ? next : null;
        drawFooter();
        drawPopover();
      }).catch(function () {
        if (epoch !== accountEpoch) return;
        accountData = null;
        drawPopover();
      }).then(function () {
        accountPending = null;
        if (shown && epoch !== accountEpoch) return fetchAccountStatus();
      });
      return accountPending;
    }
    function postAccountSwitch(path, body, onSuccess, onFail) {
      if (switchBusy) return;
      switchBusy = true;
      drawPopover();
      window.fetch("/api/account/" + path, {
        method: "POST", credentials: "same-origin", cache: "no-store",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body)
      }).then(function (r) {
        return r.json().catch(function () { return {}; }).then(function (res) {
          if (!r.ok) throw new Error(res.error || "switch_failed");
          return res;
        });
      }).then(function (res) {
        confirmConv = null;
        accountEpoch++;
        if (onSuccess) onSuccess(res);
        return Promise.all([fetchAccountStatus(), refresh(false)]);
      }).catch(function () {
        if (onFail) onFail();
        else showTopBanner(t("switchFailed"), true);
      }).then(function () {
        switchBusy = false;
        busyHarness = null;
        busySlotId = null;
        drawPopover();
      });
    }
    function switchHarnessSlot(harness, slotId) {
      busyHarness = harness;
      busySlotId = slotId;
      delete banners[harness];
      postAccountSwitch("slots/switch", { harness: harness, slot_id: slotId }, function (res) {
        var msg = res && res.queued_count > 0 ? t("switchedDefault", res.queued_count) : t("switchedDefaultOnly");
        setRowBanner(harness, msg, "");
        swapHarness = harness;
        if (swapTimer) window.clearTimeout(swapTimer);
        swapTimer = window.setTimeout(function () { swapHarness = null; swapTimer = null; }, 900);
      }, function () {
        setRowBanner(harness, t("switchFailed"), "warn");
      });
    }
    function switchSessionSlot(conv, slotId, modeVal) {
      postAccountSwitch("slots/switch", { conversation_id: conv.id, slot_id: slotId, mode: modeVal }, function () {
        showTopBanner(modeVal === "now" ? t("switchedNow") : t("switchedQueued"), false);
      }, function () {
        showTopBanner(t("switchFailed"), true);
      });
    }
    function syncUsageMode(selected) {
      queryAll(popover, "up-as-opt").forEach(function (btn) {
        var on = getAttr(btn, "data-v") === selected;
        toggleCls(btn, "is-on", on);
        btn.setAttribute("aria-selected", String(on));
      });
    }
    function setMode(nextMode) {
      var isToken = tokenViews.has(nextMode);
      if (!isToken && nextMode !== "progress" && nextMode !== "timeline") return;
      var wasToken = tokenViews.has(mode);
      mode = nextMode;
      if (!popover || !shown) return;
      if (isToken || wasToken || werkLastLayout === "matrix-only") {
        drawPopover();
        return;
      }
      syncUsageMode(mode);
      if (popover.querySelector(".up-col1").hidden) return;
      drawCharts(Date.now());
      if (legendOpen) renderLegend();
      applyVisualState();
      place();
    }
    function closestEl(target, matcher) {
      var cur = target;
      while (cur && cur !== popover) {
        if (matcher(cur)) return cur;
        cur = cur.parentNode;
      }
      return null;
    }
    function hasAnyClass(node, list) {
      var cls = (node && node.className && typeof node.className === "string") ? node.className.split(/\s+/) :
        (node && typeof node.getAttribute === "function" ? (node.getAttribute("class") || "").split(/\s+/) : []);
      for (var i = 0; i < list.length; i++) {
        if (cls.indexOf(list[i]) >= 0) return true;
      }
      return false;
    }
    function makePopover(onPlace, onClose) {
      var rawPlace = onPlace || function () {};
      place = function () {
        rawPlace();
        if (popover) {
          lastPlacedW = popover.offsetWidth || 0;
          lastPlacedH = popover.offsetHeight || 0;
        }
      };
      var box = el("div", "rpop usage-pop");
      box.hidden = true;
      box.tabIndex = -1;
      box.setAttribute("role", "dialog");
      box.setAttribute("aria-label", t("heading"));

      // Header
      var hd = el("div", "up-hd");
      hd.appendChild(el("span", "up-title", t("heading")));
      var sync = el("span", "up-sync");
      sync.setAttribute("data-tone", "ok");
      sync.appendChild(el("span", "up-sdot"));
      sync.appendChild(el("span", "up-sync-t", t("syncOk")));
      hd.appendChild(sync);

      function makeModeGroup(cls, modes) {
        var seg = el("div", cls);
        seg.setAttribute("role", "tablist");
        seg.hidden = true;
        modes.forEach(function (cfg) {
          var b = tmButton("up-as-opt", t(cfg[1]), function (ev) {
            if (ev && ev.stopPropagation) ev.stopPropagation();
            setMode(cfg[0]);
          });
          b.setAttribute("role", "tab");
          b.setAttribute("data-v", cfg[0]);
          b.setAttribute("aria-selected", "false");
          seg.appendChild(b);
        });
        return seg;
      }
      var tabsWrap = el("nav", "up-tabs-unified");
      tabsWrap.setAttribute("aria-label", t("heading"));
      tabsWrap.hidden = true;
      tabsWrap.appendChild(makeModeGroup("up-axis-seg", [["progress", "modeProgress"], ["timeline", "modeTimeline"]]));
      var tabSep = el("span", "up-tab-sep");
      tabSep.setAttribute("aria-hidden", "true");
      tabSep.hidden = true;
      tabsWrap.appendChild(tabSep);
      tabsWrap.appendChild(makeModeGroup("up-token-seg", Array.from(tokenViews, function (entry) {
        return [entry[0], entry[1].label];
      })));
      hd.appendChild(tabsWrap);
      hd.appendChild(el("span", "up-rsp"));

      var refreshBtn = el("button", "up-ibtn up-refresh-btn");
      refreshBtn.type = "button";
      refreshBtn.setAttribute("aria-label", t("refresh"));
      refreshBtn.title = t("refresh");
      refreshBtn.appendChild(svgIcon(REFRESH_PATH, "up-ic"));
      refreshBtn.addEventListener("click", function (ev) {
        if (ev && ev.stopPropagation) ev.stopPropagation();
        refresh(true);
        if (switcherOn) fetchAccountStatus();
      });
      hd.appendChild(refreshBtn);

      var legendId = "usage-legend-" + (++chartSerial);
      var legendBtn = el("button", "up-ibtn up-legend-btn");
      legendBtn.type = "button";
      legendBtn.setAttribute("aria-label", t("legend"));
      legendBtn.setAttribute("aria-expanded", "false");
      legendBtn.setAttribute("aria-controls", legendId);
      legendBtn.title = t("legend");
      legendBtn.appendChild(svgIcon(HELP_PATH, "up-ic"));
      legendBtn.addEventListener("click", function (ev) {
        if (ev && ev.stopPropagation) ev.stopPropagation();
        if (legendBtn.hidden) return;
        legendOpen = !legendOpen;
        legendBtn.setAttribute("aria-expanded", String(legendOpen));
        legendBox.hidden = !legendOpen;
        if (legendOpen) renderLegend();
        place();
      });
      hd.appendChild(legendBtn);

      if (switcherOn) {
        var manage = el("a", "usage-manage-link", t("manageAccounts"));
        manage.href = "/settings?section=account";
        if (openSettings) {
          manage.addEventListener("click", function (e) {
            if (e && (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button)) return;
            if (e && e.preventDefault) e.preventDefault();
            openSettings("/settings?section=account", manage);
          });
        }
        hd.appendChild(manage);
      }

      var close = el("button", "usage-close", "\u2715");
      close.type = "button";
      close.setAttribute("aria-label", t("close"));
      close.addEventListener("click", onClose);
      hd.appendChild(close);
      box.appendChild(hd);

      var topBanner = el("div", "up-banner");
      topBanner.setAttribute("role", "status");
      topBanner.hidden = true;
      box.appendChild(topBanner);

      var legendBox = el("div", "up-legend");
      legendBox.setAttribute("id", legendId);
      legendBox.hidden = true;
      box.appendChild(legendBox);

      var emptyBox = el("p", "usage-status up-empty-state");
      emptyBox.hidden = true;
      box.appendChild(emptyBox);

      var pinnedBox = el("div", "up-pinned");
      pinnedBox.hidden = true;
      box.appendChild(pinnedBox);

      var scroll = el("div", "up-scroll");
      var bodyGrid = el("div", "up-body-grid");
      bodyGrid.appendChild(el("div", "up-charts"));
      var bottomSplit = el("div", "up-bottom-split");
      var col1 = el("div", "up-col1");
      col1.appendChild(el("div", "up-grp1"));
      var col2 = el("div", "up-col2");
      var grp2 = el("div", "up-grp2");
      col2.appendChild(grp2);
      var sessEl = el("div", "up-sess");
      sessEl.hidden = true;
      col2.appendChild(sessEl);
      bottomSplit.appendChild(col1);
      bottomSplit.appendChild(col2);
      bodyGrid.appendChild(bottomSplit);
      scroll.appendChild(bodyGrid);
      var tokenHost = el("div", "up-token-view");
      tokenHost.hidden = true;
      scroll.appendChild(tokenHost);
      box.appendChild(scroll);

      // Hover, focus, lock, and Esc delegation (zero SVG re-render, rAF-coalesced mouseover)
      // Only live rows carry data-k; inactive account rows/blocks preview via their own listeners.
      var FOCUS_CLS = ["up-pin", "up-gl", "up-hr", "up-acct-row", "up-ag-subrow"];
      function applyHoverTarget(targetEl) {
        if (focusLocked || previewState) return;
        var target = closestEl(targetEl, function (n) {
          return hasAnyClass(n, FOCUS_CLS) && !!getAttr(n, "data-k") && getAttr(n, "tabindex") !== "-1";
        });
        var k = target ? getAttr(target, "data-k") : null;
        if (k !== focusKey) setFocus(k);
      }
      box.addEventListener("mouseover", function (e) {
        if (col1.hidden || focusLocked || previewState) return;
        var tNode = e && e.target;
        if (tNode === lastHoverTarget) return;
        lastHoverTarget = tNode;
        if (typeof window.requestAnimationFrame !== "function") {
          applyHoverTarget(tNode);
          return;
        }
        pendingHoverTarget = tNode;
        if (hoverRaf !== null) return;
        hoverRaf = window.requestAnimationFrame(function () {
          hoverRaf = null;
          var tEl = pendingHoverTarget;
          pendingHoverTarget = null;
          applyHoverTarget(tEl);
        });
      });
      box.addEventListener("mouseleave", function () {
        if (col1.hidden) return;
        cancelHoverRaf();
        lastHoverTarget = null;
        if (previewState) setPreview(null, null);
        if (!focusLocked && focusKey) setFocus(null);
      });
      box.addEventListener("focusin", function (e) {
        if (col1.hidden) return;
        var pin = closestEl(e && e.target, function (n) { return hasAnyClass(n, ["up-pin"]) && !!getAttr(n, "data-k") && getAttr(n, "tabindex") !== "-1"; });
        if (pin && !focusLocked && !previewState) setFocus(getAttr(pin, "data-k"));
      });
      box.addEventListener("keydown", function (e) {
        if (!e || col1.hidden) return;
        if (e.key === "Escape" && focusLocked) {
          if (e.preventDefault) e.preventDefault();
          if (e.stopPropagation) e.stopPropagation();
          unlockFocus();
          return;
        }
        var pin = closestEl(e.target, function (n) { return hasAnyClass(n, ["up-pin"]) && !!getAttr(n, "data-k"); });
        if (pin && (e.key === "Enter" || e.key === " ")) {
          if (e.preventDefault) e.preventDefault();
          toggleLock(getAttr(pin, "data-k"));
        }
      });
      box.addEventListener("click", function (e) {
        if (col1.hidden) return;
        var interactive = closestEl(e && e.target, function (n) {
          var tag = n && n.tagName ? String(n.tagName).toLowerCase() : "";
          return tag === "button" || tag === "a";
        });
        // A short tap on a hold target only shows the hold hint; it never toggles or unlocks focus.
        if (interactive || closestEl(e && e.target, function (n) { return getAttr(n, "data-hold-target") === "true"; })) return;
        var target = closestEl(e && e.target, function (n) {
          return hasAnyClass(n, FOCUS_CLS) && !!getAttr(n, "data-k") && getAttr(n, "tabindex") !== "-1";
        });
        if (target) toggleLock(getAttr(target, "data-k"));
        else if (focusLocked) unlockFocus();
      });

      var rzTimer = null;
      var winRzTimer = null;
      function onWinResize() {
        if (!shown) return;
        if (winRzTimer !== null) { window.clearTimeout(winRzTimer); winRzTimer = null; }
        winRzTimer = window.setTimeout(function () {
          winRzTimer = null;
          if (!shown) return;
          var rawNext = computePopoverLayout();
          var nextLayout = rawNext === "tabbed" ? "wide" : rawNext;
          if (nextLayout !== werkLastLayout) {
            drawPopover();
          } else {
            place();
          }
        }, 60);
      }
      if (typeof window.addEventListener === "function") {
        window.addEventListener("resize", onWinResize);
      }
      if (hasResizeObserver) {
        new window.ResizeObserver(function () {
          var curW = box.clientWidth || 0;
          if (!shown || !curW || Math.abs(curW - lastChartW) < 4) return;
          if (scroll && scroll.hidden) return;
          var firstPaint = lastChartW === 0;
          lastChartW = curW;
          if (rzTimer !== null) { window.clearTimeout(rzTimer); rzTimer = null; }
          if (firstPaint) {
            if (!col1.hidden) { drawCharts(Date.now()); applyVisualState(); }
            if (grp2 && !grp2.hidden && !hasCls(grp2, "is-werk-slim")) flushWerkCharts();
            flushTokenView();
            place();
            return;
          }
          rzTimer = window.setTimeout(function () {
            rzTimer = null;
            if (!shown) return;
            if (!col1.hidden) { drawCharts(Date.now()); applyVisualState(); }
            if (grp2 && !grp2.hidden && !hasCls(grp2, "is-werk-slim")) drawGroup2(Date.now(), false);
            flushTokenView();
            place();
          }, 60);
        }).observe(box);
      }

      popover = box;
      return {
        el: box,
        open: function () {
          shown = true;
          cancelHoverRaf();
          cancelWerkRaf();
          lastHoverTarget = null;
          lastAppliedVisSig = null;
          lastPlacedW = 0;
          lastPlacedH = 0;
          confirmConv = null;
          focusKey = null;
          focusLocked = false;
          previewState = null;
          werkHoverModel = null;
          drawPopover();
          refresh(true);
          if (switcherOn) fetchAccountStatus();
        },
        close: function () {
          shown = false;
          cancelHoverRaf();
          cancelWerkRaf();
          cancelHold();
          clearHoldTip();
          closeResetsModal(false);
          clearTokenView();
          if (pinnedBox) { pinnedBox.hidden = true; pinnedBox.textContent = ""; }
          clearWerkCard();
          werkHoverModel = null;
          lastHoverTarget = null;
          chartCache = null;
          rowCache = null;
          lastAppliedVisSig = null;
          lastPlacedW = 0;
          lastPlacedH = 0;
          lastChartW = 0;
          if (rzTimer !== null) { window.clearTimeout(rzTimer); rzTimer = null; }
          if (winRzTimer !== null) { window.clearTimeout(winRzTimer); winRzTimer = null; }
          confirmConv = null;
          focusKey = null;
          focusLocked = false;
          previewState = null;
          clearFollowUps();
        },
        focus: function () {
          flushTokenView();
          if (!tokenHost.hidden) place();
          box.focus();
        },
        back: function () {
          // The rail host closes on Escape unless back() consumes it; an active hold is cancelled first.
          if (cancelHold()) return true;
          if (window.WsHoldConfirm && window.WsHoldConfirm.isHolding && window.WsHoldConfirm.isHolding()) {
            window.WsHoldConfirm.cancelAll();
            return true;
          }
          if (tokenRenderCleanup && tokenRenderCleanup.back && tokenRenderCleanup.back()) return true;
          if (closeResetsModal(true)) return true;
          if (!col1.hidden && focusLocked) return unlockFocus();
          return false;
        }
      };
    }
    // A hostless mount (WsUsage.tokenViewD) only hands out View D's table
    // and formatting: no fetch, interval, or document listener.
    if (!host) return { tokenViewD: tokenViewDKit };
    refresh(false);
    // Only connected, visible pages trigger periodic queries. The daemon
    // coalesces viewers and does no background polling with no page open.
    window.setInterval(function () { if (!doc.hidden) { drawFooter(); drawPopover(); refresh(false); } }, 300000);
    doc.addEventListener("visibilitychange", function () { if (!doc.hidden) refresh(false); });
    if (switcherOn) {
      doc.addEventListener("ws-account-changed", function () {
        accountEpoch++;
        if (shown) fetchAccountStatus();
        refresh(false);
      });
    }
    return { sync: drawFooter, makePopover: makePopover };
  } };
  // tokenViewD(doc) gives another surface (the session telemetry modal) View
  // D's table, price note, and token formatting without mounting the handle.
  window.WsUsage.tokenViewD = function (doc) { return window.WsUsage.mount(doc, null).tokenViewD; };
})(window);
