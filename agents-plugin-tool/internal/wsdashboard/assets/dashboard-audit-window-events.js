  function auFetchCallEnvelopes(win, primaryId, resultId) {
    if (!auWindowCurrent(win)) return;
    if (!primaryId) {
      win.loading = false;
      win.activeEnvelope = null;
      win.resultLoading = false;
      win.resultEnvelope = null;
      win.resultError = null;
      auRenderWindowBody(win);
      return;
    }
    var reqToken = ++win.reqToken;
    win.errorState = null;
    if (win.cache[primaryId]) {
      win.loading = false;
      win.activeEnvelope = win.cache[primaryId];
    } else {
      win.loading = true;
      win.activeEnvelope = null;
      var pUrl = "/s/" + encodeURIComponent(win.rid || auSessionRid()) + "/audit/event/" + encodeURIComponent(primaryId);
      auFetchSession(pUrl, { credentials: "same-origin", cache: "no-store" }, win).then(function (ev) {
        if (reqToken !== win.reqToken || !auWindowCurrent(win)) return;
        win.loading = false;
        win.cache[primaryId] = ev;
        win.activeEnvelope = ev;
        auRenderWindowBody(win);
      }).catch(function (err) {
        if (reqToken !== win.reqToken || !auWindowCurrent(win)) return;
        win.loading = false;
        win.errorState = auErrorState(err);
        auRenderWindowBody(win);
      });
    }
    auFetchResultEnvelope(win, resultId, reqToken);
    auRenderWindowBody(win);
  }

  function auLoadCallIntoWindow(win, callId, rowEl) {
    if (!auWindowCurrent(win)) return;
    var reqToken = ++win.reqToken;
    win.inlineData = null;
    win.triggerEl = null;
    win.groupCalls = null;
    win.callId = callId;
    win.eventId = "";
    win.inspectEventId = null;
    win.autoTab = false;
    win.activeSummary = null;
    win.callSummary = null;
    win.primaryEventId = "";
    win.resultEventId = "";
    win.activeEnvelope = null;
    win.resultEnvelope = null;
    win.resultError = null;
    win.resultLoading = false;
    win.linkedEvents = [];
    win.errorState = null;
    win.emptyState = false;
    win.partialCall = false;
    win.cutCall = false;
    win.loading = true;
    win.activeMatch = 0;
    win.search = ""; win.regex = false; win.caseSensitive = false;

    if (rowEl) {
      var tn = rowEl.querySelector(".au-tool");
      var ag = rowEl.querySelector(".au-args");
      win.toolLabel = (tn ? tn.textContent : callId) + (ag && ag.textContent ? " \u00b7 " + ag.textContent : "");
    } else if (!win.toolLabel) {
      win.toolLabel = callId;
    }
    auSyncSelectedMarks();
    auRenderWindowBody(win);

    var url = "/s/" + encodeURIComponent(win.rid || auSessionRid()) + "/audit/events?call=" + encodeURIComponent(callId);
    function current() { return reqToken === win.reqToken && auWindowCurrent(win); }
    auLookupCall(url, function (u) {
      return auFetchSession(u, { credentials: "same-origin", cache: "no-store" }, win);
    }, current).then(function (found) {
      if (!found || !current()) return;
      var ans = found.answer;
      win.callSummary = ans && ans.call ? ans.call : null;
      win.linkedEvents = Array.isArray(ans && ans.events) ? ans.events : [];
      var targetId = win.callSummary ? win.callSummary.id : (win.linkedEvents[0] ? win.linkedEvents[0].id : "");
      // Events left out for size are gone for good: say so, offer no retry. A
      // RAW answer beside a failed archive request is not the last word.
      var cut = !found.error && !!(ans && ans.truncated);
      // Without the call, a failed or unfinished archive scan proves nothing
      // about what is missing.
      var partial = !cut && !win.callSummary && !!(found.error || (ans && ans.incomplete));
      win.cutCall = cut;
      if (!targetId) {
        win.loading = false;
        if (found.error) win.errorState = auErrorState(found.error);
        else if (cut) win.errorState = { truncated: true };
        else if (partial) win.errorState = { incomplete: true };
        else win.emptyState = true;
        auRenderWindowBody(win);
        return;
      }
      win.partialCall = partial;
      var resEv = win.linkedEvents.find(function (ev) {
        return ev && ev.id !== targetId && auIsResultSummary(ev, callId);
      });
      win.primaryEventId = targetId;
      win.resultEventId = resEv ? resEv.id : "";
      auFetchCallEnvelopes(win, win.primaryEventId, win.resultEventId);
    }).catch(function (err) {
      if (reqToken !== win.reqToken || !auWindowCurrent(win)) return;
      win.loading = false;
      win.errorState = auErrorState(err);
      auRenderWindowBody(win);
    });
  }

  function auDisplayedEnvelope(win) {
    return (win.tab === "out" && !win.inspectEventId && win.resultEnvelope) ? win.resultEnvelope : win.activeEnvelope;
  }

  function auLoadMorePart(win, part, offset, owner) {
    if (!auWindowCurrent(win)) return Promise.resolve(false);
    var ev = (part === "out" && !win.inspectEventId && win.resultEnvelope) ? win.resultEnvelope : win.activeEnvelope;
    if (!ev || !ev.id) return Promise.resolve(false);
    win._morePending = win._morePending || new WeakMap();
    if (!win._morePending.has(ev)) win._morePending.set(ev, {});
    var paging = win._morePending.get(ev);
    var existing = paging[part];
    if (existing && !existing.aborted && !existing.controller.signal.aborted && existing.reqToken === win.reqToken) {
      if (!owner) existing.manual = true;
      return existing.promise;
    }
    if (existing) {
      existing.aborted = true;
      if (paging[part] === existing) delete paging[part];
      existing.controller.abort();
    }
    if (!ev.range || !ev.range[part] || ev.range[part].offset !== offset) return Promise.resolve(false);
    var token = win.reqToken;
    var controller = new AbortController();
    auRequests.add(controller);
    (win.requests || (win.requests = new Set())).add(controller);
    var entry = { reqToken: token, controller: controller, aborted: false, manual: !owner };
    var btn = win.el.querySelector('[data-au-more="' + part + '"]');
    if (btn) btn.disabled = true;
    var panel = win.el.querySelector(".au-panel");
    var scrollTop = panel ? panel.scrollTop : 0;
    var url = "/s/" + encodeURIComponent(win.rid || auSessionRid()) + "/audit/event/" + encodeURIComponent(ev.id) +
      "?part=" + encodeURIComponent(part) + "&offset=" + encodeURIComponent(String(offset)) + "&len=" + AU_RANGE_CHUNK;
    var pending = fetch(url, { credentials: "same-origin", cache: "no-store", signal: controller.signal }).then(function (r) {
      if (!r.ok) return r.text().then(function (msg) { throw { status: r.status, message: msg }; });
      return r.json();
    }).then(function (chunk) {
      var stillActive = (ev === win.activeEnvelope) || (!win.inspectEventId && ev === win.resultEnvelope);
      if (entry.aborted || win.reqToken !== token || (owner && (owner.cancelled || auDisplayedEnvelope(win) !== ev) && !entry.manual) || !auWindowCurrent(win) || !stillActive || !ev.range || !ev.range[part] || ev.range[part].offset !== offset) return false;
      if (!chunk || typeof chunk.data !== "string") return false;
      ev[part] = (ev[part] || "") + chunk.data;
      if (typeof chunk.next === "number") (ev.loadedBytes = ev.loadedBytes || {})[part] = chunk.next;
      if (chunk && chunk.end && ev.range) {
        delete ev.range[part];
        if (!Object.keys(ev.range).length) ev.truncated = false;
      } else if (chunk && ev.range && ev.range[part]) {
        ev.range[part].offset = chunk.next;
      }
      auRenderWindowBody(win);
      var newPanel = win.el.querySelector(".au-panel");
      if (newPanel) newPanel.scrollTop = scrollTop;
      return true;
    }).catch(function () {
      if (!auWindowCurrent(win)) return false;
      if (btn) btn.disabled = false;
      if (!entry.aborted && !(owner && owner.cancelled)) toast(wsT("js.audit.loadmore.failed"));
      return false;
    }).finally(function () {
      auRequests.delete(controller); win.requests.delete(controller);
      if (paging[part] === entry) delete paging[part];
    });
    entry.promise = pending;
    if (owner) owner.cancel = function () {
      owner.cancelled = true;
      if (entry.manual) return;
      entry.aborted = true;
      if (paging[part] === entry) delete paging[part];
      controller.abort();
    };
    paging[part] = entry;
    return pending;
  }

  function auCopyPlain(win) {
    var text = win.currentPlain || "";
    var btn = win.el.querySelector(".au-copy-btn");
    var done = function (ok) {
      if (!auWindowCurrent(win)) return;
      if (!ok) { toast(wsT("js.entry.copyfail")); return; }
      if (btn) {
        btn.textContent = wsT("js.audit.copied");
        clearTimeout(win.copyTimer);
        win.copyTimer = setTimeout(function () { if (auWindowCurrent(win)) btn.textContent = wsT("js.audit.copy"); }, 1400);
      }
    };
    if (navigator.clipboard && window.isSecureContext) {
      navigator.clipboard.writeText(text).then(function () { done(true); }, function () { done(false); });
    } else if (typeof copyText === "function") {
      copyText(text, true);
      done(true);
    } else {
      done(false);
    }
  }

  function auCloseWindow(win) {
    if (!win) return;
    auDisposeWsDoInspect(win, true);
    win.closed = true;
    win.reqToken++;
    clearTimeout(win.copyTimer);
    if (win.endPointer) win.endPointer();
    if (win.requests) { win.requests.forEach(function (ctl) { ctl.abort(); }); win.requests.clear(); }
    win.cache = Object.create(null);
    win.activeEnvelope = win.resultEnvelope = win.spans = null;
    win.inlineData = null;
    win.triggerEl = null;
    win.linkedEvents = [];
    win._morePending = null;
    var active = doc.activeElement;
    var hadFocus = !!(win.el && active && (active === win.el || (win.el.contains && win.el.contains(active))));
    var idx = auWindows.indexOf(win);
    if (idx >= 0) auWindows.splice(idx, 1);
    auSpansCancel(win);
    if (win.el && win.el.parentNode) win.el.parentNode.removeChild(win.el);
    if (auFocusedWin === win) {
      auFocusedWin = auWindows.length ? auWindows[auWindows.length - 1] : null;
      if (auFocusedWin) {
        auFocusedWin.el.classList.add("au-focus");
        if (hadFocus && typeof auFocusedWin.el.focus === "function") auFocusedWin.el.focus();
      }
    }
    auSyncSelectedMarks();
    auSyncDarkroom();
  }

  function auCloseUnpinned() {
    auWindows.slice().forEach(function (win) { if (!win.pinned) auCloseWindow(win); });
  }

  function auTogglePin(win) {
    if (!win) return;
    if (win.pinned) {
      win.pinned = false;
      auSyncWindowHeader(win);
      auSyncDarkroom();
      return;
    }
    var pinnedList = auWindows.filter(function (w) { return w.pinned && w !== win; });
    if (pinnedList.length >= AU_PIN_MAX) {
      auCloseWindow(pinnedList[0]);
      toast(wsT("js.audit.pin.limit"));
    }
    win.pinned = true;
    auSyncWindowHeader(win);
    auSyncDarkroom();
  }

  function auStepCall(win, dir) {
    var rows = auVisibleAuditRows();
    if (!rows.length) return;
    var nextIdx = auRowIndex(win, rows) + dir;
    if (nextIdx < 0 || nextIdx >= rows.length) return;
    var nextRow = rows[nextIdx];
    auRevealCallRow(nextRow);
    var comp = auCompactionOwnerOf(nextRow);
    if (comp) {
      var info = window.WsAuditRows && typeof window.WsAuditRows.compactionEvent === "function"
        ? window.WsAuditRows.compactionEvent(comp)
        : null;
      var compEvId = (info && info.eventId) || auRowEventId(nextRow);
      if (compEvId) auLoadEventIntoWindow(win, compEvId, (info && info.opts) || { rowEl: nextRow });
      return;
    }
    var evId = nextRow.getAttribute("data-event-id");
    if (evId) auLoadEventIntoWindow(win, evId, { rowEl: nextRow });
    else auLoadCallIntoWindow(win, nextRow.getAttribute("data-call"), nextRow);
  }

  function auBindWindowDragResize(win) {
    var hd = win.el.querySelector(".au-whd");
    var rz = win.el.querySelector(".au-resize");
    if (hd) {
      hd.addEventListener("pointerdown", function (e) {
        if (!auIsWide() || e.button !== 0 || (e.target && e.target.closest("button"))) return;
        e.preventDefault();
        if (win.endPointer) win.endPointer();
        auFocusWindow(win);
        var rect = win.el.getBoundingClientRect();
        var sx = e.clientX, sy = e.clientY, sl = rect.left, st = rect.top;
        var move = function (ev) {
          var box = auClampPosition(sl + (ev.clientX - sx), st + (ev.clientY - sy), rect.width, rect.height);
          win.el.style.left = box.left + "px";
          win.el.style.top = box.top + "px";
        };
        var up = function () {
          doc.removeEventListener("pointermove", move);
          doc.removeEventListener("pointerup", up);
          if (win.endPointer === up) win.endPointer = null;
        };
        win.endPointer = up;
        doc.addEventListener("pointermove", move);
        doc.addEventListener("pointerup", up);
      });
    }
    if (rz) {
      rz.addEventListener("pointerdown", function (e) {
        if (!auIsWide() || e.button !== 0) return;
        e.preventDefault();
        if (win.endPointer) win.endPointer();
        auFocusWindow(win);
        var rect = win.el.getBoundingClientRect();
        var sx = e.clientX, sy = e.clientY, sl = rect.left, st = rect.top, sw = rect.width, sh = rect.height;
        var move = function (ev) {
          var vw = window.innerWidth || 1280;
          var vh = window.innerHeight || 800;
          var rawW = Math.min(sw + (ev.clientX - sx), vw - 12 - sl);
          var rawH = Math.min(sh + (ev.clientY - sy), vh - 12 - st);
          var box = auClampPosition(sl, st, rawW, rawH);
          win.el.style.left = box.left + "px";
          win.el.style.top = box.top + "px";
          win.el.style.width = box.width + "px";
          win.el.style.height = box.height + "px";
        };
        var up = function () {
          doc.removeEventListener("pointermove", move);
          doc.removeEventListener("pointerup", up);
          if (win.endPointer === up) win.endPointer = null;
        };
        win.endPointer = up;
        doc.addEventListener("pointermove", move);
        doc.addEventListener("pointerup", up);
      });
    }
  }

  // Both labels live on the button, so toggling needs no i18n lookup.
  function auToggleB64(btn) {
    var open = btn.getAttribute("aria-expanded") !== "true";
    var other = btn.getAttribute("data-au-b64-alt");
    btn.setAttribute("data-au-b64-alt", btn.textContent);
    btn.textContent = other;
    btn.setAttribute("aria-expanded", open ? "true" : "false");
    btn.parentNode.setAttribute("data-au-b64", open ? "expanded" : "collapsed");
    btn.nextSibling.hidden = !open;
  }

  function auAttachWindowEvents(win) {
    win.el.addEventListener("pointerdown", function () { auFocusWindow(win); });
    win.el.addEventListener("focusin", function () { auFocusWindow(win); });
    win.el.addEventListener("click", function (e) {
      var groupCall = e.target && e.target.closest && e.target.closest("[data-au-group-call]");
      if (groupCall) { auLoadCallIntoWindow(win, groupCall.getAttribute("data-au-group-call"), null); return; }
      var t = e.target;
      var b64 = t.closest("[data-au-b64-toggle]");
      if (b64) { auToggleB64(b64); return; }
      if (t.closest(".au-close")) { auCloseWindow(win); return; }
      if (t.closest(".au-pin")) { auTogglePin(win); return; }
      if (t.closest(".au-prev")) { auStepCall(win, -1); return; }
      if (t.closest(".au-next")) { auStepCall(win, 1); return; }
      if (t.closest(".au-wrap-btn")) { win.wrap = !win.wrap; auRenderWindowBody(win); return; }
      if (t.closest(".au-copy-btn")) { auCopyPlain(win); return; }
      if (t.closest(".au-sprev")) {
        if (win.matchCount > 0) {
          win.activeMatch = (win.activeMatch - 1 + win.matchCount) % win.matchCount;
          auRenderWindowBody(win);
        }
        return;
      }
      if (t.closest(".au-snext")) {
        if (win.matchCount > 0) {
          win.activeMatch = (win.activeMatch + 1) % win.matchCount;
          auRenderWindowBody(win);
        }
        return;
      }
      if (t.closest(".au-crumb-back")) {
        win.inspectEventId = null;
        win.activeSummary = null;
        if (win.eventId && !win.callId) {
          win.autoTab = true;
          auFetchEnvelope(win, win.eventId);
        } else {
          auFetchCallEnvelopes(win, win.primaryEventId, win.resultEventId);
        }
        return;
      }
      var tabBtn = t.closest(".au-tab");
      if (tabBtn) {
        var nextTab = tabBtn.getAttribute("data-au-tab");
        if (nextTab && AU_TABS.indexOf(nextTab) >= 0) {
          win.tab = nextTab;
          win.activeMatch = 0;
          auRenderWindowBody(win);
        }
        return;
      }
      var moreBtn = t.closest("[data-au-more]");
      if (moreBtn) {
        auLoadMorePart(win, moreBtn.getAttribute("data-au-more"), Number(moreBtn.getAttribute("data-au-offset") || "0"));
        return;
      }
      var evBtn = t.closest("[data-au-ev]");
      if (evBtn) {
        var evId = evBtn.getAttribute("data-au-ev");
        win.inspectEventId = evId;
        win.activeSummary = (win.linkedEvents || []).find(function (x) { return x.id === evId; }) || null;
        win.autoTab = !!(win.activeSummary && (win.activeSummary.kind === "compaction" ||
          win.activeSummary.subkind === "compact_failed" || win.activeSummary.subkind === "compaction_failed"));
        win.tab = "in";
        auFetchEnvelope(win, evId);
        return;
      }
      if (t.closest("[data-au-restart]")) {
        if (!win.inlineData) auLoadCallIntoWindow(win, win.callId, null);
        return;
      }
      if (t.closest("[data-au-retry-call]")) {
        auLoadCallIntoWindow(win, win.callId, null);
        return;
      }
      if (t.closest("[data-au-retry]")) {
        if (win.inlineData) return;
        if (win.tab === "out" && !win.inspectEventId && win.resultError && win.resultEventId) {
          auFetchResultEnvelope(win, win.resultEventId, win.reqToken);
          auRenderWindowBody(win);
        } else if (win.inspectEventId || win.eventId) {
          auFetchEnvelope(win, win.inspectEventId || win.eventId);
        } else {
          auLoadCallIntoWindow(win, win.callId, null);
        }
      }
    });

    var sinp = win.el.querySelector(".au-sinp");
    if (sinp) {
      sinp.addEventListener("input", function () {
        win.search = sinp.value || "";
        win.activeMatch = 0;
        win.spansDebounce = true;
        auRenderWindowBody(win);
      });
      sinp.addEventListener("keydown", function (e) {
        if (e.key === "Enter" && win.matchCount > 0) {
          e.preventDefault();
          win.activeMatch = e.shiftKey
            ? (win.activeMatch - 1 + win.matchCount) % win.matchCount
            : (win.activeMatch + 1) % win.matchCount;
          auRenderWindowBody(win);
        }
      });
    }
    auBindWindowDragResize(win);
  }

  function auEnsureWindow(initialTab) {
    var win = null;
    for (var i = auWindows.length - 1; i >= 0; i--) {
      if (!auWindows[i].pinned) { win = auWindows[i]; break; }
    }
    if (!win) {
      win = { rid: auSessionRid(), epoch: auControllerEpoch, id: ++auWinSeq, callId: "", eventId: "", pinned: false, tab: initialTab || "in", wrap: true, search: "", regex: false, caseSensitive: false, activeMatch: 0, matchCount: 0, reqToken: 0, spansToken: 0, spansDebounce: false, spans: null, spansPending: null, spansTimer: 0, cache: Object.create(null), linkedEvents: [] };
      auBuildWindowDOM(win);
      var box = auComputeWidePlacement(auWindows.filter(function (w) { return w.pinned; }).length);
      win.el.style.left = box.left + "px"; win.el.style.top = box.top + "px";
      win.el.style.width = box.width + "px"; win.el.style.height = box.height + "px";
      auAttachWindowEvents(win);
      doc.body.appendChild(win.el);
      auWindows.push(win);
    }
    auFocusWindow(win);
    auSyncDarkroom();
    return win;
  }

  function auLoadEventIntoWindow(win, eventId, opts) {
    ++win.reqToken;
    opts = opts || {};
    win.inlineData = null;
    win.triggerEl = null;
    win.groupCalls = null;
    win.callId = opts.callId || ""; win.eventId = opts.inspectEventId ? "" : eventId; win.inspectEventId = opts.inspectEventId || null;
    win.activeSummary = opts.summary || null; win.callSummary = opts.callSummary || null;
    win.primaryEventId = opts.primaryEventId || ""; win.resultEventId = opts.resultEventId || ""; win.resultEnvelope = null; win.resultError = null; win.resultLoading = false; win.linkedEvents = opts.linkedEvents || [];
    win.errorState = null; win.emptyState = false; win.partialCall = win.cutCall = false; win.activeMatch = 0;
    win.search = opts.search || ""; win.regex = !!opts.regex; win.caseSensitive = !!opts.caseSensitive;
    var rowEl = opts.rowEl, kind = opts.kind || (rowEl && rowEl.getAttribute("data-kind")) || (opts.summary && opts.summary.kind) || "";
    var pv = rowEl && rowEl.querySelector(".au-pv, .au-sysrow-lbl");
    win.toolLabel = opts.label || (pv && pv.textContent) || eventId;
    win.autoTab = !opts.tab;
    win.tab = opts.tab || (kind === "other" ? "raw" : "in");
    auSyncSelectedMarks();
    auFetchEnvelope(win, eventId);
  }

  function auCloseConvPop() {
    if (window.WsConvPop && typeof window.WsConvPop.close === "function") {
      window.WsConvPop.close(false);
    }
  }

  function auOpenCall(callId, rowEl) {
    if (!callId) return;
    auCloseConvPop();
    var win = auEnsureWindow("in");
    auLoadCallIntoWindow(win, callId, rowEl);
    win.el.focus();
  }

  // Server-emitted ids are authoritative, including continuations after a
  // mail flush. Never infer a group from a do- prefix in audit history.
  function auDoGroupSelection(head, events) {
    var group = head.getAttribute("data-do-group"), ids = new Set(), rows = [];
    q(".au-do-child[data-do-id]", $("convo")).forEach(function (li) {
      if (li.getAttribute("data-do-id") !== group) return;
      var row = li.querySelector(".au-row[data-call]");
      if (row) { ids.add(row.getAttribute("data-call")); rows.push(li.closest("[data-entry]")); }
    });
    var first = rows.find(Boolean), last = rows.filter(Boolean).pop();
    var before = first && first.previousElementSibling;
    while (before && !before.hasAttribute("data-at")) before = before.previousElementSibling;
    var since = (before || first) && (before || first).getAttribute("data-at");
    var until = last && last.getAttribute("data-at");
    if (!first) {
      var entries = q("[data-entry][data-at]", $("convo"));
      since = entries.length ? entries[entries.length - 1].getAttribute("data-at") : "";
      until = new Date().toISOString();
    }
    var selected = events.filter(function (ev) {
      return ids.has(ev.call_id) && (ev.kind === "tool_call" || ev.kind === "tool_result") &&
        since && until && auCmpStrNs(ev.at, since) >= 0 && auCmpStrNs(ev.at, until) <= 0;
    });
    return Array.from(ids).map(function (id) {
      return { id: id, events: selected.filter(function (ev) { return ev.call_id === id; }) };
    });
  }

  function auOpenDoGroup(head) {
    var parent = head.getAttribute("data-do-parent");
    if (parent) { auOpenCall(parent, head); return; }
    auCloseConvPop();
    var st = auHydratedSessions[auSessionRid()];
    var calls = auDoGroupSelection(head, st ? st.events : []);
    var win = auEnsureWindow("events");
    // Invalidate any previous envelope request before displaying cached rows.
    ++win.reqToken;
    win.inlineData = null; win.triggerEl = null;
    win.callId = ""; win.eventId = ""; win.inspectEventId = null;
    win.loading = false; win.errorState = null; win.emptyState = false; win.partialCall = win.cutCall = false;
    win.activeEnvelope = null; win.activeSummary = null; win.callSummary = null;
    win.resultEnvelope = null; win.resultError = null; win.resultLoading = false;
    win.toolLabel = "ws/do"; win.tab = "events";
    win.linkedEvents = calls.flatMap(function (call) { return call.events; });
    win.groupCalls = calls;
    auSyncSelectedMarks();
    auRenderWindowBody(win);
    win.el.focus();
  }

  function auOpenEvent(eventId, opts) {
    if (!eventId) return;
    auCloseConvPop();
    var win = auEnsureWindow(opts && opts.tab);
    auLoadEventIntoWindow(win, eventId, opts);
    win.el.focus();
  }

  function auUtf8ByteCount(s) {
    var str = String(s || ""), n = 0;
    for (var i = 0; i < str.length; i++) {
      var step = auUtf8Len(str, str.charCodeAt(i));
      n += step;
      if (step === 4) i++;
    }
    return n;
  }

  function auLoadInlineIntoWindow(win, opts) {
    if (!auWindowCurrent(win)) return;
    ++win.reqToken;
    auSpansCancel(win);
    opts = opts || {};
    var kind = opts.kind || "mail";
    var subkind = opts.subkind || "";
    var hasExplicitParts = opts.in != null || opts.out != null;
    var defaultTab = opts.tab || (subkind === "sent" ? "out" : "in");
    var inBody = hasExplicitParts ? String(opts.in || "") : (defaultTab === "in" ? String(opts.body || "") : "");
    var outBody = hasExplicitParts ? String(opts.out || "") : (defaultTab === "out" ? String(opts.body || "") : "");
    var metaObj = Object.create(null);
    if (opts.meta && typeof opts.meta === "object") {
      Object.keys(opts.meta).forEach(function (k) {
        if (opts.meta[k] != null && opts.meta[k] !== "") metaObj[k] = opts.meta[k];
      });
    }
    if (opts.failed) metaObj.is_error = true;

    win.groupCalls = null;
    win.callId = "";
    win.eventId = "";
    win.inspectEventId = null;
    win.autoTab = false;
    win.activeSummary = null;
    win.callSummary = null;
    win.primaryEventId = "";
    win.resultEventId = "";
    win.resultEnvelope = null;
    win.resultError = null;
    win.resultLoading = false;
    win.linkedEvents = [];
    win.loading = false;
    win.errorState = null;
    win.emptyState = false;
    win.partialCall = false;
    win.cutCall = false;
    win.activeMatch = 0;
    win.search = "";
    win.regex = false;
    win.caseSensitive = false;
    win.spans = null;
    win.inlineData = {
      title: opts.title || "",
      statusText: opts.statusText || "",
      failed: !!opts.failed
    };
    win.triggerEl = opts.rowEl || null;
    win.toolLabel = opts.title || (kind + (subkind ? ":" + subkind : ""));
    win.activeEnvelope = {
      id: "",
      kind: kind,
      subkind: subkind,
      at: opts.at || "",
      harness: opts.harness || auSessionHarness(),
      model_seen: opts.modelSeen !== false,
      in: inBody,
      out: outBody,
      in_bytes: auUtf8ByteCount(inBody),
      out_bytes: auUtf8ByteCount(outBody),
      raw_bytes: 0,
      meta: metaObj
    };
    win.tab = opts.tab || (outBody && !inBody ? "out" : "in");
    auSyncSelectedMarks();
    auRenderWindowBody(win);
  }

  function auOpenInline(opts) {
    if (!opts) return;
    auCloseConvPop();
    var initialTab = opts.tab || (opts.subkind === "sent" ? "out" : "in");
    var win = auEnsureWindow(initialTab);
    auLoadInlineIntoWindow(win, opts);
    win.el.focus();
  }

  function auCallSummaryDetails(target, convo) {
    if (!target || !target.closest || !convo) return null;
    var sum = target.closest("summary");
    if (!sum || !convo.contains(sum)) return null;
    var det = sum.parentElement || sum.parentNode;
    if (!det || det.tagName !== "DETAILS" || !det.classList || !det.classList.contains("au-call-details")) return null;
    return { details: det, summary: sum };
  }

  function auMailSummaryDetails(target, convo) {
    if (!target || !target.closest || !convo) return null;
    var sum = target.closest("summary");
    if (!sum || !convo.contains(sum)) return null;
    var det = sum.parentElement || sum.parentNode;
    if (!det || det.tagName !== "DETAILS" || !det.classList) return null;
    var isMail = det.classList.contains("mailline") || det.classList.contains("mail-notification");
    if (!isMail) return null;
    if (det.classList.contains("child-report") || det.classList.contains("agent-note") || det.classList.contains("agent-card")) {
      return null;
    }
    return { details: det, summary: sum };
  }

  function auOpenMailDetails(det, sum) {
    if (!det || !sum) return false;
    var block = (det.closest && det.closest("article.mail-block")) || det;
    var isNotif = det.classList.contains("mail-notification");
    var direction = det.classList.contains("sent") ? "sent" : (det.classList.contains("recv") ? "recv" : (isNotif ? "notification" : ""));
    var peerEl = sum.querySelector(".mpeer") || (isNotif ? sum.querySelector(".row-content b") : null);
    var peerName = peerEl ? peerEl.textContent.trim() : "";
    var peerHref = peerEl && peerEl.tagName === "A" ? (peerEl.getAttribute("href") || "") : "";
    var peerTitle = peerEl ? (peerEl.getAttribute("title") || "") : "";
    var previewEl = sum.querySelector(".mfirst");
    var preview = previewEl ? previewEl.textContent.trim() : "";
    var timeEl = sum.querySelector("time");
    var at = (block.getAttribute && block.getAttribute("data-at")) || (det.getAttribute && det.getAttribute("data-at")) ||
      (timeEl && (timeEl.getAttribute("datetime") || timeEl.textContent.trim())) || "";
    var clockText = timeEl ? timeEl.textContent.trim() : "";
    var tokEl = sum.querySelector(".au-tok");
    var tokText = tokEl ? tokEl.textContent.trim() : "";
    var tokTitle = tokEl ? (tokEl.getAttribute("title") || "") : "";
    var bodyEl = det.querySelector(".mbody, .wake-body");
    var body = bodyEl ? bodyEl.textContent : "";
    var nudge = (block.getAttribute && block.getAttribute("data-board-nudge")) || (det.getAttribute && det.getAttribute("data-board-nudge")) || "";
    var mailWake = (block.getAttribute && block.getAttribute("data-mail-wake")) || (det.getAttribute && det.getAttribute("data-mail-wake")) || "";
    var systemMail = (block.getAttribute && block.getAttribute("data-mail-system")) || (det.getAttribute && det.getAttribute("data-mail-system")) || "";
    var peerLead = !!sum.querySelector(".peer-lead");
    var failed = det.classList.contains("fail");
    var arrow = direction === "sent" ? "\u2192 " : (direction === "recv" ? "\u2190 " : "");
    var title = (arrow + peerName + (preview ? " \u00b7 " + preview : "")).trim() || (isNotif ? "Mail notification" : "Mail");
    var meta = {};
    if (direction) meta.direction = direction;
    if (peerName) meta.peer = peerName;
    if (peerTitle && peerTitle !== peerName) meta.peer_address = peerTitle;
    if (peerHref) meta.peer_link = peerHref;
    if (clockText) meta.time = clockText;
    if (tokTitle || tokText) meta.tokens = tokTitle || tokText;
    if (nudge) meta.board_nudge = nudge;
    if (mailWake) meta.mail_wake = mailWake;
    if (systemMail) meta.system_mail = systemMail;
    if (peerLead) meta.peer_lead = true;
    auOpenInline({
      kind: isNotif ? "mail_notification" : "mail",
      subkind: direction || (nudge ? "board_nudge" : ""),
      title: title,
      at: at,
      statusText: clockText,
      failed: failed,
      body: body,
      meta: meta,
      rowEl: sum
    });
    return true;
  }

  function auIsExternalAuditTrigger(target, convo) {
    if (!target || !target.closest) return false;
    if (target.closest(".au-hid[data-event-id]")) return true;
    if (!convo || !convo.contains(target)) return false;
    var sum = target.closest("summary");
    if (!sum) return false;
    var det = sum.parentElement || sum.parentNode;
    if (!det || det.tagName !== "DETAILS" || !det.classList) return false;
    if (det.getAttribute("data-audit-owner") === "compaction" && det.hasAttribute("data-has-audit")) return true;
    if (det.classList.contains("boundary-badge") && det.hasAttribute("data-has-audit")) {
      var body = det.querySelector(".conv-audit-items");
      if (body && body.querySelectorAll(".au-hid[data-event-id]").length === 1) return true;
    }
    return false;
  }

