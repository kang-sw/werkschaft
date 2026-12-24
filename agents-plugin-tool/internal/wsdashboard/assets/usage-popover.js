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

      // Delegated hover/focus/lock; rAF-coalesces mouseover, including OR key buttons.
      var FOCUS_CLS = ["up-pin", "up-gl", "up-hr", "up-acct-row", "up-ag-subrow"];
      function applyHoverTarget(targetEl) {
        if (focusLocked || previewState) return;
        var orBtn = orKeyBtn(targetEl);
        if (orBtn) { hoverOpenRouterKey(getAttr(orBtn, "data-or-key"), true); return; }
        var target = closestEl(targetEl, function (n) {
          return hasAnyClass(n, FOCUS_CLS) && !!chartNodeId(n) && getAttr(n, "tabindex") !== "-1";
        });
        var k = target ? chartNodeId(target) : null;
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
        cancelHoverRaf();
        lastHoverTarget = null;
        var orBtn = orKeyBtn(e && e.target);
        if (orBtn) { if (!focusLocked && !previewState) hoverOpenRouterKey(getAttr(orBtn, "data-or-key"), true); return; }
        var pin = closestEl(e && e.target, function (n) { return hasAnyClass(n, ["up-pin", "up-gl"]) && !!chartNodeId(n) && getAttr(n, "tabindex") !== "-1"; });
        if (pin && !focusLocked && !previewState) setFocus(chartNodeId(pin));
      });
      box.addEventListener("focusout", function (e) {
        if (col1.hidden || focusLocked) return;
        var orBtn = orKeyBtn(e && e.target);
        if (!orBtn) return;
        var next = e && e.relatedTarget;
        if (next && next !== box && orKeyBtn(next)) return;
        hoverOpenRouterKey(getAttr(orBtn, "data-or-key"), false);
      });
      box.addEventListener("keydown", function (e) {
        if (!e || col1.hidden) return;
        if (e.key === "Escape" && focusLocked) {
          if (e.preventDefault) e.preventDefault();
          if (e.stopPropagation) e.stopPropagation();
          unlockFocus();
          return;
        }
        var pin = closestEl(e.target, function (n) { return hasAnyClass(n, ["up-pin", "up-gl"]) && !!chartNodeId(n) && getAttr(n, "tabindex") !== "-1"; });
        if (pin && (e.key === "Enter" || e.key === " ")) {
          if (e.preventDefault) e.preventDefault();
          toggleLock(chartNodeId(pin));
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
          return hasAnyClass(n, FOCUS_CLS) && !!chartNodeId(n) && getAttr(n, "tabindex") !== "-1";
        });
        if (target) toggleLock(chartNodeId(target));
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
          endPopoverFollowUps();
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
    doc.addEventListener("visibilitychange", function () {
      if (doc.hidden) return clearFollowUps();
      if (shown && accountDeferred) fetchAccountStatus();
      refresh(forceQueued);
    });
    if (switcherOn) {
      doc.addEventListener("ws-account-changed", function () {
        invalidateUsage();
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
