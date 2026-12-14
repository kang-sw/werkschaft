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
      if (!r.ok) return r.text().then(function (msg) { throw { status: r.status, message: msg }; });
      return r.json();
    }).finally(function () {
      if (ctl) { auRequests.delete(ctl); if (win) win.requests.delete(ctl); }
    });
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
          '<span class="au-evtitle">' + auEsc(summary ? summary.title || call.id : call.id) + '</span></button></li>';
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
      win.errorState = { status: err && err.status || 0, message: err && err.message || String(err) };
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
      win.resultError = { status: err && err.status || 0, message: err && err.message || String(err) };
      auRenderWindowBody(win);
    });
  }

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
        win.errorState = { status: err && err.status || 0, message: err && err.message || String(err) };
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
    auFetchSession(url, { credentials: "same-origin", cache: "no-store" }, win).then(function (ans) {
      if (reqToken !== win.reqToken || !auWindowCurrent(win)) return;
      win.callSummary = ans && ans.call ? ans.call : null;
      win.linkedEvents = Array.isArray(ans && ans.events) ? ans.events : [];
      var targetId = win.callSummary ? win.callSummary.id : (win.linkedEvents[0] ? win.linkedEvents[0].id : "");
      if (!targetId) {
        win.loading = false;
        win.emptyState = true;
        auRenderWindowBody(win);
        return;
      }
      var resEv = win.linkedEvents.find(function (ev) {
        return ev && ev.id !== targetId && auIsResultSummary(ev, callId);
      });
      win.primaryEventId = targetId;
      win.resultEventId = resEv ? resEv.id : "";
      auFetchCallEnvelopes(win, win.primaryEventId, win.resultEventId);
    }).catch(function (err) {
      if (reqToken !== win.reqToken || !auWindowCurrent(win)) return;
      win.loading = false;
      win.errorState = { status: err && err.status || 0, message: err && err.message || String(err) };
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

  function auAttachWindowEvents(win) {
    win.el.addEventListener("pointerdown", function () { auFocusWindow(win); });
    win.el.addEventListener("focusin", function () { auFocusWindow(win); });
    win.el.addEventListener("click", function (e) {
      var groupCall = e.target && e.target.closest && e.target.closest("[data-au-group-call]");
      if (groupCall) { auLoadCallIntoWindow(win, groupCall.getAttribute("data-au-group-call"), null); return; }
      var t = e.target;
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
    win.errorState = null; win.emptyState = false; win.activeMatch = 0;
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
    win.loading = false; win.errorState = null; win.emptyState = false;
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

  function auHydrateCalls() {
    auHydrateTimer = null;
    var sessionId = auSessionRid(), epoch = auControllerEpoch;
    function current() { return epoch === auControllerEpoch && sessionId === auSessionRid(); }
    if (!sessionId || typeof fetch !== "function") return Promise.resolve();
    if (!auHasUnhydratedRows()) return Promise.resolve();
    var st = auGetHydrationState(sessionId);
    if (st.pending) return Promise.resolve();
    st.pending = true;

    function walkForward() {
      if (!current() || !st.after || !auHasUnhydratedRows()) return Promise.resolve();
      var prevAfter = st.after;
      return auFetchEventsPage(sessionId, "&after=" + encodeURIComponent(st.after)).then(function (page) {
        if (!current()) return;
        var evs = page && Array.isArray(page.events) ? page.events : [];
        auMergeHydrationEvents(st, evs);
        if (page && page.after) st.after = page.after;
        auApplyHydration(st.events, false);
        if (evs.length === 500 && page && page.after && page.after !== prevAfter && auHasUnhydratedRows()) {
          return walkForward();
        }
      });
    }

    function walkBackward() {
      if (!current() || st.end || !st.before || !auHasUnhydratedRows()) return Promise.resolve();
      return auFetchEventsPage(sessionId, "&before=" + encodeURIComponent(st.before)).then(function (page) {
        if (!current()) return;
        var evs = page && Array.isArray(page.events) ? page.events : [];
        auMergeHydrationEvents(st, evs);
        st.before = page && page.before ? page.before : "";
        st.end = !!(page && page.end) || !st.before;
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
        st.end = !!(page && page.end) || !st.before;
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
      if (st.end) auApplyHydration(st.events, true);
    }).catch(function (err) {
      if (!current()) return;
      if (err && err.status === 410 && !st.staleRetried) {
        st.staleRetried = true;
        st.initialized = false;
        st.before = "";
        st.after = "";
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
