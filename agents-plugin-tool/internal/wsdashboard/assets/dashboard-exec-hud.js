// Exec job HUD, the strip: the open lead's own hosted exec jobs as chips in
// the composer gap, folded by measurement, with a hover tooltip. The daemon
// tells the page only that the job set changed (the opaque `execjobs` stream
// event, a revision); the list itself is read from the localhost-only
// /s/<id>/exec/changes route (a cursor delta; /exec/jobs for a daemon without
// it), so commands, directories and output never ride the stream every viewer
// shares. A daemon without the routes never sends the event and a LAN page's
// read is refused: neither mounts a HUD. The jobs live in the owner model
// (xoModel, dashboard-composer-exec.js, over the shared WsExecHudModel): the
// strip draws its bounded prefix and counts, never the whole history. The peek,
// the stop flow and the toast are dashboard-exec-hud-peek.js. Contract 2: the exec chips
// are the lowest-priority element of the strip; the interrupt and subagent
// badges keep their width and the group below takes only what is left.
  // Without the model bundle (a checkout with no frontend build) there is no HUD.
  var xhEnabled = cexecEnabled && !!XHM, xhAbsent = false;
  var xhGroup = null, xhMore = null, xhAgg = null, xhSlots = [], xhSlotById = Object.create(null), xhShown = [], xhFolded = [], xhFoldN = 0, xhSig = "", xhTick = 0, xhFadeTimer = 0;
  // xhStopReq: the jobs whose stop request this page has in flight (the model
  // marks them stopping until the answer, whichever list lands meanwhile).
  var xhStrip = null, xhNow = 0, xhPeekSince = null, xhTipKind = "", xhStopReq = Object.create(null);
  var xhTip = null, xhTipFor = "", xhRo = null, xhDismissed = Object.create(null), xhDismissKey = "ws.xhud.dismissed." + rid, xhHidden = 0, xhActive = "";
  var xhPhaseOwner = {}, xhLayoutGen = 0, xhDirtyHidden = false, xhPendingHeld = null, xhPendingHeldFrom = null, xhTipFollowPending = false, xhTipPhaseOwner = {}, xhTipGen = 0, xhProbed = [];
  var xhRoSizes = typeof WeakMap === "function" ? new WeakMap() : null;
  var xhMoreW = 0, xhMoreWKey = "", xhAggW = 0, xhCompactW = 0, xhAggWKey = "", xhAggBuiltKey = "", xhLastDecision = "";
  var XH_PIN_MS = 10000, XH_FADE_MS = 12000, XH_NARROW_PX = 320, XH_GAP = 6, XH_MAX_CHIPS = 12;
  // xhBuilt: the job lifetimes whose chip has entered (the enter motion plays
  // once); xhFoldSeen: the fold's drawn values (xhFoldKey).
  var xhVis = [], xhBuilt = Object.create(null), xhFoldSeen = null;
  var XH_STATE_KEY = { running: "js.xhud.st.running", stopping: "js.xhud.st.stopping", ok: "js.xhud.st.ok", stopped: "js.xhud.st.stopped", lost: "js.xhud.st.lost", nostart: "js.xhud.st.nostart", timed_out: "js.xhud.st.timed_out" };
  var XH_SHORT_KEY = { ok: "js.xhud.sh.ok", stopped: "js.xhud.sh.stopped", lost: "js.xhud.sh.lost", nostart: "js.xhud.sh.nostart", stopping: "js.xhud.sh.stopping", timed_out: "js.xhud.sh.timed_out" };
  function xhEl(tag, cls, text) {
    var e = doc.createElement(tag);
    if (cls) e.className = cls;
    if (text != null) e.textContent = text;
    return e;
  }
  try {
    var xhRaw = JSON.parse(window.sessionStorage.getItem(xhDismissKey) || "[]");
    if (Array.isArray(xhRaw)) xhRaw.forEach(function (id) { if (typeof id === "string") xhDismissed[id] = true; });
  } catch (e) {}
  function xhSaveDismissed() {
    try { window.sessionStorage.setItem(xhDismissKey, JSON.stringify(Object.keys(xhDismissed).slice(-400))); } catch (e) {}
  }
  function xhFmtElapsed(ms) {
    var s = Math.max(0, Math.floor(ms / 1000)), h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60), r = s % 60;
    function p(n) { return n < 10 ? "0" + n : "" + n; }
    return h ? h + ":" + p(m) + ":" + p(r) : m + ":" + p(r);
  }
  function xhFmtClock(ms) {
    var d = new Date(ms);
    function p(n) { return n < 10 ? "0" + n : "" + n; }
    return p(d.getHours()) + ":" + p(d.getMinutes()) + ":" + p(d.getSeconds());
  }
  // cmdHead: the command's first word and, when it is not a flag or a quote,
  // its second, after a leading `cd x &&` and environment assignments.
  function xhCmdHead(cmd) {
    var c = String(cmd || "").trim().replace(/^cd\s+[^&;]+(&&|;)\s*/, "").replace(/^([A-Za-z_][A-Za-z0-9_]*=\S+\s+)+/, "");
    var t = c.split(/\s+/), a = (t[0] || "").split("/").pop();
    if (t[1] && t[1].charAt(0) !== "-" && t[1].charAt(0) !== "'" && t[1].charAt(0) !== "\"") a += " " + t[1];
    return a || String(cmd || "").slice(0, 24);
  }
  // The display state of a job: running, stopping (a stop sent, the daemon has
  // not answered), ok, failed (exit status), timed_out (ran past its timeout_sec
  // deadline), stopped, lost, or nostart (the process never started).
  function xhStopFlag(j) { return !!(xoModel && j && xoModel.isStopping(j.id)); }
  function xhSt(j) { return XHM.displayState(j, xhStopFlag(j)); }
  function xhEnded(j) { var s = xhSt(j); return s !== "running" && s !== "stopping"; }
  // A job that needs a look stays until dismissed: a failure, a lost or never
  // started job, a stop in flight, a user stop whose notice did not land.
  function xhAttn(j) { return XHM.attention(j, xhStopFlag(j)); }
  // Normally-completed synchronous agent commands disappear from the strip,
  // quiet "ended N" count, and peek list once ended; running, attention,
  // backgrounded/async, and user `!` jobs remain visible.
  function xhSkipSyncAgent(j) { return XHM.skipSyncAgent(j, xhStopFlag(j)); }
  function xhEndedAt(j) { return j.ended_at || j.seenEnded || 0; }
  // visible: what the strip may draw now, as the model's strip order keeps it
  // (attention and the pinned just-ended first, then running by start, then the
  // fading). Timers count from the job's end, so a job that ended before the
  // page loaded is already past its windows: an ok job is hidden into the
  // "ended N" chip, a failure is shown. Only the measurable prefix is returned;
  // the rest is counts (xhStrip.total, .quiet, .attention, .worst).
  function xhVisible(now) {
    xhNow = now;
    xhStrip = xoModel ? xoModel.strip(now, XH_MAX_CHIPS, 0) : null;
    xhHidden = xhStrip ? xhStrip.quiet : 0;
    // The fold follows the model at the drawn count (xhRefold); an open folded
    // tooltip is redrawn only when one of its values changed.
    if (xhStrip && xhRefold(now) && xhTip && !xhTip.hidden && xhTipKind && xhTipKind !== "job") xhStrip.refold = true;
    return xhStrip ? xhStrip.jobs : [];
  }
  function xhOwnerLabel(j) { return j.origin === "user" ? wsT("js.xhud.own.user") : wsT("js.xhud.own.agent"); }
  function xhStateText(j) {
    var s = xhSt(j);
    if (s === "failed") return j.signal != null ? wsT("js.xhud.st.sig", String(j.signal)) : wsT("js.xhud.st.failed", String(j.exit_code == null ? "?" : j.exit_code));
    if (s === "stopped") return j.stopped_by_user ? wsT("js.xhud.st.stopped.user") : wsT("js.xhud.st.stopped");
    return wsT(XH_STATE_KEY[s]);
  }
  function xhTone(j) {
    var s = xhSt(j);
    return s === "running" || s === "stopping" ? "" : s === "ok" ? "ok" : s === "failed" || s === "timed_out" ? "fail" : s === "lost" || s === "nostart" ? "warn" : "mute";
  }
  function xhShortText(j) {
    var s = xhSt(j);
    if (s === "failed") return j.signal != null ? wsT("js.xhud.sh.sig", String(j.signal)) : wsT("js.xhud.sh.failed", String(j.exit_code == null ? "?" : j.exit_code));
    return wsT(XH_SHORT_KEY[s]);
  }
  // A job waiting on exec.locked shows "Queued #N · lane[/profile]" instead of
  // its label and clock, so a waiter never reads as a stall and its chip stays
  // narrow enough to fit beside the other badges; the ETA joins the chip's
  // label and the peek (withEta).
  function xhQueueText(j, withEta) {
    if (!j || j.lock_state !== "queued" || xhEnded(j)) return "";
    var where = (j.lock_lane || "") + (j.lock_profile ? "/" + j.lock_profile : "");
    var t = j.queue_position > 0 ? wsT("js.xhud.queued", String(j.queue_position), where) : wsT("js.xhud.queued.np", where);
    if (withEta) {
      if (j.lock_eta) t += " · " + wsT("js.xhud.queued.eta", j.lock_eta);
      if (j.lock_priority === "user") t += " · " + wsT("js.lk.prio.user");
      if (j.lock_exclusive) t += " · " + wsT("js.lk.exclusive");
    }
    return t;
  }
  function xhNode(j) {
    var n = xhEl("span", "xnode");
    n.setAttribute("data-st", xhSt(j));
    n.setAttribute("data-xid", j.id || "");
    n.appendChild(xhEl("span", "xemb" + (j.origin === "user" ? " user" : ""), j.origin === "user" ? "!" : ">_"));
    var st = xhSt(j), bd = null, ring = xhEl("span", "xring");
    animationRingSvg(ring, st === "running");
    if (st === "running") animationPhaseDelay(ring, ANIMATION_PERIOD_MS.xring, j.id || "", "xring");
    n.appendChild(ring);
    if (st === "ok") bd = ["ok", "✓"]; else if (st === "failed" || st === "timed_out") bd = ["fail", "×"]; else if (st === "lost") bd = ["warn", "?"]; else if (st === "nostart") bd = ["warn", "!"]; else if (st === "stopped") bd = ["mute", "■"];
    if (bd) n.appendChild(xhEl("span", "xbadge " + bd[0], bd[1]));
    return n;
  }
  // worst: the corner mark of a folded set, from the model's failure and
  // warning counts ("fail" or "warn").
  function xhWorst(w) { return w === "fail" ? ["fail", "×"] : w === "warn" ? ["warn", "?"] : null; }
  function xhBuildChip(j) {
    var slot = xhEl("span", "xslot");
    slot.hidden = true;
    slot.setAttribute("data-xid", j.id);
    var st = xhSt(j), ended = xhEnded(j), head = xhCmdHead(j.command);
    var b = xhEl("button", "xchip" + (ended ? " ended" : "") + (xhBuilt[j.id] ? "" : " enter"));
    xhBuilt[j.id] = true;
    b.type = "button";
    b.setAttribute("data-xid", j.id);
    b.setAttribute("data-st", st);
    if (j.lock_priority === "user") b.setAttribute("data-lock-priority", "user");
    if (j.lock_exclusive) b.setAttribute("data-lock-exclusive", "true");
    b.setAttribute("aria-haspopup", "dialog");
    b.setAttribute("aria-expanded", xhPeekOpen() && xhPeekId() === j.id ? "true" : "false");
    var q = xhQueueText(j);
    b.setAttribute("aria-label", wsT("js.xhud.chip.aria", head, (q ? xhQueueText(j, true) : xhStateText(j)) + ", " + xhOwnerLabel(j)));
    b.tabIndex = -1;
    b.appendChild(xhNode(j));
    if (q) b.appendChild(xhEl("span", "xst warn xq", q));
    else {
      b.appendChild(xhEl("span", "xlab", head));
      if (st === "running") {
        var e = xhEl("span", "xel", xhFmtElapsed(Date.now() - j.started_at));
        e.setAttribute("data-xsince", String(j.started_at));
        b.appendChild(e);
      } else b.appendChild(xhEl("span", "xst " + (xhTone(j) || "mute"), xhShortText(j)));
    }
    slot.appendChild(b);
    var c = xhEl("button", "xstop");
    c.type = "button";
    c.tabIndex = -1;
    c.setAttribute("data-xid", j.id);
    if (ended) {
      c.textContent = "×";
      c.setAttribute("data-xact", "dismiss");
      c.setAttribute("aria-label", wsT("js.xhud.chip.dismiss.aria", head));
      c.title = wsT("js.xhud.dismiss");
    } else {
      c.appendChild(doc.createElement("i"));
      c.setAttribute("data-xact", "stop");
      c.setAttribute("aria-label", wsT("js.xhud.chip.stop.aria", head));
      c.title = wsT("js.xhud.stop.job");
      if (st === "stopping") c.hidden = true;
    }
    slot.appendChild(c);
    return slot;
  }
  function xhGroupEl() {
    if (xhGroup) return xhGroup;
    var wrap = ((composer.parentNode && composer.parentNode.querySelector(".sbwrap")) || composer.querySelector(".sbwrap"));
    if (!wrap) return null;
    xhGroup = xhEl("span", "xgroup fresh");
    xhGroup.setAttribute("role", "toolbar");
    xhGroup.setAttribute("aria-label", wsT("js.xhud.toolbar"));
    xhGroup.hidden = true;
    wrap.insertBefore(xhGroup, wrap.firstChild);
    xhMore = xhEl("button", "xmore");
    xhMore.type = "button";
    xhMore.tabIndex = -1;
    xhMore.setAttribute("data-xkind", "more");
    xhMore.setAttribute("aria-haspopup", "dialog");
    xhAgg = xhEl("button", "xchip xagg");
    xhAgg.type = "button";
    xhAgg.tabIndex = -1;
    xhAgg.setAttribute("data-xkind", "agg");
    xhAgg.setAttribute("aria-haspopup", "dialog");
    xhBindGroup(xhGroup);
    if (window.ResizeObserver) {
      xhRo = new ResizeObserver(xhObserved);
      [((composer.parentNode && composer.parentNode.querySelector(".cbadges")) || composer.querySelector(".cbadges")), $("ibadge"), $("sbadge"), $("bgbadge"), $("monbadge"), $("hbadge"), $("cronbadge"), $("ucmdbadge")].forEach(function (n) { if (n) xhRo.observe(n); });
    }
    if (doc.fonts && doc.fonts.ready) doc.fonts.ready.then(function () { xhResetWidths(); xhLayout(); });
    return xhGroup;
  }
  function xhPageHidden() {
    return (typeof shHidden !== "undefined" && shHidden) || (typeof docHidden === "function" ? docHidden() : !!(doc && doc.hidden));
  }
  function xhEntryBox(e) {
    if (!e) return null;
    var bbs = e.borderBoxSize;
    if (bbs) {
      var b = Array.isArray(bbs) || bbs.length ? bbs[0] : bbs;
      if (b && typeof b.inlineSize === "number" && typeof b.blockSize === "number") return { w: b.inlineSize, h: b.blockSize };
    }
    var cr = e.contentRect;
    if (cr && typeof cr.width === "number" && typeof cr.height === "number") return { w: cr.width, h: cr.height };
    return null;
  }
  function xhObserved(entries) {
    if (!xhGroup || !xhMore || xhAbsent) return;
    if (xhPageHidden()) { xhDirtyHidden = true; return; }
    if (!entries || !entries.length) return;
    var changed = false;
    for (var i = 0; i < entries.length; i++) {
      var e = entries[i], t = e && e.target;
      if (!t || t.isConnected === false) continue;
      var box = xhEntryBox(e);
      if (!box) { changed = true; if (xhRoSizes) xhRoSizes.delete(t); continue; }
      var prev = xhRoSizes ? xhRoSizes.get(t) : null;
      if (!prev || Math.abs(box.w - prev.w) >= 0.5 || Math.abs(box.h - prev.h) >= 0.5) {
        changed = true;
        if (xhRoSizes) xhRoSizes.set(t, box);
      }
    }
    if (!changed) return;
    if ((!xhStrip || !xhStrip.total) && !xhVis.length && !xhHidden && xhGroup.hidden) return;
    xhLayout();
  }
  function xhResetWidths() {
    for (var i = 0; i < xhSlots.length; i++) xhSlots[i].w = 0;
    xhMoreW = xhAggW = xhCompactW = 0;
    xhMoreWKey = xhAggWKey = "";
  }
  function xhProbeOn(el) {
    if (!el || !el.style) return;
    if (xhProbed.indexOf(el) < 0) xhProbed.push(el);
    el.style.position = "fixed";
    el.style.left = "0";
    el.style.top = "0";
    el.style.visibility = "hidden";
    el.style.pointerEvents = "none";
    el.hidden = false;
  }
  function xhProbeOff(el) {
    if (!el || !el.style) return;
    el.style.position = "";
    el.style.left = "";
    el.style.top = "";
    el.style.visibility = "";
    el.style.pointerEvents = "";
  }
  function xhClearProbes() {
    while (xhProbed.length) xhProbeOff(xhProbed.pop());
  }
  // A chip is rebuilt only when what it draws or reads out changed: its state,
  // label, state text (exit code, signal, a user stop), queue place with its
  // ETA, notices, start (the elapsed clock), and lock flags. The values stay
  // apart (xhRender compares them one by one): a command holding a separator
  // cannot make two chips read alike. Output counters are not among them.
  function xhChipSig(j) {
    var st = xhSt(j), q = xhQueueText(j, true);
    return [j.id, st, j.origin || "", xhCmdHead(j.command), q, q ? "" : xhStateText(j), q || st === "running" ? "" : xhShortText(j),
      j.lock_priority || "", !!j.lock_exclusive, !!j.lock_job_breakaway, j.stop_notice || "", j.lock_notice || "", j.started_at || 0];
  }
  // render patches the chips when the visible prefix or the folded counts
  // changed, else only the elapsed clocks tick. Chips are keyed by job: a chip
  // whose job did not change keeps its element (and its focus and hover), a
  // changed one is replaced in place, and only out-of-place chips move. The
  // cost is the bounded prefix and the model's counts: a job list of 4000 draws
  // and walks no 4000 nodes. force rebuilds every chip (a full reset: the same
  // ID may name a new job). retired: the IDs whose lifetime left the list
  // (xhOnList): their chips' memory goes, so a newer job under one enters once.
  function xhRender(force, retired) {
    if (retired && retired.length) {
      retired.forEach(function (id) { delete xhBuilt[id]; });
      xhFoldSeen = null;
    }
    if (!xhEnabled || xhAbsent || !xoModel) return;
    var t0 = window.performance && performance.now ? performance.now() : 0;
    var now = Date.now(), vis = xhVisible(now), g = xhGroupEl();
    if (!g) return;
    // Drawn values are compared one by one, never joined into one string.
    function same(a, b) {
      if (a === b) return true;
      if (!Array.isArray(a) || !Array.isArray(b) || a.length !== b.length) return false;
      for (var i = 0; i < a.length; i++) if (!same(a[i], b[i])) return false;
      return true;
    }
    var st = xhStrip, sigs = vis.map(xhChipSig), lead = st.lead;
    var sig = [sigs, st.total, st.quiet, st.attention, st.worst || "", lead ? lead.id : "", lead ? xhSt(lead) : "", lead ? lead.origin || "" : "", st.first ? st.first.id : ""];
    var changed = force === true || !same(sig, xhSig);
    if (changed) {
      xhSig = sig;
      // A replaced chip takes the focus with it: focus goes back to the same
      // chip (or the toolbar's first stop), so the keyboard never falls to the page.
      var held = g.contains(doc.activeElement) ? (doc.activeElement.getAttribute("data-xid") || doc.activeElement.getAttribute("data-xkind") || "") : null;
      var old = xhSlotById, next = Object.create(null), cur, k;
      xhVis = vis;
      // Only as many chips as can ever fit are built; the rest fold by count.
      xhSlots = vis.map(function (j, i) {
        var s = old[j.id];
        if (s && force !== true && same(s.sig, sigs[i])) { s.job = j; delete old[j.id]; }
        else s = { job: j, el: xhBuildChip(j), sig: sigs[i] };
        next[j.id] = s;
        return s;
      });
      for (k in old) if (old[k].el.parentNode === g && (!next[k] || next[k].el !== old[k].el)) g.removeChild(old[k].el);
      xhSlotById = next;
      cur = g.firstChild;
      xhSlots.forEach(function (s) { if (s.el === cur) cur = cur.nextSibling; else g.insertBefore(s.el, cur); });
      if (cur !== xhMore) g.insertBefore(xhMore, cur);
      if (xhMore.nextSibling !== xhAgg) g.insertBefore(xhAgg, xhMore.nextSibling);
      xhChipExpanded();
      if (held !== null && !g.contains(doc.activeElement)) {
        xhPendingHeld = held;
        xhPendingHeldFrom = doc.activeElement;
      } else {
        xhPendingHeld = (xhPendingHeld !== null && doc.activeElement === xhPendingHeldFrom) ? xhPendingHeld : null;
        xhPendingHeldFrom = xhPendingHeld === null ? null : xhPendingHeldFrom;
      }
      xhTipFollowPending = true;
      xhLayout();
    } else {
      xhChipExpanded();
      if (xhTickText()) xhLayout();
      // Only the fold changed under the same chips and counts: its open tooltip follows.
      if (st.refold) xhTipFollow();
    }
    xhSchedule(vis, now);
    xhPeekSync();
    if (window.performance && performance.measure && t0) { try { performance.measure("ws.xhud.render", { start: t0, end: performance.now(), detail: { jobs: xoModel.size, chips: xhSlots.length, rebuilt: changed } }); } catch (e) {} }
  }
  // The open peek's chip says so (aria-expanded): patched in place on the
  // drawn chips, never a rebuild.
  function xhChipExpanded() {
    var open = xhPeekOpen() ? xhPeekId() : "";
    xhSlots.forEach(function (s) {
      var b = s.el.firstChild, v = s.job.id === open ? "true" : "false";
      if (b && b.getAttribute("aria-expanded") !== v) b.setAttribute("aria-expanded", v);
    });
  }
  // A tooltip that is up when the chips change follows them: a job's tooltip
  // is redrawn on its chip (or hidden with the chip), a folded one is redrawn
  // with the new fold, so it never describes rows that are gone.
  function xhTipFollow() {
    if (!xhTip || xhTip.hidden || !xhTipKind) return;
    if (xhTipKind === "job") {
      var s = xhSlotById[xhTipFor], b = s && s.el.firstChild;
      if (b && !s.el.hidden) xhShowTip("job", xhTipFor, b); else xhHideTip();
      return;
    }
    var a = xhTipKind === "more" ? xhMore : xhAgg;
    if (a && !a.hidden && !xhGroup.hidden) xhShowTip(xhTipKind, "", a); else xhHideTip();
  }
  function xhTickText() {
    var resized = false;
    q("[data-xsince]", xhGroup).forEach(function (n) {
      var next = xhFmtElapsed(Date.now() - Number(n.getAttribute("data-xsince")));
      if (n.textContent.length !== next.length) {
        resized = true;
        var chip = n.closest && n.closest("[data-xid]");
        var slot = chip && xhSlotById[chip.getAttribute("data-xid")];
        if (slot) slot.w = 0;
      }
      if (n.textContent !== next) n.textContent = next;
    });
    // The peek's clock is one known node (its tabs carry none): never a walk of the panel.
    var more = xhTip && !xhTip.hidden ? q("[data-xsince]", xhTip) : [];
    if (xhPeekSince && xhPeekSince.isConnected && xhPeekEl && !xhPeekEl.hidden) more.push(xhPeekSince);
    more.forEach(function (n) {
      var next = xhFmtElapsed(Date.now() - Number(n.getAttribute("data-xsince")));
      if (n.textContent !== next) n.textContent = next;
    });
    return resized;
  }
  // schedule: a one-second clock while a visible job shows elapsed time, and one
  // timer at the model's next pin or fade boundary, so an idle page runs neither.
  function xhSchedule(vis, now) {
    var running = !!(xhStrip && xhStrip.ticking) || !!(xhTip && !xhTip.hidden);
    if (running && !xhTick) xhTick = setInterval(function () { if (!doc.hidden) xhRender(false); }, 1000);
    else if (!running && xhTick) { clearInterval(xhTick); xhTick = 0; }
    clearTimeout(xhFadeTimer);
    xhFadeTimer = 0;
    var next = xhStrip ? xhStrip.nextDeadline : 0;
    if (next) xhFadeTimer = setTimeout(function () { xhFadeTimer = 0; xhRender(false); }, Math.min(Math.max(0, next - now) + 30, 30000));
  }
  // layout decides how many chips fit in what is left of the strip.
  function xhLayout() {
    if (!xhGroup || !xhMore) return;
    if (xhPageHidden()) { xhDirtyHidden = true; return; }
    xhLayoutNow();
  }
  // foldTarget: the visible stand-in for chips that folded away.
  function xhFoldTarget() {
    if (!xhGroup || xhGroup.hidden) return null;
    if (xhMore && !xhMore.hidden) return xhMore;
    if (xhAgg && !xhAgg.hidden) return xhAgg;
    return xhButtons()[0] || null;
  }
  // xhLayoutNow schedules a phase-pure layout pass (wsReadPhase -> wsWritePhase,
  // with an out-of-flow visibility:hidden probe write phase only on width cache
  // misses) so ResizeObserver callbacks never force synchronous reflows or flash
  // overflow chips.
  function xhLayoutNow() {
    var list = xhVis, st = xhStrip, all = st ? st.total : list.length, quiet = !all;
    var gen = typeof xhLayoutGen === "number" ? ++xhLayoutGen : 1;
    var owner = typeof xhPhaseOwner !== "undefined" ? xhPhaseOwner : xhLayoutNow;
    if (quiet && !xhHidden) {
      wsWritePhase(function () {
        if (typeof xhLayoutGen === "number" && gen !== xhLayoutGen) return;
        if (typeof xhClearProbes === "function") xhClearProbes();
        xhMore.hidden = true;
        xhShown = [];
        xhFoldN = 0;
        xhFoldSet(null);
        xhAgg.classList.remove("compact");
        xhAgg.hidden = true;
        xhGroup.hidden = true;
        xhGroup.classList.remove("fresh");
        xhLastDecision = "empty";
        xhPendingHeld = null;
        if (typeof xhPendingHeldFrom !== "undefined") xhPendingHeldFrom = null;
        if (typeof xhTipFollowPending !== "undefined" && xhTipFollowPending) { xhTipFollowPending = false; if (typeof xhTipFollow === "function") xhTipFollow(); }
      }, { owner: owner, key: "layout", gen: gen });
      return;
    }
    var attn = quiet ? null : xhWorst(st.worst), lead = quiet ? null : (st.lead || list[0]);
    var moreKey = quiet ? "" : "+" + all;
    var aggKey = quiet ? "q:" + xhHidden : "a:" + all + "|" + (attn ? attn[0] : "") + "|" + (lead ? lead.id + ":" + (typeof xhSt === "function" ? xhSt(lead) : "") + ":" + (lead.origin || "") : "");
    var uncachedSlots = [], probeSlots = [], needMore = !quiet && (!(xhMoreW > 0) || xhMoreWKey !== moreKey);
    var needAgg = !(xhAggW > 0) || xhAggWKey !== aggKey;
    if (!quiet) {
      for (var u = 0; u < xhSlots.length; u++) {
        if (!(xhSlots[u].w > 0)) {
          uncachedSlots.push(xhSlots[u]);
          if (xhGroup.hidden || xhSlots[u].el.hidden) probeSlots.push(xhSlots[u]);
        }
      }
    }
    var needProbe = probeSlots.length > 0 || needMore || needAgg;
    function buildAgg() {
      if (xhAggBuiltKey === aggKey) return;
      xhAggBuiltKey = aggKey;
      xhAgg.textContent = "";
      if (quiet) {
        xhAgg.className = "xchip xagg quiet";
        var qn = xhEl("span", "xnode");
        qn.appendChild(xhEl("span", "xemb", ">_"));
        xhAgg.appendChild(qn);
        xhAgg.appendChild(xhEl("span", "xst mute", wsT("js.xhud.agg.ended", String(xhHidden))));
        xhAgg.setAttribute("aria-label", wsT("js.xhud.agg.aria", String(xhHidden)));
      } else {
        xhAgg.className = "xchip xagg";
        xhAgg.appendChild(xhNode(lead));
        xhAgg.appendChild(xhEl("span", "xn", String(all)));
        if (attn) xhAgg.appendChild(xhEl("span", "xst " + attn[0], attn[1]));
        xhAgg.setAttribute("aria-label", wsT("js.xhud.agg.aria", String(all)));
      }
    }
    function runRead(probed) {
      wsReadPhase(function () {
        if (typeof xhLayoutGen === "number" && gen !== xhLayoutGen) return;
        if (probed || uncachedSlots.length) {
          for (var j = 0; j < uncachedSlots.length; j++) {
            var sw = uncachedSlots[j].el.offsetWidth;
            if (sw > 0) uncachedSlots[j].w = sw;
          }
        }
        if (probed) {
          if (needMore) {
            var mw0 = xhMore.offsetWidth;
            if (mw0 > 0) { xhMoreW = mw0; xhMoreWKey = moreKey; }
          }
          if (needAgg) {
            var aw0 = xhAgg.offsetWidth;
            if (aw0 > 0) {
              var node = xhAgg.firstChild, ast = window.getComputedStyle(xhAgg);
              xhAggW = aw0;
              xhCompactW = (node ? node.offsetWidth : 0) + (parseFloat(ast.paddingLeft) || 0) + (parseFloat(ast.borderLeftWidth) || 0) + (parseFloat(ast.borderRightWidth) || 0);
              xhAggWKey = aggKey;
            }
          }
        }
        var cb = ((composer.parentNode && composer.parentNode.querySelector(".cbadges")) || composer.querySelector(".cbadges")), ib = $("ibadge"), sib = 0, cnt = 0;
        [$("bgbadge"), $("monbadge"), $("sbadge"), $("hbadge"), $("cronbadge"), $("ucmdbadge")].forEach(function (x) { if (x && !x.hidden) { sib += Math.max(x.offsetWidth, x.scrollWidth); cnt++; } });
        var avail = (cb ? cb.clientWidth : composer.clientWidth) - (ib ? ib.offsetWidth + 8 : 0) - sib - cnt * XH_GAP;
        var narrow = composer.clientWidth <= XH_NARROW_PX;
        var mw = quiet ? 0 : (xhMoreW || 0), aggW = xhAggW || 0, compactW = xhCompactW || 0;
        var n = 0;
        if (!quiet) {
          n = xhSlots.length;
          var total = function (k) { var sum = 0; for (var i = 0; i < k; i++) sum += (xhSlots[i].w || 0) + (i ? XH_GAP : 0); if (k < all) sum += (k ? XH_GAP : 0) + mw; return sum; };
          while (n > 1 && total(n) > avail) n--;
          if (n === 1 && total(1) > avail) n = 0;
          if (narrow) n = 0;
        }
        var foldN = quiet ? xhHidden : all - n;
        var aggCompact = n === 0 && aggW > avail;
        var hideGroup = aggCompact && compactW > avail;
        var decision = (quiet ? "q" : "a") + "|" + n + "|" + foldN + "|" + aggKey + "|" + (aggCompact ? 1 : 0) + "|" + (hideGroup ? 1 : 0);
        wsWritePhase(function () {
          if (typeof xhLayoutGen === "number" && gen !== xhLayoutGen) return;
          var held = xhGroup.contains && xhGroup.contains(doc.activeElement) ? doc.activeElement : null;
          var hadProbes = !!(probed || (typeof xhProbed !== "undefined" && xhProbed.length));
          if (hadProbes && typeof xhClearProbes === "function") xhClearProbes();
          var fold = foldN ? xhFoldKey(xhNow, quiet ? 0 : n) : null;
          var foldMark = fold ? fold.key[1] : "";
          var fullDecision = decision + "|" + foldMark;
          if (!hadProbes && fullDecision === xhLastDecision && xhAggBuiltKey === aggKey && !xhGroup.classList.contains("fresh")) {
            xhShown = quiet ? [] : list.slice(0, n);
            xhFoldN = foldN;
            xhFoldSet(fold);
            if (xhPendingHeld !== null && xhGroup.contains && !xhGroup.contains(doc.activeElement) && (typeof xhPendingHeldFrom === "undefined" || doc.activeElement === xhPendingHeldFrom || !doc.activeElement || doc.activeElement === doc.body)) {
              var backSame = (xhPendingHeld && xhGroup.querySelector('.xchip[data-xid="' + xhPendingHeld + '"], [data-xkind="' + xhPendingHeld + '"]')) || null;
              if (!backSame || backSame.hidden || (backSame.closest && backSame.closest("[hidden]"))) backSame = typeof xhButtons === "function" ? xhButtons()[0] : null;
              if (backSame && backSame.focus) backSame.focus();
            }
            xhPendingHeld = null;
            if (typeof xhPendingHeldFrom !== "undefined") xhPendingHeldFrom = null;
            if (typeof xhTipFollowPending !== "undefined" && xhTipFollowPending) { xhTipFollowPending = false; if (typeof xhTipFollow === "function") xhTipFollow(); }
            return;
          }
          xhLastDecision = fullDecision;
          buildAgg();
          if (quiet) {
            xhShown = [];
            xhFoldN = xhHidden;
            xhFoldSet(fold);
            xhMore.hidden = true;
            xhAgg.hidden = hideGroup;
            xhGroup.hidden = hideGroup;
          } else {
            xhShown = list.slice(0, n);
            xhFoldN = foldN;
            xhFoldSet(fold);
            xhSlots.forEach(function (s, k) { s.el.hidden = k >= n; });
            xhMore.hidden = n === 0 || !foldN;
            xhAgg.hidden = n !== 0 || hideGroup;
            xhGroup.hidden = hideGroup;
            if (n > 0 && foldN) xhMoreDraw(foldMark);
          }
          if (aggCompact) xhAgg.classList.add("compact"); else xhAgg.classList.remove("compact");
          xhGroup.classList.remove("fresh");
          xhRove();
          if (typeof xhTipFollowPending !== "undefined" && xhTipFollowPending) {
            xhTipFollowPending = false;
            if (typeof xhTipFollow === "function") xhTipFollow();
          } else if (xhTip && !xhTip.hidden) {
            if (xhTipKind === "job") {
              var hs = xhSlotById[xhTipFor];
              if (!hs || hs.el.hidden || xhGroup.hidden) xhHideTip();
            } else if ((xhTipKind === "more" && xhMore.hidden) || (xhTipKind === "agg" && xhAgg.hidden) || xhGroup.hidden) {
              xhHideTip();
            }
          }
          if (held && (held.hidden || held.isConnected === false || (held.closest && held.closest("[hidden]")))) {
            if (typeof xhFocusStrip === "function") xhFocusStrip("");
          } else if (xhPendingHeld !== null && xhGroup.contains && !xhGroup.contains(doc.activeElement) && (typeof xhPendingHeldFrom === "undefined" || doc.activeElement === xhPendingHeldFrom || !doc.activeElement || doc.activeElement === doc.body)) {
            var back = (xhPendingHeld && xhGroup.querySelector('.xchip[data-xid="' + xhPendingHeld + '"], [data-xkind="' + xhPendingHeld + '"]')) || null;
            if (!back || back.hidden || (back.closest && back.closest("[hidden]"))) back = typeof xhButtons === "function" ? xhButtons()[0] : null;
            if (back && back.focus) back.focus();
          }
          xhPendingHeld = null;
          if (typeof xhPendingHeldFrom !== "undefined") xhPendingHeldFrom = null;
        }, { owner: owner, key: "write", gen: gen });
      }, { owner: owner, key: "read", gen: gen });
    }
    if (needProbe) {
      wsWritePhase(function () {
        if (typeof xhLayoutGen === "number" && gen !== xhLayoutGen) return;
        if (xhGroup.hidden && typeof xhProbeOn === "function") xhProbeOn(xhGroup);
        if (needAgg) {
          buildAgg();
          xhAgg.classList.remove("compact");
          if (typeof xhProbeOn === "function") xhProbeOn(xhAgg); else xhAgg.hidden = false;
        }
        if (needMore) {
          xhMore.textContent = moreKey;
          if (typeof xhProbeOn === "function") xhProbeOn(xhMore); else xhMore.hidden = false;
        }
        for (var p = 0; p < probeSlots.length; p++) {
          if (typeof xhProbeOn === "function") xhProbeOn(probeSlots[p].el); else probeSlots[p].el.hidden = false;
        }
        runRead(true);
      }, { owner: owner, key: "prep", gen: gen });
    } else {
      runRead(false);
    }
  }
  // foldKey: what the fold draws at the drawn count n, as plain values
  // compared one by one: the folded rows' corner mark (the model's failure and
  // warning totals past n) and the tooltip's few rows, the first of which is
  // what a click on +N or the aggregate opens. Output counters are not among
  // them, so output alone redraws nothing. Bounded: the model's fold totals
  // and six rows, never the history.
  function xhFoldKey(now, n) {
    var key = [n, xoModel.strip(now, 0, n).worst || ""], rows = xoModel.foldedJobs(n, 6);
    rows.forEach(function (j) { key.push(j.id, j.origin || "", j.command || "", xhSt(j), j.exit_code, j.signal); });
    return { key: key, jobs: rows };
  }
  function xhFoldSet(k) {
    xhFoldSeen = k ? k.key : null;
    xhFolded = k ? k.jobs : [];
  }
  // refold: the fold follows the model between layouts. A folded job can be
  // replaced or changed while the strip's counts, lead, first chip and overall
  // mark stay; its target, corner mark and rows are read again at the drawn
  // count and written only where a value differs. Nothing is measured: +N is
  // measured without its corner mark. Returns whether the fold changed.
  function xhRefold(now) {
    if (!xhFoldN || !xoModel) return false;
    var k = xhFoldKey(now, xhShown.length), old = xhFoldSeen, i;
    if (old && old.length === k.key.length) {
      for (i = 0; i < old.length && old[i] === k.key[i]; i++);
      if (i === old.length) return false;
    }
    xhFoldSet(k);
    if (xhMore && !xhMore.hidden && (!old || old[1] !== k.key[1])) xhMoreDraw(k.key[1]);
    return true;
  }
  // moreDraw: +N's count and the corner mark of its folded rows.
  function xhMoreDraw(worst) {
    var at = xhWorst(worst);
    xhMore.textContent = "+" + xhFoldN;
    xhMore.setAttribute("aria-label", wsT("js.xhud.more.aria", String(xhFoldN)));
    if (at) xhMore.appendChild(xhEl("span", "xbadge " + at[0], at[1]));
  }
  // The group is a toolbar: one tab stop (the active chip), arrows move.
  function xhButtons() {
    return xhGroup ? q(".xchip, .xmore", xhGroup).filter(function (b) { return !b.hidden && !b.closest("[hidden]"); }) : [];
  }
  function xhRove() {
    var btns = xhButtons();
    if (!btns.length) return;
    var cur = btns.filter(function (b) { return b === doc.activeElement; })[0] || btns.filter(function (b) { return b.getAttribute("data-xid") === xhActive && xhActive; })[0] || btns[0];
    btns.forEach(function (b) { b.tabIndex = b === cur ? 0 : -1; });
  }
  // --- tooltip -----------------------------------------------------------------
  function xhTipEl() {
    if (xhTip) return xhTip;
    xhTip = xhEl("div", "xtip");
    xhTip.hidden = true;
    xhTip.setAttribute("role", "tooltip");
    xhTip.id = "xtip";
    composer.appendChild(xhTip);
    return xhTip;
  }
  function xhShowTip(kind, id, anchor) {
    var tip = xhTipEl();
    xhTipFor = id || kind;
    xhTipKind = kind;
    tip.textContent = "";
    if (kind === "job") {
      var j = xoModel && xoModel.get(id);
      if (!j) return xhHideTip();
      var head = xhEl("div", "xtt-head");
      head.appendChild(xhNode(j));
      head.appendChild(xhEl("span", "xtt-title", j.id));
      head.appendChild(xhEl("span", "xtt-own", xhOwnerLabel(j)));
      head.appendChild(xhEl("span", "xtt-pill " + xhTone(j), xhStateText(j)));
      if (j.lock_priority === "user") head.appendChild(xhEl("span", "xtt-pill", wsT("js.lk.prio.user")));
      if (j.lock_exclusive) head.appendChild(xhEl("span", "xtt-pill warn", wsT("js.lk.exclusive")));
      if (j.lock_job_breakaway) head.appendChild(xhEl("span", "xtt-pill warn", wsT("js.lk.breakaway")));
      tip.appendChild(head);
      var box = xhEl("div", "xtt-cmdbox");
      box.appendChild(xhEl("pre", "xtt-cmd", j.command));
      tip.appendChild(box);
      var kv = xhEl("dl", "xtt-kv");
      function row(k, v, mono) { kv.appendChild(xhEl("dt", null, wsT(k))); var dd = xhEl("dd", mono ? "mono" : null, v); kv.appendChild(dd); return dd; }
      if (j.cwd) row("js.xhud.k.cwd", j.cwd, true);
      var ended = xhEnded(j), elapsed = row(ended ? "js.xhud.k.ran" : "js.xhud.k.el", xhFmtElapsed((ended ? xhEndedAt(j) : Date.now()) - j.started_at));
      if (!ended) elapsed.setAttribute("data-xsince", String(j.started_at));
      row("js.xhud.k.started", xhFmtClock(j.started_at));
      row("js.xhud.k.owner", j.origin === "user" ? wsT("js.xhud.own.user.long") : wsT("js.xhud.own.agent"));
      tip.appendChild(kv);
      var s = xhSt(j), note = "";
      if (s === "lost") note = wsT("js.xhud.tt.lost");
      else if (s === "nostart") note = wsT("js.xhud.tt.nostart");
      // The backend's reason (e.g. "timed out after timeout_sec=30") when present; else the generic explanation.
      else if (s === "timed_out") note = j.error || wsT("js.xhud.tt.timed_out");
      else if (s === "stopped" && j.stopped_by_user) note = xhStoppedNote(j);
      if (note) tip.appendChild(xhEl("div", "xtt-note", note));
      if (j.lock_notice) tip.appendChild(xhEl("div", "xtt-note", wsT("js.lk.tip.notice", j.lock_notice)));
      tip.appendChild(xhEl("div", "xtt-hint", j.origin === "user" ? wsT("js.xhud.tt.hint.user") : wsT("js.xhud.tt.hint.run")));
    } else {
      var list = xhFolded, h2 = xhEl("div", "xtt-head");
      h2.appendChild(xhEl("span", "xtt-title", kind === "agg" ? wsT("js.xhud.tt.agg", String(xhFoldN)) : wsT("js.xhud.tt.more", String(xhFoldN))));
      tip.appendChild(h2);
      var kv2 = xhEl("dl", "xtt-kv");
      list.slice(0, 6).forEach(function (j) {
        kv2.appendChild(xhEl("dt", null, xhOwnerLabel(j)));
        kv2.appendChild(xhEl("dd", "mono", xhCmdHead(j.command) + " · " + (xhEnded(j) ? xhShortText(j) : xhFmtElapsed(Date.now() - j.started_at))));
      });
      tip.appendChild(kv2);
      tip.appendChild(xhEl("div", "xtt-hint", wsT("js.xhud.tt.hint.run")));
    }
    var wasHidden = tip.hidden;
    if (wasHidden && tip.style) tip.style.visibility = "hidden";
    tip.hidden = false;
    if (anchor) anchor.setAttribute("aria-describedby", tip.id);
    var tipGen = ++xhTipGen;
    wsReadPhase(function () {
      if (tipGen !== xhTipGen || !xhTip || xhTip.hidden) return;
      var ref = anchor && anchor.isConnected !== false ? anchor : xhGroup;
      if (!ref || !composer) return;
      var a = ref.getBoundingClientRect(), c = composer.getBoundingClientRect(), bound = (composer.parentElement || composer).getBoundingClientRect(), tr = xhTip.getBoundingClientRect();
      var left = a.left - c.left + a.width / 2 - tr.width / 2;
      left = Math.max(bound.left - c.left + 8, Math.min(left, bound.right - c.left - tr.width - 8));
      var top = Math.round(a.top - c.top - tr.height - 10);
      var leftPx = Math.round(left) + "px", topPx = top + "px";
      wsWritePhase(function () {
        if (tipGen !== xhTipGen || !xhTip || xhTip.hidden) return;
        xhTip.style.left = leftPx;
        xhTip.style.top = topPx;
        if (xhTip.style.visibility) xhTip.style.visibility = "";
      }, { owner: xhTipPhaseOwner, key: "place", gen: tipGen });
    }, { owner: xhTipPhaseOwner, key: "measure", gen: tipGen });
    if (!xhTick) xhRender(false);
  }
  // The tooltip's stop line: whether the owning agent was told.
  function xhStoppedNote(j) {
    if (j.origin === "user") return wsT("js.xhud.tt.stopped.user.none");
    if (j.stop_notice === "sent") return wsT("js.xhud.tt.stopped.user");
    if (j.stop_notice === "pending") return wsT("js.xhud.nt.sending");
    if (j.stop_notice === "closed") return wsT("js.xhud.nt.closed");
    if (j.stop_notice === "failed") return wsT("js.xhud.nt.failed");
    return wsT("js.xhud.st.stopped.user");
  }
  function xhHideTip() {
    xhTipGen++;
    if (window.wsLayoutScheduler && window.wsLayoutScheduler.cancelOwner) window.wsLayoutScheduler.cancelOwner(xhTipPhaseOwner);
    xhTipFor = "";
    xhTipKind = "";
    if (xhTip) {
      xhTip.hidden = true;
      if (xhTip.style && xhTip.style.visibility) xhTip.style.visibility = "";
    }
    if (xhGroup) q("[aria-describedby]", xhGroup).forEach(function (n) { n.removeAttribute("aria-describedby"); });
  }
  function xhTipFrom(c) {
    var kind = c.getAttribute("data-xkind") || "job";
    if (kind === "job" && xhPeekOpen() && xhPeekId() === c.getAttribute("data-xid")) return;
    if (kind === "job") xhShowTip("job", c.getAttribute("data-xid"), c);
    else xhShowTip(kind, "", c);
  }
  function xhChipOf(target) { return target && target.closest ? target.closest(".xchip, .xmore") : null; }
  function xhBindGroup(g) {
    g.addEventListener("mouseover", function (e) { var c = xhChipOf(e.target); if (c) { c.classList.add("is-hovered"); xhTipFrom(c); } });
    g.addEventListener("mouseout", function (e) { var c = xhChipOf(e.target); if (c && (!e.relatedTarget || !c.contains(e.relatedTarget))) { c.classList.remove("is-hovered"); xhHideTip(); } });
    g.addEventListener("focusin", function (e) { var c = xhChipOf(e.target); if (c) { xhActive = c.getAttribute("data-xid") || ""; xhRove(); xhTipFrom(c); } });
    g.addEventListener("focusout", function (e) { if (!e.relatedTarget || !g.contains(e.relatedTarget)) xhHideTip(); });
    g.addEventListener("click", function (e) {
      var st = e.target.closest && e.target.closest(".xstop");
      if (st) {
        e.preventDefault();
        var id = st.getAttribute("data-xid");
        if (st.getAttribute("data-xact") === "dismiss") xhDismiss(id);
        else xhAskStop(id, id);
        return;
      }
      var c = xhChipOf(e.target);
      if (!c) return;
      var kind = c.getAttribute("data-xkind"), id2 = kind ? (xhFolded[0] || (xoModel && xoModel.jobs("list", 0, 1)[0]) || {}).id : c.getAttribute("data-xid");
      if (!id2) return;
      if (xhPeekOpen() && xhPeekId() === id2 && !kind) { xhClosePeek(false); return; }
      xhOpenPeek(id2, kind ? "" : id2);
    });
    g.addEventListener("keydown", function (e) {
      var keys = { ArrowLeft: -1, ArrowRight: 1, Home: "first", End: "last" };
      if (!(e.key in keys)) return;
      var btns = xhButtons(), i = btns.indexOf(doc.activeElement);
      if (i < 0) return;
      e.preventDefault();
      var nx = keys[e.key] === "first" ? btns[0] : keys[e.key] === "last" ? btns[btns.length - 1] : btns[(i + keys[e.key] + btns.length) % btns.length];
      nx.focus();
    });
  }
  function xhDismiss(id) {
    xhDismissed[id] = true;
    xhSaveDismissed();
    xhHideTip();
    var ch = xoModel ? xoModel.dismiss(id) : [];
    var focusNext = xhGroup && xhGroup.contains(doc.activeElement);
    xhRender(false);
    if (ch.length) xhPeekJobsChanged({ reset: false, changed: ch, removed: [] });
    if (focusNext && !xhGroup.contains(doc.activeElement)) { var b = xhButtons()[0]; if (b) b.focus(); }
  }
  // --- the list ----------------------------------------------------------------
  // The owner model (dashboard-composer-exec.js) reads /exec/changes and calls
  // xhOnList with the model's update: only changed and removed IDs, so an idle
  // 304 or an empty delta draws nothing. Stale replies are the model's: every
  // list, output and stop read is issued a token, and a reply only lands while
  // its token is current (exec-hud-model.ts).
  function xhOnList(u) {
    if (!xhEnabled || xhAbsent || !u) return;
    if (u.removed.length) xhRetire(u.removed);
    // A full reset rebuilt every entry: in-flight stops are still in flight.
    if (u.reset) Object.keys(xhStopReq).forEach(function (id) { xoModel.setStopping(id, true); });
    if (u.reset || u.changed.length || u.removed.length) {
      xhRender(u.reset ? true : false, u.removed);
      xhPeekJobsChanged(u);
    }
    xhStopSettle();
  }
  // retire forgets what the page held for a job lifetime that left the list:
  // an eviction, or an ID a newer job reuses (the model then lists it both
  // removed and changed). Its stop in flight, its dismissal, its chip, and in
  // the peek its output offsets, confirmation, notice and toast go with it; a
  // late answer for it finds its marker gone and leaves the new row alone. A
  // reset lists as removed only the IDs it did not bring back, so the jobs it
  // kept keep all of this.
  function xhRetire(ids) {
    var dis = false;
    ids.forEach(function (id) {
      delete xhStopReq[id];
      if (xhDismissed[id]) { delete xhDismissed[id]; dis = true; }
      if (xhSlotById[id]) { xhSlotById[id].sig = ""; xhSig = ""; }
    });
    if (dis) xhSaveDismissed();
    if (typeof xhPeekRetire === "function") xhPeekRetire(ids);
  }
  function xhOnAbsent() {
    xhAbsent = true;
    xhUnmount();
  }
  // xhGet is a bounded GET: a request that never answers is aborted, so the
  // in-flight flag of its caller is released.
  var XH_REQ_MS = 10000;
  function xhGet(url) {
    var ac = window.AbortController ? new AbortController() : null, t = setTimeout(function () { if (ac) ac.abort(); }, XH_REQ_MS);
    var opts = { credentials: "same-origin", cache: "no-store" };
    if (ac) opts.signal = ac.signal;
    return fetch(url, opts).then(function (r) {
      if (r.status === 404 || r.status === 403) return { status: r.status, body: null };
      if (!r.ok) throw new Error("HTTP " + r.status);
      return r.json().then(function (b) { return { status: r.status, body: b }; });
    }).then(function (v) { clearTimeout(t); return v; }, function (e) { clearTimeout(t); throw e; });
  }
  function xhFetch() {
    if (!xhEnabled || xhAbsent || typeof xoRefresh !== "function") return;
    xoRefresh("hud");
  }
  // unmount ends the strip for a session that left (a swap) or a list that is
  // refused (xhOnAbsent): no stop of it is in flight for this page any more, so
  // a late answer finds its marker gone and shows nothing (xhDoStop).
  function xhUnmount() {
    clearInterval(xhTick); clearTimeout(xhFadeTimer);
    xhTick = xhFadeTimer = 0;
    xhLayoutGen++;
    xhDirtyHidden = false;
    xhPendingHeld = null;
    xhPendingHeldFrom = null;
    xhTipFollowPending = false;
    xhTipGen++;
    if (window.wsLayoutScheduler && window.wsLayoutScheduler.cancelOwner) {
      window.wsLayoutScheduler.cancelOwner(xhPhaseOwner);
      window.wsLayoutScheduler.cancelOwner(xhTipPhaseOwner);
    }
    xhClearProbes();
    xhResetWidths();
    xhAggBuiltKey = "";
    xhLastDecision = "";
    if (xhRoSizes) xhRoSizes = new WeakMap();
    xhHideTip();
    xhSlots = []; xhSlotById = Object.create(null); xhVis = []; xhSig = ""; xhStrip = null;
    xhShown = []; xhFolded = []; xhFoldN = 0; xhFoldSeen = null;
    xhBuilt = Object.create(null);
    xhStopReq = Object.create(null);
    if (xhGroup) { xhGroup.hidden = true; xhGroup.textContent = ""; }
    xhPeekDestroy();
  }
  if (doc && doc.addEventListener) {
    doc.addEventListener("ws-page-visibility", function () {
      if (!xhPageHidden() && xhDirtyHidden) { xhDirtyHidden = false; if (xhGroup && !xhAbsent) xhLayout(); }
    });
  }
  // execWake is the stream's `execjobs` event: the revision moved (or the
  // stream just connected), so read the changes, coalesced to one in flight and
  // one queued.
  function execWake(rev) {
    if (!xhEnabled || xhAbsent) return;
    var jTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("exec", "execWake") : null;
    try {
      xhFetch();
    } finally {
      if (jTok) WsJank.end(jTok);
    }
  }
  // A swap (dashboard-session-swap.js) ends the old session's HUD: its chips,
  // timers and stops go (the owner model and its in-flight reads are dropped
  // by dashboard-composer-exec.js); the next session's stream wakes its own
  // read, under its own dismissals.
  if (typeof onSessionReset === "function") onSessionReset(function () {
    xhUnmount();
    xhAbsent = false;
  });
  if (typeof onSessionBoot === "function") onSessionBoot(function () {
    xhDismissKey = "ws.xhud.dismissed." + rid;
    xhDismissed = Object.create(null);
    try {
      var saved = JSON.parse(window.sessionStorage.getItem(xhDismissKey) || "[]");
      if (Array.isArray(saved)) saved.forEach(function (id) { if (typeof id === "string") xhDismissed[id] = true; });
    } catch (e) {}
  });
