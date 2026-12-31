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
      [((composer.parentNode && composer.parentNode.querySelector(".cbadges")) || composer.querySelector(".cbadges")), $("ibadge"), $("sbadge"), $("bgbadge"), $("monbadge"), $("hbadge"), $("cronbadge"), $("ucmdbadge"), $("scbadge"), $("rsbadges")].forEach(function (n) { if (n) xhRo.observe(n); });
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
