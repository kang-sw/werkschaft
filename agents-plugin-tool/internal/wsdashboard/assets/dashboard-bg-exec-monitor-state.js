// Background agent ws/exec monitor popover (Variant C: compact breadcrumb list
// + docked bottom live-tail drawer). Anchored to #bgbadge, strictly separate
// from the user-spawned `!` exec HUD (.xgroup / /exec/jobs). While closed it
// keeps no timers and reads no output tails; it reads the job list only on an
// exec job revision wake, for the Agent Tree HUD's exec badges (hudXk), while
// the HUD shows agents and the page is visible. It never polls. The jobs live
// in a subtree WsExecHudModel read from /exec/bg/changes (or /exec/bg/jobs on
// an older daemon): an update places the changed rows by the model's plan, the
// clocks tick only running rows and the ages that are due, and only an
// opening or a reset list walks every row.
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
  var bgM = null, bgXkFed = false, bgClock = new Map(), bgAgeNodes = new Map(), bgAgeSched = null, bgTickAt = 0;
  var bgTailTok = null, bgNoticeSweep = true;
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
    if (j.state === "timed_out") return "timed_out";
    return j.state === "stopped" || j.state === "lost" ? j.state : "failed";
  }

  function bgDotClass(j) {
    var s = bgJobState(j);
    if (s === "running") return "is-run";
    if (s === "ok") return "is-ok";
    if (s === "failed" || s === "timed_out") return "is-fail";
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
      nostart: "js.xhud.st.nostart",
      timed_out: "js.xhud.st.timed_out"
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
        bgSyncTick(true);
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

  function bgNoticeMark(row, expired) {
    var btn = row.querySelector("[data-bg-exec-jump]");
    var note = row.querySelector(".exec-row-expired");
    if (btn && btn.hidden !== !!expired) btn.hidden = !!expired;
    if (note && note.hidden !== !expired) note.hidden = !expired;
  }
  function bgSetExecRowExpired(id, expired) {
    if (!id) return;
    var rows = doc.querySelectorAll("details.exec-notice[data-exec-id]");
    for (var i = 0; i < rows.length; i++) {
      if (rows[i].getAttribute("data-exec-id") === id) bgNoticeMark(rows[i], expired);
    }
  }
  // noticesRefresh marks the transcript's open exec notices whose job left (or
  // came back to) the list: every open one for an opening, a reset, a jump or
  // a notice opened while the list loaded (all); else only those whose job the
  // update changed or removed. An update that changed nothing reads none.
  function bgNoticesRefresh(u, all) {
    if (!all && !u.changed.length && !u.removed.length) return;
    var rows = doc.querySelectorAll("details.exec-notice[open][data-exec-id]");
    if (!rows.length) return;
    var hit = null;
    if (!all) {
      hit = Object.create(null);
      u.changed.forEach(function (id) { hit[id] = true; });
      u.removed.forEach(function (id) { hit[id] = true; });
    }
    for (var i = 0; i < rows.length; i++) {
      var id = rows[i].getAttribute("data-exec-id");
      if (id && (!hit || hit[id])) bgNoticeMark(rows[i], !bgGet(id));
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
    bgNoticeSweep = true;
    bgSt.error = false;
    bgSt.loading = bgCount() === 0;
    bgPop.hidden = false;
    if (bgRootObserver && doc.documentElement) {
      bgRootObserver.observe(doc.documentElement, { attributes: true, attributeFilter: ["data-rail-collapsed", "style"] });
    }
    if (bgbadge) {
      bgbadge.setAttribute("aria-expanded", "true");
      if (typeof bgBadge === "function") bgBadge(doc.querySelector("#r-convlive .clive"));
    }
    // The opening draw is the full one; updates after it patch by key.
    bgRenderHeader();
    bgRenderListFull();
    bgRenderDock();
    bgPosition();
    bgExecFetchList();
    bgSyncTick(true);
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
    // The highlight is the jump's: its rows lose it with the popup.
    bgSetGroup([]); bgPendingGroup = null; bgGroupScroll = false;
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
  // A running row's elapsed clock ticks each second (bgClock, by job); a
  // relative age ("now", "3m", "2h") changes only at its band boundary, so the
  // model's keyed schedule holds one deadline per job (bgAgeSched) and its node
  // (bgAgeNodes) is touched only when due. A row's nodes are tracked when its
  // content is (re)built and forgotten with the row, so nothing of a removed
  // row stays. One timer: a second while a clock runs, else the next due age;
  // an earlier tick already armed stands, so a burst of updates never
  // postpones it. None while the popup is closed or the page hidden; opening
  // or showing the page catches up at once.
  function bgStopTick() {
    if (bgTickTimer) { clearTimeout(bgTickTimer); bgTickTimer = 0; }
    bgTickAt = 0;
  }
  function bgAgeSchedule() {
    if (!bgAgeSched && bgXHM && typeof bgXHM.RelativeAgeSchedule === "function") bgAgeSched = new bgXHM.RelativeAgeSchedule();
    return bgAgeSched;
  }
  function bgAgeForget(id) {
    bgAgeNodes.delete(id);
    if (bgAgeSched) bgAgeSched.delete(id);
  }
  // tickTrack registers a row's clock nodes when its content was (re)built:
  // the ones they replace are dropped by job, and an unchanged row keeps its.
  function bgTickTrack(row, id, now) {
    if (row.bgTickKey === row.bgKey) return;
    row.bgTickKey = row.bgKey;
    var nodes = row.querySelectorAll("[data-bg-since]"), age = null, clock = null;
    for (var i = 0; i < nodes.length; i++) {
      var n = nodes[i], since = Number(n.getAttribute("data-bg-since")) || 0;
      if (!since) continue;
      if (n.hasAttribute("data-bg-relative")) age = { n: n, since: since };
      else clock = { n: n, since: since };
    }
    var sched = age ? bgAgeSchedule() : null;
    if (sched) { bgAgeNodes.set(id, age); sched.set(id, age.since, now); }
    else bgAgeForget(id);
    if (clock) bgClock.set(id, clock);
    else bgClock.delete(id);
  }
  function bgTickUntrack(row, id) {
    row.bgTickKey = "";
    bgAgeForget(id);
    bgClock.delete(id);
  }
  function bgTickRun() {
    bgTickTimer = 0;
    bgTickAt = 0;
    if (!bgSt.open || bgPageHidden()) return;
    var now = Date.now();
    bgClock.forEach(function (c) {
      var text = bgFmtElapsed(now - c.since);
      if (c.n.textContent !== text) c.n.textContent = text;
    });
    if (bgAgeSched) bgAgeSched.advance(now).forEach(function (id) {
      var a = bgAgeNodes.get(id);
      if (!a) { bgAgeSched.delete(id); return; }
      var t = relAgo(now - a.since);
      if (a.n.textContent !== t) a.n.textContent = t;
    });
    bgSyncTick(false);
  }
  // syncTick arms the timer for the next due work, keeping an earlier one;
  // catchUp (an opening, a page shown again) runs the clocks at once.
  function bgSyncTick(catchUp) {
    if (!bgSt.open || bgPageHidden()) { bgStopTick(); return; }
    var now = Date.now(), due = 0, at = bgAgeSched ? bgAgeSched.nextDeadline() : 0;
    if (bgClock.size) due = catchUp ? now : now + 1000;
    if (at && (!due || at < due)) due = at;
    if (!due) { bgStopTick(); return; }
    if (bgTickTimer && bgTickAt <= due) return;
    bgStopTick();
    bgTickAt = due;
    bgTickTimer = setTimeout(bgTickRun, Math.min(Math.max(0, due - now), 2147483647));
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
    if (!rid || !(bgSt.open || (hudXk && hudXkRoots > 0))) return;
    if (!sessionAuxiliaryReady("background-exec", bgXkPull, bgSt.open)) return;
    var m = bgModel();
    // Without the model bundle (an unbuilt checkout) there is no list to read:
    // an open popup says so instead of loading forever.
    if (!m) { if (bgSt.open) { bgListDirty = false; bgListError(); } return; }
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
      if (u.absent) { bgListAbsent(m, u); return; }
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
    bgTakeCounts(m.aggregates);
    // A stop in flight is retired with its job's lifetime (removed) or its
    // terminal state; an unchanged or still-running row keeps it.
    var selGone = false;
    u.removed.forEach(function (id) {
      bgStopRetire(id);
      if (id === bgSt.selId) selGone = true;
    });
    u.changed.forEach(function (id) { var j = bgGet(id); if (!j || j.state !== "running") bgStopRetire(id); });
    bgGroupDrop(u.removed);
    // A retired selection's held stop goes before a same-ID job can take it.
    var stopHeld = (selGone || u.reset) && bgDockRetire(selGone);
    bgListFailed = false;
    bgFeedXk(u);
    if (!bgSt.open) { bgApplyRows(u); bgXkPull(); return; }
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
    bgNoticesRefresh(u, bgNoticeSweep || !!pending || u.reset);
    bgNoticeSweep = false;
    if (!bgGet(bgSt.selId)) bgSt.selId = m.keys("live", 0, 1)[0] || m.keys("list", 0, 1)[0] || "";
    bgRenderHeader();
    bgApplyRows(u);
    if (prevSel !== bgSt.selId) { bgRowFlags(prevSel); bgRowFlags(bgSt.selId); }
    bgRenderDock();
    if (stopHeld) {
      var keep = bgStopBtn || bgRows.get(bgSt.selId);
      if (keep) keep.focus({ preventScroll: true });
    }
    bgScrollGroup();
    bgPosition();
    bgSyncTick();
    var sel = bgGet(bgSt.selId);
    if (!sel) {
      bgTailStop();
    } else if (sel.id !== prevSel || !bgTailState || bgTailState.id !== sel.id || selGone) {
      // A selected ID listed as removed and present again names a newer job:
      // its tail starts over, none of the old lifetime's offsets or text kept.
      bgTailStart(sel);
    } else if (bgTailAC && !m.isCurrent(bgTailTok)) {
      // A reset outdated the open stream: one that went silent must not hold
      // the tail, so it closes and the next one resumes from its offset.
      bgTailPause();
      bgTailSchedule(0);
    } else if (sel.state !== "running" && bgTailState && !bgTailState.drained) {
      bgTailSchedule(0);
    } else if (sel.state === "running" && bgTailState) {
      bgTailState.delay = BG_POLL_MIN;
      bgTailSchedule(0);
    }
    if (bgListDirty && bgSt.open) bgExecFetchList();
  }

  function bgTakeCounts(a) {
    bgSt.selfRunning = Number(a.self_running) || 0;
    bgSt.descRunning = Number(a.descendant_running) || 0;
    bgSt.totalRunning = Number(a.total_running) || 0;
    bgSt.totalFinished = Number(a.total_finished) || 0;
  }
  // listAbsent takes a refusal that names the list gone (no session, no
  // access): the model is empty, and every stop, group, selection and tail
  // of it goes with it; the error line stands until a wake reads again.
  function bgListAbsent(m, u) {
    bgStopRetireAll();
    bgSetGroup([]); bgPendingGroup = null; bgGroupScroll = false;
    bgPendingSel = "";
    bgTailStop();
    bgDockRetire(true);
    bgSt.selId = "";
    bgSt.canControl = m.canControl;
    bgTakeCounts(m.aggregates);
    bgApplyRows(u);
    bgFeedXk(u);
    if (bgSt.open) { bgNoticesRefresh(u, false); bgRenderHeader(); }
    bgListError();
  }
  // stopRetire drops a stop in flight; its late answer then touches nothing.
  function bgStopRetire(id) {
    var s = bgSt.stopping[id];
    if (!s) return;
    s.gone = true;
    delete bgSt.stopping[id];
  }
  function bgStopRetireAll() {
    Object.keys(bgSt.stopping).forEach(bgStopRetire);
  }
  // groupDrop takes removed (or replaced) jobs out of the highlight group; a
  // pending jump's group names the jobs it saw and lands as it is.
  function bgGroupDrop(ids) {
    if (!ids.length || !bgGroup.length) return;
    var gone = Object.create(null), hit = false;
    ids.forEach(function (id) { gone[id] = true; });
    for (var i = 0; i < bgGroup.length && !hit; i++) hit = !!gone[bgGroup[i]];
    if (hit) bgSetGroup(bgGroup.filter(function (id) { return !gone[id]; }));
  }
  // dockRetire ends the dock's stop action (a hold in progress included); all
  // also rebuilds the dock for whichever job it shows next. It answers whether
  // the stop button held the keyboard.
  function bgDockRetire(all) {
    var held = !!bgStopBtn && doc.activeElement === bgStopBtn;
    bgClearStop();
    if (all) bgDockJob = "";
    return held;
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

