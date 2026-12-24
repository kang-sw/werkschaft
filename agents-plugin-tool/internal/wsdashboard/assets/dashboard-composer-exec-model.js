  // --- the owner exec model -------------------------------------------------
  // One owner-scope model (WsExecHudModel, frontend/src/exec-hud-model.ts; the
  // optional classic bundle) holds the open lead's own jobs for the strip, the
  // peek and this history. Its list is read from /exec/changes with the model's
  // cursor (no-store; a 304 keeps everything), or /exec/jobs once the daemon
  // answered 404 for the delta route; any other error is retried, never taken
  // for an older daemon. One read is in flight; asks during it coalesce into
  // one more. Each read remembers who asked ("hud": the strip, "hist": the
  // history poll), so a refusal (404/403 on the list) retires only the
  // consumers that asked, and a history-only read never mounts the strip. A
  // session swap drops the model, which invalidates every read it issued.
  var XHM = window.WsExecHudModel && typeof window.WsExecHudModel.createModel === "function" ? window.WsExecHudModel : null;
  var xoModel = null, xoBusy = false, xoWant = null, xoRetryT = 0, xoRetryMs = 0, XO_REQ_MS = 10000;
  function xoGet() {
    if (!xoModel && XHM && cexecEnabled) {
      xoModel = XHM.createModel({ scope: "owner", dismissed: typeof xhDismissed !== "undefined" && xhDismissed ? Object.keys(xhDismissed) : [] });
    }
    return xoModel;
  }
  // A bounded GET answering { status, body }: a 304 or a refusal has no body,
  // and a network error, a timeout or a body that is not JSON is status 0 (the
  // model's retry).
  function xoFetch(url) {
    var ac = window.AbortController ? new AbortController() : null, t = setTimeout(function () { if (ac) ac.abort(); }, XO_REQ_MS);
    var opts = { credentials: "same-origin", cache: "no-store" };
    if (ac) opts.signal = ac.signal;
    return fetch(url, opts).then(function (r) {
      if (r.status !== 200) return { status: r.status, body: null };
      return r.json().then(function (b) { return { status: 200, body: b }; }, function () { return { status: 0, body: null }; });
    }).then(function (v) { clearTimeout(t); return v; }, function () { clearTimeout(t); return { status: 0, body: null }; });
  }
  function xoWanted(who) {
    if (who === "hud") return typeof xhEnabled !== "undefined" && xhEnabled && !xhAbsent;
    return !histJobsAbsent && histHasPending();
  }
  function xoRefresh(who) {
    if (!xoGet()) return;
    (xoWant = xoWant || Object.create(null))[who] = true;
    if (!xoBusy) xoRun();
  }
  function xoRun() {
    var m = xoModel, asked = xoWant, any = false, w;
    xoWant = null;
    if (!m || !asked) return;
    for (w in asked) { if (xoWanted(w)) any = true; else delete asked[w]; }
    if (!any) return;
    clearTimeout(xoRetryT);
    xoRetryT = 0;
    xoBusy = true;
    var tok = m.issueList(), live = typeof sessionCurrent === "function" ? sessionCurrent() : null;
    xoFetch(m.listURL(rid, tok)).then(function (x) {
      // A swap dropped this model (and cleared xoBusy): the answer is not ours.
      if ((live && !live()) || m !== xoModel) return;
      xoBusy = false;
      xoSettle(m, m.applyList(tok, x.status, x.body), asked);
    });
  }
  function xoSettle(m, u, asked) {
    var w;
    if (u.fallback) {
      // The delta route is unknown to this daemon: the same askers read the full list now.
      for (w in asked) (xoWant = xoWant || Object.create(null))[w] = true;
    } else if (u.absent) {
      // The list was refused: those who asked stop asking; the rest see it emptied.
      if (asked.hist) { histJobsAbsent = true; histDropPending(); }
      if (asked.hud && typeof xhOnAbsent === "function") xhOnAbsent();
      else if (typeof xhOnList === "function") xhOnList(u);
    } else if (u.accepted) {
      xoRetryMs = 0;
      // A 304 or an empty delta still settles pending history and stops.
      if (typeof xhOnList === "function") xhOnList(u);
      histRetire(u.removed);
      bangHistOnModel();
      histReschedule();
    } else if (u.retry) {
      if (asked.hist) histReschedule();
      // A read that fails keeps the strip's refresh owed: read again after a
      // growing pause, unless another ask is already queued.
      if (asked.hud && !xoWant) {
        xoRetryMs = Math.min(15000, xoRetryMs ? xoRetryMs * 2 : 1000);
        xoRetryT = setTimeout(function () { xoRetryT = 0; xoRefresh("hud"); }, xoRetryMs);
      }
    }
    if (xoWant && m === xoModel) xoRun();
  }
  if (typeof onSessionReset === "function") onSessionReset(function () {
    if (xoModel) xoModel.resetSession();
    xoModel = null;
    xoBusy = false;
    xoWant = null;
    clearTimeout(xoRetryT);
    xoRetryT = xoRetryMs = 0;
    histJobsAbsent = false;
    histDropPending();
    histSubTags = Object.create(null);
  });
  window.addEventListener("ws:cexec-admitted", function (e) {
    if (!cexecEnabled || histJobsAbsent) return;
    var d = e && e.detail;
    if (!d || d.origin !== "cexec" || typeof d.exec_id !== "string" || !d.exec_id || typeof d.command !== "string" || !d.command) return;
    var subTag = typeof d.submission_id === "string" && histSubTags[d.submission_id] ? histSubTags[d.submission_id] : "";
    if (typeof d.submission_id === "string") delete histSubTags[d.submission_id];
    var start = cexecAdmissionStarts.get(e), prior = histPending[d.exec_id];
    start = typeof start === "number" && isFinite(start) && start > 0 ? start : 0;
    if (prior) {
      // Submission identity deduplicates pending admissions; trustworthy timing
      // orders different submissions without letting an old callback win.
      if (d.submission_id && prior.submission_id === d.submission_id) return;
      if (start && prior.jobStartedAt && start < prior.jobStartedAt) return;
      prior.cancelled = true;
      clearTimeout(prior.timer);
    }
    var launchTag = subTag || bangHistTag();
    var entry = histPending[d.exec_id] = {
      exec_id: d.exec_id, cmd: d.command, submission_id: d.submission_id, jobStartedAt: start,
      launchTag: launchTag, verifiedTag: "",
      recorded: false, finished: false, cancelled: false, launchTs: bangHistNow(),
      polls: 0, startedAt: Date.now(), timer: 0
    };
    // The job may already be in the model (the strip read it first).
    if (xoModel && xoModel.get(d.exec_id)) bangHistOnModel();
    if (histPending[d.exec_id] === entry && !entry.finished && !entry.cancelled) {
      histFetchJobs(d.exec_id);
    }
  });

  // --- fuzzy matching & relative formatting -------------------------------
  function bangFuzzyMatch(cmd, query) {
    if (!query) return { score: 0, idx: [] };
    var q = (query.normalize ? query.normalize("NFC") : query).toLowerCase();
    var c = (cmd.normalize ? cmd.normalize("NFC") : cmd);
    var cLow = c.toLowerCase();
    // Keep 1:1 UTF-16 alignment with cmd so <mark> offsets match cmd.slice().
    var low = cLow.length === cmd.length ? cLow : cmd.toLowerCase();
    if (low.length !== cmd.length) {
      low = "";
      for (var ci = 0; ci < cmd.length; ci++) {
        var ch = cmd.charAt(ci).toLowerCase();
        low += ch.length === 1 ? ch : cmd.charAt(ci);
      }
    }
    var ql = q.length, cl = low.length;
    if (!ql) return { score: 0, idx: [] };
    if (ql > cl) return null;
    // DP/greedy: find earliest subsequence check, preferring word boundaries and consecutive runs.
    var pos = [], qi = 0, i;
    for (i = 0; i < cl && qi < ql; i++) {
      if (low.charCodeAt(i) === q.charCodeAt(qi)) { pos.push(i); qi++; }
    }
    if (qi < ql) return null;
    // Try aligning each occurrence of the first query char to pick the highest score.
    var bestScore = -1e9, bestIdx = pos;
    for (var start = pos[0]; start < cl; start++) {
      if (low.charCodeAt(start) !== q.charCodeAt(0)) continue;
      var idx = [start], cur = start + 1, k = 1, ok = true;
      while (k < ql) {
        var found = -1;
        for (; cur < cl; cur++) {
          if (low.charCodeAt(cur) === q.charCodeAt(k)) { found = cur; break; }
        }
        if (found < 0) { ok = false; break; }
        idx.push(found);
        cur = found + 1;
        k++;
      }
      if (!ok) break;
      var sc = 0;
      for (k = 0; k < idx.length; k++) {
        var at = idx[k];
        if (at === 0) sc += 24;
        else if (/[\s/_.:=-]/.test(cmd.charAt(at - 1))) sc += 18;
        if (k > 0 && at === idx[k - 1] + 1) sc += 20;
        else if (k > 0) sc -= (at - idx[k - 1] - 1);
        if (cmd.charCodeAt(at) === query.charCodeAt(k)) sc += 2;
      }
      sc -= start * 0.5 + (cl - ql) * 0.1;
      if (sc > bestScore) { bestScore = sc; bestIdx = idx; }
    }
    return { score: bestScore, idx: bestIdx };
  }
  function bangAgo(ts) {
    var diff = Math.max(0, Date.now() - ts), m = Math.floor(diff / 60000);
    if (m < 1) return wsT("js.wb.ago.now");
    if (m < 60) return wsT("js.wb.ago.min", m);
    var h = Math.floor(m / 60);
    if (h < 24) return wsT("js.wb.ago.hour", h);
    var d = Math.floor(h / 24);
    if (d < 30) return wsT("js.wb.ago.day", d);
    if (d < 365) return wsT("js.wb.body.month", Math.floor(d / 30));
    return wsT("js.wb.body.year", Math.floor(d / 365));
  }
  function bangSendKeyLabel() {
    var m = typeof effectiveInputMode === "function" ? effectiveInputMode() : (typeof inputMode !== "undefined" ? inputMode : "enter");
    return m === "mod" ? "Ctrl/Cmd+Enter" : "Enter";
  }

  // --- trigger badge & popup UI -------------------------------------------
  function histEnsureBadge() {
    if (!cexecEnabled || histBadge) return histBadge;
    var wrap = composer && ((composer.parentNode && composer.parentNode.querySelector(".sbwrap")) || composer.querySelector(".sbwrap"));
    if (!wrap) return null;
    histBadge = doc.createElement("button");
    histBadge.type = "button";
    histBadge.className = "hbadge";
    histBadge.id = "hbadge";
    histBadge.hidden = true;
    histBadge.title = wsT("js.cexec.hist.badge.title");
    histBadge.setAttribute("aria-haspopup", "listbox");
    histBadge.setAttribute("aria-expanded", "false");
    histBadge.innerHTML = '<svg class="hico" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3 8a5 5 0 1 0 1.4-3.5L3 6"/><path d="M3 3v3h3"/><path d="M8 5.2v3l2 1.2"/></svg>';
    // The amber icon alone reads the badge; its words are the accessible name.
    histBadge.setAttribute("aria-label", wsT("js.cexec.hist.badge"));
    histBadge.addEventListener("click", function () {
      if (histOpen) bangHistClose(true);
      else bangHistOpenManual();
    });
    var sb = $("sbadge");
    wrap.insertBefore(histBadge, sb && sb.parentNode === wrap ? sb : null);
    if (typeof xhRo !== "undefined" && xhRo) xhRo.observe(histBadge);
    return histBadge;
  }
  function histSyncBadge() {
    var b = histEnsureBadge();
    if (!b) return;
    var tag = bangHistTag(), rows = tag ? bangHistRows(tag) : [];
    var hide = !tag || !rows.length;
    if (b.hidden !== hide) {
      b.hidden = hide;
      if (typeof xhLayout === "function") xhLayout();
    }
    b.setAttribute("aria-expanded", String(histOpen));
  }
  function histResetClearConfirm() {
    clearTimeout(histClearTimer);
    histClearTimer = 0;
    histClearArmed = false;
    if (histClearBtn) {
      histClearBtn.classList.remove("chist-armed");
      histClearBtn.textContent = wsT("js.cexec.hist.clear");
    }
  }
  function histRenderCmdNodes(cmdEl, cmd, idx) {
    var sig = cmd + "\0" + (idx && idx.length ? idx.join(",") : "");
    if (cmdEl.__sig === sig) return;
    cmdEl.__sig = sig;
    cmdEl.textContent = "";
    if (!idx || !idx.length) {
      cmdEl.textContent = cmd;
      return;
    }
    var frag = doc.createDocumentFragment(), pos = 0, i = 0;
    while (i < idx.length) {
      var s = idx[i], e = s + 1;
      while (i + 1 < idx.length && idx[i + 1] === e) { i++; e++; }
      if (s > pos) frag.appendChild(doc.createTextNode(cmd.slice(pos, s)));
      var mk = doc.createElement("mark");
      mk.textContent = cmd.slice(s, e);
      frag.appendChild(mk);
      pos = e;
      i++;
    }
    if (pos < cmd.length) frag.appendChild(doc.createTextNode(cmd.slice(pos)));
    cmdEl.appendChild(frag);
  }
  function histEnsurePopup() {
    if (histPop) return histPop;
    histPop = doc.createElement("div");
    histPop.className = "chist";
    histPop.hidden = true;
    histPop.setAttribute("role", "dialog");
    histPop.setAttribute("aria-label", wsT("js.cexec.hist.title"));

    var head = doc.createElement("div");
    head.className = "chist-head";
    var title = doc.createElement("span");
    title.className = "chist-title";
    var bang = doc.createElement("span");
    bang.className = "chist-bang";
    bang.setAttribute("aria-hidden", "true");
    bang.textContent = "!";
    var titleTxt = doc.createElement("span");
    titleTxt.textContent = wsT("js.cexec.hist.title");
    title.appendChild(bang);
    title.appendChild(titleTxt);
    histCountEl = doc.createElement("span");
    histCountEl.className = "chist-count";
    head.appendChild(title);
    head.appendChild(histCountEl);

    histListEl = doc.createElement("div");
    histListEl.className = "chist-list";
    histListEl.setAttribute("role", "listbox");
    histListEl.setAttribute("aria-label", wsT("js.cexec.hist.title"));

    histEmptyEl = doc.createElement("div");
    histEmptyEl.className = "chist-empty";
    histEmptyEl.hidden = true;
    var emptyMsg = doc.createElement("span");
    emptyMsg.textContent = wsT("js.cexec.hist.empty");
    histEmptyHintEl = doc.createElement("span");
    histEmptyHintEl.className = "chist-empty-hint";
    histEmptyEl.appendChild(emptyMsg);
    histEmptyEl.appendChild(histEmptyHintEl);

    var foot = doc.createElement("div");
    foot.className = "chist-foot";
    histHintsEl = doc.createElement("div");
    histHintsEl.className = "chist-hints";
    histClearBtn = doc.createElement("button");
    histClearBtn.type = "button";
    histClearBtn.className = "chist-clear";
    histClearBtn.textContent = wsT("js.cexec.hist.clear");
    foot.appendChild(histHintsEl);
    foot.appendChild(histClearBtn);

    histPop.appendChild(head);
    histPop.appendChild(histListEl);
    histPop.appendChild(histEmptyEl);
    histPop.appendChild(foot);
    composer.appendChild(histPop);

    histPop.addEventListener("mousedown", function (e) {
      if (e.target && e.target.closest && (e.target.closest(".chist-row") || e.target.closest(".chist-clear"))) {
        e.preventDefault();
      }
    });
    histListEl.addEventListener("click", function (e) {
      var del = e.target && e.target.closest ? e.target.closest(".chist-del") : null;
      if (del) {
        var row = del.closest(".chist-row");
        if (row && row.__cmd) histDeleteRow(bangHistTag(), row.__cmd);
        return;
      }
      var row = e.target && e.target.closest ? e.target.closest(".chist-row") : null;
      if (row && row.__cmd) {
        histPickCmd(row.__cmd);
      }
    });
    histClearBtn.addEventListener("click", function () {
      var tag = bangHistTag();
      if (!tag) return;
      if (!histClearArmed) {
        histClearArmed = true;
        histClearBtn.classList.add("chist-armed");
        histClearBtn.textContent = wsT("js.cexec.hist.clear.confirm");
        clearTimeout(histClearTimer);
        histClearTimer = setTimeout(histResetClearConfirm, BANG_HIST_CLEAR_MS);
        return;
      }
      histClearAll(tag);
    });
    bangHistSyncMode();
    return histPop;
  }
  function bangHistSyncMode() {
    if (!histPop) return;
    var isMod = (typeof effectiveInputMode === "function" ? effectiveInputMode() : (typeof inputMode !== "undefined" ? inputMode : "enter")) === "mod";
    if (histEmptyHintEl) histEmptyHintEl.textContent = wsT(isMod ? "js.cexec.hist.empty.mod" : "js.cexec.hist.empty.enter");
    if (histHintsEl) {
      histHintsEl.textContent = "";
      [
        ["↑↓", wsT("js.cexec.hist.hint.move")],
        ["Tab", wsT("js.cexec.hist.hint.complete")],
        [bangSendKeyLabel(), wsT("js.cexec.hist.hint.fill")],
        ["Ctrl+R", wsT("js.cexec.hist.hint.next")],
        ["Esc", wsT("js.cexec.hist.hint.close")]
      ].forEach(function (pair) {
        var wrap = doc.createElement("span");
        wrap.className = "chist-hint";
        var k = doc.createElement("kbd");
        k.textContent = pair[0];
        wrap.appendChild(k);
        wrap.appendChild(doc.createTextNode(pair[1]));
        histHintsEl.appendChild(wrap);
      });
    }
  }
  function histCreateRowEl(cmd) {
    var row = doc.createElement("div");
    row.className = "chist-row";
    row.setAttribute("role", "option");
    row.setAttribute("aria-selected", "false");
    row.__cmd = cmd;
    var cmdEl = doc.createElement("span");
    cmdEl.className = "chist-cmd";
    var exEl = doc.createElement("span");
    exEl.className = "chist-ex";
    exEl.hidden = true;
    var agoEl = doc.createElement("span");
    agoEl.className = "chist-ago";
    var delEl = doc.createElement("button");
    delEl.type = "button";
    delEl.className = "chist-del";
    delEl.tabIndex = -1;
    delEl.title = wsT("js.cexec.hist.del");
    delEl.setAttribute("aria-label", wsT("js.cexec.hist.del"));
    delEl.textContent = "×";
    row.appendChild(cmdEl);
    row.appendChild(exEl);
    row.appendChild(agoEl);
    row.appendChild(delEl);
    return row;
  }
  function histPatchSelection(scrollIntoView) {
    for (var i = 0; i < histMatches.length; i++) {
      var el = histRowMap[histMatches[i].row.cmd];
      if (!el) continue;
      var sel = i === histSelIdx;
      el.classList.toggle("sel", sel);
      el.setAttribute("aria-selected", String(sel));
      if (sel && scrollIntoView && el.scrollIntoView) el.scrollIntoView({ block: "nearest" });
    }
  }
  function histCurrentQuery() {
    var v = ctext && typeof ctext.value === "string" ? ctext.value : "";
    return v.charAt(0) === "!" ? v.slice(1) : "";
  }
  function histRender() {
    if (!histOpen) return;
    var tag = bangHistTag(), rows = tag ? bangHistRows(tag) : [];
    if (!tag || !rows.length) {
      bangHistClose(false);
      return;
    }
    var pop = histEnsurePopup();
    var qStr = histCurrentQuery(), matches = [];
    for (var i = 0; i < rows.length; i++) {
      var m = bangFuzzyMatch(rows[i].cmd, qStr);
      if (m) matches.push({ row: rows[i], score: m.score, idx: m.idx, origIdx: i });
    }
    if (qStr) {
      matches.sort(function (a, b) {
        return b.score - a.score || b.row.ts - a.row.ts || a.origIdx - b.origIdx;
      });
    }
    histMatches = matches;
    if (!matches.length) histSelIdx = -1;
    else if (qStr || histSelIdx < 0 || histSelIdx >= matches.length) histSelIdx = 0;

    histCountEl.textContent = qStr
      ? wsT("js.cexec.hist.count.match", matches.length, rows.length)
      : wsT("js.cexec.hist.count.total", rows.length);

    var live = Object.create(null);
    matches.forEach(function (item) { live[item.row.cmd] = true; });
    Object.keys(histRowMap).forEach(function (cmd) {
      if (!live[cmd]) {
        if (histRowMap[cmd].parentNode) histRowMap[cmd].parentNode.removeChild(histRowMap[cmd]);
        delete histRowMap[cmd];
      }
    });

    for (var j = 0; j < matches.length; j++) {
      var item = matches[j], r = item.row, el = histRowMap[r.cmd];
      if (!el) el = histRowMap[r.cmd] = histCreateRowEl(r.cmd);
      el.__cmd = r.cmd;
      var cmdEl = el.children[0], exEl = el.children[1], agoEl = el.children[2];
      histRenderCmdNodes(cmdEl, r.cmd, item.idx);
      if (typeof r.exit === "number") {
        exEl.hidden = false;
        exEl.className = "chist-ex " + (r.exit === 0 ? "ok" : "fail");
        var exTxt = String(r.exit);
        if (exEl.textContent !== exTxt) exEl.textContent = exTxt;
      } else {
        exEl.hidden = true;
      }
      var agoTxt = bangAgo(r.ts);
      if (agoEl.textContent !== agoTxt) agoEl.textContent = agoTxt;
      var curNode = histListEl.children[j];
      if (curNode !== el) histListEl.insertBefore(el, curNode || null);
    }

    histListEl.hidden = !matches.length;
    histEmptyEl.hidden = !!matches.length;
    pop.hidden = false;
    histPatchSelection(false);
    histSyncBadge();
  }
  function bangHistOpen(manual) {
    var tag = bangHistTag(), rows = tag ? bangHistRows(tag) : [];
    if (!tag || !rows.length) return false;
    histOpen = true;
    histManual = !!manual;
    histSelIdx = rows.length ? 0 : -1;
    histResetClearConfirm();
    bangHistSyncMode();
    histRender();
    return true;
  }
  function bangHistOpenManual() {
    histSuppressAuto = false;
    if (!bangHistOpen(true)) return;
    if (ctext) ctext.focus();
  }
  function bangHistClose(suppressAuto) {
    if (!histOpen && !histPop) return;
    histOpen = false;
    histManual = false;
    if (suppressAuto && bangMode()) histSuppressAuto = true;
    histSelIdx = -1;
    histMatches = [];
    histResetClearConfirm();
    if (histPop) histPop.hidden = true;
    histSyncBadge();
  }
  function histPickCmd(cmd) {
    histSuppressAuto = true;
    bangHistClose(true);
    editText(0, ctext.value.length, "!" + cmd);
  }
  function histDeleteRow(tag, cmd) {
    if (!tag) return;
    histCancelPending(tag, cmd);
    var store = histReadStore(tag);
    var delAt = bangHistNow();
    store.rows.forEach(function (r) { if (r.cmd === cmd && r.ts > delAt) delAt = r.ts; });
    store.deleted[cmd] = Math.max(store.deleted[cmd] || 0, delAt);
    store.rows = store.rows.filter(function (r) { return r.cmd !== cmd; });
    histWriteStore(tag, store);
    histSyncBadge();
    if (histOpen) histRender();
  }
  function histClearAll(tag) {
    if (!tag) return;
    histCancelPending(tag);
    var store = histReadStore(tag);
    var clearAt = bangHistNow();
    store.rows.forEach(function (r) { if (r.ts > clearAt) clearAt = r.ts; });
    histWriteStore(tag, { v: 1, clearedAt: clearAt, deleted: {}, rows: [] });
    bangHistClose(true);
    histSyncBadge();
  }
  function bangHistSyncInput() {
    if (!cexecEnabled || !ctext) return;
    var v = typeof ctext.value === "string" ? ctext.value : "";
    if (v.charAt(0) !== "!") {
      histSuppressAuto = false;
      if (histOpen && (!histManual || v.length > 0)) bangHistClose(false);
      else if (histOpen) histRender();
      return;
    }
    var tag = bangHistTag(), rows = tag ? bangHistRows(tag) : [];
    if (!tag || !rows.length) {
      if (histOpen) bangHistClose(false);
      return;
    }
    if (histOpen) histRender();
    else if (!histSuppressAuto) bangHistOpen(false);
  }
  function bangHistSyncBinding() {
    var nextTag = bangHistTag();
    var changed = nextTag !== histBoundTag;
    histBoundTag = nextTag;
    histSyncBadge();
    if (histOpen) {
      if (!nextTag || !bangHistRows(nextTag).length || changed) {
        if (bangMode() && nextTag && bangHistRows(nextTag).length && !histSuppressAuto) histRender();
        else bangHistClose(false);
      }
    } else if (changed && bangMode() && !histSuppressAuto) {
      bangHistSyncInput();
    }
  }
  function bangHistKey(e) {
    if (!cexecEnabled) return false;
    var isCtrlR = e.ctrlKey && !e.metaKey && !e.altKey && (e.key === "r" || e.key === "R");
    if (!histOpen) {
      if (isCtrlR && bangMode() && bangHistOpen(false)) { e.preventDefault(); return true; }
      return false;
    }
    if (e.key === "Escape" && !e.ctrlKey && !e.metaKey && !e.altKey) {
      e.preventDefault();
      bangHistClose(true);
      return true;
    }
    if (e.key === "ArrowDown" && !e.ctrlKey && !e.metaKey && !e.altKey) {
      e.preventDefault();
      if (histMatches.length) {
        histSelIdx = histSelIdx < 0 ? 0 : (histSelIdx + 1) % histMatches.length;
        histPatchSelection(true);
      }
      return true;
    }
    if (e.key === "ArrowUp" && !e.ctrlKey && !e.metaKey && !e.altKey) {
      e.preventDefault();
      if (histMatches.length) {
        histSelIdx = histSelIdx <= 0 ? histMatches.length - 1 : histSelIdx - 1;
        histPatchSelection(true);
      }
      return true;
    }
    if (isCtrlR) {
      e.preventDefault();
      if (histMatches.length) {
        histSelIdx = histSelIdx < 0 ? 0 : (histSelIdx + 1) % histMatches.length;
        histPatchSelection(true);
      }
      return true;
    }
    if (e.key === "Tab" && !e.ctrlKey && !e.metaKey && !e.altKey) {
      if (histMatches.length && histSelIdx >= 0 && histMatches[histSelIdx]) {
        e.preventDefault();
        if (!e.repeat) histPickCmd(histMatches[histSelIdx].row.cmd);
        return true;
      }
      return false;
    }
    if (e.key === "Enter") {
      var mod = (e.ctrlKey || e.metaKey) && !e.shiftKey && !e.altKey;
      var plain = !e.ctrlKey && !e.metaKey && !e.shiftKey && !e.altKey;
      if ((plain || mod) && histMatches.length && histSelIdx >= 0 && histMatches[histSelIdx]) {
        e.preventDefault();
        if (!e.repeat) histPickCmd(histMatches[histSelIdx].row.cmd);
        return true;
      }
    }
    return false;
  }
  if (cexecEnabled) {
    doc.addEventListener("mousedown", function (e) {
      if (!histOpen) return;
      if (composer && composer.contains(e.target)) return;
      bangHistClose(true);
    });
    window.addEventListener("storage", function (e) {
      var eventTag = "";
      if (e && typeof e.key === "string" && e.key) {
        if (e.key.indexOf(BANG_HIST_PREFIX) !== 0) return;
        eventTag = e.key.slice(BANG_HIST_PREFIX.length);
      } else {
        eventTag = bangHistTag();
      }
      if (!eventTag) return;
      var store = histReadStore(eventTag);
      var byCmd = Object.create(null);
      store.rows.forEach(function (r) { byCmd[r.cmd] = r; });
      Object.keys(histPending).forEach(function (eid) {
        var p = histPending[eid];
        if ((p.verifiedTag || p.launchTag) !== eventTag) return;
        if ((store.clearedAt && p.launchTs <= store.clearedAt) ||
            (store.deleted[p.cmd] && p.launchTs <= store.deleted[p.cmd]) ||
            (p.recorded && (!byCmd[p.cmd] || byCmd[p.cmd].eid !== p.exec_id))) {
          p.cancelled = true;
          clearTimeout(p.timer);
          delete histPending[eid];
        }
      });
      if (eventTag === bangHistTag()) {
        histSyncBadge();
        if (histOpen) histRender();
      }
    });
    histEnsureBadge();
    bangHistSyncBinding();
  }
  if (cexecEnabled && ctext) ctext.addEventListener("input", function () {
    var jank = window.WsJank, tok = jank ? jank.begin("input", { op: "div:oninput", target: ctext.wsc && ctext.wsc.editor || ctext }, true) : null;
    try { bangSync(); } finally { if (tok) jank.end(tok); }
  });
  cexecPrime();
