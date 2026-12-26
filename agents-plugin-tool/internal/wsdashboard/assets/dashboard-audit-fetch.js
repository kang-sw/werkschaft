  // --- audit view: call list controller, lazy hydration, pinning, darkroom & keys ---
  var AU_PIN_MAX = 4;
  var AU_PIN_STEP = 24;
  var AU_WIDE_MIN = 1100;

  var auWindows = [];
  var auFocusedWin = null;
  var auWinSeq = 0;
  var auScrimEl = null;
  var auSheetBackEl = null;
  var auHydrateTimer = null;
  var auHydratedSessions = Object.create(null);
  var auControllerEpoch = 0, auRequests = new Set();

  function auFetchSession(url, options, win) {
    var ctl = typeof AbortController === "function" ? new AbortController() : null;
    if (ctl) {
      auRequests.add(ctl);
      if (win) (win.requests || (win.requests = new Set())).add(ctl);
      options.signal = ctl.signal;
    }
    return fetch(url, options).then(function (r) {
      if (!r.ok) return r.text().then(function (msg) {
        // A 404 marked incomplete means the scan budget ran out, not a miss.
        var incomplete = false;
        if (r.status === 404) { try { incomplete = JSON.parse(msg).incomplete === true; } catch (_) {} }
        throw { status: r.status, message: msg, incomplete: incomplete };
      });
      return r.json();
    }).finally(function () {
      if (ctl) { auRequests.delete(ctl); if (win) win.requests.delete(ctl); }
    });
  }
  function auErrorState(err) {
    return { status: err && err.status || 0, message: err && err.message || String(err), incomplete: !!(err && err.incomplete) };
  }
  if (typeof onSessionReset === "function") onSessionReset(function () {
    auControllerEpoch++;
    clearTimeout(auHydrateTimer); auHydrateTimer = null;
    if (auMutRaf) cancelAnimationFrame(auMutRaf);
    clearTimeout(auMutTimer);
    auMutRaf = auMutTimer = 0; auMutDirty = false;
    auWindows.slice().forEach(auCloseWindow);
    auRequests.forEach(function (ctl) { ctl.abort(); }); auRequests.clear();
    if (auScrimEl) auScrimEl.remove();
    if (auSheetBackEl) auSheetBackEl.remove();
    auScrimEl = auSheetBackEl = auFocusedWin = null;
    auHydratedSessions = Object.create(null);
    root.removeAttribute("data-au-darkroom");
  });
  if (typeof onSessionBoot === "function") onSessionBoot(auScheduleHydration);

  function auIsWide() {
    if (window.innerWidth < AU_WIDE_MIN) return false;
    var grid = $("grid");
    if (grid && grid.getAttribute("data-layout") === "tabs") return false;
    return true;
  }

  function auSessionRid() {
    return root.getAttribute("data-rid") || rid || "";
  }

  function auSessionHarness() {
    var hb = doc.querySelector(".tph-id[data-h]");
    return hb ? hb.getAttribute("data-h") || "" : "";
  }

  function auCompactionOwnerOf(el) {
    if (!el || el.tagName !== "SUMMARY") return null;
    var p = el.parentElement || el.parentNode;
    return (p && p.tagName === "DETAILS" && p.getAttribute && p.getAttribute("data-audit-owner") === "compaction") ? p : null;
  }

  function auRowEventId(el) {
    if (!el || !el.getAttribute) return "";
    var evId = el.getAttribute("data-event-id");
    if (evId) return evId;
    var comp = auCompactionOwnerOf(el);
    return comp ? (comp.getAttribute("data-audit-event-id") || "") : "";
  }

  function auCallElements() {
    var box = $("convo");
    if (!box) return [];
    return q('.au-row[data-call], .au-hid[data-event-id], .au-sysrow[data-event-id], .boundary-badge[data-audit-owner="compaction"][data-has-audit] > summary', box);
  }

  function auVisibleAuditRows() {
    return auCallElements().filter(function (el) {
      if (el.classList && el.classList.contains("au-hid") && el.closest && el.closest('details[data-audit-owner="compaction"]')) return false;
      var parent = el.tagName === "SUMMARY" ? (el.parentElement && el.parentElement.parentElement) : el.parentElement;
      return !el.hidden && !el.closest("[hidden]") && !(parent && parent.closest("details:not([open])"));
    });
  }

  function auRowIndex(win, rows) {
    for (var i = 0; i < rows.length; i++) {
      var comp = auCompactionOwnerOf(rows[i]);
      if (comp) {
        if (!win.eventId) continue;
        if (comp.getAttribute("data-audit-event-id") === win.eventId) return i;
        var owned = q(".au-hid[data-event-id]", comp);
        for (var m = 0; m < owned.length; m++) {
          if (owned[m].getAttribute("data-event-id") === win.eventId) return i;
        }
        continue;
      }
      var evId = rows[i].getAttribute("data-event-id");
      if (win.eventId ? evId === win.eventId : (!evId && rows[i].getAttribute("data-call") === win.callId)) return i;
    }
    return -1;
  }

  function auRevealCallRow(row) {
    if (!row) return;
    if (typeof row.scrollIntoView === "function") {
      try { row.scrollIntoView({ block: "nearest" }); } catch (e) {}
    }
  }

  function auSyncSelectedMarks() {
    var box = $("convo");
    if (!box) return;
    if (!auWindows.length) {
      if (box.querySelector(".au-sel")) {
        var prevSel = q(".au-sel", box);
        for (var p = 0; p < prevSel.length; p++) prevSel[p].classList.remove("au-sel");
      }
      return;
    }
    var activeCalls = Object.create(null), activeEvents = Object.create(null);
    var activeTriggers = new Set();
    for (var i = 0; i < auWindows.length; i++) {
      if (auWindows[i].eventId) activeEvents[auWindows[i].eventId] = true;
      else if (auWindows[i].callId) activeCalls[auWindows[i].callId] = true;
      if (auWindows[i].triggerEl && auWindows[i].triggerEl.isConnected && box.contains(auWindows[i].triggerEl)) {
        activeTriggers.add(auWindows[i].triggerEl);
      }
    }
    var wanted = new Set();
    var rows = auCallElements();
    for (var j = 0; j < rows.length; j++) {
      if (auCompactionOwnerOf(rows[j])) continue;
      var evId = rows[j].getAttribute("data-event-id");
      if (evId ? !!activeEvents[evId] : !!activeCalls[rows[j].getAttribute("data-call")]) {
        wanted.add(rows[j]);
      }
    }
    var compOwners = q(".boundary-badge", box);
    for (var k = 0; k < compOwners.length; k++) {
      var owner = compOwners[k];
      var selected = false;
      var primaryId = owner.getAttribute("data-audit-event-id");
      if (primaryId && activeEvents[primaryId]) selected = true;
      if (!selected) {
        var ownedRows = q(".au-hid[data-event-id]", owner);
        for (var m = 0; m < ownedRows.length; m++) {
          if (activeEvents[ownedRows[m].getAttribute("data-event-id")]) { selected = true; break; }
        }
      }
      if (selected) wanted.add(owner);
    }
    activeTriggers.forEach(function (el) { wanted.add(el); });
    var curSel = q(".au-sel", box);
    for (var s = 0; s < curSel.length; s++) {
      if (!wanted.has(curSel[s])) curSel[s].classList.remove("au-sel");
    }
    wanted.forEach(function (el) { el.classList.add("au-sel"); });
  }

  function auClampPosition(left, top, width, height) {
    var vw = window.innerWidth || 1280;
    var vh = window.innerHeight || 800;
    var maxW = Math.max(320, vw - 24);
    var maxH = Math.max(260, vh - 54);
    var w = Math.min(Math.max(360, width), maxW);
    var h = Math.min(Math.max(300, height), maxH);
    var l = Math.max(12, Math.min(vw - w - 12, left));
    var t = Math.max(42, Math.min(vh - h - 12, top));
    return { left: Math.round(l), top: Math.round(t), width: Math.round(w), height: Math.round(h) };
  }

  function auComputeWidePlacement(step) {
    var vw = window.innerWidth || 1440;
    var vh = window.innerHeight || 900;
    var c = $("convo");
    var cr = c ? c.getBoundingClientRect() : null;
    var convoRight = cr && cr.width > 0 ? cr.right : Math.round(vw * 0.44);
    var availRight = vw - convoRight - 28;
    var w = Math.min(720, Math.max(460, availRight));
    var h = Math.min(Math.round(vh * 0.8), 760);
    var baseLeft = availRight >= 440 ? convoRight + 14 : vw - w - 20;
    var baseTop = Math.max(46, Math.round((vh - h) * 0.35));
    return auClampPosition(baseLeft + (step || 0) * AU_PIN_STEP, baseTop + (step || 0) * AU_PIN_STEP, w, h);
  }

  function auEnsureBackdrop() {
    if (!auScrimEl) {
      auScrimEl = doc.createElement("div");
      auScrimEl.className = "au-scrim";
      auScrimEl.hidden = true;
      auScrimEl.addEventListener("click", function () {
        auCloseUnpinned();
      });
      doc.body.appendChild(auScrimEl);
    }
    if (!auSheetBackEl) {
      auSheetBackEl = doc.createElement("div");
      auSheetBackEl.className = "au-sheet-backdrop";
      auSheetBackEl.hidden = true;
      auSheetBackEl.addEventListener("click", function () {
        auCloseUnpinned();
      });
      doc.body.appendChild(auSheetBackEl);
    }
  }

  function auSyncDarkroom() {
    auEnsureBackdrop();
    var hasUnpinned = auWindows.some(function (w) { return !w.pinned; });
    var wide = auIsWide();
    var darkroom = wide && hasUnpinned;
    var sheet = !wide && hasUnpinned;
    root.toggleAttribute("data-au-darkroom", darkroom);
    if (auScrimEl) auScrimEl.hidden = !darkroom;
    if (auSheetBackEl) auSheetBackEl.hidden = !sheet;
    doc.dispatchEvent(new CustomEvent("ws-audit"));
  }

  function auFocusWindow(win) {
    auFocusedWin = win || null;
    for (var i = 0; i < auWindows.length; i++) {
      auWindows[i].el.classList.toggle("au-focus", auWindows[i] === win);
    }
  }

  function auUpdateNavButtons(win) {
    var rows = auVisibleAuditRows(), idx = auRowIndex(win, rows);
    var prevBtn = win.el.querySelector(".au-prev");
    var nextBtn = win.el.querySelector(".au-next");
    if (prevBtn) prevBtn.disabled = idx <= 0;
    if (nextBtn) nextBtn.disabled = idx < 0 || idx >= rows.length - 1;
  }

  function auSyncWindowHeader(win) {
    var badgeSlot = win.el.querySelector(".au-hbadge");
    var nameEl = win.el.querySelector(".au-wname");
    var statEl = win.el.querySelector(".au-wstatus");
    var pinBtn = win.el.querySelector(".au-pin");
    var crumbEl = win.el.querySelector(".au-crumb");
    var crumbLbl = win.el.querySelector(".au-crumb-label");

    var harness = (win.activeEnvelope && win.activeEnvelope.harness) || auSessionHarness();
    if (badgeSlot) {
      badgeSlot.innerHTML = harness ? '<span class="hb sm" data-h="' + auEsc(harness) + '"></span>' : "";
    }
    var title = win.toolLabel || (win.callSummary && win.callSummary.title) || win.callId || wsT("js.audit.window.title");
    if (win.activeEnvelope && (win.inspectEventId || win.eventId)) {
      title = (win.activeEnvelope.kind || "") + (win.activeEnvelope.subkind ? ":" + win.activeEnvelope.subkind : "");
    }
    if (nameEl) nameEl.textContent = title;
    win.el.setAttribute("aria-label", title);

    if (statEl) {
      if (win.loading) {
        statEl.textContent = wsT("js.audit.loading");
        statEl.className = "au-wstatus";
        statEl.hidden = false;
      } else if (win.inlineData) {
        if (win.inlineData.failed) {
          statEl.textContent = wsT("js.audit.status.failed");
          statEl.className = "au-wstatus au-err";
          statEl.hidden = false;
        } else if (win.inlineData.statusText) {
          statEl.textContent = win.inlineData.statusText;
          statEl.className = "au-wstatus au-ok";
          statEl.hidden = false;
        } else {
          statEl.hidden = true;
        }
      } else if (win.callSummary || win.activeEnvelope || (!win.inspectEventId && win.resultEnvelope)) {
        var err = auEnvelopeHasError(win.activeEnvelope) || (!win.inspectEventId && auEnvelopeHasError(win.resultEnvelope));
        var est = !err && win.activeEnvelope && win.activeEnvelope.kind === "compaction" && !!(win.activeEnvelope.meta && win.activeEnvelope.meta.estimated);
        statEl.textContent = err ? wsT("js.audit.status.failed") : (est ? wsT("js.audit.compaction.estimated") : wsT("js.audit.status.ok"));
        statEl.className = "au-wstatus " + (err ? "au-err" : (est ? "au-est" : "au-ok"));
        statEl.hidden = false;
      } else {
        statEl.hidden = true;
      }
    }
    if (pinBtn) pinBtn.setAttribute("aria-pressed", win.pinned ? "true" : "false");

    if (crumbEl && crumbLbl) {
      if (win.inspectEventId) {
        crumbEl.hidden = false;
        crumbLbl.textContent = wsT("js.audit.inspecting", win.inspectEventId);
      } else {
        crumbEl.hidden = true;
      }
    }

    var cntEl = win.el.querySelector('[data-au-tab="events"] .au-tab-cnt');
    if (cntEl) {
      var n = Array.isArray(win.linkedEvents) ? win.linkedEvents.length : 0;
      cntEl.textContent = String(n);
      cntEl.hidden = n === 0;
    }

    var tabs = q(".au-tab", win.el);
    for (var i = 0; i < tabs.length; i++) {
      var t = tabs[i].getAttribute("data-au-tab");
      tabs[i].setAttribute("aria-selected", t === win.tab ? "true" : "false");
    }
    auUpdateNavButtons(win);
  }

  var AU_SPANS_DEBOUNCE_MS = 200;

  function auWindowCurrent(win) {
    return !win.closed && (!win.rid || win.rid === auSessionRid()) &&
      (win.epoch == null || win.epoch === auControllerEpoch) && win.el.isConnected;
  }

  // The bytes of each stored body this viewer holds, for the spans request:
  // a body paged in by range follow-ups is matched only as far as it is
  // loaded; one loaded whole is matched whole (undefined: the server's
  // default).
  function auLoadedBytes(ev, part) {
    if (ev.range && ev.range[part] && typeof ev.range[part].offset === "number") return ev.range[part].offset;
    if (ev.loadedBytes && typeof ev.loadedBytes[part] === "number") return ev.loadedBytes[part];
    return undefined;
  }

  function auSpansKey(win, ev) {
    var key = [ev.id, win.search, win.regex ? 1 : 0, win.caseSensitive ? 1 : 0];
    ["in", "out", "raw"].forEach(function (part) {
      var n = auLoadedBytes(ev, part);
      key.push(n == null ? "" : n);
    });
    return key.join("\u0001");
  }

  function auSpansUrl(win, ev) {
    var url = "/s/" + encodeURIComponent(win.rid || auSessionRid()) + "/audit/event/" + encodeURIComponent(ev.id) +
      "?only=matches&q=" + encodeURIComponent(win.search) + (win.regex ? "&regex=1" : "") + (win.caseSensitive ? "&case=1" : "");
    ["in", "out", "raw"].forEach(function (part) {
      var n = auLoadedBytes(ev, part);
      if (n != null) url += "&through_" + part + "=" + n;
    });
    return url;
  }

  function auSpansCancel(win) {
    win.spansToken = (win.spansToken || 0) + 1;
    if (win.spansTimer) { clearTimeout(win.spansTimer); win.spansTimer = 0; }
    win.spansPending = null;
    if (win.spansController) { win.spansController.abort(); win.spansController = null; }
  }

  // The server's match spans for the displayed envelope under the window's
  // find text: {parts} once they are here, {error} when the server refused the
  // query (its text is shown, zero matches), {pending} while they are asked
  // for. The request is debounced when the find box changed, and an answer
  // for a superseded request is dropped (the latest-request guard).
  function auLocalInlineSpans(text, needle, caseSensitive) {
    var src = String(text || ""), q = String(needle || "");
    if (!src || !q) return { spans: [], capped: false };
    var lines = src.split("\n");
    if (src.endsWith("\n")) lines.pop();
    var target = caseSensitive ? q : q.toLowerCase();
    var spans = [], capped = false;
    for (var i = 0; i < lines.length; i++) {
      var line = lines[i].replace(/\r$/, "");
      var hay = caseSensitive ? line : line.toLowerCase();
      var from = 0, idx;
      while ((idx = hay.indexOf(target, from)) >= 0) {
        if (spans.length >= 2000) { capped = true; break; }
        spans.push({ line: i + 1, start: idx, end: idx + q.length });
        from = idx + Math.max(1, q.length);
      }
      if (capped) break;
    }
    return { spans: spans, capped: capped };
  }

  function auSpansFor(win, ev) {
    var searchable = win.tab === "in" || win.tab === "out" || (win.tab === "raw" && !!ev && ev.kind === "other");
    if (!win.search || !searchable || !ev) {
      if (!win.search || !searchable) { auSpansCancel(win); win.spans = null; }
      win.spansDebounce = false;
      return { parts: null, pending: false, error: "" };
    }
    if (!ev.id) {
      auSpansCancel(win);
      win.spansDebounce = false;
      if (win.inlineData && (win.tab === "in" || win.tab === "out")) {
        var parts = {};
        parts[win.tab] = auLocalInlineSpans(ev[win.tab], win.search, !!win.caseSensitive);
        return { parts: parts, pending: false, error: "" };
      }
      return { parts: null, pending: false, error: "" };
    }
    var key = auSpansKey(win, ev);
    if (win.spans && win.spans.key === key) {
      return { parts: win.spans.parts || null, pending: false, error: win.spans.error || "" };
    }
    if (!win.spansPending || win.spansPending.key !== key) {
      auSpansCancel(win);
      var token = win.spansToken;
      win.spansPending = { key: key };
      var run = function () {
        win.spansTimer = 0;
        if (!auWindowCurrent(win)) return;
        var ctl = typeof AbortController === "function" ? new AbortController() : null;
        win.spansController = ctl;
        fetch(auSpansUrl(win, ev), { credentials: "same-origin", cache: "no-store", signal: ctl ? ctl.signal : undefined }).then(function (r) {
          return r.text().then(function (txt) {
            var body = null;
            try { body = JSON.parse(txt); } catch (e) {}
            if (!r.ok) throw { message: (body && body.error) || txt || ("HTTP " + r.status) };
            return body || {};
          });
        }).then(function (ans) {
          if (token !== win.spansToken || !auWindowCurrent(win)) return;
          win.spansPending = null;
          win.spans = { key: key, parts: ans.matches || {} };
          auRenderWindowBody(win);
        }).catch(function (err) {
          if (token !== win.spansToken || !auWindowCurrent(win)) return;
          win.spansPending = null;
          win.spans = { key: key, error: String(err && err.message || err) };
          auRenderWindowBody(win);
        });
      };
      if (win.spansDebounce) win.spansTimer = setTimeout(run, AU_SPANS_DEBOUNCE_MS);
      else run();
      win.spansDebounce = false;
    }
    return { parts: null, pending: true, error: "" };
  }

  function auDisposeWsDoInspect(win, clearRef) {
    if (!win) return;
    var fn = win.wsDoDispose;
    if (clearRef) win.wsDoDispose = null;
    if (typeof fn === "function") fn();
    else if (typeof WsDoInspect !== "undefined" && WsDoInspect && typeof WsDoInspect.dispose === "function") WsDoInspect.dispose(win);
  }

  // A re-read call summary reaches every open window on that call.
  function auRefreshCallWindows(callId, answer) {
    auWindows.forEach(function (win) {
      if (win.callId !== callId || win.inspectEventId || win.groupCalls || win.loading || !answer.call) return;
      var events = Array.isArray(answer.events) ? answer.events : [];
      // A RAW-only answer may hold fewer events than the window already has.
      if (events.length < (win.linkedEvents || []).length) events = win.linkedEvents;
      var resSum = events.find(function (e) { return auIsResultSummary(e, callId); });
      var newResult = !!(resSum && resSum.id && resSum.id !== win.resultEventId && resSum.id !== win.primaryEventId);
      if (!newResult && JSON.stringify([win.callSummary, win.linkedEvents]) === JSON.stringify([answer.call, events])) return;
      win.callSummary = answer.call;
      win.linkedEvents = events;
      if (newResult) {
        win.resultEventId = resSum.id;
        if (!win.resultEnvelope && !win.resultLoading) auFetchResultEnvelope(win, resSum.id, win.reqToken);
      }
      // Body tabs keep their scroll and selection.
      if (win.tab === "meta" || win.tab === "events") auRenderWindowBody(win);
      else auSyncWindowHeader(win);
    });
  }

  function auRenderWindowBody(win) {
    if (!auWindowCurrent(win)) return;
    auDisposeWsDoInspect(win, true);
    auSyncWindowHeader(win);
    var tbar = win.el.querySelector(".au-tbar");
    var panel = win.el.querySelector(".au-panel");
    var wrapBtn = win.el.querySelector(".au-wrap-btn");
    var scntEl = win.el.querySelector(".au-scnt");
    if (!panel) return;

    var codeTab = win.tab === "in" || win.tab === "out" || win.tab === "raw";
    var outErr = win.tab === "out" && !win.inspectEventId && win.resultError;
    var outLoading = win.tab === "out" && !win.inspectEventId && win.resultLoading && !win.resultEnvelope;
    if (tbar) tbar.hidden = !codeTab || !!win.errorState || !!win.emptyState || !!outErr || !!outLoading;
    var partialEl = win.el.querySelector(".au-partial");
    if (partialEl) partialEl.hidden = !win.partialCall || !!win.loading || !!win.errorState;
    var cutEl = win.el.querySelector(".au-cut");
    if (cutEl) cutEl.hidden = !win.cutCall || !!win.loading || !!win.errorState;
    if (wrapBtn) wrapBtn.setAttribute("aria-pressed", win.wrap ? "true" : "false");

    if (win.loading) {
      panel.innerHTML = '<div class="au-state">' + auEsc(wsT("js.audit.loading")) + "</div>";
      win.currentPlain = "";
      return;
    }
    if (win.errorState) {
      panel.innerHTML = auRenderWindowError(win.errorState);
      win.currentPlain = "";
      return;
    }
    if (win.emptyState) {
      panel.innerHTML = '<div class="au-state"><strong>' + auEsc(wsT("js.audit.empty.title")) + "</strong><span>" + auEsc(wsT("js.audit.empty.sub")) + "</span></div>";
      win.currentPlain = "";
      return;
    }

    if (win.tab === "meta") {
      panel.innerHTML = auRenderMetaGrid(win);
      win.currentPlain = "";
      return;
    }
    if (win.tab === "events") {
      panel.innerHTML = win.groupCalls ? '<ul class="au-evlist">' + win.groupCalls.map(function (call) {
        var summary = call.events.find(function (ev) { return ev.kind === "tool_call"; }) || call.events[0];
        return '<li><button type="button" class="au-evrow" data-au-group-call="' + auEsc(call.id) + '">' +
          '<span class="au-evkind">' + auEsc(summary ? summary.subkind || summary.kind : call.id) + '</span>' +
          '<span class="au-evtitle">' + auEsc(summary ? summary.title || call.id : call.id) + '</span>' + auInnerBadge(call.events) + '</button></li>';
      }).join("") + '</ul>' : auRenderLinkedEventsTab(win);
      win.currentPlain = "";
      return;
    }
    if (outErr) {
      panel.innerHTML = auRenderWindowError(win.resultError);
      win.currentPlain = "";
      return;
    }
    if (outLoading) {
      panel.innerHTML = '<div class="au-state">' + auEsc(wsT("js.audit.loading")) + "</div>";
      win.currentPlain = "";
      return;
    }

    var ev = auDisplayedEnvelope(win);
    if (!ev) {
      panel.innerHTML = '<div class="au-state">' + auEsc(wsT("js.audit.part.empty")) + "</div>";
      win.currentPlain = "";
      return;
    }

    var res;
    var spans = auSpansFor(win, ev);
    var opts = { wrap: win.wrap, search: win.search, regex: !!win.regex, caseSensitive: !!win.caseSensitive, activeMatch: win.activeMatch, matches: spans.parts };
    if (win.tab === "raw") {
      res = auRenderRawTab(ev, opts);
    } else {
      // ws/do calls get the inspector view; it declines (null) under search,
      // truncation, redaction or unparsable bodies.
      res = (typeof WsDoInspect !== "undefined" && WsDoInspect.render(ev, win.tab, win)) || auRenderBodyContent(ev, win.tab, opts);
    }
    panel.innerHTML = res.html;
    win.matchCount = res.matchCount;
    win.currentPlain = res.plainText || "";
    if (res.wsdo) {
      var wsDoDispose = WsDoInspect.bind(panel, win, res);
      if (typeof wsDoDispose === "function") win.wsDoDispose = wsDoDispose;
    }

    if (scntEl) {
      var scntErr = win.search && spans.error ? spans.error : "";
      scntEl.classList.toggle("au-scnt-err", !!scntErr);
      if (scntErr) scntEl.setAttribute("title", scntErr); else scntEl.removeAttribute("title");
      if (scntErr) {
        scntEl.textContent = scntErr;
      } else if (win.search && spans.pending) {
        scntEl.textContent = "\u2026";
      } else if (win.search) {
        var cur = res.matchCount > 0 ? ((win.activeMatch % res.matchCount) + res.matchCount) % res.matchCount + 1 : 0;
        scntEl.textContent = res.matchCount > 0 ? cur + "/" + res.matchCount + (res.matchCapped ? "+" : "") : "0";
      } else {
        scntEl.textContent = "";
      }
    }
    var sinpEl = win.el.querySelector(".au-sinp");
    if (sinpEl && sinpEl.value !== (win.search || "")) sinpEl.value = win.search || "";
    var jumpEl = win.search && res.matchCount > 0 ? panel.querySelector(".au-hit.au-hit-cur") : null;
    if (jumpEl && typeof jumpEl.scrollIntoView === "function") {
      try { jumpEl.scrollIntoView({ block: "nearest", inline: "nearest" }); } catch (e) {}
    }
  }

  function auIsResultSummary(ev, callId) {
    if (!ev || ev.call_id !== callId) return false;
    return ev.kind === "tool_result" || (ev.kind === "subagent" && ev.subkind === "tool_result");
  }

  // One call lookup, RAW first: the archive is scanned only for a call RAW does
  // not hold, and its answer replaces the RAW one. Resolves null once current()
  // turns false. A failed archive request resolves with the RAW answer and the
  // error, so each caller decides what a partial answer is worth.
  function auLookupCall(url, fetchJSON, current) {
    return fetchJSON(url + "&include_archived=0").then(function (raw) {
      if (!current()) return null;
      if (raw && raw.call) return { answer: raw };
      return fetchJSON(url + "&include_archived=1").then(function (answer) {
        return current() ? { answer: answer } : null;
      }, function (error) {
        return current() ? { answer: raw, error: error } : null;
      });
    });
  }

  function auAutoEventTab(ev) {
    if (!ev) return "in";
    if (ev.kind === "other") return "raw";
    var hasIn = !!(ev.in || (ev.stored_trunc && ev.stored_trunc.in) || (ev.redacted && ev.redacted.in));
    var hasOut = !!(ev.out || (ev.stored_trunc && ev.stored_trunc.out) || (ev.redacted && ev.redacted.out));
    if (ev.kind === "compaction" || ev.subkind === "compact_failed" || ev.subkind === "compaction_failed") {
      if (hasOut) return "out";
      if (hasIn) return "in";
      return "meta";
    }
    if (ev.kind !== "tool_call" && !hasIn && hasOut) return "out";
    return "in";
  }

  function auFetchEnvelope(win, eventId) {
    if (!auWindowCurrent(win)) return;
    var reqToken = ++win.reqToken;
    if (!eventId) {
      win.loading = false;
      win.activeEnvelope = null;
      auRenderWindowBody(win);
      return;
    }
    if (win.cache[eventId]) {
      win.loading = false;
      win.errorState = null;
      win.activeEnvelope = win.cache[eventId];
      if (win.autoTab) win.tab = auAutoEventTab(win.activeEnvelope);
      win.autoTab = false;
      auRenderWindowBody(win);
      return;
    }
    win.activeEnvelope = null;
    win.resultLoading = false; win.resultEnvelope = null; win.resultError = null;
    win.loading = true;
    win.errorState = null;
    auRenderWindowBody(win);
    var url = "/s/" + encodeURIComponent(win.rid || auSessionRid()) + "/audit/event/" + encodeURIComponent(eventId);
    auFetchSession(url, { credentials: "same-origin", cache: "no-store" }, win).then(function (ev) {
      if (reqToken !== win.reqToken || !auWindowCurrent(win)) return;
      win.loading = false;
      win.cache[eventId] = ev;
      win.activeEnvelope = ev;
      if (win.autoTab) win.tab = auAutoEventTab(ev);
      win.autoTab = false;
      auRenderWindowBody(win);
    }).catch(function (err) {
      if (reqToken !== win.reqToken || !auWindowCurrent(win)) return;
      win.loading = false;
      win.errorState = auErrorState(err);
      auRenderWindowBody(win);
    });
  }

  function auFetchResultEnvelope(win, resultId, reqToken) {
    if (!auWindowCurrent(win)) return;
    if (!resultId) {
      win.resultLoading = false;
      win.resultError = null;
      win.resultEnvelope = null;
      return;
    }
    if (win.cache[resultId]) {
      win.resultLoading = false;
      win.resultError = null;
      win.resultEnvelope = win.cache[resultId];
      return;
    }
    win.resultLoading = true;
    win.resultError = null;
    win.resultEnvelope = null;
    var url = "/s/" + encodeURIComponent(win.rid || auSessionRid()) + "/audit/event/" + encodeURIComponent(resultId);
    auFetchSession(url, { credentials: "same-origin", cache: "no-store" }, win).then(function (ev) {
      if (reqToken !== win.reqToken || !auWindowCurrent(win)) return;
      win.resultLoading = false;
      win.resultError = null;
      win.cache[resultId] = ev;
      win.resultEnvelope = ev;
      auRenderWindowBody(win);
    }).catch(function (err) {
      if (reqToken !== win.reqToken || !auWindowCurrent(win)) return;
      win.resultLoading = false;
      win.resultEnvelope = null;
      win.resultError = auErrorState(err);
      auRenderWindowBody(win);
    });
  }

