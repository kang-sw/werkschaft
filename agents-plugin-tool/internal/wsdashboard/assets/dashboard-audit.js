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
    var curSt = auHydratedSessions[auSessionRid()];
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
          var label = auFormatEstLabel(estText);
          if (tokEl.textContent !== label) tokEl.textContent = label;
          // The bare form tells a later server render apart from this estimate.
          tokEl.setAttribute("data-au-ssr-tok", estText);
          tokEl.title = auEstContextTitle(inB, outB, s);
        } else if (auHasCtx(s)) {
          tokEl.title = auEstContextTitle(inB, outB, s);
        }
      }
      if (s) {
        var reqId = typeof s.request_id === "string" ? s.request_id : "";
        var settled = !!(curSt && curSt.ctxSettled && curSt.ctxSettled.has(cid));
        if (reqId && !settled && (s.ctx_before == null || s.ctx_after == null)) row.setAttribute("data-au-ctx-pending", "1");
        else row.removeAttribute("data-au-ctx-pending");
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
        doc.dispatchEvent(new CustomEvent("ws-call-details-updated", { detail: { el: detailEl, completed: true, fromHydration: true } }));
      }
    }
  }

  function auFormatEstLabel(compact) {
    var key = "js.audit.tok.est", text = typeof wsT === "function" ? wsT(key, compact) : key;
    return text.indexOf(key) === 0 ? "~" + compact + " est." : text;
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
        indexById: Object.create(null),
        // Calls with a targeted re-read in flight.
        refreshing: new Map(),
        // Calls whose request ctx a passive re-read will not resolve.
        ctxSettled: new Set()
      };
      auHydratedSessions[sessionId] = st;
    }
    return st;
  }

  function auMergeHydrationEvents(st, list) {
    var added = 0;
    if (!Array.isArray(list)) return added;
    for (var i = 0; i < list.length; i++) {
      var ev = list[i];
      if (!ev || !ev.id) continue;
      var at = st.indexById[ev.id];
      if (at === undefined) {
        st.indexById[ev.id] = st.events.push(ev) - 1;
        added++;
      } else st.events[at] = ev;
    }
    return added;
  }

  // Whether a is strictly after b: by time, then sequence, then cache order.
  function auEventAfter(a, b, idxA, idxB) {
    if (typeof a.at === "string" && a.at && typeof b.at === "string" && b.at && a.at !== b.at) return a.at > b.at;
    if (typeof a.seq === "number" && typeof b.seq === "number" && a.seq !== b.seq) return a.seq > b.seq;
    return idxA > idxB;
  }

  function auHasLaterResolvedRequest(st, call) {
    if (!call || !call.request_id) return false;
    var callIdx = st.indexById[call.id];
    if (callIdx === undefined) callIdx = st.events.findIndex(function (ev) { return ev && ev.call_id === call.call_id; });
    return st.events.some(function (ev, i) {
      return !!(ev && ev.request_id && ev.request_id !== call.request_id && ev.ctx_before != null && auEventAfter(ev, call, i, callIdx));
    });
  }

  // Targeted re-read of single calls, driven by live conversation events only:
  // the calls named, plus (unless onlyNamed) the newest rows whose request ctx
  // is unresolved. A passive re-read that makes no progress after a later
  // request has resolved retires the row.
  var AU_CTX_REREAD_MAX = 8;
  function auRefreshPendingCtx(callIds, onlyNamed) {
    var sessionId = auSessionRid(), epoch = auControllerEpoch, box = $("convo");
    if (!sessionId || !box || typeof fetch !== "function") return Promise.resolve();
    var named = new Set(callIds || []);
    var st = auGetHydrationState(sessionId);
    // An explicit completion or sync always gets a fresh read.
    named.forEach(function (id) { st.ctxSettled.delete(id); });
    var ids = new Set(onlyNamed ? [] : Array.prototype.filter.call(q(".au-row[data-call]", box), function (row) {
      return row.getAttribute("data-au-ctx-pending") === "1" && !st.ctxSettled.has(row.getAttribute("data-call"));
    }).slice(-AU_CTX_REREAD_MAX).map(function (row) { return row.getAttribute("data-call"); }));
    named.forEach(function (id) { ids.add(id); });
    if (!ids.size) return Promise.resolve();
    var dirty = false;
    function current() { return epoch === auControllerEpoch && sessionId === auSessionRid(); }
    function read(callId) {
      var flight = st.refreshing.get(callId);
      if (flight) {
        // A completion seen mid-flight needs one more read after it.
        if (named.has(callId)) { flight.again = flight.explicit = dirty = true; }
        return flight.promise;
      }
      flight = { again: false, explicit: named.has(callId) };
      st.refreshing.set(callId, flight);
      var url = "/s/" + encodeURIComponent(sessionId) + "/audit/events?call=" + encodeURIComponent(callId) + "&include_archived=0";
      function once() {
        flight.again = false;
        var prev = st.events.find(function (ev) { return ev && ev.kind === "tool_call" && ev.call_id === callId; });
        var prevCb = prev ? prev.ctx_before : null, prevCa = prev ? prev.ctx_after : null;
        var hadLater = !flight.explicit && auHasLaterResolvedRequest(st, prev);
        return auFetchSession(url, { credentials: "same-origin", cache: "no-store" }).then(function (answer) {
          if (!current() || !answer) return;
          auMergeHydrationEvents(st, [answer.call].concat(answer.events || []));
          dirty = true;
          var call = answer.call;
          if (call && call.ctx_before != null && call.ctx_after != null) st.ctxSettled.delete(callId);
          else if (call && !flight.explicit && call.request_id && hadLater &&
                   call.ctx_before === prevCb && call.ctx_after === prevCa) st.ctxSettled.add(callId);
          auRefreshCallWindows(callId, answer);
          if (flight.again) return once();
        });
      }
      // A failed read waits for the next live event.
      flight.promise = once().catch(function () {}).then(function () { st.refreshing.delete(callId); });
      return flight.promise;
    }
    // One hydration pass per wave, after every follow-up read.
    return Promise.all(Array.from(ids, read)).then(function () {
      if (dirty && current()) auApplyHydration(st.events, false);
    });
  }

  function auOnCallSync(e) {
    var detail = (e && e.detail) || {};
    if (detail.fromHydration) return;
    var el = detail.el;
    var row = el && el.querySelector && el.querySelector(".au-row[data-call]");
    var callId = row && (detail.completed || detail.tokChanged) ? row.getAttribute("data-call") : "";
    // A completing call re-reads only itself, never its pending siblings.
    if (callId) auRefreshPendingCtx([callId], true);
  }
  if (doc && typeof doc.addEventListener === "function") {
    doc.addEventListener("ws-entries-merged", function () { auRefreshPendingCtx(); });
    doc.addEventListener("ws-call-details-updated", auOnCallSync);
    doc.addEventListener("ws-call-summary-synced", auOnCallSync);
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
    var forwardUnknown = false, forwardAdded = 0;
    function walkForward() {
      if (!current() || !st.after || !auHasUnhydratedRows()) return Promise.resolve();
      var prevAfter = st.after, prevPosition = st.afterPosition;
      return auFetchEventsPage(sessionId, auCursorParams("after", prevAfter, prevPosition)).then(function (page) {
        if (!current()) return;
        var evs = page && Array.isArray(page.events) ? page.events : [];
        forwardAdded += auMergeHydrationEvents(st, evs);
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
      // New forward events may have resolved an earlier call's request ctx.
      if (forwardAdded) auRefreshPendingCtx();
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
        st.indexById = Object.create(null);
        st.ctxSettled.clear();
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
    formatEstLabel: auFormatEstLabel,
    refreshPendingCtx: auRefreshPendingCtx,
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
