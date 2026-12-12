// Background agent ws/exec monitor popover (Variant C: compact breadcrumb list
// + docked bottom live-tail drawer). Anchored to #bgbadge, strictly separate
// from the user-spawned `!` exec HUD (.xgroup / /exec/jobs). While closed it
// keeps no timers and reads no output tails; it reads the job list only on an
// exec job revision wake, for the Agent Tree HUD's exec badges (hudXk), while
// the HUD shows agents and the page is visible. It never polls. The jobs live
// in a subtree WsExecHudModel read from /exec/bg/changes (or /exec/bg/jobs on
// an older daemon): an update patches the changed rows, the clocks tick only
// running rows and the ages that are due, and only an opening or a reset
// list walks every row.
  var BG_TAIL_BYTES = 16384, BG_MAX_LINES = 800, BG_POLL_MIN = 500, BG_POLL_MAX = 2500;
  var bgUTF8 = new TextEncoder();
  var bgSt = {
    open: false,
    loading: false,
    error: false,
    canControl: false,
    selfRunning: 0,
    descRunning: 0,
    totalRunning: 0,
    totalFinished: 0,
    selId: "",
    stopping: Object.create(null),
    follow: true,
    rev: -1
  };
  var bgPop = null, bgListEl = null, bgDockEl = null, bgTailEl = null, bgTailFootEl = null;
  var bgRows = new Map(), bgListDivider = null, bgListEmpty = null;
  var bgDockJob = "", bgDockHead = null, bgDockMeta = null, bgDockMetaKey = "";
  var bgSplitEl = null, bgCountsEl = null, bgStopBtn = null, bgStopHold = null;
  var bgListRequest = null, bgListDirty = true, bgListFailed = false;
  var bgTailState = null, bgTailTimer = 0, bgTailAC = null;
  var bgTickTimer = 0, bgCopyTimer = 0, bgRootObserver = null;
  var bgPendingSel = "", bgJumpAnchor = null;
  var bgXHM = window.WsExecHudModel && typeof window.WsExecHudModel.createModel === "function" ? window.WsExecHudModel : null;
  var bgM = null, bgXkFed = false, bgClock = new Map(), bgAges = [];
  // bgGroup: ids whose rows show the HUD badge group highlight; a badge jump
  // parks its ids in bgPendingGroup until the selection it rides lands.
  var bgGroup = [], bgGroupSet = Object.create(null), bgPendingGroup = null, bgGroupScroll = false;
  // The subtree model; none without the model bundle (no list, no badges).
  function bgModel() {
    if (!bgM && bgXHM) bgM = bgXHM.createModel({ scope: "subtree" });
    return bgM;
  }
  function bgGet(id) { return bgM && id ? bgM.get(id) : undefined; }
  function bgCount() { return bgM ? bgM.size : 0; }

  function bgExecOpen() { return bgSt.open; }
  function bgPageHidden() { return typeof pageHidden === "function" ? pageHidden() : !!doc.hidden; }

  function bgEl(tag, cls, text) {
    var e = doc.createElement(tag);
    if (cls) e.className = cls;
    if (text != null) e.textContent = text;
    return e;
  }

  function bgFmtElapsed(ms) {
    var s = Math.max(0, Math.floor(ms / 1000));
    if (s < 60) return s + "s";
    var h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60), r = s % 60;
    function p(n) { return n < 10 ? "0" + n : "" + n; }
    return h ? h + ":" + p(m) + ":" + p(r) : p(m) + ":" + p(r);
  }

  function bgFmtBytes(n) {
    n = Math.max(0, Number(n) || 0);
    if (n < 1024) return n + " B";
    if (n < 1048576) return (n / 1024).toFixed(1) + " KiB";
    return (n / 1048576).toFixed(2) + " MiB";
  }

  function bgShortCwd(cwd) {
    if (!cwd) return "";
    var parts = String(cwd).replace(/\\/g, "/").replace(/\/+$/, "").split("/").filter(Boolean);
    if (parts.length <= 2) return parts.join("/");
    return "\u2026/" + parts.slice(-2).join("/");
  }

  function bgJobState(j) {
    if (!j) return "stopped";
    if (j.state === "running") return bgSt.stopping[j.id] ? "stopping" : "running";
    if (j.state === "exited") return j.exit_code === 0 && j.signal == null ? "ok" : "failed";
    if (j.state === "failed") return "nostart";
    return j.state === "stopped" || j.state === "lost" ? j.state : "failed";
  }

  function bgDotClass(j) {
    var s = bgJobState(j);
    if (s === "running") return "is-run";
    if (s === "ok") return "is-ok";
    if (s === "failed") return "is-fail";
    if (s === "lost" || s === "nostart") return "is-warn";
    return "is-stop";
  }

  function bgStateText(j) {
    var s = bgJobState(j);
    if (s === "failed") {
      return j.signal != null ? wsT("js.xhud.st.sig", String(j.signal)) : wsT("js.xhud.st.failed", String(j.exit_code == null ? "?" : j.exit_code));
    }
    if (s === "stopped") return j.stopped_by_user ? wsT("js.xhud.st.stopped.user") : wsT("js.xhud.st.stopped");
    var map = {
      running: "js.xhud.st.running",
      stopping: "js.bgexec.stopping",
      ok: "js.xhud.st.ok",
      lost: "js.xhud.st.lost",
      nostart: "js.xhud.st.nostart"
    };
    return wsT(map[s] || "js.xhud.st.stopped");
  }

  function bgOwnerParts(j) {
    var depth = typeof j.owner_depth === "number" ? j.owner_depth : 0;
    var path = Array.isArray(j.owner_path) && j.owner_path.length ? j.owner_path : (j.owner_label ? [j.owner_label] : []);
    if (depth <= 0) {
      return { depth: 0, badge: wsT("js.bgexec.self"), crumb: "", full: wsT("js.bgexec.self") };
    }
    var full = path.join(" \u203a ") || j.owner_id || ("L" + depth);
    var crumb = path.length <= 2 ? full : (path[path.length - 2] + " \u203a " + path[path.length - 1]);
    return { depth: depth, badge: "L" + depth, crumb: crumb, full: "L" + depth + " \u00b7 " + full };
  }

  function bgEnsurePop() {
    if (bgPop) return bgPop;
    bgPop = bgEl("div", "bgpop");
    bgPop.id = "bgpop";
    bgPop.hidden = true;
    bgPop.setAttribute("role", "dialog");
    bgPop.setAttribute("aria-modal", "false");
    bgPop.setAttribute("aria-label", wsT("js.bgexec.title"));

    var hd = bgEl("div", "bgp-hd");
    hd.appendChild(bgEl("span", "bgp-title", wsT("js.bgexec.title")));
    bgSplitEl = bgEl("span", "bgp-split");
    bgSplitEl.hidden = true;
    hd.appendChild(bgSplitEl);
    hd.appendChild(bgEl("span", "bgp-spacer"));
    bgCountsEl = bgEl("span", "bgp-counts");
    hd.appendChild(bgCountsEl);
    var closeBtn = bgEl("button", "bgp-ibtn", "\u00d7");
    closeBtn.type = "button";
    closeBtn.title = wsT("js.bgexec.close");
    closeBtn.setAttribute("aria-label", wsT("js.bgexec.close"));
    closeBtn.addEventListener("click", function () { bgExecClose(true); });
    hd.appendChild(closeBtn);
    bgPop.appendChild(hd);

    bgListEl = bgEl("div", "bgp-list");
    bgListEl.setAttribute("role", "listbox");
    bgListEl.setAttribute("aria-label", wsT("js.bgexec.title"));
    bgListEl.addEventListener("click", function (e) {
      var row = e.target && e.target.closest ? e.target.closest(".bgp-row[data-bg-id]") : null;
      if (!row) return;
      var id = row.getAttribute("data-bg-id");
      if (id) bgSelectJob(id, false);
    });
    bgPop.appendChild(bgListEl);

    bgDockEl = bgEl("div", "bgp-dock");
    bgDockEl.hidden = true;
    bgPop.appendChild(bgDockEl);

    doc.body.appendChild(bgPop);

    doc.addEventListener("pointerdown", function (e) {
      if (!bgSt.open) return;
      if (!e.target || !e.target.isConnected) return;
      if (bgPop.contains(e.target) || (bgbadge && bgbadge.contains(e.target))) return;
      if (e.target.closest && e.target.closest("[data-bg-exec-jump], details.exec-notice > summary")) return;
      bgExecClose(false);
    }, true);

    window.addEventListener("keydown", function (e) {
      if (!bgSt.open) return;
      if (e.key === "Escape") {
        if (window.WsHoldConfirm && window.WsHoldConfirm.isHolding()) return;
        e.preventDefault();
        e.stopPropagation();
        bgExecClose(true);
        return;
      }
      if ((e.key === "ArrowDown" || e.key === "ArrowUp") && bgCount() > 1) {
        var active = doc.activeElement;
        if (!active || (!bgPop.contains(active) && active !== bgbadge)) return;
        e.preventDefault();
        // The model's neighbour in list order, wrapping: no walk of the rows.
        var next = bgGet(bgSt.selId) ? bgM.neighbor(bgSt.selId, e.key === "ArrowDown" ? 1 : -1, "list") : bgM.keys("list", 0, 1)[0];
        if (next) bgSelectJob(next, true);
      }
    }, true);

    window.addEventListener("resize", function () {
      if (bgSt.open) bgPosition();
    });
    if (!bgRootObserver && window.MutationObserver) {
      bgRootObserver = new MutationObserver(function () {
        if (bgSt.open) bgPosition();
      });
    }

    function bgOnVisibility() {
      if (!bgSt.open) return;
      if (bgPageHidden()) {
        if (bgListRequest) { bgListDirty = true; bgAbortList(); }
        bgStopTick();
        bgTailPause();
      } else {
        if (bgListDirty) bgExecFetchList();
        bgSyncTick();
        bgTailSchedule(0);
      }
    }
    doc.addEventListener("visibilitychange", bgOnVisibility);
    doc.addEventListener("ws-page-visibility", bgOnVisibility);

    return bgPop;
  }

  function bgPosition() {
    if (!bgPop || !bgSt.open) return;
    var vw = window.innerWidth || doc.documentElement.clientWidth || 1024;
    var vh = window.innerHeight || doc.documentElement.clientHeight || 768;
    var margin = 8;
    var minLeft = margin;
    var railEl = doc.querySelector("#rail, .rail-ph");
    if (railEl) {
      var railRect = railEl.getBoundingClientRect();
      if (railRect.width > 0 && typeof getComputedStyle === "function" && getComputedStyle(railEl).position !== "fixed") {
        minLeft = Math.max(minLeft, Math.ceil(railRect.right) + margin);
      }
    }
    var maxAvailW = Math.max(220, vw - minLeft - margin);
    var popW = Math.min(500, maxAvailW);
    bgPop.style.width = popW + "px";
    var rect = null;
    if (bgbadge && !bgbadge.hidden) {
      var r0 = bgbadge.getBoundingClientRect();
      if (r0.width > 0 || r0.height > 0) rect = r0;
    }
    if (!rect) {
      var comp = typeof $ === "function" ? $("composer") : doc.getElementById("composer");
      if (comp) {
        var r1 = comp.getBoundingClientRect();
        if (r1.width > 0 || r1.height > 0) rect = r1;
      }
    }
    if (!rect && bgJumpAnchor && bgJumpAnchor.isConnected) {
      var r2 = bgJumpAnchor.getBoundingClientRect();
      if (r2.width > 0 || r2.height > 0) rect = r2;
    }
    if (!rect) rect = { right: vw - margin, top: vh - margin };
    var left = rect.right - popW;
    left = Math.max(minLeft, Math.min(left, vw - popW - margin));
    var availAbove = Math.max(220, rect.top - 18);
    var maxH = Math.min(520, availAbove, Math.max(220, vh - margin * 2));
    var bottom = Math.max(margin, vh - rect.top + 10);
    var maxBottom = Math.max(margin, vh - maxH - margin);
    if (bottom > maxBottom) bottom = maxBottom;
    bgPop.style.left = Math.round(left) + "px";
    bgPop.style.bottom = Math.round(bottom) + "px";
    bgPop.style.maxHeight = Math.round(maxH) + "px";
  }

  function bgSetExecRowExpired(id, expired) {
    if (!id) return;
    var rows = doc.querySelectorAll("details.exec-notice[data-exec-id]");
    for (var i = 0; i < rows.length; i++) {
      if (rows[i].getAttribute("data-exec-id") !== id) continue;
      var btn = rows[i].querySelector("[data-bg-exec-jump]");
      var note = rows[i].querySelector(".exec-row-expired");
      if (btn) btn.hidden = !!expired;
      if (note) note.hidden = !expired;
    }
  }

  function bgExecToggle() {
    if (bgSt.open) bgExecClose(false);
    else bgExecOpenPop();
  }

  function bgExecOpenPop() {
    if (!rid) return;
    bgEnsurePop();
    bgSt.open = true;
    bgListFailed = false;
    bgSt.error = false;
    bgSt.loading = bgCount() === 0;
    bgPop.hidden = false;
    if (bgRootObserver && doc.documentElement) {
      bgRootObserver.observe(doc.documentElement, { attributes: true, attributeFilter: ["data-rail-collapsed", "style"] });
    }
    if (bgbadge) bgbadge.setAttribute("aria-expanded", "true");
    // The opening draw is the full one; updates after it patch by key.
    bgRenderHeader();
    bgRenderListFull();
    bgRenderDock();
    bgPosition();
    bgExecFetchList();
    bgSyncTick();
  }

  function bgExecClose(restoreFocus) {
    if (!bgSt.open) return;
    bgSt.open = false;
    bgStopTick();
    bgTailStop();
    // An aborted read leaves the HUD badges stale; anything else they hold.
    var aborted = !!bgListRequest;
    bgAbortList();
    bgListDirty = aborted;
    bgPendingSel = "";
    bgJumpAnchor = null;
    bgGroup = []; bgPendingGroup = null; bgGroupScroll = false;
    bgClearStop();
    bgDockJob = "";
    clearTimeout(bgCopyTimer);
    bgCopyTimer = 0;
    if (bgRootObserver) bgRootObserver.disconnect();
    if (bgPop) bgPop.hidden = true;
    if (bgbadge) {
      bgbadge.setAttribute("aria-expanded", "false");
      if (typeof bgBadge === "function") bgBadge(doc.querySelector("#r-convlive .clive"));
      if (restoreFocus && !bgbadge.hidden) bgbadge.focus();
    }
    if (aborted) bgXkPull();
  }

  // --- clocks -----------------------------------------------------------------
  // A running row's elapsed clock ticks each second (bgClock); a relative age
  // ("now", "3m", "2h") changes only at its band boundary, so each sits in a
  // min-heap by the time it next changes (bgAges) and is touched only then.
  // One timer: a second while a clock runs, else the next due age; none while
  // the popup is closed or the page hidden (a visible page catches up at once).
  function bgStopTick() {
    if (bgTickTimer) { clearTimeout(bgTickTimer); bgTickTimer = 0; }
  }
  function bgAgeDue(since, now) {
    var s = Math.max(0, Math.floor((now - since) / 1000)), b;
    if (s < 60) b = 60;
    else if (s < 3600) b = (Math.floor(s / 60) + 1) * 60;
    else if (s < 86400) b = (Math.floor(s / 3600) + 1) * 3600;
    else b = (Math.floor(s / 86400) + 1) * 86400;
    return since + b * 1000;
  }
  function bgAgePush(e) {
    var h = bgAges, i = h.length;
    h.push(e);
    while (i > 0) { var p = (i - 1) >> 1; if (h[p].at <= e.at) break; h[i] = h[p]; i = p; }
    h[i] = e;
  }
  function bgAgePop() {
    var h = bgAges, top = h[0], last = h.pop();
    if (h.length) {
      var i = 0, n = h.length;
      for (;;) {
        var l = 2 * i + 1, r = l + 1, m = i;
        if (l < n && h[l].at < (m === i ? last.at : h[m].at)) m = l;
        if (r < n && h[r].at < (m === i ? last.at : h[m].at)) m = r;
        if (m === i) break;
        h[i] = h[m]; i = m;
      }
      h[i] = last;
    }
    return top;
  }
  // tickTrack registers a row's clock nodes after its content was (re)built;
  // the nodes it replaced are dropped from the clock and fall out of the heap.
  function bgTickTrack(row, now) {
    if (row.bgTickKey === row.bgKey) return;
    row.bgTickKey = row.bgKey;
    bgTickUntrack(row);
    var nodes = row.querySelectorAll("[data-bg-since]");
    row.bgTicks = [];
    for (var i = 0; i < nodes.length; i++) {
      var n = nodes[i], since = Number(n.getAttribute("data-bg-since")) || 0;
      if (!since) continue;
      row.bgTicks.push(n);
      if (n.hasAttribute("data-bg-relative")) bgAgePush({ at: bgAgeDue(since, now), node: n, since: since });
      else bgClock.set(n, since);
    }
  }
  function bgTickUntrack(row) {
    (row.bgTicks || []).forEach(function (n) { n.bgDead = true; bgClock.delete(n); });
    row.bgTicks = null;
    row.bgTickKey = "";
  }
  function bgTickRun() {
    bgTickTimer = 0;
    if (!bgSt.open || bgPageHidden()) return;
    var now = Date.now();
    bgClock.forEach(function (since, n) {
      var text = bgFmtElapsed(now - since);
      if (n.textContent !== text) n.textContent = text;
    });
    while (bgAges.length && bgAges[0].at <= now) {
      var e = bgAgePop();
      if (e.node.bgDead || !e.node.isConnected) continue;
      var t = relAgo(now - e.since);
      if (e.node.textContent !== t) e.node.textContent = t;
      e.at = bgAgeDue(e.since, now);
      bgAgePush(e);
    }
    bgSyncTick();
  }
  function bgSyncTick() {
    bgStopTick();
    if (!bgSt.open || bgPageHidden()) return;
    while (bgAges.length && bgAges[0].node.bgDead) bgAgePop();
    var wait = bgClock.size ? 1000 : bgAges.length ? Math.max(0, bgAges[0].at - Date.now()) : -1;
    if (wait >= 0) bgTickTimer = setTimeout(bgTickRun, Math.min(wait, 2147483647));
  }

  function bgExecWake(rev) {
    if (!rid) return;
    if (typeof rev === "number" && rev === bgSt.rev) return;
    if (bgSt.open) { bgExecFetchList(); return; }
    bgListFailed = false;
    bgListDirty = true;
    bgXkPull();
  }
  // bgXkPull reads a list a closed popup has marked stale (bgExecFetchList
  // gates it on the HUD showing agents); a hidden page waits for visibility.
  // The HUD's first projection runs before this fragment has initialized.
  function bgXkPull() {
    if (bgSt && !bgSt.open && !bgListFailed && bgListDirty && !bgPageHidden()) bgExecFetchList();
  }
  function bgTakeGroup() {
    bgSetGroup(bgPendingGroup || []);
    bgPendingGroup = null;
    bgGroupScroll = bgGroup.length > 0;
  }
  // The group highlight moves between the old and new ids' rows only.
  function bgSetGroup(ids) {
    var old = bgGroup;
    bgGroup = ids;
    bgGroupSet = Object.create(null);
    ids.forEach(function (id) { bgGroupSet[id] = true; });
    old.forEach(bgRowFlags);
    ids.forEach(bgRowFlags);
  }
  function bgScrollGroup() {
    if (!bgGroupScroll || !bgListEl) return;
    bgGroupScroll = false;
    var row = bgListEl.querySelector(".bgp-row.is-group");
    if (row && row.scrollIntoView) row.scrollIntoView({ block: "nearest" });
  }

  function bgAbortList() {
    var request = bgListRequest;
    bgListRequest = null;
    if (request && request.controller) request.controller.abort();
  }

  // A list read answers { status, body }: a 304 or a refusal has no body; a
  // body that is not JSON is status 0 (the model's retry). A network error or
  // an abort rejects.
  function bgListGet(url, opts) {
    return fetch(url, opts).then(function (r) {
      if (r.status !== 200) return { status: r.status, body: null };
      return r.json().then(function (b) { return { status: 200, body: b }; }, function () { return { status: 0, body: null }; });
    });
  }
  function bgExecFetchList() {
    var m = bgModel();
    if (!rid || !m || !(bgSt.open || (hudXk && hudXkRoots > 0))) return;
    if (bgPageHidden() || bgListRequest) { bgListDirty = true; return; }
    bgListDirty = false;
    var request = { controller: window.AbortController ? new AbortController() : null, tok: m.issueList() };
    bgListRequest = request;
    var opts = { credentials: "same-origin", cache: "no-store" };
    if (request.controller) opts.signal = request.controller.signal;
    bgListGet(m.listURL(rid, request.tok), opts).then(function (x) {
      if (bgListRequest !== request) return;
      bgListRequest = null;
      if (m !== bgM) return;
      if (bgPageHidden()) { bgListDirty = true; return; }
      var u = m.applyList(request.tok, x.status, x.body);
      // The delta route is unknown to this daemon: the full list, now.
      if (u.fallback) { bgExecFetchList(); return; }
      if (u.absent) { bgApplyRows(u); bgFeedXk(u); }
      if (!u.accepted) { bgListError(); return; }
      bgListAccepted(m, u);
    }, function (err) {
      if (bgListRequest !== request) return;
      bgListRequest = null;
      if (bgPageHidden()) { bgListDirty = true; return; }
      if (err && err.name === "AbortError") return;
      bgListError();
    });
  }
  // The HUD's exec badges take the live agent set when it changed (or after
  // the tree HUD reset its controller).
  function bgFeedXk(u) {
    if (hudXk && bgM && (!u.stable || !bgXkFed)) { hudXk.setJobs(bgM.liveAgentJobs()); bgXkFed = true; }
  }
  function bgListError() {
    // A failed closed-popup read keeps the badges stale: the next wake or
    // visibility change retries it, never a HUD projection.
    if (!bgSt.open) { bgListFailed = true; bgListDirty = false; return; }
    bgSt.loading = false;
    bgSt.error = true;
    bgRenderHeader();
    bgRowsEmpty();
    bgRenderDock();
    bgPosition();
    if (bgListDirty) bgExecFetchList();
  }
  // listAccepted takes an accepted list (a 304 and an empty delta included:
  // a pending selection still lands) and patches what it changed.
  function bgListAccepted(m, u) {
    bgSt.loading = false;
    bgSt.error = false;
    bgSt.rev = m.rev;
    bgSt.canControl = m.canControl;
    var a = m.aggregates;
    bgSt.selfRunning = Number(a.self_running) || 0;
    bgSt.descRunning = Number(a.descendant_running) || 0;
    bgSt.totalRunning = Number(a.total_running) || 0;
    bgSt.totalFinished = Number(a.total_finished) || 0;
    u.changed.forEach(function (id) { if (!bgGet(id) || bgGet(id).state !== "running") delete bgSt.stopping[id]; });
    // A removed job's stop in flight is retired with it (bgStopJob).
    u.removed.forEach(function (id) { var s = bgSt.stopping[id]; if (s) s.gone = true; delete bgSt.stopping[id]; });
    bgListFailed = false;
    bgFeedXk(u);
    if (!bgSt.open) { bgXkPull(); return; }
    var prevSel = bgSt.selId;
    var pending = bgPendingSel;
    bgPendingSel = "";
    if (pending) {
      bgTakeGroup();
      if (bgGet(pending)) {
        bgSt.selId = pending;
        bgSt.follow = true;
        bgSetExecRowExpired(pending, false);
      } else {
        bgSetExecRowExpired(pending, true);
      }
    }
    var openRows = doc.querySelectorAll("details.exec-notice[open][data-exec-id]");
    for (var oi = 0; oi < openRows.length; oi++) {
      var oid = openRows[oi].getAttribute("data-exec-id");
      if (oid) bgSetExecRowExpired(oid, !bgGet(oid));
    }
    if (!bgGet(bgSt.selId)) bgSt.selId = m.keys("live", 0, 1)[0] || m.keys("list", 0, 1)[0] || "";
    bgRenderHeader();
    bgApplyRows(u);
    if (prevSel !== bgSt.selId) { bgRowFlags(prevSel); bgRowFlags(bgSt.selId); }
    bgRenderDock();
    bgScrollGroup();
    bgPosition();
    bgSyncTick();
    var sel = bgGet(bgSt.selId);
    if (!sel) {
      bgTailStop();
    } else if (sel.id !== prevSel || !bgTailState || bgTailState.id !== sel.id || u.removed.indexOf(sel.id) >= 0) {
      // A selected ID listed as removed and present again names a newer job:
      // its tail starts over, none of the old lifetime's offsets or text kept.
      bgTailStart(sel);
    } else if (sel.state !== "running" && bgTailState && !bgTailState.drained) {
      bgTailSchedule(0);
    } else if (sel.state === "running" && bgTailState) {
      bgTailState.delay = BG_POLL_MIN;
      bgTailSchedule(0);
    }
    if (bgListDirty && bgSt.open) bgExecFetchList();
  }

  function bgSelectJob(id, focusRow) {
    if (!bgGet(id)) return;
    var prev = bgSt.selId, changed = prev !== id;
    bgSt.selId = id;
    if (changed) bgSt.follow = true;
    if (bgPendingGroup) bgTakeGroup();
    else if (changed && bgGroup.length) bgSetGroup([]);
    if (changed) { bgRowFlags(prev); bgRowFlags(id); }
    bgRenderDock();
    bgPosition();
    if (changed || !bgTailState || bgTailState.id !== id) {
      bgTailStart(bgGet(id));
    }
    if (focusRow) {
      var row = bgRows.get(id);
      if (row) row.focus();
    }
    bgScrollGroup();
  }

  function bgRenderAll() {
    bgRenderHeader();
    bgRenderListFull();
    bgRenderDock();
  }

  function bgRenderHeader() {
    if (!bgSplitEl || !bgCountsEl) return;
    var key = [bgSt.selfRunning, bgSt.descRunning, bgSt.totalRunning, bgSt.totalFinished].join("/");
    if (bgCountsEl.bgKey === key) return;
    bgCountsEl.bgKey = key;
    if (bgSt.descRunning > 0) {
      bgSplitEl.hidden = false;
      bgSplitEl.textContent = wsT("js.bgexec.split", String(bgSt.selfRunning), String(bgSt.descRunning));
    } else {
      bgSplitEl.hidden = true;
      bgSplitEl.textContent = "";
    }
    bgCountsEl.textContent = "";
    if (bgSt.totalRunning > 0 || bgSt.totalFinished === 0) {
      bgCountsEl.appendChild(bgEl("span", "bgp-cpill is-run", wsT("js.bgexec.running", String(bgSt.totalRunning))));
    }
    if (bgSt.totalFinished > 0) {
      bgCountsEl.appendChild(bgEl("span", "bgp-cpill is-done", wsT("js.bgexec.finished", String(bgSt.totalFinished))));
    }
  }

  // --- rows ---------------------------------------------------------------------
  // Rows are keyed by job (bgRows). The full pass (an opening, a reset list)
  // reconciles every row in list order; any other update patches its changed
  // rows (each placed before its successor in list order) and removed rows.
  // The divider stands before the first ended row when a running row precedes it.
  function bgRowEnsure(j) {
    var row = bgRows.get(j.id);
    if (!row) {
      row = bgEl("button", "bgp-row");
      row.type = "button";
      row.setAttribute("role", "option");
      row.setAttribute("data-bg-id", j.id);
      bgRows.set(j.id, row);
      bgRowFlags(j.id);
    }
    return row;
  }
  function bgRowFlags(id) {
    var row = id ? bgRows.get(id) : null;
    if (!row) return;
    var selected = id === bgSt.selId, flag = selected ? "true" : "false";
    if (row.getAttribute("aria-selected") !== flag) {
      row.setAttribute("aria-selected", flag);
      row.classList.toggle("is-selected", selected);
    }
    var grouped = !!bgGroupSet[id];
    if (row.classList.contains("is-group") !== grouped) row.classList.toggle("is-group", grouped);
  }
  function bgRowDrop(id) {
    var row = bgRows.get(id);
    if (!row) return;
    bgTickUntrack(row);
    row.remove();
    bgRows.delete(id);
  }
  // rowsEmpty shows the loading, error or empty line when there are no rows.
  function bgRowsEmpty() {
    if (!bgListEl) return true;
    if (bgCount()) {
      if (bgListEmpty) { bgListEmpty.remove(); bgListEmpty = null; }
      return false;
    }
    if (bgListDivider) bgListDivider.remove();
    var emptyKey = bgSt.loading ? "js.bgexec.loading" : (bgSt.error ? "js.bgexec.error" : "js.bgexec.empty");
    if (bgListEmpty && bgListEmpty.bgKey === emptyKey) return true;
    if (bgListEmpty) bgListEmpty.remove();
    bgListEmpty = bgEl("div", "bgp-empty" + (bgSt.error ? " is-err" : ""), wsT(emptyKey));
    bgListEmpty.bgKey = emptyKey;
    bgListEl.appendChild(bgListEmpty);
    return true;
  }
  function bgRenderListFull() {
    if (!bgListEl) return;
    var keys = bgM ? bgM.keys("list") : [], keep = Object.create(null);
    keys.forEach(function (id) { keep[id] = true; });
    Array.from(bgRows.keys()).forEach(function (id) { if (!keep[id]) bgRowDrop(id); });
    if (bgRowsEmpty()) return;
    var now = Date.now(), next = bgListEl.firstChild, focused = doc.activeElement;
    keys.forEach(function (id) {
      var j = bgGet(id), row = bgRowEnsure(j);
      bgRowFlags(id);
      bgRenderRow(row, j, now);
      bgTickTrack(row, now);
      if (next === bgListDivider) next = next.nextSibling;
      if (row !== next) bgListEl.insertBefore(row, next);
      next = row.nextSibling;
    });
    bgPlaceDivider();
    if (bgListEl.contains(focused) && focused !== doc.activeElement) focused.focus({ preventScroll: true });
  }
  function bgRowsPatch(changed, removed) {
    if (!bgListEl || !bgSt.open) return;
    removed.forEach(bgRowDrop);
    if (bgRowsEmpty()) return;
    var now = Date.now(), seen = Object.create(null), focused = doc.activeElement;
    changed.forEach(function (id) { bgRowPlace(id, now, seen); });
    bgPlaceDivider();
    if (bgListEl.contains(focused) && focused !== doc.activeElement) focused.focus({ preventScroll: true });
  }
  function bgRowPlace(id, now, seen) {
    if (seen[id]) return;
    seen[id] = true;
    var j = bgGet(id);
    if (!j) { bgRowDrop(id); return; }
    var row = bgRowEnsure(j);
    bgRenderRow(row, j, now);
    bgTickTrack(row, now);
    var nx = bgM.neighbor(id, 1, "list"), wraps = nx === id || nx === bgM.keys("list", 0, 1)[0];
    if (!wraps && !bgRows.has(nx)) bgRowPlace(nx, now, seen);
    var ref = wraps ? null : bgRows.get(nx) || null;
    if (row.nextSibling !== ref || row.parentNode !== bgListEl) {
      // A row that moves keeps the keyboard.
      var held = doc.activeElement === row;
      bgListEl.insertBefore(row, ref);
      if (held && doc.activeElement !== row) row.focus({ preventScroll: true });
    }
  }
  // The first ended row follows the last running one in list order.
  function bgPlaceDivider() {
    var first = bgM ? bgM.keys("live", 0, 1)[0] : "", ended = "";
    if (first) {
      var lastLive = bgM.neighbor(first, -1, "live");
      var after = bgM.neighbor(lastLive, 1, "list");
      if (after && after !== bgM.keys("list", 0, 1)[0]) ended = after;
    }
    var row = ended ? bgRows.get(ended) : null;
    if (!row) { if (bgListDivider) bgListDivider.remove(); return; }
    if (!bgListDivider) bgListDivider = bgEl("div", "bgp-div", wsT("js.bgexec.recent"));
    if (row.previousSibling !== bgListDivider) bgListEl.insertBefore(bgListDivider, row);
  }
  // applyRows draws a list update: the full pass for a reset, else a patch.
  function bgApplyRows(u) {
    if (!bgSt.open) return;
    if (u.reset) bgRenderListFull();
    else if (u.changed.length || u.removed.length) bgRowsPatch(u.changed, u.removed);
    else bgRowsEmpty();
  }

  function bgRenderRow(row, j, now) {
    var running = j.state === "running";
    var own = bgOwnerParts(j);
    var key = JSON.stringify([j.command, j.tool, j.cwd, own.full, own.crumb, j.started_at, j.last_output_at, j.ended_at, bgStateText(j), bgDotClass(j), j.exit_code]);
    if (row.bgKey === key) return;
    row.bgKey = key;
    row.classList.toggle("is-done", !running);
    row.textContent = "";
    row.appendChild(bgEl("span", "bgp-dot " + bgDotClass(j)));

    var main = bgEl("div", "bgp-main");
    var cmd = bgEl("span", "bgp-cmd", j.command || j.tool || j.id);
    cmd.title = j.command || j.id;
    main.appendChild(cmd);

    var sub = bgEl("span", "bgp-sub");
    var dep = bgEl("span", "bgp-depth" + (own.depth === 0 ? " is-self" : ""), own.badge);
    dep.title = own.full;
    sub.appendChild(dep);
    if (own.crumb) {
      var anc = bgEl("span", "bgp-anc", own.crumb);
      anc.title = own.full;
      sub.appendChild(anc);
    }
    if (j.cwd) {
      var cwdEl = bgEl("span", "bgp-cwd", (own.crumb ? "\u00b7 " : "") + bgShortCwd(j.cwd));
      cwdEl.title = j.cwd;
      sub.appendChild(cwdEl);
    }
    row.appendChild(main);
    row.appendChild(sub);

    var right;
    if (running) {
      right = bgEl("span", "bgp-el", j.started_at ? bgFmtElapsed(now - j.started_at) : "0s");
      if (j.started_at) right.setAttribute("data-bg-since", String(j.started_at));
    } else {
      var st = bgJobState(j);
      var txt = st === "ok" ? "0" : (st === "failed" && j.exit_code != null ? String(j.exit_code) : bgStateText(j));
      right = bgEl("span", "bgp-el is-st " + bgDotClass(j), txt);
      right.title = bgStateText(j);
    }
    var meta = bgEl("span", "bgp-times");
    var at = running ? (j.last_output_at || j.started_at) : j.ended_at;
    if (at) {
      var activity = bgEl("span", "bgp-age", relAgo(now - at));
      activity.setAttribute("data-bg-since", String(at));
      activity.setAttribute("data-bg-relative", "1");
      meta.appendChild(activity);
    }
    meta.appendChild(right);
    row.appendChild(meta);
  }

  function bgCopyText(command) {
    var lines = bgTailEl && bgTailEl.querySelectorAll(".bgp-line");
    if (!lines || !lines.length) return command;
    var text = Array.prototype.map.call(lines, function (line) { return line.textContent; }).join("\n");
    return lines[lines.length - 1].bgEndsLine ? text + "\n" : text;
  }

  function bgClearStop() {
    if (bgStopHold) { bgStopHold.destroy(); bgStopHold = null; }
    if (bgStopBtn) { bgStopBtn.remove(); bgStopBtn = null; }
  }

  function bgRenderDock() {
    if (!bgDockEl) return;
    var j = bgGet(bgSt.selId);
    if (!j || j.id !== bgDockJob) {
      bgClearStop();
      bgDockEl.textContent = "";
      bgDockJob = j ? j.id : "";
      bgDockHead = bgDockMeta = bgTailEl = bgTailFootEl = null;
      bgDockMetaKey = "";
    }
    bgDockEl.hidden = !j;
    if (!j) return;

    var command = j.command || j.id;
    if (!bgDockHead) {
      bgDockHead = bgEl("div", "bgp-dock-hd");
      bgDockHead.appendChild(bgEl("span", "bgp-dot"));
      bgDockHead.appendChild(bgEl("span", "bgp-dock-cmd"));
      var copyBtn = bgEl("button", "bgp-act", wsT("js.bgexec.copy"));
      copyBtn.type = "button";
      copyBtn.addEventListener("click", function () {
        var current = bgGet(bgDockJob);
        var text = bgCopyText(current && current.command || "");
        if (navigator.clipboard && navigator.clipboard.writeText) {
          navigator.clipboard.writeText(text).then(function () {
            if (!bgSt.open || !copyBtn.isConnected) return;
            copyBtn.textContent = wsT("js.bgexec.copied");
            clearTimeout(bgCopyTimer);
            bgCopyTimer = setTimeout(function () { copyBtn.textContent = wsT("js.bgexec.copy"); }, 1400);
          }, function () {});
        }
      });
      bgDockHead.appendChild(copyBtn);
      bgDockEl.appendChild(bgDockHead);
    }
    var dot = bgDockHead.firstChild, dcmd = dot.nextSibling;
    var dotClass = "bgp-dot " + bgDotClass(j);
    if (dot.className !== dotClass) dot.className = dotClass;
    if (dcmd.title !== command) { dcmd.textContent = command; dcmd.title = command; }

    if (j.state === "running" && bgSt.canControl) {
      var stopping = !!bgSt.stopping[j.id];
      if (!bgStopBtn || bgStopBtn.disabled !== stopping) {
        bgClearStop();
        var sbtn = bgEl("button", "bgp-stop" + (stopping ? " is-busy" : ""));
        sbtn.type = "button";
        sbtn.disabled = stopping;
        sbtn.setAttribute("data-bg-stop", j.id);
        sbtn.appendChild(bgEl("span", "bgp-stop-sq"));
        sbtn.appendChild(bgEl("span", "bgp-stop-lbl", stopping ? wsT("js.bgexec.stopping") : wsT("js.bgexec.stop.hold")));
        bgDockHead.appendChild(sbtn);
        bgStopBtn = sbtn;
        if (!stopping && window.WsHoldConfirm && typeof window.WsHoldConfirm.attach === "function") {
          bgStopHold = window.WsHoldConfirm.attach(sbtn, {
            duration: 1500,
            mode: "bar",
            canStart: function () {
              var current = bgGet(j.id);
              return bgSt.open && bgSt.selId === j.id && bgSt.canControl && !bgSt.stopping[j.id] && current && current.state === "running";
            },
            onConfirm: function () { bgStopJob(j.id); }
          });
        }
      }
      var stopLabel = wsT("js.bgexec.stop.aria", command);
      if (bgStopBtn.getAttribute("aria-label") !== stopLabel) bgStopBtn.setAttribute("aria-label", stopLabel);
    } else {
      bgClearStop();
    }

    var own = bgOwnerParts(j);
    var metaKey = JSON.stringify([own.full, j.cwd, j.state, bgSt.canControl, dotClass, bgStateText(j)]);
    if (bgDockMetaKey !== metaKey) {
      bgDockMetaKey = metaKey;
      var meta = bgEl("div", "bgp-dock-meta");
      var ownEl = bgEl("span", "bgp-meta-own", own.full);
      ownEl.title = own.full;
      meta.appendChild(ownEl);
      if (j.cwd) {
        var cwdCode = bgEl("code", "bgp-meta-cwd", j.cwd);
        cwdCode.title = j.cwd;
        meta.appendChild(cwdCode);
      }
      meta.appendChild(bgEl("span", "bgp-spacer"));
      if (!bgSt.canControl && j.state === "running") {
        meta.appendChild(bgEl("span", "bgp-stpill is-stop", wsT("js.bgexec.readonly")));
      }
      meta.appendChild(bgEl("span", "bgp-stpill " + bgDotClass(j), bgStateText(j)));
      if (bgDockMeta) bgDockMeta.replaceWith(meta);
      else bgDockEl.appendChild(meta);
      bgDockMeta = meta;
    }

    if (!bgTailEl) {
      bgTailEl = bgEl("pre", "bgp-tail");
      bgTailEl.setAttribute("role", "log");
      bgTailEl.setAttribute("aria-live", "off");
      bgTailEl.setAttribute("aria-label", wsT("js.xhud.out.label"));
      bgTailEl.tabIndex = 0;
      bgTailEl.appendChild(bgEl("span", "bgp-tail-empty", wsT("js.bgexec.tail.empty")));
      bgTailEl.addEventListener("scroll", function () {
        if (!bgTailEl) return;
        bgSt.follow = bgTailEl.scrollHeight - bgTailEl.scrollTop - bgTailEl.clientHeight < 12;
      });
      bgDockEl.appendChild(bgTailEl);
    }

    if (!bgTailFootEl) {
      bgTailFootEl = bgEl("div", "bgp-dock-foot");
      bgDockEl.appendChild(bgTailFootEl);
    }
    bgRenderTailFoot(j);
  }

  function bgRenderTailFoot(j) {
    if (!bgTailFootEl || !j) return;
    var running = j.state === "running";
    var written = Math.max(j.written || 0, bgTailState && bgTailState.id === j.id ? bgTailState.written : 0);
    var evicted = Math.max(j.evicted || 0, bgTailState && bgTailState.id === j.id ? bgTailState.evicted : 0);
    var sizeText = evicted > 0 ? wsT("js.bgexec.tail.evicted", bgFmtBytes(written), bgFmtBytes(evicted)) : bgFmtBytes(written);
    var key = JSON.stringify([running, j.id, sizeText]);
    if (bgTailFootEl.bgKey === key) return;
    bgTailFootEl.bgKey = key;
    bgTailFootEl.textContent = "";
    var left = bgEl("span", "bgp-foot-l");
    left.appendChild(bgEl("span", "bgp-dot " + (running ? "is-ok" : "is-stop")));
    left.appendChild(doc.createTextNode((running ? wsT("js.bgexec.tail.live") : wsT("js.bgexec.tail.ended")) + " \u00b7 " + j.id));
    bgTailFootEl.appendChild(left);
    bgTailFootEl.appendChild(bgEl("span", "bgp-foot-r", sizeText + " \u00b7 " + wsT("js.bgexec.hint")));
  }

  // --- authenticated live tail (only while visible) --------------------------
  function bgTailPause() {
    clearTimeout(bgTailTimer);
    bgTailTimer = 0;
    var ac = bgTailAC;
    bgTailAC = null;
    if (ac) ac.abort();
  }

  function bgTailStop() {
    bgTailPause();
    bgTailState = null;
  }

  function bgTailStart(j) {
    bgTailStop();
    if (!bgSt.open || !j || !bgTailEl) return;
    bgTailEl.textContent = "";
    bgTailEl.appendChild(bgEl("span", "bgp-tail-empty", wsT("js.bgexec.tail.empty")));
    var w = j.written || 0;
    var start = Math.max(0, w - BG_TAIL_BYTES);
    bgTailState = {
      id: j.id,
      next: start,
      written: w,
      evicted: j.evicted || 0,
      delay: BG_POLL_MIN,
      drained: false,
      open: false,
      openEl: null,
      openStream: "",
      retained: 0,
      skipFirstPartial: start > 0
    };
    bgTailSchedule(0);
  }

  function bgTailSchedule(ms) {
    clearTimeout(bgTailTimer);
    if (!bgSt.open || !bgTailState || bgTailState.drained || bgTailAC || bgPageHidden()) return;
    bgTailTimer = setTimeout(bgTailConnect, ms);
  }

  async function bgTailConnect() {
    bgTailTimer = 0;
    var ts = bgTailState, m = bgM;
    if (!ts || ts.drained || bgTailAC || !bgSt.open || !rid || bgPageHidden() || !m) return;
    // The stream is bound to the job's current entry: a reset or removal that
    // lands while it runs stops it (no offsets, no text, no state).
    var tok = m.issueRead(ts.id, "output");
    if (!tok) return;
    var ac = new AbortController();
    bgTailAC = ac;
    var url = "/s/" + rid + "/exec/bg/" + encodeURIComponent(ts.id) + "/output?from=" + ts.next + "&limit=" + BG_TAIL_BYTES;
    try {
      var response = await fetch(url, {
        credentials: "same-origin", cache: "no-store", headers: { Accept: "text/event-stream" }, signal: ac.signal
      });
      if (bgTailAC !== ac) { m.finishRead(tok); return; }
      if (response.status === 404 || response.status === 403 || response.status === 401) {
        ts.drained = true;
        if (response.status === 404) bgExecFetchList();
      } else if (response.ok) {
        var reader = response.body.getReader(), decoder = new TextDecoder(), buffered = "";
        while (!ts.drained && bgTailAC === ac && m.isCurrent(tok)) {
          var chunk = await reader.read();
          if (chunk.done || bgTailAC !== ac) break;
          buffered += decoder.decode(chunk.value, { stream: true });
          var end;
          while ((end = buffered.indexOf("\n\n")) >= 0 && m.isCurrent(tok)) {
            var frame = buffered.slice(0, end);
            buffered = buffered.slice(end + 2);
            var prefix = "event: output\ndata: ";
            if (frame.startsWith(prefix)) bgTailApply(ts, JSON.parse(frame.slice(prefix.length)), m, tok);
          }
        }
      }
    } catch (err) {
      // A disconnected stream can resume from the last rendered offset.
    }
    m.finishRead(tok);
    if (bgTailAC !== ac) return;
    bgTailPause();
    if (!ts.drained) {
      bgTailSchedule(ts.delay);
      ts.delay = Math.min(BG_POLL_MAX, Math.round(ts.delay * 1.6));
    }
  }

  // tailApply takes one frame of a current stream: its text and offsets
  // always, and its job record through the model (a partial read: a newer list
  // or read keeps its fields; a terminal state always lands).
  function bgTailApply(ts, res, m, tok) {
    ts.delay = BG_POLL_MIN;
    if (typeof res.next === "number") ts.next = res.next;
    if (typeof res.written === "number") ts.written = res.written;
    if (typeof res.evicted === "number") ts.evicted = res.evicted;
    bgTailAppend(res);
    var j = m.get(ts.id);
    var wasRunning = j && j.state === "running";
    if (res.job && j) {
      var patch = { written: ts.written, evicted: ts.evicted };
      ["state", "exit_code", "signal"].forEach(function (k) { if (res.job[k] !== undefined) patch[k] = res.job[k]; });
      m.applyRead(tok, patch, false);
      j = m.get(ts.id);
    }
    var running = res.job ? res.job.state === "running" : (j && j.state === "running");
    ts.drained = !running && ts.next >= ts.written;
    if (wasRunning && j && j.state !== "running") {
      delete bgSt.stopping[ts.id];
      bgRowsPatch([ts.id], []);
      bgRenderDock();
      bgSyncTick();
    } else if (j) {
      bgRenderTailFoot(j);
    }
  }

  function bgTailAppend(res) {
    var ts = bgTailState;
    if (!ts || !bgTailEl) return;
    var segs = Array.isArray(res.segments) ? res.segments : [];
    if (ts.skipFirstPartial && segs.length) {
      ts.skipFirstPartial = false;
      var idx = -1;
      for (var k = 0; k < segs.length; k++) {
        if (segs[k].text && segs[k].text.indexOf("\n") >= 0) { idx = k; break; }
      }
      if (idx >= 0) {
        segs = segs.slice(idx);
        segs[0] = { stream: segs[0].stream, text: segs[0].text.slice(segs[0].text.indexOf("\n") + 1) };
      }
    }
    var frag = doc.createDocumentFragment();
    var changed = false;
    if (res.gap) {
      var gap = bgEl("span", "bgp-line is-sys", wsT("js.bgexec.tail.gap"));
      gap.bgBytes = 1 + bgUTF8.encode(gap.textContent).length;
      ts.retained += gap.bgBytes;
      frag.appendChild(gap);
      ts.open = false;
      ts.openEl = null;
      changed = true;
    }
    segs.forEach(function (s) {
      if (!s || !s.text) return;
      var stream = s.stream === "stderr" ? "stderr" : "stdout";
      var parts = String(s.text).replace(/\r/g, "").split("\n");
      for (var i = 0; i < parts.length; i++) {
        var part = parts[i], last = i === parts.length - 1;
        var ln = ts.open && ts.openStream === stream ? ts.openEl : null;
        if (part !== "" || (!last && !ln)) {
          if (!ln) {
            ln = bgEl("span", "bgp-line" + (stream === "stderr" ? " is-err" : ""));
            ln.bgBytes = 1; // reserve the line boundary too
            ts.retained++;
            ln.appendChild(doc.createTextNode(""));
            frag.appendChild(ln);
          }
          if (part !== "") {
            var size = bgUTF8.encode(part).length;
            ln.firstChild.appendData(part);
            ln.bgBytes += size;
            ts.retained += size;
          }
          changed = true;
        }
        if (!last) {
          if (ln) ln.bgEndsLine = true;
          ts.open = false;
          ts.openEl = null;
        }
        else if (part !== "") { ts.open = true; ts.openEl = ln; ts.openStream = stream; }
      }
    });
    if (!changed) return;
    var emp = bgTailEl.querySelector(".bgp-tail-empty");
    if (emp) emp.remove();
    if (frag.firstChild) bgTailEl.appendChild(frag);
    while (bgTailEl.firstChild) {
      var first = bgTailEl.firstChild;
      var excess = ts.retained - BG_TAIL_BYTES;
      if (bgTailEl.childNodes.length > BG_MAX_LINES || (excess > 0 && first.bgBytes <= excess)) {
        if (first === ts.openEl) { ts.open = false; ts.openEl = null; }
        ts.retained -= first.bgBytes;
        first.remove();
      } else {
        if (excess > 0) {
          var bytes = bgUTF8.encode(first.textContent);
          // Keep the suffix on a UTF-8 character boundary.
          while (excess < bytes.length && (bytes[excess] & 0xc0) === 0x80) excess++;
          first.firstChild.data = new TextDecoder("utf-8", { ignoreBOM: true }).decode(bytes.subarray(excess));
          first.bgBytes -= excess;
          ts.retained -= excess;
        }
        break;
      }
    }
    if (bgSt.follow) bgTailEl.scrollTop = bgTailEl.scrollHeight;
  }

  function bgStopJob(id) {
    if (!bgSt.canControl || !rid || bgSt.stopping[id]) return;
    // The marker is this request's: a list that removed the job (its ID may be
    // reused by a newer one) retires it, and the late answer then touches nothing.
    var mark = bgSt.stopping[id] = {};
    bgRowsPatch([id], []);
    bgRenderDock();
    fetch("/s/" + rid + "/exec/bg/" + encodeURIComponent(id) + "/stop", {
      method: "POST",
      credentials: "same-origin",
      cache: "no-store"
    }).then(function (r) {
      if (!r.ok) return r.text().then(function (s) { throw new Error(s.trim() || ("HTTP " + r.status)); });
      return r.json();
    }).then(function () {
      if (bgSt.stopping[id] === mark) delete bgSt.stopping[id];
      if (bgSt.open) bgExecFetchList();
    }, function (err) {
      if (mark.gone) return;
      if (bgSt.stopping[id] === mark) delete bgSt.stopping[id];
      if (typeof noteWarn === "function") noteWarn(wsT("js.bgexec.stop.fail", (err && err.message) || "error"));
      if (bgSt.open) { bgRowsPatch([id], []); bgRenderDock(); }
    });
  }

  // groupIds (optional) are the HUD badge group's exec ids; their rows stay
  // highlighted until the selection moves. A single-id jump clears them.
  window.wsBgExecJump = function (id, anchorEl, groupIds) {
    if (!rid || !bgbadge || bgbadge.tagName !== "BUTTON") return;
    var target = String(id || "");
    if (!target) return;
    bgPendingSel = target;
    bgPendingGroup = Array.isArray(groupIds) ? groupIds.map(String) : [];
    bgJumpAnchor = anchorEl && anchorEl.isConnected ? anchorEl : null;
    if (!bgSt.open) {
      bgExecOpenPop();
      return;
    }
    if (!bgSt.loading && bgGet(target)) {
      bgPendingSel = "";
      bgSelectJob(target, true);
      return;
    }
    bgExecFetchList();
  };

  if (bgbadge && bgbadge.tagName === "BUTTON") {
    bgbadge.addEventListener("click", function () {
      bgExecToggle();
    });
    doc.addEventListener("click", function (e) {
      var btn = e.target && e.target.closest ? e.target.closest("[data-bg-exec-jump]") : null;
      if (!btn || btn.hidden) return;
      var id = btn.getAttribute("data-bg-exec-jump");
      if (!id) return;
      e.preventDefault();
      window.wsBgExecJump(id, btn);
    });
    doc.addEventListener("toggle", function (e) {
      var el = e.target;
      if (!el || !el.matches || !el.matches("details.exec-notice[data-exec-id]") || !el.open) return;
      if (!bgSt.open || bgSt.loading || bgListRequest) return;
      var id = el.getAttribute("data-exec-id");
      if (id) bgSetExecRowExpired(id, !bgGet(id));
    }, true);
  }
  // A visible page re-arms the HUD badges' 1m timer and reads a list a hidden
  // page skipped; hiding cancels the timer.
  function bgXkVis() {
    if (bgListFailed && !bgPageHidden()) { bgListFailed = false; bgListDirty = true; }
    if (hudXk) hudXk.sync();
    bgXkPull();
  }
  doc.addEventListener("visibilitychange", bgXkVis);
  doc.addEventListener("ws-page-visibility", bgXkVis);
  bgXkPull();
  // A swap (dashboard-session-swap.js) closes the monitor on the old
  // session's jobs; the next session's open reads its own.
  if (typeof onSessionReset === "function") onSessionReset(function () {
    bgExecClose(false);
    // A closed-popup read for the HUD badges must not land on the next session.
    bgAbortList();
    bgListDirty = true; bgListFailed = false;
    if (bgM) bgM.resetSession();
    bgM = null;
    bgXkFed = false;
    bgRows.forEach(function (row) { bgTickUntrack(row); if (row && row.remove) row.remove(); });
    bgRows = new Map();
    bgClock = new Map(); bgAges = [];
    bgSt.stopping = Object.create(null);
    bgSt.selId = ""; bgSt.rev = -1; bgSt.loading = bgSt.error = false; bgSt.follow = true;
    bgSt.selfRunning = bgSt.descRunning = bgSt.totalRunning = bgSt.totalFinished = 0;
  });
