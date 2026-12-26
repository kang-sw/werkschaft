  // --- Lazy post-render hydration for call rows ---
  function auApplyHydration(summaries, markChecked, opts) {
    var byCall = Object.create(null);
    var inBytesByCall = Object.create(null);
    var outBytesByCall = Object.create(null);
    var errByCall = Object.create(null);
    var resultByCall = Object.create(null);
    var ordered = Array.isArray(summaries)
      ? summaries.slice().sort(function (a, b) { return (a.seq || 0) - (b.seq || 0); })
      : [];
    for (var i = 0; i < ordered.length; i++) {
      var ev = ordered[i];
      if (!ev || !ev.call_id) continue;
      if (ev.kind === "tool_call") {
        byCall[ev.call_id] = ev;
        if (typeof ev.in_bytes === "number" && isFinite(ev.in_bytes) && ev.in_bytes > 0) {
          inBytesByCall[ev.call_id] = ev.in_bytes;
        }
      } else if (ev.kind === "tool_result") {
        resultByCall[ev.call_id] = true;
        if (typeof ev.out_bytes === "number" && isFinite(ev.out_bytes) && ev.out_bytes > 0) {
          outBytesByCall[ev.call_id] = (outBytesByCall[ev.call_id] || 0) + ev.out_bytes;
        }
        if (ev.subkind === "error" || (ev.title && ev.title.indexOf("error") === 0)) {
          errByCall[ev.call_id] = true;
        }
      }
    }
    var box = $("convo");
    var sel = opts && opts.unhydratedOnly ? ".au-row[data-call]:not([data-au-hydrated])" : ".au-row[data-call]";
    var rows = box ? q(sel, box) : [];
    for (var j = 0; j < rows.length; j++) {
      var row = rows[j];
      var cid = row.getAttribute("data-call");
      if (!cid) continue;
      var s = byCall[cid];
      var inB = inBytesByCall[cid] || 0;
      var outB = outBytesByCall[cid] || 0;
      var hasAny = !!(s || outB > 0 || errByCall[cid] || resultByCall[cid]);
      if (s || markChecked) row.setAttribute("data-au-hydrated", "1");
      if (!hasAny) continue;

      if (errByCall[cid] && !row.classList.contains("au-fail")) {
        row.classList.remove("au-done");
        row.classList.add("au-fail");
        var useEl = row.querySelector(".au-mk use");
        if (useEl) useEl.setAttribute("href", "#i-x");
      }
      var durEl = row.querySelector(".au-dur");
      if (durEl && s && typeof s.duration_ms === "number" && s.duration_ms > 0) {
        var durText = auFmtSpan(s.duration_ms);
        if (durEl.textContent !== durText) durEl.textContent = durText;
        durEl.title = s.duration_ms + " ms";
      }
      var tokEl = row.querySelector(".au-tok");
      if (tokEl) {
        var estText = auEstContextText(inB, outB);
        tokEl.classList.remove("au-sib");
        if (estText) {
          if (tokEl.textContent !== estText) tokEl.textContent = estText;
          tokEl.title = auEstContextTitle(inB, outB, s);
        } else if (s && typeof s.ctx_before === "number" && typeof s.ctx_after === "number" &&
                   isFinite(s.ctx_before) && isFinite(s.ctx_after) && tokEl.textContent) {
          var ctxNote = s.ctx_before + " \u2192 " + s.ctx_after;
          if (!tokEl.title) tokEl.title = ctxNote;
          else if (tokEl.title.indexOf(ctxNote) === -1) tokEl.title = tokEl.title + " \u00b7 " + ctxNote;
        }
      }
      var attEl = row.querySelector(".au-att");
      var attCnt = s && Array.isArray(s.attached) ? s.attached.length : 0;
      if (attEl) {
        if (attCnt > 0) {
          var attText = "+" + attCnt;
          if (attEl.textContent !== attText) attEl.textContent = attText;
          attEl.hidden = false;
        } else {
          attEl.hidden = true;
        }
      }
      var detailEl = row.closest ? row.closest(".au-call-details") : null;
      var rowCompleted = !!(resultByCall[cid] || outB > 0 || errByCall[cid] || (s && typeof s.duration_ms === "number" && s.duration_ms > 0));
      if (rowCompleted && detailEl && (detailEl.hasAttribute("data-au-out-pending") || detailEl.hasAttribute("data-au-out-inflight")) &&
          typeof CustomEvent === "function" && doc && typeof doc.dispatchEvent === "function") {
        doc.dispatchEvent(new CustomEvent("ws-call-details-updated", { detail: { el: detailEl, completed: true } }));
      }
    }
  }

  function auGetHydrationState(sessionId) {
    var st = auHydratedSessions[sessionId];
    if (!st) {
      st = {
        pending: false,
        staleRetried: false,
        initialized: false,
        before: "",
        after: "",
        // The cursor_position an incomplete page returned with each cursor.
        beforePosition: "",
        afterPosition: "",
        end: false,
        events: [],
        seenIds: Object.create(null)
      };
      auHydratedSessions[sessionId] = st;
    }
    return st;
  }

  function auMergeHydrationEvents(st, list) {
    if (!Array.isArray(list)) return;
    for (var i = 0; i < list.length; i++) {
      var ev = list[i];
      if (!ev || !ev.id || st.seenIds[ev.id]) continue;
      st.seenIds[ev.id] = true;
      st.events.push(ev);
    }
  }

  function auHasUnhydratedRows() {
    return q('#convo .au-row[data-call]:not([data-au-hydrated])').length > 0;
  }

  function auFetchEventsPage(sessionId, params) {
    var qs = "kinds=tool_call,tool_result&n=500" + (params || "");
    var url = "/s/" + encodeURIComponent(sessionId) + "/audit/events?" + qs;
    return auFetchSession(url, { credentials: "same-origin", cache: "no-store" });
  }

  function auCursorParams(name, cursor, position) {
    return "&" + name + "=" + encodeURIComponent(cursor) +
      (position ? "&cursor_position=" + encodeURIComponent(position) : "");
  }

  function auPagePosition(page) {
    return (page && page.incomplete && page.cursor_position) || "";
  }

  function auHydrateCalls() {
    auHydrateTimer = null;
    var sessionId = auSessionRid(), epoch = auControllerEpoch;
    function current() { return epoch === auControllerEpoch && sessionId === auSessionRid(); }
    if (!sessionId || typeof fetch !== "function") return Promise.resolve();
    if (!auHasUnhydratedRows()) return Promise.resolve();
    var st = auGetHydrationState(sessionId);
    if (st.pending) return Promise.resolve();
    st.pending = true;

    // An incomplete page is short or empty without being the last one. One
    // with no new cursor or position leaves the rest unknown, which is never the end.
    var forwardUnknown = false;
    function walkForward() {
      if (!current() || !st.after || !auHasUnhydratedRows()) return Promise.resolve();
      var prevAfter = st.after, prevPosition = st.afterPosition;
      return auFetchEventsPage(sessionId, auCursorParams("after", prevAfter, prevPosition)).then(function (page) {
        if (!current()) return;
        var evs = page && Array.isArray(page.events) ? page.events : [];
        auMergeHydrationEvents(st, evs);
        if (page && page.after) {
          st.after = page.after;
          st.afterPosition = auPagePosition(page);
        }
        auApplyHydration(st.events, false);
        var moved = !!(page && page.after) && (page.after !== prevAfter || st.afterPosition !== prevPosition);
        if (page && page.incomplete && !moved) {
          forwardUnknown = true;
          return;
        }
        if (page && (page.incomplete || evs.length === 500) && moved && auHasUnhydratedRows()) {
          return walkForward();
        }
      });
    }

    function walkBackward() {
      if (!current() || st.end || !st.before || !auHasUnhydratedRows()) return Promise.resolve();
      var prevBefore = st.before, prevPosition = st.beforePosition;
      return auFetchEventsPage(sessionId, auCursorParams("before", prevBefore, prevPosition)).then(function (page) {
        if (!current()) return;
        var evs = page && Array.isArray(page.events) ? page.events : [];
        var incomplete = !!(page && page.incomplete);
        auMergeHydrationEvents(st, evs);
        // Keep the cursor so a later pass asks again.
        if (incomplete && (!page.before || (page.before === prevBefore && auPagePosition(page) === prevPosition))) {
          auApplyHydration(st.events, false);
          return;
        }
        st.before = page && page.before ? page.before : "";
        st.beforePosition = auPagePosition(page);
        st.end = !incomplete && (!!(page && page.end) || !st.before);
        auApplyHydration(st.events, false);
        if (!st.end && st.before && auHasUnhydratedRows()) {
          return walkBackward();
        }
      });
    }

    var startStep;
    if (!st.initialized || !st.after) {
      startStep = auFetchEventsPage(sessionId, "").then(function (page) {
        if (!current()) return;
        var evs = page && Array.isArray(page.events) ? page.events : [];
        st.initialized = true;
        st.before = page && page.before ? page.before : "";
        st.after = page && page.after ? page.after : "";
        // A newest-first page is resumed by its before cursor alone.
        st.beforePosition = auPagePosition(page);
        st.afterPosition = "";
        var incomplete = !!(page && page.incomplete);
        st.end = !incomplete && (!!(page && page.end) || !st.before);
        if (incomplete && !st.before) st.initialized = false;
        auMergeHydrationEvents(st, evs);
        auApplyHydration(st.events, false);
      });
    } else {
      startStep = walkForward();
    }

    return startStep.then(walkBackward).then(function () {
      if (!current()) return;
      st.pending = false;
      st.staleRetried = false;
      if (st.end && !forwardUnknown) auApplyHydration(st.events, true);
    }).catch(function (err) {
      if (!current()) return;
      if (err && err.status === 410 && !st.staleRetried) {
        st.staleRetried = true;
        st.initialized = false;
        st.before = "";
        st.after = "";
        st.beforePosition = "";
        st.afterPosition = "";
        st.end = false;
        st.events = [];
        st.seenIds = Object.create(null);
        st.pending = false;
        return auHydrateCalls();
      }
      st.pending = false;
    });
  }

  function auScheduleHydration() {
    var sessionId = auSessionRid();
    var st = sessionId ? auHydratedSessions[sessionId] : null;
    if (st && st.events.length) {
      auApplyHydration(st.events, false, { unhydratedOnly: true });
    }
    if (!auHasUnhydratedRows() || auHydrateTimer) return;
    auHydrateTimer = setTimeout(auHydrateCalls, 0);
  }

  // --- Event delegation on #convo, keyboard scope & layout sync ---
  var auSuppressOutsideClick = false;
  var auSuppressOutsideTimer = 0;
  doc.addEventListener("pointerdown", function (e) {
    if (auSuppressOutsideTimer) { clearTimeout(auSuppressOutsideTimer); auSuppressOutsideTimer = 0; }
    var t = e.target;
    auSuppressOutsideClick = !!(t && t.closest && t.closest(".au-win"));
  }, true);
  doc.addEventListener("pointerup", function () {
    if (!auSuppressOutsideClick) return;
    if (auSuppressOutsideTimer) clearTimeout(auSuppressOutsideTimer);
    auSuppressOutsideTimer = setTimeout(function () {
      auSuppressOutsideTimer = 0;
      auSuppressOutsideClick = false;
    }, 0);
  }, true);
  doc.addEventListener("pointercancel", function () {
    if (auSuppressOutsideTimer) { clearTimeout(auSuppressOutsideTimer); auSuppressOutsideTimer = 0; }
    auSuppressOutsideClick = false;
  }, true);

  doc.addEventListener("click", function (e) {
    var t = e.target;
    var convo = $("convo");
    if (!t || !t.closest) return;
    if (convo) {
      var group = t.closest(".au-do-head[data-do-group]");
      if (group && convo.contains(group)) {
        var selection = window.getSelection && window.getSelection();
        if (selection && !selection.isCollapsed) return;
        e.preventDefault(); auOpenDoGroup(group); return;
      }
      var button = t.closest(".au-open-call[data-call]");
      if (button && convo.contains(button)) {
        var det = button.closest(".au-call-details");
        var btnRow = det && det.querySelector ? det.querySelector("summary.au-row") : null;
        e.preventDefault();
        if (typeof e.stopPropagation === "function") e.stopPropagation();
        auOpenCall(button.getAttribute("data-call"), btnRow || button);
        return;
      }
      var lens = t.closest(".au-lens");
      var lensRow = lens && lens.closest ? lens.closest("summary.au-row[data-call]") : null;
      if (lensRow && convo.contains(lensRow)) {
        e.preventDefault();
        if (typeof e.stopPropagation === "function") e.stopPropagation();
        auOpenCall(lensRow.getAttribute("data-call"), lensRow);
        return;
      }
      var callSum = auCallSummaryDetails(t, convo);
      if (callSum) {
        e.preventDefault();
        var callSel = window.getSelection && window.getSelection();
        if (callSel && !callSel.isCollapsed) return;
        if (e.detail > 0 && typeof callSum.summary.blur === "function") callSum.summary.blur();
        var callId = callSum.summary.getAttribute("data-call");
        if (callId) {
          auOpenCall(callId, callSum.summary);
          return;
        }
        // ID-less tool row falls through to outside-click close + popup handler in dashboard-audit-rows.js.
      }
      var mailSum = auMailSummaryDetails(t, convo);
      if (mailSum) {
        if (t.closest("a[href]")) {
          if (auWindows.some(function (w) { return !w.pinned; })) auCloseUnpinned();
          return;
        }
        e.preventDefault();
        var mailSel = window.getSelection && window.getSelection();
        if (mailSel && !mailSel.isCollapsed) return;
        if (e.detail > 0 && typeof mailSum.summary.blur === "function") mailSum.summary.blur();
        auOpenMailDetails(mailSum.details, mailSum.summary);
        return;
      }
      var row = t.closest(".au-row[data-call]");
      if (row && convo.contains(row) && row.tagName !== "SUMMARY") {
        var sel = window.getSelection && window.getSelection();
        if (sel && !sel.isCollapsed) return;
        e.preventDefault();
        auOpenCall(row.getAttribute("data-call"), row);
        return;
      }
    }
    if (auWindows.some(function (w) { return !w.pinned; })) {
      if (auSuppressOutsideClick) {
        auSuppressOutsideClick = false;
        if (auSuppressOutsideTimer) { clearTimeout(auSuppressOutsideTimer); auSuppressOutsideTimer = 0; }
        return;
      }
      if (t.closest(".au-win, .au-scrim, .au-sheet-backdrop")) return;
      if (auIsExternalAuditTrigger(t, convo)) return;
      var outSel = window.getSelection && window.getSelection();
      if (outSel && !outSel.isCollapsed) return;
      auCloseUnpinned();
    }
  });

  doc.addEventListener("keydown", function (e) {
    var t = e.target;
    var convo = $("convo");
    if (!e.defaultPrevented && !e.ctrlKey && !e.metaKey && !e.altKey &&
        (e.key === "Enter" || e.key === " ") && t && t.matches &&
        t.matches(".au-do-head[data-do-group]") && t.closest("#convo")) {
      e.preventDefault(); auOpenDoGroup(t); return;
    }
    if (!e.defaultPrevented && !e.ctrlKey && !e.metaKey && !e.altKey &&
        (e.key === "Enter" || e.key === " ") && convo) {
      var callKey = auCallSummaryDetails(t, convo);
      if (callKey) {
        e.preventDefault();
        var keyCallId = callKey.summary.getAttribute("data-call");
        if (keyCallId && !e.repeat) {
          auOpenCall(keyCallId, callKey.summary);
        } else if (!keyCallId && !e.repeat && window.WsAuditRows && typeof window.WsAuditRows.openCallFallback === "function") {
          window.WsAuditRows.openCallFallback(callKey.details, callKey.summary);
        }
        return;
      }
      var mailKey = auMailSummaryDetails(t, convo);
      if (mailKey) {
        if (t.closest && t.closest("a[href]")) return;
        e.preventDefault();
        if (!e.repeat) auOpenMailDetails(mailKey.details, mailKey.summary);
        return;
      }
    }
    if ((e.key === "Enter" || e.key === " ") && t && t.matches && t.matches(".au-row[data-call]") && t.tagName !== "SUMMARY") {
      e.preventDefault();
      auOpenCall(t.getAttribute("data-call"), t);
      return;
    }

    var inAuditWin = t && t.closest ? t.closest(".au-win") : null;
    if ((e.ctrlKey || e.metaKey) && !e.altKey && !e.shiftKey && (e.key === "f" || e.key === "F")) {
      if (inAuditWin) {
        e.preventDefault();
        e.stopPropagation();
        var inp = inAuditWin.querySelector(".au-sinp");
        if (inp) { inp.focus(); inp.select(); }
      }
      return;
    }

    if (e.key === "Escape") {
      if (window.WsConvPop && typeof window.WsConvPop.isOpen === "function" && window.WsConvPop.isOpen()) return;
      var icp = doc.getElementById ? doc.getElementById("icapsule-pop") : null;
      if (icp && !icp.hidden) return;
      var targetWin = inAuditWin ? auWindows.find(function (w) { return w.el === inAuditWin; }) : null;
      if (!targetWin && auWindows.length) {
        for (var wi = auWindows.length - 1; wi >= 0; wi--) {
          if (!auWindows[wi].pinned) { targetWin = auWindows[wi]; break; }
        }
      }
      if (targetWin) {
        e.preventDefault();
        if (typeof e.stopImmediatePropagation === "function") e.stopImmediatePropagation();
        else e.stopPropagation();
        auCloseWindow(targetWin);
      }
      return;
    }

    if ((e.key === "ArrowLeft" || e.key === "ArrowRight") && !e.ctrlKey && !e.metaKey && !e.altKey && inAuditWin) {
      var tag = t && t.tagName ? t.tagName : "";
      if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" || (t && t.isContentEditable)) return;
      var navWin = auWindows.find(function (w) { return w.el === inAuditWin; });
      if (navWin) {
        e.preventDefault();
        auStepCall(navWin, e.key === "ArrowLeft" ? -1 : 1);
      }
    }
  }, true);

  window.addEventListener("resize", function () {
    auSyncDarkroom();
    if (!auIsWide()) return;
    for (var i = 0; i < auWindows.length; i++) {
      var w = auWindows[i];
      var rect = w.el.getBoundingClientRect();
      var box = auClampPosition(rect.left, rect.top, rect.width || 620, rect.height || 540);
      w.el.style.left = box.left + "px";
      w.el.style.top = box.top + "px";
      w.el.style.width = box.width + "px";
      w.el.style.height = box.height + "px";
    }
  });

  if (window.MutationObserver && $("convo")) {
    var auMutRaf = 0, auMutTimer = 0, auMutDirty = false;
    var auFlushMutations = function () {
      auMutRaf = 0;
      auMutTimer = 0;
      if (!auMutDirty) return;
      auMutDirty = false;
      if (auHasUnhydratedRows()) auScheduleHydration();
      auSyncSelectedMarks();
      if (auFocusedWin) auUpdateNavButtons(auFocusedWin);
    };
    var auQueueMutations = function () {
      if (auMutRaf || auMutTimer) return;
      var hidden = !!(doc && (doc.hidden || (doc.documentElement && doc.documentElement.hasAttribute && doc.documentElement.hasAttribute("data-animation-paused"))));
      if (!hidden && typeof requestAnimationFrame === "function") {
        auMutRaf = requestAnimationFrame(auFlushMutations);
      } else {
        auMutTimer = setTimeout(auFlushMutations, 0);
      }
    };
    new MutationObserver(function (mutations) {
      var hasCallNodes = false;
      for (var i = 0; i < mutations.length; i++) {
        var added = mutations[i].addedNodes;
        for (var k = 0; k < added.length; k++) {
          var n = added[k];
          if (n && n.nodeType === 1 && ((n.matches && (n.matches(".au-tools") || n.matches(".au-row[data-call]:not([data-au-hydrated])"))) || (n.querySelector && n.querySelector(".au-row[data-call]:not([data-au-hydrated])")))) {
            hasCallNodes = true;
            break;
          }
        }
        if (hasCallNodes) break;
      }
      if (!hasCallNodes) return;
      auMutDirty = true;
      auQueueMutations();
    }).observe($("convo"), { childList: true, subtree: true });
  }
  function auIsPageHidden() {
    if (typeof docHidden === "function" && docHidden()) return true;
    if (typeof shHidden !== "undefined" && shHidden) return true;
    return !!(doc && (doc.hidden || (doc.documentElement && doc.documentElement.hasAttribute && doc.documentElement.hasAttribute("data-animation-paused"))));
  }
  function auOnVisibilityChange() {
    if (!auIsPageHidden()) return;
    for (var i = 0; i < auWindows.length; i++) {
      auDisposeWsDoInspect(auWindows[i], false);
    }
  }
  if (doc && typeof doc.addEventListener === "function") {
    doc.addEventListener("visibilitychange", auOnVisibilityChange);
    doc.addEventListener("ws-page-visibility", auOnVisibilityChange);
  }

  auScheduleHydration();

  window.WsAudit = {
    fmtBytes: auFmtBytes,
    fmtSpan: auFmtSpan,
    tokenGrowth: auTokenGrowthDisplay,
    estContextTokens: auEstContextTokens,
    estContextText: auEstContextText,
    estContextTitle: auEstContextTitle,
    renderBody: auRenderBodyContent,
    applyHydration: auApplyHydration,
    hydrate: auHydrateCalls,
    scheduleHydration: auScheduleHydration,
    openCall: auOpenCall,
    openEvent: auOpenEvent,
    openInline: auOpenInline,
    visibleRows: auVisibleAuditRows,
    syncSelection: auSyncSelectedMarks,
    closeUnpinned: auCloseUnpinned,
    renderWindow: auRenderWindowBody,
    fetchEnvelope: auFetchEnvelope,
    displayedEnvelope: auDisplayedEnvelope,
    loadMorePart: auLoadMorePart,
    windows: function () { return auWindows.slice(); }
  };
